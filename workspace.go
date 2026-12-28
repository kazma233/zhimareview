package main

import (
	"context"
	"fmt"
	"path/filepath"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"
	"zhimareview/internal/fsx"
	"zhimareview/internal/git"
	"zhimareview/internal/store"
)

// tabMeta 是 tab 条上的展示元数据：用户重命名/设色与内联编辑态。归该
// tab 的 workspace 所有，随会话按 tab 顺序持久化（name/color）。
type tabMeta struct {
	// name 空=按根目录自动命名；color 空=无颜色，否则是 theme.go 的预设键
	name  string
	color string
	// renaming 时标题位置换成输入框，draft 是编辑中的文本；
	// renameFocus 是一次性聚焦/全选标记（开始编辑后的首帧消费）
	renaming    bool
	draft       string
	renameFocus bool
	// blurPending 把「失焦提交」推迟一拍：失焦发生在按下另一控件
	// 的那一帧，若同帧收窄 tab，释放事件会落空、点击丢给空白（实测）。
	blurPending bool
	// width 是上一帧非编辑态的 tab 宽度：重命名输入框按它收窄，避免提交
	// 时 tab 收窄、后面的 tab 横向跳动（点击因此落空）。
	width float32
}

// workspace 是一个 tab 的完整状态。单窗多 tab 模型下每个 tab 独立持有
// 一个 workspace，互不共享可变状态；跨 tab 共享的只有最近目录列表与会话
// （internal/store），归 application 编排。
// 结构按归属分区：根层是队列/两态/扫描模型与横切开关，五个视图分区
// （tree/diffv/hist/dirs/projects，类型声明在各视图文件）各自只被自己的
// 渲染与派生写；跨分区写点以 ws.hist.xxx / ws.projects.xxx 的形式显式可见。
type workspace struct {
	// app 是应用壳（窗口与主线程队列的归属方）；nil（headless 测试）=
	// 没有窗口，窗口副作用跳过
	app *application
	// post 把函数投递到主线程队列执行，绑定点在 bindWindow/newTabWorkspace；
	// nil（headless 测试）= 没有队列，管线整条同步执行（见 loadAsync）
	post func(func())
	// rev 驱动 workspace 内容区的结构重建（模式/打开的文件或 diff）；根视图
	// 用 contentKey{ws, rev} 只挂这一层，侧栏/列表/进度各自用面板 signal
	// 增量更新。文本输入等高频状态不 bump，避免丢焦点。
	rev *ui.Signal[int]
	// mainRev 只重建主区路由（打开/关闭文件、diff），侧栏列表不跟着重挂。
	mainRev *ui.Signal[int]
	// mainTabSig/leftSizeSig/rightSizeSig 是原生控件的双向状态；纯 Go
	// 镜像同步更新，供业务逻辑与测试读取。
	mainTabSig   *ui.Signal[int]
	leftSizeSig  *ui.Signal[float32]
	rightSizeSig *ui.Signal[float32]

	// mode 是 tab 的两态：选目录（pick）或工作区（work）。
	// pick 是初始态；选定目录后进入 work。
	mode   string
	root   string
	recent []string
	// leftView 是工作区左栏当前视图：默认 diff，文件列表视图按需挂载。
	// 镜像同步供业务逻辑/测试读取；leftViewSig 驱动左栏头行与内容局部切换，
	// 不 bump 整页。
	leftView    leftViewKind
	leftViewSig *ui.Signal[leftViewKind]
	// leftModeSig 是左栏三档分段控件（diff树/diff列表/目录）的持久状态，
	// 与 leftView + tree.layout 同步；切档不再重建整个头行。
	leftModeSig *ui.Signal[int]
	// rightCollapsed 是右栏项目区是否收起；镜像同步供测试/逻辑读取，
	// rightCollapsedSig 绑外层 Split.Collapsed 与顶栏切换按钮。
	rightCollapsed    bool
	rightCollapsedSig *ui.Signal[bool]
	// recentQuery 是入口页「最近使用」的搜索词；筛选只更新列表，不重建
	// 入口页（避免丢搜索框焦点与滚动位置）。
	recentQuery string
	// recentRev 通知入口页最近目录已从磁盘落地：读盘是异步的，视图先于
	// 结果构建，没有这个信号时列表要等下一次整页重建才出现。
	recentRev *ui.Signal[int]
	// recentFilterRev 只驱动最近目录列表重建：输入高频变化不重建搜索框。
	recentFilterRev *ui.Signal[int]
	tabMeta         tabMeta
	// err 是横切错误反馈：写点在各管线的失败分支（runWrite/各 apply），
	// 成功路径清空；以弹窗呈现（errdialog.go），不占布局
	err        *errInfo
	errOpen    bool
	errOpenSig *ui.Signal[bool]
	errRev     *ui.Signal[int]
	// errSeen 是错误是否已被用户看过：未读时 tab 上有红点标记，
	// 用户看过弹窗（关闭/切走 tab）后消失
	errSeen bool
	// lastRefresh 是上次重扫时间：切 tab / 窗口获得焦点的重扫按它节流
	lastRefresh time.Time
	// now 是模型/处理器可注入的时钟；默认 time.Now，测试可设 tt.Now 保持单一时钟
	now      func() time.Time
	scanning bool
	// scanningSig 是 scanning 的信号镜像，驱动顶栏刷新按钮的转圈与禁用。
	// 扫描态不再以文字文案出现在面板/空态里，所有展示统一读这个信号。
	scanningSig *ui.Signal[bool]
	// scanSeq 是扫描世代：同一根目录的手动刷新、焦点刷新与 watch 兜底可能
	// 重叠，只有最新一轮的结果能落地。
	scanSeq uint64
	// fetchAll 是项目区头行「全部 fetch」的在途状态与进度模态：running 与
	// 单仓库 fetch/pull 互斥，避免同一仓库的并发 git 写操作；展示细节见 remote.go
	fetchAll fetchAllPane

	// 扫描模型：全工作区共享的数据；两条生产者写入（rescan 全量、watch 增量合并）
	repos   []git.Repo
	changes []git.Change
	// changeByAbs 是模型派生索引（abs = RepoPath/Path → 改动），随
	// rebuildDerived 重建（buildChangeByAbs），供目录模式与文件查看 O(1) 查表
	changeByAbs map[string]*git.Change
	// repoFailKeys 是处于读取失败态的仓库日志 key，供恢复时补 scan.repo_recover
	repoFailKeys map[string]bool
	activeRepo   string // 当前仓库：扫描默认值/历史页数据源/目录点击联动三方共享

	// 横切路由与开关
	mainTab int // 0=工作区 1=提交历史（全页切换）

	mdPreview bool             // Markdown 预览激活（无改动文件默认预览；diff 会话由三档控件切换）
	mdOpts    markdown.Options // Markdown 预览配置（LoadImage 随打开的文件更新）
	// localDiff 是 headless（无 application）时的全局 diff 偏好落点；
	// 生产环境读写 application.cfg.Diff（见 diffPrefs）
	localDiff    store.DiffPrefs
	localDiffSig *ui.Signal[int]
	// localServers 是 headless（无 application）时的服务器档案落点；
	// 生产环境归 application.sshServers（跨 tab 共享并落盘）
	localServers []store.SSHServer
	watchCancel  context.CancelFunc
	// collectInFlight 标记 watch 增量采集在途：提示间隔（300ms 合批）可能短于
	// 一轮 git status（大仓库 + 杀软逐进程扫描），重叠轮次并发跑同一仓库的
	// status 会互相撞 index.lock，刷新全部失败后 index 缓存建立不起来，每轮
	// 都退化成全量扫描的最贵路径。在途时把受影响仓库并入 collectPending，
	// 由 applyCollectChanges 落地后统一补采一轮。
	collectInFlight bool
	collectPending  map[string]bool

	// 视图分区（值字段，永远在场；字段与其唯一写点见各分区类型）
	tree         changeTreePane
	diffv        diffPane
	hist         historyPane
	dirs         dirPane
	search       searchPane
	projects     repoPane
	dirPick      dirPicker
	connect      connectPane
	servers      serverPane
	serverRemove serverRemovePane
	confirm      confirmPane
	modals       modalManager

	// 传输层：目录/文件读取一律经 fs（本地 Local 或远程 SSH）；remote
	// 非 nil 即远程工作区（watch 换轮询，见 watch.go）。唯一写点：transport.go。
	fs         fsx.FS
	remote     *fsx.Remote
	connecting bool
	pollCancel context.CancelFunc
	// conn 是连接可用性三态（唯一写点 transport.go）：connIdle 正常；
	// connReconnecting 自动重连在途（轮询短路、读失败静默、界面「重连中」）；
	// connDisconnected 自动重连用尽/密码档案断线（空态给重连入口）。
	conn connState
	// connRev 通知连接状态变化：断线提示分散在主区/diff 列表/目录列表/
	// 顶栏四处，各视图订阅它重画，不借项目卡/树的扫描信号。
	connRev *ui.Signal[int]
	// reconnectGen 是重连世代，手动重连、换根与重连落地推进它，作废在途
	// 的迟到结果。transportGen 是连接世代：换根与重连落地推进，在途的
	// 文件/目录读取捕获它，落地不一致即作废——旧连接迟到的失败不能落到
	// 新连接的状态上（否则重连成功后还会弹一次旧连接的读错误）。
	reconnectGen int
	transportGen int
	// closed 是 tab/窗口已关闭标记：在途异步管线落地时据此作废并关闭
	// 连接——否则关 tab 时的在途建连会把连接注册、轮询启动泄漏在已移除
	// 的 workspace 上（连接永远不关、轮询永远不停）。唯一写点：shutdown。
	closed bool
	// restoreDial 标记在途建连来自重启恢复：失败的出口是提醒模态（重连/
	// 取消关 tab）而非选择页+直连模态——恢复的 tab 没有选择页上下文。
	// 落地即消费（成功/失败/作废都清），不跨建连存活。
	restoreDial bool
	// restoreFail 非空时挂恢复失败提醒模态：重连转连接模态（可解析根
	// 预填目标续接 pendingRoot），取消关 tab。
	restoreFail    *restoreFailInfo
	restoreFailRev *ui.Signal[int]
	// dialRemote 可替换的建连函数（测试注入）；nil 用默认。
	dialRemote func(*fsx.Remote, string, bool) (fsx.FS, error)
}

