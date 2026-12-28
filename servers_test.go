package main

import (
	"errors"
	"image"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"zhimareview/internal/fsx"
	"zhimareview/internal/store"
)

// inkCenterY 返回区域内满足颜色条件的墨迹垂直中心（像素）：用于验证
// 图标与文字的视觉中线，而不是布局盒中心。
func inkCenterY(img *image.RGBA, r ui.Rect, pred func(r8, g8, b8 uint8) bool) float32 {
	minY, maxY := -1, -1
	x0, x1 := int(r.X)-2, int(r.X+r.W)+2
	y0, y1 := int(r.Y)-4, int(r.Y+r.H)+4
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			cr, cg, cb, _ := img.At(x, y).RGBA()
			if pred(uint8(cr>>8), uint8(cg>>8), uint8(cb>>8)) {
				if minY < 0 || y < minY {
					minY = y
				}
				maxY = y
			}
		}
	}
	if minY < 0 {
		return 0
	}
	return float32(minY+maxY) / 2
}

// 入口页「连接远程…」先打开已保存服务器列表（空列表给出空态与新建入口）。
func TestConnectRemoteEntryOpensServerList(t *testing.T) {
	ws := newWorkspace(nil)
	tt := newWorkspaceTester(ws, 1180, 800)
	tt.Frame()

	if err := tt.Click("连接远程…"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !ws.servers.open {
		t.Fatal("server list modal should open")
	}
	if ws.connect.open {
		t.Fatal("new-connection modal should wait for 新建连接…")
	}
	if !tt.HasText("还没有保存的服务器") || !tt.HasText("新建连接…") {
		t.Fatalf("texts = %q, want empty server list with create action", tt.Texts())
	}
}

// 新建连接只保存配置（不拨号、不收集密码），保存后关闭新建弹窗回到刷新后
// 的服务器列表；取消新建同样回到列表。
func TestNewServerSaveReturnsToList(t *testing.T) {
	ws := newWorkspace(nil)
	dials := 0
	ws.dialRemote = func(*fsx.Remote, string, bool) (fsx.FS, error) {
		dials++
		return &fakeFS{home: "/home/u"}, nil
	}
	tt := newWorkspaceTester(ws, 1180, 800)
	tt.Frame()
	if err := tt.Click("连接远程…"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("新建连接…"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("新建连接") || !tt.HasText("保存") {
		t.Fatalf("texts = %q, want new-server save dialog", tt.Texts())
	}
	// 空目标保存失败：留在弹窗内提示，不关闭也不保存
	if err := tt.Click("保存"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !ws.connect.open || !ws.servers.open || !tt.HasText("需要连接目标") {
		t.Fatalf("empty target save: connect=%v servers=%v texts=%q, want inline validation", ws.connect.open, ws.servers.open, tt.Texts())
	}
	if len(ws.localServers) != 0 {
		t.Fatalf("localServers = %+v, want none saved on validation failure", ws.localServers)
	}
	if err := tt.Focus("目标"); err != nil {
		t.Fatal(err)
	}
	tt.Type("root@example.com")
	if err := tt.Click("密码认证"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("密码不保存，连接时再输入") {
		t.Fatalf("texts = %q, want no password input in save mode", tt.Texts())
	}
	if _, ok := tt.Find("输入密码（不保存，仅本次连接）"); ok {
		t.Fatal("new-server save dialog must not ask for password")
	}
	if err := tt.Click("保存"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	if dials != 0 {
		t.Fatalf("save must not dial, dials = %d", dials)
	}
	if ws.connect.open || !ws.servers.open {
		t.Fatalf("connect.open=%v servers.open=%v, want saved dialog closed and list kept", ws.connect.open, ws.servers.open)
	}
	if !tt.HasText("root@example.com") {
		t.Fatalf("texts = %q, want refreshed list with new row", tt.Texts())
	}
	if _, ok := tt.Find("密码认证"); !ok {
		t.Fatalf("access = %v, want password auth icon", tt.AccessAll())
	}
	if len(ws.localServers) != 1 || ws.localServers[0].Key() != "root@example.com:22" || ws.localServers[0].Auth != store.SSHAuthPassword {
		t.Fatalf("localServers = %+v, want saved password server", ws.localServers)
	}
	if !ws.modals.isOpen(modalServers) || ws.modals.isOpen(modalConnect) {
		t.Errorf("modal stack = %+v %+v, want servers only", ws.modals.order, ws.modals.closeState)
	}

	// 取消新建也回到列表
	if err := tt.Click("新建连接…"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("取消"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if ws.connect.open || !ws.servers.open {
		t.Fatalf("connect.open=%v servers.open=%v, want cancel back to server list", ws.connect.open, ws.servers.open)
	}
}

// 关闭/取消连接模态只关顶层，下层服务器列表保持打开并恢复。
func TestConnectModalCancelReturnsToServerList(t *testing.T) {
	ws := newWorkspace(nil)
	ws.localServers = []store.SSHServer{{User: "u", Host: "h", Port: 2222, Auth: store.SSHAuthPassword}}
	ws.dialRemote = func(*fsx.Remote, string, bool) (fsx.FS, error) {
		t.Error("password profile must not dial keys")
		return &fakeFS{home: "/home/u"}, nil
	}
	tt := newWorkspaceTester(ws, 1180, 800)
	tt.Frame()
	if err := tt.Click("连接远程…"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("u@h:2222"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !ws.connect.open || !ws.servers.open {
		t.Fatalf("connect.open=%v servers.open=%v, want stacked dialogs", ws.connect.open, ws.servers.open)
	}
	if err := tt.Click("取消"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if ws.connect.open || !ws.servers.open {
		t.Fatalf("after cancel: connect.open=%v servers.open=%v, want back to server list", ws.connect.open, ws.servers.open)
	}
	if !tt.HasText("u@h:2222") || !tt.HasText("新建连接…") {
		t.Fatalf("texts = %q, want server list restored", tt.Texts())
	}

	// Esc 关闭顶层同样回到列表
	if err := tt.Click("u@h:2222"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if ws.connect.open || !ws.servers.open {
		t.Fatalf("after Esc: connect.open=%v servers.open=%v, want back to server list", ws.connect.open, ws.servers.open)
	}
}

// 模态栈：关闭下层从顶向下连带关闭；关顶层只露出下层。
func TestModalManagerCascadeClose(t *testing.T) {
	ws := newWorkspace(nil)
	ws.localServers = []store.SSHServer{{User: "u", Host: "h", Port: 2222, Auth: store.SSHAuthPassword}}
	ws.openServers()
	ws.openConnectWith("u@h:2222", store.SSHAuthPassword, "", nil)
	if !ws.modals.isOpen(modalServers) || !ws.modals.isOpen(modalConnect) {
		t.Fatalf("stack = %v, want servers + connect", ws.modals.order)
	}
	// 关顶层：下层服务器列表保留
	ws.closeConnect()
	if ws.connect.open || !ws.servers.open || !ws.modals.isOpen(modalServers) || ws.modals.isOpen(modalConnect) {
		t.Fatalf("after close top: connect=%v servers=%v stack=%v", ws.connect.open, ws.servers.open, ws.modals.order)
	}
	// 再叠一层后关下层：上层连带关闭
	ws.openNewServer()
	ws.closeServers()
	if ws.servers.open || ws.connect.open {
		t.Fatalf("cascade close: servers=%v connect=%v, want both closed", ws.servers.open, ws.connect.open)
	}
	if len(ws.modals.order) != 0 {
		t.Errorf("stack = %v, want empty", ws.modals.order)
	}
}

// 行内浮动编辑按钮：悬停显示，点击只打开编辑模态（不触发连接），保存后
// 原地刷新列表并更新认证方式。
func TestServerListEditUpdatesProfile(t *testing.T) {
	ws := newWorkspace(nil)
	ws.localServers = []store.SSHServer{{User: "u", Host: "h", Port: 2222, Auth: store.SSHAuthKeys}}
	dials := 0
	ws.dialRemote = func(*fsx.Remote, string, bool) (fsx.FS, error) {
		dials++
		return &fakeFS{home: "/home/u"}, nil
	}
	tt := newWorkspaceTester(ws, 1180, 800)
	tt.Frame()
	if err := tt.Click("连接远程…"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	// 浮动编辑按钮未悬停时不可点，且不能误触发连接
	if err := tt.Click("编辑 u@h:2222"); err == nil {
		t.Fatal("edit icon accepted a click without row hover")
	}
	if dials != 0 {
		t.Fatalf("hidden edit click connected, dials = %d", dials)
	}
	if err := tt.Hover("u@h:2222"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("编辑 u@h:2222"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if dials != 0 {
		t.Fatalf("edit must not connect, dials = %d", dials)
	}
	if !ws.connect.open || !ws.servers.open || !ws.connect.saveMode || ws.connect.editKey != "u@h:2222" {
		t.Fatalf("connect=%+v servers.open=%v, want edit modal over list", ws.connect, ws.servers.open)
	}
	if !tt.HasText("编辑连接") || !tt.HasText("u@h:2222") {
		t.Fatalf("texts = %q, want prefilled edit dialog", tt.Texts())
	}
	if err := tt.Click("密码认证"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("保存"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if dials != 0 {
		t.Fatalf("save must not connect, dials = %d", dials)
	}
	if ws.connect.open || !ws.servers.open {
		t.Fatalf("connect.open=%v servers.open=%v, want back to refreshed list", ws.connect.open, ws.servers.open)
	}
	if len(ws.localServers) != 1 || ws.localServers[0].Key() != "u@h:2222" || ws.localServers[0].Auth != store.SSHAuthPassword {
		t.Fatalf("localServers = %+v, want same key with password auth", ws.localServers)
	}
}

// 编辑改目标：旧身份档案移除，新目标新增，不产生重复条目。
func TestServerListEditTargetReplacesOldProfile(t *testing.T) {
	ws := newWorkspace(nil)
	ws.localServers = []store.SSHServer{{User: "root", Host: "a", Port: 22, Auth: store.SSHAuthKeys}}
	ws.openServers()
	ws.openEditServer(ws.localServers[0])
	ws.connect.target = "root@b"
	ws.saveServer()
	if ws.connect.open || !ws.servers.open {
		t.Fatalf("connect.open=%v servers.open=%v, want list after edit save", ws.connect.open, ws.servers.open)
	}
	if len(ws.localServers) != 1 || ws.localServers[0].Key() != "root@b:22" {
		t.Fatalf("localServers = %+v, want old key replaced by root@b", ws.localServers)
	}
}

// 认证图标在目标文字最前面，目标文字紧随其后。
func TestServerListAuthIconPrecedesTarget(t *testing.T) {
	ws := newWorkspace(nil)
	ws.localServers = []store.SSHServer{{User: "root", Host: "example.com", Port: 22, Auth: store.SSHAuthKeys}}
	tt := newWorkspaceTester(ws, 1180, 800)
	tt.Frame()
	if err := tt.Click("连接远程…"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	target, ok := tt.Find("root@example.com")
	if !ok {
		t.Fatalf("target missing: %v", tt.Texts())
	}
	icon, ok := tt.Find("密钥认证")
	if !ok {
		t.Fatalf("auth icon missing: %v", tt.AccessAll())
	}
	if icon.X >= target.X {
		t.Errorf("auth icon x=%.1f target x=%.1f, want icon before text", icon.X, target.X)
	}
	if gap := target.X - (icon.X + icon.W); gap < -1 || gap > 12 {
		t.Errorf("target gap from icon = %.1f, want text immediately after icon", gap)
	}
	// 图标的视觉中线要贴合右侧文字的视觉中线，而不是对齐行容器中心。
	img := tt.Image()
	textY := inkCenterY(img, target, func(r, g, b uint8) bool { return r < 100 && g < 100 && b < 100 })
	iconY := inkCenterY(img, icon, func(r, g, b uint8) bool { return g > 100 && r < 100 && b < 150 })
	if textY == 0 || iconY == 0 {
		t.Fatalf("ink center missing: text=%.1f icon=%.1f texts=%v", textY, iconY, tt.Texts())
	}
	if d := abs32(textY - iconY); d > 1.5 {
		t.Errorf("icon ink center %.1f vs text ink center %.1f (off %.1f DIP), want aligned", iconY, textY, d)
	}
}

// 已保存密钥档案：选择即自动以默认密钥建连并打开目录选择器，无表单。
func TestSavedKeyServerConnectsToPicker(t *testing.T) {
	ws := newWorkspace(nil)
	ws.localServers = []store.SSHServer{{User: "root", Host: "example.com", Port: 22, Auth: store.SSHAuthKeys}}
	f := &fakeFS{home: "/home/u", dirs: map[string][]fsx.Entry{"/home/u": {fdir("proj")}}}
	var dials int
	var dialedPass string
	var dialedTrust bool
	ws.dialRemote = func(r *fsx.Remote, pass string, trust bool) (fsx.FS, error) {
		dials++
		dialedPass, dialedTrust = pass, trust
		return f, nil
	}
	tt := newWorkspaceTester(ws, 1180, 800)
	tt.Frame()

	if err := tt.Click("连接远程…"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("root@example.com") {
		t.Fatalf("texts = %q, want compact saved server row", tt.Texts())
	}
	if _, ok := tt.Find("密钥认证"); !ok {
		t.Fatalf("access = %v, want key auth icon", tt.AccessAll())
	}
	if tt.HasText("直接连接") || tt.HasText("每次连接需输入密码") {
		t.Fatalf("texts = %q, row should not repeat auth behavior hint", tt.Texts())
	}
	if err := tt.Click("root@example.com"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	if dials != 1 || dialedPass != "" || dialedTrust {
		t.Errorf("dial = calls %d pass %q trust %v, want one key dial", dials, dialedPass, dialedTrust)
	}
	if ws.connect.open || ws.servers.open {
		t.Error("no modal should remain open for saved key server")
	}
	if !ws.dirPick.open || ws.dirPick.cur != "/home/u" {
		t.Fatalf("picker open=%v cur=%q, want remote home", ws.dirPick.open, ws.dirPick.cur)
	}
	if ws.dirPick.remote == nil || ws.dirPick.remote.Host != "example.com" {
		t.Errorf("picker remote = %+v, want example.com", ws.dirPick.remote)
	}
}

// 密钥档案自动建连遇到未知主机：转预填模态显示指纹，确认后写入 known_hosts
// 再进目录选择器，档案保持 keys。
func TestSavedKeyServerUnknownHostConfirms(t *testing.T) {
	hostKey := ed25519PubMain(t)
	kh := filepath.Join(t.TempDir(), "known_hosts")
	oldPath := fsx.DefaultKnownHostsPath
	fsx.DefaultKnownHostsPath = func() string { return kh }
	t.Cleanup(func() { fsx.DefaultKnownHostsPath = oldPath })

	ws := newWorkspace(nil)
	ws.localServers = []store.SSHServer{{User: "u", Host: "h", Port: 2222, Auth: store.SSHAuthKeys}}
	f := &fakeFS{home: "/home/u", hostKey: hostKey}
	var dials int
	ws.dialRemote = func(r *fsx.Remote, pass string, trust bool) (fsx.FS, error) {
		dials++
		if trust {
			return f, nil
		}
		return nil, &fsx.UnknownHostError{Fingerprint: "SHA256:auto"}
	}
	ws.openServers()
	ws.selectServer(ws.localServers[0])

	if dials != 1 || !ws.connect.open {
		t.Fatalf("dials=%d connect.open=%v, want auto dial failure -> prefilled modal", dials, ws.connect.open)
	}
	if !ws.servers.open {
		t.Fatal("server list should stay open under failed-key modal")
	}
	if ws.connect.target != "u@h:2222" || ws.connect.fpr != "SHA256:auto" || ws.connect.pendingRoot != "" {
		t.Errorf("modal target=%q fpr=%q pending=%q", ws.connect.target, ws.connect.fpr, ws.connect.pendingRoot)
	}
	ws.connectRemote()
	if !ws.dirPick.open {
		t.Fatal("picker should open after trust confirm")
	}
	if ws.servers.open || ws.connect.open {
		t.Error("server list and connect modals should close after successful connect")
	}
	data, err := os.ReadFile(kh)
	if err != nil {
		t.Fatal(err)
	}
	if !lineHasKeyMain(string(data), hostKey) {
		t.Errorf("known_hosts missing host key:\n%s", data)
	}
}

// 密码档案：选择后不尝试密钥拨号，直接打开目标预填的密码模态；输入密码
// 连接成功进目录选择器。
func TestSavedPasswordServerPromptsPassword(t *testing.T) {
	ws := newWorkspace(nil)
	ws.localServers = []store.SSHServer{{User: "u", Host: "h", Port: 2222, Auth: store.SSHAuthPassword}}
	f := &fakeFS{home: "/home/u", dirs: map[string][]fsx.Entry{"/home/u": {fdir("proj")}}}
	var dials int
	var dialedPass string
	ws.dialRemote = func(r *fsx.Remote, pass string, trust bool) (fsx.FS, error) {
		dials++
		dialedPass = pass
		return f, nil
	}
	tt := newWorkspaceTester(ws, 1180, 800)
	tt.Frame()
	if err := tt.Click("连接远程…"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("u@h:2222"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	if dials != 0 {
		t.Fatalf("password profile must not dial keys first, dials = %d", dials)
	}
	if !ws.connect.open || ws.connect.auth != store.SSHAuthPassword || ws.connect.target != "u@h:2222" || ws.connect.pendingRoot != "" {
		t.Fatalf("connect = %+v, want prefilled password modal", ws.connect)
	}
	if !ws.servers.open {
		t.Fatal("server list should stay open under password modal")
	}
	if !tt.HasText("连接远程") {
		t.Fatalf("texts = %q, want password modal", tt.Texts())
	}
	// 目标与认证方式固定展示，不可编辑；只有密码可输入
	if !tt.HasText("SSH 地址") || !tt.HasText("u@h:2222") || !tt.HasText("密码认证") {
		t.Fatalf("texts = %q, want read-only identity", tt.Texts())
	}
	if err := tt.Focus("目标"); err == nil {
		t.Fatal("saved-server target must not be editable")
	}
	if tt.HasText("密钥认证") {
		t.Fatalf("texts = %q, auth switch must not be offered for fixed identity", tt.Texts())
	}
	// 密码认证方式必须填写密码，空密码不发拨号
	if err := tt.Click("连接"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if dials != 0 || ws.connect.err != "请输入密码" {
		t.Fatalf("empty password: dials=%d err=%q, want inline validation", dials, ws.connect.err)
	}
	if err := tt.Focus("密码"); err != nil {
		t.Fatal(err)
	}
	tt.Type("pw")
	if err := tt.Click("连接"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if dials != 1 || dialedPass != "pw" {
		t.Errorf("dial = calls %d pass %q, want typed password (connect=%+v)", dials, dialedPass, ws.connect)
	}
	if !ws.dirPick.open || ws.connect.open {
		t.Fatalf("picker open=%v connect.open=%v, want picker after password connect", ws.dirPick.open, ws.connect.open)
	}
	if ws.servers.open {
		t.Fatal("server list should close after successful connect")
	}
}

// 密码永不落盘：ssh_servers.json 只存 user/host/port/auth；密码不出现在
// 用户目录任何文件。重启后同一密码档案仍要求重新输入密码。
func TestPasswordNeverPersisted(t *testing.T) {
	dir := t.TempDir()
	if err := store.SaveSSHServers(dir, []store.SSHServer{{User: "u", Host: "h", Port: 2222, Auth: store.SSHAuthPassword}}); err != nil {
		t.Fatal(err)
	}
	a := newApplication(dir)
	ws := a.activeTab()
	f := &fakeFS{home: "/home/u", dirs: map[string][]fsx.Entry{"/home/u": {fdir("proj")}}}
	ws.dialRemote = func(r *fsx.Remote, pass string, trust bool) (fsx.FS, error) {
		if pass != "s3cretpw" {
			t.Errorf("dial pass = %q, want typed password", pass)
		}
		return f, nil
	}
	tt := newWorkspaceTester(ws, 1180, 800)
	tt.Frame()
	if err := tt.Click("连接远程…"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("u@h:2222"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Focus("密码"); err != nil {
		t.Fatal(err)
	}
	tt.Type("s3cretpw")
	if err := tt.Click("连接"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !ws.dirPick.open {
		t.Fatal("picker should open after password connect")
	}

	// 用户目录已落盘文件都不含明文密码
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		data, rerr := os.ReadFile(filepath.Join(dir, e.Name()))
		if rerr != nil {
			t.Fatal(rerr)
		}
		if strings.Contains(string(data), "s3cretpw") {
			t.Errorf("%s leaked password: %s", e.Name(), data)
		}
	}
	raw, err := os.ReadFile(filepath.Join(dir, "ssh_servers.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"auth":"password"`) || !strings.Contains(string(raw), `"host":"h"`) {
		t.Errorf("ssh_servers.json = %s, want password profile without secret", raw)
	}

	// 重启后档案仍在，再次选择仍直接弹密码模态且不自动拨号
	a2 := newApplication(dir)
	ws2 := a2.activeTab()
	dials := 0
	ws2.dialRemote = func(*fsx.Remote, string, bool) (fsx.FS, error) {
		dials++
		return f, nil
	}
	tt2 := newWorkspaceTester(ws2, 1180, 800)
	tt2.Frame()
	if err := tt2.Click("连接远程…"); err != nil {
		t.Fatal(err)
	}
	tt2.Frame()
	if !tt2.HasText("u@h:2222") {
		t.Fatalf("texts = %q, want reloaded server row", tt2.Texts())
	}
	if _, ok := tt2.Find("密码认证"); !ok {
		t.Fatalf("access = %v, want password auth icon", tt2.AccessAll())
	}
	if err := tt2.Click("u@h:2222"); err != nil {
		t.Fatal(err)
	}
	tt2.Frame()
	if dials != 0 || !ws2.connect.open || ws2.connect.auth != store.SSHAuthPassword {
		t.Fatalf("after restart: dials=%d connect=%+v, want password prompt without dialing", dials, ws2.connect)
	}
}

// 最近列表点击密码档案：不试密钥，直接预填密码模态；输入密码成功直达
// 目标根（不绕目录选择器）。
func TestRecentPasswordProfilePromptsPassword(t *testing.T) {
	spec := "ssh://u@h:2222/srv/proj"
	ws := newWorkspace(nil)
	ws.localServers = []store.SSHServer{{User: "u", Host: "h", Port: 2222, Auth: store.SSHAuthPassword}}
	f := &fakeFS{home: "/home/u", dirs: map[string][]fsx.Entry{"/srv/proj": {fdir("src")}}}
	dials := 0
	ws.dialRemote = func(*fsx.Remote, string, bool) (fsx.FS, error) {
		dials++
		return f, nil
	}
	ws.chooseDir(spec)
	if dials != 0 {
		t.Fatalf("dials = %d, want 0 before password", dials)
	}
	if !ws.connect.open || ws.connect.auth != store.SSHAuthPassword || ws.connect.target != "u@h:2222" || ws.connect.pendingRoot != spec {
		t.Fatalf("connect = %+v, want prefilled password modal for recent root", ws.connect)
	}
	ws.connect.pass = "pw"
	ws.connectRemote()
	if dials != 1 {
		t.Errorf("dials = %d, want 1 after password connect", dials)
	}
	if ws.mode != "work" || ws.root != spec || ws.dirPick.open {
		t.Fatalf("mode=%q root=%q picker=%v, want direct root entry", ws.mode, ws.root, ws.dirPick.open)
	}
}

// 重启恢复密码档案：不先拨密钥、不弹失败提醒，回选择态直接开密码模态；
// 成功后续接目标根。
func TestRestorePasswordProfilePromptsPassword(t *testing.T) {
	spec := "ssh://u@h:2222/srv/proj"
	ws := newWorkspace(nil)
	ws.localServers = []store.SSHServer{{User: "u", Host: "h", Port: 2222, Auth: store.SSHAuthPassword}}
	ws.setMode("work")
	ws.root = spec
	f := &fakeFS{home: "/home/u", dirs: map[string][]fsx.Entry{"/srv/proj": {fdir("src")}}}
	dials := 0
	ws.dialRemote = func(*fsx.Remote, string, bool) (fsx.FS, error) {
		dials++
		return f, nil
	}
	ws.restoreRemoteRoot(&fsx.Remote{User: "u", Host: "h", Port: 2222}, "/srv/proj")
	if dials != 0 || ws.restoreFail != nil {
		t.Fatalf("dials=%d restoreFail=%v, want direct password prompt without key dial", dials, ws.restoreFail)
	}
	if ws.mode != "pick" || !ws.connect.open || ws.connect.pendingRoot != spec || ws.connect.auth != store.SSHAuthPassword {
		t.Fatalf("mode=%q connect=%+v, want pick + prefilled password modal", ws.mode, ws.connect)
	}
	if ws.connect.target != "u@h:2222" {
		t.Errorf("target = %q, want prefilled u@h:2222", ws.connect.target)
	}
	ws.connect.pass = "pw"
	ws.connectRemote()
	if ws.mode != "work" || ws.root != spec || ws.connect.open {
		t.Fatalf("mode=%q root=%q open=%v, want resumed root", ws.mode, ws.root, ws.connect.open)
	}
}

// 重启恢复密钥档案：自动以默认密钥建连进入目标根，无模态。
func TestRestoreKeyProfileAutoDials(t *testing.T) {
	spec := "ssh://u@h:2222/srv/proj"
	ws := newWorkspace(nil)
	ws.localServers = []store.SSHServer{{User: "u", Host: "h", Port: 2222, Auth: store.SSHAuthKeys}}
	ws.setMode("work")
	ws.root = spec
	f := &fakeFS{home: "/home/u", dirs: map[string][]fsx.Entry{"/srv/proj": {fdir("src")}}}
	var pass string
	var trust bool
	ws.dialRemote = func(_ *fsx.Remote, p string, tr bool) (fsx.FS, error) {
		pass, trust = p, tr
		return f, nil
	}
	ws.restoreRemoteRoot(&fsx.Remote{User: "u", Host: "h", Port: 2222}, "/srv/proj")
	if pass != "" || trust {
		t.Errorf("dial pass=%q trust=%v, want key auth", pass, trust)
	}
	if ws.mode != "work" || ws.root != spec || ws.connect.open || ws.restoreFail != nil {
		t.Fatalf("mode=%q root=%q connect=%v restoreFail=%v, want auto work", ws.mode, ws.root, ws.connect.open, ws.restoreFail)
	}
}

// 服务器列表「移除」：档案从内存与磁盘移除，其余保留，模态保持打开。
func TestServerListRemoveKeepsOthersAndClosesNothing(t *testing.T) {
	dir := t.TempDir()
	if err := store.SaveSSHServers(dir, []store.SSHServer{
		{User: "root", Host: "a", Port: 22, Auth: store.SSHAuthKeys},
		{User: "u", Host: "b", Port: 2222, Auth: store.SSHAuthPassword},
	}); err != nil {
		t.Fatal(err)
	}
	a := newApplication(dir)
	ws := a.activeTab()
	tt := newWorkspaceTester(ws, 1180, 800)
	tt.Frame()
	if err := tt.Click("连接远程…"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Hover("root@a"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("移除 root@a"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !ws.serverRemove.open || !ws.servers.open {
		t.Fatalf("remove confirm=%v servers=%v, want confirmation over list", ws.serverRemove.open, ws.servers.open)
	}
	if len(a.sshServers) != 2 {
		t.Fatalf("sshServers = %+v, must not delete before confirmation", a.sshServers)
	}
	if !tt.HasText("移除服务器") || !tt.HasText("只删除保存的服务器配置") {
		t.Fatalf("texts = %q, want remove confirmation copy", tt.Texts())
	}
	dlg, ok := tt.AccessByRole(ui.RoleAlertDialog, "移除服务器")
	if !ok || !strings.Contains(dlg.Description, "只删除保存的服务器配置") || !strings.Contains(dlg.Description, "root@a") {
		t.Fatalf("remove alert = %+v ok=%v, want role/name/message with target", dlg, ok)
	}
	if cancel, ok := tt.AccessByRole(ui.RoleButton, "取消"); !ok || !cancel.Focused {
		t.Fatalf("cancel = %+v ok=%v, want non-destructive default focused", cancel, ok)
	}
	// 取消不删除，回到服务器列表
	if err := tt.Click("取消"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if ws.serverRemove.open || !ws.servers.open || len(a.sshServers) != 2 {
		t.Fatalf("after cancel: remove=%v servers=%v len=%d, want unchanged list", ws.serverRemove.open, ws.servers.open, len(a.sshServers))
	}
	// 再确认移除：只删目标，列表保持打开
	if err := tt.Hover("root@a"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("移除 root@a"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("移除"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if ws.serverRemove.open || !ws.servers.open {
		t.Fatalf("after confirm: remove=%v servers=%v, want back to list", ws.serverRemove.open, ws.servers.open)
	}
	if len(a.sshServers) != 1 || a.sshServers[0].Key() != "u@b:2222" {
		t.Fatalf("sshServers = %+v, want only u@b:2222", a.sshServers)
	}
	loaded := store.LoadSSHServers(dir)
	if len(loaded) != 1 || loaded[0].Key() != "u@b:2222" {
		t.Fatalf("saved = %+v, want only remaining server persisted", loaded)
	}
}

// 服务器行的移除图标只在行 hover 时显示并接收输入：静止时不可点、像素上
// 不存在；hover 后显示并可点击移除（与最近目录行同一交互口径）。
func TestServerListRemoveIconHoverOnly(t *testing.T) {
	ws := newWorkspace(nil)
	ws.localServers = []store.SSHServer{
		{User: "root", Host: "a", Port: 22, Auth: store.SSHAuthKeys},
		{User: "u", Host: "b", Port: 2222, Auth: store.SSHAuthPassword},
	}
	tt := newWorkspaceTester(ws, 1180, 800)
	tt.Frame()
	if err := tt.Click("连接远程…"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	icon, ok := tt.Find("移除 root@a")
	if !ok {
		t.Fatalf("remove icon missing: %v", tt.AccessAll())
	}
	center := icon.Center()
	corner := ui.Point{X: icon.X + 2, Y: icon.Y + 2}
	restDelta := pixelRGBDelta(tt.Image(), center, corner)
	if restDelta > 6 {
		t.Fatalf("remove icon visible before row hover: center/background delta = %d", restDelta)
	}
	if err := tt.Click("移除 root@a"); err == nil {
		t.Fatal("remove icon accepted a click without row hover")
	}
	if err := tt.Hover("root@a"); err != nil {
		t.Fatalf("hover server row: %v", err)
	}
	tt.Frame()
	hoverDelta := pixelRGBDelta(tt.Image(), center, corner)
	if hoverDelta <= restDelta+12 {
		t.Fatalf("remove icon not revealed on row hover: center/background delta rest=%d hover=%d", restDelta, hoverDelta)
	}
	if err := tt.Click("移除 root@a"); err != nil {
		t.Fatalf("click revealed remove icon: %v", err)
	}
	tt.Frame()
	if !ws.serverRemove.open || len(ws.localServers) != 2 {
		t.Fatalf("remove=%v len=%d, want confirmation before deletion", ws.serverRemove.open, len(ws.localServers))
	}
	if err := tt.Click("移除"); err != nil {
		t.Fatalf("confirm remove: %v", err)
	}
	tt.Frame()
	if len(ws.localServers) != 1 || ws.localServers[0].Key() != "u@b:2222" {
		t.Fatalf("localServers = %+v, want only u@b:2222 after confirmed remove", ws.localServers)
	}
}

// 服务器列表自动建连在途时关闭模态：按世代作废结果并显式关闭连接，
// 不能把目录选择器顶开。
func TestServerListCancelDiscardsInFlightKeyDial(t *testing.T) {
	ws := newWorkspace(nil)
	ws.localServers = []store.SSHServer{{User: "u", Host: "h", Port: 2222, Auth: store.SSHAuthKeys}}
	q := &testQueue{}
	ws.post = q.post
	f := &fakeFS{home: "/home/u"}
	ws.dialRemote = func(*fsx.Remote, string, bool) (fsx.FS, error) { return f, nil }
	ws.openServers()
	ws.selectServer(ws.localServers[0])
	waitFor(t, func() bool { return q.pending() == 1 }, 5*time.Second, "key dial result not queued")
	ws.closeServers()
	q.drain()
	if f.closes != 1 {
		t.Errorf("conn closes = %d, want 1 (stale server-list dial discarded)", f.closes)
	}
	if ws.dirPick.open || ws.connect.open {
		t.Errorf("picker=%v connect=%v, want no modal opened after cancel", ws.dirPick.open, ws.connect.open)
	}
}

// 密钥档案认证失败（无可用默认密钥等）：预填模态保留 keys，用户切到密码
// 连接成功后档案认证方式更新为 password，下次直接弹密码模态。
func TestKeyProfileAuthFailureSwitchPasswordUpdatesProfile(t *testing.T) {
	dir := t.TempDir()
	a := newApplication(dir)
	ws := a.activeTab()
	if err := store.SaveSSHServers(dir, []store.SSHServer{{User: "u", Host: "h", Port: 2222, Auth: store.SSHAuthKeys}}); err != nil {
		t.Fatal(err)
	}
	a.sshServers = store.LoadSSHServers(dir)
	f := &fakeFS{home: "/home/u", dirs: map[string][]fsx.Entry{"/home/u": {fdir("proj")}}}
	calls := 0
	ws.dialRemote = func(_ *fsx.Remote, pass string, _ bool) (fsx.FS, error) {
		calls++
		if calls == 1 {
			return nil, errors.New("ssh: unable to authenticate")
		}
		if pass != "pw" {
			t.Errorf("retry pass = %q, want typed password", pass)
		}
		return f, nil
	}
	tt := newWorkspaceTester(ws, 1180, 800)
	tt.Frame()
	if err := tt.Click("连接远程…"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("u@h:2222"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !ws.connect.open || ws.connect.auth != store.SSHAuthKeys {
		t.Fatalf("connect = %+v, want prefilled key profile retry modal", ws.connect)
	}
	if err := tt.Click("密码认证"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Focus("密码"); err != nil {
		t.Fatal(err)
	}
	tt.Type("pw")
	if err := tt.Click("连接"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if calls != 2 || !ws.dirPick.open {
		t.Fatalf("calls=%d picker=%v, want successful password retry", calls, ws.dirPick.open)
	}
	loaded := store.LoadSSHServers(dir)
	if len(loaded) != 1 || loaded[0].Auth != store.SSHAuthPassword {
		t.Fatalf("profile = %+v, want auth updated to password", loaded)
	}
}
