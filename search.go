package main

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"zhimareview/internal/git"
)

// searchPane 是顶部搜索浮层的全局搜索：搜当前工作区所有仓库（含未跟踪）。
// 输入阶段只搜文件名（输入即搜），回车后只搜文件内容——两种模式互斥，
// 结果树按当前模式的命中构建（命中文件的父目录链是 branch 行，文件嵌在
// 各自目录下）；改动文件命中带 git 状态（经 changeByAbs 查表附加）。
type searchPane struct {
	rev       *ui.Signal[int]
	openSig   *ui.Signal[bool]
	focusTick *ui.Signal[int]
	rowsSig   *ui.Signal[[]sideRow]
	// treeRoots 是 TreeBase 的完整结果层级树；expandedSet 与 openDirs 互为镜像
	treeRoots    []*sideRow
	treeRootsSig *ui.Signal[[]*sideRow]
	expandedSet  *ui.Set[string]
	// highlight 标记结果文本里的查询词；随 active 变化重算。
	highlight *ui.TextHighlight
	// nameTimerCancel 是输入防抖计时器；nameCancel/contentCancel 取消
	// 已被新输入取代的 git 搜索，避免旧进程继续扫大仓库吃 CPU。
	nameTimerCancel func()
	nameCancel      context.CancelFunc
	contentCancel   context.CancelFunc
	open            bool    // 浮层开关：Cmd/Ctrl+Shift+F / 顶栏放大镜唤出，Esc / 点遮罩关闭
	query           string  // 输入框文本（含未提交的）
	active          string  // 已生效的搜索词（空 = 没在搜索，浮层显示引导提示）
	selList         selList // 结果列表的选区状态（sel 一律 -1 起步，坑 11）
	seq             int     // 世代：输入连续变化时旧结果作废
	hits            []searchHit
	// contentHits 是回车触发的内容命中；contentDone 后结果树只展示它，
	// 不与名字命中混排（搜索要么按文件名，要么按内容）。
	contentHits []searchHit
	// contentDone 表示当前词已回车切到内容搜索，也区分「还没回车搜过」与
	// 「搜了没结果」
	contentDone bool
	// contentRunning 是内容搜索在途（回车后、结果回来前）：这段时间不能
	// 显示「没有匹配」——结果还没回来
	contentRunning bool
	// nameDone 是名字搜索已完成（应用结果时置位）：完成后零命中才显示
	// 「没有文件名命中」，之前显示「搜索中…」——不然零命中词会永远卡在
	// 「搜索中…」（实抓）
	nameDone bool
	// focus 是唤出浮层时对输入框的一次性聚焦请求
	focus bool
	// openDirs 记录结果树里 branch 行的折叠状态（缺省=展开）；新搜索时清空
	openDirs map[string]bool
}

// searchHit 是一个命中条目：名字命中（line=0）、目录命中（dir=true）
// 或内容命中（line>0）。
type searchHit struct {
	repoPath string // 所属仓库
	path     string // 仓库相对路径（目录命中是目录的相对路径）
	abs      string
	line     int    // 内容命中行号；名字/目录命中为 0
	text     string // 内容命中的行文本
	// matchStart/matchEnd 是首个命中在 text 里的字节区间；渲染时靠它
	// 保证命中落在可见宽度内（超出部分由行尾省略号截断）。
	matchStart int
	matchEnd   int
	dir        bool   // 目录名命中
	code       string // git porcelain 状态码；未改动文件为空
	section    string // unstaged / staged / untracked
}

// onSearchQueryChanged 是输入框 Changed 回调：即时跑名字搜索，内容搜索
// 等回车（贵，逐键触发会拖垮大仓库）。词被删空时浮层留在原地（输入框
// 还聚焦着），结果区回到引导提示——退出浮层是 Esc / 点遮罩的事。
func (ws *workspace) onSearchQueryChanged() { ws.onSearchQueryChangedWith(nil) }

// onSearchQueryChangedWith 接受调用方的窗口上下文：处理器捕获 ui.Current 后
// 传入，供防抖计时器使用；测试直接调用时不依赖窗口上下文。
func (ws *workspace) onSearchQueryChangedWith(c *ui.Context) {
	// 先记住是否已有在途/待发搜索：连续键入要防抖，空闲后的首个输入
	// 则立即出一轮结果。
	hadWork := ws.search.nameCancel != nil || ws.search.nameTimerCancel != nil
	ws.search.seq++
	ws.cancelSearchWork()
	ws.search.selList.sel.Set("")
	ws.search.openDirs = nil
	ws.search.active = strings.TrimSpace(ws.search.query)
	ws.search.hits = nil
	ws.search.contentHits = nil
	ws.search.contentDone = false
	ws.search.contentRunning = false
	ws.search.nameDone = false
	ws.refreshSearchRows()
	bumpSig(&ws.search.rev)
	if ws.search.active == "" {
		return
	}
	ws.scheduleNameSearch(ws.search.active, !hadWork, c)
}

