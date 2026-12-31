# BDD：工作区左栏双视图与右栏项目卡收起

2026-12-21 修订二十六/二十七次决策：文件树从右栏移回工作区左栏，左栏在 diff
视图（默认）与文件列表视图之间切换；右栏只保留项目卡，并支持从顶栏最右图标
收起/展开。历史页不涉及左栏文件视图。

## 范围与边界

- 做：工作区页左栏 `diff` / 文件列表视图用左栏头行两档分段控件
  `差异 / 目录`（默认差异）切换；分段右侧是当前视图的上下文开关——差异为
  列表图标开关（无边框/底色，按下变 Accent 色；按下平铺列表、松开层级树），
  文件为 flat 图标开关；
  可反复切换；右栏项目卡可收起，按钮在工作区/提交历史共用顶栏行的最右端。
- 不做：历史页不改布局（提交列表/详情保持原样，不提供文件树）；不持久化
  左栏视图与右栏收起状态（按 tab 运行态，切 tab 保留、重启不恢复）；不改
  diff 树/列表布局的既有语义与偏好落盘口径。
- 数据归属：目录缓存/展开态/行/状态聚合仍由 `ws.dirs` 统一维护，共享
  `changes` 派生随 `applyChangedModel` 统一重建（不按视图复制一份数据）；
  文件视图隐藏时（切回 diff 视图或切到提交历史页）只是不挂载视图、不发起
  目录读取与 watch/poll 重读，切回文件视图（含从历史页返回工作区）时统一
  刷新根与已展开缓存目录。

## 交互契约

- 左栏头行：diff 视图显示「diff」+ 改动统计 + 两档分段控件 + 分段右侧的
  列表图标开关；文件视图显示「文件」+ 同一两档分段控件 + 分段右侧的
  flat 图标开关（不显示改动统计）。diff 的改动统计=文件数
  + 行数增删：绿 `+N`（StatusAdd）/红 `-N`（StatusDel），只显示带符号数字；
  扫描中统计保持计数不变（不再显示「扫描中…/刷新中…」文字，扫描态统一由
  顶栏刷新按钮的转圈与禁用呈现）；数据来自 `git.Change.Added/Deleted`（unstaged/
  staged 按分区 numstat，未跟踪文本按内容行数计新增、二进制 0），模型变化经
  `tree.rev` 重算。分段控件选项为 `差异 / 目录`，无障碍 Label 为「左栏视图」：
  选「差异」切回 diff 视图（树/列表布局保持当前选择）；选「目录」切到文件列表
  视图（按需激活目录）。分段右侧的列表图标开关按下=平铺列表、松开=层级树（只
  写 `tree.layoutSig`，无文字、无边框/底色、按下只换图标色，无障碍 Label
  「diff 布局」）；flat 图标开关按下=单目录链压缩成一行、松开=逐级分行展开并
  保留已展开层级（同上无边框/底色，无障碍 Label「flat 模式」，默认按下）。分段内边距收窄以与头行标签/统计同排不溢出（窄栏下分段与右侧开关
  仍需完整落在头行内）；分段整框与右侧开关共用 `leftHeaderControlH`，并排时
  同高同顶边（右侧按钮不得高出分段一截）。
- 默认左栏为 diff 视图；切换同步更新 `leftView` 镜像与 `leftViewSig`，重建
  左栏头行与内容分支，不 bump 整页；隐藏分支用 `ui.Show` 只构建激活分支，不
  创建 `treeList`、空态与信号订阅。
- 文件视图激活：根未缓存则首读（加载态居中占满文件视图区）；已有缓存
  （含带失败标记的旧缓存）则按 `dirReloadTargets`（根 + 已展开且有缓存的
  目录）刷新；根读取在途时不跳过其余已展开缓存目录。隐藏期间（切回 diff
  或提交历史页）本地 watch 与远程 15s 轮询不重读目录；从历史页返回工作区且
  左栏仍为文件视图时同样经 `enterMainTab` 统一刷新。
- diff 文件行右键「在文件列表中定位」：按目标 abs 解析从工作区根到文件父目录
  的祖先链，切到文件视图并统一激活/刷新目录，展开祖先、加载缺失目录；必须
  等本次定位触发的父目录刷新落地后才消费目标行（刷新落地前不认旧缓存行），
  目标行出现后滚动到视区中部并选中该行（不打开/不关闭主区 diff）。已删除
  文件（git 状态 D）不提供该菜单项；文件树自身右键不重复；父目录刷新后目标
  仍不存在、祖先读取失败（优先于旧缓存行判定）或切回 diff 视图时清理待定位
  状态，不无限等待。
- 差异视图的列表图标开关在每次切换后更新 `ws.tree.layoutSig`，支持连续多次
  往返切换，按下态跟随当前布局；两档分段的选中态只跟随 `leftView`，与布局无关
  （切到目录再切回差异保留布局）。
