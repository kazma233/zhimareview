package main

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"zhimareview/internal/git"
)

// 提交列表列宽：固定表头与行共用同一组常量，改列宽两处一起生效。
// message+分支合并为一列 Grow 占满剩余宽度（超出省略号），作者/日期
// 固定宽度钉在行尾；信息列一旦封顶，拖宽分隔条省出的空间就会堆成行尾空白。
const (
	commitHashW   = 72
	commitAuthorW = 96
	commitDateW   = 80
)

// historyView 是提交历史：左列（搜索 + 固定表头 + 提交列表）+ 右侧逐文件
// diff。仓库切换与当前项目表达都在右栏项目卡，历史页不再拥有下拉；数据仍
// 读 activeRepo。
func (ws *workspace) historyView() {
	tk := appTokens()
	if ws.activeRepo == "" {
		ui.DynamicOn(func() bool {
			ws.projects.rev.Get()
			return ws.scanningSig.Get()
		}, func(scanning bool) {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(4)).Children(func() {
				switch {
				case scanning:
					// 扫描中只由顶栏刷新按钮呈现，内容区留空。
				case len(ws.repos) == 0:
					emptyState("没有仓库可查看", "")
				default:
					ui.DynamicOn(ws.rightCollapsedSig.Get, func(collapsed bool) {
						hint := "在右侧选择一个项目"
						if collapsed {
							hint = "右上角展开项目栏后选择一个项目"
						}
						emptyState("没有仓库可查看", hint)
					})
				}
			})
		})
		return
	}

	// 首次加载由 ws.view 根部的 Watch（mainTabSig + activeRepoSig）统一触发。

	// 占「剩余高度」用 Fill（坑 14 族）：页面已是外层 Split 的整格高度，
	// 再由内层 Split 分列表与详情；父级不是顶栏之下的 Column，不再叠加。
	ui.Split(ws.hist.splitSig, func() {
		// 左列：搜索 + 固定表头 + 列表
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			// 工具行：搜索 + merge 开关。左右 ScrollbarGutter 与下方表头/列表
			// 的对称内边距对齐（右侧同段兼作覆盖式滚动条槽），搜索框 Grow 吃掉
			// 剩余宽度，过滤开关钉在行尾；上下各 6 呼吸空隙，与表头不贴死
			ui.Row().Style(s.Width(s.Fill), s.Height(44), s.Padding(func() s.Edges { return s.Pad(6, tk.ScrollbarGutter(), 6, tk.ScrollbarGutter()) }), s.Gap(10), s.Align(s.Center)).Children(func() {
				query := ui.NewSignal(ws.hist.query)
				search := ui.SearchField(query).Placeholder("搜索标题 / 作者 / hash").
					OnChange(func() {
						ws.hist.query = query.Peek()
						// 新搜索词允许重新尝试全量加载（上次失败后不永久卡住）
						ws.hist.allTried = false
						// 用户改了过滤条件：待复位的选中作废，别在过滤结果里蹦回来
						ws.hist.restore = ""
						ws.refilterCommits()
						bumpSig(&ws.hist.rev)
						ws.ensureHistoryLoaded()
					})
				search.Style(s.Grow(1)).Key("commit-search").Label("搜索提交")
				// 结果计数/搜索中文案占固定槽位（空时留白）：出现/消失只改
				// 文本，不让后面的合并提交开关横向跳动。
				ui.Text(func() string {
					ws.hist.rev.Get()
					switch {
					case ws.hist.allLoading:
						return "搜索中…"
					case ws.hist.query != "":
						return fmt.Sprintf("%d 条", len(ws.hist.commits))
					}
					return ""
				}).Style(s.Width(64), s.NoShrink(true), s.FontSize(tk.FontXS), s.TextColor(tk.Muted), s.SingleLine(true), s.Overflow(s.ClipX), s.TextAlign(s.End))
				// 合并提交默认勾选=展示；取消勾选即隐藏合并提交。Checkbox 在
				// 构建时翻转布尔，前后比对触发过滤
				merge := ui.NewSignal(ws.hist.showMerges)
				ui.Checkbox(merge, "合并提交").Tooltip("显示合并提交")
				ui.Watch(merge.Get, func(v, _ bool) {
					if v == ws.hist.showMerges {
						return
					}
					ws.hist.showMerges = v
					ws.hist.restore = ""
					ws.refilterCommits()
					bumpSig(&ws.hist.rev)
				})
			})
			commitListHeader(tk)
			ui.Show(func() bool { return len(ws.hist.commitsSig.Get()) > 0 }, func() {
				lst := ui.List(ws.hist.commitsSig, func(c git.CommitRow) string { return c.Hash },
					func(c git.CommitRow, r ui.ListRow) {
						ws.commitRowView(r, c)
						r.Element().OnClick(func() {
							ws.hist.restore = ""
							ws.hist.selSig.Set(c.Hash)
						})
					}).Select(ws.hist.selSig).
					// 选中态用浅强调 tint（不是实心 Accent 铺满）：行内各列文字
					// 的自定义颜色在实心 Accent 上会失去对比（哈希同色不可见、
					// 作者/日期灰字糊成一片）；固定 tint 同时消除列表有无焦点
					// 的两种选中底色偏差。
					SelectionColor(tk.Accent.Alpha(0.12)).SelectionTextColor(tk.Text).
					RowLabel(func(c git.CommitRow) string { return c.ShortHash + " " + c.Subject }).
					Label("提交列表").
					EndReached(func(int) { ws.loadMoreCommits() })
				// List 两侧对称内边距让出滚动条轨道宽（右侧即条槽，左侧镜像），
				// 行与选区底色不落到条下，表格内容区左右边距一致
				lst.Style(s.Width(s.Fill), s.Grow(1), s.Padding(func() s.Edges { return s.Pad(0, tk.ScrollbarGutter()) })).Key("commit-list")
				// Watch 在视图重建时会以 prev="" 跑一次初始值；把创建时的
				// 选中键当作基线忽略，否则「加载详情 → bumpView → 重建 →
				// 再次加载」会自激成 effect 循环。
				initialSel := ws.hist.selSig.Peek()
				ui.Watch(ws.hist.selSig.Get, func(hash, prev string) {
					if hash == "" || (prev == "" && hash == initialSel) {
						return
					}
					for i := range ws.hist.commits {
						if ws.hist.commits[i].Hash == hash {
							ws.setHistSel(i)
							ws.hist.restore = ""
							ws.loadCommitDetail(ws.hist.commits[i])
							break
						}
					}
				})
			}, func() {
				ui.DynamicOn(ws.hist.rev.Get, func(int) {
					switch {
					case ws.hist.loading && ws.hist.commits == nil:
						emptyState("加载中…", "")
					case ws.hist.allLoading && len(ws.hist.commits) == 0:
						emptyState("搜索中…", "正在加载完整提交历史")
					case ws.hist.commits == nil || len(ws.hist.commits) == 0:
						if ws.hist.query != "" {
							emptyState("没有匹配的提交", "按标题 / 作者 / hash 过滤")
						} else {
							emptyState("没有提交", "")
						}
					}
				})
			})
		})
	}, func() {
		// 右侧：提交详情 + 逐文件补丁，从页面顶端占满高度
		ui.DynamicOn(ws.hist.detailRev.Get, func(int) {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				if ws.hist.sel < 0 || ws.hist.sel >= len(ws.hist.commits) {
					emptyState("提交详情", "从左侧选择一次提交查看补丁")
					return
				}
				row := ws.hist.commits[ws.hist.sel]
				ui.Row().Style(s.Width(s.Fill), s.Padding(8, 10), s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Column().Style(s.Grow(1), s.Gap(2)).Children(func() {
						// 提交主题是详情主信息：完整换行展示并带 tooltip；元信息行
						// 辅助说明允许省略，也带完整 tooltip。
						ui.Text(row.Subject).Style(s.FontSize(tk.FontLG), s.FontWeight(600)).Tooltip(row.Subject)
						meta := fmt.Sprintf("%s · %s · %s", row.ShortHash, row.Author, row.Date)
						ui.Text(meta).Style(s.FontSize(tk.FontXS), s.TextColor(tk.Muted), s.SingleLine(true), s.Overflow(s.ClipX)).Tooltip(meta)
					})
					// diff 布局控件：统一/分栏与主 diff 共用全局偏好；历史
					// 详情不提供 Markdown 源码/预览
					ws.historyContentModeSwitch()
				})
				ui.Divider()

				switch {
				case ws.hist.detailLoading:
					emptyState("加载中…", "")
				case ws.hist.detailText == "":
					emptyState("没有文件改动", "")
				case len(ws.hist.files) == 0:
					// 补丁里没有可显示的文本文件：二进制或纯属性变化
					emptyState("没有可显示的文本改动", "二进制文件或纯属性变化不带文本补丁")
				default:
					// 详情滚动条同样画在框右缘：容器两侧对称内边距让出轨道宽
					//（右侧同段即条槽），文件头与逐文件 diff 左右边距一致
					ui.ScrollView().TrackScroll(ws.hist.detailScroll).Style(s.Width(s.Fill), s.Grow(1), s.Padding(func() s.Edges { return s.Pad(0, tk.ScrollbarGutter()) })).Children(func() {
						ui.Column().Style(s.Width(s.Fill)).Children(func() {
							for i := range ws.hist.files {
								fp := &ws.hist.files[i]
								d := &ws.hist.diffs[i]
								ui.Row().Style(s.Width(s.Fill), s.Height(tk.RowH), s.Padding(0, 8), s.Gap(8), s.Align(s.Center), s.Background(tk.Surface)).Children(func() {
									ui.Text(commitFileName(*fp)).Style(s.Font(monoFont()), s.FontSize(tk.FontSM), s.FontWeight(600), s.Grow(1), s.SingleLine(true)).TruncateMiddle()
									if fp.Binary {
										ui.Text("二进制文件").Style(s.FontSize(tk.FontXS), s.TextColor(tk.Muted))
									}
								})
								if !fp.Binary {
									// 布局是全局偏好，渲染帧统一落值
									d.Layout = diffLayout(layoutMode(ws.diffPrefs().Layout))
									// DiffState.FitContent 让 diff 与行等高、由外层
									// ScrollView 滚动；叠加 Grow 会覆盖内容高度（beta.13
									// 实测小 diff 被撑到 3002，行下留白并传导给后续文件），
									// 不要加
									editor.DiffView(d).Style(s.Width(s.Fill))
								}
							}
						})
					})
				}
			})
		})
	}).Key("history-split").
		Style(s.Width(s.Fill), s.Height(s.Fill))
}

