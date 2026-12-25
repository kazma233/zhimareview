package main

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"zhimareview/internal/git"
)

// widgets 是应用内复用的界面模式。新组件先看这里有没有现成的。

// sideRow 是侧栏树（改动树与目录树）拍平后的通用渲染行。
// 两棵树共用行类型与渲染；数据源不同，拍平各自做（rebuildChangeRows / rebuildDirRows）。
type sideRow struct {
	id        string        // 展开态与选中跟随的身份：改动树是 cd:/cf: 前缀 id，目录树是 abs 路径
	label     string        // 显示名；列表布局是仓库相对完整路径
	labelLive func() string // 非 nil 时替代 label 的文本绑定（搜索内容行按当前行宽保证命中可见）
	// abs 是行代表对象的绝对路径（复制路径/名称的目标）；空串表示该行没有
	// 行菜单（搜索结果行）
	abs string
	// change 非 nil 表示行代表一个带改动的文件：菜单提供暂存/取消暂存
	change *git.Change
	depth  int
	branch bool // 可展开行（目录/仓库节点）；文件行为 false
	// header 是分区组标题行（已暂存/未暂存）：点击折叠整组，没有右键菜单
	header bool
	open   bool
	// nameHit 是搜索结果树里「目录名含搜索词」：行文字保持主色（否则
	// 空子层的 branch 行会被当空目录弱化成灰色）
	nameHit bool
	// rank 聚合改动状态等级（rankColor 着色）；0 = 无改动，文字弱化
	rank int
	// count branch 行聚合的改动数；文件行不用
	count int
	// letter 文件行的状态字母；branch 行为空，渲染成同宽占位对齐缩进
	letter string
}

// selList 是带原生选区的列表状态对。选区跟随条目 id（行增删后不漂移），
// 一律空串起步：Go 零值会让列表首帧凭空高亮第一行并卡死滚轮。
type selList struct {
	sel *ui.Signal[string]
}

// newSelList 构造无选中的列表状态对。
func newSelList() selList { return selList{sel: ui.NewSignal("")} }

// treeList 装配一棵侧栏树：List 原生选区（跟随条目 id）、键入 label 跳行、
// 行自绘。单击与回车都交给 onOpen，落地后立即清空选区：点击是瞬时动作，
// 是否开合/打开由调用方按行语义分发；高亮由调用方按「打开中的会话」绘制。
// 空态不挂进 List.Children：1.0 的 List 只在无行时把额外子元素当滚动
// 内容排版，Height(Fill) 在那里没有可解析的高度，空态会缩成顶部一条。
// 调用方用 ui.Show 在列表与空态之间切换（官方 list.md 的写法）。
func treeList[V ui.ListValue[sideRow]](l *selList, key string, rows V, peek func() []sideRow, rowView func(sideRow, ui.ListRow), onOpen func(sideRow)) *ui.ListElement[sideRow, string] {
	tk := appTokens()
	lst := ui.List(rows, func(r sideRow) string { return r.id }, func(r sideRow, lr ui.ListRow) {
		rowView(r, lr)
		lr.Element().OnClick(func() {
			onOpen(r)
			// 点击是瞬时动作：高亮由调用方按打开会话重画，选区不留在行上。
			l.sel.Set("")
		})
	}).Select(l.sel).RowLabel(func(r sideRow) string { return r.label })
	// 组标题钉在列表顶部；标题行不进键盘选区，开合入口由 sideRowView 的
	// 可聚焦箭头按钮承担。
	lst.Header(func(r sideRow) bool { return r.header })
	// 回车单独处理，不挂 List.OnActivate：后者同时听双击，会和行点击
	// 重复触发同一动作（目录行被开合两次）。
	lst.OnKey(func(ev ui.KeyEvent) bool {
		if ev.Key != ui.KeyEnter || ev.Mods != 0 {
			return false
		}
		id := l.sel.Peek()
		for _, r := range peek() {
			if r.id != id {
				continue
			}
			onOpen(r)
			l.sel.Set("")
			return true
		}
		return false
	})
	// 两侧对称内边距让出滚动条轨道宽：右侧同一段即覆盖式条槽，左侧镜像
	// 同宽；行盒与选区底色因此左右等距，不落到滚动条下
	lst.Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(0, tk.ScrollbarGutter))
	lst.Key(key)
	return lst
}

// headerToggleLabel 是分区组标题箭头的无障碍名称：说动作，不占版面。
func headerToggleLabel(row sideRow) string {
	if row.open {
		return "折叠 " + row.label
	}
	return "展开 " + row.label
}

// 侧栏行子项间距：搜索内容行按行宽裁剪高亮时必须用同一组度量。行水平
// 内边距由 treeList 的对称 ScrollbarGutter 内边距统一承担（左右同宽，右侧
// 同一段即滚动条槽），sideRowView/searchContentLabel 同源共用。
const (
	sideRowGap = float32(4)
)

