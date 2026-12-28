package main

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"zhimareview/internal/store"
)

// tabGroupsPane 是应用级「自动配色规则」模态的编辑态；规则本体在
// application.cfg.TabGroups，跨 tab 共享。
type tabGroupsPane struct {
	open bool
	// path/color 是新增规则的草稿；成功添加后 path 清空、颜色保留，连续
	// 添加多条规则时不用重选颜色。
	path  string
	color string
	err   string
	// openRev 只在开合时 bump（弹窗壳挂载）；listRev/errRev/colorRev 驱动壳内
	// 各自区块的绑定，改规则不重挂弹窗。
	openRev  *ui.Signal[int]
	listRev  *ui.Signal[int]
	errRev   *ui.Signal[int]
	colorRev *ui.Signal[int]
}

// openTabGroupsDialog 打开规则模态；从某个 tab 进入时用它的根路径预填，
// 添加当前项目的规则不必手打路径。
func (a *application) openTabGroupsDialog(root string) {
	if a == nil {
		return
	}
	a.ensureSignals()
	a.tabGroups.open = true
	// 远程 tab 的配色规则按剥掉 ssh:// 前缀的远程路径匹配；预填也必须是
	// 纯路径，不能把连接规格写进规则。
	if remote, path, err := parseRootSpec(root); err == nil && remote != nil {
		root = path
	}
	// 预填的是真实目录，不是用户写的 glob；字面转义后直接添加即可命中
	// 该 tab（含 [ * ? 这类合法目录名）。用户可继续编辑成通配规则。
	a.tabGroups.path = tabGroupPatternLiteral(root)
	a.tabGroups.err = ""
	if !tabColorValid(a.tabGroups.color) {
		a.tabGroups.color = tabColorBlue
	}
	bumpSig(&a.tabGroups.openRev)
}

// addTabGroupRule 校验并落地一条规则：同一路径视为改色而不是重复添加。
// 返回是否成功，错误写进模态内联提示。
func (a *application) addTabGroupRule(raw, color string) bool {
	p := &a.tabGroups
	p.err = ""
	pattern, err := normalizeTabGroupPattern(raw)
	if err != nil {
		p.err = err.Error()
		bumpSig(&p.errRev)
		return false
	}
	if !tabColorValid(color) {
		p.err = "请选择颜色"
		bumpSig(&p.errRev)
		return false
	}
	for i := range a.cfg.TabGroups {
		if a.cfg.TabGroups[i].Path == pattern {
			a.applyTabGroupColor(i, color)
			p.path = ""
			p.err = ""
			bumpSig(&p.errRev)
			bumpSig(&p.listRev)
			a.bump()
			return true
		}
	}
	a.cfg.TabGroups = append(a.cfg.TabGroups, store.TabGroup{Path: pattern, Color: color})
	a.saveConfig()
	p.path = ""
	p.err = ""
	bumpSig(&p.errRev)
	bumpSig(&p.listRev)
	a.bump()
	return true
}

// setTabGroupColor 改一条规则的颜色并立即落盘；越界/非法色防御性忽略。
func (a *application) setTabGroupColor(i int, color string) {
	if a.applyTabGroupColor(i, color) {
		bumpSig(&a.tabGroups.listRev)
		a.bump()
	}
}

// applyTabGroupColor 只改内存与磁盘，刷新由调用方统一做一次。
func (a *application) applyTabGroupColor(i int, color string) bool {
	if i < 0 || i >= len(a.cfg.TabGroups) || !tabColorValid(color) {
		return false
	}
	if a.cfg.TabGroups[i].Color == color {
		return false
	}
	a.cfg.TabGroups[i].Color = color
	a.saveConfig()
	return true
}

// removeTabGroupRule 删除一条规则并立即落盘。
func (a *application) removeTabGroupRule(i int) {
	if i < 0 || i >= len(a.cfg.TabGroups) {
		return
	}
	a.cfg.TabGroups = append(a.cfg.TabGroups[:i], a.cfg.TabGroups[i+1:]...)
	a.saveConfig()
	bumpSig(&a.tabGroups.listRev)
	a.bump()
}

// tabGroupDialog 是规则管理模态：列表 + 新增行，修改即时写 config.json。
// 挂在 application 而不是 workspace：规则跨 tab 共享，模态不随切 tab 消失。
// 模态壳只在 openRev 变化时挂载；改规则/改草稿颜色只刷新壳内区块。
func tabGroupDialog(a *application) {
	a.ensureSignals()
	p := &a.tabGroups
	ui.DynamicOn(p.openRev.Get, func(int) {
		if !p.open {
			return
		}
		tk := appTokens()
		open := ui.NewSignal(true)
		ui.Watch(open.Get, func(v, _ bool) {
			if !v {
				p.open = false
				bumpSig(&p.openRev)
			}
		})
		showDialog(open, dialogOptions{
			title:    "自动配色规则",
			subtitle: "按标签页根路径匹配：* 单层、? 单字符、[] 字符类、** 任意层（含自身）；不含 ** 只匹配路径本身，手动颜色优先。",
			tone:     tk.Text,
			width:    760,
			body: func() {
				tabGroupDialogBody(tk, a)
			},
			actions: func() {
				ui.PrimaryButton("关闭").OnClick(func() { open.Set(false) })
			},
		})
	})
}

