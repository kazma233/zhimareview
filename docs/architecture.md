# 架构与关键实现

面向维护者的代码地图与实现约束。功能与使用见 README.md。

## 结构

```
main.go              进程入口：单实例锁（二次启动仅聚焦已有窗口）与开窗流程
app.go               application 壳（单窗多 tab、tab 管理/会话恢复/落盘、窗口生命周期）
appmenu.go           应用菜单：Cmd/Ctrl+W 关标签页与非 mac 退出项的归属源
workspace.go         workspace 状态机（pick/work 两态）与顶栏/左栏视图切换/页面/右栏收起路由、面板头行、入场视图
pipeline.go          loadAsync/loadAsyncView 异步管线：后台计算（接收 ctx，取消后不调用 apply）+ 主线程落地，headless 下整条同步；taskSlot 管互斥读任务取消（重扫/换仓库/换详情/开关文件 diff），taskRoot 管 shutdown 根取消，ui.Async 只用于纯视图局部（分工见决策记录）
scan.go              扫描编排、派生重建、仓库/改动模型查询与按需刷新
picker.go            选择态：入口按钮 + 最近目录列表（路径模糊搜索，筛选只更新列表不重建搜索框；路径换行完整显示+tooltip；进入按钮与移除按钮为兄弟节点，移除在行 hover 或键盘焦点在行内时可达并落盘）+ 进入工作区（目录浏览由 dirpicker 承载）
dirpicker.go         应用内目录选择器：模态浏览 + 路径模糊搜索（逐键过滤、跨 / 换层、确认落点优先级），读取一律经 fsx.FS
transport.go         根规格（本地路径 / ssh://user@host/path）与建连管线、远程工作区落地
connectdialog.go     连接远程模态：目标/认证方式（密钥/密码）/密码表单、未知主机指纹确认、错误行；表单信号持久（不随 p.rev 重建），在途时控件禁用、主按钮 busy（连接中…）、取消仍可点；错误经 RoleAlert/Invalid/ErrorMessage 关联字段；密码输入框在密码模态打开或切到密码认证时自动聚焦
servers.go           SSH 服务器档案接入与已保存服务器列表模态（密钥档案自动建连并只在被点行显示连接中…、密码档案转密码模态、移除档案）；编辑/移除按钮 hover 或行内焦点可达
remote.go            单仓库 fetch/pull 与全部 fetch 的编排（不走模态：批量期间各卡 fetch 按钮禁用转圈；失败写入仓库 opErr，项目名右侧错误图标 hover 展示正文）
tabbar.go            自绘标题栏 tab 条（三平台统一 32 高，TabsBase + ui.For 键控常驻行，拖拽/关闭 + ＋ + 颜色/重命名 + DragWindow；横向滚动由 tabs.List 自身 Overflow(ScrollX) 承担；右侧控制组与关闭钮随标题栏高度等比缩放）；tab 颜色右键菜单预设色项带同色圆点（menudot.go 生成/缓存菜单 PNG 图标）
tabgroups.go         自动配色规则：路径规整、glob 匹配、优先级、config 清洗与有效颜色解析
tabgroupdialog.go    自动配色规则模态（列表/新增/改色/删除，即时落盘；ui.For 按路径键控常驻行，色点用 RoleRadio+Checked 单选语义；openRev 挂载，列表/错误/草稿色各自信号驱动，不重挂弹窗）
notification.go      应用内通知浮层：ToastViewportBase 自定义右下角常驻/1 秒兜底通知（错误/警告手动关闭、同 ID 替换、置顶不占布局）；notify*/dismissNotice 显式收 *ui.Context（处理器内 ui.Current()，应用级操作用 application.uiCtx，nil 安静跳过），不靠 recover 吞 ui.Current panic
errdialog.go         错误弹窗：标题 + 可滚动正文 + 复制/关闭；弹窗壳随 errOpenSig 挂载，打开期间新错误经 errRev 绑定更新；复制结果走通知（成功 1 秒/失败常驻）
confirmdialog.go     二次确认模态：官方 ui.AlertDialog（标题 + subtitle/detail 合成消息、AlertButton 取消 + 确认，破坏性 Destructive），默认焦点取消、外部不关闭；不可逆动作（还原文件/块/提交、移除服务器）统一经 askConfirm/AlertDialog 进入模态栈
dialog.go            通用模态骨架：标题/副标题（支持绑定文本）、分隔线、正文与底部动作、默认宽度与主题 Spacing 派生内边距；面板 Label 命名 + Focusable().TabStop(false) 使打开焦点落作用域根且不多占 Tab 停靠位；panelShortcuts 供模态内覆盖层快捷键
modal.go             workspace 模态栈管理：modalManager（栈序/关闭回调/层叠关闭，含 confirm）+ mountModal（open signal 与关闭回写统一挂载）
widgets.go           复用组件：tapRow/badge(ui.Badge)/emptyState/iconButton、侧栏树 sideRow/sideTree/sideTreeRowView（官方 TreeBase 语义：RoleTree/左右键开合，展开集合与模型镜像同步；平铺列表 flat list 仍走 List）、左栏头行两档分段（leftViewSegment：差异/目录）+ 分段右侧图标开关（差异视图 diffLayoutToggle 列表图标、文件视图 dirFlatToggle 目录压缩图标；无文字、无边框/底色的 `ToggleBase` 图标开关，按下只换图标色，共用 leftHeaderIconToggleStyle 且与分段同高）、可缩放图片 zoomImageView（接受 ui.ImageSource：位图/SVG 经官方 Image + Pose 缩放平移；imageZoom 状态归调用方，多视图共享即联动；Focusable+键盘+Element.Ref 供打开请求聚焦）
search.go            全局搜索浮层（Cmd/Ctrl+Shift+F 唤出，打开后由 Dialog panel OverlayShortcut 接收再唤出聚焦；输入阶段只搜工作区全范围文件名/目录名，名字搜索首轮立即、连续输入防抖并取消旧 git 搜索——取消语义覆盖远程 exec：RunContext 的 ctx 经 runRemote 到 SSH.Output 关闭 session channel，跨仓库并发 8；回车切到内容搜索并清空名字命中，两种模式互斥；结果用官方 TreeBase（RoleTree、Label("搜索结果")）由 rowsSig/treeRootsSig 更新，状态文案单独 DynamicOn，匹配词用 TextHighlight 标出，内容行按实际行宽有界量宽排版（放得下展示整行原文，命中在可见宽度外时只裁前缀让高亮保留，行尾由 SingleLine 省略；超长行不整行 shape/复制）；浮层尺寸随窗口缩放，结果区占剩余高度；Dialog panel.Label("全局搜索")；点中结果收起浮层保留结果）
sidebar.go           改动树构建（分区组、跨仓库折叠、状态色继承）与列表排序
diffview.go          diff 视图接入（editor.DiffView + 逐块/整文件还原）、图片/SVG 两侧并排对比（含不支持特性底栏）与写操作编排；同会话文本内容变化复用 DiffState 并 Reset 两侧缓冲保留滚动
history.go           提交历史数据与管线（当前分支 HEAD 可达提交的加载、分页、世代、筛选、详情、revert）；提交详情外层滚动位置按提交 hash 持有（同提交重挂/切布局保留，换提交回顶）
historyview.go       提交历史页渲染（列表/表头/行/提交详情 diff；首次加载由 ws.view 根部 Watch（mainTabSig + activeRepoSig）apply 触发，不在 view body 或 Post 启动）
repocards.go         右栏项目卡数据：分支状态、远程操作在途/结果、改动计数与卡片展示名
repocardsview.go     右栏项目卡渲染：卡片列表（structureRev 定结构，rev 走内容绑定）、项目区头行统计与全部 fetch 入口（禁用原因走 AccessDisabled+Tooltip 绑定，随 projects/fetchAll rev 更新）；卡片 fetch/pull 按钮在途禁用转圈、无「fetch 中…/完成」文字徽标，失败在项目名右侧显示错误图标（hover 展示正文）；右栏收起时整块不挂载；pull 分裂按钮走 ui.SplitButton，Group.Label 命名
dirmode.go           文件列表视图数据：目录树懒加载/聚合（TreeBase 层级根 + 平铺 rows 快照）、激活/刷新入口与重读目标集；单目录链压缩（flat 默认开启，行 id=链首/abs=链末端/标签用 / 拼接，整链展开收起，链中间目录记 expanded 供刷新/定位/切模式）、根单链仅首读自动展开一次、统一链推进（隐藏视图/断线/失败停止，自动刷新不重试失败层，显式入口重试失败层一次）；visibleEntry 目录可见口径（与选择器共用）
dirlocate.go         左栏文件列表定位：diff 右键定位状态（dirLocate）、祖先链解析、展开/刷新与滚动选中消费；压缩链内目标行与 TreeBase 拍平顺序对齐
fileview.go          文件查看与打开/重载/跳行（editor.View 只读高亮/图片/二进制/图片扩展名；SVG 与位图统一按扩展名分流；同文件文本重载复用 editor.State 并 Buffer.Reset 保留滚动）
imagepreview.go      图片预览统一解码与展示辅助：decodeImagePreview（.svg 走 ui.ParseSVG 并带回 Unsupported 列表，其余 ui.DecodeBitmap，Markdown/文件/diff 共用）、图片来源自然尺寸、SVG 不支持特性底栏（空列表不挂载）
mdview.go            Markdown 预览会话（本地/SSH 统一）：会话级 markdown.Options 与传输快照（fsx.FS/remote/transportGen/基准目录），统一路径解析 resolveMDTarget（../ 相对路径、file:、percent、query/fragment、拒绝未知 scheme），图片经 fs 读取解码（data: 内嵌图内存解码）并按 stat 变化刷新，相对链接经 OnLink 应用内打开（远程转 ssh:// 模型路径；同文件 no-op、缺失/目录走通知）、跨文件 #锚点（含改动文件的 diff 预览）首帧后滚动定位
theme.go             设计令牌：色调三层（主色/状态色/中性色；状态色固定中调，紫/粉预设色用包级 LightDark 成对取色保证深浅对比）、字号阶梯与行度量以 func() float32 响应式闭包随 Theme.FontSize/Rem/Spacing/Radius/ScrollbarWidth 派生（直接传 s.FontSize 等单值 Style，s.Padding 多边值用 func() s.Edges），PopupShadow
logging.go           应用日志与诊断：初始化 slog JSON Lines、日志开关/级别、脱敏/假名化、失败状态冷却与关键事件
settingsdialog.go    应用级「设置」模态（openRev 挂载、stateRev 驱动绑定）：日志开关/级别、日志路径展示、打开日志文件夹、导出诊断包（忙碌时禁用+导出中…保留宽度）；操作失败走通知不内联占位
diagnostics.go       诊断包导出（白名单 zip：当前日志+最近备份+crash.log+summary）与崩溃输出覆盖
watch.go             WatchFiles 监听循环、按仓库合并刷新、结构兜底
internal/applog/     日志基础设施：自写按大小/备份数/天数/gzip 轮转（无第三方依赖）、动态级别/开关、写失败隔离、JSON Lines 与脱敏工具
internal/fsx/        文件系统传输抽象：FS 接口（Roots/Home/ReadDir/ReadFile）+ 本地实现与 SSH/SFTP 实现；浏览组件与传输解耦，SSH 远程支持计划的承接点
internal/git/        git CLI 封装：仓库发现、porcelain 三区、对象读取、暂存/整文件还原/revert、log 解析、fetch/pull、分支跟踪状态、全局搜索
internal/store/      最近目录、会话、服务器档案与全局配置 JSON 持久化（会话按 tab 记录根目录/名称/手动颜色；config.json 存 diff 查看偏好、自动配色规则与日志开关/级别；ssh_servers.json 存非秘密 SSH 服务器配置 `user/host/port/auth`）
```

