package applog

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// FileName 是当前普通日志文件名，位于应用日志目录。
	FileName = "zhimareview.log"
	// CrashFileName 是 MyGo/本应用共用的崩溃日志文件名。
	CrashFileName = "crash.log"

	LevelDebug = "debug"
	LevelInfo  = "info"
	LevelWarn  = "warn"
	LevelError = "error"
)

// Options 是日志管理器初始化参数；零值轮转字段落默认（5 MB/5 份/14 天）。
type Options struct {
	Dir        string
	MaxSize    int64
	MaxBackups int
	MaxAge     time.Duration
	Compress   bool
	Now        func() time.Time
}

// Manager 管理一条应用日志管线：JSON Lines 输出、动态级别/开关、run_id、
// 写失败计数与自写轮转文件。所有方法并发安全。
type Manager struct {
	mu       sync.Mutex
	dir      string
	logPath  string
	runID    string
	levelVar *slog.LevelVar
	enabled  atomic.Bool
	failures atomic.Uint64
	file     *RotatingFile
	logger   *slog.Logger
}

// managerWriter 是 slog handler 的输出端：关闭时不写、写失败只计数并
// 吞掉错误（日志故障不得影响主流程，也不能递归写日志）。
type managerWriter struct{ m *Manager }

func (w *managerWriter) Write(p []byte) (int, error) {
	if !w.m.enabled.Load() {
		return len(p), nil
	}
	if _, err := w.m.file.Write(p); err != nil {
		w.m.failures.Add(1)
	}
	return len(p), nil
}

// New 初始化日志管理器（不打开文件也不启用，需调用 SetEnabled/SetLevel）。
// 目录权限收紧为 0700；失败返回错误，由调用方降级为丢弃 logger。
func New(o Options) (*Manager, error) {
	if strings.TrimSpace(o.Dir) == "" {
		return nil, errors.New("日志目录不能为空")
	}
	if err := os.MkdirAll(o.Dir, 0o700); err != nil {
		return nil, err
	}
	_ = os.Chmod(o.Dir, 0o700)
	logPath := filepath.Join(o.Dir, FileName)
	rf, err := NewRotatingFile(RotateOptions{
		Filename:   logPath,
		MaxSize:    o.MaxSize,
		MaxBackups: o.MaxBackups,
		MaxAge:     o.MaxAge,
		Compress:   o.Compress,
		Now:        o.Now,
	})
	if err != nil {
		return nil, err
	}
	m := &Manager{
		dir:      o.Dir,
		logPath:  logPath,
		runID:    RandomID(),
		levelVar: new(slog.LevelVar),
		file:     rf,
	}
	m.levelVar.Set(slog.LevelInfo)
	m.logger = slog.New(slog.NewJSONHandler(&managerWriter{m: m}, &slog.HandlerOptions{Level: m.levelVar})).With("run_id", m.runID)
	return m, nil
}

// Logger 返回带 run_id 的 logger；动态级别与开关即时生效。
func (m *Manager) Logger() *slog.Logger {
	if m == nil {
		return nil
	}
	return m.logger
}

// Dir 返回日志目录；LogPath 返回当前日志文件完整路径；RunID 返回本次运行 ID。
func (m *Manager) Dir() string {
	if m == nil {
		return ""
	}
	return m.dir
}

func (m *Manager) LogPath() string {
	if m == nil {
		return ""
	}
	return m.logPath
}

func (m *Manager) RunID() string {
	if m == nil {
		return ""
	}
	return m.runID
}

// SetLevel 动态调整级别（LevelVar 并发安全）。
func (m *Manager) SetLevel(level slog.Level) {
	if m == nil {
		return
	}
	m.levelVar.Set(level)
}

// Level 返回当前级别。
func (m *Manager) Level() slog.Level {
	if m == nil {
		return slog.LevelInfo
	}
	return m.levelVar.Level()
}

// Enabled 报告当前是否写入。
func (m *Manager) Enabled() bool { return m != nil && m.enabled.Load() }

// WriteFailures 返回被隔离的写失败次数。
func (m *Manager) WriteFailures() uint64 {
	if m == nil {
		return 0
	}
	return m.failures.Load()
}

// SetEnabled 打开/关闭日志写入。开启时先实际打开文件校验可写（失败返回
// 错误且保持关闭），关闭时关闭句柄，后续写入直接丢弃。
func (m *Manager) SetEnabled(on bool) error {
	if m == nil {
		return errors.New("日志未初始化")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if on {
		if err := m.file.EnsureOpen(); err != nil {
			return err
		}
		m.enabled.Store(true)
		return nil
	}
	m.enabled.Store(false)
	return m.file.Close()
}

// Close 关闭文件句柄并停止写入；之后的日志调用安全丢弃。
func (m *Manager) Close() error {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.enabled.Store(false)
	return m.file.Close()
}

// ParseLevel 把配置/环境变量里的级别名解析成 slog.Level；空或非法值落 Info。
func ParseLevel(name string) slog.Level {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case LevelDebug:
		return slog.LevelDebug
	case LevelWarn, "warning":
		return slog.LevelWarn
	case LevelError:
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

// LevelName 返回级别名的稳定小写形态（debug/info/warn/error）。
func LevelName(level slog.Level) string {
	switch {
	case level <= slog.LevelDebug:
		return LevelDebug
	case level < slog.LevelWarn:
		return LevelInfo
	case level < slog.LevelError:
		return LevelWarn
	default:
		return LevelError
	}
}

// RandomID 生成 8 位十六进制随机 ID（err_id/op_id；crypto/rand 无用户信息）。
func RandomID() string {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return Truncate(HashID(time.Now().String()), 8)
	}
	return hex.EncodeToString(b[:])
}

// HashID 把路径/主机/仓库等准敏感标识假名化成稳定 8 位十六进制短哈希；
// 假名化不是匿名化（可被穷举），但避免原文直接落入日志。
func HashID(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:4])
}

// Truncate 按 rune 截断到 max 字符以内（超长加省略号）。
func Truncate(s string, max int) string {
	if max <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	if max == 1 {
		return "…"
	}
	return string(r[:max-1]) + "…"
}

var (
	urlWithAuthority = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.\-]*://)[^\s"'<>]+`)
	userHostPair     = regexp.MustCompile(`\b[A-Za-z0-9._-]+@[A-Za-z0-9.-]+\b`)
	secretValue      = regexp.MustCompile(`(?i)\b(password|passwd|pass|token|secret|authorization)\s*[:=]\s*[^\s,;]+`)
)

// RedactText 对要进日志的错误摘要做兜底脱敏：home 目录替换为 ~、URL
// 整段 authority 替换为 ***、user@host 成对替换、password/token 等键值
// 抹掉，再截断到 512 字符。主防线仍是调用点不传秘密。
func RedactText(s, home string) string {
	if home != "" {
		cleanHome := filepath.Clean(home)
		for _, h := range []string{home, cleanHome, filepath.ToSlash(cleanHome)} {
			if h != "" {
				s = strings.ReplaceAll(s, h, "~")
			}
		}
	}
	s = urlWithAuthority.ReplaceAllString(s, "${1}***")
	s = userHostPair.ReplaceAllString(s, "***@***")
	s = secretValue.ReplaceAllString(s, "${1}=***")
	return Truncate(s, 512)
}
