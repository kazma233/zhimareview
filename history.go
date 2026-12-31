package main

import (
	"context"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"zhimareview/internal/git"
)

// commitPageSize 是提交历史分页大小：首屏加载一页，列表滚到接近末尾再追加下一页。
const commitPageSize = 100

// historyPane 是提交历史页的状态：列表（全量/过滤/分页）、选中与详情。
// 唯一写点：loadCommits/applyCommits/loadCommitDetail 等管线的 apply、
// switchActiveRepo/invalidateCommits 的失效、渲染帧里的过滤开关与选区。
// sel 一律 -1 起步（坑 11）。仓库切换与分支状态归右栏项目卡（repocards.go）。
type historyPane struct {
	rev     *ui.Signal[int]
	all     []git.CommitRow // 全量提交（含 merge）
	commits []git.CommitRow // 展示的提交：按 showMerges + query 过滤（refilterCommits）
	// commitsSig 是 List 的数据源：分页/过滤只更新行集合，不重建列表，
	// 滚动位置与已建行的状态因此保留。
	commitsSig *ui.Signal[[]git.CommitRow]
	showMerges bool   // 勾选：展示 merge commit（默认 true；取消勾选即隐藏）
	query      string // 搜索词：标题 / 作者 / hash 子串
	loading    bool   // 首页加载中
	fetching   bool   // 追加页在途（防重入）
	done       bool   // 已加载完仓库全部提交
	// allLoading 是搜索触发的全量历史加载在途；allLoaded 表示 all 已含全部
	// 提交（分页到底或全量加载成功）；allTried 表示全量加载已尝试，失败后
	// 不再每轮重试
	allLoading bool
	allLoaded  bool
	allTried   bool
	sel        int
	// selSig 是 1.0 List 的选中键（提交 hash）；sel 保留为业务下标镜像
	selSig *ui.Signal[string]
	// splitSig 是历史页分隔条的尺寸信号
	splitSig *ui.Signal[float32]
	// detailRev 只重建右侧详情：列表滚动与选中不被细节加载打断。
	detailRev *ui.Signal[int]
	// restore 是列表重建后要复位的提交 hash：重载（焦点刷新/fetch/pull）时
	// 记下当前选中，列表回来后按 hash 找回——提交还在就保持选中与详情，
	// 没了或被过滤掉才回到未选中。用户自己改选/改过滤时清空。
	restore       string
	detailText    string
	detailLoading bool
	// detailLoaded 标记当前 detailHash 的补丁已成功落地；空补丁提交的
	// detailText 也是空串，不能用它判断加载完成。
	detailLoaded bool
	// files/diffs 是选中提交补丁的逐文件官方 diff 视图状态
	files []editor.FilePatch
	diffs []editor.DiffState
	// detailScroll 是提交详情外层滚动位置：同一提交重读/切布局时保留，
	// 换到不同提交从顶部开始；detailHash 记当前滚动位置所属提交。
	detailScroll *ui.ScrollState
	detailHash   string
	// gen 是列表加载世代：loadCommits 递增、追加页捕获，在途结果凭世代
	// 落地——fetch/pull 后的重载不会被旧分页结果追加污染
	gen int
}

// setCommits 把当前展示列表同步给 List 信号。
func (ws *workspace) setCommits() {
	if ws.hist.commitsSig == nil {
		return
	}
	ws.hist.commitsSig.Set(slices.Clone(ws.hist.commits))
}

// ensureHistoryLoaded 在历史页需要时启动首页/全量提交加载。调用点是
// ws.view 根部的切页/项目 Watch apply（非组件构建所有权域）、历史搜索框
// OnChange 以及首页 apply，不在 view body 里直接启动。
func (ws *workspace) ensureHistoryLoaded() {
	if ws.mainTab != 1 || ws.activeRepo == "" {
		return
	}
	if ws.hist.all == nil && !ws.hist.loading {
		if ws.hist.query != "" {
			// 查询已在：直接走全量，避免先首页、再全量的两轮。
			ws.loadAllCommits()
		} else {
			ws.loadCommits()
		}
		return
	}
	// 搜索需要完整历史：首次输入搜索词后一次性加载当前仓库全部提交，
	// 之后在本地过滤；失败由 allTried 阻止每轮重试
	if ws.hist.query != "" && !ws.hist.allLoaded && !ws.hist.allTried &&
		!ws.hist.allLoading && !ws.hist.loading {
		ws.loadAllCommits()
	}
}

