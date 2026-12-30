package main

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"zhimareview/internal/git"
)

// cardActionW 是卡片右侧动作列宽：fetch 与 pull 同宽，纵向排齐。
const cardActionW float32 = 52

// 项目卡选中/普通两种固定外观共享驻留样式（s.Of 包级定义一次）。
var (
	projectCardActiveFace = s.Of(
		s.Background(s.Palette.Accent.Alpha(0.10)),
		s.Hover(s.Background(s.Palette.Accent.Alpha(0.18))),
		s.BorderColor(s.Palette.Accent.Alpha(0.55)),
	)
	projectCardNormalFace = s.Of(
		s.Background(s.Palette.Surface),
		s.Hover(s.Background(s.Palette.SurfaceHover)),
		s.BorderColor(s.Transparent),
	)
)

// projectSidebarView 是右栏：只有项目卡，跨工作区/历史页常驻；外层
// Split.Collapsed 与顶栏按钮控制显示隐藏，收起时整块不挂载（见 workView）。
func (ws *workspace) projectSidebarView() {
	tk := appTokens()
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(tk.Background)).Children(func() {
		ui.DynamicOn(ws.projects.rev.Get, func(int) { ws.projectHeaderView(tk) })
		ui.Column().Style(s.Width(s.Fill), s.Grow(1)).Children(func() {
			ws.projectCardsView(tk)
		})
	})
}

// projectHeaderView 是项目区头行：统计 + 全部 fetch。全部 fetch 在单仓库
// 操作在途或批量 fetch 运行中禁用；进度反馈落在各项目卡的 fetch 按钮。
func (ws *workspace) projectHeaderView(tk tokens) {
	disabled := func() bool {
		ws.projects.rev.Get()
		ws.fetchAll.rev.Get()
		return len(ws.repos) == 0 || ws.projects.anyBusy() || ws.fetchAll.running
	}
	ui.Row().Style(s.Width(s.Fill), s.Height(30), s.Padding(func() s.Edges { return s.Pad(tk.Space(1.5)(), tk.ScrollbarGutter(), 0, tk.ScrollbarGutter()) }), s.Gap(tk.Space(1.5)), s.Align(s.Center)).Children(func() {
		ui.Text("项目").Style(s.FontSize(tk.FontSM), s.FontWeight(600), s.TextColor(tk.Muted))
		ui.Text(func() string {
			// 扫描开始/结束只 bump 面板 rev；项目区统计随项目卡 rev 重算。
			ws.projects.rev.Get()
			return fmt.Sprintf("%d 个 · %d 个变更", len(ws.repos), len(ws.changes))
		}).Style(s.FontSize(tk.FontXS), s.TextColor(tk.Muted))
		ui.Spacer()
		btn := ui.Button("全部 fetch").Style(s.Height(24), s.Disabled(s.Opacity(0.5))).AccessDisabled(disabled).
			Tooltip(func() string {
				disabled()
				switch {
				case len(ws.repos) == 0:
					return "没有仓库"
				case ws.fetchAll.running:
					return "全部 fetch 进行中"
				case ws.projects.anyBusy():
					return "有单仓库远程操作在途"
				default:
					return "并发 fetch 所有仓库"
				}
			})
		btn.OnClick(func() {
			if disabled() {
				return
			}
			ws.fetchAllRepos()
		})
	})
}

// projectCardsView 是项目卡滚动区：卡片按仓库稳定顺序排列，独立滚动。
// DynamicOn 只按仓库结构重建卡片；状态/忙碌/统计/当前项目在卡片内用绑定
// 跟随 projects.rev，避免每次内容变化都重造整列卡片（框架 remake 诊断）。
func (ws *workspace) projectCardsView(tk tokens) {
	ui.Watch(ws.projects.rev.Get, func(int, int) {
		ws.projects.ensureStatuses(ws)
	})
	ui.DynamicOn(ws.projects.structureRev.Get, func(int) {
		ws.projectCardsBody(tk)
	})
}

func (ws *workspace) projectCardsBody(tk tokens) {
	// 滚动容器两侧对称内边距让出滚动条轨道宽：右侧同一段即条槽，左侧
	// 镜像同宽；内层列只留垂直间距，卡片左右缘各自距容器边 gutter 等宽
	ui.ScrollView().Key("project-cards").TrackScroll(ws.projects.scroll).Style(s.Width(s.Fill), s.Grow(1), s.Padding(func() s.Edges { return s.Pad(0, tk.ScrollbarGutter()) })).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(func() s.Edges { return s.Pad(tk.Space(1.5)(), 0, tk.Space(1.5)(), 0) }), s.Gap(tk.Space(1.5))).Children(func() {
			if len(ws.repos) == 0 {
				// 扫描中只由顶栏刷新按钮呈现，卡片区留空。
				ui.Show(func() bool {
					return !ws.scanningSig.Get()
				}, func() {
					ui.Text("没有找到 git 仓库").Style(s.FontSize(tk.FontSM), s.TextColor(tk.Muted), s.Padding(2, 2))
				})
				return
			}
			for i := range ws.repos {
				ws.projectCardView(tk, &ws.repos[i])
			}
		})
	})
}

