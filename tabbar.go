package main

import (
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// tabBarH 是标题栏统一高度：app.go 用 WindowOptions.TitleBarHeight 向
// 三平台请求该值（系统控件按框架约定填满或居中其中），全屏等 TitleBar
// 为零值的场景也用它兜底，避免行高跳动。
const tabBarH float32 = 32

// tabBarScale 返回标题栏高度相对标准高度 tabBarH 的缩放比例：右侧控制组、
// tab 内关闭钮与图标留白按它等比缩放，标题栏高度变化时按钮不显得偏小。
func tabBarScale(barH float32) float32 { return barH / tabBarH }

// tabGap 是 tab 与系统组件（红绿灯/Windows 窗口按钮）之间、以及窗口
// 右缘的固定间隙：bar.Left/Right 只给出系统组件的占位边界，紧贴边界
// 观感太挤（实抓），再垫一道。
const tabGap float32 = 12

// tabBar 是自绘标题栏：TitleBarHidden 下红绿灯浮在窗口左上角，整行
// DragWindow（拖动移动窗口、双击最大化）；左侧留白避开红绿灯
// （bar.Left，全屏时为 0），随后是 tab 列表与 ＋ 按钮，其余空白都是
// 拖动区。tab 与按钮是行内独立可点元素，各自吃掉点击（同侧栏箭头的
// 拦截语义），不触发窗口拖动。
func tabBar(a *application) {
	bar := ui.Current().TitleBar()
	ui.DynamicOn(bar.Get, func(bar ui.TitleBar) { a.tabBarBody(bar) })
}

func (a *application) tabBarBody(bar ui.TitleBar) {
	tk := appTokens()
	// 行高跟 bar.Height：TitleBarHeight 已统一请求 tabBarH，系统控件
	// （Windows 填满、Linux/macOS 居中）与 tab 行对齐；全屏/无系统按钮
	// 时 TitleBar 为零值，落 tabBarH 兜底防止行塌陷。
	h := bar.Height
	if h < tabBarH {
		h = tabBarH
	}
	// 一次 Padding 定形：PaddingX 会整体覆盖水平值，系统组件留白就丢了
	left, right := bar.Left+tabGap, bar.Right+tabGap
	if left < tabGap {
		left = tabGap
	}
	if right < tabGap {
		right = tabGap
	}
	ui.Row().Key("tab-bar").Style(s.Width(s.Fill), s.Height(h), s.Padding(0, right, 0, left), s.Align(s.Center), s.Gap(6), s.Background(tk.Surface)).DragWindow().
		Children(func() {
			// 标签行本身就是横向滚动区：超出窗口宽度时触摸板/Shift 滚轮/箭头
			// 滚动，拖动标签靠近列表边缘时框架也会滚动它；偏移由 TrackScroll
			// 记在 app.tabScroll 跨帧保持。Grow 占 ＋ 之前的全部剩余空间，控制组
			// 固定在右端不随内容滚走；行内的 tab 各自吃掉点击，空白处仍是拖动区。
			// Scrollbars(false) 隐藏滚动条指示（作为超宽兜底，标题栏里不显示）。
			tabs := ui.TabsBase(a.activeSig)
			tabs.OnClose(a.closeTab)
			tabs.List.Key("tab-tabs").
				Style(s.Gap(4), s.Grow(1), s.NoShrink(false), s.Height(h), s.Align(s.Center), s.Overflow(s.ScrollX)).
				TrackScroll(a.tabScroll).Scrollbars(false).
				Children(func() {
					// 行按稳定 workspace 身份保留：增删/重排只移动或复用行，
					// 行内标题/激活/重命名/错误各自用绑定或条件子树局部更新。
					ui.For(func() []*workspace {
						a.ensureSignals()
						a.rev.Get()
						return a.tabs
					}, func(ws *workspace) *workspace { return ws }, func(ws *workspace) {
						tabView(a, tabs, ws, h)
					})
				})
			// 拖拽排序归框架：回调给的是「放到 to 之前」，与 ui.MoveItems /
			// TabsBase.Reorder 的落点语义一致。重命名期间必须停用拖拽：输入框内
			// 的按压属于文本编辑，不能被祖先的拖拽手势吃掉；行常驻后不能再靠
			// 重建 tab 条开关，改为随 a.rev 绑定调用 Reorder(nil)/恢复。
			setReorder := func(renaming bool) {
				if renaming {
					tabs.Reorder(nil)
					return
				}
				tabs.Reorder(func(from, to int) {
					a.moveTab(from, to)
					a.bump()
				})
			}
			setReorder(a.anyTabRenaming())
			ui.Watch(func() bool {
				a.rev.Get()
				return a.anyTabRenaming()
			}, func(renaming, _ bool) { setReorder(renaming) })
			// 控制组靠右聚拢：左右滚动箭头成对相邻，＋ 同尺寸收尾
			tabArrow(a, -1, h)
			tabArrow(a, +1, h)
			// ＋ 与箭头同尺寸（32 基准 16×20，随标题栏等比缩放）。十字用
			// 矢量自绘不用字体「＋」字符：字形在字体 em-box 里有天生偏移，
			// 怎么摆都有半像素差（实抓），画出来的几何十字绝对居中
			k := tabBarScale(h)
			plus := ui.ButtonBase().Label("新建标签页").Style(s.Width(16*k), s.Height(20*k)).Style(s.Radius(tk.RowRadius), s.NoShrink(true))
			plus.Children(func() {
				ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Draw(func(p *ui.Painter, r ui.Rect) {
					cx, cy := r.X+r.W/2, r.Y+r.H/2
					arm := r.W * 0.32
					var path ui.Path
					path.MoveTo(cx-arm, cy).LineTo(cx+arm, cy)
					path.MoveTo(cx, cy-arm).LineTo(cx, cy+arm)
					p.StrokePath(&path, r.W*1.5/16, tk.Muted)
				})
			})
			plus.OnClick(func() { a.newTab() })
		})
}

// tabScrollStep 是箭头单击的滚动步长：不用视口比例（应用层拿不到几何），
// 固定步长跨窗口尺寸行为一致。
const tabScrollStep float32 = 200

// tabRenameBlurDelay 是失焦提交重命名的延迟：一次点击的按下与释放之间
// 隔着一次事件循环，立即收窄 tab 会让释放点落到移走的 tab 外，导致切换
// tab 的首击被吞。延迟只影响提交时机，不影响输入与 Esc/Enter。
const tabRenameBlurDelay = 80 * time.Millisecond

// tabArrow 渲染固定 16×20 槽位内的滚动箭头（dir -1 左 / +1 右，随标题栏
// 等比缩放）。标签页没溢出时槽位留空、不挂按钮；溢出时恒在，到对应尽头
// 一侧置灰禁用。点击平滑滚一个步长（Spring）。
func tabArrow(a *application, dir int, barH float32) {
	tk := appTokens()
	k := tabBarScale(barH)
	atEnd := func() bool {
		maxX := a.tabScroll.MaxX()
		return maxX <= 0 ||
			dir < 0 && a.tabScroll.X() <= 0 ||
			dir > 0 && a.tabScroll.X() >= maxX
	}
	label := "向左滚动标签页"
	if dir > 0 {
		label = "向右滚动标签页"
	}
	// 宽比高窄（基准 16×20，随标题栏等比缩放）：三角天然窄高比，缩宽省横向空间。
	// 槽位恒占：标签页没溢出时 Show 不挂按钮（不暴露无障碍/输入），槽位仍
	// 保留使溢出出现时滚动区与相邻控件不横向跳动；溢出时常驻、到尽头一侧禁用。
	ui.Box().Style(s.Width(16*k), s.Height(20*k), s.NoShrink(true)).Children(func() {
		ui.Show(func() bool { return a.tabScroll.MaxX() > 0 }, func() {
			btn := ui.ButtonBase().Label(label).Disabled(atEnd).
				Style(s.Width(s.Fill), s.Height(s.Fill), s.Radius(tk.RowRadius), s.NoShrink(true),
					s.Background(tk.Text.Alpha(0.12)), s.Hover(s.Background(tk.Text.Alpha(0.2))))
			// 内容必须在 Children 闭包内创建（挂载契约，见 docs 坑记录）
			btn.Children(func() {
				ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Draw(func(p *ui.Painter, r ui.Rect) {
					drawSolidArrow(p, r, dir > 0, tk.Text)
				})
			})
			btn.OnClick(func() {
				a.tabScroll.ScrollTo(a.tabScroll.X()+float32(dir)*tabScrollStep, 0, ui.Smooth)
			})
		})
	})
}

// drawSolidArrow 画实心三角箭头（右指/左指），矢量路径随窗口缩放清晰。
func drawSolidArrow(p *ui.Painter, r ui.Rect, right bool, color s.Color) {
	// 留白随按钮宽度等比缩放（原 14 宽配 4 留白）。
	pad := r.W * 4 / 14
	cx, cy := r.X+r.W/2, r.Y+r.H/2
	back := cx - (r.W/2 - pad)
	tip := cx + (r.W/2 - pad)
	var path ui.Path
	if right {
		path.MoveTo(back, cy-(r.H/2-pad)).LineTo(tip, cy).LineTo(back, cy+(r.H/2-pad)).Close()
	} else {
		path.MoveTo(tip, cy-(r.H/2-pad)).LineTo(back, cy).LineTo(tip, cy+(r.H/2-pad)).Close()
	}
	p.FillPath(&path, color)
}

// tabColorPresets 是颜色菜单与规则编辑器的顺序与文案；持久化的是 key。
// 文案归 tab UI，色值与键映射仍归 theme.go。
var tabColorPresets = []struct{ key, label string }{
	{tabColorRed, "红"},
	{tabColorOrange, "橙"},
	{tabColorGreen, "绿"},
	{tabColorBlue, "蓝"},
	{tabColorPurple, "紫"},
	{tabColorPink, "粉"},
	{tabColorGray, "灰"},
}

// tabColorLabel 返回预设色的中文名；none 与空键没有菜单文案。
func tabColorLabel(key string) string {
	for _, opt := range tabColorPresets {
		if opt.key == key {
			return opt.label
		}
	}
	return ""
}

// anyTabRenaming 报告是否有 tab 正在内联重命名：重命名期间停用拖拽
// 排序，避免祖先的拖拽手势吃掉输入框内的按压。
func (a *application) anyTabRenaming() bool {
	for _, ws := range a.tabs {
		if ws.tabMeta.renaming {
			return true
		}
	}
	return false
}

// tabActive 报告 ws 是否为当前激活 tab：比较 workspace 身份而不是创建时
// 的下标，tab 重排后仍正确；读取 activeSig 让样式绑定跟随切换/移动。
func (a *application) tabActive(ws *workspace) bool {
	return a.tabAt(a.activeSig.Get()) == ws
}

// tabView 渲染单个 tab：项目名 + 关闭钮。每个 tab 都有独立胶囊底做分割：
// 激活态高对比底 + 字重 600，非激活态 subtle 底（hover 加深）；标签 ClipX
// 放弃 min-content 地板，tab 多时收缩出省略号而不是把 ＋ 挤出条外。
// 关闭钮与拖拽排序归框架的 TabsParts；右键菜单提供重命名与颜色，
// 重命名时标题位置换成输入框。行按 workspace 身份常驻，所以状态变化全部
// 用读取 a.rev 的绑定或 ui.Show 局部更新，不能只在创建时读一次。
func tabView(a *application, tabs *ui.TabsParts, ws *workspace, barH float32) {
	c := ui.Current()
	tk := appTokens()
	closeSize := 20 * tabBarScale(barH)
	tab := tabs.Tab().Label(func() string {
		a.rev.Get()
		return "标签页 " + ws.tabTitle()
	}).Tooltip(func() string {
		a.rev.Get()
		ws.errRev.Get()
		return ws.tabTooltip()
	}).
		Style(s.Height(barH-6), s.Radius(tk.RowRadius), s.Padding(0, 8), s.Gap(4),
			s.Align(s.Center), s.Overflow(s.ClipX),
			// 激活观感直接绑 activeSig：切 tab 只更新这一行属性，
			// 不再依赖整条 tab 条重建。
			s.Background(tk.Text.Alpha(0.05)),
			s.When(func() bool { return a.tabActive(ws) }, s.Background(tk.Background)),
			s.Hover(s.Background(tk.Text.Alpha(0.1))))
	tab.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerPress && ev.Clicks == 2 && !ws.tabMeta.renaming {
			if i := slices.Index(a.tabs, ws); i >= 0 {
				a.activeSig.Set(i)
			}
			ws.startTabRename(tab.Bounds().W)
		}
	})
	tab.DrawOver(func(p *ui.Painter, r ui.Rect) {
		if color, hasColor := tk.tabColor(ws.effectiveTabColor()); hasColor && r.W > 20 {
			h := float32(2)
			p.Fill(ui.Rect{X: r.X + 6, Y: r.Y + r.H - h - 1, W: r.W - 12, H: h}, color, h/2)
		}
	})
	// 颜色不单独走信号：切色/改规则都 bump a.rev，颜色变化时标记重画；
	// 行常驻后 DrawOver 不会因为 a.rev 变化自动重画。
	ui.Watch(func() string {
		a.rev.Get()
		return ws.effectiveTabColor()
	}, func(_, _ string) { tab.Repaint() })
	// 内容必须在 Children 闭包内创建：节点在创建时挂到当前父容器，
	// 闭包外建的元素不会进 tab（挂载契约，见 docs 坑记录）
	tab.Children(func() {
		ui.Show(func() bool {
			a.rev.Get()
			return ws.tabMeta.renaming
		}, func() {
			draft := ui.NewSignal(ws.tabMeta.draft)
			inp := ui.TextInputBase(draft)
			inp.Label("重命名标签页")
			inp.OnChange(func() { ws.tabMeta.draft = draft.Peek() })
			inp.OnSubmit(func() {
				ws.tabMeta.draft = draft.Peek()
				ws.finishTabRename(true)
			})
			inp.OnShortcut(0, ui.KeyEscape, func() {
				ws.finishTabRename(false)
			})
			inp.OnFocus(func(focused bool) {
				if !focused {
					return
				}
				ws.tabMeta.blurPending = false
				// 视图里用 AutoFocus，全选放到获得焦点后的回调里做：
				// Focus/SetTextSelection 属于处理器阶段。
				if ws.tabMeta.renameFocus {
					ws.tabMeta.renameFocus = false
					inp.SetTextSelection(0, utf8.RuneCountInString(ws.tabMeta.draft))
				}
			})
			inp.OnFocusLeave(func() {
				if !ws.tabMeta.renaming {
					return
				}
				ws.tabMeta.blurPending = true
				c.After(tabRenameBlurDelay, func() {
					if ws.tabMeta.blurPending && ws.tabMeta.renaming {
						ws.finishTabRename(true)
					}
				})
			})
			inp.Style(s.Width(ws.renameInputWidth(closeSize)), s.Height(barH-12), s.Padding(0, 4), s.Radius(tk.BadgeRadius),
				s.FontSize(tk.FontSM), s.Background(tk.Background), s.BorderWidth(1),
				s.BorderColor(tk.Border), s.NoShrink(true)).Key("tab-rename")
			if ws.tabMeta.renameFocus {
				inp.AutoFocus()
			}
		}, func() {
			ui.Text(func() string {
				a.rev.Get()
				return ws.tabTitle()
			}).Style(s.FontSize(tk.FontSM), s.SingleLine(true), s.Overflow(s.ClipX),
				s.TextColor(tk.Muted),
				s.When(func() bool { return a.tabActive(ws) }, s.FontWeight(600), s.TextColor(tk.Text)))
		})
		// 未读错误标记：错误弹窗只在该 tab 激活时弹，后台 tab 的错误靠
		// 这个红点提示存在；用户看过弹窗后红点消失。槽位恒在（Hidden 保留
		// 占位），错误出现/已读只显隐红点，tab 宽度与后续 tab 位置不跳动。
		ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.NoShrink(true),
			s.Background(s.Transparent),
			s.When(func() bool { ws.errRev.Get(); return ws.err != nil && !ws.errSeen }, s.Background(tk.Danger)))
		// 关闭钮走框架的 CloseButton：关闭后的选中跟随、焦点转移与
		// Delete/Backspace 快捷键由 OnClose 统一处理。框架默认把它对
		// 辅助技术隐藏（tabs 读作单个元素，关闭走 Delete），不要改成可见。
		tabs.CloseButton().Label(func() string {
			a.rev.Get()
			return "关闭标签页 " + ws.tabTitle()
		}).
			Style(s.Width(closeSize), s.Height(closeSize), s.Radius(tk.BadgeRadius)).
			Children(func() {
				ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Draw(func(p *ui.Painter, r ui.Rect) {
					c := tk.Muted
					if p.Hovered() {
						c = tk.Text
					}
					inset := r.W * 0.28
					drawCloseIcon(p, ui.Rect{X: r.X + inset, Y: r.Y + inset, W: r.W - 2*inset, H: r.H - 2*inset}, c)
				})
			})
	})
	tab.ContextMenu(func(m *ui.Menu) {
		m.Item("重命名").Disabled(ws.tabMeta.renaming).OnClick(func() {
			ws.startTabRename(tab.Bounds().W)
		})
		m.Item("复制 tab 名称").OnClick(func() {
			c.WriteClipboard(ws.tabTitle())
			notifyTransient(c, noticeIDCopy, "已复制")
		})
		m.Submenu("颜色", func(sub *ui.Menu) {
			// 自动色跟随路径规则；无颜色是显式覆盖（存 none），不能只用
			// 空键表达——空键在规则命中时仍会被自动上色。
			autoLabel := "自动"
			if label := tabColorLabel(ws.autoTabColor()); label != "" {
				autoLabel = "自动（" + label + "）"
			}
			sub.Item(autoLabel).Radio(ws.tabMeta.color == "").OnClick(func() { ws.setTabColor("") })
			sub.Item("无颜色").Radio(ws.tabMeta.color == tabColorNone).OnClick(func() { ws.setTabColor(tabColorNone) })
			sub.Separator()
			for _, opt := range tabColorPresets {
				opt := opt
				// 菜单项文字左侧带对应颜色的圆点（与设置规则里的色点一致）
				sub.Item(opt.label).Icon(tabColorMenuIcon(tk, opt.key)).Radio(ws.tabMeta.color == opt.key).OnClick(func() { ws.setTabColor(opt.key) })
			}
		})
		m.Separator()
		m.Item("自动配色规则…").OnClick(func() {
			if ws.app != nil {
				ws.app.openTabGroupsDialog(ws.pureRoot())
			}
		})
	})
}

