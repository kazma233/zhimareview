package main

import (
	"errors"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"zhimareview/internal/applog"
	"zhimareview/internal/store"
)

// settingsPane 是应用级「设置」模态的状态；日志配置本体在
// application.cfg.Logging，模态只保存开关/导出在途与错误提示（成功的
// 打开文件夹/复制/导出不显示动作反馈，系统自身行为已足够）。
type settingsPane struct {
	open       bool
	err        string
	exportBusy bool
	// openRev 驱动模态壳挂载/卸载（只在开合时 bump）；stateRev 驱动壳内
	// 绑定（导出忙碌态等）刷新，不重挂弹窗。
	openRev  *ui.Signal[int]
	stateRev *ui.Signal[int]
}

// logLevelChoices 是级别选择器的固定顺序（与 store 常量一致）。
var logLevelChoices = []string{
	store.LogLevelDebug,
	store.LogLevelInfo,
	store.LogLevelWarn,
	store.LogLevelError,
}

func logLevelLabels() []string { return []string{"调试", "信息", "警告", "错误"} }

func logLevelIndex(level string) int {
	norm := store.NormalizeLogLevel(level)
	for i, lv := range logLevelChoices {
		if lv == norm {
			return i
		}
	}
	return 1
}

// bumpState 让设置模态内的绑定刷新（不重建弹窗壳、不 bump 应用壳）。
func (p *settingsPane) bumpState() {
	if p.stateRev != nil {
		p.stateRev.Set(p.stateRev.Peek() + 1)
	}
}

// setErr 记录最近一次操作错误并把失败走应用内通知浮层（常驻手动关闭）。
// 设置项操作失败不阻断继续操作，不由模态内联文案承担（避免弹窗高度跳动）。
func (a *application) setSettingsErr(title, detail string) {
	p := &a.settings
	if detail == "" {
		p.err = title
	} else {
		p.err = title + "：" + detail
	}
	notifyError("settings:err", title, detail)
	p.bumpState()
}

// clearSettingsErr 清掉设置错误并收起对应错误通知。
func (a *application) clearSettingsErr() {
	p := &a.settings
	if p.err != "" {
		p.err = ""
		dismissNotice("settings:err")
		p.bumpState()
	}
}

// openSettingsDialog 打开应用级设置模态（不随切 tab 消失）。
func (a *application) openSettingsDialog() {
	if a == nil {
		return
	}
	a.ensureSignals()
	a.settings.open = true
	a.settings.err = ""
	dismissNotice("settings:err")
	bumpSig(&a.settings.openRev)
}

// setLoggingEnabled 切换日志开关：先实际打开/关闭文件（开启失败返回错误且
// 不改配置），成功才写 config.json 并记一条设置事件。
func (a *application) setLoggingEnabled(on bool) error {
	if on {
		if err := ensureAppLogger(a); err != nil {
			return err
		}
		m := logManager()
		if m == nil {
			return errors.New("日志未初始化")
		}
		if err := m.SetEnabled(true); err != nil {
			return err
		}
		a.cfg.Logging.SetEnabled(true)
		a.saveConfig()
		logInfo("settings", "logging.enabled", "日志记录已开启")
		return nil
	}
	if m := logManager(); m != nil {
		logInfo("settings", "logging.disabled", "日志记录已关闭")
		if err := m.SetEnabled(false); err != nil {
			return err
		}
	}
	a.cfg.Logging.SetEnabled(false)
	a.saveConfig()
	return nil
}

// setLoggingLevel 更新级别：动态 LevelVar + 落盘 + 记设置事件。
func (a *application) setLoggingLevel(level string) {
	norm := store.NormalizeLogLevel(level)
	a.cfg.Logging.Level = norm
	a.saveConfig()
	if m := logManager(); m != nil {
		m.SetLevel(applog.ParseLevel(norm))
	}
	logInfo("settings", "logging.level.changed", "日志级别已更新", "log_level", norm)
}

// openLogFolder 打开日志目录（系统文件管理器）；路径缺失/失败在模态内提示。
func (a *application) openLogFolder() {
	if a.logDir == "" {
		a.setSettingsErr("日志目录不可用", "")
		return
	}
	if err := openLogDir(a.logDir); err != nil {
		a.setSettingsErr("打开日志文件夹失败", redactForLog(err.Error()))
		return
	}
	logInfo("settings", "logs.open", "打开日志文件夹")
	a.clearSettingsErr()
}

// settingsDialog 是设置模态：日志开关/级别/路径展示/打开文件夹/导出诊断包。
// 挂在 application 级（不随切 tab 丢失）。模态壳只在 openRev 变化时挂载；
// 打开期间开关/级别/导出忙碌都只更新绑定，不重挂弹窗、不重播入场动画。
func settingsDialog(a *application) {
	a.ensureSignals()
	p := &a.settings
	ui.DynamicOn(p.openRev.Get, func(int) {
		if !p.open {
			return
		}
		tk := appTokens()
		open := ui.NewSignal(true)
		ui.Watch(open.Get, func(v, _ bool) {
			if !v {
				p.open = false
				bumpSig(&p.openRev)
			}
		})
		showDialog(open, dialogOptions{
			title:    "设置",
			subtitle: "日志用于问题排查：只记录关键事件，敏感信息已脱敏，默认开启。",
			tone:     tk.Text,
			width:    720,
			body:     func() { settingsDialogBody(tk, a) },
			actions: func() {
				ui.PrimaryButton("关闭").OnClick(func() { open.Set(false) })
			},
		})
	})
}

