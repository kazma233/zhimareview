package main

import (
	"errors"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"golang.org/x/crypto/ssh"
	"zhimareview/internal/fsx"
)

// connectPane 是连接远程的模态状态。target 是单个输入框（user@host，
// 兼容 ssh 前缀与 :端口）；每次打开空着起步，重连重试除外（由转模态
// 路径按失败根预填）。密码与信任态只在模态生命周期内存在，不落盘。
// 字段唯一写点：openConnect/connectRemote 与渲染帧里的草稿回写。
type connectPane struct {
	open   bool
	rev    *ui.Signal[int]
	target string // user@host[:port]，兼容 "ssh " 与 ssh:// 前缀
	pass   string
	trust  bool // 未知主机「信任并连接」勾选，仅影响本次连接
	err    string
	busy   bool
	fpr    string // 未知主机指纹：非空时模态显示确认勾选
	// 主机密钥记录不符（轮换）：新旧指纹都展示，用户确认后更新
	// known_hosts 再连；mismatchKey 是本次出示的新公钥本体
	mismatchRecorded string
	mismatchNew      string
	mismatchKey      ssh.PublicKey
	updateHK         bool
	khPath           string
	// pendingRoot 是重连重试的目标根（非空时连接成功直接进入该根，
	// 不绕浏览）；仅与模态当前目标一致时生效
	pendingRoot string
	// gen 是模态会话世代：关闭/重开/重试转写都会 +1，在途拨号按它作废
	// ——取消后的迟到成功不能把选择器顶开，重开后的旧失败也不能落到
	// 新模态里
	gen int
}

// openConnect 打开连接模态；目标每次空着起步（远程根可从最近列表直接
// 进，重连重试的预填在转模态路径）。
func (ws *workspace) openConnect() {
	p := &ws.connect
	if !p.open {
		p.target, p.pass, p.trust, p.err, p.fpr, p.khPath = "", "", false, "", "", fsx.DefaultKnownHostsPath()
		p.mismatchRecorded, p.mismatchNew, p.mismatchKey, p.updateHK = "", "", nil, false
		p.pendingRoot = ""
		// 全新模态会话：旧世代在途拨号作废，busy 复位
		p.gen++
		p.busy = false
	}
	p.open = true
	bumpSig(&p.rev)
}

