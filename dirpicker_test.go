package main

import (
	"errors"
	"testing"

	"github.com/egoist/mygo/ui"
	"zhimareview/internal/fsx"
)

// fakeFS 虚拟文件系统：所有选择器用例都经它执行，证明实现只依赖
// fsx.FS（后续 SSH 实现整体替换，选择器代码不动）。
type fakeFS struct {
	roots []string
	home  string
	dirs  map[string][]fsx.Entry
	files map[string][]byte
	// 调用计数：轮询刷新与懒加载的观察点（headless 同步，无竞态）
	dirReads  int
	fileReads int
	// closes 记录 Close 调用次数：连接替换/作废路径的泄漏观察点
	closes int
}

func (f *fakeFS) Roots() []string { return f.roots }
func (f *fakeFS) Home() string    { return f.home }

// Close 让假连接参与 discardDialConn 的关闭断言；真实 SSH 连接的关闭
// 行为由 fsx 层测试覆盖。
func (f *fakeFS) Close() error { f.closes++; return nil }

func (f *fakeFS) ReadDir(dir string) ([]fsx.Entry, error) {
	f.dirReads++
	entries, ok := f.dirs[dir]
	if !ok {
		return nil, errors.New("fake: no such dir " + dir)
	}
	return entries, nil
}

func (f *fakeFS) ReadFile(path string) ([]byte, error) {
	f.fileReads++
	data, ok := f.files[path]
	if !ok {
		return nil, errors.New("fake: no such file " + path)
	}
	return data, nil
}

func fdir(name string) fsx.Entry { return fsx.Entry{Name: name, IsDir: true} }

// pickTester 构造选择态 workspace（app 为 nil，不触发最近目录写盘）
// 与测试帧；注入虚拟 FS。
func pickTester(t *testing.T, f *fakeFS) (*workspace, *ui.Tester) {
	t.Helper()
	ws := newWorkspace(nil)
	ws.dirPick.fs = f
	tt := newWorkspaceTester(ws, 1180, 800)
	tt.Frame()
	return ws, tt
}

// openPicker 直接打开选择器（组件级入口）：注入的虚拟 FS 就是传输契约，
// 本地按钮的传输重置行为由 TestBrowseResetsToLocalTransport 单独钉住。
// 打开后渲染一帧：导航用例的点击要落在已布局的模态上。
func openPicker(t *testing.T, ws *workspace, tt *ui.Tester) {
	t.Helper()
	ws.openDirPicker()
	tt.Frame()
}

// 打开选择器：应用内模态而非系统对话框，起始在主目录，只列可见目录。
func TestDirPickerOpensAtHome(t *testing.T) {
	f := &fakeFS{
		roots: []string{"C:/", "D:/"},
		home:  "/home/u",
		dirs: map[string][]fsx.Entry{
			"/home/u": {fdir("beta"), fdir("alpha")},
		},
	}
	ws, tt := pickTester(t, f)
	openPicker(t, ws, tt)
	assertNoUntracked(t, tt)

	if !tt.HasText("选择工作区根目录") {
		t.Fatalf("texts = %q, want dialog title", tt.Texts())
	}
	if !tt.HasText("alpha") || !tt.HasText("beta") {
		t.Errorf("texts = %q, want home dirs listed", tt.Texts())
	}
	if !tt.HasText("取消") || !tt.HasText("选择此目录") {
		t.Errorf("texts = %q, want action buttons", tt.Texts())
	}
	if ws.dirPick.cur != "/home/u" {
		t.Errorf("cur = %q, want home", ws.dirPick.cur)
	}
}

