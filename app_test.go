package main

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
	"zhimareview/internal/fsx"
	"zhimareview/internal/store"
)

// newWorkspaceTester 复刻生产 content 区的一层重建：workspace 结构版本变了
// 才重挂；测试里直接调用 ws.view 时也保持与 app.view 相同的 Dynamic 层数。
func newWorkspaceTester(t *testing.T, ws *workspace, w, h float32) *ui.Tester {
	t.Helper()
	return newTester(t, func() {
		ui.DynamicOn(ws.rev.Get, func(int) { ws.view() })
	}, w, h)
}

// newThemedWorkspaceTester 同 newWorkspaceTester，但先给窗口装指定主题，
// 用于验证令牌（如 ScrollbarGutter）随主题变化而非硬编码默认值。
func newThemedWorkspaceTester(t *testing.T, ws *workspace, w, h float32, theme *ui.Theme) *ui.Tester {
	t.Helper()
	return newTester(t, func() {
		ui.Current().SetTheme(theme)
		ui.DynamicOn(ws.rev.Get, func(int) { ws.view() })
	}, w, h)
}

// 应用壳的 tab 生命周期与会话快照契约（headless：win/post 为 nil，
// tabChanged 的标题同步与落盘钩子自动跳过，断言走纯状态）。

// testSession 用根目录构造会话；元数据测试直接构造 store.Tab。
func testSession(active int, roots ...string) *store.Session {
	sess := &store.Session{Active: active}
	for _, root := range roots {
		sess.Tabs = append(sess.Tabs, store.Tab{Root: root})
	}
	return sess
}

func workApp(roots ...string) *application {
	a := restoreApplication(testSession(len(roots)-1, roots...))
	return a
}

// 关最后一个项目 tab → 回选择态（新标签页），不退出应用。
func TestCloseTabLastGoesPick(t *testing.T) {
	a := workApp("/a")
	a.closeTab(0)
	if len(a.tabs) != 1 || a.tabs[0].mode != "pick" {
		t.Fatalf("tabs = %d, mode = %q; want 1 pick tab", len(a.tabs), a.tabs[0].mode)
	}
	if a.active != 0 {
		t.Errorf("active = %d, want 0", a.active)
	}
}

// 关掉激活项之前的 tab → 激活项随移除左移，仍指向原 tab。
func TestCloseTabActiveShifts(t *testing.T) {
	a := workApp("/a", "/b", "/c")
	a.setActive(2)
	a.closeTab(0)
	if len(a.tabs) != 2 || a.active != 1 || a.tabs[1].root != "/c" {
		t.Fatalf("tabs = %d, active = %d, tabs[1].root = %q", len(a.tabs), a.active, a.tabs[1].root)
	}
}

// 选择目录进入 work 后内容区必须重挂：app.bump 只重建 tab 条，两态路由
// 归 ws.rev（只 bump 应用壳会停在入口页）。
func TestSetModeRebuildsContent(t *testing.T) {
	a := restoreApplication(&store.Session{})
	ws := a.activeTab()
	ws.root = "/tmp/projA"
	tt := newTester(t, a.view, 1180, 800)
	tt.Frame()
	if !tt.HasText("选择一个目录，扫描其中所有 git 仓库") {
		t.Fatalf("picker not rendered: %v", tt.Texts())
	}
	ws.setMode("work")
	tt.Frame()
	if tt.HasText("选择一个目录，扫描其中所有 git 仓库") {
		t.Fatal("content stayed on picker after setMode(work)")
	}
	if !tt.HasText("/tmp/projA") {
		t.Fatalf("work content missing: %v", tt.Texts())
	}
}

