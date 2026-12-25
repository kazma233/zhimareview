package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"zhimareview/internal/git"
)

// 顶部搜索浮层的范围固定为整个工作区（全部仓库，含未跟踪）。输入即时搜
// 名字，回车搜内容；结果按目录层级树展示，目录名命中独立成行；改动文件
// 命中带 git 状态；点击命中打开并收起浮层（词与结果保留），Esc 关闭并全清。

// 搜索浮层正文宽随窗口缩放，面板有 20px 内边距：面板 MaxWidth 必须容下
// 两侧内边距，否则正文向右溢出、清空钮贴到面板右缘。
func TestSearchDialogContentFitsPanel(t *testing.T) {
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = "/tmp/x"
	tt := newWorkspaceTester(ws, 1306, 900)
	tt.Frame()
	ws.openSearch()
	tt.Frame()

	panel, ok := tt.AccessByRole(ui.RoleDialog, "")
	if !ok {
		t.Fatalf("dialog panel missing: %v", tt.AccessAll())
	}
	row, ok := tt.AccessNamed("全局搜索 搜索文件 / 目录，回车搜内容")
	if !ok {
		t.Fatalf("search row missing: %v", tt.AccessAll())
	}
	if left := row.Bounds.X - panel.Bounds.X; left < dialogPanelPad-1 {
		t.Errorf("content left margin = %v, want >= %v", left, dialogPanelPad)
	}
	if right := panel.Bounds.X + panel.Bounds.W - (row.Bounds.X + row.Bounds.W); right < dialogPanelPad-1 {
		t.Errorf("content right margin = %v, want >= %v (overflows panel)", right, dialogPanelPad)
	}
	if center := panel.Bounds.X + panel.Bounds.W/2; abs32(center-653) > 1 {
		t.Errorf("dialog center = %v, want window center 653", center)
	}
}

// 搜索结果列表的滚动条不压文本：行右内边距包住轨道宽，文本右缘留在
// 滚动条左侧。
func TestSearchRowsClearScrollbar(t *testing.T) {
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = "/tmp/x"
	repo := git.Repo{Path: "/tmp/x/repo", Name: "repo", Rel: "repo"}
	ws.repos = []git.Repo{repo}
	ws.activeRepo = repo.Path
	ws.rebuildDerived()
	ws.search.query = "keep"
	ws.search.active = "keep"
	ws.search.nameDone = true
	ws.search.hits = []searchHit{{
		repoPath: repo.Path,
		path:     "keep.txt",
		abs:      repo.Path + "/keep.txt",
	}}
	ws.refreshSearchRows()
	th := testThemeWithScrollbar(10)
	tt := newThemedWorkspaceTester(ws, 1000, 600, th)
	tt.Frame()
	ws.openSearch()
	tt.Frame()
	tt.Frame()

	list, ok := tt.AccessByRole(ui.RoleList, "")
	if !ok {
		t.Fatalf("search result list missing: %v", tt.AccessAll())
	}
	row, ok := tt.AccessByRole(ui.RoleListItem, "keep.txt")
	if !ok {
		t.Fatalf("search row missing: %v", tt.AccessAll())
	}
	gutter := ui.ScrollbarStyle{}.Resolve(th).TrackWidth
	listRight := list.Bounds.X + list.Bounds.W
	assertSymmetricGutterFor(t, gutter, "search row", list.Bounds, row.Bounds)
	search, ok := tt.AccessNamed("全局搜索 搜索文件 / 目录，回车搜内容")
	if !ok {
		t.Fatalf("search field missing: %v", tt.AccessAll())
	}
	assertSymmetricGutterFor(t, gutter, "search field", list.Bounds, search.Bounds)
	var label ui.AccessInfo
	foundLabel := false
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleText && info.Name == "keep.txt" {
			label, foundLabel = info, true
			break
		}
	}
	if !foundLabel {
		t.Fatalf("search row label missing: %q", tt.Texts())
	}
	if gap := listRight - (label.Bounds.X + label.Bounds.W); gap < gutter-0.5 {
		t.Errorf("search row text right gap = %.1f, want >= %.0f (bar track)", gap, gutter)
	}
}

