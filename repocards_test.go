package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"zhimareview/internal/git"
)

// clickAccess 按可访问名点击控件中心：项目卡与文件树可能出现同名文本，
// 按可见文本点会命中错误元素。
func clickAccess(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	info, ok := tt.AccessNamed(name)
	if !ok {
		t.Fatalf("access %q not found: %v", name, tt.AccessAll())
	}
	tt.ClickAt(ui.Point{X: float32(info.Bounds.X + info.Bounds.W/2), Y: float32(info.Bounds.Y + info.Bounds.H/2)})
}

// 卡片 fetch 只作用自己的仓库，不改变当前项目；成功后 busy/失败状态清空。
func TestProjectCardFetchTargetsRepo(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	gitInit(t, root)

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	repos := git.FindRepos(root)
	ws.applyScanState(root, repos, git.CollectChanges(repos))
	active := ws.activeRepo

	tt := newWorkspaceTester(ws, 1180, 800)
	tt.Frame()
	name := repoDisplayName(repoAt(ws.repos, ws.activeRepo))
	clickAccess(t, tt, "fetch "+name)
	tt.Frame()

	if ws.activeRepo != active {
		t.Errorf("fetch changed activeRepo = %q, want %q", ws.activeRepo, active)
	}
	if len(ws.projects.busy) != 0 {
		t.Errorf("busy = %v, want cleared", ws.projects.busy)
	}
	if ws.projects.opErr[active] != "" {
		t.Errorf("opErr = %q, want none for repo without remotes", ws.projects.opErr[active])
	}
	if st, ok := ws.projects.status[active]; !ok || !st.ok || st.st.Branch != "main" {
		t.Errorf("branch status = %+v ok=%v, want refreshed main", st, ok)
	}
}

// 远程操作全局串行：任一单仓库操作在途时，所有卡片动作与全部 fetch 禁用。
func TestProjectCardBusySerial(t *testing.T) {
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = "D:/repos"
	ws.repos = []git.Repo{
		{Path: "D:/repos/a", Name: "a", Rel: "a"},
		{Path: "D:/repos/b", Name: "b", Rel: "b"},
	}
	ws.activeRepo = "D:/repos/a"
	ws.rebuildDerived()
	ws.projects.beginOp("D:/repos/a", "fetch")

	tt := newWorkspaceTester(ws, 1180, 800)
	tt.Frame()
	for _, name := range []string{"fetch a", "pull a", "fetch b", "pull b", "全部 fetch"} {
		info, ok := tt.AccessNamed(name)
		if !ok {
			t.Fatalf("access %q missing: %v", name, tt.AccessAll())
		}
		if !info.Disabled {
			t.Errorf("%q must be disabled while another remote op runs", name)
		}
	}
	if !tt.HasText("fetch 中…") {
		t.Errorf("texts = %q, want busy badge", tt.Texts())
	}

	// 点击另一仓库的 fetch 不得绕过互斥
	info, _ := tt.AccessNamed("fetch b")
	tt.ClickAt(ui.Point{X: float32(info.Bounds.X + info.Bounds.W/2), Y: float32(info.Bounds.Y + info.Bounds.H/2)})
	tt.Frame()
	if len(ws.projects.busy) != 1 || ws.projects.busy["D:/repos/a"] != "fetch" {
		t.Errorf("busy = %v, want only the original op", ws.projects.busy)
	}
}

