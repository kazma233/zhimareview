package main

import (
	"context"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"zhimareview/internal/fsx"
	"zhimareview/internal/store"
)

// serverPane 是入口页「连接远程…」打开的已保存服务器列表模态状态。
// open/rev 驱动挂载与正文重建；busy/gen 是密钥档案自动建连的在途状态与
// 世代（关闭模态或新建会话后迟到结果作废并关闭连接）。
type serverPane struct {
	open       bool
	rev        *ui.Signal[int]
	openRev    *ui.Signal[int]
	listRev    *ui.Signal[int]
	busy       bool
	connecting string // 在途自动建连的目标（连接中提示展示用）
	gen        int
}

// serverRemovePane 是移除服务器档案的二次确认模态状态：记录待移除档案，
// 确认后才真正落盘删除；取消/关闭不改列表。
type serverRemovePane struct {
	open   bool
	rev    *ui.Signal[int]
	server store.SSHServer
}

// sshServerList 返回当前服务器档案：生产环境归 application（跨 tab 共享、
// 落盘 ssh_servers.json），headless 测试落 worker 自带的 localServers。
func (ws *workspace) sshServerList() []store.SSHServer {
	if ws.app != nil {
		return ws.app.sshServers
	}
	return ws.localServers
}

// setSSHServerList 替换档案列表并在应用环境同步落盘（写失败静默，内存
// 仍然生效，与 saveConfig 同契约）。
func (ws *workspace) setSSHServerList(list []store.SSHServer) {
	if ws.app != nil {
		ws.app.sshServers = list
		ws.app.saveSSHServers()
	} else {
		ws.localServers = list
	}
	if ws.servers.listRev != nil {
		ws.servers.listRev.Set(ws.servers.listRev.Peek() + 1)
	}
}

// findSSHServer 按规范化目标查找服务器档案。
func (ws *workspace) findSSHServer(rp *fsx.Remote) (store.SSHServer, bool) {
	if rp == nil {
		return store.SSHServer{}, false
	}
	key := store.SSHServerKey(rp.User, rp.Host, rp.Port)
	for _, sv := range ws.sshServerList() {
		if sv.Key() == key {
			return sv, true
		}
	}
	return store.SSHServer{}, false
}

// isPasswordProfile 报告目标是否有密码认证档案：密码不落盘，认证与重连
// 分流都按这一条判定。
func (ws *workspace) isPasswordProfile(rp *fsx.Remote) bool {
	sv, ok := ws.findSSHServer(rp)
	return ok && sv.Auth == store.SSHAuthPassword
}

// saveSSHServer 按规范化目标保存/更新服务器档案；replaceKey 非空且与
// 新目标不同时先删掉旧档案（编辑改目标）。auth 来自本次实际连接方式
// （"key"/"password" 与 store 常量都认）。
func (ws *workspace) saveSSHServer(rp *fsx.Remote, auth, replaceKey string) {
	if rp == nil {
		return
	}
	if auth == store.SSHAuthPassword || auth == "password" {
		auth = store.SSHAuthPassword
	} else {
		auth = store.SSHAuthKeys
	}
	next := ws.sshServerList()
	if replaceKey != "" && replaceKey != store.SSHServerKey(rp.User, rp.Host, rp.Port) {
		next = store.RemoveSSHServer(next, replaceKey)
	}
	next = store.UpsertSSHServer(next, store.SSHServer{
		User: rp.User,
		Host: rp.Host,
		Port: rp.Port,
		Auth: auth,
	})
	ws.setSSHServerList(next)
}

// rememberSSHServer 在连接成功后保存/更新档案（不改目标，仅 upsert）。
func (ws *workspace) rememberSSHServer(rp *fsx.Remote, auth string) {
	ws.saveSSHServer(rp, auth, "")
}

// openEditServer 打开服务器编辑模态：保存模式预填目标与认证方式，保存
// 时更新原档案（改目标则移除旧 key），不拨号、不收集密码。
func (ws *workspace) openEditServer(sv store.SSHServer) {
	ws.openConnectModal(serverTarget(sv), sv.Auth, "", nil, true, sv.Key(), false)
}

// askRemoveSSHServer 打开移除确认：真正删除只在 confirmRemoveSSHServer。
func (ws *workspace) askRemoveSSHServer(sv store.SSHServer) {
	p := &ws.serverRemove
	p.server = sv
	p.open = true
	ws.modals.push(modalServerRemove)
	bumpSig(&p.rev)
}

