package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"zhimareview/internal/git"
)

// dirFileChain：从 workspace 根到文件父目录的目录链，目标必须在根下有合法
// 分段；根仓库直接承载文件时链只有 root。
func TestDirFileChain(t *testing.T) {
	cases := []struct {
		name  string
		root  string
		abs   string
		chain []string
		ok    bool
	}{
		{
			name:  "nested local file",
			root:  "D:/repos",
			abs:   "D:/repos/deep/dir/app.go",
			chain: []string{"D:/repos", "D:/repos/deep", "D:/repos/deep/dir"},
			ok:    true,
		},
		{
			name:  "file directly under root",
			root:  "D:/repos",
			abs:   "D:/repos/app.go",
			chain: []string{"D:/repos"},
			ok:    true,
		},
		{
			name:  "remote spec root",
			root:  "ssh://u@h:2222/home/tester",
			abs:   "ssh://u@h:2222/home/tester/src/a.go",
			chain: []string{"ssh://u@h:2222/home/tester", "ssh://u@h:2222/home/tester/src"},
			ok:    true,
		},
		{name: "outside root", root: "D:/repos", abs: "D:/other/a.go"},
		{name: "root prefix boundary", root: "D:/repo", abs: "D:/repos/a.go"},
		{name: "equal root", root: "D:/repos", abs: "D:/repos"},
		{name: "trailing slash", root: "D:/repos", abs: "D:/repos/deep/"},
		{name: "dot segment", root: "D:/repos", abs: "D:/repos/./a.go"},
	}
	for _, tc := range cases {
		got, ok := dirFileChain(tc.root, tc.abs)
		if ok != tc.ok || (ok && !slices.Equal(got, tc.chain)) {
			t.Errorf("%s: chain=%v ok=%v, want %v ok=%v", tc.name, got, ok, tc.chain, tc.ok)
		}
	}
}

// locateFixture 建根仓库与嵌套改动文件 deep/dir/app.go。
func locateFixture(t *testing.T) (string, *workspace) {
	t.Helper()
	root := filepath.ToSlash(t.TempDir())
	gitInit(t, root)
	write(t, root+"/deep/dir/app.go", "v1\n")
	gitRun(t, root, "add", "deep/dir/app.go")
	gitRun(t, root, "commit", "-m", "add app")
	write(t, root+"/deep/dir/app.go", "v1\nv2\n")

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	repos := git.FindRepos(root)
	ws.applyScanState(root, repos, git.CollectChanges(repos))
	if ws.changeForAbs(root+"/deep/dir/app.go") == nil {
		t.Fatalf("changes = %+v, want deep/dir/app.go", ws.changes)
	}
	return root, ws
}

