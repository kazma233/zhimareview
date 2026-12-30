package main

import (
	"errors"
	"image"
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

	tt := newWorkspaceTester(t, ws, 1180, 800)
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

	tt := newWorkspaceTester(t, ws, 1180, 800)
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
	if tt.HasText("fetch 中…") {
		t.Errorf("texts = %q, want no busy text badge (spinner on button only)", tt.Texts())
	}
	btn, _ := tt.AccessNamed("fetch a")
	if !buttonSpins(t, tt, btn.Bounds) {
		t.Fatalf("busy fetch button is not spinning: %+v", btn.Bounds)
	}

	// 点击另一仓库的 fetch 不得绕过互斥
	info, _ := tt.AccessNamed("fetch b")
	tt.ClickAt(ui.Point{X: float32(info.Bounds.X + info.Bounds.W/2), Y: float32(info.Bounds.Y + info.Bounds.H/2)})
	tt.Frame()
	if len(ws.projects.busy) != 1 || ws.projects.busy["D:/repos/a"] != "fetch" {
		t.Errorf("busy = %v, want only the original op", ws.projects.busy)
	}

	// 单仓库 pull 在途：pull 主体禁用转圈，无「pull 中…」文字徽标
	ws.projects.finishOp("D:/repos/a", "fetch", nil)
	ws.projects.beginOp("D:/repos/a", "pull")
	tt.Frame()
	pull, ok := tt.AccessNamed("pull a")
	if !ok || !pull.Disabled {
		t.Fatalf("pull a = %+v ok=%v, want disabled while pulling", pull, ok)
	}
	if tt.HasText("pull 中…") {
		t.Errorf("texts = %q, want no pull busy badge", tt.Texts())
	}
	if !buttonSpins(t, tt, pull.Bounds) {
		t.Fatalf("pull button is not spinning: %+v", pull.Bounds)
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

	tt := newWorkspaceTester(t, ws, 1180, 800)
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

	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	tt.Frame()
	n := len(tt.Remakes())

	// 连续三组忙碌/空闲切换（3 次 rev 变化、同一 250ms 窗口），仍不应
	// 触发卡片列表的结构重建。
	for range 3 {
		ws.projects.beginOp("D:/repos/a", "fetch")
		tt.Frame()
		ws.projects.finishOp("D:/repos/a", "fetch", nil)
		tt.Frame()
	}

	ws.projects.beginOp("D:/repos/a", "fetch")
	tt.Frame()
	tt.Frame()
	if tt.HasText("fetch 中…") {
		t.Fatalf("busy text badge should not exist: %q", tt.Texts())
	}
	btn, _ := tt.AccessNamed("fetch a")
	if !buttonSpins(t, tt, btn.Bounds) {
		t.Fatalf("busy button is not spinning: %+v", btn.Bounds)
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

	ws.projects.finishOp("D:/repos/a", "fetch", nil)
	tt.Frame()
	tt.Frame()
	if tt.HasText("fetch 中…") {
		t.Errorf("busy badge stuck after finish: %q", tt.Texts())
	}
	btn, _ = tt.AccessNamed("fetch a")
	if buttonSpins(t, tt, btn.Bounds) {
		t.Errorf("button still spinning after finish: %+v", btn.Bounds)
	}
	for _, name := range []string{"fetch a", "pull a"} {
		if info, ok := tt.AccessNamed(name); !ok || info.Disabled {
			t.Errorf("%q disabled = %v ok=%v, want enabled after finish", name, info.Disabled, ok)
		}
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

	tt := newWorkspaceTester(t, ws, 1180, 800)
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
func TestProjectCardFetchAllErrorsClearOnRefresh(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	gitInit(t, root+"/a")
	gitInit(t, root+"/b")

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	repos := git.FindRepos(root)
	ws.applyScanState(root, repos, git.CollectChanges(repos))
	ws.projects.applyFetchAllResults([]git.FetchResult{
		{Repo: repos[0]},
		{Repo: repos[1], Err: errors.New("boom")},
	})

	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	if tt.HasText("完成") || tt.HasText("失败") {
		t.Fatalf("texts = %q, want no batch status badges", tt.Texts())
	}
	card, ok := tt.AccessNamed("项目 b")
	if !ok || !strings.Contains(card.Description, "boom") {
		t.Fatalf("project b error description = %q, want failure info", card.Description)
	}
	// 项目名行右侧实画红色错误图标
	if !rectHasColor(tt, ui.Rect{X: card.Bounds.X, Y: card.Bounds.Y, W: card.Bounds.W, H: 22}, [3]uint8{0xdc, 0x26, 0x26}) {
		t.Fatalf("failure icon is not painted next to project name")
	}

	ws.refresh()
	tt.Frame()
	tt.Frame()
	if len(ws.projects.opErr) != 0 {
		t.Errorf("opErr = %v, want cleared by refresh", ws.projects.opErr)
	}
	if card, ok := tt.AccessNamed("项目 b"); !ok || strings.Contains(card.Description, "boom") {
		t.Errorf("failure info still shown after refresh: %+v", card)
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

	tt := newWorkspaceTester(t, ws, 1180, 800)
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

	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()

	scroll, ok := tt.AccessByRole(ui.RoleScroll, "")
	if !ok {
		t.Fatalf("project cards scroll view missing: %v", tt.AccessAll())
	}
	fetch, ok := tt.AccessNamed("fetch a")
	if !ok {
		t.Fatalf("card fetch button missing: %v", tt.AccessAll())
	}
	tk := ui.LightTheme()
	cardPadRight, cardPadLeft := tk.Space(2)+1, tk.Space(2.5)+1 // 卡片右/左内边距 + 选中/常态同宽 1px 描边
	gutter := testGutter()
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

	tt := newWorkspaceTester(t, ws, 1180, 800)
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
	// 右栏只剩项目卡，无文件树头行；当前卡片滚入视区（可见且在窗口内）。
	if info.Bounds.Y < 0 || info.Bounds.Y+info.Bounds.H > 800 {
		t.Errorf("active card bounds = %+v, want inside window after reveal", info.Bounds)
	}
	if ws.projects.reveal {
		t.Error("reveal should be consumed by active card on history entry")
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
	ws.projects.finishOp(ws.activeRepo, "fetch", errors.New("boom"))

	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	if tt.HasText("失败") {
		t.Fatalf("texts = %q, want no failure text badge (icon + hover only)", tt.Texts())
	}
	card, ok := tt.AccessNamed("项目 a")
	if !ok || !strings.Contains(card.Description, "fetch 失败：boom") {
		t.Fatalf("card description = %q, want fetch failure", card.Description)
	}
	iconRect := ui.Rect{X: card.Bounds.X, Y: card.Bounds.Y, W: card.Bounds.W, H: 22}
	if !rectHasColor(tt, iconRect, [3]uint8{0xdc, 0x26, 0x26}) {
		t.Fatalf("failure icon is not painted next to project name")
	}
	// 悬停错误图标展示完整失败正文
	pt := firstColorPoint(tt, iconRect, [3]uint8{0xdc, 0x26, 0x26})
	tt.MoveTo(pt)
	tt.Advance(700 * time.Millisecond)
	tt.Frame()
	if joined := strings.Join(tt.Texts(), "\n"); !strings.Contains(joined, "fetch 失败：boom") {
		t.Fatalf("failure icon hover tooltip missing: %q", joined)
	}
	ws.projects.clearResults()
	tt.Frame()
	if card, ok := tt.AccessNamed("项目 a"); !ok || strings.Contains(card.Description, "boom") {
		t.Errorf("failure info still shown after clear: %+v", card)
	}
}

// 没有仓库：项目区空态 + 全部 fetch 禁用；切到历史页也有空态。
func TestProjectCardsEmptyState(t *testing.T) {
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = "D:/empty"
	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	if !tt.HasText("没有找到 git 仓库") {
		t.Fatalf("texts = %q, want empty state", tt.Texts())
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
func TestProjectCardFetchAllDisabledWhileRunning(t *testing.T) {
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = "D:/repos"
	ws.repos = []git.Repo{{Path: "D:/repos/a", Name: "a", Rel: "a"}}
	ws.activeRepo = "D:/repos/a"
	ws.rebuildDerived()
	ws.projects.beginFetchAll()
	ws.fetchAll.start(ws.repos)

	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	info, ok := tt.AccessNamed("全部 fetch")
	if !ok || !info.Disabled {
		t.Fatalf("全部 fetch = %+v ok=%v, want disabled while running", info, ok)
	}
	if !ws.fetchAll.running || len(ws.fetchAll.items) != 1 {
		t.Fatalf("fetch state = %+v, want running", ws.fetchAll)
	}
}

// 最小窗口（1000×600）两页都能放下项目卡；历史页列表/详情不溢出。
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

	tt := newWorkspaceTester(t, ws, 1000, 600)
	tt.Frame()
	for _, want := range []string{"项目", "a", "b"} {
		if !tt.HasText(want) {
			t.Errorf("workspace texts = %q, want %q", tt.Texts(), want)
		}
	}
	for _, name := range []string{"项目 a", "项目 b", "隐藏项目栏"} {
		info, ok := tt.AccessNamed(name)
		if !ok || info.Bounds.W <= 0 || info.Bounds.H <= 0 {
			t.Fatalf("card %q not visible: %+v ok=%v", name, info, ok)
		}
		assertInsideWindow(t, tt, name, 1000, 600)
	}

	tt.Click("提交历史")
	tt.Frame()
	tt.Frame()
	for _, want := range []string{"提交历史", "搜索提交", "项目"} {
		if !tt.HasText(want) {
			t.Errorf("history texts = %q, want %q", tt.Texts(), want)
		}
	}
	for _, name := range []string{"搜索提交", "项目 a", "项目 b", "隐藏项目栏"} {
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
		}}}, "main", "", true, true},
		{"no upstream", map[string]repoBranch{repo: {ok: true, st: git.BranchStatus{
			Branch: "main",
		}}}, "main", "", true, false},
		{"ahead behind", map[string]repoBranch{repo: {ok: true, st: git.BranchStatus{
			Branch: "main", Upstream: "origin/main", Ahead: 2, Behind: 3,
		}}}, "main", "↓3 ↑2", false, false},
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
			if tc.wantGone && (!strings.Contains(v.tip, "上游已删除：") || !strings.Contains(v.tip, "pull 已禁用")) {
				t.Errorf("gone tip = %q, want upstream deleted explanation", v.tip)
			}
		})
	}
}

// 操作徽标占用 upstream 位，改动总数常显；结果清空后 track 恢复。
func TestProjectCardTrackAndChangeCountBothShown(t *testing.T) {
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

	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	if !tt.HasText("↑1") || !tt.HasText("2 个变更") {
		t.Fatalf("texts = %q, want track and change count both shown", tt.Texts())
	}
	if tt.HasText("完成") || tt.HasText("fetch 中…") {
		t.Errorf("texts = %q, want no operation status badge", tt.Texts())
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
func TestClearResultsClearsOpErr(t *testing.T) {
	p := repoPane{
		opErr: map[string]string{"r": "fetch 失败：boom"},
	}
	p.clearResults()
	if p.opErr != nil {
		t.Errorf("opErr = %v, want cleared", p.opErr)
	}
}

// buttonSpins 断言按钮区域在时间推进后会变化（Spinner 动画帧在动），
// 用来验证禁用态确实在转圈而不是静态灰按钮。
func buttonSpins(t *testing.T, tt *ui.Tester, r ui.Rect) bool {
	t.Helper()
	if r.W <= 0 || r.H <= 0 {
		return false
	}
	before := imageBytes(tt.Image(), r)
	tt.Advance(150 * time.Millisecond)
	after := imageBytes(tt.Image(), r)
	if len(before) != len(after) {
		t.Fatalf("image region size changed")
	}
	changed := 0
	for i := range before {
		if before[i] != after[i] {
			changed++
		}
	}
	return changed > 8
}

func imageBytes(img *image.RGBA, r ui.Rect) []byte {
	out := make([]byte, 0, int(r.W*r.H)*4)
	for y := int(r.Y); y < int(r.Y+r.H); y++ {
		for x := int(r.X); x < int(r.X+r.W); x++ {
			c := img.RGBAAt(x, y)
			out = append(out, c.R, c.G, c.B, c.A)
		}
	}
	return out
}

// rectHasColor 判断区域内是否画出了目标色的像素（小图标抗锯齿留阈值）。
func rectHasColor(tt *ui.Tester, r ui.Rect, want [3]uint8) bool {
	img := tt.Image()
	for y := int(r.Y); y < int(r.Y+r.H); y++ {
		for x := int(r.X); x < int(r.X+r.W); x++ {
			c := img.RGBAAt(x, y)
			dr, dg, db := int(c.R)-int(want[0]), int(c.G)-int(want[1]), int(c.B)-int(want[2])
			if dr*dr+dg*dg+db*db < 400 {
				return true
			}
		}
	}
	return false
}

func firstColorPoint(tt *ui.Tester, r ui.Rect, want [3]uint8) ui.Point {
	img := tt.Image()
	for y := int(r.Y); y < int(r.Y+r.H); y++ {
		for x := int(r.X); x < int(r.X+r.W); x++ {
			c := img.RGBAAt(x, y)
			dr, dg, db := int(c.R)-int(want[0]), int(c.G)-int(want[1]), int(c.B)-int(want[2])
			if dr*dr+dg*dg+db*db < 400 {
				return ui.Point{X: float32(x) + 0.5, Y: float32(y) + 0.5}
			}
		}
	}
	return ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}
}

// 上游已删除：不显示「上游已删除」文字，分支名本身标红，tooltip 补充说明。
func TestGoneUpstreamBranchNameRed(t *testing.T) {
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = "D:/repos"
	ws.repos = []git.Repo{{Path: "D:/repos/a", Name: "a", Rel: "a"}}
	ws.activeRepo = "D:/repos/a"
	ws.rebuildDerived()
	ws.projects.status = map[string]repoBranch{
		"D:/repos/a": {ok: true, st: git.BranchStatus{Branch: "main", Upstream: "origin/main", Gone: true}},
	}
	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	tt.Frame()
	if tt.HasText("上游已删除") {
		t.Fatalf("texts = %q, gone upstream should only be in tooltip/red branch", tt.Texts())
	}
	card, ok := tt.AccessNamed("项目 a")
	if !ok {
		t.Fatalf("card missing: %v", tt.AccessAll())
	}
	if !rectHasColor(tt, card.Bounds, [3]uint8{0xdc, 0x26, 0x26}) {
		t.Fatalf("gone branch name is not red: %+v", card.Bounds)
	}
	if v := ws.projects.branchView("D:/repos/a"); !strings.Contains(v.tip, "上游已删除：") || !strings.Contains(v.tip, "pull 已禁用") {
		t.Fatalf("gone tooltip = %q, want explanation", v.tip)
	}
}

// 分支行各元素（分支图标、分支名、待拉取/待push 计数、变更数）垂直对齐：
// 文本按布局盒中心比较（不依赖平台字体墨迹）；图标是平台无关的 SVG，
// 其墨迹中心只与行盒中心（=文本盒中心）比较。
func TestProjectCardBranchLineCentered(t *testing.T) {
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
		"D:/repos/a": {ok: true, st: git.BranchStatus{Branch: "main", Upstream: "origin/main", Ahead: 2, Behind: 3}},
	}
	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	tt.Frame()
	img := tt.Image()
	dark := func(r8, g8, b8 uint8) bool { return int(r8)+int(g8)+int(b8) < 480 }
	center := func(r ui.Rect) float32 { return inkCenterY(img, r, dark) }

	name, ok := tt.Find("main")
	if !ok {
		t.Fatalf("branch name missing: %q", tt.Texts())
	}
	track, ok := tt.Find("↓3 ↑2")
	if !ok {
		t.Fatalf("pull/push counts missing: %q", tt.Texts())
	}
	count, ok := tt.Find("2 个变更")
	if !ok {
		t.Fatalf("change count missing: %q", tt.Texts())
	}
	boxCenter := func(r ui.Rect) float32 { return r.Y + r.H/2 }
	want := boxCenter(name)
	for i, r := range []ui.Rect{track, count} {
		if got := boxCenter(r); abs32(got-want) > 0.75 {
			t.Errorf("branch line text %d box center Y = %.1f, want %.1f; rects: name=%+v track=%+v count=%+v",
				i, got, want, name, track, count)
		}
	}
	// 图标不可访问（装饰），用其绘制区域墨迹中心对照行盒中心；SVG 光栅
	// 跨平台一致，不受文本字体度量影响。
	icon := ui.Rect{X: name.X - 16, Y: name.Y, W: 12, H: name.H}
	if got := center(icon); abs32(got-want) > 1.5 {
		t.Errorf("branch icon ink center Y = %.1f, want row box center %.1f; rects: icon=%+v name=%+v", got, want, icon, name)
	}
}
