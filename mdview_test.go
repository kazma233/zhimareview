package main

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"zhimareview/internal/fsx"
	"zhimareview/internal/git"
	"zhimareview/internal/sshtest"
)

// TestResolveMDImagePath 路径解析纯函数：远程 POSIX 语义、本地本机语义、
// percent 解码与 query/fragment 剥离，拒绝 http/data 地址。
func TestResolveMDImagePath(t *testing.T) {
	remoteCases := []struct {
		base, raw, want string
		ok              bool
	}{
		{"/srv/proj/docs", "img/a.png", "/srv/proj/docs/img/a.png", true},
		{"/srv/proj/docs", "./img/a.png", "/srv/proj/docs/img/a.png", true},
		{"/srv/proj/docs", "../assets/a.png", "/srv/proj/assets/a.png", true},
		{"/srv/proj/docs", "/opt/a.png", "/opt/a.png", true},
		{"/srv/proj/docs", "a%20b.png", "/srv/proj/docs/a b.png", true},
		{"/srv/proj/docs", "a.png?raw=1#frag", "/srv/proj/docs/a.png", true},
		{"/srv/proj/docs", "file:img/a.png", "/srv/proj/docs/img/a.png", true},
		{"/srv/proj/docs", "https://example.com/a.png", "", false},
		{"/srv/proj/docs", "http://example.com/a.png", "", false},
		{"/srv/proj/docs", "data:image/png;base64,AAAA", "", false},
		{"/srv/proj/docs", "", "", false},
	}
	for _, c := range remoteCases {
		got, ok := resolveMDImagePath(c.base, c.raw, true)
		if ok != c.ok || got != c.want {
			t.Errorf("remote resolve(%q, %q) = %q,%v; want %q,%v", c.base, c.raw, got, ok, c.want, c.ok)
		}
	}

	base := filepath.ToSlash(t.TempDir())
	got, ok := resolveMDImagePath(base, "img/a.png", false)
	want := filepath.ToSlash(filepath.Join(base, "img", "a.png"))
	if !ok || got != want {
		t.Errorf("local resolve relative = %q,%v; want %q,true", got, ok, want)
	}
	abs := filepath.ToSlash(filepath.Join(base, "abs.png"))
	got, ok = resolveMDImagePath(base, abs, false)
	if !ok || got != abs {
		t.Errorf("local resolve absolute = %q,%v; want %q,true", got, ok, abs)
	}
	if _, ok := resolveMDImagePath(base, "https://example.com/a.png", false); ok {
		t.Error("local resolve should reject http URL")
	}
}

// mdMemFS 是线程安全的远程内存 FS：Markdown LoadImage 在框架 goroutine
// 读取，测试主线程同时改文件，需要锁保护。
type mdMemFS struct {
	mu    sync.Mutex
	files map[string]mdMemFile
	reads int
	dirs  map[string][]fsx.Entry
}

type mdMemFile struct {
	data []byte
	mod  time.Time
}

func newMDMemFS(files map[string]mdMemFile) *mdMemFS {
	return &mdMemFS{files: files, dirs: map[string][]fsx.Entry{}}
}

func (f *mdMemFS) Roots() []string { return []string{"/"} }
func (f *mdMemFS) Home() string    { return "/home/u" }
func (f *mdMemFS) ReadDir(dir string) ([]fsx.Entry, error) {
	return nil, os.ErrNotExist
}
func (f *mdMemFS) ReadFile(p string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reads++
	file, ok := f.files[p]
	if !ok {
		return nil, os.ErrNotExist
	}
	return append([]byte(nil), file.data...), nil
}
func (f *mdMemFS) Stat(p string) (os.FileInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	file, ok := f.files[p]
	if !ok {
		return nil, os.ErrNotExist
	}
	return mdMemInfo{name: p, size: int64(len(file.data)), mod: file.mod}, nil
}

func (f *mdMemFS) set(p string, data []byte, mod time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.files == nil {
		f.files = map[string]mdMemFile{}
	}
	f.files[p] = mdMemFile{data: append([]byte(nil), data...), mod: mod}
}

func (f *mdMemFS) remove(p string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.files, p)
}

func (f *mdMemFS) readCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.reads
}

type mdMemInfo struct {
	name string
	size int64
	mod  time.Time
}

func (i mdMemInfo) Name() string       { return i.name }
func (i mdMemInfo) Size() int64        { return i.size }
func (i mdMemInfo) Mode() os.FileMode  { return 0 }
func (i mdMemInfo) IsDir() bool        { return false }
func (i mdMemInfo) ModTime() time.Time { return i.mod }
func (i mdMemInfo) Sys() any           { return nil }

// solidPNG 生成纯色 PNG 夹具：颜色不同即可断言画出的确实是哪张图。
func solidPNG(t *testing.T, w, h int, r, g, b uint8) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	c := color.RGBA{R: r, G: g, B: b, A: 255}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

var (
	mdRed   = color.RGBA{R: 220, G: 30, B: 30, A: 255}
	mdBlue  = color.RGBA{R: 30, G: 70, B: 220, A: 255}
	mdGreen = color.RGBA{R: 30, G: 190, B: 60, A: 255}
)

const mdTestW = 1180

