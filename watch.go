package main

import (
	"context"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"zhimareview/internal/git"
)

// watchIgnorePath 监听排除判定：按路径的任意段套用 git.SkipDir 口径。
// 嵌套仓库的 .git（repo/.git 之类）不在首段，漏排会让 git status 写 index
// 触发新 hint，形成「采集 → 写 index → hint → 再采集」的无限回环（持续闪烁）；
// .idea 等编辑器高频写入的隐藏目录同理不监听，与仓库扫描共用同一份规则。
func watchIgnorePath(path string, _ bool) bool {
	for _, seg := range strings.Split(path, "/") {
		if git.SkipDir(seg) {
			return true
		}
	}
	return false
}

// watchSched 内聚 watch 事件批的两条时间规则：事件合批与「.」全量提示的
// 1 秒限流。时间由驱动注入（flush 的 now）：真实循环用系统时钟，测试手动
// 拨钟——限流窗口与合批顺序无需实时等待即可断言。
type watchSched struct {
	pending       []string
	lastFullFlush time.Time
}

// push 把一批事件路径并入待处理队列。
func (s *watchSched) push(paths []string) {
	s.pending = append(s.pending, paths...)
}

// flush 取出待处理批；无批返回 false。「.」全量提示限流：处理（打开内容
// 重载 + 目录列表重读）落在每一批上，系统缓冲抖动时会连续到达，1 秒内只
// 放行一次，限流丢弃整批；普通批不受限流。lastFullFlush 只随放行的
// 「.」批更新——普通批放行不续延限流窗口。
func (s *watchSched) flush(now time.Time) ([]string, bool) {
	if len(s.pending) == 0 {
		return nil, false
	}
	paths := s.pending
	s.pending = nil
	if pathsContainAll(paths) {
		if now.Sub(s.lastFullFlush) < time.Second {
			return nil, false
		}
		s.lastFullFlush = now
	}
	return paths, true
}

// startWatch 启动根目录递归监听与仓库结构兜底；换目录或窗口关闭时停止。
//
// HintsOnly 让 Windows/macOS 用单个树句柄监听（无 per-entry 快照），避开
// 非 HintsOnly 模式 8192 条目的 ErrWatchLimit——大根目录必踩。代价是事件
// 粗化为目录级 hint（"." 表示全量），而本应用的刷新本就是「提示后重读」
// 模型（收到事件重新采集 status），粗粒度无损。
// 事件批已由 WatchFiles 的 Debounce/MaxDelay 合并（50ms/500ms 上限），
// 经 300ms tick 合批上报，避免每批 hint 立刻触发一次帧重建。
func (ws *workspace) startWatch() {
	ws.stopWatch()
	root := ws.root
	if root == "" {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	ws.watchCancel = cancel

	go func() {
		w, err := mygo.WatchFiles(ctx, root, mygo.FileWatchOptions{
			Recursive: true,
			HintsOnly: true,
			Ignore:    watchIgnorePath,
		})
		if err != nil {
			if ws.post != nil {
				ws.post(func() { ws.watchErr(err) })
			}
			return
		}
		defer w.Close()

		// Next 阻塞拉取进 channel，主循环按 300ms 节流合并上报——
		// 直通会让每批 hint 立刻触发一次帧重建，系统抖动时界面持续闪烁。
		eventsCh := make(chan []mygo.FileEvent, 64)
		go func() {
			for {
				events, err := w.Next(ctx)
				if err != nil {
					close(eventsCh)
					return
				}
				select {
				case eventsCh <- events:
				case <-ctx.Done():
					return
				}
			}
		}()

		var sched watchSched
		ticker := time.NewTicker(300 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case events, ok := <-eventsCh:
				if !ok {
					return
				}
				sched.push(watchEventPaths(events))
			case <-ticker.C:
				paths, ok := sched.flush(time.Now())
				if !ok || ws.post == nil {
					continue
				}
				ws.post(func() { ws.handleFsEvents(root, paths) })
			case <-ctx.Done():
				return
			}
		}
	}()

	// 仓库增删没有可靠的单事件，保留低频兜底扫描（15s）
	go func() {
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		root := ws.root
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				// 根目录已被外部删除：仓库集合不可能再有变化，兜底扫描失去
				// 对象，停表空转。root 在 startWatch 后不可变（换目录经
				// chooseDir 重走 startWatch），与上面的监听 goroutine 同源。
				if _, err := os.Stat(root); err != nil {
					return
				}
				// watch 只服务本地根（远程走轮询）；本地发现逐目录吞错，
				// 不会整轮失败，失败语义只属于远程路径的 FindReposChecked。
				found := git.FindRepos(root)
				if ws.post == nil {
					continue
				}
				ws.post(func() {
					if ws.structureChanged(found) {
						ws.rescan(ws.root)
					}
					// 根目录外（../ 等）的 Markdown 图片收不到本根 watch 提示，
					// 借兜底扫描做全量 stat 刷新，与远程轮询同口径
					ws.refreshMDImages(nil)
				})
			}
		}
	}()
}

