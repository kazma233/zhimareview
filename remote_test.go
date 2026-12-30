package main

import (
	"errors"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"zhimareview/internal/git"
)

// fetchAllFixture 建三个仓库：正常、无 remote（不报错）、坏 remote。
func fetchAllFixture(t *testing.T) ([]git.Repo, string) {
	t.Helper()
	_, work := cloneWithRemote(t)
	plain := filepath.ToSlash(t.TempDir()) + "/plain"
	gitInit(t, plain)
	bad := filepath.ToSlash(t.TempDir()) + "/bad"
	gitInit(t, bad)
	gitRun(t, bad, "remote", "add", "origin", bad+"/missing.git")
	return []git.Repo{
		{Path: work, Name: "work", Rel: "work"},
		{Path: plain, Name: "plain", Rel: "plain"},
		{Path: bad, Name: "bad", Rel: "bad"},
	}, work
}

// 有主线程队列时按仓库流式回推进度：每个仓库 start/done 各投递一次，
// 最终再以 FetchRepos 的结果校准整张进度表。
func TestFetchAllStreamsProgress(t *testing.T) {
	repos, work := fetchAllFixture(t)
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = work
	ws.repos = repos
	ws.activeRepo = work

	q := &testQueue{}
	var posts atomic.Int32
	ws.post = func(f func()) {
		posts.Add(1)
		q.post(f)
	}

	ws.fetchAllRepos()
	waitFor(t, func() bool {
		q.drain()
		return !ws.fetchAll.running
	}, 5*time.Second, "fetch progress not applied")
	q.drain()

	failedItems := 0
	for _, it := range ws.fetchAll.items {
		switch it.state {
		case fetchFailed:
			failedItems++
		case fetchOK:
		default:
			t.Fatalf("fetch item not settled: %+v", it)
		}
	}
	if failedItems != 1 {
		t.Fatalf("failed items = %d, want 1 (all %d settled)", failedItems, len(repos))
	}
	// 每个仓库 start+done 各一次，外加最终结果投递（reloadCommits 还会投递，
	// 只作下限断言）
	if got, want := posts.Load(), int32(2*len(repos)+1); got < want {
		t.Errorf("posts = %d, want at least %d (streaming progress not wired)", got, want)
	}
}

// 全部 fetch 运行中不重入、不启动第二轮：调用直接返回，进度保持不变。
func TestFetchAllWhileRunningIsNoop(t *testing.T) {
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = "/root"
	repos := []git.Repo{{Path: "/root/a", Name: "a", Rel: "a"}}
	ws.repos = repos
	ws.fetchAll.start(repos)
	ws.fetchAll.items[0].state = fetchOK

	ws.fetchAllRepos()

	if !ws.fetchAll.running {
		t.Fatal("running flag cleared unexpectedly")
	}
	if len(ws.fetchAll.items) != 1 || ws.fetchAll.items[0].state != fetchOK {
		t.Fatalf("running fetch was reset: %+v", ws.fetchAll)
	}
}