// diff 文件行右键定位到文件列表：切到文件视图、懒加载并展开祖先目录、
// 选中并滚动到目标文件；不打开/不关闭主区 diff；文件树自己的菜单不重复提供。
func TestDiffFileLocateInFileList(t *testing.T) {
	root, ws := locateFixture(t)
	change := *ws.changeForAbs(root + "/deep/dir/app.go")
	ws.openDiff(change)
	waitDiffLoaded(t, ws)

	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	tt.Frame()

	if err := tt.RightClick("app.go"); err != nil {
		t.Fatal(err)
	}
	items := tt.Menu()
	if !slices.Contains(items, "在文件列表中定位") {
		t.Fatalf("diff file menu = %v, want locate item", items)
	}
	tt.CloseMenu()
	if err := tt.RightClick("app.go"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("在文件列表中定位"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	tt.Frame()

	target := root + "/deep/dir/app.go"
	if ws.leftView != leftViewFiles {
		t.Fatalf("leftView = %q, want files", ws.leftView)
	}
	if !ws.dirs.expanded[root+"/deep"] || !ws.dirs.expanded[root+"/deep/dir"] {
		t.Fatalf("expanded = %v, want deep and deep/dir expanded", ws.dirs.expanded)
	}
	for _, dir := range []string{root, root + "/deep", root + "/deep/dir"} {
		if _, cached := ws.dirs.cache[dir]; !cached {
			t.Errorf("dir %q not loaded: cache=%v", dir, ws.dirs.cache)
		}
	}
	if ws.dirs.locate.target != "" {
		t.Errorf("locate pending not consumed: %q", ws.dirs.locate.target)
	}
	if got := ws.dirs.list.sel.Peek(); got != target {
		t.Errorf("selected = %q, want %q", got, target)
	}
	row, ok := tt.Find("app.go")
	if !ok || row.X+row.W > ws.leftSizeSig.Peek()+1 {
		t.Fatalf("target row not visible in left file list: %+v ok=%v", row, ok)
	}
	if ws.diffv.open == nil || ws.dirs.file != nil {
		t.Errorf("main content changed: diff=%v file=%v", ws.diffv.open != nil, ws.dirs.file != nil)
	}

	// 文件树自身右键不重复出现定位项（此时左栏已是文件视图）。
	if err := tt.RightClick("app.go"); err != nil {
		t.Fatal(err)
	}
	items = tt.Menu()
	tt.CloseMenu()
	if slices.Contains(items, "在文件列表中定位") {
		t.Errorf("file tree menu = %v, must not repeat locate item", items)
	}
}

// 平铺列表布局下的文件行同样可定位（行 id 不是 flat 下标，按 abs 查找）。
func TestDiffFlatListLocateInFileList(t *testing.T) {
	root, ws := locateFixture(t)
	ws.setTreeLayout(true)
	leaf := ""
	for _, r := range ws.tree.flatRows {
		if !r.header && r.abs == root+"/deep/dir/app.go" {
			leaf = r.label
			break
		}
	}
	if leaf == "" {
		t.Fatalf("flat rows missing target: %+v", ws.tree.flatRows)
	}

	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	tt.Frame()
	if err := tt.RightClick(leaf); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("在文件列表中定位"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	tt.Frame()

	if ws.leftView != leftViewFiles {
		t.Fatalf("leftView = %q, want files", ws.leftView)
	}
	if got := ws.dirs.list.sel.Peek(); got != root+"/deep/dir/app.go" {
		t.Errorf("selected = %q, want target", got)
	}
	if _, ok := tt.Find("app.go"); !ok {
		t.Fatalf("target row not visible: %v", tt.Texts())
	}
}

// 已删除文件（代码 D）在磁盘文件树没有对应行：diff 菜单不提供定位项。
func TestDeletedFileHasNoLocateItem(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	gitInit(t, root)
	if err := os.Remove(filepath.Join(root, "base.txt")); err != nil {
		t.Fatal(err)
	}
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	repos := git.FindRepos(root)
	ws.applyScanState(root, repos, git.CollectChanges(repos))
	if ch := ws.changeForAbs(root + "/base.txt"); ch == nil || ch.Code != "D" {
		t.Fatalf("change = %+v, want deleted base.txt", ch)
	}

	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	tt.Frame()
	if err := tt.RightClick("base.txt"); err != nil {
		t.Fatal(err)
	}
	items := tt.Menu()
	tt.CloseMenu()
	if slices.Contains(items, "在文件列表中定位") {
		t.Errorf("deleted file menu = %v, must not include locate", items)
	}
}

// 扫描后被外部删除的文件（仍是非 D 改动）：定位会清掉落空的 pending，
// 不无限等待、不选中幽灵行。
func TestLocateMissingFileClearsPending(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	gitInit(t, root)
	write(t, root+"/gone.txt", "gone\n")
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	repos := git.FindRepos(root)
	ws.applyScanState(root, repos, git.CollectChanges(repos))
	if ws.changeForAbs(root+"/gone.txt") == nil {
		t.Fatalf("changes = %+v, want untracked gone.txt", ws.changes)
	}
	if err := os.Remove(filepath.Join(root, "gone.txt")); err != nil {
		t.Fatal(err)
	}

	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	tt.Frame()
	if err := tt.RightClick("gone.txt"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("在文件列表中定位"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()

	if ws.leftView != leftViewFiles {
		t.Fatalf("leftView = %q, want files", ws.leftView)
	}
	if ws.dirs.locate.target != "" {
		t.Errorf("stale pending locate = %q, want cleared when file absent", ws.dirs.locate.target)
	}
	if got := ws.dirs.list.sel.Peek(); got != "" {
		t.Errorf("selected = %q, want none for missing file", got)
	}
}

// 大树目标行在视口外：定位必须经 List.ScrollTo 滚到目标行，虚拟列表才会
// 构建它；仅展开目录不滚动时目标行不可见。
func TestLocateScrollsOffscreenRow(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	gitInit(t, root)
	write(t, root+"/zdir/target.txt", "v1\n")
	gitRun(t, root, "add", "zdir/target.txt")
	gitRun(t, root, "commit", "-m", "add target")
	write(t, root+"/zdir/target.txt", "v1\nv2\n")
	for i := range 60 {
		if err := os.MkdirAll(fmt.Sprintf("%s/d%02d", root, i), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// 目标行之后留足行数，ScrollTo(Center) 才有空间把目标放到视区中部而不是贴底。
	for i := range 30 {
		if err := os.MkdirAll(fmt.Sprintf("%s/zz%02d", root, i), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	repos := git.FindRepos(root)
	ws.applyScanState(root, repos, git.CollectChanges(repos))

	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	tt.Frame()
	if err := tt.RightClick("target.txt"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("在文件列表中定位"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	tt.Frame()

	target := root + "/zdir/target.txt"
	if ws.dirs.locate.target != "" {
		t.Fatalf("locate pending not consumed: %q", ws.dirs.locate.target)
	}
	if got := ws.dirs.list.sel.Peek(); got != target {
		t.Errorf("selected = %q, want target", got)
	}
	row, ok := tt.Find("target.txt")
	if !ok {
		t.Fatalf("target row not built after scroll; rows=%d", len(ws.dirs.rows))
	}
	if row.X+row.W > ws.leftSizeSig.Peek()+1 || row.Y < 0 || row.Y+row.H > 800 {
		t.Errorf("target row bounds = %+v, want visible in left pane", row)
	}
	list, ok := tt.AccessByRole(ui.RoleTree, "目录")
	if !ok {
		t.Fatalf("file tree missing: %v", tt.AccessAll())
	}
	rowCenter := row.Y + row.H/2
	listCenter := list.Bounds.Y + list.Bounds.H/2
	if d := abs32(rowCenter - listCenter); d > 2 {
		t.Errorf("target row center y = %.1f, want list viewport center %.1f (d=%.1f)", rowCenter, listCenter, d)
	}
}

// 旧缓存里还有目标文件但磁盘已删除：异步刷新落地前不能选中旧行；刷新
// 落地后清空 pending，不选中幽灵行。
func TestLocateStaleCacheDoesNotSelectBeforeRefresh(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	write(t, root+"/gone.txt", "x")
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	ws.applyScanState(root, nil, nil)
	ws.setLeftView(leftViewFiles)
	ws.setLeftView(leftViewDiff)
	if entries := ws.dirs.cache[root]; len(entries) == 0 {
		t.Fatal("setup cache missing")
	}
	if err := os.Remove(root + "/gone.txt"); err != nil {
		t.Fatal(err)
	}
	q := &testQueue{}
	ws.post = q.post
	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	tt.Frame()

	target := root + "/gone.txt"
	ws.locateFileInList(target)
	tt.Frame()
	tt.Frame()
	if ws.dirs.locate.target == "" {
		t.Fatal("pending locate consumed before parent refresh landed")
	}
	if got := ws.dirs.list.sel.Peek(); got != "" {
		t.Fatalf("selected stale row before refresh: %q", got)
	}
	waitFor(t, func() bool { return q.pending() > 0 }, 5*time.Second, "dir reload not queued")
	q.drain()
	tt.Frame()
	tt.Frame()
	if ws.dirs.locate.target != "" {
		t.Fatalf("pending locate not cleared after refresh: %q", ws.dirs.locate.target)
	}
	if got := ws.dirs.list.sel.Peek(); got != "" {
		t.Fatalf("selected missing file after refresh: %q", got)
	}
}

// 目录异步加载逐层落地：首帧时目标行还不存在，后续行集更新后定位仍必须
// 被消费并滚动/选中目标（不能只在视图挂载时注册一次 AfterFrame）。
func TestLocateConsumesAfterAsyncDirLoads(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	target := root + "/deep/dir/target.txt"
	write(t, target, "x")
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	ws.applyScanState(root, nil, nil)
	// 本用例守住定位在异步逐层加载下的消费，关掉 flat 避免链推进同步预取
	// 掉 deep/dir。
	ws.setDirFlat(false)
	// 预加载根与 deep（保留含部分的旧行），deep/dir 留给定位时异步加载。
	ws.setLeftView(leftViewFiles)
	ws.toggleDir(root + "/deep")
	ws.setLeftView(leftViewDiff)

	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	tt.Frame()
	q := &testQueue{}
	ws.post = q.post
	ws.locateFileInList(target)
	for range 5 {
		tt.Frame()
	}
	if ws.dirs.locate.target == "" {
		t.Fatal("pending locate consumed before target row existed")
	}
	waitFor(t, func() bool { return q.pending() >= 2 }, 5*time.Second, "async dir loads not queued")
	q.drain()
	for range 4 {
		tt.Frame()
	}
	if ws.dirs.locate.target != "" {
		t.Fatalf("pending locate stuck after async dir loads landed: %q", ws.dirs.locate.target)
	}
	if got := ws.dirs.list.sel.Peek(); got != target {
		t.Fatalf("selected = %q, want target %q", got, target)
	}
}

// 祖先目录刷新失败：即使旧缓存行里仍有目标文件，也必须清空 pending。
func TestLocateClearsPendingOnAncestorFailure(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	target := root + "/deep/dir/app.go"
	write(t, target, "x")
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	ws.applyScanState(root, nil, nil)
	ws.setLeftView(leftViewFiles)
	ws.toggleDir(root + "/deep")
	ws.toggleDir(root + "/deep/dir")
	ws.setLeftView(leftViewDiff)

	ws.locateFileInList(target)
	if ws.dirs.locate.target == "" {
		t.Fatal("setup: locate pending not set")
	}
	ws.applyDir(root+"/deep/dir", dirLoadResult{err: errors.New("boom")})
	if ws.dirs.locate.target != "" {
		t.Fatalf("pending locate kept despite ancestor read failure: %q", ws.dirs.locate.target)
	}
}

// 定位加载在途时切回 diff 视图：pending 取消，后续落地不再滚动/选中。
func TestLocatePendingCancelledOnSwitchBack(t *testing.T) {
	_, ws := locateFixture(t)
	q := &testQueue{}
	ws.post = q.post

	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	tt.Frame()
	if err := tt.RightClick("app.go"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("在文件列表中定位"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if ws.leftView != leftViewFiles || ws.dirs.locate.target == "" {
		t.Fatalf("before cancel: leftView=%q locate=%q", ws.leftView, ws.dirs.locate.target)
	}
	if err := tt.Click("差异"); err != nil {
		t.Fatalf("switch back to diff: %v", err)
	}
	tt.Frame()
	if ws.leftView != leftViewDiff || ws.dirs.locate.target != "" {
		t.Fatalf("after cancel: leftView=%q locate=%q", ws.leftView, ws.dirs.locate.target)
	}
	for i := 0; i < 6; i++ {
		q.drain()
		tt.Frame()
	}
	if got := ws.dirs.list.sel.Peek(); got != "" {
		t.Errorf("cancelled locate selected %q, want none", got)
	}
}