// leftViewKind 是工作区左栏视图：默认 diff；文件列表视图只在激活时挂载与读取目录。
type leftViewKind string

const (
	leftViewDiff  leftViewKind = "diff"
	leftViewFiles leftViewKind = "files"
)

// newWorkspace 构造初始 workspace（选择态）。侧栏选区经 newSelList
// （-1 起步，坑 11：零值 0 会让列表首行凭空选中并卡死滚轮）；历史页选区
// 是自成一套的 ui.List（非 sideRow 渲染），初值在此一并集中。
func newWorkspace(app *application) *workspace {
	ws := &workspace{
		app:               app,
		mode:              "pick",
		leftView:          leftViewDiff,
		leftViewSig:       ui.NewSignal(leftViewDiff),
		leftModeSig:       ui.NewSignal(leftModeTree),
		localDiffSig:      ui.NewSignal(0),
		now:               time.Now,
		rightCollapsedSig: ui.NewSignal(false),
		rev:               ui.NewSignal(0),
		recentRev:         ui.NewSignal(0),
		recentFilterRev:   ui.NewSignal(0),
		mainRev:           ui.NewSignal(0),
		mainTabSig:        ui.NewSignal(0),
		errRev:            ui.NewSignal(0),
		errOpenSig:        ui.NewSignal(false),
		connRev:           ui.NewSignal(0),
		restoreFailRev:    ui.NewSignal(0),
		scanningSig:       ui.NewSignal(false),
		leftSizeSig:       ui.NewSignal(float32(300)),
		rightSizeSig:      ui.NewSignal(float32(320)),
		diffv:             diffPane{ed: &editor.DiffState{}, mdScroll: ui.NewScrollState()},
		tree:              changeTreePane{rev: ui.NewSignal(0), rowsSig: ui.NewSignalFunc([]sideRow(nil), nil), flatRowsSig: ui.NewSignalFunc([]sideRow(nil), nil), layoutSig: ui.NewSignal(false), list: newSelList(), flatList: newSelList(), treeRootsSig: ui.NewSignalFunc([]*sideRow(nil), nil), expanded: ui.NewSet[string]()},
		hist:              historyPane{rev: ui.NewSignal(0), detailRev: ui.NewSignal(0), commitsSig: ui.NewSignalFunc([]git.CommitRow(nil), nil), splitSig: ui.NewSignal(float32(420)), sel: -1, showMerges: true, selSig: ui.NewSignal("")},
		dirs: dirPane{
			rev:          ui.NewSignal(0),
			cache:        map[string][]fsEntry{},
			loading:      map[string]bool{},
			fail:         map[string]string{},
			expanded:     map[string]bool{},
			rowsSig:      ui.NewSignalFunc([]sideRow(nil), nil),
			list:         newSelList(),
			treeRootsSig: ui.NewSignalFunc([]*sideRow(nil), nil),
			expandedSet:  ui.NewSet[string](),
		},
		search:       searchPane{rev: ui.NewSignal(0), openSig: ui.NewSignal(false), focusTick: ui.NewSignal(0), rowsSig: ui.NewSignalFunc([]sideRow(nil), nil), selList: newSelList(), treeRootsSig: ui.NewSignalFunc([]*sideRow(nil), nil), expandedSet: ui.NewSet[string]()},
		projects:     repoPane{rev: ui.NewSignal(0), structureRev: ui.NewSignal(0), scroll: ui.NewScrollState()},
		fetchAll:     fetchAllPane{rev: ui.NewSignal(0)},
		dirPick:      dirPicker{rev: ui.NewSignal(0), openRev: ui.NewSignal(0), listRev: ui.NewSignal(0), navRev: ui.NewSignal(0), fs: fsx.NewLocal(), textSig: ui.NewSignal(""), sel: ui.NewSignal("")},
		connect:      connectPane{rev: ui.NewSignal(0), openRev: ui.NewSignal(0)},
		servers:      serverPane{rev: ui.NewSignal(0), openRev: ui.NewSignal(0), listRev: ui.NewSignal(0)},
		serverRemove: serverRemovePane{rev: ui.NewSignal(0)},
		confirm:      confirmPane{rev: ui.NewSignal(0)},
		fs:           fsx.NewLocal(),
	}
	ws.modals.register(modalDirPick, ws.closeDirPickState)
	ws.modals.register(modalServers, ws.closeServersState)
	ws.modals.register(modalConnect, ws.closeConnectState)
	ws.modals.register(modalServerRemove, ws.closeServerRemoveState)
	ws.modals.register(modalConfirm, ws.closeConfirmState)
	return ws
}

