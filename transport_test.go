package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/pkg/sftp"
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
	tt := newWorkspaceTester(t, ws, 1180, 800)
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
	tt := newWorkspaceTester(t, ws, 1180, 800)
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
	tt := newWorkspaceTester(t, ws, 1180, 800)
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
	tt := newWorkspaceTester(t, ws, 1180, 800)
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

	tt := newWorkspaceTester(t, ws, 1180, 800)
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

// 建连失败的产出必须是 nil 接口：直接 return fsx.Dial(...) 会把 (nil *SSH)
// 装箱成非 nil 的 fsx.FS，作废路径（discardDialConn）对 nil 接收者调
// Close 直接 SIGSEGV——不可达地址 + 用户取消模态必现（真实闪退）。
func TestDefaultDialRemoteFailureYieldsNilConn(t *testing.T) {
	// 未监听的本地端口：立即拒绝，不依赖网络与 15s 拨号超时
	conn, err := defaultDialRemote(&fsx.Remote{User: "u", Host: "127.0.0.1", Port: 1}, "pw", true)
	if err == nil {
		t.Fatal("dial to unlistened port should fail")
	}
	if conn != nil {
		t.Fatalf("conn = %#v, want nil interface (typed nil crashes discardDialConn)", conn)
	}
	discardDialConn(conn) // 失败结果不带连接：作废路径空转，不 panic
}