## 关键实现说明

- **渲染模型**：MyGo 1.0 的 view 在窗口打开时于主线程构建一次，之后由 `ui.Signal` 驱动局部重建。根视图只保留 `app.view` 的 `contentKey{workspace, rev}` 与 `ui.TabPanels`；文件/diff 的主区路由用 `mainRev` 单独重建，侧栏、项目和列表不跟着重挂，编辑器也不再套额外 `Dynamic`（多层重建会让 editor 量不到视口）。内容变化时的滚动位置保持统一口径：只读文本同文件重载复用 `editor.State` 并 `Buffer.Reset`，主 diff 同会话文本重载复用 `DiffState` 并 Reset 两侧缓冲（滚动/展开/选区按行映射），提交详情外层滚动由 `historyPane.detailScroll`（按提交 hash 持有，同提交重挂/切布局走 `TrackScroll`，同提交已加载完成早退，换提交回顶）承接，Markdown 预览由会话级 `ui.ScrollState`（`fileView.mdScroll`/`diffPane.mdScroll`，容器走 `TrackScroll`）承接：watch 重载换内容重建预览容器时还原到上一帧位置（新内容更短则贴底），不甩回顶部；打开新文件/diff/提交会话换新状态从顶部开始。图片内容变化仍归位缩放，同内容重读早退不重建。主区头部两组独立分段控件：diff 头部（含历史详情）的「统一/分栏」（`layoutSwitch`，文本 diff 与加载中显示，文本 diff 可用并写全局布局偏好，加载中/预览态禁用，二进制不显示；历史详情始终可用）；Markdown 的「源码/预览」（`sourcePreviewSwitch`，会话态、不写布局偏好，只读 Markdown 文件与 Markdown diff 显示，默认源码，加载中禁用；历史详情不提供 Markdown 预览）。非 Markdown 只读文件、图片、二进制不显示任何内容切换控件；带改动的文件从文件列表打开一律进 diff（原「查看 diff」勾选已移除）；只有无改动文件走只读文件查看，无改动 Markdown 默认源码、可切预览。「展开未修改」开关在 diff 头部紧邻内容控件，不另加中线分割，槽位恒占 24×24（加载中/二进制时留空，文本 diff 落地后才挂载开关，内容控件与开关不移位；Markdown 预览态保留槽位但禁用），图标与文案绑定 `DiffState.Expanded()`（含分隔条分步展开）；切左栏文件列表不影响主区 diff 头部。打开 diff/文件即 bump `mainRev` 切到新会话的加载态（中心 spinner `loadingState`），落地必 bump——文本与二进制两条分支都要（二进制漏 bump 曾致「点击没反应」）；早退守卫只对同一会话的 watch 重读生效（`fileID` 含分区），新会话即便内容相同也落地，否则 loading 永不清。编辑器卸载/重建时的焦点移交由框架负责（beta.14 起在清理旧内容前把焦点移出）；打开请求的 `focusPending` 只负责把键盘焦点送进新内容区。搜索命中的 diff 行定位在 `ui.AfterFrame` 里按首帧布局后的视口高度滚动一次。侧栏/历史/搜索/项目卡各用自己的面板 signal 增量更新：改动树、目录树、提交列表的数据源是 `Signal[[]row]`，折叠/分页只更新 keyed rows，滚动位置保留；搜索/错误/弹窗用独立 open signal/开合信号挂载，不再通过重挂主内容显示。左栏视图同步镜像 `leftView` 并写 `leftViewSig` 切换，默认 diff（`ui.Show` 只构建激活分支，文件视图隐藏时不创建列表/空态/订阅、不读目录）；右栏收起同步镜像 `rightCollapsed` 并写独立 `rightCollapsedSig`，由 `Split.Collapsed` 控制，不重挂主内容。输入框等高频状态不 bump 整页。列表空态与列表平级用 `ui.Show` 切换，不挂 `List.Children`：1.0 只在无行时把额外子元素当滚动内容流排版，`Height(Fill)` 在那里解析不出高度，空态会缩成顶部一条。统一/分栏切换重挂 `DiffView` 时复用同一 `DiffState`（beta.11 起框架负责重挂绘制），文本内容变化也复用同一状态并 Reset 两侧缓冲保留滚动/展开（首次打开或从图片/二进制切回文本才新建）；展开图标与文案绑定 `DiffState.Expanded()`，反映包含分隔条分步展开在内的真实展开态；面板头行统计用 `ui.Text` 绑定面板 rev，空态绑定 rev 与 `scanningSig`，扫描开始/结束都 bump；扫描态只由顶栏刷新按钮的转圈与禁用呈现，头行与内容区不留「扫描中…/刷新中…」文字。
- **SVG 预览与图片底栏（2026-12-30）**：文件查看器与主区 diff 对 `.svg`（大小写不敏感，含文本形态、无 NUL）按图片预览，不再落源码/文本 diff；按扩展名先分流再解码，统一走 `imagepreview.go` 的 `decodeImagePreview`（SVG 用 `ui.ParseSVG` 并取 `Unsupported()` 列表，其余走 `ui.DecodeBitmap`；Markdown 图片解码共用）。`zoomImageView` 接受 `ui.ImageSource`，位图与 SVG 都由官方 `ui.Image` 承载、用 `Style.Pose` 以视口中心缩放/平移，SVG 的 `currentColor` 取主题正文色并跟随深浅主题。图片区域底部在 `Unsupported()` 非空时挂载 `svgUnsupportedFooter`（`不支持的特性：…` 单行省略 + tooltip），列表为空时整行不挂载；文件查看器一份，diff 旧/新两列各自一份。diff 的 `loadSides` 对图片扩展名（含 SVG）绕过 git 二进制探测并按分区取两侧字节：旧侧取 git 对象（unstaged 取索引 `:0`、staged 取 `HEAD`），新侧 unstaged/untracked 取工作区/SFTP、staged 取索引 `:0`；解码失败单侧显示占位不影响另一侧；本地与 SSH 共用同一套判定、解码、刷新与错误口径。
- **目录单链压缩与 flat 模式（2026-12-30）**：文件列表视图默认开启 flat（`dirPane.flat`，头行两档分段右侧的 flat 图标开关：lucide folder-minus（目录加/减号，表示收起中间层级），无文字、无边框/底色，Label「flat 模式」，按下只换图标色、默认按下；关闭回到原有逐级分行展开）。`dirChain` 从目录条目沿缓存延伸：`visibleEntry` 过滤后的条目恰好只有 1 个目录且无文件时并入同一行，遇到空目录（并入链尾同一行）、文件、多条目、未缓存层或读取失败停止；标签用真实 `/` 拼相对路径（如 `a/b/c`），行 `id` 取链首保持展开/选中稳定，`abs` 取链末端（右键复制路径/名称、暂存目录作用于末端），聚合取子树。一行整链展开/收起：收起保留已解析的 `a/b/c` 标签，中间层无独立行；链打开时中间目录也记入 `expanded`（并保留在 `expandedSet`，TreeBase 忽略非行 key），使 `dirReloadTargets` 覆盖链上各级、切回非 flat 保持展开层级、定位祖先展开一致。`dirChain`/行派生只沿有效缓存（`dirCacheValid`）延伸：失败层的旧缓存不参与压缩/推进，也不派生其子行。`advanceDirChains` 是唯一链推进入口，每层经 `loadDir` 串行加载；隐藏视图、断线、换根/`transportGen` 作废时停止。自动路径（`applyDir`/`applyReloadDirs`）传 `retryFailed=false`，`reloadDirs` 跳过带失败标记的目录，watch/poll 不重试失败层；显式入口（`ensureDirView`/`toggleDir`/`syncDirExpanded`/`locateFileInList`/flat 切换）触发一次 `advanceDirChains(true)`，失败层每次显式入口最多重试一次。根是隐式展开没有根行：flat 下根下恰好只有 1 个目录且无文件时，只在根首读成功时由 `rootAutoPending` 自动展开一次并续加载；之后刷新/切回视图或用户显式收起都不会再自动打开。刷新重读链中间层发现新增文件/多目录时拆链，末端新增唯一子目录时延长并继续加载；SSH 与本地同管线（模型路径带 `ssh://` 前缀，标签只取条目名）。
- **剩余高度与滚动**：列内内容一律 `Grow(1)` 占剩余高度，不用 `Height(Fill)` 叠加头部；文件查看设置 `NoScrollPastEnd`（diff 的 `ScrollPastEnd` 默认关闭），滚轮到底停在最后一行贴底，避免「滚到底出现空白页」。MyGo 覆盖式滚动条画在滚动容器框边缘、不占布局（`docs/ui/scroll.md`；框架 `Table.barRoom` / `editor.trackWidth` 均按轨道宽预留，AppKit 口径）。应用统一以主题令牌 `ScrollbarGutter`（轨道宽，默认 12）作滚动内容区的**左右对称内边距**：右侧同一段即滚动条槽，左侧镜像同宽（树/搜索列表由 `sideTree`/`treeList` 提供，最近目录、提交列表/详情、项目卡、目录选择器由各自容器提供），表头/工具行/面板头行共用同一边距，避免只在右侧让位显得不对称。
- **线程模型**：MyGo API 可从任意 goroutine 调用——当前线程就是主线程时直接执行，其他线程的调用会投递到主线程并同步等待结果（不要在持有主线程也要获取的锁时调用；帧内直接调用 `SetTitle` 等窗口 API 是安全的）。后台数据更新仍通过 `post`（= `win.Update`）回主线程，落地后 bump 对应面板 signal；`App.Path` 只加锁读配置不 hop 队列，线程安全。
- **git 写操作**：进程内写互斥 + `index.lock` 撞锁退避重试——应用暂存/还原/revert 与外部 git 写（IDE 提交等）并发时会撞锁。读命令统一 `GIT_OPTIONAL_LOCKS=0`：status 不再机会式写 index——这份写入既与外部 git 撞锁，又会被文件监听当成事件驱动「采集 → 写 index → 提示 → 再采集」自激励回环（决策坑 6）。
- **watch 刷新口径**：可归属的目录级提示触发仓库重采（在途去重，落地后补采）；"." 全量提示只做打开内容的读-only 重载与文件列表视图激活时的目录列表重读，不触发重采集——它无法归属到仓库，根仓库 `.git` 的目录项变化恰以它到达（决策二十三）。文件列表视图隐藏时（切回 diff 或提交历史页）watch/poll 跳过目录重读，切回文件视图或从历史页返回工作区时由 `ensureDirView` 统一刷新根与已展开缓存目录；共享的目录行/状态色派生仍随 `applyChangedModel` 统一重建。仓库集合变化由 15s 兜底扫描覆盖，.git-only 变化由焦点刷新覆盖。
- **后台读取消与 `internal/git` ctx**：`workspace` 持有根任务 `taskRoot`（`shutdown` 取消）与各业务 `taskSlot`（`scanSlot` 重扫互斥、`collectSlot` 增量采集、`histListSlot`/`histReloadSlot`/`histDetailSlot` 历史列表/重读/详情、`contentSlot` 主区文件与 diff 会话）；`loadAsync(ws, ctx, load, apply)` 在 `ctx.Err() != nil` 时不调用 `apply`（各槽位只在新任务/清空状态已接管后取消旧任务，故不会在 loading 中途悬挂；`setActiveRepo` 仓库变化先 `invalidateCommits` 再 Set `activeRepoSig`）。写操作、SSH 拨号、fetch/pull 收尾传 `context.Background()`，不参与读刷新取消。`internal/git` 只读命令提供 `...Context`（`RunContext` 已包装 `context.Canceled` 供 `errors.Is`），`mapLimitContext` 取消后不再启动排队中的子进程，远程 `find`/git 经 `conn.Output(ctx, ...)` 关闭 SSH channel 终止远端进程。
- **测试**：视图测试统一经 `testutil_test.go` 的 `newTester`（包 `ui.NewTester`）创建，`t.Cleanup` 自动跑 `assertTesterClean`（`Untracked`/`StaticEffects`/`OwnedWrites`/`StoreWrites` 四项全绿），避免逐用例漏写；异步工作经 `loadAsync` 管线——headless 下同步执行避免竞态。扫描与 watch 两条模型写入路径按世代/待采排序：扫描在途时采集排队，落地后补采，同根旧扫描不覆盖新扫描。
- **挂载契约**：布局内容必须在 `Children` 闭包内创建，闭包外的元素不会挂到该父节点；`ui.Dialog`、`ToastViewportBase` 等 layer 注册 API 在 view 顶层调用，由框架 layer 承载，不属于布局挂载。
- **有状态控件**：Tabs / Segmented / TextInput / Split / TreeBase 构建前统一 `.Key(...)`（`Element.Key` 仅作自动化稳定命名，不承担重建/滚动重置语义）；选中/输入值用 `ui.Signal` 承接，模型派生面板用 `ui.DynamicOn` 重建。
- **tab 重排与重命名**：1.0 的交互回调在构建结束后执行，关闭/新建/重排直接按当时的 `*workspace` 身份落地，不再需要帧内队列；重命名在标签内用 `TextInputBase` + signal，失焦延迟 `tabRenameBlurDelay` 由 `Context.After` 一次性提交——按下别的控件时释放还没到，立即收窄 tab 会让点击落空。
- **tab 自动配色**：规则存 `config.json` 的 `tabGroups`（应用级），匹配整条 work tab 根路径，不自动上溯祖先；`*` 单层、`**` 任意层（含 0 段，故 `/**` 含自身），分段匹配用 `path.Match`，不引第三方 glob。手动色/显式 `none` 优先于规则；规则间字面段多者更具体，同段数 `**` 少者更具体，再比字面字符，最后按添加顺序。预填当前根路径时按字面转义 glob 元字符。规则色不写 session，改规则即时影响既有 tab；加载时清洗手改配置与旧会话的非法色键。
- **全局 diff 查看偏好**：`store.Config.Diff`（config.json，归 application、所有 tab 共享）只有两个值：统一/分栏、展开未修改；布局由共享信号 `application.diffLayoutSig`/headless `workspace.localDiffSig` 驱动，一个 tab 切换时其余已挂载主 diff/历史详情跟随重建；打开 diff/文件只读配置，显式切换控件才写内存并同步落盘。history 详情与主 diff 共用布局值。无配置文件/损坏/非法 layout 按默认值（统一、折叠）。
- **模型变更收尾**：扫描与 watch 合并落到 `applyChangedModel`——先重建派生（`changeByAbs` 决定带改动文件进 diff 的分流，`projects.rebuild` 重建项目卡改动计数并裁剪已消失仓库的状态），再让打开中的 diff 跟随模型（`reconcileOpenDiff`：同分区不动、分区改变 `adopt` 后重读、目录入口改动消失回落只读、否则关闭），最后重建侧栏行。`git.CollectChangesChecked` 返回读取失败的仓库，失败仓库沿用上一版条目，避免瞬态 git 错误被当成「改动消失」。
- **全部 fetch 与单仓库远程操作反馈（2026-12-28 修订）**：`git.FetchReposProgress` 在后台按仓库回调 start/done，回调经 `ws.post` 回主线程更新 `fetchAllPane`；`applyResults` 再用最终结果校准（防漏/防重）。全部 fetch **不走模态**：头行「全部 fetch」运行中禁用，每张项目卡的 fetch 按钮在整个批量期间禁用并转圈；完成后无「完成」提示。单仓库 fetch/pull 在途时对应按钮禁用转圈（fetch 按钮或 pull 主体），其余动作禁用，不显示「fetch 中…」文字徽标。失败信息统一落 `projects.opErr`（`fetch 失败：…`/`pull 失败：…`），项目名右侧显示错误图标、hover tooltip 展示完整正文（批量运行中失败项经 `fetchAllPane.failedItemError` 即时显示；结束后由 `applyFetchAllResults` 写入 opErr）；失败不弹错误弹窗。`beginFetchAll` 清旧失败，`clearResults`（手动刷新）清空失败记录，单仓库成功清该仓库失败。
- **通用模态与反馈归属**：`dialog.go` 的 `showDialog` 统一标题/副标题（支持 `titleLive` 绑定、面板 `Label` 命名 + `Focusable().TabStop(false)` 使打开焦点落作用域根且不占 Tab 停靠位）、分隔线、正文与底部动作，面板内边距按主题 `Spacing(5)` 计算；`dialogCard` 统一正文滚动卡片（Surface + 内边距，水平内边距取 14 与 `ScrollbarGutter` 的较大值，右侧给覆盖式滚动条让位），错误/设置弹窗共用；二次确认与移除服务器改走官方 `ui.AlertDialog`（`AlertButton`、破坏性 `Destructive`、默认焦点取消、外部点击不关闭），长说明放弃可滚动等宽卡改 message 文本。`modal.go` 的 `modalManager` 统一管理 workspace 级可叠模态（目录选择器/服务器列表/连接弹窗/移除确认/二次确认）的栈序：后开压顶且下层保持打开，关闭顶层回到下层，关闭下层从顶向下连带关闭；各 pane 状态 closer 在 `newWorkspace` 注册，`mountModal` 统一 `DynamicOn + open signal + Watch 回写` 挂载模式。弹窗壳只在开合信号（各 pane 的 `openRev`/`openSig`）变化时挂载，打开期间状态变化只走绑定或局部 `DynamicOn`，不重挂弹窗、不重播入场动画；设置与配色规则是应用级模态，各自 `openRev` 挂载、不再随 `a.rev` 重挂。反馈归属见 AGENTS「反馈归属」：不阻断的操作错误/警告与复制结果走 `notification.go` 浮层（设置模态操作失败、复制失败等），阻断/确认类走模态（错误弹窗、`confirmdialog.go` 的还原确认）。服务器列表行以认证图标（钥匙/锁）开头，后接目标文本；密钥档案自动建连在途时列表保持挂载，只在被点行显示 spinner + 连接中…，其余行与新建按钮禁用；新建/编辑连接模态只保存档案不拨号，保存后关闭并刷新列表；移除先弹二次确认。连接模态在途时表单控件禁用、主按钮 busy（连接中…，最小宽度 112 保留宽度）、取消仍可点。
- **布局稳定、信息与可访问性收口（2026-12-28）**：历史工具栏结果计数/搜索中文案占固定 64 宽槽位（空时留白），合并提交复选框不横移；diff 头部展开开关恒占 24×24 槽位（加载中/二进制留空），左栏分段与右侧开关落地不移位；tab 未读红点常驻 6×6 圆点槽位（只切换危险色，无错误时透明），不只出现红点推挤后续 tab；远程连接状态收口到主区空态（2026-12-30 移除顶栏徽标与左侧栏重复断线提示）；设置模态不再有内联错误行。主信息补全：顶栏根路径/文件头部/最近目录/提交详情主题均带完整 tooltip（最近目录与详情主题完整换行）；diff 头部第二行显示所属仓库名 + 分区，多仓库同名文件可区分。主题层状态色沿用 IDE 习惯的固定中调（M 明黄 `#f59e0b` / D 红 `#ef4444` / R·C 天蓝 `#0ea5e9` / A·U 绿 `#10b981`），diff/文件列表的文件名与状态字母同色（不把文件名改成中性色）；tab 紫/粉预设用 `s.LightDark` 成对取色；圆角/阴影/图标描边收敛到令牌或统一 lucide 2.4，`×` 字形改为矢量 `icClose`。可访问性：目录箭头无障名随开合在「展开/折叠」间切换；最近目录行与服务器行的选择区/浮动动作拆成兄弟按钮各有 Label，浮动动作在 `GroupFocusWithin` + `row.FocusWithin()` 时可选可点；tab 关闭钮 20×20、行删除钮 20×20（关闭钮对读屏隐藏，改由 Delete/Backspace 关闭）；弹窗面板 `Label` 命名并以 `Focusable().TabStop(false)` 让打开焦点落作用域根、不额外占 Tab 停靠位。搜索浮层已开时再次唤出由 Dialog panel `OverlayShortcut` 触发 `focusTick` 把焦点送回输入框。还原文件/还原此块/revert 提交必须先过 `confirmdialog` 确认，取消不改任何数据（后续已改用官方 `ui.AlertDialog`，见上）。
- **左栏 diff / 文件视图与右栏项目卡收起（2026-12-21，修订二十六/二十七次决策）**：工作区页左栏承载 diff 视图（默认）与文件列表视图，头行用两档分段控件 `差异 / 目录` 选视图；分段右侧是当前视图的上下文开关——差异视图为列表图标开关（lucide list，无文字、无边框/底色、Label「diff 布局」，按下变 Accent 色；按下平铺列表、松开层级树，只写 `tree.layoutSig`），文件视图为 flat 图标开关（lucide folder-minus，无文字、无边框/底色、Label「flat 模式」，按下变 Accent 色、默认按下；单链压缩与逐级展开规则见上一节「目录单链压缩与 flat 模式」）。分段整框与右侧开关共用 `leftHeaderControlH`（`RowH - Space(0.5)`）同高同顶边。原「切换左栏视图」与「切换列表布局」两个 icon 按钮与三档控件均已移除；`leftModeSig` 持久承接两档分段状态，仅文件/diff 页头分支按 `leftViewSig` 切换，树/列表布局切换不重造头行；选目录写 `leftViewSig` 并按需加载目录，选差异只写 `leftViewSig`，布局保持；头行 Set 信号前先 `ensureDirView` 同步展开集合，避免视图同步构建时 Watch 对账误收起；文件视图不显示时完全不挂载（`ui.Show`），目录首读/重读按视图激活态收口在 `dirmode.go`（`dirViewVisible` 含工作区页判定 `mainTab == 0`，历史页按隐藏处理；扫描/远程进入默认 diff 不读目录，`setLeftView(files)` 与从历史页返回工作区的 `enterMainTab` 经 `ensureDirView` 加载根或按 `dirReloadTargets` 刷新根与已展开缓存目录，含根带失败标记的旧缓存与根加载在途时仍刷新其余已展开缓存目录；watch/poll 仅 `dirViewVisible` 时重读），目录缓存/行/状态聚合仍由 `dirPane` 统一维护（共享 changes 派生不按视图复制）。文件列表视图只在工作区页；历史页保持提交列表/详情，不涉及文件树。右栏只剩项目卡，跨两页常驻；顶栏最右图标（工作区/历史共用）同步镜像 `rightCollapsed` 并写 `rightCollapsedSig`，外层 `Split.Second().Collapsed(...)` 隐藏第二格与分隔条并保留右栏宽度，面板内容再套 `ui.Show` 收起时不挂载（卡片侧 Watch/分支状态补读随之停止），展开重新挂载并保留 Go 侧状态（当前项目/滚动/结果）。项目卡按 `ws.repos` 稳定排序，区域独立滚动占满右栏高度；卡片第二行为分支图标 + 分支名（上游已删除时分支名与图标标红、不显示跟踪计数）+ 待拉取数（↓）、待 push 数（↑）+ `N 个变更`（`0` 显示「无变更」），各项依次跟在分支名后；失败信息由项目名右侧错误图标 hover 展示；重名仓库回退完整路径；当前项目从扫描结果消失时自动切默认仓库并失效历史。项目区头行统计（`N 个 · M 个变更`）与 diff 面板各自用面板 rev 绑定更新，扫描中不再追加文字后缀；扫描态统一由顶栏刷新按钮呈现：`scanningSig` 驱动按钮转圈与禁用（首次扫描、手动刷新、焦点/切 tab 刷新、pull 重扫与 watch 兜底扫描都转圈；`refresh()`/`refreshModel()`/`refreshOnDemand()` 在扫描在途时直接返回，不叠第二轮；空闲不请求动画帧），面板/空态/卡片区/历史页/tab 悬停都不再显示「扫描中…/刷新中…」文字。diff 头行另显绿 `+N` / 红 `-N` 行数增删，来自 `git.Change.Added/Deleted`：unstaged/staged 取对应分区的 `git diff --numstat -z -M`，未跟踪文本按内容行数计新增、二进制计 0，重扫/watch 经 `tree.rev` 绑定更新。卡片分支状态由 `repoPane` 独立加载/裁剪，`invalidateCommits` 不再清空；无上游/上游已删除/无分支禁用 pull，读取失败按未知处理。进入历史页自动把当前卡片滚入可视区。diff 列表文件行右键另提供「在文件列表中定位」（仅在 diff 侧由 `diffRowMenu` 注入，文件树 `rowMenu` 不重复；git 状态 D 不提供）：`dirlocate.go` 的 `dirFileChain` 解析 root 到父目录的祖先链，`locateFileInList` 置 `dirLocate{target,parent,parentReloaded}` 并展开祖先、经 `ensureDirView`/`loadDir`/`reloadDirs` 统一加载或刷新，`settleDirLocate` 先判祖先读取失败再判目标行，避免旧缓存行掩盖失败；`consumeDirLocate` 仅在 `dirLocate.parentReloaded` 确认本次父目录刷新已落地后才认目标行并选中；`renderDirPane` 挂载后用 `ui.AfterFrame` 每帧消费（目录异步加载/刷新落地后目标行出现即滚动并选中），从最新 rows 查下标、`List.ScrollTo` 居中，不打开/不关闭主区 diff；切回 diff 取消 pending。测试见 locate_test.go。BDD 见 docs/context/bdd-sidebar.md。
- **分支状态刷新**：`repoPane.ensureStatuses` 在右栏渲染帧补读缺失/过期状态（headless 不自动发 git 读，测试显式触发）；扫描变化/切 tab 标记过期，手动刷新、焦点刷新、fetch/pull、全部 fetch、revert 直接刷新。右栏收起时卡片不挂载、不补读，展开重新挂载时由渲染帧 Watch 补读。读取结果用 `ReadBranchStatusesChecked` 保留每仓库错误，区分「读取失败」与「确实无分支」。
- **全局搜索浮层**：`searchOverlay` 用 `ui.Shortcut` 声明窗口级 Cmd/Ctrl+Shift+F（模态 Dialog 打开期间外部快捷键暂停，改由 panel `OverlayShortcut` 承接再唤出聚焦）；输入框走 `ui.SearchField`，Esc 先清词、空框再按才关闭；`ui.Dialog` 的开关是 signal，关闭后由 Watch 走 `closeSearch` 全清。结果树用 TreeBase（`RoleTree`/`Label("搜索结果")`），开合集合 `expandedSet` 与 `openDirs` 镜像同步；搜索行高亮走 `ws.isOpenFile` 订阅 `mainRev`。浮层正文宽高随窗口缩放（72%，钳制 560–1040 × 400–720），结果区 Grow 占剩余高度；面板 MaxWidth 同步跟随，否则固定上限会裁掉放大后的正文。输入阶段只展示名字/目录命中；回车清空名字命中、取消在途名字搜索并切到内容命中，查询词变化重置回名字模式（两种搜索互斥，不合并结果树）。`searchStatus` 按当前模式分状态机，零命中时内容模式报「没有匹配」。内容行不按固定字数预截断（也不做比例缩放）：整行原文挂在 `sideRow` 上，`labelLive` 绑定按当前浮层与行缩进的实际可用宽度（`ShapeText` 量宽，复用 `treeList` 的 `ScrollbarGutter` 对称内边距与 `sideRowGap`，可用宽度同步减去 `2×ScrollbarGutter`）排版——整行放得下就原样展示；放不下但命中仍能从行首看到就仍展示整行（行尾由 `SingleLine + Overflow(ClipX)` 补省略号）；命中落在可见宽度外时只二分裁掉放不下的前缀并加前导 `…`，让高亮留在可见范围。窗口缩放时绑定重算。**超长行必须全程有界**：`ShapeText` 只量最多可容纳 rune 上界乘以 4 字节以内的片段（无宽度 shape 超长行会让 CoreText 分配巨量布局，滚动结果列表时内存飙升卡死）；输出也按可见宽度上界截断；`sideRow.label` 只保留 `searchRowLabelMaxRunes` 预览，防 List 的 RowLabel/无障碍树复制整行超大文本（视觉文本始终走 `labelLive`）。范围固定整个工作区（全部仓库），改动文件命中的 git 状态经 `changeByAbs` 查表附加；点中结果走 `closeSearchOverlay` 只收起浮层、保留词与结果（多命中连看），输入新词才整体重置。
- **目录选择器**：应用内模态（`showDialog` 骨架，挂在工作区视图旁不套额外重建层），开关归 `dirPicker` 状态（errdialog 同款 open-signal 挂载 + Watch 回写）。浏览模型：点行进入、「上级」回退、顶层列根路径（Windows 盘符）。路径框**既是当前位置也是筛选器**：框里是绝对路径，`/` 结尾表示整段都是目录（列出全部子目录），否则最后一段是筛选词——`/home/u/al` 过滤 /home/u 下名字含 `al` 的子目录，`/home/u/alpha/` 列出 alpha 的全部子目录。解析归纯函数 `parseDirPickText`：不以根/盘符开头的写法按 `anchor` 拼成绝对路径（清空后只写 `a/b/c` 也能用），`.` 略过、`..` 退一层，反斜杠按分隔符收、裸盘符补斜杠。逐键输入只筛选内存 `entries`，只有目录段变化才读一层；高频输入走独立 `listRev` 只重建列表，输入框（`TextInput`，值绑 `textSig`；不用 `SearchField`——它的 Esc 是清词，而框里是当前位置，清空等于跳到顶层）不重建、焦点不丢；`navRev` 只在目录段变化时 bump（上级可用性、磁盘下拉、确认按钮）；`rev` 只随传输重置整页换掉。读取单飞，在途导航记 `pending` 落地续跑；点行/上级/切盘失败退回 `revert`，文本输入失败保留用户写的那一层，首读失败回退主目录。可见口径与目录树共用 `visibleEntry`；名字匹配是子串（不区分大小写），比最近目录的子序列更严——同层候选少，宽松只会混入无关目录。「选择」落点优先级：列表选中行 → 末段与子目录名全等（输入 `/home/u/alpha/comp` 直接选 `comp`）→ 当前目录本身；载入中/读取失败/顶层未选时按钮禁用。读取一律经 `fsx.FS`（本地首开继承最近所在的本地工作目录——`application.lastLocalRoot` 由 `setActive`/`enterLocalRoot` 写点维护，新建 tab 的选择器跟着上一个工作目录走，远程 tab 不参与、回退主目录；同 tab 再开记忆上次位置）。目录列表是虚拟化 `ui.List`（实测决策见 decisions.md 二十八次：全量建行随子目录数线性上涨、每次导航都付，读取与滚动已实测排除），行点击落 `dirPickEnter`；键盘动线挂在路径框（`OnTextKey`：↑↓ 移动 `dirPicker.sel` 并用 `List.ScrollTo` 跟随、回车进入选中行、Cmd/Ctrl+回车确认、Esc 关闭），列表本身走 `KeepFocus` 保持主色选区、不进 Tab 顺序，路径框用 `ActiveDescendant` 指向选中行；`Key` 为稳定自动化名，换目录回顶由外层 `listRev/DynamicOn` 重建；面板 `OverlayShortcut(ui.Cmd, ui.KeyEnter)` 让 Cmd/Ctrl+Enter 在任意焦点可达；确认按钮叫「选择」并内联画出快捷键提示。列表滚动条落在行卡片外：List 右内边距 = 主题轨道宽 `tk.ScrollbarGutter`（默认 12），卡片左侧同取轨道宽、右侧内边距归零（让位由 List 内边距换出），左右视觉边距对称；框架把滚动条画在 List 框右缘盖在行上（overlay 口径），不让位会裁行卡片。BDD 场景见 docs/context/bdd-dirpicker.md。
- **SSH 远程只读浏览**：根规格在入口层编码（本地=纯路径，远程=`ssh://user@host[:port]/path`，见 `transport.go`），目录树（`loadDir`/`reloadDirs`，文件列表视图激活时按需读取）与文件查看（`openFileAt`/`reloadOpenFile`）一律经 `ws.fs`——本地 `Local`、远程 `SSH`（SFTP），管线发起时捕获 fs，连接切换不污染在途读取。恢复入口在 `openAppWindow` 按 spec 分流（本地监听+扫描；远程走 `restoreRemoteRoot`：先保持 `work` 断线空状态与 tab 名称，密码档案等用户操作、密钥档案与无档案旧记录后台主动尝试一次；根规格无法解析弹提醒模态）。连接模态的未知主机确认：`knownhosts.KeyError` 不带对端公钥，指纹在回调里自行捕获；默认可勾选「信任此主机并写入 known_hosts」，连接成功后经 `UpdateKnownHosts` 落盘（取消勾选则仅本次信任不写盘）；记录不符（密钥轮换）走用户显式确认：模态并列展示新旧指纹，勾选后 `UpdateKnownHosts` 替换该主机记录（含 OpenSSH `|1|` 哈希行的 HMAC 比对）再连，绝不静默跳过校验；密码不落盘且不缓存，选择页入口的重连失败自动开连接模态（目标预填），成功后直达目标根；重启恢复保持 `work` 断线空状态与 tab 名称（`holdRestoredRemote`，会话继续持久化），不自动弹密码/失败模态；密钥档案与无档案旧记录后台主动拨号尝试一次，成功直接进入目标根，失败留在断线空状态；密码档案等用户点主区「重新连接」或顶栏刷新后再打开预填密码模态；根规格无法解析仍弹「无法恢复远程工作区」提醒模态（[重连] 打开手动连接模态、[取消] 收起留空状态）；重启恢复首次连接成功（`transportGen=0`）走 `applyRemoteRoot` 重置根状态，运行期断线重连走 `resumeRemoteRoot` 保留会话。建连经注入点 `ws.dialRemote`（测试替换），`SSH.Close` 必须先断 SSH 再收 sftp（pkg/sftp 的会话关闭等对端 EOF，顺序反了挂死）。服务器档案（2026-12-22）：`internal/store` 的 `ssh_servers.json` 存非秘密 `SSHServer`（user/host/port/auth=keys|password，无密码字段，0600、损坏降级为空），按规范化 `user@host:port` 去重；`servers.go` 挂载入口页服务器列表模态，密钥档案自动建连直达目录选择器，密码档案直接开密码模态（不先试空密码密钥；SSH 地址与认证方式只读展示，只有密码输入框可操作），连接成功后 `finishConnect`/`dialAndEnter` 保存或更新档案；新建/编辑与无档案失败重试仍可编辑目标与认证方式；最近列表/会话恢复/重连按档案 `auth` 分流，无档案旧记录连接成功后补建档案。BDD 场景见 docs/context/bdd-ssh-remote.md。
- **Markdown 预览会话（2026-12-29，本地 / SSH 统一，`mdview.go`）**：一次 Markdown 预览的传输快照与交互状态归 `mdSession`（`fileView.md` / `diffPane.md`），每个会话持有自己的 `*markdown.Options`（不共享 workspace 级 Options——不同目录的同名相对 URL 不串图、失败结果不跨文件永久缓存）。快照含 `fsx.FS`、`remote`、`transportGen`、文件模型路径与基准目录；`LoadImage` 由框架 goroutine 调起，只读不可变快照和加锁的 `refs`，不触碰 workspace 可变状态。**路径解析统一走 `resolveMDTarget`**（图片与链接同一套）：相对路径以 Markdown 所在目录为基准（支持 `../`），远程按 POSIX（`path`）语义、本地按本机语义；拒绝 `http(s)://`（交框架外部打开）与 `data:`、`javascript:` 等未知 scheme；支持 `file:` 前缀、percent 解码、剥离 `?query`，`#fragment` 单独返回。**图片**：`data:` 内嵌图（base64/percent）在内存解码不落 refs；其余经会话捕获的 `fsx.FS.ReadFile` 读取（本地 os、SSH SFTP 同一条路），`decodeImagePreview` 解码（`.svg` 用 `ui.ParseSVG`，其余 `ui.DecodeBitmap`，与文件/diff 图片预览共用）；加载时记录解析路径与 stat（存在性/大小/mtime），本地 watch 按 hint 过滤（根目录外图片收不到本根提示，借本地 15s 兜底扫描全量 stat）、远程轮询全量在后台 stat，比对变化后清掉框架 Options 中对应 URL 的缓存条目并 `bumpMain()` 重建预览（新 View 重新 `LoadImage`）；重连/换根经 `resetMDSessions()` 重建会话 Options，失败图片在新连接上重试；加载失败按冷却记日志（`markdown.image.load_fail`），恢复记 `markdown.image.recover`。**链接**：所有链接（文件、`#锚点`、`http/https/mailto`）统一要求按住 Ctrl/Cmd + 左键点击才跳转，普通左键点击被 `OnLink` 吞掉不跳转（留给文本选择）；按住 Ctrl/Cmd 点击时相对/绝对文件链接经 `openFileAs` 在应用内打开（远程目标经 `remote.EncodeRoot` 还原成 `ssh://` 模型路径），`#锚点`、`http/https/mailto` 交回框架默认行为（同文档滚动 / 系统浏览器）；指向当前文件自身且无锚点的相对链接视为 no-op 留在当前视图；目标缺失/是目录走应用内通知浮层（不弹模态、不切主区）；跨文件链接带 `#fragment` 时目标 Markdown 直接进预览并滚动定位——有未提交改动的 Markdown 也进 diff 预览（`diffPane.anchor` → `mdSession.consumeAnchor` → 首帧后 `ViewElement.ScrollToAnchor`）。`markdownPreview` 用 `ui.Themed` 绑定 `c.Modifiers()`，按住 Ctrl/Cmd 时将主题 `TooltipDelay` 置负，悬停链接立即显示目标提示（未按修饰键保持默认悬停延时；beta.17 修饰键变化不重算已悬停提示的计时，需先按住修饰键再移入链接）。
- **SSH 远程 git（2026-12-18，切片 3，BDD 见 docs/context/bdd-ssh-remote.md）**：
  git 层用 **ssh:// 前缀路径方言**路由——`Run/RunContext` 解析目录前缀转 SSH
  exec（连接由应用层注册进 fsx 注册表，workspace 持有、关闭注销），porcelain
  文本协议两端一致、解析层零改动；`GIT_OPTIONAL_LOCKS=0` 等环境约束等价成
  `-c` 传参（ssh exec 不经环境注入）。远程仓库发现用一条 `find` 命令镜像本地
  BFS 口径（点目录/依赖目录整枝剪掉、`.git` 条目反推候选、rev-parse 并发校验、
  就近非根仓库祖先挡后代），候选解析/过滤是纯函数（进程内单测），真实 find
  执行由 WSL E2E 覆盖（Windows 夹具没有 POSIX find）。远程工作区的模型路径
  统一带前缀（changeByAbs/目录树/文件查看一致），fsx 调用点经 `ws.fsPath` 剥
  前缀，显示口径（标题/配色规则/relPath）剥前缀。测试夹具上移为
  `internal/sshtest`（ssh 服务端 + SFTP + 最小 exec 语义：cd/env/单引号令牌），
  git 与 fsx 共用。pkg/sftp 会把 NoSuchFile 规范化为 `os.ErrNotExist`，与本地
  NotExist 同口径判定。
