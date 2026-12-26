package fsx

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"zhimareview/internal/sshtest"

	"golang.org/x/crypto/ssh"
)

// setSSHDir 把默认密钥目录指到夹具并在测试结束后还原。
func setSSHDir(t *testing.T, dir string) {
	t.Helper()
	old := sshDir
	sshDir = func() string { return dir }
	t.Cleanup(func() { sshDir = old })
}

// seedTree 建带子目录/文件/symlink 的夹具树，返回根路径。
func seedTree(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(root+"/sub/inner", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(root+"/sub/inner/deep.txt", []byte("deep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(root+"/hello.txt", []byte("hello world"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "hello.txt"), filepath.Join(root, "link.txt")); err == nil {
		t.Cleanup(func() { os.Remove(filepath.Join(root, "link.txt")) })
	}
	return root
}

// 密码认证：known_hosts 已登记服务器公钥，连接后目录与文件语义可用。
func TestSSHPasswordAuth(t *testing.T) {
	setSSHDir(t, t.TempDir()) // 无默认密钥：只走密码
	addr, hostKey := sshtest.StartServer(t, "pw", nil)
	kh := sshtest.WriteKnownHosts(t, addr, hostKey)
	host, port := sshtest.SplitHostPort(t, addr)

	c, err := Dial(&Remote{User: "u", Host: host, Port: port}, "pw", false, kh)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer c.Close()

	if roots := c.Roots(); !reflect.DeepEqual(roots, []string{"/"}) {
		t.Errorf("roots = %v, want [/]", roots)
	}
	if c.Home() == "" {
		t.Error("home should not be empty")
	}

	root := seedTree(t)
	entries, err := c.ReadDir(root)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	byName := map[string]Entry{}
	for _, e := range entries {
		byName[e.Name] = e
	}
	if !byName["sub"].IsDir {
		t.Error("sub should be dir")
	}
	if byName["hello.txt"].IsDir {
		t.Error("hello.txt should not be dir")
	}
	if e, ok := byName["link.txt"]; ok && !e.Symlink {
		t.Error("link.txt should carry symlink bit")
	}

	data, err := c.ReadFile(root + "/hello.txt")
	if err != nil || string(data) != "hello world" {
		t.Errorf("ReadFile = %q, %v", data, err)
	}
	if _, err := c.ReadDir(root + "/missing"); err == nil {
		t.Error("missing dir should error")
	}
}

// 默认密钥认证：私钥在默认目录（夹具替换），不传密码也能连。
func TestSSHKeyAuth(t *testing.T) {
	dir := t.TempDir()
	pub := sshtest.ClientKey(t, dir, "id_ed25519")
	setSSHDir(t, dir)
	addr, hostKey := sshtest.StartServer(t, "", pub)
	kh := sshtest.WriteKnownHosts(t, addr, hostKey)
	host, port := sshtest.SplitHostPort(t, addr)

	c, err := Dial(&Remote{User: "u", Host: host, Port: port}, "", false, kh)
	if err != nil {
		t.Fatalf("dial with key: %v", err)
	}
	defer c.Close()
}

// 默认密钥逐个尝试：目录里的三把默认私钥只有一把被服务器接受
// （id_ed25519 被拒、id_ecdsa 解析失败跳过、id_rsa 命中），连接仍成功。
func TestSSHKeyAuthTriesDefaultKeys(t *testing.T) {
	dir := t.TempDir()
	accepted := sshtest.ClientKey(t, dir, "id_rsa")
	sshtest.ClientKey(t, dir, "id_ed25519") // 服务器不接受
	if err := os.WriteFile(filepath.Join(dir, "id_ecdsa"), []byte("not a pem"), 0o600); err != nil {
		t.Fatal(err)
	}
	setSSHDir(t, dir)
	addr, hostKey := sshtest.StartServer(t, "", accepted)
	kh := sshtest.WriteKnownHosts(t, addr, hostKey)
	host, port := sshtest.SplitHostPort(t, addr)

	c, err := Dial(&Remote{User: "u", Host: host, Port: port}, "", false, kh)
	if err != nil {
		t.Fatalf("dial should fall through to the accepted key: %v", err)
	}
	defer c.Close()
}

// known_hosts 已登记的主机：trust=false 直接通过（不弹确认，登记即校验通过）。
func TestSSHKnownHostsPass(t *testing.T) {
	setSSHDir(t, t.TempDir())
	addr, hostKey := sshtest.StartServer(t, "pw", nil)
	kh := sshtest.WriteKnownHosts(t, addr, hostKey)
	host, port := sshtest.SplitHostPort(t, addr)

	c, err := Dial(&Remote{User: "u", Host: host, Port: port}, "pw", false, kh)
	if err != nil {
		t.Fatalf("registered host should pass without confirm: %v", err)
	}
	defer c.Close()
}

// 认证失败：错误密码且无可用密钥，错误信息可读。
func TestSSHAuthFailure(t *testing.T) {
	setSSHDir(t, t.TempDir())
	addr, hostKey := sshtest.StartServer(t, "pw", nil)
	kh := sshtest.WriteKnownHosts(t, addr, hostKey)
	host, port := sshtest.SplitHostPort(t, addr)

	_, err := Dial(&Remote{User: "u", Host: host, Port: port}, "wrong", false, kh)
	if err == nil {
		t.Fatal("dial should fail")
	}
	if !strings.Contains(err.Error(), "rejected") && !strings.Contains(err.Error(), "unable to authenticate") {
		t.Errorf("err = %v, want auth failure reason", err)
	}
}

// 主机不可达：端口无监听。
func TestSSHUnreachable(t *testing.T) {
	setSSHDir(t, t.TempDir())
	// 占一个端口再立刻释放会留下竞态；直接用未监听的保留段端口
	if _, err := Dial(&Remote{User: "u", Host: "127.0.0.1", Port: 1}, "pw", true, ""); err == nil {
		t.Fatal("dial should fail")
	}
}

// 未知主机：known_hosts 为空文件也报 UnknownHostError 并带指纹；
// 信任后同一目标可连。
func TestSSHUnknownHostFingerprint(t *testing.T) {
	setSSHDir(t, t.TempDir())
	addr, hostKey := sshtest.StartServer(t, "pw", nil)
	emptyKH := filepath.Join(t.TempDir(), "known_hosts")
	if err := os.WriteFile(emptyKH, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	host, port := sshtest.SplitHostPort(t, addr)

	_, err := Dial(&Remote{User: "u", Host: host, Port: port}, "pw", false, emptyKH)
	var uhe *UnknownHostError
	if !errors.As(err, &uhe) {
		t.Fatalf("err = %v, want UnknownHostError", err)
	}
	if uhe.Fingerprint != ssh.FingerprintSHA256(hostKey) {
		t.Errorf("fingerprint = %q, want %q", uhe.Fingerprint, ssh.FingerprintSHA256(hostKey))
	}

	c, err := Dial(&Remote{User: "u", Host: host, Port: port}, "pw", true, emptyKH)
	if err != nil {
		t.Fatalf("dial with trust: %v", err)
	}
	c.Close()
}

// 未知主机确认后可把出示的公钥写入 known_hosts（含目录不存在时自动创建），
// 之后同目标以 trust=false 直接通过校验。
func TestSSHUnknownHostPersistsKnownHosts(t *testing.T) {
	setSSHDir(t, t.TempDir())
	addr, _ := sshtest.StartServer(t, "pw", nil)
	host, port := sshtest.SplitHostPort(t, addr)
	remote := &Remote{User: "u", Host: host, Port: port}
	kh := filepath.Join(t.TempDir(), "missing-dir", "known_hosts")

	if _, err := Dial(remote, "pw", false, kh); err == nil {
		t.Fatal("unknown host should fail verification first")
	} else {
		var uhe *UnknownHostError
		if !errors.As(err, &uhe) {
			t.Fatalf("err = %v, want UnknownHostError", err)
		}
	}
	c, err := Dial(remote, "pw", true, kh)
	if err != nil {
		t.Fatalf("trusted dial: %v", err)
	}
	hostKey := c.HostKey()
	c.Close()
	if hostKey == nil {
		t.Fatal("trusted dial should record presented host key")
	}
	if err := UpdateKnownHosts(kh, remote, hostKey); err != nil {
		t.Fatalf("persist host key: %v", err)
	}
	c2, err := Dial(remote, "pw", false, kh)
	if err != nil {
		t.Fatalf("persisted host key should pass verification: %v", err)
	}
	c2.Close()
}

// Output 的远程 exec：cd 语义（在指定目录解析仓库）、stdout 捕获、
// 非零退出时错误携带 stderr。命令用 git 本体（测试环境必备件）。
func TestSSHOutput(t *testing.T) {
	setSSHDir(t, t.TempDir())
	addr, _ := sshtest.StartServer(t, "pw", nil)
	host, port := sshtest.SplitHostPort(t, addr)
	c, err := Dial(&Remote{User: "u", Host: host, Port: port}, "pw", true, "")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	repo := filepath.ToSlash(t.TempDir())
	if out, err := exec.Command("git", "init", "-b", "main", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	out, stderr, err := c.Output(context.Background(), repo, []string{"GIT_TERMINAL_PROMPT=0"}, "git", "rev-parse", "--show-toplevel")
	if err != nil {
		t.Fatalf("Output: %v (stderr %q)", err, stderr)
	}
	// git 会把仓库路径解析为真实路径（macOS 的 /var 临时目录实际是
	// /private/var 软链），期望值按同一口径归一后再比较
	want := repo
	if resolved, rerr := filepath.EvalSymlinks(repo); rerr == nil {
		want = filepath.ToSlash(resolved)
	}
	if strings.TrimSpace(out) != want {
		t.Errorf("cwd = %q, want %q (cd semantics)", strings.TrimSpace(out), want)
	}

	_, stderr, err = c.Output(context.Background(), repo, nil, "git", "rev-parse", "--verify", "refs/heads/missing")
	if err == nil {
		t.Fatal("expected error for missing ref")
	}
	if !strings.Contains(stderr, "single revision") && !strings.Contains(err.Error(), "single revision") {
		t.Errorf("err = %v stderr = %q, want missing-ref failure", err, stderr)
	}
}

// Output 的 ctx 取消：慢命令在途时取消，立即返回错误而不是等命令跑完
// （远程搜索可取消的传输层根基）。取消分支发生在夹具钩子的 sleep 期间，
// 命令本体是否可执行无关紧要。
func TestSSHOutputCancel(t *testing.T) {
	setSSHDir(t, t.TempDir())
	addr, _ := sshtest.StartServer(t, "pw", nil)
	host, port := sshtest.SplitHostPort(t, addr)
	c, err := Dial(&Remote{User: "u", Host: host, Port: port}, "pw", true, "")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	restore := sshtest.SetSlowExec("zz-cancel-marker", 2*time.Second)
	defer restore()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()
	start := time.Now()
	_, _, err = c.Output(ctx, "", nil, "echo", "zz-cancel-marker")
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("canceled Output should error")
	}
	if !strings.Contains(err.Error(), "context canceled") {
		t.Errorf("err = %v, want context canceled", err)
	}
	if elapsed >= 2*time.Second {
		t.Errorf("Output returned after %v, want prompt return on cancel", elapsed)
	}
}

// Output 的超时兜底：ctx 不取消、命令不结束，remoteExecTimeout 到点
// 仍超时返回（取消能力加入后兜底不回归）。超时变量供注入缩短。
func TestSSHOutputTimeout(t *testing.T) {
	setSSHDir(t, t.TempDir())
	addr, _ := sshtest.StartServer(t, "pw", nil)
	host, port := sshtest.SplitHostPort(t, addr)
	c, err := Dial(&Remote{User: "u", Host: host, Port: port}, "pw", true, "")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	oldTimeout := remoteExecTimeout
	remoteExecTimeout = 150 * time.Millisecond
	t.Cleanup(func() { remoteExecTimeout = oldTimeout })
	restore := sshtest.SetSlowExec("zz-slow-marker", 5*time.Second)
	defer restore()

	start := time.Now()
	_, _, err = c.Output(context.Background(), "", nil, "echo", "zz-slow-marker")
	elapsed := time.Since(start)
	if err == nil || !strings.Contains(err.Error(), "远程命令超时") {
		t.Fatalf("err = %v, want remote exec timeout", err)
	}
	if elapsed >= 5*time.Second {
		t.Errorf("timeout took %v, want bounded by remoteExecTimeout", elapsed)
	}
}

// Output 并发受每条连接上限约束：远程轮询/采集会同时发起多路 git exec，
// 每条 exec 新开一个 SSH session channel；sshd MaxSessions 默认 10（含
// 长驻 SFTP 子系统），超过后新会话被拒——diff 旧侧读取因此偶发失败。
func TestSSHOutputLimitsConcurrentSessions(t *testing.T) {
	setSSHDir(t, t.TempDir())
	addr, _ := sshtest.StartServer(t, "pw", nil)
	host, port := sshtest.SplitHostPort(t, addr)
	c, err := Dial(&Remote{User: "u", Host: host, Port: port}, "pw", true, "")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	// sshd 端阻塞前 maxSSHExecSessions 路 exec，等它们都到达后再放行；
	// 用闸门而非延时来观测并发峰值，不依赖平台 sleep。
	ready, release := sshtest.SetExecGate("--version", maxSSHExecSessions)
	defer release()
	sshtest.ResetExecConcurrency()
	t.Cleanup(sshtest.ResetExecConcurrency)
	const n = 12
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, _, err := c.Output(context.Background(), "", nil, "git", "--version"); err != nil {
				errs <- err
			}
		}()
	}
	select {
	case <-ready:
	case <-time.After(5 * time.Second):
		release()
		wg.Wait()
		t.Fatal("concurrent execs did not reach session limit")
	}
	if got := sshtest.ExecMaxConcurrency(); got != maxSSHExecSessions {
		release()
		wg.Wait()
		t.Fatalf("peak concurrent exec sessions before release = %d, want %d", got, maxSSHExecSessions)
	}
	release()
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("Output: %v", err)
	}
	if got := sshtest.ExecMaxConcurrency(); got != maxSSHExecSessions {
		t.Errorf("peak concurrent exec sessions = %d, want %d", got, maxSSHExecSessions)
	}
}

