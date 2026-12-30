package main

import (
	"context"
	"errors"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"golang.org/x/crypto/ssh"
	"zhimareview/internal/fsx"
	"zhimareview/internal/store"
)

// connectPane 是连接远程的模态状态。target 是单个输入框（user@host，
// 兼容 ssh 前缀与 :端口）；auth 是显式认证方式（keys 用 ~/.ssh 默认密钥，
// password 每次连接输入密码）。密码只在模态生命周期与本次拨号内存在，不写入
// 任何持久状态；rememberHost 控制未知主机确认是否写入 known_hosts。
// 字段唯一写点：openConnect/openConnectWith/connectRemote 与渲染帧里的草稿回写。
type connectPane struct {
	open          bool
	rev           *ui.Signal[int]
	openRev       *ui.Signal[int]
	target        string // user@host[:port]，兼容 "ssh " 与 ssh:// 前缀
	auth          string // store.SSHAuthKeys | store.SSHAuthPassword
	pass          string
	saveMode      bool   // 新建/编辑保存模式：只校验并保存档案，不拨号、不收集密码
	editKey       string // 编辑已有档案的原身份 key；空=新建
	fixedIdentity bool   // 目标/认证方式来自已保存档案：只展示，只有密码可输入
	rememberHost  bool   // 未知主机「写入 known_hosts」勾选，仅 fpr 非空时生效
	err           string
	busy          bool
	fpr           string // 未知主机指纹：非空时模态显示确认勾选
	// 主机密钥记录不符（轮换）：新旧指纹都展示，用户确认后更新
	// known_hosts 再连；mismatchKey 是本次出示的新公钥本体
	mismatchRecorded string
	mismatchNew      string
	mismatchKey      ssh.PublicKey
	updateHK         bool
	khPath           string
	// pendingRoot 是重连/最近密码根的目标根（非空时连接成功直接进入该根，
	// 不绕浏览）；仅与模态当前目标一致时生效
	pendingRoot string
	// gen 是模态会话世代：关闭/重开/重试转写都会 +1，在途拨号按它作废
	// ——取消后的迟到成功不能把选择器顶开，重开后的旧失败也不能落到
	// 新模态里
	gen int
	// 表单控件的持久信号：弹窗打开期间控件只建一次，busy/错误/认证切换只
	// 经绑定或局部 Show 更新，不重建输入控件。惰性初始化，避免改动
	// workspace 构造处。
	targetSig   *ui.Signal[string]
	authSig     *ui.Signal[int]
	passSig     *ui.Signal[string]
	rememberSig *ui.Signal[bool]
	updateHKSig *ui.Signal[bool]
}

// resetConnectPane 清空模态草稿（新建连接或重新预填前调用）。
func resetConnectPane(p *connectPane) {
	p.target, p.auth, p.pass = "", store.SSHAuthKeys, ""
	p.saveMode, p.editKey, p.fixedIdentity = false, "", false
	p.rememberHost = true
	p.err, p.fpr = "", ""
	p.mismatchRecorded, p.mismatchNew, p.mismatchKey, p.updateHK = "", "", nil, false
	p.khPath = fsx.DefaultKnownHostsPath()
	p.pendingRoot = ""
	p.busy = false
}

// connectAuthIndex 把认证方式转成 Segmented 的下标。
func connectAuthIndex(auth string) int {
	if auth == store.SSHAuthPassword {
		return 1
	}
	return 0
}

// ensureConnectSignals 惰性建好表单信号；已有信号跨重开复用，值由
// openConnectModal 的 syncConnectSignals 与面板字段对齐。
func ensureConnectSignals(p *connectPane) {
	if p.targetSig == nil {
		p.targetSig = ui.NewSignal(p.target)
	}
	if p.authSig == nil {
		p.authSig = ui.NewSignal(connectAuthIndex(connectAuth(p)))
	}
	if p.passSig == nil {
		p.passSig = ui.NewSignal(p.pass)
	}
	if p.rememberSig == nil {
		p.rememberSig = ui.NewSignal(p.rememberHost)
	}
	if p.updateHKSig == nil {
		p.updateHKSig = ui.NewSignal(p.updateHK)
	}
}

