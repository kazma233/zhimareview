package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"zhimareview/internal/fsx"
	"zhimareview/internal/git"
)

func dirRowLabels(ws *workspace) []string {
	out := make([]string, 0, len(ws.dirs.rows))
	for _, r := range ws.dirs.rows {
		out = append(out, r.label)
	}
	return out
}

func hasDirLabel(ws *workspace, label string) bool {
	for _, r := range ws.dirs.rows {
		if r.label == label {
			return true
		}
	}
	return false
}

func dirRowByLabel(ws *workspace, label string) (sideRow, bool) {
	for _, r := range ws.dirs.rows {
		if r.label == label {
			return r, true
		}
	}
	return sideRow{}, false
}

// flat 默认开启：展开目录后单目录链压成一行，行 id 取链首、abs 取链末端；
// 展开显示链末端子项，收起隐藏整链但保留已解析的 a/b/c 标签；右键复制
// 路径/名称作用于末端。
func TestDirChainCompressExpandCollapseAndMenu(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	write(t, root+"/chain/mid/deep/file.txt", "x")
	write(t, root+"/other.txt", "y")

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	ws.applyScanState(root, nil, nil)
	ws.setLeftView(leftViewFiles)
	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	tt.Frame()

	if info, ok := tt.AccessByRole(ui.RoleToggleButton, "flat 模式"); !ok || !info.Checked {
		t.Fatalf("flat toggle = %+v ok=%v, want pressed by default", info, ok)
	}
	if !hasDirLabel(ws, "chain") || !hasDirLabel(ws, "other.txt") {
		t.Fatalf("initial rows = %v, want chain + other.txt", dirRowLabels(ws))
	}
	row, _ := dirRowByLabel(ws, "chain")
	if row.id != root+"/chain" || row.abs != root+"/chain" || row.open {
		t.Fatalf("collapsed chain row = %+v, want id/abs chain and closed", row)
	}

	if err := tt.Click("chain"); err != nil {
		t.Fatalf("click chain: %v", err)
	}
	tt.Frame()
	tt.Frame()
	row, ok := dirRowByLabel(ws, "chain/mid/deep")
	if !ok {
		t.Fatalf("rows = %v, want compressed chain/mid/deep", dirRowLabels(ws))
	}
	if row.id != root+"/chain" || row.abs != root+"/chain/mid/deep" || !row.open || !row.branch {
		t.Fatalf("compressed row = %+v, want id chain, abs deep, open branch", row)
	}
	if !hasDirLabel(ws, "file.txt") {
		t.Fatalf("rows = %v, want chain children visible", dirRowLabels(ws))
	}

	// 收起整链：子项消失，已解析标签保留
	if err := tt.Click("chain/mid/deep"); err != nil {
		t.Fatalf("click compressed row: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if hasDirLabel(ws, "file.txt") {
		t.Fatalf("collapse did not hide chain children: %v", dirRowLabels(ws))
	}
	row, ok = dirRowByLabel(ws, "chain/mid/deep")
	if !ok || row.open {
		t.Fatalf("collapsed chain row = %+v ok=%v, want label kept and closed", row, ok)
	}

	// 再展开恢复整链
	if err := tt.Click("chain/mid/deep"); err != nil {
		t.Fatalf("re-expand compressed row: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if !hasDirLabel(ws, "file.txt") {
		t.Fatalf("re-expand did not restore chain children: %v", dirRowLabels(ws))
	}

	// 右键复制路径/名称作用于链末端
	if err := tt.RightClick("chain/mid/deep"); err != nil {
		t.Fatalf("right click compressed row: %v", err)
	}
	if err := tt.ChooseMenuItem("复制路径"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got, want := tt.Clipboard(), root+"/chain/mid/deep"; got != want {
		t.Errorf("clipboard path = %q, want end %q", got, want)
	}
	if err := tt.RightClick("chain/mid/deep"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("复制名称"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got, want := tt.Clipboard(), "deep"; got != want {
		t.Errorf("clipboard name = %q, want end name %q", got, want)
	}
}

// flat 开关按钮默认按下；松开后逐级分行展开并保留展开层级，再按下重新压缩。
func TestDirFlatToggleButton(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	write(t, root+"/chain/mid/deep/file.txt", "x")
	write(t, root+"/other.txt", "y")

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	ws.applyScanState(root, nil, nil)
	ws.setLeftView(leftViewFiles)
	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	tt.Frame()

	ws.toggleDir(root + "/chain")
	tt.Frame()
	tt.Frame()
	if !hasDirLabel(ws, "chain/mid/deep") {
		t.Fatalf("flat rows = %v, want compressed", dirRowLabels(ws))
	}

	info, ok := tt.AccessByRole(ui.RoleToggleButton, "flat 模式")
	if !ok {
		t.Fatalf("flat toggle missing: %v", tt.AccessAll())
	}
	if !info.Checked {
		t.Fatal("flat toggle should be pressed by default")
	}
	if info.Bounds.X < 0 || info.Bounds.X+info.Bounds.W > ws.leftSizeSig.Peek() {
		t.Fatalf("flat toggle bounds = %+v outside left sidebar", info.Bounds)
	}
	tt.ClickAt(info.Bounds.Center())
	tt.Frame()
	tt.Frame()
	for _, label := range []string{"chain", "mid", "deep", "file.txt", "other.txt"} {
		if !hasDirLabel(ws, label) {
			t.Errorf("flat off rows = %v, missing %q", dirRowLabels(ws), label)
		}
	}
	info, _ = tt.AccessByRole(ui.RoleToggleButton, "flat 模式")
	if info.Checked {
		t.Fatal("flat toggle should be unpressed when flat mode off")
	}

	tt.ClickAt(info.Bounds.Center())
	tt.Frame()
	tt.Frame()
	if !hasDirLabel(ws, "chain/mid/deep") || hasDirLabel(ws, "mid") {
		t.Fatalf("flat on rows = %v, want compressed chain", dirRowLabels(ws))
	}

	// 窄栏头行：两档分段在左、flat 开关在右，都完整落在左栏内
	prevRight := float32(-1)
	for _, name := range []string{"差异", "目录", "flat 模式"} {
		var b ui.Rect
		if name == "flat 模式" {
			a, _ := tt.AccessByRole(ui.RoleToggleButton, name)
			b = a.Bounds
		} else {
			a, _ := tt.AccessNamed(name)
			b = a.Bounds
		}
		if b.W <= 0 || b.X < 0 || b.X+b.W > ws.leftSizeSig.Peek()+1 {
			t.Fatalf("%s bounds = %+v outside left sidebar", name, b)
		}
		if prevRight >= 0 && b.X < prevRight-1 {
			t.Fatalf("%s starts at X=%.1f before previous ends at %.1f", name, b.X, prevRight)
		}
		prevRight = b.X + b.W
	}
}

// 根单链首读自动展开并逐层加载；用户收起后刷新/切回视图不再自动打开；
// flat 关闭时保持原有默认全收起、逐级展开。
func TestDirRootSingleChainAutoExpandAndCollapseSticks(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	write(t, root+"/top/mid/file.txt", "x")

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	ws.applyScanState(root, nil, nil)
	ws.setLeftView(leftViewFiles)
	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	tt.Frame()

	if !hasDirLabel(ws, "top/mid") || !hasDirLabel(ws, "file.txt") {
		t.Fatalf("root single chain rows = %v, want auto-expanded top/mid + file", dirRowLabels(ws))
	}

	// 用户收起后切走再切回（ensureDirView 刷新）不应重新打开
	ws.toggleDir(root + "/top")
	tt.Frame()
	tt.Frame()
	if hasDirLabel(ws, "file.txt") {
		t.Fatalf("collapsed root chain still shows file: %v", dirRowLabels(ws))
	}
	ws.setLeftView(leftViewDiff)
	ws.setLeftView(leftViewFiles)
	tt.Frame()
	tt.Frame()
	if hasDirLabel(ws, "file.txt") {
		t.Fatalf("refresh reopened user-collapsed root chain: rows=%v", dirRowLabels(ws))
	}

	// 再展开恢复
	ws.toggleDir(root + "/top")
	tt.Frame()
	if !hasDirLabel(ws, "file.txt") {
		t.Fatalf("re-expand root chain failed: %v", dirRowLabels(ws))
	}

	// flat 关闭：根单链不自动展开，点开后逐级分行（只展开首层）
	root2 := filepath.ToSlash(t.TempDir())
	write(t, root2+"/top/mid/file.txt", "x")
	ws2 := newWorkspace(nil)
	ws2.setMode("work")
	ws2.root = root2
	ws2.applyScanState(root2, nil, nil)
	ws2.setDirFlat(false)
	ws2.setLeftView(leftViewFiles)
	if hasDirLabel(ws2, "file.txt") || !hasDirLabel(ws2, "top") {
		t.Fatalf("flat off initial rows = %v, want only top collapsed", dirRowLabels(ws2))
	}
	ws2.toggleDir(root2 + "/top")
	if hasDirLabel(ws2, "file.txt") || !hasDirLabel(ws2, "mid") {
		t.Fatalf("flat off after expand rows = %v, want top + mid only", dirRowLabels(ws2))
	}
}

// 刷新重读链中间层：新增文件/目录后拆链；末端变为唯一子目录后延长链并
// 继续加载新层。
func TestDirChainRefreshSplitsAndExtends(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	write(t, root+"/chain/mid/deep/file.txt", "x")
	write(t, root+"/other.txt", "y")
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	ws.applyScanState(root, nil, nil)
	ws.setLeftView(leftViewFiles)
	ws.toggleDir(root + "/chain")
	if !hasDirLabel(ws, "chain/mid/deep") {
		t.Fatalf("setup rows = %v, want compressed", dirRowLabels(ws))
	}

	// 中间层新增文件：拆成 chain/mid 行 + deep 行（deep 仍展开显示原文件）
	write(t, root+"/chain/mid/extra.txt", "z")
	ws.reloadDirs(ws.dirReloadTargets(ws.root))
	if !hasDirLabel(ws, "chain/mid") || !hasDirLabel(ws, "extra.txt") || !hasDirLabel(ws, "file.txt") {
		t.Fatalf("split rows = %v, want chain/mid + deep + both files", dirRowLabels(ws))
	}
	row, ok := dirRowByLabel(ws, "chain/mid")
	if !ok || row.id != root+"/chain" || row.abs != root+"/chain/mid" {
		t.Fatalf("split chain row = %+v ok=%v", row, ok)
	}
	deep, ok := dirRowByLabel(ws, "deep")
	if !ok || !deep.open {
		t.Fatalf("split deep row = %+v ok=%v, want kept expanded", deep, ok)
	}

	// 末端变为唯一子目录：链延长并加载新层
	root2 := filepath.ToSlash(t.TempDir())
	write(t, root2+"/a/leaf.txt", "x")
	write(t, root2+"/other.txt", "y")
	ws2 := newWorkspace(nil)
	ws2.setMode("work")
	ws2.root = root2
	ws2.applyScanState(root2, nil, nil)
	ws2.setLeftView(leftViewFiles)
	ws2.toggleDir(root2 + "/a")
	if !hasDirLabel(ws2, "a") || !hasDirLabel(ws2, "leaf.txt") {
		t.Fatalf("setup rows = %v, want a + leaf", dirRowLabels(ws2))
	}
	if err := os.Remove(root2 + "/a/leaf.txt"); err != nil {
		t.Fatal(err)
	}
	write(t, root2+"/a/b/inner.txt", "y")
	ws2.reloadDirs(ws2.dirReloadTargets(ws2.root))
	if !hasDirLabel(ws2, "a/b") || !hasDirLabel(ws2, "inner.txt") || hasDirLabel(ws2, "leaf.txt") {
		t.Fatalf("extended rows = %v, want a/b + inner.txt", dirRowLabels(ws2))
	}
	row, ok = dirRowByLabel(ws2, "a/b")
	if !ok || row.id != root2+"/a" || row.abs != root2+"/a/b" || !row.open {
		t.Fatalf("extended chain row = %+v ok=%v", row, ok)
	}
}

// 定位到压缩链内文件：从折叠状态展开祖先、压缩成链首行，目标行出现并
// 选中/滚动，主区 diff 不被动到。
func TestDirChainLocateFile(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	gitInit(t, root)
	write(t, root+"/deep/dir/app.go", "v1\n")
	write(t, root+"/other.txt", "o\n")
	gitRun(t, root, "add", ".")
	gitRun(t, root, "commit", "-m", "base")
	write(t, root+"/deep/dir/app.go", "v1\nv2\n")

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	repos := git.FindRepos(root)
	ws.applyScanState(root, repos, git.CollectChanges(repos))
	change := *ws.changeForAbs(root + "/deep/dir/app.go")
	ws.openDiff(change)
	waitDiffLoaded(t, ws)
	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	tt.Frame()
	if err := tt.RightClick("app.go"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("在文件列表中定位"); err != nil {
		t.Fatal(err)
	}
	for range 4 {
		tt.Frame()
	}
	if ws.leftView != leftViewFiles {
		t.Fatalf("leftView = %q, want files", ws.leftView)
	}
	if !hasDirLabel(ws, "deep/dir") || !hasDirLabel(ws, "app.go") {
		t.Fatalf("located rows = %v, want compressed deep/dir + app.go", dirRowLabels(ws))
	}
	row, _ := dirRowByLabel(ws, "deep/dir")
	if row.id != root+"/deep" || row.abs != root+"/deep/dir" {
		t.Fatalf("located chain row = %+v, want id deep abs deep/dir", row)
	}
	item, ok := tt.AccessByRole(ui.RoleTreeItem, "app.go")
	if !ok || !item.Selected {
		t.Fatalf("located target item = %+v ok=%v, want selected", item, ok)
	}
	if ws.diffv.open == nil || ws.diffv.sides == nil || ws.dirs.file != nil {
		t.Fatal("locate should keep main diff open without opening file view")
	}
}

// 远程（SSH/SFTP）与本地同一链压缩/刷新规则：中间层变化经轮询重读拆链，
// 隐藏文件视图跳过重读、切回统一刷新链上各级缓存。
func TestDirChainRemoteSSH(t *testing.T) {
	f := &fakeFS{
		home: "/home/u",
		dirs: map[string][]fsx.Entry{
			"/srv/proj":                {fdir("chain"), {Name: "other.txt"}},
			"/srv/proj/chain":          {fdir("mid")},
			"/srv/proj/chain/mid":      {fdir("deep")},
			"/srv/proj/chain/mid/deep": {{Name: "file.txt"}},
		},
	}
	ws := newWorkspace(nil)
	ws.chooseDirConnected("ssh://u@h:2222/srv/proj", f)
	ws.setLeftView(leftViewFiles)
	ws.toggleDir(ws.root + "/chain")
	if !hasDirLabel(ws, "chain/mid/deep") || !hasDirLabel(ws, "file.txt") {
		t.Fatalf("remote rows = %v, want compressed chain/mid/deep", dirRowLabels(ws))
	}
	row, _ := dirRowByLabel(ws, "chain/mid/deep")
	if row.id != ws.root+"/chain" || row.abs != ws.root+"/chain/mid/deep" {
		t.Fatalf("remote chain row = %+v", row)
	}

	// 中间层新增条目：轮询/重读目标包含链中间目录 → 拆链
	f.dirs["/srv/proj/chain/mid"] = []fsx.Entry{fdir("deep"), {Name: "extra.txt"}}
	ws.pollRefresh(ws.root)
	if !hasDirLabel(ws, "chain/mid") || !hasDirLabel(ws, "extra.txt") || !hasDirLabel(ws, "file.txt") {
		t.Fatalf("remote split rows = %v, want chain/mid + extra + file", dirRowLabels(ws))
	}

	// 隐藏视图不重读目录；切回统一刷新已展开链层
	ws.setLeftView(leftViewDiff)
	reads := f.dirReads
	f.dirs["/srv/proj/chain/mid/deep"] = []fsx.Entry{{Name: "file.txt"}, {Name: "fresh.txt"}}
	ws.pollRefresh(ws.root)
	if f.dirReads != reads {
		t.Fatalf("hidden remote file view reloaded dirs: reads %d -> %d", reads, f.dirReads)
	}
	ws.setLeftView(leftViewFiles)
	if f.dirReads <= reads {
		t.Fatal("returning to file view did not refresh remote chain dirs")
	}
	if !hasDirLabel(ws, "fresh.txt") {
		t.Fatalf("remote refreshed rows = %v, want fresh.txt", dirRowLabels(ws))
	}
}

// 链下一层读取失败停止推进；自动轮询不重试失败层，显式展开重试一次恢复。
func TestDirChainStopsOnReadFailure(t *testing.T) {
	f := &fakeFS{
		home: "/home/u",
		dirs: map[string][]fsx.Entry{
			"/srv/proj":       {fdir("chain"), {Name: "other.txt"}},
			"/srv/proj/chain": {fdir("mid")},
		},
	}
	ws := newWorkspace(nil)
	ws.chooseDirConnected("ssh://u@h:2222/srv/proj", f)
	ws.setLeftView(leftViewFiles)
	ws.toggleDir(ws.root + "/chain")
	if !hasDirLabel(ws, "chain/mid") {
		t.Fatalf("rows = %v, want known chain label chain/mid", dirRowLabels(ws))
	}
	midReadPath := "/srv/proj/chain/mid"
	reads := f.dirReadCount[midReadPath]
	if reads != 1 {
		t.Fatalf("mid reads = %d, want 1", reads)
	}
	// 自动轮询刷新链上已缓存目录，但不得重试失败层
	ws.pollRefresh(ws.root)
	if got := f.dirReadCount[midReadPath]; got != reads {
		t.Fatalf("failed chain layer auto-retried on poll: reads %d -> %d", reads, got)
	}
	// 失败后用户重新展开链首可重试并恢复
	f.dirs[midReadPath] = []fsx.Entry{{Name: "file.txt"}}
	ws.toggleDir(ws.root + "/chain")
	ws.toggleDir(ws.root + "/chain")
	if !hasDirLabel(ws, "chain/mid") || !hasDirLabel(ws, "file.txt") {
		t.Fatalf("explicit re-expand did not retry failed layer: rows=%v", dirRowLabels(ws))
	}
	if got := f.dirReadCount[midReadPath]; got != reads+1 {
		t.Fatalf("explicit re-expand mid reads = %d, want %d", got, reads+1)
	}
}

// 已缓存层重读失败：旧缓存不继续参与链压缩/推进；显式切回刷新重试恢复。
func TestDirChainCachedReloadFailureStopsAndRecovers(t *testing.T) {
	f := &fakeFS{
		home: "/home/u",
		dirs: map[string][]fsx.Entry{
			"/srv/proj":                {fdir("chain"), {Name: "other.txt"}},
			"/srv/proj/chain":          {fdir("mid")},
			"/srv/proj/chain/mid":      {fdir("deep")},
			"/srv/proj/chain/mid/deep": {{Name: "file.txt"}},
		},
	}
	ws := newWorkspace(nil)
	ws.chooseDirConnected("ssh://u@h:2222/srv/proj", f)
	ws.setLeftView(leftViewFiles)
	ws.toggleDir(ws.root + "/chain")
	if !hasDirLabel(ws, "chain/mid/deep") || !hasDirLabel(ws, "file.txt") {
		t.Fatalf("setup rows = %v, want compressed chain + file", dirRowLabels(ws))
	}
	// 中间层重读失败：旧缓存保留但不继续压缩到 deep，也不显示旧子项
	delete(f.dirs, "/srv/proj/chain/mid")
	ws.pollRefresh(ws.root)
	if !hasDirLabel(ws, "chain/mid") || hasDirLabel(ws, "chain/mid/deep") || hasDirLabel(ws, "file.txt") {
		t.Fatalf("rows after cached layer failure = %v, want stop at chain/mid", dirRowLabels(ws))
	}
	// 恢复后显式切回文件视图刷新：失败层重试一次，链恢复压缩
	f.dirs["/srv/proj/chain/mid"] = []fsx.Entry{fdir("deep")}
	ws.setLeftView(leftViewDiff)
	ws.setLeftView(leftViewFiles)
	if !hasDirLabel(ws, "chain/mid/deep") || !hasDirLabel(ws, "file.txt") {
		t.Fatalf("rows after recovery = %v, want compressed chain restored", dirRowLabels(ws))
	}
}

// 根单链自动展开只在根首读评估一次：首读多条目、后来变成单目录不自动展开。
func TestDirRootSingleChainAutoExpandOnlyFirstRead(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	write(t, root+"/top/file.txt", "x")
	write(t, root+"/other.txt", "y")
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	ws.applyScanState(root, nil, nil)
	ws.setLeftView(leftViewFiles)
	if hasDirLabel(ws, "file.txt") {
		t.Fatalf("initial rows = %v, top should stay collapsed", dirRowLabels(ws))
	}
	if err := os.Remove(root + "/other.txt"); err != nil {
		t.Fatal(err)
	}
	ws.reloadDirs(ws.dirReloadTargets(ws.root))
	if hasDirLabel(ws, "file.txt") || !hasDirLabel(ws, "top") {
		t.Fatalf("rows after root became single dir = %v, want top still collapsed", dirRowLabels(ws))
	}
}

// 根首读在文件视图隐藏期间落地时仍按首读结果评估一次单链自动展开；
// 之后刷新根变成单目录不再补展开，不依赖刷新落地时序。
func TestDirRootAutoExpandEvaluatesFirstRootReadWhileHidden(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	write(t, root+"/top/mid/file.txt", "x")
	write(t, root+"/other.txt", "y")

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	ws.applyScanState(root, nil, nil)
	q := &testQueue{}
	ws.post = q.post
	ws.setLeftView(leftViewFiles)
	waitFor(t, func() bool { return q.pending() > 0 }, 5*time.Second, "root load not queued")
	ws.setLeftView(leftViewDiff)
	if err := os.Remove(root + "/other.txt"); err != nil {
		t.Fatal(err)
	}
	q.drain() // 首读结果（top + other.txt）在隐藏期间落地
	ws.post = nil
	ws.setLeftView(leftViewFiles) // 同步刷新根只剩 top，不应补做自动展开
	if !hasDirLabel(ws, "top") || hasDirLabel(ws, "mid") || hasDirLabel(ws, "file.txt") {
		t.Fatalf("rows = %v, want top collapsed (first read had two entries)", dirRowLabels(ws))
	}
}

// flat 默认模式下链推进同样经 loadAsync 异步逐层落地：根首读自动展开后，
// 每层 apply 触发下一层加载，最终压缩链与子项都出现。
func TestDirFlatChainAsyncLayerLoading(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	write(t, root+"/top/mid/deep/file.txt", "x")

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	ws.applyScanState(root, nil, nil)
	q := &testQueue{}
	ws.post = q.post
	ws.setLeftView(leftViewFiles)
	for range 20 {
		if hasDirLabel(ws, "file.txt") {
			break
		}
		waitFor(t, func() bool { return q.pending() > 0 }, 5*time.Second, "dir load not queued")
		q.drain()
	}
	if !hasDirLabel(ws, "top/mid/deep") || !hasDirLabel(ws, "file.txt") {
		t.Fatalf("async flat rows = %v, want compressed chain + file", dirRowLabels(ws))
	}
}

// 压缩链右键暂存目录作用于链末端目录。
func TestDirChainMenuStagesEnd(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	gitInit(t, root)
	write(t, root+"/chain/mid/deep/file.txt", "v1\n")
	write(t, root+"/other.txt", "y\n")
	gitRun(t, root, "add", ".")
	gitRun(t, root, "commit", "-m", "base")
	write(t, root+"/chain/mid/deep/file.txt", "v1\nv2\n")

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	repos := git.FindRepos(root)
	ws.applyScanState(root, repos, git.CollectChanges(repos))
	ws.setLeftView(leftViewFiles)
	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	tt.Frame()
	if err := tt.Click("chain"); err != nil {
		t.Fatalf("expand chain: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if !hasDirLabel(ws, "chain/mid/deep") {
		t.Fatalf("rows = %v, want compressed chain", dirRowLabels(ws))
	}
	if err := tt.RightClick("chain/mid/deep"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("暂存目录"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	out := gitRun(t, root, "diff", "--cached", "--name-only")
	if strings.TrimSpace(out) != "chain/mid/deep/file.txt" {
		t.Fatalf("staged files = %q, want chain end file staged", out)
	}
}
