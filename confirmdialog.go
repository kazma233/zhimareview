package main

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// confirmPane 是 workspace 级二次确认模态的状态：不可逆/重动作在真正执行
// 前先落到这里，确认后才调用 onConfirm。关闭（取消/Esc/点背景）只关模态、
// 不改任何数据。字段只在 askConfirm 写入，打开期间不变，所以模态壳只随
// 开合重挂。
type confirmPane struct {
	open         bool
	rev          *ui.Signal[int]
	title        string
	subtitle     string
	detail       string
	confirmLabel string
	danger       bool
	onConfirm    func()
}

// confirmOptions 是一次确认的内容：detail 逐行等宽展示（路径/命令/后果说明），
// confirmLabel 是动作按钮文案，danger 为真用危险色。
type confirmOptions struct {
	title        string
	subtitle     string
	detail       string
	confirmLabel string
	danger       bool
	onConfirm    func()
}

// askConfirm 打开二次确认模态并压入模态栈。
func (ws *workspace) askConfirm(o confirmOptions) {
	p := &ws.confirm
	p.open = true
	p.title = o.title
	p.subtitle = o.subtitle
	p.detail = o.detail
	p.confirmLabel = o.confirmLabel
	p.danger = o.danger
	p.onConfirm = o.onConfirm
	ws.modals.push(modalConfirm)
	bumpSig(&p.rev)
}

// closeConfirm 经模态栈关闭确认模态（取消/关闭只露回下层）。
func (ws *workspace) closeConfirm() {
	ws.modals.close(modalConfirm)
}

// closeConfirmState 是确认模态的真实关闭收尾：清掉待执行动作，保证取消后
// 迟到回调不会误触发动作。
func (ws *workspace) closeConfirmState() {
	p := &ws.confirm
	if !p.open {
		return
	}
	p.open = false
	p.onConfirm = nil
	bumpSig(&p.rev)
}

// confirmAccept 执行确认：先关模态再落动作，动作失败/结果由动作自身反馈
// （重动作已由确认弹窗交代后果）。
func (ws *workspace) confirmAccept() {
	p := &ws.confirm
	if !p.open {
		return
	}
	fn := p.onConfirm
	ws.closeConfirm()
	if fn != nil {
		fn()
	}
}

// confirmDialog 挂载二次确认模态。
func confirmDialog(ws *workspace) {
	p := &ws.confirm
	if p.rev == nil {
		return
	}
	mountModal(p.rev, func() bool { return p.open }, ws.closeConfirm, func(open *ui.Signal[bool]) {
		tk := appTokens()
		label := p.confirmLabel
		if label == "" {
			label = "确认"
		}
		tone := tk.Text
		if p.danger {
			tone = tk.Danger
		}
		showDialog(open, dialogOptions{
			title:    p.title,
			subtitle: p.subtitle,
			tone:     tone,
			width:    520,
			body: func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(tk.Space(1))).Children(func() {
					dialogMonoLines(p.detail, tk.FontSM, tk.Text)
				})
			},
			actions: func() {
				ui.Button("取消").OnClick(func() { open.Set(false) })
				if p.danger {
					ui.Button(label).Style(
						s.Background(tk.Danger), s.BorderWidth(0), s.TextColor(tk.AccentText),
						s.Hover(s.Background(tk.Danger.Alpha(0.88))),
					).OnClick(func() { ws.confirmAccept() })
				} else {
					ui.PrimaryButton(label).OnClick(func() { ws.confirmAccept() })
				}
			},
		})
	})
}
