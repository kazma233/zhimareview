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

// dirLoadResult 打包一次目录读取的条目与错误：失败不写缓存并记 fail
// （文件视图据它显示错误空态，而不是停在「加载中…」），自动刷新跳过失败层，
// 只有显式入口经 advanceDirChains(true) 重试一次。
type dirLoadResult struct {
	entries []fsEntry
	err     error
}

// loadDir 懒加载一个目录的直接子项；已有有效缓存或正在加载时不重复。
// 上次读取失败的目录即使有旧缓存也重试：失败不覆盖缓存，显式入口经
// advanceDirChains 重试后可恢复。fs 在发起时捕获：后台 goroutine 不读
// workspace 状态，连接切换不污染在途读取。
func (ws *workspace) loadDir(abs string) {
	if ws.conn.down() || ws.dirs.dirCacheValid(abs) || ws.dirs.loading[abs] {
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
		if abs == ws.root {
			ws.consumeRootAutoExpand()
		}
	}
	ws.dirs.rebuildRows(ws.root, ws.changes)
	bumpSig(&ws.dirs.rev)
	ws.settleDirLocate()
	ws.advanceDirChains(false)
}

// consumeRootAutoExpand 在根首次成功读取时按单链规则自动展开唯一子目录一
// 次；之后刷新/切回不再自动展开，用户收起后也不会自动恢复。只改展开态，
// 后续链加载由 advanceDirChains 负责。
func (ws *workspace) consumeRootAutoExpand() {
	d := &ws.dirs
	if !d.rootAutoPending {
		return
	}
	d.rootAutoPending = false
	if !d.flat {
		return
	}
	if top, ok := singleChildDir(d.cache[ws.root]); ok && !d.expanded[top.abs] {
		d.expanded[top.abs] = true
	}
}

// toggleDir 展开/收起目录；无缓存先触发懒加载（到货后重建行）。flat 模式
// 下展开链首会把整条单目录链一起展开，收起只隐藏整链。
func (ws *workspace) toggleDir(abs string) {
	d := &ws.dirs
	if d.expanded[abs] {
		d.expanded[abs] = false
		d.rebuildRows(ws.root, ws.changes)
		bumpSig(&d.rev)
		return
	}
	d.expanded[abs] = true
	d.rebuildRows(ws.root, ws.changes)
	bumpSig(&d.rev)
	ws.advanceDirChains(true)
}