// 不可达地址 + 模态已关闭：失败结果落地走作废分支，不 panic、不碰模态状态。
func TestStaleFailedDialDisposedWithoutCrash(t *testing.T) {
	ws := newWorkspace(nil)
	rp := &fsx.Remote{User: "u", Host: "127.0.0.1", Port: 1}
	gen := ws.connect.gen
	ws.closeConnect() // 用户等不及拨号超时，取消模态 → 世代推进
	conn, err := defaultDialRemote(rp, "pw", true)
	if err == nil {
		t.Fatal("dial to unlistened port should fail")
	}
	ws.finishConnect(gen, rp, dialResult{conn: conn, err: err})

	if ws.connect.open {
		t.Error("stale dial failure must not reopen the modal")
	}
	if ws.connect.err != "" {
		t.Errorf("connect.err = %q, want empty (result belongs to a dead generation)", ws.connect.err)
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
	ws.setDirFlat(false)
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

// 根规格无法解析的恢复提醒模态：[重连] 打开手动连接模态，不再预填远程
// 目标（解析阶段未得到可用远程地址）。
func TestRestoreFailModalRetryOpensConnect(t *testing.T) {
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = "ssh://u@h/C:/Users/proj"
	ws.holdRestoredRemote(nil, ws.root)
	ws.restoreFailModal(errors.New("远程路径仅支持 POSIX"))
	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	if ws.mode != "work" || ws.conn != connDisconnected || ws.tabTitle() != "proj" {
		t.Errorf("mode=%q conn=%v title=%q, want work empty state keeping tab title",
			ws.mode, ws.conn, ws.tabTitle())
	}
	if ws.restoreFail == nil {
		t.Fatal("want restore fail modal for unparseable root")
	}
	if ws.connect.open {
		t.Fatal("connect modal must wait for the fail modal's 重连")
	}
	if !tt.HasText("无法恢复远程工作区") || !tt.HasText("远程路径仅支持 POSIX") {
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
		t.Fatal("want manual connect modal after 重连")
	}
	if ws.connect.target != "" || ws.connect.pendingRoot != "" {
		t.Errorf("target=%q pending=%q, want empty manual connect", ws.connect.target, ws.connect.pendingRoot)
	}
	// 取消提醒模态后再点重新连接：没有可重连目标，转为手动连接模态。
	ws.closeConnect()
	ws.reconnectManually()
	if !ws.connect.open || ws.connect.target != "" || ws.connect.pendingRoot != "" {
		t.Errorf("reconnect with nil remote: connect=%+v, want manual connect modal", ws.connect)
	}
}

// 提醒模态取消（按钮/Esc/点背景同路）只收起模态：恢复的 tab 留在 work
// 空状态，保留名字与会话，不关闭也不落回选择页。
func TestRestoreRemoteFailCancelKeepsEmptyState(t *testing.T) {
	a := newApplication(t.TempDir())
	ws := a.newTabWorkspace()
	ws.root = "ssh://u@h/C:/Users/proj"
	ws.setMode("work")
	a.tabs = []*workspace{ws}
	a.active = 0
	ws.holdRestoredRemote(nil, ws.root)
	ws.restoreFailModal(errors.New("远程路径仅支持 POSIX"))
	tt := newTester(t, func() {
		ui.DynamicOn(ws.rev.Get, func(int) { ws.view() })
	}, 1180, 800)
	tt.Frame()
	if ws.restoreFail == nil {
		t.Fatal("want restore fail modal")
	}

	if err := tt.Click("取消"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if ws.restoreFail != nil {
		t.Error("fail modal state should clear on 取消")
	}
	if ws.closed {
		t.Error("workspace must stay open after cancel")
	}
	if len(a.tabs) != 1 || a.tabs[0] != ws || ws.mode != "work" || ws.tabTitle() != "proj" {
		t.Fatalf("after cancel: tabs=%d mode=%q title=%q, want same work tab",
			len(a.tabs), ws.mode, ws.tabTitle())
	}
	if ws.conn != connDisconnected || !tt.HasText("连接已断开") {
		t.Fatalf("conn=%v texts=%q, want disconnect empty state", ws.conn, tt.Texts())
	}
	if tt.HasText("选择目录…") {
		t.Fatal("cancel must not fall back to picker")
	}
	ws.shutdown()
}

// remoteWorkFixture 构造一个已在远程工作态的 workspace（假连接、根
// ssh://u@h:2222/srv/proj、预置仓库与改动模型），返回连接与原始模型。
func remoteWorkFixture(t *testing.T) (*workspace, *fakeFS, []git.Repo, []git.Change) {
	t.Helper()
	f := &fakeFS{
		home:  "/home/u",
		done:  make(chan struct{}),
		dirs:  map[string][]fsx.Entry{"/srv/proj": {fdir("src")}},
		files: map[string][]byte{"/srv/proj/a.txt": []byte("v1\n")},
	}
	ws := newWorkspace(nil)
	ws.chooseDirConnected("ssh://u@h:2222/srv/proj", f)
	repos := []git.Repo{{Path: "ssh://u@h:2222/srv/proj", Name: "proj", Rel: ""}}
	// 改动指向另一个文件：这些用例打开 a.txt 验证只读会话，不能因带改动
	// 被新分流送进 diff（带改动文件从文件列表打开直接进 diff）
	changes := []git.Change{{RepoPath: repos[0].Path, Path: "changed.txt", Section: "unstaged", Code: "M"}}
	ws.applyScanState(ws.root, repos, changes)
	if len(ws.repos) == 0 {
		t.Fatal("fixture scan should land the model")
	}
	return ws, f, ws.repos, ws.changes
}

// 断线不自动重连：保持断线态、模型与打开会话；用户点击重新连接后才拨号，
// 成功后同根落地保留会话并重启轮询。
func TestRemoteDisconnectStaysUntilManualReconnect(t *testing.T) {
	ws, oldConn, repos, changes := remoteWorkFixture(t)
	ws.openFile("ssh://u@h:2222/srv/proj/a.txt")
	if ws.dirs.file == nil || ws.dirs.file.kind != "text" {
		t.Fatalf("file should be open: %+v", ws.dirs.file)
	}

	newConn := &fakeFS{
		home:  "/home/u",
		done:  make(chan struct{}),
		dirs:  map[string][]fsx.Entry{"/srv/proj": {fdir("src")}},
		files: map[string][]byte{"/srv/proj/a.txt": []byte("v2\n")},
	}
	var dials int
	ws.dialRemote = func(*fsx.Remote, string, bool) (fsx.FS, error) {
		dials++
		return newConn, nil
	}

	ws.handleRemoteDisconnect(ws.root, oldConn)

	if dials != 0 {
		t.Fatalf("dials = %d, want 0 before user clicks reconnect", dials)
	}
	if ws.conn != connDisconnected {
		t.Errorf("conn = %v, want disconnected", ws.conn)
	}
	if ws.fs != fsx.FS(oldConn) || oldConn.closes != 0 {
		t.Errorf("connection should stay put until manual reconnect (fs=%T closes=%d)", ws.fs, oldConn.closes)
	}
	if ws.pollCancel != nil {
		t.Error("poll should stop while disconnected")
	}
	if !slices.Equal(ws.repos, repos) || !slices.Equal(ws.changes, changes) {
		t.Errorf("model = %v/%v, want preserved while disconnected", ws.repos, ws.changes)
	}
	if ws.dirs.file == nil || ws.dirs.file.content != "v1\n" {
		t.Fatalf("file session should stay intact while disconnected: %+v", ws.dirs.file)
	}

	ws.reconnectManually()

	if dials != 1 {
		t.Fatalf("dials = %d, want 1 after manual reconnect", dials)
	}
	if ws.conn.down() {
		t.Errorf("reconnecting = %v disconnected = %v, want settled work state", ws.conn == connReconnecting, ws.conn == connDisconnected)
	}
	if ws.fs != fsx.FS(newConn) {
		t.Error("fs should switch to the new connection")
	}
	if !slices.Equal(ws.repos, repos) || !slices.Equal(ws.changes, changes) {
		t.Errorf("model = %v/%v, want preserved across reconnect", ws.repos, ws.changes)
	}
	// 会话保留：文件仍打开并已按新连接内容重读
	if ws.dirs.file == nil || ws.dirs.file.abs != "ssh://u@h:2222/srv/proj/a.txt" {
		t.Fatalf("file session lost: %+v", ws.dirs.file)
	}
	if got := ws.dirs.file.content; got != "v2\n" {
		t.Errorf("file content = %q, want re-read from new connection", got)
	}
	// 旧连接显式关闭（资源收尾）
	if oldConn.closes != 1 {
		t.Errorf("old conn closes = %d, want 1", oldConn.closes)
	}
	if ws.scanning {
		t.Error("rescan should finish synchronously under headless")
	}
	// 轮询已重启（远程工作区的刷新全靠它）
	if ws.pollCancel == nil {
		t.Error("poll should be running again after reconnect")
	}
	// 落盘读试一次：新连接已接管（旧连接上的读计数不再增长）
	before := oldConn.fileReads
	ws.reloadOpenFile()
	if oldConn.fileReads != before {
		t.Error("post-reconnect reads must go to the new connection")
	}
}

// 手动重连失败回落显式断线态：不弹错误弹窗、不自动重试，模型与空态
// 重连入口保留；用户再次点击成功后才恢复。
func TestRemoteDisconnectManualReconnectFailureStaysDisconnected(t *testing.T) {
	ws, conn, repos, _ := remoteWorkFixture(t)
	var dials int
	ws.dialRemote = func(*fsx.Remote, string, bool) (fsx.FS, error) {
		dials++
		return nil, errors.New("connection refused")
	}
	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()

	ws.handleRemoteDisconnect(ws.root, conn)
	tt.Frame()

	if dials != 0 {
		t.Fatalf("dials = %d, want no auto reconnect", dials)
	}
	if ws.conn != connDisconnected {
		t.Fatalf("conn = %v, want disconnected", ws.conn)
	}
	// 断线不弹死端错误：失败由断线态空态呈现
	if ws.errOpen || ws.err != nil {
		t.Errorf("err = %+v open = %v, want no error dialog", ws.err, ws.errOpen)
	}
	// 模型保留（断开≠仓库消失），空态有重连入口
	if !slices.Equal(ws.repos, repos) {
		t.Errorf("repos = %v, want preserved", ws.repos)
	}
	if !tt.HasText("连接已断开") {
		t.Error("disconnected empty state should be visible")
	}
	if !tt.HasText("重新连接") {
		t.Error("disconnected empty state should offer reconnect")
	}

	// 手动重连失败：留在断线态，不自动重试，仍可再次点击
	ws.reconnectManually()
	if dials != 1 {
		t.Fatalf("manual dials = %d, want 1", dials)
	}
	if ws.conn != connDisconnected {
		t.Fatalf("conn = %v, want disconnected after failed manual reconnect", ws.conn)
	}
	if ws.errOpen || ws.err != nil {
		t.Errorf("manual failure should not pop a dialog: %+v", ws.err)
	}
	tt.Frame()
	if !tt.HasText("重新连接") {
		t.Error("disconnected empty state should still offer reconnect after failure")
	}

	// 再次手动重连成功
	ws.dialRemote = func(*fsx.Remote, string, bool) (fsx.FS, error) {
		dials++
		return &fakeFS{home: "/home/u", dirs: map[string][]fsx.Entry{"/srv/proj": {fdir("src")}}}, nil
	}
	ws.reconnectManually()
	if dials != 2 {
		t.Fatalf("manual dials = %d, want 2", dials)
	}
	if ws.conn.down() {
		t.Error("manual reconnect success should clear disconnected")
	}
}

// 密码档案断线：不自动拨号（密码永不缓存），直接落断线态；手动重连开
// 预填当前根的密码模态。
func TestRemoteDisconnectPasswordProfile(t *testing.T) {
	ws, conn, _, _ := remoteWorkFixture(t)
	ws.rememberSSHServer(&fsx.Remote{User: "u", Host: "h", Port: 2222}, store.SSHAuthPassword)
	var dials int
	ws.dialRemote = func(*fsx.Remote, string, bool) (fsx.FS, error) {
		dials++
		return nil, errors.New("password profile must not auto dial")
	}
	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()

	ws.handleRemoteDisconnect(ws.root, conn)
	tt.Frame()

	if dials != 0 {
		t.Fatalf("auto dials = %d, want none for a password profile", dials)
	}
	if !ws.conn.down() || ws.conn != connDisconnected {
		t.Fatalf("state = reconnecting %v disconnected %v, want disconnected", ws.conn == connReconnecting, ws.conn == connDisconnected)
	}
	if !tt.HasText("连接已断开") {
		t.Error("disconnected empty state should be visible")
	}

	ws.reconnectManually()
	if dials != 0 {
		t.Fatalf("manual reconnect dials = %d, want password prompt instead", dials)
	}
	if !ws.connect.open || ws.connect.pendingRoot != ws.root {
		t.Errorf("connect modal open = %v pendingRoot = %q, want password prompt prefilled with root", ws.connect.open, ws.connect.pendingRoot)
	}
	if ws.connect.auth != store.SSHAuthPassword {
		t.Errorf("auth = %q, want password", ws.connect.auth)
	}
	if !ws.connect.fixedIdentity {
		t.Error("password prompt from a saved profile should lock target/auth")
	}
}

// 断线/重连期间轮询与重读失败不弹窗：失败由断线态统一呈现；轮询本身
// 在断线态短路（不发起注定失败的读取）。
func TestRemoteDisconnectSuppressesPollErrors(t *testing.T) {
	ws, conn, _, _ := remoteWorkFixture(t)
	ws.openFile("ssh://u@h:2222/srv/proj/a.txt")
	if ws.dirs.file == nil {
		t.Fatal("file should be open")
	}
	ws.conn = connReconnecting
	// pollRefresh 短路：不发起任何读取（可观察口径 = 读计数不动）
	filesBefore := conn.fileReads
	ws.pollRefresh(ws.root)
	if conn.fileReads != filesBefore {
		t.Errorf("poll fired %d reads while disconnected, want 0", conn.fileReads-filesBefore)
	}
	// 仍到达的失败（在途竞态）静默且保留内容
	ws.applyFile("ssh://u@h:2222/srv/proj/a.txt", nil, errors.New("connection lost: EOF"))
	if ws.errOpen || ws.err != nil {
		t.Errorf("poll failure during reconnect should not pop a dialog: %+v", ws.err)
	}
	if ws.dirs.file.content != "v1\n" {
		t.Errorf("content = %q, want preserved", ws.dirs.file.content)
	}
	// 连接恢复后同样的错误是真实失败，要弹（口径：只在断线态静默）
	ws.conn = connIdle
	ws.applyFile("ssh://u@h:2222/srv/proj/a.txt", nil, errors.New("permission denied"))
	if !ws.errOpen {
		t.Error("post-reconnect failures should surface")
	}
}

// 重连落地时目标已变（另一个根/另一个远程）：迟到连接作废并关闭。
// 世代不变、只靠目标守卫就能拦下——这是守卫本身的回归。
func TestRemoteReconnectStaleTargetDiscarded(t *testing.T) {
	ws, conn, _, _ := remoteWorkFixture(t)
	gen := ws.reconnectGen

	// 目标路径不同（用户已在同一远程上换了根）
	otherPath := &fakeFS{home: "/home/u"}
	ws.applyReconnect(gen, ws.remote, "/another/path", otherPath, nil, 0, false)
	if otherPath.closes != 1 {
		t.Errorf("path-mismatch conn closes = %d, want 1", otherPath.closes)
	}
	if ws.fs != fsx.FS(conn) {
		t.Error("connection must not be replaced by a stale-path result")
	}

	// 目标远程不同（用户切到了另一台服务器）
	otherRemote := &fakeFS{home: "/home/u"}
	ws.applyReconnect(gen, &fsx.Remote{User: "u", Host: "other", Port: 2222}, ws.pureRoot(), otherRemote, nil, 0, false)
	if otherRemote.closes != 1 {
		t.Errorf("remote-mismatch conn closes = %d, want 1", otherRemote.closes)
	}
	if ws.fs != fsx.FS(conn) {
		t.Error("connection must not be replaced by a stale-remote result")
	}
	// 世代推进后迟到的成功同样作废
	newer := &fakeFS{home: "/home/u"}
	ws.reconnectGen++
	ws.applyReconnect(gen, ws.remote, ws.pureRoot(), newer, nil, 0, false)
	if newer.closes != 1 {
		t.Errorf("stale-gen conn closes = %d, want 1", newer.closes)
	}
}

// 旧连接迟到的读取失败同样作废：不弹窗、不把新连接的目录/文件状态改坏。
func TestStaleReadFailureDiscardedAfterReconnect(t *testing.T) {
	q := &testQueue{}
	ws, oldConn, _, _ := remoteWorkFixture(t)
	ws.post = q.post
	// 先让旧连接上的读取失败挂起
	oldConn.fileErrs = map[string]error{"/srv/proj/a.txt": errors.New("connection lost: EOF")}
	ws.openFile("ssh://u@h:2222/srv/proj/a.txt")
	deadline := time.Now().Add(2 * time.Second)
	for q.pending() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("read never queued")
		}
		time.Sleep(time.Millisecond)
	}
	// 重连落地推进连接世代，再让旧失败落地
	newConn := &fakeFS{home: "/home/u", done: make(chan struct{}), dirs: map[string][]fsx.Entry{"/srv/proj": {fdir("src")}},
		files: map[string][]byte{"/srv/proj/a.txt": []byte("v2\n")}}
	ws.dialRemote = func(*fsx.Remote, string, bool) (fsx.FS, error) { return newConn, nil }
	ws.resumeRemoteRoot(ws.remote, "/srv/proj", newConn)
	q.drain()
	if ws.errOpen || ws.err != nil {
		t.Errorf("stale read failure must not surface: %+v", ws.err)
	}
	if ws.fs != fsx.FS(newConn) {
		t.Error("connection should stay on the new one")
	}
}

// 目录懒加载的迟到结果作废：旧连接的读取失败不覆盖重连后的目录状态，
// 且在途标记复位（新连接上同一目录仍可重读）。
func TestStaleDirLoadDiscardedAfterReconnect(t *testing.T) {
	q := &testQueue{}
	ws, oldConn, _, _ := remoteWorkFixture(t)
	ws.post = q.post
	ws.setLeftView(leftViewFiles) // 切到文件视图触发根层首读（旧连接）
	deadline := time.Now().Add(2 * time.Second)
	for q.pending() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("dir load never queued")
		}
		time.Sleep(time.Millisecond)
	}
	ws.transportGen++ // 重连落地
	q.drain()
	if ws.dirs.fail[ws.root] != "" {
		t.Errorf("stale dir failure = %q, want discarded", ws.dirs.fail[ws.root])
	}
	if ws.dirs.loading[ws.root] {
		t.Error("stale dir load must clear the in-flight marker")
	}
	_ = oldConn
}