// sideRowView 渲染侧栏树一行：缩进 + 箭头 + 字母列 + 名称 + 计数。
// open 返回「该行是打开中的会话」（调用方按 diffv/dirs.file 求得）：高亮
// 跟随会话而不是点击，闭包在样式的绑定里求值，打开/关闭内容后能重画。
// branch 行与组标题行的箭头是行内独立元素，点击只开合并吃掉该点击（不改变
// 选中，Finder 披露三角语义），开合经 toggle 回到调用方；行本身的点击由
// treeList 处理并在落地后清空选区。menu 为 nil 时不挂右键菜单；hl 非 nil
// 时给行主文本挂搜索高亮（List 行本身可点击，不能整行 HighlightText）。
func sideRowView(r ui.ListRow, row sideRow, open func() bool, toggle func(), menu func(m *ui.Menu), hl *ui.TextHighlight) {
	tk := appTokens()
	// 缩进是行首 spacer 而非行 padding：计数列才能固定贴右缘成对齐的一列
	// （若随行 padding 内收，深层计数会逐级左移成锯齿）；label 加 ClipX 放弃
	// min-content 地板，深层长名收缩出省略号而不是把计数挤出内容区。
	// 行盒宽度由 List 内容区决定，左右对称内边距（含滚动条槽）在 treeList。
	line := ui.Row().Style(s.Width(s.Fill), s.Height(tk.RowH),
		s.Gap(sideRowGap), s.Align(s.Center), s.Radius(tk.RowRadius),
		s.Dynamic(func() s.Attr {
			if r.Selected() || open() {
				return s.Background(tk.Selection)
			}
			if row.header {
				// 组标题用底色与文件行区分，行高与左右边距保持一致，两个分组在
				// 视觉上连成一条列表而不是两张卡片
				return s.Background(tk.Surface)
			}
			return s.Attr{}
		}))
	if menu != nil {
		line.ContextMenu(menu)
	}
	// 目录行不着状态色（改动状态看文件行的字母与文件名）；空目录/空仓库
	// 弱化显示；文件行带改动才着色
	color := tk.Text
	switch {
	case row.branch && row.count == 0 && !row.nameHit:
		color = tk.Muted
	case !row.branch && row.rank > 0:
		color = tk.rankColor(row.rank)
	}
	line.Children(func() {
		if row.header {
			// 组标题：折叠箭头 + 组名 + 改动数。箭头矢量自绘（▾/▸ 文本
			// 在 XS 字号下太小，实抓），盒子与目录图标列同宽保持对齐。
			// List.Header 把标题行排除在键盘选区外，箭头改由可聚焦按钮承担，
			// 键盘仍有开合入口；行点击仍由 treeList 分发。
			caret := ui.ButtonBase().Label(headerToggleLabel(row)).
				Style(s.Width(tk.LetterW), s.Height(tk.LetterW), s.NoShrink(true))
			caret.Children(func() {
				ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Draw(func(p *ui.Painter, r ui.Rect) {
					cx, cy, d := r.X+r.W/2, r.Y+r.H/2, float32(5)
					var path ui.Path
					if row.open {
						path.MoveTo(cx-d, cy-d/2).LineTo(cx, cy+d/2).LineTo(cx+d, cy-d/2)
					} else {
						path.MoveTo(cx-d/2, cy-d).LineTo(cx+d/2, cy).LineTo(cx-d/2, cy+d)
					}
					p.StrokePath(&path, 2, tk.Muted)
				})
			})
			caret.OnClick(toggle)
			ui.Text(row.label).Style(s.FontSize(tk.FontSM), s.FontWeight(600), s.TextColor(tk.Muted), s.Grow(1), s.SingleLine(true), s.Overflow(s.ClipX))
			ui.Textf("%d", row.count).Style(s.FontSize(tk.FontXS), s.TextColor(tk.Muted))
			return
		}
		if row.depth > 0 {
			ui.Box().Style(s.Width(float32(row.depth)*tk.Indent), s.NoShrink(true))
		}
		if row.branch {
			a := ui.ButtonBase().Label("展开 "+row.label).Style(s.Width(tk.LetterW), s.Height(tk.LetterW)).Children(func() {
				ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Draw(func(p *ui.Painter, r ui.Rect) {
					drawFolderIcon(p, r, row.open, tk.Muted)
				})
			})
			a.OnClick(func() {
				toggle()
			})
		}
		// 状态字母：文件行常驻；branch 行（搜索结果的内容命中文件）
		// 也有状态，排在箭头后同一字母列
		if row.letter != "" {
			ui.Text(row.letter).Style(s.FontSize(tk.FontSM), s.FontWeight(600), s.TextColor(color), s.Width(tk.LetterW))
		}
		// 无字母的文件行（目录列表里未改动的文件）不放占位：名字前移到箭头列位置
		var label ui.Element
		if row.labelLive != nil {
			label = ui.Text(row.labelLive)
		} else {
			label = ui.Text(row.label)
		}
		label.Style(s.FontSize(tk.FontLG), s.TextColor(color), s.Grow(1), s.SingleLine(true), s.Overflow(s.ClipX))
		// 搜索结果的文本高亮按 Text 挂载：List 行可点击，整行作为控件时
		// HighlightText 不会下探其文本。
		if hl != nil {
			label.HighlightText(hl)
		}
		if row.branch && row.count > 0 {
			ui.Textf("%d", row.count).Style(s.FontSize(tk.FontSM), s.TextColor(tk.Muted))
		}
	})
}

