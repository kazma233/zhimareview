package main

import (
	"path/filepath"
	"slices"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"zhimareview/internal/store"
)

// application 是应用壳：单窗口承载多个项目 tab，每 tab 一个 workspace。
// 窗口级状态（窗口、tab 集合、激活下标）归它，workspace 之间不共享可变
// 状态；跨 tab 共享的最近目录、会话与应用配置（internal/store）也由它写。
type application struct {
	win *mygo.Window
	// post 把函数投递到主线程队列执行，bindWindow 绑定 win.Update；
	// nil（headless 测试）= 没有队列
	post   func(func())
	tabs   []*workspace
	active int
	// rev 驱动 tab 列表集合/顺序（ui.For 重新对账）与依赖它的行内元数据
	// 绑定；activeSig 是 TabsBase 的选中信号
	rev       *ui.Signal[int]
	activeSig *ui.Signal[int]
	// userDir 是配置与会话的持久化目录（userDataDir）；空（headless
	// 测试）= 不读写磁盘
	userDir string
	// cfg 是应用级配置（config.json）：diff 查看偏好与 tab 自动配色规则
	// 全局一份，所有 tab 共享同一结构，显式切换时立即落盘
	cfg store.Config
	// diffLayoutSig 是 cfg.Diff.Layout 的响应式来源：一个 tab 切布局时其他
	// 已挂载视图跟随重画，不再各自快照初始值
	diffLayoutSig *ui.Signal[int]
	// sshServers 是已保存的 SSH 服务器档案（ssh_servers.json，非秘密配置：
	// user/host/port/auth，无密码字段）；跨 tab 共享，连接成功或移除时落盘
	sshServers []store.SSHServer
	// tabGroups 是自动配色规则模态的编辑态；规则跨 tab 共享，归应用级
	tabGroups tabGroupsPane
	// settings 是应用级「设置」模态状态（日志开关/级别/路径/导出反馈）。
	settings settingsPane
	// logDir 是日志目录（生产为 MyGo PathLogs；测试或不可用时为空）。
	logDir string
	// tabScroll 是 tab 滚动区的横向偏移（TrackScroll 契约：状态挂应用，
	// 跨帧保持滚动位置；tab 增删后越界由滚动容器钳回）
	tabScroll *ui.ScrollState
	// lastActive 是上一次的激活下标：切 tab 时用来关掉旧 tab 的错误弹窗
	lastActive int
	// lastLocalRoot 是最近所在本地工作 tab 的根：新建 tab 的目录选择器以
	// 它为起始位置（继承上一个工作目录）。只记本地——远程根要先建连，
	// 起点仍由远程主目录承担。写点是 setActive（切 tab）与 enterLocalRoot
	// （进入工作态）两处：选择器只在 pick tab 上打开，此刻没有「当前工作
	// 目录」可读，必须在离开之前记下。
	lastLocalRoot string
}

// app 是应用壳单例：单窗口模型下整个进程只有一个实例，由 openAppWindow
// 创建；headless 测试不经过它（自行构造 application）。
var app *application

// newApplication 构造应用壳并恢复上次会话与全局配置。userDir 为空跳过
// 磁盘读取（headless 测试没有应用运行时），配置回默认值。
func newApplication(userDir string) *application {
	var sess *store.Session
	cfg := store.Config{Logging: store.LoggingPrefs{Level: store.LogLevelInfo}}
	if userDir != "" {
		sess = store.LoadSession(userDir)
		cfg = store.LoadConfig(userDir)
	}
	a := restoreApplication(sess)
	a.userDir = userDir
	a.cfg = cfg
	if userDir != "" {
		a.sshServers = store.LoadSSHServers(userDir)
	}
	// 规则颜色与路径归应用层语义（主题色键/glob），store 只负责结构；
	// 手改配置留下的非法项在这里统一丢弃，匹配侧因此不必反复校验路径。
	a.cfg.TabGroups = sanitizeTabGroups(a.cfg.TabGroups)
	return a
}

// saveConfig 持久化应用级配置（diff 偏好与自动配色规则的显式操作触发）。
// 配置是小文件，同步写避免并发写互相覆盖；失败静默——内存值仍然生效，
// 下次显式操作会重试。
// diffLayoutSignal 是应用级 diff 布局偏好的信号；确保在配置读取后惰性建。
func (a *application) diffLayoutSignal() *ui.Signal[int] {
	a.ensureSignals()
	return a.diffLayoutSig
}

