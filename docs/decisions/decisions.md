# zhimareview 决策记录

2026-11-15 起，经 grilling 钉死后实施。

> 2026-12-07：UI 层迁移到 MyGo 1.0.0-beta.4（retained/signal）。文中 0.11 时代的
> `c.Key`、列表 `Changed()`、帧内入队/flush 等描述属于历史决策背景，当前实现以
> `docs/architecture.md` 为准。
>
> 2026-12-08：依赖升级到 MyGo 1.0.0-beta.6；beta.5/6 是稳定性修复，无 API 迁移。
>
> 2026-12-11：依赖升级到 MyGo 1.0.0-beta.11；beta.7–11 无本项目所用 API 的
> 破坏性变更。tab 拖拽排序与关闭钮改用框架 `TabsBase.Reorder`/`OnClose`；
> 统一/分栏切换复用同一 `DiffState`（beta.7 修复重挂绘制），内容变化仍换新
> 状态以重置会话态（2026-12-30 修订：内容变化改为复用同一 `DiffState` 并
> Reset 两侧缓冲保留滚动/展开/选区，见顶部同日条目）。`go build`、`go vet`、`go tool mygo vet`、
> `go test -race ./...` 与 `go tool mygo build` 均通过；窗口内渲染与交互需人工冒烟。
>
> 2026-12-13：依赖升级到 MyGo 1.0.0-beta.12；无本项目所用 API 的破坏性变更。
> `go build`、`go tool mygo vet`、`go test ./...` 通过。全量测试暴露的 4 个
> 失败经 beta.11 A/B 对照确认为既有 Windows 环境问题（夹具缺 autocrlf 钉死、
> home 展开期望未归一、分页断言依赖视口行数），已一并修复，与升级无关。
> 窗口内渲染与交互需人工冒烟。
>
> 2026-12-14：依赖升级到 MyGo 1.0.0-beta.13；无本项目所用 API 的破坏性变更。
> 同时收拢三处自写控件：项目卡 pull 分裂按钮改用 `ui.SplitButton`（分段、键盘
> 焦点与无障碍语义归框架）；分组标题改用 `ui.List.Header`（滚动时钉在顶部，
> 标题行不进键盘选区，箭头改为可聚焦按钮保留开合入口）；全局搜索输入框改用
> `ui.SearchField`（放大镜/清空钮/Esc 清词归框架，清空钮随词出现，Esc 语义改为
> 先清词、空框再关闭）。`editor.WrapIndent`、`DiffState.ScrollX` 等 beta.13
> 新能力暂未使用。`Grow(1)` + `FitContent` 在 beta.13 仍复现撑高，提交详情继续
> 不叠加 Grow。`go build`、`go vet`、`go tool mygo vet`、`go test -race ./...`
> 与 `go tool mygo build` 均通过。窗口内渲染与交互需人工冒烟。
>
> 2026-12-19：依赖升级到 MyGo 1.0.0-beta.14；无本项目所用 API 的破坏性变更。
> 用框架新能力收拢三处自写逻辑：内容重建前的常驻 focus sink / `blurContent`
> 与详情焦点守卫删除（beta.14 在 Dynamic/Show 清理旧内容前先移出焦点，
> #3907/#3906；对应 Tester 崩溃回归测试继续通过，但 A/B 下 beta.13 禁用
> `blurContent` 该用例也未复现崩溃，Tester 无法证明旧崩溃路径，真实窗口
> 行为 unverified）；diff 头部展开状态删除 `diffv.expand` /
> `expandSig` 手工镜像，图标与文案直接绑定 `DiffState.Expanded()`（含分隔条
> 分步展开的真实展开态，全局偏好仍决定新会话初始态）；搜索结果打开 diff
> 的定位从构建期 `ViewportHeight()>0` 守卫 + `invalidate` 改为
> `ui.AfterFrame` 在首帧布局后按真实视口滚一次。顺带删除 beta.4 迁移遗留的
> `tabGroups.deletePath` 帧内暂存（1.0 交互回调本就在构建结束后执行）。
> beta.14 的 `DiffState.IgnoreWhitespace` / `NoCaretFind` / `BarOpen` /
> `Flagged`、编辑器 `Minimap` / `BracketColors` / `KeepFoldMarkers`、Markdown `Headings` / `Menu`、`s.HitSlop`、
> `Split.LimitsFunc`、`FocusInOverlay` / `PopoverMenuOpen` 等新能力暂未采用。
> `go build`、`go tool mygo vet .` 通过；`go tool mygo migrate-ui .` 只把
> `dirpicker_test.go` 的旧式单行改写排版规范化。全量测试暴露的 4 个跨平台
> 问题一并修复：`normalizeDirPath` 不再依赖 `filepath.ToSlash`（macOS/Linux
> 下不转 `\`，改显式把反斜杠转 `/`）；dirpicker 测试的全选用平台快捷键
> `ui.Cmd` 而非 `ui.Ctrl`；`TestSSHOutput` 期望值经 `filepath.EvalSymlinks`
> 归一（macOS `/var` 临时目录是 `/private/var` 软链）。
> `CGO_ENABLED=0 go test ./...` 全通过，焦点/diff 定位相关用例 `-race` 通过。
> 窗口内渲染与交互需人工冒烟。
>
> 2026-12-23：依赖升级到 MyGo 1.0.0-beta.15。迁移被移除的 `Tester.Access`：
> 改用 `AccessAll`（`Label`→`Name`，`Bounds` 直接是 `ui.Rect`），提交详情
> 高度测试改按 `UnclippedBounds` 断言布局高（`Bounds` 是滚动裁剪后的可见
> 界，过滤条件同步对齐，避免视口外元素被误滤）。Tester 验收补
> `StaticEffects()` 断言（`assertNoUntracked` 更名 `assertTesterClean`）；
> `migrate-ui` 预览 0 TODO，仅修 `history_test.go` 一处缩进错位闭括号。
> beta.15 的 `List.Toggles` 是多选勾选语义，不适用侧栏行内披露三角；
> `RowLabel` 跟随信号与搜索行「静态 label 即 a11y 有界预览」的设计冲突，
> 均不采用。新增 `e2e_automation.go`（`-tags e2e` 挂 automation 插件），
> 真机冒烟脚本化：目录选择器、工作区扫描、diff、统一/分栏、左栏视图
> 切换、右栏收起、提交历史与设置模态全部通过，此后升级验收可复跑。
> `go build`、`go vet`、`go tool mygo vet .`、`go test ./...`（含
> `CGO_ENABLED=0`）通过；applog 轮转与 fsx ssh 两失败经 beta.14 A/B
> 对照确认为既有 Windows 环境问题（文件锁、PATH 无 sleep），与升级无关。
>
> 2026-12-26：依赖升级到 MyGo 1.0.0-beta.16。破坏性变更（`NumberInput`/
> `DecimalInput` 返回类型、`SplitElement.Label` 返回 `*SplitElement`）均未
> 涉及本项目所用 API；`go tool mygo migrate-ui .` 预览 0 TODO（列出的 47
> 个文件仅行尾差异，无源码变更）。beta.16 新能力（`DiffState.GutterMarks`、
> overview ruler、编辑器背景透明、`NotificationOptions.Actions`、
> `For`/集合的 `Equal` 比较等）暂未采用。新增主线程信号读写检测由
> Tester/运行时覆盖，`go build`、`go vet`、`go tool mygo vet .`、
> `go build -tags e2e`、`CGO_ENABLED=0 go test ./...` 通过。窗口内渲染与
> 交互需人工冒烟。
>
> 2026-12-28：依赖升级到 MyGo 1.0.0-beta.17。beta.17 无本项目所用 API 的
> 破坏性变更（文档差异集中在编辑器补全/悬停主题重建、菜单高亮色
> `MenuHighlight`、对话框默认间距缩放、diff 复制标记、输入 `DragAxis`
> 多参、Markdown HTML 锚点、主题调色板 22 色与测试字体重置）。
> `go tool mygo migrate-ui .` 报告 `nothing to migrate`；`go vet ./...`、
> `go tool mygo vet .`、`go build -tags e2e ./...`、`go test ./...` 与
> `CGO_ENABLED=0 go test ./...` 全部通过。beta.17 新能力暂未采用。
>
> 2026-12-30：依赖升级到 MyGo 1.0.0-beta.19（beta.18 + beta.19）。破坏性变更
> 仅 `ui.FindBar` 返回 `*FindBarElement`、`ui.TimeInput` 返回
> `*TimeInputElement`，本项目未使用这两项；`klauspost/compress` 随框架升到
> v1.20.5。`go tool mygo migrate-ui .` 暴露 `search.go` 把 `ui.Current()`
> 以参数 `*ui.Context` 传给 `onSearchQueryChangedWith`（1.0 的 `After` 改由
> 框架内部取当前上下文，`migrate-ui` 会把调用改成无参并留下 TODO）；删掉
> 这层传参，`scheduleNameSearch` 仅在 `ws.post != nil`（真实窗口队列）时取
> `ui.Current()`，测试直调保持同步路径不依赖窗口上下文。beta.18/19 的
> `FindBar.Focus`、`TimeInput` 分段样式、`DragWhere`、diff 右键菜单
> `DiffView.ContextMenu` 等新能力暂未采用。`go vet ./...`、
> `go tool mygo vet .`、`go build -tags e2e ./...`、`go test ./...`、
> `CGO_ENABLED=0 go test ./...` 与 `go tool mygo build -skip-dmg` 全部通过。
> 窗口内渲染与交互需人工冒烟。
>
> 2027-01-01：依赖升级到 MyGo 1.0.0-beta.20。破坏性变更仅 `ui/markdown`
> 的 `Options.LoadImage` 签名（`func(string)` → `func(context.Context, string)`）：
> `mdview.go` 的 `loadImage` 加 ctx 参数，入口处取消即早退（SFTP 读取贵）；
> 框架新增的 6 worker 并发上限与 128 MiB LRU 解码缓存免费获得，本项目无
> 对应自制件。`go tool mygo migrate-ui .` 把 `notify*`/`dismissNotice`
> 六处调用点连同定义改写为「去 `*ui.Context` 参数、函数体内 `ui.Current()`」
> ——已整体回退并确认为工具误报：它对本包内所有带上下文参数的函数套用
> 1.0 组件规则，但 `notify*` 不是组件，调用点含原生应用菜单（框架分发
> Click 不推入窗口上下文，`ui.Current()` 会 panic）与 headless 同步路径
> （无窗口，需 nil 安全跳过）；显式穿参正是 migration.md 的官方口径
> （goroutine/线程外先捕获再 Post）。后续升级再遇到这 6 条 TODO 直接
> 忽略，不落 `-write` 后的改写。框架补丁盘点：坑 11（选区显式空值起步，
> 已收敛在 `newSelList` 唯一构造点）、坑 14（Grow 契约）、dirpicker 选区
> 跟随滚动（列表不拿焦点的设计选择）与 menudot（原生菜单 PNG 图标）均非
> 可撤补丁，beta.20 变更清单无对应修复。`go vet ./...`、
> `go tool mygo vet .`、`go build -tags e2e ./...`、`go test ./...` 与
> `CGO_ENABLED=0 go test ./...` 全部通过。beta.20 的内联控件高度对齐
> （#4970）、Windows IME（#4969/#5038/#5050）、剪贴板 TYMED_HGLOBAL
> （#4946）、SVG CSS/虚线修复与列表布局修复需窗口内人工冒烟。

2026-12-31（左栏头行改两档分段 + 上下文开关）：左栏头行由三档分段
`diff树 / diff列表 / 目录` 改为两档 `差异 / 目录`；分段右侧是当前视图的
上下文开关——差异视图为列表图标开关（lucide list，无文字，按下平铺列表、
松开层级树，只写 `tree.layoutSig`，无障碍 Label「diff 布局」），文件视图为 flat
图标开关（lucide folder-minus，目录加/减号表示收起中间层级，无障碍 Label
「flat 模式」）；两者都是 `ui.ToggleBase`（无边框、无底色）的 icon toggle，
无文字按钮，按下只把图标换成 Accent 色，hover 换成正文色。两档分段只
跟随 `leftView`，`leftModeSig` 取值
收敛为 `leftModeDiff / leftModeFiles`；`setTreeLayout` 不再连带写分段信号。
两个开关共用 `leftHeaderIconToggleStyle`（按下态、尺寸、hover 同一份），分段
整框与右侧开关共用 `leftHeaderControlH`（`RowH - Space(0.5)`）同高同顶边，窄栏
仍完整落在 30px 头行内。该条取代 2026-12-21 修二十六/二十七与 2026-12-30
条目里「三档控件」及「flat 在三档左侧」的口径。测试见
`TestLeftSidebarViewSwitch`、`TestSidebarLayoutToggle`、`TestDirFlatToggleButton`。

2026-12-30（SVG 预览、滚动保持、目录单链压缩）：三项定版并落地。① SVG：文件查看器与主区 diff 对 `.svg` 按图片预览（扩展名优先分流，文本形态 SVG 不进源码/文本 diff）；`decodeImagePreview` 统一解码（`ui.ParseSVG` 取 `Unsupported()` 列表，其余 `ui.DecodeBitmap`，Markdown 共用），`zoomImageView` 改吃 `ui.ImageSource` 并以官方 `Image` + `Pose` 渲染/缩放（SVG currentColor/深浅主题由框架处理）；文件图片区与 diff 每侧图片列底部在 `Unsupported()` 非空时显示「不支持的特性：…」，空时隐藏整行；本地与 SSH 走同一读取、判定、解码、刷新与错误口径。② 滚动保持：内容变化不重置阅读位置——只读文本复用 `editor.State` 并 `Buffer.Reset`，主 diff 复用 `DiffState` 并 Reset 两侧缓冲（按行映射滚动/展开/选区），提交历史详情外层 `ScrollView` 用按提交 hash 持有的 `ui.ScrollState`（同提交重挂/切布局保留、换提交回顶），Markdown 预览沿用会话级 `ScrollState`；同内容重读早退，图片内容变化仍归位缩放。③ 目录列表：默认 flat 模式把单目录链压缩成一行（可见条目恰好只有 1 个目录且无文件时并入，遇空目录/文件/多条目/未缓存/失败停止；标签用真实 `/` 拼接，不做 Java 包名点号或源码根特判）；行 id 用链首保稳定、abs 用链末端（右键复制/暂存作用于末端）；整链展开/收起，收起保留已解析的 `a/b/c` 标签，链中间目录记 expanded 供刷新目标/定位/切模式；根下只有唯一目录且无文件时首读自动展开链并续加载，用户显式收起后刷新/切回不再重开；文件视图头行新增 `flat` 按下态开关（默认按下；松开回到原有逐级分行展开，保留展开层级；2026-12-31 起位于两档分段右侧）；链推进统一走 `advanceDirChains`，隐藏视图/断线/失败/换根作废时停止，显式入口可重试失败层一次；SSH 与本地同管线、刷新覆盖链上各级。该条取代 2026-11-16 五次决策中「目录树默认全收起、单链压缩仅改动树/搜索树」的旧口径（改动树/搜索树行为不变）。测试见 svg_preview_test.go、scroll_keep_test.go、dirchain_test.go。

2026-12-28（项目卡分支行）：分支行顺序调整为分支图标 + 分支名 + 待拉取数
（behind ↓）+ 待 push 数（ahead ↑）+ `N 个变更`（原「N 处改动」，零为
「无变更」；项目区头行与 tab tooltip 同步改「个变更」）；上游已删除不再
显示文字，分支名（含图标）标红，说明放进现有 tooltip。分支行全部跟在分支
名后、不再右对齐贴行尾；长分支名收缩截断，计数保持可见。该修订取代此前
「操作状态徽标占用 upstream 位，改动总数常显」口径。

2026-12-28（远程操作反馈）：项目卡 fetch/pull（含全部 fetch）的反馈重新
落点——全部 fetch 不再开进度模态，头行按钮运行中禁用，各项目卡 fetch 按钮
在整个批量期间禁用转圈；批量结束不显示「完成」。单仓库 fetch/pull 在途时
对应按钮（fetch 或 pull 主体）禁用转圈，不显示「fetch 中…」徽标；全局串行
互斥保留。失败信息不再弹错误弹窗，也不显示文字徽标：写入 `projects.opErr`，
在项目名右侧显示错误图标，hover 展示完整失败正文（卡片选中区 tooltip 同步
携带以便读屏）；手动刷新/下一次成功操作清空。全部 fetch 的 `fetchAllPane`
只保留批量状态与进度结果（无 openSig/open/modal 壳），`fetchAllDialog` 与
逐项进度 UI 删除。该修订取代二十一次决策中「全部 fetch 进度模态/失败回落
错误弹窗」及后续「运行中重开进度模态」条目。

2026-12-28（提交历史范围）：`internal/git/history.go` 的 `LogCommits` 由
`git log --all` 改为 `git log HEAD`——提交历史页与提交搜索只覆盖当前检出
分支（HEAD 可达）的提交，其它分支未合并的独有提交不进入列表；detached HEAD
沿用 HEAD 祖先链。unborn 仓库（HEAD 尚无提交）`git log` 非零退出，经
`rev-parse --verify HEAD` 判定后返回空历史（界面显示「没有提交」），不按读取
失败弹窗；非 git 目录/损坏仓库（其它退出码）仍按读取失败上抛。提交行仍显示
`%d` 引用徽标（指针指向该提交的分支/标签），merge 筛选项与分页/搜索管线不变。
README、docs/architecture.md 与本文件的显式偏差列表同步。

2026-12-29（Markdown 预览链接交互）：链接导航统一改为按住 Ctrl/Cmd + 左键
点击才触发，普通左键点击不跳转（`handleLink` 返回 true 吞掉官方组件默认
行为：不打开文件、不滚动同文档 `#锚点`、不打开外部 URL，点击留给文本选择）；
无窗口上下文（headless 直调/单测）时按修饰键已按住处理，保持旧语义。按住
Ctrl/Cmd 悬停链接要立即显示目标提示：`markdownPreview` 用 `ui.Themed` 绑定
`c.Modifiers()`，修饰键按住时把主题 `TooltipDelay` 置负（框架视为 0 延时），
未按住保持默认 0.6s 延时。已知框架边界：先悬停再按修饰键不会立即刷新已
等待的提示（beta.17 `ModifiersChanged` 不重算 tooltip 计时），需先按住
修饰键再移入/悬停链接；键盘激活链接的 `Modifiers()` 为 0，同样被吞掉。

