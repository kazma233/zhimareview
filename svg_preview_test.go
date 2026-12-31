package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"zhimareview/internal/fsx"
	"zhimareview/internal/git"
	"zhimareview/internal/sshtest"
)

func svgDoc(fill string, extra string) []byte {
	return []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="40" height="20" viewBox="0 0 40 20">` +
		`<rect width="40" height="20" fill="` + fill + `"/>` + extra + `</svg>`)
}

func unsupportedSVG(fill string) []byte {
	return svgDoc(fill, `<rect width="1" height="1" filter="url(#f)"/><image href="missing.png" width="1" height="1"/>`)
}

func hasTextContaining(tt *ui.Tester, sub string) bool {
	for _, s := range tt.Texts() {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

// 文件查看器：SVG 按图片预览而不是源码文本；底部展示不支持特性列表，
// 列表为空时不挂载提示行；解析失败落 unsupported。
func TestFileSVGPreviewAndUnsupportedFooter(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	write(t, root+"/clean.svg", string(svgDoc("#ff0000", "")))
	write(t, root+"/partial.svg", string(unsupportedSVG("#ff0000")))
	write(t, root+"/bad.svg", "not an svg")

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	tt := newWorkspaceTester(t, ws, 1180, 800)

	// 干净 SVG：图片渲染，无提示行
	ws.openFile(root + "/clean.svg")
	waitFor(t, func() bool {
		return ws.dirs.file != nil && !ws.dirs.file.loading && ws.dirs.file.kind == "image"
	}, 5*time.Second, "clean svg not loaded as image")
	tt.Frame()
	tt.Frame()
	if hasTextContaining(tt, "不支持的特性") {
		t.Fatalf("empty unsupported list should hide footer: %q", tt.Texts())
	}
	if !tt.Focused("图片预览") {
		t.Fatal("opening SVG image should focus it")
	}
	info, ok := tt.AccessByRole(ui.RoleImage, "图片预览")
	if !ok || info.Bounds.W <= 0 || info.Bounds.H <= 0 {
		t.Fatalf("SVG image bounds missing: %+v ok=%v", info, ok)
	}
	c := tt.Image().RGBAAt(int(info.Bounds.X+info.Bounds.W/2), int(info.Bounds.Y+info.Bounds.H/2))
	if c.R < 200 || c.G > 80 || c.B > 80 {
		t.Fatalf("SVG center pixel = %+v, want red", c)
	}

	// 不支持特性：底部提示行出现
	ws.openFile(root + "/partial.svg")
	waitFor(t, func() bool {
		return ws.dirs.file != nil && !ws.dirs.file.loading && ws.dirs.file.kind == "image"
	}, 5*time.Second, "partial svg not loaded")
	tt.Frame()
	tt.Frame()
	found := false
	for _, s := range tt.Texts() {
		if strings.Contains(s, "不支持的特性：") && strings.Contains(s, "<image>") && strings.Contains(s, "filter") {
			found = true
		}
	}
	if !found {
		t.Fatalf("unsupported footer missing: %q", tt.Texts())
	}

	// 非法 SVG：落 unsupported，不当文本打开
	ws.openFile(root + "/bad.svg")
	waitFor(t, func() bool {
		return ws.dirs.file != nil && !ws.dirs.file.loading && ws.dirs.file.kind == "unsupported"
	}, 5*time.Second, "bad svg should be unsupported")
	if ws.dirs.file.ed != nil {
		t.Fatal("bad svg must not fall back to text editor")
	}
}

// 远程文件查看器与本地走同一解码/提示口径（读取经 fsx.FS）。
func TestRemoteFileSVGPreviewMatchesLocal(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	write(t, root+"/logo.svg", string(unsupportedSVG("#00ff00")))
	local := newWorkspace(nil)
	local.setMode("work")
	local.root = root
	local.openFile(root + "/logo.svg")
	waitFor(t, func() bool {
		return local.dirs.file != nil && !local.dirs.file.loading && local.dirs.file.kind == "image"
	}, 5*time.Second, "local svg not loaded")

	f := &fakeFS{
		home: "/home/u",
		dirs: map[string][]fsx.Entry{
			"/srv/proj": {fsx.Entry{Name: "logo.svg"}},
		},
		files: map[string][]byte{"/srv/proj/logo.svg": unsupportedSVG("#00ff00")},
	}
	remote := newWorkspace(nil)
	remote.chooseDirConnected("ssh://u@h:2222/srv/proj", f)
	remote.setLeftView(leftViewFiles)
	remote.openFile("ssh://u@h:2222/srv/proj/logo.svg")
	waitFor(t, func() bool {
		return remote.dirs.file != nil && !remote.dirs.file.loading && remote.dirs.file.kind == "image"
	}, 5*time.Second, "remote svg not loaded")
	if strings.Join(remote.dirs.file.img.unsupported, "|") != strings.Join(local.dirs.file.img.unsupported, "|") {
		t.Fatalf("remote unsupported = %v, local = %v, want same", remote.dirs.file.img.unsupported, local.dirs.file.img.unsupported)
	}
	tt := newWorkspaceTester(t, remote, 1180, 800)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("不支持的特性：") {
		t.Fatalf("remote svg footer missing: %q", tt.Texts())
	}
	// 远程刷新同口径：内容变化重解码并更新不支持特性提示
	f.files["/srv/proj/logo.svg"] = svgDoc("#0000ff", "")
	remote.reloadOpenFile()
	waitFor(t, func() bool {
		return remote.dirs.file != nil && !remote.dirs.file.loading && len(remote.dirs.file.img.unsupported) == 0
	}, 5*time.Second, "remote svg reload not applied")
	tt.Frame()
	tt.Frame()
	if tt.HasText("不支持的特性：") {
		t.Fatalf("remote svg footer not hidden after clean reload: %q", tt.Texts())
	}
}

// diff：SVG 按图片两侧对比（文本形态 SVG 不再落文本 diff），两侧各自展示
// 不支持特性列表；untracked 仅新侧。
func TestDiffSVGImageSidesAndFooter(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	gitInit(t, root)
	write(t, root+"/logo.svg", string(svgDoc("#ff0000", "")))
	gitRun(t, root, "add", ".")
	gitRun(t, root, "commit", "-m", "base")
	write(t, root+"/logo.svg", string(unsupportedSVG("#00ff00")))

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	repos := git.FindRepos(root)
	ws.applyScanState(root, repos, git.CollectChanges(repos))
	if len(ws.changes) != 1 {
		t.Fatalf("changes = %+v, want one svg change", ws.changes)
	}
	sides, err := loadSides(ws.changes[0])
	if err != nil {
		t.Fatal(err)
	}
	if !sides.binary || !strings.Contains(string(sides.binOld), "#ff0000") || !strings.Contains(string(sides.binNew), "#00ff00") {
		t.Fatalf("svg sides = binary:%v old:%q new:%q", sides.binary, sides.binOld, sides.binNew)
	}

	ws.openDiff(ws.changes[0])
	waitDiffLoaded(t, ws)
	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("旧版") || !tt.HasText("新版") {
		t.Fatalf("texts = %q, want both svg sides", tt.Texts())
	}
	found := false
	for _, s := range tt.Texts() {
		if strings.Contains(s, "不支持的特性：") && strings.Contains(s, "<image>") {
			found = true
		}
	}
	if !found {
		t.Fatalf("svg diff unsupported footer missing: %q", tt.Texts())
	}
	// 两侧图片像素颜色可区分（旧红新绿）
	oldInfo, okOld := tt.AccessByRole(ui.RoleImage, "旧版图片")
	newInfo, okNew := tt.AccessByRole(ui.RoleImage, "新版图片")
	if !okOld || !okNew {
		t.Fatalf("svg diff images missing: old=%v new=%v", okOld, okNew)
	}
	img := tt.Image()
	oc := img.RGBAAt(int(oldInfo.Bounds.X+oldInfo.Bounds.W/2), int(oldInfo.Bounds.Y+oldInfo.Bounds.H/2))
	nc := img.RGBAAt(int(newInfo.Bounds.X+newInfo.Bounds.W/2), int(newInfo.Bounds.Y+newInfo.Bounds.H/2))
	if oc.R < 200 || oc.G > 80 {
		t.Fatalf("old side pixel = %+v, want red", oc)
	}
	if nc.G < 200 || nc.R > 80 {
		t.Fatalf("new side pixel = %+v, want green", nc)
	}

	// untracked SVG：只有新侧字节
	write(t, root+"/new.svg", string(svgDoc("#0000ff", "")))
	repos = git.FindRepos(root)
	ws.applyScanState(root, repos, git.CollectChanges(repos))
	var untracked *git.Change
	for i := range ws.changes {
		if ws.changes[i].Path == "new.svg" {
			untracked = &ws.changes[i]
		}
	}
	if untracked == nil {
		t.Fatalf("untracked svg missing: %+v", ws.changes)
	}
	us, err := loadSides(*untracked)
	if err != nil {
		t.Fatal(err)
	}
	if !us.binary || len(us.binOld) != 0 || len(us.binNew) == 0 {
		t.Fatalf("untracked svg sides = binary:%v old:%d new:%d", us.binary, len(us.binOld), len(us.binNew))
	}
}

// staged SVG：新侧来自 index 而非工作区，两侧都按图片对比渲染。
func TestDiffStagedSVGPreview(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	gitInit(t, root)
	write(t, root+"/logo.svg", string(svgDoc("#ff0000", "")))
	gitRun(t, root, "add", ".")
	gitRun(t, root, "commit", "-m", "base")
	write(t, root+"/logo.svg", string(svgDoc("#00ff00", "")))
	gitRun(t, root, "add", "logo.svg")

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	repos := git.FindRepos(root)
	ws.applyScanState(root, repos, git.CollectChanges(repos))
	var staged *git.Change
	for i := range ws.changes {
		if ws.changes[i].Path == "logo.svg" && ws.changes[i].Section == "staged" {
			staged = &ws.changes[i]
		}
	}
	if staged == nil {
		t.Fatalf("staged svg change missing: %+v", ws.changes)
	}
	ws.openDiff(*staged)
	waitDiffLoaded(t, ws)
	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("旧版") || !tt.HasText("新版") {
		t.Fatalf("staged svg texts = %q, want both sides", tt.Texts())
	}
	newInfo, ok := tt.AccessByRole(ui.RoleImage, "新版图片")
	if !ok || newInfo.Bounds.W <= 0 || newInfo.Bounds.H <= 0 {
		t.Fatalf("staged svg new image missing: %+v ok=%v", newInfo, ok)
	}
	c := tt.Image().RGBAAt(int(newInfo.Bounds.X+newInfo.Bounds.W/2), int(newInfo.Bounds.Y+newInfo.Bounds.H/2))
	if c.G < 200 || c.R > 80 {
		t.Fatalf("staged svg new side pixel = %+v, want green from index", c)
	}
}

// 图片扩展名判定与解码共用同一来源：带点 SSH 主机名不干扰末段扩展名，
// Markdown 与文件/diff 一样经 decodeImagePreview 解析 SVG。
func TestImagePathClassificationAndSharedDecode(t *testing.T) {
	cases := []struct {
		path string
		img  bool
	}{
		{"ssh://u@host.example:2222/srv/logo.SVG", true},
		{"ssh://u@host.example:2222/srv/readme.txt", false},
		{"D:/dir/pic.png", true},
		{"noext", false},
	}
	for _, tc := range cases {
		if got := isImagePath(tc.path); got != tc.img {
			t.Errorf("isImagePath(%q) = %v, want %v", tc.path, got, tc.img)
		}
	}
	src, unsupported, err := decodeImagePreview("ssh://u@host.example:2222/srv/logo.svg", unsupportedSVG("#ff0000"))
	if err != nil || src == nil || len(unsupported) < 2 {
		t.Fatalf("shared svg decode = src:%v unsupported:%v err:%v", src != nil, unsupported, err)
	}
}

// SVG 的 currentColor 跟随主题正文色：深色主题下不能被画成黑色而不可见。
func TestFileSVGCurrentColorFollowsTheme(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	write(t, root+"/current.svg", `<svg xmlns="http://www.w3.org/2000/svg" width="40" height="20" viewBox="0 0 40 20"><rect width="40" height="20" fill="currentColor"/></svg>`)
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	ws.openFile(root + "/current.svg")
	waitFor(t, func() bool {
		return ws.dirs.file != nil && !ws.dirs.file.loading && ws.dirs.file.kind == "image"
	}, 5*time.Second, "currentColor svg not loaded")
	tt := newThemedWorkspaceTester(t, ws, 1180, 800, ui.DarkTheme())
	tt.Frame()
	tt.Frame()
	info, ok := tt.AccessByRole(ui.RoleImage, "图片预览")
	if !ok || info.Bounds.W <= 0 || info.Bounds.H <= 0 {
		t.Fatalf("svg image bounds missing: %+v ok=%v", info, ok)
	}
	c := tt.Image().RGBAAt(int(info.Bounds.X+info.Bounds.W/2), int(info.Bounds.Y+info.Bounds.H/2))
	if int(c.R)+int(c.G)+int(c.B) < 300 {
		t.Fatalf("currentColor pixel in dark theme = %+v, want light text color", c)
	}
}

// 远程 diff 的 SVG 两侧经 SSH git 对象 + SFTP 工作区读取，与本地同样解码。
func TestRemoteDiffSVGPreview(t *testing.T) {
	addr, _, sandbox := sshtest.StartSandboxServer(t, "pw", nil)
	host, port := sshtest.SplitHostPort(t, addr)
	conn, err := fsx.Dial(&fsx.Remote{User: "u", Host: host, Port: port}, "pw", true, "")
	if err != nil {
		t.Fatal(err)
	}
	fsx.RegisterRemote(conn)
	t.Cleanup(func() {
		fsx.UnregisterRemote(conn)
		conn.Close()
	})
	repo := filepath.Join(sandbox, "repo")
	gitInit(t, repo)
	write(t, filepath.Join(repo, "logo.svg"), string(svgDoc("#ff0000", "")))
	gitRun(t, repo, "add", ".")
	gitRun(t, repo, "commit", "-m", "base")
	write(t, filepath.Join(repo, "logo.svg"), string(unsupportedSVG("#00ff00")))
	spec := fmt.Sprintf("ssh://u@%s:%d/repo", host, port)
	v := git.Change{RepoPath: spec, Path: "logo.svg", Section: "unstaged", Code: "M"}

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = spec
	ws.openDiff(v)
	waitDiffLoaded(t, ws)
	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("旧版") || !tt.HasText("新版") {
		t.Fatalf("remote diff texts = %q, want both svg sides", tt.Texts())
	}
	if !tt.HasText("不支持的特性：") {
		t.Fatalf("remote diff svg footer missing: %q", tt.Texts())
	}
}