// projectCardView 渲染一张仓库卡：左侧选中区（名称 + 分支/领先落后/改动数），
// 右侧一列动作（fetch 在上、pull 在下）。当前项目用卡面底色区分；选中区与
// 动作按钮并列，动作不能被包进按钮里（辅助技术与点击归属都会失真）。
func (ws *workspace) projectCardView(tk tokens, repo *git.Repo) {
	p := &ws.projects
	path := repo.Path
	name := p.cardName(repo)
	// 所有卡片内容的绑定都读这两个信号：项目卡状态与批量 fetch 进度。
	// 结构（仓库集合/顺序/展示名）由 projectCardsView 的 structureRev 决定。
	changed := func() {
		p.rev.Get()
		ws.fetchAll.rev.Get()
	}
	branch := func() branchView {
		changed()
		return p.branchView(path)
	}
	busy := func() bool {
		changed()
		return p.anyBusy() || ws.fetchAll.running
	}
	// 单仓库操作：对应按钮（fetch/pull）禁用转圈；全部 fetch 进行中每张卡
	// 的 fetch 按钮都禁用转圈（不再有「fetch 中…/完成」文字徽标）。
	fetchSpin := func() bool {
		changed()
		return p.busy[path] == "fetch" || ws.fetchAll.running
	}
	pullSpin := func() bool {
		changed()
		return p.busy[path] == "pull"
	}
	pullTip := func() string {
		changed()
		b := p.branchView(path)
		if busy() {
			return "有远程操作在途"
		}
		if b.pullDisabled {
			return b.tip
		}
		return "pull " + name
	}
	// 卡面与悬停底色是两种固定观感：普通态走共享样式包，选中态用 s.When
	// 覆盖（只跟随条件一个绑定，不再每次刷新解码一整个 Attr）。
	active := func() bool {
		changed()
		return path == ws.activeRepo
	}
	card := ui.Row().Style(
		s.Width(s.Fill), s.Height(58), s.Radius(tk.RowRadius),
		s.BorderWidth(1),
		s.Padding(func() s.Edges { return s.Pad(tk.Space(1.5)(), tk.Space(2)(), tk.Space(1.5)(), tk.Space(2.5)()) }),
		s.Gap(tk.Space(2)), s.Align(s.Center),
		projectCardNormalFace,
		s.When(active, projectCardActiveFace),
	).Tooltip(path)

	card.Children(func() {
		selectArea := ui.ButtonBase().Key("project-card:"+path).
			Label("项目 "+name).Style(s.Grow(1), s.Height(42)).
			// 失败正文进入卡片选中区的 tooltip/无障碍描述（图标在按钮子树里
			// 不单独暴露给读屏）；无失败时仍是完整路径。
			Tooltip(func() string {
				changed()
				if msg := ws.repoOpError(path); msg != "" {
					return msg
				}
				return path
			})
		selectArea.Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Height(22), s.Gap(4), s.Align(s.Center)).Children(func() {
					ui.Text(name).Style(s.FontSize(tk.FontMD), s.FontWeight(600), s.Shrink(1), s.SingleLine(true), s.Overflow(s.ClipX),
						s.TextColor(tk.Text),
						s.When(active, s.TextColor(tk.Accent))).Tooltip(path)
					// 失败图标紧贴项目名右侧，hover 展示失败正文（fetch/pull 失败
					// 不再用第二行徽标或错误弹窗）。无失败时不占位。
					ui.DynamicOn(func() bool {
						changed()
						return ws.repoOpError(path) != ""
					}, func(failed bool) {
						if !failed {
							return
						}
						alert := ui.Icon(icAlert).Style(s.Width(14), s.Height(14), s.NoShrink(true), s.TextColor(tk.Danger)).
							Label("错误详情")
						alert.Tooltip(func() string {
							changed()
							return ws.repoOpError(path)
						})
					})
				})
				ui.Row().Style(s.Width(s.Fill), s.Height(16), s.Gap(4), s.Align(s.Center)).Children(func() {
					// 分支图标（lucide git-branch）紧跟分支名，颜色随分支态
					ui.Icon(icBranch).Style(s.Width(12), s.Height(12), s.NoShrink(true),
						s.TextColor(tk.Muted),
						s.When(func() bool { return branch().gone }, s.TextColor(tk.Danger))).AccessHidden(true)
					branchText := ui.Text(func() string { return branch().text }).
						Style(s.FontSize(tk.FontXS), s.Shrink(1), s.SingleLine(true), s.Overflow(s.ClipX),
							s.TextColor(tk.Muted),
							s.When(func() bool { return branch().gone }, s.TextColor(tk.Danger)))
					branchText.Tooltip(func() string { return branch().tip })
					ui.Text(func() string { return branch().track }).
						Style(s.FontSize(tk.FontXS), s.TextColor(tk.Muted), s.NoShrink(true)).
						Hidden(func() bool { return branch().track == "" })
					count := ui.Text(func() string {
						changed()
						return p.stats[path].label()
					}).Style(s.FontSize(tk.FontXS), s.TextColor(tk.Muted), s.NoShrink(true))
					count.Tooltip(func() string {
						changed()
						return p.stats[path].breakdown()
					})
				})
			})
		})
		selectArea.OnClick(func() {
			// 只换当前项目，不移动文件树
			ws.switchActiveRepo(path)
		})
		// 动作按钮上下摆放：卡片右侧一列，fetch 在上、pull 在下
		ui.Column().Style(s.Gap(2), s.NoShrink(true)).Children(func() {
			ws.cardFetchButton(tk, repo, name, busy, fetchSpin)
			ws.cardPullButton(tk, repo, name, func() bool {
				changed()
				return busy() || p.branchView(path).pullDisabled
			}, pullSpin, pullTip)
		})
	})

	if p.reveal && path == ws.activeRepo {
		card.ScrollIntoView(ui.ScrollIntoViewOptions{})
		p.reveal = false
	}
}

