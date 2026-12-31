package main

import (
	"sort"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"zhimareview/internal/git"
)

// widgets 是应用内复用的界面模式。新组件先看这里有没有现成的。

// sideRow 是侧栏树（改动树与目录树）拍平后的通用渲染行。
// 两棵树共用行类型与渲染；数据源不同，拍平各自做（rebuildChangeRows / rebuildDirRows）。
type sideRow struct {
	id        string           // 展开态与选中跟随的身份：改动树是 cd:/cf: 前缀 id，目录树是 abs 路径
	label     string           // 显示名；列表布局是仓库相对完整路径
	labelLive func(int) string // 非 nil 时替代 label 的文本绑定（参数为行深度，搜索内容行按当前行宽保证命中可见）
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
	// kids 是 TreeBase 视图的子节点；nil 表示叶子，非 nil 空切片表示空文件夹（有展开箭头）
	kids []*sideRow
	// treeDepthOffset 抵消合成父节点（改动树分区组标题）带来的深度偏移
	treeDepthOffset int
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
func treeList[V ui.ListValue[sideRow]](l *selList, key, label string, rows V, peek func() []sideRow, rowView func(sideRow, ui.ListRow), onOpen func(sideRow)) *ui.ListElement[sideRow, string] {
	tk := appTokens()
	lst := ui.List(rows, func(r sideRow) string { return r.id }, func(r sideRow, lr ui.ListRow) {
		rowView(r, lr)
		el := lr.Element()
		cancelTransientRowSelection(el, l.sel, r.id)
		el.OnClick(func() {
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
	lst.Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(func() s.Edges { return s.Pad(0, tk.ScrollbarGutter()) }))
	lst.Key(key).Label(label)
	return lst
}

// setKeySignature 把展开集合压成 Watch 可比较的字符串签名（Keys 无顺序）。
func setKeySignature(set *ui.Set[string]) string {
	if set == nil {
		return ""
	}
	keys := set.Keys()
	sort.Strings(keys)
	return strings.Join(keys, "\x00")
}

// sideTree 装配一棵基于官方 TreeBase 的侧栏树：TreeBase 负责 RoleTree /
// RoleTreeItem、左右键折叠展开、键入查找与虚拟化；行外观仍由 sideTreeRowView
// 负责（缩进、矢量箭头与文件夹图标保持既有观感）。expanded 是树自己的展开
// 集合，调用方用 Watch 把用户开合同步回模型。
func sideTree[V ui.ListValue[*sideRow]](l *selList, key, label string, roots V, expanded *ui.Set[string], peek func() []sideRow, rowView func(*sideRow, ui.TreeRow), onOpen func(*sideRow)) *ui.TreeElement[*sideRow, string] {
	tk := appTokens()
	lst := ui.TreeBase(roots, func(r *sideRow) string { return r.id }, func(r *sideRow) []*sideRow {
		if r.header || r.branch {
			return r.kids
		}
		return nil
	}, func(r *sideRow, tr ui.TreeRow) {
		rowView(r, tr)
		el := tr.Element()
		cancelTransientRowSelection(el, l.sel, r.id)
		el.OnClick(func() {
			onOpen(r)
			l.sel.Set("")
		})
	}).Select(l.sel).Expanded(expanded).
		RowLabel(func(r *sideRow) string { return r.label })
	// 回车单独处理，不挂 OnActivate：后者同时听双击，会和行点击重复触发同一动作。
	lst.OnKey(func(ev ui.KeyEvent) bool {
		if ev.Key != ui.KeyEnter || ev.Mods != 0 {
			return false
		}
		id := l.sel.Peek()
		for _, r := range peek() {
			if r.id != id {
				continue
			}
			onOpen(&r)
			l.sel.Set("")
			return true
		}
		return false
	})
	// TreeBase 无外观，不像 ui.List 自带滚动容器的 Overflow(Scroll)：
	// 必须由调用方补上，否则虚拟列表不裁剪（滚动后的行会画到容器外），
	// 滚动条也不绘制。
	lst.Style(s.Width(s.Fill), s.Height(s.Fill), s.Overflow(s.Scroll), s.Padding(func() s.Edges { return s.Pad(0, tk.ScrollbarGutter()) }))
	lst.Key(key).Label(label)
	return lst
}

// sideTreeRowView 是 TreeBase 树的整行内容：使用 TreeRow 的 Depth / Expanded /
// HasChildren，并由行内箭头调用 Toggle；其余视觉与 sideRowView 对齐。
func sideTreeRowView(tr ui.TreeRow, row *sideRow, open func() bool, menu func(*ui.Menu), hl *ui.TextHighlight) {
	tk := appTokens()
	depth := tr.Depth() - row.treeDepthOffset
	if depth < 0 {
		depth = 0
	}
	selectedOrOpen := func() bool { return tr.Selected() || open() }
	line := ui.Row().Style(s.Width(s.Fill), s.Height(tk.RowH),
		s.Gap(sideRowGap), s.Align(s.Center), s.Radius(tk.RowRadius),
		s.When(selectedOrOpen, s.Background(tk.Selection)),
		s.When(func() bool { return row.header && !selectedOrOpen() }, s.Background(tk.Surface)))
	if menu != nil {
		line.ContextMenu(menu)
	}
	color := tk.Text
	switch {
	case row.branch && row.count == 0 && !row.nameHit:
		color = tk.Muted
	case !row.branch && row.rank > 0:
		color = tk.rankColor(row.rank)
	}
	line.Children(func() {
		if row.header {
			// 箭头是行内装饰点击热区，不单独进入 Tab/无障碍树：TreeBase 的树条目
			// 本身报告展开态，键盘用 Right/Left 开合（docs tree.md）。
			caret := ui.Box().Style(s.Width(tk.LetterW), s.Height(tk.LetterW), s.NoShrink(true))
			caret.Children(func() {
				ui.DynamicOn(func() bool { return tr.Expanded() }, func(expanded bool) {
					ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Draw(func(p *ui.Painter, r ui.Rect) {
						cx, cy, d := r.X+r.W/2, r.Y+r.H/2, float32(5)
						var path ui.Path
						if expanded {
							path.MoveTo(cx-d, cy-d/2).LineTo(cx, cy+d/2).LineTo(cx+d, cy-d/2)
						} else {
							path.MoveTo(cx-d/2, cy-d).LineTo(cx+d/2, cy).LineTo(cx-d/2, cy+d)
						}
						p.StrokePath(&path, 2, tk.Muted)
					})
				})
			})
			caret.OnClick(tr.Toggle)
			ui.Text(row.label).Style(s.FontSize(tk.FontSM), s.FontWeight(600), s.TextColor(tk.Muted), s.Grow(1), s.SingleLine(true), s.Overflow(s.ClipX))
			ui.Textf("%d", row.count).Style(s.FontSize(tk.FontXS), s.TextColor(tk.Muted))
			return
		}
		if depth > 0 {
			ui.Box().Style(s.Width(func() float32 { return float32(depth) * tk.Indent() }), s.NoShrink(true))
		}
		if row.branch {
			a := ui.Box().Style(s.Width(tk.LetterW), s.Height(tk.LetterW), s.NoShrink(true))
			a.Children(func() {
				ui.DynamicOn(func() bool { return tr.Expanded() }, func(expanded bool) {
					ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Draw(func(p *ui.Painter, r ui.Rect) {
						drawFolderIcon(p, r, expanded, tk.Muted)
					})
				})
			})
			a.OnClick(tr.Toggle)
		}
		if row.letter != "" {
			ui.Text(row.letter).Style(s.FontSize(tk.FontSM), s.FontWeight(600), s.TextColor(color), s.Width(tk.LetterW))
		}
		var label ui.Element
		if row.labelLive != nil {
			label = ui.Text(func() string { return row.labelLive(depth) })
		} else {
			label = ui.Text(row.label)
		}
		label.Style(s.FontSize(tk.FontLG), s.TextColor(color), s.Grow(1), s.SingleLine(true), s.Overflow(s.ClipX))
		if hl != nil {
			label.HighlightText(hl)
		}
		if row.branch && row.count > 0 {
			ui.Textf("%d", row.count).Style(s.FontSize(tk.FontSM), s.TextColor(tk.Muted))
		}
	})
}

// cancelTransientRowSelection 处理「按下后拖出行外再松开」：List.Select 在
// 按下时就把行写进选区信号，而盒外松手不会触发该行 OnClick，选区清不掉，
// 会与当前打开会话的高亮同时留在屏幕上（看起来像多选）。这里在指针移出
// 或行外松开/取消时撤销该瞬时选区，恢复「按下与松开都落在同一盒内才触发」。
// 触摸由 List 自己的 slop 与滚动接管，不走这条指针语义。
func cancelTransientRowSelection(el ui.Element, sel *ui.Signal[string], key string) {
	pressed := false
	el.OnPointer(func(ev ui.PointerEvent) {
		if ev.Pointer == ui.PointerTouch {
			return
		}
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button == 0 {
				pressed = true
			}
		case ui.PointerMove:
			if pressed && !el.Bounds().Contains(ev.Window) && sel.Peek() == key {
				sel.Set("")
			}
		case ui.PointerRelease, ui.PointerCancel:
			if pressed && sel.Peek() == key && (ev.Kind == ui.PointerCancel || !el.Bounds().Contains(ev.Window)) {
				sel.Set("")
			}
			pressed = false
		}
	})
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
		s.When(func() bool { return r.Selected() || open() }, s.Background(tk.Selection)),
		s.When(func() bool { return row.header && !(r.Selected() || open()) }, s.Background(tk.Surface)))
	if menu != nil {
		line.ContextMenu(menu)
	}
	// 目录行不着状态色（改动状态看文件行的字母与文件名）；空目录/空仓库
	// 弱化显示；文件行带改动时文件名字母按状态着色（与之前一致）。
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
			ui.Box().Style(s.Width(func() float32 { return float32(row.depth) * tk.Indent() }), s.NoShrink(true))
		}
		if row.branch {
			a := ui.ButtonBase().Label(headerToggleLabel(row)).Style(s.Width(tk.LetterW), s.Height(tk.LetterW)).Children(func() {
				ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Draw(func(p *ui.Painter, r ui.Rect) {
					drawFolderIcon(p, r, row.open, tk.Muted)
				})
			})
			a.OnClick(func() {
				toggle()
			})
		}
		// 状态字母：文件行常驻；branch 行（搜索结果的内容命中文件）
		// 也有状态，排在箭头后同一字母列，与文件名字同色。
		if row.letter != "" {
			ui.Text(row.letter).Style(s.FontSize(tk.FontSM), s.FontWeight(600), s.TextColor(color), s.Width(tk.LetterW))
		}
		// 无字母的文件行（目录列表里未改动的文件）不放占位：名字前移到箭头列位置
		var label ui.Element
		if row.labelLive != nil {
			depth := row.depth
			label = ui.Text(func() string { return row.labelLive(depth) })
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
	icEdit    = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round"><path d="M21.174 6.812a1 1 0 0 0-3.986-3.987L3.842 16.174a2 2 0 0 0-.5.83l-1.321 4.352a.5.5 0 0 0 .623.622l4.353-1.32a2 2 0 0 0 .83-.497z"/><path d="m15 5 4 4"/></svg>`))
	// 认证图标用标准 lucide key（环 + 斜杆 + 齿）：竖向钥匙在 14px 下
	// 更像图钉，辨认度反而变差。
	icKey        = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round"><path d="m15.5 7.5 3 3L22 7l-3-3"/><path d="m21 2-9.6 9.6"/><circle cx="7.5" cy="15.5" r="5.5"/></svg>`))
	icLock       = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round"><rect width="18" height="11" x="3" y="11" rx="2" ry="2"/><path d="M7 11V7a5 5 0 0 1 10 0v4"/></svg>`))
	icSettings   = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round"><path d="M21 4h-7"/><path d="M10 4H3"/><path d="M21 12h-9"/><path d="M8 12H3"/><path d="M21 20h-5"/><path d="M12 20H3"/><path d="M14 2v4"/><path d="M8 10v4"/><path d="M16 18v4"/></svg>`))
	icPanelRight = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round"><rect width="18" height="18" x="3" y="3" rx="2"/><path d="M15 3v18"/></svg>`))
	icAlert      = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="10"/><path d="M12 8v4"/><path d="M12 16h.01"/></svg>`))
	icBranch     = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round"><line x1="6" x2="6" y1="3" y2="15"/><circle cx="18" cy="6" r="3"/><circle cx="6" cy="18" r="3"/><path d="M18 9a9 9 0 0 1-9 9"/></svg>`))
	// 左栏差异视图的平铺列表开关（lucide list）。
	icList = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round"><path d="M8 6h13"/><path d="M8 12h13"/><path d="M8 18h13"/><path d="M3 6h.01"/><path d="M3 12h.01"/><path d="M3 18h.01"/></svg>`))
	// 左栏文件视图的 flat 开关：目录加减号表示收起中间层级/压平目录链
	// （lucide folder-minus）。
	icCompress = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round"><path d="M9 13h6"/><path d="M20 20a2 2 0 0 0 2-2V8a2 2 0 0 0-2-2h-7.9a2 2 0 0 1-1.69-.9L9.6 3.9A2 2 0 0 0 7.93 3H4a2 2 0 0 0-2 2v13a2 2 0 0 0 2 2Z"/></svg>`))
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

// drawPanelRightIcon 画顶栏右栏开关图标（lucide panel-right）。
func drawPanelRightIcon(p *ui.Painter, r ui.Rect, color s.Color) {
	p.Icon(icPanelRight, r, color)
}

// toolbarIconInset 把 24px 按钮的图标收进 15px：12px 正文的 1.25 倍，
// 与 lucide 2.4 描边缩放后 1.5px 的实际线宽配套。
const toolbarIconInset float32 = 4.5

// iconButton 是顶栏/面板头的 24px 图标按钮：悬停底色并提亮图标、tooltip、
// 自绘图标；禁用时图标降透明度（自绘不吃框架的禁用观感）。inkInset 收窄
// 实际绘制的墨迹范围，按钮点击区仍保持 24px。disabled 接受信号/绑定函数，
// 禁用观感在绘制时读取 p.Disabled()，避免构建期把状态固化成常量。
func iconButton[V ui.BoolValue](tk tokens, key, label, tooltip string, disabled V, inkInset float32, draw func(*ui.Painter, ui.Rect, s.Color)) ui.Element {
	btn := ui.ButtonBase().Label(label).Disabled(disabled).
		Style(s.Width(24), s.Height(24), s.Radius(tk.RowRadius), s.NoShrink(true),
			s.Hover(s.Background(tk.SurfaceHover))).Key(key)
	btn.Tooltip(tooltip)
	return btn.Draw(func(p *ui.Painter, r ui.Rect) {
		color := tk.Muted
		if p.Disabled() {
			color = tk.Muted.Alpha(0.4)
		} else if p.Hovered() {
			// 自绘图标不经过 style.TextColor，hover 提亮要在绘制时读状态
			// （hover 变化本身会触发重绘）。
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
	// ui.Badge 自带 NoShrink(true)；不显式放开收缩会在行宽不足时
	// 把相邻的 message/作者列挤出重叠，必须 Shrink 让内容按比例让位。
	return ui.Badge(text).Style(s.FontSize(tk.FontXS), s.TextColor(tk.Muted), s.Background(tk.Surface), s.Padding(2, 6), s.Radius(tk.BadgeRadius), s.SingleLine(true), s.Overflow(s.ClipX), s.Shrink(1))
}

// layoutMode 是 diff 布局两档：统一 / 分栏（全局偏好，写入 config.json）。
type layoutMode int

const (
	layoutUnified layoutMode = iota
	layoutSplit
)

// sourcePreviewMode 是 Markdown 的源码 / 预览两档（会话态，不写配置）。
type sourcePreviewMode int

const (
	sourcePreviewSource sourcePreviewMode = iota
	sourcePreviewPreview
)

// layoutSwitch 是 diff 头部（含历史详情）的「统一 / 分栏」分段控件：
// 两档始终显示，按能力禁用；显式选择走 onSelect，其他 tab/入口改全局
// 布局偏好时经 onLayout 跟随重建。
func (ws *workspace) layoutSwitch(mode layoutMode, allowUnified, allowSplit bool, onSelect func(layoutMode), onLayout func(layoutMode)) {
	seg := ui.NewSignal(int(mode))
	ch := ui.Segmented(seg, "统一", "分栏")
	ch.Choice(int(layoutUnified)).Disabled(!allowUnified)
	ch.Choice(int(layoutSplit)).Disabled(!allowSplit)
	ch.Key("diff-layout").Label("diff 布局")
	first := true
	syncing := false
	ui.Watch(seg.Get, func(v, _ int) {
		if first {
			first = false
			return
		}
		if syncing {
			syncing = false
			return
		}
		if layoutMode(v) == mode {
			return
		}
		onSelect(layoutMode(v))
	})
	if onLayout != nil {
		firstLayout := true
		ui.Watch(ws.diffLayoutSignal().Get, func(v, _ int) {
			if firstLayout {
				firstLayout = false
				return
			}
			if seg.Peek() == v || syncing {
				return
			}
			// 其他 tab/入口改了全局布局：当前视图跟随并重建（本地选择时 seg
			// 已先变为目标值，因此不会和 onSelect 重复重建）。
			syncing = true
			seg.Set(v)
			onLayout(layoutMode(v))
		})
	}
}

// sourcePreviewSwitch 是 Markdown 的「源码 / 预览」分段控件：两档始终显示，
// 按能力禁用；只影响当前会话，不改全局布局偏好。
func (ws *workspace) sourcePreviewSwitch(mode sourcePreviewMode, enabled bool, onSelect func(sourcePreviewMode)) {
	seg := ui.NewSignal(int(mode))
	ch := ui.Segmented(seg, "源码", "预览")
	ch.Choice(int(sourcePreviewSource)).Disabled(!enabled)
	ch.Choice(int(sourcePreviewPreview)).Disabled(!enabled)
	ch.Key("source-preview").Label("内容视图")
	first := true
	ui.Watch(seg.Get, func(v, _ int) {
		if first {
			first = false
			return
		}
		if sourcePreviewMode(v) == mode {
			return
		}
		if onSelect != nil {
			onSelect(sourcePreviewMode(v))
		}
	})
}

// toggleMDPreview 切换 Markdown 源码/预览会话态（源码/预览控件共用）。
func (ws *workspace) toggleMDPreview(v sourcePreviewMode) {
	preview := v == sourcePreviewPreview
	if ws.mdPreview == preview {
		return
	}
	ws.mdPreview = preview
	ws.bumpMain()
}

// fileContentModeSwitch 是只读文件查看头部的 Markdown「源码 / 预览」控件：
// 非 Markdown 不显示任何内容切换；Markdown 文本默认源码，两档可用；
// 加载中显示但禁用；图片/二进制不显示。只读文件没有 diff，不显示统一/分栏。
func (ws *workspace) fileContentModeSwitch(isMD bool) {
	if !isMD {
		return
	}
	v := ws.dirs.file
	if v == nil || v.loading {
		ws.sourcePreviewSwitch(sourcePreviewSource, false, nil)
		return
	}
	if v.kind != "text" {
		return
	}
	mode := sourcePreviewSource
	if ws.mdPreview {
		mode = sourcePreviewPreview
	}
	ws.sourcePreviewSwitch(mode, true, ws.toggleMDPreview)
}

// diffContentModeSwitch 是 diff 头部的两组控件：
//   - 统一/分栏：文本 diff（含加载中占位）显示，加载中/二进制/预览态禁用；
//     Markdown 默认源码，预览态下禁用但保留位置，切回源码不移位；
//   - 源码/预览：仅 Markdown 显示，加载中禁用，默认源码；预览态只切本会话，
//     不改全局布局偏好。
func (ws *workspace) diffContentModeSwitch(isMD bool) {
	loadedText := ws.diffv.sides != nil && !ws.diffv.loading && !ws.diffv.sides.binary
	loading := ws.diffv.loading
	binary := ws.diffv.sides != nil && ws.diffv.sides.binary
	if loading || loadedText {
		allow := loadedText && !(isMD && ws.mdPreview)
		ws.layoutSwitch(layoutMode(ws.diffPrefs().Layout), allow, allow, func(v layoutMode) {
			if layoutMode(ws.diffPrefs().Layout) == v {
				return
			}
			ws.setDiffLayout(int(v))
			ws.bumpMain()
		}, func(layoutMode) {
			if !ws.mdPreview {
				ws.bumpMain()
			}
		})
	}
	if !isMD || binary {
		return
	}
	mode := sourcePreviewSource
	if ws.mdPreview {
		mode = sourcePreviewPreview
	}
	ws.sourcePreviewSwitch(mode, loadedText, ws.toggleMDPreview)
}

// historyContentModeSwitch 是历史详情头部的「统一 / 分栏」控件：与主 diff
// 共用全局布局偏好；历史详情不提供 Markdown 源码/预览切换。显式切换即写
// 内存并落盘，所有视图/所有 tab 随即生效。
func (ws *workspace) historyContentModeSwitch() {
	applyLayout := func(v layoutMode) {
		// 详情里每个 DiffView 都会随 detailRev 重挂；框架负责同一
		// DiffState 的重挂绘制，这里只落布局。
		for i := range ws.hist.diffs {
			ws.hist.diffs[i].Layout = diffLayout(v)
		}
		ws.bumpHistDetail()
	}
	ws.layoutSwitch(layoutMode(ws.diffPrefs().Layout), true, true, func(v layoutMode) {
		if layoutMode(ws.diffPrefs().Layout) == v {
			return
		}
		ws.setDiffLayout(int(v))
		applyLayout(v)
	}, func(v layoutMode) {
		applyLayout(v)
	})
}

// markdownPreview 是 Markdown 预览的统一容器（diff 预览与文件查看共用）：
// 内边距给正文留白，贴边滚动的长文没法读；水平 24 同时包住滚动条轨道宽。
// scroll 归已打开会话所有：重载换新内容重建 ScrollView 时，TrackScroll 把
// 滚动位置还原到上一帧（新内容更短则贴底），不把预览甩回顶部。会话带
// 跨文件链接锚点时，首帧布局后滚到对应标题/HTML 锚点。
func markdownPreview(src string, sess *mdSession, scroll *ui.ScrollState) {
	sv := ui.ScrollView()
	if scroll != nil {
		sv = sv.TrackScroll(scroll)
	}
	var view *markdown.ViewElement
	sv.Style(s.Width(s.Fill), s.Grow(1), s.Padding(16, 24)).Children(func() {
		// 按住 Ctrl/Cmd 悬停链接时立即出提示：动态主题把 TooltipDelay 置负
		c := ui.Current()
		ui.Themed(func() *ui.Theme {
			th := *c.Theme()
			if c.Modifiers()&(ui.Cmd|ui.Ctrl) != 0 {
				th.TooltipDelay = -1
			}
			return &th
		}).Style(s.Width(s.Fill), s.Background(s.Transparent)).Children(func() {
			view = markdown.View(src, sess.opts)
		})
	})
	if anchor := sess.consumeAnchor(); anchor != "" {
		ui.AfterFrame(func() {
			if view != nil {
				view.ScrollToAnchor(anchor)
			}
		})
	}
}

// emptyState 是居中的空态提示：一行主文案 + 一行可选副文案。
func emptyState(title, hint string) ui.Element {
	tk := appTokens()
	return ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(4)).Children(func() {
		ui.Text(title).Style(s.TextColor(tk.Text), s.FontSize(tk.FontMD), s.FontWeight(600))
		if hint != "" {
			ui.Text(hint).Style(s.TextColor(tk.Muted), s.FontSize(tk.FontSM))
		}
	})
}

// 断线态的共享文案与动作：主区空态用，集中一份避免文案漂移（统一用
// GLOSSARY 的「重新连接」）。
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

// reconnectButton 是断线态的主动作（主区空态用）。
func (ws *workspace) reconnectButton() ui.Element {
	return ui.Button(connReconnectLabel).OnClick(func() { ws.reconnectManually() })
}

// remoteDisconnectState 是断线态的内容区空态：手动重连中显示 spinner，
// 断线态显示原因与重连入口（密钥档案直接拨号，密码档案开密码模态）。
// 空态视图（主区/diff/文件加载）优先展示它，避免把断线呈现成「没有仓库」
// 这类误导性空态；左侧栏空态保持普通提示，不重复断线文案。
func remoteDisconnectState(ws *workspace) ui.Element {
	tk := appTokens()
	return ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(10)).Children(func() {
		if ws.conn == connReconnecting {
			// 重连中只留 spinner，不重复文字状态。
			ui.Spinner().Style(s.Width(16), s.Height(16))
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

// 左栏头行两档分段控件的取值：差异 / 目录。下标与标签顺序绑定。
const (
	leftModeDiff = iota
	leftModeFiles
)

// leftViewSegment 是左栏头行的两档分段控件：差异 / 目录。选「差异」切回
// diff 视图（树/列表布局由右侧列表开关单独控制），选「目录」切到文件列表
// 视图（按需加载目录）。
func (ws *workspace) leftViewSegment(tk tokens) {
	if ws.leftModeSig == nil {
		ws.leftModeSig = ui.NewSignal(ws.leftMode())
	}
	seg := ui.Segmented(ws.leftModeSig, "差异", "目录")
	for i := range 2 {
		// 左栏窄：收窄分段内边距，两档与头行标签/统计/右侧开关才能同排不溢出
		seg.Choice(i).Style(s.Padding(1, 8))
	}
	seg.Key("left-view-mode").Style(s.FontSize(tk.FontSM), s.Height(leftHeaderControlH(tk))).Label("左栏视图")
	first := true
	ui.Watch(ws.leftModeSig.Get, func(v, _ int) {
		if first {
			first = false
			return
		}
		if v == ws.leftMode() {
			return
		}
		if v == leftModeFiles {
			ws.setLeftView(leftViewFiles)
			return
		}
		ws.setLeftView(leftViewDiff)
	})
}

// leftHeaderControlH 是左栏头行分段控件与右侧开关的共用高度：两者并排，
// 高度必须一致才不显得右边按钮更高。
func leftHeaderControlH(tk tokens) func() float32 {
	return func() float32 { return tk.RowH() - tk.Space(0.5)() }
}

// leftHeaderIconToggleStyle 是左栏头行分段右侧图标开关的共用样式：与分段
// 整框同高的方形热区，无边框、无底色；按下只换图标色（Accent）。
func leftHeaderIconToggleStyle(tk tokens) []s.Attr {
	return []s.Attr{
		s.Width(leftHeaderControlH(tk)),
		s.Height(leftHeaderControlH(tk)),
		s.TextColor(tk.Muted),
		s.Hover(s.TextColor(tk.Text)),
		s.Checked(s.TextColor(tk.Accent)),
	}
}

// leftHeaderIconToggle 是左栏头行分段右侧的图标开关：无文字、无边框/底色，
// 按下状态用图标颜色表达，含义走 Label/Tooltip；开关经 sync 落到业务状态。
func (ws *workspace) leftHeaderIconToggle(tk tokens, sig *ui.Signal[bool], key, label, tooltip string, icon *ui.SVG, sync func(bool)) {
	// ToggleBase 不带主题按钮外观（无内边距/边框/底色），行内 Align/Justify
	// 居中，方形热区里的图标才落在正中。
	ui.ToggleBase(sig).
		Key(key).Label(label).Tooltip(tooltip).
		Style(leftHeaderIconToggleStyle(tk)...).
		Children(func() {
			ui.Icon(icon).Style(s.Width(16), s.Height(16), s.NoShrink(true))
		})
	first := true
	ui.Watch(sig.Get, func(v, _ bool) {
		if first {
			first = false
			return
		}
		sync(v)
	})
}

// diffLayoutToggle 是差异视图头行的列表开关（按下=平铺列表，松开=层级树）；
// 只改行派生，不重造头行。
func (ws *workspace) diffLayoutToggle(tk tokens) {
	ws.leftHeaderIconToggle(tk, ws.tree.layoutSig, "diff-layout-toggle", "diff 布局",
		"diff 布局：按下为平铺列表，松开为层级树", icList, func(on bool) {
			if on == ws.tree.layout {
				return
			}
			ws.setTreeLayout(on)
		})
}

// dirFlatToggle 是文件视图头行的 flat 开关（按下=单目录链压缩为一行，松开=
// 逐级分行展开，默认按下）。只改目录行派生，不触发重读已缓存目录。
func (ws *workspace) dirFlatToggle(tk tokens) {
	ws.leftHeaderIconToggle(tk, ws.dirs.flatSig, "dir-flat-toggle", "flat 模式",
		"flat 模式：按下时单目录链压缩为一行，松开时逐级分行展开", icCompress, func(on bool) {
			if on == ws.dirs.flat {
				return
			}
			ws.setDirFlat(on)
		})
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
func zoomImageView(src ui.ImageSource, zoom *imageZoom, handle *ui.Element, label string) {
	if zoom.scale <= 0 {
		zoom.scale = 1
	}
	if zoom.rev == nil {
		zoom.rev = ui.NewSignal(0)
	}
	w0, h0 := imageSourceSize(src)
	bw, bh := w0, h0
	// Focusable：点击即收焦点（框架 pointerDown 把焦点给命中链上第一个
	// 可聚焦元素），键盘控制无需再点一次
	box := ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Overflow(s.Clip)).Role(ui.RoleImage).Focusable().Label(label)
	if handle != nil {
		box = box.Ref(handle)
	}
	// 视图只构建一次，Draw 不跟踪普通字段：缩放/平移状态变化后由这里
	// 主动重绘；并排两列共享同一状态，两个视图都会收到。
	ui.Watch(zoom.rev.Get, func(int, int) { box.Repaint() })
	// 官方 Image 承载位图与 SVG（SVG 的 currentColor 取主题正文色、深色
	// 主题配色由框架按主题解析）；Pose 以视口中心缩放平移，与原先手绘
	// ImageRegion 的几何一致。SVG 光栅化尺寸由框架按 Pose 后的像素计算。
	tk := appTokens()
	box.Children(func() {
		var img *ui.ImageElement
		switch v := src.(type) {
		case *ui.Bitmap:
			img = ui.Image(v)
		case *ui.SVG:
			img = ui.Image(v)
		default:
			img = ui.Image(func() ui.ImageSource { return src })
		}
		img.Fit(ui.Contain).Style(
			s.Width(s.Fill), s.Height(s.Fill), s.TextColor(tk.Text),
			s.Pose(func() s.Transform {
				zoom.rev.Get()
				return s.Transform{X: zoom.x, Y: zoom.y, Scale: zoom.scale}
			}),
		)
	})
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
		// 布局后的真实矩形：事件期用它算锚点与钳制（同一帧即权威值）
		zoom.w, zoom.h = r.W, r.H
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
