package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"zhimareview/internal/git"
)

// testGutter 返回测试默认主题（newWorkspaceTester 的浅色默认）下覆盖式
// 滚动条的轨道宽，与 appTokens 的 ScrollbarGutter 同源。
func testGutter() float32 {
	return ui.ScrollbarStyle{}.Resolve(ui.LightTheme()).TrackWidth
}

// testThemeWithScrollbar 构造自定义滚动条宽度的浅色主题：TrackWidth 随之
// 变化（ThumbWidth+6），用来验证视图确实消费 ScrollbarGutter 令牌而非硬编码。
func testThemeWithScrollbar(width float32) *ui.Theme {
	th := *ui.LightTheme()
	th.ScrollbarWidth = width
	return &th
}

// assertSymmetricGutter 断言内容相对容器的左右留白都等于默认轨道宽
// （右侧同一段即覆盖式滚动条槽，左侧镜像同宽）。
func assertSymmetricGutter(t *testing.T, what string, outer, inner ui.Rect) {
	t.Helper()
	assertSymmetricGutterFor(t, testGutter(), what, outer, inner)
}

// assertSymmetricGutterFor 按指定轨道宽断言左右对称留白。
func assertSymmetricGutterFor(t *testing.T, gutter float32, what string, outer, inner ui.Rect) {
	t.Helper()
	if gap := outer.X + outer.W - (inner.X + inner.W); gap < gutter-0.5 || gap > gutter+0.5 {
		t.Errorf("%s right gutter = %.1f, want %.0f (bar track)", what, gap, gutter)
	}
	if gap := inner.X - outer.X; gap < gutter-0.5 || gap > gutter+0.5 {
		t.Errorf("%s left inset = %.1f, want %.0f (mirror of bar gutter)", what, gap, gutter)
	}
}

// waitFor 轮询等待后台 goroutine 的效果落地（写盘、状态刷新）。
func waitFor(t *testing.T, cond func() bool, timeout time.Duration, msg string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal(msg)
}

// waitDiffLoaded 等打开的 diff 两侧加载落地。
func waitDiffLoaded(t *testing.T, ws *workspace) {
	t.Helper()
	waitFor(t, func() bool { return ws.diffv.open != nil && !ws.diffv.loading && ws.diffv.sides != nil },
		5*time.Second, "diff not loaded")
}

// waitFileLoaded 等只读文件查看加载出文本内容。
func waitFileLoaded(t *testing.T, ws *workspace) {
	t.Helper()
	waitFor(t, func() bool { return ws.dirs.file != nil && !ws.dirs.file.loading && ws.dirs.file.kind == "text" },
		5*time.Second, "file not loaded")
}

// assertContentModeChoice 断言内容切换控件里某一档的可用与选中态
// （统一/分栏 与 源码/预览 两组共用同一断言）。
func assertContentModeChoice(t *testing.T, tt *ui.Tester, label string, disabled, checked bool) {
	t.Helper()
	info, ok := tt.AccessNamed(label)
	if !ok {
		t.Fatalf("content mode choice %q missing: %q", label, tt.Texts())
	}
	if info.Disabled != disabled || info.Checked != checked {
		t.Errorf("%s = disabled:%v checked:%v, want disabled:%v checked:%v",
			label, info.Disabled, info.Checked, disabled, checked)
	}
}

// assertLeftViewMode 断言左栏三档分段控件只有目标档选中（三档始终可用）。
func assertLeftViewMode(t *testing.T, tt *ui.Tester, want string) {
	t.Helper()
	for _, label := range []string{"diff树", "diff列表", "目录"} {
		info, ok := tt.AccessNamed(label)
		if !ok {
			t.Fatalf("left view segment %q missing: %q", label, tt.Texts())
		}
		if info.Disabled {
			t.Errorf("left view segment %q should stay enabled", label)
		}
		if got := info.Checked; got != (label == want) {
			t.Errorf("%s checked = %v, want selected %q", label, got, want)
		}
	}
	// 期望顺序：diff树 → diff列表 → 目录（从左到右）
	var prevRight float32
	for _, label := range []string{"diff树", "diff列表", "目录"} {
		info, _ := tt.AccessNamed(label)
		if prevRight > 0 && info.Bounds.X < prevRight-1 {
			t.Errorf("segment %q starts at X=%.1f before previous ends at %.1f", label, info.Bounds.X, prevRight)
		}
		prevRight = info.Bounds.X + info.Bounds.W
	}
}