// 全部 fetch：并发拉取、失败落到各仓库 opErr（项目名右侧图标 hover），
// 不弹模态也不弹错误弹窗；历史照常失效重载。
func TestFetchAllReposAggregatesErrors(t *testing.T) {
	repos, work := fetchAllFixture(t)
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = filepath.ToSlash(t.TempDir())
	ws.repos = repos
	ws.activeRepo = work
	ws.setMainTab(1)
	ws.loadCommits()

	ws.fetchAllRepos()
	if ws.fetchAll.running {
		t.Error("fetchAll.running must be cleared after completion")
	}
	failedItems := 0
	for _, it := range ws.fetchAll.items {
		if it.state == fetchFailed {
			failedItems++
		}
	}
	if failedItems != 1 {
		t.Errorf("failed items = %d, want 1", failedItems)
	}
	if ws.err != nil || ws.errOpen {
		t.Fatalf("fetch failures must not open error dialog: err=%+v open=%v", ws.err, ws.errOpen)
	}
	if len(ws.hist.commits) == 0 {
		t.Error("commits must be reloaded after fetch all")
	}
	bad := repos[2].Path
	if got := ws.projects.opErr[bad]; !strings.Contains(got, "fetch 失败") || !strings.Contains(got, "missing.git") {
		t.Errorf("bad repo opErr = %q, want fetch failure with git error", got)
	}
	if got := ws.repoOpError(bad); !strings.Contains(got, "missing.git") {
		t.Errorf("repoOpError(bad) = %q, want git error", got)
	}
	for _, r := range repos[:2] {
		if got := ws.projects.opErr[r.Path]; got != "" {
			t.Errorf("ok repo %s opErr = %q, want empty (no 完成/成功提示)", r.Path, got)
		}
	}
	if it := ws.fetchAll.items[2]; it.state != fetchFailed || !strings.Contains(it.err, "missing.git") {
		t.Errorf("bad item = %+v, want failed with git error", it)
	}

	// 不在历史页时全部 fetch 也要让历史失效，进入页面时重新加载
	ws.setMainTab(0)
	ws.hist.all = []git.CommitRow{{Hash: "stale"}}
	ws.fetchAllRepos()
	if ws.hist.all != nil {
		t.Error("fetch all off the history tab must invalidate commits")
	}
}

// 进度状态机：开始/完成/重复回调/最终校准（零值面板起步，bump 的惰性
// rev 建立在此路径上）。
func TestFetchAllPaneTracksProgress(t *testing.T) {
	repos := []git.Repo{{Path: "/a", Name: "a"}, {Path: "/b", Name: "b"}}
	var f fetchAllPane
	f.start(repos)
	if !f.running || len(f.items) != 2 || f.items[0].state != fetchWaiting || f.items[1].state != fetchWaiting {
		t.Fatalf("start = %+v, want running with two waiting items", f)
	}
	f.markStart("/a")
	if f.items[0].state != fetchRunning {
		t.Fatalf("state after start = %v, want running", f.items[0].state)
	}
	f.markDone(git.FetchResult{Repo: repos[0]})
	if f.items[0].state != fetchOK || f.items[1].state != fetchWaiting {
		t.Fatalf("after done = %+v, want a ok and b still waiting", f)
	}
	f.markDone(git.FetchResult{Repo: repos[0]}) // 迟到/重复回调
	if f.items[0].state != fetchOK {
		t.Fatalf("duplicate callback changed item 0: %+v", f.items[0])
	}
	f.applyResults([]git.FetchResult{
		{Repo: repos[0]},
		{Repo: repos[1], Err: errors.New("boom")},
	})
	if f.running {
		t.Fatalf("applyResults = %+v, want finished", f)
	}
	if f.items[0].state != fetchOK || f.items[1].state != fetchFailed || f.items[1].err != "boom" {
		t.Fatalf("applyResults items = %+v, want a ok / b failed", f.items)
	}
}

// 全部 fetch 失败：不弹模态；失败只记录在对应仓库 opErr，成功后清掉旧失败。
func TestFetchAllFailureStaysInOpErr(t *testing.T) {
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = "/root"
	repos := []git.Repo{{Path: "/root/a", Name: "a", Rel: "a"}}
	ws.repos = repos

	ws.fetchAll.start(repos)
	ws.applyFetchAll("/root", []git.FetchResult{{Repo: repos[0], Err: errors.New("boom")}})
	if ws.errOpen || ws.err != nil {
		t.Fatalf("hidden check: err=%+v open=%v, want no dialog", ws.err, ws.errOpen)
	}
	if got := ws.repoOpError("/root/a"); !strings.Contains(got, "boom") {
		t.Fatalf("repoOpError = %q, want fetch failure", got)
	}

	ws.projects.beginFetchAll()
	ws.fetchAll.start(repos)
	ws.applyFetchAll("/root", []git.FetchResult{{Repo: repos[0]}})
	if got := ws.repoOpError("/root/a"); got != "" {
		t.Fatalf("success after failure: repoOpError = %q, want cleared", got)
	}
}