- 右栏：只剩项目卡（含头行统计与「全部 fetch」入口），占满右栏高度；顶栏
  「工作区 / 提交历史」行最右图标按钮文案随状态为「隐藏项目栏」/「显示项目栏」，
  无障碍 Label 与 tooltip 同文案。
- 右栏收起：外层 `Split.Second().Collapsed(rightCollapsedSig)`（镜像同步
  `rightCollapsed`）隐藏右栏与分隔条，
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
Then 左栏默认是 diff 视图，两档分段选中「差异」，右侧列表图标开关松开（层级树）
（头行「diff」+ 改动统计 + 分段 + 列表图标开关）
And 文件视图不渲染（「文件」头行与文件树行不出现）
And 不发起目录读取（dirs.cache 为空）
```

#### Scenario: 切换到文件列表视图并按需加载目录
```gherkin
Given 工作区默认 diff 视图且未读取目录
When 点击左栏头行两档分段的「目录」
Then 左栏切到文件列表视图，头行显示「文件」且分段选中「目录」
And 激活入口统一加载根目录（已有缓存则刷新根与已展开目录）并显示真实文件树
And 原 diff 视图卸载，其行不渲染
```

#### Scenario: 切回 diff 视图并切换树/列表布局
```gherkin
Given 左栏在文件列表视图
When 点击「差异」
Then 左栏切回 diff 视图并恢复布局（默认层级树），文件视图完全卸载，分段选中「差异」
And 头行右侧是列表图标开关，松开态对应层级树
When 点击列表图标
Then 切到平铺列表，开关变为按下态，分段仍选中「差异」
When 再点击列表图标
Then 切回层级树，开关回到松开态，分段仍选中「差异」
When 切到「目录」再切回「差异」
Then 保留刚才的树/列表布局选择
```

#### Scenario: 文件视图隐藏时不触发目录重读、切回时统一刷新
```gherkin
Given 文件视图曾加载过并留下目录缓存
When 切回 diff 视图后收到文件监听事件（或远程轮询）
Then 不发起目录重读，旧缓存保持不变
When 再切回文件列表视图
Then 统一刷新根与已展开缓存目录，显示最新目录内容
```

#### Scenario: 文件视图 flat 图标开关与单目录链压缩
```gherkin
Given 根下有目录 chain（内含 chain/mid/deep/file.txt）与文件 other.txt
When 点击左栏头行「目录」切到文件列表视图
Then flat 图标开关默认按下，根层显示 chain 与 other.txt
When 展开 chain 行
Then 行标签压缩为 chain/mid/deep 并显示 file.txt，行 id 取链首 chain、abs 取链末端 deep
And 右键复制路径/名称与暂存目录作用于链末端
When 点击 flat 图标开关松开
Then 逐级分行显示 chain、mid、deep 并保留已展开层级
And 两档分段在左、flat 图标开关在右，都完整落在窄栏头行内
```

#### Scenario: 根单链仅首读自动展开一次
```gherkin
Given flat 开启且根下只有唯一目录 top（内含 top/mid/file.txt）且无文件
When 首次激活文件视图
Then top/mid 自动展开并显示 file.txt
When 用户收起 top 后切走再切回文件视图
Then 不自动重新打开该链
Given 首读时根下有多条目
When 之后刷新使根下只剩唯一目录
Then 不自动展开该目录（只首读评估一次）
```

#### Scenario: 目录链刷新拆链/延长与失败停止
```gherkin
Given chain 已压缩展开且链中间层已有缓存
When 中间层新增文件或目录后刷新
Then 链在中间层拆开并显示新增条目
And 末端变为唯一子目录时链延长并继续加载
When 链下一层或已缓存中间层读取失败
Then 停止推进且自动 watch/poll 不重试失败层，旧缓存不继续压缩或派生子行
When 用户显式重新展开、切回文件视图或切换 flat
Then 失败层每次显式入口最多重试一次，恢复后链重新压缩
```

#### Scenario: SSH 远程目录链与本地同管线
```gherkin
Given 远程根存在单目录链且文件视图激活
When 中间层变化后远程轮询
Then 按本地同一规则拆链/延长并刷新链上各级
And 隐藏文件视图时轮询不重读目录，切回文件视图统一刷新
```

#### Scenario: diff 文件行右键定位到文件列表
```gherkin
Given diff 列表有嵌套路径改动文件 deep/dir/app.go，且左栏当前为 diff 视图
When 右键该文件行并点击「在文件列表中定位」
Then 左栏切到文件列表视图，祖先目录 deep、deep/dir 展开并按需加载
And 滚动到并选中 app.go 行（目标在视口外时经 List.ScrollTo 滚入）
And 主区原 diff 保持打开、未打开文件查看；文件树自身右键不含定位项
And 平铺 diff 列表布局下同样按文件 abs 定位（不依赖 flat 下标）
```

#### Scenario: 已删除或不存在文件不定位
```gherkin
Given diff 列表文件行为已删除（git 状态 D）
Then 右键菜单不提供「在文件列表中定位」
Given 文件在扫描后被外部删除但仍是非 D 改动
When 点击「在文件列表中定位」
Then 切到文件列表视图后清空待定位状态，不选中不存在行、不挂起加载
```

#### Scenario: 定位加载中被取消
```gherkin
Given 定位请求触发的目录加载尚在途
When 用户切回 diff 视图
Then 取消待定位请求，后续加载落地后不再滚动或选中目标行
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
| 左栏两档分段（差异/目录）切换、差异右侧列表开关切换树/列表（顺序）、无旧 icon、窄栏不溢出 | `TestLeftSidebarViewSwitch` / `TestSidebarLayoutToggle` |
| diff 头行文件数 + 绿加/红减行数统计（含重扫更新）与 git 行数采集 | `TestDiffHeaderLineStats` / `TestCollectChangesLineStats` |
| 隐藏不重读目录、切回统一刷新（根 + 已展开目录） | `TestHiddenFileViewSkipsDirReload` |
| 历史页按隐藏跳过目录重读、返回工作区刷新 | `TestHistoryPageSkipsDirReloadAndRefreshesOnReturn` |
| 根失败缓存/根加载在途仍刷新已展开缓存目录 | `TestEnsureDirViewRefreshesCachedChildrenOnRootFailure` / `TestEnsureDirViewRefreshesCachedChildrenWhileRootLoading` |
| 目录数据仍统一维护（隐藏时共享 changes 派生重建） | `TestHiddenFileViewSharesDirRows` |
| 文件视图加载/空态/错误态 | `TestDirPaneLoadingStateCentered` / `TestDirPaneEmptyDirState` / `TestDirPaneLoadErrorRetries` |
| 目录树懒加载与展开/分行滚动 | `TestDirTreeRowToggle` / `TestSidebarScrollsDirTree` |
| 单链压缩/flat 图标开关/根单链首读自动展开/刷新拆链延长/SSH/定位/失败停止/暂存末端 | `TestDirChainCompressExpandCollapseAndMenu` / `TestDirFlatToggleButton` / `TestDirRootSingleChainAutoExpandAndCollapseSticks` / `TestDirRootSingleChainAutoExpandOnlyFirstRead` / `TestDirChainRefreshSplitsAndExtends` / `TestDirChainLocateFile` / `TestDirChainRemoteSSH` / `TestDirChainStopsOnReadFailure` / `TestDirChainCachedReloadFailureStopsAndRecovers` / `TestDirChainMenuStagesEnd` |
| 从 diff 文件行定位到文件列表（树/平铺、居中滚动、选中、不重复菜单、不改主区） | `TestDirFileChain` / `TestDiffFileLocateInFileList` / `TestDiffFlatListLocateInFileList` / `TestLocateScrollsOffscreenRow` |
| 删除/不存在文件不定位、加载中取消 | `TestDeletedFileHasNoLocateItem` / `TestLocateMissingFileClearsPending` / `TestLocatePendingCancelledOnSwitchBack` |
| 定位等待父目录刷新、异步落地后消费、失败清 pending | `TestLocateStaleCacheDoesNotSelectBeforeRefresh` / `TestLocateConsumesAfterAsyncDirLoads` / `TestLocateClearsPendingOnAncestorFailure` |
| 隐藏不读目录（远程入口默认 diff）与远程轮询按视图激活/隐藏跳过 | `TestRemoteRootEnterWorkMode` / `TestRemotePollRefresh` |
| 本地 watch 仅在文件视图激活时重读目录（隐藏跳过、切回刷新） | `TestHandleFsEventsReloadDirs` / `TestHiddenFileViewSkipsDirReload` |
| 历史页不涉及文件视图 | `TestLeftSidebarViewSwitch` / `TestProjectSidebarCollapseToggle` |
| 右栏收起/展开、宽度保持、两页共用、卡片卸载、Go 侧状态保留 | `TestProjectSidebarCollapseToggle` |
| 收起后卡片侧逻辑不运行 | `TestCollapsedProjectSidebarSkipsStatusLoad` |
| 顶栏最右按钮与最小窗口 | `TestTopBarOrder` / `TestProjectSidebarMinWindow` |
| 左栏视图与右栏收起按 tab 运行态保留、重启不恢复 | `TestLeftViewAndRightCollapsedPerTabRuntime` |
| 滚动条避让消费 ScrollbarGutter 令牌（含自定义主题） | `TestPanelHeadersFollowScrollbarGutterToken` / 各 `*ClearScrollbar` 用例 |
