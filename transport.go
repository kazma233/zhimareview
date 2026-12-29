package main

import (
	"errors"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"zhimareview/internal/applog"
	"zhimareview/internal/fsx"
	"zhimareview/internal/store"
)

// 根规格与远程工作区接线。spec 是入口层的根表示（最近列表、会话、选择器
// 确认）：本地根是纯路径；远程根编码为 ssh://user@host[:port]/path。
// workspace 内部始终保存纯路径（ws.root）与连接目标（ws.remote），目录与
// 文件读取统一走 ws.fs（本地 Local 或远程 SSH）——远程下 git 与文件监听
// 全部跳过，改动树/项目卡/历史按无仓库空态呈现。

// parseRootSpec 拆根规格；非 ssh:// 的 spec 视为本地路径原样透传。
// 解析错误（Windows 盘符远程路径）原样上抛，调用方明确报错。
func parseRootSpec(spec string) (*fsx.Remote, string, error) {
	r, path, err := fsx.ParseRoot(spec)
	if err != nil {
		return nil, spec, err
	}
	return r, path, nil
}

// encodeRootSpec 反向编码；nil remote 即本地路径。
func encodeRootSpec(remote *fsx.Remote, path string) string {
	if remote == nil {
		return path
	}
	return remote.EncodeRoot(path)
}

// remoteBadge 远程根在最近列表里的徽标文本：ssh://user@host[:port]
// （默认端口省略，与会话编码一致）。路径作为行主体，徽标只标连接目标。
func remoteBadge(remote *fsx.Remote) string {
	return "ssh://" + remote.Target()
}

// parseSshTarget 解析连接模态的目标输入：ssh://u@h[:p]、ssh u@h[:p] 与
// 裸 u@h[:p] 三种写法都收（ssh:// 的路径部分忽略——选定在浏览时完成）。
func parseSshTarget(s string) (*fsx.Remote, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, errors.New("需要连接目标，如 user@host")
	}
	if r, _, perr := fsx.ParseRoot(s); perr == nil && r != nil {
		return r, nil
	}
	if rest, ok := strings.CutPrefix(s, "ssh"); ok && strings.HasPrefix(rest, " ") {
		s = strings.TrimSpace(rest)
	}
	user, host, port, err := fsx.SplitUserHostPort(s)
	if err != nil {
		return nil, err
	}
	return &fsx.Remote{User: user, Host: host, Port: port}, nil
}

// dialRemote 可替换的建连函数（测试注入假连接）；nil 时走默认 Dial。
// trust 只来自用户看过指纹后的显式确认；重连路径永远不静默信任。
// 失败必须返回 nil 接口而不是 (nil, err) 的 (*SSH)：后者装箱后不等于
// nil，作废路径（discardDialConn）会对 nil 接收者调 Close 直接 SIGSEGV。
var defaultDialRemote = func(remote *fsx.Remote, password string, trust bool) (fsx.FS, error) {
	conn, err := fsx.Dial(remote, password, trust, "")
	if err != nil {
		return nil, err
	}
	return conn, nil
}

// dialResult 打包一次建连。rememberHost 捕获未知主机确认时是否勾选了
// 写入 known_hosts（拨号期间工具栏状态不应被回读，与密码捕获同约束）。
type dialResult struct {
	conn         fsx.FS
	err          error
	auth         string
	rememberHost bool
	durationMs   int64
}

// chooseDir 进入工作区：spec 是本地路径或 ssh:// 远程根。远程异步建连，
// 失败错误弹窗并回选择态；本地行为不变（监听 + 扫描）。有密码认证档案时
// 不先做注定失败的空密码密钥拨号，直接开预填密码模态；密钥档案与无档案
// 旧记录仍走 dialAndEnter。
func (ws *workspace) chooseDir(spec string) {
	remote, path, err := parseRootSpec(spec)
	if err != nil {
		// 不可解析的远程根（Windows 盘符路径等）：明确报错，不静默当
		// 本地路径建一个不存在的根
		ws.setErr("无法打开该目录", err.Error())
		return
	}
	if remote == nil {
		ws.enterLocalRoot(path)
		return
	}
	if sv, ok := ws.findSSHServer(remote); ok && sv.Auth == store.SSHAuthPassword {
		ws.openPasswordPrompt(remote, remote.EncodeRoot(path))
		return
	}
	ws.dialAndEnter(remote, path, "")
}