// 换成本地根后迟到的手动重连结果作废（换根推进世代）。
func TestRemoteReconnectAfterLocalRootDiscarded(t *testing.T) {
	ws, conn, _, _ := remoteWorkFixture(t)
	stale := &fakeFS{home: "/home/u"}
	ws.dialRemote = func(*fsx.Remote, string, bool) (fsx.FS, error) { return stale, nil }
	gen := ws.reconnectGen
	root := ws.root

	ws.enterLocalRoot("/tmp/local")
	ws.applyReconnect(gen, &fsx.Remote{User: "u", Host: "h", Port: 2222}, "/srv/proj", stale, nil, 0, false)

	if stale.closes != 1 {
		t.Errorf("stale conn closes = %d, want 1", stale.closes)
	}
	if ws.remote != nil || ws.root == root {
		t.Errorf("workspace should stay on the local root, got remote=%v root=%q", ws.remote, ws.root)
	}
	_ = conn
}

// scanRootFailure 报告某根是否处于「整轮发现失败」状态。
func scanRootFailure(root string) bool {
	failureMu.Lock()
	defer failureMu.Unlock()
	_, ok := failureStates[scanRootKey(root)]
	return ok
}

// 扫描发现失败（远程无连接）保留上一版模型，不产生「没有仓库」空态；
// 失败态按根隔离：别的根扫描成功不清它，本根成功才记 recover。
func TestScanFindFailureKeepsModel(t *testing.T) {
	resetFailureTrackerForTest()
	t.Cleanup(resetFailureTrackerForTest)
	ws, _, repos, changes := remoteWorkFixture(t)
	ws.repos = repos
	ws.changes = changes
	// 连接已失活且不在注册表：FindReposChecked 失败
	ws.rescan(ws.root)

	if !slices.Equal(ws.repos, repos) {
		t.Errorf("repos = %v, want preserved on find failure", ws.repos)
	}
	if !slices.Equal(ws.changes, changes) {
		t.Errorf("changes = %v, want preserved on find failure", ws.changes)
	}
	if ws.scanning {
		t.Error("scan should settle even when find fails")
	}
	if !scanRootFailure(ws.root) {
		t.Fatal("find failure should record the root-scoped failure state")
	}
	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	if tt.HasText("没有找到 git 仓库") {
		t.Error("find failure must not render the 'no repositories' empty state")
	}

	// 另一个根的成功扫描：不得清掉本根的失败态（跨 tab/跨根隔离）
	other := newWorkspace(nil)
	other.setMode("work")
	other.root = "ssh://u@h:2222/other"
	other.applyScanStateSeq(other.scanSeq, other.root, nil, nil, nil)
	if !scanRootFailure(ws.root) {
		t.Error("another root's successful scan must not clear this root's failure")
	}

	// 本根成功扫描：清失败态
	ws.applyScanStateSeq(ws.scanSeq, ws.root, repos, changes, nil)
	if scanRootFailure(ws.root) {
		t.Error("successful scan of the same root should clear the failure state")
	}
}

