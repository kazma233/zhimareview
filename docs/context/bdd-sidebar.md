# BDD：工作区左栏双视图与右栏项目卡收起

2026-12-21 修订二十六/二十七次决策：文件树从右栏移回工作区左栏，左栏在 diff
视图（默认）与文件列表视图之间切换；右栏只保留项目卡，并支持从顶栏最右图标
收起/展开。历史页不涉及左栏文件视图。

## 范围与边界

- 做：工作区页左栏 `diff` / 文件列表视图切换（左栏头行右上角图标按钮，默认
  diff）；diff 内既有树/列表布局图标按钮保留可反复点击；右栏项目卡可收起，
  按钮在工作区/提交历史共用顶栏行的最右端。
- 不做：历史页不改布局（提交列表/详情保持原样，不提供文件树）；不持久化
  左栏视图与右栏收起状态（按 tab 运行态，切 tab 保留、重启不恢复）；不改
  diff 树/列表布局的既有语义与偏好落盘口径。
- 数据归属：目录缓存/展开态/行/状态聚合仍由 `ws.dirs` 统一维护，共享
  `changes` 派生随 `applyChangedModel` 统一重建（不按视图复制一份数据）；
  文件视图隐藏时只是不挂载视图、不发起目录读取与 watch/poll 重读，切回文件
  视图时统一刷新根与已展开缓存目录。

## 交互契约

- 左栏头行：diff 视图显示「diff」+ 改动统计 + 树/列表布局图标 + 视图切换图标；
  文件视图显示「文件」+ 视图切换图标。视图切换图标表达期望结果（点击后切到的
  目标视图，不是当前视图）：diff 视图显示文件图标，文件视图显示 diff 图标；
  tooltip 指向目标（「切换到文件列表」/「切换到 diff 视图」），无障碍 Label 为
  「切换左栏视图」。
- 默认左栏为 diff 视图；切换只写 `leftViewSig`，重建左栏头行与内容分支，不
  bump 整页；隐藏分支用 `ui.Show` 只构建激活分支，不创建 `treeList`、空态与
  信号订阅。
- 文件视图激活：根未缓存则首读（加载态居中占满文件视图区）；已有缓存则按
  `dirReloadTargets`（根 + 已展开且有缓存的目录）刷新。隐藏期间本地 watch 与
  远程 15s 轮询不重读目录。
- diff 视图的树/列表图标按钮在每次点击后翻转 `ws.tree.layoutSig`，支持连续
  多次往返点击，图标跟随当前结构。
- 右栏：只剩项目卡（含头行统计与「全部 fetch」入口），占满右栏高度；顶栏
  「工作区 / 提交历史」行最右图标按钮文案随状态为「隐藏项目栏」/「显示项目栏」，
  无障碍 Label 与 tooltip 同文案。
- 右栏收起：外层 `Split.Second().Collapsed(rightCollapsedSig)` 隐藏右栏与分隔条，
  主内容占满宽度，`rightSizeSig` 原宽度保留；右栏内容再经 `ui.Show(!collapsed)`
  不挂载（卡片侧 Watch/分支状态补读停止）。展开重新挂载并保留 Go 侧状态
  （当前项目、滚动位置、远程操作结果），恢复原宽度；工作区/历史页均可切换。
- 滚动条避让：统一面板头行沿用左右对称 `ScrollbarGutter` 内边距；文件视图
  列表 `treeList` 与项目卡 `ScrollView` 保持既有对称内边距。

## 场景

### Feature: 工作区左栏双视图

#### Scenario: 默认显示 diff 视图且文件视图不挂载
```gherkin
Given 工作区有 git 仓库与改动文件
When 进入工作区页
Then 左栏默认是 diff 视图（头行「diff」+ 改动统计 + 树/列表按钮 + 视图切换按钮）
And 视图切换按钮显示文件图标（期望结果：点击切到文件列表）
And 文件视图不渲染（「文件」头行与文件树行不出现）
And 不发起目录读取（dirs.cache 为空）
```

#### Scenario: 切换到文件列表视图并按需加载目录
```gherkin
Given 工作区默认 diff 视图且未读取目录
When 点击左栏头行右上角「切换左栏视图」
Then 左栏切到文件列表视图，头行显示「文件」，视图切换按钮显示 diff 图标（期望结果：点击切回 diff）
And 激活入口统一加载根目录（已有缓存则刷新根与已展开目录）并显示真实文件树
And 原 diff 视图卸载，其行与树/列表按钮不渲染
```

