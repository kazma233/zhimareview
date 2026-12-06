# 架构与关键实现

面向维护者的代码地图与实现约束。功能与使用见 README.md。

## 结构

```
main.go              进程入口：单实例锁（二次启动仅聚焦已有窗口）与开窗流程
app.go               application 壳（单窗多 tab、tab 管理/会话恢复/落盘、窗口生命周期）
appmenu.go           应用菜单：Cmd/Ctrl+W 关标签页与非 mac 退出项的归属源
workspace.go         workspace 状态机（pick/work 两态）与顶栏/左右栏/主区路由、面板头行、入场视图
pipeline.go          loadAsync 异步管线：后台计算 + 主线程落地，headless 下整条同步
scan.go              扫描编排、派生重建、仓库/改动模型查询与按需刷新
picker.go            选择态：最近目录 + 系统目录对话框 + 进入工作区
remote.go            fetch/pull/全部 fetch 的编排、进度模态与错误聚合
tabbar.go            自绘标题栏 tab 条（TabsBase + ×/＋ + 拖拽排序 + 颜色/重命名 + DragWindow）
tabgroups.go         自动配色规则：路径规整、glob 匹配、优先级、config 清洗与有效颜色解析
tabgroupdialog.go    自动配色规则模态（列表/新增/改色/删除，即时落盘）
errdialog.go         错误弹窗：标题 + 可滚动正文 + 复制/关闭
dialog.go            通用模态骨架：标题/副标题、分隔线、正文与底部动作、默认宽度与间距
widgets.go           复用组件：tapRow/badge/emptyState/iconButton、侧栏树三件套 sideRow/sideRowView/treeList、可缩放图片 zoomImageView（imageZoom 状态归调用方，多视图共享即联动；Focusable+键盘+Handle.Bind 供打开请求聚焦）
search.go            全局搜索浮层（Ctrl+Shift+F 唤出；工作区全范围文件名/目录名/内容，点中结果收起浮层保留结果）
sidebar.go           改动树构建（分区组、跨仓库折叠、状态色继承）与列表排序
diffview.go          diff 视图接入（editor.DiffView + 逐块/整文件还原）、图片两侧并排对比与写操作编排
history.go           提交历史数据与管线（加载、分页、世代、筛选、详情、revert）
historyview.go       提交历史页渲染（列表/表头/行/分支状态/提交详情 diff）
repopicker.go        历史页仓库下拉（分支/ahead-behind 展示与过滤）
dirmode.go           目录树懒加载/拍平/聚合
fileview.go          文件查看与打开/重载/跳行（editor.View 只读高亮/图片/二进制/图片扩展名）
theme.go             设计令牌：色调三层（主色/状态色/中性色）、字号阶梯、行度量
watch.go             WatchFiles 监听循环、按仓库合并刷新、结构兜底
internal/git/        git CLI 封装：仓库发现、porcelain 三区、对象读取、暂存/整文件还原/revert、log 解析、fetch/pull、分支跟踪状态、全局搜索
internal/store/      最近目录、会话与全局配置 JSON 持久化（会话按 tab 记录根目录/名称/手动颜色；config.json 存 diff 查看偏好与自动配色规则）
```

## 关键实现说明