// 断线后手动重连（密码模态 pendingRoot 续接当前根）保留目录/文件会话，
// 不重置：走 connectRemote 的真实落地分支。
func TestConnectRemoteSameRootResumesSession(t *testing.T) {
	ws := newWorkspace(nil)
	first := &fakeFS{home: "/home/u", dirs: map[string][]fsx.Entry{
		"/srv/proj":     {fdir("src")},
		"/srv/proj/src": {},
	}, files: map[string][]byte{"/srv/proj/a.txt": []byte("v1\n")}}
	ws.chooseDirConnected("ssh://u@h:2222/srv/proj", first)
	// 根下只有 src：flat 默认自动展开这条单链。
	ws.setLeftView(leftViewFiles)
	ws.openFile("ssh://u@h:2222/srv/proj/a.txt")
	if ws.dirs.file == nil {
		t.Fatal("file should be open")
	}
	second := &fakeFS{home: "/home/u", dirs: map[string][]fsx.Entry{
		"/srv/proj":     {fdir("src")},
		"/srv/proj/src": {},
	}, files: map[string][]byte{"/srv/proj/a.txt": []byte("v2\n")}}
	ws.dialRemote = func(*fsx.Remote, string, bool) (fsx.FS, error) { return second, nil }

	// 断线态 → 手动重连开密码模态（预填当前根）→ 输入密码连接
	ws.rememberSSHServer(&fsx.Remote{User: "u", Host: "h", Port: 2222}, store.SSHAuthPassword)
	ws.conn = connDisconnected
	ws.reconnectManually()
	if !ws.connect.open {
		t.Fatal("manual reconnect should open the connect modal")
	}
	ws.connect.pass = "pw"
	ws.connectRemote()

	if ws.fs != fsx.FS(second) {
		t.Error("fs should be replaced by the new connection")
	}
	if ws.dirs.file == nil || ws.dirs.file.abs != "ssh://u@h:2222/srv/proj/a.txt" {
		t.Fatalf("same-root reconnect should keep the open file: %+v", ws.dirs.file)
	}
	if ws.dirs.file.content != "v2\n" {
		t.Errorf("content = %q, want refreshed from new connection", ws.dirs.file.content)
	}
	if first.closes != 1 {
		t.Errorf("old conn closes = %d, want 1 (replaced connection must be closed)", first.closes)
	}
	if !ws.dirs.expanded["ssh://u@h:2222/srv/proj/src"] {
		t.Error("same-root reconnect should keep the expanded directory session")
	}
	if ws.conn.down() {
		t.Error("successful reconnect should clear the disconnected state")
	}
}

