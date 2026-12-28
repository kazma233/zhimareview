package main

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"zhimareview/internal/applog"
)

// diagMaxBackups 是诊断包附带的最新轮转备份数量（当前日志之外）。
const diagMaxBackups = 2

// saveDiagnosticsDialog 可注入（测试替换）；默认走系统保存对话框。
var saveDiagnosticsDialog = func() (string, error) {
	return mygo.Dialog.Save(mygo.SaveDialogOptions{
		Title:       "导出诊断包",
		DefaultPath: defaultDiagnosticsName(time.Now()),
		ButtonLabel: "导出",
		Filters:     []mygo.FileFilter{{Name: "ZIP 压缩包", Extensions: []string{"zip"}}},
	})
}

// openLogDir 可注入（测试替换）；默认打开系统文件管理器。
var openLogDir = func(dir string) error { return mygo.Shell.OpenPath(dir) }

func defaultDiagnosticsName(now time.Time) string {
	return "zhimareview-diag-" + now.Format("20060102-150405") + ".zip"
}

// diagFile 是诊断包里的一个白名单文件（只按 basename 归档）。
type diagFile struct {
	path string
	name string
}

// collectDiagnosticFiles 收集诊断包内容：当前日志（如有）、最近 2 个
// 轮转备份（按文件名时间倒序）、crash.log（如有）。不读 config.json /
// session.json / recent.json / known_hosts。
func collectDiagnosticFiles(logDir string) ([]diagFile, error) {
	if logDir == "" {
		return nil, errors.New("日志目录不可用")
	}
	out := make([]diagFile, 0, diagMaxBackups+2)
	add := func(path string) {
		if fi, err := os.Stat(path); err == nil && !fi.IsDir() {
			out = append(out, diagFile{path: path, name: filepath.Base(path)})
		}
	}
	add(filepath.Join(logDir, applog.FileName))

	entries, err := os.ReadDir(logDir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	base := strings.TrimSuffix(applog.FileName, filepath.Ext(applog.FileName)) + "-"
	var backups []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !strings.HasPrefix(name, base) {
			continue
		}
		if !strings.HasSuffix(name, ".log") && !strings.HasSuffix(name, ".log.gz") {
			continue
		}
		backups = append(backups, name)
	}
	// 备份名以 UTC 时间戳开头（可用后缀 -N），按文件名倒序即新的在前。
	sort.Sort(sort.Reverse(sort.StringSlice(backups)))
	if len(backups) > diagMaxBackups {
		backups = backups[:diagMaxBackups]
	}
	for _, name := range backups {
		add(filepath.Join(logDir, name))
	}
	add(filepath.Join(logDir, applog.CrashFileName))
	return out, nil
}

const diagnosticFooter = "\n说明: 日志已脱敏；不含 config.json / session.json / recent.json / known_hosts、密码、私钥或文件内容。提交前请自行检查。\n"

// diagnosticSummary 生成诊断包/错误复制共用的说明头（不含任何秘密）。
func diagnosticSummary(a *application, now time.Time) string {
	return fmt.Sprintf("zhimareview 诊断包\n导出时间: %s\n\n%s", now.Format(time.RFC3339), appLogSummary(a))
}

// exportDiagnostics 把白名单文件与 summary.txt 写进 dest zip；默认只写本地，
// 不上传。失败清理半成品。
func exportDiagnostics(dest, logDir, summary string) error {
	if strings.TrimSpace(dest) == "" {
		return errors.New("导出路径为空")
	}
	files, err := collectDiagnosticFiles(logDir)
	if err != nil {
		return err
	}
	f, err := os.Create(dest)
	if err != nil {
		return err
	}
	ok := false
	defer func() {
		if !ok {
			_ = os.Remove(dest)
		}
	}()
	zw := zip.NewWriter(f)
	for _, file := range files {
		if err := addFileToZip(zw, file); err != nil {
			_ = zw.Close()
			_ = f.Close()
			return err
		}
	}
	if w, err := zw.Create("summary.txt"); err == nil {
		if _, err := io.WriteString(w, summary+diagnosticFooter); err != nil {
			_ = zw.Close()
			_ = f.Close()
			return err
		}
	} else {
		_ = zw.Close()
		_ = f.Close()
		return err
	}
	if err := zw.Close(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	ok = true
	return nil
}

func addFileToZip(zw *zip.Writer, file diagFile) error {
	in, err := os.Open(file.path)
	if err != nil {
		return err
	}
	defer in.Close()
	w, err := zw.Create(file.name)
	if err != nil {
		return err
	}
	_, err = io.Copy(w, in)
	return err
}

// exportDiagnosticsInteract 是设置模态的导出按钮入口：保存对话框选择目标，
// 写出 zip 并回填结果/错误。生产走后台 goroutine + post；headless（post
// 为空）同步执行便于测试。
func (a *application) exportDiagnosticsInteract() {
	p := &a.settings
	if p.exportBusy {
		return
	}
	if a.logDir == "" {
		a.setSettingsErr("日志目录不可用", "")
		return
	}
	p.exportBusy = true
	a.clearSettingsErr()
	p.bumpState()

	logDir := a.logDir
	summary := diagnosticSummary(a, time.Now())
	run := func() error {
		dest, err := saveDiagnosticsDialog()
		if err != nil || dest == "" {
			return err
		}
		if err := exportDiagnostics(dest, logDir, summary); err != nil {
			return err
		}
		logInfo("settings", "diagnostics.exported", "导出诊断包", "dest_id", applog.HashID(dest))
		return nil
	}
	finish := func(err error) {
		p.exportBusy = false
		if err != nil {
			a.setSettingsErr("导出诊断包失败", redactForLog(err.Error()))
			return
		}
		a.clearSettingsErr()
		p.bumpState()
	}
	post := a.post
	if post == nil {
		finish(run())
		return
	}
	go func() {
		err := run()
		post(func() { finish(err) })
	}()
}
