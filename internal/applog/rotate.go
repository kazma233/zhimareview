// Package applog 是应用日志基础设施：JSON Lines 输出、动态级别/开关、
// 写失败隔离，以及自写的按大小/备份数/天数/gzip 轮转 writer。不依赖
// 任何第三方日志或轮转库。
package applog

import (
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultMaxSize 是单个日志文件的大小上限（与调研推荐的 5 MB 一致）。
	DefaultMaxSize int64 = 5 << 20
	// DefaultMaxBackups 是最多保留的轮转备份数。
	DefaultMaxBackups = 5
	// DefaultMaxAge 是备份最长保留时间。
	DefaultMaxAge = 14 * 24 * time.Hour

	backupStampLayout = "2006-01-02T15-04-05.000"
)

// RotateOptions 是 RotatingFile 的配置；零值字段由 NewRotatingFile 落默认。
type RotateOptions struct {
	// Filename 是当前日志文件路径（如 <logs>/zhimareview.log）。
	Filename string
	// MaxSize 是单文件字节上限；写前发现超出即先轮转。
	MaxSize int64
	// MaxBackups 是保留的备份个数上限；<=0 不按数量清理。
	MaxBackups int
	// MaxAge 是备份保留时长；<=0 不按时间清理。
	MaxAge time.Duration
	// Compress 为 true 时轮转备份压成 .gz 并删除原备份。
	Compress bool
	// Now 可注入时钟（测试轮转时间戳与备份年龄）；nil 用 time.Now。
	Now func() time.Time
}

// RotatingFile 是自写的按大小轮转文件 writer：
//   - 每次 Write 前若当前文件已写满 MaxSize 且已有内容，先把当前文件关掉、
//     改名成带 UTC 时间戳的备份，再重开新的当前文件继续写；
//   - 备份可选 gzip 压缩，清理超过 MaxBackups 或 MaxAge 的备份；
//   - 单进程写入（应用已有单实例锁），内部互斥锁串行化 Write/Close/清理。
//
// 它实现 io.Writer 与 io.Closer，失败不隐藏：调用方（safeWriter）负责把
// 写错误隔离为计数，避免日志故障扩散到业务。
type RotatingFile struct {
	mu         sync.Mutex
	filename   string
	dir        string
	base       string
	ext        string
	maxSize    int64
	maxBackups int
	maxAge     time.Duration
	compress   bool
	now        func() time.Time
	file       *os.File
	size       int64
}

// NewRotatingFile 构造轮转 writer（不立即打开文件，首次 Write 或
// EnsureOpen 时落盘创建，避免只读模式下也产生空日志文件）。
func NewRotatingFile(o RotateOptions) (*RotatingFile, error) {
	if strings.TrimSpace(o.Filename) == "" {
		return nil, errors.New("日志文件路径不能为空")
	}
	if o.MaxSize <= 0 {
		o.MaxSize = DefaultMaxSize
	}
	if o.MaxBackups <= 0 {
		o.MaxBackups = DefaultMaxBackups
	}
	if o.MaxAge <= 0 {
		o.MaxAge = DefaultMaxAge
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	clean := filepath.Clean(o.Filename)
	return &RotatingFile{
		filename:   clean,
		dir:        filepath.Dir(clean),
		base:       strings.TrimSuffix(filepath.Base(clean), filepath.Ext(clean)),
		ext:        filepath.Ext(clean),
		maxSize:    o.MaxSize,
		maxBackups: o.MaxBackups,
		maxAge:     o.MaxAge,
		compress:   o.Compress,
		now:        o.Now,
	}, nil
}

// EnsureOpen 打开当前文件（已打开则 no-op）并刷新大小；目录权限收紧到
// 0700、文件收紧到 0600，供设置切换开启时提前暴露不可写错误。
func (r *RotatingFile) EnsureOpen() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.ensureOpenLocked()
}

func (r *RotatingFile) ensureOpenLocked() error {
	if r.file != nil {
		return nil
	}
	if err := os.MkdirAll(r.dir, 0o700); err != nil {
		return err
	}
	_ = os.Chmod(r.dir, 0o700)
	f, err := os.OpenFile(r.filename, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	_ = f.Chmod(0o600)
	size := int64(0)
	if fi, serr := f.Stat(); serr == nil {
		size = fi.Size()
	}
	r.file = f
	r.size = size
	return nil
}

// Write 写入一条日志；写前超出上限先轮转，写失败不吞错（由上层隔离）。
func (r *RotatingFile) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.ensureOpenLocked(); err != nil {
		return 0, err
	}
	if r.maxSize > 0 && r.size > 0 && r.size+int64(len(p)) > r.maxSize {
		if err := r.rotateLocked(); err != nil {
			return 0, err
		}
	}
	n, err := r.file.Write(p)
	if err != nil {
		return n, err
	}
	r.size += int64(n)
	return n, nil
}

