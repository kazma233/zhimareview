package main

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// 提交详情逐文件补丁：DiffView 是 FitContent——与行等高、由外层 ScrollView
// 滚动。样式上不叠加 Grow(1)：Grow 会覆盖内容高度（beta.12 与 beta.13 实测
// 都会把小 diff 撑到视口外，行下留白并传导给后续文件；小 diff 看不出，真实
// 提交的首个文件几乎总是大 diff）。断言守住的是观察行为：小文件的 diff 与
// 内容等高，不被撑满。
// 回归断言：小文件的 diff 编辑器保持与行数相当的高度，并与大文件的元素
// 高度拉开内容比例。

func TestCommitDetailFileDiffHeights(t *testing.T) {
	root := testRepoTwoFileCommit(t, 300)

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	ws.setMainTab(1)
	ws.activeRepo = root
	tt := newWorkspaceTester(ws, 1180, 800)
	tt.Frame()
	if len(ws.hist.commits) == 0 {
		t.Fatal("no commits loaded")
	}
	// 最新提交 = 同时改 a.txt（300 行，改动在中部）与 b.txt（3 行）的那次
	ws.hist.sel = 0
	ws.loadCommitDetail(ws.hist.commits[0])
	waitFor(t, func() bool { return !ws.hist.detailLoading && ws.hist.detailText != "" }, 5*time.Second, "detail not loaded")
	tt.Frame()
	tt.Frame()

	var editors []ui.Rect
	hdrB, foundB := float32(0), false
	for _, n := range tt.Access().Nodes {
		if n.Bounds.W <= 0 || n.Bounds.H <= 0 {
			continue
		}
		r := ui.Rect{X: float32(n.Bounds.X), Y: float32(n.Bounds.Y), W: float32(n.Bounds.W), H: float32(n.Bounds.H)}
		switch {
		case n.Label == "b.txt":
			hdrB, foundB = r.Y, true
		case n.Label == "New text": // diff 新侧编辑器的无障碍名，一个 DiffView 一个
			editors = append(editors, r)
		}
	}
	if !foundB || len(editors) < 2 {
		t.Fatalf("detail elements missing: b.txt header=%v editors=%+v", foundB, editors)
	}
	sort.Slice(editors, func(i, j int) bool { return editors[i].Y < editors[j].Y })
	if editors[1].Y < hdrB-1 {
		t.Fatalf("editor order wrong: second editor top=%.1f before b.txt header=%.1f", editors[1].Y, hdrB)
	}
	// editors[0]=a.txt 的 diff（294 行），editors[1]=b.txt 的 diff（6 行）
	big, small := editors[0].H, editors[1].H
	if small > 500 {
		t.Fatalf("b.txt diff editor height=%.1f, want content-fit (≈120)", small)
	}
	if big < 3*small {
		t.Fatalf("a.txt diff editor height=%.1f not proportional to b.txt's %.1f; FitContent lost", big, small)
	}
}

// testRepoTwoFileCommit 建单仓库：基线 + 一次同时改 a.txt/b.txt 的提交。
// a.txt 新版共 aLines 行，改动集中在中部（大文件触发折叠分隔条）。
func testRepoTwoFileCommit(t *testing.T, aLines int) string {
	t.Helper()
	root := filepath.ToSlash(t.TempDir())
	gitInit(t, root)

	write(t, root+"/a.txt", makeAFile(10))
	write(t, root+"/b.txt", "m1\nm2\nm3\n")
	gitRun(t, root, "add", ".")
	gitRun(t, root, "commit", "-m", "two files")

	// 新版：行数变多，中部一行改写
	newBody := makeAFile(aLines)
	newBody = strings.Replace(newBody, fmt.Sprintf("l%d", aLines/2), fmt.Sprintf("l%d changed", aLines/2), 1)
	write(t, root+"/a.txt", newBody)
	write(t, root+"/b.txt", "m1\nm2 changed\nm3\n")
	gitRun(t, root, "commit", "-am", "change both")
	return root
}

func makeAFile(n int) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "l%d\n", i)
	}
	return b.String()
}
