package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"zhimareview/internal/git"
)

// Markdown 内容模式走统一的「统一 / 分栏 / 预览」分段控件：无改动 Markdown
// 默认渲染预览，只开放预览一档；旧源码开关与「查看 diff」勾选已移除。

func mdPreviewWorkspace(t *testing.T) (*workspace, *ui.Tester) {
	t.Helper()
	root := filepath.ToSlash(t.TempDir())
	if err := os.WriteFile(filepath.Join(root, "a.md"), []byte("# 标题\n\n正文\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	ws.openFile(filepath.Join(root, "a.md"))
	waitFileLoaded(t, ws)
	tt := newWorkspaceTester(ws, 1180, 800)
	tt.Frame()
	tt.Frame()
	return ws, tt
}

func TestMarkdownFileDefaultsToPreview(t *testing.T) {
	ws, tt := mdPreviewWorkspace(t)

	// 无改动 Markdown 默认渲染预览，不走源码编辑器
	if !ws.mdPreview {
		t.Fatal("mdPreview = false, want rendered preview by default for unchanged markdown")
	}
	if !tt.HasText("正文") {
		t.Fatalf("markdown content not rendered: %q", tt.Texts())
	}
	if tt.HasText("源码") || tt.HasText("查看 diff") {
		t.Fatalf("retired controls still present: %q", tt.Texts())
	}
	// 三档始终显示，仅预览启用并选中；统一/分栏禁用
	for _, label := range []string{"统一", "分栏", "预览"} {
		info, ok := tt.AccessNamed(label)
		if !ok {
			t.Fatalf("content mode choice %q missing: %q", label, tt.Texts())
		}
		if label == "预览" {
			if info.Disabled || !info.Checked {
				t.Errorf("预览 = disabled:%v checked:%v, want enabled and chosen", info.Disabled, info.Checked)
			}
			continue
		}
		if !info.Disabled {
			t.Errorf("%s should be disabled for an unchanged file", label)
		}
	}
}

// 打开另一个 Markdown 文件同样默认预览（无改动文件只有预览一档），不会
// 落到源码视图。
func TestMarkdownPreviewDefaultOnOpenAnother(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	for _, name := range []string{"a.md", "b.md"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("# 标题 "+name+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	ws.openFile(filepath.Join(root, "a.md"))
	waitFileLoaded(t, ws)
	tt := newWorkspaceTester(ws, 1180, 800)
	tt.Frame()
	tt.Frame()
	if !ws.mdPreview || !tt.HasText("标题 a.md") {
		t.Fatalf("first markdown file not previewed: mdPreview=%v texts=%q", ws.mdPreview, tt.Texts())
	}

	ws.openFile(filepath.Join(root, "b.md"))
	waitFileLoaded(t, ws)
	tt.Frame()
	tt.Frame()
	if !ws.mdPreview || !tt.HasText("标题 b.md") {
		t.Fatalf("next markdown file not previewed: mdPreview=%v texts=%q", ws.mdPreview, tt.Texts())
	}
}

// Markdown 预览的滚动容器必须占头部之外的剩余高度；用 Height(Fill) 会
// 超出窗口底边，滚到底时正文尾部落在窗口外，看起来像内容消失。
func TestMarkdownPreviewScrollsToBottomInsideWindow(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	body := longMarkdownBody("END")
	if err := os.WriteFile(filepath.Join(root, "long.md"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	ws.openFile(filepath.Join(root, "long.md"))
	waitFileLoaded(t, ws)
	tt := newWorkspaceTester(ws, 1180, 800)
	tt.Frame()
	tt.Frame()
	scrollPreviewToEnd(tt)
	end, ok := tt.Find("END")
	if !ok {
		t.Fatalf("END paragraph not found after scrolling: %q", tt.Texts())
	}
	if end.Y < 0 || end.Y+end.H > 800 {
		t.Fatalf("END bounds = %+v, want inside the 800px window", end)
	}
}

// longMarkdownBody 生成足够长、末段带唯一标记的 Markdown 正文；追加在末尾
// 之前的内容不会移动前面段落，便于断言重载前后视口位置。
func longMarkdownBody(marker string) string {
	body := "# 标题\n\n"
	for i := range 120 {
		body += fmt.Sprintf("第 %d 段：这是一段用于滚动测试的 Markdown 正文。\n\n", i)
	}
	return body + marker + "\n"
}

// scrollPreviewToEnd 用滚轮把 Markdown 预览滚到底并等惯性落定。
func scrollPreviewToEnd(tt *ui.Tester) {
	for range 20 {
		tt.Scroll(ui.Point{X: 700, Y: 400}, 0, 500)
		tt.Advance(200 * time.Millisecond)
	}
}

// 文件内容变化（watch 重载）重建预览容器时沿用会话的 scroll 状态：
// 滚到底看文档时，外部改文件不该把预览甩回顶部。
func TestMarkdownPreviewKeepsScrollOnFileReload(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	body := longMarkdownBody("END-ANCHOR")
	path := filepath.Join(root, "long.md")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	ws.openFile(path)
	waitFileLoaded(t, ws)
	tt := newWorkspaceTester(ws, 1180, 800)
	tt.Frame()
	tt.Frame()
	scrollPreviewToEnd(tt)
	before, ok := tt.Find("END-ANCHOR")
	if !ok || before.Y < 0 || before.Y+before.H > 800 {
		t.Fatalf("END-ANCHOR before reload = %+v ok=%v, want inside window", before, ok)
	}

	// 只改文件末尾（追加一段）：前面的 END-ANCHOR 位置不变，滚动位置也应不变
	next := body + "\nTAIL-ADDED\n"
	if err := os.WriteFile(path, []byte(next), 0o644); err != nil {
		t.Fatal(err)
	}
	ws.handleFsEvents(root, []string{"long.md"})
	tt.Frame()
	tt.Frame()
	if ws.dirs.file.content != next {
		t.Fatalf("file content not reloaded")
	}
	after, ok := tt.Find("END-ANCHOR")
	if !ok {
		t.Fatalf("END-ANCHOR missing after reload: %q", tt.Texts())
	}
	if abs32(after.Y-before.Y) > 1 {
		t.Errorf("preview scroll jumped on file reload: END-ANCHOR Y %.1f -> %.1f (want kept)",
			before.Y, after.Y)
	}
	if after.Y < 0 || after.Y+after.H > 800 {
		t.Errorf("END-ANCHOR outside window after reload: %+v", after)
	}
}

// diff 的 Markdown 预览走同一滚动保留契约：允许改文件时两侧重读、重建
// DiffState，但预览视口停在原位置。
func TestDiffMarkdownPreviewKeepsScrollOnReload(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	gitInit(t, root)
	body := longMarkdownBody("END-ANCHOR")
	path := filepath.Join(root, "doc.md")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRun(t, root, "add", "doc.md")
	gitRun(t, root, "commit", "-m", "doc")
	if err := os.WriteFile(path, []byte(body+"\nCHANGED\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	repos := git.FindRepos(root)
	ws.applyScanState(root, repos, git.CollectChanges(repos))
	ws.openDiff(ws.changes[0])
	waitDiffLoaded(t, ws)
	tt := newWorkspaceTester(ws, 1180, 800)
	tt.Frame()
	tt.Frame()
	if err := tt.Click("预览"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	scrollPreviewToEnd(tt)
	before, ok := tt.Find("END-ANCHOR")
	if !ok || before.Y < 0 || before.Y+before.H > 800 {
		t.Fatalf("END-ANCHOR before reload = %+v ok=%v, want inside window", before, ok)
	}

	next := body + "\nCHANGED\n\nTAIL-ADDED\n"
	if err := os.WriteFile(path, []byte(next), 0o644); err != nil {
		t.Fatal(err)
	}
	ws.handleFsEvents(root, []string{"doc.md"})
	waitFor(t, func() bool { return ws.diffv.sides != nil && ws.diffv.sides.newValue == next },
		5*time.Second, "diff content not reloaded")
	tt.Frame()
	tt.Frame()
	after, ok := tt.Find("END-ANCHOR")
	if !ok {
		t.Fatalf("END-ANCHOR missing after diff reload: %q", tt.Texts())
	}
	if abs32(after.Y-before.Y) > 1 {
		t.Errorf("diff preview scroll jumped on reload: END-ANCHOR Y %.1f -> %.1f (want kept)",
			before.Y, after.Y)
	}
	if after.Y < 0 || after.Y+after.H > 800 {
		t.Errorf("END-ANCHOR outside window after diff reload: %+v", after)
	}
}
