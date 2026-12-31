package main

import (
	"math"
	"os"
	"path/filepath"
	"testing"

	"zhimareview/internal/fsx"
	"zhimareview/internal/git"
)

// readDirEntries：目录在前文件在后、各自排序、symlink 与 .git 跳过。
func TestReadDirEntries(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	write(t, root+"/zdir/inner.txt", "x")
	write(t, root+"/afile.txt", "x")
	write(t, root+"/mfile.txt", "x")
	write(t, root+"/.git/HEAD", "x")
	write(t, root+"/nested/.git/HEAD", "x")
	if err := os.Symlink(root+"/missing", root+"/broken-link"); err == nil {
		// Windows 无特权时 symlink 可能失败；成功则验证跳过
		t.Cleanup(func() { os.Remove(root + "/broken-link") })
	}

	entries, err := readDirEntries(fsx.NewLocal(), root, root)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) == 0 {
		t.Fatal("entries empty")
	}
	// 目录在前
	if !entries[0].folder {
		t.Errorf("entries[0] = %+v, want folder first", entries[0])
	}
	for i, e := range entries {
		if i > 0 && e.folder && !entries[i-1].folder {
			t.Errorf("file %q before folder %q", entries[i-1].name, e.name)
		}
		if e.name == "broken-link" {
			t.Error("symlink should be skipped")
		}
		if e.name == ".git" {
			t.Error(".git should be skipped")
		}
	}
	// 嵌套层的 .git 同样过滤
	nested, err := readDirEntries(fsx.NewLocal(), root+"/nested", root+"/nested")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range nested {
		if e.name == ".git" {
			t.Error("nested .git should be skipped")
		}
	}
	// 读不了返回错误：由调用方展示并重试，不再伪装成空目录
	if _, err := readDirEntries(fsx.NewLocal(), root+"/missing", root+"/missing"); err == nil {
		t.Error("missing dir should return an error")
	}
}

// mustReadDir 是测试侧的读目录夹具：真实读取失败直接终止用例。
func mustReadDir(t *testing.T, dir string) []fsEntry {
	t.Helper()
	entries, err := readDirEntries(fsx.NewLocal(), dir, dir)
	if err != nil {
		t.Fatalf("read %s: %v", dir, err)
	}
	return entries
}

// 左栏文件视图的加载空态要占满文件树区域并居中。1.0 的 List.Children 只在
// 无行时把额外子元素当滚动内容排版，Height(Fill) 解析不出高度，空态会缩成
// 顶部一条小字；空态必须与列表平级，用 ui.Show 切换。
func TestDirPaneLoadingStateCentered(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	// 目录读取在途：目录行尚未就绪
	ws.setLeftView(leftViewFiles)
	ws.dirs.loading[ws.root] = true
	bumpSig(&ws.dirs.rev)

	const w, h float32 = 1180, 800
	tt := newWorkspaceTester(t, ws, w, h)
	tt.Frame()
	r, ok := tt.Find("加载中…")
	if !ok {
		t.Fatalf("loading state missing, texts=%v", tt.Texts())
	}
	if r.W <= 0 || r.H <= 0 {
		t.Fatalf("loading state has empty bounds: %+v", r)
	}
	if r.W < 30 {
		t.Errorf("loading text width = %.1f, want the whole text (rect %+v)", r.W, r)
	}
	if r.X < 0 || r.X+r.W > w {
		t.Errorf("loading text outside the window: %+v", r)
	}
	hdr, ok := tt.Find("文件")
	if !ok {
		t.Fatalf("file tree header missing, texts=%v", tt.Texts())
	}
	// 左栏统一头行高 30，文件树区域从头行之下开始，到窗口底部；空态应在其垂直中心。
	hdrRowBottom := hdr.Y + hdr.H/2 + 15
	wantY := (hdrRowBottom + h) / 2
	if got := r.Y + r.H/2; math.Abs(float64(got-wantY)) > 12 {
		t.Errorf("loading state center y = %.1f, want near %.1f (rect %+v, pane top %.1f)", got, wantY, r, hdrRowBottom)
	}
}

// 空目录读取成功但没有条目：空态是「空目录」，不能一直停在「加载中…」。
func TestDirPaneEmptyDirState(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	ws.applyScanState(root, nil, nil)
	ws.setLeftView(leftViewFiles)

	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	if !tt.HasText("空目录") {
		t.Fatalf("empty dir state missing, texts=%v", tt.Texts())
	}
	if tt.HasText("加载中…") {
		t.Fatalf("empty dir still shows loading, texts=%v", tt.Texts())
	}
}

