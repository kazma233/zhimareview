//go:build e2e

package main

// automation 插件只在 e2e 构建挂载：mygo-automation 经它驱动运行中的
// 实例做窗口内冒烟验证（snapshot/press/screenshot），常规构建不监听。
import _ "github.com/egoist/mygo/plugins/automation"