// searchDebounce 是输入搜索的防抖窗口：逐键启动 git ls-files 会在仓库多时
// 叠出多轮进程；停止输入后再跑一轮。内容搜索仍由回车显式触发。
const searchDebounce = 80 * time.Millisecond

// scheduleNameSearch 在窗口内在 UI 时钟上防抖；headless 测试没有队列，
// 保持同步立即搜，避免测试依赖计时器。
func (ws *workspace) scheduleNameSearch(word string, leading bool, c *ui.Context) {
	if ws.post != nil && c != nil {
		// 空闲后的首个输入立即跑；连续键入复用上一轮之后的防抖窗，
		// 不每次按键都启动 git。
		if leading {
			ws.runNameSearch(word)
			return
		}
		ws.search.nameTimerCancel = c.After(searchDebounce, func() {
			ws.search.nameTimerCancel = nil
			ws.runNameSearch(word)
		})
		return
	}
	ws.runNameSearch(word)
}

// cancelSearchWork 停掉防抖计时器与在途搜索；调用前查询世代已前移，旧
// apply 会被守卫丢弃。完成后由新的查询再启动。
func (ws *workspace) cancelSearchWork() {
	if c := ws.search.nameTimerCancel; c != nil {
		c()
		ws.search.nameTimerCancel = nil
	}
	if c := ws.search.nameCancel; c != nil {
		c()
		ws.search.nameCancel = nil
	}
	if c := ws.search.contentCancel; c != nil {
		c()
		ws.search.contentCancel = nil
	}
}

// runNameSearch 异步搜名字（文件 + 目录），范围整个工作区（全部仓库，
// 含未跟踪）。改动文件命中的 git 状态在应用结果时统一附加。
func (ws *workspace) runNameSearch(word string) {
	seq := ws.search.seq
	repos := ws.repos
	ctx, cancel := context.WithCancel(context.Background())
	ws.search.nameCancel = cancel
	loadAsync(ws, func() map[string][]string { return git.SearchNamesAllContext(ctx, repos, word) },
		func(byRepo map[string][]string) {
			cancel()
			if ws.search.seq == seq {
				ws.search.nameCancel = nil
			}
			ws.applyNameSearch(seq, byRepo, strings.ToLower(word))
		})
}

// applyNameSearch 应用名字命中（世代过期则丢弃）：文件命中之外，目录段
// 命中也单独成行（空目录名命中也有结果，不依赖目录下有命中文件）；命中
// 文件恰有改动时带上 git 状态（与内容命中同口径）。
func (ws *workspace) applyNameSearch(seq int, byRepo map[string][]string, wordLower string) {
	if seq != ws.search.seq || ws.search.contentDone {
		return
	}
	var hits []searchHit
	seenDir := map[string]bool{}
	for _, r := range ws.repos {
		for _, p := range byRepo[r.Path] {
			hit := searchHit{repoPath: r.Path, path: p, abs: r.Path + "/" + p}
			if c := ws.changeByAbs[hit.abs]; c != nil {
				hit.code, hit.section = c.Code, c.Section
			}
			hits = append(hits, hit)
			seg := p
			for {
				idx := strings.LastIndexByte(seg, '/')
				if idx < 0 {
					break
				}
				seg = seg[:idx]
				if !seenDir[r.Path+"/"+seg] && strings.Contains(strings.ToLower(seg), wordLower) {
					seenDir[r.Path+"/"+seg] = true
					hits = append(hits, searchHit{repoPath: r.Path, path: seg, abs: r.Path + "/" + seg, dir: true})
				}
			}
		}
	}
	sortHits(hits)
	ws.search.hits = hits
	ws.search.nameDone = true
	ws.refreshSearchRows()
}

// activeSearchHits 返回当前搜索模式的命中：回车后只认内容命中，输入阶段
// 只认文件名/目录命中，两者不混排。
func (ws *workspace) activeSearchHits() []searchHit {
	if ws.search.contentDone {
		return ws.search.contentHits
	}
	return ws.search.hits
}

