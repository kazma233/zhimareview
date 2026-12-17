package fsx

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// 真实 sshd 的端到端验收：环境变量门控，未配置时整体跳过。目标即
// WSL 发行版 ssh_e2e_server（Ubuntu OpenSSH 10.2p1，端口 2222），
// 配置与运行步骤见 docs/runbooks/ssh-e2e-server.md。与进程内夹具的
// 区别：真实 OpenSSH 的算法协商、host key 校验链、sftp-server 子系统
// 行为都在被测路径上。
//
//	ZHIMA_SSH_E2E_ADDR        host:port（如 127.0.0.1:2222）
//	ZHIMA_SSH_E2E_USER        登录用户
//	ZHIMA_SSH_E2E_PASSWORD    密码认证用；缺省时密码用例跳过
//	ZHIMA_SSH_E2E_KEY         测试私钥路径；缺省时密钥用例跳过
//	ZHIMA_SSH_E2E_KNOWNHOSTS  known_hosts 文件（keyscan 产物）
//	ZHIMA_SSH_E2E_PROBE       探针文件绝对路径（内容应为 e2e-ok）
//	ZHIMA_SSH_E2E_HOME        登录主目录（Home/ReadDir 断言用）

type e2eCfg struct {
	addr, user, password, key, knownHosts, probe, home string
}

// e2eTarget 读取环境并做最低门控：ADDR/USER 缺失即整体跳过。
func e2eTarget(t *testing.T) e2eCfg {
	t.Helper()
	c := e2eCfg{
		addr:       strings.TrimSpace(os.Getenv("ZHIMA_SSH_E2E_ADDR")),
		user:       strings.TrimSpace(os.Getenv("ZHIMA_SSH_E2E_USER")),
		password:   os.Getenv("ZHIMA_SSH_E2E_PASSWORD"),
		key:        os.Getenv("ZHIMA_SSH_E2E_KEY"),
		knownHosts: os.Getenv("ZHIMA_SSH_E2E_KNOWNHOSTS"),
		probe:      os.Getenv("ZHIMA_SSH_E2E_PROBE"),
		home:       os.Getenv("ZHIMA_SSH_E2E_HOME"),
	}
	if c.addr == "" || c.user == "" {
		t.Skip("ZHIMA_SSH_E2E_ADDR / ZHIMA_SSH_E2E_USER not set")
	}
	return c
}

// e2eRemote 组装连接目标（addr 里的端口优先）。
func e2eRemote(t *testing.T, c e2eCfg) *Remote {
	t.Helper()
	host, port, ok := splitHostPort(c.addr)
	if !ok {
		t.Fatalf("bad addr %q", c.addr)
	}
	return &Remote{User: c.user, Host: host, Port: port}
}

func splitHostPort(addr string) (string, int, bool) {
	i := strings.LastIndex(addr, ":")
	if i < 0 {
		return addr, 0, false
	}
	port := 0
	for _, r := range addr[i+1:] {
		if r < '0' || r > '9' {
			return addr, 0, false
		}
		port = port*10 + int(r-'0')
	}
	return addr[:i], port, true
}

// e2eAssertions 是一遍连接后的通用验证：Home/ReadDir/ReadFile/Roots。
func e2eAssertions(t *testing.T, c e2eCfg, conn *SSH) {
	t.Helper()
	if roots := conn.Roots(); len(roots) != 1 || roots[0] != "/" {
		t.Errorf("roots = %v, want [/]", roots)
	}
	if c.home != "" {
		if got := conn.Home(); got != c.home {
			t.Errorf("Home = %q, want %q", got, c.home)
		}
		if _, err := conn.ReadDir(c.home); err != nil {
			t.Errorf("ReadDir(home): %v", err)
		}
	}
	if c.probe != "" {
		data, err := conn.ReadFile(c.probe)
		if err != nil || string(data) != "e2e-ok" {
			t.Errorf("ReadFile(probe) = %q, %v; want e2e-ok", data, err)
		}
	}
}

// 密码认证 + known_hosts 校验，全走真实 OpenSSH 握手。
func TestE2EPasswordAuth(t *testing.T) {
	c := e2eTarget(t)
	if c.password == "" {
		t.Skip("ZHIMA_SSH_E2E_PASSWORD not set")
	}
	setSSHDir(t, t.TempDir()) // 无默认密钥：纯密码路径
	conn, err := Dial(e2eRemote(t, c), c.password, false, c.knownHosts)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()
	e2eAssertions(t, c, conn)
}