func (a *application) saveConfig() {
	if a == nil || a.userDir == "" {
		return
	}
	_ = store.SaveConfig(a.userDir, a.cfg)
}

// saveSSHServers 持久化服务器档案（连接成功/移除触发）；写失败静默，
// 内存列表仍可用，下次显式操作重试（与 saveConfig 同契约）。
func (a *application) saveSSHServers() {
	if a == nil || a.userDir == "" {
		return
	}
	_ = store.SaveSSHServers(a.userDir, a.sshServers)
}

// restoreApplication 按会话重建 tab 集合：每个 root 一个干净的 work 态
// workspace（只有根目录，扫描与监听由 openAppWindow 统一启动），激活项
// 越界归 0；无会话/空会话落单个选择态 tab。
func restoreApplication(sess *store.Session) *application {
	a := &application{
		rev:       ui.NewSignal(0),
		activeSig: ui.NewSignal(0),
		tabScroll: ui.NewScrollState(),
	}
	if sess != nil {
		for _, tab := range sess.Tabs {
			ws := a.newTabWorkspace()
			ws.root = tab.Root
			ws.setMode("work")
			ws.tabMeta.name = tab.Name
			// 旧会话里的无效色键不阻断自动配色规则；none 与预设色保留
			if tab.Color == tabColorNone || tabColorValid(tab.Color) {
				ws.tabMeta.color = tab.Color
			}
			a.tabs = append(a.tabs, ws)
		}
		if n := len(a.tabs); n > 0 {
			a.active = sess.Active
			if a.active < 0 || a.active >= n {
				a.active = 0
			}
		}
	}
	if len(a.tabs) == 0 {
		a.tabs = append(a.tabs, a.newTabWorkspace())
		a.active = 0
	}
	a.activeSig.Set(a.active)
	return a
}

// appWindowOptions 返回主窗口的固定选项（不含首帧才构建的 Content）。
func appWindowOptions() mygo.WindowOptions {
	return mygo.WindowOptions{
		Title:     "zhimareview",
		Width:     1180,
		Height:    800,
		MinWidth:  1000,
		MinHeight: 600,
		// 隐藏系统标题栏但保留红绿灯：tab 条自绘在标题栏区（tabbar.go）。
		// 不用 HiddenInset：macOS 26 上它会让 mygo 挂空 NSToolbar
		//（darwin/window.go），系统给 toolbar 画的材质盖在自绘内容上，
		// 出现宽度异常的色块截断；Hidden 无 toolbar，标题栏区完全归应用画。
		TitleBarStyle: mygo.TitleBarHidden,
		// 三平台统一标题栏高度：Linux 默认取桌面 header bar 自然高度偏高，
		// 固定后由框架让系统控件在带高内填满/居中，tab 条共用同一高度。
		TitleBarHeight: int(tabBarH),
		// Win/Linux 的应用菜单栏默认藏起来（Alt 呼出），快捷键全程生效，
		// 不占自绘标题栏的布局；macOS 菜单属于应用，无窗口菜单栏，此选项
		// 不参与
		AutoHideMenuBar: true,
		// 同一类窗口记住各自的位置与大小。
		StateKey: "workspace",
	}
}

// 进程级日志初始化只做一次：macOS 关窗后应用仍驻留，Dock 重新激活时
// 重建主窗口只能沿用已安装的 logger，不能再次 setup 或重复记 app_start。
// 日志关闭归真正退出（OnQuit）的 logAppQuit，不归窗口关闭。
var (
	appLoggingReady bool
	appLogDir       string
)

func setupAppLoggingOnce(a *application) {
	if appLoggingReady {
		if a != nil {
			a.logDir = appLogDir
		}
		return
	}
	appLoggingReady = true
	setupAppLogging(a)
	if a != nil {
		appLogDir = a.logDir
	}
}