// loadCommits 加载当前仓库的第一页提交（只在提交历史页触发：页面渲染与
// 切仓库都有 mainTab 守卫，工作区页不加载 git 历史）。commits 为 nil 表示
// 未加载过。
func (ws *workspace) loadCommits() {
	repo := ws.activeRepo
	if repo == "" {
		return
	}
	ws.hist.gen++
	gen := ws.hist.gen
	// 本槽位互斥：首轮加载取代在途全量/分页，对应标记在此同步复位
	ws.hist.allLoading = false
	ws.hist.fetching = false
	ws.hist.loading = true
	ctx := ws.histListSlot.next(ws.rootTaskContext())
	loadAsync(ws, ctx, func(ctx context.Context) logResult {
		page, err := git.LogCommitsContext(ctx, repo, 0, commitPageSize)
		return logResult{page: page, err: err}
	}, func(r logResult) { ws.applyCommits(gen, repo, r.page, r.err) })
}

// logResult 是提交列表分页管线的加载结果（首页与追加页共用）。
type logResult struct {
	page []git.CommitRow
	err  error
}

// loadAllCommits 为搜索一次性加载当前仓库的全部提交：首次输入搜索词时
// 触发，之后由 refilterCommits 在本地过滤。已有页保留在界面上，全量结果
// 到达后整体替换；allTried 防止失败后每轮重试。
func (ws *workspace) loadAllCommits() {
	repo := ws.activeRepo
	if repo == "" || ws.hist.allLoading || ws.hist.loading || ws.hist.allLoaded || ws.hist.allTried {
		return
	}
	ws.hist.gen++
	gen := ws.hist.gen
	// 全量加载取代在途追加页：旧追加结果凭世代丢弃
	ws.hist.fetching = false
	ws.hist.allLoading = true
	ctx := ws.histListSlot.next(ws.rootTaskContext())
	loadAsync(ws, ctx, func(ctx context.Context) logResult {
		page, err := git.LogCommitsContext(ctx, repo, 0, 0)
		return logResult{page: page, err: err}
	}, func(r logResult) { ws.applyAllCommits(gen, repo, r.page, r.err) })
}

// applyAllCommits 应用全量提交；期间已换仓库/重新加载时作废。
// 失败保留当前已加载页并置 allTried，错误走 setErr（弹窗）。
func (ws *workspace) applyAllCommits(gen int, repo string, commits []git.CommitRow, err error) {
	if ws.hist.gen != gen || ws.activeRepo != repo {
		return
	}
	ws.hist.allLoading = false
	ws.hist.allTried = true
	if err != nil {
		// 连接失活：保留当前已加载页等重连，失败由断线态呈现，不弹窗
		if ws.noteTransportFailure(err) {
			return
		}
		ws.setErr("搜索提交失败", err.Error())
		return
	}
	ws.hist.all = commits
	ws.hist.allLoaded = true
	ws.hist.done = true
	ws.hist.loading = false
	ws.refilterCommits()
	ws.restoreSelection()
}

// loadMoreCommits 追加下一页：列表行构建到接近已加载末尾时触发（虚拟化列表
// 只构建可见行，滚动近尾即构建末行）。只在提交历史页、已有首页且没有在途
// 请求时动作；追加不重置选中（已有行的下标不变）。
func (ws *workspace) loadMoreCommits() {
	if ws.mainTab != 1 || ws.hist.all == nil || ws.hist.done ||
		ws.hist.loading || ws.hist.fetching || ws.hist.allLoading {
		return
	}
	// 搜索的全量加载尚未开始/成功时由它接管数据；失败后允许退回分页
	if ws.hist.query != "" && !ws.hist.allLoaded && !ws.hist.allTried {
		return
	}
	repo := ws.activeRepo
	// 偏移在发起时捕获：追加页在途期间 allCommits 可能已被应用更新
	offset := len(ws.hist.all)
	gen := ws.hist.gen
	ws.hist.fetching = true
	ctx := ws.histListSlot.next(ws.rootTaskContext())
	loadAsync(ws, ctx, func(ctx context.Context) logResult {
		page, err := git.LogCommitsContext(ctx, repo, offset, commitPageSize)
		return logResult{page: page, err: err}
	}, func(r logResult) { ws.applyCommitPage(gen, repo, r.page, r.err) })
}

