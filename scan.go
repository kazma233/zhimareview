package main

import (
	"context"
	"slices"
	"strings"
	"time"

	"zhimareview/internal/applog"
	"zhimareview/internal/git"
)

// rescan 扫描根目录下的仓库并采集改动，完成后应用结果。
// 期间换目录或回到选择态时结果作废（applyScanState 守卫）。
func (ws *workspace) rescan(dir string) {
	ws.rescanWith(dir, nil)
}

// rescanWith 是 rescan 的带完成回调版本：扫描结果应用之后（即使被守卫
// 丢弃）在主线程执行 done，供调用方在 applyScanState 清空错误条之后再
// 落自己的错误信息。
func (ws *workspace) rescanWith(dir string, done func()) {
	if dir == "" {
		return
	}
	ws.setScanning(true)
	ws.scanSeq++
	seq := ws.scanSeq
	// 全量扫描拥有模型写入权：新重扫直接取消在途增量采集并复位其标记，
	// 采集到的变化已由本轮全量扫描覆盖；扫描期间的新提示走 queueCollect。
	ws.collectSlot.cancel()
	ws.collectInFlight = false
	ctx := ws.scanSlot.next(ws.rootTaskContext())
	if len(ws.repos) == 0 {
		// 空态文案要立刻从「没有仓库」切到扫描占位。
		bumpSig(&ws.projects.structureRev)
	}
	// 扫描可由对话框回调触发（不在渲染帧内），置旗标后主动请求重绘
	ws.app.invalidate()
	loadAsync(ws, ctx, func(ctx context.Context) scanResult { return loadScanContext(ctx, dir) }, func(r scanResult) {
		// 仓库发现失败（远程连接失活）：本轮什么都没读到，保留上一版模型
		// ——失败不等于「根下没有仓库」。按根走失败冷却日志，恢复不再误记。
		if r.findErr != nil {
			ws.applyScanFindFailure(seq, dir, r.findErr)
			if done != nil {
				done()
			}
			return
		}
		// 读取失败的仓库沿用上一版条目：失败不等于改动消失
		ws.applyScanStateSeq(seq, dir, r.found, carriedChanges(ws.changes, r.found, r.changes, r.failed), r.failed)
		if done != nil {
			done()
		}
	})
}

// scanResult 是 rescan 管线的加载结果（仓库集合 + 全量改动 + 采集失败的
// 仓库：路径 → 错误）。findErr 非空表示整轮仓库发现失败（远程连接失活
// 的 find 失败/无连接）：发现失败与「根下没有仓库」是两个事实，落地段
// 据此保留上一版模型。
type scanResult struct {
	found   []git.Repo
	changes []git.Change
	failed  map[string]error
	findErr error
}

// loadScanContext 执行一轮可取消的扫描加载（后台段）。
func loadScanContext(ctx context.Context, dir string) scanResult {
	found, findErr := git.FindReposCheckedContext(ctx, dir)
	if findErr != nil || ctx.Err() != nil {
		if findErr == nil {
			findErr = ctx.Err()
		}
		return scanResult{found: found, findErr: findErr}
	}
	r := git.CollectChangesCheckedContext(ctx, found)
	return scanResult{found: found, changes: r.Changes, failed: r.Failed}
}

// scanRootKey 是「整轮仓库发现失败」的失败状态 key：按根区分，不同根/
// 不同 tab 的成功扫描不会误清别的根的失败态，也不会共享冷却窗口。
func scanRootKey(root string) string { return "scan:root:" + applog.HashID(root) }

// applyScanFindFailure 落地一轮发现失败的扫描：结束扫描态、保留模型，
// 按根 key 记失败冷却日志（连接恢复后记 recover）。
func (ws *workspace) applyScanFindFailure(seq uint64, dir string, findErr error) {
	if seq != ws.scanSeq || ws.root != dir || ws.mode != "work" {
		return
	}
	ws.setScanning(false)
	noteFailure("scan", scanRootKey(ws.root), "scan.root_fail", errKind(findErr), "root_id", applog.HashID(ws.root))
	bumpSig(&ws.tree.rev)
	bumpSig(&ws.projects.rev)
}