// runContentSearch 是回车回调：搜文件内容，范围整个工作区（全部仓库）。
func (ws *workspace) runContentSearch() {
	word := strings.TrimSpace(ws.search.active)
	if word == "" || ws.search.contentRunning {
		return
	}
	// 回车切到内容搜索：先作废旧世代并取消名字搜索（防抖/在途），清掉
	// 名字命中——结果树只展示内容命中。
	ws.search.seq++
	seq := ws.search.seq
	ws.cancelSearchWork()
	ws.search.hits = nil
	ws.search.nameDone = false
	ws.search.openDirs = nil
	ws.search.selList.sel.Set("")
	ws.search.contentDone = true
	ws.search.contentRunning = true
	ws.search.contentHits = nil
	bumpSig(&ws.search.rev)
	ws.refreshSearchRows()
	ws.app.invalidate()
	repos := ws.repos
	ctx, cancel := context.WithCancel(context.Background())
	ws.search.contentCancel = cancel
	loadAsync(ws, func() map[string][]git.ContentHit { return git.SearchContentsAllContext(ctx, repos, word) },
		func(byRepo map[string][]git.ContentHit) {
			cancel()
			if ws.search.seq == seq {
				ws.search.contentCancel = nil
			}
			ws.applyContentSearch(seq, byRepo)
		})
}

// applyContentSearch 应用内容命中（世代过期则丢弃）；命中文件恰有改动时
// 带上 git 状态。
func (ws *workspace) applyContentSearch(seq int, byRepo map[string][]git.ContentHit) {
	if seq != ws.search.seq {
		return
	}
	var hits []searchHit
	for _, r := range ws.repos {
		for _, h := range byRepo[r.Path] {
			text := strings.TrimSpace(h.Text)
			matchStart, matchEnd := matchRange(text, ws.search.active)
			hit := searchHit{
				repoPath: r.Path, path: h.Path, abs: r.Path + "/" + h.Path,
				line: h.Line, text: text,
				matchStart: matchStart, matchEnd: matchEnd,
			}
			if c := ws.changeByAbs[hit.abs]; c != nil {
				hit.code, hit.section = c.Code, c.Section
			}
			hits = append(hits, hit)
		}
	}
	sortHits(hits)
	ws.search.contentHits = hits
	ws.search.contentRunning = false
	ws.refreshSearchRows()
}

// matchRange 找首个不分大小写的子串匹配在 text 里的字节区间；找不到
// 返回 (-1, -1)。空词不匹配。只按 rune 滑窗比较，不把整行转小写/[]rune。
func matchRange(text, term string) (int, int) {
	needle := []rune(strings.ToLower(term))
	if len(needle) == 0 || len(text) == 0 {
		return -1, -1
	}
	window := make([]rune, 0, len(needle))
	starts := make([]int, 0, len(needle))
	for pos := 0; pos < len(text); {
		r, size := utf8.DecodeRuneInString(text[pos:])
		if size <= 0 {
			break
		}
		window = append(window, unicode.ToLower(r))
		starts = append(starts, pos)
		if len(window) > len(needle) {
			window = window[1:]
			starts = starts[1:]
		}
		if len(window) == len(needle) {
			ok := true
			for i := range needle {
				if window[i] != needle[i] {
					ok = false
					break
				}
			}
			if ok {
				return starts[0], pos + size
			}
		}
		pos += size
	}
	return -1, -1
}

// boundText 从 start 字节处取最多 capRunes 个 rune，超出时补省略号；
// 保证交给文本组件的串是有界的（超长命中行不能整行拷给它）。
func boundText(text string, start, capRunes int) string {
	if start < 0 || start >= len(text) || capRunes < 1 {
		return ""
	}
	end := start
	for n := 0; end < len(text) && n < capRunes; n++ {
		_, size := utf8.DecodeRuneInString(text[end:])
		if size <= 0 {
			break
		}
		end += size
	}
	out := text[start:end]
	if end < len(text) {
		out += "…"
	}
	return out
}