// chooseDirConnected 是选择器确认路径：连接已存在（浏览用的同一个），
// 直接落地，不再建连。
func (ws *workspace) chooseDirConnected(spec string, fs fsx.FS) {
	remote, path, err := parseRootSpec(spec)
	if err != nil {
		ws.setErr("无法打开该目录", err.Error())
		return
	}
	if remote == nil {
		ws.enterLocalRoot(path)
		return
	}
	if fs == nil {
		return // 远程确认必带已连接的 FS；缺失是调用方 bug，静默不进
	}
	ws.applyRemoteRoot(remote, path, fs)
}

// enterLocalRoot 进入本地工作区根（原 chooseDir 本地行为）。换到本地根
// 同时收掉远程断线/重连状态：在途重连结果按世代作废（applyReconnect 的
// 目标守卫也会拦，这里推进世代让下一轮退避直接停）。
func (ws *workspace) enterLocalRoot(path string) {
	ws.fs = fsx.NewLocal()
	ws.remote = nil
	ws.connecting = false
	ws.conn = connIdle
	ws.reconnectGen++
	ws.transportGen++
	ws.resetMDSessions()
	ws.root = path
	ws.setMode("work")
	ws.clearErr()
	ws.activeRepo = ""
	ws.app.syncTitle()
	ws.app.noteLocalWorkRoot(path)
	ws.startWatch()
	ws.rescan(path)
	ws.app.saveSession()
	ws.rememberRoot(path)
}

// dialAndEnter 异步建立远程连接后进入工作区。工作态先落地（root/标题/
// 会话先立起来），连接期间目录树空态显示「连接远程中…」；失败回选择态。
// 密码不持久化：这条路径只用于密钥可达的远程（重连），密码认证的远程
// 走连接模态（凭据只在模态内存在）。
func (ws *workspace) dialAndEnter(remote *fsx.Remote, path string, password string) {
	ws.root = remote.EncodeRoot(path)
	ws.remote = remote
	ws.connecting = true
	ws.setMode("work")
	ws.clearErr()
	ws.activeRepo = ""
	ws.app.syncTitle()
	ws.app.saveSession()
	dial := ws.dialRemote
	if dial == nil {
		dial = defaultDialRemote
	}
	start := time.Now()
	auth := "key"
	if password != "" {
		auth = "password"
	}
	logDebug("transport", "remote.connect.start", "开始远程连接", "host_id", hostID(remote), "port", remote.Port, "auth", auth)
	loadAsync(ws, func() dialResult {
		conn, err := dial(remote, password, false)
		return dialResult{conn: conn, err: err, auth: auth, durationMs: time.Since(start).Milliseconds()}
	}, func(r dialResult) {
		// 关 tab/窗口时建连在途：结果作废，连接显式关闭——落地会在已
		// 移除的 workspace 上注册连接、启动永不停止的轮询
		if ws.closed {
			discardDialConn(r.conn)
			return
		}
		ws.connecting = false
		restore := ws.restoreDial
		ws.restoreDial = false
		attrs := []any{"host_id", hostID(remote), "port", remote.Port, "auth", auth,
			"restore", restore, "duration_ms", time.Since(start).Milliseconds()}
		if r.err != nil {
			logConnectFailure(remote, r.err, attrs...)
			ws.setMode("pick")
			ws.loadRecent()
			if restore {
				// 恢复失败的出口：提醒模态（重连/取消关 tab）。恢复的
				// tab 没有选择页上下文，直接弹重连框缺少失败原因的显式
				// 交代，用户也无法「先看看错误再决定」
				ws.restoreFailModal(remote, path, r.err)
				return
			}
			// 重连失败不给死端错误弹窗：回选择态并直接开连接模态（目标
			// 预填、错误行内显示），密码型远程输入密码即可直接进入目标根
			ws.retryRemoteConnect(remote, path, r.err)
			return
		}
		logInfo("transport", "remote.connect.ok", "远程连接成功", attrs...)
		ws.rememberSSHServer(remote, auth)
		ws.applyRemoteRoot(remote, path, r.conn)
	})
}