// 断链错误归到 connection_lost：日志分类可区分断链与普通命令失败。
func TestErrKindConnectionLost(t *testing.T) {
	for _, msg := range []string{"connection lost: EOF", "EOF", "use of closed network connection"} {
		if got := errKind(errors.New(msg)); got != "connection_lost" {
			t.Errorf("errKind(%q) = %q, want connection_lost", msg, got)
		}
	}
	if got := errKind(errors.New("git status — fatal: not a git repository")); got != "command_failed" {
		t.Errorf("unrelated error kind = %q, want command_failed", got)
	}
	// 远程未连接经 errors.Is 分类（不依赖错误文本）
	if got := errKind(fmt.Errorf("git status — %w", git.ErrRemoteNotConnected)); got != "not_connected" {
		t.Errorf("wrapped ErrRemoteNotConnected kind = %q, want not_connected", got)
	}
}

// diff 首次加载失败：非断线退出加载态并弹错；断线态保持加载态、主区
// 显示断线提示（重连落地后重读接管），不永久转圈。
func TestFirstDiffOpenFailureStates(t *testing.T) {
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = "ssh://u@h:2222/srv/proj"
	ws.remote = &fsx.Remote{User: "u", Host: "h", Port: 2222}
	ws.conn = connDisconnected
	ws.repos = []git.Repo{{Path: ws.root, Name: "proj"}}
	ws.changes = []git.Change{{RepoPath: ws.root, Path: "a.txt", Section: "unstaged", Code: "M"}}
	ws.applyChangedModel()
	ws.diffv.open = &git.Change{RepoPath: ws.root, Path: "a.txt", Section: "unstaged", Code: "M"}
	ws.diffv.seq++
	seq := ws.diffv.seq
	ws.diffv.loading = true

	ws.applyDiffLoad(seq, *ws.diffv.open, diffLoad{err: errors.New("connection lost: EOF")})
	if ws.err != nil || ws.errOpen {
		t.Errorf("diff failure while disconnected must not pop a dialog: %+v", ws.err)
	}
	if !ws.diffv.loading {
		t.Error("first load should stay pending for the post-reconnect re-read")
	}

	// 连接正常后同样的首次失败：退出加载态并弹错
	ws.conn = connIdle
	ws.applyDiffLoad(seq, *ws.diffv.open, diffLoad{err: errors.New("permission denied")})
	if ws.diffv.loading {
		t.Error("non-disconnect first failure should leave loading state")
	}
	if !ws.errOpen {
		t.Error("non-disconnect first diff failure should surface an error dialog")
	}
}

// 打开着文件时断线：顶栏不再重复断线徽标，打开内容保留（无空态时刷新仍
// 可重连）。
func TestRemoteDisconnectOpenFileStaysWithoutTopBarBadge(t *testing.T) {
	ws, conn, _, _ := remoteWorkFixture(t)
	ws.openFile("ssh://u@h:2222/srv/proj/a.txt")
	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()

	ws.handleRemoteDisconnect(ws.root, conn)
	tt.Frame()

	if ws.conn != connDisconnected {
		t.Errorf("conn = %v, want disconnected", ws.conn)
	}
	if tt.HasText("连接已断开") {
		t.Error("top bar/empty state should not duplicate disconnect while file content stays open")
	}
	if ws.dirs.file == nil {
		t.Error("open file should be preserved during disconnect")
	}
}

