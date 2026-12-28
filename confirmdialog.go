package main

import "github.com/egoist/mygo/ui"

// confirmPane 是 workspace 级二次确认模态的状态：不可逆/重动作在真正执行
// 前先落到这里，确认后才调用 onConfirm。关闭（取消/Esc）只关模态、
// 不改任何数据。字段只在 askConfirm 写入，打开期间不变，所以模态壳只随
// 开合重挂。
type confirmPane struct {
	open bool
	rev  *ui.Signal[int]
	confirmOptions
}

// confirmOptions 是一次确认的内容：title 作为警告框标题，subtitle/detail
// 合并成消息正文，confirmLabel 是动作按钮文案，danger 为真标为破坏性操作。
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
	p.confirmOptions = o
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
	p.onConfirm = nil
	ws.closeConfirm()
	if fn != nil {
		fn()
	}
}

// acceptConfirm 由警告框按钮触发：AlertDialog 点击按钮会先置 open=false
// 再执行 OnClick，挂载层的 Watch 可能在 OnClick 之后收尾并清空 onConfirm；
// 动作以打开时的快照为准，保证恰好执行一次且不依赖 Watch/OnClick 的先后。
func (ws *workspace) acceptConfirm(o confirmOptions) {
	p := &ws.confirm
	p.onConfirm = nil
	if p.open {
		ws.closeConfirm()
	}
	if o.onConfirm != nil {
		o.onConfirm()
	}
}

// confirmMessage 把副标题与逐行后果说明合成警告框消息（放弃可滚动等宽
// 详情卡，改由框架警告框统一排版）。
func confirmMessage(o confirmOptions) string {
	switch {
	case o.subtitle != "" && o.detail != "":
		return o.subtitle + "\n" + o.detail
	case o.subtitle != "":
		return o.subtitle
	default:
		return o.detail
	}
}

// confirmDialog 挂载二次确认模态：官方 AlertDialog，破坏性操作标
// Destructive（默认焦点与强调色落在非破坏性的取消上），外部点击不关闭。
func confirmDialog(ws *workspace) {
	p := &ws.confirm
	if p.rev == nil {
		return
	}
	mountModal(p.rev, func() bool { return p.open }, ws.closeConfirm, func(open *ui.Signal[bool]) {
		o := p.confirmOptions
		label := o.confirmLabel
		if label == "" {
			label = "确认"
		}
		ui.AlertDialog(open, o.title, confirmMessage(o),
			ui.AlertButton{Label: "取消"},
			ui.AlertButton{Label: label, Destructive: o.danger, OnClick: func() {
				ws.acceptConfirm(o)
			}},
		)
	})
}
