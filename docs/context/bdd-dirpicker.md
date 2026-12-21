# BDD：自定义工作区目录选择器

替代系统目录对话框（`mygo.Dialog.Open`）的应用内选择器。属于 SSH 远程支持计划的第一片：
目录访问一律走 `internal/fsx` 传输抽象（本地实现包 `os.*`），后续 SSH 远程浏览换实现不动选择器。

## 范围

- 本轮：`fsx.FS` 接口 + 本地实现（Local）+ 自定义选择器模态（替换 `browse()` 的系统对话框）。
- 不做：SSH 连接与远程浏览（后续切片，选择器代码按注入 FS 不变）。

## 交互契约

- 入口：选择态「选择目录…」按钮打开应用内模态（不再是系统对话框）。
- 起始位置：首次打开为用户主目录（取不到落顶层根列表），同一 tab 再次打开为上次浏览位置。
- 路径行：「上级」图标按钮（Label「上级」，24px）+ 磁盘下拉框（多根传输时显示，
  当前盘跟随位置推导，选其它盘直达）+ 路径输入框（显示当前位置，Enter 或「跳转」提交）。
- 磁盘下拉：仅多根传输（Windows 盘符）且非顶层时显示；顶层由根列表承担选择。
- 列表：当前位置的可见子目录，按名称排序。可见口径与目录树共用（`visibleEntry`）：
  symlink 不解析、`.git` 不展示、文件不出现。顶层（无上级）列根路径（Windows 盘符 / POSIX `/`）。
- 点行：进入该目录。
- 键盘：列表是单焦点（一个 Tab 停点），↑↓/Home/End/首字母移动选中行（`ui.List`
  原生），回车进入选中行；点击与回车都是瞬时动作，落地即清空选区。
- 「选择此目录」：以当前位置为工作区根（沿用 `chooseDir` 语义：扫描、最近列表、会话落盘）并关闭。
  远程根走连接复用通道（复用浏览时的连接，不重建），见 bdd-ssh-remote.md。
- 「选择目录…」按钮固定浏览本地：即使选择器上次连过远程，也重置回本地传输
  并从本地主目录重新起步（远程入口走连接模态，两者位置互不串）。
- 「取消」/Esc/点遮罩：关闭，根目录不变。
- 读取失败（权限/不存在）：列表区显示错误信息，位置退回上一位置，输入草稿保留；成功后草稿同步为新位置。
- 加载中：加载动画（Spinner + 文案）只在列表卡片内居中显示，模态外壳与路径行
  不动；卡片高度按窗口内容高推导（50%，钳制 280–560，随窗口缩放），状态切换
  不改模态高度（跳转不再整页闪烁）。
- 滚动条：列表滚动条落在行卡片外——List 右内边距整条让出主题轨道宽
  `tk.ScrollbarGutter`（默认 12，由卡片右侧内边距换出，右侧不额外加宽），卡片
  左侧同取轨道宽保持左右视觉对称；框架 overlay 口径默认画在 List 框右缘、会
  盖在行上；钉住测试 `TestDirPickerRowsClearScrollbar`。

## 场景

### Feature: 自定义目录选择器

#### Scenario: 打开选择器显示初始位置
```gherkin
Given 入口选择态，用户主目录下有子目录 alpha 与 beta
When 点击「选择目录…」
Then 显示应用内模态：标题「选择工作区根目录」、路径行与「取消」「选择此目录」按钮
And 路径输入框显示主目录路径，列表只列出 alpha 与 beta
```

#### Scenario: 点行进入子目录
```gherkin
Given 选择器在目录 A，A 有子目录 sub
When 点击 sub 行
Then 路径输入框显示 A/sub，列表变为 sub 的子目录
```

#### Scenario: 键盘进入子目录
```gherkin
Given 选择器在目录 A，A 有子目录 sub
When 选中 sub 行并按回车
Then 进入 A/sub，列表变为 sub 的子目录，选区归空
```

#### Scenario: 上级返回
```gherkin
Given 选择器在 A/sub
When 点击「上级」（图标按钮）
Then 路径输入框显示 A，列表变回 A 的子目录
```

#### Scenario: 磁盘下拉切换
```gherkin
Given 选择器在深层目录（多根传输）
Then 路径输入框前有磁盘下拉框，显示当前所在盘
When 在下拉框选择 D:/
Then 直接进入 D:/ 并列出其子目录，无需逐级上级；下拉跟随新位置
```