// setMainTab 同步页面状态与 Tabs 信号；页面切换副作用也走 enterMainTab，
// 与 UI Tabs 触发的 Watch 共用同一条路径。
func (ws *workspace) setMainTab(v int) {
	ws.enterMainTab(v)
	ws.mainTabSig.Set(v)
}

// enterMainTab 应用页面切换：进历史页标记当前卡片滚入视区；回到工作区且
// 左栏为文件列表视图时统一激活目录刷新（历史页期间文件视图按隐藏处理，
// watch/poll 不重读目录）。
func (ws *workspace) enterMainTab(v int) {
	prev := ws.mainTab
	ws.mainTab = v
	if v == 1 {
		ws.projects.reveal = true
		bumpSig(&ws.projects.rev)
		// 卡片列表按结构信号重造；reveal 需要现有卡片重新执行滚入视区。
		bumpSig(&ws.projects.structureRev)
		return
	}
	if prev != v {
		ws.ensureDirView()
	}
}

// setLeftView 切换左栏视图：默认 diff 不读取目录，切到文件视图时才激活
// 目录数据（隐藏分支不构建，见 leftSidebarView）。
func (ws *workspace) setLeftView(view leftViewKind) {
	if ws.leftView == view {
		return
	}
	ws.leftView = view
	if view != leftViewFiles {
		ws.clearDirLocate()
	}
	// 先刷新目录派生/展开集合再发布视图信号：视图可能在 Set 时同步构建，
	// 初始 Watch 会拿集合与模型对账，过早构建会把刚展开的祖先误判为收起。
	if view == leftViewFiles {
		ws.ensureDirView()
	}
	if ws.leftViewSig != nil {
		ws.leftViewSig.Set(view)
	}
	ws.syncLeftModeSig()
}

