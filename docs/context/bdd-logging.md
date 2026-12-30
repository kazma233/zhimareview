# BDD：日志、设置与诊断信息

> 本文是日志与诊断功能的验收口径，实现见 `internal/applog`（轮转/脱敏）、
> `logging.go`（事件与失败状态）、`settingsdialog.go`（设置模态）、
> `diagnostics.go`（诊断包导出）。调研依据见
> [logging-best-practices.md](logging-best-practices.md)。

## 范围与边界

- 做：默认开启的落盘日志（JSON Lines、`mygo.App.Path(mygo.PathLogs)`）、
  自写按大小轮转（单文件 5 MB、最多 5 个备份、保留 14 天、gzip 压缩）、
  动态日志级别（debug/info/warn/error）、日志开关与配置持久化、
  设置模态（展示日志目录/当前文件路径，支持开关/级别/打开文件夹/导出诊断包）、
  错误弹窗诊断 ID 与复制诊断信息、关键事件（启动/连接/写操作/fetch/轮询与扫描
  失败状态转换/用户可见错误）落盘、崩溃日志与诊断包导出。
- 不做：自动上传日志/遥测、按天或按会话拆文件、第三方日志/轮转库、
  OTel/W3C traceparent 协议、对日志加密、记录文件内容/diff/commit message/
  搜索词/密码/私钥/token/环境变量/known_hosts/config/session 内容。
- 平台路径沿用 MyGo 固定版本：macOS `~/Library/Logs/zhimareview`、
  Windows `%APPDATA%\zhimareview\logs`、Linux `~/.config/zhimareview/logs`；
  与调研中 Windows LocalAppData / Linux XDG_STATE_HOME 的偏差沿用 MyGo
  口径（不另写平台分支），崩溃日志与普通日志同目录。

## 交互契约

- **设置入口**：顶栏右侧「设置」图标按钮（搜索/刷新同一组），以及应用菜单
  「设置…」（`CmdOrCtrl+,`）；打开应用级模态，不随切 tab 消失。
- **设置模态**：
  - 「记录日志」开关，默认开启；显式切换立即生效并写入 `config.json`
    （`logging.enabled`），切换失败（目录不可写/无法打开文件）走应用内通知
    浮层的常驻错误通知（手动关闭），开关回到原位且不改配置/开关状态。
  - 日志级别四选一（调试/信息/警告/错误），默认「信息」；显式切换立即改变
    动态级别并写入 `config.json`（`logging.level`），非法值读取时收敛为
    `info`。
  - 展示日志目录绝对路径与当前日志/崩溃日志文件名、轮转参数（5 MB、
    最多 5 份、14 天、gzip）；路径单行展示，过长时截掉头部保留尾部
    （`…/Logs/zhimareview`），悬停 Tooltip 与「复制路径」使用完整原值。
  - 按钮：复制路径、打开日志文件夹、导出诊断包…；日志目录不可用时显示
    「日志目录不可用」并禁用写操作，不崩溃。成功动作（打开文件夹/复制路径/
    导出）只发生实际动作，不在模态内显示「已打开/已复制/已导出」等反馈文案；
    失败/不可用走应用内常驻错误通知（`notification.go` 右下角浮层，手动关闭），
    不在模态内插入错误行或撑高弹窗。
  - 导出诊断包：调系统保存对话框选择目标（默认名
    `zhimareview-diag-YYYYMMDD-HHMMSS.zip`）；在途时按钮禁用并显示 spinner +
    「导出中…」（最小宽度 112 保留宽度），完成后仅生成文件、按钮恢复可用、
    不显示「已导出」成功反馈；失败走常驻错误通知。
    归档包含当前 `zhimareview.log`、最近 2 个轮转备份（如有）、`crash.log`
    （如有）、`summary.txt`；**不含** `config.json`、`session.json`、
    `recent.json`、known_hosts 或任何凭据/文件内容。导出只写本地文件，
    不上传。
- **错误弹窗**：`setErr`/`recordErr` 汇聚点为走弹窗/未读红点的用户可见错误
  生成 8 位十六进制 `err_id`，同一 ID 写入日志（`ui.error`，只写一次）并在
  弹窗正文显示「诊断 ID: …」；「复制」写入标题、正文与诊断信息（诊断 ID、
  运行 ID、版本摘要、时间、日志目录）。弹窗重绘不重复写日志。成功清错不删
  历史日志。项目卡 fetch/pull 失败属于内联错误图标反馈（不走弹窗/红点），
  不生成 `err_id`，按关键事件记 `remote.op.fail`。