// drawFolderIcon 在行首的方形盒子里画文件夹开/合图标：矢量路径自绘
// （官方 Tree 的箭头同法），随窗口缩放清晰、颜色跟随令牌。合上时是单色
// 轮廓；打开时背面用淡化透明度，前盖实色，读出「掀开」的层次。
func drawFolderIcon(p *ui.Painter, r ui.Rect, open bool, c s.Color) {
	pad := float32(1.5)
	x0, x1 := r.X+pad, r.X+r.W-pad
	y0, y1 := r.Y+pad+0.5, r.Y+r.H-pad-0.5
	rad := float32(1.5)
	tabW := (x1 - x0) * 0.45
	tabStep := (y1 - y0) * 0.26

	// 合上的文件夹轮廓：左上小 tab 折进 body 顶边，四角圆弧
	folder := func(color s.Color) *ui.Path {
		var path ui.Path
		path.MoveTo(x0+rad, y0).
			LineTo(x0+tabW-rad, y0).
			QuadTo(x0+tabW, y0, x0+tabW, y0+tabStep).
			LineTo(x1-rad, y0+tabStep).
			QuadTo(x1, y0+tabStep, x1, y0+tabStep+rad).
			LineTo(x1, y1-rad).
			QuadTo(x1, y1, x1-rad, y1).
			LineTo(x0+rad, y1).
			QuadTo(x0, y1, x0, y1-rad).
			LineTo(x0, y0+rad).
			QuadTo(x0, y0, x0+rad, y0).
			Close()
		p.FillPath(&path, color)
		return nil
	}
	if !open {
		folder(c)
		return
	}
	// 打开：背面同轮廓淡化，前盖实色、右下角斜切，读出掀开的层次
	folder(c.Alpha(0.4))
	flapTop := y0 + (y1-y0)*0.44
	var flap ui.Path
	flap.MoveTo(x0, flapTop).
		LineTo(x1, flapTop).
		LineTo(x1-2, y1).
		LineTo(x0, y1).
		Close()
	p.FillPath(&flap, c)
}

// tapRow 是整行可点击的按钮行：label 为无障碍名称，build 放行内容。
// 文本放在 Children 里以获得完整布局控制（图标、Grow、多元素）。
// 用无外观的 ButtonBase：Button 的主题外观（底色/边框/内边距）会把
// 列表行变成卡片，并放大图标与文本的间距。
func tapRow(label string, build func()) ui.Element {
	row := ui.ButtonBase().Label(label).Style(s.Width(s.Fill))
	row.Children(build)
	return row
}

// 顶栏/搜索浮层共用的矢量图标，几何取自 lucide（ISC 许可，24×24 / 圆头
// 描边），包级解析一次，经 Painter.Icon 由引擎适配到目标 rect——不用
// painter Transform 自己摆放：Modal 层里 path 与 rect 的坐标基准不一致，
// 手动变换会画偏（实抓）。
var (
	icSearch  = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round"><circle cx="11" cy="11" r="8"/><path d="m21 21-4.3-4.3"/></svg>`))
	icRefresh = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round"><path d="M3 12a9 9 0 0 1 9-9 9.75 9.75 0 0 1 6.74 2.74L21 8"/><path d="M21 3v5h-5"/><path d="M21 12a9 9 0 0 1-9 9 9.75 9.75 0 0 1-6.74-2.74L3 16"/><path d="M3 21v-5h5"/></svg>`))
	icArrowUp = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round"><path d="m5 12 7-7 7 7"/><path d="M12 19V5"/></svg>`))
	icClose   = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round"><path d="M18 6 6 18"/><path d="m6 6 12 12"/></svg>`))
	icEdit    = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"><path d="M21.174 6.812a1 1 0 0 0-3.986-3.987L3.842 16.174a2 2 0 0 0-.5.83l-1.321 4.352a.5.5 0 0 0 .623.622l4.353-1.32a2 2 0 0 0 .83-.497z"/><path d="m15 5 4 4"/></svg>`))
	// 认证图标用标准 lucide key（环 + 斜杆 + 齿）：竖向钥匙在 14px 下
	// 更像图钉，辨认度反而变差。
	icKey        = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"><path d="m15.5 7.5 3 3L22 7l-3-3"/><path d="m21 2-9.6 9.6"/><circle cx="7.5" cy="15.5" r="5.5"/></svg>`))
	icLock       = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"><rect width="18" height="11" x="3" y="11" rx="2" ry="2"/><path d="M7 11V7a5 5 0 0 1 10 0v4"/></svg>`))
	icSettings   = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round"><path d="M21 4h-7"/><path d="M10 4H3"/><path d="M21 12h-9"/><path d="M8 12H3"/><path d="M21 20h-5"/><path d="M12 20H3"/><path d="M14 2v4"/><path d="M8 10v4"/><path d="M16 18v4"/></svg>`))
	icFolderView = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"><path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2Z"/></svg>`))
	icDiffView   = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"><circle cx="18" cy="18" r="3"/><circle cx="6" cy="6" r="3"/><path d="M13 6h3a2 2 0 0 1 2 2v7"/><path d="M11 18H8a2 2 0 0 1-2-2V9"/></svg>`))
	icPanelRight = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"><rect width="18" height="18" x="3" y="3" rx="2"/><path d="M15 3v18"/></svg>`))
)

