package main

import (
	"slices"
	"sort"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"zhimareview/internal/applog"
	"zhimareview/internal/fsx"
	"zhimareview/internal/git"
)

// fsEntry 是目录树的一项。
type fsEntry struct {
	name   string
	abs    string
	folder bool
}

// visibleEntry 目录树与目录选择器共用的可见口径：symlink 不解析（防环），
// .git 是仓库内部目录（worktree 里也可能是文件），浏览无意义，不展示。
func visibleEntry(e fsx.Entry) bool {
	return !e.Symlink && e.Name != ".git"
}

// readDirEntries 读一层目录：跳过 symlink 与 .git，目录在前文件在后，各自按名称排序。
// dir 是模型路径（远程为 ssh:// 规格，条目 abs 由它派生以对齐改动聚合），
// readPath 是传输读取路径（fsPath 剥过前缀）。读不了（权限、消失中的目录）
// 返回错误，由调用方决定展示与重试。
func readDirEntries(fs fsx.FS, dir, readPath string) ([]fsEntry, error) {
	entries, err := fs.ReadDir(readPath)
	if err != nil {
		return nil, err
	}
	var folders, files []fsEntry
	for _, e := range entries {
		if !visibleEntry(e) {
			continue
		}
		abs := dir + "/" + e.Name
		if e.IsDir {
			folders = append(folders, fsEntry{e.Name, abs, true})
		} else {
			files = append(files, fsEntry{e.Name, abs, false})
		}
	}
	sort.Slice(folders, func(i, j int) bool { return folders[i].name < folders[j].name })
	sort.Slice(files, func(i, j int) bool { return files[i].name < files[j].name })
	return append(folders, files...), nil
}

// dirLoadResult 打包一次目录读取的条目与错误：失败不写缓存，下一次扫描
// 仍会重试（文件视图据 fail 显示错误空态，而不是停在「加载中…」）。
type dirLoadResult struct {
	entries []fsEntry
	err     error
}

// loadDir 懒加载一个目录的直接子项；已有缓存或正在加载时不重复。上次读取
// 失败的目录即使有旧缓存也重试：失败不覆盖缓存，但要让下一次扫描有机会恢复。
// fs 在发起时捕获：后台 goroutine 不读 workspace 状态，连接切换不污染在途读取。
func (ws *workspace) loadDir(abs string) {
	if ws.dirs.cache == nil {
		ws.dirs.cache = map[string][]fsEntry{}
	}
	if ws.dirs.loading == nil {
		ws.dirs.loading = map[string]bool{}
	}
	if _, cached := ws.dirs.cache[abs]; (cached && ws.dirs.fail[abs] == "") || ws.dirs.loading[abs] {
		return
	}
	ws.dirs.loading[abs] = true
	fs := ws.fs
	readPath := ws.fsPath(abs)
	loadAsync(ws, func() dirLoadResult {
		entries, err := readDirEntries(fs, abs, readPath)
		return dirLoadResult{entries: entries, err: err}
	}, func(res dirLoadResult) { ws.applyDir(abs, res) })
}

// applyDir 应用目录读取结果并重建目录行；失败只记错误不写缓存。
func (ws *workspace) applyDir(abs string, res dirLoadResult) {
	ws.dirs.loading[abs] = false
	if ws.dirs.locate != "" && abs == ws.dirs.locateParent {
		ws.dirs.locateFresh = true
	}
	if res.err != nil {
		if ws.dirs.fail == nil {
			ws.dirs.fail = map[string]string{}
		}
		ws.dirs.fail[abs] = res.err.Error()
		ws.dirs.rebuildRows(ws.root, ws.changes)
		bumpSig(&ws.dirs.rev)
		ws.settleDirLocate()
		return
	}
	delete(ws.dirs.fail, abs)
	ws.dirs.cache[abs] = res.entries
	ws.dirs.rebuildRows(ws.root, ws.changes)
	bumpSig(&ws.dirs.rev)
	ws.settleDirLocate()
}

// toggleDir 展开/收起目录；无缓存先触发懒加载（到货后重建行）。
func (ws *workspace) toggleDir(abs string) {
	if ws.dirs.expanded[abs] {
		ws.dirs.expanded[abs] = false
		ws.dirs.rebuildRows(ws.root, ws.changes)
		bumpSig(&ws.dirs.rev)
		return
	}
	ws.dirs.expanded[abs] = true
	ws.loadDir(abs)
	ws.dirs.rebuildRows(ws.root, ws.changes)
	bumpSig(&ws.dirs.rev)
}

