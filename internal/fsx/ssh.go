package fsx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// sshDialTimeout 覆盖 TCP 连接、SSH 握手与 SFTP 子系统初始化：GUI 里没有
// 可交互终端，连不上的失败必须在这个量级内显式返回。变量供测试注入。
var sshDialTimeout = 15 * time.Second

// Remote 是一个 SSH 连接目标（不含凭据；密码只在连接时传入，不落任何状态）。
type Remote struct {
	User string
	Host string
	Port int // 0 = 默认 22
}

func (r Remote) addr() string {
	port := r.Port
	if port == 0 {
		port = 22
	}
	return net.JoinHostPort(r.Host, strconv.Itoa(port))
}

// Target 是连接目标的字符串形态：user@host[:port]（默认端口省略），
// IPv6 主机加方括号。连接模态的目标框、最近列表徽标、重连预填共用
// 这一份格式，保证手输可回解析。
func (r Remote) Target() string {
	host := r.Host
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	b := r.User + "@" + host
	if r.Port != 0 && r.Port != 22 {
		b += ":" + strconv.Itoa(r.Port)
	}
	return b
}

// EncodeRoot 编码远程根规格：ssh://user@host[:port]/path（默认端口省略，
// IPv6 主机带方括号）。
func (r Remote) EncodeRoot(path string) string {
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return "ssh://" + r.Target() + path
}

// ErrUnsupportedRemotePath 是远程根规格里 Windows 盘符路径的拒绝错误：
// 远程仅支持 POSIX 路径（决策 2026-12-18），盘符路径在解析处明确报错，
// 不静默归一化出 /C:/… 这类不存在的路径。
var ErrUnsupportedRemotePath = errors.New("远程仅支持 POSIX 路径，Windows 盘符路径（如 C:/…）不支持")

// ParseRoot 解析 ssh:// 根规格为连接目标 + 纯远程路径（路径补全首 `/`）。
// 非 ssh:// 前缀的 spec 原样返回（remote=nil, err=nil）——本地根是纯路径，
// 原样透传；缺用户名同此（不当作远程）。ssh:// 但路径是 Windows 盘符
// 形态时返回 ErrUnsupportedRemotePath。
func ParseRoot(spec string) (*Remote, string, error) {
	rest, ok := strings.CutPrefix(spec, "ssh://")
	if !ok {
		return nil, spec, nil
	}
	userHost, path, _ := strings.Cut(rest, "/")
	user, host, port, uerr := SplitUserHostPort(userHost)
	if uerr != nil {
		return nil, spec, nil
	}
	if !strings.HasPrefix(path, "/") {
		if windowsDrivePath(path) {
			return nil, spec, ErrUnsupportedRemotePath
		}
		path = "/" + path
	}
	return &Remote{User: user, Host: host, Port: port}, path, nil
}

// windowsDrivePath 识别 Windows 盘符路径（C:/…）：远程仅支持 POSIX，
// 这类路径不被接受（ErrUnsupportedRemotePath），识别只为给出准确报错。
func windowsDrivePath(p string) bool {
	return len(p) >= 3 && p[1] == ':' && (p[2] == '/' || p[2] == '\\') && p[0] >= 'A' && p[0] <= 'z' && !(p[0] > 'Z' && p[0] < 'a')
}

// SplitUserHostPort 拆 user@host[:port]（host 可为 [IPv6] 方括号形态），
// ssh:// 规格与裸连接目标共用这一份拆解口径。
func SplitUserHostPort(s string) (user, host string, port int, err error) {
	user, hostPort, hasUser := strings.Cut(s, "@")
	if !hasUser || user == "" {
		return "", "", 0, errors.New("格式：user@host（可带 :端口）")
	}
	host, port = hostPort, 0
	if h, p, perr := net.SplitHostPort(hostPort); perr == nil {
		host = h
		if v, aerr := strconv.Atoi(p); aerr == nil {
			port = v
		}
	}
	host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	if host == "" {
		return "", "", 0, errors.New("格式：user@host（可带 :端口）")
	}
	return user, host, port, nil
}

// UnknownHostError 是服务器公钥不在 known_hosts 里的失败：Fingerprint
// 供连接模态展示指纹与「信任并连接」确认；用户显式确认后由应用层决定
// 仅本次信任还是写入 known_hosts。
type UnknownHostError struct{ Fingerprint string }