// leftMode 是从 leftView/layout 派生的三档分段选中值。
func (ws *workspace) leftMode() int {
	if ws.leftView == leftViewFiles {
		return leftModeFiles
	}
	if ws.tree.layout {
		return leftModeList
	}
	return leftModeTree
}

func (ws *workspace) syncLeftModeSig() {
	if ws.leftModeSig == nil {
		ws.leftModeSig = ui.NewSignal(ws.leftMode())
		return
	}
	ws.leftModeSig.Set(ws.leftMode())
}

// setRightCollapsed 收起/展开右栏项目区：只写独立信号，不重建主内容；
// Split.Collapsed 保留右栏宽度与收起前的宽度供展开恢复。
func (ws *workspace) setRightCollapsed(collapsed bool) {
	if ws.rightCollapsed == collapsed {
		return
	}
	ws.rightCollapsed = collapsed
	if ws.rightCollapsedSig != nil {
		ws.rightCollapsedSig.Set(collapsed)
	}
}

// nowTime 读取本 workspace 的时钟（默认墙钟；测试可注入 tt.Now）。
func (ws *workspace) nowTime() time.Time {
	if ws.now != nil {
		return ws.now()
	}
	return time.Now()
}

// setScanning 是扫描态的唯一写点：同步纯 Go 镜像与刷新按钮信号。
// 同一状态重复设置不触发信号，避免重叠扫描开始/结束时无谓重建按钮。
func (ws *workspace) setScanning(on bool) {
	if ws.scanning == on {
		return
	}
	ws.scanning = on
	if ws.scanningSig != nil {
		ws.scanningSig.Set(on)
	}
}

// setMode 切换选择态/工作态。内容层只认 ws.rev，app.bump 只重建 tab 条，
// 两态路由必须自己 bump 内容；tab 标题也要跟着模式变。
func (ws *workspace) setMode(mode string) {
	ws.mode = mode
	ws.bumpView()
	if ws.app != nil {
		ws.app.bump()
	}
}

// bumpView 请求重建本 workspace 的视图。nil 安全。
// bumpMain 只重建主区路由；侧栏、项目卡、列表的滚动与状态保留。
func (ws *workspace) bumpMain() {
	if ws == nil {
		return
	}
	ws.mainRev.Set(ws.mainRev.Peek() + 1)
}

// openSettings 打开应用级设置模态（workspace 无 application 的 headless
// 场景 no-op）。
func (ws *workspace) openSettings() {
	if ws != nil && ws.app != nil {
		ws.app.openSettingsDialog()
	}
}

func (ws *workspace) bumpView() {
	if ws == nil {
		return
	}
	ws.rev.Set(ws.rev.Peek() + 1)
}

// bumpSig 是数据面板 rev 的统一写点。零值面板（测试直构与 fetchAllPane
// 零值起步）的 rev 在这里惰性创建——这是有意保留的可达路径，不是防御
// 兜底；workspace 级信号（rev/mainRev/mainTabSig）由 newWorkspace 统一
// 构造，不在惰性范围。
func bumpSig(sig **ui.Signal[int]) {
	if *sig == nil {
		*sig = ui.NewSignal(0)
	}
	(*sig).Set((*sig).Peek() + 1)
}

// bumpPanes 重建各数据面板，但不重建整个 workspace（不影响输入焦点）。
func (ws *workspace) bumpPanes() {
	if ws == nil {
		return
	}
	bumpSig(&ws.tree.rev)
	bumpSig(&ws.hist.rev)
	bumpSig(&ws.dirs.rev)
	bumpSig(&ws.search.rev)
	bumpSig(&ws.projects.rev)
}

// diffPrefs 是 diff 查看的全局偏好（布局/展开）：生产环境归
// application，所有 tab 读写同一份，显式切换时落盘 config.json；headless
// 测试没有应用壳，用本 workspace 自带的一份，读行为与单 tab 一致。
func (ws *workspace) diffPrefs() *store.DiffPrefs {
	if ws.app != nil {
		return &ws.app.cfg.Diff
	}
	return &ws.localDiff
}

// diffLayoutSignal 返回全局布局偏好的响应式来源：生产归 application，
// headless 归本 workspace 的 localDiffSig。
func (ws *workspace) diffLayoutSignal() *ui.Signal[int] {
	if ws.app != nil {
		return ws.app.diffLayoutSignal()
	}
	if ws.localDiffSig == nil {
		ws.localDiffSig = ui.NewSignal(ws.localDiff.Layout)
	}
	return ws.localDiffSig
}

// setDiffLayout 是全局布局偏好的唯一写点：同步配置、落盘与共享信号。
func (ws *workspace) setDiffLayout(v int) {
	if ws.diffPrefs().Layout != v {
		ws.diffPrefs().Layout = v
		if ws.app != nil {
			ws.app.saveConfig()
		}
	}
	ws.diffLayoutSignal().Set(v)
}

// tabTitle 是 tab 条与窗口标题共用的展示名：用户重命名优先，否则 work
// 态取根目录名、pick 态是入口页标题。
func (ws *workspace) tabTitle() string {
	if ws.tabMeta.name != "" {
		return ws.tabMeta.name
	}
	if ws.mode == "work" {
		return filepath.Base(ws.root)
	}
	return "新标签页"
}