// renameInputWidth 让编辑框与原 tab 内容同宽：从点击时记录的 tab 宽度扣掉
// 左右 padding、两处 child gap、恒占的 6px 未读红点槽和关闭钮（按标题栏
// 等比缩放），未知宽度或过窄时兜底，保证输入可用。
func (ws *workspace) renameInputWidth(closeSize float32) float32 {
	w := ws.tabMeta.width
	if w <= 0 {
		return 140
	}
	w -= 16 + 8 + 6 + closeSize
	return min(max(w, 24), 320)
}

// startTabRename 进入内联编辑：草稿从当前展示名开始，重建后的输入框
// 聚焦并全选，用户直接输入即可替换。width 是点击时的 tab 宽度，编辑框
// 按它定宽，避免输入框出现时后面的 tab 横向跳动、点击落空。
func (ws *workspace) startTabRename(width float32) {
	if width > 0 {
		ws.tabMeta.width = width
	}
	ws.tabMeta.draft = ws.tabTitle()
	ws.tabMeta.renaming = true
	ws.tabMeta.renameFocus = true
	ws.tabMeta.blurPending = false
	if ws.app != nil {
		ws.app.bump()
	}
}

// finishTabRename 结束编辑：commit 时 trim 后落地（空串=回自动名，与自动
// 名相同也清空覆盖，避免会话里存冗余名字）；取消只退出编辑。退出编辑
// 本身要重建 tab 条，提交与取消都在这里 bump 一次。
func (ws *workspace) finishTabRename(commit bool) {
	if !ws.tabMeta.renaming {
		return
	}
	ws.tabMeta.renaming = false
	ws.tabMeta.renameFocus = false
	ws.tabMeta.blurPending = false
	if commit {
		name := strings.TrimSpace(ws.tabMeta.draft)
		if ws.mode == "work" && name == filepath.Base(ws.root) {
			name = ""
		}
		ws.tabMeta.name = name
		if ws.app != nil {
			if ws == ws.app.activeTab() {
				ws.app.syncTitle()
			}
			ws.app.saveSession()
		}
	}
	if ws.app != nil {
		ws.app.bump()
	}
}

// setTabColor 落地右键菜单选择的颜色键：空串=自动（跟随路径规则），
// none=显式不上色，预设键=手动覆盖。颜色不影响其他 tab 状态，下一帧
// 重绘即可，不需要走 tab 操作队列。
func (ws *workspace) setTabColor(key string) {
	if ws.tabMeta.color == key {
		return
	}
	ws.tabMeta.color = key
	if ws.app != nil {
		ws.app.saveSession()
		ws.app.bump()
	}
}