// restoreRemoteRoot 是重启恢复入口：与选择页入口同一建连管线，失败的
// 出口不同（提醒模态，取消关 tab）；密码档案不先拨密钥，直接回选择态并
// 弹出预填目标的密码模态（成功后 pendingRoot 续接目标根）。
func (ws *workspace) restoreRemoteRoot(remote *fsx.Remote, path string) {
	if sv, ok := ws.findSSHServer(remote); ok && sv.Auth == store.SSHAuthPassword {
		ws.setMode("pick")
		ws.loadRecent()
		ws.openPasswordPrompt(remote, remote.EncodeRoot(path))
		return
	}
	ws.restoreDial = true
	ws.dialAndEnter(remote, path, "")
}

// restoreFailInfo 是恢复失败提醒模态的状态：err 展示原因，也供重连按钮
// 原样转交 retryRemoteConnect（未知主机指纹等类型化错误依赖它）；remote
// 为 nil 表示根规格无法解析，重连只能手输目标。
type restoreFailInfo struct {
	remote *fsx.Remote
	path   string
	err    error
}

// restoreFailModal 记录恢复失败并弹提醒模态。
func (ws *workspace) restoreFailModal(remote *fsx.Remote, path string, err error) {
	ws.restoreFail = &restoreFailInfo{remote: remote, path: path, err: err}
	bumpSig(&ws.restoreFailRev)
}

// restoreFailDialog 挂载恢复失败提醒模态：[重连] 转连接模态（类型化错误
// 原样转交，未知主机指纹等确认流程不断），[取消]/Esc/点背景关 tab——
// 恢复失败的工作区留在 tab 列表里只会重复失败。
func restoreFailDialog(ws *workspace) {
	ui.DynamicOn(ws.restoreFailRev.Get, func(int) {
		f := ws.restoreFail
		if f == nil {
			return
		}
		tk := appTokens()
		open := ui.NewSignal(true)
		ui.Watch(open.Get, func(v, _ bool) {
			if !v && ws.restoreFail != nil {
				ws.restoreFail = nil
				if ws.app != nil {
					ws.app.closeTabOf(ws)
				}
			}
		})
		showDialog(open, dialogOptions{
			title:    "无法恢复远程工作区",
			subtitle: "重启后需要重新建立连接",
			tone:     tk.Danger,
			body: func() {
				dialogCard("restore-fail-body", 120, func() {
					dialogMonoLines(f.err.Error(), tk.FontMD, tk.Text)
				})
			},
			actions: func() {
				ui.Button("取消").OnClick(func() { open.Set(false) })
				ui.PrimaryButton("重连").OnClick(func() {
					ws.restoreFail = nil
					bumpSig(&ws.restoreFailRev)
					if f.remote != nil {
						ws.retryRemoteConnect(f.remote, f.path, f.err)
						return
					}
					ws.openConnect()
				})
			},
		})
	})
}

// discardDialConn 关闭一次作废建连的连接：成功结果不再落地时必须显式
// 关闭，否则连接悬空（注册表没有它，持有方也没有）。本地实现没有连接，
// 无操作；具备 Close 的实现（SSH、测试假连接）走统一接口。
func discardDialConn(conn fsx.FS) {
	if c, ok := conn.(interface{ Close() error }); ok {
		_ = c.Close()
	}
}