#### Scenario: 顶层显示根路径列表
```gherkin
Given 选择器在盘根（如 D:/）
When 点击「上级」
Then 列表显示本机根路径（如 C:/、D:/），路径输入框为空
When 点击根路径行 C:/
Then 进入 C:/ 并列出其子目录
```

#### Scenario: 只列可见目录（与目录树共用口径）
```gherkin
Given 当前目录含文件 a.txt、子目录 src、目录 .git、symlink 链接
Then 列表只出现 src，不出现 a.txt、.git、链接
```

#### Scenario: 输入路径跳转成功
```gherkin
Given 选择器已打开
When 在路径输入框输入存在的绝对路径并提交（Enter 或「跳转」）
Then 当前位置变为该路径，列表刷新，输入框同步为新路径
```

#### Scenario: 输入路径跳转失败
```gherkin
Given 选择器在目录 A
When 在路径输入框输入不存在或不可读的路径并提交
Then 列表区显示错误信息，位置仍在 A（输入框草稿保留）
```

#### Scenario: 读取失败显示错误且位置不变
```gherkin
Given 选择器在目录 A，A 可读且含子目录 sub
When 进入 sub 失败（不可读）
Then 列表区显示错误信息，位置仍在 A
```

#### Scenario: 选择当前目录进入工作区
```gherkin
Given 选择器在本地目录 B
When 点击「选择此目录」
Then 模态关闭，工作区根为 B（mode=work，扫描启动）
```

#### Scenario: 本地按钮重置传输
```gherkin
Given 选择器上次连接过远程（位置在远程）
When 点击「选择目录…」
Then 以本地传输重新打开：起始位置为本地主目录，远程连接目标与位置不残留
```

#### Scenario: 取消关闭不改根目录
```gherkin
Given 选择器在目录 B
When 点击「取消」（或 Esc / 点遮罩）
Then 模态关闭，工作区仍在选择态
```

#### Scenario: 重复打开记忆上次位置
```gherkin
Given 上次浏览到目录 B 后关闭
When 再次打开
Then 起始位置为 B（首次打开为主目录）
```

#### Scenario: 选择器只经传输抽象读目录
```gherkin
Given 注入一棵虚拟文件系统的 fsx.FS 实现
When 浏览、跳转、选择
Then 选择器行为与本地一致（证明实现不直接依赖本地 os.*，SSH 实现可替换）
```

## 场景 → 测试映射

| 场景 | 测试 |
|---|---|
| 打开显示初始位置 | `TestDirPickerOpensAtHome` |
| 主目录取不到落顶层根列表 | `TestDirPickerHomeUnavailableFallsToRoots` |
| 点行进入子目录 | `TestDirPickerEnterSubDir` |
| 键盘进入子目录 | `TestDirPickerListKeyboardEnter` |
| 大目录虚拟化（视口外不建行、滚动到达末行、换目录回顶部） | `TestDirPickerListVirtualizesLargeDir` |
| 滚动条不吃行卡片 | `TestDirPickerRowsClearScrollbar` |
| 上级返回 | `TestDirPickerGoUp` |
| 顶层根路径列表 | `TestDirPickerTopRoots` |
| 磁盘下拉切换 | `TestDirPickerDriveSelect` |
| 只列可见目录 | `TestDirPickerVisibleDirsOnly` |
| 输入跳转成功 | `TestDirPickerJumpPath` |
| 输入跳转失败 | `TestDirPickerJumpBadPath` |
| 读取失败位置不变 | `TestDirPickerReadFailKeepsPosition` |
| 选择进入工作区 | `TestDirPickerConfirmChoosesDir` |
| 本地按钮重置传输 | `TestBrowseResetsToLocalTransport` |
| 取消不改根目录 | `TestDirPickerCancelKeepsPick` / `TestDirPickerEscKeepsPick`（Esc/点遮罩同一条 open-signal 关闭路径） |
| 记忆上次位置 | `TestDirPickerRemembersLocation` |
| 虚拟 FS 注入 | 上述全部用例经 fake FS 执行；`fsx` 包另有 Local 实现的真实 FS 测试 |

`fsx.Local`（真实 FS）：`TestFSLocalReadDir` / `TestFSLocalParent` / `TestFSLocalRoots` / `TestFSLocalHome` / `TestFSJoin`。
