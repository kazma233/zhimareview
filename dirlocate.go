package main

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// dirLocate 是 diff 右键跳转文件列表的待定位状态：target 为目标 abs；
// parent 为直接父目录；parentReloaded 标记直接父目录在本次定位后已有一次
// 落地，用于确认目标确实不存在（已删/被过滤）而不是缓存过期。
type dirLocate struct {
	target         string
	parent         string
	parentReloaded bool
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
	ws.dirs.locate = dirLocate{}
}

// dirRowIndex 返回目标文件行在最新目录行集里的下标；不存在（或只有目录
// 分支行同名 id）返回 -1。
func (ws *workspace) dirRowIndex(target string) int {
	for i := range ws.dirs.rows {
		if r := ws.dirs.rows[i]; r.id == target && !r.branch {
			return i
		}
	}
	return -1
}

// settleDirLocate 清理不会出现目标的定位请求：目标不在根下、祖先目录读取
// 失败，或父目录在本轮刷新后仍无该文件（已删除/被目录过滤）；目标行已出现
// 则保留给文件视图滚动消费。父目录缓存尚未刷新时不动，避免把过期缓存当成
// 文件消失。
func (ws *workspace) settleDirLocate() {
	target := ws.dirs.locate.target
	if target == "" {
		return
	}
	chain, ok := dirFileChain(ws.root, target)
	if !ok {
		ws.clearDirLocate()
		return
	}
	// 祖先读取失败优先于旧缓存行：失败不覆盖缓存时旧行仍在，不能让它掩盖
	// 失败状态而不清理 pending。
	for _, dir := range chain {
		if ws.dirs.fail[dir] != "" {
			ws.clearDirLocate()
			return
		}
	}
	if ws.dirRowIndex(target) >= 0 {
		return
	}
	if !ws.dirs.locate.parentReloaded {
		return
	}
	parent := chain[len(chain)-1]
	if parent != ws.dirs.locate.parent {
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
	ws.dirs.locate = dirLocate{target: abs, parent: chain[len(chain)-1]}
	// 先展开祖先，再走统一激活入口：ensureDirView 会把已展开的缓存目录
	// 一并重读，避免隐藏期间缓存过期。
	for _, dir := range chain[1:] {
		ws.dirs.expanded[dir] = true
	}
	rootCached := ws.dirRefreshable(ws.root)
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
			if ws.dirRefreshable(dir) {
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

// consumeDirLocate 在文件视图挂载后消费待定位：需等本次定位触发的父目录
// 刷新落地（parentReloaded）才认旧缓存行，避免把过期缓存当成目标存在；
// 目标行存在时选中并滚到视区中部；行集变化后下标可能漂移，每次消费都从
// 最新 rows 查。
func (ws *workspace) consumeDirLocate(list *ui.TreeElement[*sideRow, string]) {
	if ws.dirs.locate.target == "" {
		return
	}
	ws.settleDirLocate()
	target := ws.dirs.locate.target
	if target == "" || !list.Valid() || !ws.dirs.locate.parentReloaded {
		return
	}
	idx := ws.dirRowIndex(target)
	if idx < 0 {
		return
	}
	ws.dirs.list.sel.Set(target)
	list.ScrollTo(idx, s.Center)
	ws.clearDirLocate()
}
