package main

import (
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// tabBarH 是 tab 条的兜底高度：仅在全屏等 TitleBar 零值（红绿灯隐藏）
// 场景生效；正常态行高跟 bar.Height 走以对齐红绿灯（见 tabBar）。
const tabBarH float32 = 28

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
	// 行高跟 bar.Height：它就是「红绿灯垂直居中于其中的带高」（darwin
	// 按灯高 + 上下 inset 合成），tab 在行内 AlignItems 居中即与灯水平
	// 对齐；垫高反而把 tab 压到灯的下方（实抓：38 行里 tab 低 ~5px）。
	// 零值（全屏，灯隐藏）才落兜底，左右只留常规内边距。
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
			// tab 列表在横向滚动区里：超出窗口宽度时触摸板横滑/滚轮/箭头滚动，
			// 偏移由 TrackScroll 记在 app.tabScroll 跨帧保持；滚动区 Grow 占
			// ＋ 之前的全部剩余空间，控制组固定在右端不随内容滚走。
			// 滚动区内的 tab 各自吃掉点击，空白处仍是行的拖动区。
			// Scrollbars(false) 隐藏滚动条指示（悬停也不出），滚动能力不变：
			// 标题栏区出现滚动条观感很怪，滚动作为超宽兜底存在即可。
			ui.ScrollView().Style(s.Direction(s.Horizontal), s.Overflow(s.ScrollX), s.Grow(1), s.Height(h), s.Align(s.Center)).Key("tab-scroll").TrackScroll(a.tabScroll).
				Scrollbars(false).
				Children(func() {
					tabs := ui.TabsBase(a.activeSig)
					tabs.List.Key("tab-tabs").Style(s.Gap(4)).Children(func() {
						for i := range a.tabs {
							tabView(a, tabs, i, h)
						}
					})
				})
			// 控制组靠右聚拢：左右滚动箭头成对相邻，＋ 同尺寸收尾
			tabArrow(a, -1)
			tabArrow(a, +1)
			// ＋ 与箭头同尺寸（14×18）。十字用矢量自绘不用字体「＋」字符：
			// 字形在字体 em-box 里有天生偏移，怎么摆都有半像素差（实抓），
			// 画出来的几何十字绝对居中
			plus := ui.ButtonBase().Label("新建标签页").Style(s.Width(14), s.Height(18)).Style(s.Radius(tk.RowRadius), s.NoShrink(true))
			plus.Children(func() {
				ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Draw(func(p *ui.Painter, r ui.Rect) {
					cx, cy := r.X+r.W/2, r.Y+r.H/2
					arm := r.W * 0.32
					var path ui.Path
					path.MoveTo(cx-arm, cy).LineTo(cx+arm, cy)
					path.MoveTo(cx, cy-arm).LineTo(cx, cy+arm)
					p.StrokePath(&path, 1.5, tk.Muted)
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

// tabArrow 渲染单个实心三角滚动箭头（dir -1 左 / +1 右）。恒在：没溢出
// （MaxX 是上一帧布局写入的滚动余量）或已滚到对应尽头时置灰禁用。
// 点击平滑滚一个步长（Spring）。
func tabArrow(a *application, dir int) {
	tk := appTokens()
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
	// 宽比高窄（14×18）：三角天然窄高比，缩宽省横向空间
	btn := ui.ButtonBase().Label(label).Disabled(atEnd).
		Style(s.Width(14), s.Height(18), s.Radius(tk.RowRadius), s.NoShrink(true),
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
}

// drawSolidArrow 画实心三角箭头（右指/左指），矢量路径随窗口缩放清晰。
func drawSolidArrow(p *ui.Painter, r ui.Rect, right bool, color s.Color) {
	pad := float32(4)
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

// tabView 渲染单个 tab：项目名 + 关闭钮。每个 tab 都有独立胶囊底做分割：
// 激活态高对比底 + 字重 600，非激活态 subtle 底（hover 加深）；标签 ClipX
// 放弃 min-content 地板，tab 多时收缩出省略号而不是把 ＋ 挤出条外。
// × 是行内独立按钮，吃掉该点击不触发 tab 选择。tab 也是拖拽源与放置目标，
// 右键菜单提供重命名与颜色；重命名时标题位置换成输入框。
func tabView(a *application, tabs *ui.TabsParts, i int, barH float32) {
	c := ui.Current()
	tk := appTokens()
	ws := a.tabs[i]
	tab := tabs.Tab().Label("标签页 "+ws.tabTitle()).Tooltip(ws.tabTooltip).
		Style(s.Height(barH-6), s.Radius(tk.RowRadius), s.Padding(0, 8), s.Gap(4),
			s.Align(s.Center), s.Overflow(s.ClipX),
			// 激活观感直接绑 activeSig：切 tab 只更新这一行属性，
			// 不再依赖整条 tab 条重建。
			s.Dynamic(func() s.Attr {
				if a.activeSig.Get() == i {
					return s.Background(tk.Background)
				}
				return s.Background(tk.Text.Alpha(0.05))
			}),
			s.Hover(s.Background(tk.Text.Alpha(0.1))))
	// 重命名中不挂拖拽源：输入框内的按压属于文本编辑，不能被拖拽手势吃掉
	if !ws.tabMeta.renaming {
		tab.Drag(i)
	}
	dragSrc := ui.NewSignal(-1)
	dragOver := ui.NewSignal(false)
	tab.OnDragOver(func(from int, in bool) {
		if in {
			dragSrc.Set(from)
			dragOver.Set(true)
		} else {
			dragOver.Set(false)
		}
		tab.Repaint()
	})
	tab.OnDrop(func(from int, _ ui.Point) {
		if from >= 0 && from < len(a.tabs) && from != i {
			a.moveTab(a.tabs[from], a.tabs[i])
			a.bump()
		}
	})
	tab.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerPress && ev.Clicks == 2 && !ws.tabMeta.renaming {
			a.activeSig.Set(i)
			ws.startTabRename(tab.Bounds().W)
		}
	})
	tab.DrawOver(func(p *ui.Painter, r ui.Rect) {
		if color, hasColor := tk.tabColor(ws.effectiveTabColor()); hasColor && r.W > 20 {
			h := float32(2)
			p.Fill(ui.Rect{X: r.X + 6, Y: r.Y + r.H - h - 1, W: r.W - 12, H: h}, color, h/2)
		}
		if dragOver.Peek() && dragSrc.Peek() != i {
			x := r.X
			if dragSrc.Peek() < i {
				x = r.X + r.W - 2
			}
			p.Fill(ui.Rect{X: x, Y: r.Y + 3, W: 2, H: r.H - 6}, tk.Accent, 1)
		}
	})
	// 内容必须在 Children 闭包内创建：节点在创建时挂到当前父容器，
	// 闭包外建的元素不会进 tab（挂载契约，见 docs 坑记录）
	tab.Children(func() {
		if ws.tabMeta.renaming {
			draft := ui.NewSignal(ws.tabMeta.draft)
			inp := ui.TextInputBase(draft)
			inp.OnChange(func() { ws.tabMeta.draft = draft.Peek() })
			inp.OnSubmit(func() {
				ws.tabMeta.draft = draft.Peek()
				ws.finishTabRename(true)
			})
			inp.OnShortcut(0, ui.KeyEscape, func() {
				ws.finishTabRename(false)
			})
			inp.OnFocus(func(focused bool) {
				if focused {
					ws.tabMeta.blurPending = false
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
			if ws.tabMeta.renameFocus {
				ws.tabMeta.renameFocus = false
				inp.Focus()
				inp.SetTextSelection(0, utf8.RuneCountInString(ws.tabMeta.draft))
			}
			inp.Style(s.Width(ws.renameInputWidth()), s.Height(barH-12), s.Padding(0, 4), s.Radius(3),
				s.FontSize(tk.FontSM), s.Background(tk.Background), s.BorderWidth(1),
				s.BorderColor(tk.Border), s.NoShrink(true)).Key(ws)
		} else {
			ui.Text(ws.tabTitle()).Style(s.FontSize(tk.FontSM), s.SingleLine(true), s.Overflow(s.ClipX),
				s.Dynamic(func() s.Attr {
					if a.activeSig.Get() == i {
						return s.FontWeight(600)
					}
					return s.TextColor(tk.Muted)
				}))
		}
		// 未读错误标记：错误弹窗只在该 tab 激活时弹，后台 tab 的错误靠
		// 这个红点提示存在；用户看过弹窗后红点消失
		if ws.err != nil && !ws.errSeen {
			ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(tk.Danger), s.NoShrink(true))
		}
		ui.ButtonBase().Label("关闭标签页 "+ws.tabTitle()).
			Style(s.Width(14), s.Height(14), s.Radius(3)).
			Children(func() {
				ui.Text("×").Style(s.FontSize(tk.FontSM), s.TextColor(tk.Muted))
			}).OnClick(func() { a.closeTab(i) })
	})
	tab.ContextMenu(func(m *ui.Menu) {
		m.Item("重命名").Disabled(ws.tabMeta.renaming).OnClick(func() {
			ws.startTabRename(tab.Bounds().W)
		})
		m.Item("复制 tab 名称").OnClick(func() { c.WriteClipboard(ws.tabTitle()) })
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
				sub.Item(opt.label).Radio(ws.tabMeta.color == opt.key).OnClick(func() { ws.setTabColor(opt.key) })
			}
		})
		m.Separator()
		m.Item("自动配色规则…").OnClick(func() {
			if ws.app != nil {
				ws.app.openTabGroupsDialog(ws.root)
				ws.app.bump()
			}
		})
	})
}

// renameInputWidth 让编辑框与原 tab 内容近似同宽：扣掉左右 padding、与
// 关闭钮的 gap 和关闭钮本身，未读错误点占据的 10px 也扣掉；未知宽度或
// 过窄时兜底，保证输入可用。
func (ws *workspace) renameInputWidth() float32 {
	w := ws.tabMeta.width
	if w <= 0 {
		return 140
	}
	w -= 16 + 4 + 14
	if ws.err != nil && !ws.errSeen {
		w -= 10
	}
	return min(max(w, 40), 320)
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
