package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"golang.org/x/crypto/ssh"
	"zhimareview/internal/fsx"
	"zhimareview/internal/git"
	"zhimareview/internal/sshtest"
	"zhimareview/internal/store"
)

// 根规格解析：本地路径原样透传，ssh:// 编码可往返。
func TestParseRootSpec(t *testing.T) {
	cases := []struct {
		spec     string
		user     string
		host     string
		port     int
		path     string
		isRemote bool
	}{
		{"D:/projects", "", "", 0, "D:/projects", false},
		{"ssh://root@example.com/srv/proj", "root", "example.com", 0, "/srv/proj", true},
		{"ssh://u@h:2222/x", "u", "h", 2222, "/x", true},
		{"ssh://u@h:22/x", "u", "h", 22, "/x", true}, // 默认端口显式给出也解析
		{"ssh://u@h", "u", "h", 0, "/", true},        // 无路径落到根
		{"ssh://h/x", "", "", 0, "ssh://h/x", false}, // 缺用户名不当作远程
	}
	for _, c := range cases {
		remote, path, err := parseRootSpec(c.spec)
		if err != nil {
			t.Errorf("parseRootSpec(%q) err = %v, want nil", c.spec, err)
			continue
		}
		if (remote != nil) != c.isRemote {
			t.Errorf("parseRootSpec(%q) remote = %v, want %v", c.spec, remote != nil, c.isRemote)
			continue
		}
		if path != c.path {
			t.Errorf("parseRootSpec(%q) path = %q, want %q", c.spec, path, c.path)
		}
		if remote != nil {
			if remote.User != c.user || remote.Host != c.host || remote.Port != c.port {
				t.Errorf("parseRootSpec(%q) = %+v, want user=%q host=%q port=%d", c.spec, remote, c.user, c.host, c.port)
			}
			if back := encodeRootSpec(remote, path); back != remote.EncodeRoot(path) {
				t.Errorf("encode round-trip %q != %q", back, remote.EncodeRoot(path))
			}
		}
	}
	// 默认端口在编码里省略：显式 :22 与省略编码到同一规格
	r, _, _ := parseRootSpec("ssh://u@h:22/x")
	if got := encodeRootSpec(r, "/x"); got != "ssh://u@h/x" {
		t.Errorf("encode = %q, want ssh://u@h/x", got)
	}
	// IPv6 带端口：解析与编码往返一致
	remote, path, err := parseRootSpec("ssh://u@[::1]:2222/srv")
	if err != nil || remote == nil || remote.Host != "::1" || path != "/srv" {
		t.Fatalf("ipv6 = %+v %q %v, want host ::1", remote, path, err)
	}
	if back := encodeRootSpec(remote, path); back != "ssh://u@[::1]:2222/srv" {
		t.Errorf("ipv6 round-trip = %q", back)
	}
	// Windows 盘符远程路径：明确报错（远程仅 POSIX），不当本地路径透传
	_, _, err = parseRootSpec("ssh://u@h/C:/Users/x")
	if !errors.Is(err, fsx.ErrUnsupportedRemotePath) {
		t.Errorf("drive remote err = %v, want ErrUnsupportedRemotePath", err)
	}
}

// 连接目标解析：ssh:// 前缀、"ssh " 命令前缀与裸 user@host 三种写法。
func TestParseSshTarget(t *testing.T) {
	cases := []struct {
		in      string
		user    string
		host    string
		port    int
		wantErr bool
	}{
		{"root@10.0.0.5", "root", "10.0.0.5", 0, false},
		{"root@10.0.0.5:2222", "root", "10.0.0.5", 2222, false},
		{"ssh root@10.0.0.5:2222", "root", "10.0.0.5", 2222, false},
		{"ssh://root@10.0.0.5:2222/some/path", "root", "10.0.0.5", 2222, false},
		{"root@[::1]:2222", "root", "::1", 2222, false}, // IPv6 带端口
		{"root@[::1]", "root", "::1", 0, false},         // IPv6 默认端口
		{"ssh://u@[::1]:2222/srv/x", "u", "::1", 2222, false},
		{"ssh://u@h", "u", "h", 0, false},
		{"ssh@example.com", "ssh", "example.com", 0, false}, // 无空格不算 ssh 命令前缀
		{"  root@example.com  ", "root", "example.com", 0, false},
		{"h", "", "", 0, true},
		{"@h", "", "", 0, true},
		{"", "", "", 0, true},
	}
	for _, c := range cases {
		r, err := parseSshTarget(c.in)
		if c.wantErr {
			if err == nil {
				t.Errorf("parseSshTarget(%q) = %+v, want error", c.in, r)
			}
			continue
		}
		if err != nil {
			t.Errorf("parseSshTarget(%q): %v", c.in, err)
			continue
		}
		if r.User != c.user || r.Host != c.host || r.Port != c.port {
			t.Errorf("parseSshTarget(%q) = %+v, want user=%q host=%q port=%d", c.in, r, c.user, c.host, c.port)
		}
	}
}

// 盘符远程路径（Windows 远程仅 POSIX）：最近列表/会话恢复/选择器确认
// 都明确报错，不静默当本地路径建不存在的根。
func TestUnsupportedRemoteDrivePath(t *testing.T) {
	ws := newWorkspace(nil)
	ws.chooseDir("ssh://u@h/C:/Users/x")
	if !ws.errOpen {
		t.Error("chooseDir should surface a visible error for drive remote root")
	}
	if ws.mode != "pick" {
		t.Errorf("mode = %q, want stay pick", ws.mode)
	}

	// 选择器确认路径：同样报错，不进工作态（先打开让位置落到 fake 主目录）
	ws2 := newWorkspace(nil)
	f := &fakeFS{home: "C:/Users", dirs: map[string][]fsx.Entry{"C:/Users": {fdir("x")}}}
	ws2.dirPickSwapTransport(f, &fsx.Remote{User: "u", Host: "h"})
	ws2.openDirPicker()
	if ws2.dirPick.cur != "C:/Users" {
		t.Fatalf("cur = %q, want fake remote home", ws2.dirPick.cur)
	}
	ws2.dirPickConfirm() // C:/Users → 盘符规格 → 拒绝
	if !ws2.errOpen {
		t.Error("confirm should surface a visible error for drive remote root")
	}
	if ws2.mode != "pick" {
		t.Errorf("mode = %q, want stay pick", ws2.mode)
	}
}