// searchContentLabel 按当前浮层宽度排版内容命中行：整行放得下就展示完整
// 原文；命中落在可见宽度外时只裁掉放不下的前缀（加前导 …）让命中留在
// 可见区域。所有量宽都只针对有界片段（不整行 shape 超长行：CoreText
// 对无宽度长行会分配巨量布局，滚动时会迅速吃光内存）；输出也限制在
// 可见范围内，超出部分交 SingleLine 在行尾省略。
func searchContentLabel(line int, text string, matchStart, matchEnd, depth int) string {
	prefix := fmt.Sprintf("%d ", line)
	c := ui.Current()
	tk := appTokens()
	avail := searchDialogWidthFor(c.Size().Get().Width) - 2*tk.ScrollbarGutter
	if depth > 0 {
		avail -= float32(depth)*tk.Indent + sideRowGap
	}
	st := s.FontSize(tk.FontLG)
	textW := avail - c.ShapeText(prefix, st, 0).Width
	if textW < 1 {
		textW = 1
	}
	measure := func(str string) float32 { return c.ShapeText(str, st, 0).Width }
	// 当前宽度最多能塞下的 rune 上界：按每字最窄 FontLG/5 估，再 +48
	// 裕量；实测只量不超过 maxBytes 的片段，长行也不会整行 shape。
	minGlyph := tk.FontLG / 5
	maxRunes := int(textW/minGlyph) + 48
	if maxRunes < 64 {
		maxRunes = 64
	}
	maxBytes := maxRunes * utf8.UTFMax
	if text == "" {
		return prefix
	}
	validMatch := matchStart >= 0 && matchEnd > matchStart && matchEnd <= len(text) && matchStart < len(text)
	if !validMatch {
		return prefix + boundText(text, 0, maxRunes)
	}
	if len(text) <= maxBytes && measure(text) <= textW {
		return prefix + text
	}
	ellW := measure("…")
	// 从行首展示时命中仍在可见范围（行尾省略号前）就保持整行原文语义。
	if matchEnd <= maxBytes && measure(text[:matchEnd])+ellW <= textW {
		prefixRunes := utf8.RuneCountInString(text[:matchEnd])
		return prefix + boundText(text, 0, max(maxRunes, prefixRunes+1))
	}
	// 命中本身已超过可见宽度：从命中起点开始，至少露出开头并保证高亮
	// 存在，剩余部分交 SingleLine 截断。
	matchRunes := utf8.RuneCountInString(text[matchStart:matchEnd])
	if matchRunes > maxRunes || ellW+measure(text[matchStart:matchEnd])+ellW > textW {
		return prefix + "…" + boundText(text, matchStart, maxRunes)
	}
	// 回退最多 maxRunes 个 rune 取前缀裁候选（全部候选都只含有限片段）。
	minStart := matchStart
	for n := 0; n < maxRunes && minStart > 0; n++ {
		_, size := utf8.DecodeLastRuneInString(text[:minStart])
		if size <= 0 {
			break
		}
		minStart -= size
	}
	positions := make([]int, 0, 32)
	for pos := minStart; pos < matchStart; {
		positions = append(positions, pos)
		_, size := utf8.DecodeRuneInString(text[pos:])
		if size <= 0 {
			break
		}
		pos += size
	}
	positions = append(positions, matchStart)
	lo, hi := 0, len(positions)-1
	best := len(positions) - 1
	for lo <= hi {
		mid := (lo + hi) / 2
		if ellW+measure(text[positions[mid]:matchEnd])+ellW <= textW {
			best = mid
			hi = mid - 1
		} else {
			lo = mid + 1
		}
	}
	start := positions[best]
	spanRunes := utf8.RuneCountInString(text[start:matchEnd])
	return prefix + "…" + boundText(text, start, max(maxRunes, spanRunes))
}

// searchRowLabelMaxRunes 是内容行静态 label（List.RowLabel 的 a11y/typeahead
// 名字）的展示上限：视觉文本走 labelLive 按实际宽度排版，这里只防超长行
// 在行模型/无障碍树里被整行复制。
const searchRowLabelMaxRunes = 256

func sortHits(hits []searchHit) {
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].repoPath != hits[j].repoPath {
			return hits[i].repoPath < hits[j].repoPath
		}
		if hits[i].path != hits[j].path {
			return hits[i].path < hits[j].path
		}
		return hits[i].line < hits[j].line
	})
}

// refreshSearchRows 把当前命中重新拍平成列表行，交给稳定的 List 更新；
// 结果区不再因 search.rev 变化整体重造（remake 预算）。
func (ws *workspace) refreshSearchRows() {
	if ws.search.rowsSig == nil {
		return
	}
	if ws.search.expandedSet == nil {
		ws.search.expandedSet = ui.NewSet[string]()
	}
	if ws.search.treeRootsSig == nil {
		ws.search.treeRootsSig = ui.NewSignalFunc([]*sideRow(nil), nil)
	}
	hits := ws.activeSearchHits()
	if ws.search.active == "" || len(hits) == 0 {
		ws.search.treeRoots = nil
		ws.search.treeRootsSig.Set(nil)
		ws.search.expandedSet.Replace()
		ws.search.rowsSig.Set(nil)
		return
	}
	ws.search.treeRoots = buildSearchTree(hits)
	ws.search.treeRootsSig.Set(slices.Clone(ws.search.treeRoots))
	var keys []string
	collectSearchBranchIDs(ws.search.treeRoots, func(id string) {
		open := true
		if v, seen := ws.search.openDirs[id]; seen {
			open = v
		}
		if open {
			keys = append(keys, id)
		}
	})
	ws.search.expandedSet.Replace(keys...)
	ws.search.rowsSig.Set(flattenSearchRows(ws.search.treeRoots, ws.search.openDirs, 0))
}

