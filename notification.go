package main

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 应用内通知浮层：操作结果的错误/警告常驻直到手动关闭，普通兜底提示展示
// 1 秒；同 ID 通知替换旧通知并重新计时。阻断性的错误仍走模态弹窗，通知
// 浮层只管不阻断用户继续操作的信息。浮层由框架 toast 层承载（layerTop），
// 不参与布局，也始终压在弹窗之上。

const (
	// noticeIDCopy 是各类「已复制…」兜底提示共用的 ID：连续复制只刷新同一条。
	noticeIDCopy = "copy-result"
)

// 通知类型（传给 ui.Toast.Type，自定义 viewport 按它取语义色）。
const (
	noticeError = "error"
	noticeWarn  = "warning"
)

// noticeTimeout 是普通兜底通知的展示时长（错误/警告为常驻，不用它）。
const noticeTimeout = time.Second

// mountNotifications 在窗口根视图挂载唯一的通知浮层。ToastViewportBase
// 全局只应注册一次（application.view 构建时调用）；浮层列贴右下角，不受
// 弹窗与布局影响。
func mountNotifications() {
	ui.ToastViewportBase(func(v ui.Element) {
		v.Style(s.Position(s.Absolute), s.Right(16), s.Bottom(16), s.Align(s.End), s.Gap(8))
	}, noticeView)
}

// noticeView 渲染单条通知：左侧色条按语义取文字色（错误 Danger / 警告 Mod），
// 标题主信息 + 可选说明，右侧有关闭按钮（带可访问名称）。通知面板本身用
// 中性 Surface + hairline + 提层阴影，状态色只落在文字/细线上。
func noticeView(t ui.ToastParts) {
	tk := appTokens()
	accent := tk.Muted
	switch t.Type {
	case noticeError:
		accent = tk.Danger
	case noticeWarn:
		accent = tk.StatusMod
	}
	t.Root.Style(
		s.MaxWidth(360),
		s.Padding(tk.Space(2.5), tk.Space(3)), s.Radius(tk.RowRadius),
		s.Background(tk.Surface), s.BorderWidth(1), s.BorderColor(tk.Border),
		s.Shadow(tk.PopupShadow), s.Gap(tk.Space(1)),
	).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(tk.Space(1.5)), s.Align(s.Start)).Children(func() {
			ui.Text(t.Title).Style(
				s.FontSize(tk.FontMD), s.FontWeight(600),
				s.TextColor(accent), s.Grow(1),
			)
			closeBtn := t.CloseButton().Label("关闭通知")
			closeBtn.Style(
				s.Width(20), s.Height(20), s.NoShrink(true), s.Radius(tk.BadgeRadius),
				s.Align(s.Center), s.Justify(s.Center),
				s.Hover(s.Background(tk.SurfaceHover)),
			)
			closeBtn.Children(func() {
				ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Draw(func(p *ui.Painter, r ui.Rect) {
					color := tk.Muted
					if p.Hovered() {
						color = tk.Text
					}
					drawCloseIcon(p, ui.Rect{X: r.X + 5, Y: r.Y + 5, W: r.W - 10, H: r.H - 10}, color)
				})
			})
		})
		if t.Description != "" {
			ui.Text(t.Description).Style(s.FontSize(tk.FontSM), s.TextColor(tk.Text))
		}
	})
}

// currentUI 安全取当前窗口上下文：ui.Current 在窗口外（headless 直调、
// 纯 goroutine）会 panic；通知只是窗口侧副作用，没有窗口时安静跳过。
func currentUI() (c *ui.Context) {
	defer func() {
		if recover() != nil {
			c = nil
		}
	}()
	return ui.Current()
}

// notifyError 展示一条常驻错误通知（手动关闭；同 ID 替换并重新展示）。
func notifyError(id, title, description string) {
	if c := currentUI(); c != nil {
		c.AddToast(ui.Toast{ID: id, Title: title, Description: description, Type: noticeError, Timeout: -1})
	}
}

// notifyWarning 展示一条常驻警告通知（手动关闭；同 ID 替换并重新展示）。
func notifyWarning(id, title, description string) {
	if c := currentUI(); c != nil {
		c.AddToast(ui.Toast{ID: id, Title: title, Description: description, Type: noticeWarn, Timeout: -1})
	}
}

// notifyTransient 展示一条 1 秒后自动消失的兜底通知（如「已复制…」）。
func notifyTransient(id, title string) {
	if c := currentUI(); c != nil {
		c.AddToast(ui.Toast{ID: id, Title: title, Timeout: noticeTimeout})
	}
}

// dismissNotice 收起指定 ID 的通知（数据状态恢复/成功路径清除派生警告）。
func dismissNotice(id string) {
	if c := currentUI(); c != nil {
		c.CloseToast(id)
	}
}
