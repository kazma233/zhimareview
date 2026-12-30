package main

import (
	"context"
	"errors"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"zhimareview/internal/git"
)

func TestTaskSlotNextAndCancel(t *testing.T) {
	root, cancelRoot := context.WithCancel(context.Background())
	defer cancelRoot()
	var s taskSlot

	c1 := s.next(root)
	c2 := s.next(root)
	if !errors.Is(c1.Err(), context.Canceled) {
		t.Fatalf("first ctx err = %v, want context.Canceled after next", c1.Err())
	}
	if c2.Err() != nil {
		t.Fatal("second ctx should be live")
	}
	s.cancel()
	if !errors.Is(c2.Err(), context.Canceled) {
		t.Fatal("s.cancel should cancel current round ctx")
	}
	c3 := s.next(root)
	cancelRoot()
	if !errors.Is(c3.Err(), context.Canceled) {
		t.Fatal("child ctx must cancel when parent cancels")
	}
}

// ctx 取消后任务即使已排入主线程队列也不执行 apply（也不 bump 面板），避免
// 被取消的旧读把 context.Canceled 当失败弹窗或覆盖新状态；未取消的照常落地。
func TestLoadAsyncSkipsApplyAfterCancel(t *testing.T) {
	q := &testQueue{}
	ws := newWorkspace(nil)
	ws.post = q.post

	ctx1, cancel1 := context.WithCancel(context.Background())
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel1()
	defer cancel2()

	applied := 0
	loaded1 := make(chan struct{})
	loadAsync(ws, ctx1, func(context.Context) int {
		close(loaded1)
		return 1
	}, func(v int) { applied += v })
	<-loaded1
	cancel1()

	loadAsync(ws, ctx2, func(context.Context) int { return 2 }, func(v int) {
		applied += v
	})
	waitFor(t, func() bool { return q.pending() == 2 }, 2*time.Second, "loads not posted")

	// 取消前 load 内的 goroutine 若还在跑完前收到取消，apply 一律不执行：
	// 这里再验证「load 跑完后才取消」的同路径丢弃（两阶段分界仍遵守 ctx）。
	q.drain()
	if applied != 2 {
		t.Fatalf("applied = %d, want only non-cancelled task's 2", applied)
	}

	// headless（post == nil）取消时同样跳过 apply 与 bumpPanes。
	headless := newWorkspace(nil)
	ctx3, cancel3 := context.WithCancel(context.Background())
	cancel3()
	ranApply := false
	loadAsync(headless, ctx3, func(context.Context) string {
		cancel3() // load 内被取消（如下游命令因取消提前退出）
		return "canceled"
	}, func(string) { ranApply = true })
	if ranApply {
		t.Fatal("headless loadAsync ran apply after ctx cancelled")
	}
}

// 重扫取消在途增量采集并复位采集在途标记，采集结果不会在新扫描之后乱序落地。
func TestRescanCancelsInFlightCollect(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	gitInit(t, root)

	q := &testQueue{}
	ws := newWorkspace(nil)
	ws.post = q.post
	ws.setMode("work")
	ws.root = root

	staleCtx := ws.collectSlot.next(ws.rootTaskContext())
	ws.collectInFlight = true

	ws.rescan(root)
	if !errors.Is(staleCtx.Err(), context.Canceled) {
		t.Fatalf("collect ctx err = %v, want canceled by rescan", staleCtx.Err())
	}
	if ws.collectInFlight {
		t.Fatal("collectInFlight not reset by rescan")
	}
	if !ws.scanning {
		t.Fatal("rescan should be scanning")
	}
	waitFor(t, func() bool { return q.pending() >= 1 }, 5*time.Second, "scan load not posted")
	q.drain()
	if ws.scanning {
		t.Fatal("scan still marked scanning after result landed")
	}

	// 旧根切走/退回选择态：在途扫描被取消且扫描标记复位。
	ctxA := ws.scanSlot.next(ws.rootTaskContext())
	ws.setScanning(true)
	ws.setMode("pick")
	if !errors.Is(ctxA.Err(), context.Canceled) || ws.scanning {
		t.Fatalf("setMode(pick) should cancel scan (err=%v scanning=%v)", ctxA.Err(), ws.scanning)
	}
}

