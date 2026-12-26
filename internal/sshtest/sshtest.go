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
	"sync"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// StartServer 起一个进程内 SSH 服务器：密码与密钥两种认证按参数启用
// （传空即不启用该方式）。SFTP 子系统直通测试机文件系统——客户端用
// 真实临时目录的绝对路径。返回地址与服务器公钥。
func StartServer(t *testing.T, password string, acceptKey ssh.PublicKey) (addr string, hostKey ssh.PublicKey) {
	t.Helper()
	addr, hostKey = startServer(t, password, acceptKey, nil)
	return addr, hostKey
}

// StartSandboxServer 起一个沙箱映射的进程内 SSH 服务器：客户端路径是
// POSIX 形态（/ 即沙箱根），落到本机沙箱目录。远程契约仅 POSIX（决策
// 2026-12-18），夹具按同一口径提供远程路径——直通版（StartServer）会
// 把 Windows 本机路径当远程路径，与该契约冲突。返回地址、服务器公钥
// 与沙箱根（本机路径，测试把夹具文件建在这里）。
func StartSandboxServer(t *testing.T, password string, acceptKey ssh.PublicKey) (addr string, hostKey ssh.PublicKey, sandbox string) {
	t.Helper()
	sandbox = t.TempDir()
	mapped := func(p string) string {
		local, err := sandboxPath(sandbox, p)
		if err != nil {
			return p // 越界路径原样透传：exec/读侧按失败路径呈现
		}
		return local
	}
	addr, hostKey = startServer(t, password, acceptKey, mapped)
	return addr, hostKey, sandbox
}

// startServer 是两个入口共用的服务器组装；pathMap nil = 直通本机路径。
func startServer(t *testing.T, password string, acceptKey ssh.PublicKey, pathMap func(string) string) (addr string, hostKey ssh.PublicKey) {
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
			serverConnsMu.Lock()
			serverConns[ln.Addr().String()] = append(serverConns[ln.Addr().String()], c)
			serverConnsMu.Unlock()
			go serveConn(c, cfg, pathMap)
		}
	}()
	return ln.Addr().String(), hostSigner.PublicKey()
}

// serverConns 记录每个夹具服务器已接受的客户端连接（按监听地址分桶），
// CloseServerConns 据此模拟服务端断开。测试串行（无 t.Parallel），
// 但连接 goroutine 会活过测试函数，读写两端都过锁。
var (
	serverConnsMu sync.Mutex
	serverConns   = map[string][]net.Conn{}
)

// CloseServerConns 关掉某夹具服务器上所有已接受的连接：模拟服务端重启/
// 网络断开，客户端应观察到连接失活（Done 触发/读取失败）。
func CloseServerConns(addr string) {
	serverConnsMu.Lock()
	conns := serverConns[addr]
	delete(serverConns, addr)
	serverConnsMu.Unlock()
	for _, c := range conns {
		_ = c.Close()
	}
}

// sandboxPath 把远程 POSIX 路径映射进沙箱根：/ 即沙箱根，越界（.. 出根）
// 拒绝。远程路径是 POSIX 契约，本机映射只发生在夹具内。
func sandboxPath(root, p string) (string, error) {
	rel := strings.TrimPrefix(filepath.ToSlash(p), "/")
	if rel == "" || rel == "." {
		return root, nil
	}
	joined := filepath.Join(root, filepath.FromSlash(rel))
	if joined != root && !strings.HasPrefix(joined, root+string(os.PathSeparator)) {
		return "", fmt.Errorf("path escapes sandbox: %s", p)
	}
	return joined, nil
}

// serveConn 完成握手，把 session 里的 sftp 子系统交给 SFTP 服务端、
// exec 请求交给最小 sh 执行，其余拒绝。服务器随测试进程存活，
// listener 关闭即终止。
func serveConn(c net.Conn, cfg *ssh.ServerConfig, pathMap func(string) string) {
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
						go serveSFTP(acc, pathMap)
						continue
					}
					r.Reply(false, nil)
				case "exec":
					cmd := string(r.Payload[4:])
					if execShouldFail(cmd) {
						r.Reply(false, nil)
						acc.Close()
						return
					}
					r.Reply(true, nil)
					go serveExec(acc, cmd, pathMap)
				default:
					r.Reply(false, nil)
				}
			}
		}()
	}
}