// pull 分裂按钮走框架 SplitButton：主体与 caret 是两个可访问段，caret 菜单
// 仍提供 --rebase 变体（分段观感与键盘归框架，菜单绑定归本应用）。
func TestProjectCardPullSplitButton(t *testing.T) {
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = "D:/repos"
	ws.repos = []git.Repo{{Path: "D:/repos/a", Name: "a", Rel: "a"}}
	ws.activeRepo = "D:/repos/a"
	ws.rebuildDerived()
	ws.projects.status = map[string]repoBranch{
		"D:/repos/a": {st: git.BranchStatus{Branch: "main", Upstream: "origin/main", Ahead: 2, Behind: 3}, ok: true},
	}

	tt := newWorkspaceTester(ws, 1180, 800)
	tt.Frame()
	pull, ok := tt.AccessNamed("pull a")
	if !ok || pull.Role != ui.RoleButton || pull.Disabled {
		t.Fatalf("pull button = %+v ok=%v, want enabled button", pull, ok)
	}
	caret, ok := tt.AccessNamed("pull 变体 a")
	if !ok || caret.Role != ui.RoleMenuButton || caret.Disabled {
		t.Fatalf("pull caret = %+v ok=%v, want enabled menu button", caret, ok)
	}
	clickAccess(t, tt, "pull 变体 a")
	tt.Frame()
	found := false
	for _, item := range tt.Menu() {
		if item == "--rebase" {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("caret menu = %v, want --rebase", tt.Menu())
	}
	tt.CloseMenu()
}

// 卡片内容随 projects.rev 更新，但只走绑定，不重造整列卡片（避免框架
// remake 预算：状态/忙碌变化不再是 190 节点的结构重建）。
func TestProjectCardContentUpdatesWithoutRemake(t *testing.T) {
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = "D:/repos"
	ws.repos = []git.Repo{{Path: "D:/repos/a", Name: "a", Rel: "a"}}
	ws.activeRepo = "D:/repos/a"
	ws.rebuildDerived()
	ws.projects.status = map[string]repoBranch{
		"D:/repos/a": {st: git.BranchStatus{Branch: "main", Upstream: "origin/main"}, ok: true},
	}

	tt := newWorkspaceTester(ws, 1180, 800)
	tt.Frame()
	tt.Frame()
	n := len(tt.Remakes())

	// 连续三组忙碌/空闲切换（3 次 rev 变化、同一 250ms 窗口），仍不应
	// 触发卡片列表的结构重建。
	for range 3 {
		ws.projects.beginOp("D:/repos/a", "fetch")
		tt.Frame()
		ws.projects.finishOp("D:/repos/a", nil)
		tt.Frame()
	}

	ws.projects.beginOp("D:/repos/a", "fetch")
	tt.Frame()
	tt.Frame()
	if !tt.HasText("fetch 中…") {
		t.Fatalf("busy badge not shown: %q", tt.Texts())
	}
	for _, name := range []string{"fetch a", "pull a"} {
		if info, ok := tt.AccessNamed(name); !ok || !info.Disabled {
			t.Errorf("%q disabled = %v ok=%v, want disabled during busy", name, info.Disabled, ok)
		}
	}
	for _, r := range tt.Remakes()[n:] {
		if r.Remade() && strings.Contains(r.At, "repocardsview.go") && r.Made > 50 {
			t.Errorf("card list remade %d nodes at %s (%s)", r.Made, r.At, r.Cause)
		}
	}

	ws.projects.finishOp("D:/repos/a", nil)
	tt.Frame()
	tt.Frame()
	if tt.HasText("fetch 中…") {
		t.Errorf("busy badge stuck after finish: %q", tt.Texts())
	}
	for _, name := range []string{"fetch a", "pull a"} {
		if info, ok := tt.AccessNamed(name); !ok || info.Disabled {
			t.Errorf("%q disabled = %v ok=%v, want enabled after finish", name, info.Disabled, ok)
		}
	}
}

// 历史页点右栏文件：切回工作区再打开，不在后台偷开。
func TestHistoryFileClickLeavesHistory(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	gitInit(t, root)

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	repos := git.FindRepos(root)
	ws.applyScanState(root, repos, git.CollectChanges(repos))
	ws.setMainTab(1)

	tt := newWorkspaceTester(ws, 1180, 800)
	tt.Frame()
	tt.Frame()
	if err := tt.Click("base.txt"); err != nil {
		t.Fatalf("click tree file: %v", err)
	}
	tt.Frame()
	if ws.mainTab != 0 {
		t.Fatalf("mainTab = %d, want workspace after opening a tree file", ws.mainTab)
	}
	if ws.dirs.file == nil || ws.dirs.file.abs != root+"/base.txt" {
		t.Fatalf("opened file = %+v, want base.txt", ws.dirs.file)
	}
}

// 历史页点项目卡：切换当前仓库并重载该仓库历史，页面不跳走。
func TestProjectCardClickOnHistoryReloads(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	gitInit(t, root+"/a")
	gitInit(t, root+"/b")

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	repos := git.FindRepos(root)
	ws.applyScanState(root, repos, git.CollectChanges(repos))
	ws.setMainTab(1)

	tt := newWorkspaceTester(ws, 1180, 800)
	tt.Frame()
	clickAccess(t, tt, "项目 b")
	tt.Frame()

	if ws.activeRepo != root+"/b" {
		t.Fatalf("activeRepo = %q, want b", ws.activeRepo)
	}
	if ws.mainTab != 1 {
		t.Fatalf("mainTab = %d, card click must stay on history", ws.mainTab)
	}
	if len(ws.hist.all) == 0 || ws.hist.all[0].Subject != "init" {
		t.Fatalf("history = %+v, want b's commits", ws.hist.all)
	}
	if ws.projects.reveal {
		t.Error("reveal should be consumed by the active card")
	}
}

// 全部 fetch 的逐仓库结果留在卡片上；手动刷新清空已结束结果。
func TestProjectCardFetchAllResultsClearOnRefresh(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	gitInit(t, root+"/a")
	gitInit(t, root+"/b")

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	repos := git.FindRepos(root)
	ws.applyScanState(root, repos, git.CollectChanges(repos))
	ws.projects.fetchAllResults = true
	ws.fetchAll.items = []fetchRepoItem{
		{repo: repos[0], state: fetchOK},
		{repo: repos[1], state: fetchFailed, err: "boom"},
	}

	tt := newWorkspaceTester(ws, 1180, 800)
	tt.Frame()
	if !tt.HasText("完成") || !tt.HasText("失败") {
		t.Fatalf("texts = %q, want batch result badges", tt.Texts())
	}

	ws.refresh()
	tt.Frame()
	if ws.projects.fetchAllResults {
		t.Error("manual refresh must clear finished batch results")
	}
	if tt.HasText("完成") || tt.HasText("失败") {
		t.Errorf("texts = %q, want batch badges cleared", tt.Texts())
	}
}

// 生产路径（有主线程队列）由右栏渲染补读分支状态。
func TestProjectCardsLoadBranchStatus(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	gitInit(t, root)

	q := &testQueue{}
	ws := newWorkspace(nil)
	ws.post = q.post
	ws.setMode("work")
	ws.root = root
	repos := git.FindRepos(root)
	ws.applyScanState(root, repos, git.CollectChanges(repos))

	tt := newWorkspaceTester(ws, 1180, 800)
	tt.Frame()
	waitFor(t, func() bool {
		q.drain()
		_, ok := ws.projects.status[root]
		return ok
	}, 5*time.Second, "branch status read did not land")
	tt.Frame()

	st, ok := ws.projects.status[root]
	if !ok || !st.ok || st.st.Branch != "main" {
		t.Fatalf("branch status = %+v ok=%v, want main loaded", st, ok)
	}
	if !tt.HasText("main") {
		t.Errorf("texts = %q, want branch on card", tt.Texts())
	}
}

// 项目卡滚动条不压卡片：滚动容器让出轨道宽，卡面与内部控件在其左侧。
func TestProjectCardsClearScrollbar(t *testing.T) {
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = "D:/repos"
	ws.repos = []git.Repo{{Path: "D:/repos/a", Name: "a", Rel: "a"}}
	ws.activeRepo = ws.repos[0].Path
	ws.rebuildDerived()

	tt := newWorkspaceTester(ws, 1180, 800)
	tt.Frame()

	scroll, ok := tt.AccessByRole(ui.RoleScroll, "")
	if !ok {
		t.Fatalf("project cards scroll view missing: %v", tt.AccessAll())
	}
	fetch, ok := tt.AccessNamed("fetch a")
	if !ok {
		t.Fatalf("card fetch button missing: %v", tt.AccessAll())
	}
	const cardPadRight, cardPadLeft float32 = 8, 10 // 卡片右/左内边距 Space(2)、Space(2.5)
	gutter := ui.ScrollbarStyle{}.Resolve(nil).TrackWidth
	if gap := scroll.Bounds.X + scroll.Bounds.W - (fetch.Bounds.X + fetch.Bounds.W); gap < gutter+cardPadRight-0.5 || gap > gutter+cardPadRight+0.5 {
		t.Errorf("card right gap = %.1f, want %.0f (card padding + bar track)", gap, gutter+cardPadRight)
	}
	selectArea, ok := tt.AccessNamed("项目 a")
	if !ok {
		t.Fatalf("card select area missing: %v", tt.AccessAll())
	}
	if gap := selectArea.Bounds.X - scroll.Bounds.X; gap < gutter+cardPadLeft-0.5 || gap > gutter+cardPadLeft+0.5 {
		t.Errorf("card left inset = %.1f, want %.0f (mirror of card padding + bar track)", gap, gutter+cardPadLeft)
	}
}

// 进入历史页时把当前项目卡滚入可视区（卡片多时最后一张仍可见）。
func TestProjectCardsRevealActiveOnHistoryEntry(t *testing.T) {
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = "D:/repos"
	for i := 0; i < 12; i++ {
		name := "repo-" + string(rune('a'+i))
		ws.repos = append(ws.repos, git.Repo{Path: "D:/repos/" + name, Name: name, Rel: name})
	}
	ws.activeRepo = ws.repos[len(ws.repos)-1].Path
	ws.rebuildDerived()
	ws.hist.loading = true

	tt := newWorkspaceTester(ws, 1180, 800)
	tt.Frame()
	if err := tt.Click("提交历史"); err != nil {
		t.Fatalf("enter history: %v", err)
	}
	tt.Frame()
	tt.Frame()

	last := "项目 " + repoDisplayName(&ws.repos[len(ws.repos)-1])
	info, ok := tt.AccessNamed(last)
	if !ok || info.Bounds.W <= 0 || info.Bounds.H <= 0 {
		t.Fatalf("active card %q not visible after entering history: %+v ok=%v", last, info, ok)
	}
	// 卡片区在文件树头行之上：用实际渲染位置定位区域，不写死头行高度
	fileTop, ok := tt.Find("文件")
	if !ok {
		t.Fatalf("file tree header not found: %v", tt.Texts())
	}
	if info.Bounds.Y < 0 || info.Bounds.Y+info.Bounds.H > fileTop.Y {
		t.Errorf("active card bounds = %+v, want inside project cards area above y=%v", info.Bounds, fileTop.Y)
	}
}

// 单仓库失败在卡片留痕；清空已结束结果后消失。
func TestProjectCardFailureBadgeLifecycle(t *testing.T) {
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = "D:/repos"
	ws.repos = []git.Repo{{Path: "D:/repos/a", Name: "a", Rel: "a"}}
	ws.activeRepo = "D:/repos/a"
	ws.rebuildDerived()
	ws.projects.beginOp(ws.activeRepo, "fetch")
	ws.projects.finishOp(ws.activeRepo, errors.New("boom"))

	tt := newWorkspaceTester(ws, 1180, 800)
	tt.Frame()
	if !tt.HasText("失败") {
		t.Fatalf("texts = %q, want failure badge", tt.Texts())
	}
	ws.projects.clearResults(false)
	tt.Frame()
	if tt.HasText("失败") {
		t.Errorf("texts = %q, want failure badge cleared", tt.Texts())
	}
}

// 没有仓库：项目区空态 + 全部 fetch 禁用，文件树仍在。
func TestProjectCardsEmptyState(t *testing.T) {
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = "D:/empty"
	tt := newWorkspaceTester(ws, 1180, 800)
	tt.Frame()
	if !tt.HasText("没有找到 git 仓库") || !tt.HasText("文件") {
		t.Fatalf("texts = %q, want empty state and tree header", tt.Texts())
	}
	if info, ok := tt.AccessNamed("全部 fetch"); !ok || !info.Disabled {
		t.Fatalf("全部 fetch = %+v ok=%v, want disabled with no repos", info, ok)
	}

	ws.setMainTab(1)
	tt.Frame()
	if !tt.HasText("没有仓库可查看") {
		t.Errorf("texts = %q, want history empty state", tt.Texts())
	}
}

// 全部 fetch 运行中按钮保持可点：只重开进度模态，不重复发起。
func TestProjectCardFetchAllReopensProgress(t *testing.T) {
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = "D:/repos"
	ws.repos = []git.Repo{{Path: "D:/repos/a", Name: "a", Rel: "a"}}
	ws.activeRepo = "D:/repos/a"
	ws.rebuildDerived()
	ws.fetchAll.running = true
	ws.fetchAll.open = false

	tt := newWorkspaceTester(ws, 1180, 800)
	tt.Frame()
	info, ok := tt.AccessNamed("全部 fetch")
	if !ok || info.Disabled {
		t.Fatalf("全部 fetch = %+v ok=%v, want enabled while running", info, ok)
	}
	clickAccess(t, tt, "全部 fetch")
	if !ws.fetchAll.open {
		t.Error("click while running must reopen the progress dialog")
	}
}

// 最小窗口（1000×600）两页都能放下项目卡 + 文件树；历史页列表/详情不溢出。
func TestProjectSidebarMinWindow(t *testing.T) {
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = "D:/repos"
	ws.repos = []git.Repo{
		{Path: "D:/repos/a", Name: "a", Rel: "a"},
		{Path: "D:/repos/b", Name: "b", Rel: "b"},
	}
	ws.activeRepo = "D:/repos/a"
	ws.rebuildDerived()
	ws.hist.loading = true

	tt := newWorkspaceTester(ws, 1000, 600)
	tt.Frame()
	for _, want := range []string{"项目", "a", "b", "文件"} {
		if !tt.HasText(want) {
			t.Errorf("workspace texts = %q, want %q", tt.Texts(), want)
		}
	}
	fileTop, ok := tt.Find("文件")
	if !ok {
		t.Fatalf("file tree header not found: %v", tt.Texts())
	}
	for _, name := range []string{"项目 a", "项目 b"} {
		info, ok := tt.AccessNamed(name)
		if !ok || info.Bounds.W <= 0 || info.Bounds.H <= 0 {
			t.Fatalf("card %q not visible: %+v ok=%v", name, info, ok)
		}
		if info.Bounds.Y+info.Bounds.H > fileTop.Y {
			t.Errorf("card %q bounds = %+v, overflows into tree at y=%v", name, info.Bounds, fileTop.Y)
		}
		assertInsideWindow(t, tt, name, 1000, 600)
	}

	tt.Click("提交历史")
	tt.Frame()
	tt.Frame()
	for _, want := range []string{"提交历史", "搜索提交", "项目", "文件"} {
		if !tt.HasText(want) {
			t.Errorf("history texts = %q, want %q", tt.Texts(), want)
		}
	}
	for _, name := range []string{"搜索提交", "项目 a", "项目 b"} {
		assertInsideWindow(t, tt, name, 1000, 600)
	}
}

// assertInsideWindow 断言控件的可见框落在窗口内：最小尺寸下列表/详情/右栏
// 都不应把内容挤出可视区。
func assertInsideWindow(t *testing.T, tt *ui.Tester, name string, w, h float32) {
	t.Helper()
	info, ok := tt.AccessNamed(name)
	if !ok {
		t.Fatalf("access %q missing: %v", name, tt.AccessAll())
	}
	b := info.Bounds
	if b.W <= 0 || b.H <= 0 {
		t.Fatalf("%q not visible: %+v", name, b)
	}
	if b.X < 0 || b.Y < 0 || b.X+b.W > w+0.5 || b.Y+b.H > h+0.5 {
		t.Errorf("%q bounds %+v outside %vx%v", name, b, w, h)
	}
}

// 同名仓库回退完整路径：repoDisplayName 相同的两张卡必须能区分。
func TestRepoCardNamesDisambiguateDuplicates(t *testing.T) {
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = "D:/repos"
	// 根仓库名与嵌套仓库的 rel 相同：repoDisplayName 都是 "x"
	ws.repos = []git.Repo{
		{Path: "D:/repos/x", Name: "x", Rel: ""},
		{Path: "D:/repos/x/nested", Name: "nested", Rel: "x"},
		{Path: "D:/repos/y", Name: "y", Rel: "y"},
	}
	ws.rebuildDerived()

	if got := ws.projects.cardName(&ws.repos[0]); got != "D:/repos/x" {
		t.Errorf("root card name = %q, want full path", got)
	}
	if got := ws.projects.cardName(&ws.repos[1]); got != "D:/repos/x/nested" {
		t.Errorf("nested card name = %q, want full path", got)
	}
	if got := ws.projects.cardName(&ws.repos[2]); got != "y" {
		t.Errorf("unique card name = %q, want y", got)
	}
}

// 卡片分支态：加载中、读取失败、无分支、上游删除、无上游、正常领先落后。
func TestBranchViewStates(t *testing.T) {
	const repo = "r"
	cases := []struct {
		name         string
		status       map[string]repoBranch
		wantText     string
		wantTrack    string
		wantDisabled bool
		wantGone     bool
	}{
		{"loading", nil, "…", "", false, false},
		{"failed", map[string]repoBranch{repo: {ok: false}}, "—", "", false, false},
		{"no branch", map[string]repoBranch{repo: {ok: true}}, "无分支", "", true, false},
		{"gone", map[string]repoBranch{repo: {ok: true, st: git.BranchStatus{
			Branch: "main", Upstream: "origin/main", Gone: true,
		}}}, "main", "上游已删除", true, true},
		{"no upstream", map[string]repoBranch{repo: {ok: true, st: git.BranchStatus{
			Branch: "main",
		}}}, "main", "", true, false},
		{"ahead behind", map[string]repoBranch{repo: {ok: true, st: git.BranchStatus{
			Branch: "main", Upstream: "origin/main", Ahead: 2, Behind: 3,
		}}}, "main", "↑2 ↓3", false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := repoPane{status: tc.status}
			v := p.branchView(repo)
			if v.text != tc.wantText || v.track != tc.wantTrack {
				t.Errorf("view = %+v, want text %q track %q", v, tc.wantText, tc.wantTrack)
			}
			if v.pullDisabled != tc.wantDisabled || v.gone != tc.wantGone {
				t.Errorf("disabled=%v gone=%v, want %v/%v", v.pullDisabled, v.gone, tc.wantDisabled, tc.wantGone)
			}
		})
	}
}