// carriedChanges 合并一次扫描结果：读取失败的仓库沿用上一版模型里的
// 条目——失败不等于没有改动。按 found 的仓库顺序输出；失败仓库已不在
// 扫描结果里（目录删除）时旧条目一并丢弃。
func carriedChanges(previous []git.Change, found []git.Repo, fresh []git.Change, failed map[string]error) []git.Change {
	if len(failed) == 0 {
		return fresh
	}
	byRepo := make(map[string][]git.Change, len(found))
	for _, c := range fresh {
		byRepo[c.RepoPath] = append(byRepo[c.RepoPath], c)
	}
	for _, c := range previous {
		if _, bad := failed[c.RepoPath]; bad {
			byRepo[c.RepoPath] = append(byRepo[c.RepoPath], c)
		}
	}
	out := make([]git.Change, 0, len(fresh)+len(previous))
	for _, r := range found {
		out = append(out, byRepo[r.Path]...)
	}
	return out
}

// applyScanState 应用扫描结果；root 已变或已回选择态时丢弃。仓库与改动都
// 和当前一致（例行重扫没扫出新东西）时只清过程状态，不动数据与派生——
// 重读-比对-落地，改动树/目录行的整表重建对用户是纯闪烁。
func (ws *workspace) applyScanState(dir string, found []git.Repo, changes []git.Change) {
	ws.applyScanStateSeq(ws.scanSeq, dir, found, changes, nil)
}

// applyScanStateSeq 是带扫描世代的落地入口：同一根目录可能有手动刷新、
// 焦点刷新与 watch 兜底三轮在途，旧轮次的结果不能覆盖新轮次；测试直接
// 调 applyScanState 时用当前世代，等价于同步扫描。
func (ws *workspace) applyScanStateSeq(seq uint64, dir string, found []git.Repo, changes []git.Change, failed map[string]error) {
	if seq != ws.scanSeq || ws.root != dir || ws.mode != "work" {
		return
	}
	// 本轮发现成功：清掉上一轮「发现失败」的根级失败态（恢复记 recover）。
	recoverFailure("scan", scanRootKey(dir), "scan.root_recover", "root_id", applog.HashID(dir))
	ws.logRepoFailures(failed)
	changed := !slices.Equal(ws.repos, found) || !slices.Equal(ws.changes, changes)
	if changed {
		ws.repos = found
		ws.changes = changes
		// 仓库集合/改动变了：分支状态可能过期，交给右栏渲染帧补读
		ws.projects.statusStale = true
	}
	ws.setScanning(false)
	ws.clearErr()
	// 根目录变化时目录模式状态重置（行一并清空）；默认 diff 视图不读目录，
	// 文件视图激活时根层随扫描就位，loadDir 对缓存命中是 no-op。
	if ws.root != ws.dirs.rootLoaded {
		ws.resetDirState(ws.root)
	}
	if ws.dirViewVisible() {
		ws.loadDir(ws.root)
	}
	// 默认仓库落在第一个有改动的仓库，其次第一个仓库；当前仓库消失时
	// 自动切到默认仓库。历史归旧仓库了，无论是否正显示历史页都先失效，
	// 在历史页则立即重载，否则下次进入按需加载
	if ws.activeRepo == "" || repoAt(ws.repos, ws.activeRepo) == nil {
		old := ws.activeRepo
		next := firstRepoWithChanges(found, changes)
		ws.setActiveRepo(next)
		if old != next {
			if ws.mainTab == 1 && next != "" {
				ws.projects.reveal = true
				bumpSig(&ws.projects.structureRev)
			}
			ws.ensureHistoryLoaded()
		}
	}
	if changed {
		ws.applyChangedModel()
	} else {
		// 扫描结束但模型没变：计数不变，项目与 diff 头行仍要各自 bump
		// 以退出扫描占位。
		bumpSig(&ws.tree.rev)
		bumpSig(&ws.projects.rev)
	}
	// 卡片列表按结构信号重建：空态文案随 scanning 变，reveal 需要重跑滚入。
	if len(ws.repos) == 0 || ws.projects.reveal {
		bumpSig(&ws.projects.structureRev)
	}
	// 扫描期间到达的 watch 提示排在扫描之后补采：全量快照可能早于这些
	// 事件，不补会把刚发生的改动留到下一轮。
	ws.flushCollectPending(dir)
}

