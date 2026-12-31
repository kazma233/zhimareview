package main

import (
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"golang.org/x/crypto/ssh"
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
	dirReads     int
	dirReadCount map[string]int
	fileReads    int
	// closes 记录 Close 调用次数：连接替换/作废路径的泄漏观察点
	closes int
	// done 模拟连接失活信号（nil = 无信号，与不可监测的假连接同义）；
	// 测试关闭它触发断线路径。
	done chan struct{}
	// hostKey 模拟握手时服务器出示的主机公钥（已知主机确认写盘用）
	hostKey ssh.PublicKey
	// fileErrs 让指定文件的读取失败（模拟连接丢失/权限错误）；优先于 files。
	fileErrs map[string]error
}

// Done 让 fakeFS 参与连接失活监测（结构子类型 interface{ Done() <-chan struct{} }）；nil 表示
// 该假连接不提供信号。
func (f *fakeFS) Done() <-chan struct{} { return f.done }

// HostKey 让 fakeFS 参与现实 SSH 连接的 HostKey() 探测；nil 表示未提供。
func (f *fakeFS) HostKey() ssh.PublicKey { return f.hostKey }

func (f *fakeFS) Roots() []string { return f.roots }
func (f *fakeFS) Home() string    { return f.home }

// Close 让假连接参与 discardDialConn 的关闭断言；真实 SSH 连接的关闭
// 行为由 fsx 层测试覆盖。
func (f *fakeFS) Close() error { f.closes++; return nil }

// Stat 探测路径：文件/目录返回对应类型位，不存在报错（与真实传输同语义）。
func (f *fakeFS) Stat(path string) (os.FileInfo, error) {
	if _, ok := f.dirs[path]; ok {
		return fakeInfo{name: path, isDir: true}, nil
	}
	if _, ok := f.files[path]; ok {
		return fakeInfo{name: path}, nil
	}
	return nil, errors.New("fake: no such file " + path)
}

// fakeInfo 是 Stat 的最小 os.FileInfo 实现。
type fakeInfo struct {
	name  string
	isDir bool
}

func (i fakeInfo) Name() string { return i.name }
func (i fakeInfo) Size() int64  { return 0 }
func (i fakeInfo) Mode() os.FileMode {
	if i.isDir {
		return os.ModeDir
	}
	return 0
}
func (i fakeInfo) ModTime() time.Time { return time.Time{} }
func (i fakeInfo) IsDir() bool        { return i.isDir }
func (i fakeInfo) Sys() any           { return nil }

func (f *fakeFS) ReadDir(dir string) ([]fsx.Entry, error) {
	f.dirReads++
	if f.dirReadCount == nil {
		f.dirReadCount = map[string]int{}
	}
	f.dirReadCount[dir]++
	entries, ok := f.dirs[dir]
	if !ok {
		return nil, errors.New("fake: no such dir " + dir)
	}
	return entries, nil
}

func (f *fakeFS) ReadFile(path string) ([]byte, error) {
	f.fileReads++
	if err, ok := f.fileErrs[path]; ok {
		return nil, err
	}
	data, ok := f.files[path]
	if !ok {
		return nil, errors.New("fake: no such file " + path)
	}
	return data, nil
}

func fdir(name string) fsx.Entry { return fsx.Entry{Name: name, IsDir: true} }

// manyDirs 造 n 个子目录条目：纯短名，排序即下标序（dir-0000 首行、
// dir-4999 末行的哨兵断言依赖这一点）。
func manyDirs(n int) []fsx.Entry {
	out := make([]fsx.Entry, 0, n)
	for i := range n {
		out = append(out, fsx.Entry{Name: fmt.Sprintf("dir-%04d", i), IsDir: true})
	}
	return out
}