// applyCommitPage 追加一页提交（绕过 refilterCommits：追加不改变已有行下标，
// 选中保持）。世代或仓库已变说明请求被重载/切换作废，直接丢弃；同代结果
// 即使已切走 tab 也先解除在途标记，避免回到历史页后永远无法追加。
func (ws *workspace) applyCommitPage(gen int, repo string, page []git.CommitRow, err error) {
	if ws.hist.gen != gen || ws.activeRepo != repo {
		return
	}
	ws.hist.fetching = false
	if ws.mainTab != 1 {
		return
	}
	if err != nil {
		if ws.noteTransportFailure(err) {
			return // 等重连后由刷新/重读接管，不标记已到末页
		}
		ws.setErr("读取提交历史失败", err.Error())
		ws.hist.done = true
		return
	}
	ws.hist.all = append(ws.hist.all, page...)
	for _, r := range page {
		if !ws.hist.showMerges && r.Merge {
			continue
		}
		ws.hist.commits = append(ws.hist.commits, r)
	}
	ws.setCommits()
	if len(page) < commitPageSize {
		ws.hist.done = true
		ws.hist.allLoaded = true
	}
	// 复位的提交可能在后续页里：追加后按 hash 找回
	ws.restoreSelection()
}

// applyCommits 应用提交列表。世代或仓库已变说明请求被重载/切换作废；
// 同代结果即使已切走 tab 也先解除 loading，回到历史页时才能重新加载。
func (ws *workspace) applyCommits(gen int, repo string, commits []git.CommitRow, err error) {
	if ws.hist.gen != gen || ws.activeRepo != repo {
		return
	}
	ws.hist.loading = false
	if ws.mainTab != 1 {
		return
	}
	if err != nil {
		if ws.noteTransportFailure(err) {
			return // 保留上一版列表，等重连后重读
		}
		ws.setErr("读取提交历史失败", err.Error())
		ws.hist.all = []git.CommitRow{}
		ws.refilterCommits()
		return
	}
	ws.hist.all = commits
	ws.refilterCommits()
	ws.hist.sel = -1
	ws.clearDetail()
	// 不足一页：仓库的提交全部加载完毕
	ws.hist.done = len(commits) < commitPageSize
	ws.hist.allLoaded = ws.hist.done
	ws.restoreSelection()
	// 首页已就位且已有数据时才补全量；空列表不在这里重试，避免一次
	// 无结果的首读形成自激加载。
	if ws.hist.all != nil {
		ws.ensureHistoryLoaded()
	}
}

// refilterCommits 按 showMerges 与搜索词从全量提交重建展示列表；过滤条件
// 变化时选中失效，回到未选中（新列表的条目下标与变化前不对应）。
func (ws *workspace) refilterCommits() {
	ws.hist.commits = nil
	query := strings.ToLower(strings.TrimSpace(ws.hist.query))
	for _, r := range ws.hist.all {
		if !ws.hist.showMerges && r.Merge {
			continue
		}
		if query != "" && !commitMatches(r, query) {
			continue
		}
		ws.hist.commits = append(ws.hist.commits, r)
	}
	ws.setCommits()
	ws.setHistSel(-1)
	ws.clearDetail()
}

// clearDetail 释放选中提交的详情：补丁文本与逐文件 diff 状态是按选中加载
// 的派生数据，只有新选中会重写它们，选中消失后必须一起释放——大补丁提交
// 的残留可达十几 MB，且 UI 上已不可见。恢复选中走 loadCommitDetail 重读，
// 不依赖这里清掉的状态。
func (ws *workspace) clearDetail() {
	ws.histDetailSlot.cancel()
	ws.hist.detailLoading = false
	ws.hist.detailLoaded = false
	ws.hist.detailText = ""
	ws.hist.files = nil
	ws.hist.diffs = nil
	ws.bumpHistDetail()
}

// commitMatches 判断提交是否命中搜索词：message（标题）/ 作者 / 完整或
// 短哈希，忽略大小写。query 由调用方转小写。
func commitMatches(row git.CommitRow, query string) bool {
	return strings.Contains(strings.ToLower(row.Subject), query) ||
		strings.Contains(strings.ToLower(row.Author), query) ||
		strings.Contains(strings.ToLower(row.Hash), query) ||
		strings.Contains(strings.ToLower(row.ShortHash), query)
}