// mdCenteredColor 取无障碍树里已加载图片的中心像素色（占位行不是
// RoleImage 且尺寸小，自然被跳过）。
func mdCenteredColor(tt *ui.Tester, name string) (color.RGBA, bool) {
	info, ok := tt.AccessByRole(ui.RoleImage, name)
	if !ok || info.Bounds.W < 4 || info.Bounds.H < 4 {
		return color.RGBA{}, false
	}
	img := tt.Image()
	if img == nil || img.Bounds().Dx() == 0 {
		return color.RGBA{}, false
	}
	scale := float32(img.Bounds().Dx()) / mdTestW
	x := int((info.Bounds.X + info.Bounds.W/2) * scale)
	y := int((info.Bounds.Y + info.Bounds.H/2) * scale)
	if !image.Pt(x, y).In(img.Bounds()) {
		return color.RGBA{}, false
	}
	c := img.RGBAAt(x, y)
	return color.RGBA{R: c.R, G: c.G, B: c.B, A: c.A}, true
}

func mdColorNear(a, b color.RGBA) bool {
	d := func(x, y uint8) int {
		if x > y {
			return int(x - y)
		}
		return int(y - x)
	}
	return d(a.R, b.R) <= 16 && d(a.G, b.G) <= 16 && d(a.B, b.B) <= 16
}

// mdWaitColor 反复渲染直到名为 name 的图片画出期望颜色。
func mdWaitColor(t *testing.T, tt *ui.Tester, name string, want color.RGBA) {
	t.Helper()
	waitFor(t, func() bool {
		tt.Frame()
		c, ok := mdCenteredColor(tt, name)
		return ok && mdColorNear(c, want)
	}, 5*time.Second, "markdown image "+name+" did not show expected color")
}

// mdShowPreview 把本地 Markdown 预览切到「预览」态（默认源码）。
func mdShowPreview(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if err := tt.Click("预览"); err != nil {
		t.Fatalf("click 预览: %v", err)
	}
	tt.Frame()
	tt.Frame()
}