// openAppWindow 创建单例窗口。win 必须在首帧渲染前就绪：NewWindow 同步
// 返回，view 首帧在事件循环里才构建。macOS 关窗后再次激活会再次调用它：
// 新 application 从磁盘恢复上次关窗时同步保存的会话，菜单与日志初始化
// 已在进程级完成，不重复注册。
func openAppWindow() {
	a := newApplication(userDataDir())
	setupAppLoggingOnce(a)
	app = a
	opts := appWindowOptions()
	opts.Content = ui.View(a.view)
	win := mygo.NewWindow(opts)
	a.bindWindow(win)
	win.OnClosed(func() {
		closeMainWindow(a)
	})
	for _, ws := range a.tabs {
		if ws.mode != "work" {
			ws.loadRecent()
			continue
		}
		// 恢复入口按根规格分流：本地根走监听+扫描（原行为），远程根按档案
		// 认证方式由 restoreRemoteRoot 分流（密钥自动建连；密码档案回选择态
		// 直接弹密码模态，不落盘）；无法解析的远程根（Windows 盘符路径）与
		// 密钥拨号失败同一提醒模态，重连只能手输目标
		remote, path, perr := parseRootSpec(ws.root)
		if perr != nil {
			ws.setMode("pick")
			ws.loadRecent()
			ws.restoreFailModal(nil, "", perr)
			continue
		}
		if remote == nil {
			ws.root = path
			ws.startWatch()
			// 记下重扫时间：随后的「窗口获得焦点」不再重复扫一遍
			ws.lastRefresh = ws.nowTime()
			ws.rescan(path)
		} else {
			ws.restoreRemoteRoot(remote, path)
		}
	}
	// 窗口获得焦点时刷新当前 tab：外部 git 操作（commit / add / stash）
	// 只改 .git 内部状态，被监听的路径没有事件，界面不会自己更新——这类
	// 操作多在应用之外（终端 / IDE）发生，用户切回来时刷新一次
	win.OnFocus(func() {
		if ws := a.activeTab(); ws != nil {
			ws.refreshOnDemand()
		}
	})
	a.syncTitle()
}

// closeMainWindow 是主窗口关闭（OnClosed）的收尾：先同步落盘会话，再停掉
// 各 tab 的监听/远程连接；macOS 未退出应用，随后激活会重建窗口并恢复会话。
// 清掉全局 app 让无窗口时的菜单回调和二次启动不再触碰已销毁窗口。
func closeMainWindow(a *application) {
	if a == nil {
		return
	}
	a.persistSession()
	for _, ws := range a.tabs {
		ws.shutdown()
	}
	if app == a {
		app = nil
	}
}

// openMainWindow 给外部生命周期事件（首次就绪、Dock 激活）打开主窗口；
// 应用尚未就绪时（启动期事件）不建窗，避免框架 panic。
func openMainWindow() {
	if !mygo.App.IsReady() {
		return
	}
	openAppWindow()
}

// hasMainWindow 报告进程当前是否有主窗口（headless 测试与已关窗均为 false）。
func hasMainWindow() bool {
	return app != nil && app.win != nil
}

// focusMainWindow 把已有主窗口带到前台（二次启动/激活），无窗口时不动。
func focusMainWindow() {
	if app != nil {
		app.focus()
	}
}

// userDataDir 读取用户数据目录；读不到返回空串，调用方降级（无会话恢复、
// 无最近列表持久化）。App.Path 只是加锁读配置，不 hop 主线程队列。
func userDataDir() string {
	dir, err := mygo.App.Path(mygo.PathUserData)
	if err != nil {
		return ""
	}
	return dir
}

// bindWindow 把窗口与主线程队列接到应用壳与全部既有 tab 上。
func (a *application) bindWindow(win *mygo.Window) {
	a.win = win
	a.post = win.Update
	for _, ws := range a.tabs {
		ws.post = a.postFor(ws)
	}
}

// postFor 把 workspace 的后台回调包一层：落地后 bump 各数据面板，
// 1.0 不再逐帧重读普通字段；文件/diff 内容重载走 loadAsyncView。
// 取舍声明：这里 bump 的是全部五个数据面板（tree/hist/dirs/search/
// projects），不是「对应面板」——面板 rows 都挂数据信号，重复 bump 只
// 是多一次 DynamicOn 求值，不会重造行；按回调逐面板归位要给每条管线
// 记目的地，收益不抵接线成本，故统一全量。
func (a *application) postFor(ws *workspace) func(func()) {
	if a.post == nil {
		return nil
	}
	return func(f func()) {
		a.post(func() {
			f()
			ws.bumpPanes()
		})
	}
}

// newTabWorkspace 构造挂到本应用的选择态 workspace，队列随绑定点同步。
func (a *application) newTabWorkspace() *workspace {
	ws := newWorkspace(a)
	ws.post = a.postFor(ws)
	return ws
}

