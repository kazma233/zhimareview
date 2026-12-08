package main

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"zhimareview/internal/git"
)

// searchPane 是顶部搜索浮层的全局搜索：搜当前工作区所有仓库（含未跟踪）
// 的文件名（输入即搜）与文件内容（回车搜）。结果按目录层级树展示（命中
// 文件的父目录链是 branch 行，文件嵌在各自目录下）；改动文件命中带 git
// 状态（经 changeByAbs 查表附加）。
type searchPane struct {
	rev     *ui.Signal[int]
	openSig *ui.Signal[bool]
	open    bool    // 浮层开关：Ctrl+Shift+F / 顶栏放大镜唤出，Esc / 点遮罩关闭
	query   string  // 输入框文本（含未提交的）
	active  string  // 已生效的搜索词（空 = 没在搜索，浮层显示引导提示）
	selList selList // 结果列表的选区状态（sel 一律 -1 起步，坑 11）
	seq     int     // 世代：输入连续变化时旧结果作废
	hits    []searchHit
	// contentHits 是回车触发的内容命中（与名字命中合并成一棵结果树）
	contentHits []searchHit
	// contentDone 区分「还没回车搜过」与「搜了没结果」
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
	dir      bool   // 目录名命中
	code     string // git porcelain 状态码；未改动文件为空
	section  string // unstaged / staged / untracked
}

// onSearchQueryChanged 是输入框 Changed 回调：即时跑名字搜索，内容搜索
// 等回车（贵，逐键触发会拖垮大仓库）。词被删空时浮层留在原地（输入框
// 还聚焦着），结果区回到引导提示——退出浮层是 Esc / 点遮罩的事。
func (ws *workspace) onSearchQueryChanged() {
	ws.search.seq++
	ws.search.selList.sel.Set("")
	ws.search.openDirs = nil
	ws.search.active = strings.TrimSpace(ws.search.query)
	ws.search.hits = nil
	ws.search.contentHits = nil
	ws.search.contentDone = false
	ws.search.contentRunning = false
	ws.search.nameDone = false
	bumpSig(&ws.search.rev)
	if ws.search.active == "" {
		return
	}
	ws.runNameSearch(ws.search.active)
}

// runNameSearch 异步搜名字（文件 + 目录），范围整个工作区（全部仓库，
// 含未跟踪）。改动文件命中的 git 状态在应用结果时统一附加。
func (ws *workspace) runNameSearch(word string) {
	seq := ws.search.seq
	repos := ws.repos
	loadAsync(ws, func() map[string][]string { return git.SearchNamesAll(repos, word) },
		func(byRepo map[string][]string) { ws.applyNameSearch(seq, byRepo, strings.ToLower(word)) })
}

