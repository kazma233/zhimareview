package main

import (
	"image"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"zhimareview/internal/fsx"
)

func pixelRGBDelta(img *image.RGBA, a, b ui.Point) int {
	ca := img.RGBAAt(int(a.X), int(a.Y))
	cb := img.RGBAAt(int(b.X), int(b.Y))
	d := func(x, y uint8) int {
		if x > y {
			return int(x - y)
		}
		return int(y - x)
	}
	return d(ca.R, cb.R) + d(ca.G, cb.G) + d(ca.B, cb.B)
}

// 选择态：入口文案、选目录按钮、最近目录列表。
func TestPickerView(t *testing.T) {
	ws := newWorkspace(nil)
	ws.recent = []string{"D:/repos", "D:/work"}
	tt := newWorkspaceTester(t, ws, 1180, 800)

	if !tt.HasText("选择目录…") {
		t.Errorf("texts = %q, want 选择目录… button", tt.Texts())
	}
	if !tt.HasText("D:/repos") || !tt.HasText("D:/work") {
		t.Errorf("texts = %q, want recent dirs listed", tt.Texts())
	}

	// 点击最近目录进入工作区：顶栏显示根路径
	if err := tt.Click("D:/repos"); err != nil {
		t.Fatal(err)
	}
	if ws.mode != "work" || ws.root != "D:/repos" {
		t.Errorf("mode = %q root = %q, want work / D:/repos", ws.mode, ws.root)
	}
	if !tt.HasText("D:/repos") {
		t.Errorf("texts = %q, want root in topbar", tt.Texts())
	}
}

// 最近目录列表的滚动条落在行卡片外：ScrollView 让出轨道宽，行卡片右缘
// 不进入覆盖式滚动条区域（否则会切掉行卡片的圆角边框）。
func TestPickerRecentRowsClearScrollbar(t *testing.T) {
	const dir = "/tmp/work/alpha"
	ws := newWorkspace(nil)
	ws.recent = []string{dir}
	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()

	scroll, ok := tt.AccessByRole(ui.RoleScroll, "")
	if !ok {
		t.Fatalf("recent list scroll view missing: %v", tt.AccessAll())
	}
	sel, ok := tt.AccessNamed("打开 " + dir)
	if !ok {
		t.Fatalf("recent row select button missing: %v", tt.AccessAll())
	}
	rm, ok := tt.AccessNamed("移除 " + dir)
	if !ok {
		t.Fatalf("recent row remove button missing: %v", tt.AccessAll())
	}
	// 卡片盒 = 行容器 1px 边框 + 12 左右内边距；行卡片左右缘距滚动区同边
	// 镜像（gutter + padding + border），右侧同一段即覆盖式条槽。
	gutter := testGutter()
	const pad, border float32 = 12, 1
	left, right := sel.Bounds.X, rm.Bounds.X+rm.Bounds.W
	if gap := left - scroll.Bounds.X; abs32(gap-(gutter+pad+border)) > 0.5 {
		t.Errorf("recent row left inset = %.1f, want %.1f (bar track + padding + border)", gap, gutter+pad+border)
	}
	if gap := scroll.Bounds.X + scroll.Bounds.W - right; abs32(gap-(gutter+pad+border)) > 0.5 {
		t.Errorf("recent row right gutter = %.1f, want %.1f (bar track + padding + border)", gap, gutter+pad+border)
	}
}

// 最近目录异步落地后入口页要自己补列表，不需要切走再切回。
func TestPickerRecentLoadsIntoBuiltView(t *testing.T) {
	ws := newWorkspace(nil)
	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	if tt.HasText("最近使用") {
		t.Fatalf("recent section shown before load: %q", tt.Texts())
	}
	ws.applyRecent([]string{"D:/repos", "D:/work"})
	tt.Frame()
	if !tt.HasText("最近使用") || !tt.HasText("D:/repos") || !tt.HasText("D:/work") {
		t.Fatalf("texts = %q, want recent dirs after async load", tt.Texts())
	}
}

// 最近目录条目数上限由 store 层保证；这里验证空数据不渲染区块。
func TestPickerWithoutRecent(t *testing.T) {
	ws := newWorkspace(nil)
	tt := newWorkspaceTester(t, ws, 1180, 800)

	if tt.HasText("最近使用") {
		t.Errorf("texts = %q, want no recent section", tt.Texts())
	}
}

