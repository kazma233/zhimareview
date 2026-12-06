package main

import (
	"context"
	"fmt"
	"path/filepath"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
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
	// blurPending/blurAt 把「失焦提交」推迟一拍：失焦发生在按下另一控件
	// 的那一帧，若同帧收窄 tab，释放事件会落空、点击丢给空白（实测）。
	blurPending bool
	blurAt      time.Time
	// width 是上一帧非编辑态的 tab 宽度：重命名输入框按它收窄，避免提交
	// 时 tab 收窄、后面的 tab 横向跳动（点击因此落空）。
	width float32
}

// workspace 是一个 tab 的完整状态。单窗多 tab 模型下每个 tab 独立持有
// 一个 workspace，互不共享可变状态；跨 tab 共享的只有最近目录列表与会话
// （internal/store），归 application 编排。
// 结构按归属分区：根层是队列/两态/扫描模型与横切开关，四个视图分区
// （tree/diffv/hist/dirs，类型声明在各视图文件）各自只被自己的渲染与
// 派生写；跨分区写点以 ws.hist.xxx 的形式显式可见。
type workspace struct {
	// app 是应用壳（窗口与主线程队列的归属方）；nil（headless 测试）=
	// 没有窗口，窗口副作用跳过
	app *application
	// post 把函数投递到主线程队列执行，绑定点在 bindWindow/newTabWorkspace；
	// nil（headless 测试）= 没有队列，管线整条同步执行（见 loadAsync）
	post func(func())

	// mode 是 tab 的两态：选目录（pick）或工作区（work）。
	// pick 是初始态；选定目录后进入 work。
	mode    string
	root    string
	recent  []string
	tabMeta tabMeta
	// err 是横切错误反馈：写点在各管线的失败分支（runWrite/各 apply），
	// 成功路径清空；以弹窗呈现（errdialog.go），不占布局
	err     *errInfo
	errOpen bool
	// errSeen 是错误是否已被用户看过：未读时 tab 上有红点标记，
	// 用户看过弹窗（关闭/切走 tab）后消失
	errSeen bool
	// lastRefresh 是上次重扫时间：切 tab / 窗口获得焦点的重扫按它节流
	lastRefresh time.Time
	scanning    bool
	// fetchAll 是顶栏「全部 fetch」的在途状态与进度模态：running 与单仓库
	// fetch/pull 互斥，避免同一仓库的并发 git 写操作；展示细节见 remote.go
	fetchAll fetchAllPane

	// 扫描模型：全工作区共享的数据；两条生产者写入（rescan 全量、watch 增量合并）
	repos   []git.Repo
	changes []git.Change
	// changeByAbs 是模型派生索引（abs = RepoPath/Path → 改动），随
	// rebuildDerived 重建（buildChangeByAbs），供目录模式与文件查看 O(1) 查表
	changeByAbs map[string]*git.Change
	activeRepo  string // 当前仓库：扫描默认值/历史页数据源/目录点击联动三方共享

	// 横切路由与开关
	mainTab  int // 0=工作区 1=提交历史（全页切换）
	leftSize float32
	// rightSize 是右栏（目录树）宽度：SplitSecond 把 Split 的 size 绑到
	// 第二格（右栏在窗口末尾，第一格主区占剩余）
	rightSize float32
	mdPreview bool             // Markdown 预览（文件查看与 diff 共用开关）
	mdOpts    markdown.Options // Markdown 预览配置（LoadImage 随打开的文件更新）
	// localDiff 是 headless（无 application）时的全局 diff 偏好落点；
	// 生产环境读写 application.cfg.Diff（见 diffPrefs）
	localDiff   store.DiffPrefs
	watchCancel context.CancelFunc
	// collectInFlight 标记 watch 增量采集在途：提示间隔（300ms 合批）可能短于
	// 一轮 git status（大仓库 + 杀软逐进程扫描），重叠轮次并发跑同一仓库的
	// status 会互相撞 index.lock，刷新全部失败后 index 缓存建立不起来，每轮
	// 都退化成全量扫描的最贵路径。在途时把受影响仓库并入 collectPending，
	// 由 applyCollectChanges 落地后统一补采一轮。
	collectInFlight bool
	collectPending  map[string]bool

	// 视图分区（值字段，永远在场；字段与其唯一写点见各分区类型）
	tree   changeTreePane
	diffv  diffPane
	hist   historyPane
	dirs   dirPane
	search searchPane
}