- **SSH 远程写操作与轮询刷新（2026-12-18，切片 4）**：写通道随切片 3 的路由
  全量生效（staging/撤销走 `runWriteGit` 的写互斥 + index.lock 退避，整文件
  还原/删除走 SFTP `WriteFile`/`Remove`）。远程无文件监听，刷新由 `startPoll`
  承担：15s 一轮 `pollRefresh`——打开的 diff/文件重读、文件列表视图激活时的
  已加载目录重读、仓库改动重采集；本地 `handleFsEvents` 把 "." 全量提示排除在
  采集外是防「写 index → 事件 → 再采集」自激励回环，远程没有这条反馈链，
  轮询采集正是其目的。轮询随 `stopWatch`（换根/回选择态/关窗）停止。远程每条 exec 新开
  一个 SSH session channel，`SSH.Output` 按连接限流 6 路（sshd `MaxSessions`
  默认 10 且长驻 SFTP 子系统占一条），避免轮询并发采集 + diff 重读把会话
  顶到上限被拒。git 错误区分「命令非零退出」（`Run` 的类型化退出码，本地
  `*exec.ExitError` 与远程 `fsx.ExitStatus`）与连接/执行失败：`ShowObject`
  只把前者当对象不存在；`loadSides` 读取失败返回 error 不落成空旧侧（否则
  diff 变成整文件新增）——已打开会话的重读失败保留上一版 diff 等下一轮，
  首次打开失败退出加载态并报错。