// dirPane 是文件列表视图与文件查看的状态。唯一写点：loadDir/applyDir/
// toggleDir 的缓存与展开态、rebuildRows 的拍平行、openFile/applyFile 的
// 文件态、渲染帧里的选区（selList 经 newSelList 构造，坑 11 的 -1 起步由
// selList 承载）。目录数据仍归本分区统一维护，视图只决定是否挂载与读取。
type dirPane struct {
	rev        *ui.Signal[int]
	rootLoaded string
	cache      map[string][]fsEntry
	loading    map[string]bool
	fail       map[string]string // abs → 最近一次读取错误；成功读取即删除
	expanded   map[string]bool
	rows       []sideRow
	rowsSig    *ui.Signal[[]sideRow]
	list       selList
	file       *fileView
	// locate 是 diff 右键跳转文件列表的待定位目标 abs；目标行出现并由文件
	// 视图滚动/选中后清空。locateFresh 标记直接父目录在本次定位后已有一次
	// 落地，用于确认目标确实不存在（已删/被过滤）而不是缓存过期。
	locate       string
	locateParent string
	locateFresh  bool
	// 文件查看的聚焦 Handle 必须跨打开存活：Handle 绑定在窗口关闭前不会
	// 从框架的 refs 移除，每次打开新建会随会话累积陈旧绑定
	fileZoomHandle ui.Element
	fileEdHandle   ui.Element
}

// dirViewVisible 报告文件列表视图是否处于激活态：默认 diff 视图既不挂载
// 文件视图，也不发起目录读取/重读；共享行派生仍由 applyChangedModel 统一做。
func (ws *workspace) dirViewVisible() bool {
	return ws.mode == "work" && ws.leftView == leftViewFiles
}

// resetDirState 在新根上清空目录缓存/展开态并重建空行（可复用数据统一重置，
// 根层读取由 ensureDirView/扫描按视图激活态决定是否发起）。
func (ws *workspace) resetDirState(root string) {
	ws.dirs.cache = map[string][]fsEntry{}
	ws.dirs.loading = map[string]bool{}
	ws.dirs.fail = map[string]string{}
	ws.dirs.expanded = map[string]bool{}
	ws.dirs.rootLoaded = root
	ws.clearDirLocate()
	ws.dirs.rebuildRows(root, ws.changes)
	bumpSig(&ws.dirs.rev)
}

// ensureDirView 在文件视图激活时统一触发目录数据：根未缓存就首读，已有缓存
// 则刷新根与已展开的缓存目录（隐藏期间 watch/poll 跳过重读）。只由切换视图
// 的入口调用，避免在扫描/watch 各点散落可见性门控。
func (ws *workspace) ensureDirView() {
	if !ws.dirViewVisible() || ws.root == "" {
		return
	}
	ws.dirs.rebuildRows(ws.root, ws.changes)
	bumpSig(&ws.dirs.rev)
	if ws.dirs.loading[ws.root] {
		return
	}
	if _, cached := ws.dirs.cache[ws.root]; cached && ws.dirs.fail[ws.root] == "" {
		ws.reloadDirs(ws.dirReloadTargets(ws.root))
		return
	}
	ws.loadDir(ws.root)
}

// dirFileChain 返回从 workspace 根到目标文件父目录的目录链（首项是 root），
// 目标必须位于 root 之下且路径分段合法；用于 diff 右键跳转文件列表时展开/
// 加载祖先目录。root 仓库直接承载文件时链只有 root。
func dirFileChain(root, abs string) ([]string, bool) {
	if root == "" || abs == "" {
		return nil, false
	}
	prefix := root
	if !strings.HasSuffix(prefix, "/") {
		prefix += "/"
	}
	if !strings.HasPrefix(abs, prefix) {
		return nil, false
	}
	rel := strings.TrimPrefix(abs, prefix)
	if rel == "" || strings.HasSuffix(rel, "/") {
		return nil, false
	}
	segs := strings.Split(rel, "/")
	for _, seg := range segs {
		if seg == "" || seg == "." || seg == ".." {
			return nil, false
		}
	}
	chain := []string{root}
	dir := root
	for _, seg := range segs[:len(segs)-1] {
		if strings.HasSuffix(dir, "/") {
			dir += seg
		} else {
			dir += "/" + seg
		}
		chain = append(chain, dir)
	}
	return chain, true
}

// clearDirLocate 取消/消费本次文件列表定位请求（已选中的目标行不动）。
func (ws *workspace) clearDirLocate() {
	ws.dirs.locate = ""
	ws.dirs.locateParent = ""
	ws.dirs.locateFresh = false
}