- **日志内容**：
  - 一行一条 JSON（`slog.JSONHandler`），基础字段 `time`/`level`/`msg`/
    `component`/`event`/`run_id`，按事件附加 `op_id`/`err_id`/`err_kind`/
    `host_id`/`repo_id`/`duration_ms` 等；启动 `app_start` 带应用/Go/MyGo
    版本、os/arch、pid、日志级别。
  - 关键事件：启动/退出、日志开关与级别变更、SSH 连接成功/失败/主机密钥
    事件/恢复失败/重试、写操作完成、全部 fetch 汇总、单仓库 fetch/pull
    失败（`remote.op.fail`，含 `op`/`repo_id`/`err_kind`/脱敏 `detail`，
    仍不弹错误弹窗）、远程轮询启动/停止与失败恢复、扫描仓库失败恢复、
    轮询重读 diff/目录失败恢复、用户可见错误、诊断包导出、打开日志文件夹。
  - 持续失败（轮询/扫描/目录重读）采用「首次 Warn + 冷却 5 分钟期间最多
    一条 + 恢复 Info」，不逐轮写；成功轮询、逐帧渲染、逐条文件事件不记。
  - `debug` 级别额外记录轮询 tick 等高频事件；默认 `info` 不产生。
- **隐私脱敏**：日志不直接写密码、私钥/口令、token、环境变量、配置/会话/
  known_hosts 内容、文件/diff 内容；路径/主机/仓库用 8 位 sha256 假名
  （`repo_id`/`host_id`/`file_id`），连接错误文案经 `RedactText`（home 目录
  替换 `~`、URL userinfo 替换 `***`、截断 ≤512 字符）；SSH 用户名/主机原串
  不落日志。
- **轮转与失败隔离**：自写 `RotatingFile`，写满上限先关文件→改名为带 UTC
  时间戳的备份→可选 gzip→重开当前文件；清理超过 5 份或超过 14 天的备份；
  `0600` 文件、`0700` 目录；写入失败计数但不 panic、不阻塞业务、不递归写
  日志；日志初始化失败退回丢弃 logger，应用照常启动。
- **崩溃日志**：启动时把 `crash.log` 打开为 `0600`（超 1 MB 先截断）并用
  `debug.SetCrashOutput` 覆盖 MyGo 默认输出，使权限/位置与普通日志一致；
  诊断包可选包含 `crash.log`。

## 场景

### Feature: 日志写入与轮转（internal/applog）

#### Scenario: 默认启用写入 JSON Lines
```gherkin
Given 日志管理器以 enabled=true、level=info 初始化到临时目录
When 记录 info 与 debug 事件
Then 当前日志文件出现一行一条可解析 JSON
And info 记录含 time/level/msg/component/event/run_id
And debug 记录在 info 级别被过滤
```

#### Scenario: 关闭后停止写入，重新开启恢复
```gherkin
Given 日志管理器已启用并写入一条记录
When SetEnabled(false) 后再写记录
Then 文件字节数不变
When SetEnabled(true) 后再写记录
Then 新记录追加到同一当前文件
```

#### Scenario: 按大小轮转
```gherkin
Given 轮转 writer 的最大单文件字节数调小
When 连续写入超过上限
Then 当前文件大小不超过上限
And 生成带时间戳的轮转备份，旧内容保留在备份里
And 当前文件继续接受新写入
```

#### Scenario: 备份数量/天数清理与 gzip
```gherkin
Given 轮转 writer 设 MaxBackups=2、MaxAge=24h、Compress=true，时钟可推进
When 触发多次轮转并推进时间超过 MaxAge
Then 备份数量不超过 MaxBackups，超龄备份被删除
And 保留的备份以 .gz 存在且解压后是轮转前内容
```

#### Scenario: 写入失败不影响调用方
```gherkin
Given 日志 manager 已初始化
When 把当前文件路径改成不可写（或注入失败 writer）后写日志
Then 调用不 panic/不返回错误
And 写入失败计数增加
And 后续业务调用照常执行
```

