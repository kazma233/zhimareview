# BDD：自定义工作区目录选择器

替代系统目录对话框（`mygo.Dialog.Open`）的应用内选择器。属于 SSH 远程支持计划的第一片：
目录访问一律走 `internal/fsx` 传输抽象（本地实现包 `os.*`），后续 SSH 远程浏览换实现不动选择器。

## 范围

- 本轮：`fsx.FS` 接口 + 本地实现（Local）+ 自定义选择器模态（替换 `browse()` 的系统对话框）。
- 不做：SSH 连接与远程浏览（后续切片，选择器代码按注入 FS 不变）。

## 交互契约

- 入口：选择态「选择目录…」按钮打开应用内模态（不再是系统对话框）。
- 起始位置：本地首开继承「最近所在的本地工作目录」——新建 tab 的选择器跟着上一个
  工作目录走；没有可继承的目录（没开过本地工作 tab、或最近的是远程 tab）落用户主目录，
  取不到落顶层根列表。远程传输（连接后浏览）从远程主目录起步，不参与继承。同一 tab
  再次打开为上次浏览位置。
- 路径框**既是当前位置也是筛选器**：框里是绝对路径，输入即生效、不需要按任何键：

  | 路径框内容 | 当前目录 | 筛选词 | 列表 |
  |---|---|---|---|
  | `/home/u/` | `/home/u` | 无 | `/home/u` 的全部子目录 |
  | `/home/u/al` | `/home/u` | `al` | `/home/u` 下名字含 `al` 的子目录 |
  | `/home/u/alpha/comp` | `/home/u/alpha` | `comp` | alpha 下名字含 `comp` 的子目录 |
  | `/home/u/alpha/comp/` | `/home/u/alpha/comp` | 无 | comp 的全部子目录 |

  规则：以 `/` 结尾 → 整段都是目录；否则最后一段是筛选词。筛选是名字子串
  （不区分大小写）。
- 相对写法：不以 `/` 或盘符开头的输入按当前目录拼成绝对路径（清空路径框后只写
  `alpha/` 也能用）；`.` 略过、`..` 退一层；反斜杠按分隔符收，裸盘符 `C:` 补成 `C:/`。
- 按键只筛选内存里已读到的子目录，不产生读取；只有目录段变化（跨过 `/`）才读一层目录。
- 输入是高频状态：只更新列表，不重建输入框（逐键不丢焦点）。
- 路径行其它控件：「上级」图标按钮（Label「上级」，24px）+ 磁盘下拉框（多根传输时显示，
  当前盘跟随当前目录推导，选其它盘直达）；两者都会把路径框改写成目标目录。
- 列表：当前目录的可见子目录（筛选后），按名称排序。可见口径与目录树共用（`visibleEntry`）：
  symlink 不解析、`.git` 不展示、文件不出现。顶层（无上级）列根路径（Windows 盘符 / POSIX `/`）。
- 点行 / 回车：进入该目录——当前目录变为它、路径框改写成它（带尾 `/`）、筛选清空、
  列表显示它的子目录。
- 键盘（焦点在路径框时也能用）：↑↓ 移动列表选区（不抢焦点，选中行按主色画并自动
  滚进视野），回车进入选中目录（没有选中时进入末段写出全名的那个子目录），
  Cmd/Ctrl+回车直接「选择」，Esc 关闭模态。
- 「选择」的落点按优先级：① 列表键盘选中行；② 筛选词与某个子目录名全等
  （输入 `/home/u/alpha/comp` 时直接选中 `comp`）；③ 当前目录本身。载入中、读取失败、
  顶层且未选时按钮禁用。
- 「取消」/Esc/点遮罩：关闭，根目录不变。路径框用 `TextInput` 而非 `SearchField`：
  框里是当前位置，Esc 不应当先「清词」（那等于跳到顶层）。
- 读取失败：列表区显示错误。点行/上级/切盘发起的失败退回导航前位置；路径框输入发起的
  失败保留用户写的目录与文本；首读（继承来的起点）失败回退主目录。
- 加载中：加载动画（Spinner + 文案）只在列表卡片内居中显示，模态外壳与路径行不动；卡片高度
  按窗口内容高推导（50%，钳制 280–560，随窗口缩放），状态切换不改模态高度。
- 滚动条：列表滚动条落在行卡片外——List 右内边距整条让出主题轨道宽 `tk.ScrollbarGutter`
  （默认 12，由卡片右侧内边距换出，右侧不额外加宽），卡片左侧同取轨道宽保持左右视觉对称；
  框架 overlay 口径默认画在 List 框右缘、会盖在行上；钉住测试 `TestDirPickerRowsClearScrollbar`。

## 场景

### Feature: 自定义目录选择器

#### Scenario: 打开选择器显示初始位置
```gherkin
Given 入口选择态，没有可继承的工作目录，用户主目录下有子目录 alpha 与 beta
When 点击「选择目录…」
Then 显示应用内模态：标题「选择工作区根目录」、路径框与「取消」「选择」按钮
And 路径框显示主目录（带尾 /），列表只列出 alpha 与 beta
```

#### Scenario: 新建 tab 继承上一个工作目录
```gherkin
Given 本地工作 tab 的根是 /proj/a，用户点「＋」新建了选择态 tab
When 点击「选择目录…」
Then 路径框显示 /proj/a/，列表是它的子目录
And 最近所在的 tab 是远程工作区时不继承，回退主目录
```

#### Scenario: 点行进入子目录
```gherkin
Given 选择器在目录 A，A 有子目录 sub
When 点击 sub 行
Then 路径框显示 A/sub/，列表变为 sub 的子目录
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
Then 路径框显示 A/，列表变回 A 的子目录
```