// closeServerRemove 经模态栈关闭确认模态（取消/关闭只露回服务器列表）。
func (ws *workspace) closeServerRemove() {
	ws.modals.close(modalServerRemove)
}

func (ws *workspace) closeServerRemoveState() {
	p := &ws.serverRemove
	if !p.open {
		return
	}
	p.open = false
	p.server = store.SSHServer{}
	bumpSig(&p.rev)
}

// confirmRemoveSSHServer 是确认后的真实删除；known_hosts 与最近目录记录不动。
func (ws *workspace) confirmRemoveSSHServer() {
	p := &ws.serverRemove
	if !p.open {
		return
	}
	ws.acceptRemoveSSHServer(p.server)
}

// acceptRemoveSSHServer 由警告框按钮触发：动作以打开时的档案快照为准，
// 先关模态栈再删档，不依赖 Watch/OnClick 的先后且只执行一次。
func (ws *workspace) acceptRemoveSSHServer(sv store.SSHServer) {
	p := &ws.serverRemove
	p.server = store.SSHServer{}
	if p.open {
		ws.closeServerRemove()
	}
	ws.removeSSHServer(sv.Key())
}

// removeSSHServer 移除一条服务器档案（只在确认模态里调用）。
func (ws *workspace) removeSSHServer(key string) {
	ws.setSSHServerList(store.RemoveSSHServer(ws.sshServerList(), key))
	bumpSig(&ws.servers.rev)
}

// remoteFromServer 把档案转换成连接目标。
func remoteFromServer(sv store.SSHServer) *fsx.Remote {
	return &fsx.Remote{User: sv.User, Host: sv.Host, Port: sv.Port}
}

// serverTarget 是服务器列表展示的连接目标文本（与会话/徽标同一格式）。
func serverTarget(sv store.SSHServer) string {
	return remoteFromServer(sv).Target()
}

// serverAuthLabel 是认证图标的无障碍名与 tooltip。
func serverAuthLabel(auth string) string {
	if auth == store.SSHAuthPassword {
		return "密码认证"
	}
	return "密钥认证"
}

// serverAuthIcon 是目标行首的认证方式图标（密钥绿 / 密码橙）：图标先于
// 目标文字，视觉上不额外占一段标签文字。
func serverAuthIcon(tk tokens, auth string) ui.Element {
	color := tk.StatusAdd
	icon := icKey
	if auth == store.SSHAuthPassword {
		color = tk.StatusMod
		icon = icLock
	}
	// 与右侧文字同一垂直中线：图标自身的字形已在框内居中，不再用
	// MarginTop 手工偏移（字号随主题缩放时固定偏移会偏斜）。
	el := ui.Icon(icon).Style(s.Width(14), s.Height(14), s.NoShrink(true), s.AlignSelf(s.Center), s.TextColor(color))
	return el.Label(serverAuthLabel(auth)).Tooltip(serverAuthLabel(auth))
}

// openServers 打开已保存服务器列表（入口页「连接远程…」）。
func (ws *workspace) openServers() {
	p := &ws.servers
	p.open = true
	p.busy = false
	p.connecting = ""
	p.gen++
	ws.modals.push(modalServers)
	bumpSig(&p.openRev)
	bumpSig(&p.rev)
}

// closeServers 经模态栈关闭服务器列表（连带关闭压在其上的连接/新建模态）。
func (ws *workspace) closeServers() {
	ws.modals.close(modalServers)
}

// closeServersState 是服务器列表的真实关闭收尾：在途自动建连按 gen 作废
// 并显式关闭连接。
func (ws *workspace) closeServersState() {
	p := &ws.servers
	if !p.open && !p.busy {
		return
	}
	p.open = false
	p.busy = false
	p.connecting = ""
	p.gen++
	bumpSig(&p.openRev)
	bumpSig(&p.rev)
}

