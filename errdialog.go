package main

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	// errInfo 是错误弹窗的内容：title 是短分类（"pull 失败"），body 是原始
	// 细节（git 的多行提示原样保留）。两者分开：标题给对话框，正文给复制。
)

type errInfo struct {
	title string
	body  string
}

// setErr 记录错误并弹出对话框。错误归 tab 所有：切到别的 tab 不弹，
// 切回来时弹（弹窗状态存在 tab 上）。
func (ws *workspace) setErr(title, body string) {
	ws.err = &errInfo{title: title, body: body}
	ws.errOpen = true
	// 未读：tab 上的红点标记着它，等用户看过弹窗才消失
	ws.errSeen = false
	if ws.app != nil {
		ws.app.bump()
	}
	ws.errRev.Set(ws.errRev.Peek() + 1)
}

// recordErr 记录错误但不弹窗、不点未读红点：错误已由产生它的界面（fetch
// 进度模态）展示，关闭模态即视为已读；内容仍留给 tab 悬停提示。
func (ws *workspace) recordErr(title, body string) {
	ws.err = &errInfo{title: title, body: body}
	ws.errOpen = false
	ws.errSeen = true
	if ws.app != nil {
		ws.app.bump()
	}
	ws.errRev.Set(ws.errRev.Peek() + 1)
}

// clearErr 清掉错误（成功路径）：内容与弹窗一起消失。
func (ws *workspace) clearErr() {
	ws.err = nil
	ws.errOpen = false
	ws.errSeen = true
	if ws.app != nil {
		ws.app.bump()
	}
	ws.errRev.Set(ws.errRev.Peek() + 1)
}

// closeErr 关闭弹窗并标记错误已读：红点消失，错误内容仍留在 tab 上
// （切回来不再弹，但可从 tab 的悬停提示看到错误标题）。
func (ws *workspace) closeErr() {
	ws.errOpen = false
	ws.errSeen = true
	if ws.app != nil {
		ws.app.bump()
	}
	ws.errRev.Set(ws.errRev.Peek() + 1)
}

// errText 是错误的完整文本（标题 + 正文），复制与断言都用它。
func (ws *workspace) errText() string {
	if ws.err == nil {
		return ""
	}
	if ws.err.title == "" {
		return ws.err.body
	}
	return ws.err.title + "：" + ws.err.body
}

// errDialog 是错误弹窗：标题 + 可滚动的等宽正文 + 复制/关闭按钮。
// 骨架走通用 showDialog；正文放在带内边距的卡片里，滚动条不压文字。
func errDialog(ws *workspace) {
	ui.DynamicOn(ws.errRev.Get, func(int) {
		c := ui.Current()
		if ws.err == nil {
			return
		}
		if !ws.errOpen {
			// 已被关掉（Esc / 点背景 / 切走 tab）：用户看过，红点消失
			ws.errSeen = true
			return
		}
		tk := appTokens()
		open := ui.NewSignal(ws.errOpen)
		ui.Watch(open.Get, func(v, _ bool) {
			if !v {
				ws.closeErr()
			}
		})
		showDialog(open, dialogOptions{
			title: ws.err.title,
			tone:  tk.Danger,
			body: func() {
				// 正文：逐行渲染（保留 git 提示的换行与缩进），超长在框内滚动
				dialogCard("err-body", 320, func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
						dialogMonoLines(ws.err.body, tk.FontMD, tk.Text)
					})
				})
			},
			actions: func() {
				ui.Button("复制").OnClick(func() {
					// 写入结果异步回来（系统剪贴板可能被别的应用占用），
					// 用 Toast 反馈成败
					c.WriteClipboardThen(ws.errText(), func(err error) {
						if err != nil {
							c.Toast("复制失败")
						} else {
							c.Toast("已复制错误信息")
						}
					})
				})
				ui.PrimaryButton("关闭").OnClick(func() {
					ws.closeErr()
				})
			},
		})
	})
}