func (e *UnknownHostError) Error() string {
	return "未知主机，服务器公钥指纹 " + e.Fingerprint
}

// HostKeyMismatchError 是服务器公钥与 known_hosts 已有记录不符。常见
// 原因是服务器重装/换机（测试容器重建很典型），也可能是指向劫持——
// 所以处理走用户显式确认：模态展示新旧指纹，勾选后更新记录并连接
// （OpenSSH 手工 ssh-keygen -R 的应用内等价），绝不静默跳过校验。
type HostKeyMismatchError struct {
	// Recorded 是 known_hosts 里旧记录的指纹；Fingerprint 是本次出示的
	// 新指纹；Key 携带新公钥本体，供确认后写入 known_hosts。
	Recorded    string
	Fingerprint string
	Key         ssh.PublicKey
}

func (e *HostKeyMismatchError) Error() string {
	return "主机密钥与 known_hosts 记录不符：记录 " + e.Recorded + "，本次出示 " + e.Fingerprint
}

// maxSSHExecSessions 是单条 SSH 连接允许同时在途的 exec 会话数上限。
// OpenSSH sshd 的 MaxSessions 默认是 10，且长驻 SFTP 子系统也占一条；
// 轮询会同时发起远程采集（8 并发 git status）与 diff/文件重读，超过
// 上限时新会话被拒——这里本地排队，避免被 sshd 拒绝/SFTP 仍成功造成
// 「只有 git 读取失败」的半失效状态。
const maxSSHExecSessions = 6

// keepalive 参数（包级变量供测试注入小值）：周期发 keepalive@openssh.com，
// wantReply 超时即计一次失败，连续失败判死并主动 Close——TCP 半开
// （NAT/休眠/防火墙静默丢弃）不会让 ssh.Conn.Wait() 返回，主动断开让
// Done() 触发、在途调用拿到错误，断链检测才有确定信号。
// Dial 时快照到连接对象：运行中的 keepalive goroutine 只读快照，测试
// 改全局不与之竞态。
var (
	keepaliveInterval    = 30 * time.Second
	keepaliveTimeout     = 10 * time.Second
	keepaliveMaxFailures = 2
)

// keepaliveProbe 发一次 keepalive 探测；错误即本次探测失败。测试替换
// 它模拟半开连接（TCP 还在但写不进/收不到回应），不依赖真实网络故障。
var keepaliveProbe = func(c *ssh.Client) error {
	_, _, err := c.SendRequest("keepalive@openssh.com", true, nil)
	return err
}

// keepaliveConfig 是一条连接生效的探测参数（Dial 时从包级变量快照）。
type keepaliveConfig struct {
	interval    time.Duration
	timeout     time.Duration
	maxFailures int
	probe       func(*ssh.Client) error
}

// SSH 是 fsx.FS 的 SSH/SFTP 实现。连接建立一次，随持有方生命周期存活；
// Close 由持有方负责。hostKey 是握手时服务器出示的公钥（known_hosts
// 更新流程要用它落盘）。连接失活经 Done() 上报：对端断开由 ssh.Conn.Wait
// 返回触发，TCP 半开由 keepalive 判死后主动 Close 触发。
type SSH struct {
	remote  Remote
	client  *ssh.Client
	sftp    *sftp.Client
	hostKey ssh.PublicKey
	// execSem 限制同时在途的 exec 会话数（见 maxSSHExecSessions）；测试
	// 手构的 SSH（只测注册表）为 nil 时不限流。
	execSem chan struct{}
	// done 在连接关闭（对端断开或 Close）时关闭，唯一关闭者是 Dial 里
	// 的 Wait goroutine。nil（测试手构的零值 SSH）= 无信号。
	done chan struct{}
	// keepalive 是本连接的探测参数快照（Dial 时取包级变量）。
	keepalive keepaliveConfig
}

// Done 返回连接关闭信号：channel 关闭即连接已失活，后续调用全部失败。
// nil（测试手构的零值 SSH）视为永不关闭。
func (s *SSH) Done() <-chan struct{} {
	if s == nil || s.done == nil {
		return nil
	}
	return s.done
}

