package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"zhimareview/internal/git"
)

// clickLeftPane 点击左栏里精确文本所在的行。项目卡可能出现同名文本，tt.Click
// 只按文本找首个匹配会点错；用左栏实际宽度限定命中范围。
// clickTreeCaret 点击树条目的箭头热区（行首 LetterW=14 宽度的中心）。
func clickTreeCaret(t *testing.T, ws *workspace, tt *ui.Tester, label string) {
	t.Helper()
	info, ok := tt.AccessByRole(ui.RoleTreeItem, label)
	if !ok || info.Bounds.W <= 0 || info.Bounds.X+info.Bounds.W > ws.leftSizeSig.Peek()+1 {
		t.Fatalf("left pane tree item %q not found: %v", label, tt.Texts())
	}
	tt.ClickAt(ui.Point{X: info.Bounds.X + 7, Y: info.Bounds.Y + info.Bounds.H/2})
}

func clickLeftPane(t *testing.T, ws *workspace, tt *ui.Tester, label string) {
	t.Helper()
	for _, info := range tt.AccessAll() {
		if info.Name == label && info.Bounds.W > 0 && info.Bounds.X+info.Bounds.W <= ws.leftSizeSig.Peek()+1 {
			tt.ClickAt(ui.Point{X: float32(info.Bounds.X + info.Bounds.W/2), Y: float32(info.Bounds.Y + info.Bounds.H/2)})
			return
		}
	}
	t.Fatalf("left pane text %q not found: %v", label, tt.Texts())
}