// 密钥认证：私钥装进默认密钥目录，走真实默认密钥发现路径。
func TestE2EKeyAuth(t *testing.T) {
	c := e2eTarget(t)
	if c.key == "" {
		t.Skip("ZHIMA_SSH_E2E_KEY not set")
	}
	dir := t.TempDir()
	data, err := os.ReadFile(c.key)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "id_ed25519"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	setSSHDir(t, dir)
	conn, err := Dial(e2eRemote(t, c), "", false, c.knownHosts)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()
	e2eAssertions(t, c, conn)
}

// 未知主机：真实服务器公钥的指纹必须与 UnknownHostError 里的完全一致
// （连接模态展示给用户确认的就是这个值）。
func TestE2EUnknownHostFingerprint(t *testing.T) {
	c := e2eTarget(t)
	empty := filepath.Join(t.TempDir(), "known_hosts")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if c.password == "" {
		t.Skip("ZHIMA_SSH_E2E_PASSWORD not set")
	}
	_, err := Dial(e2eRemote(t, c), c.password, false, empty)
	var uhe *UnknownHostError
	if !errors.As(err, &uhe) {
		t.Fatalf("err = %v, want UnknownHostError", err)
	}
	want := e2eHostKeyFingerprints(t, c.knownHosts)
	if len(want) == 0 {
		t.Skip("ZHIMA_SSH_E2E_KNOWNHOSTS not set or unparsable")
	}
	if !slices.Contains(want, uhe.Fingerprint) {
		// 服务器出示哪把公钥由协商决定（RSA/ECDSA/Ed25519 任一），只需
		// 是 known_hosts 登记的其中之一
		t.Errorf("fingerprint = %q, want one of %v", uhe.Fingerprint, want)
	}
}

// 主机密钥轮换全链路（真实 sshd）：known_hosts 里是另一把公钥 →
// 握手失败带新旧指纹 → 用户确认后 UpdateKnownHosts → 重连通过校验。
func TestE2EHostKeyMismatchFlow(t *testing.T) {
	c := e2eTarget(t)
	if c.password == "" {
		t.Skip("ZHIMA_SSH_E2E_PASSWORD not set")
	}
	setSSHDir(t, t.TempDir())
	remote := e2eRemote(t, c)
	// known_hosts 副本里放一把无关密钥冒充旧记录
	stale := ed25519PubE2E(t)
	kh := filepath.Join(t.TempDir(), "known_hosts")
	if err := os.WriteFile(kh, []byte(knownhosts.Line([]string{knownhosts.Normalize(remote.addr())}, stale)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	_, err := Dial(remote, c.password, false, kh)
	var hme *HostKeyMismatchError
	if !errors.As(err, &hme) {
		t.Fatalf("err = %v, want HostKeyMismatchError", err)
	}
	if hme.Recorded != ssh.FingerprintSHA256(stale) {
		t.Errorf("recorded = %q, want stale key fingerprint", hme.Recorded)
	}
	realFPs := e2eHostKeyFingerprints(t, c.knownHosts)
	if !slices.Contains(realFPs, hme.Fingerprint) {
		t.Errorf("presented = %q, want one of real server keys %v", hme.Fingerprint, realFPs)
	}

	if err := UpdateKnownHosts(kh, remote, hme.Key); err != nil {
		t.Fatal(err)
	}
	conn, err := Dial(remote, c.password, false, kh)
	if err != nil {
		t.Fatalf("dial after update: %v", err)
	}
	defer conn.Close()
	e2eAssertions(t, c, conn)
}

func ed25519PubE2E(t *testing.T) ssh.PublicKey {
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

// 错误密码在真实 sshd 上表现为认证失败错误（不是连接不可达）。
func TestE2EWrongPassword(t *testing.T) {
	c := e2eTarget(t)
	if c.password == "" {
		t.Skip("ZHIMA_SSH_E2E_PASSWORD not set")
	}
	setSSHDir(t, t.TempDir())
	_, err := Dial(e2eRemote(t, c), c.password+"-wrong", false, c.knownHosts)
	if err == nil {
		t.Fatal("dial should fail with wrong password")
	}
	if strings.Contains(err.Error(), "dial tcp") {
		t.Fatalf("unreachable (%v), not an auth failure — server not up", err)
	}
}

// e2eHostKeyFingerprints 从 keyscan 产物解析服务器全部公钥的 SHA256
// 指纹（协商出示哪把由双方决定，断言按集合包含）。
func e2eHostKeyFingerprints(t *testing.T, knownHosts string) []string {
	t.Helper()
	if knownHosts == "" {
		return nil
	}
	data, err := os.ReadFile(knownHosts)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(line))
		if err != nil {
			continue
		}
		out = append(out, ssh.FingerprintSHA256(key))
	}
	return out
}
