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
	ui.Row().Style(s.Width(s.Fill), s.Height(30), s.Padding(tk.Space(1.5), tk.Space(3), 0, tk.Space(2.5)), s.Gap(tk.Space(1.5)), s.Align(s.Center)).Children(func() {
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
func (ws *workspace) projectCardsView(tk tokens) {
	ui.DynamicOn(ws.projects.rev.Get, func(int) {
		// 扫描/切 tab 只标 statusStale 再 bump projects.rev；消费点放在
		// 这条重建绑定里，卡片体每次重画都会补读，过期状态不会没人处理。
		ws.projects.ensureStatuses(ws)
		ws.projectCardsBody(tk)
	})
}

func (ws *workspace) projectCardsBody(tk tokens) {
	ui.ScrollView().Key("project-cards").TrackScroll(ws.projects.scroll).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(tk.Space(1.5), tk.Space(2.5), tk.Space(1.5), tk.Space(2.5)), s.Gap(tk.Space(1.5))).Children(func() {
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
	name := p.cardName(repo)
	active := repo.Path == ws.activeRepo
	bv := p.branchView(repo.Path)
	ov := p.opView(ws, tk, repo.Path)
	globalBusy := p.anyBusy() || ws.fetchAll.running

	bg := tk.Surface
	hover := tk.SurfaceHover
	if active {
		bg = tk.Accent.Alpha(0.10)
		hover = tk.Accent.Alpha(0.18)
	}
	card := ui.Row().Style(s.Width(s.Fill), s.Height(58), s.Radius(tk.RowRadius), s.Padding(tk.Space(1.5), tk.Space(2), tk.Space(1.5), tk.Space(2.5)), s.Gap(tk.Space(2)), s.Align(s.Center), s.Background(bg), s.Hover(s.Background(hover))).Tooltip(repo.Path)

	card.Children(func() {
		selectArea := ui.ButtonBase().Key("project-card:"+repo.Path).
			Label("项目 "+name).Style(s.Grow(1), s.Height(42))
		selectArea.Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Height(22), s.Gap(6), s.Align(s.Center)).Children(func() {
					ui.Text(name).Style(s.FontSize(tk.FontMD), s.FontWeight(600), s.Grow(1), s.SingleLine(true), s.Overflow(s.ClipX)).Tooltip(repo.Path)
				})
				ui.Row().Style(s.Width(s.Fill), s.Height(16), s.Gap(4), s.Align(s.Center)).Children(func() {
					branchText := ui.Text(bv.text).Style(s.FontSize(tk.FontXS), s.TextColor(tk.Muted), s.Grow(1), s.SingleLine(true), s.Overflow(s.ClipX))
					if bv.tip != "" {
						branchText.Tooltip(bv.tip)
					}
					// 操作徽标占用 upstream/跟踪计数的位置：批量结果会保留到
					// 下次操作，不能长期顶掉改动总数；track 仍在分支 tooltip 里
					if ov.label != "" {
						badge := ui.Text(ov.label).Style(s.FontSize(tk.FontXS), s.TextColor(ov.color), s.Background(ov.color.Alpha(0.12)), s.Padding(1, 5), s.Radius(tk.BadgeRadius), s.NoShrink(true))
						if ov.tip != "" {
							badge.Tooltip(ov.tip)
						}
					} else if bv.track != "" {
						color := tk.Muted
						if bv.gone {
							color = tk.StatusMod
						}
						ui.Text(bv.track).Style(s.FontSize(tk.FontXS), s.TextColor(color), s.NoShrink(true))
					}
					stat := p.stats[repo.Path]
					count := ui.Text(stat.label()).Style(s.FontSize(tk.FontXS), s.TextColor(tk.Muted), s.NoShrink(true))
					if tip := stat.breakdown(); tip != "" {
						count.Tooltip(tip)
					}
				})
			})
		})
		selectArea.OnClick(func() {
			// 只换当前项目，不移动文件树
			ws.switchActiveRepo(repo.Path)
		})
		pullTip := "pull " + name
		if globalBusy {
			pullTip = "有远程操作在途"
		} else if bv.pullDisabled {
			pullTip = bv.tip
		}
		// 动作按钮上下摆放：卡片右侧一列，fetch 在上、pull 在下
		ui.Column().Style(s.Gap(2), s.NoShrink(true)).Children(func() {
			ws.cardFetchButton(tk, repo, name, globalBusy)
			ws.cardPullButton(tk, repo, name, globalBusy || bv.pullDisabled, pullTip)
		})
	})

	if p.reveal && active {
		card.ScrollIntoView(ui.ScrollIntoViewOptions{})
		p.reveal = false
	}
}