2026-12-29（远程 tab 重启恢复与认证取消）：重启恢复的远程 tab 在认证/建连
完成前保持 `work` 态与根目录展示名（`holdRestoredRemote`，用户重命名仍优先），
不再切回选择态变成「新标签页」，会话也持续包含该 tab（取消后关窗也不丢）。
取消密码模态或提醒模态都只收起模态，工作区留 `connDisconnected` 空状态
并显示「连接已断开 / 重新连接」；顶栏刷新与「重新连接」按档案重新拉起
密码模态或重连（根规格无法解析则打开手动连接模态）。重启恢复首次连接成功
（`transportGen == 0`）走 `applyRemoteRoot` 重置根状态，运行期断线重连仍走
`resumeRemoteRoot` 保留会话；该修订取代 2026-12-20「恢复失败取消关 tab」的
出口。2026-12-30 再次修订：重启恢复不再自动弹密码模态，密码档案先保持
断线空状态等用户点击重新连接或刷新；密钥档案主动尝试一次，失败留断线空状态。

2026-12-30（断线提示收口与密码框聚焦）：断线状态只在主区空态提示
（「连接已断开」+「重新连接」，重连中只留 spinner）；移除顶栏连接状态
徽标（重连中… / 连接已断开 / 重新连接）与左侧 diff/目录栏的断线提示——
左侧空态走普通「没有找到 git 仓库 / 无改动 / 空目录」。断线期间
`loadDir`/`reloadDirs` 短路不发起注定失败的读取，重连落地
`resumeRemoteRoot` 经 `ensureDirView` 恢复目录视图（缓存缺失也能首读）。
弹出密码认证连接模态时密码输入框自动聚焦：初始即密码方式（已保存密码档案
/ 预填密码重试）经 `AutoFocus`，从密钥方式切到密码方式时经 `AfterFrame`
显式 `Focus`（初始隐藏元素 AutoFocus 不生效）。

2026-12-30（取消自动重连/自动弹窗，用户决策）：重启恢复的远程 tab 不自动弹
密码模态或恢复失败提醒（仅根规格无法解析仍弹提醒交代原因）：密码档案先保持
`work` 断线空状态与根目录名，等用户点主区「重新连接」或顶栏刷新后再打开
预填密码模态；密钥档案与无档案旧记录后台主动拨号尝试一次，成功直接进入
目标根，失败保留断线空状态等用户手动重连（不弹窗、不重试）。运行中连接
失活不自动退避重连（密钥与密码档案一致），直接落 `connDisconnected` 空状态
等用户操作。手动重连为单次尝试：密钥档案每次点击发起一次拨号，失败回落
断线态等再次点击（不自动重试）；密码档案打开预填密码模态；缺失/取消后仍
留空状态。首次连接成功（`transportGen == 0`）走 `applyRemoteRoot`，运行期
断线重连走 `resumeRemoteRoot` 保留会话。取代 2026-12-23 的密钥远程指数退避
自动重连口径。

2026-12-23（连接生命周期）：诊断 5cf4b576 暴露「SSH 静默断链后应用永不重连，
8 小时每 15s 重试失败、模型被清空、错误反复弹窗」。归属源定案：死链检测归
传输层（`fsx.SSH` 的 `Done()`：`client.Wait()` + keepalive 判死主动 Close），
重连编排归 workspace（`transport.go`），失败呈现归各 apply 守卫与断线态，
「扫描失败 ≠ 没有仓库」归 `FindReposChecked` + 扫描落地段。断线后不自动
重连（2026-12-30 用户决策取消 2026-12-23 的密钥远程指数退避自动重连；
密钥与密码档案都直接落断线态等手动），成功后同根恢复会话
（`resumeRemoteRoot`），不重走重置路径。断线期间
轮询短路、读失败不弹窗；手动重连中主区空态只显示 spinner，断线态
主区空态显示「连接已断开 + 重新连接」（2026-12-30 修订：顶栏徽标与左侧栏
重复断线提示移除，连接状态只留主区空态）。
设计见 docs/context/ssh-reconnect.md，BDD 见 bdd-ssh-remote.md。
同日两项用户决策：断线态顶栏「刷新」= 手动重连（刷新的语义是重新拉取，
先要连上；切 tab/窗口聚焦的自动刷新直接跳过）；SFTP 终态失活
（`sftp.ErrSSHFxConnectionLost`，pkg/sftp 首败即标记连接关闭）在读失败落地
时立即按断线处理进入重连，不等 keepalive 判死（最长约 107 秒）；裸 EOF/exec
错误仍走 keepalive，避免把单条会话错误当断链。

## 项目定位

唯一动机：**同时看多个根目录**。界面形态 native UI（无 webview，启动即开窗）。
窗口形态已从初版的多窗口（每窗一个根目录）收敛为**单窗口多 tab**——tab 条
自绘在标题栏区，tab 即项目容器，本文件后续决策均以单窗多 tab 为前提。

## 已钉死的关键决策

- **左栏文件视图切换与右栏项目卡收起（2026-12-21，修订二十六/二十七次决策）**：
  工作区页左栏改为 diff 视图（默认）与文件列表视图二选一，头行右上角图标切换
  （文件/diff 互斥，图标表达期望结果而非当前视图：diff 视图显示文件图标、文件视图
  显示 diff 图标，tooltip 指向目标）；diff 内原有树/列表布局图标保留且可反复点击。文件列表视图不显示时完全不挂载（`ui.Show` 只执行激活
  分支，不建列表/空态/信号订阅），目录首读与 watch/poll 重读按激活态收口
  （`dirViewVisible`/`ensureDirView`/`dirReloadTargets`）：默认 diff 与提交历史页
  不读目录（`dirViewVisible` 含工作区页判定 `mainTab == 0`），切到文件视图时
  首读根或按 `dirReloadTargets` 刷新根与已展开缓存目录（根带失败标记的旧缓存
  也刷新；根加载在途时仍刷新其余已展开缓存目录），隐藏期间不读盘，从历史页
  返回工作区经 `enterMainTab` 调 `ensureDirView` 统一刷新；可复用的目录
  缓存/行/状态聚合仍由 `dirPane` 统一维护，共享 `changes` 派生不按视图复制
  （不是无脑全关数据逻辑）。文件列表视图只在工作区页，历史页不涉及（保持提交
  列表/详情，删除「历史页点文件自动切回」旧行为）。右栏只剩项目卡，跨两页常驻；
  顶栏「工作区 / 提交历史」那行最右新增图标按钮（文案随状态「隐藏项目栏/显示
  项目栏」），同步镜像 `rightCollapsed` 并写独立 `rightCollapsedSig` 绑外层
  `Split.Second().Collapsed(...)`
  （隐藏右栏与分隔条、保留 `rightSizeSig` 宽度，展开恢复原宽度）；右栏内容再套
  `ui.Show(!collapsed)`，收起时卡片子树不挂载（卡片 Watch/状态补读停止），展开
  重新挂载并保留 Go 侧状态（当前项目/滚动/结果）。去掉项目卡与文件树的上下
  Split 与 `projects.splitSig`，项目卡占满右栏高度。历史页仍共享同一顶栏收起
  按钮。同日补充：diff 列表文件行右键「在文件列表中定位」——切左栏到文件列表，
  按 `dirFileChain` 展开祖先并按需加载/刷新目录，目标行出现后 `List.ScrollTo`
  居中并选中该行；不打开/不关闭主区 diff，文件树自身菜单不重复，git 状态 D
  不提供入口；父目录刷新落地前不消费旧缓存行，祖先读取失败优先于旧行清
  pending，父目录刷新后仍不存在、换根/切回 diff 时清 pending。
  BDD 见 docs/context/bdd-sidebar.md。