// invalidateCommits 使提交列表失效：清空列表/选中/详情与在途标记，
// 世代前移——旧请求的结果回来时凭世代丢弃。列表整体换掉，复位意图也清空
// （reloadCommits 自己记下来再设回）。
func (ws *workspace) invalidateCommits() {
	ws.histListSlot.cancel()
	ws.histReloadSlot.cancel()
	ws.hist.gen++
	ws.hist.restore = ""
	ws.hist.all = nil
	ws.hist.commits = nil
	ws.setCommits()
	ws.setHistSel(-1)
	ws.clearDetail()
	ws.hist.detailLoading = false
	ws.hist.loading = false
	ws.hist.fetching = false
	ws.hist.done = false
	ws.hist.allLoading = false
	ws.hist.allLoaded = false
	ws.hist.allTried = false
	ws.bumpHistDetail()
}

// reloadCommits 是外部 git 操作后的历史重读（focus/切 tab/顶栏刷新/pull/
// fetch/revert 收尾都会走到）。按「重读-比对-落地」：先读首页再与当前列表
// 比对，历史没变整体不动（不置 loading、不清选中与详情、不丢翻页与搜索
// 状态），变了才失效重置。不在历史页也重读——为了回来时列表即时不闪。
// 首页比对足以代表整个历史：提交 hash 含父 hash 链，历史任何改动都会改到
// 顶端首页。
func (ws *workspace) reloadCommits() {
	repo := ws.activeRepo
	if repo == "" {
		return
	}
	gen := ws.hist.gen
	ctx := ws.histReloadSlot.next(ws.rootTaskContext())
	loadAsync(ws, ctx, func(ctx context.Context) logResult {
		page, err := git.LogCommitsContext(ctx, repo, 0, commitPageSize)
		return logResult{page: page, err: err}
	}, func(r logResult) { ws.applyReloadedCommits(gen, repo, r.page, r.err) })
}

// applyReloadedCommits 应用重读结果：与当前已加载列表的前缀一致（历史未变）
// 就整体丢弃；变了才按重载语义重置落地，用已读到的首页直接应用（不再二次
// 读取）。重读失败保留现有列表只报错——读取失败不是内容变化，不该清掉用户
// 正在看的东西。
func (ws *workspace) applyReloadedCommits(gen int, repo string, page []git.CommitRow, err error) {
	if ws.hist.gen != gen || ws.activeRepo != repo {
		return
	}
	if err != nil {
		if ws.noteTransportFailure(err) {
			return // 保留现有列表，等重连后重读
		}
		ws.setErr("读取提交历史失败", err.Error())
		return
	}
	if n := len(page); n <= len(ws.hist.all) && slices.Equal(page, ws.hist.all[:n]) {
		return
	}
	restore := ws.hist.restore
	if restore == "" && ws.hist.sel >= 0 && ws.hist.sel < len(ws.hist.commits) {
		restore = ws.hist.commits[ws.hist.sel].Hash
	}
	ws.invalidateCommits()
	ws.hist.restore = restore
	ws.applyCommits(ws.hist.gen, repo, page, nil)
}

// restoreSelection 在列表重建后把选中复位到 reloadCommits 记下的提交：
// 还在就恢复选中并重载详情；列表已完整加载仍找不到（提交没了，或被当前
// 过滤条件排除）就保持未选中。
func (ws *workspace) restoreSelection() {
	h := ws.hist.restore
	if h == "" {
		return
	}
	for i, r := range ws.hist.commits {
		if r.Hash != h {
			continue
		}
		ws.hist.restore = ""
		ws.setHistSel(i)
		ws.loadCommitDetail(r)
		return
	}
	if ws.hist.done {
		// 分页已到底还没有：提交确实不在了，不必等后续追加页
		ws.hist.restore = ""
	}
}

// bumpHistDetail 重建右侧详情。
func (ws *workspace) bumpHistDetail() {
	ws.hist.detailRev.Set(ws.hist.detailRev.Peek() + 1)
}

// setHistSel 同步提交列表的纯 Go 下标与 List 的选中键。越界/未选中时
// 清空选中键，列表高亮与 sel 始终一致。
func (ws *workspace) setHistSel(i int) {
	if i >= 0 && i < len(ws.hist.commits) {
		ws.hist.sel = i
		ws.hist.selSig.Set(ws.hist.commits[i].Hash)
		return
	}
	ws.hist.sel = -1
	ws.hist.selSig.Set("")
}