// startKeepalive 周期探测连接活性；连续 keepaliveMaxFailures 次失败判死，
// 主动 Close 让 Done() 触发。连接正常关闭后 goroutine 随 done 退出。
func (s *SSH) startKeepalive() {
	cfg := s.keepalive
	if cfg.interval <= 0 || cfg.probe == nil {
		return
	}
	go func() {
		ticker := time.NewTicker(cfg.interval)
		defer ticker.Stop()
		failures := 0
		for {
			select {
			case <-s.done:
				return
			case <-ticker.C:
			}
			ok := make(chan error, 1)
			go func() { ok <- cfg.probe(s.client) }()
			select {
			case err := <-ok:
				if err == nil {
					failures = 0
					continue
				}
				failures++
			case <-time.After(cfg.timeout):
				failures++
			}
			if failures >= cfg.maxFailures {
				_ = s.client.Close()
				return
			}
		}
	}()
}

// HostKey 返回握手时服务器出示的公钥。
func (s *SSH) HostKey() ssh.PublicKey { return s.hostKey }

// sshDir 返回默认私钥所在目录；测试替换指向夹具目录。
var sshDir = defaultSSHDir

func defaultSSHDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".ssh")
}

// defaultKeyFiles 默认尝试的私钥名，按优先级；named pipe/agent 不在此列
// （Windows agent 需额外依赖，显式边界）。
var defaultKeyFiles = []string{"id_ed25519", "id_ecdsa", "id_rsa"}

// authMethods 组装认证：密码（可空）+ 默认密钥逐个解析。两个来源都为空
// 或密钥全部解析失败时返回带原因的错误——加密私钥的口令输入是显式边界。
func authMethods(password string) ([]ssh.AuthMethod, error) {
	var ms []ssh.AuthMethod
	if password != "" {
		ms = append(ms, ssh.Password(password))
	}
	dir := sshDir()
	if dir != "" {
		var keys []ssh.Signer
		var keyErr error
		for _, name := range defaultKeyFiles {
			data, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil {
				continue
			}
			signer, err := ssh.ParsePrivateKey(data)
			if err != nil {
				var ppe *ssh.PassphraseMissingError
				if errors.As(err, &ppe) {
					keyErr = errors.New("默认私钥已加密，需要口令（暂不支持），可改用密码连接")
				} else if keyErr == nil {
					keyErr = err
				}
				continue
			}
			keys = append(keys, signer)
		}
		if len(keys) > 0 {
			ms = append(ms, ssh.PublicKeys(keys...))
		} else if len(ms) == 0 && keyErr != nil {
			return nil, keyErr
		}
	}
	if len(ms) == 0 {
		return nil, errors.New("没有可用认证：密码为空且默认密钥不存在")
	}
	return ms, nil
}

// DefaultKnownHostsPath 是用户默认 known_hosts 路径；连接模态把校验与
// 确认后的更新钉在同一个文件上。导出为变量供测试替换。
var DefaultKnownHostsPath = func() string {
	if dir := sshDir(); dir != "" {
		return filepath.Join(dir, "known_hosts")
	}
	return ""
}