// commitListHeader 是提交列表的固定表头：不随列表滚动，列宽与行共用常量
// （信息列占满剩余宽度，作者/日期钉在行尾，与行保持列对齐）。
func commitListHeader(tk tokens) {
	// 与提交列表共用对称水平内边距：左右同宽（右侧同段即滚动条槽），
	// 表头与行内容同缩进、列保持对齐
	ui.Row().Style(s.Width(s.Fill), s.Height(22), s.Padding(func() s.Edges { return s.Pad(0, tk.ScrollbarGutter()) }), s.Gap(6), s.Align(s.Center), s.Background(tk.Surface)).Children(func() {
		ui.Text("提交").Style(s.FontSize(tk.FontXS), s.TextColor(tk.Muted), s.Width(commitHashW))
		ui.Text("提交信息").Style(s.FontSize(tk.FontXS), s.TextColor(tk.Muted), s.Grow(1))
		ui.Text("作者").Style(s.FontSize(tk.FontXS), s.TextColor(tk.Muted), s.Width(commitAuthorW))
		ui.Text("日期").Style(s.FontSize(tk.FontXS), s.TextColor(tk.Muted), s.Width(commitDateW))
	})
}

// commitRowView 渲染提交列表一行：短哈希、信息列（message+分支徽标合并，
// 占满哈希与作者之间的剩余宽度，超出省略号；hover 出完整 message 与全部分支）、
// 作者与日期钉在行尾。列宽与固定表头（commitListHeader）共用常量对齐。
func (ws *workspace) commitRowView(r ui.ListRow, row git.CommitRow) {
	c := ui.Current()
	tk := appTokens()
	// hover 提示层：完整 message（可换行）+ 全部分支；Tooltip 同时把这段
	// 文本挂到无障碍 Description
	tip := row.Subject
	if refs := commitRefs(row); len(refs) > 0 {
		tip += "\n" + strings.Join(refs, "  ")
	}
	// 水平方向由 List 的对称内边距统一承担（左/右同宽，右侧同段即滚动条槽）；
	// 行内只留垂直间距，内容与表头同缩进
	// 选中 tint 上弱化灰字对比不足，元信息改用正文色；层级仍由字号区分。
	metaSelected := func() bool { return r.Selected() }
	line := ui.Row().Style(s.Width(s.Fill), s.Padding(4, 0), s.Gap(6), s.Align(s.Center)).Tooltip(tip).Children(func() {
		ui.Text(row.ShortHash).Style(s.Font(monoFont()), s.FontSize(tk.FontSM), s.Width(commitHashW), s.SingleLine(true), s.Overflow(s.ClipX),
			s.TextColor(tk.Accent),
			s.When(metaSelected, s.TextColor(tk.AccentHover)))
		ui.Row().Style(s.Grow(1), s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.Text(row.Subject).Style(s.FontSize(tk.FontMD), s.SingleLine(true), s.Overflow(s.ClipX))
			shown := 0
			for _, ref := range commitRefs(row) {
				if shown >= 2 {
					break
				}
				badge(ref)
				shown++
			}
		})
		// 作者/日期钉在行尾：短 message 的空隙留在消息与作者之间（标准
		// git 列表布局），拖宽分隔条不会再把空白堆到行尾；列宽恒定，纵向对齐
		ui.Text(row.Author).Style(s.FontSize(tk.FontXS), s.Width(commitAuthorW), s.SingleLine(true), s.Overflow(s.ClipX),
			s.TextColor(tk.Muted), s.When(metaSelected, s.TextColor(tk.Text)))
		ui.Text(row.Date).Style(s.FontSize(tk.FontXS), s.Width(commitDateW), s.SingleLine(true), s.Overflow(s.ClipX),
			s.TextColor(tk.Muted), s.When(metaSelected, s.TextColor(tk.Text)))
	})
	line.ContextMenu(func(m *ui.Menu) {
		m.Item("复制 hash").OnClick(func() {
			c.WriteClipboard(row.Hash)
			notifyTransient(c, noticeIDCopy, "已复制")
		})
		// 合并提交不可 revert：置灰并说明原因，不依赖详情加载的旁路状态
		rev := m.Item("revert").Disabled(row.Merge)
		if row.Merge {
			rev.Tooltip("合并提交不可 revert")
		}
		rev.OnClick(func() { ws.askRevertCommit(row) })
	})
}

// commitRefs 解析提交的引用列表（去空白）。
func commitRefs(row git.CommitRow) []string {
	var out []string
	for _, ref := range strings.Split(row.Refs, ",") {
		if ref = strings.TrimSpace(ref); ref != "" {
			out = append(out, ref)
		}
	}
	return out
}
