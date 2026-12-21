package main

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"zhimareview/internal/git"
)

// cardActionW 是卡片右侧动作列宽：fetch 与 pull 同宽，纵向排齐。
const cardActionW float32 = 52

// projectSidebarView 是右栏：项目卡（上）+ 文件树（下），跨工作区/历史页
// 常驻；上下分隔条可拖，卡片区与文件树各自滚动。
func (ws *workspace) projectSidebarView() {
	tk := appTokens()
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(tk.Background)).Children(func() {
		ui.DynamicOn(ws.projects.rev.Get, func(int) { ws.projectHeaderView(tk) })
		ui.SplitVertical(ws.projects.splitSig,
			func() { ws.projectCardsView(tk) },
			func() { ws.fileTreeView(tk) }).
			Limits(ui.SplitLimits{FirstMin: 80, SecondMin: 160}).
			Key("project-cards-split").
			Style(s.Width(s.Fill), s.Grow(1))
	})
}

// projectHeaderView 是项目区头行：统计 + 全部 fetch。统计与 diff 面板同口径
// （panelStats：重扫保留上一版计数并标「刷新中…」）。全部 fetch 在单仓库
// 操作在途时禁用；运行中保持可点，点击只重开进度模态。
func (ws *workspace) projectHeaderView(tk tokens) {
	disabled := len(ws.repos) == 0 || ws.projects.anyBusy()
	stats := ws.panelStats(fmt.Sprintf("%d 个 · %d 处改动", len(ws.repos), len(ws.changes)))
	ui.Row().Style(s.Width(s.Fill), s.Height(30), s.Padding(tk.Space(1.5), tk.Space(3), 0, tk.Space(3)), s.Gap(tk.Space(1.5)), s.Align(s.Center)).Children(func() {
		ui.Text("项目").Style(s.FontSize(tk.FontSM), s.FontWeight(600), s.TextColor(tk.Muted))
		ui.Text(stats).Style(s.FontSize(tk.FontXS), s.TextColor(tk.Muted))
		ui.Spacer()
		btn := ui.Button("全部 fetch").Style(s.Height(24)).Disabled(disabled)
		switch {
		case len(ws.repos) == 0:
			btn.Tooltip("没有仓库")
		case ws.projects.anyBusy():
			btn.Tooltip("有单仓库远程操作在途")
		default:
			btn.Tooltip("并发 fetch 所有仓库；运行中查看进度")
		}
		btn.OnClick(func() {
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
	ui.ScrollView().Key("project-cards").TrackScroll(ws.projects.scroll).Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(0, tk.ScrollbarGutter)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(tk.Space(1.5), 0, tk.Space(1.5), 0), s.Gap(tk.Space(1.5))).Children(func() {
			if len(ws.repos) == 0 {
				label := "没有找到 git 仓库"
				if ws.scanning {
					label = "扫描中…"
				}
				ui.Text(label).Style(s.FontSize(tk.FontSM), s.TextColor(tk.Muted), s.Padding(2, 2))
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
	op := func() opView {
		changed()
		return p.opView(ws, tk, path)
	}
	busy := func() bool {
		changed()
		return p.anyBusy() || ws.fetchAll.running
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
	// 卡面与悬停底色是两种固定观感，Dynamic 只做切换，不每次重建 Attr。
	activeFace := s.Of(s.Background(tk.Accent.Alpha(0.10)), s.Hover(s.Background(tk.Accent.Alpha(0.18))))
	normalFace := s.Of(s.Background(tk.Surface), s.Hover(s.Background(tk.SurfaceHover)))
	card := ui.Row().Style(
		s.Width(s.Fill), s.Height(58), s.Radius(tk.RowRadius),
		s.Padding(tk.Space(1.5), tk.Space(2), tk.Space(1.5), tk.Space(2.5)),
		s.Gap(tk.Space(2)), s.Align(s.Center),
		s.Dynamic(func() s.Attr {
			changed()
			if path == ws.activeRepo {
				return activeFace
			}
			return normalFace
		}),
	).Tooltip(path)

	card.Children(func() {
		selectArea := ui.ButtonBase().Key("project-card:"+path).
			Label("项目 "+name).Style(s.Grow(1), s.Height(42))
		selectArea.Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Height(22), s.Gap(6), s.Align(s.Center)).Children(func() {
					ui.Text(name).Style(s.FontSize(tk.FontMD), s.FontWeight(600), s.Grow(1), s.SingleLine(true), s.Overflow(s.ClipX)).Tooltip(path)
				})
				ui.Row().Style(s.Width(s.Fill), s.Height(16), s.Gap(4), s.Align(s.Center)).Children(func() {
					branchText := ui.Text(func() string { return branch().text }).
						Style(s.FontSize(tk.FontXS), s.TextColor(tk.Muted), s.Grow(1), s.SingleLine(true), s.Overflow(s.ClipX))
					branchText.Tooltip(func() string { return branch().tip })
					// 操作徽标与跟踪计数占同一位置，用 Hidden 切换，不重建节点。
					badge := ui.Text(func() string { return op().label }).
						Style(
							s.FontSize(tk.FontXS), s.Padding(1, 5), s.Radius(tk.BadgeRadius), s.NoShrink(true),
							s.Dynamic(func() s.Attr {
								o := op()
								return s.Of(s.TextColor(o.color), s.Background(o.color.Alpha(0.12)))
							}),
						).
						Hidden(func() bool { return op().label == "" })
					badge.Tooltip(func() string { return op().tip })
					ui.Text(func() string { return branch().track }).
						Style(
							s.FontSize(tk.FontXS), s.NoShrink(true),
							s.Dynamic(func() s.Attr {
								if branch().gone {
									return s.TextColor(tk.StatusMod)
								}
								return s.TextColor(tk.Muted)
							}),
						).
						Hidden(func() bool {
							b := branch()
							return op().label != "" || b.track == ""
						})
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
			ws.cardFetchButton(tk, repo, name, busy)
			ws.cardPullButton(tk, repo, name, func() bool {
				changed()
				return busy() || p.branchView(path).pullDisabled
			}, pullTip)
		})
	})

	if p.reveal && path == ws.activeRepo {
		card.ScrollIntoView(ui.ScrollIntoViewOptions{})
		p.reveal = false
	}
}

// cardFetchButton 是卡片上的 fetch 文字按钮。
func (ws *workspace) cardFetchButton(tk tokens, repo *git.Repo, name string, disabled func() bool) {
	btn := ui.ButtonBase().Label("fetch "+name).Disabled(disabled).
		Style(s.Width(cardActionW), s.Height(22), s.Padding(0, 6), s.Radius(4), s.BorderWidth(1), s.BorderColor(tk.Border), s.Background(tk.Background), s.NoShrink(true), s.Hover(s.Background(tk.SurfaceHover))).
		Key("project-fetch:" + repo.Path).
		Tooltip("fetch " + name)
	btn.Children(func() {
		ui.Text("fetch").Style(s.FontSize(tk.FontXS), s.Dynamic(func() s.Attr {
			if disabled() {
				return s.TextColor(tk.Muted.Alpha(0.4))
			}
			return s.TextColor(tk.Text)
		}))
	})
	btn.OnClick(func() {
		ws.fetchRepo(repo.Path)
	})
}

// cardPullButton 是 pull 分裂按钮：主体快进 pull，caret 弹 --rebase。
// tip 说明禁用原因（无上游/上游已删除/有操作在途），悬停主体可见。
// 分段、键盘焦点与无障碍语义归框架 SplitButton；这里只收窄尺寸以放进卡片。
func (ws *workspace) cardPullButton(tk tokens, repo *git.Repo, name string, disabled func() bool, tip func() string) {
	pull := ui.SplitButton("pull")
	pull.Group.Style(s.Width(cardActionW), s.Height(22), s.NoShrink(true), s.Radius(4), s.Background(tk.Background), s.BorderColor(tk.Border)).
		Disabled(disabled).
		Key("project-pull-group:" + repo.Path)
	pull.Button.Label("pull "+name).
		Style(s.Grow(1), s.Padding(0, 4), s.FontSize(tk.FontXS)).
		Key("project-pull:" + repo.Path).
		Tooltip(tip)
	pull.Button.OnClick(func() {
		ws.pullRepo(repo.Path, false)
	})
	pull.Arrow.Label("pull 变体 "+name).
		Style(s.Width(18), s.Padding(0)).
		Key("project-pull-caret:" + repo.Path).
		Tooltip(func() string { return "--rebase：变基 pull；直接点 pull 只允许快进\n" + tip() })
	pull.Arrow.Menu(func(m *ui.Menu) {
		m.Item("--rebase").OnClick(func() { ws.pullRepo(repo.Path, true) })
	})
}

// fileTreeView 是右栏下半段：窄头行 + 原有工作区文件树。
func (ws *workspace) fileTreeView(tk tokens) {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(tk.Background)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(24), s.Padding(0, tk.Space(3), 0, tk.Space(3)), s.Align(s.Center)).Children(func() {
			ui.Text("文件").Style(s.FontSize(tk.FontXS), s.FontWeight(600), s.TextColor(tk.Muted))
		})
		ui.Column().Style(s.Width(s.Fill), s.Grow(1)).Children(func() {
			ws.renderDirPane()
		})
	})
}
