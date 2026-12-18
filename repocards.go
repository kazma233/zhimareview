package main

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"zhimareview/internal/git"
)

// repoBranch 是卡片上的分支状态：ok 区分「读取成功但没有分支」与「读取
// 失败」——前者禁用 pull，后者按状态未知处理，不误伤。
type repoBranch struct {
	st git.BranchStatus
	ok bool
}

// repoChangeStat 是一个仓库的改动分区计数（同一文件暂存后又修改会计两次，
// 与 diff 列表的「按分区计」口径一致）。
type repoChangeStat struct {
	staged    int
	unstaged  int
	untracked int
}

func (s repoChangeStat) total() int { return s.staged + s.unstaged + s.untracked }

func (s repoChangeStat) label() string {
	if s.total() == 0 {
		return "无改动"
	}
	return fmt.Sprintf("%d 处改动", s.total())
}

func (s repoChangeStat) breakdown() string {
	var parts []string
	if s.staged > 0 {
		parts = append(parts, fmt.Sprintf("已暂存 %d", s.staged))
	}
	if s.unstaged > 0 {
		parts = append(parts, fmt.Sprintf("未暂存 %d", s.unstaged))
	}
	if s.untracked > 0 {
		parts = append(parts, fmt.Sprintf("未跟踪 %d", s.untracked))
	}
	return strings.Join(parts, " · ")
}

// repoPane 是右栏项目卡分区的状态：分支状态、远程操作在途、操作结果与
// 卡片滚动/分隔高度。唯一写点：load/apply 管线、远程操作编排与渲染帧里的
// reveal 消费。文件树仍归 dirs，本分区只读它。
type repoPane struct {
	// rev 是卡片内容信号：状态/忙碌/统计/当前项目变化只更新卡片内绑定，
	// 不重造卡片节点。
	rev *ui.Signal[int]
	// structureRev 只在仓库集合/顺序/展示名变化时前移，卡片列表按它重造。
	structureRev *ui.Signal[int]
	// order 是比较仓库结构是否变化的上一次快照（路径+展示名+相对路径）。
	order []string
	// splitSig 是项目卡区域高度（SplitVertical 第一格）；scroll 是卡片区
	// 滚动位置，只在进程内保留
	splitSig *ui.Signal[float32]
	scroll   *ui.ScrollState
	// status 是仓库分支状态；statusStale 标记需要重读（扫描/切 tab/刷新），
	// statusLoading 防重入
	status        map[string]repoBranch
	statusStale   bool
	statusLoading bool
	// busy 是单仓库远程操作在途（路径 → fetch/pull）：全局串行，任何一项
	// 非空时所有卡片动作禁用
	busy map[string]string
	// opErr 是单仓库操作失败正文（保留到该仓库下一次成功操作或手动刷新）
	opErr map[string]string
	// hideBatch 标记该仓库的单仓库操作接管了展示，隐藏批量 fetch 的旧结果；
	// fetchAllResults 标记批量结果是否在卡片上展示（手动刷新清除）
	hideBatch       map[string]bool
	fetchAllResults bool
	// stats 是各仓库的改动分区计数（rebuild 从 changes 重建）
	stats map[string]repoChangeStat
	// names 是各仓库的卡片展示名（rebuild 预计算；重名回退完整路径）
	names map[string]string
	// reveal 是一次性「把当前项目卡滚入可视区」请求；进入历史页或历史页
	// 切项目时置位，卡片渲染时消费
	reveal bool
}