// applyNameSearch 应用名字命中（世代过期则丢弃）：文件命中之外，目录段
// 命中也单独成行（空目录名命中也有结果，不依赖目录下有命中文件）；命中
// 文件恰有改动时带上 git 状态（与内容命中同口径）。
func (ws *workspace) applyNameSearch(seq int, byRepo map[string][]string, wordLower string) {
	if seq != ws.search.seq {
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
}

// runContentSearch 是回车回调：搜文件内容，范围整个工作区（全部仓库）。
func (ws *workspace) runContentSearch() {
	word := strings.TrimSpace(ws.search.active)
	if word == "" {
		return
	}
	seq := ws.search.seq
	repos := ws.repos
	ws.search.contentDone = true
	ws.search.contentRunning = true
	ws.search.contentHits = nil
	ws.app.invalidate()
	loadAsync(ws, func() map[string][]git.ContentHit { return git.SearchContentsAll(repos, word) },
		func(byRepo map[string][]git.ContentHit) { ws.applyContentSearch(seq, byRepo) })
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
			hit := searchHit{
				repoPath: r.Path, path: h.Path, abs: r.Path + "/" + h.Path,
				line: h.Line, text: strings.TrimSpace(h.Text),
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
}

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

// searching 报告侧栏当前是否显示搜索结果。
func (ws *workspace) searching() bool {
	return ws.search.active != ""
}

// openSearch 唤出搜索浮层（顶栏放大镜 / Ctrl+Shift+F）；已开着时只是把
// 焦点请回输入框。
func (ws *workspace) openSearch() {
	ws.search.open = true
	ws.search.focus = true
	ws.search.openSig.Set(true)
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
	ws.search.seq++
	ws.search.openSig.Set(false)
}

// closeSearchOverlay 只收起浮层、保留词与结果：点中结果后主区要展示打开
// 的内容，浮层让位；再按 Ctrl+Shift+F 回来时上次的结果还在（多命中连看），
// 输入新词即整体重置。选区归 -1：List 状态跨开合保持，不归位会复现陈旧选中。
func (ws *workspace) closeSearchOverlay() {
	ws.search.open = false
	ws.search.focus = false
	ws.search.selList.sel.Set("")
	ws.search.openSig.Set(false)
}

// searchOverlay 是顶部搜索浮层：输入框 + 下方定高结果区。窗口级快捷键
// Ctrl+Shift+F 在这里声明（焦点在列表/内容区/编辑器都能唤出；编辑器自带
// 的 Ctrl+F 不带 Shift，不冲突）。Esc / 点遮罩把 Dialog 的 open signal
// 置 false，Watch 走 closeSearch 补齐清理——输入框内被吃掉的键不受影响。
func (ws *workspace) searchOverlay() {
	ui.Shortcut(ui.Ctrl|ui.Shift, ui.KeyF, func() { ws.openSearch() })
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
			panel.Style(s.MaxWidth(dialogPanelWidth(560)))
			ui.Column().Style(s.Width(560), s.Gap(tk.Space(2))).Children(func() {
				// 输入行：完全复刻框架 SearchField 的观感（主题同款内边距/圆角/
				// 边框/放大镜/清空钮），但清空钮无条件渲染——框架版只在有词时
				// 出现，鼠标清空路径就不完整
				ui.Row().Style(s.Width(s.Fill), s.Height(32), s.Align(s.Center), s.Gap(tk.Space(1.5)), s.Padding(0, tk.Space(2.5)), s.Radius(tk.RowRadius), s.Background(tk.Surface), s.BorderWidth(1), s.BorderColor(tk.Border)).Label("全局搜索 搜索文件 / 目录，回车搜内容").
					Children(func() {
						ui.Box().Style(s.Width(tk.Space(3.75)), s.Height(tk.Space(3.75)), s.NoShrink(true)).Draw(func(p *ui.Painter, r ui.Rect) {
							drawSearchIcon(p, r, tk.Muted)
						})
						query := ui.NewSignal(ws.search.query)
						inp := ui.TextInputBase(query)
						inp.OnChange(func() {
							ws.search.query = query.Peek()
							ws.onSearchQueryChanged()
						})
						inp.OnSubmit(func() {
							ws.runContentSearch()
						})
						if ws.search.focus {
							ws.search.focus = false
							inp.Focus()
						}
						inp.Style(s.Grow(1), s.MinWidth(tk.Space(15))).Key("global-search")
						clear := ui.ButtonBase().Label("清空搜索词").
							Style(s.Width(tk.Space(4)), s.Height(tk.Space(4)), s.Radius(tk.Space(2)), s.NoShrink(true), s.Background(tk.Muted.Alpha(0.5)))
						clear.Draw(func(p *ui.Painter, r ui.Rect) {
							k := r.W * 0.3
							var x ui.Path
							x.MoveTo(r.X+k, r.Y+k).LineTo(r.X+r.W-k, r.Y+r.H-k).
								MoveTo(r.X+r.W-k, r.Y+k).LineTo(r.X+k, r.Y+r.H-k)
							p.StrokePath(&x, 1.5, tk.Background)
						})
						clear.OnClick(func() {
							query.Set("")
							ws.search.query = ""
							// 清空不退出浮层：结果区回引导提示，焦点请回输入框
							// 继续输入（退出是 Esc / 点遮罩的事）
							ws.onSearchQueryChanged()
							inp.Focus()
						})
					})
				// 结果区定高：Modal 面板只由内容撑，不定高会被空态收扁、多结果
				// 无限撑高；treeList 的 List 自己滚动
				ui.Column().Style(s.Width(s.Fill), s.Height(400)).Children(func() {
					ui.DynamicOn(ws.search.rev.Get, func(int) {
						if ws.searching() {
							ws.renderSearchResults()
						} else {
							emptyState("输入搜索文件与目录", "回车搜索文件内容")
						}
					})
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

// buildSearchRows 把命中条目组织成目录层级树并拍平为侧栏行：命中文件的
// 父目录链是 branch 行（默认展开，点击可折叠），文件嵌在各自目录下；
// 文件名命中是叶子，内容命中把文件变成 branch、命中行是它的子叶子。
// open 记录 branch 的折叠状态（缺省=展开），点击 branch 行时翻转。
func buildSearchRows(hits []searchHit, open map[string]bool) []sideRow {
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
	var rows []sideRow
	flattenSearchNode(root, 0, open, &rows)
	return rows
}

// flattenSearchNode 深度优先拍平一层：目录在文件前，各自按名字排序。
// 目录孩子在拍平前做单链压缩（compactDirChain）：只有一条目录孩子的纯
// 过路段合并成一行（a/b/c），含命中文件或分叉的目录才单独 branch。
func flattenSearchNode(n *searchTreeNode, depth int, open map[string]bool, rows *[]sideRow) {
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
	for _, c := range dirs {
		if c.repo {
			// 仓库锚：branch 行不压缩，整个仓库的子树在它下面
			appendBranch(c.abs, c.name, depth, false, open, rows, func() {
				flattenSearchNode(c, depth+1, open, rows)
			})
			continue
		}
		if c.nameHit {
			// 目录名命中：独立成行（段名），子层照常展开
			appendBranch(c.abs, c.name, depth, true, open, rows, func() {
				flattenSearchNode(c, depth+1, open, rows)
			})
			continue
		}
		label, terminal := compactDirChain(c)
		appendDirBranch(label, terminal, depth, open, rows)
	}
	for _, c := range files {
		appendFileNode(c, depth, open, rows)
	}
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

// appendDirBranch 追加一条压缩后的目录 branch（label 如 a/b/c），展开时
// 带出链尾的孩子：文件与下一层目录链（分叉处各自的链继续压缩）。
func appendDirBranch(label string, terminal *searchTreeNode, depth int, open map[string]bool, rows *[]sideRow) {
	appendBranch(terminal.abs, label, depth, terminal.nameHit, open, rows, func() {
		var subdirs, subfiles []*searchTreeNode
		for _, c := range terminal.children {
			if c.dir {
				subdirs = append(subdirs, c)
			} else {
				subfiles = append(subfiles, c)
			}
		}
		sort.Slice(subdirs, func(i, j int) bool { return subdirs[i].name < subdirs[j].name })
		sort.Slice(subfiles, func(i, j int) bool { return subfiles[i].name < subfiles[j].name })
		for _, d := range subdirs {
			if d.nameHit {
				appendBranch(d.abs, d.name, depth+1, true, open, rows, func() {
					flattenSearchNode(d, depth+2, open, rows)
				})
				continue
			}
			l2, t2 := compactDirChain(d)
			appendDirBranch(l2, t2, depth+1, open, rows)
		}
		for _, f := range subfiles {
			appendFileNode(f, depth+1, open, rows)
		}
	})
}

// appendFileNode 追加一个文件节点：名字命中是叶子；内容命中是 branch
// （文件名），其子叶子是各命中行（行号 + 行原文）。
func appendFileNode(f *searchTreeNode, depth int, open map[string]bool, rows *[]sideRow) {
	// git 状态：改动文件行显示状态字母与状态色（diff列表模式的搜索结果）
	h := f.leaf
	if h == nil && len(f.lines) > 0 {
		h = f.lines[0]
	}
	letter, rank := "", 0
	if h != nil && h.code != "" {
		letter, rank = statusRank(h.code, h.section)
	}
	if len(f.lines) == 0 {
		*rows = append(*rows, sideRow{id: f.abs, label: f.name, depth: depth, letter: letter, rank: rank})
		return
	}
	appendBranch(f.abs, f.name, depth, false, open, rows, func() {
		for _, h := range f.lines {
			*rows = append(*rows, sideRow{
				id:    fmt.Sprintf("%s:%d", h.abs, h.line),
				label: fmt.Sprintf("%d %s", h.line, h.text),
				depth: depth + 1,
			})
		}
	})
	_ = letter
	_ = rank
}

// appendBranch 追加一条 branch 行并按展开状态执行子层构建。
func appendBranch(id, label string, depth int, nameHit bool, open map[string]bool, rows *[]sideRow, children func()) {
	expanded := true
	if v, seen := open[id]; seen {
		expanded = v
	}
	*rows = append(*rows, sideRow{id: id, label: label, depth: depth, branch: true, nameHit: nameHit})
	if expanded {
		children()
	}
}

// renderSearchResults 渲染搜索结果树（浮层的结果区）。branch 行点击折叠/
// 展开本树；叶子点击打开文件。空态文案跟状态机走：名字搜索在途是
// 「搜索中…」；名字完成零命中、内容未搜是「没有文件名命中」（引导回车）；
// 回车后内容搜索在途仍是「搜索中…」（结果没回来不能说「没有匹配」）；
// 都完成才判「没有匹配」。
func (ws *workspace) renderSearchResults() {
	hits := append(append([]searchHit{}, ws.search.hits...), ws.search.contentHits...)
	switch {
	case ws.search.active == "":
		return
	case len(hits) == 0 && !ws.search.contentDone:
		if ws.search.nameDone {
			emptyState("没有文件名命中", "回车搜索文件内容")
		} else {
			emptyState("搜索中…", "")
		}
	case ws.search.contentRunning:
		emptyState("搜索中…", "正在搜索文件内容")
	case len(hits) == 0:
		emptyState("没有匹配", "文件名 / 文件内容都未命中")
	default:
		rows := buildSearchRows(hits, ws.search.openDirs)
		hitByID := map[string]searchHit{}
		for i := range hits {
			h := hits[i]
			hitByID[h.abs] = h
			if h.line > 0 {
				hitByID[fmt.Sprintf("%s:%d", h.abs, h.line)] = h
			}
		}
		openID := ws.openFileID()
		treeList(&ws.search.selList, "search-list", rows, func() []sideRow { return rows }, func(sr sideRow, r ui.ListRow) {
			sideRowView(r, sr, func() bool { return sr.id == openID }, func() {}, nil)
		}, func(sr sideRow) {
			if sr.branch {
				// branch 点击：折叠/展开本树节点
				if ws.search.openDirs == nil {
					ws.search.openDirs = map[string]bool{}
				}
				prev, seen := ws.search.openDirs[sr.id]
				ws.search.openDirs[sr.id] = seen && !prev
				bumpSig(&ws.search.rev)
			} else if h, hit := hitByID[sr.id]; hit {
				// 内容命中带行号：打开文件并跳到该行；名字命中从头显示。
				// 打开后浮层让位给主区（词与结果保留，Ctrl+Shift+F 可回来看）；
				// 浮层在哪个页都能唤出，打开的内容渲染在工作区页，先切回去
				ws.setMainTab(0)
				ws.openFileAt(h.abs, h.line)
				ws.closeSearchOverlay()
			}
		})
	}
}
