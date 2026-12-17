// Package sshtest 是 SSH/SFTP 的进程内测试服务器夹具：ssh 服务端 +
// SFTP 子系统（pkg/sftp 服务端，直通测试机真实目录）+ 最小 exec 语义
// （cd/env/裸命令，单引号令牌解包），供 fsx 与 git 两个包的传输层测试
// 共用。真实 sshd 的覆盖走环境门控 E2E（docs/runbooks/ssh-e2e-server.md）。
package sshtest

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// StartServer 起一个进程内 SSH 服务器：密码与密钥两种认证按参数启用
// （传空即不启用该方式）。SFTP 子系统直通测试机文件系统——客户端用
// 真实临时目录的绝对路径。返回地址与服务器公钥。
func StartServer(t *testing.T, password string, acceptKey ssh.PublicKey) (addr string, hostKey ssh.PublicKey) {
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
			go serveConn(c, cfg)
		}
	}()
	return ln.Addr().String(), hostSigner.PublicKey()
}

// serveConn 完成握手，把 session 里的 sftp 子系统交给 SFTP 服务端、
// exec 请求交给最小 sh 执行，其余拒绝。服务器随测试进程存活，
// listener 关闭即终止。
func serveConn(c net.Conn, cfg *ssh.ServerConfig) {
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
				switch r.Type {
				case "subsystem":
					if string(r.Payload[4:]) == "sftp" {
						r.Reply(true, nil)
						go serveSFTP(acc)
						continue
					}
					r.Reply(false, nil)
				case "exec":
					r.Reply(true, nil)
					go serveExec(acc, string(r.Payload[4:]))
				default:
					r.Reply(false, nil)
				}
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

// serveExec 执行客户端命令串。不依赖 POSIX shell：客户端产物是受限
// 形状（cd 'dir' && env 'K=V'… 'cmd' 'arg'…，全部单引号令牌），这里按
// 同一规则解包成 argv 直接跑——单引号转义的往返正确性被真实覆盖，
// shell 兼容性由真实 sshd 的 E2E 覆盖。
func serveExec(acc ssh.Channel, command string) {
	defer acc.Close()
	tokens, err := parseShTokens(command)
	if err != nil {
		fmt.Fprintf(acc.Stderr(), "sh: %v\n", err)
		sendExit(acc, 127)
		return
	}
	dir := ""
	i := 0
	if len(tokens) > 2 && tokens[0] == "cd" && tokens[2] == "&&" {
		dir = tokens[1]
		i = 3
	}
	env := os.Environ()
	if i < len(tokens) && tokens[i] == "env" {
		for i++; i < len(tokens); i++ {
			if j := strings.IndexByte(tokens[i], '='); j > 0 {
				env = append(env, tokens[i])
			} else {
				break
			}
		}
	}
	if i >= len(tokens) {
		fmt.Fprintln(acc.Stderr(), "sh: empty command")
		sendExit(acc, 127)
		return
	}
	cmd := exec.Command(tokens[i], tokens[i+1:]...)
	cmd.Dir = dir
	cmd.Env = env
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	runErr := cmd.Run()
	acc.Write(stdout.Bytes())
	acc.Stderr().Write(stderr.Bytes())
	code := 0
	var ee *exec.ExitError
	if errors.As(runErr, &ee) {
		code = ee.ExitCode()
	} else if runErr != nil {
		// setup 失败（目录不存在、命令未找到）：真实 shell 是 127 + 报错
		fmt.Fprintf(acc.Stderr(), "sh: %v\n", runErr)
		sendExit(acc, 127)
		return
	}
	sendExit(acc, code)
}

// parseShTokens 解包单引号令牌流：'a b' 'c'\”d' → [a b, c'd]。
func parseShTokens(command string) ([]string, error) {
	var tokens []string
	var cur strings.Builder
	inToken, inQuote := false, false
	for i := 0; i < len(command); i++ {
		switch c := command[i]; {
		case c == '\'':
			if inQuote {
				// '\'' 是引号内的引号转义：闭引号后若紧跟开引号则续接
				if i+2 < len(command) && command[i+1] == '\\' && command[i+2] == '\'' {
					cur.WriteByte('\'')
					i += 2
					continue
				}
				inQuote = false
			} else {
				inQuote = true
				inToken = true
			}
		case c == ' ' && !inQuote:
			if inToken {
				tokens = append(tokens, cur.String())
				cur.Reset()
				inToken = false
			}
		default:
			inToken = true
			cur.WriteByte(c)
		}
	}
	if inQuote {
		return nil, errors.New("unterminated quote")
	}
	if inToken {
		tokens = append(tokens, cur.String())
	}
	return tokens, nil
}

func sendExit(acc ssh.Channel, code int) {
	status := make([]byte, 4)
	status[3] = byte(code)
	acc.SendRequest("exit-status", false, status)
}

// ClientKey 生成一对 ed25519 测试密钥：私钥 PEM 写入 dir/name，返回公钥。
func ClientKey(t *testing.T, dir, name string) ssh.PublicKey {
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

// WriteKnownHosts 把服务器公钥写成 known_hosts 文件，返回路径。
func WriteKnownHosts(t *testing.T, addr string, key ssh.PublicKey) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "known_hosts")
	line := knownhosts.Line([]string{addr}, key)
	if err := os.WriteFile(path, []byte(line+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// SplitHostPort 拆 "127.0.0.1:port"。
func SplitHostPort(t *testing.T, addr string) (string, int) {
	t.Helper()
	h, p, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	port := 0
	fmt.Sscanf(p, "%d", &port)
	return h, port
}