// drawSearchIcon 画放大镜（全局搜索入口）：lucide search。
func drawSearchIcon(p *ui.Painter, r ui.Rect, color s.Color) {
	p.Icon(icSearch, r, color)
}

// drawRefreshIcon 画刷新图标：lucide refresh-cw 双弧双向（经典刷新认知）。
func drawRefreshIcon(p *ui.Painter, r ui.Rect, color s.Color) {
	p.Icon(icRefresh, r, color)
}

// drawArrowUpIcon 画向上箭头（目录选择器的上级）：lucide arrow-up。
func drawArrowUpIcon(p *ui.Painter, r ui.Rect, color s.Color) {
	p.Icon(icArrowUp, r, color)
}

// drawCloseIcon 画移除叉号：lucide x。
func drawCloseIcon(p *ui.Painter, r ui.Rect, color s.Color) {
	p.Icon(icClose, r, color)
}

// drawSettingsIcon 画设置入口图标（lucide sliders-horizontal，三条滑杆）。
func drawSettingsIcon(p *ui.Painter, r ui.Rect, color s.Color) {
	p.Icon(icSettings, r, color)
}

// drawFilesViewIcon / drawDiffViewIcon 是左栏视图切换按钮的目标视图图标：
// diff 视图显示文件图标（点击切到文件列表），文件视图显示 diff 图标。
func drawFilesViewIcon(p *ui.Painter, r ui.Rect, color s.Color) {
	p.Icon(icFolderView, r, color)
}

func drawDiffViewIcon(p *ui.Painter, r ui.Rect, color s.Color) {
	p.Icon(icDiffView, r, color)
}

// drawPanelRightIcon 画顶栏右栏开关图标（lucide panel-right）。
func drawPanelRightIcon(p *ui.Painter, r ui.Rect, color s.Color) {
	p.Icon(icPanelRight, r, color)
}

// toolbarIconInset 把 24px 按钮的图标收进 15px：12px 正文的 1.25 倍，
// 与 lucide 2.4 描边缩放后 1.5px 的实际线宽配套。
const toolbarIconInset float32 = 4.5

// iconButton 是顶栏/面板头的 24px 图标按钮：悬停底色并提亮图标、tooltip、
// 自绘图标；禁用时图标降透明度（自绘不吃框架的禁用观感）。inkInset 收窄
// 实际绘制的墨迹范围，按钮点击区仍保持 24px。
func iconButton(tk tokens, key, label, tooltip string, disabled bool, inkInset float32, draw func(*ui.Painter, ui.Rect, s.Color)) ui.Element {
	btn := ui.ButtonBase().Label(label).Disabled(disabled).
		Style(s.Width(24), s.Height(24), s.Radius(tk.RowRadius), s.NoShrink(true),
			s.Hover(s.Background(tk.SurfaceHover))).Key(key)
	btn.Tooltip(tooltip)
	col := tk.Muted
	if disabled {
		col = tk.Muted.Alpha(0.4)
	}
	return btn.Draw(func(p *ui.Painter, r ui.Rect) {
		color := col
		// 自绘图标不经过 style.TextColor，hover 提亮要在绘制时读状态
		// （hover 变化本身会触发重绘）。
		if !disabled && p.Hovered() {
			color = tk.Text
		}
		if inkInset > 0 {
			r = ui.Rect{X: r.X + inkInset, Y: r.Y + inkInset, W: r.W - 2*inkInset, H: r.H - 2*inkInset}
		}
		draw(p, r, color)
	})
}

// drawCaretDown 画实心下指小三角（split button 的下拉 caret）。
func drawCaretDown(p *ui.Painter, r ui.Rect, color s.Color) {
	pad := float32(1)
	cx := r.X + r.W/2
	var path ui.Path
	path.MoveTo(r.X+pad, r.Y+pad).
		LineTo(r.X+r.W-pad, r.Y+pad).
		LineTo(cx, r.Y+r.H-pad).
		Close()
	p.FillPath(&path, color)
}

// badge 是小号灰底圆角徽标（分区名、分支名、引用标签）。SingleLine+ClipX
// 让它在受限容器里收缩出省略号，而不是用 min-content 把兄弟挤出去。
func badge(text string) ui.Element {
	tk := appTokens()
	return ui.Text(text).Style(s.FontSize(tk.FontXS), s.TextColor(tk.Muted), s.Background(tk.Surface), s.Padding(2, 6), s.Radius(tk.BadgeRadius), s.SingleLine(true), s.Overflow(s.ClipX))
}

