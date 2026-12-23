package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"zhimareview/internal/git"

	"github.com/egoist/mygo"
	"zhimareview/internal/applog"
	"zhimareview/internal/fsx"
	"zhimareview/internal/store"
)

// appLog 是全局日志管理器；nil（headless 测试未初始化）时所有日志调用
// 走丢弃 logger，不污染测试环境也不触碰真实日志目录。
var appLog *applog.Manager

// logMu 保护 appLog 指针的读写：设置里重新初始化/替换 manager 可能与
// 后台 goroutine 的日志调用并发（manager 自身并发安全，只锁指针交换）。
var logMu sync.RWMutex

func logManager() *applog.Manager {
	logMu.RLock()
	defer logMu.RUnlock()
	return appLog
}

func setLogManager(m *applog.Manager) *applog.Manager {
	logMu.Lock()
	defer logMu.Unlock()
	old := appLog
	appLog = m
	return old
}

// appStartedAt 是本次进程启动时间（app_quit 的 duration_ms 用）。
var appStartedAt time.Time

var discardLogger = slog.New(slog.NewJSONHandler(io.Discard, nil))

func logger() *slog.Logger {
	if m := logManager(); m != nil {
		return m.Logger()
	}
	return discardLogger
}

// initAppLogging 在指定目录按配置初始化全局 logger（生产走 setupAppLogging）。
// 已启用时先实际打开文件校验可写，失败返回错误由调用方降级（不阻塞启动）。
func initAppLogging(dir string, prefs store.LoggingPrefs) (*applog.Manager, error) {
	if dir == "" {
		return nil, errors.New("日志目录不可用")
	}
	m, err := applog.New(applog.Options{
		Dir:        dir,
		MaxSize:    applog.DefaultMaxSize,
		MaxBackups: applog.DefaultMaxBackups,
		MaxAge:     applog.DefaultMaxAge,
		Compress:   true,
	})
	if err != nil {
		return nil, err
	}
	m.SetLevel(applog.ParseLevel(prefs.Level))
	if prefs.IsEnabled() {
		if err := m.SetEnabled(true); err != nil {
			_ = m.Close()
			return nil, err
		}
	}
	return m, nil
}

// installAppLogging 安装全局 logger（旧 manager 先关闭）。
func installAppLogging(dir string, prefs store.LoggingPrefs) error {
	m, err := initAppLogging(dir, prefs)
	if err != nil {
		return err
	}
	if old := setLogManager(m); old != nil {
		_ = old.Close()
	}
	return nil
}

// setupAppLogging 是生产启动入口：日志目录取 MyGo PathLogs（与 crash.log
// 同目录），安装 logger、收紧崩溃输出权限并记 app_start。失败只影响日志
// 能力，不阻塞开窗。
func setupAppLogging(a *application) {
	appStartedAt = time.Now()
	dir, err := mygo.App.Path(mygo.PathLogs)
	if err != nil || dir == "" {
		return
	}
	if a != nil {
		a.logDir = dir
	}
	if err := installAppLogging(dir, appLoggingPrefs(a)); err != nil {
		return
	}
	_ = setupCrashOutput(dir)
	logAppStart(a)
}

// setupCrashOutput 把崩溃输出覆盖为 <dir>/crash.log：0600 权限、>1 MB 启动
// 时截断，调用 debug.SetCrashOutput 后立即关闭本地句柄（框架已 dup）。
func setupCrashOutput(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	_ = os.Chmod(dir, 0o700)
	path := filepath.Join(dir, applog.CrashFileName)
	if fi, err := os.Stat(path); err == nil && fi.Size() > 1<<20 {
		if err := os.Truncate(path, 0); err != nil {
			return err
		}
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		return err
	}
	err = debug.SetCrashOutput(f, debug.CrashOptions{})
	f.Close()
	return err
}

// appVersionInfo 汇总版本信息（诊断摘要/启动日志共用）：Main.Version 优先，
// 缺省 dev；MyGo 版本取构建依赖。
func appVersionInfo() (version, goVersion, mygoVersion string) {
	version, goVersion, mygoVersion = "dev", runtime.Version(), ""
	if bi, ok := debug.ReadBuildInfo(); ok && bi != nil {
		if v := strings.TrimSpace(bi.Main.Version); v != "" && v != "(devel)" {
			version = v
		}
		if v := strings.TrimSpace(bi.GoVersion); v != "" {
			goVersion = v
		}
		for _, dep := range bi.Deps {
			if dep.Path == "github.com/egoist/mygo" && dep.Version != "" {
				mygoVersion = dep.Version
				break
			}
		}
	}
	return version, goVersion, mygoVersion
}

func logAppStart(a *application) {
	version, goVer, mygoVer := appVersionInfo()
	m := logManager()
	attrs := []any{
		"version", version, "go", goVer, "mygo", mygoVer,
		"os", runtime.GOOS, "arch", runtime.GOARCH, "pid", os.Getpid(),
	}
	if m != nil {
		attrs = append(attrs, "log_level", applog.LevelName(m.Level()), "logging_enabled", m.Enabled())
	}
	logInfo("app", "app_start", "应用启动", attrs...)
}