// connectRemote 发起连接：目标解析成 Remote（错误留在模态内），建连在
// 后台。未知主机失败带指纹回模态，勾选信任后重连；其他失败留在模态内
// 显示。成功关闭模态并打开远程目录选择器（起始位置 = 远程主目录）。
func (ws *workspace) connectRemote() {
	p := &ws.connect
	if p.busy {
		return
	}
	rp, err := parseSshTarget(p.target)
	if err != nil {
		p.err = err.Error()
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
	// ——拨号期间用户仍在输入框改密码、勾信任，读共享字段是数据竞争
	password, trust := p.pass, p.trust || p.updateHK
	auth := "key"
	if password != "" {
		auth = "password"
	}
	gen := p.gen
	start := time.Now()
	loadAsync(ws, func() dialResult {
		conn, err := dial(rp, password, trust)
		return dialResult{conn: conn, err: err, auth: auth, durationMs: time.Since(start).Milliseconds()}
	}, func(r dialResult) { ws.finishConnect(gen, rp, r) })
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
	// 记录不符经用户确认重连的：更新 known_hosts 后才算完成，失败留在
	// 模态里重试（连接显式关闭，不悬空等重试再拨一条）
	if p.updateHK {
		key := p.mismatchKey
		if s, ok := r.conn.(*fsx.SSH); ok && s.HostKey() != nil {
			key = s.HostKey()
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
	p.open = false
	bumpSig(&p.rev)
	// 重连重试路径：连接成功直接进入目标根（同一目标才有效，模态里
	// 改过目标就回落浏览流程）
	if p.pendingRoot != "" {
		if pr, ppath, perr := parseRootSpec(p.pendingRoot); perr == nil && sameRemote(pr, rp) {
			ws.applyRemoteRoot(pr, ppath, r.conn)
			return
		}
	}
	// 选择器切到远程传输：位置记忆按传输独立，回到远程主目录起步
	ws.dirPickSwapTransport(r.conn, rp)
	ws.openDirPicker()
}

// closeConnect 取消连接（清错误与确认态，host/user 保留供下次预填）。
// 世代 bump 让在途拨号的结果整体作废；busy 复位，重开模态不被旧拨号
// 占住「连接中…」。
func (ws *workspace) closeConnect() {
	p := &ws.connect
	p.open = false
	p.busy = false
	p.gen++
	p.err = ""
	p.fpr = ""
	p.pendingRoot = ""
	p.mismatchRecorded, p.mismatchNew, p.mismatchKey, p.updateHK = "", "", nil, false
	bumpSig(&p.rev)
}

// connectDialog 挂载连接远程模态（dirPickDialog 同款挂载与回写口径）。
func connectDialog(ws *workspace) {
	p := &ws.connect
	ui.DynamicOn(p.rev.Get, func(int) {
		if !p.open {
			return
		}
		open := ui.NewSignal(true)
		ui.Watch(open.Get, func(v, _ bool) {
			if !v {
				ws.closeConnect()
			}
		})
		connectDialogBody(ws, open)
	})
}

func connectDialogBody(ws *workspace, open *ui.Signal[bool]) {
	p := &ws.connect
	tk := appTokens()
	showDialog(open, dialogOptions{
		title:    "连接远程",
		subtitle: "经 SSH/SFTP 浏览远程目录；目标填 user@host，密码留空用默认密钥",
		width:    480,
		body: func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(tk.Space(2))).Children(func() {
				// 单目标框：用户按 ssh 习惯写 user@host（兼容 ssh 前缀与 :端口）
				connectInput("user@host（可带 :端口），如 root@10.0.0.5:2222", "connect-target", &p.target, "目标")
				// 密码框不显示回显：认证凭据只进内存，不进任何日志或配置
				pass := ui.NewSignal(p.pass)
				inp := ui.TextInputBase(pass).Placeholder("留空使用默认密钥")
				inp.OnChange(func() { p.pass = pass.Peek() })
				inp.Password(true)
				inp.Style(s.Height(28), s.Padding(0, 8), s.Radius(tk.RowRadius), s.FontSize(tk.FontSM), s.Background(tk.Background), s.BorderWidth(1), s.BorderColor(tk.Border), s.Width(s.Fill)).
					Key("connect-pass").Label("密码")
				if p.fpr != "" {
					ui.Column().Style(s.Width(s.Fill), s.Gap(tk.Space(1))).Children(func() {
						ui.Text("首次连接该主机，请核对服务器公钥指纹：").
							Style(s.FontSize(tk.FontSM), s.TextColor(tk.Muted))
						ui.Text(p.fpr).Style(s.Font(monoFont()), s.FontSize(tk.FontSM), s.Width(s.Fill))
						trust := ui.NewSignal(p.trust)
						ui.Checkbox(trust, "本次连接信任此主机，不写入 known_hosts")
						ui.Watch(trust.Get, func(v, _ bool) {
							p.trust = v
						})
					})
				}
				if p.mismatchNew != "" {
					// 记录不符 = 密钥轮换或指向劫持：结构固定为「错误提示 /
					// known_hosts 记录 / 旧 / 新 / 确认」，新旧并列给用户核对，
					// 显式授权才改写记录文件
					ui.Column().Style(s.Width(s.Fill), s.Gap(tk.Space(1))).Children(func() {
						ui.Text("主机密钥与 known_hosts 记录不符").
							Style(s.FontSize(tk.FontSM), s.TextColor(tk.Danger))
						ui.Text("known_hosts 记录").
							Style(s.FontSize(tk.FontSM), s.TextColor(tk.Muted))
						ui.Text("旧："+p.mismatchRecorded).
							Style(s.Font(monoFont()), s.FontSize(tk.FontSM), s.Width(s.Fill))
						ui.Text("新："+p.mismatchNew).
							Style(s.Font(monoFont()), s.FontSize(tk.FontSM), s.Width(s.Fill))
						upd := ui.NewSignal(p.updateHK)
						ui.Checkbox(upd, "我已确认主机身份，更新 known_hosts 记录并连接")
						ui.Watch(upd.Get, func(v, _ bool) {
							p.updateHK = v
						})
					})
				}
				if p.err != "" {
					ui.Text(p.err).Style(s.FontSize(tk.FontSM), s.TextColor(tk.Danger))
				}
			})
		},
		actions: func() {
			ui.Button("取消").OnClick(func() { ws.closeConnect() })
			label := "连接"
			switch {
			case p.fpr != "":
				label = "信任并连接"
			case p.mismatchNew != "":
				label = "更新并连接"
			}
			ui.PrimaryButton(label).OnClick(func() { ws.connectRemote() })
		},
	})
}

// connectInput 是模态里的一格输入：草稿存 pane 状态，跨重建保留。
func connectInput(placeholder, key string, draft *string, label string) {
	tk := appTokens()
	sig := ui.NewSignal(*draft)
	inp := ui.TextInputBase(sig).Placeholder(placeholder)
	inp.OnChange(func() { *draft = sig.Peek() })
	inp.Style(s.Height(28), s.Padding(0, 8), s.Radius(tk.RowRadius), s.FontSize(tk.FontSM), s.Background(tk.Background), s.BorderWidth(1), s.BorderColor(tk.Border), s.Grow(1)).
		Key(key).Label(label)
}