// newTab 打开一个新的选择态 tab 并激活；已有选择态 tab 时直接激活它，
// 避免 pick tab 堆叠。新 tab 的目录选择器以最近所在的本地工作目录为起点
// （lastLocalRoot，由切 tab/进入工作态维护）——直接读当前 tab 不行：
// 点＋的那一刻切走后才算「当前」。
func (a *application) newTab() {
	for i, ws := range a.tabs {
		if ws.mode == "pick" {
			a.setActive(i)
			a.tabChanged()
			a.bump()
			return
		}
	}
	ws := a.newTabWorkspace()
	ws.loadRecent()
	a.tabs = append(a.tabs, ws)
	a.setActive(len(a.tabs) - 1)
	a.tabChanged()
	a.bump()
}

// noteLocalWorkRoot 记下最近所在的本地工作目录：新建 tab 的目录选择器以
// 它为起始位置。只收本地根——远程根要先建连，起点仍由远程主目录承担。
// 写点只有「切到某 tab」与「tab 进入工作态」两处：选择器只在 pick tab 上
// 打开，此刻读不到「当前工作目录」，必须在离开之前记下来。
func (a *application) noteLocalWorkRoot(root string) {
	if a == nil || root == "" {
		return
	}
	a.lastLocalRoot = root
}

// lastLocalWorkRoot 是新建 tab 的选择器起始目录：最近所在的本地工作根。
func (a *application) lastLocalWorkRoot() string {
	if a == nil {
		return ""
	}
	return a.lastLocalRoot
}

// closeTab 关闭第 i 个 tab：停监听、移除。关掉的是最后一个 tab 时补一个
// 选择态 tab（回到「新标签页」），不退出应用；激活项随移除收缩。
func (a *application) closeTab(i int) {
	if i < 0 || i >= len(a.tabs) {
		return
	}
	oldActive, oldWS := a.active, a.activeTab()
	a.tabs[i].shutdown()
	a.tabs = append(a.tabs[:i], a.tabs[i+1:]...)
	target := oldActive
	switch {
	case len(a.tabs) == 0:
		ws := a.newTabWorkspace()
		ws.loadRecent()
		a.tabs = []*workspace{ws}
		target = 0
	case oldActive > i:
		target = oldActive - 1
	case oldActive >= len(a.tabs):
		target = len(a.tabs) - 1
	}
	a.setActive(target)
	// 同下标换成了另一个 workspace：activeSig 的值没变，等值 Set 不会
	// 唤醒内容绑定，但内容身份已经变了，必须显式唤醒。
	if target == oldActive && a.activeTab() != oldWS {
		a.activeSig.Notify()
	}
	a.tabChanged()
	a.bump()
}

// tabChanged 是 tab 集合或激活项变化后的统一钩子：窗口标题与会话跟随。
// closeTabOf 关闭 ws 所在的 tab：恢复失败的取消路径用（workspace 手里
// 只有 app 句柄，没有自己的下标）。找不到（已关）不动。
func (a *application) closeTabOf(ws *workspace) {
	for i, t := range a.tabs {
		if t == ws {
			a.closeTab(i)
			return
		}
	}
}

func (a *application) tabChanged() {
	// 切走时关掉旧 tab 的错误弹窗并标记已读：切回来不再弹（红点也消失），
	// 错误内容仍留在该 tab 上
	if a.lastActive != a.active {
		if old := a.tabAt(a.lastActive); old != nil {
			old.closeErr()
		}
		a.lastActive = a.active
		// 切到新 tab：刷新它。外部 git 操作（commit/add/stash）只改 .git
		// 内部状态，watch 收不到事件，切过来时补一次重扫；分支状态也标记
		// 过期，右栏渲染帧补读（后台 tab 不提前起 git 进程）
		if ws := a.activeTab(); ws != nil {
			if ws.mode == "work" {
				ws.projects.statusStale = true
			}
			ws.refreshOnDemand()
		}
	}
	a.syncTitle()
	a.saveSession()
}

// tabAt 返回第 i 个 tab；越界返回 nil。
func (a *application) tabAt(i int) *workspace {
	if i < 0 || i >= len(a.tabs) {
		return nil
	}
	return a.tabs[i]
}

// closeActiveTab 是 Cmd/Ctrl+W（应用菜单「关闭标签页」）的入口。1.0 的
// 菜单回调不在构建中途执行，直接落地即可。
func (a *application) closeActiveTab() {
	a.closeTab(a.active)
}