// Dial 建立 SSH 连接并起 SFTP 子系统。password 为空走默认密钥；trust 为
// true 跳过主机密钥校验——只用于用户看过指纹并显式确认后（未知主机
// 信任 / 记录不符后更新），不静默扩大信任。knownHosts 为空用默认文件。
func Dial(remote *Remote, password string, trust bool, knownHosts string) (*SSH, error) {
	if remote == nil || remote.Host == "" || remote.User == "" {
		return nil, errors.New("远程连接需要主机与用户名")
	}
	if knownHosts == "" {
		knownHosts = DefaultKnownHostsPath()
	}
	auths, err := authMethods(password)
	if err != nil {
		return nil, err
	}
	var presented ssh.PublicKey
	hk, err := hostKeyCallback(trust, knownHosts, &presented)
	if err != nil {
		return nil, err
	}
	cfg := &ssh.ClientConfig{
		User:            remote.User,
		Auth:            auths,
		HostKeyCallback: hk,
	}
	conn, err := net.DialTimeout("tcp", remote.addr(), sshDialTimeout)
	if err != nil {
		return nil, fmt.Errorf("连接 %s 失败: %w", remote.addr(), err)
	}
	// 绝对截止时间盖住握手（版本交换/kex/认证）与 SFTP 初始化：
	// ClientConfig.Timeout 只管 TCP 拨号，服务器接受连接但不响应时
	// 握手会无界等待。就绪后解除截止，长驻连接不受连接期超时影响。
	if derr := conn.SetDeadline(time.Now().Add(sshDialTimeout)); derr != nil {
		conn.Close()
		return nil, fmt.Errorf("连接 %s 失败: %w", remote.addr(), derr)
	}
	c, chans, reqs, err := ssh.NewClientConn(conn, remote.addr(), cfg)
	if err != nil {
		conn.Close()
		return nil, err
	}
	client := ssh.NewClient(c, chans, reqs)
	s, err := sftp.NewClient(client)
	if err != nil {
		client.Close()
		return nil, fmt.Errorf("SFTP 子系统不可用: %w", err)
	}
	conn.SetDeadline(time.Time{})
	sc := &SSH{
		remote:  *remote,
		client:  client,
		sftp:    s,
		hostKey: presented,
		execSem: make(chan struct{}, maxSSHExecSessions),
		done:    make(chan struct{}),
		keepalive: keepaliveConfig{
			interval:    keepaliveInterval,
			timeout:     keepaliveTimeout,
			maxFailures: keepaliveMaxFailures,
			probe:       keepaliveProbe,
		},
	}
	// done 的唯一关闭者是 Wait goroutine：对端断开、keepalive 判死与持有
	// 方 Close 都只是关 client，Wait 随之返回——done 只落一次，无并发竞争。
	go func() {
		_ = client.Wait()
		close(sc.done)
	}()
	sc.startKeepalive()
	return sc, nil
}

// hostKeyCallback 组装主机密钥校验。knownhosts 不在 KeyError 里带对端
// 公钥，指纹与密钥本体要在回调里自行捕获（presented）；known_hosts 文件
// 缺失按「全部未知」处理（读不了 ≠ 信任一切）。
func hostKeyCallback(trust bool, knownHosts string, presented *ssh.PublicKey) (ssh.HostKeyCallback, error) {
	if trust {
		return func(_ string, _ net.Addr, key ssh.PublicKey) error {
			*presented = key
			return nil
		}, nil
	}
	if _, err := os.Stat(knownHosts); err != nil {
		return func(_ string, _ net.Addr, key ssh.PublicKey) error {
			*presented = key
			return &UnknownHostError{Fingerprint: ssh.FingerprintSHA256(key)}
		}, nil
	}
	delegate, err := knownhosts.New(knownHosts)
	if err != nil {
		return nil, fmt.Errorf("known_hosts 解析失败: %w", err)
	}
	return func(host string, remote net.Addr, key ssh.PublicKey) error {
		*presented = key
		err := delegate(host, remote, key)
		var ke *knownhosts.KeyError
		if errors.As(err, &ke) {
			if len(ke.Want) == 0 {
				return &UnknownHostError{Fingerprint: ssh.FingerprintSHA256(key)}
			}
			// 记录可能有多把（不同算法），指纹展示取第一把
			return &HostKeyMismatchError{
				Recorded:    ssh.FingerprintSHA256(ke.Want[0].Key),
				Fingerprint: ssh.FingerprintSHA256(key),
				Key:         key,
			}
		}
		return err
	}, nil
}

// IsConnLost 报告错误是否表示连接已不可恢复地失活。SFTP 的 connection lost
// 是终态（pkg/sftp 在首次失败时把连接标记为关闭，后续调用全部失败），
// 应用层据此立即按断线处理、不必等 keepalive 判死；裸 EOF/exec 错误可能
// 只属于单条会话，不在此列。
func IsConnLost(err error) bool {
	return errors.Is(err, sftp.ErrSSHFxConnectionLost)
}

// Close 关闭 SSH 连接与 SFTP 会话。顺序必须先断 SSH 再收 sftp：
// pkg/sftp 的会话关闭要等对端 EOF（它的 recv 循环才退出），先关 sftp
// 会在 TCP 还活着时永远等不到。幂等且对已断开的连接返回 nil：断链后
// keepalive 判死先关 client、持有方随后 Close 是收尾而非失败。
func (s *SSH) Close() error {
	err := s.client.Close()
	if serr := s.sftp.Close(); err == nil {
		err = serr
	}
	if err != nil && (errors.Is(err, io.EOF) || errors.Is(err, sftp.ErrSSHFxConnectionLost) ||
		errors.Is(err, net.ErrClosed)) {
		return nil
	}
	return err
}