// 断线时只在主区空态保留连接提示与重新连接入口：左侧 diff/目录栏走
// 普通空态（无仓库/无改动/空目录），顶栏不再重复断线或重连徽标。
// 断线期间 loadDir/reloadDirs 短路不发起注定失败的读取；重连落地
// resumeRemoteRoot 经 ensureDirView 恢复目录视图（缓存缺失也能首读）。
func TestDisconnectSkipsDirLoadsAndResumesAfterReconnect(t *testing.T) {
	f := &fakeFS{
		home: "/home/u",
		done: make(chan struct{}),
		dirs: map[string][]fsx.Entry{"/srv/proj": {fdir("src")}},
	}
	ws := newWorkspace(nil)
	ws.chooseDirConnected("ssh://u@h:2222/srv/proj", f)
	ws.setLeftView(leftViewFiles)
	if len(ws.dirs.cache[ws.root]) == 0 {
		t.Fatalf("root dir should be loaded on file view activation: %+v", ws.dirs.cache)
	}

	ws.handleRemoteDisconnect(ws.root, f)
	dirReads := f.dirReads
	// 断线期间不发起新的目录读取，也不重读已有缓存
	ws.dirs.cache = map[string][]fsEntry{}
	ws.loadDir(ws.root)
	ws.reloadDirs([]string{ws.root})
	if f.dirReads != dirReads {
		t.Fatalf("dir reads during disconnect = %d, want %d (must short-circuit)", f.dirReads, dirReads)
	}
	if ws.dirs.loading[ws.root] {
		t.Fatal("loadDir during disconnect must not mark loading")
	}

	newConn := &fakeFS{
		home: "/home/u",
		done: make(chan struct{}),
		dirs: map[string][]fsx.Entry{"/srv/proj": {fdir("fresh")}},
	}
	ws.dialRemote = func(*fsx.Remote, string, bool) (fsx.FS, error) { return newConn, nil }
	ws.reconnectManually()
	if ws.conn.down() {
		t.Fatalf("conn = %v, want settled after reconnect", ws.conn)
	}
	if len(ws.dirs.cache[ws.root]) == 0 || ws.dirs.cache[ws.root][0].name != "fresh" {
		t.Fatalf("dir cache after reconnect = %+v, want fresh first read via ensureDirView", ws.dirs.cache[ws.root])
	}
	ws.shutdown()
}

// 重启恢复首次连接成功（transportGen == 0）按首次进入根重置落地：清掉
// 空状态期间可能残留的目录状态，不误走 resume 保留旧缓存。
func TestRestoreKeyProfileAutoTryResetsRootState(t *testing.T) {
	spec := "ssh://u@h:2222/srv/proj"
	ws := newWorkspace(nil)
	ws.localServers = []store.SSHServer{{User: "u", Host: "h", Port: 2222, Auth: store.SSHAuthKeys}}
	ws.setMode("work")
	ws.root = spec
	ws.setLeftView(leftViewFiles)
	ws.dirs.cache[ws.root] = []fsEntry{{name: "stale", abs: spec + "/stale", folder: true}}
	ws.dirs.expanded[ws.root+"/stale"] = true
	ws.dirs.fail[ws.root] = "stale failure"
	f := &fakeFS{home: "/home/u", dirs: map[string][]fsx.Entry{
		"/srv/proj":     {fdir("src")},
		"/srv/proj/src": {},
	}}
	ws.dialRemote = func(*fsx.Remote, string, bool) (fsx.FS, error) { return f, nil }

	ws.restoreRemoteRoot(&fsx.Remote{User: "u", Host: "h", Port: 2222}, "/srv/proj")
	if ws.conn.down() || ws.root != spec {
		t.Fatalf("conn=%v root=%q, want connected work state", ws.conn, ws.root)
	}
	if len(ws.dirs.cache[ws.root]) != 1 || ws.dirs.cache[ws.root][0].name != "src" {
		t.Fatalf("dir cache = %+v, want reset then loaded fresh", ws.dirs.cache[ws.root])
	}
	if ws.dirs.expanded[spec+"/stale"] {
		t.Fatalf("stale expanded dir survived reset: %v", ws.dirs.expanded)
	}
	if !ws.dirs.expanded[spec+"/src"] {
		t.Fatalf("expanded dirs = %v, want root single-chain src auto expanded", ws.dirs.expanded)
	}
	if ws.dirs.fail[ws.root] != "" {
		t.Fatalf("dir failure = %q, want cleared by reset", ws.dirs.fail[ws.root])
	}
	if ws.pollCancel == nil {
		t.Fatal("poll should start after restore connect")
	}
	ws.shutdown()
}

func TestRemoteDisconnectOnlyMainShowsReconnect(t *testing.T) {
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = "ssh://u@h:2222/srv/proj"
	ws.remote = &fsx.Remote{User: "u", Host: "h", Port: 2222}
	ws.conn = connDisconnected
	ws.bumpConnState()
	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
	tt.Frame()

	if !tt.HasExactText("连接已断开") || !tt.HasText("重新连接") {
		t.Fatalf("main empty state should offer reconnect: %q", tt.Texts())
	}
	if !tt.HasText("没有找到 git 仓库") {
		t.Fatalf("left diff pane should show its normal empty state: %q", tt.Texts())
	}
	if n := countExactText(tt, "连接已断开"); n != 1 {
		t.Fatalf("disconnect prompt shown %d times, want only main center once: %q", n, tt.Texts())
	}

	ws.setLeftView(leftViewFiles)
	tt.Frame()
	tt.Frame()
	if !tt.HasExactText("空目录") {
		t.Fatalf("left dir pane should show its normal empty state: %q", tt.Texts())
	}
	if tt.HasText("连接远程中…") {
		t.Fatalf("dir pane should not show connection state prompt: %q", tt.Texts())
	}
	if n := countExactText(tt, "连接已断开"); n != 1 {
		t.Fatalf("disconnect prompt shown %d times after dir switch, want only main center once: %q", n, tt.Texts())
	}
}

