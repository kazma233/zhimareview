package main

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"zhimareview/internal/store"
)

// 连接表单只建一次：busy/错误/认证方式切换只经绑定与局部 Show 更新，
// 输入控件与动作按钮的元素 ID 不变，不会因整块重建丢焦点或输入状态。
func TestConnectFormControlsSurviveBusyErrorAndAuthSwitch(t *testing.T) {
	ws := newWorkspace(nil)
	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	ws.openConnect()
	tt.Frame()

	if err := tt.Focus("目标"); err != nil {
		t.Fatal(err)
	}
	tt.Type("u@h")
	tt.Frame()
	targetBefore, ok := tt.AccessByRole(ui.RoleTextField, "目标")
	if !ok {
		t.Fatalf("target input missing: %v", tt.AccessAll())
	}
	btnBefore, ok := tt.AccessByRole(ui.RoleButton, "连接")
	if !ok {
		t.Fatalf("connect button missing: %v", tt.AccessAll())
	}

	// busy：控件不重建，输入禁用、按钮文案变连接中…但节点不变。
	ws.connect.busy = true
	bumpSig(&ws.connect.rev)
	tt.Frame()
	busyBtn, ok := tt.AccessByRole(ui.RoleButton, "连接中…")
	if !ok || !busyBtn.Disabled {
		t.Fatalf("busy button = %+v ok=%v, want disabled 连接中…", busyBtn, ok)
	}
	if busyBtn.ID != btnBefore.ID {
		t.Errorf("busy rebuilt action button: id %d -> %d", btnBefore.ID, busyBtn.ID)
	}
	targetBusy, ok := tt.AccessByRole(ui.RoleTextField, "目标")
	if !ok || !targetBusy.Disabled {
		t.Fatalf("busy target = %+v ok=%v, want disabled", targetBusy, ok)
	}
	if targetBusy.ID != targetBefore.ID {
		t.Errorf("busy rebuilt target input: id %d -> %d", targetBefore.ID, targetBusy.ID)
	}
	ws.connect.busy = false
	bumpSig(&ws.connect.rev)
	tt.Frame()

	// 错误：只在原位显示警告文本并关联字段，不重建输入框。
	ws.connect.err = "需要连接目标，如 user@host"
	bumpSig(&ws.connect.rev)
	tt.Frame()
	targetErr, ok := tt.AccessByRole(ui.RoleTextField, "目标")
	if !ok || !targetErr.Invalid || targetErr.ID != targetBefore.ID {
		t.Fatalf("error target = %+v ok=%v, want invalid and same node %d", targetErr, ok, targetBefore.ID)
	}
	if len(targetErr.ErrorMessage) == 0 || !strings.Contains(strings.Join(targetErr.ErrorMessage, " "), "需要连接目标") {
		t.Errorf("target ErrorMessage = %v, want linked error text", targetErr.ErrorMessage)
	}
	ws.connect.err = ""
	bumpSig(&ws.connect.rev)
	tt.Frame()

	// 认证切换：目标框不重建；密码框出现并隐藏往返后仍是同一节点。
	if err := tt.Click("密码认证"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if ws.connect.auth != store.SSHAuthPassword {
		t.Fatalf("auth = %q, want password", ws.connect.auth)
	}
	targetAfterAuth, ok := tt.AccessByRole(ui.RoleTextField, "目标")
	if !ok || targetAfterAuth.ID != targetBefore.ID {
		t.Fatalf("auth switch rebuilt target: %+v ok=%v, want id %d", targetAfterAuth, ok, targetBefore.ID)
	}
	passBefore, ok := tt.AccessByRole(ui.RoleTextField, "密码")
	if !ok {
		t.Fatalf("password input missing after switching auth: %v", tt.AccessAll())
	}
	if err := tt.Click("密钥认证"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleTextField, "密码"); ok {
		t.Fatal("password input should hide under key auth")
	}
	if err := tt.Click("密码认证"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	passAfter, ok := tt.AccessByRole(ui.RoleTextField, "密码")
	if !ok || passAfter.ID != passBefore.ID {
		t.Fatalf("auth switch rebuilt password input: %+v ok=%v, want id %d", passAfter, ok, passBefore.ID)
	}
	if targetStill, ok := tt.AccessByRole(ui.RoleTextField, "目标"); !ok || targetStill.ID != targetBefore.ID {
		t.Fatalf("target changed after auth round trip: %+v ok=%v", targetStill, ok)
	}
}

// 切到密码认证方式后密码输入框立即获得焦点（密钥方式打开的弹窗初始
// 隐藏密码框，靠认证信号显式聚焦）。
func TestConnectPasswordAuthFocusesPasswordInput(t *testing.T) {
	ws := newWorkspace(nil)
	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	ws.openConnect()
	tt.Frame()
	if err := tt.Click("密码认证"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.Focused("密码") {
		t.Fatalf("password input not focused after switching to password auth: %v", tt.AccessAll())
	}
}

// 连接校验错误通过 RoleAlert 实时播报，并用 Invalid/ErrorMessage 关联字段；
// 空密码错误归密码框而不是目标框。
func TestConnectValidationErrorAlertAndFieldLinks(t *testing.T) {
	ws := newWorkspace(nil)
	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	ws.openConnect()
	tt.Frame()
	tt.UseScreenReader()

	if err := tt.Click("连接"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if ws.connect.err == "" {
		t.Fatal("empty target should produce inline validation error")
	}
	alerts := tt.Alerts()
	found := false
	for _, a := range alerts {
		if strings.Contains(a, "需要连接目标") {
			found = true
		}
	}
	if !found {
		t.Errorf("alerts = %q, want live validation error", alerts)
	}
	target, ok := tt.AccessByRole(ui.RoleTextField, "目标")
	if !ok || !target.Invalid {
		t.Fatalf("target = %+v ok=%v, want invalid", target, ok)
	}
	if len(target.ErrorMessage) == 0 {
		t.Fatalf("target ErrorMessage empty: %+v", target)
	}

	if err := tt.Focus("目标"); err != nil {
		t.Fatal(err)
	}
	tt.Type("u@h")
	if err := tt.Click("密码认证"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("连接"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if ws.connect.err != "请输入密码" {
		t.Fatalf("err = %q, want 请输入密码", ws.connect.err)
	}
	alerts = tt.Alerts()
	foundPass := false
	for _, a := range alerts {
		if strings.Contains(a, "请输入密码") {
			foundPass = true
		}
	}
	if !foundPass {
		t.Errorf("alerts after password error = %q, want 请输入密码", alerts)
	}
	pass, ok := tt.AccessByRole(ui.RoleTextField, "密码")
	if !ok || !pass.Invalid || len(pass.ErrorMessage) == 0 {
		t.Fatalf("password = %+v ok=%v, want invalid with linked error", pass, ok)
	}
	if target, _ := tt.AccessByRole(ui.RoleTextField, "目标"); target.Invalid {
		t.Errorf("missing-password error should not invalidate target: %+v", target)
	}
}