// Close 关闭当前文件句柄；之后的 Write 会重新打开（若需重建文件）。
func (r *RotatingFile) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.file == nil {
		return nil
	}
	err := r.file.Close()
	r.file = nil
	r.size = 0
	return err
}

// rotateLocked 关当前文件 → 改名为带时间戳的备份（冲突加序号）→ 可选
// gzip 压缩 → 重开新的当前文件 → 清理超量/超龄备份。重命名在关文件之后
// 进行，Windows 打开句柄不能直接改名。
func (r *RotatingFile) rotateLocked() error {
	if r.file != nil {
		_ = r.file.Close()
		r.file = nil
		r.size = 0
	}
	stamp := r.now().UTC().Format(backupStampLayout)
	backup := filepath.Join(r.dir, r.base+"-"+stamp+r.ext)
	for i := 1; ; i++ {
		if _, err := os.Stat(backup); errors.Is(err, os.ErrNotExist) {
			break
		}
		backup = filepath.Join(r.dir, fmt.Sprintf("%s-%s-%d%s", r.base, stamp, i, r.ext))
	}
	if err := os.Rename(r.filename, backup); err != nil {
		// 改名失败尽量把当前文件重新打开，返回原错误让上层计数。
		_ = r.ensureOpenLocked()
		return err
	}
	if r.compress {
		if err := compressBackup(backup); err != nil {
			// 压缩失败保留原备份，不阻断新当前文件继续写。
			_ = os.Remove(backup + ".gz")
		}
	}
	if err := r.ensureOpenLocked(); err != nil {
		return err
	}
	r.cleanupLocked()
	return nil
}

// compressBackup 把备份压成同目录 .gz（0600），成功后删除未压缩备份。
func compressBackup(path string) error {
	in, err := os.Open(path)
	if err != nil {
		return err
	}
	gzPath := path + ".gz"
	out, err := os.OpenFile(gzPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		_ = in.Close()
		return err
	}
	zw := gzip.NewWriter(out)
	if _, err := io.Copy(zw, in); err != nil {
		_ = in.Close()
		_ = zw.Close()
		_ = out.Close()
		_ = os.Remove(gzPath)
		return err
	}
	if err := in.Close(); err != nil {
		_ = zw.Close()
		_ = out.Close()
		_ = os.Remove(gzPath)
		return err
	}
	if err := zw.Close(); err != nil {
		_ = out.Close()
		_ = os.Remove(gzPath)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(gzPath)
		return err
	}
	return os.Remove(path)
}

type backupEntry struct {
	path string
	at   time.Time
}

// cleanupLocked 清理备份：先按 MaxAge 删除超龄备份，再按 MaxBackups 从旧到新
// 删除超量备份。只触碰本 writer 命名的备份（base-时间戳[序号].ext[.gz]），
// 不删除当前文件或目录里的其它文件。
func (r *RotatingFile) cleanupLocked() {
	entries, err := os.ReadDir(r.dir)
	if err != nil {
		return
	}
	prefix := r.base + "-"
	var backups []backupEntry
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if name == filepath.Base(r.filename) || !strings.HasPrefix(name, prefix) {
			continue
		}
		rest := strings.TrimPrefix(name, prefix)
		stampPart := ""
		switch {
		case strings.HasSuffix(rest, r.ext+".gz"):
			stampPart = strings.TrimSuffix(rest, r.ext+".gz")
		case strings.HasSuffix(rest, r.ext):
			stampPart = strings.TrimSuffix(rest, r.ext)
		default:
			continue
		}
		if len(stampPart) < len(backupStampLayout) {
			continue
		}
		at, perr := time.ParseInLocation(backupStampLayout, stampPart[:len(backupStampLayout)], time.UTC)
		if perr != nil {
			continue
		}
		backups = append(backups, backupEntry{path: filepath.Join(r.dir, name), at: at})
	}
	if len(backups) == 0 {
		return
	}
	now := r.now()
	if r.maxAge > 0 {
		kept := backups[:0]
		for _, b := range backups {
			if now.Sub(b.at) > r.maxAge {
				_ = os.Remove(b.path)
				continue
			}
			kept = append(kept, b)
		}
		backups = kept
	}
	sort.Slice(backups, func(i, j int) bool {
		if backups[i].at.Equal(backups[j].at) {
			return backups[i].path < backups[j].path
		}
		return backups[i].at.Before(backups[j].at)
	})
	if r.maxBackups > 0 && len(backups) > r.maxBackups {
		for _, b := range backups[:len(backups)-r.maxBackups] {
			_ = os.Remove(b.path)
		}
	}
}