// 远程命令非零退出（命令跑完）与执行失败（会话被拒/连接错误）必须可区分：
// 前者有退出码，后者没有。上层据此避免把执行失败当对象不存在。
func TestSSHExitStatusClassification(t *testing.T) {
	setSSHDir(t, t.TempDir())
	addr, _ := sshtest.StartServer(t, "pw", nil)
	host, port := sshtest.SplitHostPort(t, addr)
	c, err := Dial(&Remote{User: "u", Host: host, Port: port}, "pw", true, "")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	// 不存在的引用：git 命令以非零退出码结束
	_, _, err = c.Output(context.Background(), "", nil, "git", "rev-parse", "--verify", "refs/heads/zz-missing-ref")
	code, ok := ExitStatus(err)
	if err == nil || !ok || code == 0 {
		t.Fatalf("git nonzero exit: err=%v code=%d ok=%v, want exit status", err, code, ok)
	}
	// exec 请求被拒属于执行失败，不是命令退出
	restore := sshtest.SetExecFailure("zz-reject-marker")
	_, _, err = c.Output(context.Background(), "", nil, "echo", "zz-reject-marker")
	restore()
	if err == nil {
		t.Fatal("rejected exec should error")
	}
	if _, ok := ExitStatus(err); ok {
		t.Fatalf("rejected exec err = %v, want not an exit status", err)
	}
}