// connState 是连接可用性三态。两个 bool 的组合有一个非法态（同时重连中
// 与已断开），三态 + down 谓词把它消掉，断线判据也只有一处。
type connState int

const (
	connIdle connState = iota
	connReconnecting
	connDisconnected
)

// down 报告连接当前不可用（重连中或已断开）：轮询短路、读失败静默与
// 断线提示的统一判据。
func (c connState) down() bool { return c != connIdle }

// bumpConnState 通知连接状态变化：重建主区（断线首开提示、diff 加载态）
// 与订阅 connRev 的断线提示（顶栏/列表空态），并让活动窗口重绘。
func (ws *workspace) bumpConnState() {
	ws.bumpMain()
	bumpSig(&ws.connRev)
	ws.app.invalidate()
}

// remoteConnDone 提取连接的失活信号（结构子类型 interface{ Done() <-chan
// struct{} }：SSH 实现，测试假连接可按需提供）；nil = 该连接没有失活信号
// （本地或旧式假连接），无监测。
func remoteConnDone(conn fsx.FS) <-chan struct{} {
	d, ok := conn.(interface{ Done() <-chan struct{} })
	if !ok {
		return nil
	}
	return d.Done()
}

// noteTransportFailure 在读失败落地时统一判定连接状态：连接已断（三态
// 非 idle）或错误是 SFTP 终态失活（fsx.IsConnLost）时返回 true，调用方
// 按断线口径静默。SFTP 连接丢失是终态，立即按断线处理进入重连，不等
// keepalive 判死（最长约 107 秒）；裸 EOF/exec 错误可能只属于单条会话，
// 不在这里升级为断线。
func (ws *workspace) noteTransportFailure(err error) bool {
	if err == nil {
		return false
	}
	if ws.conn.down() {
		return true
	}
	if ws.remote != nil && fsx.IsConnLost(err) {
		ws.handleRemoteDisconnect(ws.root, ws.fs)
		return true
	}
	return false
}

// reconnectDelays 是自动重连的指数退避序列；用尽落显式断线态等手动。
// 包级变量供测试注入短间隔。
var reconnectDelays = []time.Duration{2 * time.Second, 5 * time.Second, 10 * time.Second, 30 * time.Second, time.Minute}

// connectResult 是一次重连管线的后台结果。
type connectResult struct {
	conn fsx.FS
	err  error
}

// handleRemoteDisconnect 是连接失活的统一入口（经 post 回主线程调用）：
// 守卫（tab 已关 / 连接已被替换 / 非工作态）后停轮询、进重连管线。
// 密码档案没有可自动重放的凭据（密码永不缓存），直接落显式断线态，
// 由手动重连开密码模态；密钥可达远程自动重连。
func (ws *workspace) handleRemoteDisconnect(root string, conn fsx.FS) {
	if ws.closed || ws.mode != "work" || ws.root != root || ws.fs != conn {
		return // tab 已关/已换根/连接已被替换：本次失活通知过期
	}
	if ws.conn.down() {
		return // 重连已在途或已放弃：不重复进入
	}
	logWarn("transport", "remote.disconnect", "远程连接失活", "host_id", hostID(ws.remote), "port", ws.remote.Port)
	ws.stopPoll()
	if sv, ok := ws.findSSHServer(ws.remote); ok && sv.Auth == store.SSHAuthPassword {
		logInfo("transport", "remote.disconnect.need_password", "密码档案断线，等待手动重连",
			"host_id", hostID(ws.remote), "port", ws.remote.Port)
		ws.conn = connDisconnected
		ws.bumpConnState()
		return
	}
	ws.startReconnect(0)
}