// 关掉激活 tab 且下标不变时，内容身份换成了另一个 workspace：等值
// activeSig 不会唤醒内容绑定，必须显式通知。
func TestCloseTabSameIndexRebuildsContent(t *testing.T) {
	a := restoreApplication(testSession(1, "/tmp/projA", "/tmp/projB", "/tmp/projC"))
	tt := newTester(t, a.view, 1180, 800)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("/tmp/projB") {
		t.Fatalf("active tab content missing: %v", tt.Texts())
	}
	a.closeTab(1)
	tt.Frame()
	tt.Frame()
	if tt.HasText("/tmp/projB") {
		t.Fatal("closed tab content still shown")
	}
	if !tt.HasText("/tmp/projC") {
		t.Fatalf("next tab content missing: %v", tt.Texts())
	}
}

// 关掉末尾的激活 tab → 激活项收缩到新的末尾。
func TestCloseTabActiveClamps(t *testing.T) {
	a := workApp("/a", "/b")
	a.closeTab(1)
	if len(a.tabs) != 1 || a.active != 0 || a.tabs[0].root != "/a" {
		t.Fatalf("tabs = %d, active = %d", len(a.tabs), a.active)
	}
}

// 会话快照：pick 态 tab 不入列，激活项换成过滤后下标；激活 pick tab 时为 -1。
func TestSessionStateFiltersPick(t *testing.T) {
	a := workApp("/a", "/b")
	a.tabs = append(a.tabs, a.newTabWorkspace()) // 尾部 pick tab
	a.setActive(2)                               // 激活的是 pick tab
	sess := a.sessionState()
	if len(sess.Tabs) != 2 || sess.Tabs[0].Root != "/a" || sess.Tabs[1].Root != "/b" || sess.Active != -1 {
		t.Fatalf("session = %+v, want [/a /b] active -1", sess)
	}
	a.setActive(1)
	if sess := a.sessionState(); sess.Active != 1 {
		t.Fatalf("session = %+v, want active 1", sess)
	}
}

// 会话恢复：roots 重建为干净的 work 态 tab（顺序保持、激活项对位）。
func TestRestoreApplication(t *testing.T) {
	a := restoreApplication(testSession(1, "/a", "/b", "/c"))
	if len(a.tabs) != 3 || a.active != 1 {
		t.Fatalf("tabs = %d, active = %d; want 3 tabs active 1", len(a.tabs), a.active)
	}
	for i, root := range []string{"/a", "/b", "/c"} {
		if a.tabs[i].mode != "work" || a.tabs[i].root != root {
			t.Fatalf("tab %d = %q (%q), want work %q", i, a.tabs[i].mode, a.tabs[i].root, root)
		}
	}
	// 激活项越界归 0；无会话落单个选择态 tab
	if a := restoreApplication(testSession(5, "/a")); a.active != 0 {
		t.Errorf("active = %d, want clamped 0", a.active)
	}
	if a := restoreApplication(nil); len(a.tabs) != 1 || a.tabs[0].mode != "pick" {
		t.Fatalf("restore(nil) = %d tabs, want 1 pick", len(a.tabs))
	}
}

// ＋ 按钮：无 pick tab 时新建并激活；已有 pick tab 时原地激活不堆叠。
func TestNewTabReusesPick(t *testing.T) {
	a := workApp("/a")
	a.newTab()
	if len(a.tabs) != 2 || a.tabs[1].mode != "pick" || a.active != 1 {
		t.Fatalf("after newTab: %d tabs, active %d; want 2 tabs active 1", len(a.tabs), a.active)
	}
	a.newTab()
	if len(a.tabs) != 2 || a.active != 1 {
		t.Fatalf("second newTab stacked: %d tabs, active %d; want reuse", len(a.tabs), a.active)
	}
}