// applyChangedModel 是改动模型变更后的统一收尾：先重建派生（reconcile
// 的目录入口回落要按新索引判断文件还有没有改动），再让打开中的 diff
// 跟随模型，最后重建侧栏行。扫描与 watch 合并两条写入路径共用。目录行
// 聚合依赖共享 changes，保持统一重建（视图未挂载时只更新数据不渲染）。
func (ws *workspace) applyChangedModel() {
	ws.rebuildDerived()
	ws.reconcileOpenDiff()
	ws.dirs.rebuildRows(ws.root, ws.changes)
	bumpSig(&ws.tree.rev)
	bumpSig(&ws.dirs.rev)
	bumpSig(&ws.projects.rev)
}

// rebuildDerived 重建派生数据：模型索引（changeByAbs）与各视图的派生
// （改动树/列表布局 tree、右栏项目卡统计 projects）。数据（repos/changes/
// activeRepo）归模型，派生归分区，本函数只做编排——从模型取数喂给各纯输入
// 派生函数。
func (ws *workspace) rebuildDerived() {
	ws.changeByAbs = buildChangeByAbs(ws.changes)
	ws.tree.rebuild(ws.root, ws.repos, ws.changes)
	ws.projects.rebuild(ws)
	bumpSig(&ws.tree.rev)
	bumpSig(&ws.projects.rev)
}

// buildChangeByAbs 建文件改动索引（abs = RepoPath/Path → 改动）。同文件
// 多分区（如暂存后又修改）只留一份：工作区侧优先（unstaged > staged >
// 其他）——带改动文件分流（diff）先看工作区状态。指针指向 changes 切片元素，
// 索引随每次 changes 更新整体重建，指针不跨更新存活。
func buildChangeByAbs(changes []git.Change) map[string]*git.Change {
	sectionRank := func(section string) int {
		switch section {
		case "unstaged":
			return 3
		case "staged":
			return 2
		default:
			return 1
		}
	}
	idx := make(map[string]*git.Change, len(changes))
	for i := range changes {
		c := &changes[i]
		abs := changeAbs(*c)
		if best, ok := idx[abs]; ok && sectionRank(c.Section) <= sectionRank(best.Section) {
			continue
		}
		idx[abs] = c
	}
	return idx
}

// changeAbs 是改动的文件绝对路径语法（RepoPath/Path，应用内统一 / 分隔）。
func changeAbs(c git.Change) string {
	return c.RepoPath + "/" + c.Path
}

// repoAt 返回 path 对应的仓库（分区派生是纯输入，经参数拿模型）。
func repoAt(repos []git.Repo, path string) *git.Repo {
	for i := range repos {
		if repos[i].Path == path {
			return &repos[i]
		}
	}
	return nil
}

// repoDisplayName 的契约：根仓库（rel 为空）用名字，其余用 rel。
func repoDisplayName(repo *git.Repo) string {
	if repo == nil {
		return ""
	}
	if repo.Rel == "" {
		return repo.Name
	}
	return repo.Rel
}

// firstRepoWithChanges 挑第一个有改动的仓库，其次第一个仓库。
func firstRepoWithChanges(found []git.Repo, changes []git.Change) string {
	changed := map[string]bool{}
	for _, c := range changes {
		changed[c.RepoPath] = true
	}
	for _, repo := range found {
		if changed[repo.Path] {
			return repo.Path
		}
	}
	if len(found) > 0 {
		return found[0].Path
	}
	return ""
}