// dirShowDiffCheckbox 是主区内容头部的「查看 diff」开关：openFile 按它
// 分流，翻转时已打开的内容跟随切换（retargetOpened）。默认不勾选——
// 进目录先看原内容；只在开关管辖的内容上显示（带改动的文件、目录入口
// 的 diff），调用方负责守卫。偏好是全局的：显式翻转即落盘，所有 tab 共用。
func (ws *workspace) dirShowDiffCheckbox() {
	prefs := ws.diffPrefs()
	show := ui.NewSignal(prefs.ShowDiff)
	ui.Checkbox(show, "查看 diff")
	ui.Watch(show.Get, func(v, _ bool) {
		if v == prefs.ShowDiff {
			return
		}
		prefs.ShowDiff = v
		ws.app.saveConfig()
		ws.retargetOpened()
	})
}

// mdPreviewSwitch 是 Markdown 渲染模式的开关（预览 / 源码或差异）：
// 用开关（Segmented）而不是改文案的按钮——按钮文案随状态跳变会让工具栏
// 宽度与按钮位置都在动。开关只表达两个稳定选项，不含进行中状态。
// 下标与标签顺序绑定：index 0 是 preview，1 是 other，所以 mdPreview 为真
// 对应下标 0。
func (ws *workspace) mdPreviewSwitch(preview, other string) {
	modeVal := 1
	if ws.mdPreview {
		modeVal = 0
	}
	mode := ui.NewSignal(modeVal)
	ui.Segmented(mode, preview, other).Key("md-preview")
	ui.Watch(mode.Get, func(v, _ int) {
		if (v == 0) == ws.mdPreview {
			return
		}
		ws.mdPreview = v == 0
		ws.bumpMain()
	})
}

// layoutSwitch 是统一/分栏的分段切换控件：主 diff 与历史详情共用同一个
// 全局布局偏好，调用方负责在显式切换后落盘。
func layoutSwitch(seg *ui.Signal[int]) {
	ui.Segmented(seg, "统一", "分栏").Key("diff-layout").Label("diff 布局")
}

// diffLayoutSwitch 是统一/分栏的全局偏好切换：主 diff 与历史详情都用它，
// 显式切换即写内存并落盘，所有视图/所有 tab 随即生效。
func (ws *workspace) diffLayoutSwitch() {
	prefs := ws.diffPrefs()
	layout := ui.NewSignal(prefs.Layout)
	layoutSwitch(layout)
	ui.Watch(layout.Get, func(v, _ int) {
		if v == prefs.Layout {
			return
		}
		prefs.Layout = v
		ws.app.saveConfig()
		if ws.mainTab == 1 {
			// 详情里每个 DiffView 都会随 detailRev 重挂；框架负责同一
			// DiffState 的重挂绘制，这里只落布局。
			for i := range ws.hist.diffs {
				ws.hist.diffs[i].Layout = diffLayout(v)
			}
			ws.bumpHistDetail()
			return
		}
		if ws.diffv.ed != nil {
			ws.diffv.ed.Layout = diffLayout(v)
		}
		ws.bumpMain()
	})
}

// markdownPreview 是 Markdown 预览的统一容器（diff 预览与文件查看共用）：
// 内边距给正文留白，贴边滚动的长文没法读；水平 24 同时包住滚动条轨道宽。
// scroll 归已打开会话所有：重载换新内容重建 ScrollView 时，TrackScroll 把
// 滚动位置还原到上一帧（新内容更短则贴底），不把预览甩回顶部。
func markdownPreview(src string, opts *markdown.Options, scroll *ui.ScrollState) {
	sv := ui.ScrollView()
	if scroll != nil {
		sv = sv.TrackScroll(scroll)
	}
	sv.Style(s.Width(s.Fill), s.Grow(1), s.Padding(16, 24)).Children(func() {
		markdown.View(src, opts)
	})
}

// emptyState 是居中的空态提示：一行主文案 + 一行可选副文案。
func emptyState(title, hint string) ui.Element {
	tk := appTokens()
	return ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(4)).Children(func() {
		ui.Text(title).Style(s.TextColor(tk.Muted), s.FontSize(tk.FontMD))
		if hint != "" {
			ui.Text(hint).Style(s.TextColor(tk.Muted), s.FontSize(tk.FontSM))
		}
	})
}

// 断线态的共享文案与动作：顶栏徽标与内容区空态共用同一份，避免两处
// 文案漂移（统一用 GLOSSARY 的「重新连接」）。
const (
	connDownTitle      = "连接已断开"
	connReconnectLabel = "重新连接"
)

// connDownHint 是断线态的解释行：带连接目标，说明重连后会话保留。
func connDownHint(ws *workspace) string {
	if ws.remote == nil {
		return "网络中断或服务器重启，重连后可继续查看"
	}
	return "无法连接 " + remoteBadge(ws.remote) + "，重连后会话内容保留"
}