// mdWriteSolid 写一张纯色图片到本地目录。
func mdWriteSolid(t *testing.T, p string, w, h int, c [3]uint8) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, solidPNG(t, w, h, c[0], c[1], c[2]), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestMarkdownImageLocalPreviewAndRefresh 本地预览加载相对路径图片；watch
// 提示（目录级）命中图片变化时，Markdown 文本未变也要重读并刷新画面。
func TestMarkdownImageLocalPreviewAndRefresh(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	write(t, root+"/docs/README.md", "# Doc\n\n![pic](img/pic.png)\n")
	mdWriteSolid(t, filepath.Join(root, "docs", "img", "pic.png"), 24, 16, [3]uint8{220, 30, 30})

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	ws.openFile(root + "/docs/README.md")
	waitFileLoaded(t, ws)
	tt := newWorkspaceTester(t, ws, mdTestW, 800)
	tt.Frame()
	tt.Frame()
	mdShowPreview(t, tt)
	mdWaitColor(t, tt, "pic", mdRed)
	n := ws.dirs.file.md.refs["img/pic.png"].stat.size

	// 覆盖图片（尺寸与 mtime 都变），watch 目录级提示命中 docs。
	mdWriteSolid(t, filepath.Join(root, "docs", "img", "pic.png"), 32, 16, [3]uint8{30, 70, 220})
	if err := os.Chtimes(filepath.Join(root, "docs", "img", "pic.png"), time.Now().Add(time.Second), time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	ws.handleFsEvents(root, []string{"docs"})
	mdWaitColor(t, tt, "pic", mdBlue)
	if got := ws.dirs.file.md.refs["img/pic.png"].stat.size; got == n {
		t.Errorf("image stat not refreshed: size still %d", got)
	}
}

// TestMarkdownImageSameRelativeURLDirsIsolated 两个目录的同名相对 URL 不能
// 共用 Options 图片缓存（旧实现 ws.mdOpts 共享时 b 会显示 a 的图）。
func TestMarkdownImageSameRelativeURLDirsIsolated(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	write(t, root+"/a/docs/README.md", "![pic](pic.png)\n")
	write(t, root+"/b/docs/README.md", "![pic](pic.png)\n")
	mdWriteSolid(t, filepath.Join(root, "a", "docs", "pic.png"), 24, 16, [3]uint8{220, 30, 30})
	mdWriteSolid(t, filepath.Join(root, "b", "docs", "pic.png"), 24, 16, [3]uint8{30, 70, 220})

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	tt := newWorkspaceTester(t, ws, mdTestW, 800)

	ws.openFile(root + "/a/docs/README.md")
	waitFileLoaded(t, ws)
	tt.Frame()
	tt.Frame()
	mdShowPreview(t, tt)
	mdWaitColor(t, tt, "pic", mdRed)

	ws.openFile(root + "/b/docs/README.md")
	waitFileLoaded(t, ws)
	tt.Frame()
	tt.Frame()
	mdShowPreview(t, tt)
	mdWaitColor(t, tt, "pic", mdBlue)
}

// TestMarkdownImageRemotePreviewAndPollRefresh 远程图片经 fsx.FS（SFTP 同一
// 接口）读取；缺图先显示 alt，文件出现后轮询自动加载；覆盖已有图片后轮询
// 自动刷新。
func TestMarkdownImageRemotePreviewAndPollRefresh(t *testing.T) {
	t0 := time.Now().Add(-time.Minute)
	f := newMDMemFS(map[string]mdMemFile{
		"/srv/proj/docs/README.md": {
			data: []byte("# Doc\n\n![pic](img/pic.png)\n\n![later](img/later.png)\n"),
			mod:  t0,
		},
		"/srv/proj/docs/img/pic.png": {
			data: solidPNG(t, 24, 16, 220, 30, 30),
			mod:  t0,
		},
	})
	ws := newWorkspace(nil)
	ws.chooseDirConnected("ssh://u@h:2222/srv/proj", f)
	ws.openFile("ssh://u@h:2222/srv/proj/docs/README.md")
	waitFileLoaded(t, ws)
	tt := newWorkspaceTester(t, ws, mdTestW, 800)
	tt.Frame()
	tt.Frame()
	mdShowPreview(t, tt)
	mdWaitColor(t, tt, "pic", mdRed)
	if !tt.HasText("later") {
		t.Fatal("missing remote image should show its alt text")
	}

	// 缺图出现：轮询发现 exists false -> true，重新加载。
	f.set("/srv/proj/docs/img/later.png", solidPNG(t, 24, 16, 30, 190, 60), t0.Add(time.Second))
	ws.pollRefresh(ws.root)
	mdWaitColor(t, tt, "later", mdGreen)

	// 已有图片变更：大小/mtime 变化，轮询刷新画面。
	f.set("/srv/proj/docs/img/pic.png", solidPNG(t, 32, 16, 30, 70, 220), t0.Add(2*time.Second))
	ws.pollRefresh(ws.root)
	mdWaitColor(t, tt, "pic", mdBlue)

	// 图片被删除：轮询后回到 alt 占位，不残留旧图。
	f.remove("/srv/proj/docs/img/later.png")
	ws.pollRefresh(ws.root)
	waitFor(t, func() bool {
		tt.Frame()
		c, ok := mdCenteredColor(tt, "later")
		return tt.HasText("later") && (!ok || !mdColorNear(c, mdGreen))
	}, 5*time.Second, "deleted remote image should fall back to alt text")
}

// TestMarkdownImageRemoteRetryAfterReconnect 断线前加载失败的图片，重连落地
// 后要重建 Options 重新加载（框架对失败结果会永久缓存）。
func TestMarkdownImageRemoteRetryAfterReconnect(t *testing.T) {
	doc := "# Doc\n\n![pic](img/pic.png)\n"
	oldFS := newMDMemFS(map[string]mdMemFile{
		"/srv/proj/docs/README.md": {data: []byte(doc), mod: time.Now()},
	})
	ws := newWorkspace(nil)
	ws.chooseDirConnected("ssh://u@h:2222/srv/proj", oldFS)
	ws.openFile("ssh://u@h:2222/srv/proj/docs/README.md")
	waitFileLoaded(t, ws)
	tt := newWorkspaceTester(t, ws, mdTestW, 800)
	tt.Frame()
	tt.Frame()
	mdShowPreview(t, tt)
	if !tt.HasText("pic") {
		t.Fatal("failed remote image should show alt text before reconnect")
	}

	newFS := newMDMemFS(map[string]mdMemFile{
		"/srv/proj/docs/README.md":   {data: []byte(doc), mod: time.Now()},
		"/srv/proj/docs/img/pic.png": {data: solidPNG(t, 24, 16, 30, 190, 60), mod: time.Now()},
	})
	ws.resumeRemoteRoot(ws.remote, ws.pureRoot(), newFS)
	mdWaitColor(t, tt, "pic", mdGreen)
}

// TestMarkdownImageSSHFilePreviewAndRefresh 真实 SFTP 链路：浏览远程目录里的
// Markdown，图片经 SSH/SFTP 读取；文件变化后轮询刷新。
func TestMarkdownImageSSHFilePreviewAndRefresh(t *testing.T) {
	addr, _, sandbox := sshtest.StartSandboxServer(t, "pw", nil)
	host, port := sshtest.SplitHostPort(t, addr)
	conn, err := fsx.Dial(&fsx.Remote{User: "u", Host: host, Port: port}, "pw", true, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })

	docPath := filepath.Join(sandbox, "proj", "docs", "README.md")
	picPath := filepath.Join(sandbox, "proj", "docs", "img", "pic.png")
	write(t, docPath, "# Doc\n\n![pic](img/pic.png)\n")
	mdWriteSolid(t, picPath, 24, 16, [3]uint8{220, 30, 30})

	spec := fmt.Sprintf("ssh://u@%s:%d/proj", host, port)
	ws := newWorkspace(nil)
	ws.chooseDirConnected(spec, conn)
	ws.openFile(spec + "/docs/README.md")
	waitFileLoaded(t, ws)
	tt := newWorkspaceTester(t, ws, mdTestW, 800)
	tt.Frame()
	tt.Frame()
	mdShowPreview(t, tt)
	mdWaitColor(t, tt, "pic", mdRed)

	mdWriteSolid(t, picPath, 32, 16, [3]uint8{30, 70, 220})
	ws.pollRefresh(ws.root)
	mdWaitColor(t, tt, "pic", mdBlue)
}

