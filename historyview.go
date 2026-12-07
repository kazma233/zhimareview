package main

import (
	"strings"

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
func (ws *workspace) historyView(c *ui.Context) {
	tk := appTokens(c)
	if ws.activeRepo == "" {
		ui.Column(c).Fill().Center().Gap(4).Children(func() {
			switch {
			case ws.scanning:
				emptyState(c, "扫描中…", "")
			case len(ws.repos) == 0:
				emptyState(c, "没有仓库可查看", "")
			default:
				emptyState(c, "没有仓库可查看", "在右侧选择一个项目")
			}
		})
		return
	}
	// 历史未加载时触发一次（切换 tab 或切仓库后）；工作区页不会走到这里
	if ws.hist.all == nil && !ws.hist.loading {
		ws.loadCommits()
	}
	// 搜索需要完整历史：首次输入搜索词后一次性加载当前仓库全部提交，
	// 之后在本地过滤；失败由 allTried 阻止每帧重试
	if ws.hist.query != "" && !ws.hist.allLoaded && !ws.hist.allTried &&
		!ws.hist.allLoading && !ws.hist.loading {
		ws.loadAllCommits()
	}

	// 占「剩余高度」用 Fill（坑 14 族）：页面已是外层 Split 的整格高度，
	// 再由内层 Split 分列表与详情；父级不是顶栏之下的 Column，不再叠加。
	ui.Split(c.Key("history-split"), &ws.hist.split, func() {
		// 左列：搜索 + 固定表头 + 列表
		ui.Column(c).Fill().Children(func() {
			// 工具行：搜索 + merge 开关。搜索框 Grow 吃掉剩余宽度，
			// 过滤开关钉在行尾；上下各 6 呼吸空隙，与表头不贴死
			ui.Row(c).FillWidth().Height(44).Padding(6, 12, 6, 10).Gap(10).AlignItems(ui.Center).Children(func() {
				if ui.SearchField(c.Key("commit-search"), &ws.hist.query).
					Grow(1).
					Placeholder("搜索标题 / 作者 / hash").
					Label("搜索提交").
					Changed() {
					// 新搜索词允许重新尝试全量加载（上次失败后不永久卡住）
					ws.hist.allTried = false
					// 用户改了过滤条件：待复位的选中作废，别在过滤结果里蹦回来
					ws.hist.restore = ""
					ws.refilterCommits()
				}
				switch {
				case ws.hist.allLoading:
					ui.Text(c, "搜索中…").FontSize(tk.FontXS).TextColor(tk.Muted)
				case ws.hist.query != "":
					ui.Textf(c, "%d 条", len(ws.hist.commits)).FontSize(tk.FontXS).TextColor(tk.Muted)
				}
				// merge 默认勾选=展示；取消勾选即隐藏合并提交。Checkbox 在
				// 构建时翻转布尔，前后比对触发过滤
				prev := ws.hist.showMerges
				ui.Checkbox(c, &ws.hist.showMerges, "merge")
				if ws.hist.showMerges != prev {
					ws.hist.restore = ""
					ws.refilterCommits()
				}
			})
			commitListHeader(c, tk)
			switch {
			case ws.hist.loading && ws.hist.commits == nil:
				emptyState(c, "加载中…", "")
			case ws.hist.allLoading && len(ws.hist.commits) == 0:
				emptyState(c, "搜索中…", "正在加载完整提交历史")
			case ws.hist.commits == nil || len(ws.hist.commits) == 0:
				if ws.hist.query != "" {
					emptyState(c, "没有匹配的提交", "按标题 / 作者 / hash 过滤")
				} else {
					emptyState(c, "没有提交", "")
				}
			default:
				ws.hist.list.Selected = &ws.hist.sel
				n := len(ws.hist.commits)
				lst := ui.List(c, &ws.hist.list, n, func(i int) {
					// 虚拟化列表只构建可见行：末行被构建说明已滚到接近
					// 末尾，追加下一页（loadMoreCommits 自带防重入与完毕守卫）
					if i == n-1 {
						ws.loadMoreCommits()
					}
					ws.commitRowView(c, ws.hist.commits[i])
				}).FillWidth().Grow(1)
				if lst.Changed() && ws.hist.sel >= 0 && ws.hist.sel < n {
					// 用户自己改选了：待复位的旧选中作废
					ws.hist.restore = ""
					ws.loadCommitDetail(ws.hist.commits[ws.hist.sel])
				}
			}
		})
	}, func() {
		// 右侧：提交详情 + 逐文件补丁，从页面顶端占满高度
		ui.Column(c).Fill().Children(func() {
			if ws.hist.sel < 0 || ws.hist.sel >= len(ws.hist.commits) {
				ui.Column(c).Fill().Center().Gap(4).Children(func() {
					ui.Text(c, "提交详情").FontSize(tk.FontLG).FontWeight(600)
					ui.Text(c, "从左侧选择一次提交查看补丁").TextColor(tk.Muted).FontSize(tk.FontSM)
				})
				return
			}
			row := ws.hist.commits[ws.hist.sel]
			ui.Row(c).FillWidth().Padding(8, 10).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Column(c).Grow(1).Gap(2).Children(func() {
					// ClipX 放弃 min-content 地板（坑 14 族）：长标题收缩截断，
					// 不把右侧布局切换挤出 pane
					ui.Text(c, row.Subject).FontSize(tk.FontLG).FontWeight(600).SingleLine().ClipX()
					ui.Textf(c, "%s · %s · %s", row.ShortHash, row.Author, row.Date).FontSize(tk.FontXS).TextColor(tk.Muted).SingleLine().ClipX()
				})
				// 布局与主 diff 共用全局偏好：显式切换即落盘，所有视图生效
				ws.diffLayoutSwitch(c)
			})
			ui.Divider(c)

			switch {
			case ws.hist.detailLoading:
				emptyState(c, "加载中…", "")
			case ws.hist.detailText == "":
				emptyState(c, "没有文件改动", "")
			case len(ws.hist.files) == 0:
				// 补丁里没有可显示的文本文件：二进制或纯属性变化
				emptyState(c, "没有可显示的文本改动", "二进制文件或纯属性变化不带文本补丁")
			default:
				ui.Scroll(c).Fill().Children(func() {
					ui.Column(c).FillWidth().Children(func() {
						for i := range ws.hist.files {
							fp := &ws.hist.files[i]
							d := &ws.hist.diffs[i]
							ui.Row(c).FillWidth().Height(tk.RowH).PaddingX(8).Gap(8).AlignItems(ui.Center).
								Background(tk.Surface).Children(func() {
								ui.Text(c, commitFileName(*fp)).Font(monoFont()).FontSize(tk.FontSM).
									FontWeight(600).Grow(1).SingleLine().TruncateMiddle()
								if fp.Binary {
									ui.Text(c, "二进制文件").FontSize(tk.FontXS).TextColor(tk.Muted)
								}
							})
							if !fp.Binary {
								// 布局是全局偏好，渲染帧统一落值
								d.Layout = diffLayout(ws.diffPrefs().Layout)
								editor.DiffView(c, d).FillWidth()
							}
						}
					})
				})
			}
		})
	}).Fill()
}

