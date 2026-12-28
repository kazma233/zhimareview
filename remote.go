package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"zhimareview/internal/applog"
	"zhimareview/internal/git"
)

// fetchState 是「全部 fetch」里单个仓库的阶段。
type fetchState int

const (
	fetchWaiting fetchState = iota
	fetchRunning
	fetchOK
	fetchFailed
)

// fetchRepoItem 是一行仓库的进度：仓库身份、阶段与完整错误正文；errOpen
// 是该行的错误详情是否被用户手动展开（默认收起，失败只改行内状态标记与
// tooltip，不自动撑高列表）。
type fetchRepoItem struct {
	repo    git.Repo
	state   fetchState
	err     string
	errOpen bool
}

// fetchAllPane 是「全部 fetch」的进度模态状态：唯一写点是 remote.go 的
// start/markStart/markDone/applyResults。模态关掉不取消后台 fetch，
// 完成时再按模态是否仍打开决定错误落点。
type fetchAllPane struct {
	rev     *ui.Signal[int]
	openSig *ui.Signal[bool]
	open    bool
	running bool
	// started 是本次批量 fetch 的开始时间（汇总日志耗时用）
	started time.Time
	// run 是本次批量 fetch 的世代：同时开着的进度模态里点新一次 fetch 时
	// 靠它重建行集（行绑定挂在当前 run 上），进度更新本身不触发重建。
	run    int
	items  []fetchRepoItem
	done   int
	failed int
}

// bump 让进度模态按仓库级回调增量重建，不依赖整页重建。零值起步
// （测试直构）时惰性建 rev。
func (f *fetchAllPane) bump() {
	if f.rev == nil {
		f.rev = ui.NewSignal(0)
	}
	f.rev.Set(f.rev.Peek() + 1)
}

// start 重置为一次新的全量 fetch：打开模态，所有仓库先标为等待。
// setOpen 同步浮层开合信号；进度重建只动 rev，不重建对话框壳。
func (f *fetchAllPane) setOpen(open bool) {
	f.open = open
	if f.openSig != nil {
		f.openSig.Set(open)
	}
}

func (f *fetchAllPane) start(repos []git.Repo) {
	f.running = true
	f.started = time.Now()
	f.done = 0
	f.failed = 0
	f.items = make([]fetchRepoItem, len(repos))
	for i, repo := range repos {
		f.items[i] = fetchRepoItem{repo: repo}
	}
	f.run++
	f.bump()
	f.setOpen(true)
}

// markStart 把仓库从等待改为进行中；重复回调不覆盖已落地状态。
func (f *fetchAllPane) markStart(repoPath string) {
	for i := range f.items {
		if f.items[i].repo.Path == repoPath && f.items[i].state == fetchWaiting {
			f.items[i].state = fetchRunning
			f.bump()
			return
		}
	}
}

// markDone 落地单个仓库的结果；同一仓库只计一次，防止迟到回调重复计数。
func (f *fetchAllPane) markDone(res git.FetchResult) {
	for i := range f.items {
		it := &f.items[i]
		if it.repo.Path != res.Repo.Path {
			continue
		}
		if it.state == fetchOK || it.state == fetchFailed {
			return
		}
		it.state = fetchOK
		if res.Err != nil {
			it.state = fetchFailed
			it.err = res.Err.Error()
			it.errOpen = false
			f.failed++
		}
		f.done++
		f.bump()
		return
	}
}

// applyResults 用最终结果校准整张进度表：进度回调可能因队列时序缺失，
// 完成时以 FetchRepos 的返回值作为权威结果。
func (f *fetchAllPane) applyResults(results []git.FetchResult) {
	f.done = 0
	f.failed = 0
	for i := range f.items {
		f.items[i].state = fetchWaiting
		f.items[i].err = ""
		f.items[i].errOpen = false
	}
	for _, res := range results {
		f.markDone(res)
	}
	f.running = false
	f.bump()
}