// selectServer 选择一条服务器档案：密码档案直接开预填的密码模态（不先
// 尝试注定失败的空密码密钥拨号）；密钥档案后台自动建连，成功后打开远程
// 目录选择器。
func (ws *workspace) selectServer(sv store.SSHServer) {
	p := &ws.servers
	if p.busy {
		return
	}
	rp := remoteFromServer(sv)
	if ws.isPasswordProfile(rp) {
		ws.openPasswordPrompt(rp, "")
		return
	}
	p.busy = true
	p.connecting = rp.Target()
	p.gen++
	gen := p.gen
	bumpSig(&p.rev)
	dial := ws.dialRemote
	if dial == nil {
		dial = defaultDialRemote
	}
	start := time.Now()
	loadAsync(ws, context.Background(), func(context.Context) dialResult {
		conn, err := dial(rp, "", false)
		return dialResult{conn: conn, err: err, auth: "key", durationMs: time.Since(start).Milliseconds()}
	}, func(r dialResult) {
		if gen != p.gen || !p.open || ws.closed {
			discardDialConn(r.conn)
			logDebug("transport", "remote.connect.discarded", "作废在途连接结果", "host_id", hostID(rp), "port", rp.Port)
			return
		}
		p.busy = false
		p.connecting = ""
		attrs := []any{"host_id", hostID(rp), "port", rp.Port, "auth", r.auth, "duration_ms", r.durationMs}
		if r.err != nil {
			logConnectFailure(rp, r.err, attrs...)
			bumpSig(&p.rev)
			// 失败转预填连接模态叠在列表上：取消后回到服务器列表。
			ws.retryRemoteConnect(rp, "", r.err)
			return
		}
		logInfo("transport", "remote.connect.ok", "远程连接成功", attrs...)
		ws.closeServers()
		ws.dirPickSwapTransport(r.conn, rp)
		ws.openDirPicker()
	})
}

// serversDialog 挂载服务器列表模态（与 connectDialog 同款重建口径）。
func serversDialog(ws *workspace) {
	p := &ws.servers
	if p.openRev == nil {
		return
	}
	mountModal(p.openRev, func() bool { return p.open }, ws.closeServers, func(open *ui.Signal[bool]) {
		serversDialogBody(ws, open)
	})
}

func serversDialogBody(ws *workspace, open *ui.Signal[bool]) {
	p := &ws.servers
	tk := appTokens()
	showDialog(open, dialogOptions{
		title:    "连接远程",
		subtitle: "选择已保存的服务器，或新建 SSH 连接",
		width:    520,
		body: func() {
			// 列表成员变化才重建列表区（listRev）；自动建连在途只更新各行
			// 绑定：被点的那行显示 spinner + 连接中…，其余行禁用但列表仍在，
			// 弹窗高度与滚动位置不因 busy 跳变。
			ui.DynamicOn(p.listRev.Get, func(int) {
				servers := ws.sshServerList()
				if len(servers) == 0 {
					ui.Text("还没有保存的服务器").Style(s.Width(s.Fill), s.Padding(func() s.Edges { return s.Pad(tk.Space(3)(), 0) }), s.Align(s.Center), s.FontSize(tk.FontMD), s.TextColor(tk.Muted))
					return
				}
				// 列表可能很长：限高滚动，左右用对称 ScrollbarGutter 内边距给
				// 覆盖式滚动条槽让位（与最近目录列表同口径）。
				ui.ScrollView().Key("server-list-scroll").Style(s.Width(s.Fill), s.MaxHeight(280), s.Padding(func() s.Edges { return s.Pad(0, tk.ScrollbarGutter()) })).Children(func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(tk.Space(1.5))).Children(func() {
						for _, sv := range servers {
							sv := sv
							serverRow(ws, tk, sv)
						}
					})
				})
			})
		},
		actions: func() {
			ui.Button("取消").OnClick(func() { open.Set(false) })
			ui.PrimaryButton("新建连接…").Disabled(func() bool {
				p.rev.Get()
				return p.busy
			}).OnClick(func() {
				ws.openNewServer()
			})
		},
	})
}

// serverRemoveDialog 是移除服务器档案的二次确认：确认后才落盘删除，
// 取消/Esc/点背景只关确认并回到仍打开的服务器列表。
func serverRemoveDialog(ws *workspace) {
	p := &ws.serverRemove
	mountModal(p.rev, func() bool { return p.open }, ws.closeServerRemove, func(open *ui.Signal[bool]) {
		sv := p.server
		ui.AlertDialog(open, "移除服务器",
			"只删除保存的服务器配置，不影响 known_hosts 与最近目录记录\n"+serverTarget(sv),
			ui.AlertButton{Label: "取消"},
			ui.AlertButton{Label: "移除", Destructive: true, OnClick: func() {
				ws.acceptRemoveSSHServer(sv)
			}},
		)
	})
}

// serverRowState 是服务器行右侧状态区的三种呈现。
type serverRowState int

const (
	serverRowIdle serverRowState = iota
	serverRowConnecting
	serverRowDisabled
)

