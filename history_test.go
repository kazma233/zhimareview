package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"zhimareview/internal/git"
)

// 提交历史补丁解析：真实 git show 补丁 → 官方 ParsePatch 逐文件拆分。
func TestCommitPatchParse(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	gitInit(t, root)
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "b.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"add", "."},
		{"commit", "-m", "two files"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	commits, err := git.LogCommits(root, 0, 0)
	if err != nil || len(commits) < 2 {
		t.Fatalf("LogCommits = %v, %v", commits, err)
	}
	patch, err := git.CommitPatch(root, commits[0].Hash)
	if err != nil {
		t.Fatal(err)
	}
	files, err := editor.ParsePatch(patch)
	if err != nil {
		t.Fatal(err)
	}
	// 两个新增文件各成一段，名字不带 a// b/ 前缀
	if len(files) != 2 || files[0].NewName != "a.txt" || files[1].NewName != "b.txt" {
		t.Fatalf("files = %+v, want a.txt then b.txt", files)
	}
	for i, fp := range files {
		if fp.Binary || len(fp.Hunks) == 0 {
			t.Errorf("files[%d] = %+v, want text patch with hunks", i, fp)
		}
	}
	// 逐文件 diff 视图状态：hunk 行号来自补丁，可据此落盘还原
	ws := newWorkspace(nil)
	ws.setCommitPatch(patch)
	if len(ws.hist.files) != 2 || len(ws.hist.diffs) != 2 {
		t.Fatalf("commit state = %d files %d diffs, want 2/2", len(ws.hist.files), len(ws.hist.diffs))
	}
	h := ws.hist.diffs[0].Hunks()
	if len(h) != 1 || h[0].OldStart != 0 || h[0].OldEnd != 0 || h[0].NewStart != 0 || h[0].NewEnd != 1 {
		t.Errorf("a.txt hunks = %+v, want one addition of line 1", h)
	}
}

// 项目卡 fetch：远程新提交只更新 origin/main，不进入当前分支的提交列表；
// 快进 pull 后才进入历史。
func TestFetchRepoReloadsCommits(t *testing.T) {
	origin, work := cloneWithRemote(t)
	pushCommit(t, origin, "remote.txt", "remote\n", "remote work")

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = work
	repos := git.FindRepos(work)
	ws.applyScanState(work, repos, git.CollectChanges(repos))
	if ws.activeRepo != work {
		t.Fatalf("activeRepo = %q, want %q", ws.activeRepo, work)
	}
	ws.setMainTab(1)
	ws.loadCommits()
	if len(ws.hist.commits) != 1 || ws.hist.commits[0].Subject != "init" {
		t.Fatalf("commits = %+v, want only init before fetch", ws.hist.commits)
	}

	ws.fetchRepo(ws.activeRepo)
	if len(ws.projects.busy) != 0 {
		t.Errorf("busy = %v, want cleared", ws.projects.busy)
	}
	if ws.errText() != "" {
		t.Errorf("errText = %q, want empty", ws.errText())
	}
	if len(ws.hist.commits) != 1 || ws.hist.commits[0].Subject != "init" {
		t.Errorf("commits = %+v, want only current branch history after fetch", ws.hist.commits)
	}
}

// 项目卡 pull：默认快进，工作区文件与提交列表同步更新。
func TestPullRepoFastForwards(t *testing.T) {
	origin, work := cloneWithRemote(t)
	pushCommit(t, origin, "remote.txt", "remote\n", "remote work")

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = work
	repos := git.FindRepos(work)
	ws.applyScanState(work, repos, git.CollectChanges(repos))
	ws.setMainTab(1)
	ws.loadCommits()

	ws.pullRepo(ws.activeRepo, false)
	if len(ws.projects.busy) != 0 {
		t.Errorf("busy = %v, want cleared", ws.projects.busy)
	}
	data, err := os.ReadFile(filepath.Join(work, "remote.txt"))
	if err != nil || string(data) != "remote\n" {
		t.Errorf("remote.txt = %q, %v, want pulled content", data, err)
	}
	// pull 后的重扫：工作区仍然干净（新文件已随快进入库）
	if len(ws.changes) != 0 {
		t.Errorf("changes = %+v, want clean worktree after ff pull", ws.changes)
	}
	if len(ws.hist.commits) != 2 || !hasSubject(ws.hist.commits, "remote work") {
		t.Errorf("commits = %+v, want pulled commit present", ws.hist.commits)
	}
}

// 项目卡 pull 失败：重扫工作区之后错误信息仍然保留（不被扫描成功清空）。
func TestPullRepoFailureKeepsError(t *testing.T) {
	origin, work := cloneWithRemote(t)
	if err := os.WriteFile(filepath.Join(work, "local.txt"), []byte("local\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRun(t, work, "add", ".")
	gitRun(t, work, "commit", "-m", "local work")
	pushCommit(t, origin, "remote.txt", "remote\n", "remote work")

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = work
	repos := git.FindRepos(work)
	ws.applyScanState(work, repos, git.CollectChanges(repos))
	ws.setMainTab(1)
	ws.loadCommits()

	ws.pullRepo(ws.activeRepo, false)
	if len(ws.projects.busy) != 0 {
		t.Errorf("busy = %v, want cleared", ws.projects.busy)
	}
	if got := ws.repoOpError(ws.activeRepo); !strings.Contains(got, "pull 失败") {
		t.Errorf("repoOpError = %q, want pull failure to survive the rescan", got)
	}
	if ws.errOpen {
		t.Error("pull failure must show via card error icon, not an error dialog")
	}
	// 分叉 pull 失败后本地工作区不被改动
	if _, err := os.Stat(filepath.Join(work, "remote.txt")); !os.IsNotExist(err) {
		t.Errorf("remote.txt should not exist after refused ff pull, err=%v", err)
	}
}

// 项目卡 pull 的 --rebase 变体：本地提交重放到远程之上。
func TestPullRepoRebase(t *testing.T) {
	origin, work := cloneWithRemote(t)
	if err := os.WriteFile(filepath.Join(work, "local.txt"), []byte("local\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRun(t, work, "add", ".")
	gitRun(t, work, "commit", "-m", "local work")
	pushCommit(t, origin, "remote.txt", "remote\n", "remote work")

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = work
	repos := git.FindRepos(work)
	ws.applyScanState(work, repos, git.CollectChanges(repos))
	ws.setMainTab(1)
	ws.loadCommits()

	ws.pullRepo(ws.activeRepo, true)
	if ws.errText() != "" {
		t.Fatalf("pull err = %q, want success", ws.errText())
	}
	if got, want := strings.TrimSpace(gitRun(t, work, "rev-parse", "HEAD^")),
		strings.TrimSpace(gitRun(t, origin, "rev-parse", "HEAD")); got != want {
		t.Errorf("HEAD^ = %s, want local commit rebased onto %s", got, want)
	}
	for _, name := range []string{"local.txt", "remote.txt"} {
		if _, err := os.Stat(filepath.Join(work, name)); err != nil {
			t.Errorf("%s missing after rebase pull: %v", name, err)
		}
	}
}

// 历史列表世代：重载后旧分页结果不得追加；同代结果即使切走 tab 也解除
// 在途标记，避免回到历史页后卡在加载中。
func TestCommitLoadGeneration(t *testing.T) {
	repo := "/r/a"
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.setMainTab(1)
	ws.activeRepo = repo
	ws.hist.gen = 2
	ws.hist.all = []git.CommitRow{{Hash: "fresh"}}

	ws.applyCommitPage(1, repo, []git.CommitRow{{Hash: "stale"}}, nil)
	ws.applyCommits(1, repo, []git.CommitRow{{Hash: "stale"}}, nil)
	if len(ws.hist.all) != 1 || ws.hist.all[0].Hash != "fresh" {
		t.Errorf("all = %+v, stale generation must be discarded", ws.hist.all)
	}

	// 同代结果在切走 tab 后到达：数据不落地，但在途标记要解除
	ws.hist.gen = 3
	ws.hist.loading = true
	ws.hist.fetching = true
	ws.setMainTab(0)
	ws.applyCommits(3, repo, nil, nil)
	ws.applyCommitPage(3, repo, []git.CommitRow{{Hash: "late"}}, nil)
	if ws.hist.loading || ws.hist.fetching {
		t.Errorf("loading/fetching = %v/%v, want both cleared", ws.hist.loading, ws.hist.fetching)
	}
	if ws.hist.all[0].Hash != "fresh" {
		t.Errorf("all = %+v, off-tab result must not apply", ws.hist.all)
	}
}

// 历史页远程操作在右栏项目卡；历史左列不再有仓库下拉与 fetch/pull。
func TestHistoryRemoteControls(t *testing.T) {
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = "D:/repos"
	ws.setMainTab(1)
	ws.repos = []git.Repo{{Path: "D:/repos/a", Name: "a", Rel: "a"}}
	ws.activeRepo = "D:/repos/a"
	ws.projects.status = map[string]repoBranch{
		"D:/repos/a": {st: git.BranchStatus{Branch: "main", Upstream: "origin/main", Ahead: 2, Behind: 3}, ok: true},
	}
	ws.rebuildDerived()
	ws.hist.loading = true // 阻止渲染帧触发真实 git 读取

	tt := newWorkspaceTester(t, ws, 1180, 800)
	for _, label := range []string{"项目", "a", "fetch", "pull", "全部 fetch", "合并提交", "刷新", "main", "↓3 ↑2"} {
		if !tt.HasText(label) {
			t.Errorf("texts = %q, want %q", tt.Texts(), label)
		}
	}
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleComboBox {
			t.Errorf("history page must not have a repo combo: %+v", info)
		}
	}
	if _, ok := tt.AccessNamed("pull 变体 a"); !ok {
		t.Errorf("pull rebase caret missing: %v", tt.AccessAll())
	}
	if _, ok := tt.AccessNamed("搜索提交"); !ok {
		t.Errorf("search field missing: %v", tt.AccessAll())
	}
}

// 提交过滤：message / 作者 / 完整与短 hash，忽略大小写；与 merge 开关叠加。
func TestCommitFilter(t *testing.T) {
	ws := newWorkspace(nil)
	ws.hist.all = []git.CommitRow{
		{Hash: "abcdef123456", ShortHash: "abcdef1", Author: "Alice", Subject: "fix parser"},
		{Hash: "123456abcdef", ShortHash: "123456a", Author: "Bob", Subject: "docs update"},
		{Hash: "fedcba654321", ShortHash: "fedcba6", Author: "alice", Subject: "Fix tests", Merge: true},
	}
	cases := []struct {
		query      string
		showMerges bool
		want       int
	}{
		{"fix", true, 2},
		{"ALICE", true, 2},
		{"abcdef1", true, 1},
		{"abcdef123456", true, 1},
		{"nope", true, 0},
		{"fix", false, 1},
		{"", true, 3},
	}
	for _, tc := range cases {
		ws.hist.query = tc.query
		ws.hist.showMerges = tc.showMerges
		ws.refilterCommits()
		if len(ws.hist.commits) != tc.want {
			t.Errorf("query=%q showMerges=%v: commits=%d, want %d",
				tc.query, tc.showMerges, len(ws.hist.commits), tc.want)
		}
		if ws.hist.sel != -1 {
			t.Errorf("query=%q: sel=%d, want reset to -1", tc.query, ws.hist.sel)
		}
	}
}

// 搜索首次输入触发全量历史加载：替换分页数据并在本地过滤。
func TestLoadAllCommitsForSearch(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	gitInit(t, root)
	for _, msg := range []string{"second commit", "third commit"} {
		gitRun(t, root, "commit", "--allow-empty", "-m", msg)
	}

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	ws.activeRepo = root
	ws.setMainTab(1)
	// 模拟只加载了第一页
	ws.hist.all = []git.CommitRow{{Hash: "stale", Subject: "init"}}
	ws.hist.query = "third"

	ws.loadAllCommits()
	if !ws.hist.allLoaded || !ws.hist.done || ws.hist.allLoading {
		t.Errorf("allLoaded=%v done=%v allLoading=%v, want loaded and done",
			ws.hist.allLoaded, ws.hist.done, ws.hist.allLoading)
	}
	if len(ws.hist.all) != 3 {
		t.Errorf("all = %d commits, want full history 3", len(ws.hist.all))
	}
	if len(ws.hist.commits) != 1 || ws.hist.commits[0].Subject != "third commit" {
		t.Errorf("commits = %+v, want only third commit", ws.hist.commits)
	}
}

// 全量加载失败：保留已加载页、停止自动重试并反馈错误。
func TestLoadAllCommitsFailure(t *testing.T) {
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = "D:/missing"
	ws.activeRepo = "D:/missing"
	ws.setMainTab(1)
	ws.hist.query = "fix"
	ws.hist.all = []git.CommitRow{{Hash: "kept", Subject: "kept"}}

	ws.loadAllCommits()
	if !ws.hist.allTried || ws.hist.allLoading {
		t.Errorf("allTried=%v allLoading=%v, want tried and not loading", ws.hist.allTried, ws.hist.allLoading)
	}
	if !strings.Contains(ws.errText(), "搜索提交失败") {
		t.Errorf("errText = %q, want search failure", ws.errText())
	}
	if len(ws.hist.all) != 1 || ws.hist.all[0].Hash != "kept" {
		t.Errorf("all = %+v, want previous page kept", ws.hist.all)
	}
}

// 搜索框输入后列表按 message 过滤并显示匹配数。
func TestHistorySearchFieldFilters(t *testing.T) {
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = "D:/repos"
	ws.setMainTab(1)
	ws.activeRepo = "D:/repos/a"
	ws.hist.all = []git.CommitRow{
		{Hash: "h1", ShortHash: "h1", Author: "Alice", Date: "2026-11-16", Subject: "fix parser"},
		{Hash: "h2", ShortHash: "h2", Author: "Bob", Date: "2026-11-15", Subject: "docs update"},
	}
	ws.hist.commits = ws.hist.all
	ws.setCommits()
	ws.hist.allLoaded = true // 阻止搜索触发真实的全量加载
	ws.hist.done = true

	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	info, ok := tt.AccessNamed("搜索提交")
	if !ok {
		t.Fatalf("search field missing: %v", tt.AccessAll())
	}
	tt.ClickAt(ui.Point{X: float32(info.Bounds.X + info.Bounds.W/2), Y: float32(info.Bounds.Y + info.Bounds.H/2)})
	tt.Frame()
	tt.Type("fix")
	tt.Frame()

	if ws.hist.query != "fix" {
		t.Fatalf("query = %q, want fix", ws.hist.query)
	}
	if len(ws.hist.commits) != 1 || ws.hist.commits[0].Subject != "fix parser" {
		t.Errorf("commits = %+v, want only fix parser", ws.hist.commits)
	}
	if !tt.HasText("1 条") {
		t.Errorf("texts = %q, want match count", tt.Texts())
	}
	if tt.HasText("docs update") {
		t.Error("non-matching commit still visible")
	}
}

// 历史页首次加载由 ws.view 根部的 Watch（mainTabSig + activeRepoSig）触发，
// 不在 view body 里启动；headless 下同步落地也不应在组件构建期写信号。
func TestHistoryFirstLoadOutsideViewBody(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	gitInit(t, root)

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	ws.setMainTab(1)
	// 页面先选中、仓库后到位：首次加载由 Watch apply 补触发。
	ws.activeRepo = root

	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	tt.Frame()
	if len(ws.hist.commits) == 0 {
		t.Fatalf("history not loaded: %+v", ws.hist)
	}
	if writes := tt.OwnedWrites(); len(writes) > 0 {
		t.Errorf("signals written during view build: %v", writes)
	}
	assertTesterClean(t, tt)
}

// 搜索逐键过滤时必须保住搜索框焦点：详情重建不能把正在输入的搜索框抢走
// （旧详情里的编辑器由框架在清理前移出焦点）。
func TestHistorySearchKeepsFocus(t *testing.T) {
	a := workApp("/tmp/repo")
	ws := a.activeTab()
	ws.setMainTab(1)
	ws.activeRepo = "/tmp/repo"
	ws.hist.all = []git.CommitRow{
		{Hash: "h1", ShortHash: "h1", Author: "Alice", Date: "2026-11-16", Subject: "fix parser"},
		{Hash: "h2", ShortHash: "h2", Author: "Bob", Date: "2026-11-15", Subject: "docs update"},
	}
	ws.hist.commits = ws.hist.all
	ws.setCommits()
	ws.hist.allLoaded = true
	ws.hist.done = true

	tt := newTester(t, a.view, 1180, 800)
	tt.Frame()
	if err := tt.Focus("搜索提交"); err != nil {
		t.Fatalf("focus search: %v", err)
	}
	tt.Frame()
	tt.Type("f")
	tt.Type("ix")
	if ws.hist.query != "fix" {
		t.Fatalf("query = %q, want fix (focus left the search field)", ws.hist.query)
	}
	if !tt.Focused("搜索提交") {
		t.Fatal("search field lost focus while typing")
	}
}

// 分支状态拆分：分支名与跟踪标记分开渲染；长分支名截断不影响计数。
func TestBranchStatusParts(t *testing.T) {
	cases := []struct {
		st            git.BranchStatus
		branch, track string
	}{
		{git.BranchStatus{}, "", ""},
		{git.BranchStatus{Branch: "main"}, "main", ""},
		{git.BranchStatus{Branch: "main", Upstream: "origin/main"}, "main", ""},
		{git.BranchStatus{Branch: "main", Upstream: "origin/main", Ahead: 2}, "main", "↑2"},
		{git.BranchStatus{Branch: "main", Upstream: "origin/main", Behind: 3}, "main", "↓3"},
		{git.BranchStatus{Branch: "main", Upstream: "origin/main", Ahead: 2, Behind: 3}, "main", "↓3 ↑2"},
		{git.BranchStatus{Branch: "main", Upstream: "origin/main", Gone: true, Ahead: 2}, "main", ""},
	}
	for _, tc := range cases {
		branch, track := branchStatusParts(tc.st)
		if branch != tc.branch || track != tc.track {
			t.Errorf("branchStatusParts(%+v) = %q, %q, want %q, %q",
				tc.st, branch, track, tc.branch, tc.track)
		}
	}
}

// 项目卡：显示仓库名、分支/ahead-behind、改动数；点击切换当前仓库。
func TestProjectCardsShowBranchAndSelect(t *testing.T) {
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = "D:/repos"
	ws.repos = []git.Repo{
		{Path: "D:/repos/demo-repo", Name: "demo-repo", Rel: "demo-repo"},
		{Path: "D:/repos/other-repo", Name: "other-repo", Rel: "other-repo"},
		{Path: "D:/repos/third-repo", Name: "third-repo", Rel: "third-repo"},
	}
	ws.changes = []git.Change{
		{RepoPath: "D:/repos/demo-repo", RepoRel: "demo-repo", Path: "a.go", Section: "unstaged", Code: "M"},
	}
	ws.activeRepo = "D:/repos/demo-repo"
	ws.rebuildDerived()
	ws.projects.status = map[string]repoBranch{
		"D:/repos/demo-repo":  {st: git.BranchStatus{Branch: "transfer_data_app_refresh", Upstream: "origin/transfer_data_app_refresh", Ahead: 1, Behind: 2}, ok: true},
		"D:/repos/other-repo": {st: git.BranchStatus{Branch: "main"}, ok: true},
		"D:/repos/third-repo": {st: git.BranchStatus{Branch: "feature/login", Upstream: "origin/feature/login", Ahead: 3}, ok: true},
	}

	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	for _, want := range []string{"项目", "demo-repo", "other-repo", "third-repo",
		"transfer_data_app_refresh", "↓2 ↑1", "main", "feature/login", "↑3", "1 个变更"} {
		if !tt.HasText(want) {
			t.Errorf("texts = %q, want %q", tt.Texts(), want)
		}
	}

	// 稳定顺序：卡片按仓库相对路径排列
	demo, okDemo := tt.Find("demo-repo")
	other, okOther := tt.Find("other-repo")
	third, okThird := tt.Find("third-repo")
	if !okDemo || !okOther || !okThird || !(demo.Y < other.Y && other.Y < third.Y) {
		t.Errorf("card order demo=%+v other=%+v third=%+v, want stable repo order", demo, other, third)
	}

	if err := tt.Click("third-repo"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if ws.activeRepo != "D:/repos/third-repo" {
		t.Errorf("activeRepo = %q, want third-repo", ws.activeRepo)
	}
}

// 项目卡 pull 可用性：无上游/上游已删除/无分支禁用；读取失败不禁用。
func TestProjectCardPullAvailability(t *testing.T) {
	mk := func(statuses map[string]repoBranch) *ui.Tester {
		ws := newWorkspace(nil)
		ws.setMode("work")
		ws.root = "D:/repos"
		ws.repos = []git.Repo{
			{Path: "D:/repos/ok", Name: "ok", Rel: "ok"},
			{Path: "D:/repos/noup", Name: "noup", Rel: "noup"},
			{Path: "D:/repos/gone", Name: "gone", Rel: "gone"},
			{Path: "D:/repos/nobranch", Name: "nobranch", Rel: "nobranch"},
			{Path: "D:/repos/failed", Name: "failed", Rel: "failed"},
		}
		ws.activeRepo = "D:/repos/ok"
		ws.rebuildDerived()
		ws.projects.status = statuses
		return newWorkspaceTester(t, ws, 1180, 800)
	}
	tt := mk(map[string]repoBranch{
		"D:/repos/ok":       {st: git.BranchStatus{Branch: "main", Upstream: "origin/main"}, ok: true},
		"D:/repos/noup":     {st: git.BranchStatus{Branch: "local"}, ok: true},
		"D:/repos/gone":     {st: git.BranchStatus{Branch: "main", Upstream: "origin/main", Gone: true}, ok: true},
		"D:/repos/nobranch": {st: git.BranchStatus{}, ok: true},
		"D:/repos/failed":   {ok: false},
	})
	pull := func(name string) ui.AccessInfo {
		t.Helper()
		info, ok := tt.AccessNamed("pull " + name)
		if !ok {
			t.Fatalf("pull button for %s missing: %v", name, tt.AccessAll())
		}
		return info
	}
	if pull("ok").Disabled {
		t.Error("pull with upstream must be enabled")
	}
	for name, reason := range map[string]string{
		"noup":     "没有上游",
		"gone":     "上游已删除",
		"nobranch": "不在任何分支",
	} {
		info := pull(name)
		if !info.Disabled {
			t.Errorf("pull for %s must be disabled", name)
		}
		if !strings.Contains(info.Description, reason) {
			t.Errorf("pull %s tooltip = %q, want %q", name, info.Description, reason)
		}
	}
	if pull("failed").Disabled {
		t.Error("pull with unreadable status must stay enabled")
	}
}

// 复制 hash：提交列表行右键写入完整哈希。
func TestCopyCommitHash(t *testing.T) {
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = "D:/repos"
	ws.setMainTab(1)
	ws.activeRepo = "D:/repos/a"
	ws.hist.all = []git.CommitRow{{Hash: "abcdef123456", ShortHash: "abcdef1", Author: "a", Date: "d", Subject: "s"}}
	ws.hist.commits = ws.hist.all
	ws.setCommits()
	ws.hist.allLoaded = true
	ws.hist.done = true
	ws.hist.sel = 0

	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	if err := tt.RightClick("abcdef1"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("复制 hash"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := tt.Clipboard(); got != "abcdef123456" {
		t.Errorf("clipboard = %q, want full hash", got)
	}
}

// 点提交行只应选中并加载详情，不能因选中 Watch 重建后重放初始值而自激。
func TestCommitClickDoesNotLoop(t *testing.T) {
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = "D:/repos"
	ws.setMainTab(1)
	ws.repos = []git.Repo{{Path: "D:/repos/group/ra", Name: "ra", Rel: "group/ra"}}
	ws.activeRepo = "D:/repos/group/ra"
	ws.rebuildDerived()
	ws.hist.all = []git.CommitRow{{
		Hash: "abc123def456", ShortHash: "abc123d", Author: "alice",
		Date: "2026-11-16", Subject: "fix: sample subject",
	}}
	ws.hist.commits = ws.hist.all
	ws.setCommits()
	ws.hist.done = true
	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	if err := tt.Click("abc123d"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if ws.hist.sel != 0 || ws.hist.selSig.Peek() != "abc123def456" {
		t.Fatalf("selection = %d %q, want first commit", ws.hist.sel, ws.hist.selSig.Peek())
	}
}

// 历史夹具：真实 git 仓库（一个文件提交），选中首条提交并加载详情。
func seedHistoryDetail(t *testing.T, ws *workspace) {
	t.Helper()
	root := filepath.ToSlash(t.TempDir())
	gitInit(t, root)
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRun(t, root, "add", ".")
	gitRun(t, root, "commit", "-m", "one")

	commits, err := git.LogCommits(root, 0, 0)
	if err != nil || len(commits) == 0 {
		t.Fatalf("LogCommits = %v, %v", commits, err)
	}
	ws.setMode("work")
	ws.activeRepo = root
	ws.setMainTab(1)
	ws.hist.all = commits
	ws.refilterCommits()
	ws.setHistSel(0)
	ws.loadCommitDetail(ws.hist.commits[0])
	if len(ws.hist.files) == 0 || ws.hist.detailText == "" || ws.hist.detailLoading {
		t.Fatalf("detail not loaded: files=%d detailText=%q loading=%v",
			len(ws.hist.files), ws.hist.detailText, ws.hist.detailLoading)
	}
}

// 空补丁提交也是「已加载完成」：同提交再次 loadCommitDetail 必须早退，
// 不能因 detailText 为空反复重读、闪 loading。
func TestEmptyCommitDetailEarlyReturn(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	gitInit(t, root)
	gitRun(t, root, "commit", "--allow-empty", "-m", "empty")

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.activeRepo = root
	ws.setMainTab(1)
	commits, err := git.LogCommits(root, 0, 0)
	if err != nil || len(commits) == 0 {
		t.Fatalf("LogCommits = %v, %v", err, err)
	}
	ws.hist.all = commits
	ws.hist.commits = commits
	ws.setCommits()
	ws.setHistSel(0)
	ws.loadCommitDetail(commits[0])
	if ws.hist.detailLoading || !ws.hist.detailLoaded || ws.hist.detailText != "" {
		t.Fatalf("empty commit detail: loading=%v loaded=%v text=%q",
			ws.hist.detailLoading, ws.hist.detailLoaded, ws.hist.detailText)
	}

	// 同提交再请求（队列模式）：已加载完成应早退，不置 loading、不发起读取
	q := &testQueue{}
	ws.post = q.post
	ws.loadCommitDetail(commits[0])
	if ws.hist.detailLoading || !ws.hist.detailLoaded {
		t.Fatalf("same empty commit reloaded: loading=%v loaded=%v",
			ws.hist.detailLoading, ws.hist.detailLoaded)
	}
	if got := q.pending(); got != 0 {
		t.Fatalf("same empty commit queued %d async tasks, want 0", got)
	}
}

// 重过滤清掉选中后，补丁必须随详情一起释放：补丁是按选中加载的派生数据，
// 选中消失后留在模型里是纯内存占用（大补丁提交可到十几 MB）。
func TestRefilterReleasesCommitPatch(t *testing.T) {
	ws := newWorkspace(nil)
	seedHistoryDetail(t, ws)

	ws.hist.query = "no-match-xyz"
	ws.refilterCommits()
	if ws.hist.sel != -1 || ws.hist.detailText != "" {
		t.Fatalf("sel=%d detailText=%q, want selection and detail cleared", ws.hist.sel, ws.hist.detailText)
	}
	if ws.hist.files != nil || ws.hist.diffs != nil {
		t.Fatalf("patch retained after refilter: files=%d diffs=%d",
			len(ws.hist.files), len(ws.hist.diffs))
	}
}

// invalidateCommits 的全清是既有行为，守住不回归。
func TestInvalidateReleasesCommitPatch(t *testing.T) {
	ws := newWorkspace(nil)
	seedHistoryDetail(t, ws)

	ws.invalidateCommits()
	if ws.hist.files != nil || ws.hist.diffs != nil || ws.hist.detailText != "" || ws.hist.detailLoading {
		t.Fatalf("files=%d diffs=%d detailText=%q loading=%v, want all cleared",
			len(ws.hist.files), len(ws.hist.diffs), ws.hist.detailText, ws.hist.detailLoading)
	}
}

// fetch/pull 后的重载：详情先释放，restore 按 hash 找回后补丁重新加载——
// 释放不得破坏「提交还在就保持选中与详情」。
func TestReloadRestoreReloadsCommitPatch(t *testing.T) {
	ws := newWorkspace(nil)
	seedHistoryDetail(t, ws)
	hash := ws.hist.commits[0].Hash
	repo := ws.activeRepo
	commits := ws.hist.all

	ws.invalidateCommits()
	ws.hist.restore = hash
	ws.applyCommits(ws.hist.gen, repo, commits, nil)
	if ws.hist.sel != 0 || ws.hist.selSig.Peek() != hash {
		t.Fatalf("sel=%d %q, want restored to %q", ws.hist.sel, ws.hist.selSig.Peek(), hash)
	}
	if len(ws.hist.files) == 0 || ws.hist.detailText == "" {
		t.Fatalf("patch not reloaded after restore: files=%d detailText=%q",
			len(ws.hist.files), ws.hist.detailText)
	}
}