// moveTab 把 from 移到 to 之前（len(a.tabs) 为末尾），与 TabsBase.Reorder
// 和 ui.MoveItems 的落点语义一致。Reorder 落地后会选中被拖动的 tab；这里
// 提前按同一结果更新 active/activeSig，避免 Signal 的等值合并吞掉切换，
// 也让真正换 tab 时照常走 blur/tabChanged。
func (a *application) moveTab(from, to int) {
	if from < 0 || from >= len(a.tabs) || to < 0 || to > len(a.tabs) || to == from || to == from+1 {
		return
	}
	oldIndex := a.active
	oldActive := a.activeTab()
	lastWS := a.tabAt(a.lastActive)
	draggedWS := a.tabs[from]
	a.tabs = ui.MoveItems(a.tabs, []int{from}, to)
	dragged := slices.Index(a.tabs, draggedWS)
	if oldActive != nil && draggedWS != oldActive {
		// 拖动非激活 tab：Reorder 会把选中项切到被拖动的 tab。
		// 下标没变但 workspace 换了时，等值 Set 不会唤醒内容绑定，
		// 与 closeTab 的同下标换 workspace 一样显式 Notify。
		a.lastActive = slices.Index(a.tabs, oldActive)
		a.active = dragged
		a.activeSig.Set(dragged)
		if dragged == oldIndex {
			a.activeSig.Notify()
		}
		a.tabChanged()
		return
	}
	// 拖动激活 tab：只换顺序，active 跟着 workspace 换下标。
	if lastWS != nil {
		a.lastActive = slices.Index(a.tabs, lastWS)
	}
	a.active = dragged
	a.activeSig.Set(dragged)
	a.saveSession()
}

// activeTab 返回激活 tab；越界防御（closeTab/newTab 之外没有写点）。
func (a *application) activeTab() *workspace {
	if a.active < 0 || a.active >= len(a.tabs) {
		return nil
	}
	return a.tabs[a.active]
}

// view 是窗口根视图：自绘标题栏 tab 条 + 激活 tab 的内容（pick/work
// 两态路由在 workspace.view）。占「剩余高度」必须 Grow 而非 Fill
// （Fill=父容器 100%，叠加 tab 条行后基数超限，见 docs 坑记录）。
func (a *application) view() {
	a.ensureSignals()
	// 应用内通知浮层全局只挂这里一次：在右下角显示兜底提示/错误，不占布局。
	mountNotifications()
	// TabsBase 只写 activeSig；同步纯 Go 镜像并维护标题/会话。
	ui.Watch(a.activeSig.Get, func(v, prev int) {
		if v == a.active {
			return
		}
		a.active = v
		a.tabChanged()
	})
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		// tab 条常驻：TabsBase 与 ui.For 按 workspace 身份维护行，集合/顺序
		// 由 a.rev 驱动对账，行内文字/激活/重命名/错误在 tabView 内绑定更新。
		tabBar(a)
		ui.Column().Style(s.Width(s.Fill), s.Grow(1)).Children(func() {
			// 内容只跟「当前 workspace 指针 + 它的结构版本」：不读 active
			// 镜像、不经过固定多层的 Dynamic。这样文件/diff 编辑器只有
			// 这一层重建祖先，MyGo 1.0 的 editor 才能正常量到视口。
			type contentKey struct {
				ws  *workspace
				rev int
			}
			ui.DynamicOn(func() contentKey {
				ws := a.tabAt(a.activeSig.Get())
				rev := 0
				if ws != nil && ws.rev != nil {
					rev = ws.rev.Get()
				}
				return contentKey{ws: ws, rev: rev}
			}, func(k contentKey) {
				if k.ws == nil {
					return
				}
				k.ws.view()
				errDialog(k.ws)
			})
		})
	})
	// 自动配色规则与设置是应用级的，不随 tab 切换丢失；各自跟 openRev
	// 挂载，不随 a.rev 重挂（改规则/开关日志不重播弹窗入场动画）。
	tabGroupDialog(a)
	settingsDialog(a)
}

// syncTitle 让窗口标题跟随激活 tab：work 态是项目目录名，pick 态是应用名。
// MyGo 1.0 的窗口 API 任意 goroutine 可调用：主线程上直接执行，其他
// goroutine 的调用会投递到主线程并同步等待结果；帧内调用是普通同步调用。
func (a *application) syncTitle() {
	if a == nil || a.win == nil {
		return
	}
	title := "zhimareview"
	if ws := a.activeTab(); ws != nil {
		switch {
		case ws.tabMeta.name != "":
			title = ws.tabMeta.name
		case ws.mode == "work":
			// 远程根剥 ssh:// 前缀：用户看远程路径，不是连接规格
			title = filepath.Base(ws.pureRoot())
		}
	}
	a.win.SetTitle(title)
}