// stopWatch 停止监听、兜底轮询与远程轮询。
func (ws *workspace) stopWatch() {
	if ws.watchCancel != nil {
		ws.watchCancel()
		ws.watchCancel = nil
	}
	ws.stopPoll()
}

// watchEventPaths 归一化事件路径（相对 root，/ 分隔）。"." 是系统丢失变更后的
// 全量提示，保留并交由 hitHint 展开为全命中；worktree 的 .git 文件变化兜底过滤。
func watchEventPaths(events []mygo.FileEvent) []string {
	out := make([]string, 0, len(events))
	for _, e := range events {
		p := strings.ReplaceAll(e.Path, "\\", "/")
		if p == "" {
			continue
		}
		if p != "." &&
			(p == ".git" || strings.HasPrefix(p, ".git/") ||
				strings.HasSuffix(p, "/.git") || strings.Contains(p, "/.git/")) {
			continue
		}
		out = append(out, p)
	}
	return out
}

// hitHint 判断事件提示与路径是否落在同一子树（双向）：hint 为 "." 表示
// 整个根目录变化（全命中）；否则按 root 解析成绝对路径后，hint 覆盖 abs
// （事件粗于目标：目录 hint 命中其下的打开文件/已加载目录）或 abs 覆盖
// hint（事件细于目标：文件事件命中其所在目录与所在仓库）任一方向即命中。
// HintsOnly 模式的事件是目录级提示，不精确到文件。
func hitHint(root, hint, abs string) bool {
	if hint == "." || hint == "" {
		return true
	}
	full := root + "/" + hint
	return abs == full ||
		strings.HasPrefix(abs, full+"/") ||
		strings.HasPrefix(full, abs+"/")
}

// pathsContainAll 是否包含 "."（系统丢失变更后的全量提示）。
func pathsContainAll(paths []string) bool {
	for _, p := range paths {
		if p == "." {
			return true
		}
	}
	return false
}

// hintHitAny 报告提示批 paths 里是否存在命中 abs 的提示（hitHint 双向
// 匹配，覆盖「事件粗于/细于目标」两个方向）。includeFull=false 跳过 "."
// 全量提示：采集口径专用——它无法归属到具体仓库（见 handleFsEvents）；
// diff/文件/目录重读需要它（读-only 无回环）。
func hintHitAny(root string, paths []string, abs string, includeFull bool) bool {
	for _, p := range paths {
		if p == "." && !includeFull {
			continue
		}
		if hitHint(root, p, abs) {
			return true
		}
	}
	return false
}

// handleFsEvents 按事件提示刷新对应内容（主线程调用）。
func (ws *workspace) handleFsEvents(root string, paths []string) {
	if ws.mode != "work" || ws.root != root {
		return
	}
	// 打开中的 diff 或文件内容变化 → 重读（提示是目录级，是否真的变化由
	// 重读结果判定，内容相同不动已打开的会话）
	if ws.diffv.open != nil && hintHitAny(root, paths, ws.diffv.target(), true) {
		ws.reloadDiff()
	}
	if ws.dirs.file != nil && hintHitAny(root, paths, ws.dirs.file.abs, true) {
		ws.reloadOpenFile()
	}
	// 当前预览已加载过的图片变化（本地 watch 提示按 hint 过滤；Markdown
	// 内容没变时框架缓存会一直显示旧图，需清掉对应条目后重建）
	ws.refreshMDImages(paths)
	// 文件列表视图显示时才重读目录：隐藏期间跳过（可复用缓存保留），
	// 切回文件视图时由 ensureDirView 统一刷新根与已展开目录。
	if ws.dirViewVisible() {
		var affected []string
		for _, target := range ws.dirReloadTargets(root) {
			if hintHitAny(root, paths, target, true) {
				affected = append(affected, target)
			}
		}
		if len(affected) > 0 {
			ws.reloadDirs(affected)
		}
	}
	// 受影响仓库 → 后台重新采集（主线程不做 git 调用）。采集口径不含 "."
	// 全量提示：它无法归属到具体仓库，而根仓库 .git 的目录项变化（status
	// 刷新 index 改 .git 的 mtime）恰以 "." 提示到达，放行会让采集管线
	// 自己驱动自己（「采集 → 写 index → 提示 → 再采集」自激励回环，决策
	// 坑 6 的另一半）。归属缺口由两条既有路径补：仓库集合变化走 15s 兜底
	// 扫描，.git-only 变化按设计走焦点刷新（refreshOnDemand）。嵌套仓库的
	// 同类提示落在仓库目录路径上、与「根层直接新增文件」无法区分，只能靠
	// 读命令不写 .git 兜底（GIT_OPTIONAL_LOCKS=0）。
	var repos []git.Repo
	for _, r := range ws.repos {
		if hintHitAny(root, paths, r.Path, false) {
			repos = append(repos, r)
		}
	}
	if len(repos) == 0 {
		return
	}
	ws.collectChanges(repos, root)
}