// cardFetchButton 是卡片上的 fetch 文字按钮。
func (ws *workspace) cardFetchButton(tk tokens, repo *git.Repo, name string, disabled bool) {
	btn := ui.ButtonBase().Label("fetch "+name).Disabled(disabled).
		Style(s.Width(cardActionW), s.Height(22), s.Padding(0, 6), s.Radius(4), s.BorderWidth(1), s.BorderColor(tk.Border), s.Background(tk.Background), s.NoShrink(true), s.Hover(s.Background(tk.SurfaceHover))).
		Key("project-fetch:" + repo.Path).
		Tooltip("fetch " + name)
	color := tk.Text
	if disabled {
		color = tk.Muted.Alpha(0.4)
	}
	btn.Children(func() {
		ui.Text("fetch").Style(s.FontSize(tk.FontXS), s.TextColor(color))
	})
	btn.OnClick(func() {
		ws.fetchRepo(repo.Path)
	})
}

// cardPullButton 是 pull 分裂按钮：主体快进 pull，caret 弹 --rebase。
// tip 说明禁用原因（无上游/上游已删除/有操作在途），悬停主体可见。
func (ws *workspace) cardPullButton(tk tokens, repo *git.Repo, name string, disabled bool, tip string) {
	ui.Row().Style(s.Width(cardActionW), s.BorderWidth(1), s.BorderColor(tk.Border), s.Radius(4), s.Background(tk.Background), s.Gap(0), s.NoShrink(true)).Children(func() {
		main := ui.ButtonBase().Label("pull "+name).Disabled(disabled).
			Style(s.Grow(1), s.Height(20), s.Padding(0, 4), s.Hover(s.Background(tk.SurfaceHover))).
			Key("project-pull:" + repo.Path).
			Tooltip(tip)
		color := tk.Text
		if disabled {
			color = tk.Muted.Alpha(0.4)
		}
		main.Children(func() {
			ui.Text("pull").Style(s.FontSize(tk.FontXS), s.TextColor(color))
		})
		main.OnClick(func() {
			ws.pullRepo(repo.Path, false)
		})
		ui.Box().Style(s.Width(1), s.Height(12), s.Background(tk.Border), s.NoShrink(true))
		caret := ui.ButtonBase().Label("pull 变体 "+name).Disabled(disabled).
			Style(s.Width(14), s.Height(20), s.Hover(s.Background(tk.SurfaceHover))).
			Key("project-pull-caret:" + repo.Path).
			Tooltip("--rebase：变基 pull；直接点 pull 只允许快进\n" + tip)
		caret.Children(func() {
			ui.Text("▾").Style(s.FontSize(tk.FontXS), s.TextColor(tk.Muted))
		})
		caret.Menu(func(m *ui.Menu) {
			m.Item("--rebase").OnClick(func() { ws.pullRepo(repo.Path, true) })
		})
	})
}

// fileTreeView 是右栏下半段：窄头行 + 原有工作区文件树。
func (ws *workspace) fileTreeView(tk tokens) {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(tk.Background)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(24), s.Padding(0, tk.Space(3), 0, tk.Space(2.5)), s.Align(s.Center)).Children(func() {
			ui.Text("文件").Style(s.FontSize(tk.FontXS), s.FontWeight(600), s.TextColor(tk.Muted))
		})
		ui.Column().Style(s.Width(s.Fill), s.Grow(1)).Children(func() {
			ws.renderDirPane()
		})
	})
}