// settleDirLocate 清理不会出现目标的定位请求：目标不在根下、祖先目录读取
// 失败，或父目录在本轮刷新后仍无该文件（已删除/被目录过滤）；目标行已出现
// 则保留给文件视图滚动消费。父目录缓存尚未刷新时不动，避免把过期缓存当成
// 文件消失。
func (ws *workspace) settleDirLocate() {
	target := ws.dirs.locate
	if target == "" {
		return
	}
	chain, ok := dirFileChain(ws.root, target)
	if !ok {
		ws.clearDirLocate()
		return
	}
	for _, r := range ws.dirs.rows {
		if r.id == target && !r.branch {
			return
		}
	}
	for _, dir := range chain {
		if ws.dirs.fail[dir] != "" {
			ws.clearDirLocate()
			return
		}
	}
	if !ws.dirs.locateFresh {
		return
	}
	parent := chain[len(chain)-1]
	if parent != ws.dirs.locateParent {
		return
	}
	for _, e := range ws.dirs.cache[parent] {
		if e.name == baseName(target) && !e.folder {
			return // 行尚未重建/展开，等文件视图消费
		}
	}
	ws.clearDirLocate()
}

// locateFileInList 从 diff 行跳到左栏文件列表的该文件：切到文件视图并激活
// 目录读取，展开路径祖先、加载缺失目录，文件行出现后由文件视图滚动并选中。
func (ws *workspace) locateFileInList(abs string) {
	if ws.mode != "work" {
		return
	}
	chain, ok := dirFileChain(ws.root, abs)
	if !ok {
		return
	}
	if ws.dirs.expanded == nil {
		ws.dirs.expanded = map[string]bool{}
	}
	ws.dirs.locate = abs
	ws.dirs.locateParent = chain[len(chain)-1]
	ws.dirs.locateFresh = false
	// 先展开祖先，再走统一激活入口：ensureDirView 会把已展开的缓存目录
	// 一并重读，避免隐藏期间缓存过期。
	for _, dir := range chain[1:] {
		ws.dirs.expanded[dir] = true
	}
	rootCached := false
	if _, cached := ws.dirs.cache[ws.root]; cached && ws.dirs.fail[ws.root] == "" && !ws.dirs.loading[ws.root] {
		rootCached = true
	}
	if ws.leftView != leftViewFiles {
		ws.setLeftView(leftViewFiles)
	} else {
		ws.ensureDirView()
	}
	// 根命中缓存时 ensureDirView 已统一重读已展开缓存目录；根未命中时
	// 链上已缓存的祖先单独刷新，保证定位以最新目录内容判定。
	var refresh []string
	if !rootCached {
		for _, dir := range chain[1:] {
			if _, cached := ws.dirs.cache[dir]; cached && ws.dirs.fail[dir] == "" && !ws.dirs.loading[dir] {
				refresh = append(refresh, dir)
			}
		}
	}
	for _, dir := range chain {
		ws.loadDir(dir)
	}
	if len(refresh) > 0 {
		ws.reloadDirs(refresh)
	}
	ws.dirs.rebuildRows(ws.root, ws.changes)
	bumpSig(&ws.dirs.rev)
	ws.settleDirLocate()
}

// consumeDirLocate 在文件视图挂载后消费待定位：目标行存在时选中并滚到
// 视区中部；行集变化后下标可能漂移，每次消费都从最新 rows 查。
func (ws *workspace) consumeDirLocate(list *ui.ListElement[sideRow, string]) {
	if ws.dirs.locate == "" {
		return
	}
	ws.settleDirLocate()
	target := ws.dirs.locate
	if target == "" || !list.Valid() {
		return
	}
	idx := -1
	for i := range ws.dirs.rows {
		if r := ws.dirs.rows[i]; r.id == target && !r.branch {
			idx = i
			break
		}
	}
	if idx < 0 {
		return
	}
	ws.dirs.list.sel.Set(target)
	list.ScrollTo(idx, s.Center)
	ws.clearDirLocate()
}

// dirReloadTargets 是一轮目录重读的统一目标集：根 + 已展开且有缓存的目录；
// watch/poll 与切回文件视图的刷新共用。
func (ws *workspace) dirReloadTargets(root string) []string {
	targets := []string{root}
	for abs := range ws.dirs.expanded {
		if abs == root {
			continue
		}
		if _, cached := ws.dirs.cache[abs]; cached {
			targets = append(targets, abs)
		}
	}
	return targets
}