// syncConnectSignals 在打开/重填模态时把面板字段同步到持久信号。
func syncConnectSignals(p *connectPane) {
	ensureConnectSignals(p)
	p.targetSig.Set(p.target)
	p.authSig.Set(connectAuthIndex(connectAuth(p)))
	p.passSig.Set(p.pass)
	p.rememberSig.Set(p.rememberHost)
	p.updateHKSig.Set(p.updateHK)
}

// openConnect 打开连接模态（重连兜底等无档案场景）：目标空着起步、默认密钥。
func (ws *workspace) openConnect() {
	ws.openConnectModal("", store.SSHAuthKeys, "", nil, false, "", false)
}

// openNewServer 打开「新建连接」模态（保存模式）：只收集目标与认证方式，
// 保存后回到下层服务器列表，不拨号。叠在服务器列表上，不关闭列表。
func (ws *workspace) openNewServer() {
	ws.openConnectModal("", store.SSHAuthKeys, "", nil, true, "", false)
}

// openPasswordPrompt 打开密码认证连接模态：目标与认证方式来自已保存档案，
// 固定展示不可编辑，只有密码输入框可操作。
func (ws *workspace) openPasswordPrompt(rp *fsx.Remote, pendingRoot string) {
	ws.openConnectModal(rp.Target(), store.SSHAuthPassword, pendingRoot, nil, false, "", true)
}

// openConnectWith 打开预填的连接模态：target/auth/pendingRoot 来自服务器
// 档案或失败重连；dialErr 非空时按类型化主机密钥错误转成指纹/新旧指纹
// 确认态（与首连同口径）。每次打开都开新世代并复位 busy，并压入模态栈
// 顶（下层服务器列表保持打开，取消/关闭后自动回来）。
func (ws *workspace) openConnectWith(target, auth, pendingRoot string, dialErr error) {
	ws.openConnectModal(target, auth, pendingRoot, dialErr, false, "", false)
}

func (ws *workspace) openConnectModal(target, auth, pendingRoot string, dialErr error, saveMode bool, editKey string, fixedIdentity bool) {
	p := &ws.connect
	resetConnectPane(p)
	p.target, p.auth, p.pendingRoot, p.saveMode, p.editKey, p.fixedIdentity = target, auth, pendingRoot, saveMode, editKey, fixedIdentity
	if p.auth == "" {
		p.auth = store.SSHAuthKeys
	}
	if dialErr != nil {
		p.err = dialErr.Error()
		var uhe *fsx.UnknownHostError
		var hme *fsx.HostKeyMismatchError
		switch {
		case errors.As(dialErr, &uhe):
			p.fpr = uhe.Fingerprint
			p.err = ""
		case errors.As(dialErr, &hme):
			p.mismatchRecorded, p.mismatchNew, p.mismatchKey = hme.Recorded, hme.Fingerprint, hme.Key
			p.err = ""
		}
	}
	p.open = true
	p.gen++
	p.busy = false
	syncConnectSignals(p)
	ws.modals.push(modalConnect)
	bumpSig(&p.openRev)
	bumpSig(&p.rev)
}

// connectAuth 返回当前生效的认证方式；零值（测试直构/旧调用只填 pass）
// 按是否填了密码回落，UI 路径始终显式写入 auth。
func connectAuth(p *connectPane) string {
	switch p.auth {
	case store.SSHAuthPassword:
		return store.SSHAuthPassword
	case store.SSHAuthKeys:
		return store.SSHAuthKeys
	default:
		if p.pass != "" {
			return store.SSHAuthPassword
		}
		return store.SSHAuthKeys
	}
}