// 选定远程根进入工作态：根是纯路径、连接目标记录在案、目录树经注入的
// 传输加载、远程文件可只读查看。
func TestRemoteRootEnterWorkMode(t *testing.T) {
	ws := newWorkspace(nil)
	f := &fakeFS{
		home: "/home/u",
		dirs: map[string][]fsx.Entry{
			"/srv/proj":     {fdir("src")},
			"/srv/proj/src": {fdir("main")},
		},
		files: map[string][]byte{
			"/srv/proj/README.md": []byte("# hello\n"),
		},
	}
	ws.chooseDirConnected("ssh://u@h/srv/proj", f)

	if ws.mode != "work" || ws.root != "ssh://u@h/srv/proj" {
		t.Fatalf("mode = %q root = %q, want work at ssh://u@h/srv/proj", ws.mode, ws.root)
	}
	if ws.remote == nil || ws.remote.Host != "h" || ws.remote.User != "u" {
		t.Fatalf("remote = %+v, want u@h", ws.remote)
	}
	// 默认 diff 视图不读取目录；切到文件视图才激活远程 SFTP 首读。
	if _, cached := ws.dirs.cache["ssh://u@h/srv/proj"]; cached {
		t.Fatalf("default diff view must not read dir cache: %+v", ws.dirs.cache)
	}
	ws.setLeftView(leftViewFiles)
	if entries := ws.dirs.cache["ssh://u@h/srv/proj"]; len(entries) != 1 || entries[0].name != "src" {
		t.Errorf("dir cache = %+v, want remote listing keyed by spec", entries)
	}

	ws.openFile("ssh://u@h/srv/proj/README.md")
	if ws.dirs.file == nil || ws.dirs.file.kind != "text" {
		t.Fatalf("file kind = %+v, want text from remote ReadFile", ws.dirs.file)
	}
}

// 远程下 git 全部空态：无仓库、无改动、不启动监听与扫描。
func TestRemoteWorkModeGitEmpty(t *testing.T) {
	ws := newWorkspace(nil)
	f := &fakeFS{
		home: "/home/u",
		dirs: map[string][]fsx.Entry{"/srv/proj": {fdir("src")}},
	}
	ws.chooseDirConnected("ssh://u@h/srv/proj", f)

	if len(ws.repos) != 0 || len(ws.changes) != 0 {
		t.Errorf("repos = %v changes = %v, want empty", ws.repos, ws.changes)
	}
	if ws.watchCancel != nil {
		t.Error("watch should not start on remote root")
	}
	if ws.scanning {
		t.Error("scan should not start on remote root")
	}
	if rows := ws.tree.rowsSig.Peek(); len(rows) != 0 {
		t.Errorf("sidebar rows = %v, want empty", rows)
	}
}

// 最近列表里的远程根：点击重连成功进入工作区；建连失败错误弹窗并回选择态。
func TestRemoteRootRecentAndReconnect(t *testing.T) {
	ws := newWorkspace(nil)
	f := &fakeFS{
		home: "/home/u",
		dirs: map[string][]fsx.Entry{"/srv/proj": {fdir("src")}},
	}
	var dialed *fsx.Remote
	var dialedTrust bool
	ws.dialRemote = func(r *fsx.Remote, pass string, trust bool) (fsx.FS, error) {
		dialed = r
		dialedTrust = trust
		return f, nil
	}
	ws.chooseDir("ssh://u@h:2222/srv/proj")

	if dialed == nil || dialed.Port != 2222 || dialed.Host != "h" {
		t.Fatalf("dialed = %+v, want u@h:2222", dialed)
	}
	if dialedTrust {
		t.Error("reconnect must not trust silently")
	}
	if ws.mode != "work" || ws.root != "ssh://u@h:2222/srv/proj" {
		t.Fatalf("mode = %q root = %q, want work", ws.mode, ws.root)
	}

	// 建连失败：不留死端错误弹窗，直接开连接模态（目标预填、错误行内
	// 显示、pendingRoot 记住目标根）
	bad := newWorkspace(nil)
	bad.dialRemote = func(*fsx.Remote, string, bool) (fsx.FS, error) {
		return nil, errors.New("connection refused")
	}
	bad.chooseDir("ssh://u@h:2222/srv/proj")
	if bad.mode != "pick" {
		t.Errorf("mode = %q, want pick after dial failure", bad.mode)
	}
	if bad.errOpen {
		t.Error("error dialog should not open; connect modal takes over")
	}
	if !bad.connect.open {
		t.Fatal("connect modal should open for retry")
	}
	if bad.connect.target != "u@h:2222" {
		t.Errorf("target = %q, want prefilled from failed remote", bad.connect.target)
	}
	if bad.connect.pendingRoot != "ssh://u@h:2222/srv/proj" {
		t.Errorf("pendingRoot = %q, want the failed root", bad.connect.pendingRoot)
	}
	if bad.connect.err != "connection refused" {
		t.Errorf("err = %q, want dial error inline", bad.connect.err)
	}
}