// newWorkspace 构造初始 workspace（选择态）。侧栏选区经 newSelList
// （-1 起步，坑 11：零值 0 会让列表首行凭空选中并卡死滚轮）；历史页选区
// 是自成一套的 ui.List（非 sideRow 渲染），初值在此一并集中。
func newWorkspace(app *application) *workspace {
	return &workspace{
		app:       app,
		mode:      "pick",
		leftSize:  300,
		rightSize: 280,
		tree:      changeTreePane{list: newSelList(), flatList: newSelList()},
		hist:      historyPane{split: 500, sel: -1},
		dirs:      dirPane{list: newSelList()},
		search:    searchPane{selList: newSelList()},
	}
}

// diffPrefs 是 diff 查看的全局偏好（布局/展开/查看 diff）：生产环境归
// application，所有 tab 读写同一份，显式切换时落盘 config.json；headless
// 测试没有应用壳，用本 workspace 自带的一份，读行为与单 tab 一致。
func (ws *workspace) diffPrefs() *store.DiffPrefs {
	if ws.app != nil {
		return &ws.app.cfg.Diff
	}
	return &ws.localDiff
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

// tabTooltip 是 tab 悬停概况：全路径 + 仓库/改动数量，扫描中替代计数，
// 错误标题追加一行。生成的字符串每帧随状态派生，不做缓存。
func (ws *workspace) tabTooltip() string {
	if ws.mode != "work" {
		return "新标签页 · 未选择目录"
	}
	body := ws.root
	if ws.scanning {
		body += "\n扫描中…"
	} else {
		body += fmt.Sprintf("\n%d 个仓库 · %d 处改动", len(ws.repos), len(ws.changes))
	}
	if ws.err != nil {
		body += "\n错误：" + ws.err.title
	}
	return body
}

// workView 是工作区态：顶栏（页面切换也在这里）+ 下方整页。
// 工作区页是三栏：diff 列表靠左、主区居中、目录树靠右（各自面板头行标识
// 归属）；提交历史是全宽独立页。搜索浮层盖在整页之上（searchOverlay）。
func (ws *workspace) workView(c *ui.Context) {
	tk := appTokens(c)
	ui.Column(c).Fill().Children(func() {
		ws.topBarView(c, tk)
		if ws.mainTab == 0 {
			// 占「剩余高度」必须用 Grow 而非 Fill：Fill 是父容器高度的 100%，
			// 加上顶栏后会基数超限，Split 的 min-content 又不许收缩，整页溢出
			// 窗口底部（Absolute 锚定的元素跟着出窗，List 视口高度失真）
			// 外层 Split 的 size 是左栏；内层经 SplitSecond 把 size 绑到右栏
			//（右栏在窗口末尾，主区占第一格的剩余）
			ui.Split(c.Key("sidebar-split-left"), &ws.leftSize, func() { ws.diffSidebarView(c) },
				func() {
					ui.Split(c.Key("sidebar-split-right"), &ws.rightSize, func() { ws.mainView(c) },
						func() { ws.dirSidebarView(c) }).SplitSecond().Fill()
				}).FillWidth().Grow(1)
		} else {
			ws.historyView(c)
		}
		// 搜索浮层与窗口快捷键：焦点在任何位置都能唤出（见 searchOverlay）
		ws.searchOverlay(c)
	})
}

// searchEntryView 是顶栏的搜索入口：放大镜 icon，点击唤出搜索浮层。
// 快捷键提示进 tooltip（键盘路径有窗口级快捷键承担，不占顶栏文字）。
func (ws *workspace) searchEntryView(c *ui.Context) {
	tk := appTokens(c)
	tip := "搜索工作区 (" + ui.ShortcutText(ui.Ctrl|ui.Shift, ui.KeyF) + ")"
	if iconButton(c, tk, "open-search", "搜索文件与内容", tip, false, toolbarIconInset, drawSearchIcon).Clicked() {
		ws.openSearch()
	}
}

// topBarView 是顶栏：导航与动作靠左（远离窗口右侧控制按钮，tooltip 不被
// 遮挡），项目名加重 + 完整路径弱化随其后（两级定位，长路径中截）。
func (ws *workspace) topBarView(c *ui.Context, tk tokens) {
	ui.Row(c).FillWidth().Height(36).Padding(0, 12).Gap(10).AlignItems(ui.Center).Background(tk.Surface).Children(func() {
		ui.Tabs(c.Key("main-tab"), &ws.mainTab, "工作区", "提交历史")
		// 导航与动作的分组线：页面切换是导航，之后是动作区，混排时语义不清
		ui.Box(c).Width(1).Height(16).Background(tk.Border).Shrink(0)
		ws.searchEntryView(c)
		// 文案不随状态改；运行中点击重新打开进度模态，不重复发起 fetch。
		busy := ws.hist.remoteBusy != "" || len(ws.repos) == 0
		if iconButton(c, tk, "fetch-all", "全部 fetch", "全部 fetch", busy, toolbarIconInset, drawFetchIcon).Clicked() {
			ws.fetchAllRepos()
		}
		if iconButton(c, tk, "refresh", "刷新", "刷新", false, toolbarIconInset, drawRefreshIcon).Clicked() {
			ws.refresh()
		}
		// 路径与动作之间再分一组：左边是操作，右边是当前项目位置
		ui.Box(c).Width(1).Height(16).Background(tk.Border).Shrink(0)
		// 路径末段已是项目名（tab 标题也同源），不再重复显示 basename；
		// 不用 Grow 占中间，ClipX 放弃 min-content 地板，过长时中截
		ui.Text(c, ws.root).Font(monoFont()).FontSize(tk.FontSM).TextColor(tk.Muted).SingleLine().TruncateMiddle().ClipX()
	})
}

// panelHeader 是两个侧栏共用的面板头行：归属标识 + 范围统计。统计从顶栏
// 拆到这里——改动数归 diff 栏、仓库数归目录栏，各归其位；扫描态见 panelStats。
func panelHeader(c *ui.Context, tk tokens, label, stats string, tail func()) {
	ui.Row(c).FillWidth().Height(30).
		Padding(tk.Space(1.5), tk.Space(3), 0, tk.Space(2.5)).Gap(tk.Space(1.5)).
		AlignItems(ui.Center).Children(func() {
		ui.Text(c, label).FontSize(tk.FontSM).FontWeight(600).TextColor(tk.Muted)
		if stats != "" {
			ui.Text(c, stats).FontSize(tk.FontXS).TextColor(tk.Muted)
		}
		ui.Spacer(c)
		if tail != nil {
			tail()
		}
	})
}

// panelStats 是面板头行的计数文案：首次扫描（尚无仓库）显示占位；已有模型
// 的重扫保留上一版计数并标「刷新中…」；非扫描直接返回计数。
func (ws *workspace) panelStats(count string) string {
	switch {
	case ws.scanning && len(ws.repos) == 0:
		return "扫描中…"
	case ws.scanning:
		return count + " · 刷新中…"
	default:
		return count
	}
}

// diffSidebarView 是左栏：diff 列表（层级树/平铺列表，布局图标按钮在头行）。
func (ws *workspace) diffSidebarView(c *ui.Context) {
	tk := appTokens(c)
	ui.Column(c).Fill().Background(tk.Background).Children(func() {
		stats := ws.panelStats(fmt.Sprintf("%d", len(ws.changes)))
		panelHeader(c, tk, "diff", stats, func() { layoutToggle(c, &ws.tree.layout) })
		ui.Column(c).FillWidth().Grow(1).Children(func() {
			ws.renderDiffPane(c)
		})
	})
}

// dirSidebarView 是右栏：目录列表（真实文件树）。
func (ws *workspace) dirSidebarView(c *ui.Context) {
	tk := appTokens(c)
	ui.Column(c).Fill().Background(tk.Background).Children(func() {
		stats := ""
		if ws.scanning || len(ws.repos) > 0 {
			stats = ws.panelStats(fmt.Sprintf("%d 仓库", len(ws.repos)))
		}
		panelHeader(c, tk, "目录", stats, nil)
		ui.Column(c).FillWidth().Grow(1).Children(func() {
			ws.renderDirPane(c)
		})
	})
}

// openDiffID 是 diff 列表里打开中的会话所在行的 id；openFileID 是目录树与
// 搜索结果里的（只读文件查看，或「查看 diff」分流出的目录入口 diff）。行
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

// renderDirPane 是右栏主体：真实文件树（拍平行 + 原生 List，treeList +
// sideRowView）。搜索不再接管这里：浮层有自己的结果区。
func (ws *workspace) renderDirPane(c *ui.Context) {
	if msg := ws.dirs.fail[ws.root]; msg != "" && !ws.scanning {
		emptyState(c, "无法读取目录", msg)
		return
	}
	if len(ws.dirs.rows) == 0 && !ws.scanning {
		emptyState(c, "加载中…", "")
		return
	}
	rows := ws.dirs.rows
	openID := ws.openFileID()
	if row, ok := treeList(c, &ws.dirs.list, "dir-tree", rows, func(r ui.ListRow) {
		sideRowView(r, rows[r.Index], rows[r.Index].id == openID, func() { ws.toggleDir(rows[r.Index].id) },
			ws.rowMenu(r.Context, rows[r.Index]))
	}); ok {
		if row.branch {
			ws.toggleDir(row.id)
		} else {
			ws.openFile(row.id)
		}
	}
}

// renderDiffPane 是左栏主体：改动层级树 / 平铺列表（同一模式：拍平行 +
// 原生 List，差别在数据适配与选中动作）。
func (ws *workspace) renderDiffPane(c *ui.Context) {
	switch {
	case ws.scanning && len(ws.repos) == 0:
		emptyState(c, "扫描中…", "")
	case len(ws.repos) == 0:
		emptyState(c, "没有找到 git 仓库", "")
	case len(ws.changes) == 0:
		emptyState(c, "无改动", "")
	case ws.tree.layout:
		rows := ws.tree.flatRows
		openID := ws.openDiffID()
		if row, ok := treeList(c, &ws.tree.flatList, "flat-list", rows, func(r ui.ListRow) {
			sideRowView(r, rows[r.Index], rows[r.Index].id == openID, func() {}, ws.rowMenu(r.Context, rows[r.Index]))
		}); ok {
			// 列表布局只有组标题与叶子行；文件行 id 与树文件行同 id（fileID），
			// 经 tree.index 取改动，不依赖 flat 下标与行集对齐
			if row.header {
				ws.toggleGroup(row.id)
			} else if item := ws.tree.index[row.id]; item != nil && item.change != nil {
				ws.openDiff(*item.change)
			}
		}
	default:
		rows := ws.tree.rows
		openID := ws.openDiffID()
		if row, ok := treeList(c, &ws.tree.list, "changes-tree", rows, func(r ui.ListRow) {
			sideRowView(r, rows[r.Index], rows[r.Index].id == openID, func() { ws.toggleChange(rows[r.Index].id) },
				ws.rowMenu(r.Context, rows[r.Index]))
		}); ok {
			switch {
			case row.header:
				ws.toggleGroup(row.id)
			case row.branch:
				ws.toggleChange(row.id)
			default:
				if item := ws.tree.index[row.id]; item != nil && item.change != nil {
					ws.openDiff(*item.change)
				}
			}
		}
	}
}

// mainView 是工作区页的主区：按打开内容路由（页面切换在顶栏）。
func (ws *workspace) mainView(c *ui.Context) {
	switch {
	case ws.diffv.open != nil:
		ws.diffView(c)
	case ws.dirs.file != nil:
		ws.fileMainView(c)
	default:
		ws.landingView(c)
	}
}

// landingView 是未打开 diff/文件时的主区：空态提示。
// 不做提交功能，这里没有提交框。
func (ws *workspace) landingView(c *ui.Context) {
	ui.Column(c).Fill().Center().Gap(4).Children(func() {
		switch {
		case len(ws.repos) == 0 && !ws.scanning:
			emptyState(c, "没有找到 git 仓库", "换一个目录重新扫描")
		case len(ws.changes) == 0 && !ws.scanning:
			emptyState(c, "工作区干净", "所有仓库都没有未提交的改动")
		default:
			emptyState(c, "点击左侧文件查看", "")
		}
	})
}

// view 是 tab 的根视图：按两态路由。
func (ws *workspace) view(c *ui.Context) {
	switch ws.mode {
	case "pick":
		ws.pickView(c)
	case "work":
		ws.workView(c)
	}
}
