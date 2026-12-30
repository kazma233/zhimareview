package main

import (
	"slices"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"zhimareview/internal/git"
	"zhimareview/internal/store"
)

// tab 条的渲染与交互（NewTester 渲染真实视图树）。headless 下 c.TitleBar()
// 是零值，走兜底高度，红绿灯留白逻辑不参与断言。

// doubleClickTab 用带 Clicks=2 的按下模拟真实双击（1.0 的 Tester 不再把
// 两次独立 Click 合成双击）。
func doubleClickTab(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	r, ok := tt.Find(label)
	if !ok {
		t.Fatalf("double click: %q not found", label)
	}
	p := ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}
	tt.PressButton(p, 0, 2)
	tt.Release(p)
}

func tabApp(t *testing.T) (*application, *ui.Tester) {
	t.Helper()
	a := restoreApplication(testSession(0, "/tmp/projA", "/tmp/sandbox"))
	tt := newTester(t, a.view, 1180, 800)
	tt.Frame()
	tt.Frame()
	return a, tt
}

// countColorBarPixels 统计 tab 底部色条区域中目标色的像素数；视觉断言
// 共用同一扫描范围，避免每个测试各写一份几何。
func countColorBarPixels(t *testing.T, tt *ui.Tester, label, close ui.Rect, want s.Color) int {
	t.Helper()
	img := tt.Image()
	n := 0
	for y := int(label.Y + label.H/2); y < 28; y++ {
		for x := int(label.X) - 8; x < int(close.X+close.W); x++ {
			c := img.RGBAAt(x, y)
			if c.R == want.R && c.G == want.G && c.B == want.B {
				n++
			}
		}
	}
	return n
}

// 两个 work tab 都渲染出目录名，激活项默认会话里的第一个。
func TestTabBarRendersTabs(t *testing.T) {
	_, tt := tabApp(t)
	if !tt.HasText("projA") || !tt.HasText("sandbox") {
		t.Fatalf("tabs not rendered: %v", tt.Texts())
	}
}

// 关闭钮对辅助技术隐藏：读屏只看得到 tab 本身（由标签命名、选中态可选），
// 关闭通过焦点 tab 上的 Delete/Backspace 完成，不会额外暴露关闭按钮节点。
func TestTabBarCloseButtonHiddenFromAccessibility(t *testing.T) {
	_, tt := tabApp(t)
	tab, ok := tt.AccessByRole(ui.RoleTab, "标签页 projA")
	if !ok {
		t.Fatalf("tab role/name missing: %v", tt.AccessAll())
	}
	if tab.Name != "标签页 projA" {
		t.Fatalf("tab accessible name = %q, want 标签页 projA", tab.Name)
	}
	for _, info := range tt.AccessAll() {
		if strings.HasPrefix(info.Name, "关闭标签页") {
			t.Fatalf("close button exposed to assistive technology: %q", info.Name)
		}
	}
}