// TestMarkdownImageSSHDiffPreview 远程 diff 的 Markdown 预览走同一套加载：
// 新侧内容里的相对图片经 SFTP 读取。
func TestMarkdownImageSSHDiffPreview(t *testing.T) {
	addr, _, sandbox := sshtest.StartSandboxServer(t, "pw", nil)
	host, port := sshtest.SplitHostPort(t, addr)
	conn, err := fsx.Dial(&fsx.Remote{User: "u", Host: host, Port: port}, "pw", true, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })

	repo := filepath.Join(sandbox, "repo")
	gitInit(t, repo)
	write(t, filepath.Join(repo, "docs", "README.md"), "# v1\n")
	mdWriteSolid(t, filepath.Join(repo, "docs", "img", "pic.png"), 24, 16, [3]uint8{220, 30, 30})
	gitRun(t, repo, "add", "docs")
	gitRun(t, repo, "commit", "-m", "docs")
	write(t, filepath.Join(repo, "docs", "README.md"), "# v2\n\n![pic](img/pic.png)\n")

	spec := fmt.Sprintf("ssh://u@%s:%d/repo", host, port)
	ws := newWorkspace(nil)
	ws.chooseDirConnected(fmt.Sprintf("ssh://u@%s:%d", host, port)+"/repo", conn)
	ws.openDiff(git.Change{RepoPath: spec, Path: "docs/README.md", Section: "unstaged", Code: "M"})
	waitDiffLoaded(t, ws)
	tt := newWorkspaceTester(t, ws, mdTestW, 800)
	tt.Frame()
	tt.Frame()
	if err := tt.Click("预览"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	mdWaitColor(t, tt, "pic", mdRed)
}

// TestResolveMDTarget 链接/图片目标解析：../ 相对路径、#锚点、query 剥离、
// 未知 scheme 拒绝与本地 Windows 盘符不误判。
func TestResolveMDTarget(t *testing.T) {
	cases := []struct {
		base, raw string
		remote    bool
		target    string
		frag      string
		ok        bool
	}{
		{"/srv/proj/docs", "../README.md", true, "/srv/proj/README.md", "", true},
		{"/srv/proj/docs", "../README.md#install", true, "/srv/proj/README.md", "install", true},
		{"/srv/proj/docs", "#local", true, "", "local", true},
		{"/srv/proj/docs", "a.md?x=1#sec", true, "/srv/proj/docs/a.md", "sec", true},
		{"/srv/proj/docs", "javascript:alert(1)", true, "", "", false},
		{"/srv/proj/docs", "file:../b.md", true, "/srv/proj/b.md", "", true},
		{"/srv/proj/docs", "https://example.com/a.md", true, "", "", false},
		{"/srv/proj/docs", "", true, "", "", false},
	}
	for _, c := range cases {
		got, frag, ok := resolveMDTarget(c.base, c.raw, c.remote)
		if ok != c.ok || got != c.target || frag != c.frag {
			t.Errorf("resolveMDTarget(%q, %q, remote=%v) = %q,%q,%v; want %q,%q,%v",
				c.base, c.raw, c.remote, got, frag, ok, c.target, c.frag, c.ok)
		}
	}
	// 本地：../ 解析与 Windows 盘符不被当成 scheme
	base := filepath.ToSlash(filepath.Join(t.TempDir(), "docs"))
	got, _, ok := resolveMDTarget(base, "../README.md", false)
	want := filepath.ToSlash(filepath.Join(filepath.Dir(base), "README.md"))
	if !ok || got != want {
		t.Errorf("local ../ resolve = %q,%v; want %q,true", got, ok, want)
	}
	if got, _, ok := resolveMDTarget("C:/repos/docs", "C:/repos/a.md", false); !ok || got != "C:/repos/a.md" {
		t.Errorf("windows drive resolve = %q,%v; want C:/repos/a.md,true", got, ok)
	}
	if _, _, ok := resolveMDTarget(base, "javascript:alert(1)", false); ok {
		t.Error("local resolve should reject javascript: scheme")
	}
}

// mdClickLinkWithMods 按住 mods 点击 Markdown 预览里整行文本 whole 中的
// 链接文字 s。
func mdClickLinkWithMods(t *testing.T, tt *ui.Tester, whole, s string, mods ui.Modifiers) {
	t.Helper()
	r, ok := tt.Find(whole)
	if !ok {
		t.Fatalf("no %q in %q", whole, tt.Texts())
	}
	i := strings.Index(whole, s)
	var x float32
	newTester(t, func() {
		c := ui.Current()
		x = c.ShapeText(whole[:i], style.Attr{}, 0).Width + c.ShapeText(s, style.Attr{}, 0).Width/2
	}, 10, 10)
	tt.HoldModifiers(mods)
	tt.ClickAt(ui.Point{X: r.X + x, Y: r.Y + r.H/2})
	tt.HoldModifiers(0)
	tt.Frame()
}

// mdClickLink 按住 Cmd 点击 Markdown 预览里整行文本 whole 中的链接文字 s。
func mdClickLink(t *testing.T, tt *ui.Tester, whole, s string) {
	t.Helper()
	mdClickLinkWithMods(t, tt, whole, s, ui.Cmd)
}