// Roots 远程只有 POSIX 根。
func (s *SSH) Roots() []string { return []string{"/"} }

// Home 是远程登录目录（SFTP 实时解析 "."，不缓存）。
func (s *SSH) Home() string {
	wd, err := s.sftp.Getwd()
	if err != nil {
		return ""
	}
	return wd
}

// ReadDir 读一层条目，symlink 类型位如实带上（与 Local 同语义）。
func (s *SSH) ReadDir(dir string) ([]Entry, error) {
	fis, err := s.sftp.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	out := make([]Entry, 0, len(fis))
	for _, fi := range fis {
		out = append(out, Entry{
			Name:    fi.Name(),
			IsDir:   fi.IsDir(),
			Symlink: fi.Mode()&os.ModeSymlink != 0,
		})
	}
	return out, nil
}

// ReadFile 读整个文件。不走 io/fs.ReadFile：fs 语义要求相对路径，
// 会拒绝绝对路径。
func (s *SSH) ReadFile(path string) ([]byte, error) {
	f, err := s.sftp.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}

// Stat 读文件元信息（sftp 客户端原生返回 os.FileInfo）。
func (s *SSH) Stat(path string) (os.FileInfo, error) { return s.sftp.Stat(path) }

// WriteFile 覆盖写文件（逐 hunk 还原的远程落盘通道）。
func (s *SSH) WriteFile(path string, data []byte) error {
	f, err := s.sftp.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(data)
	return err
}

