package main

import (
	"log"
	"runtime"

	"github.com/egoist/mygo"
)

// appLifecycle 把主窗口的进程级生命周期决策从 mygo.App 拆出来：回调在
// 主线程执行，动作可注入，便于无窗口单测。macOS 关窗不退出应用，Dock
// 重新激活且无可见窗口时重建主窗口；其余平台关掉最后一个窗口即退出。
type appLifecycle struct {
	goos      string
	hasWindow func() bool
	focus     func()
	open      func()
	quit      func()
}

func (l appLifecycle) onWindowAllClosed() {
	if l.goos != "darwin" {
		l.quit()
	}
}

func (l appLifecycle) onActivate(hasVisibleWindows bool) {
	if hasVisibleWindows {
		return
	}
	if l.hasWindow() {
		l.focus()
		return
	}
	l.open()
}

// onSecondInstance 保持二次启动只把已有窗口带到前台；无窗口时不在这里
// 抢着建窗（macOS 的重新激活由 OnActivate 统一处理）。
func (l appLifecycle) onSecondInstance() {
	if l.hasWindow() {
		l.focus()
	}
}

func main() {
	// 单实例锁保证再次启动不另起进程；单窗多 tab 模型下二次启动只把
	// 已有窗口带到前台，不再开新窗。
	if !mygo.App.RequestSingleInstanceLock() {
		return
	}
	// 菜单是进程级设置，启动时装一次；macOS 关窗重开只重建窗口，不重复注册。
	setupAppMenu()
	lc := appLifecycle{
		goos:      runtime.GOOS,
		hasWindow: hasMainWindow,
		focus:     focusMainWindow,
		open:      openMainWindow,
		quit:      mygo.App.Quit,
	}
	mygo.App.OnSecondInstance(func(args []string, workingDir string) {
		lc.onSecondInstance()
	})
	mygo.App.OnWindowAllClosed(func() {
		lc.onWindowAllClosed()
	})
	mygo.App.OnActivate(func(hasVisibleWindows bool) {
		lc.onActivate(hasVisibleWindows)
	})
	// 日志的 app_quit 与关闭归进程真正退出，不归窗口关闭（macOS 关窗后
	// 应用仍驻留，后续重开窗口继续使用同一个 logger）。
	mygo.App.OnQuit(func() {
		logAppQuit(appStartedAt)
	})
	mygo.App.WhenReady(func() {
		openMainWindow()
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
