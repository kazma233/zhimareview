package main

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// 二次确认改用官方警告框：标题作为 RoleAlertDialog 名称、消息正文进入
// 描述；破坏性操作标 Destructive 后默认焦点落在非破坏性的取消上。
func TestConfirmDialogAlertSemantics(t *testing.T) {
	ws := newWorkspace(nil)
	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	ran := 0
	ws.askConfirm(confirmOptions{
		title:        "还原文件",
		subtitle:     "此操作不可撤销",
		detail:       "将删除未跟踪文件 /tmp/x",
		confirmLabel: "还原",
		danger:       true,
		onConfirm:    func() { ran++ },
	})
	tt.Frame()

	dlg, ok := tt.AccessByRole(ui.RoleAlertDialog, "还原文件")
	if !ok {
		t.Fatalf("alert dialog role/name missing: %v", tt.AccessAll())
	}
	if !strings.Contains(dlg.Description, "此操作不可撤销") || !strings.Contains(dlg.Description, "/tmp/x") {
		t.Fatalf("alert description = %q, want subtitle + detail", dlg.Description)
	}
	cancel, ok := tt.AccessByRole(ui.RoleButton, "取消")
	if !ok || !cancel.Focused {
		t.Fatalf("cancel = %+v ok=%v, want non-destructive default focused", cancel, ok)
	}
	confirm, ok := tt.AccessByRole(ui.RoleButton, "还原")
	if !ok {
		t.Fatalf("confirm button missing: %v", tt.AccessAll())
	}
	if confirm.Focused {
		t.Errorf("destructive button must not hold initial focus: %+v", confirm)
	}

	// 外部点击不关闭警告框、不执行动作。
	tt.ClickAt(ui.Point{X: 4, Y: 4})
	tt.Frame()
	if !ws.confirm.open || ran != 0 {
		t.Fatalf("outside click: open=%v ran=%d, want still open and no action", ws.confirm.open, ran)
	}
	if _, ok := tt.AccessByRole(ui.RoleAlertDialog, "还原文件"); !ok {
		t.Fatalf("alert closed by outside click: %v", tt.AccessAll())
	}

	// Esc 关闭且不执行动作，模态栈与待执行回调一起清掉。
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if ws.confirm.open || ran != 0 || ws.modals.isOpen(modalConfirm) || ws.confirm.onConfirm != nil {
		t.Fatalf("after Esc: open=%v ran=%d stack=%v onConfirmNil=%v, want clean cancel",
			ws.confirm.open, ran, ws.modals.order, ws.confirm.onConfirm == nil)
	}
}

// 点击取消只关模态不改数据。
func TestConfirmDialogCancelClickDoesNotRun(t *testing.T) {
	ws := newWorkspace(nil)
	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	ran := 0
	ws.askConfirm(confirmOptions{
		title:        "还原此块",
		subtitle:     "此操作不可撤销",
		detail:       "写回旧内容",
		confirmLabel: "还原",
		danger:       true,
		onConfirm:    func() { ran++ },
	})
	tt.Frame()
	if err := tt.Click("取消"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if ws.confirm.open || ran != 0 || ws.modals.isOpen(modalConfirm) || ws.confirm.onConfirm != nil {
		t.Fatalf("after cancel: open=%v ran=%d stack=%v onConfirmNil=%v, want clean cancel",
			ws.confirm.open, ran, ws.modals.order, ws.confirm.onConfirm == nil)
	}
}

// 确认后动作恰好执行一次，并按先关模态栈再落动作的顺序收尾。
func TestConfirmDialogConfirmRunsActionOnce(t *testing.T) {
	ws := newWorkspace(nil)
	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	ran := 0
	closedBeforeRun := false
	ws.askConfirm(confirmOptions{
		title:        "移除服务器",
		subtitle:     "只删除保存的服务器配置",
		detail:       "u@h:22",
		confirmLabel: "移除",
		danger:       true,
		onConfirm: func() {
			ran++
			closedBeforeRun = !ws.confirm.open && !ws.modals.isOpen(modalConfirm)
		},
	})
	tt.Frame()
	if err := tt.Click("移除"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if ran != 1 || !closedBeforeRun {
		t.Fatalf("ran=%d closedBeforeRun=%v, want action once after modal closed", ran, closedBeforeRun)
	}
	if ws.confirm.open || ws.modals.isOpen(modalConfirm) || ws.confirm.onConfirm != nil {
		t.Fatalf("after confirm: open=%v stack=%v onConfirmNil=%v, want closed and cleared",
			ws.confirm.open, ws.modals.order, ws.confirm.onConfirm == nil)
	}
}