// collectChanges 发起一轮 watch 增量采集（主线程调用）。采集没有天然的
// 「完成」信号，提示间隔短于采集耗时时新批会直接叠上来：并发轮次跑同一
// 批仓库的 git status，互相撞 index.lock，刷新全部失败后 index 缓存永远
// 建立不起来，每轮都走全量扫描的最贵路径。在途时不叠加新轮，受影响仓库
// 并入待采集合，落地后统一补采一轮。
func (ws *workspace) collectChanges(repos []git.Repo, root string) {
	// 全量扫描拥有模型写入权：采集排在扫描之后，避免旧采集结果覆盖新扫描。
	if ws.scanning || ws.collectInFlight {
		ws.queueCollect(repos)
		return
	}
	ws.collectInFlight = true
	ctx := ws.collectSlot.next(ws.rootTaskContext())
	loadAsync(ws, ctx, func(ctx context.Context) git.CollectChangesResult {
		return git.CollectChangesCheckedContext(ctx, repos)
	}, func(r git.CollectChangesResult) { ws.applyCollectChanges(root, repos, r) })
}

// queueCollect 把仓库路径并入待采集合；采集或扫描结束后统一补采。
func (ws *workspace) queueCollect(repos []git.Repo) {
	if ws.collectPending == nil {
		ws.collectPending = map[string]bool{}
	}
	for _, r := range repos {
		ws.collectPending[r.Path] = true
	}
}

// flushCollectPending 在扫描落地后补采扫描期间到达的 watch 提示。
func (ws *workspace) flushCollectPending(root string) {
	pending := ws.collectPending
	ws.collectPending = nil
	if len(pending) == 0 || ws.mode != "work" || ws.root != root {
		return
	}
	var repos []git.Repo
	for _, r := range ws.repos {
		if pending[r.Path] {
			repos = append(repos, r)
		}
	}
	if len(repos) > 0 {
		ws.collectChanges(repos, root)
	}
}

// applyCollectChanges 结算一轮采集。在途标记先无条件复位（结果是否作废
// 都不影响「采集已结束」），待采集合再按落定后的模型补采。
func (ws *workspace) applyCollectChanges(root string, repos []git.Repo, r git.CollectChangesResult) {
	ws.collectInFlight = false
	// 期间已切走（回选择态/换目录）时作废，旧根目录的待采也一并丢弃
	if ws.mode != "work" || ws.root != root {
		ws.collectPending = nil
		return
	}
	// 扫描在途：本次采集结果可能早于扫描快照，不能落进模型；把仓库
	// 记回待采，扫描落地后补采。
	if ws.scanning {
		ws.queueCollect(repos)
		return
	}
	ws.logRepoFailures(r.Failed)
	pending := ws.collectPending
	ws.collectPending = nil
	scoped := map[string]bool{}
	for _, repo := range repos {
		scoped[repo.Path] = true
	}
	// 读取失败的仓库沿用上一版条目：从受影响集合里摘掉，合并视为
	// 未变化——否则瞬态失败会被当成「这个仓库没有改动了」
	for path := range r.Failed {
		delete(scoped, path)
	}
	if ws.mergeChanges(r.Changes, scoped) {
		ws.applyChangedModel()
	}
	// 在途期间到达的提示合并成补采集：按当前模型取仓库（集合可能已变）
	if len(pending) > 0 {
		var more []git.Repo
		for _, repo := range ws.repos {
			if pending[repo.Path] {
				more = append(more, repo)
			}
		}
		if len(more) > 0 {
			ws.collectChanges(more, root)
		}
	}
}