// tabTooltip 是 tab 悬停概况：全路径 + 仓库/改动数量，错误标题追加一行。
// 生成的字符串每次构建随状态派生，不做缓存。
func (ws *workspace) tabTooltip() string {
	if ws.mode != "work" {
		return "新标签页 · 未选择目录"
	}
	body := fmt.Sprintf("%s\n%d 个仓库 · %d 个变更", ws.root, len(ws.repos), len(ws.changes))
	if ws.err != nil {
		body += "\n错误：" + ws.err.title
	}
	return body
}

// workView 是工作区态：顶栏（页面切换也在这里）+ 页面内容 + 右栏。
// 右栏只有项目卡，跨工作区/提交历史两页常驻且可收起（顶层 Split.Collapsed，
// 宽度保留）。工作区页左栏承载 diff（默认）/文件列表视图切换；历史页为
// 提交列表/详情，不涉及左栏文件视图。搜索浮层盖在整页之上（searchOverlay）。
func (ws *workspace) workView() {
	tk := appTokens()
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ws.topBarView(tk)
		// 占「剩余高度」必须用 Grow 而非 Fill：Fill 是父容器高度的 100%，
		// 加上顶栏后会基数超限，Split 的 min-content 又不许收缩，整页溢出
		// 窗口底部（Absolute 锚定的元素跟着出窗，List 视口高度失真）
		ui.Split(ws.rightSizeSig, func() {
			ui.TabPanels(ws.mainTabSig,
				func() {
					ui.Split(ws.leftSizeSig,
						func() { ws.leftSidebarView() },
						func() { ws.mainView() }).Key("sidebar-split-left").
						Style(s.Width(s.Fill), s.Height(s.Fill))
				},
				ws.historyView)
		}, func() {
			// 收起时不挂载项目卡子树：卡片侧 Watch/分支状态补读随之停止；
			// Go 侧状态（当前项目/滚动/结果）保留，展开后重新挂载。
			ui.Show(func() bool { return !ws.rightCollapsedSig.Get() }, func() {
				ws.projectSidebarView()
			})
		}).Second().Collapsed(ws.rightCollapsedSig).Key("page-split").
			Style(s.Width(s.Fill), s.Grow(1))
		// 搜索浮层与窗口快捷键：焦点在任何位置都能唤出（见 searchOverlay）
		ws.searchOverlay()
	})
}

// searchEntryView 是顶栏的搜索入口：放大镜 icon，点击唤出搜索浮层。
// 快捷键提示进 tooltip（键盘路径有窗口级快捷键承担，不占顶栏文字）。
func (ws *workspace) searchEntryView() {
	tk := appTokens()
	tip := "搜索工作区 (" + ui.ShortcutText(ui.Cmd|ui.Shift, ui.KeyF) + ")"
	iconButton(tk, "open-search", "搜索文件与内容", tip, false, toolbarIconInset, drawSearchIcon).OnClick(func() {
		ws.openSearch()
	})
}

// refreshButtonView 是顶栏刷新按钮：扫描/刷新在途时换成转圈并禁用，
// 防止重复点击；空闲时恢复静态刷新图标。信号只驱动禁用态与图标绘制，
// 不重建按钮节点，动画帧由 Draw 自己请求。
func (ws *workspace) refreshButtonView(tk tokens) {
	iconButton(tk, "refresh", "刷新", "刷新", ws.scanningSig.Get, toolbarIconInset, func(p *ui.Painter, r ui.Rect, color s.Color) {
		if !p.Disabled() || p.ReduceMotion() {
			drawRefreshIcon(p, r, color)
			return
		}
		p.AnimationFrame()
		phase := float32(p.Now().UnixMilli()%refreshSpinPeriodMs) / refreshSpinPeriodMs * 360
		center := r.Center()
		// 转圈是状态指示，保留常规图标色；禁用仍由 Disabled 拦截点击。
		p.Transform(ui.Rotation(phase).Around(center.X, center.Y), func() {
			p.Icon(icRefresh, r, tk.Muted)
		})
	}).DimDisabled(false).Busy(ws.scanningSig.Get).OnClick(func() {
		ws.refresh()
	})
}

// refreshSpinPeriodMs 是刷新图标转一圈的周期（毫秒）。
const refreshSpinPeriodMs = 900

// topBarView 是顶栏：导航与动作靠左（远离窗口右侧控制按钮，tooltip 不被
// 遮挡），项目名加重 + 完整路径弱化随其后（两级定位，长路径中截）。最右
// 是右栏项目区显示/隐藏按钮（工作区与历史页共用顶栏）。全部 fetch 归右栏
// 项目区头行，这里只留页面切换、搜索与刷新。
func (ws *workspace) topBarView(tk tokens) {
	ui.Row().Style(s.Width(s.Fill), s.Height(44), s.Padding(0, 12), s.Gap(10), s.Align(s.Center), s.Background(tk.Surface)).Children(func() {
		ui.Tabs(ws.mainTabSig, "工作区", "提交历史").Key("main-tab")
		// 导航与动作的分组线：页面切换是导航，之后是动作区，混排时语义不清
		ui.Box().Style(s.Width(1), s.Height(16), s.Background(tk.Border), s.NoShrink(true))
		ws.searchEntryView()
		ws.refreshButtonView(tk)
		iconButton(tk, "settings", "设置", "设置", false, toolbarIconInset, drawSettingsIcon).OnClick(func() {
			ws.openSettings()
		})
		// 路径与动作之间再分一组：左边是操作，右边是当前项目位置
		ui.Box().Style(s.Width(1), s.Height(16), s.Background(tk.Border), s.NoShrink(true))
		// 路径末段已是项目名（tab 标题也同源），不再重复显示 basename；
		// ClipX 放弃 min-content 地板，过长时中截并配完整路径 tooltip；
		// Spacer 把右栏开关钉到最右
		ui.Text(ws.root).Style(s.Font(monoFont()), s.FontSize(tk.FontSM), s.TextColor(tk.Muted), s.SingleLine(true), s.Overflow(s.ClipX)).TruncateMiddle().Tooltip(ws.root)
		ws.remoteConnBadge(tk)
		ui.Spacer()
		ws.sidebarToggleView(tk)
	})
}