#### Scenario: 切回 diff 视图并反复切换布局
```gherkin
Given 左栏在文件列表视图
When 点击「切换左栏视图」
Then 左栏切回 diff 视图，文件视图完全卸载
When 连续两次点击「切换列表布局」
Then 第一次切到平铺列表，第二次切回层级树（图标跟随当前结构）
```

#### Scenario: 文件视图隐藏时不触发目录重读、切回时统一刷新
```gherkin
Given 文件视图曾加载过并留下目录缓存
When 切回 diff 视图后收到文件监听事件（或远程轮询）
Then 不发起目录重读，旧缓存保持不变
When 再切回文件列表视图
Then 统一刷新根与已展开缓存目录，显示最新目录内容
```

#### Scenario: 目录数据仍统一维护
```gherkin
Given 文件列表视图处于隐藏状态（默认 diff）
When 扫描或 watch 合并改变改动模型
Then 目录行/状态色聚合仍由统一派生入口按共享 changes 重建（不另起隐藏视图数据）
And 视图侧不渲染该数据
```

#### Scenario: 历史页不涉及文件视图
```gherkin
Given 工作区左栏为文件列表视图
When 切换到「提交历史」页
Then 历史页保持提交列表/详情布局，不显示文件树或左栏视图切换
And 顶栏最右的右栏收起按钮仍可用
```

### Feature: 右栏项目卡收起

#### Scenario: 顶栏最右按钮收起与展开（工作区页）
```gherkin
Given 工作区页右栏显示项目卡与「全部 fetch」入口
When 点击顶栏最右「隐藏项目栏」
Then 右栏与分隔条隐藏、主内容占满宽度、卡片内容不再挂载
And 保存的右栏宽度 rightSizeSig 不变，按钮变为「显示项目栏」
When 再点击「显示项目栏」
Then 右栏恢复原宽度并重新挂载项目卡，按钮回到「隐藏项目栏」
```

#### Scenario: 收起状态跨工作区/提交历史共用
```gherkin
Given 右栏已收起
When 切换到「提交历史」页
Then 顶栏仍显示「显示项目栏」，提交列表/详情布局正常
When 点击「显示项目栏」并再次「隐藏项目栏」
Then 项目卡随状态挂载/卸载，历史页内容不重挂、不丢失
```

#### Scenario: 收起后卡片侧逻辑不运行
```gherkin
Given 右栏已收起且项目卡子树已卸载
Then 卡片渲染帧的分支状态补读不触发
When 展开右栏
Then 重新挂载触发 ensureStatuses 按需补读缺失/过期状态
```

#### Scenario: 最小窗口两页布局不溢出
```gherkin
Given 窗口 1000×600
When 分别查看工作区页与提交历史页
Then 顶栏收起按钮、项目卡与历史搜索框都在窗口内，无溢出
```

## 场景 → 测试映射

| 场景 | 测试 |
|---|---|
| 默认 diff、不挂载文件视图、不读目录 | `TestWorkView` / `TestLeftSidebarViewSwitch` |
| 左栏切换文件/diff 与多击布局按钮 | `TestLeftSidebarViewSwitch` / `TestSidebarLayoutToggle` |
| 隐藏不重读目录、切回统一刷新 | `TestHiddenFileViewSkipsDirReload` |
| 文件视图加载/空态/错误态 | `TestDirPaneLoadingStateCentered` / `TestDirPaneEmptyDirState` / `TestDirPaneLoadErrorRetries` |
| 目录树懒加载与展开/分行滚动 | `TestDirTreeRowToggle` / `TestSidebarScrollsDirTree` |
| 隐藏不读目录（远程入口默认 diff）与远程轮询按视图激活 | `TestRemoteRootEnterWorkMode` / `TestRemotePollRefresh` |
| 本地 watch 仅在文件视图激活时重读目录 | `TestHandleFsEventsReloadDirs` |
| 右栏收起/展开、宽度保持、两页共用、卡片卸载 | `TestProjectSidebarCollapseToggle` |
| 收起后卡片侧逻辑不运行 | `TestCollapsedProjectSidebarSkipsStatusLoad` |
| 顶栏最右按钮与最小窗口 | `TestTopBarOrder` / `TestProjectSidebarMinWindow` |