// 连接模态每次打开目标空着起步：最近列表里有远程根也不预填（预填只在
// 重连失败的转模态路径，见 TestRemoteRootRecentAndReconnect）；关闭重开
// 同样为空。
func TestConnectOpensEmpty(t *testing.T) {
	ws := newWorkspace(nil)
	ws.recent = []string{"ssh://tester@127.0.0.1:2222/home/tester", "D:/projects"}

	ws.openConnect()
	if !ws.connect.open {
		t.Fatal("connect modal should open")
	}
	if ws.connect.target != "" {
		t.Errorf("target = %q, want empty on open", ws.connect.target)
	}

	ws.connect.target = "u@h:22"
	ws.connect.open = false
	ws.openConnect()
	if ws.connect.target != "" {
		t.Errorf("target = %q, want empty on reopen", ws.connect.target)
	}
}

// 新建连接只保存（不拨号、不收集密码）并回到刷新后的服务器列表；在列表
// 选择密码服务器才弹密码模态，连接成功后关闭两层并打开远程目录选择器。
func TestConnectRemoteOpensPicker(t *testing.T) {
	ws := newWorkspace(nil)
	f := &fakeFS{
		home: "/home/u",
		dirs: map[string][]fsx.Entry{
			"/home/u":      {fdir("proj")},
			"/home/u/proj": {fdir("src")},
		},
	}
	dials := 0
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
	if err := tt.Click("新建连接…"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("新建连接") || !tt.HasText("保存") {
		t.Fatalf("texts = %q, want new-server save dialog", tt.Texts())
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
		t.Fatalf("texts = %q, want password save hint without password input", tt.Texts())
	}
	if err := tt.Click("保存"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	if dials != 0 {
		t.Fatalf("save must not dial, dials = %d", dials)
	}
	if ws.connect.open {
		t.Fatal("new-server dialog should close after save")
	}
	if !ws.servers.open {
		t.Fatal("server list should remain open after save")
	}
	if !tt.HasText("root@example.com") {
		t.Fatalf("texts = %q, want refreshed server list with saved row", tt.Texts())
	}
	if _, ok := tt.Find("密码认证"); !ok {
		t.Fatalf("access = %v, want password auth icon", tt.AccessAll())
	}
	if len(ws.localServers) != 1 || ws.localServers[0].Key() != "root@example.com:22" || ws.localServers[0].Auth != "password" {
		t.Errorf("localServers = %+v, want saved root@example.com password profile", ws.localServers)
	}

	// 在列表选择刚保存的密码服务器：弹密码模态（列表在下面保持打开）
	if err := tt.Click("root@example.com"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !ws.connect.open || ws.connect.auth != "password" || !ws.servers.open {
		t.Fatalf("connect=%+v servers.open=%v, want password modal stacked over list", ws.connect, ws.servers.open)
	}
	if dials != 0 {
		t.Fatalf("password profile must not dial before password, dials = %d", dials)
	}
	if err := tt.Focus("密码"); err != nil {
		t.Fatal(err)
	}
	tt.Type("pw")
	if err := tt.Click("连接"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	if dialedPass != "pw" || dials != 1 {
		t.Errorf("dial = calls %d pass %q, want typed password", dials, dialedPass)
	}
	if !ws.dirPick.open {
		t.Fatal("remote picker should open after connect")
	}
	if ws.servers.open || ws.connect.open {
		t.Error("server list and connect modals should close on successful connect")
	}
	if ws.dirPick.remote == nil || ws.dirPick.remote.Host != "example.com" || ws.dirPick.remote.User != "root" {
		t.Errorf("picker remote = %+v, want root@example.com", ws.dirPick.remote)
	}
	if ws.dirPick.cur != "/home/u" || !tt.HasText("proj") {
		t.Errorf("cur = %q texts = %q, want remote home listing", ws.dirPick.cur, tt.Texts())
	}
}

// 连接失败：预填连接模态叠在服务器列表上并保持打开，错误显示在模态内。
func TestConnectRemoteFailureStaysOpen(t *testing.T) {
	ws := newWorkspace(nil)
	ws.localServers = []store.SSHServer{{User: "root", Host: "example.com", Port: 22, Auth: store.SSHAuthKeys}}
	ws.dialRemote = func(*fsx.Remote, string, bool) (fsx.FS, error) {
		return nil, errors.New("connection refused")
	}
	tt := newWorkspaceTester(ws, 1180, 800)
	tt.Frame()

	if err := tt.Click("连接远程…"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("root@example.com"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	if !ws.connect.open {
		t.Fatal("connect dialog should stay open on failure")
	}
	if !ws.servers.open {
		t.Fatal("server list should stay open under connect dialog")
	}
	if !tt.HasText("connection refused") {
		t.Errorf("texts = %q, want error in dialog", tt.Texts())
	}
	if ws.dirPick.open {
		t.Error("picker should not open on failure")
	}
}

// 未知主机：先显示指纹要求确认；默认勾选记住并写入 known_hosts，确认后
// 写入主机公钥、下次不再确认。
func TestConnectRemoteUnknownHost(t *testing.T) {
	hostKey := ed25519PubMain(t)
	kh := filepath.Join(t.TempDir(), "known_hosts")
	oldPath := fsx.DefaultKnownHostsPath
	fsx.DefaultKnownHostsPath = func() string { return kh }
	t.Cleanup(func() { fsx.DefaultKnownHostsPath = oldPath })
	ws := newWorkspace(nil)
	ws.localServers = []store.SSHServer{{User: "root", Host: "example.com", Port: 22, Auth: store.SSHAuthKeys}}
	f := &fakeFS{home: "/home/u", dirs: map[string][]fsx.Entry{"/home/u": {fdir("proj")}}, hostKey: hostKey}
	calls := 0
	var dialedTrust bool
	ws.dialRemote = func(r *fsx.Remote, pass string, trust bool) (fsx.FS, error) {
		calls++
		if trust {
			dialedTrust = true
			return f, nil
		}
		return nil, &fsx.UnknownHostError{Fingerprint: "SHA256:testfp"}
	}
	tt := newWorkspaceTester(ws, 1180, 800)
	tt.Frame()

	if err := tt.Click("连接远程…"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("root@example.com"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	if !tt.HasText("SHA256:testfp") {
		t.Fatalf("texts = %q, want fingerprint shown", tt.Texts())
	}
	if !tt.HasText("信任此主机并写入 known_hosts") {
		t.Fatalf("texts = %q, want persistent trust option", tt.Texts())
	}
	if ws.dirPick.open {
		t.Fatal("picker should not open before trust confirm")
	}
	if !ws.servers.open {
		t.Fatal("server list should stay open under trust confirm modal")
	}

	if err := tt.Click("信任并连接"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	if !dialedTrust {
		t.Errorf("trust = %v, want second dial with trust", dialedTrust)
	}
	if calls != 2 {
		t.Errorf("dial calls = %d, want 2", calls)
	}
	if !ws.dirPick.open {
		t.Fatal("picker should open after trusted connect")
	}
	if ws.servers.open || ws.connect.open {
		t.Error("modals should close after successful connect")
	}
	data, err := os.ReadFile(kh)
	if err != nil {
		t.Fatal(err)
	}
	if !lineHasKeyMain(string(data), hostKey) {
		t.Errorf("known_hosts missing trusted host key:\n%s", data)
	}

	// 已写入 known_hosts 后再次连接同一主机不再弹指纹确认
	ws2 := newWorkspace(nil)
	ws2.localServers = []store.SSHServer{{User: "root", Host: "example.com", Port: 22, Auth: store.SSHAuthKeys}}
	ws2.dialRemote = func(r *fsx.Remote, pass string, trust bool) (fsx.FS, error) {
		if trust {
			t.Error("known host should not be asked to trust again")
		}
		return &fakeFS{home: "/home/u"}, nil
	}
	ws2.openServers()
	ws2.selectServer(ws2.localServers[0])
	if !ws2.dirPick.open {
		t.Fatal("picker should open directly for known host")
	}
}

// 未知主机取消勾选写入 known_hosts：仅本次连接，不落盘。
func TestConnectRemoteUnknownHostOnceOnly(t *testing.T) {
	hostKey := ed25519PubMain(t)
	kh := filepath.Join(t.TempDir(), "known_hosts")
	oldPath := fsx.DefaultKnownHostsPath
	fsx.DefaultKnownHostsPath = func() string { return kh }
	t.Cleanup(func() { fsx.DefaultKnownHostsPath = oldPath })
	ws := newWorkspace(nil)
	ws.localServers = []store.SSHServer{{User: "root", Host: "example.com", Port: 22, Auth: store.SSHAuthKeys}}
	f := &fakeFS{home: "/home/u", dirs: map[string][]fsx.Entry{"/home/u": {fdir("proj")}}, hostKey: hostKey}
	ws.dialRemote = func(r *fsx.Remote, pass string, trust bool) (fsx.FS, error) {
		if trust {
			return f, nil
		}
		return nil, &fsx.UnknownHostError{Fingerprint: "SHA256:testfp"}
	}
	tt := newWorkspaceTester(ws, 1180, 800)
	tt.Frame()
	if err := tt.Click("连接远程…"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("root@example.com"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("信任此主机并写入 known_hosts"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("信任并连接"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !ws.dirPick.open {
		t.Fatal("picker should open after once-only trust")
	}
	if data, err := os.ReadFile(kh); err == nil && lineHasKeyMain(string(data), hostKey) {
		t.Errorf("known_hosts should not be written for once-only trust:\n%s", data)
	}
}

// 记录不符（密钥轮换）：模态展示新旧指纹要求确认，勾选更新后以信任态
// 重连并把新记录写进 known_hosts（旧记录被移除）。
func TestConnectRemoteMismatchConfirm(t *testing.T) {
	newKey := ed25519PubMain(t)
	oldKey := ed25519PubMain(t)
	ws := newWorkspace(nil)
	ws.localServers = []store.SSHServer{{User: "root", Host: "127.0.0.1", Port: 2222, Auth: store.SSHAuthKeys}}
	f := &fakeFS{home: "/home/u", dirs: map[string][]fsx.Entry{"/home/u": {fdir("proj")}}}
	calls := 0
	var dialedTrust bool
	ws.dialRemote = func(r *fsx.Remote, pass string, trust bool) (fsx.FS, error) {
		calls++
		dialedTrust = trust
		if calls == 1 {
			return nil, &fsx.HostKeyMismatchError{
				Recorded:    ssh.FingerprintSHA256(oldKey),
				Fingerprint: ssh.FingerprintSHA256(newKey),
				Key:         newKey,
			}
		}
		return f, nil
	}
	kh := filepath.Join(t.TempDir(), "known_hosts")
	if err := os.WriteFile(kh, []byte("[127.0.0.1]:2222 "+oldKey.Type()+" "+base64.StdEncoding.EncodeToString(oldKey.Marshal())+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	oldPath := fsx.DefaultKnownHostsPath
	fsx.DefaultKnownHostsPath = func() string { return kh }
	t.Cleanup(func() { fsx.DefaultKnownHostsPath = oldPath })

	tt := newWorkspaceTester(ws, 1180, 800)
	tt.Frame()
	if err := tt.Click("连接远程…"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("root@127.0.0.1:2222"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	if !tt.HasText(ssh.FingerprintSHA256(oldKey)) || !tt.HasText(ssh.FingerprintSHA256(newKey)) {
		t.Fatalf("texts = %q, want both fingerprints shown", tt.Texts())
	}
	if ws.dirPick.open {
		t.Fatal("picker should not open before mismatch confirm")
	}
	if !ws.servers.open {
		t.Fatal("server list should stay open under mismatch confirm modal")
	}

	if err := tt.Click("我已确认主机身份，更新 known_hosts 记录并连接"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("更新并连接"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	if !dialedTrust {
		t.Error("second dial should carry user-granted trust")
	}
	if !ws.dirPick.open {
		t.Fatal("picker should open after confirmed update")
	}
	data, err := os.ReadFile(kh)
	if err != nil {
		t.Fatal(err)
	}
	if lineHasKeyMain(string(data), oldKey) {
		t.Errorf("stale record should be removed:\n%s", data)
	}
	if !lineHasKeyMain(string(data), newKey) {
		t.Errorf("new record missing:\n%s", data)
	}
}

// 连接模态世代守卫：模态关闭后迟到的成功拨号不能把选择器顶开，连接关闭。
func TestFinishConnectStaleGenDiscardsConn(t *testing.T) {
	ws := newWorkspace(nil)
	f := &fakeFS{home: "/home/u"}
	rp := &fsx.Remote{User: "u", Host: "h"}
	gen := ws.connect.gen
	ws.closeConnect() // gen 已 bump：旧世代拨号作废
	ws.finishConnect(gen, rp, dialResult{conn: f})

	if f.closes != 1 {
		t.Errorf("conn closes = %d, want 1 (stale dial conn discarded)", f.closes)
	}
	if ws.dirPick.open {
		t.Error("stale dial must not open the picker")
	}
	if _, stillLocal := ws.dirPick.fs.(fsx.Local); !stillLocal {
		t.Errorf("dirPick.fs = %T, want untouched local transport", ws.dirPick.fs)
	}
}

// 关 tab/窗口时建连在途：落地作废，连接关闭、不换 fs、不启动轮询。
func TestDialResultOnClosedWorkspaceDiscarded(t *testing.T) {
	ws := newWorkspace(nil)
	f := &fakeFS{home: "/home/u", dirs: map[string][]fsx.Entry{"/home/u": {fdir("proj")}}}
	var dials int
	ws.dialRemote = func(*fsx.Remote, string, bool) (fsx.FS, error) {
		dials++
		return f, nil
	}
	ws.shutdown() // 模拟关 tab 发生在建连期间
	ws.chooseDir("ssh://u@h/srv/proj")

	if dials != 1 {
		t.Fatalf("dial calls = %d, want 1 (load still runs after close)", dials)
	}
	if f.closes != 1 {
		t.Errorf("conn closes = %d, want 1 (discarded dial closes conn)", f.closes)
	}
	if ws.pollCancel != nil {
		t.Error("poll must not start on closed workspace")
	}
	if _, stillLocal := ws.fs.(fsx.Local); !stillLocal {
		t.Errorf("ws.fs = %T, want untouched local transport", ws.fs)
	}
	if _, cached := ws.dirs.cache["ssh://u@h/srv/proj"]; cached {
		t.Error("dir cache must not land on closed workspace")
	}
}

// known_hosts 更新失败：连接显式关闭（不是悬空等重试再拨一条），错误留在模态里。
func TestFinishConnectUpdateKnownHostsFailureClosesConn(t *testing.T) {
	ws := newWorkspace(nil)
	f := &fakeFS{home: "/home/u"}
	rp := &fsx.Remote{User: "u", Host: "h"}
	p := &ws.connect
	p.open = true
	p.updateHK = true
	// khPath 空 + 无密钥本体：UpdateKnownHosts 必失败，制造失败分支
	ws.finishConnect(p.gen, rp, dialResult{conn: f})

	if f.closes != 1 {
		t.Errorf("conn closes = %d, want 1 (no dangling conn)", f.closes)
	}
	if !strings.Contains(p.err, "更新 known_hosts 失败") {
		t.Errorf("err = %q, want update failure inline", p.err)
	}
	if !p.open {
		t.Error("modal should stay open for retry")
	}
}

// 重连路径的主机密钥口径与首连一致：未知主机给指纹确认（不降级成错误
// 文本），记录不符给新旧指纹并列。
func TestRetryRemoteConnectKeyErrorsShowConfirmUI(t *testing.T) {
	ws := newWorkspace(nil)
	rp := &fsx.Remote{User: "u", Host: "h", Port: 2222}

	ws.retryRemoteConnect(rp, "/srv/proj", &fsx.UnknownHostError{Fingerprint: "SHA256:abc"})
	p := &ws.connect
	if p.fpr != "SHA256:abc" || p.err != "" {
		t.Errorf("fpr = %q err = %q, want fingerprint confirm", p.fpr, p.err)
	}
	if p.target != "u@h:2222" || p.pendingRoot != "ssh://u@h:2222/srv/proj" || !p.open {
		t.Errorf("target = %q pendingRoot = %q open = %v, want prefilled retry modal", p.target, p.pendingRoot, p.open)
	}

	ws.retryRemoteConnect(rp, "/srv/proj", &fsx.HostKeyMismatchError{Recorded: "old-fp", Fingerprint: "new-fp"})
	if p.mismatchRecorded != "old-fp" || p.mismatchNew != "new-fp" || p.fpr != "" || p.err != "" {
		t.Errorf("mismatch = %q/%q fpr = %q err = %q, want mismatch confirm", p.mismatchRecorded, p.mismatchNew, p.fpr, p.err)
	}
}

// 模态里改过目标：不进 pendingRoot 旧根，回落浏览流程（选择器以新
// 目标的远程主目录起步）。
func TestConnectRemoteChangedTargetFallsBackToBrowse(t *testing.T) {
	ws := newWorkspace(nil)
	f := &fakeFS{home: "/home/other", dirs: map[string][]fsx.Entry{"/home/other": {fdir("proj")}}}
	ws.dialRemote = func(*fsx.Remote, string, bool) (fsx.FS, error) { return f, nil }
	p := &ws.connect
	p.pendingRoot = "ssh://u@h:2222/srv/proj"
	p.target = "other@h"
	ws.connectRemote()

	if ws.mode == "work" || ws.root != "" {
		t.Errorf("mode = %q root = %q, want browse fallback (old root not entered)", ws.mode, ws.root)
	}
	if !ws.dirPick.open {
		t.Fatal("picker should open after changed-target connect")
	}
	if ws.dirPick.remote == nil || ws.dirPick.remote.User != "other" {
		t.Errorf("picker remote = %+v, want the changed target", ws.dirPick.remote)
	}
	if ws.dirPick.cur != "/home/other" {
		t.Errorf("cur = %q, want new target home", ws.dirPick.cur)
	}
}

// 弃置连接：连 A 后再连 B，A 的连接必须关闭，不能悬空在注册表之外。
func TestConnectRemoteReplacesStalePickerConn(t *testing.T) {
	ws := newWorkspace(nil)
	var dialed []*fakeFS
	ws.dialRemote = func(*fsx.Remote, string, bool) (fsx.FS, error) {
		c := &fakeFS{home: "/home/x"}
		dialed = append(dialed, c)
		return c, nil
	}
	ws.connect.target = "u@h"
	ws.connectRemote()
	if len(dialed) != 1 || ws.dirPick.fs != fsx.FS(dialed[0]) {
		t.Fatalf("first connect: dirPick.fs = %+v, want dialed conn", ws.dirPick.fs)
	}
	first := dialed[0]

	// 用户取消后再次连接：旧选择器连接必须被替换关闭
	ws.connect.target = "u@h"
	ws.connectRemote()
	if first.closes != 1 {
		t.Errorf("stale picker conn closes = %d, want 1", first.closes)
	}
	if len(dialed) != 2 || ws.dirPick.fs != fsx.FS(dialed[1]) {
		t.Fatalf("second connect: dirPick.fs = %+v, want new conn", ws.dirPick.fs)
	}
}

// ed25519PubMain 是主包测试用的临时公钥生成。
func ed25519PubMain(t *testing.T) ssh.PublicKey {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return signer.PublicKey()
}

// lineHasKeyMain 判断文本各行是否携带指定公钥。
func lineHasKeyMain(text string, key ssh.PublicKey) bool {
	want := string(key.Marshal())
	for _, line := range strings.Split(text, "\n") {
		for _, f := range strings.Fields(line) {
			if blob, err := base64.StdEncoding.DecodeString(f); err == nil && string(blob) == want {
				return true
			}
		}
	}
	return false
}

// 重连失败的转模态重试：目标已预填，输入密码连接成功后直接进入目标根
// （不绕浏览，选择器不打开）。
func TestReconnectRetryWithPassword(t *testing.T) {
	ws := newWorkspace(nil)
	f := &fakeFS{
		home: "/home/tester",
		dirs: map[string][]fsx.Entry{"/home/tester": {}},
	}
	calls := 0
	ws.dialRemote = func(r *fsx.Remote, pass string, trust bool) (fsx.FS, error) {
		calls++
		if calls == 1 {
			return nil, errors.New("ssh: unable to authenticate")
		}
		if pass != "e2etestpw" {
			t.Errorf("retry pass = %q, want typed password", pass)
		}
		return f, nil
	}
	// 第一次重连失败 → 模态
	ws.chooseDir("ssh://tester@127.0.0.1:2222/home/tester")
	if !ws.connect.open {
		t.Fatal("connect modal should open after failed reconnect")
	}
	// 模态内输入密码重连 → 直接进入目标根
	ws.connect.pass = "e2etestpw"
	ws.connectRemote()

	if ws.mode != "work" || ws.root != "ssh://tester@127.0.0.1:2222/home/tester" {
		t.Fatalf("mode = %q root = %q, want pending root entered directly", ws.mode, ws.root)
	}
	if ws.connect.open {
		t.Error("modal should close after successful retry")
	}
	if ws.dirPick.open {
		t.Error("picker should not open on pending-root retry")
	}
	if ws.remote == nil || ws.remote.Host != "127.0.0.1" {
		t.Errorf("remote = %+v, want reconnected target", ws.remote)
	}
}

// remoteDiffRepo 起进程内 SSH 沙箱服务器、建远程仓库夹具并注册连接：
// 返回远程仓库规格与一个未暂存的文本改动。
func remoteDiffRepo(t *testing.T) (git.Change, string) {
	t.Helper()
	addr, _, sandbox := sshtest.StartSandboxServer(t, "pw", nil)
	host, port := sshtest.SplitHostPort(t, addr)
	conn, err := fsx.Dial(&fsx.Remote{User: "u", Host: host, Port: port}, "pw", true, "")
	if err != nil {
		t.Fatal(err)
	}
	fsx.RegisterRemote(conn)
	t.Cleanup(func() {
		fsx.UnregisterRemote(conn)
		conn.Close()
	})
	repo := filepath.Join(sandbox, "repo")
	gitInit(t, repo)
	write(t, filepath.Join(repo, "base.txt"), "base\nchanged\n")
	spec := fmt.Sprintf("ssh://u@%s:%d/repo", host, port)
	return git.Change{RepoPath: spec, Path: "base.txt", Section: "unstaged", Code: "M"}, repo
}

// 远程 diff 旧侧重读失败（SSH exec 被拒）时保留上一版正确内容，不能把
// 空旧侧落成整文件新增；新侧仍能经 SFTP 读到内容，所以这条路径原来会
// 直接换掉正确 diff。
func TestRemoteReloadDiffKeepsSidesOnOldSideFailure(t *testing.T) {
	v, _ := remoteDiffRepo(t)
	ws := newWorkspace(nil)
	ws.openDiff(v)
	if ws.diffv.sides == nil || ws.diffv.sides.oldValue != "base\n" || ws.diffv.sides.newValue != "base\nchanged\n" {
		t.Fatalf("initial sides = %+v, want old base / new changed from remote repo", ws.diffv.sides)
	}
	restore := sshtest.SetExecFailure("cat-file")
	ws.reloadDiff()
	restore()
	if ws.diffv.sides == nil || ws.diffv.sides.oldValue != "base\n" || ws.diffv.sides.newValue != "base\nchanged\n" {
		old, new := "", ""
		if ws.diffv.sides != nil {
			old, new = ws.diffv.sides.oldValue, ws.diffv.sides.newValue
		}
		t.Fatalf("reload with old-side read failure replaced diff: old=%q new=%q, want previous sides kept", old, new)
	}
	if ws.diffv.loading || ws.err != nil {
		t.Fatalf("reload failure should keep current view without error popup: loading=%v err=%q", ws.diffv.loading, ws.errText())
	}

	// 二进制探测失败也不能被静默当文本继续重读
	restore = sshtest.SetExecFailure("--numstat")
	ws.reloadDiff()
	restore()
	if ws.diffv.sides == nil || ws.diffv.sides.oldValue != "base\n" || ws.diffv.sides.newValue != "base\nchanged\n" {
		t.Fatalf("reload with binary-probe failure replaced diff: %+v, want previous sides kept", ws.diffv.sides)
	}
}

// 首次打开 diff 时旧侧读取失败：退出加载态并明确报错，不能落成空旧侧
// 的「整文件新增」视图；恢复后的重读清错误并显示正确内容。
func TestRemoteOpenDiffReadFailureShowsError(t *testing.T) {
	v, _ := remoteDiffRepo(t)
	ws := newWorkspace(nil)
	restore := sshtest.SetExecFailure("cat-file")
	ws.openDiff(v)
	restore()
	if ws.diffv.loading {
		t.Fatal("failed load must leave loading state")
	}
	if ws.diffv.sides != nil {
		t.Fatalf("sides = old %q new %q, want nil after failed load (not whole-file new)",
			ws.diffv.sides.oldValue, ws.diffv.sides.newValue)
	}
	if ws.err == nil || !strings.Contains(ws.errText(), "读取 diff 失败") {
		t.Fatalf("err = %q, want visible read-failure error", ws.errText())
	}
	ws.reloadDiff()
	if ws.diffv.sides == nil || ws.diffv.sides.oldValue != "base\n" || ws.diffv.sides.newValue != "base\nchanged\n" {
		t.Fatalf("recovered reload sides = %+v, want old base / new changed", ws.diffv.sides)
	}
	if ws.err != nil {
		t.Fatalf("successful reload should clear read-failure error, got %q", ws.errText())
	}
}

// 暂存分支的旧侧读取失败同样不能落成空旧侧。
func TestRemoteLoadSidesStagedFailure(t *testing.T) {
	v, repo := remoteDiffRepo(t)
	gitRun(t, repo, "add", "base.txt")
	v.Section, v.Code = "staged", "M"
	restore := sshtest.SetExecFailure("cat-file")
	sides, err := loadSides(v)
	restore()
	if err == nil || sides != nil {
		t.Fatalf("staged loadSides with old-side failure = %+v, %v; want nil, error", sides, err)
	}
}

// 未跟踪分支的读取失败（远程未连接）同样返回错误而不是空内容。
func TestLoadSidesUntrackedReadFailure(t *testing.T) {
	sides, err := loadSides(git.Change{RepoPath: "ssh://u@no-such-host:22/repo", Path: "new.txt", Section: "untracked", Code: "?"})
	if err == nil || sides != nil {
		t.Fatalf("untracked loadSides without connection = %+v, %v; want nil, error", sides, err)
	}
}

// 远程轮询一轮：打开的文件重读、文件列表视图激活时已加载目录重读、改动
// 重采集发起；文件视图隐藏时跳过目录重读，切回时统一刷新；本地工作区轮询
// 是 no-op。
func TestRemotePollRefresh(t *testing.T) {
	f := &fakeFS{
		home: "/home/tester",
		dirs: map[string][]fsx.Entry{
			"/home/tester":      {fdir("src")},
			"/home/tester/src":  {fdir("main")},
			"/home/tester/docs": {fdir("a")},
		},
		files: map[string][]byte{"/home/tester/README.md": []byte("# hello\n")},
	}
	ws := newWorkspace(nil)
	ws.dirPick.fs = f
	ws.chooseDirConnected("ssh://u@h:2222/home/tester", f)
	ws.setLeftView(leftViewFiles)

	// 展开一个目录并打开一个文件，制造可刷新对象
	ws.toggleDir("ssh://u@h:2222/home/tester/src")
	ws.openFile("ssh://u@h:2222/home/tester/README.md")
	if ws.dirs.file == nil || ws.dirs.file.kind != "text" {
		t.Fatalf("file should be open: %+v", ws.dirs.file)
	}
	beforeDirs, beforeFiles := f.dirReads, f.fileReads

	// 仓库列表手动指定：采集经注册表（此处未注册 → 采集失败按「沿用
	// 上一版」处理，不炸不静默丢）
	ws.repos = []git.Repo{{Path: "ssh://u@h:2222/home/tester", Name: "tester", Rel: ""}}
	ws.pollRefresh("ssh://u@h:2222/home/tester")

	if f.dirReads <= beforeDirs {
		t.Errorf("dir reads = %d, want reloaded", f.dirReads)
	}
	if f.fileReads <= beforeFiles {
		t.Errorf("file reads = %d, want reloaded", f.fileReads)
	}
	if ws.scanning {
		t.Error("poll should not set scanning")
	}

	// 本地工作区轮询 no-op：mode/root/remote 守卫
	local := newWorkspace(nil)
	local.mode = "work"
	local.root = "D:/x"
	local.pollRefresh("D:/x")
	if local.pollCancel != nil {
		t.Error("local ws should not start poll")
	}

	// 内容没变不动：同一轮重读后再轮询，读取照发（重读-比对-落地），
	// 缓存条目不被替换（下行 rowsSig 不重造，界面不闪）
	before2, cached := f.dirReads, ws.dirs.cache["ssh://u@h:2222/home/tester"]
	ws.pollRefresh("ssh://u@h:2222/home/tester")
	if f.dirReads <= before2 {
		t.Error("dir reads should still happen (重读-比对-落地)")
	}
	after := ws.dirs.cache["ssh://u@h:2222/home/tester"]
	if len(after) != len(cached) || (len(cached) > 0 && &after[0] != &cached[0]) {
		t.Error("unchanged content must not replace the cached entries")
	}

	// 文件视图隐藏时轮询跳过目录重读；打开的文件仍重读，切回文件视图
	// 统一刷新根与已展开缓存目录。
	ws.setLeftView(leftViewDiff)
	hiddenDirs, hiddenFiles := f.dirReads, f.fileReads
	f.dirs["/home/tester/src"] = []fsx.Entry{fdir("main"), fdir("fresh")}
	ws.pollRefresh("ssh://u@h:2222/home/tester")
	if f.dirReads != hiddenDirs {
		t.Errorf("hidden file view reloaded dirs on remote poll: reads %d -> %d", hiddenDirs, f.dirReads)
	}
	if f.fileReads <= hiddenFiles {
		t.Error("open file should still be reread by remote poll while file view hidden")
	}
	beforeShow := f.dirReads
	ws.setLeftView(leftViewFiles)
	if f.dirReads <= beforeShow {
		t.Error("switching back to file view did not refresh directories")
	}
	fresh := false
	for _, e := range ws.dirs.cache["ssh://u@h:2222/home/tester/src"] {
		if e.name == "fresh" {
			fresh = true
		}
	}
	if !fresh {
		t.Fatalf("expanded subdir cache not refreshed on switch back: %+v", ws.dirs.cache["ssh://u@h:2222/home/tester/src"])
	}

	// 历史页不算文件视图激活：远程轮询跳过目录重读，切回工作区统一刷新。
	ws.setMainTab(1)
	f.dirs["/home/tester/src"] = []fsx.Entry{fdir("main"), fdir("fresh"), fdir("history-late")}
	historyDirs := f.dirReads
	ws.pollRefresh(ws.root)
	if f.dirReads != historyDirs {
		t.Errorf("history page reloaded dirs on remote poll: reads %d -> %d", historyDirs, f.dirReads)
	}
	ws.setMainTab(0)
	if f.dirReads <= historyDirs {
		t.Error("returning to workspace file view did not refresh directories")
	}
	historyFresh := false
	for _, e := range ws.dirs.cache["ssh://u@h:2222/home/tester/src"] {
		if e.name == "history-late" {
			historyFresh = true
		}
	}
	if !historyFresh {
		t.Fatalf("expanded subdir cache not refreshed on return to workspace: %+v", ws.dirs.cache["ssh://u@h:2222/home/tester/src"])
	}
}

// 重启恢复的远程拨号失败：出口是提醒模态（原因显式交代），[重连] 转连接
// 模态（目标预填、pendingRoot 续接、类型化错误原样转交）——不再直接弹
// 重连框。选择页入口（最近列表）的行为不变，由 TestRemoteRootRecentAndReconnect 钉住。
func TestRestoreRemoteFailModalAndRetry(t *testing.T) {
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = "ssh://u@h:2222/srv/proj"
	ws.dialRemote = func(*fsx.Remote, string, bool) (fsx.FS, error) {
		return nil, errors.New("connection refused")
	}
	tt := newWorkspaceTester(ws, 1180, 800)
	tt.Frame()

	ws.restoreRemoteRoot(&fsx.Remote{User: "u", Host: "h", Port: 2222}, "/srv/proj")
	tt.Frame()
	if ws.mode != "pick" {
		t.Errorf("mode = %q, want pick after restore failure", ws.mode)
	}
	if ws.restoreFail == nil {
		t.Fatal("want restore fail modal after dial failure")
	}
	if ws.connect.open {
		t.Fatal("retry modal must wait for the fail modal's 重连")
	}
	if !tt.HasText("无法恢复远程工作区") || !tt.HasText("connection refused") {
		t.Fatalf("texts = %q, want fail modal with reason", tt.Texts())
	}

	if err := tt.Click("重连"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if ws.restoreFail != nil {
		t.Error("fail modal state should clear on 重连")
	}
	if !ws.connect.open {
		t.Fatal("want connect modal after 重连")
	}
	if ws.connect.target != "u@h:2222" {
		t.Errorf("target = %q, want prefilled from failed remote", ws.connect.target)
	}
	if ws.connect.pendingRoot != "ssh://u@h:2222/srv/proj" {
		t.Errorf("pendingRoot = %q, want the failed root", ws.connect.pendingRoot)
	}
}

// 提醒模态取消（按钮/Esc/点背景同路）关 tab：恢复失败的 tab 留着只会
// 重复失败；关最后一个 tab 回选择态（closeTab 既有语义）。
func TestRestoreRemoteFailCancelClosesTab(t *testing.T) {
	a := newApplication(t.TempDir())
	ws := a.newTabWorkspace()
	ws.root = "ssh://u@h:2222/srv/proj"
	ws.setMode("work")
	a.tabs = []*workspace{ws}
	a.active = 0
	ws.dialRemote = func(*fsx.Remote, string, bool) (fsx.FS, error) {
		return nil, errors.New("connection refused")
	}
	tt := ui.NewTester(func() {
		ui.DynamicOn(ws.rev.Get, func(int) { ws.view() })
	}, 1180, 800)
	tt.Frame()

	ws.restoreRemoteRoot(&fsx.Remote{User: "u", Host: "h", Port: 2222}, "/srv/proj")
	tt.Frame()
	if ws.restoreFail == nil {
		t.Fatal("want restore fail modal after dial failure")
	}

	if err := tt.Click("取消"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if ws.restoreFail != nil {
		t.Error("fail modal state should clear on 取消")
	}
	if !ws.closed {
		t.Error("workspace should be shut down with its tab")
	}
	if len(a.tabs) != 1 || a.tabs[0].mode != "pick" {
		t.Fatalf("tabs = %d mode %q, want fresh pick tab after closing last one",
			len(a.tabs), a.tabs[len(a.tabs)-1].mode)
	}
}