func logAppQuit(started time.Time) {
	dur := int64(0)
	if !started.IsZero() {
		dur = time.Since(started).Milliseconds()
	}
	logInfo("app", "app_quit", "应用退出", "duration_ms", dur)
	if m := logManager(); m != nil {
		_ = m.Close()
	}
}

// logAt 是结构化日志唯一写入口：component/event 与业务属性一起进 JSON；
// debug 以下或未初始化由 slog/丢弃 logger 过滤。
func logAt(level slog.Level, component, event, msg string, attrs ...any) {
	lg := logger()
	if lg == nil || !lg.Enabled(context.Background(), level) {
		return
	}
	args := make([]any, 0, len(attrs)+4)
	args = append(args, "component", component, "event", event)
	args = append(args, attrs...)
	lg.Log(context.Background(), level, msg, args...)
}

func logDebug(component, event, msg string, attrs ...any) {
	logAt(slog.LevelDebug, component, event, msg, attrs...)
}

func logInfo(component, event, msg string, attrs ...any) {
	logAt(slog.LevelInfo, component, event, msg, attrs...)
}

func logWarn(component, event, msg string, attrs ...any) {
	logAt(slog.LevelWarn, component, event, msg, attrs...)
}

func logError(component, event, msg string, attrs ...any) {
	logAt(slog.LevelError, component, event, msg, attrs...)
}

// hostID 把远程主机假名化成 8 位短哈希（不记用户名与原 host）。
func hostID(r *fsx.Remote) string {
	if r == nil {
		return ""
	}
	return applog.HashID(strings.ToLower(r.Host))
}

// redactForLog 对错误摘要做兜底脱敏后再进日志。优先不把原文传进来；这里是
// 第二道防线（home → ~、URL authority/user@host 抹掉、截断 512）。
func redactForLog(s string) string {
	home, _ := os.UserHomeDir()
	return applog.RedactText(s, home)
}

// logRepoFailures 把一轮采集/扫描里的仓库读取失败接入失败状态机：
// 首次/冷却记 scan.repo_fail，消失的失败 key 记 scan.repo_recover。
func (ws *workspace) logRepoFailures(failed map[string]error) {
	now := map[string]bool{}
	for repoPath, err := range failed {
		id := applog.HashID(repoPath)
		key := "scan:repo:" + id
		now[key] = true
		noteFailure("scan", key, "scan.repo_fail", errKind(err), "repo_id", id)
	}
	for key := range ws.repoFailKeys {
		if !now[key] {
			recoverFailure("scan", key, "scan.repo_recover", "repo_id", strings.TrimPrefix(key, "scan:repo:"))
		}
	}
	if len(now) == 0 {
		ws.repoFailKeys = nil
	} else {
		ws.repoFailKeys = now
	}
}

// logConnectFailure 把一次远程建连失败按类型记 Warn/Error：主机密钥类事件
// 单列，其余记 remote.connect.fail；不写原始错误串（可能夹带 IP/user@host）。
func logConnectFailure(remote *fsx.Remote, err error, attrs ...any) {
	base := []any{"host_id", hostID(remote), "port", remote.Port}
	base = append(base, attrs...)
	var uhe *fsx.UnknownHostError
	if errors.As(err, &uhe) {
		logWarn("transport", "remote.hostkey.unknown", "远程主机密钥未知", append(base, "err_kind", "host_unknown")...)
		return
	}
	var hme *fsx.HostKeyMismatchError
	if errors.As(err, &hme) {
		logWarn("transport", "remote.hostkey.mismatch", "远程主机密钥记录不符", append(base, "err_kind", "hostkey_mismatch")...)
		return
	}
	logError("transport", "remote.connect.fail", "远程连接失败", append(base, "err_kind", errKind(err))...)
}

// errKind 把错误归到稳定分类码（只记分类码与脱敏摘要，不落原始错误全文）。
func errKind(err error) string {
	if err == nil {
		return ""
	}
	var uhe *fsx.UnknownHostError
	if errors.As(err, &uhe) {
		return "host_unknown"
	}
	var hme *fsx.HostKeyMismatchError
	if errors.As(err, &hme) {
		return "hostkey_mismatch"
	}
	if errors.Is(err, context.Canceled) {
		return "canceled"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	if errors.Is(err, os.ErrNotExist) {
		return "not_found"
	}
	if errors.Is(err, git.ErrRemoteNotConnected) {
		return "not_connected"
	}
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "index.lock"):
		return "index_lock"
	case strings.Contains(msg, "administratively prohibited"), strings.Contains(msg, "open failed"), strings.Contains(msg, "session"):
		return "exec_rejected"
	case strings.Contains(msg, "unable to authenticate"), strings.Contains(msg, "authentication failed"):
		return "auth_failed"
	case strings.Contains(msg, "no such host"):
		return "dns_failed"
	case strings.Contains(msg, "connection refused"):
		return "connection_refused"
	case strings.Contains(msg, "connection lost"), msg == "eof", strings.Contains(msg, "use of closed network connection"):
		return "connection_lost"
	case strings.Contains(msg, "timeout"), strings.Contains(msg, "deadline exceeded"):
		return "timeout"
	default:
		return "command_failed"
	}
}