func settingsDialogBody(tk tokens, a *application) {
	p := &a.settings
	ui.Column().Style(s.Width(s.Fill), s.Gap(tk.Space(2))).Children(func() {
		// 日志开关
		ui.Row().Style(s.Width(s.Fill), s.Gap(tk.Space(1.5)), s.Align(s.Center)).Children(func() {
			on := ui.NewSignal(a.cfg.Logging.IsEnabled())
			ui.Switch(on, "记录日志")
			ui.Watch(on.Get, func(v, _ bool) {
				if v == a.cfg.Logging.IsEnabled() {
					return
				}
				if err := a.setLoggingEnabled(v); err != nil {
					// 实际状态没变：开关回到原位，错误走通知浮层。
					a.setSettingsErr("切换日志记录失败", redactForLog(err.Error()))
					on.Set(a.cfg.Logging.IsEnabled())
					return
				}
				a.clearSettingsErr()
			})
			ui.Text("默认开启；关闭后立即停止写入，重新开启继续追加当前日志").
				Style(s.FontSize(tk.FontSM), s.TextColor(tk.Muted))
		})

		// 日志级别
		ui.Row().Style(s.Width(s.Fill), s.Gap(tk.Space(1.5)), s.Align(s.Center)).Children(func() {
			ui.Text("日志级别").Style(s.FontSize(tk.FontMD), s.TextColor(tk.Muted), s.NoShrink(true))
			levelSig := ui.NewSignal(logLevelIndex(a.cfg.Logging.Level))
			ui.Segmented(levelSig, logLevelLabels()...).Key("log-level").Label("日志级别")
			ui.Watch(levelSig.Get, func(v, _ int) {
				if v < 0 || v >= len(logLevelChoices) || logLevelChoices[v] == store.NormalizeLogLevel(a.cfg.Logging.Level) {
					return
				}
				a.setLoggingLevel(logLevelChoices[v])
				a.clearSettingsErr()
			})
			ui.Text("调试会多记轮询等高频事件").Style(s.FontSize(tk.FontSM), s.TextColor(tk.Muted))
		})

		ui.Divider()

		// 日志路径展示
		ui.Text("日志路径").Style(s.FontSize(tk.FontMD), s.TextColor(tk.Muted))
		ui.Row().Style(s.Width(s.Fill), s.Gap(tk.Space(1)), s.Align(s.Center)).Children(func() {
			path := a.logDir
			if path == "" {
				path = "日志目录不可用"
			}
			// 截掉头部保留尾部（…/Logs/zhimareview）：悬停 Tooltip 与「复制路径」保留完整路径
			ui.Text(path).Style(s.Font(monoFont()), s.FontSize(tk.FontMD), s.SingleLine(true), s.Overflow(s.ClipX), s.Grow(1)).
				TruncateStart().Tooltip(path)
			ui.Button("复制路径").Disabled(a.logDir == "").OnClick(func() {
				if a.logDir == "" {
					a.setSettingsErr("日志目录不可用", "")
					return
				}
				a.copySettingsPath()
			})
		})
		fileNote := "当前文件 zhimareview.log · 崩溃日志 crash.log · 单文件 5 MB × 最多 5 份备份 · 保留 14 天 · gzip 压缩"
		ui.Text(fileNote).
			Style(s.FontSize(tk.FontSM), s.TextColor(tk.Muted), s.SingleLine(true), s.Overflow(s.ClipX)).TruncateMiddle().Tooltip(fileNote)

		ui.Row().Style(s.Width(s.Fill), s.Gap(tk.Space(1)), s.Align(s.Center)).Children(func() {
			ui.Button("打开日志文件夹").Disabled(a.logDir == "").OnClick(func() { a.openLogFolder() })
			export := ui.Button("").Label(func() string {
				p.stateRev.Get()
				if p.exportBusy {
					return "导出中…"
				}
				return "导出诊断包…"
			}).Style(s.MinWidth(112)).
				Disabled(func() bool {
					p.stateRev.Get()
					return a.logDir == "" || p.exportBusy
				})
			export.OnClick(func() { a.exportDiagnosticsInteract() })
			export.Children(func() {
				ui.Row().Style(s.Gap(tk.Space(1)), s.Align(s.Center)).Children(func() {
					ui.Spinner().Style(s.Width(12), s.Height(12)).Hidden(func() bool {
						p.stateRev.Get()
						return !p.exportBusy
					})
					ui.Text(func() string {
						p.stateRev.Get()
						if p.exportBusy {
							return "导出中…"
						}
						return "导出诊断包…"
					})
				})
			})
		})
	})
}

// copySettingsPath 复制日志目录路径并给 1 秒兜底提示。
func (a *application) copySettingsPath() {
	if c := currentUI(); c != nil {
		c.WriteClipboard(a.logDir)
	}
	notifyTransient(noticeIDCopy, "已复制")
	a.clearSettingsErr()
}