// 最近目录搜索：不区分大小写的路径子序列匹配（如 zhrv 命中 zhimareview），
// 保持最近使用顺序；空白词返回全量。
func TestFilterRecentDirsFuzzyPath(t *testing.T) {
	recent := []string{
		"/Users/me/work/alpha",
		"/Users/me/owner/zhimareview",
		"ssh://u@host/srv/data",
		"D:/Projects/Alpha",
	}
	cases := []struct {
		query string
		want  []string
	}{
		{"", recent},
		{"   ", recent},
		{"zhrv", []string{"/Users/me/owner/zhimareview"}},
		{"ZHRV", []string{"/Users/me/owner/zhimareview"}},
		{"alp", []string{"/Users/me/work/alpha", "D:/Projects/Alpha"}},
		{"srvdat", []string{"ssh://u@host/srv/data"}},
		{"xyz", nil},
	}
	for _, c := range cases {
		if got := filterRecentDirs(recent, c.query); !slices.Equal(got, c.want) {
			t.Errorf("filterRecentDirs(%q) = %v, want %v", c.query, got, c.want)
		}
	}
}

// 入口页「最近使用」搜索框逐键筛选列表：只重建列表，不重建搜索框；
// 命中项保留原有点击入口，清空后恢复完整列表且焦点留在搜索框。
func TestPickerRecentSearchFiltersAndKeepsFocus(t *testing.T) {
	ws := newWorkspace(nil)
	ws.recent = []string{
		"/tmp/projects/zhimareview",
		"/tmp/projects/other",
		"/tmp/work/alpha",
	}
	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	if err := tt.Focus("搜索最近目录"); err != nil {
		t.Fatalf("focus recent search: %v", err)
	}
	tt.Frame()
	tt.Type("zhrv")
	tt.Frame()
	tt.Frame()

	if ws.recentQuery != "zhrv" {
		t.Fatalf("recentQuery = %q, want zhrv", ws.recentQuery)
	}
	if !tt.HasText("/tmp/projects/zhimareview") {
		t.Fatalf("texts = %q, want fuzzy-matched recent path", tt.Texts())
	}
	if tt.HasText("/tmp/projects/other") || tt.HasText("/tmp/work/alpha") {
		t.Errorf("non-matching rows still shown: %q", tt.Texts())
	}
	if !tt.Focused("搜索最近目录") {
		t.Fatal("search focus lost while list rebuilt")
	}

	// 无命中文案，不保留旧行
	tt.Type("zzz")
	tt.Frame()
	tt.Frame()
	if !tt.HasText("没有匹配的最近目录") {
		t.Fatalf("texts = %q, want no-match hint", tt.Texts())
	}
	if tt.HasText("/tmp/projects/zhimareview") {
		t.Errorf("matched row still shown after no-match query: %q", tt.Texts())
	}

	// Esc 清词并恢复完整列表，焦点仍在搜索框
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()
	if ws.recentQuery != "" {
		t.Fatalf("recentQuery = %q after Esc, want empty", ws.recentQuery)
	}
	if !tt.HasText("/tmp/projects/other") || !tt.HasText("/tmp/work/alpha") {
		t.Fatalf("texts = %q, want full recent list restored", tt.Texts())
	}
	if !tt.Focused("搜索最近目录") {
		t.Fatal("search focus lost after Esc clear")
	}

	// 筛选后的行仍可点击进入工作区
	tt.Type("zhrv")
	tt.Frame()
	tt.Frame()
	if err := tt.Click("/tmp/projects/zhimareview"); err != nil {
		t.Fatalf("click fuzzy-matched recent row: %v", err)
	}
	if ws.mode != "work" || ws.root != "/tmp/projects/zhimareview" {
		t.Errorf("mode = %q root = %q, want work on matched recent row", ws.mode, ws.root)
	}
}

