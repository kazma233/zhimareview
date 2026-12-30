package main

import (
	"bytes"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"zhimareview/internal/git"
)

// assertPanelStat 断言统计文本落在归属标识所在的面板头行：单独 HasText 一个
// 数字会被任意行文本满足，这里钉住两者垂直重叠。
func assertPanelStat(t *testing.T, tt *ui.Tester, panel, stats string) {
	t.Helper()
	pr, ok := tt.Find(panel)
	if !ok {
		t.Fatalf("panel %q not found, texts=%q", panel, tt.Texts())
	}
	sr, ok := tt.Find(stats)
	if !ok {
		t.Fatalf("stat %q not found, texts=%q", stats, tt.Texts())
	}
	if sr.Y > pr.Y+pr.H || pr.Y > sr.Y+sr.H {
		t.Fatalf("stat %q at y=%v h=%v, panel %q at y=%v h=%v: not on the same header row",
			stats, sr.Y, sr.H, panel, pr.Y, pr.H)
	}
}

// 工作区视图：面板头行统计（改动数归左栏 diff、仓库数归右栏项目栏）、层级树
// 默认全展开、列表布局显示完整路径；左栏默认 diff，文件视图不构建。
func TestWorkView(t *testing.T) {
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = "D:/repos"
	repos := []git.Repo{{Path: "D:/repos/demo", Name: "demo", Rel: "demo"}}
	changes := []git.Change{
		{RepoPath: "D:/repos/demo", RepoRel: "demo", Path: "src/app.go", Section: "unstaged", Code: "M"},
		{RepoPath: "D:/repos/demo", RepoRel: "demo", Path: "b.txt", Section: "untracked", Code: "?"},
	}
	ws.applyScanState("D:/repos", repos, changes)

	tt := newWorkspaceTester(t, ws, 1180, 800)
	// 面板头行：diff 栏带改动数，项目栏带仓库数与改动数（根目录不存在，默认 diff 不读目录）
	assertPanelStat(t, tt, "diff", "2")
	assertPanelStat(t, tt, "项目", "1 个 · 2 个变更")
	if ws.leftView != leftViewDiff {
		t.Fatalf("leftView = %q, want default diff", ws.leftView)
	}
	if slices.Contains(tt.Texts(), "文件") {
		t.Errorf("texts = %q, file header must not render in default diff view", tt.Texts())
	}
	if len(ws.dirs.cache) != 0 {
		t.Errorf("dir cache = %v, want no directory read in default diff view", ws.dirs.cache)
	}
	// 层级树默认全展开：仓库行与文件行都可见
	if !tt.HasText("demo") {
		t.Errorf("texts = %q, want repo row", tt.Texts())
	}
	if !tt.HasText("app.go") {
		t.Errorf("texts = %q, want files visible under default-expanded tree", tt.Texts())
	}

	// 列表布局：仓库/文件完整路径可见
	ws.setTreeLayout(true)
	tt = newWorkspaceTester(t, ws, 1180, 800)
	if !tt.HasText("demo/src/app.go") {
		t.Errorf("texts = %q, want flat rows", tt.Texts())
	}
}

// 顶栏刷新图标接线：点击后重扫工作区并清掉旧错误。
func TestTopBarRefreshClick(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	ws.applyScanState(root, nil, nil)
	ws.recordErr("sentinel", "old")

	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	if err := tt.Click("刷新"); err != nil {
		t.Fatalf("click refresh: %v", err)
	}
	if ws.err != nil {
		t.Fatalf("err = %+v after refresh, want cleared", ws.err)
	}
}

// 顶栏顺序：导航与动作在最左，打开路径随其后（远离窗口右侧控制按钮）。
func TestTopBarOrder(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	ws.applyScanState(root, nil, nil)

	tt := newWorkspaceTester(t, ws, 1180, 800)
	tab, ok := tt.Find("工作区")
	if !ok {
		t.Fatalf("workspace tab missing, texts=%v", tt.Texts())
	}
	search, ok := tt.AccessNamed("搜索文件与内容")
	if !ok {
		t.Fatalf("search button missing")
	}
	refresh, ok := tt.AccessNamed("刷新")
	if !ok {
		t.Fatalf("refresh button missing")
	}
	path, ok := tt.Find(root)
	if !ok {
		t.Fatalf("path missing, texts=%v", tt.Texts())
	}
	if center := path.Y + path.H/2; abs32(center-22) > 1 {
		t.Errorf("top bar content center Y = %.1f, want 22 (44px bar height)", center)
	}
	sidebar, ok := tt.AccessNamed("隐藏项目栏")
	if !ok {
		t.Fatalf("sidebar toggle missing")
	}
	if !(tab.X < search.Bounds.X && search.Bounds.X < refresh.Bounds.X &&
		refresh.Bounds.X+refresh.Bounds.W <= path.X && path.X+path.W <= sidebar.Bounds.X) {
		t.Fatalf("top bar order: tab x=%v, search x=%v w=%v, refresh x=%v w=%v, path x=%v w=%v, sidebar x=%v w=%v",
			tab.X, search.Bounds.X, search.Bounds.W, refresh.Bounds.X, refresh.Bounds.W, path.X, path.W, sidebar.Bounds.X, sidebar.Bounds.W)
	}
	if right := sidebar.Bounds.X + sidebar.Bounds.W; right > 1180 || right < 1180-20 {
		t.Fatalf("sidebar toggle right edge = %.0f, want pinned to top bar right edge", right)
	}
}