// remoteConnBadge 是顶栏的连接状态徽标：断线/重连中在路径后即时可见，
// 不依赖主区空态（打开着 diff/文件时主区仍显示上一版内容）。绑定
// connRev：连接状态是传输层横切状态，不借项目卡/树的扫描信号刷新。
func (ws *workspace) remoteConnBadge(tk tokens) {
	if ws.remote == nil {
		return
	}
	// 固定宽槽位：连接状态出现/消失不挤压左侧路径，顶栏布局稳定。
	ui.Row().Style(s.Width(124), s.Height(24), s.NoShrink(true), s.Align(s.Center), s.Justify(s.End), s.Gap(5), s.Overflow(s.ClipX)).Children(func() {
		ui.DynamicOn(ws.connRev.Get, func(int) {
			switch {
			case ws.conn == connReconnecting:
				ui.Row().Style(s.Gap(5), s.Align(s.Center), s.NoShrink(true)).Children(func() {
					ui.Spinner().Style(s.Width(12), s.Height(12))
					ui.Text("重连中…").Style(s.FontSize(tk.FontXS), s.TextColor(tk.Muted), s.SingleLine(true))
				})
			case ws.conn == connDisconnected:
				ui.Row().Style(s.Gap(5), s.Align(s.Center), s.NoShrink(true)).Children(func() {
					ui.Text(connDownTitle).Style(s.FontSize(tk.FontXS), s.TextColor(tk.Danger), s.SingleLine(true))
					ui.ButtonBase().Label(connReconnectLabel).OnClick(func() { ws.reconnectManually() }).
						Style(s.Padding(2, 6), s.Radius(tk.BadgeRadius), s.Hover(s.Background(tk.SurfaceHover))).Children(func() {
						ui.Text(connReconnectLabel).Style(s.FontSize(tk.FontXS), s.TextColor(tk.Accent), s.SingleLine(true))
					})
				})
			}
		})
	})
}

// sidebarToggleView 是顶栏最右的右栏项目区显示/隐藏图标按钮：文案与图标
// 随收起状态刷新，只写独立 signal（不重建主内容），工作区/历史页共用。
func (ws *workspace) sidebarToggleView(tk tokens) {
	ui.DynamicOn(ws.rightCollapsedSig.Get, func(collapsed bool) {
		label := "隐藏项目栏"
		if collapsed {
			label = "显示项目栏"
		}
		iconButton(tk, "toggle-project-sidebar", label, label, false, toolbarIconInset, drawPanelRightIcon).OnClick(func() {
			ws.setRightCollapsed(!collapsed)
		})
	})
}

// panelHeader 是侧栏面板头行：归属标识 + 范围统计。stats 是绑定函数，
// 可在里面读面板 rev（扫描态与计数随扫描完成更新）；tail 是行尾控件。
func panelHeader(tk tokens, label string, stats func() string, tail func()) {
	ui.Row().Style(s.Width(s.Fill), s.Height(30), s.Padding(tk.Space(1.5), tk.ScrollbarGutter, 0, tk.ScrollbarGutter), s.Gap(tk.Space(1.5)), s.Align(s.Center)).Children(func() {
		ui.Text(label).Style(s.FontSize(tk.FontSM), s.FontWeight(600), s.TextColor(tk.Muted))
		if stats != nil {
			ui.Text(stats).Style(s.FontSize(tk.FontXS), s.TextColor(tk.Muted))
		}
		ui.Spacer()
		if tail != nil {
			tail()
		}
	})
}

// leftSidebarView 是左栏：diff 视图（默认）与文件列表视图共用；头行右上角
// 放文件/diff 切换，diff 内保留原树/列表布局图标按钮。ui.Show 只执行激活
// 分支的闭包，隐藏视图不构建列表、空态与其信号订阅，也不触发目录读取。
func (ws *workspace) leftSidebarView() {
	tk := appTokens()
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(tk.Background)).Children(func() {
		ws.leftSidebarHeader(tk)
		ui.Column().Style(s.Width(s.Fill), s.Grow(1)).Children(func() {
			ui.Show(func() bool { return ws.leftViewSig.Get() == leftViewFiles }, func() {
				ws.renderDirPane()
			}, func() {
				ws.renderDiffPane()
			})
		})
	})
}