// reconnectButton 是断线态的主动作（空态用；顶栏紧凑徽标用 ButtonBase）。
func (ws *workspace) reconnectButton() ui.Element {
	return ui.Button(connReconnectLabel).OnClick(func() { ws.reconnectManually() })
}

// remoteDisconnectState 是断线态的内容区空态：重连中显示 spinner，
// 自动重连用尽显示原因与重连入口（密钥档案直接重跑，密码档案开密码
// 模态）。空态视图（主区/diff 列表/目录列表）优先展示它，避免把断线
// 呈现成「没有仓库」这类误导性空态。
func remoteDisconnectState(ws *workspace) ui.Element {
	tk := appTokens()
	return ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(10)).Children(func() {
		if ws.conn == connReconnecting {
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Spinner().Style(s.Width(16), s.Height(16))
				ui.Text("重连中…").Style(s.TextColor(tk.Muted), s.FontSize(tk.FontMD))
			})
			return
		}
		ui.Text(connDownTitle).Style(s.TextColor(tk.Danger), s.FontSize(tk.FontMD), s.FontWeight(600))
		ui.Text(connDownHint(ws)).Style(s.TextColor(tk.Muted), s.FontSize(tk.FontSM))
		ws.reconnectButton()
	})
}

// loadingState 是内容区的加载态：中心 spinner 动画 + 文案，文件/diff
// 点击后落地前的占位（切换先过去，内容后到）。
func loadingState() ui.Element {
	tk := appTokens()
	return ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(8)).Children(func() {
		ui.Spinner().Style(s.Width(16), s.Height(16))
		ui.Text("加载中…").Style(s.TextColor(tk.Muted), s.FontSize(tk.FontSM))
	})
}

// leftViewToggle 是左栏头行右上角的视图切换图标按钮：图标表达期望结果
// （点击后切到的目标视图），不是当前视图——diff 视图显示文件图标，文件视图
// 显示 diff 图标；tooltip 与图标同指目标。与 diff 的树/列表布局按钮并排，
// 各自吃掉点击、互不触发。隐藏视图不构建，读到切换才激活目录数据。
func leftViewToggle(ws *workspace) {
	tk := appTokens()
	view := ws.leftViewSig.Peek()
	hint := "切换到文件列表"
	if view == leftViewFiles {
		hint = "切换到 diff 视图"
	}
	iconButton(tk, "left-view-toggle", "切换左栏视图", hint, false, toolbarIconInset,
		func(p *ui.Painter, r ui.Rect, col s.Color) {
			if view == leftViewFiles {
				drawDiffViewIcon(p, r, col)
			} else {
				drawFilesViewIcon(p, r, col)
			}
		}).OnClick(func() {
		if view == leftViewFiles {
			ws.setLeftView(leftViewDiff)
			return
		}
		ws.setLeftView(leftViewFiles)
	})
}

// layoutToggle 是 diff 列表布局的图标按钮，嵌在 diff 面板头行：点击在
// 层级树（默认）与平铺列表间切换，图标跟随当前展示的结构。按钮是行内
// 独立可点元素，吃掉自己的点击，不触发所在行的其他交互（同侧栏行披露
// 三角的拦截语义）。
func layoutToggle(ws *workspace) {
	tk := appTokens()
	layout := ws.tree.layoutSig.Peek()
	// tooltip 说动作不说状态：图标表达当前结构，tooltip 告诉点击后会得到什么
	hint := "切换为平铺列表"
	if layout {
		hint = "切换为层级树"
	}
	iconButton(tk, "layout-toggle", "切换列表布局", hint, false, 0,
		func(p *ui.Painter, r ui.Rect, col s.Color) {
			if layout {
				drawListIcon(p, r, col)
			} else {
				drawTreeIcon(p, r, col)
			}
		}).OnClick(func() {
		layout = !layout
		ws.setTreeLayout(layout)
	})
}

// drawTreeIcon 画层级树图标：根节点圆点沿干线向下，两道枝线接到缩进的
// 子节点（与 sideRowView 的树形缩进结构对应）。节点用圆点——方点与描边
// 线同框显得又硬又挤；干线与枝线同色同宽，接缝处叠描即成干净拐角。
func drawTreeIcon(p *ui.Painter, r ui.Rect, color s.Color) {
	x0, y0 := r.X+4, r.Y+4
	// 根节点略大于子节点：层级差一眼可读；干线沿它的竖直中心往下走
	root := ui.Path{}
	root.Circle(x0+2, y0+2.5, 2)
	p.FillPath(&root, color)
	spineX := x0 + 2
	var path ui.Path
	path.MoveTo(spineX, y0+5).LineTo(spineX, y0+14).
		MoveTo(spineX, y0+9.5).LineTo(x0+7, y0+9.5).
		MoveTo(spineX, y0+14).LineTo(x0+7, y0+14)
	p.StrokePath(&path, 1.5, color)
	// 子节点圆心在枝线的延长线上：枝线画到圆的左缘，不穿进圆里
	for _, dy := range []float32{9.5, 14} {
		c := ui.Path{}
		c.Circle(x0+8.75, y0+dy, 1.75)
		p.FillPath(&c, color)
	}
}