// TestMarkdownLinkLocalRelativeOpensFile 本地预览点击 ../ 相对链接在应用内
// 打开目标文件；带 #锚点的跨文件链接直接进预览并滚到对应标题。
func TestMarkdownLinkLocalRelativeOpensFile(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	write(t, root+"/docs/README.md", "# 文档\n\n[指南](../guide.md)\n\n[安装](../guide.md#install)\n")
	write(t, root+"/guide.md", "# 指南\n\n"+strings.Repeat("填充段落。\n\n", 40)+"# Install\n\n安装步骤。\n")

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	ws.openFile(root + "/docs/README.md")
	waitFileLoaded(t, ws)
	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	tt.Frame()
	mdShowPreview(t, tt)
	mdClickLink(t, tt, "指南", "指南")
	waitFileLoaded(t, ws)
	tt.Frame()
	tt.Frame()
	if ws.dirs.file.abs != root+"/guide.md" {
		t.Fatalf("opened %q, want ../guide.md resolved to %q", ws.dirs.file.abs, root+"/guide.md")
	}
	if ws.mdPreview {
		t.Fatal("plain file link should open in default source view")
	}

	// 回到 README，点带 #锚点的链接：直接进预览并滚到标题
	ws.openFile(root + "/docs/README.md")
	waitFileLoaded(t, ws)
	tt.Frame()
	tt.Frame()
	mdShowPreview(t, tt)
	mdClickLink(t, tt, "安装", "安装")
	waitFileLoaded(t, ws)
	tt.Frame()
	tt.Frame()
	tt.Frame()
	if ws.dirs.file.abs != root+"/guide.md" || !ws.mdPreview {
		t.Fatalf("anchor link opened abs=%q preview=%v, want guide.md in preview", ws.dirs.file.abs, ws.mdPreview)
	}
	if r, ok := tt.Find("安装步骤。"); !ok || r.Y < 0 || r.Y+r.H > 800 {
		t.Fatalf("anchor target bounds = %+v ok=%v, want scrolled into window", r, ok)
	}
}

// TestMarkdownLinkRemoteRelativeOpensFile 远程预览点击 ../ 链接经模型路径
// （ssh:// 前缀）打开远程文件，读取走同一 fs 快照。
func TestMarkdownLinkRemoteRelativeOpensFile(t *testing.T) {
	f := newMDMemFS(map[string]mdMemFile{
		"/srv/proj/docs/README.md": {data: []byte("# Doc\n\n[guide](../guide.md)\n"), mod: time.Now()},
		"/srv/proj/guide.md":       {data: []byte("# Guide\n\nhello\n"), mod: time.Now()},
	})
	ws := newWorkspace(nil)
	ws.chooseDirConnected("ssh://u@h:2222/srv/proj", f)
	ws.openFile("ssh://u@h:2222/srv/proj/docs/README.md")
	waitFileLoaded(t, ws)
	tt := newWorkspaceTester(t, ws, mdTestW, 800)
	tt.Frame()
	tt.Frame()
	mdShowPreview(t, tt)
	mdClickLink(t, tt, "guide", "guide")
	waitFileLoaded(t, ws)
	tt.Frame()
	tt.Frame()
	if ws.dirs.file.abs != "ssh://u@h:2222/srv/proj/guide.md" {
		t.Fatalf("opened %q, want remote ../guide.md model path", ws.dirs.file.abs)
	}
	if ws.dirs.file.content != "# Guide\n\nhello\n" {
		t.Fatalf("content = %q, want read from remote fs", ws.dirs.file.content)
	}
}

// TestMarkdownLinkExternalOpensURL 外部 http 链接仍走系统浏览器，不被
// OnLink 拦截成文件路径。
func TestMarkdownLinkExternalOpensURL(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	write(t, root+"/a.md", "[site](https://example.com/x)\n")
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	ws.openFile(root + "/a.md")
	waitFileLoaded(t, ws)
	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	tt.Frame()
	mdShowPreview(t, tt)
	mdClickLink(t, tt, "site", "site")
	if got := tt.OpenedURLs(); len(got) != 1 || got[0] != "https://example.com/x" {
		t.Fatalf("opened URLs = %q, want https://example.com/x", got)
	}
	if ws.dirs.file.abs != root+"/a.md" {
		t.Fatalf("external link changed opened file to %q", ws.dirs.file.abs)
	}
}

// TestMarkdownLinkPlainClickSuppressed 不按修饰键左键点文件/外链/同文档锚点
// 都不跳转、不滚动；按住 Cmd 点同文档锚点才滚到标题。
func TestMarkdownLinkPlainClickSuppressed(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	write(t, root+"/a.md", "# 文档\n\n[file](guide.md)\n\n[site](https://example.com/x)\n\n[skip](#bottom)\n\n"+
		strings.Repeat("填充段落。\n\n", 60)+"# Bottom\n\n底部标记\n")
	write(t, root+"/guide.md", "# 指南\n")
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	ws.openFile(root + "/a.md")
	waitFileLoaded(t, ws)
	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	tt.Frame()
	mdShowPreview(t, tt)

	mdClickLinkWithMods(t, tt, "file", "file", 0)
	if ws.dirs.file.abs != root+"/a.md" {
		t.Fatalf("plain click opened %q, want stay on a.md", ws.dirs.file.abs)
	}
	mdClickLinkWithMods(t, tt, "site", "site", 0)
	if got := tt.OpenedURLs(); len(got) != 0 {
		t.Fatalf("plain click opened URLs %q, want none", got)
	}
	if r, ok := tt.Find("底部标记"); ok && r.Y >= 0 && r.Y+r.H <= 800 {
		t.Fatalf("setup: bottom marker already in window: %+v", r)
	}
	mdClickLinkWithMods(t, tt, "skip", "skip", 0)
	tt.Frame()
	tt.Frame()
	if r, ok := tt.Find("底部标记"); ok && r.Y >= 0 && r.Y+r.H <= 800 {
		t.Fatalf("plain anchor click scrolled to %+v", r)
	}
	mdClickLink(t, tt, "skip", "skip")
	tt.Frame()
	tt.Frame()
	tt.Frame()
	if r, ok := tt.Find("底部标记"); !ok || r.Y < 0 || r.Y+r.H > 800 {
		t.Fatalf("modifier anchor click bounds = %+v ok=%v, want scrolled into window", r, ok)
	}
}