- **日志、设置与诊断（2026-12-21）**：默认开启落盘日志到
  `mygo.App.Path(mygo.PathLogs)/zhimareview.log`（JSON Lines + slog），
  自写按大小/备份数/天数/gzip 轮转（不引 lumberjack 等第三方依赖），
  配置存 `config.json` 的 `logging`（`enabled` 缺省 true、`level` 缺省
  info），顶栏设置入口与应用菜单「设置…」打开应用级模态，展示日志路径并
  管理开关/级别/打开文件夹/导出诊断包；错误弹窗生成 8 位 `err_id` 进日志
  与弹窗，复制诊断信息。隐私硬规则：不记密码/私钥/token/环境变量/配置/
  会话/known_hosts/文件内容，路径与主机用 8 位哈希假名，错误文本脱敏截断。
  崩溃输出以 `debug.SetCrashOutput` 覆盖为 0600 `crash.log`（>1 MB 启动
  截断）。失败日志用「首次+冷却+恢复」状态转换避免 15s 轮询刷屏。理由与
  来源见 docs/context/logging-best-practices.md，验收见
  docs/context/bdd-logging.md。
- **单窗口 + 单实例**：全应用唯一窗口（`TitleBarHidden` 保留红绿灯）；
  再次启动不另起进程，只把已有窗口带到前台（`RequestSingleInstanceLock` +
  `OnSecondInstance`，见 main.go）。最后一个 tab 关闭回选择态，不退出应用。
  替代初版「无主窗口：每窗自带选择态、二次启动开新窗、最后窗口关闭即退出」
  的多窗口模型。
- **标题栏统一高度（2026-12-27）**：`WindowOptions.TitleBarHeight` 固定
  `tabBarH=32`，三平台一致（Linux 不跟随 GTK header bar 主题自然高度偏高）；
  全屏/无系统按钮时 `TitleBar` 为零值，仍以同一高度兜底。右侧滚动箭头、＋、
  tab 关闭钮与图标留白按实际标题栏高度相对 32 等比缩放。
- **diff/代码查看/Markdown 接官方组件**（2026-11-15 二次决策，替代最初的「diff 自研」）：
  `ui/editor` 子包（v0.9.0 已含）的 `DiffView`/`View`/`ParsePatch` 与 `ui/markdown` 的
  `View` 覆盖了自研 LCS diff、三态语法高亮与 Markdown 解析的全部能力且更强
  （词级高亮、折叠上下文、内置查找、per-language 词法、GFM+本地图片）。
  自研三件与 `internal/diff` 已删除；保留的定制点是还原按钮：`RenderHunkActions`
  自绘「还原此块」按 `DiffHunk` 行号落盘（组件自带 Revert/Keep 只改内存缓冲，
  会与磁盘脱节）。
- **侧栏树接原生选区**（2026-11-15 三次决策，替代「自绘选中高亮」过渡方案）：
  改动树迁 `ui.Outline` + `Prefix`（原生选中、↑↓ 选行、←→ 收展，Prefix 保持
  紧凑缩进+箭头样式）；目录树保持拍平 List 架构（懒加载不动），换 `ListState`
  原生选区（Selected/Key/Label + `Rows(ListRow)` 行样式），目录行展开箭头是
  行内独立小按钮（吃掉该点击=不改变选中，Finder 披露三角语义）。行的可点动作
  一律走列表 Changed 回调，行内不放整行按钮。有状态控件构建前统一加 `c.Key`
  （Tabs/Segmented/Combobox/TextInput/Split/两棵树）。
- **目录选择**（2026-12-17 修订，替代「系统对话框 `mygo.Dialog.Open{Directory:true}`」）：
  应用内自定义选择器（dirpicker.go，模态走 showDialog 骨架），目录读取一律经
  `internal/fsx` 传输抽象（本地实现包 `os.*`）——SSH 远程浏览换实现不动选择器，
  是远程支持计划的第一片（BDD 见 docs/context/bdd-dirpicker.md）。可见口径与
  目录树共用 `visibleEntry`（symlink 不解析、.git 不展示），不在选择器里另立规则。
- **SSH 远程只读浏览**（2026-12-17，远程支持计划第二片，BDD 见 docs/context/bdd-ssh-remote.md）：
  目录/文件读取走 `fsx.SSH`（SFTP），新直接依赖 `github.com/pkg/sftp`（`x/crypto` 由
  间接转直接）。边界钉死：认证只做密码 + 默认密钥（agent 因 Windows 管道需额外
  依赖不做，加密私钥口令明确报错）；密码不落任何状态，密码型远程重连必须再过
  连接模态（2026-12-17 修订：重连失败自动打开连接模态并预填目标，成功后直接
  进入目标根，不落死端错误弹窗）；unknown-host 指纹确认的信任仅本次连接、
  不写 known_hosts；主机密钥
  记录不符（轮换）经用户显式确认后更新 known_hosts 记录并连接（2026-12-17 补充，
  用户决策：二次确认后由用户决定，替换最初的「不匹配一律拒绝」）；远程下不启动
  watch 与 git（状态/diff/历史/搜索按无仓库空态，后续切片接 git-over-SSH）。
  会话/最近列表的远程根编码为 `ssh://` 规格，凭据永不编码在内。
  2026-12-18 切片 3/4 补充：远程 git 与写操作全面接入（见 architecture.md
  切片 3/4 条目）；远程 tab 的配色规则匹配**剥掉 ssh:// 前缀的远程路径**
  （用户按远程路径写规则，与本地目录规则同语义）。
  2026-12-20 修订（用户决策）：重启恢复的远程建连失败（含根规格无法解析）
  先弹「无法恢复远程工作区」提醒模态交代原因——[重连] 转连接模态（目标
  预填、pendingRoot 续接、类型化错误原样转交）；[取消] 的出口已于
  2026-12-29 修订为只收起模态留 work 空状态（见下方同日条目），不再关 tab；
  选择页入口（最近列表点击）失败仍直接开连接模态，那里没有 tab 可关。另：
  连接模态每次打开目标空着起步，不再从最近列表预填（重进远程走最近列表，
  重连失败的预填语义不变）。
- **SSH 服务器档案（2026-12-22，修订 2026-12-17/2026-12-20 SSH 口径）**：
  入口页「连接远程…」打开已保存服务器列表（`ssh_servers.json`，非秘密配置：
  `user`/`host`/`port`/`auth`；`auth` 为 `keys` 或 `password`，无密码字段）。
  身份 key 是规范化 `user@host:port`（host 小写、默认端口归 22），连接成功
  或新建保存时按规范化目标新增或更新档案（同目标去重），支持从列表移除。
  新建连接模态标题「新建连接」，显式选择认证方式（密钥/密码），底部动作是
  **「保存」而不是连接**：保存只校验目标并落档案（密码方式只存 auth，不收集
  密码、不拨号），关闭新建弹窗后回到原地刷新的服务器列表，由用户选择服务器
  再建连；密码模态才收集密码。**密码仍不落任何状态、不做钥匙串与跨操作内存
  缓存**（2026-12-22 用户再次确认：密码连接每次重新输入密码后再选择目录；
  密钥连接自动建连）。选择/最近点击按档案 `auth` 分流：`keys` 自动
  后台建连直达目录选择器或目标根；`password` 不先尝试空密码密钥拨号，直接
  打开密码模态，SSH 地址与认证方式只读展示、不可编辑，只有密码输入框可操作
  （新建/编辑与无档案失败重试仍可编辑）。重启恢复不自动弹密码模态/失败提醒
  （2026-12-30 修订）：密码档案先保持断线空状态，等用户点重新连接或刷新后
  再按此分流；密钥档案与无档案旧记录后台主动拨号尝试一次，失败留断线空状态
  （不弹窗、不重试）（2026-12-22 原口径为重启恢复也自动建连/弹密码模态）。
  无档案旧远程记录连接成功后补建档案；无档案的认证失败预填模态默认切到密码
  方式（已有档案沿用档案认证方式）。
  未知主机确认改为可持久化：勾选「信任此主机并写入 known_hosts」（默认勾选）
  连接成功后写 `known_hosts`，取消勾选则仅本次不写盘；记录不符的更新确认流程
  不变。连接成功后的档案保存失败静默（内存可用，下次显式连接重试）。同日
  模态栈：`modal.go` 的 `modalManager` 统一管理 workspace 级可叠模态（目录
  选择器/服务器列表/连接弹窗/移除确认）的栈序与关闭入口，`mountModal` 统一
  open signal + Watch 回写挂载；打开连接或新建弹窗不再关闭下层服务器列表
  （ui.Dialog 的 layer 栈自然叠放），关闭顶层回到列表；连接成功才关闭两层
  进入选择器/目标根；关闭下层会连带从顶向下关闭上层。列表行去掉冗余行为
  说明，最前面是认证图标（密钥/锁），目标文字紧随其后；行 hover 时右侧浮动显示编辑（铅笔）
  与移除（叉）图标，默认点击整行连接 SSH，图标点击只执行编辑/移除不触发
  连接。编辑复用保存模式预填原目标与认证方式，保存按原身份更新档案（改目标
  时移除旧 key），关闭后回到刷新列表；移除先弹二次确认，取消不改列表，确认
  后才删除档案。BDD 见 `docs/context/bdd-ssh-remote.md`。
- **单文件持久化**：最近目录用 JSON（`App.Path(PathUserData)`），不引 SQLite。
- **设计令牌层 theme.go**（2026-11-15 四次决策）：色调三层 + 字号阶梯 + 行度量收敛为
  `tokens` 结构——主色透传 MyGo `Accent`（观感不变）；状态色 4 个固定中调 hex
  （M 橙 / D 红 / R·C 天蓝 / A·U 绿，恰为框架暗色主题
  Warning/Danger 同款值）；中性色透传框架语义字段；字号 XS10/SM11/MD12/LG13/XL24；
  行高 24、圆角 6/4、缩进 12（目录树原 14 一并收敛）、字母列宽 14。
  颜色经 `s.Palette` 令牌跟随深浅色；2026-12-30 起字号与行度量改响应式闭包
  （见 loadAsync 条目末段），随主题 FontSize/Spacing/Radius 原地更新；`rankColor` 随颜色归属移入主题层（等级仍由 `statusRank` 定义）。
  主色要换成应用专属色时，view 根部 `c.SetTheme(c.Theme().WithAccent(色))`
  一行全局生效（含原生控件）；深浅色切换无需求手动开关。