// leftSidebarHeader 统一左栏头行：标签/改动统计 + 三档分段控件（diff树 /
// diff列表 / 目录）替代原两个 icon 按钮；模式变化同时驱动左栏内容分支。
func (ws *workspace) leftSidebarHeader(tk tokens) {
	// 只按文件/ diff 两个页头分支重建；diff 内树/列表切换由 leftModeSig 绑定，
	// 不重造头行与分段控件，焦点保持在原控件。
	ui.DynamicOn(func() bool { return ws.leftViewSig.Get() == leftViewFiles }, func(files bool) {
		if files {
			panelHeader(tk, "文件", nil, func() { ws.leftViewSegment(tk) })
			return
		}
		// diff 视图：归属标识 + 文件数 + 行数增删（绿加/红减）+ 三档控件
		ui.Row().Style(s.Width(s.Fill), s.Height(30), s.Padding(tk.Space(1.5), tk.ScrollbarGutter, 0, tk.ScrollbarGutter), s.Gap(tk.Space(1.5)), s.Align(s.Center)).Children(func() {
			ui.Text("diff").Style(s.FontSize(tk.FontSM), s.FontWeight(600), s.TextColor(tk.Muted))
			ui.Row().Style(s.Gap(tk.Space(1)), s.Align(s.Center)).Children(func() {
				ui.Text(func() string {
					ws.tree.rev.Get()
					return fmt.Sprintf("%d", len(ws.changes))
				}).Style(s.FontSize(tk.FontXS), s.TextColor(tk.Muted))
				ui.Text(func() string {
					ws.tree.rev.Get()
					added, _ := ws.diffLineTotals()
					return fmt.Sprintf("+%d", added)
				}).Style(s.FontSize(tk.FontXS), s.TextColor(tk.StatusAdd))
				ui.Text(func() string {
					ws.tree.rev.Get()
					_, deleted := ws.diffLineTotals()
					return fmt.Sprintf("-%d", deleted)
				}).Style(s.FontSize(tk.FontXS), s.TextColor(tk.StatusDel))
			})
			ui.Spacer()
			ws.leftViewSegment(tk)
		})
	})
}

// diffLineTotals 汇总当前改动模型各分区条目的新增/删除行数。
func (ws *workspace) diffLineTotals() (added, deleted int) {
	for i := range ws.changes {
		added += ws.changes[i].Added
		deleted += ws.changes[i].Deleted
	}
	return added, deleted
}

// openDiffID 是 diff 列表里打开中的会话所在行的 id；openFileID 是目录树与
// 搜索结果里的（只读文件查看，或目录入口带改动文件分流出的 diff）。行
// 高亮跟随打开中的会话而不跟随点击——点击选区是瞬时的（treeList），高亮
// 若由选区承载，会话在别处被关（reconcile）后就成了无会话的幽灵选中。
func (ws *workspace) openDiffID() string {
	if ws.diffv.open == nil {
		return ""
	}
	return fileID(*ws.diffv.open)
}

func (ws *workspace) openFileID() string {
	if ws.dirs.file != nil {
		return ws.dirs.file.abs
	}
	if ws.diffv.open != nil && ws.diffv.fromDir {
		return ws.diffv.target()
	}
	return ""
}

// isOpenFile/isOpenDiff 给侧栏行高亮提供绑定：打开/关闭内容只 bump
// mainRev，行样式必须在绑定时重读，否则高亮停在构建时的旧会话。
func (ws *workspace) isOpenFile(id string) bool {
	ws.mainRev.Get()
	return ws.openFileID() == id
}

func (ws *workspace) isOpenDiff(id string) bool {
	ws.mainRev.Get()
	return ws.openDiffID() == id
}

// renderDirPane 是左栏文件列表视图主体：真实文件树（拍平行 + 原生 List，
// treeList + sideRowView）。只在左栏切到文件视图时由 ui.Show 挂载，不显示时
// 不创建列表、空态与其信号订阅。
func (ws *workspace) renderDirPane() {
	// 根目录读取失败时即使缓存里还有上一版行，也要让错误空态接管：
	// 失败不覆盖缓存，但继续显示旧内容会掩盖目录已经读不了的事实。
	// 两个条件都先求值：短路会让 Show 不订阅 rowsSig，错误恢复后不切回列表。
	ui.Show(func() bool {
		rows := ws.dirs.rowsSig.Get()
		failed := ws.dirs.fail[ws.root] != ""
		return !failed && len(rows) > 0
	}, func() {
		ui.Watch(func() string { return setKeySignature(ws.dirs.expandedSet) }, func(string, string) {
			ws.syncDirExpanded()
		})
		list := sideTree(&ws.dirs.list, "dir-tree", "目录", func() []*sideRow {
			return ws.dirs.treeRootsSig.Get()
		}, ws.dirs.expandedSet, func() []sideRow { return ws.dirs.rowsSig.Peek() }, func(sr *sideRow, tr ui.TreeRow) {
			sideTreeRowView(tr, sr, func() bool { return ws.isOpenFile(sr.id) }, ws.rowMenu(*sr), nil)
		}, func(sr *sideRow) {
			if sr.branch {
				ws.toggleDir(sr.id)
			} else {
				ws.openFile(sr.id)
			}
		})
		// AfterFrame 在分支存活期间每帧运行；目录的异步加载/刷新落地后，
		// 目标行出现即由 consume 滚动并选中，无 pending 时 consume 直接返回。
		ui.AfterFrame(func() { ws.consumeDirLocate(list) })
	}, func() {
		ui.DynamicOn(func() bool {
			ws.dirs.rev.Get()
			return ws.scanningSig.Get()
		}, func(scanning bool) {
			ui.DynamicOn(ws.connRev.Get, func(int) {
				switch {
				case ws.conn.down():
					remoteDisconnectState(ws)
				case ws.connecting:
					emptyState("连接远程中…", "")
				case ws.dirs.fail[ws.root] != "" && !scanning:
					emptyState("无法读取目录", ws.dirs.fail[ws.root])
				case ws.dirs.loading[ws.root]:
					emptyState("加载中…", "")
				case scanning:
					// 扫描中只由顶栏刷新按钮呈现，内容区留空。
				default:
					emptyState("空目录", "")
				}
			})
		})
	})
}