// 首次扫描（尚无仓库）与已有模型的重扫都不改统计文案，扫描态只由顶栏
// 刷新按钮的转圈与禁用呈现。
func TestPanelStatsScanning(t *testing.T) {
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = "D:/repos"
	repos := []git.Repo{{Path: "D:/repos/demo", Name: "demo", Rel: "demo"}}
	changes := []git.Change{
		{RepoPath: "D:/repos/demo", RepoRel: "demo", Path: "a.go", Section: "unstaged", Code: "M"},
		{RepoPath: "D:/repos/demo", RepoRel: "demo", Path: "b.go", Section: "unstaged", Code: "M"},
	}
	ws.applyScanState("D:/repos", repos, changes)
	ws.setScanning(true)

	tt := newWorkspaceTester(t, ws, 1180, 800)
	assertPanelStat(t, tt, "diff", "2")
	assertPanelStat(t, tt, "项目", "1 个 · 2 个变更")

	// 首次扫描（尚无仓库）：项目区不显示「扫描中…」，扫描态归顶栏刷新按钮
	first := newWorkspace(nil)
	first.setMode("work")
	first.root = "D:/missing"
	first.setScanning(true)
	ttFirst := newWorkspaceTester(t, first, 1180, 800)
	ttFirst.Frame()
	if ttFirst.HasText("扫描中…") || ttFirst.HasText("刷新中…") {
		t.Fatalf("texts = %q, want no scanning text in content", ttFirst.Texts())
	}
}

// 扫描结束后内容区空态出现：视图只建一次，统计文案靠面板 rev 绑定更新；
// 模型没变（changed=false）也要 bump，否则空态一直留着。
func TestPanelStatsLeaveScanning(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	ws.setScanning(true)

	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	if tt.HasText("扫描中…") || tt.HasText("没有找到 git 仓库") {
		t.Fatalf("texts = %q, want no scanning or empty state while scanning", tt.Texts())
	}

	// 扫描完成且仓库/改动与旧模型相同：走 changed=false 分支
	ws.applyScanState(root, nil, nil)
	tt.Frame()
	if tt.HasText("扫描中…") {
		t.Fatalf("header still scanning, texts=%v", tt.Texts())
	}
	assertPanelStat(t, tt, "diff", "0")
	assertPanelStat(t, tt, "项目", "0 个 · 0 个变更")
	if !tt.HasText("没有找到 git 仓库") {
		t.Fatalf("texts = %q, want empty state after scan", tt.Texts())
	}
}

// 刷新按钮的扫描态：转圈、禁用、无障碍忙碌，且只在扫描态请求动画帧；
// 扫描中点击不再触发第二轮刷新。
func TestRefreshButtonSpinsAndDisablesWhileScanning(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	ws.applyScanState(root, nil, nil)

	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	if tt.FrameRequested() {
		t.Fatal("idle refresh button asked for frames")
	}
	if info, ok := tt.AccessNamed("刷新"); !ok || info.Disabled || info.Busy {
		t.Fatalf("idle refresh button = %+v ok=%v, want enabled and not busy", info, ok)
	}

	ws.setScanning(true)
	tt.Frame()
	info, ok := tt.AccessNamed("刷新")
	if !ok || !info.Disabled || !info.Busy {
		t.Fatalf("scanning refresh button = %+v ok=%v, want disabled and busy", info, ok)
	}
	if !tt.FrameRequested() {
		t.Fatal("spinning refresh button did not ask for a frame")
	}
	before := tt.Image()
	tt.Advance(200 * time.Millisecond)
	after := tt.Image()
	if bytes.Equal(before.Pix, after.Pix) {
		t.Fatal("refresh icon did not rotate while scanning")
	}

	// 扫描中点击禁用按钮不触发新扫描，也不清错误。
	ws.setErr("sentinel", "keep")
	if err := tt.Click("刷新"); err == nil {
		tt.Frame()
	}
	if ws.errText() == "" {
		t.Fatal("disabled refresh button ran refresh and cleared error")
	}

	// 扫描中走统一刷新入口不会叠第二轮，也不会提前清掉扫描态。
	seq := ws.scanSeq
	ws.refresh()
	if ws.scanSeq != seq || !ws.scanning {
		t.Fatalf("refresh while scanning: seq %d -> %d, scanning=%v", seq, ws.scanSeq, ws.scanning)
	}

	ws.setScanning(false)
	tt.Frame()
	if tt.FrameRequested() {
		t.Fatal("settled refresh button still asked for a frame")
	}
	if info, ok := tt.AccessNamed("刷新"); !ok || info.Disabled || info.Busy {
		t.Fatalf("settled refresh button = %+v ok=%v, want enabled and not busy", info, ok)
	}
}
