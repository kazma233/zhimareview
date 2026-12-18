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
	// deletePath 暂存本帧点击的删除规则：列表正在 range cfg.TabGroups，
	// 当场删会让后续下标越界；模态构建完再按路径统一落地。空串=无动作，
	// 不用零值合法的下标哨兵（直构 application 时容易误删第一条）。
	deletePath string
}

// openTabGroupsDialog 打开规则模态；从某个 tab 进入时用它的根路径预填，
// 添加当前项目的规则不必手打路径。
func (a *application) openTabGroupsDialog(root string) {
	if a == nil {
		return
	}
	a.tabGroups.open = true
	// 预填的是真实目录，不是用户写的 glob；字面转义后直接添加即可命中
	// 该 tab（含 [ * ? 这类合法目录名）。用户可继续编辑成通配规则。
	a.tabGroups.path = tabGroupPatternLiteral(root)
	a.tabGroups.err = ""
	a.tabGroups.deletePath = ""
	if !tabColorValid(a.tabGroups.color) {
		a.tabGroups.color = tabColorBlue
	}
}

// addTabGroupRule 校验并落地一条规则：同一路径视为改色而不是重复添加。
// 返回是否成功，错误写进模态内联提示。
func (a *application) addTabGroupRule(raw, color string) bool {
	p := &a.tabGroups
	p.err = ""
	pattern, err := normalizeTabGroupPattern(raw)
	if err != nil {
		p.err = err.Error()
		a.bump()
		return false
	}
	if !tabColorValid(color) {
		p.err = "请选择颜色"
		a.bump()
		return false
	}
	for i := range a.cfg.TabGroups {
		if a.cfg.TabGroups[i].Path == pattern {
			a.applyTabGroupColor(i, color)
			p.path = ""
			a.bump()
			return true
		}
	}
	a.cfg.TabGroups = append(a.cfg.TabGroups, store.TabGroup{Path: pattern, Color: color})
	a.saveConfig()
	p.path = ""
	a.bump()
	return true
}

// setTabGroupColor 改一条规则的颜色并立即落盘；越界/非法色防御性忽略。
func (a *application) setTabGroupColor(i int, color string) {
	if a.applyTabGroupColor(i, color) {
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
	a.bump()
}

// tabGroupDialog 是规则管理模态：列表 + 新增行，修改即时写 config.json。
// 挂在 application 而不是 workspace：规则跨 tab 共享，模态不随切 tab 消失。
func tabGroupDialog(a *application) {
	p := &a.tabGroups
	if !p.open {
		return
	}
	tk := appTokens()
	open := ui.NewSignal(true)
	ui.Watch(open.Get, func(v, _ bool) {
		if !v {
			p.open = false
			a.bump()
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
}

func tabGroupDialogBody(tk tokens, a *application) {
	p := &a.tabGroups
	ui.Column().Style(s.Width(s.Fill), s.Gap(tk.Space(2))).Children(func() {
		if len(a.cfg.TabGroups) == 0 {
			ui.Text("还没有规则。添加后，匹配路径的标签页会自动显示颜色。").
				Style(s.FontSize(tk.FontSM), s.TextColor(tk.Muted))
		} else {
			dialogCard("tab-group-rules", 300, func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(tk.Space(1))).Children(func() {
					for i := range a.cfg.TabGroups {
						tabGroupRuleRow(tk, a, i)
					}
				})
			})
		}
		// 列表 range 结束再删，避免同一帧内下标迁移
		if p.deletePath != "" {
			for i := range a.cfg.TabGroups {
				if a.cfg.TabGroups[i].Path == p.deletePath {
					a.removeTabGroupRule(i)
					break
				}
			}
			p.deletePath = ""
		}
		ui.Divider()
		ui.Row().Style(s.Width(s.Fill), s.Gap(tk.Space(1.5)), s.Align(s.Center)).Children(func() {
			path := ui.NewSignal(p.path)
			inp := ui.TextInputBase(path).Placeholder("路径，支持 * ? [] **")
			inp.OnChange(func() {
				p.path = path.Peek()
				p.err = ""
			})
			inp.OnSubmit(func() {
				a.addTabGroupRule(p.path, p.color)
			})
			inp.Style(s.Height(28), s.Padding(0, 8), s.Radius(tk.RowRadius), s.FontSize(tk.FontSM), s.Background(tk.Background), s.BorderWidth(1), s.BorderColor(tk.Border), s.Grow(1)).
				Key("tab-group-path").Label("规则路径")
			tabGroupColorDots(tk, p.color, "新规则颜色 ", func(key string) {
				p.color = key
				a.bump()
			})
			ui.Button("添加").OnClick(func() {
				a.addTabGroupRule(p.path, p.color)
			})
		})
		if p.err != "" {
			ui.Text(p.err).Style(s.FontSize(tk.FontSM), s.TextColor(tk.Danger))
		}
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
		del := ui.ButtonBase().Label("删除规则 "+rule.Path).Style(s.Width(18), s.Height(18)).Style(s.Radius(4), s.NoShrink(true))
		del.Children(func() {
			ui.Text("×").Style(s.FontSize(tk.FontSM), s.TextColor(tk.Muted))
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
				Style(s.Width(18), s.Height(18), s.Radius(9), s.NoShrink(true), bg)
			btn.Children(func() {
				ui.Box().Style(s.Width(10), s.Height(10), s.Radius(5), s.Background(color))
			})
			btn.OnClick(func() {
				onPick(opt.key)
			})
		}
	})
}