// errorText 是失败仓库的完整错误（复制按钮用）。
func (f *fetchAllPane) errorText() string {
	var lines []string
	for i := range f.items {
		if f.items[i].state != fetchFailed {
			continue
		}
		lines = append(lines, fetchFailureLine(&f.items[i].repo, f.items[i].err))
	}
	return strings.Join(lines, "\n")
}

// fetchFailureLine 统一错误摘要的一行：仓库展示名 + 错误文本。
func fetchFailureLine(repo *git.Repo, errText string) string {
	return repoDisplayName(repo) + " — " + errText
}

// fetchAllRepos 是项目区头行「全部 fetch」：并发拉取工作区所有仓库的远程
// 引用，进度落进 fetchAll 模态，卡片同步显示逐仓库结果。失败按仓库聚合，
// 模态打开时不再另开错误弹窗。
func (ws *workspace) fetchAllRepos() {
	if ws.fetchAll.running {
		// 运行中再次点击 = 重新打开进度模态，不重复发起 fetch
		ws.fetchAll.setOpen(true)
		return
	}
	if ws.projects.anyBusy() || len(ws.repos) == 0 {
		return
	}
	root := ws.root
	repos := append([]git.Repo(nil), ws.repos...)
	// 新动作接管错误展示：旧错误弹窗让位，结果回来后再按成败覆盖
	ws.closeErr()
	ws.projects.beginFetchAll()
	ws.fetchAll.start(repos)
	// 在进入后台段之前捕获队列：load 闭包不得读取 workspace 状态
	post := ws.post
	loadAsync(ws, func() []git.FetchResult {
		// headless（无主线程队列）不流式回调，直接同步拿最终结果
		if post == nil {
			return git.FetchRepos(repos)
		}
		return git.FetchReposProgress(repos,
			func(repo git.Repo) {
				path := repo.Path
				post(func() { ws.fetchAll.markStart(path) })
			},
			func(res git.FetchResult) {
				result := res
				post(func() { ws.fetchAll.markDone(result) })
			})
	}, func(results []git.FetchResult) {
		ws.applyFetchAll(root, results)
	})
}

// applyFetchAll 收尾全量 fetch：校准进度、反馈错误并让历史失效。
// 模态仍在时错误留在模态里（recordErr 只留档不弹窗）；用户已把模态
// 关掉时回落到错误弹窗，避免失败静默。
func (ws *workspace) applyFetchAll(root string, results []git.FetchResult) {
	if ws.root != root || ws.mode != "work" {
		ws.fetchAll.running = false
		ws.fetchAll.setOpen(false)
		ws.projects.fetchAllResults = false
		return
	}
	wasOpen := ws.fetchAll.open
	ws.fetchAll.applyResults(results)
	// 卡片保留逐仓库结果；与单仓库操作共用一套展示
	ws.projects.fetchAllResults = true
	// fetch 只改远程引用：全部仓库的 ahead/behind 都可能变化
	ws.loadRepoStatuses()

	var failed []string
	for _, r := range results {
		if r.Err == nil {
			continue
		}
		failed = append(failed, fetchFailureLine(&r.Repo, firstLine(r.Err.Error())))
	}
	dur := int64(0)
	if !ws.fetchAll.started.IsZero() {
		dur = time.Since(ws.fetchAll.started).Milliseconds()
	}
	logInfo("remote", "fetch_all.done", "全部 fetch 完成",
		"total", len(results), "failed", len(failed), "duration_ms", dur)
	switch {
	case len(failed) == 0:
		ws.clearErr()
	default:
		title := fmt.Sprintf("fetch 失败 %d/%d", len(failed), len(results))
		body := strings.Join(failed, "\n")
		if len(failed) > 3 {
			body = strings.Join(failed[:3], "\n") + "\n等"
		}
		if wasOpen {
			ws.recordErr(title, body)
		} else {
			ws.setErr(title, body)
		}
	}
	// 让历史失效：不在历史页时等进入页面重载，在页内则立即重读
	ws.reloadCommits()
}

