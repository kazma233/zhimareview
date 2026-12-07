package main

import (
	"fmt"

	"github.com/egoist/mygo/ui"
	"zhimareview/internal/git"
)

// cardActionW 是卡片右侧动作列宽：fetch 与 pull 同宽，纵向排齐。
const cardActionW float32 = 52

// projectSidebarView 是右栏：项目卡（上）+ 文件树（下），跨工作区/历史页
// 常驻；上下分隔条可拖，卡片区与文件树各自滚动。
func (ws *workspace) projectSidebarView(c *ui.Context) {
	tk := appTokens(c)
	ws.projects.ensureStatuses(ws)
	ui.Column(c).Fill().Background(tk.Background).Children(func() {
		ws.projectHeaderView(c, tk)
		ui.SplitVertical(c.Key("project-cards-split"), &ws.projects.split,
			func() { ws.projectCardsView(c, tk) },
			func() { ws.fileTreeView(c, tk) }).
			FillWidth().Grow(1).
			SplitLimits(ui.SplitLimits{FirstMin: 80, SecondMin: 160})
	})
}

// projectHeaderView 是项目区头行：统计 + 全部 fetch。统计与 diff 面板同口径
// （panelStats：重扫保留上一版计数并标「刷新中…」）。全部 fetch 在单仓库
// 操作在途时禁用；运行中保持可点，点击只重开进度模态。
func (ws *workspace) projectHeaderView(c *ui.Context, tk tokens) {
	disabled := len(ws.repos) == 0 || ws.projects.anyBusy()
	stats := ws.panelStats(fmt.Sprintf("%d 个 · %d 处改动", len(ws.repos), len(ws.changes)))
	ui.Row(c).FillWidth().Height(30).
		Padding(tk.Space(1.5), tk.Space(3), 0, tk.Space(2.5)).
		Gap(tk.Space(1.5)).AlignItems(ui.Center).Children(func() {
		ui.Text(c, "项目").FontSize(tk.FontSM).FontWeight(600).TextColor(tk.Muted)
		ui.Text(c, stats).FontSize(tk.FontXS).TextColor(tk.Muted)
		ui.Spacer(c)
		btn := ui.Button(c, "全部 fetch").Height(24).Disabled(disabled)
		switch {
		case len(ws.repos) == 0:
			btn.Tooltip("没有仓库")
		case ws.projects.anyBusy():
			btn.Tooltip("有单仓库远程操作在途")
		default:
			btn.Tooltip("并发 fetch 所有仓库；运行中查看进度")
		}
		if btn.Clicked() {
			ws.fetchAllRepos()
		}
	})
}

// projectCardsView 是项目卡滚动区：卡片按仓库稳定顺序排列，独立滚动。
func (ws *workspace) projectCardsView(c *ui.Context, tk tokens) {
	ui.Scroll(c.Key("project-cards")).TrackScroll(&ws.projects.scroll).Fill().Children(func() {
		ui.Column(c).FillWidth().
			Padding(tk.Space(1.5), tk.Space(2.5), tk.Space(1.5), tk.Space(2.5)).
			Gap(tk.Space(1.5)).Children(func() {
			if len(ws.repos) == 0 {
				label := "没有找到 git 仓库"
				if ws.scanning {
					label = "扫描中…"
				}
				ui.Text(c, label).FontSize(tk.FontSM).TextColor(tk.Muted).Padding(2, 2)
				return
			}
			for i := range ws.repos {
				ws.projectCardView(c, tk, &ws.repos[i])
			}
		})
	})
}