// pickTester 构造选择态 workspace（app 为 nil，不触发最近目录写盘）
// 与测试帧；注入虚拟 FS。
func pickTester(t *testing.T, f *fakeFS) (*workspace, *ui.Tester) {
	t.Helper()
	ws := newWorkspace(nil)
	ws.dirPick.fs = f
	tt := newWorkspaceTester(t, ws, 1180, 800)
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

// 对话框布局：路径框独占上方整行，目录列表卡片在下方垂直排列，不挤在同一行。
func TestDirPickerLayoutStacksPathAboveList(t *testing.T) {
	f := &fakeFS{
		roots: []string{"/"},
		home:  "/home/u",
		dirs: map[string][]fsx.Entry{
			"/home/u": {fdir("alpha"), fdir("beta")},
		},
	}
	ws, tt := pickTester(t, f)
	openPicker(t, ws, tt)
	tt.Frame()
	inp, ok := tt.AccessNamed("路径与筛选")
	if !ok {
		t.Fatalf("path input missing: %v", tt.AccessAll())
	}
	card, ok := tt.AccessNamed("目录列表卡片")
	if !ok {
		t.Fatalf("list card missing: %v", tt.AccessAll())
	}
	if inp.Bounds.W < 300 {
		t.Errorf("path input width = %v, want full row (>300); layout squeezed by sibling list", inp.Bounds.W)
	}
	if card.Bounds.Y < inp.Bounds.Y+inp.Bounds.H {
		t.Errorf("list card at Y=%v overlaps path row end Y=%v; must stack below", card.Bounds.Y, inp.Bounds.Y+inp.Bounds.H)
	}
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
	assertTesterClean(t, tt)

	if !tt.HasText("选择工作区根目录") {
		t.Fatalf("texts = %q, want dialog title", tt.Texts())
	}
	if !tt.HasText("alpha") || !tt.HasText("beta") {
		t.Errorf("texts = %q, want home dirs listed", tt.Texts())
	}
	if !tt.HasText("取消") || !tt.HasText("选择") {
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

// 行卡片左右对称让出滚动条列：框架把滚动条画在 List 框右缘、盖在行上
// （overlay 口径），列表右内边距 = 整条轨道宽，卡片左侧镜像同宽（由卡片
// 左侧内边距承担），条贴卡片右缘、不裁行边框。
func TestDirPickerRowsClearScrollbar(t *testing.T) {
	f := &fakeFS{
		home: "/home/u",
		dirs: map[string][]fsx.Entry{
			"/home/u": {fdir("alpha")},
		},
	}
	ws, tt := pickTester(t, f)
	openPicker(t, ws, tt)

	row, ok := tt.AccessByRole(ui.RoleListItem, "alpha")
	if !ok {
		t.Fatalf("access = %v, want list row alpha", tt.AccessAll())
	}
	list, ok := tt.AccessByRole(ui.RoleList, "目录列表")
	if !ok {
		t.Fatalf("access = %v, want named directory list", tt.AccessAll())
	}
	if list.Focusable {
		t.Errorf("directory list should use KeepFocus and stay out of Tab order: %+v", list)
	}
	card, ok := tt.Find("目录列表卡片")
	if !ok {
		t.Fatalf("find = %v, want list card", tt.Texts())
	}
	// 轨道宽 = ThumbWidth+6 = 12（默认主题）。行右缘到卡片右缘恰好
	// 轨道宽 + 卡片 1px 边框（边框把 List 框缘往内推 1）：修复前只有
	// 卡片内边距（Space(3.5)），滚动条压在行上；留白超出轨道宽则是
	// 右边无谓加宽（右侧内边距没归零）。左侧镜像同宽，不显不对称。
	barZone := testGutter() + 1
	rightGutter := card.X + card.W - (row.Bounds.X + row.Bounds.W)
	if diff := rightGutter - barZone; diff < -0.5 || diff > 0.5 {
		t.Errorf("row gutter to card right = %.1f, want = %.0f (bar track + border)", rightGutter, barZone)
	}
	if leftInset := row.Bounds.X - card.X; leftInset < barZone-0.5 || leftInset > barZone+0.5 {
		t.Errorf("row inset from card left = %.1f, want = %.0f (mirror of bar track + border)", leftInset, barZone)
	}
}

// 路径框既是当前位置也是筛选器：框里是绝对路径，最后一段是筛选词、以 /
// 结尾则列出全部子目录；只有目录段变化才读盘。
func TestDirPickerTextIsPathAndFilter(t *testing.T) {
	f := &fakeFS{
		home: "/home/u",
		dirs: map[string][]fsx.Entry{
			"/home/u":       {fdir("alpha"), fdir("beta"), fdir("cache")},
			"/home/u/alpha": {fdir("comp"), fdir("docs")},
		},
	}
	ws, tt := pickTester(t, f)
	openPicker(t, ws, tt)
	if ws.dirPick.text != "/home/u/" {
		t.Fatalf("text = %q, want current dir with trailing slash", ws.dirPick.text)
	}
	reads := f.dirReads

	// 在当前位置后继续输入末段：只筛选内存条目，不读盘
	if err := tt.Focus("路径与筛选"); err != nil {
		t.Fatal(err)
	}
	tt.Type("a")
	tt.Frame()
	if reads != f.dirReads {
		t.Errorf("dirReads = %d, want unchanged %d (filter must not read)", f.dirReads, reads)
	}
	if ws.dirPick.text != "/home/u/a" || ws.dirPick.cur != "/home/u" || ws.dirPick.filter != "a" {
		t.Errorf("text = %q cur = %q filter = %q, want /home/u/a on /home/u", ws.dirPick.text, ws.dirPick.cur, ws.dirPick.filter)
	}

	// 子串口径：ch 命中 cache（连续出现），不命中 alpha
	ws.dirPickSetText("/home/u/ch")
	tt.Frame()
	if !tt.HasText("cache") || tt.HasText("alpha") {
		t.Errorf("texts = %q, want substring-only match for ch", tt.Texts())
	}

	// 以 / 结尾：整段是目录，列出它的全部子目录
	ws.dirPickSetText("/home/u/alpha/")
	tt.Frame()
	if ws.dirPick.cur != "/home/u/alpha" || ws.dirPick.filter != "" {
		t.Fatalf("cur = %q filter = %q, want alpha + empty", ws.dirPick.cur, ws.dirPick.filter)
	}
	if !tt.HasText("comp") || !tt.HasText("docs") {
		t.Errorf("texts = %q, want alpha listing", tt.Texts())
	}

	// 末段继续筛选：alpha/co 只留 comp（docs 不含 co）
	ws.dirPickSetText("/home/u/alpha/co")
	tt.Frame()
	if ws.dirPick.cur != "/home/u/alpha" || ws.dirPick.filter != "co" {
		t.Errorf("cur = %q filter = %q, want alpha + co", ws.dirPick.cur, ws.dirPick.filter)
	}
	if !tt.HasText("comp") || tt.HasText("docs") {
		t.Errorf("texts = %q, want comp only", tt.Texts())
	}
}

// 清空路径框后只写相对段：按 anchor 拼成绝对路径，不要求从根写起。
func TestDirPickerTextAcceptsRelativeSegment(t *testing.T) {
	f := &fakeFS{home: "/home/u", dirs: map[string][]fsx.Entry{
		"/home/u":       {fdir("alpha")},
		"/home/u/alpha": {fdir("inner")},
	}}
	ws, tt := pickTester(t, f)
	openPicker(t, ws, tt)
	ws.dirPickSetText("alpha/")
	tt.Frame()
	if ws.dirPick.cur != "/home/u/alpha" || !tt.HasText("inner") {
		t.Errorf("cur = %q texts = %q, want relative descent from anchor", ws.dirPick.cur, tt.Texts())
	}
}

// 目录段不存在/不可读：列表区报错，位置留在用户写的那一层，路径框内容保留
// （实时输入下改写文本会让输入框随每个 / 跳一下）。
func TestDirPickerBadDirKeepsText(t *testing.T) {
	f := &fakeFS{
		home: "/home/u",
		dirs: map[string][]fsx.Entry{"/home/u": {fdir("alpha")}},
	}
	ws, tt := pickTester(t, f)
	openPicker(t, ws, tt)

	if err := tt.Focus("路径与筛选"); err != nil {
		t.Fatal(err)
	}
	tt.Type("nope/")
	tt.Frame()

	if ws.dirPick.cur != "/home/u/nope" {
		t.Errorf("cur = %q, want typed dir kept", ws.dirPick.cur)
	}
	if ws.dirPick.text != "/home/u/nope/" {
		t.Errorf("text = %q, want typed text kept", ws.dirPick.text)
	}
	if !tt.HasText("no such dir") {
		t.Errorf("texts = %q, want error shown", tt.Texts())
	}
}

// 逐键筛选不重建输入框：焦点留在路径框、继续输入生效。
func TestDirPickerTextKeepsFocus(t *testing.T) {
	f := &fakeFS{
		home: "/home/u",
		dirs: map[string][]fsx.Entry{"/home/u": {fdir("alpha"), fdir("beta")}},
	}
	ws, tt := pickTester(t, f)
	openPicker(t, ws, tt)

	if err := tt.Focus("路径与筛选"); err != nil {
		t.Fatal(err)
	}
	tt.Type("a")
	tt.Frame()
	if !tt.Focused("路径与筛选") {
		t.Fatal("path field lost focus on typing")
	}
	tt.Type("l")
	tt.Frame()
	if ws.dirPick.text != "/home/u/al" || !tt.HasText("alpha") || tt.HasText("beta") {
		t.Errorf("text = %q texts = %q, want continued typing to filter", ws.dirPick.text, tt.Texts())
	}
}

// 点行进入：路径框改写成该目录（带尾 /）、筛选清空、列表显示它的子目录。
func TestDirPickerEnterRewritesText(t *testing.T) {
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
	if ws.dirPick.cur != "/home/u/alpha" {
		t.Fatalf("cur = %q, want entered alpha", ws.dirPick.cur)
	}
	if ws.dirPick.text != "/home/u/alpha/" || ws.dirPick.textSig.Peek() != "/home/u/alpha/" {
		t.Errorf("text = %q sig = %q, want rewritten to alpha/", ws.dirPick.text, ws.dirPick.textSig.Peek())
	}
	if ws.dirPick.filter != "" {
		t.Errorf("filter = %q, want cleared", ws.dirPick.filter)
	}
	if !tt.HasText("inner") {
		t.Errorf("texts = %q, want alpha listing", tt.Texts())
	}
}

// 落点不可用（载入中、读取失败、顶层未选）时确认按钮禁用：不进工作态，
// 也就不必在工作区里为同一个问题再报一次错。
func TestDirPickerConfirmDisabledWhenNoTarget(t *testing.T) {
	f := &fakeFS{roots: []string{"C:/"}, home: "/home/u", dirs: map[string][]fsx.Entry{
		"C:/": {fdir("Users")},
	}}
	ws, tt := pickTester(t, f)
	ws.dirPick.started = true
	ws.dirPick.cur = "" // 顶层：没有落点，必须选一个根
	openPicker(t, ws, tt)

	info, ok := tt.AccessNamed("选择")
	if !ok {
		t.Fatalf("access = %v, want confirm button", tt.AccessAll())
	}
	if !info.Disabled {
		t.Error("confirm should be disabled at top level with nothing chosen")
	}

	// 选中根路径行后可确认
	ws.dirPick.sel.Set("C:/")
	tt.Frame()
	if info, _ := tt.AccessNamed("选择"); info.Disabled {
		t.Error("confirm should enable once a root is chosen")
	}
}

// 「选择」落点优先级：选中行 → 末段与子目录全等 → 当前目录。
func TestDirPickerConfirmTargets(t *testing.T) {
	f := &fakeFS{
		home: "/home/u",
		dirs: map[string][]fsx.Entry{
			"/home/u":       {fdir("alpha"), fdir("beta")},
			"/home/u/alpha": {fdir("comp"), fdir("docs")},
		},
	}
	// 末段写全子目录名：直接选中它
	ws, tt := pickTester(t, f)
	openPicker(t, ws, tt)
	ws.dirPickSetText("/home/u/alpha/comp")
	tt.Frame()
	if got := ws.dirPickTarget(); got != "/home/u/alpha/comp" {
		t.Errorf("target = %q, want exact child comp", got)
	}
	// 末段没写全：落在当前目录
	ws.dirPickSetText("/home/u/alpha/co")
	tt.Frame()
	if got := ws.dirPickTarget(); got != "/home/u/alpha" {
		t.Errorf("target = %q, want current dir when no exact child", got)
	}

	// 选中行优先于末段：选中 docs 时确认 docs
	ws.dirPickSetText("/home/u/alpha/")
	tt.Frame()
	ws.dirPick.sel.Set("docs")
	if got := ws.dirPickTarget(); got != "/home/u/alpha/docs" {
		t.Errorf("target = %q, want selected row docs", got)
	}

	// 无筛选无选中：当前目录本身
	ws.dirPick.sel.Set("")
	ws.dirPickSetText("/home/u/")
	tt.Frame()
	if got := ws.dirPickTarget(); got != "/home/u" {
		t.Errorf("target = %q, want current dir", got)
	}
}

// 确认按落点进入工作区：末段写全目录名时选的是那个目录，而不是上层目录。
func TestDirPickerConfirmExactChild(t *testing.T) {
	f := &fakeFS{
		home: "/home/u",
		dirs: map[string][]fsx.Entry{
			"/home/u":       {fdir("alpha")},
			"/home/u/alpha": {fdir("comp")},
		},
	}
	ws, tt := pickTester(t, f)
	openPicker(t, ws, tt)
	ws.dirPickSetText("/home/u/alpha/comp")
	tt.Frame()
	if err := tt.Click("选择"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if ws.mode != "work" || ws.root != "/home/u/alpha/comp" {
		t.Errorf("mode = %q root = %q, want work at comp", ws.mode, ws.root)
	}
}

// 目录段读失败时确认是 no-op：不落一个不存在的根。
func TestDirPickerConfirmIgnoredOnReadError(t *testing.T) {
	f := &fakeFS{home: "/home/u", dirs: map[string][]fsx.Entry{"/home/u": {fdir("alpha")}}}
	ws, tt := pickTester(t, f)
	openPicker(t, ws, tt)
	ws.dirPickSetText("/home/u/nope/")
	tt.Frame()

	if err := tt.Click("选择"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if ws.mode != "pick" || !ws.dirPick.open {
		t.Errorf("mode = %q open = %v, want stay in picker", ws.mode, ws.dirPick.open)
	}
}

// Esc 关闭模态（不把路径框清空跳到顶层：框里是当前位置，清空不是用户想要的）。
func TestDirPickerEscCloses(t *testing.T) {
	f := &fakeFS{
		home: "/home/u",
		dirs: map[string][]fsx.Entry{
			"/home/u":       {fdir("alpha"), fdir("beta")},
			"/home/u/alpha": {fdir("comp")},
		},
	}
	ws, tt := pickTester(t, f)
	openPicker(t, ws, tt)
	if err := tt.Focus("路径与筛选"); err != nil {
		t.Fatal(err)
	}
	tt.Type("alpha/")
	tt.Frame()
	if ws.dirPick.cur != "/home/u/alpha" {
		t.Fatalf("cur = %q, want descended", ws.dirPick.cur)
	}

	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if ws.dirPick.open {
		t.Fatal("Esc must close the dialog")
	}
}

// 路径框里按 ↑↓ 移动列表选区，回车进入该目录；Cmd/Ctrl+回车直接确认。
func TestDirPickerKeyboardFromPathField(t *testing.T) {
	f := &fakeFS{
		home: "/home/u",
		dirs: map[string][]fsx.Entry{
			"/home/u":       {fdir("alpha"), fdir("beta")},
			"/home/u/beta":  {fdir("inner")},
			"/home/u/alpha": {fdir("deep")},
		},
	}
	ws, tt := pickTester(t, f)
	openPicker(t, ws, tt)
	if err := tt.Focus("路径与筛选"); err != nil {
		t.Fatal(err)
	}

	// ↓ 从无选中起步选第一行
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if sel := ws.dirPick.sel.Peek(); sel != "alpha" {
		t.Fatalf("sel = %q, want first row alpha", sel)
	}
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if sel := ws.dirPick.sel.Peek(); sel != "beta" {
		t.Errorf("sel = %q, want beta after second Down", sel)
	}
	// 到边停住
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if sel := ws.dirPick.sel.Peek(); sel != "beta" {
		t.Errorf("sel = %q, want clamped at last row", sel)
	}
	tt.Key(0, ui.KeyUp)
	tt.Frame()
	if sel := ws.dirPick.sel.Peek(); sel != "alpha" {
		t.Errorf("sel = %q, want alpha after Up", sel)
	}

	// 回车进入选中目录
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if ws.dirPick.cur != "/home/u/alpha" || !tt.HasText("deep") {
		t.Fatalf("cur = %q texts = %q, want entered alpha", ws.dirPick.cur, tt.Texts())
	}
	if sel := ws.dirPick.sel.Peek(); sel != "" {
		t.Errorf("sel = %q, want cleared after enter", sel)
	}
}

// Cmd/Ctrl+回车在路径框里直接确认：以落点进入工作区并关闭。
func TestDirPickerCmdEnterConfirms(t *testing.T) {
	f := &fakeFS{
		home: "/home/u",
		dirs: map[string][]fsx.Entry{
			"/home/u":       {fdir("alpha")},
			"/home/u/alpha": {fdir("inner")},
		},
	}
	ws, tt := pickTester(t, f)
	openPicker(t, ws, tt)
	if err := tt.Focus("路径与筛选"); err != nil {
		t.Fatal(err)
	}
	tt.Type("alpha/")
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyEnter)
	tt.Frame()
	if ws.mode != "work" || ws.root != "/home/u/alpha" {
		t.Fatalf("mode = %q root = %q, want work at alpha", ws.mode, ws.root)
	}
	if ws.dirPick.open {
		t.Error("picker should close after Cmd+Enter")
	}
}

// 首开的继承目录已不可读：回退主目录重读，不把用户停在错误态（此时还没
// 输入任何东西，没有「原位置」可保留）。
func TestDirPickerInitialUnreadableFallsToHome(t *testing.T) {
	f := &fakeFS{home: "/home/u", dirs: map[string][]fsx.Entry{
		"/home/u": {fdir("alpha")},
	}}
	ws, tt := pickTester(t, f)
	ws.dirPick.started = true
	ws.dirPick.cur = "/gone/away"
	openPicker(t, ws, tt)

	if ws.dirPick.cur != "/home/u" || ws.dirPick.err != "" {
		t.Fatalf("cur = %q err = %q, want fallback to home", ws.dirPick.cur, ws.dirPick.err)
	}
	if !tt.HasText("alpha") {
		t.Errorf("texts = %q, want home listing", tt.Texts())
	}
}

// 进入不可读目录（点行导航）：错误显示，位置退回导航前的那一层。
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

// 「选择」：以当前位置进入工作区（chooseDir 语义）并关闭。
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
	if err := tt.Click("选择"); err != nil {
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
	tt := newWorkspaceTester(t, ws, 1180, 800)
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
	tt := newTester(t, func() {
		ui.DynamicOn(ws.rev.Get, func(int) { ws.view() })
	}, 1180, 800)
	tt.Frame()
	ws.openDirPicker()
	tt.Frame()

	r, ok := tt.Find("目录列表卡片")
	if !ok {
		t.Fatalf("texts = %q, want list card node", tt.Texts())
	}
	if d := r.H - 400; d < -1 || d > 1 {
		t.Errorf("list card height = %v, want ~400 at window 800", r.H)
	}

	small := newTester(t, func() {
		ui.DynamicOn(ws.rev.Get, func(int) { ws.view() })
	}, 1180, 520)
	small.Frame()
	r2, ok := small.Find("目录列表卡片")
	if !ok {
		t.Fatalf("texts = %q, want list card node", small.Texts())
	}
	if d := r2.H - 280; d < -1 || d > 1 {
		t.Errorf("list card height = %v, want ~280 at window 520", r2.H)
	}
}

// 文本解析：绝对路径按最后一段切目录与筛选词，`/` 结尾表示整段目录；
// 相对写法拼到 anchor 上（`.` 略过、`..` 退一层）；空文本是顶层。
func TestParseDirPickText(t *testing.T) {
	cases := []struct {
		anchor, text, dir, filter string
	}{
		{"/home/u", "", "", ""},
		{"/home/u", "/home/u/", "/home/u", ""},
		{"/home/u", "/home/u/al", "/home/u", "al"},
		{"/home/u", "/home/u/alpha/", "/home/u/alpha", ""},
		{"/home/u", "/home/u/alpha/comp", "/home/u/alpha", "comp"},
		{"/home/u", "/home/u/alpha/comp/", "/home/u/alpha/comp", ""},
		{"/home/u", "alpha/comp", "/home/u/alpha", "comp"},
		{"/home/u", "al", "/home/u", "al"},
		{"/home/u/alpha", "../beta", "/home/u", "beta"},
		{"/home/u/alpha", "../beta/", "/home/u/beta", ""},
		{"/home/u", "./src", "/home/u", "src"},
		{"/home/u", "/", "/", ""},
		{"/home/u", "/hom", "/", "hom"},
		{"/home/u", "C:", "C:/", ""},
		{"/home/u", `C:\Users`, "C:/", "Users"},
	}
	for _, c := range cases {
		dir, filter := parseDirPickText(c.anchor, c.text)
		if dir != c.dir || filter != c.filter {
			t.Errorf("parseDirPickText(%q, %q) = (%q, %q), want (%q, %q)",
				c.anchor, c.text, dir, filter, c.dir, c.filter)
		}
	}
}

// 加载期间的导航不丢：单飞只记住最后一次请求，落地后续跑（远程 RTT 下
// 点行/跨 / 输入与本地同效，不静默丢弃）。
func TestDirPickPendingNavigationContinuesAfterLand(t *testing.T) {
	f := &fakeFS{
		home: "/home/u",
		dirs: map[string][]fsx.Entry{
			"/home/u":   {fdir("a")},
			"/home/u/a": {fdir("b")},
		},
	}
	ws := newWorkspace(nil)
	ws.dirPick.fs = f
	ws.openDirPicker() // 落在 /home/u，载入世代 1
	live := ws.dirPick.seq

	// 模拟在途读取：手动置 loading，导航请求应进 pending 而不是被丢弃
	ws.dirPick.loading = true
	ws.dirPickEnter("a")
	if ws.dirPick.pending != "/home/u/a" {
		t.Fatalf("pending = %q, want queued nav", ws.dirPick.pending)
	}

	// 在途读取落地：pending 被消费并续跑（headless 同步直达 /home/u/a）
	ws.dirPickLand(live, dirPickLevel{dir: "/home/u", entries: []fsx.Entry{fdir("a")}})
	if ws.dirPick.cur != "/home/u/a" {
		t.Errorf("cur = %q, want pending nav landed", ws.dirPick.cur)
	}
	if ws.dirPick.pending != "" || ws.dirPick.loading {
		t.Errorf("pending = %q loading = %v, want consumed", ws.dirPick.pending, ws.dirPick.loading)
	}
}

// 世代守卫：传输切换后落地的旧读取整包作废，不串台、不动新世代的 loading。
func TestDirPickStaleLandDiscarded(t *testing.T) {
	f := &fakeFS{home: "/home/u", dirs: map[string][]fsx.Entry{"/home/u": {fdir("a")}}}
	ws := newWorkspace(nil)
	ws.dirPick.fs = f
	ws.openDirPicker()
	// 模拟一次在途读取的发起态（dirPickLoad 起步会清 entries）
	ws.dirPick.loading = true
	ws.dirPick.entries = nil
	stale := ws.dirPick.seq - 1

	ws.dirPickLand(stale, dirPickLevel{dir: "/somewhere/else", entries: []fsx.Entry{fdir("x")}})
	if ws.dirPick.cur != "/home/u" || ws.dirPick.entries != nil {
		t.Errorf("cur = %q entries = %v, want stale land discarded", ws.dirPick.cur, ws.dirPick.entries)
	}
	if !ws.dirPick.loading {
		t.Error("loading must stay owned by the live load")
	}
}

// browse 的传输重置是强制的：在途远程读取作废、旧连接关闭、单飞解除，
// 本地首读立刻发起——「选择目录…」在远程加载中不再被吞、结果不再串台。
func TestBrowseSwapInvalidatesInflightRemoteLoad(t *testing.T) {
	ws := newWorkspace(nil)
	rf := &fakeFS{
		home: "/remote/home",
		dirs: map[string][]fsx.Entry{"/remote/home": {fdir("proj")}},
	}
	ws.dirPick.fs = rf
	ws.dirPick.remote = &fsx.Remote{User: "u", Host: "h"}
	ws.dirPick.started = true
	ws.dirPick.cur = "/remote/home"
	ws.dirPick.loading = true
	ws.dirPick.seq = 4
	ws.dirPick.pending = "/remote/other"

	ws.browse()

	if rf.closes != 1 {
		t.Errorf("old remote conn closes = %d, want 1", rf.closes)
	}
	if _, isLocal := ws.dirPick.fs.(fsx.Local); !isLocal {
		t.Errorf("dirPick.fs = %T, want local", ws.dirPick.fs)
	}
	if ws.dirPick.remote != nil || ws.dirPick.pending != "" {
		t.Errorf("remote=%v pending=%q, want fully reset", ws.dirPick.remote, ws.dirPick.pending)
	}
	// 强制重置后本地首读已发起并落地（headless 同步）：落在本地主目录
	if ws.dirPick.cur != fsx.NewLocal().Home() {
		t.Errorf("cur = %q, want local home", ws.dirPick.cur)
	}
}

// 主目录取不到：首开落顶层根列表起步（不是停在无条目的空位置）。
func TestDirPickerHomeUnavailableFallsToRoots(t *testing.T) {
	f := &fakeFS{roots: []string{"C:/"}, home: ""}
	ws, tt := pickTester(t, f)
	openPicker(t, ws, tt)

	if ws.dirPick.cur != "" {
		t.Errorf("cur = %q, want top-level roots", ws.dirPick.cur)
	}
	if !tt.HasText("C:/") {
		t.Errorf("texts = %q, want root listing", tt.Texts())
	}
}

// Esc 关闭选择器：取消语义，根目录不变，再次打开延续位置（与「取消」
// 按钮同一条 open-signal 关闭路径，点遮罩同路）。
func TestDirPickerEscKeepsPick(t *testing.T) {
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
	if ws.dirPick.cur != "/home/u/alpha" {
		t.Fatalf("cur = %q, want entered alpha", ws.dirPick.cur)
	}

	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if ws.dirPick.open {
		t.Error("picker should close on Esc")
	}
	if ws.root != "" {
		t.Errorf("root = %q, want unchanged (still pick mode)", ws.root)
	}

	openPicker(t, ws, tt)
	if ws.dirPick.cur != "/home/u/alpha" {
		t.Errorf("cur = %q, want remembered location after Esc", ws.dirPick.cur)
	}
}

// 加载中「选择」是 no-op：不进工作态、不关模态（落地后按钮生效）。
func TestDirPickerConfirmIgnoredWhileLoading(t *testing.T) {
	f := &fakeFS{home: "/home/u", dirs: map[string][]fsx.Entry{"/home/u": {fdir("alpha")}}}
	ws, tt := pickTester(t, f)
	openPicker(t, ws, tt)

	ws.dirPick.loading = true
	if err := tt.Click("选择"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !ws.dirPick.open {
		t.Error("confirm must not close the modal while loading")
	}
	if ws.mode != "pick" {
		t.Errorf("mode = %q, want still pick while loading", ws.mode)
	}
}

// 大目录虚拟化（2026-12-18 实测决策）：列表只建可见行，落地帧工作量与
// 子目录数无关（Stats.Made 上界钉住「不落地全部行」）；滚动能到达末行，
// 换目录重挂回顶部。
func TestDirPickerListVirtualizesLargeDir(t *testing.T) {
	f := &fakeFS{home: "C:/Users/u", dirs: map[string][]fsx.Entry{
		"C:/Users/u": manyDirs(5000),
		"C:/other":   {fdir("other-a"), fdir("other-b")},
	}}
	ws, tt := pickTester(t, f)
	tt.Frame()

	s0 := tt.Stats()
	openPicker(t, ws, tt)
	s1 := tt.Stats()
	// 1180×800 视口 ≈10 行 + overscan ≈20 行 × 2 节点 + 模态外壳 ≈ 81；
	// 上界 300 留 overscan 与字体度量余量。全量建行在 5000 条目时
	// made≈10000，一测即穿。
	if made := s1.Made - s0.Made; made >= 300 {
		t.Fatalf("land frame made %d nodes, want virtualized viewport only (<300)", made)
	}
	if !tt.HasText("dir-0000") {
		t.Errorf("texts = %q, want first row listed", tt.Texts())
	}

	// 滚到底（滚轮格有滑行动画，Advance 等落定；与侧栏滚动回归同法）：
	// 末行进入构建集，首行出视口
	for i := 0; i < 150 && !tt.HasText("dir-4999"); i++ {
		tt.Scroll(ui.Point{X: 590, Y: 400}, 0, 3000)
		tt.Advance(300 * time.Millisecond)
	}
	if !tt.HasText("dir-4999") {
		t.Fatal("last row never visible after scrolling")
	}
	if tt.HasText("dir-0000") {
		t.Error("first row should be out of the viewport at the bottom")
	}

	// 换目录再回来：重挂回顶部，不残留旧偏移
	ws.dirPickNavigate("C:/other")
	tt.Frame()
	if !tt.HasText("other-a") {
		t.Errorf("texts = %q, want other dir listed", tt.Texts())
	}
	ws.dirPickNavigate("C:/Users/u")
	tt.Frame()
	if !tt.HasText("dir-0000") {
		t.Error("want top of list after navigating back")
	}
	if tt.HasText("dir-4999") {
		t.Error("stale bottom offset leaked into the new directory view")
	}
}

// 选中行后由列表自身拿焦点、按回车也进入该目录（列表与路径框两条动线同效）。
func TestDirPickerListKeyboardEnter(t *testing.T) {
	f := &fakeFS{home: "C:/Users/u", dirs: map[string][]fsx.Entry{
		"C:/Users/u":      {fdir("alpha"), fdir("beta")},
		"C:/Users/u/beta": {fdir("inner")},
	}}
	ws, tt := pickTester(t, f)
	openPicker(t, ws, tt)

	ws.dirPick.sel.Set("beta")
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if ws.dirPick.cur != "C:/Users/u/beta" {
		t.Errorf("cur = %q, want entered beta via keyboard", ws.dirPick.cur)
	}
	if !tt.HasText("inner") {
		t.Errorf("texts = %q, want beta's listing", tt.Texts())
	}
}

// 目录列表使用 KeepFocus：路径框保持键盘焦点，选中行作为 ActiveDescendant
// 暴露给辅助技术；列表与行都不进 Tab 顺序。
func TestDirPickerListKeepFocusAndActiveDescendant(t *testing.T) {
	f := &fakeFS{
		home: "/home/u",
		dirs: map[string][]fsx.Entry{"/home/u": {fdir("alpha"), fdir("beta")}},
	}
	ws, tt := pickTester(t, f)
	openPicker(t, ws, tt)
	if !tt.Focused("路径与筛选") {
		t.Fatal("path field should be focused on open")
	}
	list, ok := tt.AccessByRole(ui.RoleList, "目录列表")
	if !ok || list.Focusable {
		t.Fatalf("directory list = %+v ok=%v, want named non-focusable list", list, ok)
	}
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if ws.dirPick.sel.Peek() != "alpha" {
		t.Fatalf("sel = %q, want alpha", ws.dirPick.sel.Peek())
	}
	if !tt.Focused("路径与筛选") {
		t.Fatal("moving list selection must keep focus in the path field")
	}
	row, ok := tt.AccessByRole(ui.RoleListItem, "alpha")
	if !ok {
		t.Fatalf("selected row missing: %v", tt.AccessAll())
	}
	if !row.Focused {
		t.Fatalf("selected row should be the focused ActiveDescendant: %+v", row)
	}
	if row.Focusable {
		t.Errorf("list row should not be focusable under KeepFocus: %+v", row)
	}

	// 清空选区后 ActiveDescendant 归零，焦点仍在路径框。
	ws.dirPick.sel.Set("")
	tt.Frame()
	if !tt.Focused("路径与筛选") {
		t.Fatal("clearing selection must keep focus in the path field")
	}
	if row, _ := tt.AccessByRole(ui.RoleListItem, "alpha"); row.Focused {
		t.Errorf("cleared selection still active descendant: %+v", row)
	}
}

// Cmd/Ctrl+Enter 在任一焦点位置都可达：路径框内由 OnTextKey 接，焦点在
// 取消按钮等其它位置时由对话框面板 OverlayShortcut 接，不重复触发。
func TestDirPickerCmdEnterWorksOutsidePathField(t *testing.T) {
	f := &fakeFS{
		home: "/home/u",
		dirs: map[string][]fsx.Entry{"/home/u": {fdir("alpha")}},
	}
	ws, tt := pickTester(t, f)
	openPicker(t, ws, tt)
	if err := tt.Focus("取消"); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Cmd, ui.KeyEnter)
	tt.Frame()
	if ws.mode != "work" || ws.root != "/home/u" {
		t.Fatalf("mode=%q root=%q, want confirm from non-input focus", ws.mode, ws.root)
	}
	if ws.dirPick.open {
		t.Error("picker should close after Cmd+Enter")
	}
}