// rebuild 从模型重建卡片派生：改动计数、展示名、仓库集合裁剪、reveal 失效。
func (p *repoPane) rebuild(ws *workspace) {
	stats := make(map[string]repoChangeStat, len(ws.repos))
	for _, c := range ws.changes {
		s := stats[c.RepoPath]
		switch c.Section {
		case groupStaged:
			s.staged++
		case groupUnstaged:
			s.unstaged++
		case sectionUntracked:
			s.untracked++
		}
		stats[c.RepoPath] = s
	}
	p.stats = stats
	p.names = cardNames(ws.repos)
	// 卡片列表只在仓库集合/顺序/展示名变化时重造；统计、状态、忙碌与当前
	// 项目都走卡片内绑定，避免一次次重造整列卡片。
	order := make([]string, len(ws.repos))
	for i := range ws.repos {
		order[i] = ws.repos[i].Path + "\x00" + p.names[ws.repos[i].Path] + "\x00" + ws.repos[i].Rel
	}
	if !slices.Equal(p.order, order) {
		p.order = order
		bumpSig(&p.structureRev)
	}

	keep := make(map[string]bool, len(ws.repos))
	for _, r := range ws.repos {
		keep[r.Path] = true
	}
	pruneGone(p.status, keep)
	pruneGone(p.busy, keep)
	pruneGone(p.opErr, keep)
	pruneGone(p.hideBatch, keep)
	if ws.activeRepo == "" || !keep[ws.activeRepo] {
		p.reveal = false
	}
}

// pruneGone 裁掉模型里已不存在的仓库（扫描后仓库被删/移出根目录）。
func pruneGone[V any](m map[string]V, keep map[string]bool) {
	for path := range m {
		if !keep[path] {
			delete(m, path)
		}
	}
}

// ensureStatuses 在右栏渲染帧补读缺失/过期的分支状态。headless（无队列）
// 不自动发 git 读：测试显式调 loadRepoStatuses，避免每个视图用例都起进程。
func (p *repoPane) ensureStatuses(ws *workspace) {
	if ws.post == nil || ws.mode != "work" || len(ws.repos) == 0 || p.statusLoading {
		return
	}
	need := p.statusStale
	if !need {
		for _, r := range ws.repos {
			if _, ok := p.status[r.Path]; !ok {
				need = true
				break
			}
		}
	}
	if need {
		ws.loadRepoStatuses()
	}
}

// anyBusy 是否有单仓库远程操作在途（全部 fetch 另看 fetchAll.running）。
func (p *repoPane) anyBusy() bool { return len(p.busy) > 0 }

// beginOp 登记单仓库操作：清掉旧失败、隐藏该仓库的批量结果、标在途。
func (p *repoPane) beginOp(repo, op string) {
	if p.busy == nil {
		p.busy = map[string]string{}
	}
	delete(p.opErr, repo)
	p.takeOverBatch(repo)
	p.busy[repo] = op
	bumpSig(&p.rev)
}

// finishOp 落地单仓库操作结果：失败留痕，成功清旧失败；两种都把该仓库的
// 批量结果标记为隐藏（单仓库操作接管展示）。
func (p *repoPane) finishOp(repo string, err error) {
	delete(p.busy, repo)
	p.takeOverBatch(repo)
	if err == nil {
		delete(p.opErr, repo)
		bumpSig(&p.rev)
		return
	}
	if p.opErr == nil {
		p.opErr = map[string]string{}
	}
	p.opErr[repo] = err.Error()
	bumpSig(&p.rev)
}

// takeOverBatch 标记该仓库的展示归单仓库操作，隐藏旧的批量 fetch 结果。
func (p *repoPane) takeOverBatch(repo string) {
	if p.hideBatch == nil {
		p.hideBatch = map[string]bool{}
	}
	p.hideBatch[repo] = true
}

// beginFetchAll 开始一轮全部 fetch：旧失败/隐藏/批量结果整体让位。
func (p *repoPane) beginFetchAll() {
	p.opErr = nil
	p.hideBatch = nil
	p.fetchAllResults = true
	bumpSig(&p.rev)
}