// 新建 tab 的目录选择器继承最近所在的本地工作根；远程 tab 不参与继承
// （要先建连），没有可继承的目录回主目录。
func TestDirPickerInheritsLastLocalWorkRoot(t *testing.T) {
	a := workApp("/proj/a", "/proj/b")
	a.setActive(0) // 记录 /proj/a
	a.newTab()
	pick := a.activeTab()
	f := &fakeFS{home: "/home/u", dirs: map[string][]fsx.Entry{
		"/proj/a": {fdir("inner")},
		"/home/u": {fdir("home-dir")},
	}}
	pick.dirPick.fs = f
	pick.openDirPicker()
	if pick.dirPick.cur != "/proj/a" {
		t.Errorf("cur = %q, want inherited /proj/a", pick.dirPick.cur)
	}

	// 远程工作 tab 不参与继承：起点回主目录
	ra := &application{rev: ui.NewSignal(0), activeSig: ui.NewSignal(0)}
	remote := newWorkspace(ra)
	remote.post = nil
	remote.mode = "work"
	remote.root = "ssh://u@h/srv/proj"
	remote.remote = &fsx.Remote{User: "u", Host: "h"}
	ra.tabs = []*workspace{remote}
	ra.setActive(0)
	if ra.lastLocalWorkRoot() != "" {
		t.Errorf("lastLocalRoot = %q, want empty for remote tab", ra.lastLocalWorkRoot())
	}
	ra.newTab()
	rp := ra.activeTab()
	rp.dirPick.fs = &fakeFS{home: "/home/u"}
	rp.openDirPicker()
	if rp.dirPick.cur != "/home/u" {
		t.Errorf("cur = %q, want remote tab's picker to start at home", rp.dirPick.cur)
	}
}

// 左栏视图与右栏收起按 tab 运行态保存：切 tab 保留、互不影响；会话快照
// 不持久化这两项，重启恢复为默认（diff + 展开项目栏）。
func TestLeftViewAndRightCollapsedPerTabRuntime(t *testing.T) {
	a := workApp("/tmp/projA", "/tmp/projB")
	first, second := a.tabs[0], a.tabs[1]
	if first.leftView != leftViewDiff || first.rightCollapsed || second.leftView != leftViewDiff || second.rightCollapsed {
		t.Fatalf("initial runtime state: first=(%q,%v) second=(%q,%v), want defaults",
			first.leftView, first.rightCollapsed, second.leftView, second.rightCollapsed)
	}
	first.setLeftView(leftViewFiles)
	first.setRightCollapsed(true)
	if second.leftView != leftViewDiff || second.rightCollapsed {
		t.Fatalf("second tab affected by first tab toggle: (%q,%v)", second.leftView, second.rightCollapsed)
	}
	a.setActive(0)
	a.setActive(1)
	a.setActive(0)
	if first.leftView != leftViewFiles || !first.rightCollapsed {
		t.Fatalf("runtime state lost across tab switches: (%q,%v)", first.leftView, first.rightCollapsed)
	}
	sess := a.sessionState()
	restored := restoreApplication(&sess)
	if restored.tabs[0].leftView != leftViewDiff || restored.tabs[0].rightCollapsed {
		t.Fatalf("restored tab state = (%q,%v), want defaults (not persisted)",
			restored.tabs[0].leftView, restored.tabs[0].rightCollapsed)
	}
}

// 重排落点与 TabsBase.Reorder / ui.MoveItems 一致：to 是「放到该下标之前」，
// len(a.tabs) 为末尾。
func TestMoveTabBeforeTarget(t *testing.T) {
	a := workApp("/a", "/b", "/c", "/d")
	a.active, a.lastActive = 0, 0
	a.moveTab(0, 2) // /a 放到 /c 之前
	if got := rootsOf(a); !slices.Equal(got, []string{"/b", "/a", "/c", "/d"}) {
		t.Fatalf("move before = %v, want [/b /a /c /d]", got)
	}
	if a.active != 1 || a.tabs[a.active].root != "/a" || a.lastActive != 1 {
		t.Fatalf("active = %d last = %d, want both on /a at 1", a.active, a.lastActive)
	}
	a.moveTab(3, 0) // /d 放到 /b 之前
	if got := rootsOf(a); !slices.Equal(got, []string{"/d", "/b", "/a", "/c"}) {
		t.Fatalf("leftward move = %v, want [/d /b /a /c]", got)
	}
	a.moveTab(2, 4) // /a 放到末尾
	if got := rootsOf(a); !slices.Equal(got, []string{"/d", "/b", "/c", "/a"}) {
		t.Fatalf("move to end = %v, want [/d /b /c /a]", got)
	}
	if a.active != 3 || a.tabs[a.active].root != "/a" {
		t.Fatalf("active = %d root = %q, want /a at 3", a.active, a.tabs[a.active].root)
	}
}