// fetchAllDialog 是「全部 fetch」的进度模态：总进度条 + 逐仓库状态。
// 模态壳只在打开时挂载一次；进度/完成状态通过绑定读取 fetchAll.rev，逐个
// 仓库开始/落地的回调不会重挂弹窗、不重播入场动画、不重置列表滚动。
// 失败仓库在行内显示「失败」徽标 + 完整错误 tooltip，点击行尾箭头才展开
// 完整错误正文（默认收起，不让某仓库失败把整张进度表顶高）。
func fetchAllDialog(ws *workspace) {
	c := ui.Current()
	f := &ws.fetchAll
	ui.DynamicOn(f.openSig.Get, func(isOpen bool) {
		if !isOpen {
			return
		}
		tk := appTokens()
		open := ui.NewSignal(true)
		ui.Watch(open.Get, func(v, _ bool) {
			if !v {
				f.setOpen(false)
			}
		})
		showDialog(open, dialogOptions{
			title: "全部 fetch",
			subtitleLive: func() string {
				f.rev.Get()
				return fetchAllSubtitle(f)
			},
			tone: tk.Text,
			body: func() {
				ui.DynamicOn(func() int { return f.run }, func(int) {
					bind := func() { f.rev.Get() }
					total := len(f.items)
					ui.Column().Style(style.Width(style.Fill), style.Gap(tk.Space(2))).Children(func() {
						ui.Row().Style(style.Width(style.Fill), style.Gap(tk.Space(2)), style.Align(style.Center)).Children(func() {
							ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.NoShrink(true),
								style.Dynamic(func() style.Attr {
									bind()
									color := tk.StatusAdd
									switch {
									case f.running:
										color = tk.Accent
									case f.failed > 0:
										color = tk.Danger
									}
									return style.Background(color)
								}))
							ui.Text(func() string {
								bind()
								return fmt.Sprintf("已处理 %d/%d", f.done, total)
							}).Style(style.FontSize(tk.FontSM), style.TextColor(tk.Muted))
							ui.Text(func() string {
								bind()
								if f.failed > 0 {
									return fmt.Sprintf("%d 个失败", f.failed)
								}
								return ""
							}).Style(style.FontSize(tk.FontSM), style.TextColor(tk.Danger))
							ui.Spacer()
							ui.Spinner().Style(style.TextColor(tk.Accent)).Hidden(func() bool {
								bind()
								return !f.running
							})
						})
						if total > 0 {
							ui.ProgressBar(func() float64 {
								bind()
								return float64(f.done) / float64(total)
							}).Style(style.Dynamic(func() style.Attr {
								bind()
								color := tk.StatusAdd
								switch {
								case f.running:
									color = tk.Accent
								case f.failed > 0:
									color = tk.Danger
								}
								return style.TextColor(color)
							}))
						}
						// 仓库多或错误展开后长时在框内滚动；卡片右侧内边距给覆盖式
						// 滚动条让位
						dialogCard("fetch-all-list", 340, func() {
							ui.Column().Style(style.Width(style.Fill), style.Gap(tk.Space(2.5))).Children(func() {
								for i := range f.items {
									fetchItemView(tk, f, &f.items[i])
								}
							})
						})
					})
				})
			},
			actions: func() {
				// 恢复只有失败时才出现的「复制错误」：主按钮在行尾右对齐，
				// 它的出现不会让右侧主按钮移位。
				ui.Show(func() bool {
					f.rev.Get()
					return f.failed > 0
				}, func() {
					ui.Button("复制错误").OnClick(func() {
						c.WriteClipboardThen(f.errorText(), func(err error) {
							if err != nil {
								notifyError("fetch:copy", "复制失败", err.Error())
							} else {
								notifyTransient(noticeIDCopy, "已复制 fetch 错误")
							}
						})
					})
				})
				ui.PrimaryButton("").Label("隐藏或关闭全部 fetch 进度").OnClick(func() { open.Set(false) }).Children(func() {
					ui.Text(func() string {
						f.rev.Get()
						if f.running {
							return "隐藏"
						}
						return "关闭"
					})
				})
			},
		})
	})
}