// dirPane 是文件列表视图与文件查看的状态。目录缓存/展开态/行派生由
// dirmode.go 的 loadDir/applyDir/toggleDir/syncDirExpanded/advanceDirChains/
// rebuildRows 与 dirlocate.go 的定位入口维护，文件态由 openFile/applyFile
// 维护，选区由渲染帧经 selList 写入（selList 经 newSelList 构造，坑 11 的
// -1 起步由 selList 承载）。目录数据仍归本分区统一维护，视图只决定是否
// 挂载与读取。
type dirPane struct {
	rev        *ui.Signal[int]
	rootLoaded string
	cache      map[string][]fsEntry
	loading    map[string]bool
	fail       map[string]string // abs → 最近一次读取错误；成功读取即删除
	expanded   map[string]bool
	// flat 是单目录链压缩模式（默认 true）：展开中的目录若可见条目恰好只有
	// 一个目录且没有文件，并入同一行并沿链继续加载；关闭时逐级分行展开。
	flat    bool
	flatSig *ui.Signal[bool]
	// rootAutoPending 标记根首读的单链自动展开还没消费：只在第一次成功
	// 读到根条目时评估一次，之后刷新/切回不再自动展开。
	rootAutoPending bool
	// advancing/advanceAgain 防止 headless 同步 loadDir 落地时重入推进循环。
	advancing    bool
	advanceAgain bool
	rows         []sideRow
	rowsSig      *ui.Signal[[]sideRow]
	list         selList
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
func (d *dirPane) dirCacheValid(abs string) bool {
	_, cached := d.cache[abs]
	return cached && d.fail[abs] == ""
}

// dirRefreshable 报告目录有可复用的成功缓存且没有在途读取，可以发起重读。
func (d *dirPane) dirRefreshable(abs string) bool {
	return d.dirCacheValid(abs) && !d.loading[abs]
}

// resetDirState 在新根上清空目录缓存/展开态并重建空行（可复用数据统一重置，
// 根层读取由 ensureDirView/扫描按视图激活态决定是否发起）。
func (ws *workspace) resetDirState(root string) {
	ws.dirs.cache = map[string][]fsEntry{}
	ws.dirs.loading = map[string]bool{}
	ws.dirs.fail = map[string]string{}
	ws.dirs.expanded = map[string]bool{}
	ws.dirs.rootAutoPending = true
	ws.dirs.advancing = false
	ws.dirs.advanceAgain = false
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
		ws.advanceDirChains(true)
		return
	}
	if _, cached := ws.dirs.cache[ws.root]; cached {
		ws.reloadDirs(targets)
		ws.advanceDirChains(true)
		return
	}
	ws.loadDir(ws.root)
	ws.advanceDirChains(true)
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

// dirChainStep 是压缩链上的一级目录：abs 是绝对路径，name 是相对上一级的
// 显示名（段间用 / 拼成行标签）。
type dirChainStep struct {
	abs  string
	name string
}

// dirChain 是从链首起沿缓存合并出的单目录链；flat 关闭时链只有自身。steps
// 按从外到内排列：首项是链首，末项是最后一个已纳入的目录（其缓存可能尚未
// 读取）。
type dirChain struct {
	steps []dirChainStep
}

func (c dirChain) top() string { return c.steps[0].abs }
func (c dirChain) end() string { return c.steps[len(c.steps)-1].abs }
func (c dirChain) label() string {
	names := make([]string, len(c.steps))
	for i, s := range c.steps {
		names[i] = s.name
	}
	return strings.Join(names, "/")
}

// singleChildDir 报告一层条目是否恰好只有一个目录且没有文件；根单链自动
// 展开与 dirChain 共用同一口径。
func singleChildDir(entries []fsEntry) (fsEntry, bool) {
	if len(entries) != 1 || !entries[0].folder {
		return fsEntry{}, false
	}
	return entries[0], true
}

// dirChainFrom 从 top 起沿已缓存的单目录层延伸：当前层恰好只有一个目录且
// 没有文件时并入同一行，直到空目录、文件、多条目、未缓存层或读取失败。
// 未缓存层本身仍纳入链末端（上层已确认它是唯一目录），由推进逻辑负责加载；
// 失败层的旧缓存不再用于继续压缩或推进。
func (d *dirPane) dirChainFrom(top, name string) dirChain {
	c := dirChain{steps: []dirChainStep{{abs: top, name: name}}}
	if !d.flat {
		return c
	}
	for d.dirCacheValid(c.end()) {
		next, ok := singleChildDir(d.cache[c.end()])
		if !ok || next.abs == c.end() {
			return c
		}
		c.steps = append(c.steps, dirChainStep{abs: next.abs, name: next.name})
	}
	return c
}

// setDirFlat 切换单目录链压缩模式：重建行派生并让展开中的链继续按需加载。
func (ws *workspace) setDirFlat(on bool) {
	if ws.dirs.flat == on {
		return
	}
	ws.dirs.flat = on
	if ws.dirs.flatSig.Peek() != on {
		ws.dirs.flatSig.Set(on)
	}
	ws.dirs.rebuildRows(ws.root, ws.changes)
	bumpSig(&ws.dirs.rev)
	ws.advanceDirChains(true)
}

// advanceDirChains 让展开中的目录链按单目录规则继续：打开的行沿缓存延伸，
// 中间目录补记展开态，下一层未缓存则懒加载。入口（applyDir/applyReloadDirs/
// ensureDirView/toggleDir/syncDirExpanded/locate/flat 切换）统一走这里；隐藏
// 视图、断线、失败目录都会停住，不形成自动重试风暴。retryFailed 只由显式
// 入口传 true，且在一次推进里对每个失败层最多重试一次。
func (ws *workspace) advanceDirChains(retryFailed bool) {
	d := &ws.dirs
	if d.advancing {
		d.advanceAgain = true
		return
	}
	d.advancing = true
	defer func() { d.advancing = false }()
	for {
		d.advanceAgain = false
		if !ws.dirViewVisible() || ws.conn.down() {
			return
		}
		changed := false
		var toLoad []string
		seen := map[string]bool{}
		addLoad := func(abs string) {
			if abs == "" || seen[abs] || d.loading[abs] || d.dirCacheValid(abs) {
				return
			}
			if d.fail[abs] != "" && !retryFailed {
				return
			}
			seen[abs] = true
			toLoad = append(toLoad, abs)
		}
		if d.fail[ws.root] != "" {
			addLoad(ws.root)
		}
		var walk func(parent string)
		walk = func(parent string) {
			if d.fail[parent] != "" {
				return
			}
			for _, e := range d.cache[parent] {
				if !e.folder || !d.expanded[e.abs] {
					continue
				}
				c := d.dirChainFrom(e.abs, e.name)
				// 链打开时中间目录也记展开：刷新目标、定位与切回逐级模式都
				// 依赖这份状态。
				for _, step := range c.steps {
					if !d.expanded[step.abs] {
						d.expanded[step.abs] = true
						changed = true
					}
				}
				if !d.dirCacheValid(c.end()) {
					addLoad(c.end())
					continue
				}
				walk(c.end())
			}
		}
		walk(ws.root)
		if changed {
			d.rebuildRows(ws.root, ws.changes)
			bumpSig(&d.rev)
		}
		if len(toLoad) == 0 {
			if !d.advanceAgain {
				return
			}
			continue
		}
		for _, abs := range toLoad {
			ws.loadDir(abs)
		}
		// 重试失败层只在本次显式入口生效一次：headless 同步失败会重入
		// 推进循环，后续轮次不得再次自动重试形成风暴。
		retryFailed = false
		if !d.advanceAgain {
			return
		}
	}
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
		if d.fail[abs] != "" {
			// 失败层的旧缓存不继续派生行/压缩链，等显式重试恢复
			return nil
		}
		entries := d.cache[abs]
		nodes := make([]*sideRow, 0, len(entries))
		for _, e := range entries {
			row := &sideRow{id: e.abs, label: e.name, abs: e.abs, depth: depth}
			if e.folder {
				c := d.dirChainFrom(e.abs, e.name)
				// 行身份用链首保持展开/选中稳定；菜单目标用链末端与可见路径一致
				row.id = c.top()
				row.label = c.label()
				row.abs = c.end()
				row.branch = true
				if a, ok := agg[c.end()]; ok {
					row.rank, row.count = a.rank, a.count
				}
				row.kids = build(c.end(), depth+1)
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
	for abs, on := range d.expanded {
		if on && !inSet[abs] {
			d.expanded[abs] = false
			changed = true
		}
	}
	for abs := range inSet {
		if !d.expanded[abs] {
			d.expanded[abs] = true
			changed = true
		}
	}
	if changed {
		d.rebuildRows(ws.root, ws.changes)
		bumpSig(&d.rev)
		ws.advanceDirChains(true)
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
		// 失败层只走显式重试（ensureDirView/toggle/locate/flat 切换的
		// advanceDirChains(true)），自动 watch/poll 不反复重读。
		if ws.dirs.dirCacheValid(target) {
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
	ws.advanceDirChains(false)
}