// 操作徽标占用 upstream 位，改动总数常显；结果清空后 track 恢复。
func TestProjectCardBadgeKeepsChangeCount(t *testing.T) {
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = "D:/repos"
	ws.repos = []git.Repo{{Path: "D:/repos/a", Name: "a", Rel: "a"}}
	ws.activeRepo = "D:/repos/a"
	ws.changes = []git.Change{
		{RepoPath: "D:/repos/a", Section: groupUnstaged},
		{RepoPath: "D:/repos/a", Section: sectionUntracked},
	}
	ws.rebuildDerived()
	ws.projects.status = map[string]repoBranch{
		"D:/repos/a": {ok: true, st: git.BranchStatus{Branch: "main", Upstream: "origin/main", Ahead: 1}},
	}
	ws.projects.fetchAllResults = true
	ws.fetchAll.items = []fetchRepoItem{{repo: ws.repos[0], state: fetchOK}}

	tt := newWorkspaceTester(ws, 1180, 800)
	tt.Frame()
	if !tt.HasText("完成") || !tt.HasText("2 处改动") {
		t.Fatalf("texts = %q, want badge and change count together", tt.Texts())
	}
	if tt.HasText("↑1") {
		t.Errorf("texts = %q, badge must occupy the upstream slot", tt.Texts())
	}

	ws.projects.clearResults(false)
	tt.Frame()
	if tt.HasText("完成") || !tt.HasText("↑1") {
		t.Errorf("texts = %q, want badge cleared and track restored", tt.Texts())
	}
}

