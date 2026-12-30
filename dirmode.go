package main

import (
	"context"
	"slices"
	"sort"
	"strings"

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
	if ws.conn.down() || ws.dirCacheValid(abs) || ws.dirs.loading[abs] {
		return
	}
	ws.dirs.loading[abs] = true
	fs := ws.fs
	gen := ws.transportGen
	readPath := ws.fsPath(abs)
	loadAsync(ws, ws.rootTaskContext(), func(context.Context) dirLoadResult {
		entries, err := readDirEntries(fs, abs, readPath)
		return dirLoadResult{entries: entries, err: err}
	}, func(res dirLoadResult) {
		if ws.transportGen != gen {
			// 读取属于旧连接（期间换根/重连落地）：结果作废。在途标记
			// 必须复位，否则新连接上的同一目录永远不再发起读取。
			ws.dirs.loading[abs] = false
			return
		}
		ws.applyDir(abs, res)
	})
}

// applyDir 应用目录读取结果并重建目录行；失败只记错误不写缓存。
func (ws *workspace) applyDir(abs string, res dirLoadResult) {
	ws.dirs.loading[abs] = false
	if ws.dirs.locate.target != "" && abs == ws.dirs.locate.parent {
		ws.dirs.locate.parentReloaded = true
	}
	if res.err != nil {
		ws.dirs.fail[abs] = res.err.Error()
	} else {
		delete(ws.dirs.fail, abs)
		ws.dirs.cache[abs] = res.entries
	}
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
	// treeRoots 是 TreeBase 的完整目录层级；expandedSet 与 expanded 互为镜像
	treeRoots    []*sideRow
	treeRootsSig *ui.Signal[[]*sideRow]
	expandedSet  *ui.Set[string]
	file         *fileView
	// locate 是 diff 右键跳转文件列表的待定位状态；目标行出现并由文件视图
	// 滚动/选中后清空（状态定义与流转见 dirlocate.go）。
	locate dirLocate
	// 文件查看的聚焦 Handle 必须跨打开存活：Handle 绑定在窗口关闭前不会
	// 从框架的 refs 移除，每次打开新建会随会话累积陈旧绑定
	fileZoomHandle ui.Element
	fileEdHandle   ui.Element
}

// dirViewVisible 报告文件列表视图是否处于激活态：默认 diff 视图与提交历史
// 页都既不挂载文件视图，也不发起目录读取/重读；共享行派生仍由
// applyChangedModel 统一做。
func (ws *workspace) dirViewVisible() bool {
	return ws.mode == "work" && ws.mainTab == 0 && ws.leftView == leftViewFiles
}

// dirCacheValid 报告目录已有成功读取的缓存（失败标记会妨碍复用）。
func (ws *workspace) dirCacheValid(abs string) bool {
	_, cached := ws.dirs.cache[abs]
	return cached && ws.dirs.fail[abs] == ""
}