// 全部 fetch 的状态反馈落在各项目卡的 fetch 按钮：批量运行中全部禁用转圈、
// 头部「全部 fetch」禁用、无模态/无「完成」提示；失败只在项目名右侧出现
// 错误图标，hover 显示完整错误。
func TestProjectCardsFetchAllSpinsButtonsAndErrorIcon(t *testing.T) {
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = "D:/repos"
	repos := []git.Repo{
		{Path: "D:/repos/a", Name: "a", Rel: "a"},
		{Path: "D:/repos/b", Name: "b", Rel: "b"},
	}
	ws.repos = repos
	ws.activeRepo = repos[0].Path
	ws.rebuildDerived()

	// 模拟批量在途：两张卡的 fetch 按钮禁用转圈
	ws.projects.beginFetchAll()
	ws.fetchAll.start(repos)
	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	tt.Frame()
	if info, ok := tt.AccessNamed("全部 fetch"); !ok || !info.Disabled {
		t.Fatalf("全部 fetch = %+v ok=%v, want disabled while running", info, ok)
	}
	fa, _ := tt.AccessNamed("fetch a")
	fb, _ := tt.AccessNamed("fetch b")
	if !buttonSpins(t, tt, fa.Bounds) || !buttonSpins(t, tt, fb.Bounds) {
		t.Fatalf("card fetch buttons not spinning during fetch all: a=%+v b=%+v", fa.Bounds, fb.Bounds)
	}
	for _, name := range []string{"fetch a", "fetch b", "pull a", "pull b"} {
		if info, ok := tt.AccessNamed(name); !ok || !info.Disabled {
			t.Errorf("%q = %+v ok=%v, want disabled while fetch all runs", name, info, ok)
		}
	}
	if tt.HasText("fetch 中…") || tt.HasText("等待中") || tt.HasText("完成") || tt.HasText("失败") {
		t.Errorf("batch fetch texts = %q, want no status badge/文案", tt.Texts())
	}

	// 结束：a 成功（无完成提示）、b 失败（项目名右侧错误图标 + hover 正文）
	ws.applyFetchAll("D:/repos", []git.FetchResult{
		{Repo: repos[0]},
		{Repo: repos[1], Err: errors.New("fatal: bad remote")},
	})
	tt.Frame()
	tt.Frame()
	fa, _ = tt.AccessNamed("fetch a")
	tt.Advance(150 * time.Millisecond)
	before := imageBytes(tt.Image(), fa.Bounds)
	tt.Advance(150 * time.Millisecond)
	if string(before) != string(imageBytes(tt.Image(), fa.Bounds)) {
		t.Fatalf("card fetch button still spinning after fetch all")
	}
	for _, name := range []string{"fetch a", "fetch b", "全部 fetch"} {
		if info, ok := tt.AccessNamed(name); !ok || info.Disabled {
			t.Errorf("%q = %+v ok=%v, want enabled after fetch all", name, info, ok)
		}
	}
	if tt.HasText("完成") || tt.HasText("失败") || tt.HasText("fetch 中…") {
		t.Errorf("after fetch all texts = %q, want no status badges/提示", tt.Texts())
	}
	icon, ok := tt.AccessNamed("项目 b")
	if !ok || !strings.Contains(icon.Description, "fatal: bad remote") {
		t.Fatalf("project b description = %q, want failure text", icon.Description)
	}
	if !rectHasColor(tt, ui.Rect{X: icon.Bounds.X, Y: icon.Bounds.Y, W: icon.Bounds.W, H: 22}, [3]uint8{0xdc, 0x26, 0x26}) {
		t.Fatalf("failure icon not painted next to project b name")
	}
	okCard, _ := tt.AccessNamed("项目 a")
	if strings.Contains(okCard.Description, "fatal") {
		t.Fatalf("successful project a got failure description: %q", okCard.Description)
	}
}