// mergeChanges 用 fresh 替换受影响仓库的条目，其余仓库保持；返回是否有变
// 化。按「重读-比对-落地」：受影响仓库的改动段与当前一致（重读没读出新东
// 西）时整体跳过，调用方不必重建派生。比对只能按仓库分段做——合并会把
// scoped 段移到尾部，整表顺序必变，整表比对恒为不等。
func (ws *workspace) mergeChanges(fresh []git.Change, scoped map[string]bool) bool {
	old := map[string][]git.Change{}
	for _, c := range ws.changes {
		if scoped[c.RepoPath] {
			old[c.RepoPath] = append(old[c.RepoPath], c)
		}
	}
	freshByRepo := map[string][]git.Change{}
	for _, c := range fresh {
		freshByRepo[c.RepoPath] = append(freshByRepo[c.RepoPath], c)
	}
	unchanged := true
	for path := range scoped {
		if !slices.Equal(old[path], freshByRepo[path]) {
			unchanged = false
			break
		}
	}
	if unchanged {
		return false
	}
	out := make([]git.Change, 0, len(ws.changes)+len(fresh))
	for _, c := range ws.changes {
		if !scoped[c.RepoPath] {
			out = append(out, c)
		}
	}
	ws.changes = append(out, fresh...)
	return true
}

// structureChanged 对比仓库集合（rel 集合）是否变化。
func (ws *workspace) structureChanged(found []git.Repo) bool {
	if len(found) != len(ws.repos) {
		return true
	}
	old := map[string]bool{}
	for _, r := range ws.repos {
		old[r.Rel] = true
	}
	for _, r := range found {
		if !old[r.Rel] {
			return true
		}
	}
	return false
}

// pollTick 是远程工作区的一轮轮询刷新：本地 watch 的职责在远程由它
// 承担——打开的 diff/文件重读、文件列表视图激活时的已加载目录重读
// （内容没变不动）、仓库改动重采集。本地 handleFsEvents 把 "." 全量提示
// 排除在采集外是防「写 index → 事件 → 再采集」自激励回环，远程没有这条
// 反馈链，轮询采集就是它的目的。主线程调用。
func (ws *workspace) pollRefresh(root string) {
	if ws.mode != "work" || ws.root != root || ws.remote == nil {
		return
	}
	// 重连中/断线态：连接不可用，本轮不发起读取（每次调用都是注定失败的
	// 网络往返），等重连落地恢复轮询。
	if ws.conn.down() {
		return
	}
	logDebug("poll", "poll.tick", "远程轮询一轮")
	if ws.diffv.open != nil {
		ws.reloadDiff()
	}
	if ws.dirs.file != nil {
		ws.reloadOpenFile()
	}
	// 远程轮询没有提示路径：检查当前预览已加载过的全部图片是否变化
	ws.refreshMDImages(nil)
	if ws.dirViewVisible() {
		ws.reloadDirs(ws.dirReloadTargets(root))
	}
	if len(ws.repos) > 0 {
		ws.collectChanges(ws.repos, root)
	}
}

// startPoll 启动远程轮询（15s 一轮，与本地兜底扫描同量级）；换根/回
// 选择态/关窗口经 stopWatch 一并停。
func (ws *workspace) startPoll() {
	ws.stopPoll()
	root := ws.root
	if root == "" || ws.remote == nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	ws.pollCancel = cancel
	logInfo("poll", "poll.start", "开始远程轮询", "interval_ms", remotePollInterval.Milliseconds())
	go func() {
		ticker := time.NewTicker(remotePollInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if ws.post == nil {
					continue
				}
				ws.post(func() { ws.pollRefresh(root) })
			}
		}
	}()
}

// stopPoll 停轮询。
func (ws *workspace) stopPoll() {
	if ws.pollCancel != nil {
		ws.pollCancel()
		ws.pollCancel = nil
		logInfo("poll", "poll.stop", "停止远程轮询")
	}
}

// remotePollInterval 远程轮询节奏：与本地 15s 兜底扫描同量级，代价是
// 每 15s 每仓库一次 ssh exec。
const remotePollInterval = 15 * time.Second

// watchErr 报告监听失败（应用仍可用，只是没有准实时刷新，手动刷新兜底）。
func (ws *workspace) watchErr(err error) {
	if ws.mode == "work" {
		ws.setErr("文件监听失败", err.Error())
	}
}