func serveSFTP(acc io.ReadWriteCloser, pathMap func(string) string) {
	if pathMap == nil {
		server, err := sftp.NewServer(acc)
		if err != nil {
			return
		}
		_ = server.Serve()
		return
	}
	handlers := sftp.Handlers{
		FileGet:  sandboxFS{mapPath: pathMap},
		FilePut:  sandboxFS{mapPath: pathMap},
		FileCmd:  sandboxFS{mapPath: pathMap},
		FileList: sandboxFS{mapPath: pathMap},
	}
	server := sftp.NewRequestServer(acc, handlers)
	_ = server.Serve()
}

// sandboxFS 是沙箱映射的 SFTP 请求处理器：客户端 POSIX 路径先映射成
// 本机沙箱路径再走 os.*，远程侧看不到本机路径形态。
type sandboxFS struct {
	mapPath func(string) string
}

func (s sandboxFS) Fileread(r *sftp.Request) (io.ReaderAt, error) {
	return os.Open(s.mapPath(r.Filepath))
}

func (s sandboxFS) Filewrite(r *sftp.Request) (io.WriterAt, error) {
	flags := os.O_WRONLY | os.O_CREATE
	if r.Pflags().Trunc {
		flags |= os.O_TRUNC
	}
	return os.OpenFile(s.mapPath(r.Filepath), flags, 0o644)
}

func (s sandboxFS) Filecmd(r *sftp.Request) error {
	local := s.mapPath(r.Filepath)
	switch r.Method {
	case "Remove":
		// 不存在视为已删（与 fsx.SSH.Remove 同口径，ReadWorktreeFile
		// 的重复删除分支依赖它）
		if err := os.Remove(local); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	case "Rename":
		return os.Rename(local, s.mapPath(r.Target))
	case "Mkdir":
		return os.MkdirAll(local, 0o755)
	case "Rmdir":
		return os.Remove(local)
	case "Setstat":
		return nil // git 层不依赖属性改写
	default:
		return fmt.Errorf("unsupported: %s", r.Method)
	}
}

func (s sandboxFS) Filelist(r *sftp.Request) (sftp.ListerAt, error) {
	local := s.mapPath(r.Filepath)
	switch r.Method {
	case "List":
		f, err := os.Open(local)
		if err != nil {
			return nil, err
		}
		entries, _ := f.ReadDir(-1)
		f.Close()
		infos := make([]os.FileInfo, 0, len(entries))
		for _, e := range entries {
			if fi, err := e.Info(); err == nil {
				infos = append(infos, fi)
			}
		}
		return &dirLister{entries: infos}, nil
	case "Stat":
		fi, err := os.Stat(local)
		if err != nil {
			return nil, err
		}
		return &dirLister{entries: []os.FileInfo{fi}}, nil
	default:
		return nil, fmt.Errorf("unsupported: %s", r.Method)
	}
}

// dirLister 按页吐一份已读定的条目表（ListerAt 契约）。
type dirLister struct {
	entries []os.FileInfo
}

func (d *dirLister) ListAt(ls []os.FileInfo, offset int64) (int, error) {
	if offset >= int64(len(d.entries)) {
		return 0, io.EOF
	}
	return copy(ls, d.entries[offset:]), nil
}

// slowExecPattern/slowExecDelay 是慢命令钩子状态：完整命令串包含
// pattern 时 serveExec 先睡 delay 再执行。进程级测试状态而非每服务器
// 一份（exec 请求落在连接 goroutine 上），但该 goroutine 会活过测试
// 函数返回——defer 的复原与在途 exec 并发，读写两端都过锁（-race 实抓，
// 原「测试包内串行所以无竞态」的推理只对测试函数自身成立）。
var (
	slowExecMu      sync.Mutex
	slowExecPattern string
	slowExecDelay   time.Duration
)

// SetSlowExec 注入慢命令钩子（pattern 命中命令串即睡 delay 再执行），
// 返回恢复函数供 defer 复原。
func SetSlowExec(pattern string, delay time.Duration) func() {
	slowExecMu.Lock()
	defer slowExecMu.Unlock()
	oldPat, oldDelay := slowExecPattern, slowExecDelay
	slowExecPattern, slowExecDelay = pattern, delay
	return func() {
		slowExecMu.Lock()
		defer slowExecMu.Unlock()
		slowExecPattern, slowExecDelay = oldPat, oldDelay
	}
}

// execGateMu 保护 exec 故障注入、阻塞闸门与并发观测。测试状态全局共享：
// 服务器连接 goroutine 可能活过测试函数返回，读写两端都过锁。
var (
	execGateMu      sync.Mutex
	execFailPattern string
	execBlock       *execBlockState
	execActive      int
	execMaxActive   int
)

// execBlockState 让命中的 exec 在进入服务端后阻塞，直到测试放行；ready
// 在 count 路命中命令都进入后关闭，用于无 sleep 地观测并发峰值。
type execBlockState struct {
	pattern   string
	remaining int
	ready     chan struct{}
	release   chan struct{}
}