// commitListHeader 是提交列表的固定表头：不随列表滚动，列宽与行共用常量
// （信息列占满剩余宽度，作者/日期钉在行尾，与行保持列对齐）。
func commitListHeader(c *ui.Context, tk tokens) {
	ui.Row(c).FillWidth().Height(22).PaddingX(8).Gap(6).AlignItems(ui.Center).
		Background(tk.Surface).Children(func() {
		ui.Text(c, "提交").FontSize(tk.FontXS).TextColor(tk.Muted).Width(commitHashW)
		ui.Text(c, "提交信息").FontSize(tk.FontXS).TextColor(tk.Muted).Grow(1)
		ui.Text(c, "作者").FontSize(tk.FontXS).TextColor(tk.Muted).Width(commitAuthorW)
		ui.Text(c, "日期").FontSize(tk.FontXS).TextColor(tk.Muted).Width(commitDateW)
	})
}

// commitRowView 渲染提交列表一行：短哈希、信息列（message+分支徽标合并，
// 占满哈希与作者之间的剩余宽度，超出省略号；hover 出完整 message 与全部分支）、
// 作者与日期钉在行尾。列宽与固定表头（commitListHeader）共用常量对齐。
func (ws *workspace) commitRowView(c *ui.Context, row git.CommitRow) {
	tk := appTokens(c)
	line := ui.Row(c).FillWidth().Padding(4, 8).Gap(6).AlignItems(ui.Center).Children(func() {
		ui.Text(c, row.ShortHash).Font(monoFont()).FontSize(tk.FontSM).TextColor(tk.Accent).
			Width(commitHashW).SingleLine().ClipX()
		msg := ui.Row(c).Grow(1).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, row.Subject).FontSize(tk.FontMD).SingleLine().ClipX()
			shown := 0
			for _, ref := range commitRefs(row) {
				if shown >= 2 {
					break
				}
				badge(c, ref)
				shown++
			}
		})
		// hover 提示层：完整 message（可换行）+ 全部分支；Tooltip 同时把这段
		// 文本挂到无障碍 Description
		tip := row.Subject
		if refs := commitRefs(row); len(refs) > 0 {
			tip += "\n" + strings.Join(refs, "  ")
		}
		msg.Tooltip(tip)
		// 作者/日期钉在行尾：短 message 的空隙留在消息与作者之间（标准
		// git 列表布局），拖宽分隔条不会再把空白堆到行尾；列宽恒定，纵向对齐
		ui.Text(c, row.Author).FontSize(tk.FontXS).TextColor(tk.Muted).
			Width(commitAuthorW).SingleLine().ClipX()
		ui.Text(c, row.Date).FontSize(tk.FontXS).TextColor(tk.Muted).
			Width(commitDateW).SingleLine().ClipX()
	})
	line.ContextMenu(func(m *ui.Menu) {
		if m.Item("复制 hash").Chosen() {
			c.WriteClipboard(row.Hash)
		}
		// 合并提交不可 revert：置灰并说明原因，不依赖详情加载的旁路状态
		rev := m.Item("revert").Disabled(row.Merge)
		if row.Merge {
			rev.Tooltip("合并提交不可 revert")
		}
		if rev.Chosen() {
			ws.revertCommit(row)
		}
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
