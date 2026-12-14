package main

import (
	"fmt"
	"runtime/debug"
)

// loadAsync 把一次后台加载按管线执行：load 在后台 goroutine 里跑（不得
// 触碰 workspace 状态），结果交给 apply 在主线程落地——后台 goroutine 直接
// 改共享状态会与渲染帧竞态（-race 实测，决策记录坑 3）。headless（测试）
// 没有窗口队列（post 为 nil），整条同步执行，使状态变更与测试帧串行。
// 两阶段的分界由本函数持有，调用点只声明「怎么算、怎么应用」；多返回值
// 的加载用小结果结构体打包（scanResult/logResult 等）。在途结果是否作废
// 由 apply 开头读当前状态判定（各 apply 已有的守卫），不经本函数。
//
// 与 ui.Async 的分工：ui.Async 归视图生命周期，source key 变化或组件卸载
// 即取消并丢弃结果；本管线的任务归 workspace 的持久状态，必须跨视图、跨
// tab、跨模态开合存活，作废条件也不是单一 key（选中漂移、关闭、同路径内容
// 变化、分区变化），因此不交给 ui.Async 的 key 化。纯视图局部、可随组件
// 丢弃的数据才用 ui.Async。
func loadAsync[T any](ws *workspace, load func() T, apply func(T)) {
	if ws.post == nil {
		apply(load())
		ws.bumpPanes()
		return
	}
	go func() {
		v, ok := loadCaught(ws, load)
		if !ok {
			return
		}
		ws.post(func() {
			apply(v)
			ws.bumpPanes()
		})
	}()
}

// loadAsyncView 是内容区（文件/diff）专用的管线：结果落地后整页重建，
// 让新缓冲挂到主区。其余扫描/历史/搜索只 bump 数据面板，不重挂整页。
func loadAsyncView[T any](ws *workspace, load func() T, apply func(T)) {
	if ws.post == nil {
		apply(load())
		return
	}
	go func() {
		v, ok := loadCaught(ws, load)
		if !ok {
			return
		}
		ws.post(func() { apply(v) })
	}()
}

// loadCaught 在后台侧跑 load；panic 转成主线程上的错误弹窗，而不是让整个
// 进程退出（ui.Async 对 fetch panic 的处理同向）。headless 分支不经这里：
// 测试里同步调用的 panic 仍应让测试直接失败，不被错误弹窗吞掉。
func loadCaught[T any](ws *workspace, load func() T) (v T, ok bool) {
	defer func() {
		if r := recover(); r != nil {
			stack := debug.Stack()
			ws.post(func() {
				ws.setErr("后台任务崩溃", fmt.Sprintf("panic: %v\n\n%s", r, stack))
			})
		}
	}()
	return load(), true
}