// newTester 创建 ui.NewTester，并在测试结束时统一断言滚动/信号卫生
// （未跟踪读取、静态效应、绑定内写入、Update 外写 store）：文档要求每个
// UI 测试都检查这些报告，统一挂 Cleanup 避免逐个用例漏写。
func newTester(t *testing.T, view func(), w, h float32) *ui.Tester {
	t.Helper()
	tt := ui.NewTester(view, w, h)
	t.Cleanup(func() { assertTesterClean(t, tt) })
	return tt
}

// assertTesterClean 断言视图没有在绑定外读窗口值（Theme/Preferences 等，
// dev 运行时 mygo 会把这类读取打成警告），也没有静态效应（先读普通 Go 值
// 就返回的 Watch/Effect 之后永不重跑）。
func assertTesterClean(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked window reads: %v", u)
	}
	if s := tt.StaticEffects(); len(s) > 0 {
		t.Errorf("static effects: %v", s)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Errorf("signal writes owned during view/binding/effect: %v", w)
	}
	if w := tt.StoreWrites(); len(w) > 0 {
		t.Errorf("store writes outside Update: %v", w)
	}
}

// assertDiffLinePainted 断言 diff 里某一行真的画出了新增行底色。布局切换
// 重挂编辑器时，若旧实例的清理清空了新挂载的 Context，行仍留在无障碍树里，
// 但画布是空白——只查文本/节点发现不了。
func assertDiffLinePainted(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	var bounds ui.Rect
	found := false
	for _, n := range tt.AccessAll() {
		if n.Name != label || n.Bounds.W <= 0 || n.Bounds.H <= 0 {
			continue
		}
		bounds = n.Bounds
		found = true
	}
	if !found {
		t.Fatalf("diff line %q missing from the accessibility tree", label)
	}
	img := tt.Image()
	for x := int(bounds.X) + 2; x < int(bounds.X+bounds.W)-2; x += 8 {
		c := img.RGBAAt(x, int(bounds.Y+bounds.H/2))
		if c.G > c.R+8 && c.G > c.B+8 {
			return
		}
	}
	t.Errorf("diff line %q not painted (bounds %+v)", label, bounds)
}

// gitInit 在 dir 建带基线提交（base.txt）的仓库（main 包测试的本地夹具）。
func gitInit(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "base.txt"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"init", "-b", "main"},
		{"config", "user.name", "t"},
		{"config", "user.email", "t@t"},
		// 钉死换行转换：系统级 core.autocrlf=true 时 restore/checkout 回写
		// 会把 LF 转 CRLF，按字节断言的夹具要求工作区与提交字节一致
		{"config", "core.autocrlf", "false"},
		{"add", "."},
		{"commit", "-m", "init"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
}

// gitRun 在测试目录执行 git（夹具搭建失败即终止测试）。
func gitRun(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s: %v\n%s", args, dir, err, out)
	}
	return string(out)
}

// cloneWithRemote 建本地 bare 远程与两个 clone：origin 用于推送新提交，
// work 是被测仓库（已跟踪 origin/main）。
func cloneWithRemote(t *testing.T) (origin, work string) {
	t.Helper()
	base := filepath.ToSlash(t.TempDir())
	remote := base + "/remote.git"
	seed := base + "/seed"
	gitRun(t, base, "init", "--bare", "-b", "main", remote)
	gitInit(t, seed)
	gitRun(t, seed, "remote", "add", "origin", remote)
	gitRun(t, seed, "push", "-u", "origin", "main")
	origin = base + "/origin"
	work = base + "/work"
	// clone 时单次 -c 关 autocrlf：clone 自带的 checkout 也走 LF，不依赖
	// 机器的系统级配置（事后设 config 救不回 clone 已经写出的 CRLF 工作区）
	gitRun(t, base, "-c", "core.autocrlf=false", "clone", remote, origin)
	gitRun(t, base, "-c", "core.autocrlf=false", "clone", remote, work)
	for _, dir := range []string{origin, work} {
		gitRun(t, dir, "config", "user.name", "t")
		gitRun(t, dir, "config", "user.email", "t@t")
		// autocrlf 关掉：clone 的 checkout 不依赖机器的系统级配置换行行为
		gitRun(t, dir, "config", "core.autocrlf", "false")
	}
	return origin, work
}

// pushCommit 在 origin 写文件并推到远程。
func pushCommit(t *testing.T, origin, name, content, message string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(origin, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRun(t, origin, "add", ".")
	gitRun(t, origin, "commit", "-m", message)
	gitRun(t, origin, "push")
}

// hasSubject 判断提交列表是否含指定标题（LogCommits 的排序在同秒提交间
// 不稳定，测试按集合断言）。
func hasSubject(rows []git.CommitRow, subject string) bool {
	for _, r := range rows {
		if r.Subject == subject {
			return true
		}
	}
	return false
}

// write 创建带内容的文件（自动建父目录）。
func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