// drawListIcon 画平铺列表图标：三行「圆点 + 横线」（列表布局的整宽行）。
// 圆点与树形图标的节点同形，一对图标是同一族。
func drawListIcon(p *ui.Painter, r ui.Rect, color s.Color) {
	x0, y0 := r.X+4, r.Y+4
	var path ui.Path
	for _, dy := range []float32{2.5, 8, 13.5} {
		d := ui.Path{}
		d.Circle(x0+1.5, y0+dy, 1.5)
		p.FillPath(&d, color)
		path.MoveTo(x0+5.5, y0+dy).LineTo(x0+16, y0+dy)
	}
	p.StrokePath(&path, 1.5, color)
}

// imageZoom 是 zoomImageView 的缩放/平移状态：scale=1 即「适配元素框」（与
// ui.Image Fit(Contain) 同基准），x/y 是内容相对居中位置的平移（DIP）。
// 状态归调用方持有：多个视图传同一指针即联动（diff 并排两列）；交互中的
// 拖拽跟踪也在这里——构建闭包每次视图重建都会重跑，局部变量活不过相邻两次事件。
type imageZoom struct {
	scale, x, y float32
	// rev 是交互版本：Draw 只画不跟状态，联动视图（diff 并排两列）各自
	// Watch 它后 Repaint。
	rev *ui.Signal[int]
	// w/h 是视口尺寸，由 Draw 按实际布局矩形更新：绘制发生在布局之后，
	// 同一帧即为权威值。曾用 build 期 Bounds 缓存（滞后一个 pass），
	// 图片刚显示的第一次滚轮/按键读到 0 被静默吞掉（实抓）
	w, h float32
	// 拖拽进行中的跟踪：上次指针位置与本次按下的累计位移（双击判定位移）
	dragOn, dragMoved bool
	dragLastX         float32
	dragLastY         float32
	dragDist          float32
}

// reset 回到适配态。
func (z *imageZoom) reset() {
	z.scale, z.x, z.y = 1, 0, 0
}

// changed 让所有共享该状态的图片视图重绘。
func (z *imageZoom) changed() {
	if z.rev == nil {
		z.rev = ui.NewSignal(0)
	}
	z.rev.Set(z.rev.Peek() + 1)
}

const (
	imageZoomMax       float32 = 8    // 缩放上限（倍）：足够像素级查看
	imageZoomWheelStep float32 = 1.25 // 鼠标滚轮一格/键盘 +− 的缩放步进
	imageZoomPanStep   float32 = 40   // 方向键一步的平移量（DIP）
)