// renderDiffPane 是左栏主体：改动层级树 / 平铺列表（同一模式：拍平行 +
// 原生 List，差别在数据适配与选中动作）。
func (ws *workspace) renderDiffPane() {
	empty := func() {
		ui.DynamicOn(func() bool {
			ws.tree.rev.Get()
			return ws.scanningSig.Get()
		}, func(scanning bool) {
			ui.DynamicOn(ws.connRev.Get, func(int) {
				switch {
				case ws.conn.down():
					remoteDisconnectState(ws)
				case scanning && len(ws.repos) == 0:
					// 扫描中只由顶栏刷新按钮呈现，内容区留空。
				case len(ws.repos) == 0:
					emptyState("没有找到 git 仓库", "")
				case len(ws.changes) == 0:
					emptyState("无改动", "")
				}
			})
		})
	}
	ui.Show(func() bool { return ws.tree.layoutSig.Get() }, func() {
		ui.Show(func() bool { return len(ws.tree.flatRowsSig.Get()) > 0 }, func() {
			treeList(&ws.tree.flatList, "flat-list", "改动列表", ws.tree.flatRowsSig, ws.tree.flatRowsSig.Peek, func(sr sideRow, r ui.ListRow) {
				sideRowView(r, sr, func() bool { return ws.isOpenDiff(sr.id) }, func() {
					if sr.header {
						ws.toggleGroup(sr.id)
					}
				}, ws.diffRowMenu(sr), nil)
			}, func(sr sideRow) {
				// 列表布局只有组标题与叶子行；文件行 id 与树文件行同 id（fileID），
				// 经 tree.index 取改动，不依赖 flat 下标与行集对齐
				if sr.header {
					ws.toggleGroup(sr.id)
				} else if item := ws.tree.index[sr.id]; item != nil && item.change != nil {
					ws.openDiff(*item.change)
				}
			})
		}, empty)
	}, func() {
		ui.Show(func() bool { return len(ws.tree.rowsSig.Get()) > 0 }, func() {
			ui.Watch(func() string { return setKeySignature(ws.tree.expanded) }, func(string, string) {
				ws.syncChangeExpanded()
			})
			sideTree(&ws.tree.list, "changes-tree", "改动", func() []*sideRow {
				return ws.tree.treeRootsSig.Get()
			}, ws.tree.expanded, func() []sideRow { return ws.tree.rowsSig.Peek() }, func(sr *sideRow, tr ui.TreeRow) {
				sideTreeRowView(tr, sr, func() bool { return ws.isOpenDiff(sr.id) }, ws.diffRowMenu(*sr), nil)
			}, func(sr *sideRow) {
				switch {
				case sr.header:
					ws.toggleGroup(sr.id)
				case sr.branch:
					ws.toggleChange(sr.id)
				default:
					if item := ws.tree.index[sr.id]; item != nil && item.change != nil {
						ws.openDiff(*item.change)
					}
				}
			})
		}, empty)
	})
}

// mainView 是工作区页的主区：按打开内容路由（页面切换在顶栏）。
func (ws *workspace) mainView() {
	ui.DynamicOn(ws.mainRev.Get, func(int) {
		switch {
		case ws.diffv.open != nil:
			ws.diffView()
		case ws.dirs.file != nil:
			ws.fileMainView()
		default:
			ws.landingView()
		}
	})
}

// landingView 是未打开 diff/文件时的主区：空态提示。
// 不做提交功能，这里没有提交框。
func (ws *workspace) landingView() {
	// scanning/repos/changes 是普通字段：扫描开始/结束经 bumpPanes 推进面板
	// rev，这里订阅它和扫描信号，才能把扫描占位换回结果空态。
	ui.DynamicOn(func() bool {
		ws.tree.rev.Get()
		return ws.scanningSig.Get()
	}, func(scanning bool) {
		ui.DynamicOn(ws.connRev.Get, func(int) {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(4)).Children(func() {
				switch {
				case ws.conn.down():
					remoteDisconnectState(ws)
				case scanning:
					// 扫描中只由顶栏刷新按钮呈现，内容区留空。
				case len(ws.repos) == 0:
					emptyState("没有找到 git 仓库", "换一个目录重新扫描")
				case len(ws.changes) == 0:
					emptyState("工作区干净", "所有仓库都没有未提交的改动")
				default:
					emptyState("点击左侧文件查看", "")
				}
			})
		})
	})
}

// view 是 tab 的根视图：按两态路由。
func (ws *workspace) view() {
	ui.Watch(ws.mainTabSig.Get, func(v, _ int) {
		if v == 1 {
			// 页面可能早已建好：切到历史页时再补一次触发；Post 让 headless
			// 的同步加载发生在本次构建/事件之后。
			ui.Current().Post(func() { ws.ensureHistoryLoaded() })
		}
		if v == ws.mainTab {
			return
		}
		ws.enterMainTab(v)
	})
	switch ws.mode {
	case "work":
		ws.workView()
	default:
		ws.pickView()
	}
	// 目录选择器与连接模态挂在工作区视图旁：与内容同一重建层，测试复刻
	// app.content 的层数时自然可见
	dirPickDialog(ws)
	serversDialog(ws)
	serverRemoveDialog(ws)
	connectDialog(ws)
	restoreFailDialog(ws)
	confirmDialog(ws)
}
