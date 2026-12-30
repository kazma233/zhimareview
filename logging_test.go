package main

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"zhimareview/internal/applog"
	"zhimareview/internal/fsx"
	"zhimareview/internal/git"
	"zhimareview/internal/store"
)

// startTestLogging 把全局 logger 指到临时目录；cleanup 关闭并恢复丢弃状态，
// 避免测试写入真实日志目录或泄漏到别的用例。
func startTestLogging(t *testing.T, dir string, prefs store.LoggingPrefs) {
	t.Helper()
	resetFailureTrackerForTest()
	if err := installAppLogging(dir, prefs); err != nil {
		t.Fatalf("install test logging: %v", err)
	}
	t.Cleanup(func() {
		if m := setLogManager(nil); m != nil {
			_ = m.Close()
		}
		resetFailureTrackerForTest()
	})
}

func readLogEvents(t *testing.T, path string) []map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		t.Fatalf("read log %s: %v", path, err)
	}
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if line == "" {
			continue
		}
		var ev map[string]any
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatalf("log line not JSON: %v\n%s", err, line)
		}
		out = append(out, ev)
	}
	return out
}

func eventsNamed(evs []map[string]any, event string) []map[string]any {
	var out []map[string]any
	for _, ev := range evs {
		if ev["event"] == event {
			out = append(out, ev)
		}
	}
	return out
}

func settingsTestApp(t *testing.T, dir string, prefs store.LoggingPrefs) (*application, *ui.Tester) {
	t.Helper()
	if prefs.Level == "" {
		prefs.Level = store.LogLevelInfo
	}
	startTestLogging(t, dir, prefs)
	a := restoreApplication(testSession(0, "/tmp/projA"))
	a.userDir = t.TempDir()
	a.logDir = dir
	a.cfg.Logging = prefs
	tt := ui.NewTester(a.view, 1180, 800)
	tt.Frame()
	tt.Frame()
	return a, tt
}

