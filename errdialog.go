package main

import (
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"zhimareview/internal/applog"
)

// errInfo 是错误弹窗的内容：title 是短分类（"pull 失败"），body 是原始
// 细节（git 的多行提示原样保留）。两者分开：标题给对话框，正文给复制。
// id 是 8 位诊断 ID：同一 ID 进日志与弹窗，用于精确定位一次错误。
type errInfo struct {
	title string
	body  string
	id    string
	at    time.Time
}

// bumpErr 通知错误弹窗与 tab 红点重画；headless（app=nil）没有整页可 bump。
func (ws *workspace) bumpErr() {
	if ws.app != nil {
		ws.app.bump()
	}
	ws.errRev.Set(ws.errRev.Peek() + 1)
}

// setErr 记录错误并弹出对话框。错误归 tab 所有：切到别的 tab 不弹，
// 切回来时弹（弹窗状态存在 tab 上）。
func (ws *workspace) setErr(title, body string) {
	ws.recordError(title, body, true)
}

// recordErr 记录错误但不弹窗、不点未读红点：错误已由产生它的界面（fetch
// 进度模态）展示，关闭模态即视为已读；内容仍留给 tab 悬停提示。
func (ws *workspace) recordErr(title, body string) {
	ws.recordError(title, body, false)
}

// recordError 是用户可见错误的唯一写点：生成诊断 ID、落一条 ui.error
// （只在错误产生时写一次，不在弹窗重绘里重复写）并更新未读标记。
func (ws *workspace) recordError(title, body string, open bool) {
	id := applog.RandomID()
	ws.err = &errInfo{title: title, body: body, id: id, at: time.Now()}
	ws.errOpen = open
	ws.errSeen = !open
	logError("ui", "ui.error", title, "err_id", id, "err_kind", "user_visible", "detail", redactForLog(body))
	ws.bumpErr()
}

// clearErr 清掉错误（成功路径）：内容与弹窗一起消失。
func (ws *workspace) clearErr() {
	ws.err = nil
	ws.errOpen = false
	ws.errSeen = true
	ws.bumpErr()
}

// closeErr 关闭弹窗并标记错误已读：红点消失，错误内容仍留在 tab 上
// （切回来不再弹，但可从 tab 的悬停提示看到错误标题）。
func (ws *workspace) closeErr() {
	ws.errOpen = false
	ws.errSeen = true
	ws.bumpErr()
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

// errCopyText 是错误弹窗「复制」写入剪贴板的完整诊断文本：标题+正文+
// 诊断 ID/运行 ID/环境/日志目录；不包含日志全文或额外敏感信息。
func (ws *workspace) errCopyText() string {
	if ws.err == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString(ws.errText())
	b.WriteString("\n\n诊断信息\n诊断 ID: ")
	b.WriteString(ws.err.id)
	if ws.err.at.IsZero() {
		b.WriteString("\n时间: ")
		b.WriteString(time.Now().Format(time.RFC3339))
	} else {
		b.WriteString("\n时间: ")
		b.WriteString(ws.err.at.Format(time.RFC3339))
	}
	b.WriteString("\n")
	b.WriteString(appLogSummary(ws.app))
	return b.String()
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
				if ws.err.id != "" {
					ui.Text("诊断 ID: "+ws.err.id).Style(s.Font(monoFont()), s.FontSize(tk.FontXS), s.TextColor(tk.Muted))
				}
			},
			actions: func() {
				ui.Button("复制").OnClick(func() {
					// 写入结果异步回来（系统剪贴板可能被别的应用占用），
					// 用 Toast 反馈成败
					c.WriteClipboardThen(ws.errCopyText(), func(err error) {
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