// Remove 删文件；不存在视为已删（pkg/sftp 把 NoSuchFile 规范化为
// os.ErrNotExist，与本地 os.Remove 口径一致）。
func (s *SSH) Remove(path string) error {
	err := s.sftp.Remove(path)
	if err != nil && errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// remoteExecTimeout 是远程命令执行的超时：与本地 git Run 同量级。
// 变量供超时兜底的测试注入。
var remoteExecTimeout = 2 * time.Minute

// Output 在远程经用户 shell 执行一条命令（先 cd 到 dir），stdout/stderr
// 分离返回。非零退出、超时与 ctx 取消都返回错误，错误信息带 stderr 前
// 3 段——与本地 git.Run 的错误口径一致，上层解析不区分两端。ctx 取消
// 时关闭 session channel：客户端立即放弃等待（真实 sshd 会随之终止
// 远端子进程），远程搜索改写查询的取消语义由这条路承接。客户端产物是
// 受限形状（cd 'dir' && env 'K=V'… 'cmd' 'arg'…，全部单引号），真实
// shell 与测试夹具按同一规则解包。
func (s *SSH) Output(ctx context.Context, dir string, env []string, name string, args ...string) (stdout, stderr string, err error) {
	if s.execSem != nil {
		select {
		case s.execSem <- struct{}{}:
			defer func() { <-s.execSem }()
		case <-ctx.Done():
			return "", "", wrapRemoteErr(name, args, ctx.Err(), "")
		}
	}
	session, err := s.client.NewSession()
	if err != nil {
		return "", "", err
	}
	defer session.Close()
	var out, errBuf bytes.Buffer
	session.Stdout = &out
	session.Stderr = &errBuf
	done := make(chan error, 1)
	if err := session.Start(remoteCommand(dir, env, name, args)); err != nil {
		return "", "", err
	}
	go func() { done <- session.Wait() }()
	select {
	case err = <-done:
	case <-ctx.Done():
		// close 的是 channel 不是 ssh client：其他 session 与 SFTP 不受影响
		session.Close()
		// Wait 在 stdout/stderr 两个泵 goroutine 结束后才返回；不等它就
		// 读缓冲，泵还在写入就与 out.String() 竞态（-race 实抓）
		<-done
		// ctx.Err() 不是 ExitError，reason 即 ctx 错误文本，与本地
		// RunContext 取消/超时的 reason 同口径
		return out.String(), errBuf.String(), wrapRemoteErr(name, args, ctx.Err(), "")
	case <-time.After(remoteExecTimeout):
		session.Close()
		<-done // 同上：泵结束才读缓冲
		return out.String(), errBuf.String(), errors.New("远程命令超时")
	}
	if err == nil {
		return out.String(), errBuf.String(), nil
	}
	return out.String(), errBuf.String(), wrapRemoteErr(name, args, err, errBuf.String())
}

// remoteExitError 表示远程命令已启动并以非零状态退出。连接、协议、超时
// 等执行失败不属于此类型——上层据此区分「命令给出的结论」与「没执行成功」。
type remoteExitError struct {
	msg  string
	code int
}

func (e *remoteExitError) Error() string { return e.msg }

// ExitCode 与本地 *exec.ExitError 的方法同名，调用方按同一接口识别。
func (e *remoteExitError) ExitCode() int { return e.code }

// ExitStatus 返回错误是否由远程命令非零退出产生及其退出码；ok=false
// 表示连接/执行失败（上层不能把它当成「对象不存在」）。
func ExitStatus(err error) (int, bool) {
	var e *remoteExitError
	if errors.As(err, &e) {
		return e.code, true
	}
	return 0, false
}

// wrapRemoteErr 把非零退出包成本地 Run 同款错误（含 stderr 前 3 段）。
// runRemote 经 -c 对注入的两个配置不进错误头——本地 Run 的同类注入在
// args 之外（cmd 参数层），错误头只含真实 git 参数，两端同一口径。
func wrapRemoteErr(name string, args []string, err error, stderr string) error {
	for len(args) >= 2 && args[0] == "-c" {
		args = args[2:]
	}
	head := append([]string{name}, args...)
	if len(head) > 4 {
		head = head[:4]
	}
	reason := strings.TrimSpace(stderr)
	var ee *ssh.ExitError
	isExit := errors.As(err, &ee)
	if reason == "" {
		if isExit {
			reason = fmt.Sprintf("exit status %d", ee.ExitStatus())
		} else {
			reason = err.Error()
		}
	}
	msg := fmt.Sprintf("%s %s — %s", name, strings.Join(head[1:], " "), reason)
	if isExit {
		return &remoteExitError{msg: msg, code: ee.ExitStatus()}
	}
	return errors.New(msg)
}

// remoteCommand 组装远程 shell 命令串：全部令牌单引号（shQuote），
// 形状受限以便夹具与真实 shell 同一解包。
func remoteCommand(dir string, env []string, name string, args []string) string {
	if dir != "" {
		dir = "cd " + shQuote(dir) + " && "
	}
	parts := make([]string, 0, len(env)+len(args)+2)
	for _, kv := range env {
		parts = append(parts, shQuote(kv))
	}
	if len(env) > 0 {
		parts = append([]string{"env"}, parts...)
	}
	parts = append(parts, shQuote(name))
	for _, a := range args {
		parts = append(parts, shQuote(a))
	}
	return dir + strings.Join(parts, " ")
}

// shQuote 是 POSIX sh 单引号包裹：内嵌单引号写成 '\”（终止引号、
// 转义引号、续接）。
func shQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// 连接注册表：git 层只拿到路径字符串，连接由应用层注册到这里按目标
// 查找。同目标多 tab 各持连接（后注册的生效），按指针注销——只摘除
// 自己那条，不影响后来者。
var remoteMu sync.Mutex
var remoteConns []*SSH

// RegisterRemote 注册一条远程连接。
func RegisterRemote(c *SSH) {
	if c == nil {
		return
	}
	remoteMu.Lock()
	defer remoteMu.Unlock()
	remoteConns = append(remoteConns, c)
}

// UnregisterRemote 按连接指针注销。
func UnregisterRemote(c *SSH) {
	if c == nil {
		return
	}
	remoteMu.Lock()
	defer remoteMu.Unlock()
	for i, e := range remoteConns {
		if e == c {
			remoteConns = append(remoteConns[:i], remoteConns[i+1:]...)
			return
		}
	}
}

// RemoteConn 返回目标的生效连接（最后注册的）；未注册返回 nil。
func RemoteConn(r *Remote) *SSH {
	if r == nil {
		return nil
	}
	remoteMu.Lock()
	defer remoteMu.Unlock()
	for i := len(remoteConns) - 1; i >= 0; i-- {
		if remoteConns[i].remote == *r {
			return remoteConns[i]
		}
	}
	return nil
}