// serverRow 是一条紧凑服务器卡片：认证图标在最前，后面是目标文本；
// 编辑/移除按钮只在行 hover 或键盘焦点在行内时显示并接收输入（静止时
// 点击穿透到行连接区）。自动建连在途时该行右侧换成 spinner + 连接中…，
// 其余行禁用；行高与列表成员保持不变。连接区与浮动动作是兄弟按钮，
// 不把可点动作嵌进整行按钮里（点击归属与无障碍树都正确）。
func serverRow(ws *workspace, tk tokens, sv store.SSHServer) {
	p := &ws.servers
	target := serverTarget(sv)
	hovered := ui.NewSignal(false)
	// 显式定高 + 内容区填满高度后 Align 居中：不依赖主题按钮的默认内容
	// 排布，文字与图标都在行高正中。
	row := ui.Row().Group().Style(
		s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Start),
		s.Width(s.Fill), s.Height(func() float32 { return tk.RowH() + 16 }), s.Padding(func() s.Edges { return s.Pad(0, tk.Space(2.5)()) }),
		s.Radius(tk.RowRadius), s.Background(tk.Surface), s.BorderWidth(1), s.BorderColor(tk.Border),
		s.Hover(s.Background(tk.SurfaceHover)),
	)
	row.OnHover(hovered.Set)
	row.Children(func() {
		sel := ui.ButtonBase().Label("连接 "+target).
			Style(s.Grow(1), s.Height(s.Fill), s.Justify(s.Start), s.Gap(tk.Space(1.5)), s.NoShrink(false)).
			Disabled(func() bool {
				p.rev.Get()
				return p.busy
			})
		sel.Children(func() {
			serverAuthIcon(tk, sv.Auth)
			// 目标文本按内容宽、空间不足才收缩；与图标同一垂直中线。
			ui.Text(target).Style(s.Font(monoFont()), s.FontSize(tk.FontMD), s.SingleLine(true), s.Overflow(s.ClipX), s.Shrink(1), s.AlignSelf(s.Center)).TruncateMiddle().Tooltip(target)
		})
		sel.OnClick(func() { ws.selectServer(sv) })
		// 右侧状态区：在途显示连接状态，空闲显示 hover/焦点浮动的编辑与移除。
		ui.DynamicOn(func() serverRowState {
			p.rev.Get()
			switch {
			case p.busy && p.connecting == target:
				return serverRowConnecting
			case p.busy:
				return serverRowDisabled
			default:
				return serverRowIdle
			}
		}, func(state serverRowState) {
			switch state {
			case serverRowConnecting:
				ui.Row().Style(s.Gap(tk.Space(1)), s.Align(s.Center), s.NoShrink(true)).Children(func() {
					ui.Spinner().Style(s.Width(12), s.Height(12), s.TextColor(tk.Accent))
					ui.Text("连接中…").Style(s.FontSize(tk.FontXS), s.TextColor(tk.Muted))
				})
			case serverRowIdle:
				// 浮动操作只在行 hover/焦点在行内时显示：编辑/移除不触发连接。
				edit := hoverAction(tk, "编辑 "+target, "编辑连接配置", icEdit, hovered.Get, row.FocusWithin)
				edit.OnClick(func() { ws.openEditServer(sv) })
				rm := hoverAction(tk, "移除 "+target, "移除服务器", icClose, hovered.Get, row.FocusWithin)
				rm.OnClick(func() { ws.askRemoveSSHServer(sv) })
			}
		})
	})
}

// hoverAction 是服务器行右侧的浮动图标按钮：仅行 hover 或键盘焦点在行内
// 时显示并接收输入（静止时点击穿透到整行连接），tooltip/无障碍名按动作
// 区分。图标走 ui.Icon 元素（由框架对齐），不用自定义绘制补偏移。
func hoverAction(tk tokens, label, tooltip string, icon *ui.SVG, hovered, focused func() bool) ui.Element {
	btn := ui.ButtonBase().Label(label).Tooltip(tooltip)
	btn.Style(s.Width(22), s.Height(22), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center),
		s.Radius(tk.BadgeRadius), s.TextColor(tk.Muted),
		s.Opacity(0), s.GroupHover(s.Opacity(1)), s.GroupFocusWithin(s.Opacity(1)),
		s.Hover(s.Background(tk.SurfaceHover), s.TextColor(tk.Text)))
	btn.IgnoreInput(func() bool { return !hovered() && !focused() })
	btn.Children(func() {
		ui.Icon(icon).Style(s.Width(14), s.Height(14), s.NoShrink(true))
	})
	return btn
}