// TestMarkdownLinkTooltipImmediateWithModifier 按住 Ctrl/Cmd 悬停链接时立即
// 显示目标提示；不按修饰键仍等默认悬停延时。
func TestMarkdownLinkTooltipImmediateWithModifier(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	write(t, root+"/a.md", "# Doc\n\n[guide](guide.md)\n")
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	ws.openFile(root + "/a.md")
	waitFileLoaded(t, ws)
	tt := newWorkspaceTester(t, ws, 800, 600)
	tt.Frame()
	tt.Frame()
	mdShowPreview(t, tt)
	r, ok := tt.Find("guide")
	if !ok {
		t.Fatalf("no link text in %q", tt.Texts())
	}
	var w float32
	newTester(t, func() {
		w = ui.Current().ShapeText("guide", style.Attr{}, 0).Width
	}, 10, 10)
	p := ui.Point{X: r.X + w/2, Y: r.Y + r.H/2}

	tt.MoveTo(p)
	if tt.HasText("guide.md") {
		t.Fatal("link tip showed immediately without modifier")
	}
	tt.Advance(700 * time.Millisecond)
	if !tt.HasText("guide.md") {
		t.Fatalf("link tip missing after hover delay: %q", tt.Texts())
	}
	tt.MoveTo(ui.Point{X: 5, Y: 5})
	tt.HoldModifiers(ui.Cmd)
	tt.MoveTo(p)
	if !tt.HasText("guide.md") {
		t.Fatalf("link tip not immediate with modifier held: %q", tt.Texts())
	}
	tt.HoldModifiers(0)
}

// TestMarkdownLinkSSHRelative 真实 SFTP：远程预览里的 ../ 链接打开远程文件。
func TestMarkdownLinkSSHRelative(t *testing.T) {
	addr, _, sandbox := sshtest.StartSandboxServer(t, "pw", nil)
	host, port := sshtest.SplitHostPort(t, addr)
	conn, err := fsx.Dial(&fsx.Remote{User: "u", Host: host, Port: port}, "pw", true, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })

	write(t, filepath.Join(sandbox, "proj", "docs", "README.md"), "# Doc\n\n[guide](../guide.md)\n")
	write(t, filepath.Join(sandbox, "proj", "guide.md"), "# Guide\n\nremote target\n")

	spec := fmt.Sprintf("ssh://u@%s:%d/proj", host, port)
	ws := newWorkspace(nil)
	ws.chooseDirConnected(spec, conn)
	ws.openFile(spec + "/docs/README.md")
	waitFileLoaded(t, ws)
	tt := newWorkspaceTester(t, ws, mdTestW, 800)
	tt.Frame()
	tt.Frame()
	mdShowPreview(t, tt)
	mdClickLink(t, tt, "guide", "guide")
	waitFileLoaded(t, ws)
	tt.Frame()
	tt.Frame()
	if ws.dirs.file.abs != spec+"/guide.md" {
		t.Fatalf("opened %q, want remote guide.md", ws.dirs.file.abs)
	}
	if ws.dirs.file.content != "# Guide\n\nremote target\n" {
		t.Fatalf("content = %q, want remote target", ws.dirs.file.content)
	}
}

// TestMarkdownLinkModifiedAnchorOpensPreview 跨文件链接指向有改动的 Markdown
// 且带 #锚点：diff 也直接进预览并滚动到标题。
func TestMarkdownLinkModifiedAnchorOpensPreview(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	gitInit(t, root)
	write(t, root+"/README.md", "# 文档\n\n[安装](guide.md#install)\n")
	write(t, root+"/guide.md", "# 指南\n\n"+strings.Repeat("填充段落。\n\n", 40)+"# Install\n\n安装步骤。\n")
	gitRun(t, root, "add", ".")
	gitRun(t, root, "commit", "-m", "docs")
	// 让 guide.md 成为带未提交改动的文件（走 diff 路径）
	write(t, root+"/guide.md", "# 指南\n\n"+strings.Repeat("填充段落。\n\n", 40)+"# Install\n\n安装步骤。\n\n新增一行。\n")

	ws := newWorkspace(nil)
	scanWorkspace(t, ws, root)
	ws.openFile(root + "/README.md")
	waitFileLoaded(t, ws)
	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	tt.Frame()
	mdShowPreview(t, tt)
	mdClickLink(t, tt, "安装", "安装")
	waitDiffLoaded(t, ws)
	tt.Frame()
	tt.Frame()
	tt.Frame()
	if ws.diffv.open == nil || ws.diffv.target() != root+"/guide.md" || !ws.mdPreview {
		t.Fatalf("anchor link to modified markdown: open=%v preview=%v", ws.diffv.open, ws.mdPreview)
	}
	if r, ok := tt.Find("安装步骤。"); !ok || r.Y < 0 || r.Y+r.H > 800 {
		t.Fatalf("anchor target bounds = %+v ok=%v, want scrolled into window", r, ok)
	}
}