// Stat 返回文件元信息；缺失报错。
func TestSSHStat(t *testing.T) {
	setSSHDir(t, t.TempDir())
	addr, _ := sshtest.StartServer(t, "pw", nil)
	host, port := sshtest.SplitHostPort(t, addr)
	c, err := Dial(&Remote{User: "u", Host: host, Port: port}, "pw", true, "")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	f := t.TempDir() + "/a.bin"
	if err := os.WriteFile(f, []byte("0123456789"), 0o644); err != nil {
		t.Fatal(err)
	}
	fi, err := c.Stat(f)
	if err != nil || fi.Size() != 10 {
		t.Errorf("Stat = %+v, %v; want size 10", fi, err)
	}
	if _, err := c.Stat(f + "-missing"); err == nil {
		t.Error("missing file should error")
	}
}

// 连接注册表：同目标后注册生效，按指针注销只摘自己那条。
func TestRemoteRegistry(t *testing.T) {
	r := &Remote{User: "u", Host: "h", Port: 2222}
	if RemoteConn(r) != nil {
		t.Fatal("empty registry should return nil")
	}
	c1 := &SSH{remote: *r}
	RegisterRemote(c1)
	if RemoteConn(r) != c1 {
		t.Fatal("registered conn should be found")
	}
	c2 := &SSH{remote: *r}
	RegisterRemote(c2)
	if RemoteConn(r) != c2 {
		t.Fatal("last registered conn should win")
	}
	UnregisterRemote(c2)
	if RemoteConn(r) != c1 {
		t.Fatal("c1 should survive c2 unregister")
	}
	UnregisterRemote(&SSH{remote: Remote{User: "u", Host: "h2"}})
	if RemoteConn(r) != c1 {
		t.Fatal("unregister of another target must not touch c1")
	}
	UnregisterRemote(c1)
	if RemoteConn(r) != nil {
		t.Fatal("registry should be empty")
	}
}