func tabGroupDialogBody(tk tokens, a *application) {
	p := &a.tabGroups
	ui.Column().Style(s.Width(s.Fill), s.Gap(tk.Space(2))).Children(func() {
		ui.DynamicOn(p.listRev.Get, func(int) {
			if len(a.cfg.TabGroups) == 0 {
				ui.Text("还没有规则。添加后，匹配路径的标签页会自动显示颜色。").
					Style(s.FontSize(tk.FontSM), s.TextColor(tk.Muted))
				return
			}
			dialogCard("tab-group-rules", 300, func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(tk.Space(1))).Children(func() {
					for i := range a.cfg.TabGroups {
						tabGroupRuleRow(tk, a, i)
					}
				})
			})
		})
		ui.Divider()
		ui.Row().Style(s.Width(s.Fill), s.Gap(tk.Space(1.5)), s.Align(s.Center)).Children(func() {
			path := ui.NewSignal(p.path)
			inp := ui.TextInputBase(path).Placeholder("路径，支持 * ? [] **")
			inp.OnChange(func() {
				p.path = path.Peek()
				if p.err != "" {
					p.err = ""
					bumpSig(&p.errRev)
				}
			})
			runAdd := func() {
				a.addTabGroupRule(p.path, p.color)
				// 成功时 p.path 已被清空（含改色命中），把输入框同步回空；
				// 校验失败保留草稿继续改。
				if path.Peek() != p.path {
					path.Set(p.path)
				}
			}
			inp.OnSubmit(runAdd)
			inp.Style(s.Height(28), s.Padding(0, 8), s.Radius(tk.RowRadius), s.FontSize(tk.FontSM), s.Background(tk.Background), s.BorderWidth(1), s.BorderColor(tk.Border), s.Grow(1)).
				Key("tab-group-path").Label("规则路径")
			ui.DynamicOn(p.colorRev.Get, func(int) {
				tabGroupColorDots(tk, p.color, "新规则颜色 ", func(key string) {
					p.color = key
					bumpSig(&p.colorRev)
				})
			})
			ui.Button("添加").OnClick(runAdd)
		})
		ui.DynamicOn(p.errRev.Get, func(int) {
			if p.err == "" {
				return
			}
			ui.Text(p.err).Style(s.FontSize(tk.FontSM), s.TextColor(tk.Danger))
		})
	})
}

// tabGroupRuleRow 是一条规则的展示行：色点 + 路径 + 颜色选择 + 删除。
// 路径不做内联编辑，改路径走删除重加，避免每行一个输入框的焦点状态。
func tabGroupRuleRow(tk tokens, a *application, i int) {
	rule := a.cfg.TabGroups[i]
	ui.Row().Style(s.Width(s.Fill), s.Height(26), s.Gap(tk.Space(1.5)), s.Align(s.Center)).Children(func() {
		color, _ := tk.tabColor(rule.Color)
		ui.Box().Style(s.Width(10), s.Height(10)).Style(s.Radius(5), s.Background(color), s.NoShrink(true))
		ui.Text(rule.Path).Style(s.Font(monoFont()), s.FontSize(tk.FontSM), s.SingleLine(true), s.Grow(1)).TruncateMiddle().Tooltip(rule.Path)
		tabGroupColorDots(tk, rule.Color, "规则颜色 "+rule.Path+" ", func(key string) {
			a.setTabGroupColor(i, key)
		})
		del := ui.ButtonBase().Label("删除规则 "+rule.Path).
			Style(s.Width(20), s.Height(20), s.Radius(tk.BadgeRadius), s.NoShrink(true),
				s.Hover(s.Background(tk.SurfaceHover)))
		del.Children(func() {
			ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Draw(func(p *ui.Painter, r ui.Rect) {
				c := tk.Muted
				if p.Hovered() {
					c = tk.Text
				}
				drawCloseIcon(p, ui.Rect{X: r.X + 4, Y: r.Y + 4, W: r.W - 8, H: r.H - 8}, c)
			})
		})
		del.OnClick(func() { a.removeTabGroupRule(i) })
	})
}

// tabGroupColorDots 是 7 个预设色的色点选择器：选中色加深底，点击即选。
// labelPrefix 让每行/新增行的按钮在无障碍与测试里有唯一名字。
func tabGroupColorDots(tk tokens, selected, labelPrefix string, onPick func(string)) {
	ui.Row().Style(s.Gap(tk.Space(0.75)), s.Align(s.Center), s.NoShrink(true)).Children(func() {
		for _, opt := range tabColorPresets {
			color, _ := tk.tabColor(opt.key)
			bg := s.Attr{}
			if selected == opt.key {
				bg = s.Background(tk.Text.Alpha(0.14))
			}
			btn := ui.ButtonBase().Label(labelPrefix+opt.label).
				Style(s.Width(18), s.Height(18), s.Radius(9), s.NoShrink(true), bg,
					s.Hover(s.Background(tk.Text.Alpha(0.08))))
			btn.Children(func() {
				ui.Box().Style(s.Width(10), s.Height(10), s.Radius(5), s.Background(color))
			})
			btn.OnClick(func() {
				onPick(opt.key)
			})
		}
	})
}