// sessionState 快照当前会话：work 态 tab 按序入列（含重命名/颜色），pick
// 态不入；激活项换成过滤后列表里的下标（激活的是 pick tab 时为 -1，下次
// 启动落在第一个项目）。纯读快照，供 saveSession 与测试使用。
func (a *application) sessionState() store.Session {
	var tabs []store.Tab
	active := -1
	for i, ws := range a.tabs {
		if ws.mode != "work" {
			continue
		}
		if i == a.active {
			active = len(tabs)
		}
		tabs = append(tabs, store.Tab{
			// ws.root 对远程工作区已是 ssh:// 规格，本地是纯路径
			Root:  ws.root,
			Name:  ws.tabMeta.name,
			Color: ws.tabMeta.color,
		})
	}
	return store.Session{Tabs: tabs, Active: active}
}

// persistSession 同步写会话快照：窗口关闭时 macOS 进程仍驻留，Dock
// 重新激活会立刻重建窗口并从磁盘恢复，异步写会与恢复竞态。
func (a *application) persistSession() {
	if a == nil || a.userDir == "" {
		return
	}
	_ = store.SaveSession(a.userDir, a.sessionState())
}

// saveSession 把会话快照落盘（goroutine 写，不占主线程）。没有窗口
// （headless 测试）不写，测试对会话的断言走 sessionState 与 store 层。
func (a *application) saveSession() {
	if a == nil || a.win == nil {
		return
	}
	sess := a.sessionState()
	go func() {
		if dir := userDataDir(); dir != "" {
			_ = store.SaveSession(dir, sess)
		}
	}()
}

// focus 把已有窗口带到前台（二次启动应用时）。窗口 API 任意 goroutine
// 安全：主线程直接执行，其他 goroutine 的调用会等待主线程执行完。
func (a *application) focus() {
	if a == nil || a.win == nil {
		return
	}
	a.win.Focus()
}

// bump 请求应用壳刷新（tab 列表集合/顺序、行内元数据绑定等）；nil 接收安全。
func (a *application) bump() {
	if a == nil {
		return
	}
	a.ensureSignals()
	a.rev.Set(a.rev.Peek() + 1)
}

// ensureSignals 为直接构造的 application（测试）补齐信号，避免 nil 解引用。
func (a *application) ensureSignals() {
	if a.rev == nil {
		a.rev = ui.NewSignal(0)
	}
	if a.diffLayoutSig == nil {
		a.diffLayoutSig = ui.NewSignal(a.cfg.Diff.Layout)
	}
	if a.activeSig == nil {
		a.activeSig = ui.NewSignal(a.active)
	}
	if a.tabScroll == nil {
		a.tabScroll = ui.NewScrollState()
	}
	if a.settings.openRev == nil {
		a.settings.openRev = ui.NewSignal(0)
	}
	if a.settings.stateRev == nil {
		a.settings.stateRev = ui.NewSignal(0)
	}
	if a.tabGroups.openRev == nil {
		a.tabGroups.openRev = ui.NewSignal(0)
	}
	if a.tabGroups.listRev == nil {
		a.tabGroups.listRev = ui.NewSignal(0)
	}
	if a.tabGroups.errRev == nil {
		a.tabGroups.errRev = ui.NewSignal(0)
	}
	if a.tabGroups.colorRev == nil {
		a.tabGroups.colorRev = ui.NewSignal(0)
	}
}

// setActive 同时更新纯 Go 镜像与 TabsBase 的选中信号，并在切到工作 tab 时
// 记下它的本地根（新建 tab 的选择器起点要在此之前读不到）。
func (a *application) setActive(i int) {
	a.ensureSignals()
	a.active = i
	a.activeSig.Set(i)
	if ws := a.tabAt(i); ws != nil && ws.mode == "work" && ws.remote == nil {
		a.noteLocalWorkRoot(ws.root)
	}
}

// invalidate 请求重建：1.0 的 Invalidate 只重绘，不重跑 view，状态必须经
// 信号驱动。窗口仍收到一次重绘请求，兼容纯绘制变化。
func (a *application) invalidate() {
	if a == nil {
		return
	}
	if ws := a.activeTab(); ws != nil {
		ws.bumpPanes()
	}
	if a.win != nil {
		a.win.Invalidate()
	}
}