// connectRemote 发起连接：目标解析成 Remote（错误留在模态内），建连在
// 后台。认证方式显式决定（密码方式必须输入密码；密码/信任在发起前捕获，
// 拨号期间改输入框不会形成数据竞争）。未知主机失败带指纹回模态，勾选
// 信任后重连；记录不符走新旧指纹确认；成功后保存/更新服务器档案，关闭
// 模态并打开远程目录选择器（或进入 pendingRoot）。
func (ws *workspace) connectRemote() {
	p := &ws.connect
	if p.busy {
		return
	}
	if p.saveMode {
		ws.saveServer()
		return
	}
	rp, err := parseSshTarget(p.target)
	if err != nil {
		p.err = err.Error()
		bumpSig(&p.rev)
		return
	}
	auth := connectAuth(p)
	if auth == store.SSHAuthPassword && p.pass == "" {
		p.err = "请输入密码"
		bumpSig(&p.rev)
		return
	}
	p.busy = true
	p.err = ""
	bumpSig(&p.rev)
	dial := ws.dialRemote
	if dial == nil {
		dial = defaultDialRemote
	}
	// 后台闭包不得读 workspace 状态（决策六）：密码与信任在发起前捕获
	password := ""
	authLabel := "key"
	if auth == store.SSHAuthPassword {
		password = p.pass
		authLabel = "password"
	}
	trust := p.fpr != "" || p.updateHK
	rememberHost := p.fpr != "" && p.rememberHost
	gen := p.gen
	start := time.Now()
	loadAsync(ws, context.Background(), func(context.Context) dialResult {
		conn, err := dial(rp, password, trust)
		return dialResult{conn: conn, err: err, auth: authLabel, rememberHost: rememberHost, durationMs: time.Since(start).Milliseconds()}
	}, func(r dialResult) { ws.finishConnect(gen, rp, r) })
}

// saveServer 是新建连接模态的「保存」动作：校验目标后按规范化目标新增/
// 更新档案（密码认证只存 auth 方式，不收集密码、不拨号），关闭新建弹窗并
// 回到下层服务器列表刷新。校验失败留在弹窗内提示。
func (ws *workspace) saveServer() {
	p := &ws.connect
	rp, err := parseSshTarget(p.target)
	if err != nil {
		p.err = err.Error()
		bumpSig(&p.rev)
		return
	}
	ws.saveSSHServer(rp, connectAuth(p), p.editKey)
	ws.closeConnect()
	bumpSig(&ws.servers.rev)
}