// zoomImageView 在调用方给定的固定区域内渲染一张可交互图片：鼠标滚轮一格与
// 捏合（InputZoom，触控板双指/Windows Ctrl+滚轮）缩放、按住拖拽与触控板
// 双指滚动平移、双击重置回适配；点击或 Tab 聚焦后方向键平移、+/− 缩放、
// 0 重置（滚轮与捏合走指针命中，本就不需要焦点）。handle 非 nil 时绑定
// 控件身份，调用方 Focus() 可把键盘焦点请求到图片上。事件与钳制逻辑按
// 官方 ui/mobile.Zoomable 的桌面版改法：滚轮格是缩放（适配态无法平移），
// Precise 滚动 scale=1 时放行给外层滚动容器。
func zoomImageView(bm *ui.Bitmap, zoom *imageZoom, handle *ui.Element, label string) {
	if zoom.scale <= 0 {
		zoom.scale = 1
	}
	if zoom.rev == nil {
		zoom.rev = ui.NewSignal(0)
	}
	w0, h0 := bm.Size()
	bw, bh := float32(w0), float32(h0)
	// Focusable：点击即收焦点（框架 pointerDown 把焦点给命中链上第一个
	// 可聚焦元素），键盘控制无需再点一次
	box := ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Overflow(s.Clip)).Role(ui.RoleImage).Focusable().Label(label)
	if handle != nil {
		box = box.Ref(handle)
	}
	// 视图只构建一次，Draw 不跟踪普通字段：缩放/平移状态变化后由这里
	// 主动重绘；并排两列共享同一状态，两个视图都会收到。
	ui.Watch(zoom.rev.Get, func(int, int) { box.Repaint() })
	clamp := func() {
		zoom.scale = max(1, min(zoom.scale, imageZoomMax))
		// 平移极限=图片超出视口的一半：不足视口宽/高的轴钳回居中
		fw, fh := fitSize(bw, bh, zoom.w, zoom.h)
		mx := max(0, (fw*zoom.scale-zoom.w)/2)
		my := max(0, (fh*zoom.scale-zoom.h)/2)
		zoom.x = max(-mx, min(zoom.x, mx))
		zoom.y = max(-my, min(zoom.y, my))
	}
	// zoomAt 以给定点为锚缩放：锚点下的内容点保持原位（官方 Zoomable 同式）
	zoomAt := func(factor, px, py float32) {
		k := max(1, min(zoom.scale*factor, imageZoomMax)) / zoom.scale
		zoom.x = px - (px-zoom.x)*k
		zoom.y = py - (py-zoom.y)*k
		zoom.scale *= k
		clamp()
	}
	ready := func() bool { return zoom.w > 0 && zoom.h > 0 }
	box.OnKey(func(ev ui.KeyEvent) bool {
		if !ready() {
			return false
		}
		// 键盘只在焦点恰在本元素时到达（框架 focusHandler 派发规则）。
		// 平移是视口语义：方向键移动视口，与触控板滚动同向
		switch ev.Key {
		case ui.KeyLeft:
			zoom.x += imageZoomPanStep
			clamp()
		case ui.KeyRight:
			zoom.x -= imageZoomPanStep
			clamp()
		case ui.KeyUp:
			zoom.y += imageZoomPanStep
			clamp()
		case ui.KeyDown:
			zoom.y -= imageZoomPanStep
			clamp()
		case ui.KeyEqual: // 美式布局的 + 即 Shift+Equal，忽略修饰键
			zoomAt(imageZoomWheelStep, 0, 0) // 键盘缩放锚在视口中心
		case ui.KeyMinus:
			zoomAt(1/imageZoomWheelStep, 0, 0)
		case ui.Key0:
			zoom.reset()
		default:
			return false // 其余按键放行：Tab 可离开，应用快捷键不受影响
		}
		zoom.changed()
		return true
	})
	box.OnPinch(func(ev ui.Pinch) {
		if ready() {
			zoomAt(ev.Scale, ev.X-zoom.w/2, ev.Y-zoom.h/2)
			zoom.changed()
		}
	})
	box.OnScroll(func(ev ui.ScrollEvent) bool {
		if !ready() {
			return false
		}
		if ev.Precise {
			if zoom.scale <= 1 {
				return false // 适配态没有可平移的内容
			}
			zoom.x -= ev.DX
			zoom.y -= ev.DY
			clamp()
			zoom.changed()
			return true
		}
		// 鼠标滚轮一格=缩放，向上滚（DY<0）放大
		step := 1 / imageZoomWheelStep
		if ev.DY < 0 {
			step = imageZoomWheelStep
		}
		zoomAt(step, ev.X-zoom.w/2, ev.Y-zoom.h/2)
		zoom.changed()
		return true
	})
	box.OnPointer(func(ev ui.PointerEvent) {
		if !ready() {
			return
		}
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button != 0 {
				return
			}
			if ev.Clicks == 2 {
				zoom.reset()
				zoom.dragOn = false
				zoom.changed()
				return
			}
			// 收下按下以捕获后续移动/抬起
			zoom.dragOn = true
			zoom.dragMoved = false
			zoom.dragDist = 0
			zoom.dragLastX, zoom.dragLastY = ev.X, ev.Y
		case ui.PointerMove:
			if !zoom.dragOn {
				return
			}
			dx, dy := ev.X-zoom.dragLastX, ev.Y-zoom.dragLastY
			zoom.dragDist += abs32(dx) + abs32(dy)
			if zoom.dragDist > 4 {
				zoom.dragMoved = true
			}
			zoom.dragLastX, zoom.dragLastY = ev.X, ev.Y
			zoom.x += dx
			zoom.y += dy
			clamp()
			zoom.changed()
		case ui.PointerRelease, ui.PointerCancel:
			zoom.dragOn = false
		}
	})
	box.Draw(func(p *ui.Painter, r ui.Rect) {
		if r.W <= 0 || r.H <= 0 {
			return
		}
		// 布局后的真实矩形：事件期用它算锚点与钳制（同一帧即权威值）
		zoom.w, zoom.h = r.W, r.H
		// 基准 contain 矩形以框中心放大 scale 倍再平移；超出元素框的
		// 部分由 Clip 裁掉（paintFn 不受元素框裁剪，须自己裁）
		fw, fh := fitSize(bw, bh, r.W, r.H)
		dst := ui.Rect{
			X: r.X + r.W/2 - fw*zoom.scale/2 + zoom.x,
			Y: r.Y + r.H/2 - fh*zoom.scale/2 + zoom.y,
			W: fw * zoom.scale,
			H: fh * zoom.scale,
		}
		p.Clip(r, 0, func() {
			p.ImageRegion(bm, ui.Rect{}, dst, ui.ImageOptions{})
		})
	})
}

// abs32 float32 绝对值（math.Abs 的 float32 直写，避免来回转换）。
func abs32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

// fitSize contain 适配：bw×bh 保持比例装进 w×h 的最大显示尺寸。
func fitSize(bw, bh, w, h float32) (float32, float32) {
	if bw <= 0 || bh <= 0 || w <= 0 || h <= 0 {
		return 0, 0
	}
	k := min(w/bw, h/bh)
	return bw * k, bh * k
}