- **侧栏两棵树统一为拍平行 + `ui.List`**（2026-11-16 五次决策，替代改动树的
  `ui.TreeBase`）：改动树真机整树不可滚，根因是挂载顺序踩了立即模式契约
  （坑 13），树从未真正进入滚动容器。统一基座选 List 拍平：目录树的虚拟化是
  硬需求（真实文件系统任意大），TreeBase 非虚拟化不可回退采用；且「层级/列表」
  切换的列表布局已证明改动数据走 List 可行。两树共用 `sideRow`/`sideRowView`/
  `treeList` 三件套（widgets.go），数据源不同拍平各自做（rebuildChangeRows /
  rebuildDirRows）；数据层 `buildChangesTree` 不动。交互契约保住：branch 行
  点完选区归 -1，已选行可重复点击开合（tree_toggle_test 三次点击契约）。
  明示取舍：TreeBase 的树级键盘导航（←→ 开合、Enter 激活）丢失，键盘与目录树
  对齐（↑↓ + 首字母跳行 + 点击）。滚动回归测试 sidebar_scroll_test.go 钉住
  三视图（改动树/列表布局/目录树）。展开语义（2026-11-16 定版）：**改动树
  默认全展开**（changeCollapsed 只记用户显式收起的目录，缺省=展开，扫描新增
  目录自动展开，收起跨扫描按 id 保持）；**目录树默认全收起**（dirExpanded
  缺省=收起，懒加载不变）。曾做过「展开时自动下探目录链」，两轮边界调整后
  废弃——改为**单链目录压缩**（compressDirChain，GitHub/VSCode 惯例）：无文件
  的单孩子目录链合并成一行 a/b/c（id/聚合取链最深层），仓库节点与文件不参与
  合并；教训：拿不准交互语义时先问「缺省态该是什么」，改缺省比加自动化规则
  简单。（2026-12-30 修订：目录树本身也默认 flat 单链压缩并可切回逐级分行，
  见顶部同日条目；这里的 compressDirChain 仍只指改动树/搜索树。）提交列表行布局（2026-11-16，同日修订）：message+分支徽标合并一列
  Grow 占满剩余宽度，超出省略号；hover 出完整 message 与全部分支（node.Tooltip
  原生提示层）；作者/日期列固定宽、钉在行尾。曾试过「信息列封顶行宽 50%、
  作者/日期紧跟不钉行尾」，拖宽分隔条后省出的空间全部堆成行尾空白且随宽度
  增长——信息列一旦封顶，剩余空间必然无处可去；空隙改落在短 message 与
  行尾列之间（标准 git 列表布局），history_scroll_test 钉住「拖宽行尾空白
  不增长 + 表头行同列对齐」。
- **异步工作统一为管线 `loadAsync`（2026-11-17 六次决策）**：全部「后台算 →
  主线程收」收进 `loadAsync(ws, load, apply)`（pipeline.go）——load 在后台
  goroutine 跑（不得触碰 workspace 状态），结果交 apply 在主线程落地；
  headless 无队列（`post` 为 nil）整条同步，坑 3 的规则从 10 处注释纪律
  变成 1 处实现。缝是 `workspace.post func(func())`（openWindow 绑
  `win.Update`；测试用互斥队列手动排干做第二适配器，pipeline_test 守
  「应用只经队列、恰好一次、load 先于投递、值原样传递」）。在途作废仍由
  各 apply 开头的状态守卫判定——模块只管编组不管同一性，守卫读的是不
  发起新任务也会变的状态（回选择态、选中漂移），key 化表达不了。
  形态两轮定案：先试续延 `work func() applyFn`（work 返回应用闭包），
  否决——两阶段的分界被转嫁给每个调用点手工组装（return 再包一层闭包），
  给返回段起名 applyFn 只是化妆；改回泛型双闭包，分界由模块持有，调用点
  只声明「怎么算、怎么应用」，多返回值的加载用小结果结构体打包
  （scanResult/logResult/detailResult/fileResult，约 16 行一次性代价换
  全部调用点平铺无嵌套）。12 处调用点一次迁完（rescan/openDiffAs/
  runWrite/loadCommits/loadMoreCommits/loadCommitDetail/loadDir/openFile/
  watch 重采/browse/loadRecent）；watch 重采的 headless 分支从「丢弃」
  统一为同步落地（真实窗口行为不变），merge 路径补回归
  TestHandleFsEventsCollectMerge；loadMoreCommits 的分页偏移改为发起时
  捕获（原 goroutine 内读 allCommits 是潜在竞态）。三个例外不迁：watch 的
  事件泵与兜底循环（长驻循环非管线）、chooseDir 的最近目录持久化
  （headless 故意跳过副作用，迁了测试会写真用户数据）、setTitle/
  openNewWindow（窗口 API 调用非状态应用）。**与 ui.Async 的边界
  （2026-12-14）**：`ui.Async` 是视图生命周期内按 key 取值的 memo，source
  变化或组件卸载即取消并丢弃结果；本项目的扫描/历史/搜索/文件/diff/状态
  刷新归 workspace 持久状态，必须跨视图、跨 tab、跨模态开合存活（后台 tab
  的 scan/watch/fetch 不因切走而停），作废条件也不是单一 key（选中漂移、
  关闭、同路径内容变化、分区变化），故继续统一走 loadAsync + apply 守卫；
  仅未来纯视图局部、可随组件丢弃的数据用 `ui.Async`。2026-12-14 补：后台
  load 的 panic 在管线内转成主线程错误弹窗（apply 不执行），headless 同步
  路径仍让 panic 直接失败，借 ui.Async 的 panic 语义但不改状态归属。历史页
  首次/全量加载从 view body 移到切页 Watch 与搜索 OnChange；2026-12-30 起去掉
  view-body `Post` 补丁，统一由 `ws.view` 根部 `ui.Watch` 订阅 `mainTabSig` 与
  `activeRepoSig`（新增 `setActiveRepo` 同步字段与信号，transport/scan 五处写点收口），
  在 `apply`（非组件构建所有权域，`rt.owned=false`）里先同步 `enterMainTab` 再
  `ensureHistoryLoaded`，headless 下 `loadAsync` 同步落地写信号也不报 `OwnedWrites`。
  不订阅 `projects.rev`：`loadAsync` 落地后 `bumpPanes` 会 bump 它，失败重试路径会形成
  加载自激循环。`TestHistoryFirstLoadOutsideViewBody` 守 Tester `OwnedWrites` 为空。
  2026-12-30 补：`loadAsync`/`loadAsyncView` 增加 `ctx` 参数，取消后落地直接跳过 `apply`；
  取消时机收在 `taskSlot`（扫描重扫、换仓库/历史失效、详情切换、打开新文件/diff 或
  `closeDiff`）与 `taskRoot`（`shutdown`），不改成 `ui.Async`（组件卸载即取消与本项目
  跨 tab/切页后台刷新冲突，`NewAsync` 还要求组件视图内创建、headless 直调测试会 panic）。
  必须收尾的任务（写操作、拨号、fetch/pull）显式传 `context.Background()`。
  `internal/git` 只读命令同步提供 `...Context` 透传到 `RunContext`（远程经 `conn.Output`），
  `mapLimitContext` 取消后不再启动排队子进程。
  同日通知契约收口：`notifyError/notifyWarning/notifyTransient/dismissNotice` 显式
  收 `*ui.Context`（删除 `currentUI()` 的 `recover` 兜底）；`application` 在 `view()`
  捕获 `a.uiCtx` 供原生菜单/直调测试等非事件上下文使用，`linkModifierHeld` 在
  markdown `OnLink` 点击回调里直接 `ui.Current()`。`appTokens` 数值令牌改 `func() float32`
  响应式闭包（`Space(n)` 亦返回闭包），由 Style 的 `BindEval` 订阅 `themeSig` 原地更新，
  不再因视图只构建一次而固化字号/行高/间距/圆角/滚动条轨道宽。
  同日评审收口：`setActiveRepo` 在仓库变化时先 `invalidateCommits`（取消三个历史
  槽并复位 loading/清行/前移世代）再 Set `activeRepoSig`，换根处先无条件 `invalidateCommits`
  再 `setActiveRepo("")`，杜绝「裸取消但 apply 被跳过导致 loading 悬挂/旧行残留」；
  搜索 ctx 挂 `rootTaskContext()` 并纳入 `mapLimitContext`；目录重读、目录选择器、
  最近目录、Markdown 图片 stat、链接 stat、diff 回落探测等只读管线统一传 `rootTaskContext()`
  （写操作、拨号、fetch/pull 及 revert 收尾仍用 `context.Background()`）；`loadCaught`
  不在后台 goroutine 读 `ws.closed`，只查 `ctx.Err()` 且投递后主线程落地前复查；
  `RunContext` 取消/超时包装保留 stderr 文本同时 `%w` 包装 `ctx.Err()`。
- **workspace 按视图分区拆解（2026-11-17 七次决策）**：61 字段的共享状态球
  拆为根层 + 四个视图分区（值字段，永远在场）：根层留窗口/会话（win/post/
  mode/root/recent）、扫描模型（repos/changes/activeRepo——两条生产者写入，
  全工作区共享）、横切（errText/mainTab/mdPreview/mdOpts/watch 两件；
  sidebarTab/sidebarSize 于二十六次决策删除）；`ws.tree`（改动树+列表布局）/
  `ws.diffv`（diff）/`ws.hist`（提交历史+仓库下拉——下拉唯一消费者是历史页，从 rebuildDerived
  移入）/`ws.dirs`（目录树+文件查看）。分区类型就近声明在各自视图文件，
  注释写明唯一写点；管线/交互方法仍归 workspace（带父指针的分区方法被否，
  但**纯输入的派生**上分区方法：tree.rebuild / hist.rebuildOptions /
  dirs.rebuildRows，rebuildDerived 只做编排）——数据归分区、编排归根层。
  repoAt/repoLabel 自由函数化（派生纯输入需要模型经参数传入）。
  `newWorkspace()` 收编全部构造：选区初值 -1、缺省分隔尺寸集中一处，
  openWindow 与 37 处测试直构不再各自背诵（坑 11/15 的构造面漏洞关闭）。
  硬约束：纯结构零行为变化（守卫/渲染/管线语义一律不动），四件套验收；
  `ws.diff`→`ws.diffv.open` 等改名经 gofmt -r 批量完成，编译器兜底。
- **侧栏选区收进 selList + treeList（2026-11-17 八次决策）**：坑 11 的
  「sel=-1 起步」与「branch 行点完归 -1」从调用方契约沉进三件套——
  `selList{st ui.ListState; sel int}` 配 `newSelList()` 构造（-1 起步
  有了唯一构造点，三个分区的选区对捆绑旅行，不再各自持 list/sel 两字段）；
  treeList 收 `*selList`、返回 `(row, ok)`：有效点击给出行、branch 行的
  选区归 -1 在模块内完成，三个调用点从「changed+边界判断+branch/leaf
  分支」的同构展开坍缩为按 row.branch 分发（原两处手工归 -1 删除）。
  顺带消除 FP4 点名的脆弱不变量：flat 布局分发改经 `tree.index[row.id]`
  取改动（flat 行 id 与树文件行同构 cf:repo|path|section），不再依赖
  `flat[flatSel]` 的下标对齐，补回归 TestFlatListClickOpensDiff 钉住。
  历史页列表不并入：自成一套的 ui.List（提交行渲染非 sideRow），其 sel
  初值仍由 newWorkspace 覆盖。tree_toggle_test 三次点击契约原样全绿。
- **文件改动索引与等级常量单点化（2026-11-17 九次决策）**：`changeByAbs`
  模型派生索引（abs = RepoPath/Path → *git.Change）随 rebuildDerived 重建
  （两条生产者 rescan/watch merge 都经它，单点成立），changeForAbs 变一行
  查表——fileview 每帧 O(len(changes)) 线性扫（只为决定 checkbox 显隐）
  与 openFile/retargetOpened 的扫描全部消失。同文件多分区的取舍定死在索引
  构建时（buildChangeByAbs）：**工作区侧优先**（unstaged > staged > 其他）
  ——这是「查看 diff」入口的语义，不是状态等级，明确不并入 statusRank
  （并了会改变打开哪个分区的 diff）。状态等级改共享常量（rankMod/Del/
  Rename/Copy/Add/Untracked/Other/None 单点定义于 sidebar.go），statusRank
  与 rankColor 同引常量，theme.go 的数值镜像（case 4/5/3/2）删除。
  走查报告曾建议「树侧/目录侧两套目录聚合合一」，精读后撤回：树侧是
  trie 构建内的结构传播（rel 路径），目录侧是 abs 前缀 map（dirs.rebuildRows
  分区私有派生），结构不同、各有测试钉住，强行合一需路径键适配层，
  成本高于漂移风险。索引指针指向 changes 元素、随更新整体重建，不跨
  更新存活。TestBuildChangeByAbs 钉住多分区取舍。
