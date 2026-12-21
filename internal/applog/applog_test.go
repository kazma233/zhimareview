package applog

import (
	"compress/gzip"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestManagerWritesJSONLinesAndLevelFilter：默认 Info 只落 Info+，一行一条
// 可解析 JSON，带 time/level/msg/run_id 与事件属性；Debug 被过滤。
func TestManagerWritesJSONLinesAndLevelFilter(t *testing.T) {
	dir := t.TempDir()
	m, err := New(Options{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.SetEnabled(true); err != nil {
		t.Fatal(err)
	}
	m.SetLevel(ParseLevel(LevelInfo))
	m.Logger().Info("hello", "component", "unit", "event", "demo.info")
	m.Logger().Debug("hidden", "component", "unit", "event", "demo.debug")
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(m.LogPath())
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 1 {
		t.Fatalf("log lines = %d (%q), want 1 info line", len(lines), data)
	}
	var ev map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &ev); err != nil {
		t.Fatalf("log line not JSON: %v\n%s", err, lines[0])
	}
	for _, k := range []string{"time", "level", "msg", "run_id", "component", "event"} {
		if _, ok := ev[k]; !ok {
			t.Errorf("missing field %q in %v", k, ev)
		}
	}
	if ev["event"] != "demo.info" || ev["component"] != "unit" || ev["msg"] != "hello" {
		t.Errorf("event = %v, want demo.info/unit/hello", ev)
	}
	if m.RunID() == "" || ev["run_id"] != m.RunID() {
		t.Errorf("run_id = %v, want %q", ev["run_id"], m.RunID())
	}
}

// TestManagerDisableStopsWrites：关闭后写不改变文件，重新开启后继续追加到
// 同一当前文件。
func TestManagerDisableStopsWrites(t *testing.T) {
	dir := t.TempDir()
	m, err := New(Options{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Close() })
	if err := m.SetEnabled(true); err != nil {
		t.Fatal(err)
	}
	m.Logger().Info("one", "component", "unit", "event", "one")
	st1, err := os.Stat(m.LogPath())
	if err != nil {
		t.Fatal(err)
	}
	if err := m.SetEnabled(false); err != nil {
		t.Fatal(err)
	}
	if m.Enabled() {
		t.Fatal("manager should report disabled")
	}
	m.Logger().Info("two", "component", "unit", "event", "two")
	st2, err := os.Stat(m.LogPath())
	if err != nil {
		t.Fatal(err)
	}
	if st2.Size() != st1.Size() {
		t.Fatalf("disabled write changed size %d -> %d", st1.Size(), st2.Size())
	}
	if err := m.SetEnabled(true); err != nil {
		t.Fatal(err)
	}
	m.Logger().Info("three", "component", "unit", "event", "three")
	st3, err := os.Stat(m.LogPath())
	if err != nil {
		t.Fatal(err)
	}
	if st3.Size() <= st2.Size() {
		t.Fatalf("re-enabled write did not append: %d -> %d", st2.Size(), st3.Size())
	}
	data, _ := os.ReadFile(m.LogPath())
	if strings.Contains(string(data), `"two"`) || !strings.Contains(string(data), `"three"`) {
		t.Errorf("log = %q, want no two and yes three", data)
	}
}

// TestManagerWriteFailureIsolated：写入失败只累加计数，不 panic、不返回
// 错误（slog 无返回），也不阻塞业务调用。
func TestManagerWriteFailureIsolated(t *testing.T) {
	dir := t.TempDir()
	m, err := New(Options{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.SetEnabled(true); err != nil {
		t.Fatal(err)
	}
	if err := m.file.Close(); err != nil {
		t.Fatal(err)
	}
	// 让底层 writer 尝试打开一个目录作为日志文件：所有平台都会失败
	m.file = &RotatingFile{
		filename:   dir,
		dir:        dir,
		base:       "bad",
		ext:        ".log",
		maxSize:    DefaultMaxSize,
		maxBackups: DefaultMaxBackups,
		maxAge:     DefaultMaxAge,
		now:        time.Now,
	}
	m.Logger().Error("must not panic", "component", "unit", "event", "fail")
	if got := m.WriteFailures(); got == 0 {
		t.Fatal("write failure counter did not increment")
	}
	// 失败后仍可安全关闭
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
}

// TestRotatingFileRotatesBySize：写入超上限先轮转；当前文件继续写且不超限；
// 备份保留旧内容。
func TestRotatingFileRotatesBySize(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	w, err := NewRotatingFile(RotateOptions{
		Filename:   filepath.Join(dir, "app.log"),
		MaxSize:    20,
		MaxBackups: 5,
		MaxAge:     time.Hour,
		Now:        func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	if _, err := w.Write([]byte("first-line\n")); err != nil {
		t.Fatal(err) // 11 bytes
	}
	now = now.Add(time.Minute)
	if _, err := w.Write([]byte("second-line\n")); err != nil {
		t.Fatal(err) // 11+12 > 20 → rotate first
	}
	// 当前文件只有 second-line
	cur, err := os.ReadFile(filepath.Join(dir, "app.log"))
	if err != nil {
		t.Fatal(err)
	}
	if string(cur) != "second-line\n" {
		t.Fatalf("current = %q, want only second line", cur)
	}
	entries, _ := os.ReadDir(dir)
	var backups []string
	for _, e := range entries {
		if e.Name() != "app.log" {
			backups = append(backups, e.Name())
		}
	}
	if len(backups) != 1 {
		t.Fatalf("backups = %v, want 1", backups)
	}
	old, err := os.ReadFile(filepath.Join(dir, backups[0]))
	if err != nil {
		t.Fatal(err)
	}
	if string(old) != "first-line\n" {
		t.Fatalf("backup content = %q, want first line", old)
	}
}

// TestRotatingFileBackupsAgeAndCompress：备份数上限、超龄清理与 gzip 压缩。
func TestRotatingFileBackupsAgeAndCompress(t *testing.T) {
	t.Run("最多保留 MaxBackups 个且 gzip", func(t *testing.T) {
		dir := t.TempDir()
		now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
		w, err := NewRotatingFile(RotateOptions{
			Filename:   filepath.Join(dir, "app.log"),
			MaxSize:    10,
			MaxBackups: 2,
			MaxAge:     24 * time.Hour,
			Compress:   true,
			Now:        func() time.Time { return now },
		})
		if err != nil {
			t.Fatal(err)
		}
		defer w.Close()
		for i := range 6 {
			now = now.Add(time.Hour)
			if _, err := w.Write([]byte("entry-" + string(rune('A'+i)) + "\n")); err != nil {
				t.Fatal(err)
			}
		}
		entries, _ := os.ReadDir(dir)
		var backups []string
		for _, e := range entries {
			if e.Name() != "app.log" {
				backups = append(backups, e.Name())
			}
		}
		if len(backups) != 2 {
			t.Fatalf("backups = %v, want 2", backups)
		}
		for _, name := range backups {
			if !strings.HasSuffix(name, ".log.gz") {
				t.Errorf("backup %q missing .gz", name)
			}
			f, err := os.Open(filepath.Join(dir, name))
			if err != nil {
				t.Fatal(err)
			}
			zr, err := gzip.NewReader(f)
			if err != nil {
				t.Fatalf("open gz %q: %v", name, err)
			}
			data, err := io.ReadAll(zr)
			zr.Close()
			f.Close()
			if err != nil || !strings.Contains(string(data), "entry-") {
				t.Errorf("backup %q content = %q err=%v, want compressed log line", name, data, err)
			}
		}
	})
	t.Run("超过 MaxAge 删除", func(t *testing.T) {
		dir := t.TempDir()
		now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
		w, err := NewRotatingFile(RotateOptions{
			Filename:   filepath.Join(dir, "app.log"),
			MaxSize:    10,
			MaxBackups: 5,
			MaxAge:     2 * time.Hour,
			Compress:   false,
			Now:        func() time.Time { return now },
		})
		if err != nil {
			t.Fatal(err)
		}
		defer w.Close()
		if _, err := w.Write([]byte("aaaaaaaaaa\n")); err != nil { // 11 bytes
			t.Fatal(err)
		}
		now = now.Add(time.Hour)
		if _, err := w.Write([]byte("bbbbbbbbbb\n")); err != nil { // rotate at +1h
			t.Fatal(err)
		}
		now = now.Add(4 * time.Hour)
		if _, err := w.Write([]byte("cccccccccc\n")); err != nil { // rotate at +5h; +1h backup ages out
			t.Fatal(err)
		}
		entries, _ := os.ReadDir(dir)
		var backups []string
		for _, e := range entries {
			if e.Name() != "app.log" {
				backups = append(backups, e.Name())
			}
		}
		if len(backups) != 1 {
			t.Fatalf("backups = %v, want 1 (older than MaxAge removed)", backups)
		}
		if !strings.Contains(backups[0], "T15-00-00") {
			t.Errorf("kept backup = %v, want newest (+5h UTC 15:00:00)", backups)
		}
	})
}

// TestRedactTextAndHashID：home 替换 ~、URL authority 抹掉、user@host 抹掉、
// secret 键值抹掉、截断；HashID 稳定 8 位十六进制、对相同输入一致。
func TestRedactTextAndHashID(t *testing.T) {
	home := "/home/alice"
	in := "fatal: /home/alice/work/repo: ssh://alice:pw@example.com/x contact bob@host.example password=hunter2 " + strings.Repeat("x", 600)
	out := RedactText(in, home)
	for _, leak := range []string{"/home/alice", "alice:pw", "example.com", "bob@host.example", "hunter2"} {
		if strings.Contains(out, leak) {
			t.Errorf("redacted text leaked %q: %q", leak, out)
		}
	}
	if len([]rune(out)) > 512 {
		t.Errorf("redacted text len = %d runes, want <= 512", len([]rune(out)))
	}
	if !strings.Contains(out, "~/work/repo") {
		t.Errorf("home path not replaced with ~: %q", out)
	}
	h1, h2 := HashID("/tmp/repo"), HashID("/tmp/repo")
	if h1 != h2 || len(h1) != 8 {
		t.Errorf("HashID = %q/%q, want stable 8 hex", h1, h2)
	}
	if h1 == HashID("/tmp/other") {
		t.Errorf("HashID collision on different inputs")
	}
	if got := LevelName(slog.LevelWarn); got != LevelWarn {
		t.Errorf("LevelName(Warn) = %q", got)
	}
	if got := ParseLevel("verbose"); got != slog.LevelInfo {
		t.Errorf("ParseLevel(verbose) = %v, want info", got)
	}
}