// syncSearchExpanded 把 TreeBase 用户开合同步回 openDirs；模型只需更新拍平行，
// 树结构本身未变，TreeBase 已按集合裁剪可见行。
func (ws *workspace) syncSearchExpanded() {
	s := &ws.search
	if s.expandedSet == nil {
		return
	}
	inSet := make(map[string]bool)
	for _, id := range s.expandedSet.PeekKeys() {
		inSet[id] = true
	}
	if s.openDirs == nil {
		s.openDirs = map[string]bool{}
	}
	changed := false
	collectSearchBranchIDs(s.treeRoots, func(id string) {
		open := true
		if v, seen := s.openDirs[id]; seen {
			open = v
		}
		if want := inSet[id]; open != want {
			s.openDirs[id] = want
			changed = true
		}
	})
	if changed {
		s.rowsSig.Set(flattenSearchRows(s.treeRoots, s.openDirs, 0))
	}
}

func collectSearchBranchIDs(nodes []*sideRow, fn func(string)) {
	for _, n := range nodes {
		if !n.branch {
			continue
		}
		fn(n.id)
		collectSearchBranchIDs(n.kids, fn)
	}
}

// searchStatus 是结果区在无列表可显示时的文案；返回 show=false 表示显示列表。
// 输入阶段按名字搜索的状态机，回车后切到内容搜索的状态机，二者不混。
func (ws *workspace) searchStatus() (title, hint string, show bool) {
	hits := ws.activeSearchHits()
	switch {
	case ws.search.active == "":
		return "输入搜索文件与目录", "回车搜索文件内容", true
	case ws.search.contentDone:
		if ws.search.contentRunning {
			return "搜索中…", "正在搜索文件内容", true
		}
		if len(hits) == 0 {
			return "没有匹配", "文件内容未命中", true
		}
	default:
		if len(hits) == 0 {
			if ws.search.nameDone {
				return "没有文件名命中", "回车搜索文件内容", true
			}
			return "搜索中…", "", true
		}
	}
	return "", "", false
}

// searchHitForRow 按行 id 找命中：文件名/目录命中用 abs，内容行用 abs:line。
func (ws *workspace) searchHitForRow(id string) (searchHit, bool) {
	for _, h := range ws.activeSearchHits() {
		if h.abs == id || (h.line > 0 && fmt.Sprintf("%s:%d", h.abs, h.line) == id) {
			return h, true
		}
	}
	return searchHit{}, false
}

// openSearchRow 处理结果行：目录 branch 折叠，文件/内容命中打开并收起浮层。
func (ws *workspace) openSearchRow(sr sideRow) {
	if sr.branch {
		if ws.search.openDirs == nil {
			ws.search.openDirs = map[string]bool{}
		}
		prev, seen := ws.search.openDirs[sr.id]
		ws.search.openDirs[sr.id] = seen && !prev
		ws.refreshSearchRows()
		bumpSig(&ws.search.rev)
		return
	}
	h, ok := ws.searchHitForRow(sr.id)
	if !ok {
		return
	}
	// 浮层在哪个页都能唤出，打开的内容渲染在工作区页，先切回去。
	ws.setMainTab(0)
	ws.openFileAt(h.abs, h.line)
	ws.closeSearchOverlay()
}

// searching 报告侧栏当前是否显示搜索结果。
func (ws *workspace) searching() bool {
	return ws.search.active != ""
}

// openSearch 唤出搜索浮层（顶栏放大镜 / Cmd/Ctrl+Shift+F）；已开着时只是把
// 焦点请回输入框。
func (ws *workspace) openSearch() {
	ws.search.open = true
	ws.search.focus = true
	ws.search.openSig.Set(true)
	// 浮层已开着时 openSig 等值不唤醒挂载；单独 bump 聚焦信号让输入框重新
	// 拿回焦点（再按一次快捷键 = 回到搜索框）。
	if ws.search.focusTick != nil {
		ws.search.focusTick.Set(ws.search.focusTick.Peek() + 1)
	}
}

// closeSearch 关闭浮层并清空全部搜索状态（词、结果、折叠、选区）——
// Esc / 点遮罩的出口，下次打开是干净的搜索。
func (ws *workspace) closeSearch() {
	ws.search.open = false
	ws.search.focus = false
	ws.search.query = ""
	ws.search.active = ""
	ws.search.hits = nil
	ws.search.contentHits = nil
	ws.search.contentDone = false
	ws.search.contentRunning = false
	ws.search.nameDone = false
	ws.search.openDirs = nil
	ws.search.selList.sel.Set("")
	ws.search.rowsSig.Set(nil)
	ws.search.seq++
	ws.cancelSearchWork()
	ws.search.openSig.Set(false)
}

