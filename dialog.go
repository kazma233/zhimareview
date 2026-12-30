package main

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// dialogOptions 是应用内模态的统一骨架：标题/副标题、正文、底部动作。
// 具体内容自行决定内部布局；间距、分隔线与默认宽度由 showDialog 统一。
type dialogOptions struct {
	title    string
	subtitle string
	// titleLive 非空时以绑定求值，弹窗打开期间内容变化只更新文本而不重建
	// 弹窗壳（入场动画与滚动位置不动）。
	titleLive func() string
	tone      s.Color // 标题色；调用方显式传 Text / Danger
	width     float32 // 0=默认 640
	body      func()
	actions   func()
	// panelShortcuts 在弹窗面板上注册覆盖层快捷键（模态打开时窗口级快捷键暂停，
	// 面板快捷键在弹窗层内生效、优先于内部未被控件消费的按键）。
	panelShortcuts func(panel ui.Element)
}

// dialogPanelPad 是默认 Spacing(4) 主题下 MyGo Dialog 面板的内边距
// （ui.dialogStyle 的 Padding(20) 按主题 Spacing 缩放）；测试基准用。
const dialogPanelPad float32 = 20

// dialogPanelWidthFor 返回容纳 width 宽正文、并保留两侧面板内边距的
// 面板宽度。框架默认 MaxWidth(560) 小于应用里 640/760 的正文，需要按
// 当前主题 Spacing 派生内边距（默认 5*4=20），不能写死旧常量。
func dialogPanelWidthFor(width, pad float32) float32 { return width + 2*pad }

// showDialog 在 MyGo Modal 的默认面板内搭出标题区/正文区/动作区。
// 面板自带 20px 内边距、圆角与阴影；这里只补分区、分隔线和默认宽度，
// 避免每个弹窗各写一套间距。
func showDialog(open *ui.Signal[bool], o dialogOptions) {
	tk := appTokens()
	width := o.width
	if width == 0 {
		width = 640
	}
	ui.Dialog(open, func(panel ui.Element) {
		// 面板自身可聚焦：打开时焦点落弹窗作用域根而不是第一个控件/输入框
		// （Tab 再进入面板内控件），避免只看一眼就被迫经过输入。TabStop(false)
		// 让面板仍能被自动聚焦，但 Tab 跳过面板本身直接进入内部控件。
		panel.Label(func() string {
			if o.titleLive != nil {
				return o.titleLive()
			}
			return o.title
		}).Style(s.MaxWidth(func() float32 { return dialogPanelWidthFor(width, tk.Space(5)()) })).Focusable().TabStop(false)
		if o.panelShortcuts != nil {
			o.panelShortcuts(panel)
		}
		ui.Column().Style(s.Width(width), s.Gap(tk.Space(3))).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(tk.Space(1))).Children(func() {
				if o.titleLive != nil {
					ui.Text(o.titleLive).Style(s.FontWeight(s.Bold), s.FontSize(tk.FontLG), s.TextColor(o.tone))
				} else {
					ui.Text(o.title).Style(s.FontWeight(s.Bold), s.FontSize(tk.FontLG), s.TextColor(o.tone))
				}
				if o.subtitle != "" {
					ui.Text(o.subtitle).Style(s.FontSize(tk.FontSM), s.TextColor(tk.Muted))
				}
			})
			if o.body != nil {
				ui.Divider()
				o.body()
			}
			if o.actions != nil {
				ui.Divider()
				ui.Row().Style(s.Width(s.Fill), s.Gap(tk.Space(2)), s.Justify(s.End)).Children(o.actions)
			}
		})
	})
}

// dialogCard 是模态正文的滚动卡片：Surface 底、圆角边框、内边距；
// 右侧留覆盖式滚动条轨道宽（水平内边距取 14 与轨道宽的较大值），
// 正文不会画到滚动条下面。
func dialogCard(key string, maxHeight float32, body func()) {
	tk := appTokens()
	ui.ScrollView().Key(key).Style(s.Width(s.Fill), s.MaxHeight(maxHeight), s.Padding(func() s.Edges { return s.Pad(tk.Space(3)(), max(tk.Space(3.5)(), tk.ScrollbarGutter())) }), s.Background(tk.Surface), s.Radius(tk.RowRadius), s.BorderWidth(1), s.BorderColor(tk.Border)).
		Children(body)
}

// dialogMonoLines 逐行渲染 git 原始提示，保留换行与缩进。
func dialogMonoLines(text string, size func() float32, color s.Color) {
	for _, line := range strings.Split(text, "\n") {
		ui.Text(line).Style(s.Font(monoFont()), s.FontSize(size), s.TextColor(color), s.Width(s.Fill))
	}
}