// startReconnect 进入自动重连管线：置 connReconnecting（界面进「重连中」
// 态，轮询错误静默），按 reconnectDelays[attempt] 退避后后台建连。attempt
// 用尽落 connDisconnected 等手动重连。密钥可达远程的自动重连（密码永不缓存，
// 密码型远程由档案分流直接开密码模态，不走这里）。
func (ws *workspace) startReconnect(attempt int) {
	if attempt >= len(reconnectDelays) {
		logError("transport", "remote.reconnect.exhausted", "自动重连失败，等待手动重连",
			"host_id", hostID(ws.remote), "port", ws.remote.Port, "attempts", len(reconnectDelays))
		ws.conn = connDisconnected
		ws.bumpConnState()
		return
	}
	ws.conn = connReconnecting
	ws.bumpConnState()
	remote := ws.remote
	path := ws.pureRoot()
	delay := reconnectDelays[attempt]
	gen := ws.reconnectGen
	logInfo("transport", "remote.reconnect.start", "自动重连", "host_id", hostID(remote), "port", remote.Port,
		"attempt", attempt+1, "delay_ms", delay.Milliseconds())
	dial := ws.dialRemote
	if dial == nil {
		dial = defaultDialRemote
	}
	if ws.post == nil {
		// headless：同步执行退避后的建连与落地，测试断言无竞态
		time.Sleep(delay)
		conn, err := dial(remote, "", false)
		ws.applyReconnect(gen, attempt, remote, path, conn, err)
		return
	}
	loadAsync(ws, func() connectResult {
		time.Sleep(delay)
		conn, err := dial(remote, "", false)
		return connectResult{conn: conn, err: err}
	}, func(r connectResult) {
		ws.applyReconnect(gen, attempt, remote, path, r.conn, r.err)
	})
}

// applyReconnect 落地一次重连尝试。世代守卫：期间 tab 关闭、用户换根或
// 手动重连启动（gen 推进）时，迟到的结果作废并显式关闭连接。目标守卫：
// 目标根/远程与发起时不一致（换成本地根或另一个远程）同样作废——否则
// 迟到连接会被挂到已经不属于它的工作区上。成功经 resumeRemoteRoot 同根
// 落地（会话保留）；失败退避后下一轮或落断线态。
func (ws *workspace) applyReconnect(gen, attempt int, remote *fsx.Remote, path string, conn fsx.FS, err error) {
	if ws.closed || gen != ws.reconnectGen ||
		ws.remote == nil || !sameRemote(ws.remote, remote) || ws.pureRoot() != path {
		discardDialConn(conn)
		return
	}
	attrs := []any{"host_id", hostID(remote), "port", remote.Port, "attempt", attempt + 1}
	if err != nil {
		logConnectFailure(remote, err, attrs...)
		ws.startReconnect(attempt + 1)
		return
	}
	logInfo("transport", "remote.reconnect.ok", "自动重连成功", attrs...)
	ws.resumeRemoteRoot(remote, path, conn)
}

// resumeRemoteRoot 断线重连成功后的同根落地：换连接、重注册，保留目录
// 缓存/打开的文件与 diff 会话/旧模型（下一轮轮询与扫描刷新），重启轮询
// 并重新挂失活监测。与 applyRemoteRoot（进新根、重置目录会话）是两条
// 路径；密码模态重连成功后的同根进入也走这里（pendingRoot 续接）。
// 落地即推进 reconnectGen：作废任何在途的重连尝试（落地就等于目标已达成）。
func (ws *workspace) resumeRemoteRoot(remote *fsx.Remote, path string, conn fsx.FS) {
	// 旧连接显式注销关闭（失活连接的 SFTP 资源收尾）
	ws.closeTransport()
	ws.fs = conn
	ws.remote = remote
	ws.conn = connIdle
	ws.reconnectGen++
	ws.transportGen++
	// 预览图片的传输快照绑定旧连接：重建会话 Options 让新连接重新加载
	// （失败重试、断线期间的变化一起刷新）
	ws.resetMDSessions()
	if s, ok := conn.(*fsx.SSH); ok {
		fsx.RegisterRemote(s)
	}
	logInfo("transport", "remote.root.resume", "重连落地恢复工作区",
		"host_id", hostID(remote), "port", remote.Port, "root_id", applog.HashID(ws.root))
	ws.app.syncTitle()
	ws.app.saveSession()
	// 打开内容按新连接重读（diff/文件重载走既有重读管线）；目录缓存保留，
	// 下一轮轮询重读刷新。会话内容（滚动/展开/选区）不动。
	if ws.diffv.open != nil {
		ws.reloadDiff()
	}
	if ws.dirs.file != nil {
		ws.reloadOpenFile()
	}
	if ws.dirViewVisible() {
		ws.reloadDirs(ws.dirReloadTargets(ws.root))
	}
	// 断线期间卡片的分支状态读失败会留下错误态：标记过期，渲染帧补读。
	ws.projects.statusStale = true
	ws.rescan(ws.root)
	ws.startPoll()
	ws.watchRemoteDone()
	ws.bumpPanes()
	ws.bumpConnState()
}

