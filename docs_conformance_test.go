package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
)

// 迁移 TreeBase 后目录树暴露 RoleTree 且左右键开合分支。
func TestDirTreeTreeBaseSemantics(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	sub := root + "/sub"
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sub+"/deep.txt", []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	// 根下再放一个文件，避免根单链自动展开改变默认收起断言
	if err := os.WriteFile(root+"/other.txt", []byte("y"), 0o644); err != nil {
		t.Fatal(err)
	}
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	ws.applyScanState(root, nil, nil)
	ws.setLeftView(leftViewFiles)

	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleTree, "目录"); !ok {
		t.Fatalf("dir tree role/label missing: %v", tt.AccessAll())
	}
	if _, ok := tt.AccessByRole(ui.RoleTreeItem, "sub"); !ok {
		t.Fatalf("dir tree item sub missing: %v", tt.AccessAll())
	}
	if tt.HasText("deep.txt") {
		t.Fatal("dir tree expanded by default, want collapsed")
	}
	if err := tt.Focus("sub"); err != nil {
		t.Fatalf("focus dir tree: %v", err)
	}
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleTreeItem, "deep.txt"); !ok {
		t.Fatalf("Right on dir tree item did not expand: %v", tt.AccessAll())
	}
	tt.Key(0, ui.KeyLeft)
	tt.Frame()
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleTreeItem, "deep.txt"); ok {
		t.Fatal("Left on dir tree item did not collapse")
	}
}

func TestSearchDialogAccessibleName(t *testing.T) {
	ws, tt, _ := searchWorkspace(t)
	ws.openSearch()
	tt.Frame()
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleDialog, "全局搜索"); !ok {
		t.Fatalf("search dialog accessible name missing: %v", tt.AccessAll())
	}
}

// 全局 diff 布局偏好由应用/工作区共享信号同源；跨 tab 写入立即反映到其他 tab。
func TestDiffLayoutPreferenceFollowsSharedSignal(t *testing.T) {
	a := restoreApplication(nil)
	ws1 := a.tabs[0]
	ws2 := a.newTabWorkspace()
	ws2.root = "/tmp/b"
	ws2.setMode("work")
	a.tabs = append(a.tabs, ws2)

	if ws1.diffLayoutSignal() != ws2.diffLayoutSignal() {
		t.Fatal("workspaces should share one app-level diff layout signal")
	}
	ws1.setDiffLayout(1)
	if got := ws2.diffPrefs().Layout; got != 1 {
		t.Fatalf("other workspace layout = %d, want 1", got)
	}
	if got := ws2.diffLayoutSignal().Peek(); got != 1 {
		t.Fatalf("other workspace layout signal = %d, want 1", got)
	}

	// headless workspace 使用自有 localDiffSig 同口径更新。
	local := newWorkspace(nil)
	local.setDiffLayout(1)
	if local.diffPrefs().Layout != 1 || local.diffLayoutSignal().Peek() != 1 {
		t.Fatalf("headless layout pref/signal not updated: %+v %d", local.diffPrefs(), local.diffLayoutSignal().Peek())
	}
}

// 减少动效时刷新按钮不再请求动画帧（docs drawing.md/motion.md）。
func TestRefreshButtonRespectsReduceMotion(t *testing.T) {
	ws := newWorkspace(nil)
	ws.setMode("work")
	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.SetReduceMotion(true)
	tt.Frame()
	ws.setScanning(true)
	tt.Frame()
	tt.Frame()
	if tt.FrameRequested() {
		t.Fatal("refresh button requested animation frames under reduce motion")
	}
}

// 最近目录异步落地/刷新不再重建入口页的搜索框：焦点保留。
func TestRecentReloadKeepsSearchFocus(t *testing.T) {
	ws := newWorkspace(nil)
	ws.recent = []string{"/tmp/a", "/tmp/b"}
	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	tt.Frame()
	if err := tt.Focus("搜索最近目录"); err != nil {
		t.Fatalf("focus recent search: %v", err)
	}
	tt.Type("a")
	tt.Frame()
	if ws.recentQuery != "a" {
		t.Fatalf("recent query = %q, want a", ws.recentQuery)
	}
	ws.applyRecent([]string{"/tmp/a", "/tmp/b", "/tmp/c"})
	tt.Frame()
	tt.Frame()
	if !tt.Focused("搜索最近目录") {
		t.Fatal("recent list reload stole focus from search field")
	}
}