// closeSearchOverlay 只收起浮层、保留词与结果：点中结果后主区要展示打开
// 的内容，浮层让位；再按 Cmd/Ctrl+Shift+F 回来时上次的结果还在（多命中连看），
// 输入新词即整体重置。选区归 -1：List 状态跨开合保持，不归位会复现陈旧选中。
func (ws *workspace) closeSearchOverlay() {
	ws.search.open = false
	ws.search.focus = false
	ws.search.selList.sel.Set("")
	ws.search.openSig.Set(false)
}

// 搜索浮层尺寸随窗口缩放：正文宽高取窗口的 72%，小窗保底、大窗封顶；
// 旧固定 560×400 在大窗口里偏小，搜索树能展示的命中行太少。
const (
	searchDialogMinW = float32(560)
	searchDialogMaxW = float32(1040)
	searchDialogMinH = float32(400)
	searchDialogMaxH = float32(720)
	searchDialogFrac = float32(0.72)
)

func searchDialogWidthFor(winW float32) float32 {
	return clampDialogSize(winW*searchDialogFrac, searchDialogMinW, searchDialogMaxW)
}

func searchDialogHeightFor(winH float32) float32 {
	return clampDialogSize(winH*searchDialogFrac, searchDialogMinH, searchDialogMaxH)
}

func clampDialogSize(v, lo, hi float32) float32 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// searchOverlay 是顶部搜索浮层：输入框 + 下方结果区（尺寸随窗口缩放）。
// 窗口级快捷键 Cmd/Ctrl+Shift+F（macOS Cmd，其他平台 Ctrl）在这里声明
// （焦点在列表/内容区/编辑器都能
// 唤出；编辑器自带的 Ctrl+F 不带 Shift，不冲突）。SearchField 的 Esc
// 先清词，空框再按 Esc 才把 Dialog 的 open signal 置 false；点遮罩直接
// 关闭。Watch 走 closeSearch 补齐清理——输入框内被吃掉的键不受影响。
func (ws *workspace) searchOverlay() {
	ui.Shortcut(ui.Cmd|ui.Shift, ui.KeyF, func() { ws.openSearch() })
	ui.DynamicOn(ws.search.openSig.Get, func(open bool) {
		if !open {
			return
		}
		tk := appTokens()
		dlg := ui.NewSignal(true)
		ui.Watch(dlg.Get, func(v, _ bool) {
			if !v {
				ws.closeSearch()
			}
		})
		ui.Dialog(dlg, func(panel ui.Element) {
			panel.Label("全局搜索")
			panel.OverlayShortcut(ui.Cmd|ui.Shift, ui.KeyF, func() { ws.openSearch() })
			panel.Style(s.MaxWidth(func() float32 {
				return dialogPanelWidthFor(searchDialogWidthFor(ui.Current().Size().Get().Width), tk.Space(5))
			}))
			ui.Column().Style(
				s.Width(func() float32 {
					return searchDialogWidthFor(ui.Current().Size().Get().Width)
				}),
				s.Height(func() float32 {
					return searchDialogHeightFor(ui.Current().Size().Get().Height)
				}),
				s.Gap(tk.Space(2)),
			).Children(func() {
				// 输入行走框架 SearchField：放大镜、清空钮与 Esc 清词都由它提供。
				// 清空钮只在有词时出现；Esc 先清词，空框再按 Esc 才交给 Dialog 关闭。
				// 输入行与下方结果列表共用左右对称 ScrollbarGutter 内边距，搜索框与
				// 结果行左右对齐（右侧同一段即覆盖式滚动条槽）。
				ui.Row().Style(s.Width(s.Fill), s.Padding(0, tk.ScrollbarGutter)).Children(func() {
					query := ui.NewSignal(ws.search.query)
					inp := ui.SearchField(query)
					inp.Placeholder("搜索文件 / 目录，回车搜内容")
					inp.Label("全局搜索 搜索文件 / 目录，回车搜内容")
					inp.Style(s.Width(s.Fill), s.Height(32))
					inp.Key("global-search")
					inp.OnChange(func() {
						ws.search.query = query.Peek()
						ws.onSearchQueryChangedWith(ui.Current())
					})
					inp.OnSubmit(func() {
						ws.runContentSearch()
					})
					if ws.search.focus {
						ws.search.focus = false
						inp.Focus()
					}
					ui.Watch(ws.search.focusTick.Get, func(v, prev int) {
						if v == prev || !ws.search.open {
							return
						}
						inp.Focus()
					})
				})
				// 结果区占满剩余高度：Modal 面板只由内容撑，不定高会被空态收扁、
				// 多结果无限撑高；treeList 的 List 自己滚动。
				ui.Column().Style(s.Width(s.Fill), s.Grow(1)).Children(func() {
					ws.renderSearchResults()
				})
			})
		})
	})
}