// fetchItemLabel 是单仓库进度状态文案。
func fetchItemLabel(state fetchState) string {
	switch state {
	case fetchRunning:
		return "fetch 中…"
	case fetchOK:
		return "完成"
	case fetchFailed:
		return "失败"
	default:
		return "等待中"
	}
}

// fetchItemColor 是单仓库进度状态色：运行中主色、完成绿、失败红。
func fetchItemColor(tk tokens, state fetchState) style.Color {
	switch state {
	case fetchRunning:
		return tk.Accent
	case fetchOK:
		return tk.StatusAdd
	case fetchFailed:
		return tk.Danger
	default:
		return tk.Muted
	}
}

// fetchAllSubtitle 是模态副标题：进行中说明并发规模，结束后收口成败。
func fetchAllSubtitle(f *fetchAllPane) string {
	switch {
	case f.running:
		return fmt.Sprintf("正在并发拉取 %d 个仓库…", len(f.items))
	case f.failed > 0:
		return fmt.Sprintf("拉取完成：%d 个仓库，%d 个失败", len(f.items), f.failed)
	default:
		return fmt.Sprintf("拉取完成：%d 个仓库", len(f.items))
	}
}

// fetchItemView 是一行仓库进度：状态徽标始终占位（等待中/进行中/完成/
// 失败），失败时徽标带完整错误 tooltip，行尾的展开按钮由用户手点才在行下
// 展开多行错误正文——状态变化只更新绑定，不改变行高。
func fetchItemView(tk tokens, f *fetchAllPane, it *fetchRepoItem) {
	bind := func() { f.rev.Get() }
	ui.Column().Style(style.Width(style.Fill), style.Gap(tk.Space(1.5))).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Gap(tk.Space(2)), style.Align(style.Center)).Children(func() {
			ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.NoShrink(true),
				style.Dynamic(func() style.Attr {
					bind()
					return style.Background(fetchItemColor(tk, it.state))
				}))
			ui.Text(repoDisplayName(&it.repo)).Style(style.Font(monoFont()), style.FontSize(tk.FontMD), style.Grow(1), style.SingleLine(true)).TruncateMiddle().Tooltip(it.repo.Path)
			ui.Text(func() string {
				bind()
				return fetchItemLabel(it.state)
			}).Style(style.FontSize(tk.FontXS), style.Padding(2, 7), style.Radius(tk.BadgeRadius), style.NoShrink(true),
				style.Dynamic(func() style.Attr {
					bind()
					color := fetchItemColor(tk, it.state)
					return style.Of(style.TextColor(color), style.Background(color.Alpha(0.12)))
				})).Tooltip(func() string {
				bind()
				if it.state == fetchFailed {
					return it.err
				}
				return ""
			})
			// 展开错误正文的箭头：槽位恒在（不可用时保留占位盒子），用户
			// 点开才出现正文；开合态变化只重建这个 20×20 小按钮。
			ui.DynamicOn(func() string {
				bind()
				if it.state != fetchFailed || it.err == "" {
					return "none"
				}
				if it.errOpen {
					return "open"
				}
				return "closed"
			}, func(arrow string) {
				if arrow == "none" {
					return
				}
				detail := ui.ButtonBase().Label("错误详情 "+repoDisplayName(&it.repo)).
					Style(style.Width(20), style.Height(20), style.Radius(tk.BadgeRadius), style.NoShrink(true),
						style.Hover(style.Background(tk.SurfaceHover)))
				detail.Children(func() {
					ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill)).Draw(func(p *ui.Painter, r ui.Rect) {
						color := tk.Muted
						if p.Hovered() {
							color = tk.Text
						}
						cx, cy, d := r.X+r.W/2, r.Y+r.H/2, float32(3.5)
						var path ui.Path
						if arrow == "open" {
							path.MoveTo(cx-d, cy+d/2).LineTo(cx, cy-d/2).LineTo(cx+d, cy+d/2)
						} else {
							path.MoveTo(cx-d, cy-d/2).LineTo(cx, cy+d/2).LineTo(cx+d, cy-d/2)
						}
						p.StrokePath(&path, 1.5, color)
					})
				})
				detail.OnClick(func() {
					it.errOpen = !it.errOpen
					f.bump()
				})
			})
		})
		ui.Show(func() bool {
			bind()
			return it.errOpen && it.err != ""
		}, func() {
			ui.Column().Style(style.Width(style.Fill), style.Padding(tk.Space(2), tk.Space(2.5)), style.Background(tk.Danger.Alpha(0.08)), style.BorderWidth(1), style.BorderColor(tk.Danger.Alpha(0.18)), style.Radius(tk.BadgeRadius), style.Gap(2)).Children(func() {
				dialogMonoLines(it.err, tk.FontXS, tk.Danger)
			})
		})
	})
}

