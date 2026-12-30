package main

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// 标题栏高度由窗口选项统一请求（三平台同为 32），Linux 不再跟随 GTK 主题。
func TestWindowRequestsUnifiedTitleBarHeight(t *testing.T) {
	opts := appWindowOptions()
	if opts.TitleBarStyle != mygo.TitleBarHidden || opts.TitleBarHeight != 32 {
		t.Fatalf("title bar opts = style %v height %d, want TitleBarHidden height 32",
			opts.TitleBarStyle, opts.TitleBarHeight)
	}
}

// 标题栏区布局回归：模拟 TitleBarHidden 下系统上报的控件占位
// （统一请求 32 高、红绿灯右缘 ~80、控件垂直居中于该带），断言
// tab 条与控件对齐、内容区层次与留白——防「tab 低于红绿灯」「tab 压灯」
// 类真机问题复发。
func TestTabBarLayoutWithNativeTitleBar(t *testing.T) {
	a := restoreApplication(testSession(0, "/tmp/projA", "/tmp/sandbox"))
	tt := newTester(t, a.view, 930, 600)
	tt.SetTitleBar(ui.TitleBar{Height: 32, Left: 80, Bottom: 32})
	tt.Frame()
	tt.Frame()

	const barH = float32(32) // 行高跟 bar.Height（对齐系统控件），兜底不触发

	// 内容区从 tab 条之下开始：顶栏路径的 Y 不得侵入标题栏区
	r, ok := tt.Find("/tmp/projA")
	if !ok {
		t.Fatalf("topbar path not found")
	}
	if r.Y < barH-1 {
		t.Fatalf("topbar Y = %.1f, want >= %.0f (below tab bar)", r.Y, barH)
	}

	// tab 不紧贴红绿灯：起点越过系统占位再留一道间隙
	tab, ok := tt.Find("projA")
	if !ok {
		t.Fatalf("tab label not found")
	}
	if tab.X < 80+tabGap {
		t.Fatalf("tab X = %.1f, want >= %.0f (traffic lights + gap)", tab.X, 80+tabGap)
	}
	// tab 与红绿灯垂直居中对齐：灯中心在带高一半，tab 行内居中应一致
	if center := tab.Y + tab.H/2; center < barH/2-1 || center > barH/2+1 {
		t.Fatalf("tab center Y = %.1f, want ~%.1f (aligned with traffic lights)", center, barH/2)
	}
	plus, ok := tt.Find("新建标签页")
	if !ok {
		t.Fatalf("plus button not found")
	}
	if plus.X <= tab.X {
		t.Fatalf("plus X = %.1f not after tab X = %.1f", plus.X, tab.X)
	}
	// ＋ 保持在窗口宽度之内（tab 多时也不许被挤出条外）
	if plus.X+plus.W > 930 {
		t.Fatalf("plus right edge %.1f overflows window 930", plus.X+plus.W)
	}
}

// 标题栏高度变化时右侧控制组（箭头/＋）与 tab 内关闭钮按比例缩放，
// 避免标题栏垫高而按钮保持固定尺寸显得偏小。
func TestTabBarControlsScaleWithTitleBar(t *testing.T) {
	a := restoreApplication(testSession(0, "/tmp/projA", "/tmp/sandbox"))
	tt := newTester(t, a.view, 930, 600)
	for _, barH := range []float32{32, 46} {
		tt.SetTitleBar(ui.TitleBar{Height: barH, Left: 80, Bottom: barH})
		tt.Frame()
		tt.Frame()
		k := barH / float32(tabBarH)
		wantW, wantH := 16*k, 20*k
		// 标签未溢出：滚动箭头整对隐去（Hidden 保留占位），只验证 ＋ 缩放
		for _, label := range []string{"向左滚动标签页", "向右滚动标签页"} {
			if _, ok := tt.Find(label); ok {
				t.Fatalf("barH=%.0f: %s shown when tabs fit", barH, label)
			}
		}
		r, ok := tt.Find("新建标签页")
		if !ok {
			t.Fatalf("barH=%.0f: 新建标签页 not found; texts=%q", barH, tt.Texts())
		}
		if abs32(r.W-wantW) > 0.5 || abs32(r.H-wantH) > 0.5 {
			t.Fatalf("barH=%.0f: 新建标签页 size = %.1fx%.1f, want %.1fx%.1f",
				barH, r.W, r.H, wantW, wantH)
		}
		if center := r.Y + r.H/2; abs32(center-barH/2) > 1 {
			t.Fatalf("barH=%.0f: 新建标签页 center Y = %.1f, want ~%.1f", barH, center, barH/2)
		}
		closeRect, ok := tt.Find("关闭标签页 projA")
		if !ok {
			t.Fatalf("barH=%.0f: close button not found; texts=%q", barH, tt.Texts())
		}
		wantClose := 20 * k
		if abs32(closeRect.W-wantClose) > 0.5 || abs32(closeRect.H-wantClose) > 0.5 {
			t.Fatalf("barH=%.0f: close button size = %.1fx%.1f, want %.1fx%.1f",
				barH, closeRect.W, closeRect.H, wantClose, wantClose)
		}
	}
}