// 最近条目的移除 icon 只在行 hover 时显示且可点：静止态不可点、像素上
// 不存在；hover 后显示并接收点击（只移除条目，不触发整行进入工作区）；
// 移除最后一条后整个「最近使用」区块收起。
func TestPickerRecentRemoveIconHoverOnly(t *testing.T) {
	const alpha = "/tmp/work/alpha"
	const zhima = "/tmp/projects/zhimareview"
	ws := newWorkspace(nil)
	ws.recent = []string{zhima, alpha}
	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()

	icon, ok := tt.Find("移除 " + alpha)
	if !ok {
		t.Fatalf("remove icon missing: %v", tt.AccessAll())
	}
	center := icon.Center()
	corner := ui.Point{X: icon.X + 2, Y: icon.Y + 2}
	restDelta := pixelRGBDelta(tt.Image(), center, corner)
	if restDelta > 6 {
		t.Fatalf("remove icon visible before row hover: center/background delta = %d", restDelta)
	}
	if err := tt.Click("移除 " + alpha); err == nil {
		t.Fatal("remove icon accepted a click without row hover")
	}

	if err := tt.Hover(alpha); err != nil {
		t.Fatalf("hover recent row: %v", err)
	}
	tt.Frame()
	hoverDelta := pixelRGBDelta(tt.Image(), center, corner)
	if hoverDelta <= restDelta+12 {
		t.Fatalf("remove icon not revealed on row hover: center/background delta rest=%d hover=%d", restDelta, hoverDelta)
	}
	tt.MoveTo(ui.Point{X: 10, Y: 10})
	tt.Frame()
	if leaveDelta := pixelRGBDelta(tt.Image(), center, corner); leaveDelta > 6 {
		t.Fatalf("remove icon stayed visible after leaving row: center/background delta = %d", leaveDelta)
	}
	if err := tt.Hover(alpha); err != nil {
		t.Fatalf("re-hover recent row: %v", err)
	}
	tt.Frame()
	if err := tt.Click("移除 " + alpha); err != nil {
		t.Fatalf("click remove icon on hovered row: %v", err)
	}
	tt.Frame()
	if ws.mode != "pick" || ws.root != "" {
		t.Fatalf("remove click also entered workspace: mode %q root %q", ws.mode, ws.root)
	}
	if !slices.Equal(ws.recent, []string{zhima}) {
		t.Fatalf("recent after remove = %v, want only %q", ws.recent, zhima)
	}
	if tt.HasText(alpha) {
		t.Errorf("removed row still shown: %q", tt.Texts())
	}
	if !tt.HasText(zhima) {
		t.Errorf("remaining row missing: %q", tt.Texts())
	}

	// 移除最后一条：整个最近使用区块收起
	if err := tt.Hover(zhima); err != nil {
		t.Fatalf("hover remaining recent row: %v", err)
	}
	tt.Frame()
	if err := tt.Click("移除 " + zhima); err != nil {
		t.Fatalf("click remove last recent row: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if len(ws.recent) != 0 {
		t.Fatalf("recent = %v after removing last item, want empty", ws.recent)
	}
	if tt.HasText("最近使用") || tt.HasText(zhima) {
		t.Errorf("recent section still shown after last removal: %q", tt.Texts())
	}
}

// 搜索筛选状态下移除命中项：保持查询词，列表随剩余最近项重算，无命中
// 时显示空态；搜索框本身不因移除重建。
func TestPickerRecentRemoveWhileFiltered(t *testing.T) {
	const alpha = "/tmp/work/alpha"
	const zhima = "/tmp/projects/zhimareview"
	ws := newWorkspace(nil)
	ws.recent = []string{zhima, alpha}
	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	if err := tt.Focus("搜索最近目录"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Type("zhrv")
	tt.Frame()
	tt.Frame()
	if !tt.HasText(zhima) || tt.HasText(alpha) {
		t.Fatalf("texts = %q, want filtered list before remove", tt.Texts())
	}
	if err := tt.Hover(zhima); err != nil {
		t.Fatalf("hover filtered row: %v", err)
	}
	tt.Frame()
	if err := tt.Click("移除 " + zhima); err != nil {
		t.Fatalf("click remove filtered row: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if ws.recentQuery != "zhrv" {
		t.Errorf("recentQuery = %q after remove, want zhrv kept", ws.recentQuery)
	}
	if !slices.Equal(ws.recent, []string{alpha}) {
		t.Errorf("recent = %v, want only %q", ws.recent, alpha)
	}
	if !tt.HasText("没有匹配的最近目录") {
		t.Errorf("texts = %q, want no-match hint after removing last match", tt.Texts())
	}
	if tt.HasText(zhima) {
		t.Errorf("removed row still shown: %q", tt.Texts())
	}
}

// 最近条目高度保持原样（下移的移除按钮不撑高行）；序号用固定宽组件
// 右对齐，两位数右缘与路径起点都对齐。
func TestPickerRecentRowsStayCompact(t *testing.T) {
	const alpha = "/tmp/work/alpha"
	const zhima = "/tmp/projects/zhimareview"
	ws := newWorkspace(nil)
	ws.recent = []string{zhima, alpha}
	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()

	top, ok := tt.Find("移除 " + zhima)
	if !ok {
		t.Fatalf("first remove icon missing: %v", tt.AccessAll())
	}
	bottom, ok := tt.Find("移除 " + alpha)
	if !ok {
		t.Fatalf("second remove icon missing: %v", tt.AccessAll())
	}
	// 原行高 32 + 行间距 4 = 36；移除按钮 20 高不应把行撑高
	if pitch := bottom.Y - top.Y; abs32(pitch-(32+4)) > 1 {
		t.Errorf("recent row pitch = %v, want 36 (row 32 + gap 4)", pitch)
	}

	// 两位数序号与一位数右缘对齐，路径起点也保持同一列
	dirs := make([]string, 10)
	for i := range dirs {
		dirs[i] = "/tmp/work/project-" + string(rune('a'+i))
	}
	ws.recent = dirs
	tt2 := newWorkspaceTester(t, ws, 1180, 800)
	tt2.Frame()
	n9, ok := tt2.Find("9")
	if !ok {
		t.Fatalf("index 9 missing: %v", tt2.Texts())
	}
	n10, ok := tt2.Find("10")
	if !ok {
		t.Fatalf("index 10 missing: %v", tt2.Texts())
	}
	if right9, right10 := n9.X+n9.W, n10.X+n10.W; abs32(right9-right10) > 1 {
		t.Errorf("index right edge 9=%v 10=%v, want aligned", right9, right10)
	}
	p9, _ := tt2.Find(dirs[8])
	p10, _ := tt2.Find(dirs[9])
	if abs32(p9.X-p10.X) > 1 {
		t.Errorf("path left edge 9=%v 10=%v, want aligned", p9.X, p10.X)
	}
}

// 长路径换行后整块路径文字都在「打开」按钮命中区内，点首行也能进入目录。
func TestPickerLongPathButtonCoversWrappedText(t *testing.T) {
	longDir := "/tmp/work/" + strings.Repeat("very-long-segment-", 8)
	ws := newWorkspace(nil)
	ws.recent = []string{longDir}
	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()

	textRect, ok := tt.Find(longDir)
	if !ok {
		t.Fatalf("long path text missing: %q", tt.Texts())
	}
	if textRect.H <= 24 {
		t.Fatalf("fixture path did not wrap: text rect = %+v", textRect)
	}
	sel, ok := tt.AccessNamed("打开 " + longDir)
	if !ok {
		t.Fatalf("open button missing: %v", tt.AccessAll())
	}
	if sel.Bounds.Y > textRect.Y+0.5 || sel.Bounds.Y+sel.Bounds.H < textRect.Y+textRect.H-0.5 {
		t.Fatalf("open button %+v does not cover wrapped path text %+v", sel.Bounds, textRect)
	}
	tt.ClickAt(ui.Point{X: textRect.X + 10, Y: textRect.Y + 4})
	tt.Frame()
	if ws.mode != "work" || ws.root != longDir {
		t.Fatalf("click on first wrapped line did not open dir: mode=%q root=%q", ws.mode, ws.root)
	}
}

// 最近列表里的远程项与本地同款目录行：路径是主体，行尾徽标标连接目标
// （默认端口省略）；点击行为不变（重连进入工作区）。
func TestPickerRemoteRecentRow(t *testing.T) {
	ws := newWorkspace(nil)
	ws.recent = []string{
		"ssh://tester@127.0.0.1:2222/home/tester",
		"D:/repos",
		"ssh://u@h/srv", // 默认端口在徽标里省略
	}
	ws.dialRemote = func(*fsx.Remote, string, bool) (fsx.FS, error) {
		return &fakeFS{home: "/home/tester", dirs: map[string][]fsx.Entry{"/home/tester": {}}},
			nil
	}
	tt := newWorkspaceTester(t, ws, 1180, 800)

	if !tt.HasText("/home/tester") || !tt.HasText("ssh://tester@127.0.0.1:2222") {
		t.Errorf("texts = %q, want remote path with badge", tt.Texts())
	}
	if !tt.HasText("ssh://u@h") {
		t.Errorf("texts = %q, want default port omitted in badge", tt.Texts())
	}

	if err := tt.Click("/home/tester"); err != nil {
		t.Fatal(err)
	}
	if ws.mode != "work" || ws.root != "ssh://tester@127.0.0.1:2222/home/tester" {
		t.Errorf("mode = %q root = %q, want work via remote row", ws.mode, ws.root)
	}
}