// TestMarkdownLinkSameFileStaysInPreview 预览里点指向当前文件自身的相对
// 链接（无锚点）视为 no-op，留在预览态不重载。
func TestMarkdownLinkSameFileStaysInPreview(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	write(t, root+"/README.md", "# 文档\n\n[self](README.md)\n\n正文\n")
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	ws.openFile(root + "/README.md")
	waitFileLoaded(t, ws)
	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	tt.Frame()
	mdShowPreview(t, tt)
	mdClickLink(t, tt, "self", "self")
	tt.Frame()
	tt.Frame()
	if !ws.mdPreview {
		t.Fatal("same-file link should keep preview active")
	}
	if ws.dirs.file == nil || ws.dirs.file.loading {
		t.Fatalf("same-file link reloaded the file: %+v", ws.dirs.file)
	}
}

// TestMarkdownLinkMissingOrDirNotifies 链接目标是缺失文件或目录时走应用内
// 通知，不弹模态、不切换主区。
func TestMarkdownLinkMissingOrDirNotifies(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	write(t, root+"/README.md", "# 文档\n\n[missing](nope.md)\n\n[dir](sub)\n")
	if err := os.MkdirAll(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	a := restoreApplication(testSession(0, root))
	ws := a.activeTab()
	ws.setMode("work")
	ws.root = root
	ws.openFile(root + "/README.md")
	waitFileLoaded(t, ws)
	tt := newTester(t, a.view, 1180, 800)
	tt.Frame()
	tt.Frame()
	mdShowPreview(t, tt)
	mdClickLink(t, tt, "missing", "missing")
	tt.Frame()
	tt.Frame()
	if !tt.HasText("链接目标不存在") {
		t.Fatalf("missing link notice missing: %q", tt.Texts())
	}
	if ws.err != nil {
		t.Fatalf("missing link opened error dialog: %+v", ws.err)
	}
	if ws.dirs.file == nil || ws.dirs.file.abs != root+"/README.md" {
		t.Fatalf("missing link changed opened file: %+v", ws.dirs.file)
	}
	mdClickLink(t, tt, "dir", "dir")
	tt.Frame()
	tt.Frame()
	if !tt.HasText("链接目标是目录") {
		t.Fatalf("dir link notice missing: %q", tt.Texts())
	}
}

// TestMarkdownImageDataURL data: 内嵌图片直接在内存解码显示，不落 refs。
func TestMarkdownImageDataURL(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	png := solidPNG(t, 24, 16, 220, 30, 30)
	dataURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)
	write(t, root+"/a.md", "# Doc\n\n![pic]("+dataURL+")\n")
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	ws.openFile(root + "/a.md")
	waitFileLoaded(t, ws)
	tt := newWorkspaceTester(t, ws, mdTestW, 800)
	tt.Frame()
	tt.Frame()
	mdShowPreview(t, tt)
	mdWaitColor(t, tt, "pic", mdRed)
	if _, ok := ws.dirs.file.md.refs[dataURL]; ok {
		t.Fatal("data URL image should not be recorded in refs")
	}
}