// refresh 是顶栏刷新按钮：重扫当前根目录，并让提交历史失效（在历史页
// 立即重读，不在则等进入页面再加载）；同时重读分支状态并清空已结束的
// 远程操作失败记录（项目名右侧错误图标消失）。在途远程操作不取消。
// 断线态下刷新的语义是重新拉取 = 先重连（用户决策）：读取的前提是连接。
func (ws *workspace) refresh() {
	if ws.scanning {
		return
	}
	if ws.conn.down() {
		ws.reconnectManually()
		return
	}
	ws.projects.clearResults()
	ws.refreshModel()
}

// refreshModel 是扫描/历史/分支状态的统一重读（手动刷新与焦点刷新共用）。
// 同一轮扫描在途时不叠加新轮次：旧轮次可能刚扫完模型，叠一轮只会让刷新
// 按钮的转圈拖到更晚才消失。
func (ws *workspace) refreshModel() {
	if ws.scanning {
		return
	}
	ws.rescan(ws.root)
	ws.reloadCommits()
	ws.loadRepoStatuses()
}

// refreshThrottle 是「切 tab / 窗口获得焦点」重扫的节流间隔：这两个动作
// 常连着发生（切回应用就切 tab），不节流会连着跑两遍 git status。
const refreshThrottle = 2 * time.Second

// refreshOnDemand 是切 tab / 窗口获得焦点触发的重扫。外部 git 操作
// （commit / add / stash / branch / tag）只改 .git 内部状态——被监听的
// 路径（.git 被 SkipDir 排除）一个字节都没动，watch 收不到事件，界面
// 不会自己更新。这类操作多在应用之外发生（终端 / IDE），用户切回来时
// 刷新一次即可对上。焦点刷新不清空远程操作结果（只有手动刷新清）。
func (ws *workspace) refreshOnDemand() {
	if ws.mode != "work" || ws.root == "" {
		return
	}
	if ws.scanning {
		return
	}
	// 断线态（重连中/已断开）：自动刷新静默跳过，读取失败由断线态呈现，
	// 不逐次弹「读取提交历史失败」——切 tab/窗口聚焦的频率足以刷屏。
	if ws.conn.down() {
		return
	}
	now := ws.nowTime()
	if now.Sub(ws.lastRefresh) < refreshThrottle {
		return
	}
	ws.lastRefresh = now
	ws.refreshModel()
}

// changeForAbs 找文件对应的改动（abs = RepoPath/Path）；无改动返回 nil
// （走只读查看）。查表：多分区的取舍（工作区侧优先）在索引构建时定死，
// 索引随扫描/合并经 rebuildDerived 重建（buildChangeByAbs）。
func (ws *workspace) changeForAbs(abs string) *git.Change {
	return ws.changeByAbs[abs]
}

// repoForAbs 找覆盖 abs 的最深仓库。
func (ws *workspace) repoForAbs(abs string) string {
	best := ""
	for _, r := range ws.repos {
		if abs == r.Path || strings.HasPrefix(abs, r.Path+"/") {
			if len(r.Path) > len(best) {
				best = r.Path
			}
		}
	}
	return best
}

// switchActiveRepo 切换当前仓库：重置历史与选中。卡片点击与打开文件都会
// 走到；分支状态由右栏独立维护，不随历史失效清空。
func (ws *workspace) switchActiveRepo(path string) {
	if path == "" || path == ws.activeRepo {
		return
	}
	ws.setActiveRepo(path)
	// 历史页切项目：把对应卡片滚入可视区
	ws.projects.reveal = ws.mainTab == 1
	// 卡片高亮跟随 activeRepo；项目区按信号刷新，不重建整个工作区
	bumpSig(&ws.projects.rev)
	if ws.projects.reveal {
		bumpSig(&ws.projects.structureRev)
	}
	ws.setActiveRepo(path)
	ws.ensureHistoryLoaded()
}