// 双击进入重命名后输入框宽度要与原 tab 等宽，后续 tab 不得被横推（含
// 未读错误红点常驻槽与 20×20 关闭钮）；有/无未读错误都不跳。
func TestTabBarRenameKeepsNeighborTabStable(t *testing.T) {
	for _, withErr := range []bool{false, true} {
		t.Run(fmt.Sprintf("unread-error=%v", withErr), func(t *testing.T) {
			a, tt := tabApp(t)
			if withErr {
				ws := a.tabs[0]
				ws.err = &errInfo{title: "x", body: "y", id: "12345678"}
				ws.errSeen = false
				ws.bumpErr()
				tt.Frame()
				tt.Frame()
			}
			before, ok := tt.Find("sandbox")
			if !ok {
				t.Fatalf("neighbor tab missing: %q", tt.Texts())
			}
			doubleClickTab(t, tt, "projA")
			tt.Frame()
			tt.Frame()
			if !a.tabs[0].tabMeta.renaming {
				t.Fatal("rename did not start")
			}
			after, ok := tt.Find("sandbox")
			if !ok {
				t.Fatalf("neighbor tab missing during rename: %q", tt.Texts())
			}
			if abs32(before.X-after.X) > 0.5 {
				t.Fatalf("neighbor tab shifted on rename: %.1f -> %.1f", before.X, after.X)
			}
		})
	}
}

// 未溢出时滚动箭头槽位仍占位：溢出状态切换时滚动区宽度不跳。
func TestTabBarArrowSlotsKeepLayoutStable(t *testing.T) {
	tabScrollBounds := func(tt *ui.Tester) ui.Rect {
		for _, info := range tt.AccessAll() {
			if info.Role == ui.RoleTabList && info.Bounds.Y < 40 && info.Bounds.H <= 32 {
				return info.Bounds
			}
		}
		t.Fatalf("tab scroll viewport missing: %v", tt.AccessAll())
		return ui.Rect{}
	}
	a := restoreApplication(testSession(0, "/tmp/projA", "/tmp/sandbox"))
	tt := newTester(t, a.view, 930, 600)
	tt.SetTitleBar(ui.TitleBar{Height: 32, Left: 80, Bottom: 32})
	tt.Frame()
	tt.Frame()
	before := tabScrollBounds(tt)
	if _, ok := tt.Find("向左滚动标签页"); ok {
		t.Fatal("overflow arrow should not be exposed when tabs fit")
	}
	for i := 0; i < 20; i++ {
		ws := a.newTabWorkspace()
		ws.root = fmt.Sprintf("/tmp/overflow-%02d", i)
		ws.setMode("work")
		a.tabs = append(a.tabs, ws)
	}
	a.bump()
	tt.Frame()
	tt.Frame()
	tt.Frame()
	if _, ok := tt.Find("向左滚动标签页"); !ok {
		t.Fatal("overflow arrow missing after tabs overflow")
	}
	after := tabScrollBounds(tt)
	if abs32(before.W-after.W) > 0.5 || abs32(before.X-after.X) > 0.5 {
		t.Fatalf("tab scroll viewport shifted when arrows appeared: before=%+v after=%+v", before, after)
	}
}

// tab 多到超出窗口宽度：滚动区收纳内容，＋ 固定在右端不被挤出窗口。
// 根目录唯一（/tmp/projects 的 N 个子目录），避免误配「标签页 X」精确名。
func TestTabBarOverflowScrolls(t *testing.T) {
	var roots []string
	for i := 0; i < 20; i++ {
		roots = append(roots, fmt.Sprintf("/tmp/scrollcase-%02d", i))
	}
	a := restoreApplication(testSession(0, roots...))
	tt := newTester(t, a.view, 930, 600)
	tt.SetTitleBar(ui.TitleBar{Height: 32, Left: 80, Bottom: 32})
	tt.Frame()
	tt.Frame()

	plus, ok := tt.Find("新建标签页")
	if !ok {
		t.Fatalf("plus button not found")
	}
	if plus.X+plus.W > 930 {
		t.Fatalf("plus right edge %.1f overflows window 930 with 20 tabs", plus.X+plus.W)
	}
	// 滚动偏移为 0：首个 tab 仍在视口起点附近（红绿灯留白 + 左箭头之后）
	first, ok := tt.Find("scrollcase-00")
	if !ok {
		t.Fatalf("first tab not found; texts=%q", tt.Texts())
	}
	if first.X > 200 {
		t.Fatalf("first tab X = %.1f, want near the left edge", first.X)
	}
	// 溢出时左右箭头在场
	for _, s := range []string{"向左滚动标签页", "向右滚动标签页"} {
		if _, ok := tt.Find(s); !ok {
			t.Fatalf("%s not shown on overflow", s)
		}
	}
}