- **watch 调度收进 watchSched（2026-11-17 十次决策）**：事件合批与「.」
  全量 1s 限流两条时间规则从驱动 goroutine 内联收进 `watchSched`
  （push 入队 / flush(now) 取批，时间由驱动注入）——真实循环传
  time.Now()，测试手动拨钟，限流窗口与合批顺序无需实时等待即可断言
  （首次覆盖 FP7 点名的零测试调度面）。语义原样：限流丢整批、
  lastFullFlush 只随放行的「.」批更新（普通批放行不续延窗口）、headless
  仍丢弃（watch 机器例外，六次决策边界）。限流状态随规则搬进 sched，
  workspace 根层删 lastFullFlush 字段。顺带补两个裸奔分支的回归：
  文件重载（hint 命中打开中的文件 → 内容更新）与目录刷新（目录级 hint
  命中已加载目录 → 缓存重读、新文件入行）；测试按真实事件形状构造
  （HintsOnly 事件是目录级提示）。**相邻问题同日修复（用户点名）**：
  handleFsEvents 目录分支的第二析取 `hitHint(root, target, root+"/"+p)`
  对绝对路径 target 恒 false（hitHint 无绝对 hint 特判，full 拼成重复
  路径）——死代码背后是真缺陷：hint 与目标的匹配只认「hint 覆盖目标」
  单方向，深层 hint（如文件级 base.txt）不命中其所在仓库，重采不触发、
  改动侧栏滞留到下一个 "." 事件或手动刷新（红测试实抓：文件级 hint 后
  changes 不清零）。修复从归属源下刀：hitHint 改为**双向子树匹配**
  （hint 覆盖 abs 或 abs 覆盖 hint 任一方向即命中，规则单点化），目录
  分支的手工双调用随之删除（双向已由 hitHint 覆盖）。重采由漏变多收——
  多收无害（采集幂等，"." 全量本就常态触发），漏收才是 UI 滞留。
- **行身份语法单点化（2026-11-17 十一次决策）**：改动树行 id 的三种前缀
  语法（cd:/cd-repo:/cf:）从 buildChangesTree 的 5 处手工拼接与 flatKey
  的重复实现收进 `dirID/repoID/fileID` 三个构造函数（sidebar.go 顶部，
  语法与「列表布局行与树文件行同 id」的契约写在文档注释）；flatKey 删除，
  测试硬编码字符串（2 处）改引构造函数。目录树行身份是裸 abs、无语法，
  不包恒等函数（无契约不包装）。GLOSSARY 收「行身份」词条。候选 3 已把
  flat 分发改经 tree.index 查表，本决策收的是剩余的生产侧拼接点。
- **diff 打开会话世代与 changeAbs 语法单点（2026-11-17 十二次决策）**：
  「当前打开的 diff」的同一性原先三套机制并存（指针身份 / 结构体值相等
  守卫 / 原地改写 Section），收敛进 diffPane 自身（pane 即会话，不另造
  session 类型——生命周期完全重合，包一层是透传）：`seq` 世代随每次
  openDiffAs 递增、在途加载凭世代落地（最新打开者胜），替代结构体值
  相等——不依赖 git.Change 可比较（加非比较字段即编译炸），Code/RepoRel
  等展示字段不再参与同一性；`flip()`/`adopt()` 收编原地改写（同会话内、
  世代不变；adopt 把会话对齐到模型里的当前条目）；
  `target()`（= changeAbs 薄壳）统一 watch 命中与 retarget 的文件路径。
  toggleStageFile 完成侧由「值相等」改「世代相等」：换开别的 diff 后旧
  暂存操作不再污染新会话（旧值相等在重开同文件时会误翻转）。语义修正的
  代价：TestStageToggle 原第二阶段构造了生产不可达状态（open 与传入值
  分区不一致，靠值相等静默跳过），按坑 16 修到可达状态（open 随 flip 为
  staged 后再取消暂存）。`changeAbs` 自由函数收编 RepoPath+"/"+Path 的
  6 处拼接（含 watch 的无空格变体——同一语法两种拼写）。历史页 9 字段
  列表态不并入（tab+repo+Hash 三重守卫语义不同构、有测试钉住）。
  新增 TestApplyDiffStateSession 钉世代丢弃/落地与 flip 不动世代。

- **远程操作与提交列表重载（2026-11-17 十三次决策）**：历史页对当前仓库
  提供 fetch（`--all --prune`）与 pull（默认 `--ff-only`，勾选 rebase 后
  `--rebase`）；顶栏「全部 fetch」复用 `mapLimit` 并发拉取工作区全部仓库，
  失败按仓库聚合（最多列 3 个）。fetch 只写远程引用走 `Run`；pull 会动
  index/worktree 走 `runWriteGit`（index.lock 退避）。单仓库 fetch/pull 与
  全部 fetch 在界面状态上互斥，避免同一仓库的并发写。`Run` 统一带
  `GIT_TERMINAL_PROMPT=0`：GUI 无终端，凭据提示会挂到超时（credential
  helper 不受影响）。pull 完成后无论成败
  都重扫工作区（冲突/变基中断也反映真实现场），错误在扫描应用之后才落——
  `applyScanState` 会清空 errText，先落会被冲掉。历史列表增加加载世代
  `gen`：loadCommits 递增、追加页捕获，在途结果凭世代落地，fetch/pull 的
  重载不会被旧分页结果追加污染；同代结果即使切走 tab 也解除 loading/
  fetching（原有「切走后再回来卡加载中」一并关闭）。顶栏刷新让历史失效：
  在历史页立即重读，不在则等进入页面再加载。push、分支切换、stash 等
  写操作未纳入本次。

- **提交搜索、复制与分支跟踪状态（2026-11-17 十四次决策）**：历史页加
  `ui.SearchField`：message（标题）/ 作者 / 完整或短 hash 子串、忽略大小写，
  与 hideMerges 叠加过滤。首次输入搜索词时一次性加载当前检出分支 HEAD
  可达的全部提交（`git log HEAD`，2026-12-28 取代原 `git log --all` 口径；
  `allLoaded/allTried` 守卫：成功后本地过滤，失败不回退到每帧重试；正常
  浏览仍分页），这是搜索必须完整历史的明确取舍。复制：
  提交详情头部「复制 hash」（完整哈希），diff 与文件查看头部「复制路径」
  （绝对路径），走 `Context.WriteClipboard`。分支跟踪状态由
  `ReadBranchStatus` 用一次 `for-each-ref`（`%(HEAD)` 标当前分支、
  `%(upstream:track)` 给 ahead/behind/gone）取回，随提交列表加载刷新，
  在历史页显示 `main ↑1 ↓2` / 上游已删除；detached HEAD 不显示。
  测试用 `Tester.Clipboard` 钉住复制结果。

- **历史页控制区布局（2026-11-17 十五次决策）**：控制区重排为「仓库选择
  + 隐藏 merge」一行、「分支徽标 + ahead/behind」独立一行、「fetch/pull/
  rebase + 搜索」工具行——分支信息从拥挤的首行移出，长分支名不再和仓库
  下拉、筛选框互抢宽度。分支行固定 18px 占位，状态异步到达时工具栏与列表
  不下跳；分支名由徽标自身截断（tooltip 显示完整分支/上游），ahead/behind
  文本 Shrink(0) 不参与收缩——默认 420px 左栏下计数始终完整可见。搜索框
  在工具行 Grow 占满剩余宽度，匹配数/搜索中状态在行尾；控制区总高从三行
  96px 收紧为 30+18+32=80px。（十七次决策移除独立分支行；十八次决策把
  分支并入选中项第二行；十九次决策改回单行展示串，控制区现为 62px。）

- **仓库下拉自绘富选项（2026-11-17 十六次决策）**：仓库选择器从原生
  Combobox 换成 `ComboboxBase` 自绘：每个选项显示仓库名 + 当前分支 +
  ahead/behind（`main ↑1 ↓2`）与「当前」标记。打开下拉时并发读取所有仓库
  分支状态（`ReadBranchStatuses`，`mapLimit` 8），按需触发、已有条目不重复
  读；fetch/pull/刷新经 `invalidateCommits` 清空状态并前移世代，在途结果
  自动作废。交互保留：键入过滤（打开即清空输入，等价原生 Combobox 的
  select-all；关闭时回填选中值）、↑↓/Enter 选择、Esc/失焦关闭；输入框本体
  做成字段外观，弹层锚点与字段同宽。单仓库状态读取失败按零值处理，选项只
  显示仓库名。

- **移除选择器下方的当前分支行（2026-11-17 十七次决策）**：仓库下拉的
  每个选项已显示分支/ahead-behind 与「当前」标记，选择器下方的独立分支行
  重复；删除后控制区只剩仓库选择（30px）+ 工具行（32px）= 62px。
  `statusByRepo` 仍随提交列表加载当前仓库状态，打开下拉即可立即显示，
  其余仓库在打开下拉时补齐。十五次决策的分支行布局随之失效。（十八次
  决策把分支行并入选中项第二行，十九次决策改为单行展示串。）

- **选中项内两行显示分支（2026-11-17 十八次决策）**：独立分支行移除后，
  分支/upstream 只在下拉展开时可见；把当前仓库的分支/ahead-behind 放进
  仓库选择器的选中项第二行（输入框 28px + 分支行 14px，字段约 44px），
  关着下拉也能直接看到。选中项仍可键入过滤（展开时清空输入，分支行保留）；
  下拉的富选项不变；「隐藏 merge」勾选框与第一行居中对齐。控制区总高
  44+32=76px。（十九次决策改回单行。）

- **选中项单行展示与列宽调整（2026-11-17 十九次决策）**：18 次的两行
  选中项把字段撑到 44px；改为单行：输入框只放仓库名（正常色），点后面的
  分支/upstream 是独立灰色文本（`· 分支 ↑1 ↓2`，FontXS muted，分支名
  省略号截断，计数不收缩），三者与箭头自左向右并列——文本各自在区域内
  裁剪/滚动，不会画到箭头下面。`repoText` 仍是输入框的过滤文本，关闭时
  同步为仓库名，展开时清空；字段回到 30px，控制区 62px。弹层锚点是变窄的
  输入框，面板最小宽度按左栏兜底（`max(min(split-16, 420), 240)`），富选项
  不被窄输入框拖累；下拉项的两行富选项不变。同时提交列表作者列 64→96、
  日期列 60→80，日期行补 SingleLine——窄列下作者/日期不再换行，长内容
  省略号截断。

- **提交详情的跨文件查找（2026-11-19，暂缓）**：曾实现「Cmd+F 打开详情顶部
  查找条、跨本提交全部文件搜索」，查找条用框架的应用级 `ui.FindBar`。因它与
  编辑器自带查找条（Aa/ab/.*、计数、↑↓✕）外观不一致，统一需要改框架公开组件，
  先整体撤回：历史页恢复「Ctrl+F 由各文件 diff 自己的查找条处理」，删除应用的
  跨文件查找状态与 `DiffState.Highlight` 的调用。框架侧的跨 diff 高亮 API 是否
  保留待定；重新做时与 `ui.FindBar` 的统一一起安排。

- **tab 重命名/颜色/排序与悬停概况（2026-11-23 二十次决策）**：tab 展示
  元数据（`name`/`color`）归属 `workspace.tabMeta`，按 tab 顺序随
  `session.json` 持久化；`Session` 从 `Roots []string` 改为有序
  `Tabs []Tab{Root,Name,Color}`，旧 `roots` 只在读取时迁移一次（pick tab
  仍不入会话）。颜色是预设键（红/橙/绿/蓝/紫/粉/灰）到 `tokens` 的映射，
  存键不存 hex，深浅主题自动跟随；呈现为 tab 底边 2px 色条，不占文字宽度。
  排序只做拖拽（用户选择，不加菜单项）：`Drag`/`DragOver`/`Drop` 落到目标
  tab 上，删除源后直接在目标原下标插入（向右拖过目标落在其右，向左落在其
  左），拖动中画 2px Accent 插入线；重排按 `*workspace` 身份入队、帧末
  `flushTabOps` 在关闭/新建之后落地，`active`/`lastActive` 按身份重新定位。
  已知边界：不做拖拽边缘自动滚动，超宽时需先滚到目标附近。（2026-12-11 起
  拖拽排序与关闭钮改由 `TabsBase.Reorder`/`OnClose` 承担，落点语义同
  `ui.MoveItems`，拖动的 tab 落地即为选中项。）重命名用标签内
  `TextInputBase`（`c.Key(ws)`），双击或右键菜单进入，首帧聚焦并全选；
  Enter/失焦提交（trim，空串或等于自动名时清空覆盖），Esc 取消；输入框按
  上一帧 tab 宽度定宽，减少布局跳动。悬停概况口径：work 态全路径 +
  `len(repos)` 个仓库 + `len(changes)` 处改动（按分区计，同一文件暂存/未暂存
  会重复计），扫描中仍显示计数（扫描态只由顶栏刷新按钮呈现），错误标题追加一行；
  pick 态给入口提示。