// 点行进入子目录。
func TestDirPickerEnterSubDir(t *testing.T) {
	f := &fakeFS{
		home: "/home/u",
		dirs: map[string][]fsx.Entry{
			"/home/u":       {fdir("alpha")},
			"/home/u/alpha": {fdir("inner")},
		},
	}
	ws, tt := pickTester(t, f)
	openPicker(t, ws, tt)

	if err := tt.Click("alpha"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	if !tt.HasText("inner") {
		t.Errorf("texts = %q, want subdir listing", tt.Texts())
	}
	if ws.dirPick.cur != "/home/u/alpha" {
		t.Errorf("cur = %q, want /home/u/alpha", ws.dirPick.cur)
	}
}

// 上级返回上一层。
func TestDirPickerGoUp(t *testing.T) {
	f := &fakeFS{
		home: "/home/u",
		dirs: map[string][]fsx.Entry{
			"/home/u":       {fdir("alpha"), fdir("beta")},
			"/home/u/alpha": {fdir("inner")},
		},
	}
	ws, tt := pickTester(t, f)
	openPicker(t, ws, tt)
	if err := tt.Click("alpha"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("上级"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	if !tt.HasText("beta") {
		t.Errorf("texts = %q, want parent listing", tt.Texts())
	}
	if ws.dirPick.cur != "/home/u" {
		t.Errorf("cur = %q, want /home/u", ws.dirPick.cur)
	}
}

// 逐级上级到顶层后显示根路径列表，点根路径行进入该根。
func TestDirPickerTopRoots(t *testing.T) {
	f := &fakeFS{
		roots: []string{"C:/", "D:/"},
		home:  "/home/u",
		dirs: map[string][]fsx.Entry{
			"/":     {fdir("home"), fdir("opt")},
			"/home": {fdir("u")},
			"C:/":   {fdir("Users")},
		},
	}
	ws, tt := pickTester(t, f)
	openPicker(t, ws, tt)
	for range 3 {
		if err := tt.Click("上级"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}

	if !tt.HasText("C:/") || !tt.HasText("D:/") {
		t.Errorf("texts = %q, want root list at top", tt.Texts())
	}
	if ws.dirPick.cur != "" {
		t.Errorf("cur = %q, want empty at top", ws.dirPick.cur)
	}

	if err := tt.Click("C:/"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("Users") {
		t.Errorf("texts = %q, want drive listing", tt.Texts())
	}
	if ws.dirPick.cur != "C:/" {
		t.Errorf("cur = %q, want C:/", ws.dirPick.cur)
	}
}

// 只列可见目录：文件、.git、symlink 不出现（与目录树共用口径）。
func TestDirPickerVisibleDirsOnly(t *testing.T) {
	f := &fakeFS{
		home: "/home/u",
		dirs: map[string][]fsx.Entry{
			"/home/u": {
				{Name: "a.txt"},
				fdir("z"),
				fdir(".git"),
				{Name: "link", IsDir: true, Symlink: true},
			},
		},
	}
	ws, tt := pickTester(t, f)
	openPicker(t, ws, tt)

	if !tt.HasText("z") {
		t.Errorf("texts = %q, want visible dir listed", tt.Texts())
	}
	for _, hidden := range []string{"a.txt", ".git", "link"} {
		if tt.HasText(hidden) {
			t.Errorf("texts = %q, want %q hidden", tt.Texts(), hidden)
		}
	}
}

// 路径输入：Enter（OnSubmit）与「跳转」按钮都能跳到存在的路径。
func TestDirPickerJumpPath(t *testing.T) {
	f := &fakeFS{
		home: "/home/u",
		dirs: map[string][]fsx.Entry{
			"/home/u":    {fdir("keep")},
			"C:/Users":   {fdir("me")},
			"C:/Program": {fdir("Files")},
		},
	}
	ws, tt := pickTester(t, f)
	openPicker(t, ws, tt)

	if err := tt.Focus("路径"); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Ctrl, ui.KeyA)
	tt.Type("C:/Users")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if ws.dirPick.cur != "C:/Users" || !tt.HasText("me") {
		t.Fatalf("cur = %q texts = %q, want jumped via Enter", ws.dirPick.cur, tt.Texts())
	}

	if err := tt.Focus("路径"); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Ctrl, ui.KeyA)
	tt.Type("C:/Program")
	if err := tt.Click("跳转"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if ws.dirPick.cur != "C:/Program" || !tt.HasText("Files") {
		t.Errorf("cur = %q texts = %q, want jumped via button", ws.dirPick.cur, tt.Texts())
	}
}

// 跳到不存在的路径：错误显示在列表区，位置不变，草稿保留。
func TestDirPickerJumpBadPath(t *testing.T) {
	f := &fakeFS{
		home: "/home/u",
		dirs: map[string][]fsx.Entry{
			"/home/u": {fdir("alpha")},
		},
	}
	ws, tt := pickTester(t, f)
	openPicker(t, ws, tt)

	if err := tt.Focus("路径"); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Ctrl, ui.KeyA)
	tt.Type("/no/such/dir")
	if err := tt.Click("跳转"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	if !tt.HasText("no such dir") {
		t.Errorf("texts = %q, want error shown", tt.Texts())
	}
	if ws.dirPick.cur != "/home/u" {
		t.Errorf("cur = %q, want position kept", ws.dirPick.cur)
	}
	if ws.dirPick.draft != "/no/such/dir" {
		t.Errorf("draft = %q, want typed draft kept", ws.dirPick.draft)
	}
}

// 进入不可读目录：错误显示，位置退回上一层。
func TestDirPickerReadFailKeepsPosition(t *testing.T) {
	f := &fakeFS{
		home: "/home/u",
		dirs: map[string][]fsx.Entry{
			"/home/u": {fdir("locked")},
		},
	}
	ws, tt := pickTester(t, f)
	openPicker(t, ws, tt)

	if err := tt.Click("locked"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	if !tt.HasText("no such dir") {
		t.Errorf("texts = %q, want error shown", tt.Texts())
	}
	if ws.dirPick.cur != "/home/u" {
		t.Errorf("cur = %q, want position kept", ws.dirPick.cur)
	}
}

// 「选择此目录」：以当前位置进入工作区（chooseDir 语义）并关闭。
func TestDirPickerConfirmChoosesDir(t *testing.T) {
	f := &fakeFS{
		home: "/home/u",
		dirs: map[string][]fsx.Entry{
			"/home/u":       {fdir("alpha")},
			"/home/u/alpha": {fdir("inner")},
		},
	}
	ws, tt := pickTester(t, f)
	openPicker(t, ws, tt)
	if err := tt.Click("alpha"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("选择此目录"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	if ws.mode != "work" || ws.root != "/home/u/alpha" {
		t.Errorf("mode = %q root = %q, want work at /home/u/alpha", ws.mode, ws.root)
	}
	if ws.dirPick.open {
		t.Error("picker should be closed after confirm")
	}
}

// 「取消」关闭模态，工作区仍留在选择态。
func TestDirPickerCancelKeepsPick(t *testing.T) {
	f := &fakeFS{
		home: "/home/u",
		dirs: map[string][]fsx.Entry{
			"/home/u": {fdir("alpha")},
		},
	}
	ws, tt := pickTester(t, f)
	openPicker(t, ws, tt)

	if err := tt.Click("取消"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	if ws.mode != "pick" || ws.root != "" {
		t.Errorf("mode = %q root = %q, want still picking", ws.mode, ws.root)
	}
	if tt.HasText("选择工作区根目录") {
		t.Errorf("texts = %q, want dialog closed", tt.Texts())
	}
}

// 重复打开记忆上次浏览位置；首开才从主目录起步。
func TestDirPickerRemembersLocation(t *testing.T) {
	f := &fakeFS{
		home: "/home/u",
		dirs: map[string][]fsx.Entry{
			"/home/u":       {fdir("alpha")},
			"/home/u/alpha": {fdir("inner")},
		},
	}
	ws, tt := pickTester(t, f)
	openPicker(t, ws, tt)
	if err := tt.Click("alpha"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("取消"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	openPicker(t, ws, tt)
	if ws.dirPick.cur != "/home/u/alpha" {
		t.Errorf("cur = %q, want remembered location", ws.dirPick.cur)
	}
	if !tt.HasText("inner") {
		t.Errorf("texts = %q, want remembered listing", tt.Texts())
	}
}

// 「选择目录…」按钮只浏览本地：即使选择器上次连过远程，也重置回本地
// 传输并从本地主目录重新起步（远程入口走连接模态，两者位置互不串）。
func TestBrowseResetsToLocalTransport(t *testing.T) {
	ws := newWorkspace(nil)
	// 假装上次连过远程
	ws.dirPick.fs = &fakeFS{home: "/home/u"}
	ws.dirPick.remote = &fsx.Remote{User: "u", Host: "h"}
	ws.dirPick.started = true
	tt := newWorkspaceTester(ws, 1180, 800)
	tt.Frame()

	if err := tt.Click("选择目录…"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	if _, isLocal := ws.dirPick.fs.(fsx.Local); !isLocal {
		t.Errorf("fs = %T, want local transport", ws.dirPick.fs)
	}
	if ws.dirPick.remote != nil {
		t.Error("remote should be cleared by local browse")
	}
	if ws.dirPick.cur != fsx.NewLocal().Home() {
		t.Errorf("cur = %q, want local home", ws.dirPick.cur)
	}
}

// 磁盘下拉：多根传输下显示在路径输入框前，当前盘跟随位置推导；
// 选其它盘直接落到该盘，顶层由根列表承担选择。
func TestDirPickerDriveSelect(t *testing.T) {
	f := &fakeFS{
		roots: []string{"C:/", "D:/"},
		home:  "C:/Users/u",
		dirs: map[string][]fsx.Entry{
			"C:/Users/u": {fdir("alpha")},
			"C:/":        {fdir("Users")},
			"D:/":        {fdir("data")},
		},
	}
	ws, tt := pickTester(t, f)
	openPicker(t, ws, tt)

	// 触发器显示当前盘
	if !tt.HasText("C:/") {
		t.Fatalf("texts = %q, want current drive in select", tt.Texts())
	}
	// 打开下拉，选另一根
	if err := tt.Click("磁盘"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("D:/"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if ws.dirPick.cur != "D:/" || !tt.HasText("data") {
		t.Fatalf("cur = %q texts = %q, want jumped via drive select", ws.dirPick.cur, tt.Texts())
	}
	// 下拉跟随新位置（触发器显示 D:/），换回 C:/ 同样直达
	if !tt.HasText("D:/") {
		t.Errorf("texts = %q, want select following new drive", tt.Texts())
	}
	if err := tt.Click("磁盘"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("C:/"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if ws.dirPick.cur != "C:/" || !tt.HasText("Users") {
		t.Errorf("cur = %q texts = %q, want back on C:/", ws.dirPick.cur, tt.Texts())
	}
}

// 列表卡片高度按窗口内容高推导：一半为基准，钳制 [280, 560]。
func TestDirPickerListHeightFollowsWindow(t *testing.T) {
	cases := []struct{ winH, want float32 }{
		{800, 400},
		{1000, 500},
		{1200, 560}, // 大窗封顶
		{520, 280},  // 矮窗保底
		{400, 280},
	}
	for _, c := range cases {
		if got := dirPickListH(c.winH); got != c.want {
			t.Errorf("dirPickListH(%v) = %v, want %v", c.winH, got, c.want)
		}
	}

	// 渲染层：卡片实际高度跟随测试器窗口尺寸
	f := &fakeFS{
		home: "C:/Users/u",
		dirs: map[string][]fsx.Entry{"C:/Users/u": {fdir("alpha")}},
	}
	ws := newWorkspace(nil)
	ws.dirPick.fs = f
	tt := ui.NewTester(func() {
		ui.DynamicOn(ws.rev.Get, func(int) { ws.view() })
	}, 1180, 800)
	tt.Frame()
	ws.openDirPicker()
	tt.Frame()

	r, ok := tt.Find("目录列表")
	if !ok {
		t.Fatalf("texts = %q, want list card node", tt.Texts())
	}
	if d := r.H - 400; d < -1 || d > 1 {
		t.Errorf("list card height = %v, want ~400 at window 800", r.H)
	}

	small := ui.NewTester(func() {
		ui.DynamicOn(ws.rev.Get, func(int) { ws.view() })
	}, 1180, 520)
	small.Frame()
	r2, ok := small.Find("目录列表")
	if !ok {
		t.Fatalf("texts = %q, want list card node", small.Texts())
	}
	if d := r2.H - 280; d < -1 || d > 1 {
		t.Errorf("list card height = %v, want ~280 at window 520", r2.H)
	}
}

// 手输路径归一化：反斜杠转 `/`、多余尾 `/` 去掉、裸盘符补根斜杠。
func TestNormalizeDirPath(t *testing.T) {
	cases := []struct{ in, want string }{
		{" D:\\a\\b ", "D:/a/b"},
		{"D:/a/", "D:/a"},
		{"D:", "D:/"},
		{"D:/", "D:/"},
		{"/srv/x/", "/srv/x"},
		{"/", "/"},
		{"", ""},
		{"   ", ""},
	}
	for _, c := range cases {
		if got := normalizeDirPath(c.in); got != c.want {
			t.Errorf("normalizeDirPath(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