// watchRemoteDone 监听当前连接的失活信号（后台 goroutine）：触发时经 post
// 回主线程走 handleRemoteDisconnect。旧信号（连接已被替换）由守卫丢弃；
// 轮询重连不换 root，root 守卫足够。
func (ws *workspace) watchRemoteDone() {
	done := remoteConnDone(ws.fs)
	if done == nil {
		return
	}
	root := ws.root
	conn := ws.fs
	go func() {
		<-done
		if ws.post != nil {
			ws.post(func() { ws.handleRemoteDisconnect(root, conn) })
		}
	}()
}

// reconnectManually 是断线态的手动重连入口：密钥档案直接跑一轮自动重连
// （退避从 0 开始）；密码档案开预填当前根的密码模态，成功经 pendingRoot
// 续接进同根（resumeRemoteRoot 语义，见 connectRemote 的落地分支）。
func (ws *workspace) reconnectManually() {
	if ws.conn != connDisconnected {
		return
	}
	if sv, ok := ws.findSSHServer(ws.remote); ok && sv.Auth == store.SSHAuthPassword {
		ws.openPasswordPrompt(ws.remote, ws.root)
		return
	}
	ws.reconnectGen++
	ws.startReconnect(0)
}

// applyRemoteRoot 落地远程连接并进工作态。模型路径统一 ssh:// 规格
// （git 层按前缀路由、会话/最近直接复用），fs 调用点经 fsPath 剥前缀；
// 远程 git 已接入（rescan 走远程发现），watch 不启动（刷新靠轮询），
// 本地遗留的仓库/改动模型清掉（同 tab 本地→远程切换的残留）。
func (ws *workspace) applyRemoteRoot(remote *fsx.Remote, path string, conn fsx.FS) {
	ws.fs = conn
	ws.remote = remote
	ws.connecting = false
	ws.conn = connIdle
	ws.reconnectGen++
	ws.transportGen++
	ws.resetMDSessions()
	ws.root = remote.EncodeRoot(path)
	ws.setMode("work")
	ws.clearErr()
	ws.activeRepo = ""
	ws.stopWatch()
	if s, ok := conn.(*fsx.SSH); ok {
		fsx.RegisterRemote(s)
	}
	ws.app.syncTitle()
	ws.repos = nil
	ws.changes = nil
	ws.setScanning(false)
	logDebug("transport", "remote.root.enter", "进入远程根",
		"host_id", hostID(remote), "port", remote.Port, "root_id", applog.HashID(ws.root))
	ws.applyChangedModel()
	ws.app.saveSession()
	ws.rememberRoot(ws.root)
	// 换根重置目录树会话状态（同 applyScanState 的根变化口径）；root 清空
	// 后的目录行重置；文件视图未激活时不发起目录读取，切入时统一激活。
	ws.resetDirState(ws.root)
	if ws.dirViewVisible() {
		ws.loadDir(ws.root)
	}
	ws.rescan(ws.root)
	ws.startPoll()
	ws.watchRemoteDone()
}

