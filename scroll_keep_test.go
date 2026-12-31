package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui/editor"
	"zhimareview/internal/git"
)

func numberedBody(n int) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "line %d\n", i)
	}
	return b.String()
}

// 只读文本文件内容变化：复用 editor.State 并 Reset 缓冲，保留滚动位置，
// 不回到顶部；旧实现每次 applyFile 新建 State 会丢滚动。
func TestFileTextKeepsScrollOnReload(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	write(t, root+"/big.txt", numberedBody(240))

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	ws.openFile(root + "/big.txt")
	waitFileLoaded(t, ws)
	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	tt.Frame()

	ed := ws.dirs.file.ed
	if ed == nil || ed.ViewportHeight() <= 0 {
		t.Fatalf("editor not laid out: %+v", ed)
	}
	ed.SetScrollY(ed.LineTop(100))
	tt.Frame()
	before := ed.ScrollY()
	if before <= 0 {
		t.Fatalf("setup scroll = %v, want > 0", before)
	}

	next := numberedBody(240) + "tail added\n"
	write(t, root+"/big.txt", next)
	ws.reloadOpenFile()
	waitFor(t, func() bool {
		return ws.dirs.file != nil && !ws.dirs.file.loading &&
			ws.dirs.file.content == next
	}, 5*time.Second, "file reload not applied")
	tt.Frame()
	if got := ws.dirs.file.ed.Buffer.String(); got != next {
		t.Fatalf("buffer = %q, want updated content", got)
	}
	if got := ws.dirs.file.ed.ScrollY(); got <= 0 || abs32(float32(got-before)) > 1 {
		t.Fatalf("scroll = %v after reload, want kept near %v", got, before)
	}
}

// 主 diff 内容变化：复用 DiffState 并 Reset 两侧缓冲，保留滚动位置。
func TestDiffKeepsScrollOnReload(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	gitInit(t, root)
	write(t, root+"/big.txt", numberedBody(220))
	gitRun(t, root, "add", ".")
	gitRun(t, root, "commit", "-m", "base")
	changed := numberedBody(220)
	changed = strings.Replace(changed, "line 180\n", "line 180 changed\n", 1)
	write(t, root+"/big.txt", changed)

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	repos := git.FindRepos(root)
	ws.applyScanState(root, repos, git.CollectChanges(repos))
	ws.diffPrefs().Expand = true
	ws.openDiff(ws.changes[0])
	waitDiffLoaded(t, ws)
	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	tt.Frame()

	ed := ws.diffv.ed
	if ed == nil || ed.ViewportHeight() <= 0 {
		t.Fatalf("diff not laid out: %+v", ed)
	}
	ed.SetScrollY(ed.LineTop(editor.DiffNew, 100))
	tt.Frame()
	before := ed.ScrollY()
	if before <= 0 {
		t.Fatalf("setup scroll = %v, want > 0", before)
	}

	next := changed + "tail added\n"
	write(t, root+"/big.txt", next)
	ws.reloadDiff()
	waitFor(t, func() bool {
		return ws.diffv.sides != nil && ws.diffv.sides.newValue == next && !ws.diffv.loading
	}, 5*time.Second, "diff reload not applied")
	tt.Frame()
	if got := ws.diffv.ed.New.String(); got != next {
		t.Fatalf("new buffer = %q, want updated content", got)
	}
	if got := ws.diffv.ed.ScrollY(); got <= 0 || abs32(float32(got-before)) > 1 {
		t.Fatalf("diff scroll = %v after reload, want kept near %v", got, before)
	}
}

// 提交历史详情：外层滚动位置归会话持有，同一提交切布局/重挂详情时保持，
// 换到不同提交才回到顶部。
func TestHistoryDetailKeepsScroll(t *testing.T) {
	root := testRepoTwoFileCommit(t, 300)
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	ws.setMainTab(1)
	ws.activeRepo = root
	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	tt.Frame()
	if len(ws.hist.commits) == 0 {
		t.Fatal("no commits loaded")
	}
	ws.setHistSel(0)
	ws.loadCommitDetail(ws.hist.commits[0])
	waitFor(t, func() bool { return !ws.hist.detailLoading && ws.hist.detailText != "" }, 5*time.Second, "detail not loaded")
	tt.Frame()
	tt.Frame()

	ws.hist.detailScroll.ScrollTo(0, 120)
	tt.Frame()
	tt.Frame()
	before := ws.hist.detailScroll.Y()
	if before <= 0 {
		t.Fatalf("setup detail scroll = %v, want > 0", before)
	}

	// 同提交重挂详情（等价于切布局/重新应用同一补丁）：滚动位置保持
	ws.applyCommitDetail(root, ws.hist.commits[0], ws.hist.detailText, nil)
	tt.Frame()
	tt.Frame()
	if got := ws.hist.detailScroll.Y(); abs32(got-before) > 1 {
		t.Fatalf("detail scroll = %v after rebuild, want kept %v", got, before)
	}
	// 同提交再次请求加载：内容已加载完成，早退不重读、滚动位置保持
	detail := ws.hist.detailText
	ws.loadCommitDetail(ws.hist.commits[0])
	if ws.hist.detailLoading || ws.hist.detailText != detail {
		t.Fatalf("same commit detail reloaded: loading=%v", ws.hist.detailLoading)
	}
	if got := ws.hist.detailScroll.Y(); abs32(got-before) > 1 {
		t.Fatalf("detail scroll = %v after same-commit load, want kept %v", got, before)
	}

	// 换到另一提交：从顶部开始
	ws.setHistSel(1)
	ws.loadCommitDetail(ws.hist.commits[1])
	waitFor(t, func() bool { return !ws.hist.detailLoading && ws.hist.detailText != "" }, 5*time.Second, "second detail not loaded")
	tt.Frame()
	tt.Frame()
	if got := ws.hist.detailScroll.Y(); got != 0 {
		t.Fatalf("new commit detail scroll = %v, want 0", got)
	}
}