// searchTreeNode 是结果树的节点：目录段、文件（叶子或带内容行的 branch）、
// 内容行（叶子）。children 用名字键聚合，拍平时排序（目录在文件前）。
type searchTreeNode struct {
	name    string
	abs     string
	dir     bool
	repo    bool         // 仓库锚行（拍平时不参与单链压缩）
	nameHit bool         // 目录名含搜索词（独立成行，不并入压缩链）
	leaf    *searchHit   // 文件名命中叶子；branch 节点为 nil
	lines   []*searchHit // 该文件的内容命中（branch 的子叶子）
	// children 以 abs 为键：不同仓库的同名目录各自成树，不按名字合并
	children map[string]*searchTreeNode
}

func ensureChild(n *searchTreeNode, name, abs string, dir bool) *searchTreeNode {
	if c, ok := n.children[abs]; ok {
		return c
	}
	c := &searchTreeNode{name: name, abs: abs, dir: dir, children: map[string]*searchTreeNode{}}
	n.children[abs] = c
	return c
}

// buildSearchTree 把命中条目组织成完整目录层级树（不按折叠态裁剪）：
// 命中文件的父目录链是 branch 行，文件嵌在各自目录下；文件名命中是叶子，
// 内容命中把文件变成 branch、命中行是它的子叶子。TreeBase 用展开集合裁剪
// 可见行；buildSearchRows/flattenSearchRows 供列表语义与测试复用。
func buildSearchTree(hits []searchHit) []*sideRow {
	root := &searchTreeNode{children: map[string]*searchTreeNode{}}
	for i := range hits {
		h := &hits[i]
		// 仓库锚行在最顶层（IDE 式分组：仓库名是 branch，展开是目录链；
		// 拍平时锚行不参与单链压缩）。目录链挂在锚下——挂 root 会让
		// 压缩链与仓库行平级（实抓：无缩进）
		anchor := ensureChild(root, filepath.Base(h.repoPath), h.repoPath, true)
		anchor.repo = true
		segs := strings.Split(h.path, "/")
		abs := h.repoPath
		if h.dir {
			// 目录名命中：挂整条目录链，末段目录标记命中（独立成行，
			// 不依赖目录下有命中文件）
			node := anchor
			for _, seg := range segs {
				abs += "/" + seg
				node = ensureChild(node, seg, abs, true)
			}
			node.nameHit = true
			continue
		}
		node := anchor
		for _, seg := range segs[:len(segs)-1] {
			abs += "/" + seg
			node = ensureChild(node, seg, abs, true)
		}
		name := segs[len(segs)-1]
		if h.line == 0 {
			leaf := ensureChild(node, name, h.abs, false)
			leaf.leaf = h
			continue
		}
		// 内容命中：文件变 branch，命中行挂它下面（行叶子带行号与原文）
		file := ensureChild(node, name, h.abs, false)
		file.lines = append(file.lines, h)
	}
	return searchTreeNodes(root, 0)
}

// searchTreeNodes 把 searchTreeNode 的一层孩子按「目录在前、文件在后，各自
// 按名字排序」转成 sideRow 节点树；目录链压缩沿用 compactDirChain。
func searchTreeNodes(n *searchTreeNode, depth int) []*sideRow {
	var dirs, files []*searchTreeNode
	for _, c := range n.children {
		if c.dir {
			dirs = append(dirs, c)
		} else {
			files = append(files, c)
		}
	}
	sort.Slice(dirs, func(i, j int) bool { return dirs[i].name < dirs[j].name })
	sort.Slice(files, func(i, j int) bool { return files[i].name < files[j].name })
	nodes := make([]*sideRow, 0, len(dirs)+len(files))
	for _, c := range dirs {
		if c.repo {
			node := &sideRow{id: c.abs, label: c.name, depth: depth, branch: true, kids: searchTreeNodes(c, depth+1)}
			nodes = append(nodes, node)
			continue
		}
		if c.nameHit {
			node := &sideRow{id: c.abs, label: c.name, depth: depth, branch: true, nameHit: true, kids: searchTreeNodes(c, depth+1)}
			nodes = append(nodes, node)
			continue
		}
		label, terminal := compactDirChain(c)
		node := &sideRow{id: terminal.abs, label: label, depth: depth, branch: true, nameHit: terminal.nameHit, kids: searchTreeNodes(terminal, depth+1)}
		nodes = append(nodes, node)
	}
	for _, c := range files {
		h := c.leaf
		if h == nil && len(c.lines) > 0 {
			h = c.lines[0]
		}
		letter, rank := "", 0
		if h != nil && h.code != "" {
			letter, rank = statusRank(h.code, h.section)
		}
		if len(c.lines) == 0 {
			nodes = append(nodes, &sideRow{id: c.abs, label: c.name, depth: depth, letter: letter, rank: rank})
			continue
		}
		branch := &sideRow{id: c.abs, label: c.name, depth: depth, branch: true}
		for _, hit := range c.lines {
			line, text, ms, me, rowDepth := hit.line, hit.text, hit.matchStart, hit.matchEnd, depth+1
			branch.kids = append(branch.kids, &sideRow{
				id: fmt.Sprintf("%s:%d", hit.abs, line),
				// 静态 label 是有界预览（a11y/typeahead），视觉文本由 labelLive
				// 按当前浮层宽度排版，避免超长行在行模型与无障碍树里被整行复制。
				label: fmt.Sprintf("%d %s", line, boundText(text, 0, searchRowLabelMaxRunes)),
				labelLive: func(depth int) string {
					return searchContentLabel(line, text, ms, me, depth)
				},
				depth: rowDepth,
			})
		}
		nodes = append(nodes, branch)
	}
	return nodes
}