// clearResults 清空已结束的远程操作结果（手动刷新）；在途的批量 fetch 由
// 调用方 keepBatch 保留，不能把仍在跑的进度抹掉。
func (p *repoPane) clearResults(keepBatch bool) {
	p.opErr = nil
	p.hideBatch = nil
	if !keepBatch {
		p.fetchAllResults = false
	}
	bumpSig(&p.rev)
}

// applyStatuses 应用一次全量分支状态读取：只保留当前仓库；缺失的仓库
// （读取快照与模型不同步）留待下一轮 ensure 补读。
func (p *repoPane) applyStatuses(ws *workspace, results map[string]git.BranchStatusResult) {
	next := make(map[string]repoBranch, len(ws.repos))
	for _, r := range ws.repos {
		if res, ok := results[r.Path]; ok {
			next[r.Path] = repoBranch{st: res.Status, ok: res.Err == nil}
			continue
		}
		if old, ok := p.status[r.Path]; ok {
			next[r.Path] = old
		}
	}
	p.status = next
	p.statusLoading = false
	bumpSig(&p.rev)
	// 不在读取落地时清 statusStale：读取在途期间的新刷新请求必须保留，
	// 否则 fetch/pull 前发起的旧读取会覆盖新状态且丢失补读意图
	for _, r := range ws.repos {
		if _, ok := next[r.Path]; !ok {
			p.statusStale = true
			break
		}
	}
}

// applyStatus 应用单仓库分支状态读取。
func (p *repoPane) applyStatus(repo string, res git.BranchStatusResult) {
	if p.status == nil {
		p.status = map[string]repoBranch{}
	}
	p.status[repo] = repoBranch{st: res.Status, ok: res.Err == nil}
	bumpSig(&p.rev)
}

// branchView 是卡片第二行的分支展示文案。
type branchView struct {
	text  string
	track string
	gone  bool
	tip   string
	// pullDisabled 只在状态已知且确实无法 pull 时为 true：无分支、无上游、
	// 上游已删除；读取失败/加载中不误禁。
	pullDisabled bool
}

func (p *repoPane) branchView(repo string) branchView {
	r, ok := p.status[repo]
	if !ok {
		return branchView{text: "…", tip: "读取分支状态…"}
	}
	if !r.ok {
		return branchView{text: "—", tip: "读取分支状态失败"}
	}
	if r.st.Branch == "" {
		return branchView{
			text:         "无分支",
			tip:          "当前不在任何分支上（detached HEAD）或仓库还没有提交",
			pullDisabled: true,
		}
	}
	branch, track := branchStatusParts(r.st)
	v := branchView{
		text:  branch,
		track: track,
		gone:  r.st.Gone,
		tip:   "分支：" + branch,
	}
	if r.st.Upstream != "" {
		v.tip += "\n上游：" + r.st.Upstream
	}
	if r.st.Gone {
		v.tip += "\n上游已删除"
	} else if r.st.Upstream == "" {
		v.tip += "\n没有上游"
	}
	v.pullDisabled = r.st.Upstream == "" || r.st.Gone
	return v
}

// opView 是卡片第二行尾部的操作状态徽标：单仓库在途/失败优先，其次是
// 全部 fetch 的逐仓库结果；都没有时返回空 label。
type opView struct {
	label string
	tip   string
	color style.Color
}

func (p *repoPane) opView(ws *workspace, tk tokens, repo string) opView {
	if op := p.busy[repo]; op != "" {
		return opView{label: op + " 中…", color: tk.Accent}
	}
	if err := p.opErr[repo]; err != "" {
		return opView{label: "失败", tip: firstLine(err), color: tk.Danger}
	}
	if !p.fetchAllResults || p.hideBatch[repo] {
		return opView{}
	}
	for i := range ws.fetchAll.items {
		it := &ws.fetchAll.items[i]
		if it.repo.Path != repo {
			continue
		}
		switch it.state {
		case fetchWaiting:
			return opView{label: "等待中", color: tk.Muted}
		case fetchRunning:
			return opView{label: "fetch 中…", color: tk.Accent}
		case fetchOK:
			return opView{label: "完成", color: tk.StatusAdd}
		case fetchFailed:
			return opView{label: "失败", tip: firstLine(it.err), color: tk.Danger}
		}
	}
	return opView{}
}