- **SSH 连接生命周期：死链检测与断线重连（2026-12-23，设计见
  docs/context/ssh-reconnect.md，BDD 见 bdd-ssh-remote.md）**：`fsx.SSH` 持有
  两个失活信号源——`client.Wait()` 返回（对端断开/网络错误）与 keepalive
  （30s 一次 `keepalive@openssh.com`、10s 超时、连续 2 次失败判死并主动
  Close），都收敛到 `Done()` channel（唯一关闭者是 Dial 里的 Wait goroutine，
  参数在 Dial 时快照，运行期只读）。`workspace` 的连接可用性是三态
  `connState`（idle/reconnecting/disconnected，`down()` 唯一判据）+
  `connRev` 信号：远程根落地后经 `watchRemoteDone` 监听失活，经 `post` 回
  主线程走 `handleRemoteDisconnect`：守卫（closed/换根/连接已被替换）→
  停轮询 → 直接落显式断线态，不自动重连（密钥与密码档案一致，2026-12-30
  用户决策取消自动退避；断线态顶栏刷新=手动重连，切 tab/窗口聚焦的自动
  刷新直接跳过）。读失败经
  `noteTransportFailure` 统一判定：断线态静默；SFTP 终态失活
  （`fsx.IsConnLost`）在正常态下立即转断线态（不等 keepalive）。
  用户点击「重新连接」或刷新后，密钥档案发起一次手动拨号（失败回落显式
  断线态等再次点击，不自动重试），密码档案打开预填当前根的密码模态；
  重连成功走 `resumeRemoteRoot`（同根落地，保留
  目录缓存/打开的文件与 diff 会话/旧模型，重读打开内容、重扫、重启轮询）；
  与 `applyRemoteRoot`（进新根、重置会话）是两条路径：密码模态 pendingRoot
  续接时当前就停在该根的断线态且 `transportGen != 0`（运行期断线）才走
  resume（connectdialog 显式分流），否则（首次进入 / 重启恢复未连接 tab）
  走重置进入；重启恢复的 tab 经 `holdRestoredRemote` 保持 `work` 态与根
  目录名，连接不可用走 `connDisconnected` 空状态：密钥档案/无档案旧记录
  后台主动尝试一次（成功进入，失败留断线态等手动，不弹窗不重试），密码
  档案等用户点击「重新连接」或刷新后再弹密码模态；首次成功
  `transportGen == 0` 同样走 `applyRemoteRoot`，不误走 resume 保留空状态
  期间可能产生的目录失败。
  `reconnectGen` 作废迟到重连结果
  （守卫还核对目标根未变），`transportGen` 作废旧连接在途的文件/目录读取
  ——重连成功后旧连接迟到的失败不再弹窗、不覆盖新内容。断线期间轮询短路，
  `applyFile`/`applyDiffLoad`/提交历史各 apply 的失败不弹窗；界面表现：重连中
  内容区只显示 spinner，顶栏不再显示连接状态徽标；断线态仅主区空态显示
  「连接已断开 + 重新连接」（landing/diff/file 加载态），左侧 diff/目录
  栏空态走普通「没有找到 git 仓库 / 无改动 / 空目录」，不重复断线提示
  （2026-12-30 修订；断线文案与动作共用一份常量）。断线期间 `loadDir`/
  `reloadDirs` 短路，重连落地经 `ensureDirView` 恢复目录视图。