- **全部 fetch 进度模态与通用弹窗（2026-11-24 二十一次决策）**：
  `git.FetchReposProgress` 在每个仓库开始/结束时回调（后台串行），应用层经
  `ws.post` 回主线程更新 `fetchAllPane`；最终 `applyResults` 用 `FetchRepos`
  的返回值校准，防漏防重。模态展示总进度、逐仓库等待/fetch 中/完成/失败与
  完整错误正文；失败不再另开错误弹窗，模态已关时回落 `setErr`。运行中再次
  点顶栏「全部 fetch」只重开模态，不重复发起。模态归发起它的 tab（不提升到
  窗口级）；模态在完成前被收起时失败仍回落错误弹窗，避免静默；正常完成时
  错误只留模态，关闭即视为已读，不点未读红点。`dialog.go` 的 `showDialog`
  统一标题/副标题、分隔线、正文与底部动作，`dialogCard` 统一正文滚动卡片
  （Surface 底 + 内边距，水平内边距取 `Space(3.5)` 与 `ScrollbarGutter` 的
  较大值，右侧给覆盖式滚动条让位）；`errDialog` 与
  `fetchAllDialog` 共用。间距统一走 `tokens.Space(n)`，默认间距由
  `Theme.Space(n)` 处理（主题未设或 <=0 时归一为 4 DIP）；`Space(n)` 返回 `func() float32`。

- **滚动条避让与对称留白（2026-12-21）**：MyGo 的 `ScrollView` / `List` 滚动条
  是覆盖式（默认 6 DIP thumb、12 DIP 轨道，不占布局；`ScrollbarInsets` 只让开
  浮动 chrome，无 CSS `scrollbar-gutter` 等价 API），框架自身
  `Table.barRoom` / `editor.trackWidth` 均按轨道宽在内容末尾预留（AppKit
  overlay scroller 口径）。应用收拢为主题令牌
  `ScrollbarGutter = ScrollbarStyle.Resolve(theme).TrackWidth`，统一作为滚动
  内容区的**左右对称内边距**：右侧同段即滚动条槽，左侧镜像同宽；标题/搜索框/
  表头/工具行/面板头行共用同一边距对齐，避免只在右侧让位显不对称。覆盖最近
  目录、提交列表与详情、项目卡、树/搜索列表、目录选择器；测试
  `TestPickerRecentRowsClearScrollbar`、`TestHistoryCommitListClearsScrollbar`、
  `TestHistoryDetailClearsScrollbar`、`TestProjectCardsClearScrollbar`、
  `TestSearchRowsClearScrollbar` 钉住左右对称，`TestDirPickerRowsClearScrollbar`
  继续覆盖目录选择器。

- **diff 列表按分区组连续排列（2026-11-24 二十二次决策）**：侧栏改动列表拆成
  「已暂存 / 未暂存」两组，组标题行可折叠并显示计数，组内保持现有层级树或
  平铺布局；untracked 归未暂存。组标题走 `List.Header`，滚动时钉在列表顶部；
  标题行不进键盘选区，箭头是独立可聚焦按钮，键盘仍可开合。空组不显示标题。
  干净仓库不再作为空节点出现：
  两组各铺一份会重复，仓库总数由顶栏统计与 tab 悬停承担。行身份随组带分区
  （目录 `cd:<section>:<rel>`、仓库 `cd-repo:<section>:<abs>`，文件 id 原本含
  section），List 的 Key 保持唯一，两组的目录折叠独立；组折叠状态
  `groupCollapsed` 缺省展开、独立于目录收起集。

- **watch 自激励回环的三层修复（2026-11-29 二十三次决策）**：坑 6 修订的
  实施定版。① 读命令在 `Run` 统一带 `GIT_OPTIONAL_LOCKS=0`（与
  GIT_TERMINAL_PROMPT 同点）：status 不再机会式写 index.lock，回环的持续
  写入源头消失，add/commit 等必需写不受影响；② `handleFsEvents` 的采集
  命中口径不含 "." 全量提示（`collectHits`）——"." 无法归属到仓库，放行
  即回环；diff/文件/目录重读仍响应 "."（读-only 无回环，保住丢失变更后
  的内容恢复）；③ 采集收进 `collectChanges`/`applyCollectChanges`：在途
  标记 + 待采集合（workspace 根层两字段），提示间隔短于采集耗时不再叠
  并发轮次，落地后按最新模型补采一轮。Decision 十「多收无害」的边界
  修订：多收在形成回环时有害，漏收由 15s 兜底与焦点刷新覆盖。
  `TestReadStatusDoesNotRefreshIndex`（阴性对照证明夹具有效）、
  `TestHandleFsEventsFullHintSkipsCollect`、`TestCollectChangesDedupsInFlight`
  （手动排干队列模拟异步时序）三测试钉住。兜底扫描对已删除根目录停表
  （os.Stat 失败即 return，root 在 startWatch 后不可变）。**2026-12-14
  修订**：全量扫描与 watch 采集是两条写入路径，扫描在途时采集结果不落
  模型（仓库并入待采），扫描落地后补采；同根目录可能手动/焦点/兜底扫描
  重叠，`scanSeq` 只让最新一轮落地。`TestWatchCollectWaitsForScan` 与
  `TestApplyScanStateDropsStaleGeneration` 钉住两条顺序。

- **tab 自动配色规则（2026-12-02 二十四次决策，2026-12-03 修订匹配语义）**：只做
  颜色标记，不改 tab 顺序/结构；入口是 tab 右键一级项「自动配色规则…」，
  应用级模态归 application，编辑即时写 `config.json`。界面文案叫「自动配色
  规则」，代码/配置沿用 `tabGroups`/`TabGroup` 指这条规则本身，不表示分组
  容器。规则形状 `tabGroups:[{path,color}]`：匹配**整条** work tab 根路径，
  不再自动上溯祖先；`/Users/me` 只命中根目录正好是它的 tab，`/Users/me/**`
  才覆盖子目录（`**` 匹配 0..n 段，因此也包含自身）。路径先展开 `~`、统一
  `/`、Clean。glob 采用分段自实现（每段 `path.Match`，`**` 作为整段匹配
  0..n 段），不引第三方：只需要 `* ? [] **`，且 `**` 只允许完整段、不支持
  `{}`/`!`/转义。优先级：tab 手动色与显式 `none` 压倒规则（`tabMeta.color`
  空=自动、`none`=不上色、预设键=手动）；规则之间字面路径段更多者更具体，
  同段数 `**` 更少者更具体，再比字面字符数，最后按添加顺序——精确路径在
  自己的根上压过 `/**` 版本，`*` 也压过 `**`。规则色不写 session，改规则
  即时影响既有 tab；手改配置与旧会话的非法路径/色键在加载时清洗（Windows
  匹配忽略大小写，其余平台按字面；Windows 分支 unverified，未在实机验证）。
  规则落盘沿用 `saveConfig` 的静默失败契约：失败不阻塞 UI、内存生效，是否
  提示待定。测试：tabgroups_test 覆盖规整、整路径边界、`**` 自身/深层命中、
  优先级、预填转义与清洗；tabbar_test 覆盖右键入口、规则色像素与模态增删改；
  store_test 覆盖 config 往返。

- **整文件还原与二进制空态文案（2026-12-03 二十五次决策）**：侧栏文件行右键
  新增「还原文件」，语义是 index 与工作区一起回到 HEAD，不是只回滚当前分区；
  同一文件同时有已暂存/未暂存改动时一次全丢。命令 `git restore --source=HEAD
  --staged --worktree -- <path>`（改名带 OrigPath）；未跟踪文件没有恢复来源，
  回滚即删除（`RemoveWorktreeFile`，等价 `git clean -f -- <path>`）；已暂存
  新增有 index 条目且 unborn 仓库没有 HEAD 对象，走 `git rm -f -- <path>`。
  已暂存行仍保留「取消暂存」（只退 index、保留工作区改动），两个动作语义
  不同。菜单由 diff 列表与目录列表共用，带改动的文件行都出现；目录/仓库/
  干净文件不出现。回滚删除正在只读查看的文件时同步关闭文件会话，避免
  watch 重读落成「读取文件失败」；打开的 diff 由重扫后的 reconcile 收尾。
  二进制空态文案同步改为「暂存、取消暂存或还原文件」。测试：git 层覆盖
  已暂存/未暂存、新增、删除、改名与 unborn；行菜单覆盖入口与真实落盘。

- **工作区固定三栏与全局搜索浮层（2026-12-06 二十六次决策）**：工作区页从
  「顶栏统计 + 侧栏二选一（diff 列表/目录列表）」改为固定三栏：diff 列表（左）｜
  主区（中）｜目录树（右）。（2026-12-21 修订：目录树移回工作区左栏，与 diff
  视图以头行切换二选一；右栏改为仅项目卡可收起，见上方新决策条目。）目录树常驻，`sidebarTab` 侧栏模式与 `sidebarSize`
  删除，左右宽度改由 `leftSize`/`rightSize` 持有（外层 `Split.Second()` 绑
  右栏，内层 `Split` 绑左栏）。顶栏顺序：页面切换 + 分组线 + 搜索/全部 fetch/刷新
  靠左，完整路径随其后（与动作组用分组线隔开，远离窗口右侧控制按钮，tooltip
  不被遮挡）；三个图标
  统一 24px 点击区、15px 墨迹（12px 正文的 1.25 倍，描边 1.5px），hover 时
  图标由 muted 提亮到正文色，fetch 用方形 download 图标与搜索/刷新同高。
  仓库数/改动数拆到两栏的面板头行（diff 栏同时承载布局切换图标）；首次扫描与
  已有模型的重扫都不改统计文案（2026-12-26 修订：扫描态不再以文字呈现，统一由
  顶栏刷新按钮转圈并禁用；首次扫描、手动刷新、焦点/切 tab 刷新、pull 重扫与
  watch 兜底扫描都走该按钮，空闲不请求帧，刷新在途时点击/自动刷新不叠第二轮）。
  目录树根层随扫描
  就位，watch 的目录重读不再按侧栏模式门控；读取失败不覆盖缓存，根层失败时
  右栏显示「无法读取目录」及原因，下一次扫描/watch 自动重试。全局搜索从侧栏
  内嵌改为居中 `ui.Modal` 浮层（Cmd/Ctrl+Shift+F 或顶栏放大镜唤出）：输入框走
  `ui.SearchField`（Esc 先清词，空框再关闭），点结果只收起浮层、保留词与
  结果，清空钮保留浮层并回焦输入框；内容命中打开文件时切回工作区页。结果区
  用稳定 List，行由 `rowsSig` 更新，`search.rev` 只驱动状态文案，避免快速
  输入/内容搜索重造整棵结果树；行文本用 `TextHighlight` 标出当前搜索词
  （大小写不敏感、固定子串），高亮挂在 Text 而非可点击的 List 行上；长内容
  行围绕首个命中截取并加省略号，避免行尾裁掉命中位置。输入名搜索空闲后
  首个输入立即跑、连续键入在窗口时钟上防抖 80ms，并取消被新输入取代的 git
  搜索；跨仓库并发保持 8 换速度，CPU 由防抖和不叠轮次控制。七次决策
  横切字段中的 `sidebarTab`/`sidebarSize` 两项随之失效，`mainTab` 保留。

- **右栏项目卡 + 文件树与仓库切换迁移（2026-12-07 二十七次决策）**：历史页
  的仓库下拉与 fetch/pull 控制行删除，仓库切换、分支状态与远程操作移到右栏。
  （2026-12-21 修订：右栏只保留项目卡并支持顶栏收起；文件树移回工作区左栏
  文件列表视图，见上方新决策条目。）
  右栏拆成上下两段（`SplitVertical`，默认高 240、可拖、卡片区独立滚动）：
  上段项目卡每个 git 仓库一张（含干净仓库，按 `ws.repos` 稳定排序），下段
  保留原工作区文件树。右栏跨「工作区/提交历史」两页常驻，历史页左列只留
  搜索/表头/列表（当前项目只靠项目卡底色表达）；点右栏文件自动切回工作区。
  卡片左侧选中区两行（名称；分支/upstream 状态/ahead-behind/改动总数），
  右侧动作列上下摆 fetch/pull（选中区与动作并列，动作不嵌进按钮，否则
  辅助技术看不到独立按钮）；上游在 tooltip。操作状态徽标占用 upstream
  位，改动总数常显——批量结果保留到下次操作，不能长期顶掉计数。重名仓库
  回退完整路径。当前项目只用卡面底色区分，不画左侧竖条、不显示「当前」
  文字。无分支、无上游、上游已删除禁用 pull（读取失败按未知处理），
  卡片显示「…」/「—」/「无分支」。分支状态从 historyPane 移入 repoPane，
  `invalidateCommits` 不再清空；扫描变化/切 tab 标记过期，渲染帧补读，
  **2026-12-14 修订**：卡片列表的 DynamicOn 只按 `structureRev`（仓库集合/
  顺序/展示名）重建，状态/忙碌/统计/当前项目在卡片内用绑定跟随 `rev`；
  初始扫描、空态与 reveal 单独 bump 结构信号。避免状态到达时整列卡片
  190 节点重造，触发框架 remake 预算诊断。
  手动/焦点刷新、fetch/pull、全部 fetch、revert 直接刷新。扫描发现当前
  项目消失时自动切默认仓库并失效历史。单仓库远程操作
  按卡片仓库执行、不切当前项目，全局串行且与全部 fetch 互斥；失败在卡片
  留红色标记，批量结果在卡片保留到下次全部 fetch/手动刷新/该仓库单操作。
  默认右栏 320、窗口最小 1000、历史列表分隔 420。顶栏移除全部 fetch，
  入口并入项目区头行（统计与 diff 面板同口径，扫描中不再追加文字后缀，
  扫描态统一由顶栏刷新按钮转圈并禁用呈现）；运行中可重开进度模态。该决策取代十三次（远程操作
  在历史页）、十五～十九次（历史页仓库下拉与分支展示布局）与二十六次的
  右侧目录树口径；二十二次「干净仓库不显示」仍只作用于左栏改动树。
  历史页的 merge 开关同步改为正向语义：默认勾选=展示合并提交，取消勾选
  才隐藏（`showMerges` 取代 `hideMerges`）。