// ParseRoot：本地路径透传、盘符远程路径明确拒绝、IPv6 带端口往返。
func TestParseRootSpecs(t *testing.T) {
	// 本地纯路径透传
	if r, path, err := ParseRoot("D:/projects"); err != nil || r != nil || path != "D:/projects" {
		t.Errorf("local spec = %+v %q %v, want nil/D:/projects/nil", r, path, err)
	}
	// Windows 盘符远程路径：明确报错（远程仅 POSIX），不归一化出 /C:/…
	r, path, err := ParseRoot("ssh://u@h/C:/Users/x")
	if !errors.Is(err, ErrUnsupportedRemotePath) || r != nil || path != "ssh://u@h/C:/Users/x" {
		t.Errorf("drive remote = %+v %q %v, want ErrUnsupportedRemotePath", r, path, err)
	}
	// IPv6 带端口：往返一致
	spec := "ssh://u@[::1]:2222/srv"
	r, path, err = ParseRoot(spec)
	if err != nil || r == nil || r.Host != "::1" || r.Port != 2222 || path != "/srv" {
		t.Fatalf("ipv6 = %+v %q %v, want host ::1 port 2222", r, path, err)
	}
	if back := r.EncodeRoot(path); back != spec {
		t.Errorf("round-trip = %q, want %q", back, spec)
	}
}