// cardNames 预计算卡片展示名：正常与 repoDisplayName 一致；与另一仓库重名
// 时退回完整路径（卡片可截断，tooltip 也是完整路径），保证卡片可区分。
// 一次扫描 O(n)，避免每张卡每次构建反复扫仓库列表。
func cardNames(repos []git.Repo) map[string]string {
	names := make(map[string]string, len(repos))
	seen := make(map[string]int, len(repos))
	for i := range repos {
		name := repoDisplayName(&repos[i])
		if name == "" {
			name = repos[i].Path
		}
		names[repos[i].Path] = name
		seen[name]++
	}
	for path, name := range names {
		if seen[name] > 1 {
			names[path] = path
		}
	}
	return names
}

// cardName 取预计算好的卡片展示名；模型尚未重建时按同一契约兜底。
func (p *repoPane) cardName(repo *git.Repo) string {
	if name, ok := p.names[repo.Path]; ok {
		return name
	}
	if name := repoDisplayName(repo); name != "" {
		return name
	}
	return repo.Path
}

// loadRepoStatuses 读取全部仓库的分支状态（后台）。在途时不并发，标记
// 过期由下一次 ensure 补读；root 变化或在途结果属于旧工作区时丢弃。
func (ws *workspace) loadRepoStatuses() {
	if ws.projects.statusLoading {
		ws.projects.statusStale = true
		return
	}
	repos := append([]git.Repo(nil), ws.repos...)
	if len(repos) == 0 {
		ws.projects.status = map[string]repoBranch{}
		ws.projects.statusStale = false
		return
	}
	root := ws.root
	ws.projects.statusLoading = true
	// 本次读取满足当前刷新请求；在途期间的新请求由 statusStale 重新置位
	ws.projects.statusStale = false
	loadAsync(ws, func() map[string]git.BranchStatusResult {
		return git.ReadBranchStatusesChecked(repos)
	}, func(res map[string]git.BranchStatusResult) {
		if ws.root != root || ws.mode != "work" {
			ws.projects.statusLoading = false
			ws.projects.statusStale = true
			return
		}
		ws.projects.applyStatuses(ws, res)
	})
}

// loadRepoStatus 读取单个仓库的分支状态（fetch/pull/revert 收尾）。
func (ws *workspace) loadRepoStatus(repo string) {
	if repo == "" {
		return
	}
	if ws.projects.statusLoading {
		// 全量读取在途：单仓库刷新完成后还要补一轮全量，避免旧快照覆盖
		ws.projects.statusStale = true
	}
	root := ws.root
	loadAsync(ws, func() git.BranchStatusResult {
		st, err := git.ReadBranchStatus(repo)
		return git.BranchStatusResult{Status: st, Err: err}
	}, func(res git.BranchStatusResult) {
		if ws.root != root || ws.mode != "work" || repoAt(ws.repos, repo) == nil {
			return
		}
		ws.projects.applyStatus(repo, res)
	})
}

// branchStatusParts 把当前分支拆成名称与跟踪标记：ahead/behind 计数单独
// 渲染，长分支名收缩截断时计数仍可见。上游已删除时标记代替计数。
func branchStatusParts(st git.BranchStatus) (branch, track string) {
	if st.Branch == "" {
		return "", ""
	}
	if st.Gone {
		return st.Branch, "上游已删除"
	}
	var parts []string
	if st.Ahead > 0 {
		parts = append(parts, fmt.Sprintf("↑%d", st.Ahead))
	}
	if st.Behind > 0 {
		parts = append(parts, fmt.Sprintf("↓%d", st.Behind))
	}
	return st.Branch, strings.Join(parts, " ")
}
