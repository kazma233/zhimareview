package main

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"zhimareview/internal/store"
)

func rulesDialogApp(t *testing.T, rules []store.TabGroup) (*application, *ui.Tester) {
	t.Helper()
	a := restoreApplication(testSession(0, "/tmp/projA", "/tmp/projB"))
	a.cfg.TabGroups = rules
	tt := newTester(t, a.view, 1180, 800)
	tt.Frame()
	tt.Frame()
	a.openTabGroupsDialog("/tmp/projA")
	tt.Frame()
	tt.Frame()
	return a, tt
}

// 色点按钮以单选语义暴露：RoleRadio + Checked 表示当前选中色，行内与
// 新增行各自只有一个选中色。
func TestTabGroupColorDotsRadioSemantics(t *testing.T) {
	a, tt := rulesDialogApp(t, []store.TabGroup{
		{Path: "/tmp/projA", Color: tabColorRed},
		{Path: "/tmp/projB", Color: tabColorGreen},
	})
	info, ok := tt.AccessByRole(ui.RoleRadio, "规则颜色 /tmp/projA 红")
	if !ok || !info.Checked {
		t.Fatalf("selected red dot = %+v ok=%v, want checked radio", info, ok)
	}
	info, ok = tt.AccessByRole(ui.RoleRadio, "规则颜色 /tmp/projA 绿")
	if !ok || info.Checked {
		t.Fatalf("unselected green dot = %+v ok=%v, want unchecked radio", info, ok)
	}
	info, ok = tt.AccessByRole(ui.RoleRadio, "规则颜色 /tmp/projB 绿")
	if !ok || !info.Checked {
		t.Fatalf("second rule green dot = %+v ok=%v, want checked radio", info, ok)
	}
	info, ok = tt.AccessByRole(ui.RoleRadio, "新规则颜色 蓝")
	if !ok || !info.Checked {
		t.Fatalf("new-rule blue dot = %+v ok=%v, want checked radio", info, ok)
	}
	if a.tabGroups.color != tabColorBlue {
		t.Fatalf("draft color = %q, want blue", a.tabGroups.color)
	}
}

// 改色与删除其他规则不重建仍存在的行：色点元素 ID 不变、焦点留在原控件。
func TestTabGroupRulesKeepRowsAndFocusAcrossEdits(t *testing.T) {
	a, tt := rulesDialogApp(t, []store.TabGroup{
		{Path: "/tmp/projA", Color: tabColorRed},
		{Path: "/tmp/projB", Color: tabColorGreen},
	})

	// 行内改色：点击另一个色点后该色点保持焦点且未被重建。
	purpleBefore, ok := tt.AccessByRole(ui.RoleRadio, "规则颜色 /tmp/projA 紫")
	if !ok {
		t.Fatalf("purple dot missing: %v", tt.AccessAll())
	}
	if err := tt.Click("规则颜色 /tmp/projA 紫"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	purpleAfter, ok := tt.AccessByRole(ui.RoleRadio, "规则颜色 /tmp/projA 紫")
	if !ok || !purpleAfter.Checked || !purpleAfter.Focused {
		t.Fatalf("purple dot after recolor = %+v ok=%v, want checked and focused", purpleAfter, ok)
	}
	if purpleAfter.ID != purpleBefore.ID {
		t.Errorf("recolor rebuilt color dot: id %d -> %d", purpleBefore.ID, purpleAfter.ID)
	}
	if got := a.tabGroupColorByPath("/tmp/projA"); got != tabColorPurple {
		t.Fatalf("rule color = %q, want purple", got)
	}

	// 删除前一条规则：后一条规则行保留、焦点留在它的色点上。
	if err := tt.Focus("规则颜色 /tmp/projB 红"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	before, ok := tt.AccessByRole(ui.RoleRadio, "规则颜色 /tmp/projB 红")
	if !ok || !before.Focused {
		t.Fatalf("focus target = %+v ok=%v, want focused", before, ok)
	}
	a.removeTabGroupRule(0)
	tt.Frame()
	after, ok := tt.AccessByRole(ui.RoleRadio, "规则颜色 /tmp/projB 红")
	if !ok || !after.Focused {
		t.Fatalf("surviving rule dot after delete = %+v ok=%v, want still focused", after, ok)
	}
	if after.ID != before.ID {
		t.Errorf("deleting other rule rebuilt row: id %d -> %d", before.ID, after.ID)
	}

	// 新增行改色只切 Checked/底色，不重建色点。
	if err := tt.Focus("新规则颜色 绿"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	grayBefore, ok := tt.AccessByRole(ui.RoleRadio, "新规则颜色 灰")
	if !ok {
		t.Fatalf("draft gray dot missing: %v", tt.AccessAll())
	}
	if err := tt.Click("新规则颜色 灰"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	grayAfter, ok := tt.AccessByRole(ui.RoleRadio, "新规则颜色 灰")
	if !ok || !grayAfter.Checked || !grayAfter.Focused {
		t.Fatalf("draft gray dot = %+v ok=%v, want checked and focused", grayAfter, ok)
	}
	if grayAfter.ID != grayBefore.ID {
		t.Errorf("draft recolor rebuilt color dot: id %d -> %d", grayBefore.ID, grayAfter.ID)
	}
}

// 校验错误以实时警告区域呈现，并 Invalid/ErrorMessage 关联到规则路径框。
func TestTabGroupRuleErrorIsLiveAndLinkedToInput(t *testing.T) {
	a, tt := rulesDialogApp(t, nil)
	tt.UseScreenReader()
	if err := tt.Focus("规则路径"); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("relative")
	tt.Frame()
	if err := tt.Click("添加"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if a.tabGroups.err == "" {
		t.Fatal("relative path should be rejected with an inline error")
	}
	alerts := tt.Alerts()
	foundAlert := false
	for _, x := range alerts {
		if strings.Contains(x, a.tabGroups.err) {
			foundAlert = true
		}
	}
	if !foundAlert {
		t.Errorf("alerts = %q, want immediate error %q", alerts, a.tabGroups.err)
	}
	inp, ok := tt.AccessByRole(ui.RoleTextField, "规则路径")
	if !ok || !inp.Invalid {
		t.Fatalf("rule path input = %+v ok=%v, want invalid", inp, ok)
	}
	linked := false
	for _, name := range inp.ErrorMessage {
		if strings.Contains(name, a.tabGroups.err) {
			linked = true
		}
	}
	if !linked {
		t.Errorf("input ErrorMessage = %v, want error text %q", inp.ErrorMessage, a.tabGroups.err)
	}
	if len(a.cfg.TabGroups) != 0 {
		t.Fatalf("rules = %+v, want none on validation failure", a.cfg.TabGroups)
	}
}