// rebuildRows 把目录缓存按展开态拍平成渲染行，并聚合各目录的改动状态。
func (d *dirPane) rebuildRows(root string, changes []git.Change) {
	if d.cache == nil {
		d.cache = map[string][]fsEntry{}
	}
	// 文件行的暂存入口按「工作区侧优先」取改动，与 openFile 的「查看 diff」
	// 同一索引规则（多分区同文件只留一份）
	byAbs := buildChangeByAbs(changes)
	// abs → 最重改动状态与数量（前缀匹配）
	agg := map[string]*dirAgg{}
	addAgg := func(dir string, rank int) {
		a, ok := agg[dir]
		if !ok {
			a = &dirAgg{}
			agg[dir] = a
		}
		a.count++
		if rank > a.rank {
			a.rank = rank
		}
	}
	for _, c := range changes {
		abs := changeAbs(c)
		_, rank := statusRank(c.Code, c.Section)
		// 文件自身与其逐级父目录都吃这条改动的聚合
		addAgg(abs, rank)
		for dir := parentDir(abs); dir != ""; dir = parentDir(dir) {
			addAgg(dir, rank)
		}
	}

	d.rows = nil
	var walk func(abs string, depth int)
	walk = func(abs string, depth int) {
		for _, e := range d.cache[abs] {
			row := sideRow{id: e.abs, label: e.name, abs: e.abs, depth: depth}
			if e.folder {
				// 直接读值（不存在的 key 零值即 false）；不能写成 `_, open :=`
				// ——那是存在性，收起后 key 仍在，open 恒为 true，永远收不起
				row.branch = true
				row.open = d.expanded[e.abs] && d.cache[e.abs] != nil
				if a, ok := agg[e.abs]; ok {
					row.rank, row.count = a.rank, a.count
				}
				d.rows = append(d.rows, row)
				if row.open {
					walk(e.abs, depth+1)
				}
			} else {
				if a, ok := agg[e.abs]; ok {
					row.rank = a.rank
				}
				row.change = byAbs[e.abs]
				d.rows = append(d.rows, row)
			}
		}
	}
	walk(root, 0)
	d.rowsSig.Set(slices.Clone(d.rows))
}

// dirAgg 是目录聚合的改动状态。
type dirAgg struct {
	rank  int
	count int
}

// parentDir 上溯父目录；到根返回 ""。
func parentDir(dir string) string {
	idx := strings.LastIndex(dir, "/")
	if idx <= 0 {
		return ""
	}
	return dir[:idx]
}

// dirReload 打包一个目录的重读结果：失败不覆盖缓存（由落地段决定展示）。
type dirReload struct {
	target  string
	entries []fsEntry
	err     error
}

// reloadDirs 重读受影响的已展开目录（watch 事件联动 / 远程轮询）。
// 读取在后台段——远程下每个已展开目录是一次 SFTP 往返，主线程不做
// 网络 I/O；落地按根对齐，期间换根的结果作废。目录内容没变的跳过，
// 避免无变化的重绘。
func (ws *workspace) reloadDirs(targets []string) {
	// 发起侧只取已缓存目录并捕获 fs 与传输路径（读 workspace 状态必须
	// 在主线程；连接切换不污染在途读取）
	var cached []string
	readPaths := make([]string, 0, len(targets))
	for _, target := range targets {
		if _, ok := ws.dirs.cache[target]; ok {
			cached = append(cached, target)
			readPaths = append(readPaths, ws.fsPath(target))
		}
	}
	if len(cached) == 0 {
		return
	}
	fs := ws.fs
	root := ws.root
	loadAsync(ws, func() []dirReload {
		out := make([]dirReload, 0, len(cached))
		for i, target := range cached {
			entries, err := readDirEntries(fs, target, readPaths[i])
			out = append(out, dirReload{target: target, entries: entries, err: err})
		}
		return out
	}, func(res []dirReload) { ws.applyReloadDirs(root, res) })
}

// applyReloadDirs 应用一轮目录重读：失败记错误保留旧缓存让根层报出来
// 并重试；失败标记本身影响空态是否显示（见 renderDirPane 的 Show 条件），
// 内容没变也要重建一次行，让错误空态随标记清除而退场。
func (ws *workspace) applyReloadDirs(root string, res []dirReload) {
	if ws.root != root {
		return
	}
	changed := false
	for _, r := range res {
		if ws.dirs.locate != "" && r.target == ws.dirs.locateParent {
			ws.dirs.locateFresh = true
		}
		if _, cached := ws.dirs.cache[r.target]; !cached {
			// 期间缓存被清（换根重置）：丢弃
			continue
		}
		dirID := applog.HashID(r.target)
		key := "dir:" + dirID
		if r.err != nil {
			noteFailure("poll", key, "dir.reload.fail", errKind(r.err), "dir_id", dirID)
			if ws.dirs.fail == nil {
				ws.dirs.fail = map[string]string{}
			}
			ws.dirs.fail[r.target] = r.err.Error()
			changed = true
			continue
		}
		recoverFailure("poll", key, "dir.reload.recover", "dir_id", dirID)
		_, hadFail := ws.dirs.fail[r.target]
		delete(ws.dirs.fail, r.target)
		if !slices.Equal(ws.dirs.cache[r.target], r.entries) {
			ws.dirs.cache[r.target] = r.entries
			changed = true
		}
		if hadFail {
			changed = true
		}
	}
	if changed {
		ws.dirs.rebuildRows(ws.root, ws.changes)
		bumpSig(&ws.dirs.rev)
	}
	ws.settleDirLocate()
}