// 设置入口（顶栏）打开模态并展示日志路径与默认开启状态。
func TestSettingsDialogEntryAndLogPath(t *testing.T) {
	dir := t.TempDir()
	a, tt := settingsTestApp(t, dir, store.LoggingPrefs{})
	if !a.cfg.Logging.IsEnabled() {
		t.Fatal("logging must default enabled")
	}
	if err := tt.Click("设置"); err != nil {
		t.Fatalf("click settings entry: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if !a.settings.open {
		t.Fatal("settings modal did not open from top bar")
	}
	for _, want := range []string{"记录日志", dir, "zhimareview.log", "crash.log", "打开日志文件夹", "导出诊断包…"} {
		if !tt.HasText(want) {
			t.Errorf("settings modal texts missing %q: %v", want, tt.Texts())
		}
	}
	if !tt.Checked("记录日志") {
		t.Error("record log switch should be checked by default")
	}
}

// 关闭日志立即停写并落盘 enabled=false；重新开启恢复追加并写 enabled=true。
func TestSettingsToggleLoggingPersistsAndStopsWrites(t *testing.T) {
	dir := t.TempDir()
	a, tt := settingsTestApp(t, dir, store.LoggingPrefs{})
	logInfo("test", "before.toggle", "before toggle")
	if err := tt.Click("设置"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	path := appLog.LogPath()
	if err := tt.Click("记录日志"); err != nil {
		t.Fatalf("click record log switch: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if a.cfg.Logging.IsEnabled() {
		t.Fatal("config still enabled after switch off")
	}
	if store.LoadConfig(a.userDir).Logging.IsEnabled() {
		t.Fatal("disabled state not persisted")
	}
	st2, _ := os.Stat(path)
	logInfo("test", "while.disabled", "must not append")
	st3, _ := os.Stat(path)
	if st3.Size() != st2.Size() {
		t.Fatalf("disabled logging appended: %d -> %d", st2.Size(), st3.Size())
	}
	if err := tt.Click("记录日志"); err != nil {
		t.Fatalf("click record log switch on: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if !a.cfg.Logging.IsEnabled() || !store.LoadConfig(a.userDir).Logging.IsEnabled() {
		t.Fatal("enabled state not restored/persisted")
	}
	logInfo("test", "while.enabled", "appended")
	st4, _ := os.Stat(path)
	if st4.Size() <= st3.Size() {
		t.Fatalf("re-enabled logging did not append: %d -> %d", st3.Size(), st4.Size())
	}
	evs := readLogEvents(t, path)
	if len(eventsNamed(evs, "logging.disabled")) != 1 || len(eventsNamed(evs, "logging.enabled")) != 1 {
		t.Fatalf("settings events = %v, want one disabled and one enabled", evs)
	}
}

// 日志级别切换动态生效（debug 落盘）、持久化，切回 info 后 debug 被过滤。
func TestSettingsLevelSwitchPersistsAndFilters(t *testing.T) {
	dir := t.TempDir()
	a, tt := settingsTestApp(t, dir, store.LoggingPrefs{Level: store.LogLevelInfo})
	if err := tt.Click("设置"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if err := tt.Click("调试"); err != nil {
		t.Fatalf("click debug level: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if a.cfg.Logging.Level != store.LogLevelDebug || store.LoadConfig(a.userDir).Logging.Level != store.LogLevelDebug {
		t.Fatalf("level = %q (disk %q), want debug", a.cfg.Logging.Level, store.LoadConfig(a.userDir).Logging.Level)
	}
	logDebug("test", "debug.on", "visible at debug")
	if err := tt.Click("信息"); err != nil {
		t.Fatalf("click info level: %v", err)
	}
	tt.Frame()
	tt.Frame()
	logDebug("test", "debug.off", "hidden at info")
	evs := readLogEvents(t, appLog.LogPath())
	debugOn := 0
	for _, ev := range eventsNamed(evs, "debug.on") {
		_ = ev
		debugOn++
	}
	if debugOn != 1 {
		t.Errorf("debug.on count = %d, want 1", debugOn)
	}
	if len(eventsNamed(evs, "debug.off")) != 0 {
		t.Error("debug.off was logged after switching back to info")
	}
	if len(eventsNamed(evs, "logging.level.changed")) < 2 {
		t.Errorf("level change events missing: %v", evs)
	}
}

// 打开日志文件夹调用系统入口并传入日志路径。
func TestSettingsOpenLogFolder(t *testing.T) {
	dir := t.TempDir()
	a, tt := settingsTestApp(t, dir, store.LoggingPrefs{})
	oldOpen := openLogDir
	openLogDir = func(got string) error {
		if got != dir {
			t.Errorf("openLogDir(%q), want %q", got, dir)
		}
		return nil
	}
	t.Cleanup(func() { openLogDir = oldOpen })
	if err := tt.Click("设置"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if err := tt.Click("打开日志文件夹"); err != nil {
		t.Fatalf("click open folder: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if !a.settings.open {
		t.Fatal("settings modal closed unexpectedly")
	}
	if _, ok := tt.AccessNamed("关闭通知"); ok {
		t.Fatalf("unexpected error notice after successful open: %v", tt.AccessAll())
	}
	if tt.HasText("已打开日志文件夹") {
		t.Errorf("modal texts = %v, want no success action feedback", tt.Texts())
	}
}

// 日志目录不可用：显示「日志目录不可用」，导出直接提示错误且不崩溃。
func TestSettingsWithoutLogDir(t *testing.T) {
	a := restoreApplication(testSession(0, "/tmp/projA"))
	a.openSettingsDialog()
	tt := ui.NewTester(a.view, 1180, 800)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("日志目录不可用") {
		t.Fatalf("texts = %v, want unavailable log dir hint", tt.Texts())
	}
	a.exportDiagnosticsInteract()
	if !a.settings.open {
		t.Fatalf("export guard should not close settings modal")
	}
}

// 诊断包只含白名单：当前日志、最近 2 个备份、crash.log、summary.txt；
// 不含 config/session/recent/known_hosts。
func TestExportDiagnosticsWhitelistAndSummary(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, applog.FileName), "current-log\n")
	for _, name := range []string{
		"zhimareview-2026-12-19T10-00-00.000.log",
		"zhimareview-2026-12-20T10-00-00.000.log.gz",
		"zhimareview-2026-12-21T09-00-00.000.log",
	} {
		write(t, filepath.Join(dir, name), "backup-"+name)
	}
	write(t, filepath.Join(dir, applog.CrashFileName), "crash\n")
	for _, name := range []string{"config.json", "session.json", "recent.json", "known_hosts"} {
		write(t, filepath.Join(dir, name), "SENSITIVE-"+name)
	}
	dest := filepath.Join(t.TempDir(), "diag.zip")
	if err := exportDiagnostics(dest, dir, "SUMMARY-LINE\n"); err != nil {
		t.Fatalf("exportDiagnostics: %v", err)
	}
	zr, err := zip.OpenReader(dest)
	if err != nil {
		t.Fatalf("open zip: %v", err)
	}
	defer zr.Close()
	names := map[string]bool{}
	for _, f := range zr.File {
		names[f.Name] = true
	}
	for _, want := range []string{
		"zhimareview.log",
		"zhimareview-2026-12-21T09-00-00.000.log",
		"zhimareview-2026-12-20T10-00-00.000.log.gz",
		"crash.log",
		"summary.txt",
	} {
		if !names[want] {
			t.Errorf("zip missing %q, got %v", want, names)
		}
	}
	if names["zhimareview-2026-12-19T10-00-00.000.log"] {
		t.Error("older third backup should be excluded")
	}
	for _, forbidden := range []string{"config.json", "session.json", "recent.json", "known_hosts"} {
		if names[forbidden] {
			t.Errorf("zip must not include %q", forbidden)
		}
	}
	rc, err := zr.Open("summary.txt")
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(rc)
	rc.Close()
	if !strings.Contains(string(data), "SUMMARY-LINE") || !strings.Contains(string(data), "已脱敏") {
		t.Errorf("summary = %q, want injected summary and redaction note", data)
	}
}

// 设置模态导出交互：注入保存对话框；成功后只生成文件，不在模态里显示
// 动作反馈提示（按钮恢复可用/错误走 err）。
func TestSettingsExportDiagnostics(t *testing.T) {
	dir := t.TempDir()
	a, tt := settingsTestApp(t, dir, store.LoggingPrefs{})
	write(t, filepath.Join(dir, applog.FileName), "current\n")
	dest := filepath.Join(t.TempDir(), "out.zip")
	oldSave := saveDiagnosticsDialog
	saveDiagnosticsDialog = func() (string, error) { return dest, nil }
	t.Cleanup(func() { saveDiagnosticsDialog = oldSave })
	if err := tt.Click("设置"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if err := tt.Click("导出诊断包…"); err != nil {
		t.Fatalf("click export: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if _, err := os.Stat(dest); err != nil {
		t.Fatalf("exported zip missing: %v", err)
	}
	if a.settings.exportBusy {
		t.Fatal("export should be idle after finish")
	}
	if tt.HasText("已导出") || tt.HasText("正在导出") {
		t.Errorf("modal texts = %v, want no success/progress action feedback", tt.Texts())
	}
}

// 弹窗错误生成诊断 ID、日志只写一次 ui.error（重绘不重复），复制含 ID/
// 运行 ID/日志目录。
func TestErrorDiagnosticIDLoggedOnceAndCopied(t *testing.T) {
	dir := t.TempDir()
	startTestLogging(t, dir, store.LoggingPrefs{})
	a := restoreApplication(testSession(0, "/tmp/projA"))
	a.logDir = dir
	ws := a.activeTab()
	tt := ui.NewTester(a.view, 1180, 800)
	tt.Frame()
	tt.Frame()
	ws.setErr("pull 失败", "Aborting")
	tt.Frame()
	tt.Frame()
	tt.Frame()
	id := ws.err.id
	if len(id) != 8 {
		t.Fatalf("err id = %q, want 8 hex chars", id)
	}
	if !tt.HasText("诊断 ID: " + id) {
		t.Errorf("dialog texts = %v, want diagnostic ID", tt.Texts())
	}
	evs := eventsNamed(readLogEvents(t, appLog.LogPath()), "ui.error")
	if len(evs) != 1 {
		t.Fatalf("ui.error count = %d, want exactly one after redraws: %v", len(evs), evs)
	}
	if evs[0]["err_id"] != id || evs[0]["component"] != "ui" {
		t.Errorf("ui.error event = %v, want err_id %q component ui", evs[0], id)
	}
	if err := tt.Click("复制"); err != nil {
		t.Fatalf("click copy: %v", err)
	}
	tt.Frame()
	tt.Frame()
	clip := tt.Clipboard()
	for _, want := range []string{"pull 失败", "Aborting", "诊断 ID: " + id, "运行 ID: " + appLog.RunID(), "日志目录: " + dir} {
		if !strings.Contains(clip, want) {
			t.Errorf("clipboard missing %q:\n%s", want, clip)
		}
	}
}

func TestRecordErrLogsUIError(t *testing.T) {
	dir := t.TempDir()
	startTestLogging(t, dir, store.LoggingPrefs{})
	ws := newWorkspace(nil)
	ws.recordErr("fetch 失败", "bad")
	if ws.err == nil || ws.err.id == "" || ws.errOpen || !ws.errSeen {
		t.Fatalf("err = %+v open=%v seen=%v, want recorded unread hidden", ws.err, ws.errOpen, ws.errSeen)
	}
	evs := eventsNamed(readLogEvents(t, appLog.LogPath()), "ui.error")
	if len(evs) != 1 || evs[0]["err_id"] != ws.err.id {
		t.Fatalf("ui.error events = %v, want one with id %q", evs, ws.err.id)
	}
}

// 根规格无法解析的恢复失败落 remote.restore.fail（不含原始路径），并弹
// 提醒模态展示原因。
func TestRestoreFailModalLogsEvent(t *testing.T) {
	dir := t.TempDir()
	startTestLogging(t, dir, store.LoggingPrefs{})
	ws := newWorkspace(nil)
	ws.restoreFailModal(errors.New("远程路径仅支持 POSIX: C:/secret"))
	if ws.restoreFail == nil {
		t.Fatal("restore fail modal state should be set")
	}
	raw, err := os.ReadFile(appLog.LogPath())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "C:/secret") {
		t.Fatalf("log leaked raw error path:\n%s", raw)
	}
	evs := eventsNamed(readLogEvents(t, appLog.LogPath()), "remote.restore.fail")
	if len(evs) != 1 || evs[0]["component"] != "transport" || evs[0]["err_kind"] == "" {
		t.Fatalf("remote.restore.fail events = %v, want one with component/err_kind", evs)
	}
}

// 启动摘要与设置事件：app_start 带版本/runtime/pid/run_id/日志级别；
// 切换级别/开关写 logging.* 事件。
func TestInitAppLoggingWritesStartupAndSettings(t *testing.T) {
	dir := t.TempDir()
	a, _ := settingsTestApp(t, dir, store.LoggingPrefs{})
	logAppStart(a)
	evs := readLogEvents(t, appLog.LogPath())
	starts := eventsNamed(evs, "app_start")
	if len(starts) != 1 {
		t.Fatalf("app_start count = %d, want 1: %v", len(starts), evs)
	}
	start := starts[0]
	for _, k := range []string{"version", "go", "mygo", "os", "arch", "pid", "run_id", "log_level"} {
		if _, ok := start[k]; !ok {
			t.Errorf("app_start missing %q: %v", k, start)
		}
	}
	if start["run_id"] != appLog.RunID() {
		t.Errorf("app_start run_id = %v, want %q", start["run_id"], appLog.RunID())
	}
	a.setLoggingLevel(store.LogLevelDebug)
	a.setLoggingEnabled(false)
	evs = readLogEvents(t, appLog.LogPath())
	if len(eventsNamed(evs, "logging.level.changed")) != 1 {
		t.Errorf("missing logging.level.changed: %v", evs)
	}
	if len(eventsNamed(evs, "logging.disabled")) != 1 {
		t.Errorf("missing logging.disabled before close: %v", evs)
	}
}

// SSH 连接失败日志脱敏：有 host_id/port/auth/err_kind/duration_ms，不含原
// host、用户名、密码或错误原文。
func TestConnectFailureLogSanitized(t *testing.T) {
	dir := t.TempDir()
	startTestLogging(t, dir, store.LoggingPrefs{})
	ws := newWorkspace(nil)
	ws.connect.target = "alice@192.168.2.2:2222"
	ws.connect.pass = "s3cretpw"
	ws.dialRemote = func(*fsx.Remote, string, bool) (fsx.FS, error) {
		return nil, errors.New("ssh: unable to authenticate for alice@192.168.2.2, password=s3cretpw")
	}
	ws.connectRemote()
	if ws.connect.err == "" {
		t.Fatal("connect should fail with inline error")
	}
	raw, err := os.ReadFile(appLog.LogPath())
	if err != nil {
		t.Fatal(err)
	}
	for _, leak := range []string{"192.168.2.2", "alice", "s3cretpw"} {
		if strings.Contains(string(raw), leak) {
			t.Errorf("log leaked %q:\n%s", leak, raw)
		}
	}
	evs := eventsNamed(readLogEvents(t, appLog.LogPath()), "remote.connect.fail")
	if len(evs) != 1 {
		t.Fatalf("remote.connect.fail count = %d, want 1: %v", len(evs), raw)
	}
	ev := evs[0]
	if ev["host_id"] != applog.HashID("192.168.2.2") || ev["port"] != float64(2222) || ev["auth"] != "password" {
		t.Errorf("connect fail attrs = %v, want host_id/port/auth", ev)
	}
	if ev["err_kind"] != "auth_failed" {
		t.Errorf("err_kind = %v, want auth_failed", ev["err_kind"])
	}
	if _, ok := ev["duration_ms"]; !ok {
		t.Errorf("missing duration_ms in %v", ev)
	}
}

// 失败状态机：首次 Warn(attempt=1)，冷却窗口内抑制，超过冷却再记一条，
// 恢复记 Info 并从状态表清除。
func TestFailureTrackerCooldownAndRecovery(t *testing.T) {
	dir := t.TempDir()
	startTestLogging(t, dir, store.LoggingPrefs{})
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	failureNow = func() time.Time { return now }
	noteFailure("poll", "k1", "demo.fail", "timeout")
	now = now.Add(30 * time.Second)
	noteFailure("poll", "k1", "demo.fail", "timeout")
	noteFailure("poll", "k1", "demo.fail", "timeout")
	evs := readLogEvents(t, appLog.LogPath())
	fails := eventsNamed(evs, "demo.fail")
	if len(fails) != 1 || fails[0]["attempt"] != float64(1) {
		t.Fatalf("fails in cooldown = %v, want one attempt=1", fails)
	}
	now = now.Add(6 * time.Minute)
	noteFailure("poll", "k1", "demo.fail", "timeout")
	recoverFailure("poll", "k1", "demo.recover")
	recoverFailure("poll", "k1", "demo.recover")
	evs = readLogEvents(t, appLog.LogPath())
	fails = eventsNamed(evs, "demo.fail")
	if len(fails) != 2 || fails[1]["attempt"] != float64(4) || fails[1]["fail_count"] != float64(4) {
		t.Fatalf("fails after cooldown = %v, want second with attempt/fail_count 4", fails)
	}
	recs := eventsNamed(evs, "demo.recover")
	if len(recs) != 1 || recs[0]["fail_count"] != float64(4) {
		t.Fatalf("recover events = %v, want one with fail_count 4", recs)
	}
}

// diff 重读失败与目录重读失败接入失败状态机（首次/冷却/恢复）。
func TestApplyReloadFailuresLogTransition(t *testing.T) {
	dir := t.TempDir()
	startTestLogging(t, dir, store.LoggingPrefs{})
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	failureNow = func() time.Time { return now }

	// 目录重读
	ws := newWorkspace(nil)
	root := t.TempDir()
	ws.root = root
	ws.setMode("work")
	ws.dirs.cache = map[string][]fsEntry{root: {}}
	ws.applyReloadDirs(root, []dirReload{{target: root, err: errors.New("boom")}})
	ws.applyReloadDirs(root, []dirReload{{target: root, err: errors.New("boom")}})
	now = now.Add(6 * time.Minute)
	ws.applyReloadDirs(root, []dirReload{{target: root, entries: []fsEntry{}}})

	// diff 重读
	v := git.Change{RepoPath: "/tmp/repo", Path: "a.txt", Section: "unstaged"}
	ws.diffv.open = &v
	ws.diffv.seq = 1
	ws.diffv.loading = false
	ws.diffv.sides = &diffSides{oldValue: "a\n", newValue: "b\n"}
	ws.applyDiffLoad(1, v, diffLoad{err: errors.New("boom")})
	ws.applyDiffLoad(1, v, diffLoad{err: errors.New("boom")})
	now = now.Add(6 * time.Minute)
	ws.applyDiffLoad(1, v, diffLoad{sides: &diffSides{oldValue: "a\n", newValue: "b\n"}})

	evs := readLogEvents(t, appLog.LogPath())
	if got := len(eventsNamed(evs, "dir.reload.fail")); got != 1 {
		t.Errorf("dir.reload.fail count = %d, want 1 (cooldown suppressed)", got)
	}
	if got := len(eventsNamed(evs, "dir.reload.recover")); got != 1 {
		t.Errorf("dir.reload.recover count = %d, want 1", got)
	}
	if got := len(eventsNamed(evs, "diff.reload.fail")); got != 1 {
		t.Errorf("diff.reload.fail count = %d, want 1 (cooldown suppressed)", got)
	}
	if got := len(eventsNamed(evs, "diff.reload.recover")); got != 1 {
		t.Errorf("diff.reload.recover count = %d, want 1", got)
	}
}

// 扫描仓库读取失败/恢复状态转换。
func TestScanRepoFailureLogsTransition(t *testing.T) {
	dir := t.TempDir()
	startTestLogging(t, dir, store.LoggingPrefs{})
	root := t.TempDir()
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	ws.scanSeq = 1
	repoPath := "ssh://u@h:22/repo"
	ws.applyScanStateSeq(1, root, nil, nil, map[string]error{repoPath: errors.New("boom")})
	ws.applyScanStateSeq(1, root, nil, nil, map[string]error{repoPath: errors.New("boom")})
	ws.applyScanStateSeq(1, root, nil, nil, nil)
	evs := readLogEvents(t, appLog.LogPath())
	fails := eventsNamed(evs, "scan.repo_fail")
	if len(fails) != 1 || fails[0]["repo_id"] != applog.HashID(repoPath) {
		t.Errorf("scan.repo_fail = %v, want one with repo_id hash", fails)
	}
	if got := len(eventsNamed(evs, "scan.repo_recover")); got != 1 {
		t.Errorf("scan.repo_recover count = %d, want 1", got)
	}
}

// 写操作成功记 write.done；全部 fetch 结束记 fetch_all.done（仓库数/失败数/耗时）。
func TestWriteAndFetchAllLogs(t *testing.T) {
	dir := t.TempDir()
	startTestLogging(t, dir, store.LoggingPrefs{})
	root := filepath.ToSlash(t.TempDir())
	gitInit(t, root)
	write(t, filepath.Join(root, "base.txt"), "base\nchanged\n")
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	repos := git.FindRepos(root)
	ws.applyScanState(root, repos, git.CollectChanges(repos))
	if len(ws.changes) != 1 {
		t.Fatalf("changes = %+v, want base.txt", ws.changes)
	}
	ws.toggleStageFile(ws.changes[0])

	ws.fetchAll.start(repos)
	ws.applyFetchAll(root, []git.FetchResult{{Repo: repos[0]}})

	evs := readLogEvents(t, appLog.LogPath())
	writes := eventsNamed(evs, "write.done")
	if len(writes) != 1 || writes[0]["op"] != "stage_file" {
		t.Errorf("write.done = %v, want one stage_file", writes)
	}
	fetches := eventsNamed(evs, "fetch_all.done")
	if len(fetches) != 1 || fetches[0]["total"] != float64(1) || fetches[0]["failed"] != float64(0) {
		t.Errorf("fetch_all.done = %v, want total=1 failed=0", fetches)
	}
	if _, ok := fetches[0]["duration_ms"]; !ok {
		t.Errorf("fetch_all.done missing duration_ms: %v", fetches[0])
	}
}

// 单仓库 fetch/pull 失败记 remote.op.fail（含 op/repo_id/err_kind/脱敏 detail），
// 仍然只走卡片错误图标、不弹错误弹窗。
func TestRemoteOpFailureLogs(t *testing.T) {
	dir := t.TempDir()
	startTestLogging(t, dir, store.LoggingPrefs{})
	root := filepath.ToSlash(t.TempDir())
	gitInit(t, root)
	ws := newWorkspace(nil)
	ws.setMode("work")
	ws.root = root
	repos := git.FindRepos(root)
	ws.applyScanState(root, repos, git.CollectChanges(repos))

	ws.applyRemoteOp(root, repos[0].Path, "fetch", errors.New("fatal: boom"))
	evs := readLogEvents(t, appLog.LogPath())
	fails := eventsNamed(evs, "remote.op.fail")
	if len(fails) != 1 {
		t.Fatalf("remote.op.fail = %v, want one", fails)
	}
	ev := fails[0]
	if ev["op"] != "fetch" || ev["repo_id"] != applog.HashID(repos[0].Path) || ev["err_kind"] != "command_failed" {
		t.Errorf("remote.op.fail = %v, want op=fetch repo_id=%s err_kind=command_failed", ev, applog.HashID(repos[0].Path))
	}
	if detail, _ := ev["detail"].(string); !strings.Contains(detail, "fatal: boom") {
		t.Errorf("remote.op.fail detail = %q, want redacted error summary", detail)
	}
	if ws.errOpen || ws.err != nil {
		t.Fatalf("fetch failure must not record tab error dialog: err=%+v open=%v", ws.err, ws.errOpen)
	}
}

// crash.log 以 0600 打开；启动时超 1 MB 截断，小文件保留内容。
func TestSetupCrashOutputPermissionsAndTruncate(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, applog.CrashFileName)
	t.Cleanup(func() { _ = debug.SetCrashOutput(nil, debug.CrashOptions{}) })
	if err := os.WriteFile(path, []byte(strings.Repeat("x", 2<<20)), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := setupCrashOutput(dir); err != nil {
		t.Fatalf("setupCrashOutput: %v", err)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Size() != 0 {
		t.Errorf("large crash.log size = %d, want truncated to 0", fi.Size())
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Errorf("crash.log perm = %o, want 600", fi.Mode().Perm())
	}
	if err := os.WriteFile(path, []byte("keepme"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := setupCrashOutput(dir); err != nil {
		t.Fatalf("second setupCrashOutput: %v", err)
	}
	data, _ := os.ReadFile(path)
	if string(data) != "keepme" {
		t.Errorf("small crash.log content = %q, want preserved", data)
	}
}