- **扫描失败 ≠ 没有仓库（2026-12-23，随死链检测一并修）**：`git.FindReposChecked`
  把远程仓库发现的 find 失败上抛（`FindRepos` 保留为忽略错误的兼容入口）；
  `rescan` 携带 `findErr`，落地段 `applyScanFindFailure` 保留上一版
  `repos/changes`（与 `CollectChangesChecked.Failed`「失败不等于改动消失」同一
  口径），按根 key `scan:root:<HashID(root)>` 走失败冷却日志（根间隔离）、
  恢复记 recover。watch 只服务本地根，兜底扫描维持 `FindRepos`。此前 find
  失败被当成「根下没有仓库」，把模型清空成「diff 0」并刷出伪
  `scan.repo_recover`（诊断 5cf4b576 的第二个 bug）。
- **日志、设置与诊断（2026-12-21，BDD 见 docs/context/bdd-logging.md，调研见
  docs/context/logging-best-practices.md）**：默认开启，落
  `mygo.App.Path(mygo.PathLogs)/zhimareview.log`（JSON Lines，slog
  `JSONHandler`）；`internal/applog` 自写轮转（5 MB、最多 5 个备份、14 天、
  gzip，0600/0700），不引第三方轮转依赖。`run_id` 区分运行，`op_id`/`err_id`
  串联操作与错误；错误弹窗展示诊断 ID 并可复制诊断信息，设置模态（顶栏齿轮
  与应用菜单 `Cmd/Ctrl+,`）管理开关/级别、展示路径、打开日志文件夹、导出
  诊断包（zip 白名单：当前日志+最近 2 个备份+crash.log+summary，不含
  config/session/ssh_servers/known_hosts）。写失败隔离计数不影响主流程；失败日志用
  「首次+冷却 5 分钟+恢复」状态转换，成功轮询/逐帧/内容不记；敏感数据不落
  日志，路径/主机/仓库按 8 位哈希假名。崩溃输出启动时用
  `debug.SetCrashOutput` 覆盖为 `crash.log`（0600、>1 MB 启动截断）。

## 参考文档

- MyGo 指南：<https://mygo.egoist.dev/llms.txt>（每页加 `.md` 是 Markdown 版）
- MyGo 组件文档索引（0.11 时代，已归档）：[docs/archive/mygo-ui-docs-0.11.md](archive/mygo-ui-docs-0.11.md)