// 搜索浮层尺寸随窗口缩放：正文宽高取窗口 72%，小窗保底、大窗封顶；
// 渲染层面板宽高跟随计算结果并保持居中（不再是固定的 560×400）。
func TestSearchDialogSizeFollowsWindow(t *testing.T) {
	sizeCases := []struct {
		winW, winH, wantW, wantH float32
	}{
		{1000, 600, 720, 432},
		{1180, 800, 849.6, 576},
		{1500, 1000, 1040, 720}, // 大窗封顶
		{400, 400, 560, 400},    // 矮窗保底
	}
	for _, c := range sizeCases {
		if got := searchDialogWidthFor(c.winW); abs32(got-c.wantW) > 0.01 {
			t.Errorf("searchDialogWidthFor(%v) = %v, want %v", c.winW, got, c.wantW)
		}
		if got := searchDialogHeightFor(c.winH); abs32(got-c.wantH) > 0.01 {
			t.Errorf("searchDialogHeightFor(%v) = %v, want %v", c.winH, got, c.wantH)
		}
	}

	for _, dims := range []struct{ w, h float32 }{
		{1000, 600},
		{1180, 800},
		{1500, 1000},
	} {
		ws := newWorkspace(nil)
		ws.setMode("work")
		ws.root = "/tmp/x"
		tt := newWorkspaceTester(ws, dims.w, dims.h)
		tt.Frame()
		ws.openSearch()
		tt.Frame()
		tt.Frame()

		panel, ok := tt.AccessByRole(ui.RoleDialog, "")
		if !ok {
			t.Fatalf("dialog panel missing at %vx%v: %v", dims.w, dims.h, tt.AccessAll())
		}
		wantW := searchDialogWidthFor(dims.w) + 2*dialogPanelPad
		wantH := searchDialogHeightFor(dims.h) + 2*dialogPanelPad
		// 面板按内容定高，边框另占 2px；宽度受 MaxWidth 钳制不计边框。
		if abs32(panel.Bounds.W-wantW) > 2.5 {
			t.Errorf("panel width at %vx%v = %v, want %v", dims.w, dims.h, panel.Bounds.W, wantW)
		}
		if abs32(panel.Bounds.H-wantH) > 2.5 {
			t.Errorf("panel height at %vx%v = %v, want %v", dims.w, dims.h, panel.Bounds.H, wantH)
		}
		row, ok := tt.AccessNamed("全局搜索 搜索文件 / 目录，回车搜内容")
		if !ok {
			t.Fatalf("search row missing at %vx%v: %v", dims.w, dims.h, tt.AccessAll())
		}
		wantSearchW := searchDialogWidthFor(dims.w) - 2*testGutter()
		if abs32(row.Bounds.W-wantSearchW) > 1 {
			t.Errorf("search row width at %vx%v = %v, want %v (dialog width minus symmetric gutters)", dims.w, dims.h, row.Bounds.W, wantSearchW)
		}
		if center := panel.Bounds.X + panel.Bounds.W/2; abs32(center-dims.w/2) > 1 {
			t.Errorf("panel center at %vx%v = %v, want %v", dims.w, dims.h, center, dims.w/2)
		}
	}
}