func countExactText(tt *ui.Tester, want string) int {
	n := 0
	for _, s := range tt.Texts() {
		if s == want {
			n++
		}
	}
	return n
}

// 失活信号经主线程队列投递到 handleRemoteDisconnect（生产路径的接线）：
// 信号触发 → 入队 → 排干后落断线态，不自动拨号。
func TestWatchRemoteDonePostsDisconnect(t *testing.T) {
	q := &testQueue{}
	ws, conn, _, _ := remoteWorkFixture(t)
	ws.post = q.post
	var dials int
	ws.dialRemote = func(*fsx.Remote, string, bool) (fsx.FS, error) {
		dials++
		return nil, errors.New("must not auto dial")
	}
	ws.watchRemoteDone()

	close(conn.done)
	deadline := time.Now().Add(2 * time.Second)
	for q.pending() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("disconnect signal never reached the main queue")
		}
		time.Sleep(time.Millisecond)
	}
	q.drain()
	if ws.conn != connDisconnected {
		t.Fatalf("conn = %v, want disconnected after queued disconnect", ws.conn)
	}
	if dials != 0 {
		t.Fatalf("dials = %d, want no auto reconnect", dials)
	}
	if ws.fs != fsx.FS(conn) {
		t.Error("connection should stay until user clicks reconnect")
	}
}

// 断线态下历史页自动刷新静默：切 tab/窗口聚焦不弹「读取提交历史失败」，
// 不清空已加载列表。
func TestDisconnectSuppressesHistoryRefresh(t *testing.T) {
	ws, _, _, _ := remoteWorkFixture(t)
	repo := ws.repos[0]
	ws.activeRepo = repo.Path
	ws.setMainTab(1)
	ws.hist.all = []git.CommitRow{{Hash: "abc", Subject: "old"}}
	ws.hist.commits = ws.hist.all
	ws.setCommits()

	ws.conn = connDisconnected
	ws.applyReloadedCommits(ws.hist.gen, repo.Path, nil, errors.New("connection lost: EOF"))
	if ws.errOpen || ws.err != nil {
		t.Errorf("history reload failure while disconnected should not pop a dialog: %+v", ws.err)
	}
	if len(ws.hist.all) != 1 || ws.hist.all[0].Hash != "abc" {
		t.Errorf("history list = %v, want preserved", ws.hist.all)
	}
	// 连接正常时同样的失败仍要弹（口径不外溢）
	ws.conn = connIdle
	ws.applyReloadedCommits(ws.hist.gen, repo.Path, nil, errors.New("fatal: bad object"))
	if !ws.errOpen {
		t.Error("non-disconnect history failures should still surface")
	}
}

// SFTP 终态失活（fsx.IsConnLost）在读失败落地时立即落断线态（等待用户
// 点击重新连接），不等 keepalive 判死。
func TestSFTPConnLostTriggersImmediateDisconnect(t *testing.T) {
	ws, oldConn, repos, _ := remoteWorkFixture(t)
	// 模拟半开：连接还在（Done 未触发），SFTP 层已判终态失活
	oldConn.fileErrs = map[string]error{"/srv/proj/a.txt": fmt.Errorf("read /srv/proj/a.txt: %w", sftp.ErrSSHFxConnectionLost)}
	ws.openFile("ssh://u@h:2222/srv/proj/a.txt")
	if ws.conn != connDisconnected {
		t.Fatalf("conn = %v, want immediate disconnected state", ws.conn)
	}
	if !slices.Equal(ws.repos, repos) {
		t.Error("model should stay put while disconnected")
	}
	_ = oldConn
}

// 旧连接的迟到读取（重连已落地）作废：不覆盖新连接已应用的会话内容。
func TestStaleFileReadDiscardedAfterReconnect(t *testing.T) {
	q := &testQueue{}
	ws, _, _, _ := remoteWorkFixture(t)
	ws.post = q.post
	ws.openFile("ssh://u@h:2222/srv/proj/a.txt")
	// 排干打开请求，得到已落地内容
	deadline := time.Now().Add(2 * time.Second)
	for ws.dirs.file == nil || ws.dirs.file.loading {
		if time.Now().After(deadline) {
			t.Fatal("open request never landed")
		}
		q.drain()
		time.Sleep(time.Millisecond)
	}
	q.drain()
	if got := ws.dirs.file.content; got != "v1\n" {
		t.Fatalf("content = %q, want v1", got)
	}

	// 发起一次旧连接的重读（不排干），随后模拟重连落地推进 transportGen
	ws.reloadOpenFile()
	for q.pending() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("reload never queued")
		}
		time.Sleep(time.Millisecond)
	}
	ws.transportGen++
	ws.dirs.file.content = "v2\n" // 新连接已应用的内容
	q.drain()

	if got := ws.dirs.file.content; got != "v2\n" {
		t.Errorf("content = %q, stale read from the old connection must be discarded", got)
	}
}