- **目录选择器大目录虚拟化（2026-12-18 二十八次决策）**：dirPickList 从
  ScrollView 全量建行换虚拟化 `ui.List`，实测先行（决策依据是数据不是直觉）。
  实测（headless 探针，1180×800，fakeFS 注入 N 条目）：全量建行的落地/重建
  帧成本随子目录数线性上涨且每次导航都付（正文按 rev 整体重建，每进一层
  付一次）——reload 帧墙钟 2k=7ms、5k=60ms、10k=171ms、20k=275ms（落地帧
  20-113-268ms 同量级），真机另加绘制更高；同一 5000 子目录的真实本地
  ReadDir 仅 3ms、过滤+排序 0.5ms，滚动是纯平移近零成本——瓶颈唯一归因
  建行，虚拟化正中靶心。换 List 与侧栏目录树同口径（五次决策「文件系统
  任意大」的虚拟化是硬需求，选择器浏览的就是同一个文件系统，注记里
  「典型规模数百」的假设被实测推翻：2 击内可达数千子目录的系统目录）。
  实现钉死：List 不能放进 ScrollView（beta.13 文档：那样退化成全量建行、
  上限 4096 行），卡片限高即激活虚拟化、List 本体 `Grow(1)` 占卡片剩余高；
  `RowHeight(36)` 固定行高免逐行测量；行内自绘卡片外观（坑 8 同源：不嵌
  可点控件，点击归 List 行元素），选中底色由行内 Dynamic 跟随（行底不透明，
  框架选区高亮会被盖住必须自画）；键盘收进 Select 信号——↑↓/Home/End/
  首字母跳行归框架，Enter 经自定义 OnKey 进入选中行并清选区（不挂
  OnActivate：它同时听双击会与行点击重复触发；直接聚焦某行时 Enter 走框架
  activateKey 的行激活，与 OnKey 两条路都落到 dirPickEnter，单飞兜住重复）；
  key 带 cur 换目录重挂回顶部；数据源闭包直读 `p.entries`（前提：正文按
  rev 整体重建、每次落地新建 List；若将来改信号增量更新必须换 Signal
  数据源）。UX 变化两项：行键盘可达性从「逐行 Tab」变「列表单焦点 +
  ↑↓ + Enter」；行间 2px 空隙改为行框紧贴（卡片边框相接）。**待真机冒烟
  （unverified）**：滚动流畅度、选中高亮观感、行框紧贴的视觉、远程大目录
  实际读取体验。测试：dirpicker_test 新增虚拟化行为测试（落地帧 Stats.Made
  上界钉住「不落地全部行」+ 滚动到达末行 + 换目录回顶部）与键盘进入用例；
  既有 21 个选择器用例全绿。

## 踩过的坑（后来者必读）

1. **帧内同步调用窗口 API 死锁**：MyGo 窗口调用 hop 主线程队列，view 帧与
   `win.Update` 回调本身就在该队列上执行——帧内同步 `SetTitle` = 排队等自己。
   一律走异步（新 goroutine）+ headless 测试的 nil 保护（`setTitle`）。
2. **git index.lock 互踩**：watcher 触发的 `git status`（opportunistic 更新 index）
   与用户暂存并发会撞锁。写操作进程内互斥 + 撞锁退避重试（`internal/git` `runWriteGit`）。
3. **headless 测试竞态**：`ui.NewTester` 没有窗口队列，写操作的 goroutine 异步收尾
   会与测试轮询竞态。`runWrite` 双路径：真实窗口异步+主线程收尾，headless 同步。
   **修订（-race 实抓）**：只把「应用结果」做同步不够——后台 goroutine 本身只要
   在 `win == nil` 分支里改共享状态，就与渲染帧竞态（rescan/openDiff/loadCommits/
   loadCommitDetail/loadDir/openFile 六处实抓）。规则：headless 下整条管线
   （计算+应用）同步执行，后台 goroutine 只存在于真实窗口路径。
   **修订（2026-11-17）**：双路径规则已收进 pipeline.go 的 `loadAsync`，
   各管线不再手写 `win == nil` 分支，此坑的纪律由模块单点承载。
   验证清单必须含 `go test -race ./...` 与框架专用 `go tool mygo vet .`
   （查存储的构建值与 goroutine 捕获，来自 mygo-maintenance 技能），
   以及 `CGO_ENABLED=0 go test ./...`。
4. **不要用 PowerShell Set-Content 改源码**：默认 ANSI 编码会毁掉中文注释
   （git checkout 恢复后用 Edit 工具重做）。同理 cmd 的 `echo >>` 写出 GBK
   字节——曾让验证素材「中文渲染为 ◆」误导排查两轮（MyGo 渲染 UTF-8 中文
   与等宽字体回退均正常）。造中文测试素材一律用 Python `encoding='utf-8'`。
5. **WatchFiles 非 HintsOnly 模式在 Windows 有 8192 条目快照上限**（macOS 65536），
   大根目录直接 `ErrWatchLimit` 停摆。必须
   `HintsOnly: true`：Windows/macOS 单树句柄监听，无 per-entry 快照；代价是
   事件粗化为目录级 hint（"." 表示全量）。本应用刷新是「提示后重读」模型，
   粗粒度无损；命中判断用 `hitHint` 前缀匹配 + "." 特判。
   **修订（2026-11-21）**：「无损」的前提是重读后内容相同不动已打开的会话。
   同目录任意文件保存都会以目录 hint 命中正在看的文件/diff，若走完整重开
   （换 fileView / 清 sides 走 loading），内容没变也会闪加载、滚回顶部、
   Markdown 预览被踢回源码——重载必须走内容比对（`applyFile` 的 same 守卫、
   `applyDiffState` 的 `sidesContentEqual`），相同直接丢弃。
6. **Ignore 必须按路径任意段匹配**：嵌套仓库的 `.git`（zhimareview/.git）
   不在首段，漏排会让 git status 写 index 触发新 hint，形成
   「采集 → 写 index → hint → 再采集」的无限回环（界面持续闪烁 + git 进程风暴）。
   **修订（2026-11-29，实测抓到残余通路）**：按段过滤只挡住 .git **内部**内容的
   事件；`.git` 目录自身的目录项变化（status 刷新 index 改 .git 的 mtime）
   归属父目录，mygo 以全量提示放行（根仓库是 "."，嵌套仓库落在仓库目录
   路径上）——采集管线自己驱动自己：挂后台每 ~300ms 一轮 status，实测
   40 秒 233 个 git 进程。修复三层：读命令统一 `GIT_OPTIONAL_LOCKS=0`
   （status 不再写 .git，持续写入源头消失）；全量提示不再作为仓库重采集
   依据（无法归属；仓库集合变化由 15s 兜底覆盖，.git-only 变化按设计由
   焦点刷新覆盖，见决策二十三）；采集加在途去重（重叠轮次互相撞
   index.lock，刷新全部失败后每轮都退化成全量扫描——这是 CPU 居高不下的
   放大器）。已知取舍：根仓库根层直接新增/删除文件也以 "." 提示到达，
   不再即时重采，等焦点刷新或下一次可归属提示；嵌套仓库的同类提示与
   「根层直接变更」在提示粒度上无法区分，靠读命令不写 .git 兜底。
   诊断取证（诊断会话实抓，探针为一次性脚本未入库）：原生
   ReadDirectoryChangesW 探针确认事件流只剩
   .git/index.lock churn 与 .git 目录项变化（除此之外全树零事件、无外部
   写入者），git.exe 父链全部指向 zhimareview。
7. **调试日志别写进被监听的目录**：crash.log 放 build/ 下时，打日志 → hint →
   打日志，自指回环。放 %TEMP%。
8. **列表行用 ButtonBase，不用 Button**：Button 是「ButtonBase + 主题外观」，
   带底色/边框/内边距——列表行会渲染成一张张叠起来的卡片，内边距还会放大
   图标与文本的间距（side bar 曾整体变成「叠纸牌」）。可点击行一律
   `ui.ButtonBase` + 自己排内容（`tapRow` 已收口）。
9. **统一补丁的内容/元数据边界由 @@ 头决定**：@@ 给出两侧行数（上下文行同时
   消耗两侧），两侧耗尽前只有 +/-/空行是内容，耗尽后到下一个 @@ 之间全是
   文件段元数据（diff --git、index、new file mode、rename、Binary files）。
   凭前缀猜测会把第二个文件起的 `new file mode` 当上下文渲染进历史 diff。
   文件边界产出 `diff.FileHeader` 行，`Hunks` 不跨文件分组。
10. **列表行高固定，代码行必须单行**：MyGo 的 List 行高固定，长行换行会溢出
   行框与相邻行重叠（窄面板的提交历史尤其明显）。`codeLine` 与文件视图
   代码行一律 `SingleLine()` 省略号截断。
11. **列表选区状态初值必须 -1，Go 零值 0 会让首行凭空选中并卡死滚轮**
   （2026-11-15 实机复现）：`dirSel/flatSel` 零值 0 使目录列表首帧就"选中"
   第一行——顶部出现无标签的高亮条，且行集合变化（展开/收起）后 List 的
   选区跟随逻辑反复改写偏移，与滚轮滑行互相踩踏（wheel.go 里 app 侧
   `scrolled` 置位会取消滚轮 glide），表现为**滚轮完全滚不动**；键盘
   ↑↓/ScrollIntoView 不走该路径所以仍有效。`openWindow` 显式
   `flatSel: -1, dirSel: -1` 后滚轮双向正常。判读技巧：无标签高亮条 =
   选中行的标签被半行偏移滚出视口，偏移来自选区跟随的重锚定。
   有选中态的 ListState 配套整数一律 -1 起步（与 `commitSel = -1` 同规）。
12. **`v, ok := m[k]` 的 ok 是存在性不是值**（2026-11-15，目录树收起失效根因）：
   `rebuildDirRows` 写成 `_, open := ws.dirExpanded[e.abs]`——目录一旦被点过
   （key 存在，哪怕值已是 false），open 恒为 true，子层永远拍进行集，
   **展开后箭头/行点击都收不起**；状态里 `dirExpanded=false` 与视图自相矛盾
   是判读锚点。读值一律 `open := ws.dirExpanded[...]`（缺省零值即 false）。
   另：List 行点击的动作经 `Changed()` 触发时，瞬时动作（目录开合）点完应把
   选区让回 -1——已选中行的重复点击没有信号，不归位则同一目录第二次点击无效
   （与 Outline 的行点击语义同源）；文件行保留选中高亮不走此逻辑。
13. **立即模式挂载契约：节点创建时即挂当前父容器**（2026-11-16，改动树整树
   不可滚的根因）：`Children(fn)` 只收纳 fn 运行期间**新建**的元素，
   「把已有节点包进容器」不存在。改动树 `TreeBase` 在 `Scroll` 之前创建，
   `tree.Root` 挂到了侧栏内容 Column，后建的 `Scroll` 是空兄弟节点——树以
   完整高度铺在无裁剪容器里，滚轮无可滚目标。顺序写反不报错：表现为内容
   溢出容器、滚动/裁剪**静默失效**。headless 对照实验证实仅调换创建顺序
   即恢复滚动。容器必须先建：先 `Scroll(c).Fill().Children(func(){…})`，
   再在闭包内创建内容组件（统一侧栏树决策见关键决策五）。