// finishConnect 是连接管线的落地段，仅当模态世代未变时生效：模态被关闭/
// 重开/重试转写后，旧拨号结果整体作废——成功连接也要显式关闭（悬空连接
// 注册表收不到，持有方也没有）。
func (ws *workspace) finishConnect(gen int, rp *fsx.Remote, r dialResult) {
	p := &ws.connect
	if gen != p.gen || ws.closed {
		discardDialConn(r.conn)
		logDebug("transport", "remote.connect.discarded", "作废在途连接结果", "host_id", hostID(rp), "port", rp.Port)
		return
	}
	p.busy = false
	attrs := []any{"host_id", hostID(rp), "port", rp.Port, "auth", r.auth, "duration_ms", r.durationMs}
	if r.err != nil {
		logConnectFailure(rp, r.err, attrs...)
		var uhe *fsx.UnknownHostError
		var hme *fsx.HostKeyMismatchError
		switch {
		case errors.As(r.err, &uhe):
			p.fpr = uhe.Fingerprint
			p.mismatchRecorded, p.mismatchNew, p.mismatchKey, p.updateHK = "", "", nil, false
			p.err = ""
		case errors.As(r.err, &hme):
			p.mismatchRecorded, p.mismatchNew, p.mismatchKey = hme.Recorded, hme.Fingerprint, hme.Key
			p.updateHK = false
			p.fpr, p.err = "", ""
		default:
			p.err = r.err.Error()
		}
		bumpSig(&p.rev)
		return
	}
	// 主机密钥落盘：记录不符经确认更新，或未知主机经确认且勾选记住。
	// 更新失败不发连接：留在模态里重试，连接显式关闭不悬空。
	if p.updateHK || r.rememberHost {
		key := p.mismatchKey
		if hk, ok := r.conn.(interface{ HostKey() ssh.PublicKey }); ok && hk.HostKey() != nil {
			key = hk.HostKey()
		}
		if uerr := fsx.UpdateKnownHosts(p.khPath, rp, key); uerr != nil {
			discardDialConn(r.conn)
			p.err = "更新 known_hosts 失败：" + uerr.Error()
			logWarn("transport", "remote.hostkey.update_fail", "更新 known_hosts 失败",
				"host_id", hostID(rp), "port", rp.Port, "err_kind", errKind(uerr))
			bumpSig(&p.rev)
			return
		}
	}
	logInfo("transport", "remote.connect.ok", "远程连接成功", attrs...)
	// 连接成功即按规范化目标保存/更新服务器档案（只含 user/host/port/auth）。
	ws.rememberSSHServer(rp, r.auth)
	p.pass = ""
	p.open = false
	// 连接模态自身已收尾：只摘栈记录（不走 closeConnectState，避免清掉
	// 下面的 pendingRoot/世代），再关闭可能压在下面的服务器列表。
	ws.modals.leave(modalConnect)
	// openRev 驱动弹窗壳卸载：只 bump rev 会留下旧层，选择器取消后重新露出。
	bumpSig(&p.openRev)
	bumpSig(&p.rev)
	ws.closeServers()
	// 重连/最近密码根路径：连接成功直接进入目标根（同一目标才有效，模态里
	// 改过目标就回落浏览流程）。只有已建立过连接的同一根才保留会话走
	// resume；重启恢复的未连接 tab（transportGen=0）按首次进入根重置落地。
	if p.pendingRoot != "" {
		if pr, ppath, perr := parseRootSpec(p.pendingRoot); perr == nil && sameRemote(pr, rp) {
			if ws.mode == "work" && ws.root == p.pendingRoot && ws.conn.down() && ws.transportGen != 0 {
				ws.resumeRemoteRoot(pr, ppath, r.conn)
			} else {
				ws.applyRemoteRoot(pr, ppath, r.conn)
			}
			return
		}
	}
	// 选择器切到远程传输：位置记忆按传输独立，回到远程主目录起步
	ws.dirPickSwapTransport(r.conn, rp)
	ws.openDirPicker()
}

// closeConnect 经模态栈关闭连接/新建模态：只关顶层，下层服务器列表保持
// 打开并自动恢复。
func (ws *workspace) closeConnect() {
	ws.modals.close(modalConnect)
}

// closeConnectState 是连接/新建模态的真实关闭收尾（清密码/错误与确认态）。
// 世代 bump 让在途拨号的结果整体作废；busy 复位，重开模态不被旧拨号占住。
func (ws *workspace) closeConnectState() {
	p := &ws.connect
	p.open = false
	p.busy = false
	p.gen++
	p.pass = ""
	p.err = ""
	p.fpr = ""
	p.pendingRoot = ""
	p.saveMode, p.editKey, p.fixedIdentity = false, "", false
	p.mismatchRecorded, p.mismatchNew, p.mismatchKey, p.updateHK = "", "", nil, false
	bumpSig(&p.openRev)
	bumpSig(&p.rev)
}

// connectDialog 挂载连接/新建模态（统一走 mountModal 的 open signal 回写）。
func connectDialog(ws *workspace) {
	p := &ws.connect
	if p.openRev == nil {
		return
	}
	mountModal(p.openRev, func() bool { return p.open }, ws.closeConnect, func(open *ui.Signal[bool]) {
		connectDialogBody(ws, open)
	})
}