// 手动重连中的可见状态与轮询短路：断线后保持断线态，点击重连进入
// connReconnecting；拨号结果经主线程队列落地前保持该状态。
func TestRemoteReconnectingStateVisible(t *testing.T) {
	q := &testQueue{}
	ws, oldConn, _, _ := remoteWorkFixture(t)
	ws.openFile("ssh://u@h:2222/srv/proj/a.txt") // post 尚未接管：同步打开
	if ws.dirs.file == nil {
		t.Fatal("file should be open")
	}
	newConn := &fakeFS{home: "/home/u", done: make(chan struct{}), dirs: map[string][]fsx.Entry{"/srv/proj": {fdir("src")}},
		files: map[string][]byte{"/srv/proj/a.txt": []byte("v2\n")}}
	dialed := make(chan struct{}, 1)
	ws.dialRemote = func(*fsx.Remote, string, bool) (fsx.FS, error) {
		dialed <- struct{}{}
		return newConn, nil
	}
	ws.post = q.post

	tt := newWorkspaceTester(t, ws, 1180, 800)
	ws.handleRemoteDisconnect(ws.root, oldConn)
	tt.Frame()
	if ws.conn != connDisconnected {
		t.Fatalf("conn = %v, want disconnected before manual reconnect", ws.conn)
	}

	ws.reconnectManually()
	tt.Frame()
	if ws.conn != connReconnecting {
		t.Fatalf("conn = %v, want reconnecting while the dial is in flight", ws.conn)
	}
	// 顶栏不再重复连接状态；重连中主区空态只留 spinner
	if tt.HasText("重连中…") {
		t.Error("top bar reconnect status should be removed")
	}
	// 轮询短路：重连中不发起任何读取（后端起一次重读会让读计数增长）
	dirsBefore, filesBefore := oldConn.dirReads, oldConn.fileReads
	ws.pollRefresh(ws.root)
	if oldConn.dirReads != dirsBefore || oldConn.fileReads != filesBefore {
		t.Error("poll must not fire reads while reconnecting")
	}
	// 落地后回到正常态
	deadline := time.Now().Add(2 * time.Second)
	for ws.conn != connIdle {
		if time.Now().After(deadline) {
			t.Fatalf("reconnect should settle, conn = %v", ws.conn)
		}
		q.drain()
		time.Sleep(time.Millisecond)
	}
	select {
	case <-dialed:
	default:
		t.Fatal("reconnect dial should have run")
	}
}

// 断线态下点顶栏刷新 = 手动重新连接：密钥档案立即拨号（失败留断线态）。
func TestRefreshWhenDisconnectedTriggersReconnect(t *testing.T) {
	ws, oldConn, _, _ := remoteWorkFixture(t)
	newConn := &fakeFS{home: "/home/u", done: make(chan struct{}), dirs: map[string][]fsx.Entry{"/srv/proj": {fdir("src")}},
		files: map[string][]byte{"/srv/proj/a.txt": []byte("v1\n")}}
	var dials int
	ws.dialRemote = func(*fsx.Remote, string, bool) (fsx.FS, error) {
		dials++
		return newConn, nil
	}
	ws.conn = connDisconnected
	ws.refresh()

	if dials != 1 {
		t.Fatalf("refresh dials = %d, want 1 (refresh means reconnect while down)", dials)
	}
	if ws.conn.down() {
		t.Error("refresh should settle the connection after a successful reconnect")
	}
	if ws.fs != fsx.FS(newConn) {
		t.Error("refresh should install the new connection")
	}
	_ = oldConn
}

// 断线态下自动刷新（切 tab/窗口焦点）静默跳过：不重扫、不弹错。
func TestRefreshOnDemandSkippedWhenDisconnected(t *testing.T) {
	ws, _, _, _ := remoteWorkFixture(t)
	ws.conn = connDisconnected
	ws.lastRefresh = time.Time{}
	ws.refreshOnDemand()
	if !ws.lastRefresh.IsZero() {
		t.Error("refreshOnDemand should return before touching the throttle while disconnected")
	}
	if ws.err != nil || ws.errOpen {
		t.Errorf("no error dialog expected, got %+v", ws.err)
	}
}

// 首次打开文件就失败（非断线）：关掉会话回空态并弹错，不留下无内容会话
// （重挂主区时不再撞上空编辑器状态）。
func TestFirstFileOpenFailureClosesSession(t *testing.T) {
	ws, _, _, _ := remoteWorkFixture(t)
	// headless 下 openFile 整条同步：直接构造「首次加载请求」的会话态，
	// 断言失败落地后的收尾（不依赖时序）
	ws.dirs.file = &fileView{abs: "ssh://u@h:2222/srv/proj/missing.txt", loading: true, focusPending: true}
	ws.applyFile("ssh://u@h:2222/srv/proj/missing.txt", nil, errors.New("permission denied"))

	if ws.dirs.file != nil {
		t.Errorf("failed first open should close the session, got %+v", ws.dirs.file)
	}
	if !ws.errOpen {
		t.Error("first-open failure should surface an error dialog")
	}
	// 主区回空态可正常重挂（无 nil 编辑器）
	tt := newWorkspaceTester(t, ws, 1180, 800)
	tt.Frame()
}

// 断线中首次打开失败：保持加载态（等重连后的重读接管），不弹窗；主区
// 保持加载态不弹错，顶栏不再重复连接状态提示。
func TestFirstFileOpenFailureDuringDisconnect(t *testing.T) {
	ws, _, _, _ := remoteWorkFixture(t)
	ws.dirs.file = &fileView{abs: "ssh://u@h:2222/srv/proj/a.txt", loading: true, focusPending: true}
	ws.conn = connReconnecting
	ws.applyFile("ssh://u@h:2222/srv/proj/a.txt", nil, errors.New("connection lost: EOF"))

	if ws.err != nil || ws.errOpen {
		t.Errorf("failure during reconnect must not pop a dialog: %+v", ws.err)
	}
	if ws.dirs.file == nil || !ws.dirs.file.loading {
		t.Fatalf("first load should stay pending for the post-reconnect re-read: %+v", ws.dirs.file)
	}
	tt := newWorkspaceTester(t, ws, 1180, 800)
	ws.bumpMain()
	tt.Frame()
	if tt.HasText("重连中…") {
		t.Error("top bar reconnect status should be removed")
	}
}