// flattenSearchRows 按折叠状态把节点树拍平为侧栏行（测试与旧列表语义复用）。
func flattenSearchRows(nodes []*sideRow, open map[string]bool, depth int) []sideRow {
	var rows []sideRow
	for _, n := range nodes {
		row := *n
		row.depth = depth
		row.open = false
		if row.branch {
			expanded := true
			if v, seen := open[row.id]; seen {
				expanded = v
			}
			row.open = expanded
			row.kids = nil
			rows = append(rows, row)
			if expanded {
				rows = append(rows, flattenSearchRows(n.kids, open, depth+1)...)
			}
			continue
		}
		row.kids = nil
		rows = append(rows, row)
	}
	return rows
}

// buildSearchRows 保留原拍平接口：供测试与需要扁平行集的调用方使用。
func buildSearchRows(hits []searchHit, open map[string]bool) []sideRow {
	return flattenSearchRows(buildSearchTree(hits), open, 0)
}

// compactDirChain 沿纯目录单链合并名字：链上没有命中文件、没有分叉、
// 没有目录名命中的过路段并成一条（a/b/c）；遇文件、分叉或 nameHit 停。
// 返回合并后的显示名与链尾节点（branch 的折叠状态挂在它身上）。
func compactDirChain(c *searchTreeNode) (string, *searchTreeNode) {
	label := c.name
	node := c
	for node.leaf == nil && len(node.lines) == 0 && !node.nameHit && !node.repo && len(node.children) == 1 {
		var only *searchTreeNode
		for _, ch := range node.children {
			only = ch
		}
		if !only.dir {
			break
		}
		label += "/" + only.name
		node = only
	}
	return label, node
}

// renderSearchResults 渲染搜索结果树（浮层的结果区）。branch 行点击折叠/
// 展开本树；叶子点击打开文件。空态文案跟状态机走：名字搜索在途是
// 「搜索中…」；名字完成零命中、内容未搜是「没有文件名命中」（引导回车）；
// 回车后内容搜索在途仍是「搜索中…」（结果没回来不能说「没有匹配」）；
// 都完成才判「没有匹配」。
func (ws *workspace) renderSearchResults() {
	// 状态文案只占一个小边界；列表本身稳定，由 rowsSig 更新行，避免每次
	// search.rev 变化都把整个结果区重造一遍。
	ui.DynamicOn(ws.search.rev.Get, func(int) {
		if title, hint, show := ws.searchStatus(); show {
			emptyState(title, hint)
		}
	})
	hl := &ui.TextHighlight{
		Terms: func() []string {
			ws.search.rev.Get()
			if ws.search.active == "" {
				return nil
			}
			return []string{ws.search.active}
		},
	}
	ws.search.highlight = hl
	if ws.search.expandedSet == nil {
		ws.search.expandedSet = ui.NewSet[string]()
	}
	ui.Watch(func() string { return setKeySignature(ws.search.expandedSet) }, func(string, string) {
		ws.syncSearchExpanded()
	})
	list := sideTree(&ws.search.selList, "search-list", "搜索结果", func() []*sideRow {
		return ws.search.treeRootsSig.Get()
	}, ws.search.expandedSet, func() []sideRow { return ws.search.rowsSig.Peek() }, func(sr *sideRow, tr ui.TreeRow) {
		sideTreeRowView(tr, sr, func() bool { return ws.isOpenFile(sr.id) }, nil, hl)
	}, func(sr *sideRow) { ws.openSearchRow(*sr) })
	list.Hidden(func() bool {
		ws.search.rev.Get()
		_, _, show := ws.searchStatus()
		return show
	})
}