// loadCommitDetail 加载选中提交的补丁，按文件拆成官方 diff 视图
// （SetPatch 保留 git 的 hunk 边界与原文件行号）。
func (ws *workspace) loadCommitDetail(row git.CommitRow) {
	// 同提交已加载完成（如例行刷新恢复同一选中）：补丁由 hash 唯一决定，
	// 不重读、不闪 loading，滚动位置保持
	if ws.hist.detailHash == row.Hash && ws.hist.detailLoaded && !ws.hist.detailLoading {
		return
	}
	if ws.hist.detailHash != row.Hash {
		ws.hist.detailHash = row.Hash
		ws.hist.detailScroll = ui.NewScrollState()
	}
	ws.hist.detailLoaded = false
	ws.hist.detailText = ""
	ws.hist.detailLoading = true
	ws.bumpHistDetail()
	repo := ws.activeRepo
	ctx := ws.histDetailSlot.next(ws.rootTaskContext())
	loadAsync(ws, ctx, func(ctx context.Context) detailResult {
		patch, err := git.CommitPatchContext(ctx, repo, row.Hash)
		return detailResult{patch: patch, err: err}
	}, func(r detailResult) { ws.applyCommitDetail(repo, row, r.patch, r.err) })
}

// detailResult 是提交补丁管线的加载结果。
type detailResult struct {
	patch string
	err   error
}

// applyCommitDetail 应用提交补丁；期间已切走或选择已变化时作废。
func (ws *workspace) applyCommitDetail(repo string, row git.CommitRow, patch string, err error) {
	if ws.mainTab != 1 || ws.activeRepo != repo {
		return
	}
	if ws.hist.sel < 0 || ws.hist.sel >= len(ws.hist.commits) || ws.hist.commits[ws.hist.sel].Hash != row.Hash {
		return // 选择已变化
	}
	ws.hist.detailLoading = false
	if err != nil {
		if ws.noteTransportFailure(err) {
			return
		}
		ws.setErr("读取提交详情失败", err.Error())
		return
	}
	ws.hist.detailText = patch
	ws.hist.detailLoaded = true
	ws.setCommitPatch(patch)
	ws.bumpHistDetail()
}

// setCommitPatch 把整份补丁解析为逐文件的 diff 视图状态。
// 解析失败（非预期格式）按无文本改动处理。
func (ws *workspace) setCommitPatch(patch string) {
	files, err := editor.ParsePatch(patch)
	if err != nil {
		files = nil
	}
	ws.hist.files = files
	ws.hist.diffs = make([]editor.DiffState, len(files))
	for i := range files {
		d := &ws.hist.diffs[i]
		d.SetPatch(files[i])
		d.FitContent = true
		lang := editor.LanguageFor(commitFileName(files[i]))
		d.Old.SetLanguage(lang)
		d.New.SetLanguage(lang)
	}
}

// commitFileName 是补丁里一个文件的展示名（新名优先，改名显示 旧 → 新）。
func commitFileName(fp editor.FilePatch) string {
	name := fp.NewName
	if name == "" {
		name = fp.OldName
	}
	if fp.OldName != "" && fp.NewName != "" && fp.OldName != fp.NewName {
		return fp.OldName + " → " + fp.NewName
	}
	return name
}

// askRevertCommit 是列表行右键 revert 的确认入口：会生成反向提交并改动
// 工作区/index（可能冲突），不可从界面撤销，先交代后果。合并提交由菜单
// 禁用，这里不再重复判定——CommitRow.Merge 是列表加载时算好的权威值。
func (ws *workspace) askRevertCommit(row git.CommitRow) {
	ws.askConfirm(confirmOptions{
		title:        "revert 提交",
		subtitle:     "将生成一次反向提交",
		detail:       "将对提交 " + row.ShortHash + " " + row.Subject + " 生成反向提交。\n当前仓库的工作区/index 会随之改变，可能产生冲突，且无法从界面撤销。",
		confirmLabel: "revert",
		danger:       true,
		onConfirm:    func() { ws.revertCommit(row) },
	})
}

// revertCommit 撤销一个提交（确认通过后执行）。
func (ws *workspace) revertCommit(row git.CommitRow) {
	ws.runWrite(func() error {
		return git.RevertCommit(ws.activeRepo, row.Hash)
	}, "revert_commit", "revert 失败", func() {
		ws.reloadCommits()
		ws.rescan(ws.root)
		// revert 生成新提交：领先/落后计数可能变化，刷新该仓库分支状态
		ws.loadRepoStatus(ws.activeRepo)
	})
}