#### Scenario: 脱敏与假名化
```gherkin
Given 文本含 home 目录路径、ssh://user:pass@host/path、超长内容
When 经 RedactText/Truncate/HashID 处理
Then 输出不含原 home 路径与 user:pass
And 截断到上限
And HashID 对相同输入稳定、长度 8 位十六进制
```

### Feature: 日志配置（internal/store）

#### Scenario: 配置缺失或旧版时日志默认开启、级别 info
```gherkin
Given config.json 不存在或没有 logging 字段
When LoadConfig
Then Logging.IsEnabled() == true 且 Level == "info"
```

#### Scenario: 开关与级别持久化，非法级别收敛
```gherkin
Given SaveConfig 保存 logging.enabled=false、level=debug
When LoadConfig
Then 读回 disabled 与 debug
When 文件里写 level="verbose"
Then LoadConfig 收敛为 info
```

### Feature: 设置模态与诊断包

#### Scenario: 顶栏设置入口打开模态并展示日志路径
```gherkin
Given 应用已初始化日志目录 /tmp/.../logs 与默认配置
When 在顶栏点击「设置」
Then 打开「设置」模态
And 显示开关「记录日志」且默认开启
And 显示日志目录绝对路径与「zhimareview.log」「crash.log」说明
And 显示「打开日志文件夹」「导出诊断包…」按钮
```

#### Scenario: 切换记录日志立即停写并落盘
```gherkin
Given 设置模态已打开且日志开启
When 点击「记录日志」开关
Then config.json 写入 logging.enabled=false
And 日志文件停止增长
When 再次点击开关
Then config.json 写入 enabled=true 且新日志继续追加
```

#### Scenario: 切换日志级别动态生效并落盘
```gherkin
Given 设置模态已打开、级别为 info
When 点击「调试」
Then 动态 LevelVar 变为 debug，config.json 写 level=debug
And 记录一条 debug 事件落入文件
```

#### Scenario: 日志目录不可用
```gherkin
Given application.logDir 为空（无法取得日志目录）
When 打开设置模态或点导出
Then 模态显示「日志目录不可用」且导出操作走常驻错误通知（手动关闭），不崩溃
```

#### Scenario: 打开日志文件夹
```gherkin
Given 设置模态已打开且日志目录有效
When 点击「打开日志文件夹」
Then 调用系统打开目录入口并传入日志目录路径
And 模态内不出现「已打开日志文件夹」之类的成功动作反馈
And 失败时出现常驻错误通知（手动关闭）而不是模态内错误行
```

#### Scenario: 导出诊断包只含白名单文件
```gherkin
Given 日志目录有 zhimareview.log、3 个轮转备份、crash.log 与无关的 config.json/session.json/known_hosts
When exportDiagnostics 导出到指定 zip 路径
Then zip 可读，含当前日志、最近 2 个备份、crash.log 与 summary.txt
And 不含 config.json/session.json/known_hosts
And summary.txt 含版本/日志级别/导出时间与「已脱敏」说明
```

#### Scenario: 设置模态导出交互
```gherkin
Given 设置模态已打开，保存对话框注入返回临时 zip 路径
When 点击「导出诊断包…」
Then zip 文件生成，按钮恢复可用
And 在途按钮禁用并显示「导出中…」（保留宽度，不撑高模态）
And 完成后不出现「已导出」之类成功反馈，模态内不插入错误行；失败走常驻错误通知
```

### Feature: 错误诊断 ID 与关键事件

#### Scenario: 用户可见错误生成诊断 ID，只记一次日志
```gherkin
Given 日志写入临时目录
When workspace.setErr("pull 失败", "Aborting") 并重绘错误弹窗多帧
Then 日志只有一条 ui.error，带 err_id、component=ui、脱敏 detail
And 弹窗正文显示「诊断 ID: <err_id>」
And 点击「复制」剪贴板含标题、正文、诊断 ID、运行 ID 与日志目录
```

#### Scenario: recordErr 同样记一次 ui.error
```gherkin
Given recordErr 记录一条不自动弹窗的错误
Then 日志有一条 ui.error，err_id 写入 errInfo，弹窗不自动打开
```

#### Scenario: 启动摘要与日志设置事件
```gherkin
When initAppLogging 初始化临时日志目录并记录 app_start
Then 日志有 app_start 事件，字段含 version/go/os/arch/pid/run_id/log_level
When 切换日志开关/级别
Then 日志出现 logging.enabled/disabled/level 事件
```