// panic 回归（实抓）：多 tab 下渲染中途点 ×，同帧 range 循环按旧长度迭代
// 截短后的切片会越界；修复后点击只入队、tabBar 渲染完统一 flush。
func TestTabBarCloseMidFrameNoPanic(t *testing.T) {
	var roots []string
	for i := 0; i < 12; i++ {
		roots = append(roots, fmt.Sprintf("/tmp/closecase-%02d", i))
	}
	a := restoreApplication(testSession(5, roots...))
	tt := newTester(t, a.view, 930, 600)
	tt.SetTitleBar(ui.TitleBar{Height: 32, Left: 80, Bottom: 32})
	tt.Frame()
	tt.Frame()

	if err := tt.Focus("标签页 closecase-05"); err != nil {
		t.Fatalf("focus tab: %v", err)
	}
	tt.Frame()
	tt.Key(0, ui.KeyDelete)
	tt.Frame()
	tt.Frame()

	if len(a.tabs) != 11 {
		t.Fatalf("tabs = %d, want 11", len(a.tabs))
	}
	for _, ws := range a.tabs {
		if ws.root == "/tmp/closecase-05" {
			t.Fatalf("closecase-05 still present")
		}
	}
	if a.active < 0 || a.active >= len(a.tabs) {
		t.Fatalf("active %d out of range after close", a.active)
	}
}

// 箭头点击经 ScrollState.ScrollTo 平滑滚动：左右箭头仍与 TrackScroll 绑定
// 的偏移一致，慢滚动期间状态可读，滚过后左箭头可用。
func TestTabBarArrowScrolls(t *testing.T) {
	var roots []string
	for i := 0; i < 20; i++ {
		roots = append(roots, fmt.Sprintf("/tmp/arrowscroll-%02d", i))
	}
	a := restoreApplication(testSession(0, roots...))
	tt := newTester(t, a.view, 930, 600)
	tt.SetTitleBar(ui.TitleBar{Height: 32, Left: 80, Bottom: 32})
	tt.Frame()
	tt.Frame()
	maxX := a.tabScroll.MaxX()
	if maxX <= 0 {
		t.Fatalf("tabScroll.MaxX = %.1f, want overflow", maxX)
	}
	if err := tt.Click("向右滚动标签页"); err != nil {
		t.Fatalf("click right arrow: %v", err)
	}
	settle := func() {
		for range 100 {
			tt.Advance(20 * time.Millisecond)
			tt.Frame()
			if !a.tabScroll.Scrolling() {
				return
			}
		}
	}
	settle()
	right := a.tabScroll.X()
	if right <= 0 {
		t.Fatalf("tabScroll.X after right arrow = %.1f, want > 0", right)
	}
	if err := tt.Click("向左滚动标签页"); err != nil {
		t.Fatalf("click left arrow: %v", err)
	}
	settle()
	if left := a.tabScroll.X(); left >= right {
		t.Fatalf("tabScroll.X after left arrow = %.1f, want < %.1f", left, right)
	}
}

// 标签拖到列表边缘附近时列表自动滚动（tabs.md 的 scrolls edge），偏移记在
// a.tabScroll，松开后仍有效。
func TestTabBarDragNearEdgeScrolls(t *testing.T) {
	var roots []string
	for i := 0; i < 20; i++ {
		roots = append(roots, fmt.Sprintf("/tmp/edgescroll-%02d", i))
	}
	a := restoreApplication(testSession(0, roots...))
	tt := newTester(t, a.view, 930, 600)
	tt.SetTitleBar(ui.TitleBar{Height: 32, Left: 80, Bottom: 32})
	tt.Frame()
	tt.Frame()
	var list ui.Rect
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleTabList && info.Bounds.Y < 40 && info.Bounds.W > 0 {
			list = info.Bounds
			break
		}
	}
	if list.W <= 0 {
		t.Fatalf("tab list bounds missing: %v", tt.AccessAll())
	}
	from, ok := tt.Find("标签页 edgescroll-00")
	if !ok {
		t.Fatalf("dragged tab not found")
	}
	start := ui.Point{X: from.X + from.W/2, Y: from.Y + from.H/2}
	edge := ui.Point{X: list.X + list.W - 3, Y: start.Y}
	tt.Press(start, 0)
	tt.MoveTo(ui.Point{X: start.X + 8, Y: start.Y + 8})
	tt.MoveTo(edge)
	for i := 0; i < 60 && a.tabScroll.X() <= 0; i++ {
		tt.Advance(50 * time.Millisecond)
		tt.Frame()
	}
	if a.tabScroll.X() <= 0 {
		t.Fatalf("tab list did not scroll at drag edge: tabScroll.X = %.1f", a.tabScroll.X())
	}
	tt.Release(edge)
	tt.Frame()
	tt.Frame()
	if a.tabScroll.X() <= 0 {
		t.Fatalf("tabScroll.X after drop = %.1f, want kept", a.tabScroll.X())
	}
}