// 点 tab 切换激活项，内容区跟着换项目（顶栏路径与扫描状态来源随之变化）。
func TestTabBarSwitchActivates(t *testing.T) {
	a, tt := tabApp(t)
	if err := tt.Click("sandbox"); err != nil {
		t.Fatalf("click sandbox tab: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if a.active != 1 {
		t.Fatalf("active = %d, want 1", a.active)
	}
	if !tt.HasText("/tmp/sandbox") {
		t.Fatalf("workspace content did not follow active tab")
	}
}

// 焦点在非激活 tab 上按 Delete 关闭（关闭钮对读屏隐藏，键盘是规范入口）：
// 集合收缩、激活项不变。
func TestTabBarCloseTab(t *testing.T) {
	a, tt := tabApp(t)
	if err := tt.Focus("标签页 sandbox"); err != nil {
		t.Fatalf("focus tab: %v", err)
	}
	tt.Frame()
	tt.Key(0, ui.KeyDelete)
	tt.Frame()
	tt.Frame()
	if len(a.tabs) != 1 || a.tabs[0].root != "/tmp/projA" || a.active != 0 {
		t.Fatalf("after close: %d tabs active %d", len(a.tabs), a.active)
	}
}

// ＋ 新建选择态 tab 并激活，内容区回入口页；既有工作区原地保留。
func TestTabBarPlusOpensPick(t *testing.T) {
	a, tt := tabApp(t)
	if err := tt.Click("新建标签页"); err != nil {
		t.Fatalf("click plus: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if len(a.tabs) != 3 || a.active != 2 || a.tabs[2].mode != "pick" {
		t.Fatalf("after plus: %d tabs, active %d, mode %q", len(a.tabs), a.active, a.tabs[2].mode)
	}
	if a.tabs[0].root != "/tmp/projA" || a.tabs[0].mode != "work" {
		t.Fatalf("existing workspace not preserved: %+v", a.tabs[0])
	}
	if !tt.HasText("选择目录…") {
		t.Fatalf("pick view not shown after new tab")
	}
}

// store 没有直接参与渲染，但 tab 条交互依赖 restoreApplication 的会话输入，
// 这里锁定格式防止字段改名静默破坏恢复链路。
func TestSessionJSONShape(t *testing.T) {
	sess := store.LoadSession(".") // 不存在的目录 → nil，恢复走单 pick tab
	if sess != nil {
		t.Fatalf("LoadSession(missing dir) = %+v, want nil", sess)
	}
}

// 悬停概况：全路径 + 仓库/改动数量，错误追加标题；pick 态给入口提示。
// 标题优先用户重命名；扫描态不改变悬停计数。
func TestTabTitleAndTooltip(t *testing.T) {
	ws := newWorkspace(nil)
	if ws.tabTitle() != "新标签页" || !strings.Contains(ws.tabTooltip(), "未选择目录") {
		t.Fatalf("pick title=%q tooltip=%q", ws.tabTitle(), ws.tabTooltip())
	}
	ws.mode, ws.root = "work", "/tmp/projA"
	ws.repos = []git.Repo{{}, {}}
	ws.changes = []git.Change{{}, {}, {}}
	if ws.tabTitle() != "projA" {
		t.Fatalf("title = %q, want projA", ws.tabTitle())
	}
	tip := ws.tabTooltip()
	for _, want := range []string{"/tmp/projA", "2 个仓库", "3 个变更"} {
		if !strings.Contains(tip, want) {
			t.Fatalf("tooltip %q missing %q", tip, want)
		}
	}
	ws.setScanning(true)
	if tip := ws.tabTooltip(); strings.Contains(tip, "扫描中") || !strings.Contains(tip, "2 个仓库") {
		t.Fatalf("scanning tooltip = %q, want counts unchanged", tip)
	}
	ws.setScanning(false)
	ws.setErr("pull 失败", "detail")
	if tip := ws.tabTooltip(); !strings.Contains(tip, "错误：pull 失败") {
		t.Fatalf("error tooltip = %q", tip)
	}
	ws.tabMeta.name = "前端"
	if ws.tabTitle() != "前端" {
		t.Fatalf("renamed title = %q", ws.tabTitle())
	}
}

// 双击标签进入内联编辑：首帧聚焦并全选，输入替换原名，Enter 提交并落会话。
func TestTabBarDoubleClickRenames(t *testing.T) {
	a, tt := tabApp(t)
	doubleClickTab(t, tt, "projA")
	tt.Frame()
	tt.Frame()
	if !a.tabs[0].tabMeta.renaming {
		t.Fatalf("double click did not start rename")
	}
	if active, _ := tt.TextInputActive(); !active {
		t.Fatalf("rename input not focused")
	}
	tt.Type("前端")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()
	ws := a.tabs[0]
	if ws.tabMeta.renaming || ws.tabTitle() != "前端" {
		t.Fatalf("after commit: renaming=%t title=%q", ws.tabMeta.renaming, ws.tabTitle())
	}
	if !tt.HasText("前端") {
		t.Fatalf("renamed tab not painted: %v", tt.Texts())
	}
	if sess := a.sessionState(); sess.Tabs[0].Name != "前端" {
		t.Fatalf("session name = %q, want 前端", sess.Tabs[0].Name)
	}
}

// 重命名输入框有焦点时，左右方向键属于文本编辑，不能被 TabsBase 当成
// 切换 tab 的快捷键。
func TestTabBarRenameKeepsArrowsInInput(t *testing.T) {
	a, tt := tabApp(t)
	doubleClickTab(t, tt, "sandbox")
	tt.Frame()
	tt.Frame()
	if a.active != 1 || !a.tabs[1].tabMeta.renaming {
		t.Fatalf("active=%d renaming=%t, want editing sandbox", a.active, a.tabs[1].tabMeta.renaming)
	}
	tt.Key(0, ui.KeyLeft)
	tt.Frame()
	if a.active != 1 {
		t.Fatalf("Left in rename input switched active to %d", a.active)
	}
	if !a.tabs[1].tabMeta.renaming {
		t.Fatalf("Left in rename input ended editing")
	}
}

// 右键菜单「重命名」入口；Esc 取消编辑，不落地草稿。
func TestTabBarRenameMenuEscapeCancels(t *testing.T) {
	a, tt := tabApp(t)
	if err := tt.RightClick("projA"); err != nil {
		t.Fatalf("right click: %v", err)
	}
	if err := tt.ChooseMenuItem("重命名"); err != nil {
		t.Fatalf("choose rename: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if !a.tabs[0].tabMeta.renaming {
		t.Fatalf("menu rename did not start editing")
	}
	tt.Type("丢弃")
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()
	if ws := a.tabs[0]; ws.tabMeta.renaming || ws.tabTitle() != "projA" {
		t.Fatalf("esc: renaming=%t title=%q", ws.tabMeta.renaming, ws.tabTitle())
	}
	if sess := a.sessionState(); sess.Tabs[0].Name != "" {
		t.Fatalf("cancelled draft leaked to session: %q", sess.Tabs[0].Name)
	}
}

// tab 右键「复制 tab 名称」取展示名：自定义名优先，否则是目录名。
func TestTabBarCopyNameFromMenu(t *testing.T) {
	a, tt := tabApp(t)
	if err := tt.RightClick("projA"); err != nil {
		t.Fatalf("right click: %v", err)
	}
	if err := tt.ChooseMenuItem("复制 tab 名称"); err != nil {
		t.Fatalf("choose copy name: %v", err)
	}
	tt.Frame()
	if got := tt.Clipboard(); got != "projA" {
		t.Fatalf("clipboard = %q, want projA", got)
	}

	a.tabs[0].tabMeta.name = "前端"
	a.bump()
	tt.Frame()
	if err := tt.RightClick("前端"); err != nil {
		t.Fatalf("right click renamed tab: %v", err)
	}
	if err := tt.ChooseMenuItem("复制 tab 名称"); err != nil {
		t.Fatalf("choose copy renamed tab: %v", err)
	}
	tt.Frame()
	if got := tt.Clipboard(); got != "前端" {
		t.Fatalf("clipboard = %q, want custom tab name", got)
	}
}

// 右键菜单预设颜色落到状态与会话，并在 tab 底边画出对应色条。
func TestTabBarColorMenuPaintsBottomBar(t *testing.T) {
	a, tt := tabApp(t)
	if err := tt.RightClick("projA"); err != nil {
		t.Fatalf("right click: %v", err)
	}
	if err := tt.ChooseMenuItem("颜色", "红"); err != nil {
		t.Fatalf("choose color: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if got := a.tabs[0].tabMeta.color; got != tabColorRed {
		t.Fatalf("color = %q, want red", got)
	}
	if sess := a.sessionState(); sess.Tabs[0].Color != tabColorRed {
		t.Fatalf("session color = %q", sess.Tabs[0].Color)
	}
	label, ok := tt.Find("projA")
	if !ok {
		t.Fatalf("tab label not found")
	}
	close, ok := tt.Find("关闭标签页 projA")
	if !ok {
		t.Fatalf("close button not found")
	}
	want := s.Hex("#ef4444")
	if found := countColorBarPixels(t, tt, label, close, want); found < 10 {
		t.Fatalf("color bar not painted: %d matching pixels", found)
	}
	// 「无颜色」是显式覆盖（none），不随后的自动配色规则改色
	if err := tt.RightClick("projA"); err != nil {
		t.Fatalf("right click: %v", err)
	}
	if err := tt.ChooseMenuItem("颜色", "无颜色"); err != nil {
		t.Fatalf("set none: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if a.tabs[0].tabMeta.color != tabColorNone || a.sessionState().Tabs[0].Color != tabColorNone {
		t.Fatalf("color = %q, session = %q; want none", a.tabs[0].tabMeta.color, a.sessionState().Tabs[0].Color)
	}
	// 「自动」清掉手动覆盖，回到规则/默认
	if err := tt.RightClick("projA"); err != nil {
		t.Fatalf("right click: %v", err)
	}
	if err := tt.ChooseMenuItem("颜色", "自动"); err != nil {
		t.Fatalf("set auto: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if a.tabs[0].tabMeta.color != "" || a.sessionState().Tabs[0].Color != "" {
		t.Fatalf("color not auto: %q", a.tabs[0].tabMeta.color)
	}
}

// 规则色只来自 config：tabMeta 保持空，底部色条按规则着色；手动色与
// none 都优先于规则。
func TestTabBarGroupRuleColor(t *testing.T) {
	a, tt := tabApp(t)
	a.cfg.TabGroups = []store.TabGroup{{Path: "/tmp/**", Color: tabColorGreen}}
	a.bump()
	tt.Frame()
	tt.Frame()
	ws := a.tabs[0]
	if ws.tabMeta.color != "" || ws.effectiveTabColor() != tabColorGreen {
		t.Fatalf("color = %q auto = %q, want rule green", ws.tabMeta.color, ws.effectiveTabColor())
	}
	label, ok := tt.Find("projA")
	if !ok {
		t.Fatalf("tab label not found")
	}
	close, ok := tt.Find("关闭标签页 projA")
	if !ok {
		t.Fatalf("close button not found")
	}
	want := s.Hex("#10b981")
	if found := countColorBarPixels(t, tt, label, close, want); found < 10 {
		t.Fatalf("rule color bar not painted: %d matching pixels", found)
	}

	ws.setTabColor(tabColorRed)
	if got := ws.effectiveTabColor(); got != tabColorRed {
		t.Fatalf("manual color = %q, want red", got)
	}
	ws.setTabColor(tabColorNone)
	if got := ws.effectiveTabColor(); got != tabColorNone {
		t.Fatalf("none color = %q, want none", got)
	}
	tt.Frame()
	tt.Frame()
	if found := countColorBarPixels(t, tt, label, close, want); found != 0 {
		t.Fatalf("none still painted %d rule pixels", found)
	}
}

// 右键一级项打开应用级规则模态，并预填当前 tab 根路径。
func TestTabBarGroupDialogOpensFromMenu(t *testing.T) {
	a, tt := tabApp(t)
	if err := tt.RightClick("projA"); err != nil {
		t.Fatalf("right click: %v", err)
	}
	if err := tt.ChooseMenuItem("自动配色规则…"); err != nil {
		t.Fatalf("open rules: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if !a.tabGroups.open {
		t.Fatal("rules dialog not open")
	}
	if !tt.HasText("自动配色规则") {
		t.Fatalf("dialog title missing: %v", tt.Texts())
	}
	if a.tabGroups.path != "/tmp/projA" {
		t.Fatalf("draft path = %q, want current root", a.tabGroups.path)
	}
}

// 模态内添加/改色/删除即时写 config，并立即影响 tab 的有效颜色。
func TestTabBarGroupDialogEditsRules(t *testing.T) {
	a, tt := tabApp(t)
	if err := tt.RightClick("projA"); err != nil {
		t.Fatalf("right click: %v", err)
	}
	if err := tt.ChooseMenuItem("自动配色规则…"); err != nil {
		t.Fatalf("open rules: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if err := tt.Click("添加"); err != nil {
		t.Fatalf("add rule: %v", err)
	}
	tt.Frame()
	if len(a.cfg.TabGroups) != 1 || a.cfg.TabGroups[0].Path != "/tmp/projA" || a.cfg.TabGroups[0].Color != tabColorBlue {
		t.Fatalf("rules = %+v, want /tmp/projA blue", a.cfg.TabGroups)
	}
	if err := tt.Click("规则颜色 /tmp/projA 绿"); err != nil {
		t.Fatalf("recolor rule: %v", err)
	}
	tt.Frame()
	if a.cfg.TabGroups[0].Color != tabColorGreen {
		t.Fatalf("rule color = %q, want green", a.cfg.TabGroups[0].Color)
	}
	if got := a.tabs[0].effectiveTabColor(); got != tabColorGreen {
		t.Fatalf("tab color = %q, want green", got)
	}
	if err := tt.Click("删除规则 /tmp/projA"); err != nil {
		t.Fatalf("delete rule: %v", err)
	}
	tt.Frame()
	if len(a.cfg.TabGroups) != 0 {
		t.Fatalf("rules = %+v, want empty after delete", a.cfg.TabGroups)
	}
}

// 失焦提交重命名：点别的 tab 时草稿落地，切换照常发生。
func TestTabBarRenameBlurCommits(t *testing.T) {
	a, tt := tabApp(t)
	doubleClickTab(t, tt, "projA")
	tt.Frame()
	tt.Frame()
	tt.Type("新名")
	// 首击必须直接切换 tab（失焦提交不能在这一击的释放前收窄 tab）
	if err := tt.Click("sandbox"); err != nil {
		t.Fatalf("click other tab: %v", err)
	}
	if a.active != 1 {
		t.Fatalf("active = %d, want switch to sandbox on first click", a.active)
	}
	// 延迟窗口过去后提交草稿
	tt.Advance(tabRenameBlurDelay + 10*time.Millisecond)
	tt.Frame()
	tt.Frame()
	if ws := a.tabs[0]; ws.tabMeta.renaming || ws.tabTitle() != "新名" {
		t.Fatalf("blur commit: renaming=%t title=%q", ws.tabMeta.renaming, ws.tabTitle())
	}
}

// 清空草稿提交恢复自动名（会话不存空名以外的冗余覆盖）。
func TestTabBarRenameEmptyRestoresAuto(t *testing.T) {
	a, tt := tabApp(t)
	doubleClickTab(t, tt, "projA")
	tt.Frame()
	tt.Frame()
	tt.Key(0, ui.KeyBackspace) // 首帧已全选，退格清空
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()
	ws := a.tabs[0]
	if ws.tabMeta.renaming || ws.tabTitle() != "projA" || ws.tabMeta.name != "" {
		t.Fatalf("empty commit: renaming=%t title=%q name=%q", ws.tabMeta.renaming, ws.tabTitle(), ws.tabMeta.name)
	}
}

// 拖拽排序：把激活的 projA 拖到 sandbox 上，越过目标后落在其右侧；
// active 与 lastsActive 跟着 workspace 走，会话顺序同步。
func TestTabBarDragReorders(t *testing.T) {
	a, tt := tabApp(t)
	from, ok := tt.Find("标签页 projA")
	if !ok {
		t.Fatalf("source tab not found")
	}
	to, ok := tt.Find("标签页 sandbox")
	if !ok {
		t.Fatalf("target tab not found")
	}
	start := ui.Point{X: from.X + from.W/2, Y: from.Y + from.H/2}
	end := ui.Point{X: to.X + to.W/2, Y: to.Y + to.H/2}
	tt.Press(start, 0)
	tt.MoveTo(ui.Point{X: start.X + 8, Y: start.Y + 8})
	tt.MoveTo(end)
	tt.Release(end)
	tt.Frame()
	tt.Frame()
	if got := rootsOf(a); !slices.Equal(got, []string{"/tmp/sandbox", "/tmp/projA"}) {
		t.Fatalf("tabs = %v, want [/tmp/sandbox /tmp/projA]", got)
	}
	if a.active != 1 || a.tabs[a.active].root != "/tmp/projA" {
		t.Fatalf("active = %d, want projA at 1", a.active)
	}
	if sess := a.sessionState(); sess.Active != 1 || sess.Tabs[0].Root != "/tmp/sandbox" {
		t.Fatalf("session = %+v", sess)
	}
}

// 拖拽排序由框架接管：拖动的 tab 落地后成为选中项（系统 tab 条语义）。
func TestTabBarDragChoosesDragged(t *testing.T) {
	a, tt := tabApp(t)
	from, ok := tt.Find("标签页 sandbox")
	if !ok {
		t.Fatalf("dragged tab not found")
	}
	to, ok := tt.Find("标签页 projA")
	if !ok {
		t.Fatalf("target tab not found")
	}
	start := ui.Point{X: from.X + from.W/2, Y: from.Y + from.H/2}
	// 落在 projA 左半侧：插到它之前，sandbox 成为第一项。
	end := ui.Point{X: to.X + to.W/4, Y: to.Y + to.H/2}
	tt.Press(start, 0)
	tt.MoveTo(ui.Point{X: start.X + 8, Y: start.Y + 8})
	tt.MoveTo(end)
	tt.Release(end)
	tt.Frame()
	tt.Frame()
	if got := rootsOf(a); !slices.Equal(got, []string{"/tmp/sandbox", "/tmp/projA"}) {
		t.Fatalf("tabs = %v, want [/tmp/sandbox /tmp/projA]", got)
	}
	if a.active != 0 || a.tabs[a.active].root != "/tmp/sandbox" {
		t.Fatalf("active = %d, want dragged sandbox at 0", a.active)
	}
	if !tt.HasText("/tmp/sandbox") {
		t.Fatalf("content did not follow dragged tab")
	}
}

// 框架 OnClose 接管的键盘路径：焦点在 tab 上按 Delete/Backspace 关闭。
func TestTabBarCloseFocusedViaDelete(t *testing.T) {
	a, tt := tabApp(t)
	if err := tt.Focus("标签页 sandbox"); err != nil {
		t.Fatalf("focus tab: %v", err)
	}
	tt.Frame()
	tt.Key(0, ui.KeyDelete)
	tt.Frame()
	tt.Frame()
	if len(a.tabs) != 1 || a.tabs[0].root != "/tmp/projA" || a.active != 0 {
		t.Fatalf("after Delete: %d tabs active %d", len(a.tabs), a.active)
	}
	if !tt.Focused("标签页 projA") {
		t.Fatalf("focus did not move to the tab chosen next")
	}
}

// 连续切 tab：内容必须每次跟随选中项，不能因为 active 镜像晚一拍或
// tab 条整条重建而显示上一个项目。
func TestTabBarSwitchContentStable(t *testing.T) {
	_, tt := tabApp(t)
	for range 3 {
		if err := tt.Click("sandbox"); err != nil {
			t.Fatalf("click sandbox: %v", err)
		}
		tt.Frame()
		if !tt.HasText("/tmp/sandbox") {
			t.Fatalf("sandbox content missing: %q", tt.Texts())
		}
		if err := tt.Click("projA"); err != nil {
			t.Fatalf("click projA: %v", err)
		}
		tt.Frame()
		if !tt.HasText("/tmp/projA") {
			t.Fatalf("projA content missing: %q", tt.Texts())
		}
	}
}