// 换仓库/使历史失效取消在途列表、重读与详情请求；详情换选只取消详情不动列表。
func TestHistorySlotsCancelOnRepoOrSelectionChange(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	gitInit(t, root)

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	ws.activeRepo = root

	listCtx := ws.histListSlot.next(ws.rootTaskContext())
	reloadCtx := ws.histReloadSlot.next(ws.rootTaskContext())
	detailCtx := ws.histDetailSlot.next(ws.rootTaskContext())

	// 新选中一行详情：旧详情 ctx 取消，列表/重读 ctx 不受影响。
	nextDetailCtx := ws.histDetailSlot.next(ws.rootTaskContext())
	if !errors.Is(detailCtx.Err(), context.Canceled) {
		t.Fatalf("previous detail ctx err = %v, want canceled", detailCtx.Err())
	}
	if listCtx.Err() != nil || reloadCtx.Err() != nil || nextDetailCtx.Err() != nil {
		t.Fatal("detail change must not cancel list or reload ctx")
	}

	// clearDetail 在列表筛选/分页应用里会取消当前详情槽：用不触发详情落地的顺序验证
	// invalidateCommits 对三个槽位都取消。
	listCtx = ws.histListSlot.next(ws.rootTaskContext())
	reloadCtx = ws.histReloadSlot.next(ws.rootTaskContext())
	detailCtx = ws.histDetailSlot.next(ws.rootTaskContext())
	ws.invalidateCommits()
	for name, ctx := range map[string]context.Context{"list": listCtx, "reload": reloadCtx, "detail": detailCtx} {
		if !errors.Is(ctx.Err(), context.Canceled) {
			t.Errorf("%s ctx err = %v, want canceled by invalidateCommits", name, ctx.Err())
		}
	}
}

// 主区会话切换/关闭取消上一轮在途读；最新一轮未被取消时正常落地显示。
func TestContentSlotCancelOnOpenAndClose(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	write(t, filepath.Join(root, "a.txt"), "alpha\n")
	write(t, filepath.Join(root, "b.txt"), "beta\n")

	q := &testQueue{}
	ws := newWorkspace(nil)
	ws.post = q.post
	ws.setMode("work")
	ws.root = root

	ws.openFileAt(root+"/a.txt", 0)
	ws.openFileAt(root+"/b.txt", 0)
	waitFor(t, func() bool { return q.pending() >= 2 }, 2*time.Second, "file loads not posted")
	q.drain()
	// A 的读取已被 B 取消：即使 A 的后台读跑完也不落地，主区只呈现 B。
	if ws.dirs.file == nil || ws.dirs.file.abs != root+"/b.txt" || ws.dirs.file.loading {
		t.Fatalf("file view after B lands = %+v, want loaded b.txt", ws.dirs.file)
	}

	// diff 会话打开取消只读文件加载，closeDiff 取消在途 diff 读取并复位 loading。
	ws.openDiffFromDirAt(git.Change{RepoPath: root, Path: "b.txt", Section: "unstaged", Code: "M"}, 0)
	ws.closeDiff()
	if ws.diffv.loading || ws.diffv.open != nil {
		t.Fatalf("closeDiff left state dirty: loading=%v open=%v", ws.diffv.loading, ws.diffv.open)
	}
	waitFor(t, func() bool { return q.pending() >= 1 }, 2*time.Second, "diff load not posted")
	q.drain()
	if ws.diffv.open != nil || ws.diffv.loading {
		t.Fatalf("cancelled diff load landed after closeDiff: open=%+v loading=%v", ws.diffv.open, ws.diffv.loading)
	}
}

