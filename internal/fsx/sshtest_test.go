package fsx

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// startTestSSHServer 起进程内 SSH+SFTP 服务器：密码与密钥两种认证都可配，
// SFTP 服务端直接服务测试机的真实目录（客户端用真实临时目录的绝对路径）。
// 返回地址、服务器公钥；known_hosts 行由调用方用 knownhosts.Line 生成。
func startTestSSHServer(t *testing.T, password string, acceptKey ssh.PublicKey) (addr string, hostKey ssh.PublicKey) {
	t.Helper()
	_, hostPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	hostSigner, err := ssh.NewSignerFromKey(hostPriv)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &ssh.ServerConfig{
		PasswordCallback: func(conn ssh.ConnMetadata, pass []byte) (*ssh.Permissions, error) {
			if password != "" && string(pass) == password {
				return nil, nil
			}
			return nil, errors.New("password rejected")
		},
		PublicKeyCallback: func(conn ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if acceptKey != nil && string(key.Marshal()) == string(acceptKey.Marshal()) {
				return nil, nil
			}
			return nil, errors.New("key rejected")
		},
	}
	cfg.AddHostKey(hostSigner)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go serveSSHConn(c, cfg)
		}
	}()
	return ln.Addr().String(), hostSigner.PublicKey()
}

// serveSSHConn 完成握手并把 session 里的 sftp 子系统交给 SFTP 服务端；
// 其余请求拒绝。服务器随测试进程存活，无显式停机（listener 关闭即终止）。
func serveSSHConn(c net.Conn, cfg *ssh.ServerConfig) {
	sconn, chans, reqs, err := ssh.NewServerConn(c, cfg)
	if err != nil {
		c.Close()
		return
	}
	defer sconn.Close()
	go ssh.DiscardRequests(reqs)
	for ch := range chans {
		if ch.ChannelType() != "session" {
			ch.Reject(ssh.UnknownChannelType, "unsupported")
			continue
		}
		acc, creq, _ := ch.Accept()
		go func() {
			for r := range creq {
				if r.Type == "subsystem" && string(r.Payload[4:]) == "sftp" {
					r.Reply(true, nil)
					go serveSFTP(acc)
					continue
				}
				r.Reply(false, nil)
			}
		}()
	}
}

func serveSFTP(acc io.ReadWriteCloser) {
	server, err := sftp.NewServer(acc)
	if err != nil {
		return
	}
	_ = server.Serve()
}

// genClientKey 生成一对测试密钥：私钥 PEM 写入 dir/name，返回公钥。
func genClientKey(t *testing.T, dir, name string) ssh.PublicKey {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), pemBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return signer.PublicKey()
}

// setSSHDir 把默认密钥目录指到夹具并在测试结束后还原。
func setSSHDir(t *testing.T, dir string) {
	t.Helper()
	old := sshDir
	sshDir = func() string { return dir }
	t.Cleanup(func() { sshDir = old })
}

// writeKnownHosts 把服务器公钥写成 known_hosts 文件，返回文件路径。
func writeKnownHosts(t *testing.T, addr string, key ssh.PublicKey) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "known_hosts")
	line := knownhosts.Line([]string{addr}, key)
	if err := os.WriteFile(path, []byte(line+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// parseHostPort 拆 "127.0.0.1:port"。
func parseHostPort(t *testing.T, addr string) (string, int) {
	t.Helper()
	h, p, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	port := 0
	fmt.Sscanf(p, "%d", &port)
	return h, port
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