#### Scenario: SSH 连接失败/成功日志脱敏
```gherkin
Given 日志写入临时目录
When connectRemote 对 host 192.168.2.2 拨号失败且密码/用户名敏感
Then 日志有 remote.connect.fail，含 host_id（不是原 host）、port、auth、err_kind、duration_ms
And 日志不含密码、用户名或 ssh://user@host 原串
```

#### Scenario: 轮询/扫描失败状态转换与恢复
```gherkin
Given 失败记录器状态为空
When 同一 key 在冷却窗口内连续失败 3 次
Then 只写 1 条 Warn（attempt=1）
When 超过 5 分钟冷却后再失败
Then 再写 1 条 Warn（fail_count/attempt）
When 该 key 恢复成功
Then 写 1 条 Info recover（带累计失败次数与持续时长），状态清空
```

#### Scenario: 轮询/扫描关键失败接入
```gherkin
Given 打开中的 diff 重读失败
When applyDiffLoad 错误落地
Then 记 poll/diff_fail（首次+冷却），恢复后记 poll/diff_recover
And 扫描仓库失败记 scan.repo_fail，恢复记 scan.repo_recover
```

#### Scenario: 写操作完成与全部 fetch 汇总
```gherkin
Given 写操作成功或全部 fetch 结束
Then 日志分别出现 write.done 与 fetch_all.done（含仓库数/失败数/耗时）
```

### Feature: 崩溃日志权限与截断

#### Scenario: crash.log 以 0600 打开并截断超限旧文件
```gherkin
Given 日志目录里 crash.log 超过 1 MB 或不存在
When setupCrashOutput
Then 文件以 0600 存在且被截断为 0 字节（或无文件时新建）
And 小文件保持原有内容不被截断
```

## 场景 → 测试映射

| 场景 | 测试 |
|---|---|
| 默认启用写入 JSON Lines | `internal/applog` `TestManagerWritesJSONLinesAndLevelFilter` |
| 关闭/开启切换 | `TestManagerDisableStopsWrites` |
| 按大小轮转 | `TestRotatingFileRotatesBySize` |
| 备份数量/天数清理与 gzip | `TestRotatingFileBackupsAgeAndCompress` |
| 写入失败隔离 | `TestManagerWriteFailureIsolated` |
| 脱敏与假名化 | `TestRedactTextAndHashID` |
| 日志配置默认/持久化/非法级别 | `internal/store` `TestLoggingPrefsDefaultsAndRoundtrip` |
| 设置入口与路径展示 | `TestSettingsDialogEntryAndLogPath` / `TestAppMenuSettingsClick` |
| 开关立即停写/落盘 | `TestSettingsToggleLoggingPersistsAndStopsWrites` |
| 级别动态生效/落盘 | `TestSettingsLevelSwitchPersistsAndFilters` |
| 日志目录不可用 | `TestSettingsWithoutLogDir` |
| 打开日志文件夹 | `TestSettingsOpenLogFolder` |
| 诊断包白名单 | `TestExportDiagnosticsWhitelistAndSummary` |
| 诊断包交互 | `TestSettingsExportDiagnostics` |
| 错误诊断 ID 只记一次 | `TestErrorDiagnosticIDLoggedOnceAndCopied` |
| recordErr 记一次 | `TestRecordErrLogsUIError` |
| 恢复失败日志 | `TestRestoreFailModalLogsEvent` |
| 启动摘要/设置事件 | `TestInitAppLoggingWritesStartupAndSettings` |
| SSH 连接失败脱敏 | `TestConnectFailureLogSanitized` |
| 失败冷却/恢复 | `TestFailureTrackerCooldownAndRecovery` |
| 轮询/扫描接入 | `TestApplyReloadFailuresLogTransition` / `TestScanRepoFailureLogsTransition` |
| 写操作/全部 fetch 汇总 | `TestWriteAndFetchAllLogs` |
| 应用内通知错误/兜底 | `TestAppNotificationsPersistentErrorAndTransientCopy` |
| 设置导出忙碌态 | `TestSettingsExportBusyButton` |
| 单仓库 fetch/pull 失败日志 | `TestRemoteOpFailureLogs` |
| 崩溃日志权限/截断 | `TestSetupCrashOutputPermissionsAndTruncate` |
| 既有回归 | 既有全部本地/远程用例，日志默认丢弃不污染测试环境 |