// 重排只换顺序、不换身份：拖动激活 tab 时 active/lastActive 各自跟随
// 原来的 workspace。
func TestMoveTabKeepsDistinctSelections(t *testing.T) {
	a := workApp("/a", "/b", "/c")
	a.active, a.lastActive = 2, 0 // 正在 /c，上一个 /a
	a.moveTab(2, 0)               // /c 放到 /a 之前
	if a.active != 0 || a.tabs[a.active].root != "/c" {
		t.Fatalf("active = %d, want /c at 0", a.active)
	}
	if a.lastActive != 1 || a.tabs[a.lastActive].root != "/a" {
		t.Fatalf("lastActive = %d, want /a at 1", a.lastActive)
	}
}

// 会话按 tab 顺序保存名称/颜色；pick tab 仍不入列。
func TestSessionStateCarriesTabMeta(t *testing.T) {
	a := workApp("/a", "/b")
	a.tabs[0].tabMeta.name = "前端"
	a.tabs[0].tabMeta.color = tabColorRed
	a.tabs[1].tabMeta.color = tabColorBlue
	pick := a.newTabWorkspace()
	pick.tabMeta.name = "临时"
	a.tabs = append(a.tabs, pick)
	a.setActive(0)
	sess := a.sessionState()
	if len(sess.Tabs) != 2 {
		t.Fatalf("session tabs = %d, want 2", len(sess.Tabs))
	}
	if sess.Tabs[0] != (store.Tab{Root: "/a", Name: "前端", Color: tabColorRed}) {
		t.Fatalf("tabs[0] = %+v", sess.Tabs[0])
	}
	if sess.Tabs[1] != (store.Tab{Root: "/b", Color: tabColorBlue}) {
		t.Fatalf("tabs[1] = %+v", sess.Tabs[1])
	}
}

// 旧会话里的未知色键不阻断自动配色规则；none 与预设色保留。
func TestRestoreTabColorSanitizes(t *testing.T) {
	a := restoreApplication(&store.Session{
		Tabs: []store.Tab{
			{Root: "/a", Color: "neon"},
			{Root: "/b", Color: tabColorNone},
			{Root: "/c", Color: tabColorRed},
		},
		Active: 0,
	})
	if a.tabs[0].tabMeta.color != "" {
		t.Errorf("unknown color = %q, want dropped", a.tabs[0].tabMeta.color)
	}
	if a.tabs[1].tabMeta.color != tabColorNone || a.tabs[2].tabMeta.color != tabColorRed {
		t.Errorf("colors = %q/%q, want none/red", a.tabs[1].tabMeta.color, a.tabs[2].tabMeta.color)
	}
}

// 会话恢复回填名称/颜色，tabTitle 优先自定义名。
func TestRestoreTabMeta(t *testing.T) {
	a := restoreApplication(&store.Session{
		Tabs:   []store.Tab{{Root: "/tmp/projA", Name: "前端", Color: tabColorGreen}},
		Active: 0,
	})
	ws := a.tabs[0]
	if ws.tabTitle() != "前端" || ws.tabMeta.color != tabColorGreen {
		t.Fatalf("restored title %q color %q", ws.tabTitle(), ws.tabMeta.color)
	}
	ws.tabMeta.name = ""
	if ws.tabTitle() != "projA" {
		t.Fatalf("fallback title = %q, want projA", ws.tabTitle())
	}
}

func rootsOf(a *application) []string {
	roots := make([]string, len(a.tabs))
	for i, ws := range a.tabs {
		roots[i] = ws.root
	}
	return roots
}