// Target 是连接目标的唯一格式：IPv6 加方括号、默认端口省略，
// 手输（parseSshTarget）与徽标/预填共用。
func TestRemoteTarget(t *testing.T) {
	cases := []struct {
		r    Remote
		want string
	}{
		{Remote{User: "u", Host: "h"}, "u@h"},
		{Remote{User: "u", Host: "h", Port: 2222}, "u@h:2222"},
		{Remote{User: "u", Host: "h", Port: 22}, "u@h"},
		{Remote{User: "u", Host: "::1", Port: 2222}, "u@[::1]:2222"},
		{Remote{User: "u", Host: "::1"}, "u@[::1]"},
	}
	for _, c := range cases {
		if got := c.r.Target(); got != c.want {
			t.Errorf("Target(%+v) = %q, want %q", c.r, got, c.want)
		}
	}
}

// SplitUserHostPort：裸目标与 [IPv6] 形态，缺用户/缺主机报错。
func TestSplitUserHostPort(t *testing.T) {
	user, host, port, err := SplitUserHostPort("root@[::1]:2222")
	if err != nil || user != "root" || host != "::1" || port != 2222 {
		t.Errorf("= %q %q %d %v, want root/::1/2222", user, host, port, err)
	}
	user, host, port, err = SplitUserHostPort("root@[::1]")
	if err != nil || host != "::1" || port != 0 {
		t.Errorf("default port = %q %q %d %v, want ::1/0", user, host, port, err)
	}
	if _, _, _, err := SplitUserHostPort("missing.user.example"); err == nil {
		t.Error("userless target should error")
	}
	if _, _, _, err := SplitUserHostPort("u@"); err == nil {
		t.Error("empty host should error")
	}
}

