package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"zhimareview/internal/git"
)

// 复制路径：diff 列表与目录列表的行右键都复制绝对路径；文件查看头部
// 不再放复制按钮。
func TestCopyFilePath(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	gitInit(t, root)
	if err := os.WriteFile(filepath.Join(root, "clean.txt"), []byte("clean\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRun(t, root, "add", ".")
	gitRun(t, root, "commit", "-m", "clean")
	if err := os.WriteFile(filepath.Join(root, "base.txt"), []byte("base\nchanged\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	repos := git.FindRepos(root)
	ws.applyScanState(root, repos, git.CollectChanges(repos))
	change := ws.changes[0]

	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	if err := tt.RightClick("base.txt"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("复制路径"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got, want := tt.Clipboard(), changeAbs(change); got != want {
		t.Errorf("row clipboard = %q, want %q", got, want)
	}

	// 打开文件查看：头部没有复制按钮，复制入口在目录列表行右键
	ws.openFile(root + "/clean.txt")
	waitFileLoaded(t, ws)
	tt.Frame()
	if tt.HasText("复制路径") {
		t.Error("file header should not show a copy-path button")
	}

	ws.dirs.cache = map[string][]fsEntry{root: mustReadDir(t, root)}
	ws.dirs.rebuildRows(root, ws.changes)
	ws.setLeftView(leftViewFiles)
	tt.Frame()
	if err := tt.RightClick("base.txt"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("复制路径"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got, want := tt.Clipboard(), root+"/base.txt"; got != want {
		t.Errorf("dir row clipboard = %q, want %q", got, want)
	}
}

// 文件列表入口的打开分流：带改动的文件一律直接进 diff（展开态取全局偏好，
// 文件查看让位）；无改动的文件走只读查看（editor 状态加载完成）。
func TestOpenFileRoutesToDiff(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	gitInit(t, root)
	// clean.txt 提交后保持无改动；changed.txt 提交后再改出未暂存改动
	if err := os.WriteFile(filepath.Join(root, "clean.txt"), []byte("same\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "changed.txt"), []byte("v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRun(t, root, "add", ".")
	gitRun(t, root, "commit", "-m", "base")
	if err := os.WriteFile(filepath.Join(root, "changed.txt"), []byte("v2\nv3\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	repos := git.FindRepos(root)
	ws.applyScanState(root, repos, git.CollectChanges(repos))

	// 带改动 → diff，文件查看让位；展开态与布局按全局偏好
	ws.diffPrefs().Expand = true
	ws.openFile(root + "/changed.txt")
	waitFor(t, func() bool { return !ws.diffv.loading && ws.diffv.sides != nil }, 5*time.Second, "diff not loaded")
	if ws.diffv.open == nil || ws.dirs.file != nil || !ws.diffv.fromDir {
		t.Errorf("changed file should open as dir diff: diff=%v file=%v fromDir=%v",
			ws.diffv.open != nil, ws.dirs.file != nil, ws.diffv.fromDir)
	}
	if !ws.diffv.ed.ExpandUnchanged {
		t.Error("dir-opened diff should follow the global expand pref")
	}

	// 无改动 → 只读查看
	ws.openFile(root + "/clean.txt")
	waitFor(t, func() bool { return !ws.dirs.file.loading && ws.dirs.file.kind == "text" }, 5*time.Second, "file not loaded")
	if ws.diffv.open != nil || ws.dirs.file == nil {
		t.Errorf("clean file should open as read-only view: diff=%v file=%v", ws.diffv.open != nil, ws.dirs.file != nil)
	}
}

// diff 头部两组控件按文件能力启用：文本 diff 的「统一/分栏」可用；
// Markdown 另外显示「源码/预览」（默认源码，预览只切本会话不改布局）；
// 非 Markdown 只显示统一/分栏。旧「查看 diff」「差异」与合并三档不再出现。
func TestContentModeSwitchOnDiff(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	gitInit(t, root)
	write(t, root+"/doc.md", "# 标题\n\n正文\n")
	write(t, root+"/note.txt", "v1\n")
	gitRun(t, root, "add", ".")
	gitRun(t, root, "commit", "-m", "base")
	write(t, root+"/doc.md", "# 标题\n\n正文 MARKER\n")
	write(t, root+"/note.txt", "v1\nv2\n")

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	repos := git.FindRepos(root)
	ws.applyScanState(root, repos, git.CollectChanges(repos))
	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()

	// Markdown diff：统一/分栏与源码/预览都可用，默认统一 + 源码
	ws.openFile(root + "/doc.md")
	waitDiffLoaded(t, ws)
	tt.Frame()
	tt.Frame()
	if tt.HasText("查看 diff") || tt.HasText("差异") {
		t.Fatalf("retired controls still present: %q", tt.Texts())
	}
	assertContentModeChoice(t, tt, "统一", false, true)
	assertContentModeChoice(t, tt, "分栏", false, false)
	assertContentModeChoice(t, tt, "源码", false, true)
	assertContentModeChoice(t, tt, "预览", false, false)

	// 切预览：渲染新侧 Markdown，不改全局布局偏好；统一/分栏与展开开关保留槽位但禁用
	if err := tt.Click("预览"); err != nil {
		t.Fatalf("click 预览: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if !ws.mdPreview || ws.diffPrefs().Layout != 0 {
		t.Fatalf("preview mode = %v layout=%d, want preview on, layout unchanged 0", ws.mdPreview, ws.diffPrefs().Layout)
	}
	if !tt.HasText("MARKER") {
		t.Fatalf("rendered markdown marker missing: %q", tt.Texts())
	}
	assertContentModeChoice(t, tt, "源码", false, false)
	assertContentModeChoice(t, tt, "预览", false, true)
	assertContentModeChoice(t, tt, "统一", true, true)
	assertContentModeChoice(t, tt, "分栏", true, false)
	if info, ok := tt.AccessNamed("展开未修改"); !ok || !info.Disabled {
		t.Errorf("expand toggle in markdown preview = %+v ok=%v, want present and disabled", info, ok)
	}

	// 切回源码：展开开关恢复可用，统一/分栏恢复可用
	if err := tt.Click("源码"); err != nil {
		t.Fatalf("click 源码: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if ws.mdPreview {
		t.Fatal("clicking 源码 should leave preview")
	}
	assertContentModeChoice(t, tt, "源码", false, true)
	assertContentModeChoice(t, tt, "统一", false, true)
	if info, ok := tt.AccessNamed("展开未修改"); !ok || info.Disabled {
		t.Errorf("expand toggle after back to source = %+v ok=%v, want enabled", info, ok)
	}

	// 切分栏：写全局布局偏好，再切统一同理
	if err := tt.Click("分栏"); err != nil {
		t.Fatalf("click 分栏: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if ws.diffPrefs().Layout != 1 {
		t.Fatalf("layout = %d after 分栏, want 1", ws.diffPrefs().Layout)
	}
	assertContentModeChoice(t, tt, "统一", false, false)
	assertContentModeChoice(t, tt, "分栏", false, true)
	if err := tt.Click("统一"); err != nil {
		t.Fatalf("click 统一: %v", err)
	}
	tt.Frame()
	if ws.diffPrefs().Layout != 0 {
		t.Fatalf("layout = %d after 统一, want 0", ws.diffPrefs().Layout)
	}

	// 非 Markdown diff：只有统一/分栏，没有源码/预览
	ws.openFile(root + "/note.txt")
	waitDiffLoaded(t, ws)
	tt.Frame()
	tt.Frame()
	assertContentModeChoice(t, tt, "统一", false, true)
	assertContentModeChoice(t, tt, "分栏", false, false)
	for _, label := range []string{"源码", "预览"} {
		if info, ok := tt.AccessNamed(label); ok {
			t.Errorf("non-markdown diff should not show %q: %+v", label, info)
		}
	}
}

// 文件查看头部：无改动 Markdown 有「源码/预览」两档（默认源码，可切预览
// 再切回源码）；普通文本与图片不显示任何内容切换控件。
func TestContentModeSwitchOnFile(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	write(t, root+"/doc.md", "# 标题\n\n正文\n")
	write(t, root+"/note.txt", "plain text\n")
	writePNG(t, root, "pic.png", pngBytes(t, 0, 128, 255))

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()

	// 无改动 Markdown：默认源码，源码/预览都可用，不显示统一/分栏
	ws.openFile(root + "/doc.md")
	waitFileLoaded(t, ws)
	tt.Frame()
	tt.Frame()
	if ws.mdPreview {
		t.Fatal("unchanged markdown should default to source view")
	}
	assertContentModeChoice(t, tt, "源码", false, true)
	assertContentModeChoice(t, tt, "预览", false, false)
	for _, label := range []string{"统一", "分栏"} {
		if info, ok := tt.AccessNamed(label); ok {
			t.Errorf("read-only file should not show %q: %+v", label, info)
		}
	}
	if ws.dirs.file.ed == nil || !strings.Contains(ws.dirs.file.ed.Buffer.String(), "# 标题") {
		t.Fatal("unchanged markdown source view should show read-only editor with content")
	}

	// 切预览：渲染 Markdown
	if err := tt.Click("预览"); err != nil {
		t.Fatalf("click 预览: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if !ws.mdPreview || !tt.HasText("正文") {
		t.Fatalf("markdown preview not shown after click: mdPreview=%v texts=%q", ws.mdPreview, tt.Texts())
	}
	assertContentModeChoice(t, tt, "预览", false, true)
	assertContentModeChoice(t, tt, "源码", false, false)

	// 切回源码：能看回 Markdown 原文
	if err := tt.Click("源码"); err != nil {
		t.Fatalf("click 源码: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if ws.mdPreview {
		t.Fatal("clicking 源码 should show source view")
	}
	assertContentModeChoice(t, tt, "源码", false, true)

	// 无改动普通文本：没有内容切换控件，仍是只读源码
	ws.openFile(root + "/note.txt")
	waitFileLoaded(t, ws)
	tt.Frame()
	tt.Frame()
	for _, label := range []string{"统一", "分栏", "源码", "预览"} {
		if info, ok := tt.AccessNamed(label); ok {
			t.Errorf("plain text file should not show %q: %+v", label, info)
		}
	}
	if ws.dirs.file.ed == nil || ws.dirs.file.ed.Buffer.String() != "plain text\n" {
		t.Fatal("plain text file should still render read-only source view")
	}

	// 图片：没有内容切换控件，图片预览仍正常显示
	ws.openFile(root + "/pic.png")
	waitFor(t, func() bool {
		return ws.dirs.file != nil && !ws.dirs.file.loading && ws.dirs.file.kind == "image"
	}, 5*time.Second, "image not loaded")
	tt.Frame()
	tt.Frame()
	for _, label := range []string{"统一", "分栏", "源码", "预览"} {
		if info, ok := tt.AccessNamed(label); ok {
			t.Errorf("image file should not show %q: %+v", label, info)
		}
	}
}

// 只读图片预览的缩放与聚焦：打开请求把键盘焦点送进图片（无需先点一下），
// 方向键直接平移；滚轮放大；同内容 watch 重读保留缩放。
func TestFileImageZoom(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	writePNG(t, root, "pic.png", pngBytes(t, 0, 128, 255))

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	ws.openFile(root + "/pic.png")
	waitFor(t, func() bool {
		return ws.dirs.file != nil && !ws.dirs.file.loading && ws.dirs.file.kind == "image"
	}, 5*time.Second, "image not loaded")

	// 焦点随绑定在同一帧落地；视口尺寸由绘制写入，之后交互即可用
	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	tt.Frame()
	if !tt.Focused("图片预览") {
		t.Fatal("opening an image must focus it without an extra click")
	}
	// 先放大再平移：适配态（scale=1）平移被钳回居中
	tt.Wheel(ui.Point{X: float32(600), Y: float32(400)}, 0, -40, false, 0)
	if ws.dirs.file.imgZoom.scale <= 1 {
		t.Fatalf("wheel should zoom the image, scale = %v", ws.dirs.file.imgZoom.scale)
	}
	// 右栏 320 后主区更窄：按实际视口放大到纵向有平移余量
	zoomUntilVerticalPan(t, tt, ws, 600, 400)
	tt.Key(0, ui.KeyDown) // 焦点已在图片：方向键直接平移
	if v := ws.dirs.file.imgZoom.y; v >= 0 {
		t.Fatalf("arrow key should pan the focused image, y = %v", v)
	}

	// 同内容重读（watch 命中）：缩放保留，不闪回适配态
	ws.reloadOpenFile()
	waitFor(t, func() bool { return ws.dirs.file != nil && !ws.dirs.file.loading }, 5*time.Second, "reload not done")
	if ws.dirs.file.imgZoom.scale <= 1 {
		t.Fatal("same-content reload must keep the zoom")
	}

	// 焦点被移走后，同内容重读不得抢回（Tab 自证焦点确实离开）
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if tt.Focused("图片预览") {
		t.Skip("Tab did not move focus away in this view; reload-steal not observable")
	}
	ws.reloadOpenFile()
	waitFor(t, func() bool { return ws.dirs.file != nil && !ws.dirs.file.loading }, 5*time.Second, "reload not done")
	tt.Frame()
	tt.Frame()
	if tt.Focused("图片预览") {
		t.Fatal("same-content reload stole the focus back to the image")
	}
}

// 滚轮滚到底：1.0 编辑器默认允许最后一行滚到视口顶端（ScrollPastEnd），
// 后面留一大片空白，看起来像文件内容消失。文件查看应停在最后一行贴底。
func TestFileWheelStopsAtLastLine(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	var body strings.Builder
	for i := range 300 {
		fmt.Fprintf(&body, "line %03d content\n", i)
	}
	write(t, root+"/long.txt", body.String())

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	ws.openFile(root + "/long.txt")
	waitFileLoaded(t, ws)
	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	ed := ws.dirs.file.ed
	for range 30 {
		tt.Scroll(ui.Point{X: 700, Y: 400}, 0, 600)
		tt.Advance(300 * time.Millisecond)
	}
	max := ed.LineTop(ed.Buffer.LineCount()) - ed.ViewportHeight()
	if ed.ScrollY() > max+1 {
		t.Fatalf("scrolled to %.1f, past the last line bottom %.1f: content leaves a blank page", ed.ScrollY(), max)
	}
}

// 文本查看占头部之下的剩余高度：用 Height(Fill) 会超出窗口底边，滚到
// 最后一行时内容落到窗口外，看起来像“滚到底内容消失”。
func TestExplicitFileTextViewportFitsRemainingHeight(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	var body strings.Builder
	for i := range 200 {
		fmt.Fprintf(&body, "line %03d\n", i)
	}
	write(t, root+"/long.txt", body.String())

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	ws.openFile(root + "/long.txt")
	waitFileLoaded(t, ws)
	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()

	ed := ws.dirs.file.ed
	if ed == nil {
		t.Fatal("editor state missing")
	}
	vh := ed.ViewportHeight()
	if vh <= 0 || vh > 800-48-1 {
		t.Fatalf("editor viewport = %.1f, want remaining height below 48px header", vh)
	}
	n := ed.Buffer.LineCount()
	ed.SetScrollY(ed.LineTop(n - 1))
	tt.Frame()
	if top := ed.LineTop(n-1) - ed.ScrollY(); top < 0 || top+float64(ed.LineHeight) > vh {
		t.Fatalf("last line top=%.1f height=%.1f viewport=%.1f, want inside", top, ed.LineHeight, vh)
	}
}

// 只读文本查看：打开请求同样把焦点送进内容区（edHandle 绑官方编辑器的
// 可聚焦元素），方向键直接移动光标，无需先点一下。
func TestFileTextFocusOnOpen(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	write(t, root+"/note.txt", "one\ntwo\nthree\n")

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	ws.openFile(root + "/note.txt")
	waitFileLoaded(t, ws)

	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	tt.Frame()
	if !ws.dirs.file.ed.Focused() {
		t.Fatal("opening a text file must focus the editor without an extra click")
	}
	before := ws.dirs.file.ed.Cursor()
	tt.Key(0, ui.KeyDown)
	if ws.dirs.file.ed.Cursor() == before {
		t.Fatal("arrow key must move the cursor of the focused editor")
	}

	// 焦点被移走后，同内容重读不得抢回光标（Tab 自证焦点确实离开）
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	cursor := ws.dirs.file.ed.Cursor()
	tt.Key(0, ui.KeyDown)
	if ws.dirs.file.ed.Cursor() != cursor {
		t.Skip("Tab did not move focus away in this view; reload-steal not observable")
	}
	ws.reloadOpenFile()
	waitFor(t, func() bool { return ws.dirs.file != nil && !ws.dirs.file.loading }, 5*time.Second, "reload not done")
	tt.Frame()
	tt.Frame()
	tt.Key(0, ui.KeyDown)
	if ws.dirs.file.ed.Cursor() != cursor {
		t.Fatal("same-content reload stole the focus back to the editor")
	}
}

// 打开图片后的第一次交互必须生效，且连续打开第二张同样生效：图片出现那一帧
// 的 build 期布局还读不到尺寸，事件期必须用绘制后写入的视口（回归：曾用
// build 期 Bounds 缓存，首次滚轮/按键被静默吞掉——实抓于真实时序）。
func TestFileImageFirstEventAfterOpen(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	gitInit(t, root)
	writePNG(t, root, "a.png", pngBytes(t, 255, 0, 0))
	writePNG(t, root, "b.png", pngBytes(t, 0, 255, 0))
	// 提交成干净工作区：图片行只存在于左栏文件视图（若留在改动集里，
	// diff 视图有同名行，Click 按首个精确匹配会点到 diff 行而不是文件）
	if _, err := git.Run(root, "add", "."); err != nil {
		t.Fatal(err)
	}
	if _, err := git.Run(root, "commit", "-m", "img"); err != nil {
		t.Fatal(err)
	}

	// 真实窗口时序：load 在后台、apply 经主线程队列落地
	q := &testQueue{}
	ws := newWorkspace(nil)
	ws.post = q.post
	ws.setMode("work")
	ws.root = root
	repos := git.FindRepos(root)
	ws.applyScanState(root, repos, git.CollectChanges(repos))
	ws.setLeftView(leftViewFiles)

	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	tt.Frame()
	for i := 0; i < 5; i++ { // 目录树懒加载
		q.drain()
		tt.Frame()
	}

	open := func(name string) {
		t.Helper()
		if err := tt.Click(name); err != nil {
			t.Fatalf("click %s: %v", name, err)
		}
		tt.Frame() // 点击落地：openFileAt 在本次 build 触发
		waitFor(t, func() bool { return q.pending() > 0 }, 5*time.Second, name+" apply not queued")
		q.drain()  // applyFile（对应真实窗口的 win.Update）
		tt.Frame() // 图片出现的那一帧，之后立刻交互
		waitFor(t, func() bool {
			return ws.dirs.file != nil && !ws.dirs.file.loading && ws.dirs.file.kind == "image"
		}, 5*time.Second, name+" not loaded")
		if !tt.Focused("图片预览") {
			t.Fatalf("%s: image not focused on open", name)
		}
	}

	open("a.png")
	tt.Wheel(ui.Point{X: float32(600), Y: float32(300)}, 0, -40, false, 0) // 第一张的第一次滚轮
	if ws.dirs.file.imgZoom.scale <= 1 {
		t.Fatalf("first gesture after opening a.png was swallowed: scale=%v", ws.dirs.file.imgZoom.scale)
	}

	open("b.png")
	tt.Wheel(ui.Point{X: float32(600), Y: float32(300)}, 0, -40, false, 0) // 第二张的第一次滚轮
	if ws.dirs.file.imgZoom.scale <= 1 {
		t.Fatalf("first gesture after opening b.png was swallowed: scale=%v", ws.dirs.file.imgZoom.scale)
	}
	// 右栏 320 后主区更窄：按实际视口放大到纵向有平移余量（见 TestFileImageZoom）
	zoomUntilVerticalPan(t, tt, ws, 600, 300)
	y := ws.dirs.file.imgZoom.y
	tt.Key(0, ui.KeyDown)
	if ws.dirs.file.imgZoom.y >= y {
		t.Fatalf("arrow key after opening b.png did not pan: y %v -> %v", y, ws.dirs.file.imgZoom.y)
	}
}

// 打开不支持的文件时，聚焦请求就地作废：之后 watch 重读恰好解码成功，
// 不得把焦点突然抢进内容区（久远的打开请求不属于当前会话）。
func TestFileUnsupportedDoesNotStealFocusLater(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	// 扩展名是图片、内容解不出来：先落到 unsupported，聚焦请求随之作废
	write(t, root+"/pic.png", "v1\x00not-a-png")

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	ws.openFile(root + "/pic.png")
	waitFor(t, func() bool {
		return ws.dirs.file != nil && !ws.dirs.file.loading && ws.dirs.file.kind == "unsupported"
	}, 5*time.Second, "unsupported file not loaded")

	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	tt.Frame()

	// 磁盘内容改成合法 PNG：重读解码成功，但不该抢焦点
	writePNG(t, root, "pic.png", pngBytes(t, 0, 200, 0))
	ws.reloadOpenFile()
	waitFor(t, func() bool {
		return ws.dirs.file != nil && !ws.dirs.file.loading && ws.dirs.file.kind == "image"
	}, 5*time.Second, "file did not turn into an image")
	tt.Frame()
	tt.Frame()
	if tt.Focused("图片预览") {
		t.Fatal("a long-consumed open request must not steal focus on a later reload")
	}
}

// zoomUntilVerticalPan 放大到纵向可平移：按图片实际适配高度与视口高判断
// 还差几格，不写死滚轮次数（主区宽度变化会让固定格数失效）。
func zoomUntilVerticalPan(t *testing.T, tt *ui.Tester, ws *workspace, x, y float32) {
	t.Helper()
	z := &ws.dirs.file.imgZoom
	f := ws.dirs.file
	if f == nil || f.bitmap == nil || z.w <= 0 || z.h <= 0 {
		t.Fatalf("image viewport not ready: file=%v view=%vx%v", f, z.w, z.h)
	}
	w0, h0 := f.bitmap.Size()
	_, fh := fitSize(float32(w0), float32(h0), z.w, z.h)
	for i := 0; i < 4 && fh*z.scale <= z.h; i++ {
		tt.Wheel(ui.Point{X: float32(x), Y: float32(y)}, 0, -40, false, 0)
	}
	if fh*z.scale <= z.h {
		t.Fatalf("scaled height %v still fits viewport %v", fh*z.scale, z.h)
	}
}

// 内容重建时旧 editor 仍持有焦点：beta.14 起框架在清理旧内容前先把焦点
// 移出，旧 editor 在存活期收到 onFocus(false)，重建后点击不再崩。
// 本测试守住该生命周期（不再需要应用层手工 focus sink）。
func TestAppContentRemountWhileEditorFocusedDoesNotCrash(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	write(t, root+"/note.txt", "one\ntwo\nthree\n")
	a := restoreApplication(testSession(0, root))
	ws := a.activeTab()
	repos := git.FindRepos(root)
	ws.applyScanState(root, repos, git.CollectChanges(repos))
	ws.openFile(root + "/note.txt")
	waitFileLoaded(t, ws)
	tt := newTester(t, a.view, 1180, 800)
	tt.Frame()
	if ws.dirs.file.ed == nil || !ws.dirs.file.ed.Focused() {
		t.Fatalf("editor did not take the focus")
	}

	// 模拟 watch 重读/结构变化：先 bump，再点击别的 tab。
	ws.bumpView()
	tt.Frame()
	if err := tt.Click("提交历史"); err != nil {
		t.Fatalf("click after remount: %v", err)
	}
	tt.Frame()
}

// 程序化切 tab 时旧 editor 可能仍持有焦点：框架在卸载前先把焦点移出，
// 下一次点击不能回调到已卸载 editor 的空 Context。
func TestTabSwitchWhileEditorFocusedDoesNotCrash(t *testing.T) {
	rootA := filepath.ToSlash(t.TempDir())
	write(t, rootA+"/note.txt", "one\ntwo\nthree\n")
	rootB := filepath.ToSlash(t.TempDir())
	a := restoreApplication(testSession(0, rootA, rootB))
	ws := a.activeTab()
	repos := git.FindRepos(rootA)
	ws.applyScanState(rootA, repos, git.CollectChanges(repos))
	ws.openFile(rootA + "/note.txt")
	waitFileLoaded(t, ws)
	tt := newTester(t, a.view, 1180, 800)
	tt.Frame()
	if ws.dirs.file.ed == nil || !ws.dirs.file.ed.Focused() {
		t.Fatalf("editor did not take the focus")
	}
	a.setActive(1)
	tt.Frame()
	if err := tt.Click("提交历史"); err != nil {
		t.Fatalf("click after tab switch: %v", err)
	}
	tt.Frame()
}