// TestMarkdownImageOutsideRootRefresh 工作区根外的图片（../assets）收不到
// 本根 watch 提示，靠 refreshMDImages(nil) 全量 stat 刷新（与远程轮询同口径）。
func TestMarkdownImageOutsideRootRefresh(t *testing.T) {
	base := filepath.ToSlash(t.TempDir())
	root := base + "/proj"
	write(t, root+"/README.md", "# Doc\n\n![pic](../assets/pic.png)\n")
	mdWriteSolid(t, filepath.Join(base, "assets", "pic.png"), 24, 16, [3]uint8{220, 30, 30})
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	ws.openFile(root + "/README.md")
	waitFileLoaded(t, ws)
	tt := newWorkspaceTester(t, ws, mdTestW, 800)
	tt.Frame()
	tt.Frame()
	mdShowPreview(t, tt)
	mdWaitColor(t, tt, "pic", mdRed)

	mdWriteSolid(t, filepath.Join(base, "assets", "pic.png"), 32, 16, [3]uint8{30, 70, 220})
	if err := os.Chtimes(filepath.Join(base, "assets", "pic.png"), time.Now().Add(time.Second), time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	// 根内 hint 不应命中根外图片
	ws.handleFsEvents(root, []string{"README.md"})
	tt.Frame()
	if c, ok := mdCenteredColor(tt, "pic"); ok && mdColorNear(c, mdBlue) {
		t.Fatal("outside-root image refreshed from root hint, want only full stat")
	}
	ws.refreshMDImages(nil)
	mdWaitColor(t, tt, "pic", mdBlue)
}

// TestMarkdownImageHintMismatchSkips 本地 watch 提示与图片无关时不触发刷新。
func TestMarkdownImageHintMismatchSkips(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	write(t, root+"/README.md", "# Doc\n\n![pic](img/pic.png)\n")
	mdWriteSolid(t, filepath.Join(root, "img", "pic.png"), 24, 16, [3]uint8{220, 30, 30})
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	ws.openFile(root + "/README.md")
	waitFileLoaded(t, ws)
	tt := newWorkspaceTester(t, ws, mdTestW, 800)
	tt.Frame()
	tt.Frame()
	mdShowPreview(t, tt)
	mdWaitColor(t, tt, "pic", mdRed)

	mdWriteSolid(t, filepath.Join(root, "img", "pic.png"), 32, 16, [3]uint8{30, 70, 220})
	if err := os.Chtimes(filepath.Join(root, "img", "pic.png"), time.Now().Add(time.Second), time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	// 提示只落在无关文件：不命中 Markdown 也不命中图片，不刷新
	ws.refreshMDImages([]string{"unrelated.txt"})
	tt.Frame()
	if c, ok := mdCenteredColor(tt, "pic"); ok && mdColorNear(c, mdBlue) {
		t.Fatal("image refreshed on unrelated hint")
	}
	// 命中图片目录：刷新
	ws.refreshMDImages([]string{"img"})
	mdWaitColor(t, tt, "pic", mdBlue)
}

// TestMarkdownLinkUnknownSchemeIgnored 未知 scheme（javascript: 等）被
// OnLink 忽略：不打开文件、不切换主区。
func TestMarkdownLinkUnknownSchemeIgnored(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	write(t, root+"/a.md", "# A\n")
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	ws.openFile(root + "/a.md")
	waitFileLoaded(t, ws)
	md := ws.dirs.file.md
	if md == nil {
		t.Fatal("markdown session not created")
	}
	for _, raw := range []string{"javascript:alert(1)", "data:text/html,<b>x</b>", "unknown:thing"} {
		if md.handleLink(raw) {
			t.Errorf("handleLink(%q) = true, want ignored", raw)
		}
	}
	if ws.dirs.file == nil || ws.dirs.file.abs != root+"/a.md" {
		t.Fatalf("unknown scheme changed opened file: %+v", ws.dirs.file)
	}
}

// TestMarkdownLinkFileSchemeOpens 带 file: 前缀的相对链接经 OnLink 在应用
// 内打开目标文件。
func TestMarkdownLinkFileSchemeOpens(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	write(t, root+"/docs/README.md", "# Doc\n\n[g](file:../guide.md)\n")
	write(t, root+"/guide.md", "# Guide\n\nbody\n")
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	ws.openFile(root + "/docs/README.md")
	waitFileLoaded(t, ws)
	tt := newWorkspaceTester(t, ws, mdTestW, 800)
	tt.Frame()
	tt.Frame()
	mdShowPreview(t, tt)
	mdClickLink(t, tt, "g", "g")
	waitFileLoaded(t, ws)
	if ws.dirs.file.abs != root+"/guide.md" {
		t.Fatalf("file: link opened %q, want guide.md", ws.dirs.file.abs)
	}
}

// TestMarkdownSessionOpenStaleGenIgnored 会话作废（连接/根切换推进
// transportGen）后，旧会话的链接点击不打开旧连接目标。
func TestMarkdownSessionOpenStaleGenIgnored(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	write(t, root+"/a.md", "# A\n")
	write(t, root+"/b.md", "# B\n")
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	ws.openFile(root + "/a.md")
	waitFileLoaded(t, ws)
	old := ws.dirs.file.md
	ws.transportGen++
	old.open(root+"/b.md", "")
	waitFileLoaded(t, ws)
	if ws.dirs.file.abs != root+"/a.md" {
		t.Fatalf("stale session opened %q, want stay on a.md", ws.dirs.file.abs)
	}
}

// TestResetMDSessionsOnRootSwitch 换根（本地 enterLocalRoot / 远程
// applyRemoteRoot）后预览会话按新传输快照重建，旧会话作废。
func TestResetMDSessionsOnRootSwitch(t *testing.T) {
	rootA := filepath.ToSlash(t.TempDir())
	rootB := filepath.ToSlash(t.TempDir())
	write(t, rootA+"/a.md", "# A\n")
	write(t, rootB+"/b.md", "# B\n")
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = rootA
	ws.openFile(rootA + "/a.md")
	waitFileLoaded(t, ws)
	old := ws.dirs.file.md
	ws.enterLocalRoot(rootB)
	waitFileLoaded(t, ws)
	if ws.dirs.file.md == old {
		t.Fatal("local root switch kept stale markdown session")
	}
	if ws.dirs.file.md == nil || ws.dirs.file.md.gen != ws.transportGen {
		t.Fatalf("rebuilt session gen = %v, want %d", ws.dirs.file.md, ws.transportGen)
	}

	f := newMDMemFS(map[string]mdMemFile{
		"/srv/proj/README.md":   {data: []byte("# Doc\n\n![pic](img/pic.png)\n"), mod: time.Now()},
		"/srv/proj/img/pic.png": {data: solidPNG(t, 24, 16, 220, 30, 30), mod: time.Now()},
	})
	ws2 := newWorkspace(nil)
	ws2.chooseDirConnected("ssh://u@h:2222/srv/proj", f)
	ws2.openFile("ssh://u@h:2222/srv/proj/README.md")
	waitFileLoaded(t, ws2)
	oldRemote := ws2.dirs.file.md
	ws2.applyRemoteRoot(&fsx.Remote{User: "u", Host: "h", Port: 2222}, "/srv/proj", f)
	waitFileLoaded(t, ws2)
	if ws2.dirs.file.md == oldRemote || ws2.dirs.file.md == nil || ws2.dirs.file.md.gen != ws2.transportGen {
		t.Fatalf("remote root switch did not rebuild session: %+v", ws2.dirs.file.md)
	}
}