// 根目录读取失败：文件视图显示错误空态，失败不写缓存，下一次扫描重试成功。
func TestDirPaneLoadErrorRetries(t *testing.T) {
	root := filepath.ToSlash(t.TempDir()) + "/missing"
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	ws.applyScanState(root, nil, nil)
	ws.setLeftView(leftViewFiles)

	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	if !tt.HasText("无法读取目录") {
		t.Fatalf("error state missing, texts=%v", tt.Texts())
	}
	if _, cached := ws.dirs.cache[root]; cached {
		t.Fatal("failed read must not be cached")
	}
	if ws.dirs.loading[root] {
		t.Fatal("loading must be cleared after failure")
	}

	// 目录恢复：下一次扫描再读，错误消失、文件行出现
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(root+"/a.txt", []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	ws.applyScanState(root, nil, nil)
	tt.Frame()
	tt.Frame()
	if tt.HasText("无法读取目录") {
		t.Fatalf("stale error after successful retry, texts=%v", tt.Texts())
	}
	if !tt.HasText("a.txt") {
		t.Fatalf("retried directory contents missing, texts=%v", tt.Texts())
	}

	// 已缓存根层随后读取失败：同样报错，不把旧内容当成当前状态；恢复后重试
	if err := os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}
	ws.reloadDirs([]string{root})
	tt.Frame()
	if !tt.HasText("无法读取目录") {
		t.Fatalf("cached root failure not surfaced, texts=%v", tt.Texts())
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(root+"/a.txt", []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	ws.applyScanState(root, nil, nil)
	tt.Frame()
	tt.Frame()
	if tt.HasText("无法读取目录") {
		t.Fatalf("stale error after cached retry, texts=%v", tt.Texts())
	}
	if !tt.HasText("a.txt") {
		t.Fatalf("cached retry contents missing, texts=%v", tt.Texts())
	}
}

// rebuildDirRows：目录聚合最重状态与数量；展开后子层出现。
func TestRebuildDirRows(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	write(t, root+"/demo/src/app.go", "x")
	write(t, root+"/loose.txt", "x")

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	ws.dirs.cache = map[string][]fsEntry{root: mustReadDir(t, root)}
	ws.changes = []git.Change{
		{RepoPath: root + "/demo", RepoRel: "demo", Path: "src/app.go", Section: "unstaged", Code: "M"},
	}
	ws.dirs.rebuildRows(ws.root, ws.changes)

	// 未展开：根层两行（demo 目录 + loose.txt），demo 聚合 M(4)×1
	if len(ws.dirs.rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(ws.dirs.rows))
	}
	if ws.dirs.rows[0].label != "demo" || ws.dirs.rows[0].rank != 4 || ws.dirs.rows[0].count != 1 {
		t.Errorf("demo row = %+v, want rank 4 count 1", ws.dirs.rows[0])
	}
	// 展开目录后子层出现
	ws.dirs.cache[root+"/demo"] = mustReadDir(t, root+"/demo")
	ws.dirs.cache[root+"/demo/src"] = mustReadDir(t, root+"/demo/src")
	ws.dirs.expanded = map[string]bool{root + "/demo": true, root + "/demo/src": true}
	ws.dirs.rebuildRows(ws.root, ws.changes)
	if len(ws.dirs.rows) != 3 {
		t.Fatalf("rows after expand = %d, want 3 (demo/src + app.go + loose)", len(ws.dirs.rows))
	}
	if ws.dirs.rows[0].label != "demo/src" || ws.dirs.rows[0].id != root+"/demo" || ws.dirs.rows[0].abs != root+"/demo/src" {
		t.Errorf("compressed row = %+v, want label demo/src id demo abs demo/src", ws.dirs.rows[0])
	}
	// 文件行 app.go 带状态色 rank
	found := false
	for _, r := range ws.dirs.rows {
		if r.label == "app.go" {
			found = true
			if r.rank != 4 {
				t.Errorf("app.go rank = %d, want 4", r.rank)
			}
		}
	}
	if !found {
		t.Error("app.go row missing")
	}
}

// 目录树行点击契约：点目录行开合，已选中的行也不例外——再点一次必须收起。
// List 的 Changed 只在「选择变化」时给信号，已选中行的重复点击是 no-op；
// 目录行是瞬时开合动作，点完让选区归 -1 才能让下一次点击仍是新选择。
// 断言走 dirs.rows（渲染数据源）而非 HasText：同名文件可能出现在其它文本里。
func TestDirTreeRowToggle(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	gitInit(t, root)
	write(t, root+"/demo/src/app.go", "x")
	write(t, root+"/loose.txt", "x")

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	repos := git.FindRepos(root)
	ws.applyScanState(root, repos, git.CollectChanges(repos))
	ws.setLeftView(leftViewFiles)

	tt := newWorkspaceTester(t, ws, 1000, 600)
	tt.Frame()
	tt.Frame()

	dirRowsHas := func(name string) bool {
		for _, r := range ws.dirs.rows {
			if r.label == name {
				return true
			}
		}
		return false
	}

	// 点目录行展开：flat 默认把 demo/src 单链压成一行并显示子项
	if err := tt.Click("demo"); err != nil {
		t.Fatalf("click demo row: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if !dirRowsHas("demo/src") {
		t.Fatalf("first click did not expand compressed chain: %+v", ws.dirs.rows)
	}
	if !dirRowsHas("app.go") {
		t.Fatalf("first click did not show chain children: %+v", ws.dirs.rows)
	}

	// 再点同一行（链首行）→ 整链收起
	if err := tt.Click("demo/src"); err != nil {
		t.Fatalf("click compressed row again: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if dirRowsHas("app.go") {
		t.Fatalf("second click did not collapse chain: %+v", ws.dirs.rows)
	}
	if !dirRowsHas("demo/src") {
		t.Fatalf("collapsed chain should keep resolved label demo/src: %+v", ws.dirs.rows)
	}
}

func TestParentDir(t *testing.T) {
	if got := parentDir("D:/a/b/c"); got != "D:/a/b" {
		t.Errorf("parentDir = %q", got)
	}
	if got := parentDir("D:/a"); got != "D:" {
		t.Errorf("parentDir drive = %q", got)
	}
	if got := parentDir("/root"); got != "" {
		t.Errorf("parentDir posix root = %q, want empty", got)
	}
}