// workspace.shutdown 取消根任务 ctx 及其下所有子任务；而显式用 Background 的
// 写操作收尾（如 op 已落盘）在 shutdown 后仍然执行。
func TestShutdownCancelsRootTasksButNotWrites(t *testing.T) {
	ws := newWorkspace(nil)
	rootCtx := ws.rootTaskContext()
	readCtx, cancelRead := context.WithCancel(rootCtx)
	defer cancelRead()

	ws.shutdown()
	if !errors.Is(rootCtx.Err(), context.Canceled) || !errors.Is(readCtx.Err(), context.Canceled) {
		t.Fatalf("shutdown did not cancel root/child task ctx: root=%v child=%v", rootCtx.Err(), readCtx.Err())
	}

	q := &testQueue{}
	ws2 := newWorkspace(nil)
	ws2.post = q.post
	var finished atomic.Int32
	loadAsync(ws2, context.Background(), func(context.Context) int {
		return 1
	}, func(v int) { finished.Add(int32(v)) })
	ws2.shutdown()
	waitFor(t, func() bool { return q.pending() == 1 }, 2*time.Second, "write task not posted")
	q.drain()
	if finished.Load() != 1 {
		t.Fatalf("write-style Background task apply ran %d times after shutdown, want 1", finished.Load())
	}
}

// panic 任务在结果投递后、主线程消费前被取消时，错误弹窗也不落地；
// 取消与关闭态统一由 ctx 判定，不在后台 goroutine 读 ws.closed。
func TestLoadAsyncPanicSkippedAfterCancelBeforeLanding(t *testing.T) {
	q := &testQueue{}
	ws := newWorkspace(nil)
	ws.post = q.post

	ctx, cancel := context.WithCancel(ws.rootTaskContext())
	loadAsync(ws, ctx, func(context.Context) int {
		panic("boom after start")
	}, func(int) {
		t.Error("apply must not run when load panics")
	})
	waitFor(t, func() bool { return q.pending() == 1 }, 2*time.Second, "panic error not posted")
	cancel()
	q.drain()
	if ws.err != nil || ws.errOpen {
		t.Fatalf("cancelled panic task opened error dialog: err=%+v open=%v", ws.err, ws.errOpen)
	}
}

// loadCaught 的后台 panic 分支不得读取主线程写的 ws.closed（-race 下旧实现报 data race）。
func TestLoadCaughtPanicDoesNotRaceClosedFlag(t *testing.T) {
	q := &testQueue{}
	ws := newWorkspace(nil)
	ws.post = q.post

	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 200; i++ {
			loadAsync(ws, context.Background(), func(context.Context) int {
				panic("concurrent panic")
			}, func(int) {})
		}
	}()
	for i := 0; i < 200; i++ {
		ws.closed = i%2 == 0
	}
	<-done
	ws.closed = false
	waitFor(t, func() bool { return q.pending() > 0 }, 2*time.Second, "no panic posted")
	q.drain()
}

// setActiveRepo 变更仓库时必须连带取消历史任务并复位全部在途标记、清掉旧列表；
// 否则 ctx 取消跳过 apply 后 loading 会永久悬挂。
func TestSetActiveRepoCancelsHistoryAndResetsLoading(t *testing.T) {
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.activeRepo = "repo-a"
	ws.hist.loading = true
	ws.hist.allLoading = true
	ws.hist.fetching = true
	ws.hist.detailLoading = true
	ws.hist.all = []git.CommitRow{{Hash: "a1", Subject: "from A"}}
	ws.hist.commits = []git.CommitRow{{Hash: "a1", Subject: "from A"}}

	listCtx := ws.histListSlot.next(ws.rootTaskContext())
	reloadCtx := ws.histReloadSlot.next(ws.rootTaskContext())
	detailCtx := ws.histDetailSlot.next(ws.rootTaskContext())

	ws.setActiveRepo("repo-b")

	for name, c := range map[string]context.Context{"list": listCtx, "reload": reloadCtx, "detail": detailCtx} {
		if !errors.Is(c.Err(), context.Canceled) {
			t.Errorf("%s ctx err = %v, want canceled by setActiveRepo", name, c.Err())
		}
	}
	if ws.hist.loading || ws.hist.allLoading || ws.hist.fetching || ws.hist.detailLoading {
		t.Fatalf("in-flight flags stuck after setActiveRepo: loading=%v allLoading=%v fetching=%v detailLoading=%v",
			ws.hist.loading, ws.hist.allLoading, ws.hist.fetching, ws.hist.detailLoading)
	}
	if len(ws.hist.all) != 0 || len(ws.hist.commits) != 0 {
		t.Fatalf("stale history rows kept after repo switch: all=%d commits=%d", len(ws.hist.all), len(ws.hist.commits))
	}
}