// 关窗收尾：同步把会话落盘（macOS 关窗后激活要立刻恢复）、停掉各 tab 的
// 监听/连接，并清掉全局 app 防止无窗口时回调触碰已销毁窗口。
func TestCloseMainWindowPersistsAndShutsDown(t *testing.T) {
	dir := t.TempDir()
	a := restoreApplication(testSession(1, "/tmp/closeA", "/tmp/closeB"))
	a.tabs[0].tabMeta.name = "前端"
	a.userDir = dir
	old := app
	app = a
	defer func() { app = old }()
	closeMainWindow(a)
	if app != nil {
		t.Fatalf("app not cleared after close: %p", app)
	}
	for i, ws := range a.tabs {
		if !ws.closed {
			t.Errorf("tab %d not shut down", i)
		}
	}
	sess := store.LoadSession(dir)
	if sess == nil || len(sess.Tabs) != 2 || sess.Active != 1 ||
		sess.Tabs[0].Root != "/tmp/closeA" || sess.Tabs[0].Name != "前端" ||
		sess.Tabs[1].Root != "/tmp/closeB" {
		t.Fatalf("persisted session = %+v", sess)
	}
	// 激活重开走 newApplication：从磁盘恢复同样的 tab 顺序与激活项。
	restored := newApplication(dir)
	if len(restored.tabs) != 2 || restored.active != 1 ||
		restored.tabs[0].root != "/tmp/closeA" || restored.tabs[0].tabMeta.name != "前端" ||
		restored.tabs[1].root != "/tmp/closeB" {
		t.Fatalf("restored app tabs = %d active = %d, roots %v", len(restored.tabs), restored.active, rootsOf(restored))
	}
}

// 生命周期决策（main.go appLifecycle）：非 macOS 关最后窗口退出；macOS
// 保持进程；无可见窗口激活时已有隐藏窗口则聚焦，否则重建主窗口；二次启动
// 只聚焦已有窗口。
func TestAppLifecycleDecisions(t *testing.T) {
	type counts struct{ quit, focus, open int }
	scenario := func(goos string, hasWindow bool) (*appLifecycle, *counts) {
		c := &counts{}
		return &appLifecycle{
			goos:      goos,
			hasWindow: func() bool { return hasWindow },
			focus:     func() { c.focus++ },
			open:      func() { c.open++ },
			quit:      func() { c.quit++ },
		}, c
	}
	// OnWindowAllClosed：darwin 不退出，其余平台退出一次。
	lc, c := scenario("linux", false)
	lc.onWindowAllClosed()
	if c.quit != 1 {
		t.Errorf("linux all-closed quit = %d, want 1", c.quit)
	}
	lc, c = scenario("darwin", false)
	lc.onWindowAllClosed()
	if c.quit != 0 {
		t.Errorf("darwin all-closed quit = %d, want 0", c.quit)
	}
	// OnActivate：有可见窗口时不动作；无可见窗口且有窗口只聚焦，无窗口才新建。
	for _, tc := range []struct {
		name      string
		visible   bool
		hasWindow bool
		focus     int
		open      int
	}{
		{"visible", true, true, 0, 0},
		{"hidden-window", false, true, 1, 0},
		{"no-window", false, false, 0, 1},
	} {
		lc, c := scenario("darwin", tc.hasWindow)
		lc.onActivate(tc.visible)
		if c.focus != tc.focus || c.open != tc.open {
			t.Errorf("%s: focus=%d open=%d, want focus=%d open=%d", tc.name, c.focus, c.open, tc.focus, tc.open)
		}
	}
	// OnSecondInstance：有窗口时聚焦，无窗口时不抢建。
	lc, c = scenario("darwin", true)
	lc.onSecondInstance()
	if c.focus != 1 || c.open != 0 {
		t.Errorf("second instance with window: focus=%d open=%d", c.focus, c.open)
	}
	lc, c = scenario("darwin", false)
	lc.onSecondInstance()
	if c.focus != 0 || c.open != 0 {
		t.Errorf("second instance without window: focus=%d open=%d", c.focus, c.open)
	}
}