// dirRefreshable 报告目录有可复用的成功缓存且没有在途读取，可以发起重读。
func (ws *workspace) dirRefreshable(abs string) bool {
	return ws.dirCacheValid(abs) && !ws.dirs.loading[abs]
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

// ensureDirView 在文件视图激活时统一触发目录数据：根未缓存就首读，已有
// 缓存（含上次读取失败留下的旧缓存）则刷新根与已展开的缓存目录；根正在
// 加载时仍刷新其余已展开缓存目录，不因根在途跳过。隐藏期间 watch/poll
// 跳过重读。由切换视图/返回工作区的入口调用，避免在扫描/watch 各点散落
// 可见性门控。
func (ws *workspace) ensureDirView() {
	if !ws.dirViewVisible() || ws.root == "" {
		return
	}
	ws.dirs.rebuildRows(ws.root, ws.changes)
	bumpSig(&ws.dirs.rev)
	targets := ws.dirReloadTargets(ws.root)
	if ws.dirs.loading[ws.root] {
		// 根读取在途：根由在途读取落地，其余已展开缓存目录仍要刷新
		var refresh []string
		for _, abs := range targets {
			if abs != ws.root {
				refresh = append(refresh, abs)
			}
		}
		ws.reloadDirs(refresh)
		return
	}
	if _, cached := ws.dirs.cache[ws.root]; cached {
		ws.reloadDirs(targets)
		return
	}
	ws.loadDir(ws.root)
}

// dirReloadTargets 是一轮目录重读的统一目标集：根 + 已展开且有缓存的目录；
// watch/poll 与切回文件视图的刷新共用。
func (ws *workspace) dirReloadTargets(root string) []string {
	targets := []string{root}
	for abs, on := range ws.dirs.expanded {
		if !on || abs == root {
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
	// 文件行的暂存入口按「工作区侧优先」取改动，与 openFile 的改动分流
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

	var build func(abs string, depth int) []*sideRow
	build = func(abs string, depth int) []*sideRow {
		entries := d.cache[abs]
		nodes := make([]*sideRow, 0, len(entries))
		for _, e := range entries {
			row := &sideRow{id: e.abs, label: e.name, abs: e.abs, depth: depth}
			if e.folder {
				row.branch = true
				if a, ok := agg[e.abs]; ok {
					row.rank, row.count = a.rank, a.count
				}
				row.kids = build(e.abs, depth+1)
				if row.kids == nil {
					// 空目录/尚未读取的目录必须给非 nil 切片：TreeBase 据此保留展开箭头
					row.kids = []*sideRow{}
				}
			} else {
				if a, ok := agg[e.abs]; ok {
					row.rank = a.rank
				}
				row.change = byAbs[e.abs]
			}
			nodes = append(nodes, row)
		}
		return nodes
	}
	d.treeRoots = build(root, 0)
	if d.treeRoots == nil {
		d.treeRoots = []*sideRow{}
	}
	d.rows = nil
	var walk func(nodes []*sideRow)
	walk = func(nodes []*sideRow) {
		for _, n := range nodes {
			row := *n
			row.kids = nil
			if row.branch {
				row.open = d.expanded[row.id] && d.cache[row.id] != nil
			}
			d.rows = append(d.rows, row)
			if row.branch && row.open {
				walk(n.kids)
			}
		}
	}
	walk(d.treeRoots)
	d.rowsSig.Set(slices.Clone(d.rows))
	if d.expandedSet == nil {
		d.expandedSet = ui.NewSet[string]()
	}
	keys := make([]string, 0, len(d.expanded))
	for abs, on := range d.expanded {
		if on {
			keys = append(keys, abs)
		}
	}
	d.expandedSet.Replace(keys...)
	if d.treeRootsSig == nil {
		d.treeRootsSig = ui.NewSignalFunc([]*sideRow(nil), nil)
	}
	d.treeRootsSig.Set(slices.Clone(d.treeRoots))
}

// syncDirExpanded 把 TreeBase 用户开合同步回 expanded 镜像；新展开的目录
// 触发懒加载，行模型重建后 TreeBase 的 roots 信号带出子项。
func (ws *workspace) syncDirExpanded() {
	d := &ws.dirs
	if d.expandedSet == nil {
		return
	}
	inSet := make(map[string]bool)
	for _, abs := range d.expandedSet.PeekKeys() {
		inSet[abs] = true
	}
	changed := false
	var toLoad []string
	for abs, on := range d.expanded {
		if on && !inSet[abs] {
			d.expanded[abs] = false
			changed = true
		}
	}
	for abs := range inSet {
		if !d.expanded[abs] {
			d.expanded[abs] = true
			toLoad = append(toLoad, abs)
			changed = true
		}
	}
	if changed {
		d.rebuildRows(ws.root, ws.changes)
		bumpSig(&d.rev)
		for _, abs := range toLoad {
			ws.loadDir(abs)
		}
	}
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
	if ws.conn.down() {
		return
	}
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
	gen := ws.transportGen
	loadAsync(ws, ws.rootTaskContext(), func(context.Context) []dirReload {
		out := make([]dirReload, 0, len(cached))
		for i, target := range cached {
			entries, err := readDirEntries(fs, target, readPaths[i])
			out = append(out, dirReload{target: target, entries: entries, err: err})
		}
		return out
	}, func(res []dirReload) {
		if ws.transportGen != gen {
			return // 读取属于旧连接（期间换根/重连落地）：结果作废
		}
		ws.applyReloadDirs(root, res)
	})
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
		if ws.dirs.locate.target != "" && r.target == ws.dirs.locate.parent {
			ws.dirs.locate.parentReloaded = true
		}
		if _, cached := ws.dirs.cache[r.target]; !cached {
			// 期间缓存被清（换根重置）：丢弃
			continue
		}
		dirID := applog.HashID(r.target)
		key := "dir:" + dirID
		if r.err != nil {
			noteFailure("poll", key, "dir.reload.fail", errKind(r.err), "dir_id", dirID)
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