// failureState 是同一 key 的失败状态：首次 Warn、冷却窗口内只补记一条、
// 恢复时一条 Info 并清状态。避免 15s 轮询/扫描每轮刷同一条错误。
type failureState struct {
	fails   int
	since   time.Time
	lastLog time.Time
}

var (
	failureMu       sync.Mutex
	failureStates   = map[string]failureState{}
	failureNow      = time.Now
	failureCooldown = 5 * time.Minute
)

func resetFailureTrackerForTest() {
	failureMu.Lock()
	defer failureMu.Unlock()
	failureStates = map[string]failureState{}
	failureNow = time.Now
	failureCooldown = 5 * time.Minute
}

// noteFailure 记录一次持续失败：首次记 Warn(attempt=1)；冷却窗口内抑制；
// 超过冷却再记一条 Warn(fail_count/attempt)。只写日志不返回状态。
func noteFailure(component, key, event, kind string, attrs ...any) {
	now := failureNow()
	failureMu.Lock()
	st, exists := failureStates[key]
	if !exists {
		failureStates[key] = failureState{fails: 1, since: now, lastLog: now}
		failureMu.Unlock()
		all := append([]any{"err_kind", kind, "attempt", 1}, attrs...)
		logWarn(component, event, "操作持续失败", all...)
		return
	}
	st.fails++
	if now.Sub(st.lastLog) < failureCooldown {
		failureStates[key] = st
		failureMu.Unlock()
		return
	}
	st.lastLog = now
	failureStates[key] = st
	failureMu.Unlock()
	all := append([]any{"err_kind", kind, "attempt", st.fails, "fail_count", st.fails}, attrs...)
	logWarn(component, event, "操作持续失败", all...)
}

// recoverFailure 标记 key 从失败恢复：曾经失败过才记 Info（累计次数与持续
// 时长），未失败过无 no-op。
func recoverFailure(component, key, event string, attrs ...any) {
	now := failureNow()
	failureMu.Lock()
	st, exists := failureStates[key]
	if exists {
		delete(failureStates, key)
	}
	failureMu.Unlock()
	if !exists {
		return
	}
	all := append([]any{"fail_count", st.fails, "duration_ms", now.Sub(st.since).Milliseconds()}, attrs...)
	logInfo(component, event, "操作已恢复", all...)
}

// appSettingsLogging 返回应用级配置；headless 测试可能 a.cfg 为零值，
// 此时 Logging 缺省按默认（开启/info）处理。
func appLoggingPrefs(a *application) store.LoggingPrefs {
	if a == nil {
		return store.LoggingPrefs{Level: store.LogLevelInfo}
	}
	return a.cfg.Logging
}

// ensureAppLogger 在需要动态开启日志但初始化曾失败时重试创建 manager。
func ensureAppLogger(a *application) error {
	if logManager() != nil {
		return nil
	}
	if a == nil || a.logDir == "" {
		return errors.New("日志目录不可用")
	}
	m, err := initAppLogging(a.logDir, appLoggingPrefs(a))
	if err != nil {
		return err
	}
	// initAppLogging 已按配置启用；这里仅替换全局实例
	if old := setLogManager(m); old != nil {
		_ = old.Close()
	}
	return nil
}

// appLogSummary 是诊断摘要/错误复制共用的环境行。
func appLogSummary(a *application) string {
	version, goVer, mygoVer := appVersionInfo()
	runID, logDir, logLevel, loggingOn, writeFails := "", "", store.LogLevelInfo, false, uint64(0)
	desc := "未初始化"
	if m := logManager(); m != nil {
		runID = m.RunID()
		logDir = m.Dir()
		logLevel = applog.LevelName(m.Level())
		loggingOn = m.Enabled()
		writeFails = m.WriteFailures()
		desc = "已初始化"
	} else if a != nil && a.logDir != "" {
		logDir = a.logDir
	}
	if a != nil {
		if p := appLoggingPrefs(a); p.Level != "" {
			logLevel = p.Level
		}
	}
	return fmt.Sprintf("版本: %s\nGo: %s\nMyGo: %s\nOS/Arch: %s/%s\n运行 ID: %s\n日志状态: %s（记录开启: %v，级别: %s，写失败: %d）\n日志目录: %s",
		version, goVer, mygoVer, runtime.GOOS, runtime.GOARCH, runID, desc, loggingOn, logLevel, writeFails, logDir)
}
