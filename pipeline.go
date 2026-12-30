package main

import (
	"context"
	"fmt"
	"runtime/debug"
)

// taskSlot 跟踪一组互斥的后台读任务：next 取消上一轮在途任务的 ctx 并给本轮
// 发新 ctx（parent 取消会向下传递）；cancel 取消当前在途任务而不另起新轮。
// 只在主线程调用。
type taskSlot struct {
	cancelFn context.CancelFunc
}

func (s *taskSlot) next(parent context.Context) context.Context {
	s.cancel()
	ctx, cancel := context.WithCancel(parent)
	s.cancelFn = cancel
	return ctx
}

func (s *taskSlot) cancel() {
	if s.cancelFn != nil {
		s.cancelFn()
		s.cancelFn = nil
	}
}

// rootTaskContext 返回 workspace 生命周期的根任务 ctx（shutdown 时取消）；
// 测试用结构体字面量直构 workspace 时惰性创建，由主线程独占访问。
func (ws *workspace) rootTaskContext() context.Context {
	if ws.taskRoot == nil {
		ws.taskRoot, ws.cancelTasks = context.WithCancel(context.Background())
	}
	return ws.taskRoot
}

// loadAsync 把一次后台加载按管线执行：load 在后台 goroutine 里拿 ctx 执行
// （不得触碰 workspace 状态），结果交给 apply 在主线程落地——后台 goroutine
// 直接改共享状态会与渲染帧竞态（-race 实测，决策记录坑 3）。headless（测试）
// 没有窗口队列（post 为 nil），整条同步执行，使状态变更与测试帧串行。
// 多返回值的加载用小结果结构体打包（scanResult/logResult 等）。
//
// 取消契约：ctx 被取消后落地的任务不调用 apply——取消只应发生在状态已由新世代
// 或新会话接管（或已显式复位 loading 标记）的时点，旧 apply 若执行会把取消错误
// 当读取失败弹窗或清掉新任务的 loading。因此「关掉工作区时必须执行清理的回调」
// （如拨号后 discardDialConn、写操作收尾）必须传 context.Background() 并继续在
// load 内忽略 ctx；git 只读命令经 git.XxxContext(ctx, ...) 把取消传到子进程。
// 各 apply 开头原有的世代/root/mode 守卫保留，继续兜底未接 ctx 的边界。
//
// 与 ui.Async 的分工：ui.Async 归视图生命周期，组件卸载即取消；本管线的任务归
// workspace 的持久状态，跨视图、跨 tab、跨模态存活，取消时机由业务生命周期
// （重扫/换仓库/换文件/关会话/shutdown）显式给出，不交给 ui.Async 的 owner。
func loadAsync[T any](ws *workspace, ctx context.Context, load func(ctx context.Context) T, apply func(T)) {
	if ws.post == nil {
		v := load(ctx)
		if ctx.Err() == nil {
			apply(v)
			ws.bumpPanes()
		}
		return
	}
	go func() {
		v, ok := loadCaught(ws, ctx, func() T { return load(ctx) })
		if !ok {
			return
		}
		ws.post(func() {
			if ctx.Err() != nil {
				return
			}
			apply(v)
			ws.bumpPanes()
		})
	}()
}

// loadAsyncView 是内容区（文件/diff）专用的管线：结果落地后只执行 apply，
// 自身不额外调 bumpPanes（真实窗口 ws.post 为 postFor 时仍按 postFor 统一
// bump 五个数据面板，属已声明的全局取舍）。取消契约同 loadAsync。
func loadAsyncView[T any](ws *workspace, ctx context.Context, load func(ctx context.Context) T, apply func(T)) {
	if ws.post == nil {
		v := load(ctx)
		if ctx.Err() == nil {
			apply(v)
		}
		return
	}
	go func() {
		v, ok := loadCaught(ws, ctx, func() T { return load(ctx) })
		if !ok {
			return
		}
		ws.post(func() {
			if ctx.Err() != nil {
				return
			}
			apply(v)
		})
	}()
}

// loadCaught 在后台侧跑 load；panic 转成主线程上的错误弹窗，而不是让整个
// 进程退出（ui.Async 对 fetch panic 的处理同向）。根任务 ctx 在 shutdown 时取消，
// 故已取消（含 workspace 已关闭）的 panic 不投递报错，投递后消费前被取消同样丢弃。
// 后台 goroutine 不读 ws.closed（无锁普通字段），关闭态只经 ctx 判定。
// headless 分支不经这里：测试里同步调用的 panic 仍应让测试直接失败。
func loadCaught[T any](ws *workspace, ctx context.Context, load func() T) (v T, ok bool) {
	defer func() {
		if r := recover(); r != nil {
			if ctx.Err() != nil {
				return
			}
			stack := debug.Stack()
			ws.post(func() {
				if ctx.Err() != nil {
					return
				}
				ws.setErr("后台任务崩溃", fmt.Sprintf("panic: %v\n\n%s", r, stack))
			})
		}
	}()
	return load(), true
}
