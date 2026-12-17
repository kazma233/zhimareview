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
}

func (f *fakeFS) Roots() []string                   { return f.roots }
func (f *fakeFS) Home() string                      { return f.home }
func (f *fakeFS) Parent(path string) (string, bool) { return fsx.Parent(path) }

func (f *fakeFS) ReadDir(dir string) ([]fsx.Entry, error) {
	entries, ok := f.dirs[dir]
	if !ok {
		return nil, errors.New("fake: no such dir " + dir)
	}
	return entries, nil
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

// openPicker 点击入口按钮打开选择器并渲染（headless 下 loadAsync 同步，
// 首层目录已就位）。
func openPicker(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if err := tt.Click("选择目录…"); err != nil {
		t.Fatal(err)
	}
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
	openPicker(t, tt)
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
	openPicker(t, tt)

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
	openPicker(t, tt)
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
	openPicker(t, tt)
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
	_, tt := pickTester(t, f)
	openPicker(t, tt)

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
	openPicker(t, tt)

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
	openPicker(t, tt)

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
	openPicker(t, tt)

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
	openPicker(t, tt)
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
	openPicker(t, tt)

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
	openPicker(t, tt)
	if err := tt.Click("alpha"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("取消"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	openPicker(t, tt)
	if ws.dirPick.cur != "/home/u/alpha" {
		t.Errorf("cur = %q, want remembered location", ws.dirPick.cur)
	}
	if !tt.HasText("inner") {
		t.Errorf("texts = %q, want remembered listing", tt.Texts())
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