// 扫描集合同样不重读分支状态；仓库/改动变化才标过期。
func TestProjectCardsStatusStaleOnScan(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	gitInit(t, root)

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	repos := git.FindRepos(root)
	ws.applyScanState(root, repos, git.CollectChanges(repos))
	if !ws.projects.statusStale {
		t.Fatal("first scan must mark branch status stale")
	}
	ws.projects.statusStale = false
	ws.applyScanState(root, repos, git.CollectChanges(repos))
	if ws.projects.statusStale {
		t.Fatal("identical rescan must not invalidate branch status")
	}

	if err := os.WriteFile(filepath.Join(root, "base.txt"), []byte("base\nv2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	repos = git.FindRepos(root)
	ws.applyScanState(root, repos, git.CollectChanges(repos))
	if !ws.projects.statusStale {
		t.Fatal("changed scan must invalidate branch status")
	}
}

// 切 tab 标记分支状态过期（节流窗口内的重扫交给渲染帧补读）。
func TestProjectCardsStatusStaleOnTabSwitch(t *testing.T) {
	a := workApp("/a", "/b")
	ws := a.tabAt(0)
	if ws == nil || ws.mode != "work" {
		t.Fatalf("tab 0 = %+v, want work workspace", ws)
	}
	// 落在节流窗口内：只看 tabChanged 的标记，不让 refreshOnDemand 立即重读
	ws.lastRefresh = time.Now()
	ws.projects.statusStale = false
	a.setActive(0)
	a.lastActive = 1
	a.tabChanged()
	if !ws.projects.statusStale {
		t.Fatal("switching tabs must mark branch status stale")
	}
}

// 当前项目从扫描结果消失：自动切默认仓库并失效旧历史。
func TestScanSwitchesActiveRepoWhenGone(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	gitInit(t, root+"/a")
	gitInit(t, root+"/b")

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	repos := git.FindRepos(root)
	ws.applyScanState(root, repos, git.CollectChanges(repos))
	ws.activeRepo = root + "/b"
	gen := ws.hist.gen

	if err := os.RemoveAll(filepath.Join(root, "b")); err != nil {
		t.Fatal(err)
	}
	repos = git.FindRepos(root)
	ws.applyScanState(root, repos, git.CollectChanges(repos))

	if ws.activeRepo == root+"/b" || repoAt(ws.repos, ws.activeRepo) == nil {
		t.Fatalf("activeRepo = %q, want an existing repo after b was removed", ws.activeRepo)
	}
	if ws.hist.gen == gen {
		t.Error("history must be invalidated when the active repo disappears")
	}
}

// 手动刷新清理已结束结果，但在途的全部 fetch 结果必须保留。
func TestClearResultsKeepsRunningBatch(t *testing.T) {
	p := repoPane{
		fetchAllResults: true,
		opErr:           map[string]string{"r": "boom"},
		hideBatch:       map[string]bool{"r": true},
	}
	p.clearResults(true)
	if !p.fetchAllResults || p.opErr != nil || p.hideBatch != nil {
		t.Errorf("keepBatch: results=%v opErr=%v hideBatch=%v, want batch kept and per-repo cleared",
			p.fetchAllResults, p.opErr, p.hideBatch)
	}
	p.clearResults(false)
	if p.fetchAllResults {
		t.Error("finished refresh must clear batch results")
	}
}