#### Scenario: 磁盘下拉切换
```gherkin
Given 选择器在深层目录（多根传输）
Then 路径框前有磁盘下拉框，显示当前所在盘
When 在下拉框选择 D:/
Then 直接进入 D:/ 并列出其子目录，无需逐级上级；下拉跟随新位置
```

#### Scenario: 顶层显示根路径列表
```gherkin
Given 选择器在盘根（如 D:/）
When 点击「上级」
Then 列表显示本机根路径（如 C:/、D:/），路径框为空
When 点击根路径行 C:/
Then 进入 C:/ 并列出其子目录
```

#### Scenario: 只列可见目录（与目录树共用口径）
```gherkin
Given 当前目录含文件 a.txt、子目录 src、目录 .git、symlink 链接
Then 列表只出现 src，不出现 a.txt、.git、链接
```

#### Scenario: 末段即筛选
```gherkin
Given 选择器在目录 A（路径框 A/），A 有子目录 alpha、beta、cache
When 在路径框末段继续输入 ch
Then 路径框是 A/ch，当前目录仍是 A，列表只剩 cache（名字连续包含 ch），不读盘
And 焦点仍在路径框，继续输入不会丢
```

#### Scenario: 末段写全即进子目录
```gherkin
Given 选择器在目录 A，A 有子目录 b，b 有子目录 comp
When 输入 A/b/comp
Then 当前目录是 A/b，列表是 b 下名字含 comp 的子目录
And 路径框尾部加 / 后列表变为 b/comp 的全部子目录
```

#### Scenario: 目录段不存在
```gherkin
Given 选择器在目录 A
When 输入 A/nope/
Then 列表区显示错误，路径框内容保留可继续修改
```

#### Scenario: 选择当前目录进入工作区
```gherkin
Given 路径框显示目录 B
When 点击「选择」
Then 模态关闭，工作区根为 B（mode=work，扫描启动）
```

#### Scenario: 末段写出子目录全名
```gherkin
Given 选择器在目录 A，A 有子目录 b，b 有子目录 comp
When 输入 A/b/comp 并点「选择」
Then 工作区根是 A/b/comp（不是当前目录 A/b）
```

#### Scenario: 本地按钮重置传输
```gherkin
Given 选择器上次连接过远程（位置在远程）
When 点击「选择目录…」
Then 以本地传输重新打开：起始位置为继承的工作目录或主目录，远程连接目标与位置不残留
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
Then 起始位置为 B（首次打开为继承目录或主目录）
```

#### Scenario: 选择器只经传输抽象读目录
```gherkin
Given 注入一棵虚拟文件系统的 fsx.FS 实现
When 浏览、筛选、选择
Then 选择器行为与本地一致（证明实现不直接依赖本地 os.*，SSH 实现可替换）
```

## 场景 → 测试映射

| 场景 | 测试 |
|---|---|
| 打开显示初始位置 | `TestDirPickerOpensAtHome` |
| 新建 tab 继承工作目录 | `TestDirPickerInheritsLastLocalWorkRoot` |
| 主目录取不到落顶层根列表 | `TestDirPickerHomeUnavailableFallsToRoots` |
| 继承起点不可读回退主目录 | `TestDirPickerInitialUnreadableFallsToHome` |
| 点行进入子目录 | `TestDirPickerEnterSubDir` |
| 键盘进入子目录 | `TestDirPickerListKeyboardEnter` |
| 大目录虚拟化（视口外不建行、滚动到达末行、换目录回顶部） | `TestDirPickerListVirtualizesLargeDir` |
| 滚动条不吃行卡片 | `TestDirPickerRowsClearScrollbar` |
| 上级返回 | `TestDirPickerGoUp` |
| 顶层根路径列表 | `TestDirPickerTopRoots` |
| 磁盘下拉切换 | `TestDirPickerDriveSelect` |
| 只列可见目录 | `TestDirPickerVisibleDirsOnly` |
| 文本即路径 + 筛选 | `TestDirPickerTextIsPathAndFilter`、`TestParseDirPickText` |
| 相对段按当前目录拼 | `TestDirPickerTextAcceptsRelativeSegment` |
| 筛选不丢焦点 | `TestDirPickerTextKeepsFocus` |
| 目录段不存在 | `TestDirPickerBadDirKeepsText` |
| 点行进入改写路径框 | `TestDirPickerEnterRewritesText` |
| Esc 关闭 | `TestDirPickerEscCloses` |
| 确认落点优先级 | `TestDirPickerConfirmTargets` |
| 确认取全名子目录 | `TestDirPickerConfirmExactChild` |
| 路径框键盘：↑↓ 选区 / 回车进入 / Cmd+回车确认 | `TestDirPickerKeyboardFromPathField`、`TestDirPickerCmdEnterConfirms` |
| 落点不可用时禁用确认 | `TestDirPickerConfirmDisabledWhenNoTarget` |
| 读失败不确认 | `TestDirPickerConfirmIgnoredOnReadError` |
| 点行读失败退回位置 | `TestDirPickerReadFailKeepsPosition` |
| 选择进入工作区 | `TestDirPickerConfirmChoosesDir` |
| 本地按钮重置传输 | `TestBrowseResetsToLocalTransport` |
| 取消不改根目录 | `TestDirPickerCancelKeepsPick` / `TestDirPickerEscKeepsPick`（Esc/点遮罩同一条 open-signal 关闭路径） |
| 记忆上次位置 | `TestDirPickerRemembersLocation` |
| 虚拟 FS 注入 | 上述全部用例经 fake FS 执行；`fsx` 包另有 Local 实现的真实 FS 测试 |

`fsx.Local`（真实 FS）：`TestFSLocalReadDir` / `TestFSLocalParent` / `TestFSLocalRoots` / `TestFSLocalHome` / `TestFSJoin`。