// 层级树的行点击契约：改动树默认全展开，点 branch 行收起该层子树
// （已选中的行也不例外），再点重新展开；点叶子行打开 diff。
func TestChangesTreeToggle(t *testing.T) {
	// 仓库放在工作区根的 demo 子目录：仓库行标签（demo）与顶栏项目名
	//（根目录随机名）不同字——顶栏现在也显示根名，根即仓库时 Click 会
	// 按构建序先点到顶栏。改动再放一层 sub：文件视图目录树默认全收起（根层
	// 只有 demo 行），base.txt 只出现在改动树里——HasText 是全窗子串
	// 匹配，跨视图同名行会误判
	root := filepath.ToSlash(t.TempDir())
	repo := root + "/demo"
	gitInit(t, repo)
	if err := os.MkdirAll(filepath.Join(repo, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "sub", "base.txt"), []byte("base\nv2\n"), 0o644); err != nil {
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
	rootLabel := ws.tree.groups[1].roots[0].label

	tt := newWorkspaceTester(t, ws, 1180, 600)
	tt.Frame()
	tt.Frame()

	// 默认全展开：文件行直接可见
	if !tt.HasText("base.txt") {
		t.Fatalf("tree not expanded by default: %q", tt.Texts())
	}

	// 点根仓库行（branch）→ 收起，子文件消失
	clickLeftPane(t, ws, tt, rootLabel)
	tt.Frame()
	tt.Frame()
	if tt.HasText("base.txt") {
		t.Fatalf("first click did not collapse")
	}
	if got := ws.tree.list.sel.Peek(); got != "" {
		t.Fatalf("selection = %q after click, want cleared (transient click)", got)
	}

	// 再点同一行 → 重新展开（List 的 Changed 只在选区变化时给信号，
	// branch 行点击后选区归 -1，重复点击仍是新选择）
	clickLeftPane(t, ws, tt, rootLabel)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("base.txt") {
		t.Fatalf("second click did not re-expand")
	}

	// 第三次点击 → 再收起（重复点击契约）
	clickLeftPane(t, ws, tt, rootLabel)
	tt.Frame()
	tt.Frame()
	if tt.HasText("base.txt") {
		t.Fatalf("third click did not collapse")
	}

	// 展开后点叶子行 → 打开 diff
	clickLeftPane(t, ws, tt, rootLabel)
	tt.Frame()
	tt.Frame()
	if err := tt.Click("base.txt"); err != nil {
		t.Fatalf("click leaf: %v", err)
	}
	waitFor(t, func() bool { return ws.diffv.open != nil }, 5*time.Second, "leaf click did not open diff")
}

// 回车激活选中行（键盘路径）：List 的 OnActivate 同时听双击，会和点击
// 重复触发，故由 treeList 单独处理 Enter。
func TestFlatListEnterOpensDiff(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	gitInit(t, root)
	if err := os.WriteFile(filepath.Join(root, "base.txt"), []byte("base\nv2\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	repos := git.FindRepos(root)
	ws.applyScanState(root, repos, git.CollectChanges(repos))
	ws.setTreeLayout(true)

	leaf := ""
	for _, r := range ws.tree.flatRows {
		if !r.header {
			leaf = r.label
			ws.tree.flatList.sel.Set(r.id)
			break
		}
	}
	if leaf == "" {
		t.Fatal("no flat file row")
	}

	tt := newWorkspaceTester(t, ws, 1180, 600)
	tt.Frame()
	tt.Frame()
	if err := tt.Focus(leaf); err != nil {
		t.Fatalf("focus flat row %q: %v", leaf, err)
	}
	tt.Key(0, ui.KeyEnter)
	waitFor(t, func() bool { return ws.diffv.open != nil }, 5*time.Second, "Enter did not open diff")
}

// 文件行的重复点击契约：点击是瞬时动作（选区归位），同一文件行再点等同
// 再次打开——已开着也重开（相当于点新文件），会话被关后（外部改动触发
// reconcileOpenDiff → closeDiff 的空态，行仍选中）再点同样能重新打开。
func TestChangesTreeReclickReopensDiff(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	gitInit(t, root)
	if err := os.WriteFile(filepath.Join(root, "base.txt"), []byte("base\nv2\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	repos := git.FindRepos(root)
	ws.applyScanState(root, repos, git.CollectChanges(repos))

	tt := newWorkspaceTester(t, ws, 1180, 600)
	tt.Frame()
	tt.Frame()

	// 首次点击打开
	if err := tt.Click("base.txt"); err != nil {
		t.Fatalf("click leaf: %v", err)
	}
	waitDiffLoaded(t, ws)
	seq1 := ws.diffv.seq

	// 已开着再点同一行：重新打开（世代前移），而不是无声无息
	if err := tt.Click("base.txt"); err != nil {
		t.Fatalf("re-click leaf: %v", err)
	}
	waitDiffLoaded(t, ws)
	if ws.diffv.seq <= seq1 {
		t.Fatalf("re-click did not reopen: seq = %d, want > %d", ws.diffv.seq, seq1)
	}
	seq2 := ws.diffv.seq

	// 会话被关（行选区还在的脱节状态）后再点：重新打开
	ws.closeDiff()
	tt.Frame()
	if ws.diffv.open != nil {
		t.Fatal("closeDiff did not close")
	}
	if err := tt.Click("base.txt"); err != nil {
		t.Fatalf("click leaf after close: %v", err)
	}
	waitDiffLoaded(t, ws)
	if ws.diffv.seq <= seq2 {
		t.Fatalf("click after close did not reopen: seq = %d, want > %d", ws.diffv.seq, seq2)
	}
}

// 列表布局的行点击契约：叶子行经条目 id（与树文件行同构）打开对应 diff，
// 不依赖 flat 下标与行集对齐。
func TestFlatListClickOpensDiff(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	gitInit(t, root)
	if err := os.WriteFile(filepath.Join(root, "base.txt"), []byte("base\nv2\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	repos := git.FindRepos(root)
	ws.applyScanState(root, repos, git.CollectChanges(repos))
	ws.setTreeLayout(true)
	if len(ws.tree.flatRows) == 0 {
		t.Fatal("no flat rows")
	}
	// 第一行是组标题，文件行取首个非标题行
	leaf := ""
	for _, r := range ws.tree.flatRows {
		if !r.header {
			leaf = r.label
			break
		}
	}
	if leaf == "" {
		t.Fatal("no flat file row")
	}

	tt := newWorkspaceTester(t, ws, 1180, 600)
	tt.Frame()
	tt.Frame()
	if err := tt.Click(leaf); err != nil {
		t.Fatalf("click flat row %q: %v", leaf, err)
	}
	waitFor(t, func() bool { return ws.diffv.open != nil }, 5*time.Second, "flat row click did not open diff")
	if got := ws.diffv.open.Path; got != "base.txt" {
		t.Errorf("opened diff = %q, want base.txt", got)
	}
}
