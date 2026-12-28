package main

import "github.com/egoist/mygo/ui"

// modalID 是 workspace 级可叠模态的身份：后打开的压在栈顶；下层保持
// 打开（ui.Dialog 的 layer 栈自然叠放），关闭顶层后下层回来。
type modalID string

const (
	modalDirPick      modalID = "dir-pick"
	modalServers      modalID = "servers"
	modalConnect      modalID = "connect"
	modalServerRemove modalID = "server-remove"
	modalConfirm      modalID = "confirm"
)

// modalManager 统一管理 workspace 级模态（目录选择器/服务器列表/连接或
// 新建弹窗/移除确认）的栈序与关闭入口：各 pane 只提供关闭状态的 state closer，
// 关模态一律经这里——关顶层只关自己并露出下层；关下层从顶向下连带关闭
// 压在其上的模态，避免孤儿层。错误/fetch 进度等通知浮层不参与导航栈。
type modalManager struct {
	order      []modalID
	closeState map[modalID]func()
}

// register 登记每个模态的 state closer（newWorkspace 构造期一次性注册）。
func (m *modalManager) register(id modalID, close func()) {
	if m.closeState == nil {
		m.closeState = map[modalID]func(){}
	}
	m.closeState[id] = close
}

// push 把模态放到栈顶；重复打开同一模态只更新位置（不重复压栈）。
func (m *modalManager) push(id modalID) {
	m.remove(id)
	m.order = append(m.order, id)
}

// leave 在模态已完成收尾但不走广播关闭时（如连接成功落地）只摘掉栈记录。
func (m *modalManager) leave(id modalID) {
	m.remove(id)
}

// remove 删除单个 id，保持其余顺序。
func (m *modalManager) remove(id modalID) {
	for i, x := range m.order {
		if x == id {
			m.order = append(m.order[:i], m.order[i+1:]...)
			return
		}
	}
}

// isOpen 报告 id 是否在栈中（测试与逻辑判断）。
func (m *modalManager) isOpen(id modalID) bool {
	for _, x := range m.order {
		if x == id {
			return true
		}
	}
	return false
}

// close 关闭 id：若在栈中连带关闭其上的全部模态（从顶向下调用各自 state
// closer）；不在栈中也调用其 closer，保持直接调用 closeX 的旧语义
// （headless 测试不经 open 直接关时仍生效）。
func (m *modalManager) close(id modalID) {
	idx := -1
	for i, x := range m.order {
		if x == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		if fn := m.closeState[id]; fn != nil {
			fn()
		}
		return
	}
	ids := append([]modalID(nil), m.order[idx:]...)
	m.order = m.order[:idx]
	for i := len(ids) - 1; i >= 0; i-- {
		if fn := m.closeState[ids[i]]; fn != nil {
			fn()
		}
	}
}

// mountModal 统一 workspace 模态的挂载口径：跟 rev 重建、按 open 状态决定
// 是否挂载 ui.Dialog，open signal 被 Esc/点背景关闭时经 Watch 走 close 回写
// pane 状态（模态栈随 close 更新）。
func mountModal(rev *ui.Signal[int], isOpen func() bool, close func(), body func(open *ui.Signal[bool])) {
	ui.DynamicOn(rev.Get, func(int) {
		if !isOpen() {
			return
		}
		open := ui.NewSignal(true)
		ui.Watch(open.Get, func(v, _ bool) {
			if !v {
				close()
			}
		})
		body(open)
	})
}