// cardFetchButton 是卡片上的 fetch 文字按钮：单仓库 fetch 或全部 fetch
// 进行期间禁用并只显示 spinner（忙碌文案不进布局，按钮宽度不变）。
func (ws *workspace) cardFetchButton(tk tokens, repo *git.Repo, name string, disabled, spinning func() bool) {
	btn := ui.ButtonBase().Label("fetch "+name).Disabled(disabled).
		Style(s.Width(cardActionW), s.Height(22), s.Padding(0, 6), s.Radius(tk.BadgeRadius), s.BorderWidth(1), s.BorderColor(tk.Border), s.Background(tk.Background), s.NoShrink(true), s.Hover(s.Background(tk.SurfaceHover))).
		Key("project-fetch:" + repo.Path).
		Tooltip("fetch " + name)
	btn.Children(func() {
		ui.DynamicOn(func() bool { return spinning() }, func(on bool) {
			if on {
				ui.Spinner().Style(s.Width(12), s.Height(12), s.TextColor(tk.Muted))
				return
			}
			ui.Text("fetch").Style(s.FontSize(tk.FontXS), s.TextColor(tk.Text),
				s.When(disabled, s.TextColor(tk.Muted.Alpha(0.4))))
		})
	})
	btn.OnClick(func() {
		ws.fetchRepo(repo.Path)
	})
}

// cardPullButton 是 pull 分裂按钮：主体快进 pull，caret 弹 --rebase。
// 主体按钮在 pull 在途时禁用并显示 spinner；tip 说明禁用原因（无上游/
// 上游已删除/有操作在途），悬停主体可见。
// 分段、键盘焦点与无障碍语义归框架 SplitButton；这里只收窄尺寸以放进卡片。
func (ws *workspace) cardPullButton(tk tokens, repo *git.Repo, name string, disabled, spinning func() bool, tip func() string) {
	pull := ui.SplitButton("")
	pull.Group.Style(s.Width(cardActionW), s.Height(22), s.NoShrink(true), s.Radius(tk.BadgeRadius), s.Background(tk.Background), s.BorderColor(tk.Border),
		s.Disabled(s.Opacity(0.5))).
		AccessDisabled(disabled).Label("pull " + name + " 操作").
		Key("project-pull-group:" + repo.Path)
	pull.Button.Label("pull "+name).
		Style(s.Grow(1), s.Padding(0, 4), s.Gap(0), s.FontSize(tk.FontXS)).
		Key("project-pull:" + repo.Path).
		Tooltip(tip)
	pull.Button.Children(func() {
		ui.DynamicOn(func() bool { return spinning() }, func(on bool) {
			if on {
				ui.Spinner().Style(s.Width(12), s.Height(12), s.TextColor(tk.Muted))
				return
			}
			ui.Text("pull").Style(s.FontSize(tk.FontXS))
		})
	})
	pull.Button.OnClick(func() {
		if disabled() {
			return
		}
		ws.pullRepo(repo.Path, false)
	})
	pull.Arrow.Label("pull 变体 "+name).
		Style(s.Width(18), s.Padding(0)).
		Key("project-pull-caret:" + repo.Path).
		Tooltip(func() string { return "--rebase：变基 pull；直接点 pull 只允许快进\n" + tip() })
	pull.Arrow.Menu(func(m *ui.Menu) {
		m.Item("--rebase").OnClick(func() {
			if disabled() {
				return
			}
			ws.pullRepo(repo.Path, true)
		})
	})
}