func searchWorkspace(t *testing.T) (*workspace, *ui.Tester, string) {
	t.Helper()
	root := filepath.ToSlash(t.TempDir())
	run := func(dir string, args ...string) {
		if _, err := git.Run(dir, args...); err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
	}
	// 仓库 utils：needle_dir 目录与文件内容都含 "needle"
	repo := root + "/utils"
	if err := os.MkdirAll(repo+"/needle_dir", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(repo+"/needle_docs", 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(p, c string) {
		if err := os.WriteFile(repo+"/"+p, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("needle_dir/a.txt", "hello needle world\n")
	write("plain.txt", "nothing here\n")
	write("hit.txt", "has needle inside\n") // 已提交且无改动：changes 模式搜不到
	write("needle_docs/keep.txt", "keep\n") // 目录名命中（文件名与内容不含词）
	if err := os.MkdirAll(repo+"/chainX/chainY", 0o755); err != nil {
		t.Fatal(err)
	}
	// 纯过路链：chainX/chainY 段名不含词、无分叉，拍平时合并成一行
	write("chainX/chainY/needledeep.txt", "deep needle\n")
	run(root, "init") // 根目录不是仓库（无 .git）
	run(repo, "init")
	// 仓库级身份：夹具的 commit 不依赖全局 git 配置
	run(repo, "config", "user.name", "t")
	run(repo, "config", "user.email", "t@t")
	run(repo, "add", ".")
	run(repo, "commit", "-m", "init")

	// 两处未暂存改动：命中文件的 git 状态断言用
	appendLine := func(p, line string) {
		f, err := os.OpenFile(filepath.Join(repo, p), os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.WriteString(line); err != nil {
			t.Fatal(err)
		}
		f.Close()
	}
	appendLine("plain.txt", "needle in plain\n")
	appendLine("needle_dir/a.txt", "more needle\n")

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	repos := git.FindRepos(root)
	ws.applyScanState(root, repos, git.CollectChanges(repos))
	tt := newWorkspaceTester(ws, 1180, 800)
	tt.Frame()
	tt.Frame()
	return ws, tt, repo
}

// 工作区全范围：搜全部文件（含未跟踪）与目录名；结果按目录层级树展示，
// 目录名命中独立成行（哪怕目录下没有命中文件）；改动文件命中带 git 状态。
func TestSearchNamesAndDirs(t *testing.T) {
	ws, tt, repo := searchWorkspace(t)

	ws.search.query = "needle"
	ws.onSearchQueryChanged()
	tt.Frame()
	tt.Frame()

	// 文件名命中：needle_dir/a.txt（有改动）与 needledeep.txt（无改动）；
	// 目录名命中：needle_dir、needle_docs
	foundChanged, foundClean, foundDir := false, false, false
	for _, h := range ws.search.hits {
		if h.path == "needle_dir/a.txt" {
			foundChanged = true
			// 改动文件命中带 git 状态（渲染成状态字母与状态色）
			if h.code != "M" || h.section != "unstaged" {
				t.Fatalf("changed hit status = %s/%s, want M/unstaged", h.code, h.section)
			}
		}
		if h.path == "chainX/chainY/needledeep.txt" {
			foundClean = true
			if h.code != "" {
				t.Fatalf("clean hit carries status %s/%s, want none", h.code, h.section)
			}
		}
		if h.dir && h.path == "needle_docs" {
			foundDir = true
		}
	}
	if !foundChanged {
		t.Fatalf("hits = %+v, want needle_dir/a.txt", ws.search.hits)
	}
	if !foundClean {
		t.Fatalf("hits = %+v, want chainX/chainY/needledeep.txt", ws.search.hits)
	}
	if !foundDir {
		t.Fatalf("hits = %+v, want needle_docs dir-name hit", ws.search.hits)
	}

	// 拍平行带状态字母与等级：改动文件 M → rankMod；无改动文件不带字母
	rows := buildSearchRows(ws.search.hits, ws.search.openDirs)
	statusRow, cleanRow := false, false
	for i := range rows {
		if rows[i].label == "a.txt" && rows[i].letter == "M" && rows[i].rank == rankMod {
			statusRow = true
		}
		if rows[i].label == "needledeep.txt" && rows[i].letter == "" {
			cleanRow = true
		}
	}
	if !statusRow {
		t.Fatalf("rows = %+v, want a.txt row with M letter and rankMod", rows)
	}
	if !cleanRow {
		t.Fatalf("rows = %+v, want needledeep.txt row without status letter", rows)
	}

	// 结果树：needle_docs 是 branch 行（目录名命中独立成行），文件 a.txt
	// 嵌在 needle_dir 目录链下（不是平铺的完整路径行）
	rows = buildSearchRows(ws.search.hits, ws.search.openDirs)
	var needleDocsRow, fileRow, repoRow *sideRow
	for i := range rows {
		if rows[i].branch && rows[i].label == "needle_docs" {
			needleDocsRow = &rows[i]
		}
		// 仓库锚行在最顶层（depth 0）：仓库名是 branch，目录链与文件嵌在它下面
		if rows[i].branch && rows[i].label == "utils" && rows[i].depth == 0 {
			repoRow = &rows[i]
		}
		if !rows[i].branch && rows[i].label == "a.txt" {
			fileRow = &rows[i]
		}
	}
	if repoRow == nil {
		t.Fatalf("rows = %+v, want repo anchor row at top", rows)
	}
	// 纯过路链压缩：chainX/chainY 合并成一行 branch，不出现单独的 chainX 行
	chainRow, chainSeg := (*sideRow)(nil), false
	for i := range rows {
		if rows[i].branch && rows[i].label == "chainX/chainY" {
			chainRow = &rows[i]
		}
		if rows[i].branch && rows[i].label == "chainX" {
			chainSeg = true
		}
	}
	if chainRow == nil || chainSeg {
		t.Fatalf("rows = %+v, want compacted chainX/chainY branch without lone chainX", rows)
	}
	// 压缩链的文件叶子嵌在其下
	leafUnder := false
	for i := range rows {
		if !rows[i].branch && rows[i].label == "needledeep.txt" && rows[i].depth == chainRow.depth+1 {
			leafUnder = true
		}
	}
	if !leafUnder {
		t.Fatalf("needledeep.txt not under compacted chain row")
	}
	if needleDocsRow == nil {
		t.Fatalf("rows = %+v, want needle_docs branch row", rows)
	}
	if !needleDocsRow.nameHit {
		t.Fatalf("needle_docs row not marked as name hit")
	}
	if fileRow == nil {
		t.Fatalf("rows = %+v, want a.txt leaf row", rows)
	}
	// a.txt 的深度必须大于 needle_dir 目录行的深度（嵌在目录链下）
	dirDepth := -1
	for i := range rows {
		if rows[i].branch && rows[i].label == "needle_dir" {
			dirDepth = rows[i].depth
		}
	}
	if dirDepth < 0 || fileRow.depth != dirDepth+1 {
		t.Fatalf("a.txt depth %v, want needle_dir depth %v + 1", fileRow.depth, dirDepth)
	}

	// branch 行点击折叠：折叠后子行从拍平结果里消失
	if ws.search.openDirs == nil {
		ws.search.openDirs = map[string]bool{}
	}
	ws.search.openDirs[repo+"/needle_dir"] = false
	rows = buildSearchRows(ws.search.hits, ws.search.openDirs)
	for i := range rows {
		if rows[i].label == "a.txt" {
			t.Fatalf("file row still present after collapsing the dir")
		}
	}
	_ = repo
}

// 内容搜索（回车）：全仓库命中，含未跟踪文件与无改动文件。
func TestSearchContentOnSubmit(t *testing.T) {
	ws, tt, _ := searchWorkspace(t)

	ws.search.query = "needle"
	ws.onSearchQueryChanged()
	tt.Frame()
	// 回车前没有内容命中
	if len(ws.search.contentHits) != 0 || ws.search.contentDone {
		t.Fatalf("content hits before submit: %+v", ws.search.contentHits)
	}

	ws.runContentSearch()
	tt.Frame()
	tt.Frame()

	if !ws.search.contentDone {
		t.Fatalf("contentDone = false after submit")
	}
	if len(ws.search.hits) != 0 {
		t.Fatalf("name hits still present after content search: %+v", ws.search.hits)
	}
	paths := map[string]bool{}
	for _, h := range ws.search.contentHits {
		paths[h.path] = true
	}
	// keep.txt 内容不含词：不命中（needle_docs 只在名字/目录命中里出现）
	for _, want := range []string{"needle_dir/a.txt", "hit.txt", "plain.txt"} {
		if !paths[want] {
			t.Fatalf("content hits lack %s: %v", want, paths)
		}
	}
	if paths["needle_docs/keep.txt"] {
		t.Fatalf("keep.txt should not match, hits = %v", paths)
	}
}

// 结果点击文件叶子打开文件（复用 openFile 管线，加载完成后生效）；无改动
// 文件走只读查看。
func TestSearchOpenFileHit(t *testing.T) {
	ws, tt, _ := searchWorkspace(t)
	ws.search.query = "needle"
	ws.onSearchQueryChanged()
	tt.Frame()
	tt.Frame()

	ws.openFile(ws.root + "/utils/hit.txt")
	waitFileLoaded(t, ws)
	tt.Frame()
	if ws.dirs.file == nil || ws.diffv.open != nil {
		t.Fatalf("clean file leaf should open read-only view: file=%v diff=%v", ws.dirs.file != nil, ws.diffv.open != nil)
	}
}

// 搜索浮层交互：常态没有浮层；点顶栏放大镜或 Cmd/Ctrl+Shift+F 唤出（输入框
// 聚焦）；SearchField 的 Esc 先清词，空框再按 Esc 由 Dialog 关闭，open
// signal 的 Watch 清空全部搜索状态。
func TestSearchOpenClose(t *testing.T) {
	ws, tt, _ := searchWorkspace(t)

	// 常态：没有浮层
	if tt.HasText("搜索文件 / 目录，回车搜内容") {
		t.Fatalf("search overlay visible in normal state")
	}

	// Cmd/Ctrl+Shift+F 唤出浮层
	tt.Key(ui.Cmd|ui.Shift, ui.KeyF)
	tt.Frame()
	tt.Frame()
	if !ws.search.open {
		t.Fatalf("open = false after Cmd/Ctrl+Shift+F")
	}
	if !tt.HasText("输入搜索文件与目录") {
		t.Fatalf("empty hint not shown, texts=%v", tt.Texts())
	}

	// 点顶栏放大镜同样唤出（已开时只是聚焦输入框，不破坏状态）
	tt.Type("needle")
	tt.Frame()
	tt.Frame()
	if !ws.searching() {
		t.Fatalf("results not shown after typing")
	}

	// SearchField 的 Esc 先清词，浮层留在原地
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()
	if !ws.search.open {
		t.Fatal("first Esc closed the overlay, want it to clear the query")
	}
	if ws.search.active != "" || ws.search.query != "" ||
		len(ws.search.hits) != 0 || len(ws.search.contentHits) != 0 || ws.search.contentDone {
		t.Fatalf("search state not cleared by first Esc: %+v", ws.search)
	}
	if !tt.HasText("输入搜索文件与目录") {
		t.Fatalf("guide hint not restored after first Esc, texts=%v", tt.Texts())
	}

	// 空框再按 Esc 才关闭浮层
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()
	if ws.search.open || ws.search.active != "" || ws.search.query != "" ||
		len(ws.search.hits) != 0 || len(ws.search.contentHits) != 0 || ws.search.contentDone {
		t.Fatalf("search state not cleared: %+v", ws.search)
	}
	if tt.HasText("搜索文件 / 目录，回车搜内容") {
		t.Fatalf("overlay still visible after close")
	}

	// 点顶栏放大镜再次唤出
	if err := tt.Click("搜索文件与内容"); err != nil {
		t.Fatalf("click search icon: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if !ws.search.open {
		t.Fatalf("open = false after clicking search icon")
	}
}

// 清空钮：只清词与结果，浮层留在原地并把焦点送回输入框（退出浮层是 Esc/
// 点遮罩的事）；回焦后用键盘输入能继续搜。
func TestSearchClearKeepsOverlayAndRefocuses(t *testing.T) {
	ws, tt, _ := searchWorkspace(t)
	tt.Key(ui.Cmd|ui.Shift, ui.KeyF)
	tt.Frame()
	tt.Frame()
	tt.Type("needle")
	tt.Frame()
	tt.Frame()
	if !ws.searching() {
		t.Fatalf("results not shown before clear")
	}

	// 框架 SearchField 的清空钮（有词时才出现）
	if err := tt.Click("Clear"); err != nil {
		t.Fatalf("click clear: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if !ws.search.open {
		t.Fatalf("overlay closed after clear")
	}
	if ws.search.query != "" || ws.search.active != "" || len(ws.search.hits) != 0 || len(ws.search.contentHits) != 0 {
		t.Fatalf("search state not cleared: %+v", ws.search)
	}
	if !tt.HasText("输入搜索文件与目录") {
		t.Fatalf("guide hint not restored, texts=%v", tt.Texts())
	}

	// 回焦：清空后直接键入，文本进入搜索框
	tt.Type("hit")
	tt.Frame()
	tt.Frame()
	if ws.search.query != "hit" {
		t.Fatalf("query = %q after typing, want input refocused", ws.search.query)
	}
}

// 内容命中点击后跳到命中的行：行号不只在结果里展示，打开文件要定位到它。
func TestSearchContentHitJumpsToLine(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	repo := root + "/repo"
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	var body strings.Builder
	for i := 1; i <= 300; i++ {
		if i == 250 {
			body.WriteString("needle here\n")
			continue
		}
		fmt.Fprintf(&body, "line %d\n", i)
	}
	if err := os.WriteFile(repo+"/long.txt", []byte(body.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init"}, {"add", "."}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-m", "init"}} {
		if _, err := git.Run(repo, args...); err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
	}

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	ws.applyScanState(root, git.FindRepos(root), git.CollectChanges(git.FindRepos(root)))

	tt := newWorkspaceTester(ws, 1180, 800)
	tt.Frame()
	ws.search.query = "needle"
	ws.onSearchQueryChanged()
	ws.runContentSearch()
	ws.openSearch() // 结果行在浮层里：不开浮层没有可点的行
	tt.Frame()
	tt.Frame()
	if len(ws.search.contentHits) != 1 || ws.search.contentHits[0].line != 250 {
		t.Fatalf("content hits = %+v, want the one at line 250", ws.search.contentHits)
	}

	// 点击内容命中行：打开文件并跳到该行
	if err := tt.Click("250 needle here"); err != nil {
		t.Fatalf("click content hit: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if ws.dirs.file == nil || ws.dirs.file.ed == nil {
		t.Fatal("the file did not open")
	}
	ed := ws.dirs.file.ed
	top := float32(ed.LineTop(249))
	bottom := top + float32(ed.LineTop(250)-float64(top))
	if float32(ed.ScrollY()) > top || float32(ed.ScrollY())+float32(ed.ViewportHeight()) < bottom {
		t.Fatalf("the view scrolled to %v, which doesn't show line 250 at %v", ed.ScrollY(), top)
	}
}

// 点击内容命中：带改动的文件直接打开 diff 并定位到新侧命中的行。
func TestSearchContentHitJumpsInDiff(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	repo := root + "/repo"
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	var body strings.Builder
	for i := 1; i <= 300; i++ {
		fmt.Fprintf(&body, "line %d\n", i)
	}
	if err := os.WriteFile(repo+"/long.txt", []byte(body.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init"}, {"add", "."}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-m", "init"}} {
		if _, err := git.Run(repo, args...); err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
	}
	// 工作区把第 250 行改成需要的内容：内容命中在该行，diff 的新侧同样在
	changed := strings.Replace(body.String(), "line 250\n", "needle here\n", 1)
	if err := os.WriteFile(repo+"/long.txt", []byte(changed), 0o644); err != nil {
		t.Fatal(err)
	}

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	ws.applyScanState(root, git.FindRepos(root), git.CollectChanges(git.FindRepos(root)))

	tt := newWorkspaceTester(ws, 1180, 800)
	tt.Frame()
	ws.search.query = "needle"
	ws.onSearchQueryChanged()
	ws.runContentSearch()
	tt.Frame()
	tt.Frame()
	if len(ws.search.contentHits) != 1 || ws.search.contentHits[0].line != 250 {
		t.Fatalf("content hits = %+v, want the one at line 250", ws.search.contentHits)
	}

	for _, seg := range []int{0, 1} {
		// 统一/分栏都定位到新侧的行：布局是全局偏好，打开即按它渲染。
		// 同一行直接再点：点击是瞬时动作（选区归位），重复点击重新打开。
		// 结果行在浮层里：上一轮点中后浮层让位，每轮先唤出
		ws.diffPrefs().Layout = seg
		ws.openSearch()
		tt.Frame()
		if err := tt.Click("250 needle here"); err != nil {
			t.Fatalf("layout %d: click content hit: %v", seg, err)
		}
		// 打开 diff（帧内启动加载）+ 量好行高的一帧 + 定位生效
		for range 4 {
			tt.Frame()
		}
		if ws.diffv.open == nil || ws.diffv.sides == nil {
			t.Fatal("the diff did not open")
		}
		d := ws.diffv.ed
		top := float32(d.LineTop(editor.DiffNew, 249))
		if float32(d.ScrollY()) > top || float32(d.ScrollY())+float32(d.ViewportHeight()) < top {
			t.Fatalf("layout %d: the diff scrolled to %v, which doesn't show the hit's line at %v", seg, d.ScrollY(), top)
		}
	}
}

// 空态文案跟状态机走：名字搜索完成零命中显示「没有文件名命中」（不再卡
// 「搜索中…」）；回车内容搜索完成后（headless 同步管线直达终态）零命中
// 是「没有匹配」。
func TestSearchEmptyStateProgression(t *testing.T) {
	ws, tt, _ := searchWorkspace(t)
	ws.openSearch() // 空态文案在浮层里

	// 输入无命中的词：名字搜索异步跑（headless 下 loadAsync 同步落地），立即完成
	ws.search.query = "zzz-none"
	ws.onSearchQueryChanged()
	tt.Frame()
	tt.Frame()
	if !ws.search.nameDone {
		t.Fatal("name search not done after synchronous filter")
	}
	if !tt.HasText("没有文件名命中") || tt.HasText("搜索中…") {
		t.Fatalf("want 'no name hit' state, texts=%v", tt.Texts())
	}

	// 回车：内容搜索（headless 同步管线）直达终态，零命中是「没有匹配」
	ws.search.active = ws.search.query
	ws.runContentSearch()
	tt.Frame()
	tt.Frame()
	if ws.search.contentRunning {
		t.Fatal("content search still running after sync pipeline")
	}
	if !tt.HasText("没有匹配") || tt.HasText("搜索中…") {
		t.Fatalf("want 'no match' state, texts=%v", tt.Texts())
	}
}

// 点中结果后浮层让位给主区（打开的文件要看得见），词与结果保留：再唤出
// 还是同一份结果，多命中连看不用重搜；Esc 才是全清（TestSearchOpenClose）。
func TestSearchOverlayDismissKeepsResults(t *testing.T) {
	ws, tt, _ := searchWorkspace(t)
	ws.openSearch()
	ws.search.query = "needle"
	ws.onSearchQueryChanged()
	ws.runContentSearch()
	tt.Frame()
	tt.Frame()
	if !ws.search.open || !ws.searching() {
		t.Fatalf("overlay not showing results: open=%v searching=%v", ws.search.open, ws.searching())
	}

	// 点内容命中行（行文本唯一，不与两栏列表撞行）：打开带改动的文件进
	// diff + 浮层收起
	if err := tt.Click("2 needle in plain"); err != nil {
		t.Fatalf("click content hit: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if ws.diffv.open == nil || !ws.diffv.fromDir {
		t.Fatal("changed file diff did not open after clicking the hit")
	}
	if ws.search.open {
		t.Fatal("overlay did not yield after opening the hit")
	}
	if ws.search.query != "needle" || len(ws.search.contentHits) == 0 || len(ws.search.hits) != 0 {
		t.Fatalf("search state lost on dismiss: query=%q hits=%d content=%d",
			ws.search.query, len(ws.search.hits), len(ws.search.contentHits))
	}

	// 再唤出：结果还在（输入新词才整体重置）
	ws.openSearch()
	tt.Frame()
	tt.Frame()
	if !ws.search.open || !tt.HasText("2 needle in plain") {
		t.Fatalf("results not restored on reopen, texts=%v", tt.Texts())
	}
}

// 结果列表是稳定的 List：search.rev 变化只更新状态文案/行信号，不重造
// 整个结果树（否则快速输入/内容搜索会触发框架 remake 预算）。
func TestSearchResultListStableAcrossRev(t *testing.T) {
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = "D:/repos"
	repo := git.Repo{Path: "D:/repos/a", Name: "a", Rel: "a"}
	ws.repos = []git.Repo{repo}
	ws.activeRepo = repo.Path
	ws.rebuildDerived()
	for i := range 30 {
		ws.search.hits = append(ws.search.hits, searchHit{
			repoPath: repo.Path,
			path:     fmt.Sprintf("f%02d.txt", i),
			abs:      repo.Path + fmt.Sprintf("/f%02d.txt", i),
			code:     "M",
			section:  "unstaged",
		})
	}
	ws.search.active = "f"
	ws.search.nameDone = true
	ws.refreshSearchRows()
	ws.openSearch()

	tt := newWorkspaceTester(ws, 1180, 800)
	tt.Frame()
	tt.Frame()
	n := len(tt.Remakes())
	for range 3 {
		bumpSig(&ws.search.rev)
		tt.Frame()
	}
	for _, r := range tt.Remakes()[n:] {
		if r.Remade() && strings.Contains(r.At, "search.go") && r.Made > 50 {
			t.Errorf("search list remade %d nodes at %s (%s)", r.Made, r.At, r.Cause)
		}
	}
	if !tt.HasText("f00.txt") {
		t.Fatalf("search rows missing: %q", tt.Texts())
	}
}

// 长内容行不再预截断：结果行保留完整原文（SingleLine 负责在超出浮层宽时
// 在行尾省略），窗口大小变化也不改变文本长度。
func TestSearchContentRowShowsFullText(t *testing.T) {
	long := "needle " + strings.Repeat("x", 240)
	hit := searchHit{
		repoPath: "/tmp/x/repo", path: "long.txt", abs: "/tmp/x/repo/long.txt",
		line: 1, text: long,
	}
	rows := buildSearchRows([]searchHit{hit}, nil)
	want := "1 " + long
	found := false
	for _, r := range rows {
		if r.label == want {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("rows = %+v, want full content line %q (no manual truncation)", rows, want)
	}

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = "/tmp/x"
	repo := git.Repo{Path: "/tmp/x/repo", Name: "repo", Rel: "repo"}
	ws.repos = []git.Repo{repo}
	ws.activeRepo = repo.Path
	ws.rebuildDerived()
	ws.search.query = "needle"
	ws.search.active = "needle"
	ws.search.nameDone = true
	ws.search.contentDone = true
	ws.search.contentHits = []searchHit{hit}
	ws.refreshSearchRows()
	tt := newWorkspaceTester(ws, 1000, 600)
	tt.Frame()
	ws.openSearch()
	tt.Frame()
	tt.Frame()
	if !tt.HasText(want) {
		t.Fatalf("full content line missing from rendered rows: %q", tt.Texts())
	}
	rect, ok := tt.Find(want)
	if !ok {
		t.Fatalf("full content line has no rendered box: %q", tt.Texts())
	}
	if rect.W > searchDialogWidthFor(1000)+1 {
		t.Errorf("content line box W = %v, want clipped within dialog width %v", rect.W, searchDialogWidthFor(1000))
	}
}

// 命中在长行靠后时，渲染按当前行宽裁掉前缀让高亮留在可见范围（前导 …），
// 窗口变宽保留更多前文；不再用固定字数按比例截取。
func TestSearchContentLabelKeepsMatchVisible(t *testing.T) {
	text := strings.Repeat("a", 200) + "needle" + strings.Repeat("z", 200)
	ms, me := matchRange(text, "needle")
	if ms != 200 || me != 206 {
		t.Fatalf("matchRange = (%d,%d), want byte offsets (200,206)", ms, me)
	}
	uni := "前needle后"
	us, ue := matchRange(uni, "NEEDLE")
	if us != len("前") || ue != len("前needle") {
		t.Fatalf("matchRange(unicode) = (%d,%d), want byte offsets (%d,%d)", us, ue, len("前"), len("前needle"))
	}
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = "/tmp/x"
	repo := git.Repo{Path: "/tmp/x/repo", Name: "repo", Rel: "repo"}
	ws.repos = []git.Repo{repo}
	ws.activeRepo = repo.Path
	ws.rebuildDerived()
	ws.search.query = "needle"
	ws.search.active = "needle"
	ws.search.nameDone = true
	ws.search.contentDone = true
	ws.search.contentHits = []searchHit{{
		repoPath: repo.Path, path: "long.txt", abs: repo.Path + "/long.txt",
		line: 1, text: text, matchStart: ms, matchEnd: me,
	}}
	ws.refreshSearchRows()
	tt := newWorkspaceTester(ws, 1000, 600)
	tt.Frame()
	ws.openSearch()
	tt.Frame()
	tt.Frame()

	contentLabel := func() string {
		best := ""
		for _, s := range tt.Texts() {
			if strings.HasPrefix(s, "1 …") && strings.Contains(s, "needle") && len(s) > len(best) {
				best = s
			}
		}
		if best == "" {
			t.Fatalf("trimmed content label with visible match missing: %q", tt.Texts())
		}
		return best
	}
	narrow := contentLabel()
	if !strings.HasPrefix(narrow, "1 …") || !strings.Contains(narrow, "needle") {
		t.Fatalf("narrow label = %q, want leading ellipsis and visible match", narrow)
	}
	if got := ws.search.highlight.Count(); got != 1 {
		t.Fatalf("highlighted matches = %d, want 1 for the visible content hit", got)
	}
	rect, ok := tt.Find(narrow)
	if !ok {
		t.Fatalf("trimmed content label has no box: %q", narrow)
	}
	if rect.W > searchDialogWidthFor(1000)+1 {
		t.Errorf("trimmed label W = %v, want within dialog width %v", rect.W, searchDialogWidthFor(1000))
	}

	tt.Resize(1500, 1000)
	tt.Frame()
	tt.Frame()
	wide := contentLabel()
	if len([]rune(wide)) <= len([]rune(narrow)) {
		t.Fatalf("wide label %q not longer than narrow %q", wide, narrow)
	}
	if !strings.Contains(wide, "needle") {
		t.Fatalf("wide label lost match: %q", wide)
	}
}

// 超长单行内容（minified 文件等）不能整行 shape/复制：滚动结果列表时
// 行文本与无障碍名字保持有界，避免 CoreText 布局与行模型把内存吃爆。
func TestSearchContentLongLineLabelsStayBounded(t *testing.T) {
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = "/tmp/x"
	repo := git.Repo{Path: "/tmp/x/repo", Name: "repo", Rel: "repo"}
	ws.repos = []git.Repo{repo}
	ws.activeRepo = repo.Path
	ws.rebuildDerived()
	ws.search.query = "needle"
	ws.search.active = "needle"
	ws.search.nameDone = true
	ws.search.contentDone = true
	long := strings.Repeat("a", 50000) + "needle" + strings.Repeat("z", 50000)
	ms, me := matchRange(long, "needle")
	for i := range 30 {
		ws.search.contentHits = append(ws.search.contentHits, searchHit{
			repoPath: repo.Path, path: fmt.Sprintf("f%02d.txt", i),
			abs:  repo.Path + fmt.Sprintf("/f%02d.txt", i),
			line: 1, text: long, matchStart: ms, matchEnd: me,
		})
	}
	ws.refreshSearchRows()
	tt := newWorkspaceTester(ws, 1000, 600)
	tt.Frame()
	ws.openSearch()
	tt.Frame()
	tt.Frame()

	assertBounded := func(stage string) {
		t.Helper()
		for _, s := range tt.Texts() {
			if len(s) > 1024 {
				t.Fatalf("%s: rendered/a11y text length %d exceeds bound (300KB line leaked into text)", stage, len(s))
			}
		}
	}
	assertBounded("initial")
	for range 12 {
		tt.Scroll(ui.Point{X: 500, Y: 350}, 0, 120)
		tt.Advance(300 * time.Millisecond)
		assertBounded("scrolled")
	}
}

// 回车内容搜索与输入名字搜索互斥：回车后只展示内容命中、名字命中清空
// （文件名独有命中消失）；重新输入查询词回到名字模式、内容结果清空。
func TestSearchContentModeExcludesNameHits(t *testing.T) {
	ws, tt, _ := searchWorkspace(t)
	ws.openSearch()
	tt.Frame()
	tt.Frame()
	ws.search.query = "needle"
	ws.onSearchQueryChanged()
	tt.Frame()
	tt.Frame()
	if len(ws.search.hits) == 0 {
		t.Fatal("name hits missing before content search")
	}
	if !tt.HasText("keep.txt") || !tt.HasText("needle_docs") {
		t.Fatalf("name-only hits missing before content search: %q", tt.Texts())
	}

	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()
	if len(ws.search.contentHits) == 0 {
		t.Fatal("content hits missing after Enter")
	}
	if len(ws.search.hits) != 0 {
		t.Fatalf("name hits still present after content search: %+v", ws.search.hits)
	}
	if !tt.HasText("2 needle in plain") {
		t.Fatalf("content hit row missing: %q", tt.Texts())
	}
	if tt.HasText("keep.txt") || tt.HasText("needle_docs") {
		t.Errorf("name-only hits still shown in content mode: %q", tt.Texts())
	}

	// 改查询词重新走名字搜索：内容命中清空，名字命中恢复
	ws.search.query = "keep"
	ws.onSearchQueryChanged()
	tt.Frame()
	tt.Frame()
	if ws.search.contentDone || len(ws.search.contentHits) != 0 {
		t.Fatalf("content mode leaked into new query: done=%v hits=%d", ws.search.contentDone, len(ws.search.contentHits))
	}
	if !tt.HasText("keep.txt") {
		t.Fatalf("name hit missing after returning to name mode: %q", tt.Texts())
	}
	if tt.HasText("2 needle in plain") {
		t.Errorf("old content hit still shown after new query: %q", tt.Texts())
	}
}

// 结果文本里的查询词用框架 TextHighlight 标出；active 变化后重算。
func TestSearchHighlightsMatches(t *testing.T) {
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = "D:/repos"
	repo := git.Repo{Path: "D:/repos/a", Name: "a", Rel: "a"}
	ws.repos = []git.Repo{repo}
	ws.activeRepo = repo.Path
	ws.rebuildDerived()
	ws.search.hits = []searchHit{{repoPath: repo.Path, path: "needle.txt", abs: repo.Path + "/needle.txt"}}
	ws.search.active = "needle"
	ws.search.nameDone = true
	ws.refreshSearchRows()
	ws.openSearch()

	tt := newWorkspaceTester(ws, 1180, 800)
	tt.Frame()
	tt.Frame()
	if ws.search.highlight == nil {
		t.Fatal("search highlight not created")
	}
	if got := ws.search.highlight.Count(); got == 0 {
		t.Fatalf("highlighted matches = %d, want > 0", got)
	}
}

// 历史页唤出浮层点中结果：打开的内容渲染在工作区页的主区，先切回工作区页
// 再打开——否则浮层收起后用户停在历史页，看不到任何反馈。
func TestSearchHitFromHistoryPageSwitchesBack(t *testing.T) {
	ws, tt, _ := searchWorkspace(t)
	ws.setMainTab(1)
	tt.Frame()

	ws.openSearch()
	ws.search.query = "needle"
	ws.onSearchQueryChanged()
	ws.runContentSearch()
	tt.Frame()
	tt.Frame()
	if !ws.search.open || !ws.searching() {
		t.Fatalf("overlay not showing results on history page")
	}

	if err := tt.Click("2 needle in plain"); err != nil {
		t.Fatalf("click content hit: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if ws.mainTab != 0 {
		t.Fatalf("mainTab = %d, want back on workspace page", ws.mainTab)
	}
	if ws.diffv.open == nil {
		t.Fatal("changed file hit did not open diff")
	}
}
