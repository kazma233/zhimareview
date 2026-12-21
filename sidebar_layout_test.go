package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"zhimareview/internal/git"
)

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

	tt := newWorkspaceTester(ws, 1180, 800)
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

	if err := tt.Click("切换左栏视图"); err != nil {
		t.Fatalf("click left view toggle: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if ws.leftView != leftViewFiles {
		t.Fatalf("leftView = %q, want files", ws.leftView)
	}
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

	// 切回 diff：文件视图完全卸载，diff 树/列表按钮仍支持反复点击。
	if err := tt.Click("切换左栏视图"); err != nil {
		t.Fatalf("click left view toggle back: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if ws.leftView != leftViewDiff {
		t.Fatalf("leftView = %q, want diff", ws.leftView)
	}
	if slices.Contains(tt.Texts(), "文件") || tt.HasText("tree-only.txt") {
		t.Fatalf("file view still rendered after switching back: %q", tt.Texts())
	}
	if err := tt.Click("切换列表布局"); err != nil {
		t.Fatalf("click layout toggle: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if !ws.tree.layout {
		t.Fatal("layout toggle did not switch to flat list")
	}
	if err := tt.Click("切换列表布局"); err != nil {
		t.Fatalf("click layout toggle again: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if ws.tree.layout {
		t.Fatal("layout toggle did not switch back to tree")
	}
}

// 文件视图隐藏时 watch 的目录重读不触发；切回文件视图时统一刷新旧缓存，
// 可复用的目录状态保持统一归属（不另起一份隐藏视图数据）。
func TestHiddenFileViewSkipsDirReload(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	if err := os.WriteFile(filepath.Join(root, "real.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	ws.applyScanState(root, nil, nil)
	if len(ws.dirs.cache) != 0 || len(ws.dirs.rows) != 0 {
		t.Fatalf("default diff view loaded dirs: cache=%v rows=%+v", ws.dirs.cache, ws.dirs.rows)
	}

	// 模拟曾切到文件视图留下的旧缓存，随后切回 diff 并收到 watch 事件。
	ws.setLeftView(leftViewFiles)
	ws.setLeftView(leftViewDiff)
	ws.dirs.cache = map[string][]fsEntry{root: {{name: "stale.txt", abs: root + "/stale.txt"}}}
	ws.dirs.rebuildRows(root, nil)
	ws.handleFsEvents(root, []string{"."})
	if entries := ws.dirs.cache[root]; len(entries) != 1 || entries[0].name != "stale.txt" {
		t.Fatalf("hidden file view reloaded dirs on watch event: %+v", entries)
	}

	// 切回文件视图：统一激活入口刷新已缓存目录。
	ws.setLeftView(leftViewFiles)
	entries := ws.dirs.cache[root]
	if len(entries) != 1 || entries[0].name != "real.txt" {
		t.Fatalf("file view activation did not refresh stale cache: %+v", entries)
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
	repos := git.FindRepos(root)
	ws.applyScanState(root, repos, git.CollectChanges(repos))

	tt := newWorkspaceTester(ws, 1180, 800)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("项目") || !tt.HasText("全部 fetch") {
		t.Fatalf("project sidebar missing by default: %q", tt.Texts())
	}
	if _, ok := tt.AccessNamed("项目 a"); !ok {
		t.Fatalf("project card missing by default: %v", tt.AccessAll())
	}
	width := ws.rightSizeSig.Peek()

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
	// 主内容仍在：切到历史页验证同一顶栏按钮也能展开/收起。
	tt.Click("提交历史")
	tt.Frame()
	tt.Frame()
	if !tt.HasText("搜索提交") {
		t.Fatalf("history content missing after collapsing sidebar: %q", tt.Texts())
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
		t.Fatalf("project card missing after expanding on history: %v", tt.AccessAll())
	}
	// 历史页收起再展开仍可用，且不影响提交列表。
	if err := tt.Click("隐藏项目栏"); err != nil {
		t.Fatalf("click hide on history: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if tt.HasText("全部 fetch") {
		t.Fatalf("project sidebar still rendered on history after hide: %q", tt.Texts())
	}
	if !tt.HasText("搜索提交") {
		t.Fatalf("history content disappeared while hiding sidebar: %q", tt.Texts())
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

	tt := newWorkspaceTester(ws, 1180, 800)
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