14. **「占满剩余空间」用 `Grow(1)`，不是 `Fill()`**（2026-11-16，浮动按钮消失
   + 部分行数滚不动的根因）：`Fill()` 是父容器高度的 **100%**，与兄弟行（顶栏/
   分段控件）的基数相加必超限，而本项 min-content 不许收缩（非滚动、grow=0 的
   列其自动最小高度=内容高），列底越出窗口——`Absolute().Bottom()` 锚到越界
   底部（按钮只剩 2px 露头=「消失」），List 视口随之失真，行数恰落在
   「视口≈内容高」区间时无滚动余量。headless 实测：30 行即复现（按钮
   y=797.69/H=2.31），1 行正常（y=765.69）。`Grow(1)` 才是 flex-grow+basis:0
   语义（框架注释明说 suits a list or editor filling the rest of a window，
   且 grow≠0 跳过 min-content 下限）。判读锚点：Absolute 元素贴窗底却只露
   一条缝 = 某个父列在溢出。
15. **测试直构 `workspace{...}` 绕过了 chooseDir/applyScanState 的初始化**：
   map/选区字段是零值——`changeExpanded` nil map 写入直接 panic（读是安全的，
   写点必须懒初始化，如 `toggleChange`）；`dirLoading` 同理（先 `loadDir` 会
   panic，要先走一次 `applyScanState` 让目录模式状态初始化）。选区配套整数
   一律显式 `-1`（坑 11 同规）。新视图状态字段加进 workspace 时，检查它的
   首个写点是否直构场景可达。
16. **视图回归测试要编码真实症状，不是「挑一组能过的参数」**（2026-11-16，
   滚动修复第一轮漏网的教训）：首轮滚动回归用 121 行 + 300px 窗口——内容
   远超失真视口，怎么失真都能滚，测试通过但真机失败（用户行数恰落「视口≈
   内容高」的无余量区间，且按钮定位只在真实尺寸下显现）。教训：视口/布局类
   回归要用真实窗口尺寸（1180×800）、多组行数（覆盖边界区间），并断言窗口内
   可见性（Absolute 元素 rect 完整、`y+H ≤ 窗口底`），不是只断言「内容能动」。
17. **拍平行的字段要当作渲染契约对待**（2026-11-16，箭头方向恒为收起态的
   根因）：`rebuildChangeRows` 构造 sideRow 时漏设 `open`，树展开正确但箭头
   永远显示 ▸——视图与数据静默脱节。既有测试只断言「行文本在场」，抓不到
   状态字段错误；行字段（open/depth/letter）要进断言（见 sidebar_row_test）。
18. **重读-比对-落地：身份不变的刷新必须先比对再动状态**（2026-11-22，焦点
   刷新把没变化的历史页整个重载的根因）：刷新全是「提示后重读」模型，但
   落地曾只有部分守卫。规则：身份变化（换 root/仓库/打开对象）才 eager
   invalidate；身份不变的例行重读一律后台读、应用前 `slices.Equal` 比对，
   一致就整体丢弃——不置 loading、不清选中/详情、不重建派生。守卫清单：
   `applyFile` same（文件）、`applyDiffState` sidesContentEqual（diff）、
   `reloadDirs` fsEntriesEqual（目录缓存）、`applyReloadedCommits` 首页前缀
   比对（提交历史，hash 含父链故首页代表全史）、`applyScanState`（扫描）、
   `mergeChanges` 逐仓库分段（watch 合并——整表比对恒不等，合并把段移尾）、
   `structureChanged`（仓库集合兜底）。两个边界：① Change/Repo/CommitRow
   只含 git 状态不含文件内容，纯内容修改产生的列表逐值相同，被正确跳过
   （文件/diff 视图才按内容比对，因为展示的就是内容）；② 测试断言刷新
   「跑没跑」别用时间戳比较——Windows 时钟粗粒度，同一刻度内的两次
   time.Now() 挂钟与单调读数都相等，`Equal`/`After` 都分不出（控制台打印
   会因 I/O 跨刻度造成「加了日志就变绿」的假象），走语义副作用（如
   clearErr 清哨兵错误）判定。
19. **git 测试夹具一律自洽：临时目录自建仓库 + 仓库级配置，不依赖全局/系统
   配置**（2026-11-22，本机无全局身份时 12 个用例失败引出的规则）：夹具建仓
   后立即 `git config user.name/user.email`（仓库级）；clone 场景用
   `git -c core.autocrlf=false clone`——clone 自带的 checkout 也必须关掉
   autocrlf，事后设 config 救不回 clone 已写出的 CRLF 工作区（git 会把
   CRLF 工作区判成已修改，pull 直接被拒）。已知平台边界：Windows/NTFS 的
   文件名冒号是备用数据流分隔符，`os.WriteFile("a:b.txt")` 落盘成文件 a +
   流 b.txt，冒号文件名用例在 Windows 上无法作为常规文件存在（search 契约
   的冒号断言按 GOOS 收缩）；另 git 2.54 的 grep 对含冒号路径一律把冒号
   替换成 U+F03A（连 -z 也替换），现代 git 上冒号路径的内容命中即使文件可
   建也可能失真——相邻产品问题，待议（Unix 行为 unverified）。

20. **编辑框失焦提交不能与「按下别的控件」同帧改布局**（2026-11-23，重命名
    时点其他 tab 首击失效的根因）：指针按下会触发重建，释放事件在下一次
    事件循环才到；若失焦帧立即把输入框换回文本、tab 收窄，后面的 tab 移出
    指针落点，`pointerUp` 的 inside 判定失败，首次点击被吞（第二次点击才
    生效）。规则：失焦提交延迟 `tabRenameBlurDelay`（80ms）落地，期间布局
    不变；焦点回来则取消挂起的提交。拖拽/菜单等改变 tab 宽度的收尾同样要
    避开「按下与释放之间」的窗口。

21. **跨平台图标/文字中线不要用像素墨迹验证，也不要手调固定 `MarginTop`**
    （2026-12-29，「macOS 写完 Windows 坏、Windows 修完 macOS 又坏」的根因）：
    `Row Align(Center)` / `AlignSelf(Center)` 已经让图标与文字的布局盒中心精确
    对齐；不同平台等宽字体的字形墨迹在行框内高低差 1–2.5 DIP，`tt.Image()`
    取墨迹中心断言会随字体度量在 macOS/Windows 之间来回失败。按平台补
    `MarginTop` 只是把失败挪到另一平台，且主题字号缩放后固定偏移还会继续
    偏。规则：垂直中线按布局盒中心断言（文本元素 `Y+H/2` 相等）；只有 SVG
    图标（跨平台光栅一致）才可与行盒中心做小容差墨迹比较；禁止为校字写
    固定垂直 `MarginTop`，需要视觉微调时从运行时字体度量/基线或官方
    `Align(Center)`、`Baseline` 派生，不给平台硬编码偏移。实现写法：同排
    图标+文字用 `Row` 显式 `s.Align(s.Center)`（必要时子项
    `s.AlignSelf(s.Center)`）让盒中心一致；整组在容器内水平居中时给 `Row`
    加 `s.Justify(s.Center)`（或父容器 `s.Align(s.Center)`）——横排主轴用
    `Justify`、交叉轴用 `Align`；横向顺序断言图标在文字左侧且间距符合 Gap。

## 组件库（widgets.go）

真机验证后沉淀的复用模式，新界面前先看这里：

- `tapRow(c, label, build)`：整行可点击按钮（label 供无障碍），内容走 Children。
- `badge(c, text)`：小号灰底圆角徽标（分区、分支、引用标签）。
- `iconButton(c, tk, key, label, tooltip, disabled, inkInset, draw)`：24px
  图标按钮（悬停底色并提亮图标、禁用降透明度、inkInset 收窄墨迹），返回
  Element 供调用点接 `Clicked()`。
- `emptyState(c, title, hint)`：居中空态（主文案 + 可选副文案）。
- `sideRow`/`sideRowView`/`treeList`：侧栏树三件套——拍平行类型、统一行渲染
  （行首 spacer 缩进+文件夹开/合图标+字母列+名称+固定右缘计数，选中画在行上；
  图标是 Path 矢量自绘 `drawFolderIcon`，官方 Tree 箭头同法，改图标观感只动
  这一个函数）、List 装配（选区跟随 id、键入跳行）。任何新的侧栏树形列表
  直接复用，数据侧只写「按展开态拍平」。
- `loadAsync(ws, load, apply)`（pipeline.go）：异步管线——load 在后台跑
  （不碰 workspace 状态），结果交 apply 在主线程落地；headless 整条同步。
  新的后台加载/写操作一律走它，不再手写 goroutine + win.Update；多返回值
  的加载用小结果结构体打包。
- `zoomImageView(c, bm, zoom, handle, label)` + `imageZoom`：可交互图片。
  官方 `ui.Image` 只做静态适配展示、`ui/mobile.Zoomable` 面向双指触摸，
  桌面滚轮缩放按官方 `zoom_test.go` 的 HandleInput 模式组装（仍是官方
  原语：HandleInput/Draw/Painter.ImageRegion/Clip，不自绘渲染）。滚轮/捏合
  缩放、拖拽/触控板平移、双击重置、方向键/+−/0；`imageZoom` 归调用方持有，
  传同一指针即联动（diff 并排两列）。视口尺寸由 Draw 写入（build 期布局
  滞后一 pass，首帧事件会被吞——实抓）。

## 显式偏差（README 亦列出）

- diff 上下文默认折叠（官方视图行为，点击分隔条展开）。
- 聚焦：打开文本/图片/diff 自动把键盘焦点送进内容区；滚轮/触控板始终跟随
  指针位置（命中即滚，与浏览器一致），不跟随焦点。
- heic 图片不支持（MyGo `DecodeBitmap` 支持 PNG/JPEG/GIF/WebP/BMP）。
- Markdown 链接点击行为：所有链接需按住 Ctrl/Cmd + 左键点击才跳转（普通左键不跳转），按住 Ctrl/Cmd 悬停立即显示目标提示；外部链接按官方组件默认（http/https/mailto 打开）；相对/绝对文件链接在应用内打开（含 `../`，远程同样生效），跨文件 `#锚点` 直接进预览并滚动定位。
- pull 默认只允许快进，分叉时需用项目卡 pull 的 caret 选 `--rebase` 或外部处理。
- 提交搜索首次输入时加载完整历史（当前检出分支 HEAD 可达，`git log HEAD`），超大仓库需要等待传输。
- 搜索结果是发起时的数据快照，之后工作区变化不自动更新结果，重新搜索才是最新（2026-11-22 定为特性：与「重读-比对-落地」的会话状态保留一致，搜索命中也属于用户正打开的会话，被动清空/刷新反而丢上下文）。

2026-12-28（MyGo 1.0 文档规范修复）：升级 beta.17 后按 docs/ui 全量文档 + `go tool mygo skills get maintenance` 对全仓审查并修复写法偏差：线程模型按 beta.17 `onMain`/docs app.md 更正（主线程直接执行，去掉 `SetTitle/Focus` 的 goroutine 包装）；macOS 补 `OnWindowAllClosed`/`OnActivate` 重开窗口；模态面板补 `Label`/`TabStop(false)` 与主题 Spacing 派生内边距；二次确认与移除服务器改用 `ui.AlertDialog`（放弃可滚动等宽详情卡，改为消息文本；默认焦点取消、点外不关闭）；改动树/文件树/搜索结果树迁移官方 `ui.TreeBase`（展开集合与模型镜像、Watch 同步懒加载/收起状态；分组标题不再置顶而是树条目）；提交历史按用户决定保留 List 并补 Label/语义（不迁 ui.Table）；标签页改 `TabsBase + ui.For` 键控常驻，横向滚动落 `tabs.List` 的 `Overflow(ScrollX)`，关闭按钮恢复默认对读屏隐藏，重命名输入框补 Label/稳定 Key 并用 AutoFocus；列表/对话框/Dialog 补无障碍 Label，Dialog 快捷键在模态内由面板 `OverlayShortcut` 承接；连接表单、规则列表、入口页最近列表等收窄 DynamicOn 重建、表单信号持久化并用 Invalid/ErrorMessage/RoleAlert；项目卡禁用说明改 `AccessDisabled` + 绑定、Group.Label、共享样式；diff `HunkActions` 修改补 Refresh、打开聚焦改 AutoFocus；字号令牌随 Theme.FontSize/Rem/TextScale 缩放、LightDark 提升包级变量；全局 diff 布局偏好由 app 共享信号驱动，`leftModeSig` 持久化；错误/刷新节流接入 workspace 时钟；`mygo.json` 补 `linux.webview: false`；Tester clean 断言补 OwnedWrites/StoreWrites。