// firstLine 取错误文本首行：git 的多行提示压成单行错误摘要。
func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// fetchRepo 拉取指定仓库的远程引用，成功后刷新其分支状态并重载历史
// （当前仓库时）。卡片上的操作目标显式跟仓库绑定，不改变 activeRepo。
func (ws *workspace) fetchRepo(repo string) {
	if repo == "" || ws.projects.anyBusy() || ws.fetchAll.running {
		return
	}
	root := ws.root
	ws.projects.beginOp(repo, "fetch")
	loadAsync(ws, func() error { return git.FetchRepo(repo) },
		func(err error) { ws.applyRemoteOp(root, repo, "fetch", err) })
}

// pullRepo 拉取指定仓库；默认只允许快进，rebase 为真时变基。
func (ws *workspace) pullRepo(repo string, rebase bool) {
	if repo == "" || ws.projects.anyBusy() || ws.fetchAll.running {
		return
	}
	root := ws.root
	ws.projects.beginOp(repo, "pull")
	loadAsync(ws, func() error { return git.PullRepo(repo, rebase) },
		func(err error) { ws.applyRemoteOp(root, repo, "pull", err) })
}

// applyRemoteOp 收尾远程操作：清除在途标记与卡片失败状态并反馈错误。
// pull 无论成败都重扫工作区（冲突或变基中断也要反映真实现场），错误在
// 重扫应用之后再落，避免 applyScanState 清空错误条把 pull 失败信息冲掉；
// fetch 不碰工作区。期间换了根目录或回选择态则跳过后续刷新。
func (ws *workspace) applyRemoteOp(root, repo, op string, err error) {
	// 失败留痕与在途标记先落地：卡片状态不依赖重扫是否完成
	ws.projects.finishOp(repo, err)
	// 期间已换根或回选择态：结果作废
	if ws.root != root || ws.mode != "work" {
		return
	}
	finish := func() {
		// 重扫期间换了根目录/回选择态则不再落地
		if ws.root != root || ws.mode != "work" {
			return
		}
		if err != nil {
			ws.setErr(op+" 失败", err.Error())
		} else {
			ws.clearErr()
			logInfo("remote", "remote.op.done", "远程操作完成", "op", op, "repo_id", applog.HashID(repo))
		}
		// fetch 更新远程引用、pull 更新 HEAD：都要刷新分支状态
		ws.loadRepoStatus(repo)
		if err == nil || op == "pull" {
			if ws.activeRepo == repo {
				ws.reloadCommits()
			}
		}
	}
	if op == "pull" {
		ws.rescanWith(root, finish)
		return
	}
	finish()
}