// 换根（enterLocalRoot）清空 activeRepo 时同步清掉旧仓库历史与在途标记。
func TestEnterLocalRootResetsStaleHistoryLoading(t *testing.T) {
	rootB := filepath.ToSlash(t.TempDir())
	ws := newWorkspace(nil)
	t.Cleanup(ws.shutdown)
	ws.setMode("work")
	ws.root = rootB
	ws.activeRepo = "old-repo"
	ws.hist.loading = true
	ws.hist.commits = []git.CommitRow{{Hash: "h1", Subject: "old repo commit"}}

	ws.enterLocalRoot(rootB)
	if ws.hist.loading || len(ws.hist.commits) != 0 {
		t.Fatalf("enterLocalRoot left stale history state: loading=%v commits=%d", ws.hist.loading, len(ws.hist.commits))
	}
}

// 历史页 switchActiveRepo 一次只发起一轮新仓库列表读取：setActiveRepo 先失效旧状态，
// Watch 触发的 ensureHistoryLoaded 与手动兜底不重复发任务、不先启动再取消。
func TestSwitchActiveRepoQueuesSingleHistoryLoad(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	repoA := root + "/a"
	repoB := root + "/b"
	gitInit(t, repoA)
	gitInit(t, repoB)
	write(t, repoB+"/extra.txt", "second\n")
	gitRun(t, repoB, "add", "extra.txt")
	gitRun(t, repoB, "commit", "-m", "second commit in B")

	ws := newWorkspace(nil)
	t.Cleanup(ws.shutdown)
	ws.setMode("work")
	ws.root = root
	ws.setMainTab(1)
	tt := newWorkspaceTester(t, ws, 1180, 800)
	ws.setActiveRepo(repoA)
	if len(ws.hist.commits) == 0 {
		t.Fatal("repo A history not loaded initially")
	}

	q := &testQueue{}
	ws.post = q.post
	ws.switchActiveRepo(repoB)
	waitFor(t, func() bool { return q.pending() >= 1 }, 2*time.Second, "repo B history load not posted")
	if got := q.pending(); got != 1 {
		t.Fatalf("queued history loads for one repo switch = %d, want 1", got)
	}
	q.drain()
	if ws.hist.loading {
		t.Fatal("hist.loading stuck after repo B load landed")
	}
	if len(ws.hist.commits) != 2 || ws.hist.commits[0].Subject != "second commit in B" {
		t.Fatalf("history rows after switch = %+v, want repo B's two commits", ws.hist.commits)
	}
	// 后续帧刷新不再触发 Watch 补发重复加载。
	tt.Frame()
	if got := q.pending(); got != 0 {
		t.Fatalf("extra history loads queued on later frame = %d, want 0", got)
	}
}

// 搜索 ctx 挂在 taskRoot 下：shutdown 取消根任务后，已投递在途队列的搜索结果不再落地。
func TestShutdownCancelsInFlightSearchApply(t *testing.T) {
	repo := filepath.ToSlash(t.TempDir())
	gitInit(t, repo)

	q := &testQueue{}
	ws := newWorkspace(nil)
	ws.post = q.post
	ws.repos = []git.Repo{{Path: repo}}

	ws.runNameSearch("base")
	ws.shutdown()
	waitFor(t, func() bool { return q.pending() >= 1 }, 5*time.Second, "search load not posted")
	q.drain()
	if len(ws.search.hits) != 0 {
		t.Fatalf("search results applied after shutdown: hits=%d", len(ws.search.hits))
	}
}
