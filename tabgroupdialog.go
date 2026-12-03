package main

import (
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
		return false
	}
	if !tabColorValid(color) {
		p.err = "请选择颜色"
		return false
	}
	for i := range a.cfg.TabGroups {
		if a.cfg.TabGroups[i].Path == pattern {
			a.setTabGroupColor(i, color)
			p.path = ""
			return true
		}
	}
	a.cfg.TabGroups = append(a.cfg.TabGroups, store.TabGroup{Path: pattern, Color: color})
	a.saveConfig()
	p.path = ""
	return true
}

// setTabGroupColor 改一条规则的颜色并立即落盘；越界/非法色防御性忽略。
func (a *application) setTabGroupColor(i int, color string) {
	if i < 0 || i >= len(a.cfg.TabGroups) || !tabColorValid(color) {
		return
	}
	if a.cfg.TabGroups[i].Color == color {
		return
	}
	a.cfg.TabGroups[i].Color = color
	a.saveConfig()
}

// removeTabGroupRule 删除一条规则并立即落盘。
func (a *application) removeTabGroupRule(i int) {
	if i < 0 || i >= len(a.cfg.TabGroups) {
		return
	}
	a.cfg.TabGroups = append(a.cfg.TabGroups[:i], a.cfg.TabGroups[i+1:]...)
	a.saveConfig()
}

// tabGroupDialog 是规则管理模态：列表 + 新增行，修改即时写 config.json。
// 挂在 application 而不是 workspace：规则跨 tab 共享，模态不随切 tab 消失。
func tabGroupDialog(c *ui.Context, a *application) {
	p := &a.tabGroups
	if !p.open {
		return
	}
	tk := appTokens(c)
	showDialog(c, &p.open, dialogOptions{
		title:    "自动配色规则",
		subtitle: "按标签页根路径匹配：* 单层、? 单字符、[] 字符类、** 任意层（含自身）；不含 ** 只匹配路径本身，手动颜色优先。",
		tone:     tk.Text,
		width:    760,
		body: func() {
			tabGroupDialogBody(c, tk, a)
		},
		actions: func() {
			if ui.PrimaryButton(c, "关闭").Clicked() {
				p.open = false
			}
		},
	})
}

func tabGroupDialogBody(c *ui.Context, tk tokens, a *application) {
	p := &a.tabGroups
	ui.Column(c).FillWidth().Gap(tk.Space(2)).Children(func() {
		if len(a.cfg.TabGroups) == 0 {
			ui.Text(c, "还没有规则。添加后，匹配路径的标签页会自动显示颜色。").
				FontSize(tk.FontSM).TextColor(tk.Muted)
		} else {
			dialogCard(c, "tab-group-rules", 300, func() {
				ui.Column(c).FillWidth().Gap(tk.Space(1)).Children(func() {
					for i := range a.cfg.TabGroups {
						tabGroupRuleRow(c, tk, a, i)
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
		ui.Divider(c)
		ui.Row(c).FillWidth().Gap(tk.Space(1.5)).AlignItems(ui.Center).Children(func() {
			inp := ui.TextInputBase(c.Key("tab-group-path"), &p.path).
				Placeholder("路径，支持 * ? [] **").
				Height(28).Padding(0, 8).Radius(tk.RowRadius).
				FontSize(tk.FontSM).Background(tk.Background).Border(1, tk.Border).
				Grow(1).Label("规则路径")
			if inp.Changed() {
				p.err = ""
			}
			if inp.Submitted() {
				a.addTabGroupRule(p.path, p.color)
			}
			tabGroupColorDots(c, tk, p.color, "新规则颜色 ", func(key string) {
				p.color = key
			})
			if ui.Button(c, "添加").Clicked() {
				a.addTabGroupRule(p.path, p.color)
			}
		})
		if p.err != "" {
			ui.Text(c, p.err).FontSize(tk.FontSM).TextColor(tk.Danger)
		}
	})
}

// tabGroupRuleRow 是一条规则的展示行：色点 + 路径 + 颜色选择 + 删除。
// 路径不做内联编辑，改路径走删除重加，避免每行一个输入框的焦点状态。
func tabGroupRuleRow(c *ui.Context, tk tokens, a *application, i int) {
	rule := a.cfg.TabGroups[i]
	ui.Row(c).FillWidth().Height(26).Gap(tk.Space(1.5)).AlignItems(ui.Center).Children(func() {
		color, _ := tk.tabColor(rule.Color)
		ui.Box(c).Size(10, 10).Radius(5).Background(color).Shrink(0)
		ui.Text(c, rule.Path).Font(monoFont()).FontSize(tk.FontSM).
			SingleLine().TruncateMiddle().Grow(1).Tooltip(rule.Path)
		tabGroupColorDots(c, tk, rule.Color, "规则颜色 "+rule.Path+" ", func(key string) {
			a.setTabGroupColor(i, key)
		})
		del := ui.ButtonBase(c).Label("删除规则 "+rule.Path).Size(18, 18).Radius(4).Shrink(0)
		del.Children(func() {
			ui.Text(c, "×").FontSize(tk.FontSM).TextColor(tk.Muted)
		})
		if del.Clicked() {
			a.tabGroups.deletePath = rule.Path
		}
	})
}

// tabGroupColorDots 是 7 个预设色的色点选择器：选中色加深底，点击即选。
// labelPrefix 让每行/新增行的按钮在无障碍与测试里有唯一名字。
func tabGroupColorDots(c *ui.Context, tk tokens, selected, labelPrefix string, onPick func(string)) {
	ui.Row(c).Gap(tk.Space(0.75)).AlignItems(ui.Center).Shrink(0).Children(func() {
		for _, opt := range tabColorPresets {
			color, _ := tk.tabColor(opt.key)
			btn := ui.ButtonBase(c).Label(labelPrefix+opt.label).Size(18, 18).Radius(9).Shrink(0)
			if selected == opt.key {
				btn.Background(tk.Text.Alpha(0.14))
			}
			btn.Children(func() {
				ui.Box(c).Size(10, 10).Radius(5).Background(color)
			})
			if btn.Clicked() {
				onPick(opt.key)
			}
		}
	})
}