// fsPath 把模型路径转成传输路径：远程规格剥 ssh:// 前缀（ws.fs 绑定本
// 工作区），本地原样。主线程读取 ws.remote 后同步使用。
func (ws *workspace) fsPath(p string) string {
	if ws.remote != nil {
		if r, pure, perr := fsx.ParseRoot(p); perr == nil && r != nil {
			return pure
		}
	}
	return p
}

// pureRoot 是根路径的显示与规则口径（窗口标题、tab 配色规则匹配）：
// 远程剥 ssh:// 前缀，用户按远程路径写规则。
func (ws *workspace) pureRoot() string {
	return ws.fsPath(ws.root)
}

// retryRemoteConnect 重连失败转连接模态：目标按远程预填，pendingRoot 记住
// 目标根——连接成功后直接进入，不再绕浏览（path 为空表示只要打开目录选择器，
// 不预设根）。主机密钥类失败的展示口径与首连一致：未知主机给指纹确认、
// 记录不符给新旧指纹并列，不降级成错误文本。认证方式优先取档案；无档案的
// 认证失败默认切到密码方式，成功后写回档案。
func (ws *workspace) retryRemoteConnect(remote *fsx.Remote, path string, dialErr error) {
	logWarn("transport", "remote.connect.retry", "重连失败转连接模态",
		"host_id", hostID(remote), "port", remote.Port, "err_kind", errKind(dialErr))
	pending := ""
	if path != "" {
		pending = remote.EncodeRoot(path)
	}
	auth := store.SSHAuthKeys
	if sv, ok := ws.findSSHServer(remote); ok {
		auth = sv.Auth
	} else if dialErr != nil && (errKind(dialErr) == "auth_failed" ||
		strings.Contains(dialErr.Error(), "没有可用认证") ||
		strings.Contains(dialErr.Error(), "默认私钥已加密")) {
		auth = store.SSHAuthPassword
	}
	ws.openConnectWith(remote.Target(), auth, pending, dialErr)
}

// sameRemote 判断两个连接目标是否同一 user@host:port（pendingRoot 归属
// 校验：模态里改过目标就不能再套旧根）。默认端口 0/22 与 host 大小写归一。
func sameRemote(a, b *fsx.Remote) bool {
	if a == nil || b == nil {
		return false
	}
	pa, pb := a.Port, b.Port
	if pa == 0 {
		pa = 22
	}
	if pb == 0 {
		pb = 22
	}
	return a.User == b.User && strings.EqualFold(a.Host, b.Host) && pa == pb
}

// rememberRoot 写最近列表（异步；headless 测试由 store 层单测覆盖）。
func (ws *workspace) rememberRoot(spec string) {
	if ws.app == nil {
		return
	}
	go func() {
		recent := store.RememberRecent(userDataDir(), spec)
		ws.post(func() { ws.applyRecent(recent) })
	}()
}

// shutdown 关闭 workspace 的全部后台活动与连接：tab 关闭与窗口关闭共用
// 同一份拆除规则。closed 先立起来，随后落地的在途异步结果（在途建连最
// 典型）按它作废并自行关闭连接。
func (ws *workspace) shutdown() {
	ws.closed = true
	ws.stopWatch()
	ws.closeTransport()
}

// closeTransport 关闭远程连接（窗口关闭 / 标签页关闭时经 shutdown 调用）。
// 本地实现没有连接可关；连接关闭后在途读取会得到错误并按读失败呈现。
// 关闭走通用 Close 接口（SSH 与测试假连接同一口径），注册表只认 SSH。
func (ws *workspace) closeTransport() {
	if sshFS, ok := ws.fs.(*fsx.SSH); ok {
		fsx.UnregisterRemote(sshFS)
	}
	discardDialConn(ws.fs)
}
