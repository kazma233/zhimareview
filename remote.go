package main

import (
	"context"
	"time"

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

// fetchRepoItem 是一个仓库的批量 fetch 进度与错误正文；错误在全部 fetch
// 结束时汇总到项目卡错误图标（hover 展示）。
type fetchRepoItem struct {
	repo  git.Repo
	state fetchState
	err   string
}

// fetchAllPane 是「全部 fetch」的批量状态：不走模态，进度反馈落在每张项目
// 卡的 fetch 按钮（全部 fetch 运行期间各卡 fetch 按钮禁用转圈）。唯一写点：
// remote.go 的 start/markStart/markDone/applyResults。
type fetchAllPane struct {
	rev     *ui.Signal[int]
	running bool
	// started 是本次批量 fetch 的开始时间（汇总日志耗时用）
	started time.Time
	items   []fetchRepoItem
}

// bump 让卡片/头部绑定刷新（零值起步时惰性建 rev）。
func (f *fetchAllPane) bump() {
	if f.rev == nil {
		f.rev = ui.NewSignal(0)
	}
	f.rev.Set(f.rev.Peek() + 1)
}

func (f *fetchAllPane) start(repos []git.Repo) {
	f.running = true
	f.started = time.Now()
	f.items = make([]fetchRepoItem, len(repos))
	for i, repo := range repos {
		f.items[i] = fetchRepoItem{repo: repo}
	}
	f.bump()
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
		}
		f.bump()
		return
	}
}

// applyResults 用最终结果校准整张结果表：进度回调可能因队列时序缺失，
// 完成时以 FetchRepos 的返回值作为权威结果。
func (f *fetchAllPane) applyResults(results []git.FetchResult) {
	for i := range f.items {
		f.items[i].state = fetchWaiting
		f.items[i].err = ""
	}
	for _, res := range results {
		f.markDone(res)
	}
	f.running = false
	f.bump()
}

// failedItemError 返回某个仓库在本轮批量 fetch 里的失败正文（运行中即时
// 显示图标用；结束后以 projects.opErr 为准）。
func (f *fetchAllPane) failedItemError(repo string) string {
	if !f.running {
		return ""
	}
	for i := range f.items {
		it := &f.items[i]
		if it.repo.Path == repo && it.state == fetchFailed && it.err != "" {
			return "fetch 失败：" + it.err
		}
	}
	return ""
}

// fetchAllRepos 是项目区头行「全部 fetch」：并发拉取工作区所有仓库的远程
// 引用，不走模态；每张项目卡的 fetch 按钮在整个批量进行期间禁用转圈，
// 失败仓库在结束后于项目名右侧显示错误图标（hover 展示正文）。
func (ws *workspace) fetchAllRepos() {
	if ws.fetchAll.running || ws.projects.anyBusy() || len(ws.repos) == 0 {
		return
	}
	root := ws.root
	repos := append([]git.Repo(nil), ws.repos...)
	ws.projects.beginFetchAll()
	ws.fetchAll.start(repos)
	// 在进入后台段之前捕获队列：load 闭包不得读取 workspace 状态
	post := ws.post
	loadAsync(ws, context.Background(), func(context.Context) []git.FetchResult {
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

// applyFetchAll 收尾全量 fetch：校准进度结果、把失败落到各仓库错误记录、
// 记录日志并让历史失效。失败不再弹错误弹窗（由项目名右侧图标 hover 展示）。
func (ws *workspace) applyFetchAll(root string, results []git.FetchResult) {
	if ws.root != root || ws.mode != "work" {
		ws.fetchAll.running = false
		bumpSig(&ws.projects.rev)
		return
	}
	ws.fetchAll.applyResults(results)
	ws.projects.applyFetchAllResults(results)
	// fetch 只改远程引用：全部仓库的 ahead/behind 都可能变化
	ws.loadRepoStatuses()

	failed := 0
	for _, r := range results {
		if r.Err != nil {
			failed++
		}
	}
	dur := int64(0)
	if !ws.fetchAll.started.IsZero() {
		dur = time.Since(ws.fetchAll.started).Milliseconds()
	}
	logInfo("remote", "fetch_all.done", "全部 fetch 完成",
		"total", len(results), "failed", failed, "duration_ms", dur)
	// 让历史失效：不在历史页时等进入页面重载，在页内则立即重读
	ws.reloadCommits()
}

// repoOpError 返回某仓库当前应展示的失败信息：优先单仓库操作记录，批量
// fetch 进行中则即时显示该仓库失败的批次项。无失败返回空串。
func (ws *workspace) repoOpError(repo string) string {
	if msg := ws.projects.opErr[repo]; msg != "" {
		return msg
	}
	return ws.fetchAll.failedItemError(repo)
}

// fetchRepo 拉取指定仓库的远程引用，成功后刷新其分支状态并重载历史
// （当前仓库时）。卡片上的操作目标显式跟仓库绑定，不改变 activeRepo。
func (ws *workspace) fetchRepo(repo string) {
	if repo == "" || ws.projects.anyBusy() || ws.fetchAll.running {
		return
	}
	root := ws.root
	ws.projects.beginOp(repo, "fetch")
	loadAsync(ws, context.Background(), func(context.Context) error { return git.FetchRepo(repo) },
		func(err error) { ws.applyRemoteOp(root, repo, "fetch", err) })
}

// pullRepo 拉取指定仓库；默认只允许快进，rebase 为真时变基。
func (ws *workspace) pullRepo(repo string, rebase bool) {
	if repo == "" || ws.projects.anyBusy() || ws.fetchAll.running {
		return
	}
	root := ws.root
	ws.projects.beginOp(repo, "pull")
	loadAsync(ws, context.Background(), func(context.Context) error { return git.PullRepo(repo, rebase) },
		func(err error) { ws.applyRemoteOp(root, repo, "pull", err) })
}

// applyRemoteOp 收尾远程操作：先落地在途标记与卡片失败状态（不依赖重扫），
// 失败另记 remote.op.fail；pull 无论成败都重扫工作区（冲突或变基中断也要
// 反映真实现场），fetch 不碰工作区。期间换了根目录或回选择态则跳过后续刷新。
func (ws *workspace) applyRemoteOp(root, repo, op string, err error) {
	// 失败留痕与在途标记先落地：卡片状态不依赖重扫是否完成
	ws.projects.finishOp(repo, op, err)
	if err != nil {
		logError("remote", "remote.op.fail", "远程操作失败",
			"op", op, "repo_id", applog.HashID(repo), "err_kind", errKind(err), "detail", redactForLog(err.Error()))
	}
	// 期间已换根或回选择态：结果作废
	if ws.root != root || ws.mode != "work" {
		return
	}
	finish := func() {
		// 重扫期间换了根目录/回选择态则不再落地
		if ws.root != root || ws.mode != "work" {
			return
		}
		if err == nil {
			logInfo("remote", "remote.op.done", "远程操作完成", "op", op, "repo_id", applog.HashID(repo))
		}
		// 失败信息已由 finishOp 落到项目名右侧图标（hover 展示），不弹模态。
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