// projectCardView 渲染一张仓库卡：左侧选中区（名称 + 分支/领先落后/改动数），
// 右侧一列动作（fetch 在上、pull 在下）。当前项目用卡面底色区分；选中区与
// 动作按钮并列，动作不能被包进按钮里（辅助技术与点击归属都会失真）。
func (ws *workspace) projectCardView(c *ui.Context, tk tokens, repo *git.Repo) {
	p := &ws.projects
	name := p.cardName(repo)
	active := repo.Path == ws.activeRepo
	bv := p.branchView(repo.Path)
	ov := p.opView(ws, tk, repo.Path)
	globalBusy := p.anyBusy() || ws.fetchAll.running

	card := ui.Row(c).FillWidth().Height(58).Radius(tk.RowRadius).
		Padding(tk.Space(1.5), tk.Space(2), tk.Space(1.5), tk.Space(2.5)).
		Gap(tk.Space(2)).AlignItems(ui.Center).Tooltip(repo.Path)
	bg := tk.Surface
	if active {
		bg = tk.Accent.Alpha(0.10)
	}
	if card.Hovered() {
		// 当前项目标记底色不因悬停消失：hover 只在非当前卡上用 SurfaceHover
		if active {
			bg = tk.Accent.Alpha(0.18)
		} else {
			bg = tk.SurfaceHover
		}
	}
	card.Background(bg)

	card.Children(func() {
		selectArea := ui.ButtonBase(c).Key("project-card:" + repo.Path).
			Label("项目 " + name).Grow(1).Height(42)
		selectArea.Children(func() {
			ui.Column(c).FillWidth().Gap(2).Children(func() {
				ui.Row(c).FillWidth().Height(22).Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Text(c, name).FontSize(tk.FontMD).FontWeight(600).
						Grow(1).SingleLine().ClipX().Tooltip(repo.Path)
				})
				ui.Row(c).FillWidth().Height(16).Gap(4).AlignItems(ui.Center).Children(func() {
					branchText := ui.Text(c, bv.text).FontSize(tk.FontXS).
						TextColor(tk.Muted).Grow(1).SingleLine().ClipX()
					if bv.tip != "" {
						branchText.Tooltip(bv.tip)
					}
					// 操作徽标占用 upstream/跟踪计数的位置：批量结果会保留到
					// 下次操作，不能长期顶掉改动总数；track 仍在分支 tooltip 里
					if ov.label != "" {
						badge := ui.Text(c, ov.label).FontSize(tk.FontXS).TextColor(ov.color).
							Background(ov.color.Alpha(0.12)).Padding(1, 5).
							Radius(tk.BadgeRadius).Shrink(0)
						if ov.tip != "" {
							badge.Tooltip(ov.tip)
						}
					} else if bv.track != "" {
						color := tk.Muted
						if bv.gone {
							color = tk.StatusMod
						}
						ui.Text(c, bv.track).FontSize(tk.FontXS).TextColor(color).Shrink(0)
					}
					stat := p.stats[repo.Path]
					count := ui.Text(c, stat.label()).FontSize(tk.FontXS).TextColor(tk.Muted).Shrink(0)
					if tip := stat.breakdown(); tip != "" {
						count.Tooltip(tip)
					}
				})
			})
		})
		if selectArea.Clicked() {
			// 只换当前项目，不移动文件树
			ws.switchActiveRepo(repo.Path)
		}
		pullTip := "pull " + name
		if globalBusy {
			pullTip = "有远程操作在途"
		} else if bv.pullDisabled {
			pullTip = bv.tip
		}
		// 动作按钮上下摆放：卡片右侧一列，fetch 在上、pull 在下
		ui.Column(c).Gap(2).Shrink(0).Children(func() {
			ws.cardFetchButton(c, tk, repo, name, globalBusy)
			ws.cardPullButton(c, tk, repo, name, globalBusy || bv.pullDisabled, pullTip)
		})
	})

	if p.reveal && active {
		card.ScrollIntoView()
		p.reveal = false
	}
}

// cardFetchButton 是卡片上的 fetch 文字按钮。
func (ws *workspace) cardFetchButton(c *ui.Context, tk tokens, repo *git.Repo, name string, disabled bool) {
	btn := ui.ButtonBase(c).Key("project-fetch:"+repo.Path).
		Label("fetch "+name).Width(cardActionW).Height(22).PaddingX(6).Radius(4).
		Border(1, tk.Border).Background(tk.Background).Shrink(0).Disabled(disabled).
		Tooltip("fetch " + name)
	if btn.Hovered() && !disabled {
		btn.Background(tk.SurfaceHover)
	}
	color := tk.Text
	if disabled {
		color = tk.Muted.Alpha(0.4)
	}
	btn.Children(func() { ui.Text(c, "fetch").FontSize(tk.FontXS).TextColor(color) })
	if btn.Clicked() {
		ws.fetchRepo(repo.Path)
	}
}

// cardPullButton 是 pull 分裂按钮：主体快进 pull，caret 弹 --rebase。
// tip 说明禁用原因（无上游/上游已删除/有操作在途），悬停主体可见。
func (ws *workspace) cardPullButton(c *ui.Context, tk tokens, repo *git.Repo, name string, disabled bool, tip string) {
	ui.Row(c).Width(cardActionW).Border(1, tk.Border).Radius(4).Background(tk.Background).
		Gap(0).Shrink(0).Children(func() {
		main := ui.ButtonBase(c).Key("project-pull:" + repo.Path).
			Label("pull " + name).Grow(1).Height(20).PaddingX(4).Disabled(disabled).
			Tooltip(tip)
		if main.Hovered() && !disabled {
			main.Background(tk.SurfaceHover)
		}
		color := tk.Text
		if disabled {
			color = tk.Muted.Alpha(0.4)
		}
		main.Children(func() { ui.Text(c, "pull").FontSize(tk.FontXS).TextColor(color) })
		if main.Clicked() {
			ws.pullRepo(repo.Path, false)
		}
		ui.Box(c).Width(1).Height(12).Background(tk.Border).Shrink(0)
		caret := ui.ButtonBase(c).Key("project-pull-caret:" + repo.Path).
			Label("pull 变体 " + name).Width(14).Height(20).Disabled(disabled).
			Tooltip("--rebase：变基 pull；直接点 pull 只允许快进\n" + tip)
		if caret.Hovered() && !disabled {
			caret.Background(tk.SurfaceHover)
		}
		caret.Children(func() { ui.Text(c, "▾").FontSize(tk.FontXS).TextColor(tk.Muted) })
		caret.Menu(func(m *ui.Menu) {
			if m.Item("--rebase").Chosen() {
				ws.pullRepo(repo.Path, true)
			}
		})
	})
}

// fileTreeView 是右栏下半段：窄头行 + 原有工作区文件树。
func (ws *workspace) fileTreeView(c *ui.Context, tk tokens) {
	ui.Column(c).Fill().Background(tk.Background).Children(func() {
		ui.Row(c).FillWidth().Height(24).
			Padding(0, tk.Space(3), 0, tk.Space(2.5)).
			AlignItems(ui.Center).Children(func() {
			ui.Text(c, "文件").FontSize(tk.FontXS).FontWeight(600).TextColor(tk.Muted)
		})
		ui.Column(c).FillWidth().Grow(1).Children(func() {
			ws.renderDirPane(c)
		})
	})
}