// connectErrScope 判定错误文本归属的可修正字段：空密码/认证失败归密码，
// 其余（目标格式、连接失败等）归目标；固定档案只有密码可改。
func connectErrScope(p *connectPane) string {
	if p.err == "" {
		return ""
	}
	if p.err == "请输入密码" || strings.Contains(strings.ToLower(p.err), "auth") {
		return "password"
	}
	if p.fixedIdentity {
		return "password"
	}
	return "target"
}

func connectDialogBody(ws *workspace, open *ui.Signal[bool]) {
	p := &ws.connect
	ensureConnectSignals(p)
	tk := appTokens()
	title := "连接远程"
	subtitle := "经 SSH/SFTP 浏览远程目录；密码不保存，仅本次连接使用"
	if p.saveMode {
		title = "新建连接"
		subtitle = "保存服务器配置；密码不保存，连接时再输入"
		if p.editKey != "" {
			title = "编辑连接"
			subtitle = "修改服务器配置；密码不保存，连接时再输入"
		}
	} else if p.fixedIdentity {
		subtitle = "目标与认证方式来自已保存服务器；密码不保存，仅本次连接使用"
	}
	showDialog(open, dialogOptions{
		title:    title,
		subtitle: subtitle,
		width:    480,
		body: func() {
			// 控件只建一次：busy/错误/认证切换经持久信号绑定与局部 Show 更新，
			// 输入框不重建、焦点不丢；忙碌期间输入禁用，错误留在表单原位可修正重试。
			ui.Column().Style(s.Width(s.Fill), s.Gap(tk.Space(2))).Children(func() {
				var targetEl *ui.TextInputElement
				if p.fixedIdentity && !p.saveMode {
					// 已保存档案的连接：地址与认证方式只读展示，只有密码可输入
					connectFixedIdentity(tk, p.target, connectAuth(p))
				} else {
					// 单目标框：用户按 ssh 习惯写 user@host（兼容 ssh 前缀与 :端口）
					targetEl = ui.TextInputBase(p.targetSig).Placeholder("user@host（可带 :端口），如 root@10.0.0.5:2222")
					targetEl.OnChange(func() { p.target = p.targetSig.Peek() })
					targetEl.OnSubmit(func() { ws.connectRemote() })
					targetEl.Style(s.Height(28), s.Padding(0, 8), s.Radius(tk.RowRadius), s.FontSize(tk.FontSM), s.Background(tk.Background), s.BorderWidth(1), s.BorderColor(tk.Border), s.Grow(1)).
						Key("connect-target").Label("目标").
						Disabled(func() bool { p.rev.Get(); return p.busy })
					// 认证方式显式选择（不靠密码框空/非空猜）；信号持久，切换不重建控件
					ui.Row().Style(s.Width(s.Fill), s.Gap(tk.Space(1.5)), s.Align(s.Center)).Children(func() {
						ui.Text("认证方式").Style(s.FontSize(tk.FontSM), s.TextColor(tk.Muted), s.NoShrink(true))
						seg := ui.Segmented(p.authSig, "密钥认证", "密码认证")
						seg.Key("connect-auth").Label("认证方式")
						seg.Choice(0).Disabled(func() bool { p.rev.Get(); return p.busy })
						seg.Choice(1).Disabled(func() bool { p.rev.Get(); return p.busy })
					})
					ui.Watch(p.authSig.Get, func(v, _ int) {
						next := store.SSHAuthKeys
						if v == 1 {
							next = store.SSHAuthPassword
						}
						if connectAuth(p) == next && p.auth != "" {
							return
						}
						p.auth = next
						p.pass = ""
						p.passSig.Set("")
						bumpSig(&p.rev)
					})
				}
				hint := ui.Text(func() string {
					p.rev.Get()
					if p.saveMode {
						if connectAuth(p) == store.SSHAuthPassword {
							return "密码不保存，连接时再输入"
						}
						return "使用 ~/.ssh 默认密钥（id_ed25519 / id_ecdsa / id_rsa）"
					}
					return "使用 ~/.ssh 默认密钥（id_ed25519 / id_ecdsa / id_rsa）"
				}).Style(s.FontSize(tk.FontSM), s.TextColor(tk.Muted)).
					Hidden(func() bool {
						p.rev.Get()
						return !p.saveMode && connectAuth(p) == store.SSHAuthPassword
					})
				var passEl *ui.TextInputElement
				if !p.saveMode {
					// 密码框不显示回显：认证凭据只进内存，不进任何日志或配置。
					// 始终挂载、认证切换只切 Hidden，保持同一输入控件与状态。
					passEl = ui.TextInputBase(p.passSig).Placeholder("输入密码（不保存，仅本次连接）")
					passEl.OnChange(func() { p.pass = p.passSig.Peek() })
					passEl.OnSubmit(func() { ws.connectRemote() })
					passEl.Password(true)
					passEl.Style(s.Height(28), s.Padding(0, 8), s.Radius(tk.RowRadius), s.FontSize(tk.FontSM), s.Background(tk.Background), s.BorderWidth(1), s.BorderColor(tk.Border), s.Width(s.Fill)).
						Key("connect-pass").Label("密码").
						Disabled(func() bool { p.rev.Get(); return p.busy }).
						Hidden(func() bool {
							p.rev.Get()
							return connectAuth(p) != store.SSHAuthPassword
						})
					// 已保存密码档案弹窗直接落在密码框，用户可立刻输入；密钥
					// 方式打开后切到密码方式也同样聚焦（AutoFocus 对初始隐藏
					// 的元素不生效，切换经 Watch 显式聚焦）
					if connectAuth(p) == store.SSHAuthPassword {
						passEl.AutoFocus()
					}
					ui.Watch(p.authSig.Get, func(v, _ int) {
						if v == 1 {
							// 等本帧把密码框从 Hidden 放出后再聚焦
							ui.AfterFrame(func() {
								if p.open && connectAuth(p) == store.SSHAuthPassword {
									passEl.Focus()
								}
							})
						}
					})
				}
				ui.Show(func() bool {
					p.rev.Get()
					return p.fpr != ""
				}, func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(tk.Space(1))).Children(func() {
						ui.Text("首次连接该主机，请核对服务器公钥指纹：").
							Style(s.FontSize(tk.FontSM), s.TextColor(tk.Muted))
						ui.Text(func() string {
							p.rev.Get()
							return p.fpr
						}).Style(s.Font(monoFont()), s.FontSize(tk.FontSM), s.Width(s.Fill))
						cb := ui.Checkbox(p.rememberSig, "信任此主机并写入 known_hosts")
						cb.Disabled(func() bool { p.rev.Get(); return p.busy })
						ui.Watch(p.rememberSig.Get, func(v, _ bool) {
							p.rememberHost = v
						})
					})
				})
				ui.Show(func() bool {
					p.rev.Get()
					return p.mismatchNew != ""
				}, func() {
					// 记录不符 = 密钥轮换或指向劫持：结构固定为「错误提示 /
					// known_hosts 记录 / 旧 / 新 / 确认」，新旧并列给用户核对，
					// 显式授权才改写记录文件
					ui.Column().Style(s.Width(s.Fill), s.Gap(tk.Space(1))).Children(func() {
						ui.Text("主机密钥与 known_hosts 记录不符").
							Style(s.FontSize(tk.FontSM), s.TextColor(tk.Danger))
						ui.Text("known_hosts 记录").
							Style(s.FontSize(tk.FontSM), s.TextColor(tk.Muted))
						ui.Text(func() string {
							p.rev.Get()
							return "旧：" + p.mismatchRecorded
						}).Style(s.Font(monoFont()), s.FontSize(tk.FontSM), s.Width(s.Fill))
						ui.Text(func() string {
							p.rev.Get()
							return "新：" + p.mismatchNew
						}).Style(s.Font(monoFont()), s.FontSize(tk.FontSM), s.Width(s.Fill))
						cb := ui.Checkbox(p.updateHKSig, "我已确认主机身份，更新 known_hosts 记录并连接")
						cb.Disabled(func() bool { p.rev.Get(); return p.busy })
						ui.Watch(p.updateHKSig.Get, func(v, _ bool) {
							p.updateHK = v
						})
					})
				})
				// 错误文本是实时警告区域；出现/变化即播报，字段用 Invalid/ErrorMessage 关联。
				errEl := ui.Text(func() string {
					p.rev.Get()
					return p.err
				}).Role(ui.RoleAlert).Style(s.FontSize(tk.FontSM), s.TextColor(tk.Danger)).
					Hidden(func() bool {
						p.rev.Get()
						return p.err == ""
					})
				if targetEl != nil {
					targetEl.DescribedBy(hint).
						Invalid(func() bool { p.rev.Get(); return connectErrScope(p) == "target" }).
						ErrorMessage(errEl)
				}
				if passEl != nil {
					passEl.DescribedBy(hint).
						Invalid(func() bool { p.rev.Get(); return connectErrScope(p) == "password" }).
						ErrorMessage(errEl)
				}
			})
		},
		actions: func() {
			// 取消始终可点（在途拨号也允许取消，世代守卫会作废迟到结果）；
			// 主按钮在忙碌时禁用并保留宽度，文案换成 spinner + 连接中…。
			ui.Button("取消").OnClick(func() { ws.closeConnect() })
			if p.saveMode {
				ui.PrimaryButton("保存").Style(s.MinWidth(112)).
					Disabled(func() bool { p.rev.Get(); return p.busy }).
					OnClick(func() { ws.saveServer() })
				return
			}
			label := func() string {
				p.rev.Get()
				if p.busy {
					return "连接中…"
				}
				switch {
				case p.fpr != "":
					return "信任并连接"
				case p.mismatchNew != "":
					return "更新并连接"
				default:
					return "连接"
				}
			}
			btn := ui.PrimaryButton("").Label(label).Style(s.MinWidth(112)).
				Disabled(func() bool { p.rev.Get(); return p.busy }).
				OnClick(func() { ws.connectRemote() })
			btn.Children(func() {
				ui.Show(func() bool { p.rev.Get(); return p.busy }, func() {
					ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
						ui.Spinner().Style(s.Width(12), s.Height(12))
						ui.Text("连接中…")
					})
				}, func() {
					ui.Text(label)
				})
			})
		},
	})
}

// connectFixedIdentity 是已保存档案的只读连接信息：SSH 地址与认证方式
// 固定展示，不提供输入/切换控件；密码在下方单独输入。
func connectFixedIdentity(tk tokens, target, auth string) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(tk.Space(1))).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(tk.Space(1.5)), s.Align(s.Center)).Children(func() {
			ui.Text("SSH 地址").Style(s.FontSize(tk.FontSM), s.TextColor(tk.Muted), s.NoShrink(true))
			ui.Text(target).Style(s.Font(monoFont()), s.FontSize(tk.FontMD), s.SingleLine(true), s.Overflow(s.ClipX), s.Grow(1)).TruncateMiddle().Tooltip(target)
		})
		ui.Row().Style(s.Width(s.Fill), s.Gap(tk.Space(1.5)), s.Align(s.Center)).Children(func() {
			ui.Text("认证方式").Style(s.FontSize(tk.FontSM), s.TextColor(tk.Muted), s.NoShrink(true))
			ui.Text(serverAuthLabel(auth)).Style(s.FontSize(tk.FontSM), s.TextColor(tk.Text))
		})
	})
}