// 远程命令错误头与本地 Run 同口径：-c 传参注入不进错误头，显示真实参数。
func TestWrapRemoteErrSkipsConfigPairs(t *testing.T) {
	err := wrapRemoteErr("git",
		[]string{"-c", "core.quotePath=false", "-c", "core.optionalLocks=false", "status", "--porcelain=v1", "-z", "extra"},
		errors.New("exit"), "boom")
	if !strings.Contains(err.Error(), "git status --porcelain=v1 -z — boom") {
		t.Errorf("err = %v, want real args head", err)
	}
	if strings.Contains(err.Error(), "-c") {
		t.Errorf("err = %v, config pairs must not leak into the head", err)
	}
}

// known_hosts 文件缺失按全部未知处理，不是静默放行。
func TestSSHMissingKnownHostsUnknown(t *testing.T) {
	setSSHDir(t, t.TempDir())
	addr, _ := sshtest.StartServer(t, "pw", nil)
	host, port := sshtest.SplitHostPort(t, addr)

	_, err := Dial(&Remote{User: "u", Host: host, Port: port}, "pw", false, filepath.Join(t.TempDir(), "absent"))
	var uhe *UnknownHostError
	if !errors.As(err, &uhe) {
		t.Fatalf("err = %v, want UnknownHostError", err)
	}
}

// 服务器接受 TCP 但对握手不响应：失败必须在 sshDialTimeout 量级内返回，
// 不能无限挂在连接模态的「连接中…」上。
func TestSSHHandshakeTimeout(t *testing.T) {
	setSSHDir(t, t.TempDir())
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	// 接受连接的 goroutine 会活过测试函数（监听随 defer 关闭才退出）：
	// held 的读写两端都过锁，否则 -race 下与 defer 里的遍历竞态（实抓）。
	var heldMu sync.Mutex
	var held []net.Conn
	defer func() {
		heldMu.Lock()
		defer heldMu.Unlock()
		for _, c := range held {
			c.Close()
		}
	}()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			heldMu.Lock()
			held = append(held, c) // 只持有连接，不回任何字节
			heldMu.Unlock()
		}
	}()
	host, port, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	portNum, err := strconv.Atoi(port)
	if err != nil {
		t.Fatal(err)
	}

	old := sshDialTimeout
	sshDialTimeout = 300 * time.Millisecond
	t.Cleanup(func() { sshDialTimeout = old })

	start := time.Now()
	_, derr := Dial(&Remote{User: "u", Host: host, Port: portNum}, "pw", false, filepath.Join(t.TempDir(), "kh"))
	if derr == nil {
		t.Fatal("stalled handshake should fail")
	}
	if el := time.Since(start); el > 5*time.Second {
		t.Fatalf("dial took %v, want bounded by sshDialTimeout", el)
	}
}

// setKeepalive 注入 keepalive 参数；测试结束后复原。
func setKeepalive(t *testing.T, interval, timeout time.Duration, failures int) {
	t.Helper()
	oi, ot, of := keepaliveInterval, keepaliveTimeout, keepaliveMaxFailures
	keepaliveInterval, keepaliveTimeout, keepaliveMaxFailures = interval, timeout, failures
	t.Cleanup(func() {
		keepaliveInterval, keepaliveTimeout, keepaliveMaxFailures = oi, ot, of
	})
}

