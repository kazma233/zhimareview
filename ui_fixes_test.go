package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"zhimareview/internal/fsx"
	"zhimareview/internal/git"
	"zhimareview/internal/store"
)

// 连接成功进入目录选择器后，连接弹窗壳必须卸载；取消选择器不能再露出
// 旧连接弹窗盖住页面。
func TestConnectSuccessUnmountsConnectDialog(t *testing.T) {
	ws := newWorkspace(nil)
	f := &fakeFS{home: "/home/u", dirs: map[string][]fsx.Entry{"/home/u": {}}}
	ws.dialRemote = func(*fsx.Remote, string, bool) (fsx.FS, error) { return f, nil }
	tt := newWorkspaceTester(ws, 1180, 800)
	tt.Frame()
	ws.openConnect()
	tt.Frame()
	if err := tt.Focus("目标"); err != nil {
		t.Fatalf("focus target: %v", err)
	}
	tt.Type("u@h")
	if err := tt.Click("连接"); err != nil {
		t.Fatalf("click connect: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if !ws.dirPick.open {
		t.Fatal("picker should open after successful connect")
	}
	if err := tt.Click("取消"); err != nil {
		t.Fatalf("cancel picker: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if _, ok := tt.AccessNamed("目标"); ok {
		t.Fatalf("stale connect dialog still mounted after success: %v", tt.AccessAll())
	}
}

// 连接在途：主按钮禁用并显示 spinner + 连接中…，表单输入禁用；取消仍可点，
// 关闭模态后迟到成功被世代守卫作废并关闭连接。
func TestConnectBusyShowsProgressAndLocksForm(t *testing.T) {
	ws := newWorkspace(nil)
	q := &testQueue{}
	ws.post = q.post
	started := make(chan struct{})
	release := make(chan struct{})
	f := &fakeFS{home: "/home/u"}
	ws.dialRemote = func(*fsx.Remote, string, bool) (fsx.FS, error) {
		close(started)
		<-release
		return f, nil
	}
	tt := newWorkspaceTester(ws, 1180, 800)
	tt.Frame()
	ws.openConnect()
	tt.Frame()
	if err := tt.Focus("目标"); err != nil {
		t.Fatalf("focus target: %v", err)
	}
	tt.Type("u@h")
	if err := tt.Click("连接"); err != nil {
		t.Fatalf("click connect: %v", err)
	}
	<-started
	tt.Frame()
	tt.Frame()
	busyBtn, ok := tt.AccessNamed("连接中…")
	if !ok || !busyBtn.Disabled {
		t.Fatalf("busy button = %+v ok=%v, want disabled 连接中…", busyBtn, ok)
	}
	if _, ok := tt.AccessNamed("连接"); ok {
		t.Fatal("old 连接 action still exposed while busy")
	}
	if target, ok := tt.AccessNamed("目标"); !ok || !target.Disabled {
		t.Fatalf("target input = %+v ok=%v, want disabled while busy", target, ok)
	}
	// 取消在途仍可点；关闭后结果作废且连接被关闭
	if err := tt.Click("取消"); err != nil {
		t.Fatalf("cancel during dial: %v", err)
	}
	tt.Frame()
	if ws.connect.open {
		t.Fatal("connect modal still open after cancel")
	}
	close(release)
	waitFor(t, func() bool { q.drain(); return f.closes == 1 }, 5*time.Second, "late dial connection not discarded")
	if ws.dirPick.open {
		t.Fatal("late dial result opened picker after cancel")
	}
}

// 应用内通知：设置项操作失败走常驻错误通知（手动关闭），成功复制走 1 秒
// 兜底通知；模态内不再有会把弹窗撑高的内联错误行。
func TestAppNotificationsPersistentErrorAndTransientCopy(t *testing.T) {
	dir := t.TempDir()
	oldOpen := openLogDir
	openLogDir = func(string) error { return errors.New("boom") }
	t.Cleanup(func() { openLogDir = oldOpen })

	_, tt := settingsTestApp(t, dir, store.LoggingPrefs{})
	if err := tt.Click("设置"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("打开日志文件夹"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if !tt.HasText("打开日志文件夹失败") {
		t.Fatalf("error notice missing: %q", tt.Texts())
	}
	if r, ok := tt.Find("打开日志文件夹失败"); !ok || r.W <= 0 || r.H <= 0 {
		t.Fatalf("error notice has no layout: %+v ok=%v", r, ok)
	}
	if _, ok := tt.AccessNamed("关闭通知"); !ok {
		t.Fatalf("notification close button missing accessible name: %v", tt.AccessAll())
	}
	// 错误通知常驻：时间推进后仍在，关闭按钮可点且带名称
	tt.Advance(5 * time.Second)
	tt.Frame()
	if !tt.HasText("打开日志文件夹失败") {
		t.Fatalf("error notice auto dismissed: %q", tt.Texts())
	}
	if err := tt.Click("关闭通知"); err != nil {
		t.Fatalf("click notification close: %v", err)
	}
	tt.Frame()
	if tt.HasText("打开日志文件夹失败") {
		t.Fatalf("notice still shown after close: %q", tt.Texts())
	}

	// 复制路径成功：1 秒兜底通知，到时自动消失
	if err := tt.Click("复制路径"); err != nil {
		t.Fatalf("click copy path: %v", err)
	}
	tt.Frame()
	if !tt.HasText("已复制") {
		t.Fatalf("copy notice missing: %q", tt.Texts())
	}
	tt.Advance(time.Second + 100*time.Millisecond)
	tt.Frame()
	if tt.HasText("已复制") {
		t.Fatalf("copy notice did not expire: %q", tt.Texts())
	}
}

// 整文件还原必须先在确认弹窗确认；取消不改文件，确认后才落盘。
func TestRevertFileRequiresConfirmation(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	gitInit(t, root)
	path := root + "/loose.txt"
	write(t, path, "loose\n")

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	repos := git.FindRepos(root)
	ws.applyScanState(root, repos, git.CollectChanges(repos))
	tt := newWorkspaceTester(ws, 1180, 800)
	tt.Frame()

	if err := tt.RightClick("loose.txt"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("还原文件"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("此操作不可撤销") || !strings.Contains(strings.Join(tt.Texts(), "\n"), path) {
		t.Fatalf("confirm dialog missing detail: %q", tt.Texts())
	}
	if err := tt.Click("取消"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("cancel still deleted file: %v", err)
	}
	if err := tt.RightClick("loose.txt"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("还原文件"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("还原"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("confirmed revert did not delete: %v", err)
	}
}

// 逐块还原同样先确认；取消保留改动。
func TestRevertHunkRequiresConfirmation(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	gitInit(t, root)
	write(t, root+"/base.txt", "changed\n")

	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	repos := git.FindRepos(root)
	ws.applyScanState(root, repos, git.CollectChanges(repos))
	ws.openDiff(ws.changes[0])
	waitDiffLoaded(t, ws)
	hunks := ws.diffv.ed.Hunks()
	if len(hunks) == 0 {
		t.Fatal("no hunks in fixture diff")
	}
	tt := newWorkspaceTester(ws, 1180, 800)
	tt.Frame()
	ws.askRevertDiffHunk(hunks[0])
	tt.Frame()
	if !tt.HasText("还原此块") || !tt.HasText("此操作不可撤销") {
		t.Fatalf("hunk confirm missing: %q", tt.Texts())
	}
	if err := tt.Click("取消"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	data, _ := os.ReadFile(root + "/base.txt")
	if string(data) != "changed\n" {
		t.Fatalf("cancel changed file: %q", data)
	}
}

// 历史工具栏的结果计数/搜索中文案占固定槽位，字段出现或加载状态切换都不让
// 合并提交复选框横移。
func TestHistoryToolbarStatusKeepsCheckboxStable(t *testing.T) {
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = "/tmp/projA"
	ws.activeRepo = "/tmp/projA"
	ws.hist.loading = true
	ws.setMainTab(1)
	tt := newWorkspaceTester(ws, 1180, 800)
	tt.Frame()
	before, ok := tt.AccessNamed("合并提交")
	if !ok {
		t.Fatalf("merge checkbox missing: %q", tt.Texts())
	}
	ws.hist.query = "fix"
	ws.hist.allLoading = true
	bumpSig(&ws.hist.rev)
	tt.Frame()
	if !tt.HasText("搜索中…") {
		t.Fatalf("loading status missing: %q", tt.Texts())
	}
	mid, _ := tt.AccessNamed("合并提交")
	ws.hist.allLoading = false
	ws.hist.commits = nil
	bumpSig(&ws.hist.rev)
	tt.Frame()
	after, _ := tt.AccessNamed("合并提交")
	if abs32(before.Bounds.X-mid.Bounds.X) > 0.5 || abs32(mid.Bounds.X-after.Bounds.X) > 0.5 {
		t.Fatalf("merge checkbox X shifted: %.1f -> %.1f -> %.1f", before.Bounds.X, mid.Bounds.X, after.Bounds.X)
	}
}

// 最近目录行键盘聚焦时移除按钮可见并可点（不再只依赖指针 hover）。
func TestPickerRecentRemoveReachableByFocus(t *testing.T) {
	dir := "/tmp/work/alpha"
	ws := newWorkspace(nil)
	ws.recent = []string{dir}
	tt := newWorkspaceTester(ws, 1180, 800)
	tt.Frame()
	if err := tt.Focus("打开 " + dir); err != nil {
		t.Fatalf("focus recent row: %v", err)
	}
	tt.Frame()
	if err := tt.Click("移除 " + dir); err != nil {
		t.Fatalf("click remove while row focused: %v", err)
	}
	tt.Frame()
	if len(ws.recent) != 0 {
		t.Fatalf("recent = %v, want removed via keyboard-reachable action", ws.recent)
	}
}

// 搜索浮层已开着时再次唤出，输入框重新拿回焦点。
func TestSearchReopenRefocusesInput(t *testing.T) {
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = "/tmp/projA"
	repo := git.Repo{Path: "/tmp/projA", Name: "projA", Rel: "projA"}
	ws.repos = []git.Repo{repo}
	ws.activeRepo = repo.Path
	ws.search.query = "keep"
	ws.search.active = "keep"
	ws.search.nameDone = true
	ws.search.hits = []searchHit{{
		repoPath: repo.Path,
		path:     "keep.txt",
		abs:      repo.Path + "/keep.txt",
	}}
	ws.refreshSearchRows()
	tt := newWorkspaceTester(ws, 1180, 800)
	tt.Frame()
	ws.openSearch()
	tt.Frame()
	tt.Frame()
	// 让焦点离开输入框：点击遮罩外的页面无法（被模态拦截），用 Tab 把焦点
	// 移到面板内其它可聚焦元素后再唤出。
	const searchLabel = "全局搜索 搜索文件 / 目录，回车搜内容"
	if !tt.Focused(searchLabel) {
		t.Fatalf("search input not focused on open: %v", tt.AccessAll())
	}
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	tt.Frame()
	if tt.Focused(searchLabel) {
		t.Fatalf("focus stayed on search input after Tab: %v", tt.AccessAll())
	}
	ws.openSearch()
	tt.Frame()
	tt.Frame()
	if !tt.Focused(searchLabel) {
		t.Fatalf("search input not focused after reopen: %v", tt.AccessAll())
	}
}

// 顶栏连接徽标固定 124 宽槽位：重连状态出现不让左侧根路径移位。
func TestRemoteConnectionBadgeKeepsPathStable(t *testing.T) {
	a := restoreApplication(testSession(0, "/tmp/projA"))
	ws := a.tabs[0]
	ws.remote = &fsx.Remote{User: "u", Host: "h", Port: 22}
	tt := ui.NewTester(a.view, 1180, 800)
	tt.Frame()
	tt.Frame()
	before, ok := tt.Find("/tmp/projA")
	if !ok {
		t.Fatalf("root path missing: %q", tt.Texts())
	}
	ws.conn = connReconnecting
	ws.bumpConnState()
	tt.Frame()
	tt.Frame()
	if !tt.HasText("重连中…") {
		t.Fatalf("reconnect badge missing: %q", tt.Texts())
	}
	after, ok := tt.Find("/tmp/projA")
	if !ok {
		t.Fatalf("root path missing after badge: %q", tt.Texts())
	}
	if abs32(before.X-after.X) > 0.5 || abs32(before.W-after.W) > 0.5 {
		t.Fatalf("root path shifted by connection badge: %+v -> %+v", before, after)
	}
}

// 未读错误红点占用固定槽位：状态变化不让相邻 tab 移位。
func TestStatusSlotsDoNotShiftNeighbors(t *testing.T) {
	a := restoreApplication(testSession(0, "/tmp/projA", "/tmp/sandbox"))
	tt := ui.NewTester(a.view, 1180, 800)
	tt.Frame()
	tt.Frame()
	sandboxBefore, ok := tt.Find("sandbox")
	if !ok {
		t.Fatalf("second tab missing: %q", tt.Texts())
	}
	ws := a.tabs[0]
	ws.err = &errInfo{title: "x", body: "y", id: "12345678"}
	ws.errSeen = false
	ws.bumpErr()
	tt.Frame()
	tt.Frame()
	sandboxAfter, _ := tt.Find("sandbox")
	if abs32(sandboxBefore.X-sandboxAfter.X) > 0.5 {
		t.Fatalf("tab shifted on unread error dot: %.1f -> %.1f", sandboxBefore.X, sandboxAfter.X)
	}
}

// 导出诊断包在途：按钮禁用、显示 spin+导出中… 文案并保留最小宽度；模态内
// 不插入临时结果行。
func TestSettingsExportBusyButton(t *testing.T) {
	dir := t.TempDir()
	a, tt := settingsTestApp(t, dir, store.LoggingPrefs{})
	if err := tt.Click("设置"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	idle, ok := tt.AccessNamed("导出诊断包…")
	if !ok {
		t.Fatalf("export button missing: %q", tt.Texts())
	}
	a.settings.exportBusy = true
	a.settings.bumpState()
	tt.Frame()
	if !tt.HasText("导出中…") {
		t.Fatalf("busy label missing: %q", tt.Texts())
	}
	busy, ok := tt.AccessNamed("导出中…")
	if !ok || !busy.Disabled {
		t.Fatalf("export button during busy = %+v ok=%v, want disabled 导出中…", busy, ok)
	}
	if abs32(busy.Bounds.W-idle.Bounds.W) > 0.5 {
		t.Fatalf("export button width jumped: %.1f -> %.1f", idle.Bounds.W, busy.Bounds.W)
	}
	a.settings.exportBusy = false
	a.settings.bumpState()
	tt.Frame()
	if tt.HasText("导出中…") {
		t.Fatalf("busy label stayed after finish: %q", tt.Texts())
	}
}

// 服务器列表自动建连在途：列表保持挂载，仅被点行显示连接中…，其余行与新建
// 按钮禁用（不整块换 spinner 导致弹窗高度塌缩）。
func TestServerListBusyStaysInline(t *testing.T) {
	ws := newWorkspace(nil)
	ws.localServers = []store.SSHServer{
		{User: "root", Host: "a", Port: 22, Auth: store.SSHAuthKeys},
		{User: "u", Host: "b", Port: 2222, Auth: store.SSHAuthPassword},
	}
	q := &testQueue{}
	ws.post = q.post
	started := make(chan struct{})
	release := make(chan struct{})
	f := &fakeFS{home: "/home/u"}
	ws.dialRemote = func(*fsx.Remote, string, bool) (fsx.FS, error) {
		close(started)
		<-release
		return f, nil
	}
	tt := newWorkspaceTester(ws, 1180, 800)
	tt.Frame()
	if err := tt.Click("连接远程…"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("root@a"); err != nil {
		t.Fatal(err)
	}
	<-started
	tt.Frame()
	tt.Frame()
	if !tt.HasText("u@b:2222") {
		t.Fatalf("other row disappeared while busy: %q", tt.Texts())
	}
	busyRow, ok := tt.AccessNamed("连接中…")
	if !ok {
		t.Fatalf("row busy indicator missing: %q", tt.Texts())
	}
	_ = busyRow
	if row, ok := tt.AccessNamed("连接 u@b:2222"); !ok || !row.Disabled {
		t.Fatalf("other server row = %+v ok=%v, want disabled while busy", row, ok)
	}
	if nb, ok := tt.AccessNamed("新建连接…"); !ok || !nb.Disabled {
		t.Fatalf("new connection button = %+v ok=%v, want disabled while busy", nb, ok)
	}
	if err := tt.Click("取消"); err != nil {
		t.Fatalf("cancel server list: %v", err)
	}
	tt.Frame()
	close(release)
	waitFor(t, func() bool { q.drain(); return f.closes == 1 }, 5*time.Second, "late server-list dial not discarded")
}

// 提交历史选中行用浅 Accent tint 高亮（不是实心 Accent 铺满）：哈希、作者、
// 日期的文字颜色在选中底色上仍达到可读对比。
func TestHistorySelectedRowStaysReadable(t *testing.T) {
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = "D:/repos"
	ws.setMainTab(1)
	ws.activeRepo = "D:/repos/group/ra"
	ws.hist.all = []git.CommitRow{
		{Hash: "h1", ShortHash: "h1", Author: "alice", Date: "2026-11-16", Subject: "normal one"},
	}
	ws.refilterCommits()
	ws.hist.selSig.Set("h1") // 初值不触发详情加载（与列表重建的基线语义一致）
	tt := newWorkspaceTester(ws, 1180, 800)
	tt.Frame()
	tt.Frame()

	row, ok := tt.AccessNamed("h1 normal one")
	if !ok {
		t.Fatalf("selected row missing: %v", tt.AccessAll())
	}
	if !row.Selected {
		t.Fatalf("row not selected: %+v", row)
	}
	img := tt.Image()
	// 行内靠右空白处取底色：浅色主题 Accent(37,99,235) alpha 0.12 叠在
	// 白底上的合成色，远浅于实心 Accent（37,99,235）。
	px := img.RGBAAt(int(row.Bounds.X+row.Bounds.W-10), int(row.Bounds.Y+row.Bounds.H/2))
	if px.A == 0 {
		t.Fatal("sample point outside image")
	}
	if d := abs32(float32(px.R) - 229); d > 4 {
		t.Fatalf("selected row tint red = %d, want ~229 (light Accent tint, not solid Accent)", px.R)
	}
	// 哈希文字在选中 tint 上使用 AccentHover（更深蓝），保证可读
	hasColor := func(r ui.Rect, want [3]uint8) bool {
		minDist := 1 << 30
		for y := int(r.Y); y < int(r.Y+r.H); y++ {
			for x := int(r.X); x < int(r.X+r.W); x++ {
				c := img.RGBAAt(x, y)
				dr, dg, db := int(c.R)-int(want[0]), int(c.G)-int(want[1]), int(c.B)-int(want[2])
				if d := dr*dr + dg*dg + db*db; d < minDist {
					minDist = d
				}
			}
		}
		return minDist < 2000
	}
	hash, ok := tt.Find("h1")
	if !ok {
		t.Fatalf("hash text missing: %q", tt.Texts())
	}
	if !hasColor(hash, [3]uint8{0x1d, 0x4e, 0xd8}) {
		t.Fatalf("hash text is not AccentHover on selected row: %+v", hash)
	}
	author, ok := tt.Find("alice")
	if !ok {
		t.Fatalf("author text missing: %q", tt.Texts())
	}
	if !hasColor(author, [3]uint8{0x18, 0x18, 0x1b}) {
		t.Fatalf("author text is not readable Text color on selected row: %+v", author)
	}
}

// 文件列表按下某行后拖到另一行再松开：松开在盒外，不触发任何打开，也不
// 把按下行留在选中高亮里（避免与当前打开会话的高亮同时出现像多选）。
func TestTreeRowDragOutClearsTransientSelection(t *testing.T) {
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = "D:/repos"
	repos := []git.Repo{{Path: "D:/repos/demo", Name: "demo", Rel: "demo"}}
	changes := []git.Change{
		{RepoPath: "D:/repos/demo", RepoRel: "demo", Path: "a.txt", Section: "unstaged", Code: "M"},
		{RepoPath: "D:/repos/demo", RepoRel: "demo", Path: "b.txt", Section: "unstaged", Code: "M"},
	}
	ws.repos = repos
	ws.changes = changes
	ws.activeRepo = repos[0].Path
	ws.rebuildDerived()
	ws.setTreeLayout(true)
	// b 已是打开会话（浅蓝高亮），模拟截图里两行同时高亮的场景
	ws.diffv.open = &changes[1]
	tt := newWorkspaceTester(ws, 1180, 800)
	tt.Frame()
	tt.Frame()

	a, ok := tt.Find("demo/a.txt")
	if !ok {
		t.Fatalf("row a missing: %q", tt.Texts())
	}
	b, ok := tt.Find("demo/b.txt")
	if !ok {
		t.Fatalf("row b missing: %q", tt.Texts())
	}
	pa := ui.Point{X: a.X + a.W/2, Y: a.Y + a.H/2}
	pb := ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2}
	tt.Press(pa, 0)
	tt.Frame()
	if got := ws.tree.flatList.sel.Peek(); got != fileID(changes[0]) {
		t.Fatalf("after press sel = %q, want pressed row", got)
	}
	tt.MoveTo(pb)
	tt.Frame()
	if got := ws.tree.flatList.sel.Peek(); got != "" {
		t.Fatalf("after drag out sel = %q, want cleared transient selection", got)
	}
	tt.Release(pb)
	tt.Frame()
	tt.Frame()
	if got := ws.tree.flatList.sel.Peek(); got != "" {
		t.Fatalf("after release outside sel = %q, want empty", got)
	}
	if ws.diffv.open == nil || ws.diffv.open.Path != "b.txt" {
		t.Fatalf("open = %+v, want still previous b.txt session", ws.diffv.open)
	}
}

// diff/文件列表里的文件名与状态字母按改动状态着色：M 明黄、D 红、R/C 蓝、
// A/U 绿，颜色与之前一致。
func TestSideRowFileNameStatusColor(t *testing.T) {
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = "D:/repos"
	repos := []git.Repo{{Path: "D:/repos/demo", Name: "demo", Rel: "demo"}}
	changes := []git.Change{
		{RepoPath: "D:/repos/demo", RepoRel: "demo", Path: "m.txt", Section: "unstaged", Code: "M"},
		{RepoPath: "D:/repos/demo", RepoRel: "demo", Path: "d.txt", Section: "unstaged", Code: "D"},
		{RepoPath: "D:/repos/demo", RepoRel: "demo", Path: "a.txt", Section: "unstaged", Code: "A"},
		{RepoPath: "D:/repos/demo", RepoRel: "demo", Path: "u.txt", Section: "untracked", Code: "?"},
		{RepoPath: "D:/repos/demo", RepoRel: "demo", Path: "r.txt", Section: "unstaged", Code: "R"},
	}
	ws.repos = repos
	ws.changes = changes
	ws.activeRepo = repos[0].Path
	ws.rebuildDerived()
	tt := newWorkspaceTester(ws, 1180, 800)
	tt.Frame()
	tt.Frame()
	img := tt.Image()
	minDist := func(r ui.Rect, want [3]uint8) int {
		best := 1 << 30
		for y := int(r.Y); y < int(r.Y+r.H); y++ {
			for x := int(r.X); x < int(r.X+r.W); x++ {
				c := img.RGBAAt(x, y)
				dr, dg, db := int(c.R)-int(want[0]), int(c.G)-int(want[1]), int(c.B)-int(want[2])
				if d := dr*dr + dg*dg + db*db; d < best {
					best = d
				}
			}
		}
		return best
	}
	boundsOf := func(name string) ui.Rect {
		for _, info := range tt.AccessAll() {
			if info.Role == ui.RoleText && info.Name == name {
				return info.Bounds
			}
		}
		t.Fatalf("text %q missing: %q", name, tt.Texts())
		return ui.Rect{}
	}
	cases := []struct {
		file, letter string
		want         [3]uint8
	}{
		{"m.txt", "M", [3]uint8{0xf5, 0x9e, 0x0b}}, // 明黄
		{"d.txt", "D", [3]uint8{0xef, 0x44, 0x44}}, // 删除 红
		{"a.txt", "A", [3]uint8{0x10, 0xb9, 0x81}}, // 新增 绿
		{"u.txt", "U", [3]uint8{0x10, 0xb9, 0x81}}, // 未跟踪 绿
		{"r.txt", "R", [3]uint8{0x0e, 0xa5, 0xe9}}, // 改名 蓝
	}
	for _, c := range cases {
		name, letter := boundsOf(c.file), boundsOf(c.letter)
		if minDist(name, c.want) >= 400 {
			t.Errorf("%s file name is not status color %v: bounds=%+v", c.file, c.want, name)
		}
		if minDist(letter, c.want) >= 400 {
			t.Errorf("%s status letter is not status color %v: bounds=%+v", c.file, c.want, letter)
		}
	}
}

// tab 颜色菜单的圆点图标按颜色生成且复用（菜单项左侧彩色圆点与设置规则同色）。
func TestTabColorMenuDotIconCached(t *testing.T) {
	red := dotMenuIcon(0xef, 0x44, 0x44)
	if red == nil {
		t.Fatal("dot menu icon not created")
	}
	if again := dotMenuIcon(0xef, 0x44, 0x44); again != red {
		t.Fatal("same color did not reuse cached menu icon")
	}
	if blue := dotMenuIcon(0x0e, 0xa5, 0xe9); blue == nil || blue == red {
		t.Fatal("different colors should get distinct menu icons")
	}
}
