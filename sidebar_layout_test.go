package main

import (
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"zhimareview/internal/git"
)

// assertHeaderControlSameHeight 断言左栏头行分段控件（整框）与右侧开关同高
// 同顶边：两者并排，任一高出一截都显得没对齐。
func assertHeaderControlSameHeight(t *testing.T, tt *ui.Tester, toggle string) {
	t.Helper()
	group, ok := tt.AccessByRole(ui.RoleRadioGroup, "左栏视图")
	if !ok {
		t.Fatalf("left view segment missing: %v", tt.AccessAll())
	}
	ctl, ok := tt.AccessByRole(ui.RoleToggleButton, toggle)
	if !ok {
		t.Fatalf("left header toggle %q missing: %v", toggle, tt.AccessAll())
	}
	if abs32(group.Bounds.H-ctl.Bounds.H) > 0.5 {
		t.Errorf("%s height = %.2f, segment height = %.2f, want equal",
			toggle, ctl.Bounds.H, group.Bounds.H)
	}
}

// 左栏默认 diff 视图；右侧文件视图只在切换后挂载，隐藏时不渲染也不读取目录。
func TestLeftSidebarViewSwitch(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	gitInit(t, root)
	write(t, root+"/tree-only.txt", "clean\n")
	gitRun(t, root, "add", ".")
	gitRun(t, root, "commit", "-m", "clean file")
	write(t, root+"/base.txt", "base\nchanged\n")

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	repos := git.FindRepos(root)
	ws.applyScanState(root, repos, git.CollectChanges(repos))

	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	tt.Frame()

	if ws.leftView != leftViewDiff {
		t.Fatalf("default leftView = %q, want diff", ws.leftView)
	}
	if slices.Contains(tt.Texts(), "文件") {
		t.Fatalf("file header rendered in default diff view: %q", tt.Texts())
	}
	if tt.HasText("tree-only.txt") {
		t.Fatalf("hidden file tree rendered before switching: %q", tt.Texts())
	}
	if len(ws.dirs.cache) != 0 {
		t.Fatalf("default diff view read dirs: %v", ws.dirs.cache)
	}
	if !tt.HasText("base.txt") || !tt.HasText("未暂存") {
		t.Fatalf("diff rows missing in default view: %q", tt.Texts())
	}
	// 两档分段控件（差异/目录）+ 右侧上下文开关；默认选中差异，控件
	// 完整落在左栏头行内（不被窄栏裁掉、不撑高头行）
	checkHeaderFit := func() {
		t.Helper()
		for _, label := range []string{"差异", "目录", "diff 布局"} {
			info, ok := tt.AccessNamed(label)
			if !ok {
				t.Fatalf("left header control %q missing", label)
			}
			r := info.Bounds
			if r.X < 0 || r.X+r.W > ws.leftSizeSig.Peek() {
				t.Errorf("%q bounds = %+v, want inside left sidebar width %.0f", label, r, ws.leftSizeSig.Peek())
			}
			if r.Y < 44-1 || r.Y+r.H > 44+30+1 {
				t.Errorf("%q bounds = %+v, want inside 30px header row below 44px top bar", label, r)
			}
		}
		assertHeaderControlSameHeight(t, tt, "diff 布局")
	}
	assertLeftViewMode(t, tt, "差异")
	checkHeaderFit()
	// 扫描中的统计文案不把控件挤出侧栏
	ws.setScanning(true)
	bumpSig(&ws.tree.rev)
	tt.Frame()
	checkHeaderFit()
	ws.setScanning(false)
	bumpSig(&ws.tree.rev)
	tt.Frame()
	for _, old := range []string{"切换左栏视图", "切换列表布局"} {
		if _, ok := tt.AccessNamed(old); ok {
			t.Errorf("old icon button %q still mounted", old)
		}
	}

	if err := tt.Click("目录"); err != nil {
		t.Fatalf("click 目录: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if ws.leftView != leftViewFiles {
		t.Fatalf("leftView = %q, want files", ws.leftView)
	}
	assertLeftViewMode(t, tt, "目录")
	assertHeaderControlSameHeight(t, tt, "flat 模式")
	if !slices.Contains(tt.Texts(), "文件") {
		t.Fatalf("file header missing after switch: %q", tt.Texts())
	}
	if !tt.HasText("tree-only.txt") {
		t.Fatalf("file tree rows missing after switch: %q", tt.Texts())
	}
	if tt.HasText("未暂存") {
		t.Fatalf("diff view still rendered while files active: %q", tt.Texts())
	}
	if _, cached := ws.dirs.cache[root]; !cached {
		t.Fatalf("file view activation did not load root dirs: %v", ws.dirs.cache)
	}

	// 历史页不涉及左栏文件视图：切过去不显示文件头行/文件树，切回工作区
	// 仍保留原左栏文件视图与缓存。
	if err := tt.Click("提交历史"); err != nil {
		t.Fatalf("click history tab: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if slices.Contains(tt.Texts(), "文件") || tt.HasText("tree-only.txt") {
		t.Fatalf("history page rendered file tree view: %q", tt.Texts())
	}
	if !tt.HasText("搜索提交") {
		t.Fatalf("history content missing: %q", tt.Texts())
	}
	if err := tt.Click("工作区"); err != nil {
		t.Fatalf("click workspace tab: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if ws.leftView != leftViewFiles || !tt.HasText("tree-only.txt") {
		t.Fatalf("returning to workspace lost file view: leftView=%q texts=%q", ws.leftView, tt.Texts())
	}
	assertLeftViewMode(t, tt, "目录")

	// 切回差异：文件视图完全卸载，层级树恢复
	if err := tt.Click("差异"); err != nil {
		t.Fatalf("click 差异: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if ws.leftView != leftViewDiff || ws.tree.layout {
		t.Fatalf("leftView=%q layout=%v, want diff tree", ws.leftView, ws.tree.layout)
	}
	if slices.Contains(tt.Texts(), "文件") || tt.HasText("tree-only.txt") {
		t.Fatalf("file view still rendered after switching back: %q", tt.Texts())
	}
	assertLeftViewMode(t, tt, "差异")

	// 差异右侧的「列表」开关：按下切平铺列表，再按回层级树，分段保持差异
	layoutToggle := func() ui.AccessInfo {
		t.Helper()
		info, ok := tt.AccessByRole(ui.RoleToggleButton, "diff 布局")
		if !ok {
			t.Fatalf("diff layout toggle missing: %v", tt.AccessAll())
		}
		return info
	}
	if layoutToggle().Checked {
		t.Fatal("diff layout toggle should be unpressed in tree layout")
	}
	tt.ClickAt(layoutToggle().Bounds.Center())
	tt.Frame()
	tt.Frame()
	if !ws.tree.layout {
		t.Fatal("clicking 列表 did not switch to flat list")
	}
	if !layoutToggle().Checked {
		t.Error("diff layout toggle should be pressed in list layout")
	}
	assertLeftViewMode(t, tt, "差异")
	tt.ClickAt(layoutToggle().Bounds.Center())
	tt.Frame()
	tt.Frame()
	if ws.tree.layout {
		t.Fatal("clicking 列表 again did not switch back to tree")
	}
	if layoutToggle().Checked {
		t.Error("diff layout toggle should be unpressed back in tree layout")
	}
	assertLeftViewMode(t, tt, "差异")
}

// 文件视图隐藏时 watch 的目录重读不触发；切回文件视图时统一刷新旧缓存，
// 可复用的目录状态保持统一归属（不另起一份隐藏视图数据）。
func TestHiddenFileViewSkipsDirReload(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	sub := root + "/sub"
	write(t, root+"/real.txt", "x")
	write(t, sub+"/child.txt", "y")
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	ws.applyScanState(root, nil, nil)
	if len(ws.dirs.cache) != 0 || len(ws.dirs.rows) != 0 {
		t.Fatalf("default diff view loaded dirs: cache=%v rows=%+v", ws.dirs.cache, ws.dirs.rows)
	}

	// 模拟曾切到文件视图留下根与已展开子目录的旧缓存，随后切回 diff 并收到 watch 事件。
	ws.setLeftView(leftViewFiles)
	ws.toggleDir(sub)
	ws.setLeftView(leftViewDiff)
	ws.dirs.cache = map[string][]fsEntry{
		root: {{name: "stale.txt", abs: root + "/stale.txt"}},
		sub:  {{name: "stale-child.txt", abs: sub + "/stale-child.txt"}},
	}
	ws.dirs.rebuildRows(root, nil)
	ws.handleFsEvents(root, []string{"."})
	if entries := ws.dirs.cache[root]; len(entries) != 1 || entries[0].name != "stale.txt" {
		t.Fatalf("hidden file view reloaded root dirs on watch event: %+v", entries)
	}
	if entries := ws.dirs.cache[sub]; len(entries) != 1 || entries[0].name != "stale-child.txt" {
		t.Fatalf("hidden file view reloaded sub dir on watch event: %+v", entries)
	}

	// 切回文件视图：统一激活入口刷新根与已展开缓存目录。
	ws.setLeftView(leftViewFiles)
	hasEntry := func(entries []fsEntry, name string) bool {
		for _, e := range entries {
			if e.name == name {
				return true
			}
		}
		return false
	}
	entries := ws.dirs.cache[root]
	if !hasEntry(entries, "real.txt") || hasEntry(entries, "stale.txt") {
		t.Fatalf("file view activation did not refresh stale root cache: %+v", entries)
	}
	subEntries := ws.dirs.cache[sub]
	if !hasEntry(subEntries, "child.txt") || hasEntry(subEntries, "stale-child.txt") {
		t.Fatalf("file view activation did not refresh stale expanded subdir cache: %+v", subEntries)
	}
}

// 历史页不挂载文件列表视图：停在历史页时 watch 不重读目录；切回工作区且
// 左栏仍是文件视图时统一刷新根与已展开缓存目录。
func TestHistoryPageSkipsDirReloadAndRefreshesOnReturn(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	sub := root + "/sub"
	write(t, root+"/real.txt", "x")
	write(t, sub+"/child.txt", "y")
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	ws.applyScanState(root, nil, nil)
	ws.setLeftView(leftViewFiles)
	ws.toggleDir(sub)
	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	tt.Frame()

	write(t, root+"/late.txt", "z")
	if err := tt.Click("提交历史"); err != nil {
		t.Fatalf("click history tab: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if ws.mainTab != 1 {
		t.Fatalf("mainTab = %d, want history page", ws.mainTab)
	}
	ws.handleFsEvents(root, []string{"."})
	for _, e := range ws.dirs.cache[root] {
		if e.name == "late.txt" {
			t.Fatalf("history page reloaded dirs on watch event: %+v", ws.dirs.cache[root])
		}
	}

	if err := tt.Click("工作区"); err != nil {
		t.Fatalf("click workspace tab: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if ws.mainTab != 0 {
		t.Fatalf("mainTab = %d, want workspace page", ws.mainTab)
	}
	foundCache := false
	for _, e := range ws.dirs.cache[root] {
		if e.name == "late.txt" {
			foundCache = true
		}
	}
	if !foundCache || !tt.HasText("late.txt") {
		t.Fatalf("returning to workspace did not refresh file view: cache=%+v texts=%q", ws.dirs.cache[root], tt.Texts())
	}
}

// 面板头行与历史工具行必须消费 ScrollbarGutter 令牌：自定义主题的滚动条
// 轨道宽（16，默认 12）下，头行文字左内边距、工具行搜索框与提交行缩进都跟
// 随主题变化，不落在硬编码的 12。
func TestPanelHeadersFollowScrollbarGutterToken(t *testing.T) {
	th := testThemeWithScrollbar(10)
	gutter := ui.ScrollbarStyle{}.Resolve(th).TrackWidth
	if gutter == testGutter() {
		t.Fatalf("custom theme gutter = %v, want distinct from default %v", gutter, testGutter())
	}

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = "D:/repos"
	ws.repos = []git.Repo{{Path: "D:/repos/a", Name: "a", Rel: "a"}}
	ws.activeRepo = "D:/repos/a"
	ws.rebuildDerived()
	tt := newThemedWorkspaceTester(t, ws, 1180, 800, th)
	tt.Frame()
	tt.Frame()

	diff, ok := tt.Find("diff")
	if !ok {
		t.Fatalf("diff header missing: %q", tt.Texts())
	}
	if abs32(diff.X-gutter) > 0.5 {
		t.Errorf("diff header left inset = %.1f, want %.1f (ScrollbarGutter token)", diff.X, gutter)
	}
	proj, ok := tt.Find("项目")
	if !ok {
		t.Fatalf("project header missing: %q", tt.Texts())
	}
	scroll, ok := tt.AccessByRole(ui.RoleScroll, "")
	if !ok {
		t.Fatalf("project cards scroll missing: %v", tt.AccessAll())
	}
	if gap := proj.X - scroll.Bounds.X; abs32(gap-gutter) > 0.5 {
		t.Errorf("project header left inset = %.1f, want %.1f (ScrollbarGutter token)", gap, gutter)
	}
	card, ok := tt.AccessNamed("项目 a")
	if !ok {
		t.Fatalf("project card missing: %v", tt.AccessAll())
	}
	if gap, want := card.Bounds.X-scroll.Bounds.X, gutter+th.Space(2.5)+1; abs32(gap-want) > 0.5 {
		t.Errorf("card left inset = %.1f, want %.1f (bar track + card padding)", gap, want)
	}
	fetch, ok := tt.AccessNamed("fetch a")
	if !ok {
		t.Fatalf("fetch button missing: %v", tt.AccessAll())
	}
	if gap, want := scroll.Bounds.X+scroll.Bounds.W-(fetch.Bounds.X+fetch.Bounds.W), gutter+th.Space(2)+1; abs32(gap-want) > 0.5 {
		t.Errorf("card right gutter = %.1f, want %.1f (bar track + card padding)", gap, want)
	}

	ws2 := newWorkspace(nil)
	ws2.setMode("work")
	ws2.root = "D:/repos"
	ws2.setMainTab(1)
	ws2.hist.sel = 0
	ws2.repos = []git.Repo{{Path: "D:/repos/a", Name: "a", Rel: "a"}}
	ws2.activeRepo = "D:/repos/a"
	ws2.rebuildDerived()
	ws2.hist.all = []git.CommitRow{{
		Hash:      "abc123def456",
		ShortHash: "abc123d",
		Author:    "alice",
		Date:      "2026-11-16",
		Subject:   "fix: sample subject",
	}}
	ws2.hist.commits = ws2.hist.all
	ws2.setCommits()
	ws2.hist.done = true
	ws2.hist.loading = true
	tt2 := newThemedWorkspaceTester(t, ws2, 1180, 800, th)
	tt2.Frame()

	search, ok := tt2.AccessNamed("搜索提交")
	if !ok {
		t.Fatalf("history search field missing: %v", tt2.AccessAll())
	}
	list, ok := tt2.AccessByRole(ui.RoleList, "")
	if !ok {
		t.Fatalf("commit list missing: %v", tt2.AccessAll())
	}
	if gap := search.Bounds.X - list.Bounds.X; abs32(gap-gutter) > 0.5 {
		t.Errorf("history toolbar left inset = %.1f, want %.1f (ScrollbarGutter token)", gap, gutter)
	}
	row, ok := tt2.AccessByRole(ui.RoleListItem, "abc123d fix: sample subject")
	if !ok {
		t.Fatalf("commit row missing: %v", tt2.AccessAll())
	}
	if gap := row.Bounds.X - list.Bounds.X; abs32(gap-gutter) > 0.5 {
		t.Errorf("commit row left inset = %.1f, want %.1f (ScrollbarGutter token)", gap, gutter)
	}
}

// 文件视图激活时根已有缓存但带失败标记：仍按 dirReloadTargets 刷新根与
// 已展开缓存目录，不只重试根。
func TestEnsureDirViewRefreshesCachedChildrenOnRootFailure(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	sub := root + "/sub"
	write(t, root+"/child.txt", "x")
	write(t, sub+"/old.txt", "y")
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	ws.applyScanState(root, nil, nil)
	ws.setLeftView(leftViewFiles)
	ws.toggleDir(sub)
	ws.setLeftView(leftViewDiff)

	write(t, root+"/new.txt", "z")
	write(t, sub+"/fresh.txt", "w")
	ws.dirs.fail[root] = "previous failure"
	ws.setLeftView(leftViewFiles)
	rootHasNew, subHasFresh := false, false
	for _, e := range ws.dirs.cache[root] {
		if e.name == "new.txt" {
			rootHasNew = true
		}
	}
	for _, e := range ws.dirs.cache[sub] {
		if e.name == "fresh.txt" {
			subHasFresh = true
		}
	}
	if !rootHasNew || !subHasFresh {
		t.Fatalf("activation with failed root cache: root new=%v sub fresh=%v cache=%+v",
			rootHasNew, subHasFresh, ws.dirs.cache)
	}
}

// 文件视图激活时根加载在途：不跳过已展开且已缓存的子目录刷新。
func TestEnsureDirViewRefreshesCachedChildrenWhileRootLoading(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	sub := root + "/sub"
	write(t, root+"/child.txt", "x")
	write(t, sub+"/old.txt", "y")
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	ws.applyScanState(root, nil, nil)
	ws.setLeftView(leftViewFiles)
	ws.toggleDir(sub)
	ws.setLeftView(leftViewDiff)

	write(t, sub+"/fresh.txt", "w")
	ws.dirs.loading[root] = true
	ws.setLeftView(leftViewFiles)
	found := false
	for _, e := range ws.dirs.cache[sub] {
		if e.name == "fresh.txt" {
			found = true
		}
	}
	if !found {
		t.Fatalf("root loading skipped cached child refresh: %+v", ws.dirs.cache[sub])
	}
}

// 目录数据仍由统一归属维护：文件视图隐藏时扫描/合并改变改动模型，目录行
// 与状态色聚合仍随共享 changes 重建（不另起隐藏视图数据），视图侧不渲染。
func TestHiddenFileViewSharesDirRows(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	write(t, root+"/demo/app.go", "x")
	repos := []git.Repo{{Path: root, Name: "repo", Rel: ""}}
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	ws.applyScanState(root, repos, nil)

	// 先在文件视图加载共享目录行，再切回默认 diff 隐藏。
	ws.setLeftView(leftViewFiles)
	ws.setLeftView(leftViewDiff)
	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()

	// 隐藏状态下模型变化：统一派生入口重建目录行与状态色聚合。
	changes := []git.Change{{RepoPath: root, Path: "demo/app.go", Section: "unstaged", Code: "M"}}
	ws.applyScanState(root, repos, changes)
	tt.Frame()
	found := false
	for _, r := range ws.dirs.rows {
		if r.label == "demo" && r.branch {
			found = true
			if r.rank != rankMod || r.count != 1 {
				t.Errorf("hidden dir row demo = rank %d count %d, want rank %d count 1", r.rank, r.count, rankMod)
			}
		}
	}
	if !found {
		t.Fatalf("hidden dir rows missing demo after model change: %+v", ws.dirs.rows)
	}
	if ws.leftView != leftViewDiff || slices.Contains(tt.Texts(), "文件") {
		t.Fatalf("hidden file view rendered: leftView=%q texts=%q", ws.leftView, tt.Texts())
	}
}

// 右栏只剩项目列表，顶栏最右 icon 切换显示/隐藏；隐藏时不挂载卡片内容，
// 展开恢复宽度与项目列表；工作区与提交历史页共用该按钮。
func TestProjectSidebarCollapseToggle(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	gitInit(t, root+"/a")
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	found := git.FindRepos(root)
	repos := append([]git.Repo{}, found...)
	for i := range 18 {
		name := fmt.Sprintf("r%02d", i)
		repos = append(repos, git.Repo{Path: root + "/" + name, Name: name, Rel: name})
	}
	ws.applyScanState(root, repos, git.CollectChanges(repos))
	savedRepo := ws.activeRepo
	ws.projects.opErr = map[string]string{savedRepo: "sentinel op result"}

	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("项目") || !tt.HasText("全部 fetch") {
		t.Fatalf("project sidebar missing by default: %q", tt.Texts())
	}
	if _, ok := tt.AccessNamed("项目 a"); !ok {
		t.Fatalf("project card missing by default: %v", tt.AccessAll())
	}
	width := ws.rightSizeSig.Peek()
	splitterCount := func() int {
		n := 0
		for _, info := range tt.AccessAll() {
			if info.Role == ui.RoleSplitter {
				n++
			}
		}
		return n
	}
	expandedSplitters := splitterCount()
	if expandedSplitters < 2 {
		t.Fatalf("splitters = %d, want page split + sidebar split", expandedSplitters)
	}
	landing, ok := tt.Find("工作区干净")
	if !ok {
		t.Fatalf("landing state missing: %q", tt.Texts())
	}
	beforeCenter := landing.X + landing.W/2

	// 滚动位置与远程操作结果属于 Go 侧状态，收起/展开后必须保留。
	ws.projects.scroll.ScrollTo(0, 100)
	tt.Frame()
	tt.Frame()
	savedScroll := ws.projects.scroll.Y()
	if savedScroll <= 0 {
		t.Fatalf("project cards scroll did not move: Y=%v MaxY=%v", savedScroll, ws.projects.scroll.MaxY())
	}

	if err := tt.Click("隐藏项目栏"); err != nil {
		t.Fatalf("click hide project sidebar: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if !ws.rightCollapsed {
		t.Fatal("rightCollapsed = false after hide")
	}
	if tt.HasText("全部 fetch") {
		t.Fatalf("project cards still rendered while collapsed: %q", tt.Texts())
	}
	if _, ok := tt.AccessNamed("项目 a"); ok {
		t.Fatal("project card still mounted while collapsed")
	}
	if ws.rightSizeSig.Peek() != width {
		t.Fatalf("collapsed changed saved width %v -> %v", width, ws.rightSizeSig.Peek())
	}
	if got := splitterCount(); got != expandedSplitters-1 {
		t.Errorf("splitters while collapsed = %d, want %d (page split divider hidden)", got, expandedSplitters-1)
	}
	landing, ok = tt.Find("工作区干净")
	if !ok {
		t.Fatalf("main content missing while collapsed: %q", tt.Texts())
	}
	if shift := landing.X + landing.W/2 - beforeCenter; shift < width/2-5 {
		t.Errorf("main content shifted %.1f, want >= %.1f (right pane width reclaimed)", shift, width/2-5)
	}

	if err := tt.Click("显示项目栏"); err != nil {
		t.Fatalf("click show project sidebar: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if ws.rightCollapsed {
		t.Fatal("rightCollapsed = true after show")
	}
	if ws.rightSizeSig.Peek() != width {
		t.Fatalf("reopening changed width %v -> %v", width, ws.rightSizeSig.Peek())
	}
	if _, ok := tt.AccessNamed("项目 a"); !ok {
		t.Fatalf("project card missing after expanding on workspace: %v", tt.AccessAll())
	}
	if got := splitterCount(); got != expandedSplitters {
		t.Errorf("splitters after expanding = %d, want %d", got, expandedSplitters)
	}
	landing, ok = tt.Find("工作区干净")
	if !ok || abs32(landing.X+landing.W/2-beforeCenter) > 2 {
		t.Errorf("main content not restored after expanding: %+v ok=%v, want center %.1f", landing, ok, beforeCenter)
	}
	if got := ws.projects.scroll.Y(); abs32(got-savedScroll) > 0.5 {
		t.Errorf("project cards scroll Y = %.1f after round trip, want %.1f", got, savedScroll)
	}
	if ws.activeRepo != savedRepo || ws.projects.opErr[savedRepo] != "sentinel op result" {
		t.Errorf("Go state lost after round trip: activeRepo=%q opErr=%q", ws.activeRepo, ws.projects.opErr[savedRepo])
	}

	// 切到历史页验证同一顶栏按钮也能收起/展开，且历史内容（选中提交与详情）
	// 不重挂、不丢失。
	if err := tt.Click("提交历史"); err != nil {
		t.Fatalf("click history tab: %v", err)
	}
	tt.Frame()
	tt.Frame()
	waitFor(t, func() bool { return len(ws.hist.commits) > 0 }, 5*time.Second, "history commits not loaded")
	commit := ws.hist.commits[0]
	if err := tt.Click(commit.ShortHash); err != nil {
		t.Fatalf("click commit row: %v", err)
	}
	tt.Frame()
	tt.Frame()
	waitFor(t, func() bool { return !ws.hist.detailLoading && ws.hist.detailText != "" }, 5*time.Second, "commit detail not loaded")
	tt.Frame()
	if ws.hist.selSig.Peek() != commit.Hash || !tt.HasText("搜索提交") || !tt.HasText("base.txt") {
		t.Fatalf("history selection/detail missing before collapse: sel=%q texts=%q", ws.hist.selSig.Peek(), tt.Texts())
	}

	ws.projects.scroll.ScrollTo(0, 100)
	tt.Frame()
	tt.Frame()
	historyScroll := ws.projects.scroll.Y()
	if historyScroll <= 0 {
		t.Fatalf("project cards scroll did not move on history: Y=%v MaxY=%v", historyScroll, ws.projects.scroll.MaxY())
	}
	if err := tt.Click("隐藏项目栏"); err != nil {
		t.Fatalf("click hide on history: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if tt.HasText("全部 fetch") {
		t.Fatalf("project sidebar still rendered on history after hide: %q", tt.Texts())
	}
	if got := splitterCount(); got != expandedSplitters-1 {
		t.Errorf("splitters on history while collapsed = %d, want %d", got, expandedSplitters-1)
	}
	if !tt.HasText("搜索提交") || !tt.HasText("base.txt") || ws.hist.selSig.Peek() != commit.Hash {
		t.Errorf("history content lost while hiding sidebar: sel=%q texts=%q", ws.hist.selSig.Peek(), tt.Texts())
	}

	if err := tt.Click("显示项目栏"); err != nil {
		t.Fatalf("click show project sidebar on history: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if ws.rightCollapsed {
		t.Fatal("rightCollapsed = true after show on history")
	}
	if ws.rightSizeSig.Peek() != width {
		t.Fatalf("reopening on history changed width %v -> %v", width, ws.rightSizeSig.Peek())
	}
	if _, ok := tt.AccessNamed("项目 a"); !ok {
		t.Fatalf("project card missing after expanding on history: %v", tt.AccessAll())
	}
	if got := splitterCount(); got != expandedSplitters {
		t.Errorf("splitters on history after expanding = %d, want %d", got, expandedSplitters)
	}
	if !tt.HasText("搜索提交") || !tt.HasText("base.txt") || ws.hist.selSig.Peek() != commit.Hash {
		t.Errorf("history content lost while expanding sidebar: sel=%q texts=%q", ws.hist.selSig.Peek(), tt.Texts())
	}
	if got := ws.projects.scroll.Y(); abs32(got-historyScroll) > 0.5 {
		t.Errorf("project cards scroll Y = %.1f after history round trip, want %.1f", got, historyScroll)
	}
	if ws.activeRepo != savedRepo || ws.projects.opErr[savedRepo] != "sentinel op result" {
		t.Errorf("Go state lost after history round trip: activeRepo=%q opErr=%q", ws.activeRepo, ws.projects.opErr[savedRepo])
	}
}

// 右栏收起时卡片子树不挂载，渲染帧的分支状态补读不触发；展开重新挂载后
// 由同一 ensureStatuses 入口补读。
func TestCollapsedProjectSidebarSkipsStatusLoad(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	gitInit(t, root)

	q := &testQueue{}
	ws := newWorkspace(nil)
	ws.post = q.post
	ws.setMode("work")
	ws.root = root
	repos := git.FindRepos(root)
	ws.applyScanState(root, repos, git.CollectChanges(repos))
	ws.setRightCollapsed(true)

	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	tt.Frame()
	if q.pending() != 0 || ws.projects.statusLoading || len(ws.projects.status) != 0 {
		t.Fatalf("collapsed sidebar triggered status load: pending=%d loading=%v status=%v",
			q.pending(), ws.projects.statusLoading, ws.projects.status)
	}

	if err := tt.Click("显示项目栏"); err != nil {
		t.Fatalf("click show project sidebar: %v", err)
	}
	tt.Frame()
	tt.Frame()
	waitFor(t, func() bool {
		q.drain()
		st, ok := ws.projects.status[root]
		return ok && st.ok && st.st.Branch == "main"
	}, 5*time.Second, "expanded sidebar did not load branch status")
}