// SetExecGate 阻塞命令串包含 pattern 的 exec，直到 count 路命中并到达后
// 关闭 ready，或在 release 放行后继续执行。返回的释放函数幂等，defer 与
// 用例内各调用一次也安全。
func SetExecGate(pattern string, count int) (ready <-chan struct{}, release func()) {
	gate := &execBlockState{
		pattern:   pattern,
		remaining: count,
		ready:     make(chan struct{}),
		release:   make(chan struct{}),
	}
	if count <= 0 {
		close(gate.ready)
	}
	execGateMu.Lock()
	execBlock = gate
	execGateMu.Unlock()
	var once sync.Once
	release = func() {
		once.Do(func() {
			execGateMu.Lock()
			if execBlock == gate {
				execBlock = nil
			}
			close(gate.release)
			execGateMu.Unlock()
		})
	}
	return gate.ready, release
}

// SetExecFailure 让命令串包含 pattern 的 exec 请求被拒绝（模拟 sshd 拒绝
// 会话/执行失败）：客户端拿到的是执行错误而非进程退出码；同连接的 SFTP
// 子系统不受影响。返回恢复函数。
func SetExecFailure(pattern string) func() {
	execGateMu.Lock()
	defer execGateMu.Unlock()
	old := execFailPattern
	execFailPattern = pattern
	return func() {
		execGateMu.Lock()
		defer execGateMu.Unlock()
		execFailPattern = old
	}
}

func execShouldFail(command string) bool {
	execGateMu.Lock()
	defer execGateMu.Unlock()
	return execFailPattern != "" && strings.Contains(command, execFailPattern)
}

// ResetExecConcurrency 清零并发 exec 观测计数；ExecMaxConcurrency 返回峰值。
// 供传输层并发上限测试在发起请求前复位、全部返回后读取。
func ResetExecConcurrency() {
	execGateMu.Lock()
	defer execGateMu.Unlock()
	execActive, execMaxActive = 0, 0
}

// ExecMaxConcurrency 返回自 ResetExecConcurrency 以来同时在途的 exec 峰值。
func ExecMaxConcurrency() int {
	execGateMu.Lock()
	defer execGateMu.Unlock()
	return execMaxActive
}

func execEnter() {
	execGateMu.Lock()
	defer execGateMu.Unlock()
	execActive++
	if execActive > execMaxActive {
		execMaxActive = execActive
	}
}

func execLeave() {
	execGateMu.Lock()
	defer execGateMu.Unlock()
	execActive--
}

// serveExec 执行客户端命令串。不依赖 POSIX shell：客户端产物是受限
// 形状（cd 'dir' && env 'K=V'… 'cmd' 'arg'…，全部单引号令牌），这里按
// 同一规则解包成 argv 直接跑——单引号转义的往返正确性被真实覆盖，
// shell 兼容性由真实 sshd 的 E2E 覆盖。
func serveExec(acc ssh.Channel, command string, pathMap func(string) string) {
	defer acc.Close()
	execEnter()
	defer execLeave()
	tokens, err := parseShTokens(command)
	if err != nil {
		fmt.Fprintf(acc.Stderr(), "sh: %v\n", err)
		sendExit(acc, 127)
		return
	}
	// 慢命令钩子：SetSlowExec 注入，pattern 命中时先睡一段再执行——
	// 制造「exec 在途」窗口供 ctx 取消测试；取消时客户端已关 channel，
	// 这里的后续输出写入失败被忽略，不影响测试断言。钩子状态过锁读：
	// 复原 defer 可能与本 goroutine 并发（见 slowExecMu 注释）
	slowExecMu.Lock()
	pat, delay := slowExecPattern, slowExecDelay
	slowExecMu.Unlock()
	if pat != "" && strings.Contains(command, pat) {
		time.Sleep(delay)
	}
	// 并发观测闸门：命中命令在服务端阻塞，等测试放行后再继续，不靠延时
	// 猜并发窗口；放行后后续命令不再阻塞。
	var waitGate <-chan struct{}
	execGateMu.Lock()
	if gate := execBlock; gate != nil && strings.Contains(command, gate.pattern) {
		if gate.remaining > 0 {
			gate.remaining--
			if gate.remaining == 0 {
				close(gate.ready)
			}
		}
		waitGate = gate.release
	}
	execGateMu.Unlock()
	if waitGate != nil {
		<-waitGate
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
	if pathMap != nil && dir != "" {
		cmd.Dir = pathMap(dir)
	}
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
