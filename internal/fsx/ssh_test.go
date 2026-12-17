package fsx

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

// 密码认证：known_hosts 已登记服务器公钥，连接后目录与文件语义可用。
func TestSSHPasswordAuth(t *testing.T) {
	setSSHDir(t, t.TempDir()) // 无默认密钥：只走密码
	addr, hostKey := startTestSSHServer(t, "pw", nil)
	kh := writeKnownHosts(t, addr, hostKey)
	host, port := parseHostPort(t, addr)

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
	pub := genClientKey(t, dir, "id_ed25519")
	setSSHDir(t, dir)
	addr, hostKey := startTestSSHServer(t, "", pub)
	kh := writeKnownHosts(t, addr, hostKey)
	host, port := parseHostPort(t, addr)

	c, err := Dial(&Remote{User: "u", Host: host, Port: port}, "", false, kh)
	if err != nil {
		t.Fatalf("dial with key: %v", err)
	}
	defer c.Close()
}

// 认证失败：错误密码且无可用密钥，错误信息可读。
func TestSSHAuthFailure(t *testing.T) {
	setSSHDir(t, t.TempDir())
	addr, hostKey := startTestSSHServer(t, "pw", nil)
	kh := writeKnownHosts(t, addr, hostKey)
	host, port := parseHostPort(t, addr)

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
	addr, hostKey := startTestSSHServer(t, "pw", nil)
	emptyKH := filepath.Join(t.TempDir(), "known_hosts")
	if err := os.WriteFile(emptyKH, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	host, port := parseHostPort(t, addr)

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

// known_hosts 文件缺失按全部未知处理，不是静默放行。
func TestSSHMissingKnownHostsUnknown(t *testing.T) {
	setSSHDir(t, t.TempDir())
	addr, _ := startTestSSHServer(t, "pw", nil)
	host, port := parseHostPort(t, addr)

	_, err := Dial(&Remote{User: "u", Host: host, Port: port}, "pw", false, filepath.Join(t.TempDir(), "absent"))
	var uhe *UnknownHostError
	if !errors.As(err, &uhe) {
		t.Fatalf("err = %v, want UnknownHostError", err)
	}
}
