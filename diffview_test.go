package main

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"zhimareview/internal/git"
)

// pngBytes 生成一张 2×2 纯色 PNG（图片夹具）：不同色值内容可区分。
func pngBytes(t *testing.T, r, g, b uint8) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	for y := 0; y < 2; y++ {
		for x := 0; x < 2; x++ {
			img.Set(x, y, color.RGBA{R: r, G: g, B: b, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// writePNG 在 root 下写一张图片文件（夹具）。
func writePNG(t *testing.T, root, name string, data []byte) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, name), data, 0o644); err != nil {
		t.Fatal(err)
	}
}

// diff 流程：真仓库夹具 → 打开 diff → 头部与两侧内容 → 还原 hunk 落盘。
func TestDiffViewAndRevert(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	gitInit(t, root)
	// 修改基线文件产生 unstaged 改动
	if err := os.WriteFile(filepath.Join(root, "base.txt"), []byte("base\nchanged\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	repos := git.FindRepos(root)
	ws.applyScanState(root, repos, git.CollectChanges(repos))
	if len(ws.changes) != 1 {
		t.Fatalf("changes = %d, want 1", len(ws.changes))
	}
	change := ws.changes[0]

	// 打开 diff（headless 下 goroutine 同步完成）
	ws.openDiff(change)
	waitFor(t, func() bool { return !ws.diffv.loading && ws.diffv.sides != nil }, 5*time.Second, "diff not loaded")

	tt := newWorkspaceTester(t, ws, 1180, 800)
	if !tt.HasText("base.txt") {
		t.Errorf("texts = %q, want diff header path", tt.Texts())
	}
	// 编辑器行文本不经 a11y Text 元素暴露（官方测试同样只查分隔条/头文案），
	// 内容正确性由缓冲派生的 hunks 断言
	hunks := ws.diffv.ed.Hunks()
	if len(hunks) != 1 || hunks[0].NewStart != 1 || hunks[0].NewEnd != 2 {
		t.Fatalf("hunks = %+v, want one changed line at new line 1", hunks)
	}

	// 还原唯一 hunk → 文件回到基线内容
	ws.revertDiffHunk(hunks[0])
	waitFor(t, func() bool {
		data, err := os.ReadFile(filepath.Join(root, "base.txt"))
		return err == nil && string(data) == "base\n"
	}, 5*time.Second, "revert did not write baseline content")
}

// 重扫落地核对打开中的 diff：文件仍在列表时会话保持（滚动/展开/缓冲属于
// 已打开的内容），文件从列表消失（外部还原/提交）时关闭，主区回到
// 未选择文件的空态。
func TestRescanReconcilesOpenDiff(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	gitInit(t, root)
	write(t, root+"/base.txt", "base\nchanged\n")
	write(t, root+"/keep.txt", "keep\n") // 未跟踪改动，列表保持非空

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	repos := git.FindRepos(root)
	ws.applyScanState(root, repos, git.CollectChanges(repos))
	var target *git.Change
	for i := range ws.changes {
		if ws.changes[i].Path == "base.txt" {
			target = &ws.changes[i]
		}
	}
	if target == nil {
		t.Fatalf("changes = %+v, want base.txt", ws.changes)
	}
	ws.openDiff(*target)
	waitFor(t, func() bool { return !ws.diffv.loading && ws.diffv.sides != nil }, 5*time.Second, "diff not loaded")
	seq := ws.diffv.seq

	// 原样重扫：文件仍在列表，会话不被重开
	ws.rescan(root)
	if ws.diffv.open == nil || ws.diffv.open.Path != "base.txt" {
		t.Fatalf("open diff = %+v, want base.txt kept", ws.diffv.open)
	}
	if ws.diffv.seq != seq || ws.diffv.sides == nil {
		t.Fatal("unchanged rescan must not restart the open session")
	}

	// 外部还原 → 重扫后条目消失 → 会话关闭，主区回到空态
	gitRun(t, root, "checkout", "--", "base.txt")
	ws.rescan(root)
	if ws.diffv.open != nil {
		t.Fatalf("open diff = %+v, want closed after change disappeared", ws.diffv.open)
	}
	if len(ws.changes) != 1 || ws.changes[0].Path != "keep.txt" {
		t.Fatalf("changes = %+v, want only keep.txt", ws.changes)
	}
	tt := newWorkspaceTester(t, ws, 1180, 800)
	if !tt.HasText("点击左侧文件查看") {
		t.Errorf("texts = %q, want empty state of no selected file", tt.Texts())
	}
}

// 目录入口打开的 diff 改动消失：文件仍在磁盘上时回落只读查看（用户从
// 目录树来），文件已被删除则回到未选择空态。
func TestGoneDirDiffFallsBackToFile(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	gitInit(t, root)
	write(t, root+"/base.txt", "base\nchanged\n")

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	repos := git.FindRepos(root)
	ws.applyScanState(root, repos, git.CollectChanges(repos))
	ws.openFile(root + "/base.txt") // 目录入口：带改动文件直接进 diff
	waitDiffLoaded(t, ws)
	if ws.diffv.open == nil || !ws.diffv.fromDir {
		t.Fatalf("dir entry should open diff: %+v", ws.diffv.open)
	}

	// 外部还原：改动消失但文件还在 → 回落只读查看
	gitRun(t, root, "checkout", "--", "base.txt")
	ws.rescan(root)
	if ws.diffv.open != nil {
		t.Fatalf("open diff = %+v, want closed", ws.diffv.open)
	}
	if ws.dirs.file == nil || ws.dirs.file.abs != root+"/base.txt" {
		t.Fatalf("main content = %+v, want read-only file view of base.txt", ws.dirs.file)
	}
	waitFileLoaded(t, ws)

	// 未跟踪文件被删除：改动与文件都消失 → 回到空态
	write(t, root+"/temp.txt", "t\n")
	ws.rescan(root)
	ws.openDiffFromDir(changeAt(t, ws, "temp.txt"))
	waitDiffLoaded(t, ws)
	if err := os.Remove(root + "/temp.txt"); err != nil {
		t.Fatal(err)
	}
	ws.rescan(root)
	if ws.diffv.open != nil || ws.dirs.file != nil {
		t.Fatalf("deleted dir file should land empty: diff=%v file=%v",
			ws.diffv.open != nil, ws.dirs.file != nil)
	}
}

// 文件仍在列表但分区被外部改变（终端里 git add / git reset）：打开会话
// 对齐到新条目——分区徽标、写能力与两侧内容一起跟随。
func TestExternalStageRepointsOpenDiff(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	gitInit(t, root)
	write(t, root+"/base.txt", "base\nchanged\n")

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	repos := git.FindRepos(root)
	ws.applyScanState(root, repos, git.CollectChanges(repos))
	if len(ws.changes) != 1 || ws.changes[0].Section != "unstaged" {
		t.Fatalf("changes = %+v, want one unstaged entry", ws.changes)
	}
	ws.openDiff(ws.changes[0])
	waitFor(t, func() bool { return !ws.diffv.loading && ws.diffv.sides != nil }, 5*time.Second, "diff not loaded")
	if !ws.diffv.ed.HunkActions {
		t.Fatal("unstaged diff should offer hunk actions")
	}

	// 外部暂存 → 重扫对齐到 staged 行：徽标与只读能力跟随
	gitRun(t, root, "add", "base.txt")
	ws.rescan(root)
	if ws.diffv.open == nil || ws.diffv.open.Section != "staged" {
		t.Fatalf("open diff = %+v, want repointed to staged", ws.diffv.open)
	}
	if ws.diffv.ed.HunkActions {
		t.Error("staged diff must be read-only (no hunk actions)")
	}
	if tt := newWorkspaceTester(t, ws, 1180, 800); !tt.HasText("已暂存") {
		t.Errorf("texts = %q, want staged header", tt.Texts())
	}

	// 外部取消暂存 → 回到 unstaged 行；两侧文本与暂存前相同，写能力仍须
	// 恢复（内容比对早退不能带走分区派生的能力）
	gitRun(t, root, "reset", "-q", "HEAD", "--", "base.txt")
	ws.rescan(root)
	if ws.diffv.open == nil || ws.diffv.open.Section != "unstaged" {
		t.Fatalf("open diff = %+v, want repointed back to unstaged", ws.diffv.open)
	}
	if !ws.diffv.ed.HunkActions {
		t.Error("unstaged diff must offer hunk actions again")
	}
	if tt := newWorkspaceTester(t, ws, 1180, 800); !tt.HasText("工作区改动") {
		t.Errorf("texts = %q, want unstaged header", tt.Texts())
	}
}

// 暂存切换：diff 头部按钮后改动进入 staged 区。
func TestStageToggle(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	gitInit(t, root)
	if err := os.WriteFile(filepath.Join(root, "base.txt"), []byte("base\nnew\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	repos := git.FindRepos(root)
	ws.applyScanState(root, repos, git.CollectChanges(repos))
	change := ws.changes[0]

	// 暂存 → staged 区出现该文件
	ws.toggleStageFile(change)
	waitFor(t, func() bool {
		st, err := git.ReadStatus(root)
		if err == nil && len(st.Staged) == 1 {
			return true
		}
		t.Logf("polling: err=%v errText=%q status=%+v", err, ws.errText(), st)
		return false
	}, 5*time.Second, "stage did not apply")

	// 打开中的 diff 分区跟随切换：生产流里头部按钮属于当前打开会话，
	// 暂存完成后 open 已随 flip 进入 staged（传与会话一致的值）
	staged := change
	staged.Section = "staged"
	ws.diffv.open = &staged
	ws.toggleStageFile(staged)
	waitFor(t, func() bool {
		st, err := git.ReadStatus(root)
		if err == nil && len(st.Staged) == 0 && len(st.Unstaged) == 1 {
			return true
		}
		t.Logf("polling: err=%v errText=%q status=%+v", err, ws.errText(), st)
		return false
	}, 5*time.Second, "unstage did not apply")
	if ws.diffv.open.Section != "unstaged" {
		t.Errorf("open diff section = %q, want unstaged after unstage", ws.diffv.open.Section)
	}
}

// diffPane 打开会话：applyDiffState 旧世代结果丢弃、当前世代落地；
// flip 同会话内翻转分区且世代不变。
func TestApplyDiffStateSession(t *testing.T) {
	ws := newWorkspace(nil)
	ws.setMode("work")
	v1 := git.Change{RepoPath: "D:/repos/a", Path: "f.txt", Section: "unstaged", Code: "M"}
	v2 := git.Change{RepoPath: "D:/repos/a", Path: "g.txt", Section: "staged", Code: "M"}
	ws.diffv.open = &v1
	ws.diffv.seq = 1

	ws.applyDiffState(2, v2, &diffSides{newValue: "x"}) // 旧世代（已换开别的 diff）
	if ws.diffv.sides != nil {
		t.Fatal("stale-seq result must be discarded")
	}
	ws.applyDiffState(1, v1, &diffSides{newValue: "x"}) // 当前世代
	if ws.diffv.sides == nil || ws.diffv.sides.newValue != "x" {
		t.Fatal("current-seq result must apply")
	}

	before := ws.diffv.seq
	ws.diffv.flip()
	if ws.diffv.open.Section != "staged" {
		t.Errorf("flip section = %q, want staged", ws.diffv.open.Section)
	}
	if ws.diffv.seq != before {
		t.Error("flip must not advance the session")
	}
}

// diff 头部的展开/收起图标开关：紧邻内容控件、无竖线分割；diff 列表
// 打开默认收起（标签「展开未修改」），点击全展开（ExpandUnchanged 置位，
// 标签变「收起未修改」），再点收起还原。切换左栏到文件列表不影响它。
func TestDiffExpandToggle(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	gitInit(t, root)
	write(t, root+"/base.txt", "one\ntwo\nthree\n")
	gitRun(t, root, "commit", "-am", "base")
	write(t, root+"/base.txt", "one\nchanged\nthree\nfour\nfive\n")

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	repos := git.FindRepos(root)
	ws.applyScanState(root, repos, git.CollectChanges(repos))
	ws.openDiff(ws.changes[0]) // diff 列表入口：默认收起
	waitFor(t, func() bool { return !ws.diffv.loading && ws.diffv.sides != nil }, 5*time.Second, "diff not loaded")
	if ws.diffv.ed.ExpandUnchanged {
		t.Fatal("changes-tree diff should default collapsed")
	}

	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	expand, ok := tt.AccessNamed("展开未修改")
	if !ok {
		t.Fatalf("expand toggle missing from diff header: %q", tt.Texts())
	}
	preview, ok := tt.AccessNamed("分栏")
	if !ok {
		t.Fatal("diff layout switch missing")
	}
	if tt.HasText("源码") || tt.HasText("预览") {
		t.Errorf("non-markdown diff should not show source/preview switch: %q", tt.Texts())
	}
	if expand.Bounds.X < 300 {
		t.Errorf("expand toggle X = %.1f, want inside main diff header (not left sidebar)", expand.Bounds.X)
	}
	if abs32((expand.Bounds.Y+expand.Bounds.H/2)-(preview.Bounds.Y+preview.Bounds.H/2)) > 1 {
		t.Errorf("expand toggle center Y = %.1f, content mode switch = %.1f, want same header row",
			expand.Bounds.Y+expand.Bounds.H/2, preview.Bounds.Y+preview.Bounds.H/2)
	}
	if err := tt.Click("展开未修改"); err != nil {
		t.Fatalf("click expand-unchanged: %v", err)
	}
	tt.Frame()
	if !ws.diffv.ed.ExpandUnchanged {
		t.Error("clicking 展开未修改 did not set ExpandUnchanged")
	}
	// 展开后图标语义翻转，可访问标签随之变为「收起未修改」
	if err := tt.Click("收起未修改"); err != nil {
		t.Fatalf("click collapse-unchanged: %v", err)
	}
	tt.Frame()
	if ws.diffv.ed.ExpandUnchanged {
		t.Error("clicking 收起未修改 did not reset ExpandUnchanged")
	}

	// 切换左栏到文件列表只换左栏子树，主区 diff 头部的展开开关不受影响
	if err := tt.Click("目录"); err != nil {
		t.Fatalf("switch left view to files: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if info, ok := tt.AccessNamed("展开未修改"); !ok || info.Disabled {
		t.Fatalf("expand toggle after switching left view = %+v ok=%v, want still enabled in diff header", info, ok)
	}
	if err := tt.Click("展开未修改"); err != nil {
		t.Fatalf("click expand-unchanged with files sidebar: %v", err)
	}
	tt.Frame()
	if !ws.diffv.ed.ExpandUnchanged {
		t.Error("expand toggle should still control open diff while left sidebar shows files")
	}
}

// staged 改名的 diff 两侧：旧侧按 HEAD 旧路径取，新侧按现路径取——实抓：
// 旧侧按现路径找 HEAD 对象必然不存在，改名 diff 打开只剩新侧（旧侧空白）。
func TestLoadSidesStagedRename(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	gitInit(t, root)
	write(t, root+"/aidocs/note.md", "moved\n")
	gitRun(t, root, "add", ".")
	gitRun(t, root, "commit", "-m", "base")
	if err := os.MkdirAll(filepath.Join(root, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	gitRun(t, root, "mv", "aidocs/note.md", "docs/note.md")

	repos := git.FindRepos(root)
	changes := git.CollectChanges(repos)
	if len(changes) != 1 || changes[0].Code != "R" {
		t.Fatalf("changes = %+v, want 1 staged rename", changes)
	}
	sides, err := loadSides(changes[0])
	if err != nil {
		t.Fatalf("loadSides: %v", err)
	}
	if sides.binary || sides.oldValue != "moved\n" || sides.newValue != "moved\n" {
		t.Fatalf("sides = old %q new %q binary %v, want both sides moved",
			sides.oldValue, sides.newValue, sides.binary)
	}
}

// 打开文本 diff 焦点进官方编辑器：方向键直接移动光标，无需先点一下
// （DiffState 无聚焦查询 API，用光标行为断言——滚动受视口余量影响不稳）。
func TestDiffTextFocusesEditor(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	gitInit(t, root)
	write(t, root+"/base.txt", "changed\n"+strings.Repeat("pad\n", 40))

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	repos := git.FindRepos(root)
	ws.applyScanState(root, repos, git.CollectChanges(repos))
	ws.openDiff(ws.changes[0])
	waitDiffLoaded(t, ws)

	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	tt.Frame()
	cursor0 := ws.diffv.ed.Cursor()
	for i := 0; i < 5; i++ {
		tt.Key(0, ui.KeyDown)
	}
	if ws.diffv.ed.Cursor() == cursor0 {
		t.Fatal("arrow keys never reached the editor: focus did not land on open")
	}
	// 焦点被移走后，同内容重读不得抢回。编辑器标签随系统语言（Code
	// editor），先用「Tab 后方向键不再推动光标」自证焦点确实离开了
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	moved := ws.diffv.ed.Cursor()
	tt.Key(0, ui.KeyDown)
	if ws.diffv.ed.Cursor() != moved {
		t.Skip("Tab did not move focus away in this view; reload-steal not observable")
	}
	cursor1 := ws.diffv.ed.Cursor()
	ws.reloadDiff()
	tt.Frame()
	tt.Frame()
	for i := 0; i < 3; i++ {
		tt.Key(0, ui.KeyDown)
	}
	if ws.diffv.ed.Cursor() != cursor1 {
		t.Fatal("same-content reload stole the focus back to the editor")
	}
}

// 图片 diff 的两侧字节按分区语义取：unstaged 旧=index/新=工作区、staged
// 旧=HEAD/新=index（不是工作区字节——旧实现只读工作区，staged 显示错版本、
// 删除的图片完全看不到）、untracked 仅新侧。
func TestLoadSidesImageBytes(t *testing.T) {
	red, green, blue := pngBytes(t, 255, 0, 0), pngBytes(t, 0, 255, 0), pngBytes(t, 0, 0, 255)
	committed := func(t *testing.T, root string, data []byte) {
		t.Helper()
		writePNG(t, root, "pic.png", data)
		gitRun(t, root, "add", ".")
		gitRun(t, root, "commit", "-m", "base")
	}
	scan := func(t *testing.T, root string) []git.Change {
		t.Helper()
		changes := git.CollectChanges(git.FindRepos(root))
		if len(changes) != 1 {
			t.Fatalf("changes = %+v, want exactly one entry", changes)
		}
		return changes
	}

	t.Run("unstaged 修改", func(t *testing.T) {
		root := filepath.ToSlash(t.TempDir())
		gitInit(t, root)
		committed(t, root, red)
		writePNG(t, root, "pic.png", green)

		sides, err := loadSides(scan(t, root)[0])
		if err != nil {
			t.Fatalf("loadSides: %v", err)
		}
		if !sides.binary || !bytes.Equal(sides.binOld, red) || !bytes.Equal(sides.binNew, green) {
			t.Fatalf("sides binary=%v old=%v new=%v, want old=red new=green",
				sides.binary, sides.binOld, sides.binNew)
		}
	})

	t.Run("staged 修改取 index 版本", func(t *testing.T) {
		root := filepath.ToSlash(t.TempDir())
		gitInit(t, root)
		committed(t, root, red)
		writePNG(t, root, "pic.png", green)
		gitRun(t, root, "add", "pic.png")
		writePNG(t, root, "pic.png", blue) // 工作区再改：staged diff 与工作区无关

		changes := git.CollectChanges(git.FindRepos(root))
		// 工作区再改后 staged 与 unstaged 两条并存，挑 staged 条目
		var staged *git.Change
		for i := range changes {
			if changes[i].Section == "staged" {
				staged = &changes[i]
			}
		}
		if staged == nil {
			t.Fatalf("changes = %+v, want a staged entry", changes)
		}
		sides, err := loadSides(*staged)
		if err != nil {
			t.Fatalf("loadSides: %v", err)
		}
		if !sides.binary || !bytes.Equal(sides.binOld, red) || !bytes.Equal(sides.binNew, green) {
			t.Fatalf("sides binary=%v old=%v new=%v, want old=red new=index green (not worktree blue)",
				sides.binary, sides.binOld, sides.binNew)
		}
	})

	t.Run("unstaged 删除保留旧图", func(t *testing.T) {
		root := filepath.ToSlash(t.TempDir())
		gitInit(t, root)
		committed(t, root, red)
		if err := os.Remove(filepath.Join(root, "pic.png")); err != nil {
			t.Fatal(err)
		}

		sides, err := loadSides(scan(t, root)[0])
		if err != nil {
			t.Fatalf("loadSides: %v", err)
		}
		if !sides.binary || !bytes.Equal(sides.binOld, red) || len(sides.binNew) != 0 {
			t.Fatalf("sides binary=%v old=%v new=%v, want old=red new empty",
				sides.binary, sides.binOld, sides.binNew)
		}
	})

	t.Run("untracked 仅新侧", func(t *testing.T) {
		root := filepath.ToSlash(t.TempDir())
		gitInit(t, root)
		writePNG(t, root, "pic.png", green)

		changes := scan(t, root)
		if changes[0].Section != "untracked" {
			t.Fatalf("changes = %+v, want one untracked entry", changes)
		}
		sides, err := loadSides(changes[0])
		if err != nil {
			t.Fatalf("loadSides: %v", err)
		}
		if !sides.binary || len(sides.binOld) != 0 || !bytes.Equal(sides.binNew, green) {
			t.Fatalf("sides binary=%v old=%v new=%v, want old empty new=green",
				sides.binary, sides.binOld, sides.binNew)
		}
	})
}

// 图片 diff 的落地与渲染：applyDiffState 解码两侧 bitmap、sidesContentEqual
// 对两侧字节生效；渲染两侧出两列、删除只剩旧侧列、非图片二进制维持
// 「二进制文件」空态，且图片 diff 头部不渲染统一/分栏布局开关。
func TestDiffImageSidesRender(t *testing.T) {
	red, green := pngBytes(t, 255, 0, 0), pngBytes(t, 0, 255, 0)

	t.Run("解码与相等比对", func(t *testing.T) {
		ws := newWorkspace(nil)
		ws.setMode("work")
		v := git.Change{RepoPath: "D:/repos/a", Path: "pic.png", Section: "unstaged", Code: "M"}
		ws.diffv.open = &v
		ws.diffv.seq = 1
		ws.applyDiffState(1, v, &diffSides{binary: true, binOld: red, binNew: green})
		if !sidesContentEqual(ws.diffv.sides, &diffSides{binary: true, binOld: red, binNew: green}) {
			t.Fatal("identical binary sides must compare equal")
		}
		if sidesContentEqual(ws.diffv.sides, &diffSides{binary: true, binOld: green, binNew: green}) {
			t.Fatal("different binOld must compare unequal")
		}

		// 内容变化归位图片缩放；同内容重放（watch 重读）早退保持
		ws.diffv.imgZoom.scale = 3
		ws.applyDiffState(1, v, &diffSides{binary: true, binOld: green, binNew: red})
		if ws.diffv.imgZoom.scale != 1 {
			t.Fatal("content change must reset image zoom")
		}
		ws.diffv.imgZoom.scale = 3
		ws.applyDiffState(1, v, &diffSides{binary: true, binOld: green, binNew: red})
		if ws.diffv.imgZoom.scale != 3 {
			t.Fatal("same-content reapply must keep image zoom")
		}
	})

	t.Run("两侧并排", func(t *testing.T) {
		root := filepath.ToSlash(t.TempDir())
		gitInit(t, root)
		writePNG(t, root, "pic.png", red)
		gitRun(t, root, "add", ".")
		gitRun(t, root, "commit", "-m", "base")
		writePNG(t, root, "pic.png", green)

		ws := newWorkspace(nil)
		ws.setMode("work")
		ws.root = root
		repos := git.FindRepos(root)
		ws.applyScanState(root, repos, git.CollectChanges(repos))
		if len(ws.changes) != 1 {
			t.Fatalf("changes = %+v, want exactly one entry", ws.changes)
		}
		ws.openDiff(ws.changes[0])
		waitDiffLoaded(t, ws)

		tt := newWorkspaceTester(t, ws, 1180, 800)
		if !tt.HasText("旧版") || !tt.HasText("新版") {
			t.Errorf("texts = %q, want both side labels", tt.Texts())
		}
		if tt.HasText("二进制文件") {
			t.Errorf("texts = %q, binary empty state must be gone", tt.Texts())
		}
		// 图片 diff 没有文本内容控件：统一/分栏与源码/预览都不显示
		for _, label := range []string{"统一", "分栏", "源码", "预览"} {
			if info, ok := tt.AccessNamed(label); ok {
				t.Errorf("image diff should not show %q, got %+v", label, info)
			}
		}
		// 展开未修改开关只在文本 diff 时出现在 diff 头部，图片 diff 不显示
		if info, ok := tt.AccessNamed("展开未修改"); ok {
			t.Errorf("expand toggle = %+v, want hidden for image diff", info)
		}
		// 尺寸·大小信息随列头展示（解码成功才有）
		sizeShown := false
		for _, s := range tt.Texts() {
			if strings.Contains(s, "×") && strings.Contains(s, "·") {
				sizeShown = true
			}
		}
		if !sizeShown {
			t.Errorf("texts = %q, want size · bytes info", tt.Texts())
		}
		// 滚轮落在任一列都缩放同一份状态（两列联动）：先在新版列、再在旧版列
		tt.Frame()
		tt.Frame()
		tt.Wheel(ui.Point{X: float32(800), Y: float32(400)}, 0, -40, false, 0) // 新版列
		if ws.diffv.imgZoom.scale <= 1 {
			t.Errorf("wheel over the new pane should zoom the shared state, scale = %v", ws.diffv.imgZoom.scale)
		}
		mark := ws.diffv.imgZoom.scale
		tt.Wheel(ui.Point{X: float32(400), Y: float32(400)}, 0, -40, false, 0) // 旧版列
		if ws.diffv.imgZoom.scale <= mark {
			t.Errorf("wheel over the old pane should zoom the shared state, scale %v -> %v", mark, ws.diffv.imgZoom.scale)
		}
		// 打开请求把焦点送进新版列：键盘无需点击即可缩放（联动状态）
		if !tt.Focused("新版图片") {
			t.Errorf("focus = %v, want the new-image pane focused on open", tt.Focused("新版图片"))
		}
		before := ws.diffv.imgZoom.scale
		tt.Key(0, ui.KeyEqual)
		if ws.diffv.imgZoom.scale <= before {
			t.Error("keyboard + should zoom the focused image pane")
		}
	})

	t.Run("删除仅旧侧", func(t *testing.T) {
		root := filepath.ToSlash(t.TempDir())
		gitInit(t, root)
		writePNG(t, root, "pic.png", red)
		gitRun(t, root, "add", ".")
		gitRun(t, root, "commit", "-m", "base")
		if err := os.Remove(filepath.Join(root, "pic.png")); err != nil {
			t.Fatal(err)
		}

		ws := newWorkspace(nil)
		ws.setMode("work")
		ws.root = root
		repos := git.FindRepos(root)
		ws.applyScanState(root, repos, git.CollectChanges(repos))
		if len(ws.changes) != 1 {
			t.Fatalf("changes = %+v, want exactly one entry", ws.changes)
		}
		ws.openDiff(ws.changes[0])
		waitDiffLoaded(t, ws)

		tt := newWorkspaceTester(t, ws, 1180, 800)
		if !tt.HasText("旧版") {
			t.Errorf("texts = %q, want old side label", tt.Texts())
		}
		if tt.HasText("新版") {
			t.Errorf("texts = %q, deleted image must not show new side", tt.Texts())
		}
		// 焦点 Handle 必须绑到实际渲染的旧版列：否则打开请求的聚焦永远
		// 悬空（只绑新版列的旧实现如此）
		tt.Frame()
		tt.Frame()
		if !tt.Focused("旧版图片") {
			t.Error("deleted-image diff must focus the old pane on open")
		}
	})

	t.Run("非图片二进制维持空态", func(t *testing.T) {
		root := filepath.ToSlash(t.TempDir())
		gitInit(t, root)
		write(t, root+"/data.bin", "v1\x00binary")
		gitRun(t, root, "add", ".")
		gitRun(t, root, "commit", "-m", "base")
		write(t, root+"/data.bin", "v2\x00changed")

		ws := newWorkspace(nil)
		ws.setMode("work")
		ws.root = root
		repos := git.FindRepos(root)
		ws.applyScanState(root, repos, git.CollectChanges(repos))
		if len(ws.changes) != 1 {
			t.Fatalf("changes = %+v, want exactly one entry", ws.changes)
		}
		ws.openDiff(ws.changes[0])
		waitDiffLoaded(t, ws)

		tt := newWorkspaceTester(t, ws, 1180, 800)
		if tt.HasText("旧版") || !tt.HasText("二进制文件") {
			t.Errorf("texts = %q, want binary empty state without side labels", tt.Texts())
		}
		if !tt.HasText("无法以文本方式比较，可在侧栏列表右键暂存、取消暂存或还原文件") {
			t.Errorf("texts = %q, want updated binary hint", tt.Texts())
		}
	})
}

// 旧侧对象路径统一按 OrigPath 取（与 staged 分支同口径）。porcelain v1
// 目前对工作区改名报 D + untracked 而非 R，所以这里用合成的 Change 固定
// 规则：status 口径变化或条目来源扩展时，旧侧不会凭空丢内容。
func TestLoadSidesOldPathFromOrigPath(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	gitInit(t, root)
	write(t, root+"/a.txt", "moved\n")
	gitRun(t, root, "add", ".")
	gitRun(t, root, "commit", "-m", "base")
	// 只在磁盘上改名（未暂存）：index 仍指旧路径
	if err := os.Rename(filepath.Join(root, "a.txt"), filepath.Join(root, "b.txt")); err != nil {
		t.Fatal(err)
	}

	text, err := loadSides(git.Change{RepoPath: root, Path: "b.txt", OrigPath: "a.txt", Section: "unstaged", Code: "R"})
	if err != nil {
		t.Fatalf("loadSides: %v", err)
	}
	if text.oldValue != "moved\n" || text.newValue != "moved\n" {
		t.Fatalf("text sides = old %q new %q, want both from old path/index", text.oldValue, text.newValue)
	}
}

// 视图已经运行过之后再打开 diff：内容区只有一层结构重建，编辑器必须
// 能拿到视口并显示折叠分隔条；这是 1.0 retained 模型下最容易坏的生命周期。
func TestDiffViewOpensAfterViewRan(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	body := ""
	for i := range 30 {
		body += fmt.Sprintf("line %d\n", i)
	}
	if err := os.WriteFile(filepath.Join(root, "big.txt"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	gitInit(t, root)
	if err := os.WriteFile(filepath.Join(root, "big.txt"), []byte(body+"changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	repos := git.FindRepos(root)
	ws.applyScanState(root, repos, git.CollectChanges(repos))
	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	ws.openDiff(ws.changes[0])
	tt.Frame()
	tt.Frame()
	if vh := ws.diffv.ed.ViewportHeight(); vh <= 0 {
		t.Fatalf("diff editor viewport = %.1f after opening on a running view", vh)
	}
	found := false
	for _, info := range tt.AccessAll() {
		if strings.Contains(info.Name, "unmodified lines") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("collapsed separator missing: %q", tt.Texts())
	}
}

// 生产根视图路径：app.view -> 当前 workspace 内容 -> TabPanels -> diff。
// 打开 diff 后编辑器的视口必须正常，验证内容区只有必要的结构重建层。
func TestApplicationDiffViewOpensAfterViewRan(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	body := ""
	for i := range 30 {
		body += fmt.Sprintf("line %d\n", i)
	}
	if err := os.WriteFile(filepath.Join(root, "big.txt"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	gitInit(t, root)
	if err := os.WriteFile(filepath.Join(root, "big.txt"), []byte(body+"changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a := restoreApplication(testSession(0, root))
	ws := a.activeTab()
	ws.root = root
	repos := git.FindRepos(root)
	ws.applyScanState(root, repos, git.CollectChanges(repos))
	tt := newTester(t, a.view, 1180, 800)
	tt.Frame()
	ws.openDiff(ws.changes[0])
	tt.Frame()
	tt.Frame()
	if vh := ws.diffv.ed.ViewportHeight(); vh <= 0 {
		t.Fatalf("app diff editor viewport = %.1f", vh)
	}
}

// 程序化切 tab 时 diff 编辑器持有焦点：框架在清理前把焦点移出，下一次
// pointerDown 不能回调到已卸载 editor 的空 context。
func TestTabSwitchWhileDiffFocusedDoesNotCrash(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	body := "one\ntwo\nthree\nfour\nfive\n"
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	gitInit(t, root)
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte(body+"six\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	other := filepath.ToSlash(t.TempDir())
	a := restoreApplication(testSession(0, root, other))
	ws := a.activeTab()
	ws.root = root
	repos := git.FindRepos(root)
	ws.applyScanState(root, repos, git.CollectChanges(repos))
	tt := newTester(t, a.view, 1180, 800)
	tt.Frame()
	ws.openDiff(ws.changes[0])
	tt.Frame()
	tt.Frame()
	ws.diffv.ed.Focus()
	tt.Frame()
	a.setActive(1)
	tt.Frame()
	if err := tt.Click("工作区"); err != nil {
		t.Fatalf("click after tab switch: %v", err)
	}
	tt.Frame()
}

// 打开另一个 diff 时不能复用旧的 DiffState：editor 的 cleanup 会把 c 置空，
// 旧 cleanup 若晚于新 mount 执行，会留下一个仍挂载但 c 为 nil 的编辑器，
// 下一次 pointerDown 就会闪退（框架在清理前把焦点移出旧内容）。
func TestOpenAnotherDiffWhileFocusedDoesNotCrash(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	for _, name := range []string{"a.txt", "b.txt"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("one\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	gitInit(t, root)
	for _, name := range []string{"a.txt", "b.txt"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("two\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	a := restoreApplication(testSession(0, root))
	ws := a.activeTab()
	ws.root = root
	repos := git.FindRepos(root)
	ws.applyScanState(root, repos, git.CollectChanges(repos))
	if len(ws.changes) < 2 {
		t.Fatalf("changes = %d, want 2", len(ws.changes))
	}
	tt := newTester(t, a.view, 1180, 800)
	tt.Frame()
	ws.openDiff(ws.changes[0])
	tt.Frame()
	tt.Frame()
	ws.diffv.ed.Focus()
	tt.Frame()
	ws.openDiff(ws.changes[1])
	tt.Frame()
	tt.Frame()
	if err := tt.Click("提交历史"); err != nil {
		t.Fatalf("click after opening another diff: %v", err)
	}
	tt.Frame()
}

// 二进制改动落地也要重建主区：主区只跟 mainRev 重建，applyDiffState 的
// 二进制分支漏 bump 时，右侧停在上一个文件、行高亮不动——点击看起来
// 没反应（BMP/zip 等二进制的实测症状）。
func TestBinaryDiffLandingRerendersMain(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	gitInit(t, root)
	write(t, root+"/base.txt", "base\nchanged\n")
	if err := os.WriteFile(filepath.Join(root, "blob.bin"), []byte("bin\x00ary"), 0o644); err != nil {
		t.Fatal(err)
	}

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	repos := git.FindRepos(root)
	ws.applyScanState(root, repos, git.CollectChanges(repos))
	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()

	// 先开文本 diff（主区渲染文本），再切二进制：落地必须换到二进制空态
	ws.openDiff(changeAt(t, ws, "base.txt"))
	waitDiffLoaded(t, ws)
	tt.Frame()
	if !tt.HasText("base") {
		t.Fatalf("texts = %q, want text diff rendered first", tt.Texts())
	}

	ws.openDiff(changeAt(t, ws, "blob.bin"))
	waitDiffLoaded(t, ws)
	tt.Frame()
	if !tt.HasText("二进制文件") {
		t.Errorf("texts = %q, want binary placeholder rendered after landing", tt.Texts())
	}
}

// 切到与当前内容相同的另一个文件也要落地：打开即切加载态（bump 主区），
// 落地清 loading——否则内容恰相同时早退守卫把新会话拦下，视图永远停在
// 加载动画。watch 重读的不闪重建由「同一会话」守卫保住。
func TestEqualContentSwitchLands(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	gitInit(t, root)
	write(t, root+"/a.txt", "same\n")
	write(t, root+"/b.txt", "same\n")

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	repos := git.FindRepos(root)
	ws.applyScanState(root, repos, git.CollectChanges(repos))

	ws.openDiff(changeAt(t, ws, "a.txt"))
	waitDiffLoaded(t, ws)
	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()

	ws.openDiff(changeAt(t, ws, "b.txt"))
	waitDiffLoaded(t, ws)
	tt.Frame()
	if ws.diffv.loading {
		t.Error("loading stuck after switching to equal-content file")
	}
	if ws.diffv.open == nil || ws.diffv.open.Path != "b.txt" {
		t.Errorf("open = %+v, want b.txt session landed", ws.diffv.open)
	}
}

// 加载态渲染：切换先过去——loading 期间主区渲染中心加载动画（spinner +
// 文案）。headless 管线同步落地看不到中间帧，手动置加载态断言渲染。
func TestDiffLoadingStateRender(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	gitInit(t, root)

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	repos := git.FindRepos(root)
	ws.applyScanState(root, repos, git.CollectChanges(repos))
	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()

	ws.diffv.open = &git.Change{RepoPath: root, Path: "x.txt", Section: "unstaged"}
	ws.diffv.loading = true
	ws.bumpMain()
	tt.Frame()
	if !tt.HasText("加载中…") {
		t.Errorf("texts = %q, want centered loading state while diff loads", tt.Texts())
	}
}