// waitDone 等连接失活信号在期限内关闭。
func waitDone(t *testing.T, c *SSH, within time.Duration) {
	t.Helper()
	select {
	case <-c.Done():
	case <-time.After(within):
		t.Fatalf("connection still alive after %v, want Done closed", within)
	}
}

// Close 后 Done 立即关闭：持有方拆除路径的确定信号。
func TestSSHDoneSignalsClose(t *testing.T) {
	setKeepalive(t, time.Hour, time.Second, 2)
	addr, hostKey := sshtest.StartServer(t, "pw", nil)
	kh := sshtest.WriteKnownHosts(t, addr, hostKey)
	host, port := sshtest.SplitHostPort(t, addr)
	c, err := Dial(&Remote{User: "u", Host: host, Port: port}, "pw", false, kh)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	select {
	case <-c.Done():
		t.Fatal("Done closed before Close")
	default:
	}
	if err := c.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	waitDone(t, c, time.Second)
	// 幂等：重复 Close 不 panic（keepalive 判死与持有方关闭可能都发生）
	_ = c.Close()
}

// 服务端断开（服务器重启/网络中断）后 Done 触发：断线检测的主路径。
func TestSSHDoneSignalsServerDisconnect(t *testing.T) {
	setKeepalive(t, time.Hour, time.Second, 2)
	addr, hostKey := sshtest.StartServer(t, "pw", nil)
	kh := sshtest.WriteKnownHosts(t, addr, hostKey)
	host, port := sshtest.SplitHostPort(t, addr)
	c, err := Dial(&Remote{User: "u", Host: host, Port: port}, "pw", false, kh)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer c.Close()
	sshtest.CloseServerConns(addr)
	waitDone(t, c, 2*time.Second)
	// 失活后读取给出错误（不是静默成功）
	if _, err := c.ReadFile("/etc/hostname"); err == nil {
		t.Error("read on dead connection should fail")
	}
}

// keepalive 连续失败判死并主动断开：TCP 半开（写不进、Wait 永不返回）的
// 检测路径。探测函数替换成必然失败，验证「判死 → 关闭 → Done」。
func TestSSHKeepaliveDetectsDeadLink(t *testing.T) {
	setKeepalive(t, 5*time.Millisecond, 20*time.Millisecond, 2)
	oldProbe := keepaliveProbe
	keepaliveProbe = func(*ssh.Client) error { return errors.New("probe failed") }
	t.Cleanup(func() { keepaliveProbe = oldProbe })

	addr, hostKey := sshtest.StartServer(t, "pw", nil)
	kh := sshtest.WriteKnownHosts(t, addr, hostKey)
	host, port := sshtest.SplitHostPort(t, addr)
	c, err := Dial(&Remote{User: "u", Host: host, Port: port}, "pw", false, kh)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer c.Close()
	waitDone(t, c, 2*time.Second)
}

// keepalive 正常探测不伤害活连接：真实请求在活连接上成功，连接保持可用。
func TestSSHKeepaliveKeepsLiveConnection(t *testing.T) {
	setKeepalive(t, 5*time.Millisecond, 200*time.Millisecond, 2)
	addr, hostKey := sshtest.StartServer(t, "pw", nil)
	kh := sshtest.WriteKnownHosts(t, addr, hostKey)
	host, port := sshtest.SplitHostPort(t, addr)
	c, err := Dial(&Remote{User: "u", Host: host, Port: port}, "pw", false, kh)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer c.Close()
	time.Sleep(60 * time.Millisecond) // 跑过 10+ 轮探测
	select {
	case <-c.Done():
		t.Fatal("live connection closed by keepalive")
	default:
	}
	root := seedTree(t)
	if _, err := c.ReadDir(root); err != nil {
		t.Fatalf("read after keepalives: %v", err)
	}
}