- **线程模型**：MyGo 的 view 在主线程逐帧构建；窗口 API（如 `SetTitle`）会 hop 到主线程队列——**帧内同步调用窗口 API 必然死锁**（见 `syncTitle` 注释）。后台 goroutine 通过 `post`（= `win.Update`）回主线程；`App.Path` 只加锁读配置不 hop 队列，线程安全。
- **git 写操作**：进程内写互斥 + `index.lock` 撞锁退避重试——应用暂存/还原/revert 与外部 git 写（IDE 提交等）并发时会撞锁。读命令统一 `GIT_OPTIONAL_LOCKS=0`：status 不再机会式写 index——这份写入既与外部 git 撞锁，又会被文件监听当成事件驱动「采集 → 写 index → 提示 → 再采集」自激励回环（决策坑 6）。
- **watch 刷新口径**：可归属的目录级提示触发仓库重采（在途去重，落地后补采）；"." 全量提示只做打开内容/目录列表的读-only 重载，不触发重采集——它无法归属到仓库，根仓库 `.git` 的目录项变化恰以它到达（决策二十三）。仓库集合变化由 15s 兜底扫描覆盖，.git-only 变化由焦点刷新覆盖。
- **测试**：`ui.NewTester` 无窗口渲染视图直接断言（Go 单测级，秒级）；异步工作经 `loadAsync` 管线——headless 下同步执行避免竞态。
- **挂载契约**：内容必须在 `Children` 闭包内创建，闭包外建的元素不会挂载。
- **有状态控件**：Tabs / Segmented / Combobox / TextInput / Split / 两棵树构建前统一加 `c.Key`，否则重建后状态错乱。
- **tab 重排与重命名**：重排在帧末 `flushTabOps` 按 `*workspace` 身份落地（关闭会改下标，索引快照不可复用）；重命名在标签内用 `TextInputBase`，失焦提交延迟 `tabRenameBlurDelay`——按下别的控件时释放还没到，立即收窄 tab 会让点击落空。
- **tab 自动配色**：规则存 `config.json` 的 `tabGroups`（应用级），匹配整条 work tab 根路径，不自动上溯祖先；`*` 单层、`**` 任意层（含 0 段，故 `/**` 含自身），分段匹配用 `path.Match`，不引第三方 glob。手动色/显式 `none` 优先于规则；规则间字面段多者更具体，同段数 `**` 少者更具体，再比字面字符，最后按添加顺序。预填当前根路径时按字面转义 glob 元字符。规则色不写 session，改规则即时影响既有 tab；加载时清洗手改配置与旧会话的非法色键。
- **全局 diff 查看偏好**：`store.Config.Diff`（config.json，归 application、所有 tab 共享）只有三个值：统一/分栏、展开未修改、目录入口的「查看 diff」；打开 diff/文件只读配置，显式切换控件才写内存并同步落盘。history 详情与主 diff 共用布局值。无配置文件/损坏/非法 layout 按默认值（统一、折叠、不勾选）。
- **模型变更收尾**：扫描与 watch 合并落到 `applyChangedModel`——先重建派生（`changeByAbs` 决定「查看 diff」分流），再让打开中的 diff 跟随模型（`reconcileOpenDiff`：同分区不动、分区改变 `adopt` 后重读、目录入口改动消失回落只读、否则关闭），最后重建侧栏行。`git.CollectChangesChecked` 返回读取失败的仓库，失败仓库沿用上一版条目，避免瞬态 git 错误被当成「改动消失」。
- **全部 fetch 进度**：`git.FetchReposProgress` 在后台按仓库回调 start/done，回调经 `ws.post` 回主线程更新 `fetchAllPane`；`applyResults` 再用最终结果校准（防漏/防重）。模态关闭不取消后台 fetch；失败在模态内展示，模态已关时回落错误弹窗。
- **通用模态**：`dialog.go` 的 `showDialog` 统一标题/副标题、分隔线、正文与底部动作；`dialogCard` 统一正文滚动卡片（Surface + 内边距，右侧留 14px 给覆盖式滚动条），错误弹窗与 fetch 进度模态共用。
- **工作区页三栏**：diff 列表（左）｜主区（中）｜目录树（右）——外层 Split 的 size 是左栏，内层经 `SplitSecond` 把 size 绑到右栏；两栏各有一条面板头行（归属标识 + 范围统计 + 布局图标按钮），统计因此不进顶栏。顶栏导航（工作区/提交历史）与搜索/fetch/刷新动作靠左，完整路径用分组线隔开后随其后，避开窗口右侧控制按钮。目录树根层随扫描就位（`applyScanState` 触发 `loadDir`），watch 的目录重读不再有模式门控；根层读取失败不覆盖缓存，右栏报错并在下一次扫描重试。
- **全局搜索浮层**：`searchOverlay` 声明窗口级快捷键 Ctrl+Shift+F（焦点在任何位置都能唤出）；`ui.Modal` 自带 Esc/点遮罩关闭并在 `Dismissed` 帧回调，宿主在该帧走 `closeSearch` 全清。范围固定整个工作区（全部仓库），改动文件命中的 git 状态经 `changeByAbs` 查表附加；点中结果走 `closeSearchOverlay` 只收起浮层、保留词与结果（多命中连看），输入新词才整体重置。

## 参考文档

- MyGo 指南：<https://mygo.egoist.dev/llms.txt>（每页加 `.md` 是 Markdown 版）
- MyGo 组件文档索引：[docs/context/mygo-ui-docs.md](context/mygo-ui-docs.md)
