# 桌面应用日志与诊断最佳实践调研

> 面向 zhimareview（Go 1.27 + MyGo v1.0.0-beta.14，单窗口多 tab git 查看器，本地 + `ssh://` 远程工作区）。
> 只做调研、不改代码。下列来源均已实际打开核验；Apple 文档页为 JS 渲染，经官方文档 JSON 接口读取正文。
> 结论按「可直接转成实施方案」的口径写，每条关键结论附一手来源。
>
> 实施修订（2026-12-21）：用户决策采用完整方案且**自写轮转**，不引入
> lumberjack；其余口径（PathLogs、JSON Lines、隐私脱敏、err_id、诊断包、
> crash 输出）按本文落地。实现与验收见 docs/architecture.md 与
> docs/context/bdd-logging.md。

## 0. 结论速览

- **落点**：直接用 `mygo.App.Path(mygo.PathLogs)`。macOS 落在 `~/Library/Logs/zhimareview`，Windows 落在 `%APPDATA%\zhimareview\logs`，Linux 落在 `~/.config/zhimareview/logs`（`$XDG_CONFIG_HOME`）。这是固定版本 MyGo 的真实行为，并与 MyGo 自带 `crash.log` 同目录。([mygo paths.go](https://github.com/egoist/mygo/blob/v1.0.0-beta.14/paths.go), [mygo app.md](https://github.com/egoist/mygo/blob/v1.0.0-beta.14/docs-zh/app.md))
- **形态**：单文件 `zhimareview.log`（JSON Lines，UTF-8，一行一条）按大小滚动保留；不按会话/按天另开文件，用 `run_id` 区分启动会话。([slog](https://pkg.go.dev/log/slog), [lumberjack](https://pkg.go.dev/gopkg.in/natefinch/lumberjack.v2))
- **默认级别 Info**：只记启动摘要、用户可见错误、连接/轮询/写操作状态转换；不记逐帧渲染、每次成功轮询、逐条文件事件。
- **隐私**：永不记密码/私钥/口令/token/完整环境变量/文件与 diff 内容；路径、主机名、仓库名按准敏感数据脱敏成短哈希；错误只记分类码 + 脱敏截断摘要。
- **弹窗关联**：每条用户可见错误生成 8 位十六进制 `err_id`，同一 ID 同时进日志和错误弹窗（弹窗正文显示 + 复制/导出诊断包）。参考 OWASP 的 interaction identifier 与 W3C Trace Context 的随机 ID 原则。([OWASP](https://cheatsheetseries.owasp.org/cheatsheets/Logging_Cheat_Sheet.html), [W3C](https://www.w3.org/TR/trace-context/))
- **崩溃**：打包应用交给 `mygo.App.Run` 自带的 `crash.log`（写入 `PathLogs`，`debug.SetCrashOutput`，崩溃栈追加、启动时 >1 MB 归零）；需要自有权限/位置时在 `WhenReady` 用 `debug.SetCrashOutput` 覆盖。([mygo crash.go](https://github.com/egoist/mygo/blob/v1.0.0-beta.14/crash.go), [runtime/debug](https://pkg.go.dev/runtime/debug#SetCrashOutput))
- **Go 选型**：标准库 `log/slog`（JSONHandler + LevelVar + `slog.SetDefault`）+ `gopkg.in/natefinch/lumberjack.v2` 只多一个直接依赖，得到成熟的按大小滚动、备份数/天数/压缩；不自己写轮转。([Go blog: slog](https://go.dev/blog/slog), [lumberjack](https://pkg.go.dev/gopkg.in/natefinch/lumberjack.v2))

---

## 1. 日志写到哪里、怎么分文件与滚动

### 1.1 平台规范怎么说

| 平台 | 规范要点 | 对 zhimareview 的含义 |
|---|---|---|
| macOS | `~/Library/Application Support` 放应用自己管理的支持文件；`~/Library/Logs` 放日志文件，Console.app 可看；统一日志 `os_log` 由系统管理（Debug 仅内存，Notice/Error/Fault 落盘，超限自动清理旧消息）。 | 诊断日志走 `~/Library/Logs/zhimareview`，配置/会话仍留在 Application Support（仓库现状）。文件日志需自己滚动，因为 Go 不用 `os_log`。([Apple FSP: Library](https://developer.apple.com/library/archive/documentation/FileManagement/Conceptual/FileSystemProgrammingGuide/MacOSXDirectories/MacOSXDirectories.html), [Apple FSP: Basics](https://developer.apple.com/library/archive/documentation/FileManagement/Conceptual/FileSystemProgrammingGuide/FileSystemOverview/FileSystemOverview.html), [Apple: Generating Log Messages](https://developer.apple.com/documentation/os/generating-log-messages-from-your-code)) |
| Windows | `FOLDERID_LocalAppData` = `%LOCALAPPDATA%`（`%USERPROFILE%\AppData\Local`），`FOLDERID_RoamingAppData` = `%APPDATA%`（Roaming）。本地数据用于「需要在会话间保留但不适合漫游」的数据；打包应用的 `ApplicationData` API 不适用于未打包应用，未打包应用应直接文件 I/O。 | 严格做法是 `%LOCALAPPDATA%\zhimareview\logs`（机器本地、不随漫游配置同步）。注意 MyGo `PathLogs` 实际用 `%APPDATA%`，见 1.3 的取舍。([KNOWNFOLDERID](https://learn.microsoft.com/en-us/windows/win32/shell/knownfolderid), [Store and retrieve app data](https://learn.microsoft.com/en-us/windows/apps/develop/data/store-and-retrieve-app-data)) |
| Linux | XDG Base Directory 0.8：`$XDG_STATE_HOME`（默认 `~/.local/state`）放 logs、history 等跨重启持久状态；`$XDG_CACHE_HOME` 只放可丢弃的非必要缓存；新建目录用 `0700`，写不进去时应用需自行处理错误。 | 严格做法是 `$XDG_STATE_HOME/zhimareview/logs`（默认 `~/.local/state/...`），不放 `~/.cache`。([XDG Base Directory Spec](https://specifications.freedesktop.org/basedir-spec/latest/)) |

### 1.2 开源桌面应用的一手做法

| 应用 | 位置/命名 | 分文件与滚动 | 用户入口与诊断 |
|---|---|---|---|
| VS Code | 用户数据目录下 `logs/<启动时间戳>/`；用户数据目录 = macOS `~/Library/Application Support/<产品>`、Windows `%APPDATA%\<产品>`、Linux `$XDG_CONFIG_HOME` 或 `~/.config/<产品>`。 | 每个 logger 一个文件；`FileLogger` 缓冲 100 ms 后刷盘，单文件超 5 MB 轮转、最多 5 个备份；原生侧 `spdlog` 6 个文件 × 各 5 MB。默认 Info，可按 logger 调级；相同的未预期错误 1 秒内去重。 | `Developer: Open Logs Folder`、`Developer: Set Log Level`；Issue Reporter 可自选/预览系统、扩展、进程、文件类型等信息再提交。([environmentService.ts](https://github.com/microsoft/vscode/blob/main/src/vs/platform/environment/common/environmentService.ts), [userDataPath.ts](https://github.com/microsoft/vscode/blob/main/src/vs/platform/environment/node/userDataPath.ts), [fileLog.ts](https://github.com/microsoft/vscode/blob/main/src/vs/platform/log/common/fileLog.ts), [spdlogLog.ts](https://github.com/microsoft/vscode/blob/main/src/vs/platform/log/node/spdlogLog.ts), [log.ts](https://github.com/microsoft/vscode/blob/main/src/vs/platform/log/common/log.ts), [VS Code 1.20 release notes](https://code.visualstudio.com/updates/v1_20)) |
| Zed | macOS `~/Library/Logs/Zed/Zed.log`；Windows `%LOCALAPPDATA%\Zed\logs\Zed.log`；Linux `~/.local/share/zed/logs/Zed.log`（或 `$XDG_DATA_HOME`）。 | 单文件 `Zed.log`，写满 1 MB 把当前文件复制到轮转文件后截断；`ZED_LOG` 环境变量按模块设级别。 | `zed: open log` 看最近 1000 行，`zed: reveal log in file manager`；`zed: copy system specs into clipboard`。崩溃 minidump 与 `<uuid>.json`（panic 消息、span、系统规格）也放日志目录。([Zed Troubleshooting](https://zed.dev/docs/troubleshooting), [sink.rs](https://github.com/zed-industries/zed/blob/main/crates/zlog/src/sink.rs), [zlog README](https://github.com/zed-industries/zed/blob/main/crates/zlog/README.md), [Debugging Crashes](https://zed.dev/docs/development/debugging-crashes)) |
| GitHub Desktop | 数据目录下 `logs/`：macOS `~/Library/Application Support/GitHub Desktop/logs`；Windows `%APPDATA%\GitHub Desktop\logs`。 | **按天**分文件：`YYYY-MM-DD.desktop.production.log`。 | `Help > Show Logs`；文档说明日志是日常运行生成的排障材料。([desktop installation.md](https://github.com/desktop/desktop/blob/development/docs/installation.md)) |
| Signal Desktop | 应用数据目录下 `logs/`：macOS `~/Library/Application Support/Signal/logs`；Linux `~/.config/Signal/logs`；Windows `%APPDATA%\Signal\logs`（macOS/Linux 不是系统 Logs 目录）。 | 日志目录多文件（文档未规定天数/大小策略）。 | 应用内 `View > Debug Log`：先 Review，可 `Save`，再 `Submit`/`Copy Link`；支持文档明确「debug logs 含低级应用信息，不暴露消息内容」。([Signal Support](https://support.signal.org/hc/en-us/articles/360007318591-Debug-Logs-and-Crash-Reports)) |

**规律**：没有唯一正确布局。VS Code 按启动会话隔离 + 大小轮转；GitHub Desktop 按天；Zed 单文件 + 1 MB 轮转；Apple 统一日志交给系统。**桌面工具共同点是**：每用户可写目录、应用名子目录、文件有上限/保留期、应用内能打开日志目录或导出诊断材料。

### 1.3 对 zhimareview 的落点建议

固定版本 MyGo `v1.0.0-beta.14` 已提供 `PathLogs`（首次使用创建）与自带崩溃日志，实际路径如下（`mygo.json` 的 `name` = `zhimareview`）：

| 平台 | `App.Path(mygo.PathLogs)` 实际值 | 说明 |
|---|---|---|
| macOS | `~/Library/Logs/zhimareview` | 与 Apple `Library/Logs` 惯例、Zed 一致 |
| Windows | `%APPDATA%\zhimareview\logs` | 即 `os.UserConfigDir()/zhimareview/logs`，位于 Roaming；**偏离**「机器本地数据用 LocalAppData」的纯规范，但 GitHub Desktop/Signal 也把日志放 Roaming |
| Linux | `$XDG_CONFIG_HOME/zhimareview/logs`，未设则 `~/.config/zhimareview/logs` | **偏离** XDG 0.8 的 `XDG_STATE_HOME`（日志/状态），与 VS Code/Signal 的 `config` 用法一致 |

- 依据：`PathLogs` 在 darwin 返回 `~/Library/Logs/<App.Name()>`，其余平台返回 `filepath.Join(os.UserConfigDir(), App.Name(), "logs")`；`PathLogs` 文档、`os.UserConfigDir` 的平台定义与 MyGo 中文文档一致。([paths.go](https://github.com/egoist/mygo/blob/v1.0.0-beta.14/paths.go), [pkg.go.dev/mygo PathLogs](https://pkg.go.dev/github.com/egoist/mygo@v1.0.0-beta.14#PathLogs), [mygo docs-zh/app.md](https://github.com/egoist/mygo/blob/v1.0.0-beta.14/docs-zh/app.md))
- **最小方案选 `PathLogs`**：零自定义路径逻辑，且 MyGo 的 `crash.log` 也落在这里（`App.Run` 里 `logCrashes()` 调 `App.Path(PathLogs)`）。若维护者不接受 Windows Roaming / Linux config 的偏差，可在 `App.Run` **之前**用 `mygo.App.SetPath(mygo.PathLogs, <严格平台目录>)` 覆盖，使自写日志和 MyGo `crash.log` 一起迁移；这会增加平台判定代码，不建议作为第一版。([mygo crash.go](https://github.com/egoist/mygo/blob/v1.0.0-beta.14/crash.go), [mygo app.go](https://github.com/egoist/mygo/blob/v1.0.0-beta.14/app.go))
- **文件布局**：`<PathLogs>/zhimareview.log`（当前）+ `zhimareview-<时间戳>.log[.gz]`（轮转备份），独立 `crash.log` 由 MyGo 管理。不按天/按会话分文件：本工具日志量低，跨午夜的长会话用按天文件名会割裂；会话区分靠每条记录的 `run_id` 与一条 `app_start` 记录。
- **滚动**：`lumberjack.Logger{Filename: <PathLogs>/zhimareview.log, MaxSize: 5, MaxBackups: 5, MaxAge: 14, Compress: true}`（5 MB、5 个备份、14 天、gzip）。单个进程写，仓库已有单实例锁，满足 lumberjack「只允许一个进程写」的前提。([lumberjack 文档](https://pkg.go.dev/gopkg.in/natefinch/lumberjack.v2), [lumberjack 源码 v2.2.1](https://github.com/natefinch/lumberjack/blob/v2.2.1/lumberjack.go), [main.go 单实例锁](../../main.go))
- **权限**：普通日志文件新建时 `0600`（lumberjack 新建时用 `0600`，目录 `0755`）；MyGo `PathLogs` 创建目录为 `0755`，自带 `crash.log` 以 `0644` 打开、1 MB 上限、启动时归零。若要在多用户机器上收紧崩溃日志，需在 `WhenReady` 用 `debug.SetCrashOutput` 指向自有 `0600` 文件（见第 6 节）。([paths.go](https://github.com/egoist/mygo/blob/v1.0.0-beta.14/paths.go), [crash.go](https://github.com/egoist/mygo/blob/v1.0.0-beta.14/crash.go), [lumberjack 源码](https://github.com/natefinch/lumberjack/blob/v2.2.1/lumberjack.go))

---

## 2. 日志格式与字段

### 2.1 格式：JSON Lines（`slog.JSONHandler`）

- 用 `slog.NewJSONHandler(w, opts)`，一行一条 JSON；`time`/`level`/`msg` 是内置键，其余为属性。内置 handler 文档写 `time` 为 RFC 3339、毫秒精度；示例带本地时区偏移（如 `2022-11-08T15:28:26.000000000-05:00`），时区明确，跨时区可读。([pkg.go.dev/log/slog](https://pkg.go.dev/log/slog))
- 优于人类可读文本：字段可筛选/聚合；结构化转义换行，降低 CRLF 日志注入风险；OWASP 对日志注入的建议就是「用 JSON 等结构化格式，不用非结构化文本」。([OWASP Logging Cheat Sheet](https://cheatsheetseries.owasp.org/cheatsheets/Logging_Cheat_Sheet.html))
- 不要落盘原始 `error.Error()`、整段 git/ssh stderr、完整 HTTP(S) URL（含 userinfo）：这些是路径/主机名/潜在凭据泄漏的主要入口（见第 5 节）。

### 2.2 建议字段（最小集）

| 字段 | 来源/层级 | 说明 |
|---|---|---|
| `time` | `slog` 内置 | 事件发生时间，RFC 3339 带偏移；若要统一 UTC，可在 `ReplaceAttr` 中把内置 `time` 改成 `v.Time().UTC()` |
| `level` | `slog` 内置 | `DEBUG` / `INFO` / `WARN` / `ERROR` |
| `msg` | `slog` 内置 | 简短恒定的人类可读句子（如 `"remote connect failed"`），便于 grep |
| `event` | 每条记录 | 稳定点分事件名（如 `remote.connect.fail`），比 `msg` 更适合聚合；对应 OTel 的 `EventName` 思路。([OTel Logs Data Model](https://opentelemetry.io/docs/specs/otel/logs/data-model/)) |
| `component` | 每条记录 | `transport` / `ssh` / `git` / `scan` / `poll` / `write` / `ui` / `store` / `app` |
| `run_id` | 根 logger `.With` | 每次进程启动随机 8 位 hex（`crypto/rand`），区分同一文件里的多次运行 |
| `op_id` | 操作级 `.With` | 每次用户发起的操作（连接、恢复、全部 fetch、pull、还原/撤销、扫描批次）随机 8 位 hex，串起多步日志 |
| `err_id` | 仅错误 | 用户可见错误 8 位 hex；与弹窗上的诊断 ID 相同（`ui.error` 等事件） |
| 业务属性 | 事件附加 | `err_kind`（分类码）、`exit_code`、`attempt`、`duration_ms`、`repo_id`、`host_id`、`port`、`auth`、`file_count` 等；一律短值、枚举或哈希 |

- **启动记录单独带资源信息**（相当于 OTel 的 `Resource`）：`app_start` 记 `name`、`version`（`mygo.App.Version()`）、`go`（`debug.ReadBuildInfo().GoVersion`）、`mygo` 版本、`os`/`arch`、`pid`、`run_id`、`log_level`；构建设置里的 `vcs.revision` 如存在可记。不要记环境变量、启动参数原样。([runtime/debug BuildInfo](https://pkg.go.dev/runtime/debug#BuildInfo), [OTel Logs Data Model](https://opentelemetry.io/docs/specs/otel/logs/data-model/), [OWASP](https://cheatsheetseries.owasp.org/cheatsheets/Logging_Cheat_Sheet.html))
- **关联 ID 的范围**：不实现 W3C `traceparent`/`tracestate` 协议，只借用原则——随机生成、全局唯一、不携带任何 PII（规范明确禁止把 `traceparent`/`tracestate` 用于 PII，随机数种子也不得依赖可识别用户的信息）。OWASP 也把「interaction identifier」列为把同一次用户交互的多条事件关联起来的手段。([W3C Trace Context](https://www.w3.org/TR/trace-context/), [OWASP](https://cheatsheetseries.owasp.org/cheatsheets/Logging_Cheat_Sheet.html))
- **字段语义对齐 OTel 但不引 SDK**：OTel 稳定版日志数据模型定义 `Timestamp`、`ObservedTimestamp`、`SeverityText/Number`、`Body`、`Resource`、`InstrumentationScope`、`Attributes`、`TraceId/SpanId`、`EventName`；本地 JSONL 保留 `time/level/msg/event/component/attributes` 足够，避免为桌面工具引入 Collector/OTLP 依赖。([OTel Logs Data Model](https://opentelemetry.io/docs/specs/otel/logs/data-model/))

示例（错误记录，全部为脱敏后示意）：

```json
{"time":"2026-12-21T10:04:05.123+08:00","level":"ERROR","msg":"remote connect failed","event":"remote.connect.fail","component":"transport","run_id":"3f9a1c2b","op_id":"9e8d7c6b","err_id":"7f3a2c91","host_id":"a1b2c3d4","port":22,"auth":"password","err_kind":"ssh_auth_failed","duration_ms":842}
```

---

## 3. 应该记录哪些关键事件、避免哪些噪音

Apple 官方日志消息指南：在函数/重要任务开始结束、有趣事件、显著错误、少见分支、多步任务每一步之前写消息；按严重度选择级别，低级日志不应无差别落盘。([Apple: Generating Log Messages](https://developer.apple.com/documentation/os/generating-log-messages-from-your-code)) OWASP 要求覆盖应用启动/停止、应用错误与系统事件（含连接问题、文件系统错误、配置变更）、网络连接失败、数据导入/导出等，同时警告「不要记太多也不要太少」，日志过多会形成 alarm fog。([OWASP](https://cheatsheetseries.owasp.org/cheatsheets/Logging_Cheat_Sheet.html))

### 3.1 必记清单（按本仓库调用链）

| 场景 | 事件示例 | 级别 | 记录属性（脱敏后） | 不记 |
|---|---|---|---|---|
| 启动/退出 | `app_start` / `app_quit` | Info | 版本、Go/MyGo 版本、os/arch、pid、run_id、日志级别；`app_quit` 可记运行时长 | 完整环境变量、`os.Args`、配置/会话原文 |
| 窗口/工作区恢复失败 | `workspace.restore.fail` | Error | `err_id`、`err_kind`、本地/远程类型、`repo_id`/`host_id` | 原始路径、`ssh://user@host` 原串 |
| SSH 连接 | `remote.connect.ok` / `remote.connect.fail` / `remote.hostkey.unknown` / `remote.hostkey.mismatch` | Info / Error / Info / Warn | `host_id`、端口、`auth` 方式（`password`/`key`）、耗时、`err_kind`（`auth_failed`/`hostkey_mismatch`/`timeout`/`refused` 等） | 密码、私钥内容/口令、指纹原文、完整 SSH 错误串 |
| 远程 git / SFTP 执行失败 | `remote.exec.fail` / `sftp.op.fail` | Error（持续失败见 3.3） | `exit_code`、命令类别（`status`/`fetch`/`log`…）、连接失败 vs 非零退出、耗时 | 完整命令/参数中的路径、stderr 原文 |
| 写操作（暂存、撤销、整文件还原、revert、pull/fetch） | `write.start`（Begin）/`write.fail` / `write.done` | Info / Error / Info | `op_id`、操作类别、`repo_id`、文件数、耗时、退出码；`index.lock` 重试次数 | 文件内容、diff、commit message、路径原文 |
| 全部 fetch / 逐仓库 fetch（结果） | `fetch_all.done` / `fetch.fail` | Info / Error | `op_id`、仓库数、成功/失败数、失败 `err_kind`；每仓库失败一条即可 | 每个进度 tick、重复同错 |
| 远程轮询 15s | `poll.start` / `poll.stop` / `poll.fail` / `poll.recover` | Info / Info / Warn / Info | 周期失败次数、`err_kind`、恢复时累计失败轮数 | **每轮成功**、每轮采集明细、打开的每个文件重读成功 |
| 扫描/读仓库失败（容忍旧数据） | `scan.repo_fail` | Warn（进入失败态时） | `repo_id`、`err_kind`；恢复时一条 `scan.repo_recover` | 每次扫描成功、逐文件状态输出 |
| 用户可见错误（弹窗/fetch 结果卡） | `ui.error` | Error | `err_id`（=弹窗诊断 ID）、`op_id`、标题分类、脱敏摘要、组件 | 弹窗正文原样全文、重复记录（见下） |
| 配置/会话落盘失败 | `store.save_fail` | Warn | 文件类别（`config`/`session`/`recent`）、`err_kind` | 配置内容、路径/tab 根列表 |
| 本机单实例/退出异常 | 由主流程现有返回路径记 `app.exit_error` 等 | Error | 仅 `err_kind` | — |
| panic / 致命错误 | `crash.log`（独立文件） | 运行时原始栈 | 仅崩溃时由 Go 运行时写入 | 业务日志里的伪崩溃记录 |

**错误只在一处落日志**：`setErr` / `recordErr` / `restoreFailModal` 是弹窗错误汇聚点，在创建 `errInfo` 时生成 `err_id` 并记一次 `ui.error`；**不要**在 `errDialog` 里记——`ui.DynamicOn` 会在 `errRev` 变化时重跑 body/actions，会重复写日志。错误弹窗本身就带「复制」按钮，可在此基础上加诊断信息（第 5 节）。([errdialog.go](../../errdialog.go))

### 3.2 明确不记（噪音黑名单）

- 帧/渲染/布局、滚动、悬停、每个按键或文本输入变化（`ui.Signal` 高频状态）。
- 每次成功轮询、每次成功扫描、每次成功读 git 状态、`WatchFiles` 的逐条原生文件事件、`"."` 全量提示。轮询是 15s 周期，成功也记就是每天数千条无信息日志。
- 每次成功读取 diff/文件内容、全文 diff、commit message、搜索词与命中内容、文件路径原文、图片/二进制数据。
- 在对话框/进度条每次重绘时记录同一条错误；同一错误既在底层又在上层各记一遍。
- 预期取消（搜索取消、切 tab 关闭在途扫描产生的 `context.Canceled`）不记 Error；必要时 Debug。
- Apple 指南同样强调只记「重要/不寻常」事件与显著错误；VS Code 对相同未预期错误做 1 秒去重，说明生产桌面应用也把重复错误抑制当基本功能。([Apple](https://developer.apple.com/documentation/os/generating-log-messages-from-your-code), [VS Code log.ts](https://github.com/microsoft/vscode/blob/main/src/vs/platform/log/common/log.ts))

### 3.3 持续失败怎么记（轮询、SSH 断连、扫描失败）

不用「每轮记一条」，用**状态转换 + 冷却**：

1. 首次从正常进入失败：记 `Warn`（或用户操作引起的失败记 `Error`），带 `err_kind`、`attempt=1`。
2. 持续失败：不逐轮记；按每 5 分钟或每 N 次（如 20 轮 ≈ 5 分钟）最多补一条 `Warn`，带 `attempt`、`fail_count`。
3. 恢复：记一条 `Info`（`poll.recover`），带累计失败轮数/持续秒数。
4. 同一 `(event, err_kind, target_id)` 的突发重试（如写操作撞 `index.lock`）可复用同一去重器：首次 + 冷却窗口 1 条，恢复时一条成功记录。

这比 VS Code 的 1 秒同错去重更适配 15s 轮询；核心目的是 OWASP 提到的「不要用日志耗尽磁盘 / 不要 alarm fog」，以及 Apple 指南中的「只在重要事件写消息」。([OWASP](https://cheatsheetseries.owasp.org/cheatsheets/Logging_Cheat_Sheet.html), [Apple](https://developer.apple.com/documentation/os/generating-log-messages-from-your-code))

---

## 4. 性能、并发与实现细节

### 4.1 `log/slog` 的硬约束（Go 1.21+，仓库 Go 1.27）

- **并发安全**：`Handler` 的任一方法都可能与其他方法/自身并发调用，handler 自行管理并发；内置 `TextHandler`/`JSONHandler` 在调用 `io.Writer.Write` 前持锁，保证一条记录整体写出。([pkg.go.dev/log/slog](https://pkg.go.dev/log/slog))
- **写失败被丢弃**：`Logger` 丢弃 `Handle` 返回的错误（文档明确说需要包一层 `Handle` 才能处理错误），`Info/Error` 等不返回 error。所以「磁盘满/无权限」不会让 `slog` 调用崩溃，但也**静默**；要可观测需自己在 writer/handler 计数。([pkg.go.dev/log/slog](https://pkg.go.dev/log/slog))
- **参数总是求值**：即使级别被丢弃，传给 `slog.Info(...)` 的参数仍会先求值；昂贵值用 `LogValuer` 延迟，热点用 `logger.Enabled(ctx, level)` 守卫或 `LogAttrs`。([pkg.go.dev/log/slog](https://pkg.go.dev/log/slog), [Go blog: slog](https://go.dev/blog/slog))
- **动态级别**：`slog.LevelVar` 可多 goroutine 安全读写；构造 `HandlerOptions{Level: levelVar}` 后运行期 `levelVar.Set(slog.LevelDebug)`。([pkg.go.dev/log/slog](https://pkg.go.dev/log/slog))
- **复用与桥接**：公共属性用 `logger.With(...)`（内置 handler 在 `With` 时格式化一次）；`slog.SetDefault(logger)` 会让标准库 `log.Printf`/`log.Fatal` 也走该 handler。([pkg.go.dev/log/slog](https://pkg.go.dev/log/slog), [Go blog: slog](https://go.dev/blog/slog))
- **敏感值类型**：实现 `LogValuer` 可控制类型输出，用于密码/token 包装成 `[REDACTED]`；官方示例即「redact secret information like passwords」。([pkg.go.dev/log/slog](https://pkg.go.dev/log/slog))

### 4.2 写路径：同步最小版 + 失败隔离

- **最小推荐（同步写）**：`slog.NewJSONHandler(safeWriter{lumberjack}, ...)`。调用点只落在低频关键事件（启动、用户错误、状态转换、写操作），一次写 < 1 KB，本地盘下由内置 handler 锁 + lumberjack 互斥锁串行写入。优点：实现最短；记录在调用返回前已交给内核（OS 页缓存），进程追尾/崩溃后更容易在文件里看到「出事前最后一条」；不引入待刷缓冲与退出 flush 丢失问题。
- **对比参考**：VS Code 的 `FileLogger` 用 100 ms `ThrottledDelayer` 缓冲后写，另有 file service 异步写入（日志目录初始化前的早期日志进入 `BufferLogger` 内存队列），避免阻塞调用方；Zed 的 `zlog::sink::submit` 则是在全局 `Mutex` 内直接写文件。两条路都有成熟先例。([VS Code fileLog.ts](https://github.com/microsoft/vscode/blob/main/src/vs/platform/log/common/fileLog.ts), [bufferLog.ts](https://github.com/microsoft/vscode/blob/main/src/vs/platform/log/common/bufferLog.ts), [Zed sink.rs](https://github.com/zed-industries/zed/blob/main/crates/zlog/src/sink.rs))
- **注意主线程**：MyGo 文档说明事件回调在主线程运行且「回调应尽快返回」。若某条日志会从主线程回调（如菜单点击后立刻记录连接失败）写出，极端慢盘/网络 home 下同步 `Write` 可能卡帧。第一版仍建议同步（日志极少且短）；若要求硬保证不卡 UI，再加**单写协程 + 有界队列**：`Write` 只复制字节入队，队满丢弃并原子计数，后台 `for range` 写 lumberjack，退出时 flush/close，诊断导出里展示 `dropped` 计数。不要为此引入第三方异步日志框架。([MyGo app.md：线程](https://github.com/egoist/mygo/blob/v1.0.0-beta.14/docs-zh/app.md))
- **写入失败不能影响主流程**：
  - OWASP 要求「日志系统失败不得阻止应用其他部分运行，也不得造成信息泄漏」，并建议测试无权限、无空间、日志模块运行时错误等场景。([OWASP](https://cheatsheetseries.owasp.org/cheatsheets/Logging_Cheat_Sheet.html))
  - 实现 `safeWriter`：`Write(p)` 调下层 `lumberjack.Write`；出错只做 `atomic.AddUint64(&writeFailures, 1)` 并返回 `len(p), nil`（驱动器不重试、不 panic、不递归记日志）；初始化目录/路径失败则返回 `slog.New(discardHandler{})` 或 `io.Discard` 的 logger，由调用方继续执行。slog 本身已吞掉错误，这层保证可控且可观测。
  - 不要在 `Error` 里拼接大对象；把单条 `detail` 截到 ≤ 1 KB、单条记录总量设上限，lumberjack 的超大写入（> MaxSize）会返回错误（5 MB 远大于限制，不会触发）。([lumberjack 源码](https://github.com/natefinch/lumberjack/blob/v2.2.1/lumberjack.go))
- **文件句柄**：正常只常驻 1 个当前日志文件句柄（lumberjack 首次 `Write` 才打开，轮转时先关后开）+ MyGo `crash.log` 一个 crash 输出 fd；不按 tab/仓库/会话开文件。lumberjack 轮转后的压缩/清理在其内部 goroutine 执行（`millRun` 忽略错误），不占主线程。([lumberjack 源码](https://github.com/natefinch/lumberjack/blob/v2.2.1/lumberjack.go))
- **并发锁**：内置 slog handler 已锁 `Write`，lumberjack `Write`/`Rotate`/`Close` 也各有 `mu sync.Mutex`；不再额外加全局日志锁。若未来写自定义 `Handler`，必须自行保证 `Enabled/Handle/WithAttrs/WithGroup` 并发安全（slog 文档要求）。([pkg.go.dev/log/slog](https://pkg.go.dev/log/slog), [lumberjack 源码](https://github.com/natefinch/lumberjack/blob/v2.2.1/lumberjack.go))
- **级别动态调整**：默认 `slog.LevelInfo`；启动时读环境变量 `ZHIMAREVIEW_LOG_LEVEL`（`debug|info|warn|error`，非法值回退 `info`）并 `levelVar.Set(...)`，不提供 `off`（OWASP：默认级别要足够，且不应让必要日志可被完全关闭）。排障时让用户带 `ZHIMAREVIEW_LOG_LEVEL=debug` 启动后导出日志，不要在 UI 高频开关或每 tab 设级别。([pkg.go.dev/log/slog](https://pkg.go.dev/log/slog), [OWASP](https://cheatsheetseries.owasp.org/cheatsheets/Logging_Cheat_Sheet.html))
- **滚动/保留的落值**：`MaxSize: 5`（MB）、`MaxBackups: 5`、`MaxAge: 14`（天）、`Compress: true`；`LocalTime` 保持默认 `false`（备份文件名 UTC；记录内 `time` 自带时区偏移）。总占用上界约 30 MB（压缩后更小）；`MaxBackups`/`MaxAge` 同时为 0 才不清理，这里两者都非 0。([lumberjack 文档](https://pkg.go.dev/gopkg.in/natefinch/lumberjack.v2))
- **与 MyGo 进程模型的配合**：`RequestSingleInstanceLock` 保证同一用户一次只有一个进程；这与 lumberjack「假定只有一个进程写输出文件」兼容。`Relaunch` 等退出/重启窗口期间旧进程锁仍持有至退出，避免两个进程同时写。([MyGo app.md：单一实例](https://github.com/egoist/mygo/blob/v1.0.0-beta.14/docs-zh/app.md), [lumberjack](https://pkg.go.dev/gopkg.in/natefinch/lumberjack.v2))

---

## 5. 隐私与安全

### 5.1 绝不记录（硬规则）

| 数据 | 原因/来源 |
|---|---|
| 连接模态输入的密码、SSH 私钥内容/口令、token、keyring 值 | OWASP 明确列出认证密码、token、会话标识、加密密钥与主秘密、URL userinfo 不得直接落日志；Microsoft .NET 数据脱敏指南：「个人数据、凭据、财务细节等敏感信息不应以明文写入日志」。仓库连接流程中 `password` 只应存在于内存与 SSH 握手；`errKind` 分类绝不携带密码。([OWASP](https://cheatsheetseries.owasp.org/cheatsheets/Logging_Cheat_Sheet.html), [Microsoft: Data redaction in .NET](https://learn.microsoft.com/en-us/dotnet/core/extensions/data-redaction)) |
| 完整环境变量、命令行参数、完整 `config.json`/`session.json`/known_hosts 内容 | 环境变量可能含凭据；配置/会话含用户目录与 `tabGroups` 规则；known_hosts 含主机名/密钥。OWASP 将敏感配置/连接串、高敏感分类数据列为排除项。([OWASP](https://cheatsheetseries.owasp.org/cheatsheets/Logging_Cheat_Sheet.html)) |
| 文件内容、diff 文本、commit message、搜索词/命中内容、图片二进制 | 用户数据/仓库私有内容，排查本工具故障不需要这些内容；Signal 支持文档以「debug log 不暴露消息内容」作为可分享前提。([Signal Support](https://support.signal.org/hc/en-us/articles/360007318591-Debug-Logs-and-Crash-Reports), [OWASP](https://cheatsheetseries.owasp.org/cheatsheets/Logging_Cheat_Sheet.html)) |
| 原始 git/ssh/SFTP stderr 全文、原始 `err.Error()` | 可能夹带本地路径、用户名、远端主机名、URL userinfo。OWASP 要求对日志数据做清洗以防注入并移除敏感数据，且明确点名 URL userinfo。([OWASP](https://cheatsheetseries.owasp.org/cheatsheets/Logging_Cheat_Sheet.html)) |

### 5.2 路径、主机名、仓库名怎么处理

OWASP 把「文件路径、内部网络名称/地址、非敏感个人数据」列为**有用但可能需要特殊处理**的数据（删除/打乱/假名化）。Apple 统一日志的做法可作为模板：默认对动态字符串/对象做隐私脱敏，敏感值显式 `.private`，需要跨消息关联时用进程内稳定的哈希掩码 `.hash`；同时 Apple 文档也说明「任何能访问日志或用户电脑的人都能看到内容」，所以先限制为静态字符串和数字。([OWASP](https://cheatsheetseries.owasp.org/cheatsheets/Logging_Cheat_Sheet.html), [Apple: Generating Log Messages](https://developer.apple.com/documentation/os/generating-log-messages-from-your-code), [OSLogPrivacy](https://developer.apple.com/documentation/os/oslogprivacy))

对 zhimareview 的落法：

- **默认日志只记假名，不记原值**：
  - `repo_id`：规范化根路径（本地绝对路径 / 远程 `host+port+远端路径`）的 `sha256` 前 8 位 hex。注意这是**假名化**不是匿名化（可被猜测路径的人穷举），但能阻止「日志里直接出现 `~/work/客户名`」这类意外泄漏。若需更强，启动时生成随机盐或直接随机 `repo_id`（仅当前运行内可关联）。
  - `host_id`：`host`（小写、去端口）+ 可选端口做 `sha256` 前 8 位 hex；**不记 SSH 用户名**、不记 `ssh://user@host` 原串、不记主机指纹原文（只记 `hostkey` 状态）。端口不算秘密可保留。
  - 连接错误里若库返回的文本可能带 `user@host`，先经 `redact.Error(err)` 处理：去掉 URL userinfo、把 `$HOME` 前缀替换为 `~`、移除 `authorization`/`password` 等片段的通用正则兜底，再 `Truncate(1024)`；更稳妥的是根本不落原始文本，只记分类码。分类码由 `fsx`/`internal/git` 的 typed/sentinel error 判定，在 `transport.go`、`remote.go` 等编排层写日志（内部包不依赖主包日志）。
  - 本地路径若为了排查必须保留少量信息，只记 `path_scope`（`home`/`vol`/`ssh`）与脱敏后的 `~` 相对路径；默认 JSON 里不出现用户主目录绝对路径。
- **防御纵深**：`HandlerOptions.ReplaceAttr` 可对最终属性做统一清洗（例如遇到已知敏感键名直接丢弃、`err_kind` 之外的自由文本 `detail` 再截断）；但主规则仍是「调用点不把秘密传进来」，不能只靠正则。
- **日志注入/格式**：用 JSONHandler（结构化转义）而非手拼文本；单条截断；这符合 OWASP 对 CRLF/分隔符注入的防护。([OWASP](https://cheatsheetseries.owasp.org/cheatsheets/Logging_Cheat_Sheet.html))

### 5.3 错误弹窗与日志关联、用户主动导出

- **弹窗诊断 ID**：`errInfo` 增 `diagID`（8 位 hex，`crypto/rand`，不承载用户信息）；生成时写 `ui.error`（含 `err_id` 与 `op_id`）。弹窗底部在现有「复制/关闭」基础上可加一行 `诊断 ID: 7f3a2c91`（或并入复制内容），让用户报障时只贴这一小段就能在日志里精确检索。这直接对应 OWASP 的 interaction identifier 与 W3C「关联 ID 只用于关联、随机、无 PII」原则。([OWASP](https://cheatsheetseries.owasp.org/cheatsheets/Logging_Cheat_Sheet.html), [W3C Trace Context](https://www.w3.org/TR/trace-context/))
- **复制诊断信息**：建议在错误弹窗增加「复制诊断信息」（或扩展现有复制内容）：包含应用/版本、Go/MyGo、OS/arch、时间、`err_id`、`run_id`、`op_id`、标题、脱敏摘要、日志目录路径；不内嵌整份日志，更不内嵌原始 `err.Error()` 之外的敏感信息。
- **导出诊断包**：新菜单项（如 `帮助 > 打开日志文件夹`、`帮助 > 导出诊断包…`）：
  - 「打开日志文件夹」只调用系统文件管理器打开 `PathLogs`（Zed 有 `reveal log in file manager`，Signal 支持文档直接给出日志目录路径作为兜底）。([Zed Troubleshooting](https://zed.dev/docs/troubleshooting), [Signal Support](https://support.signal.org/hc/en-us/articles/360007318591-Debug-Logs-and-Crash-Reports))
  - 「导出诊断包…」用保存对话框在当前时间命名 `zhimareview-diag-YYYYMMDD-HHMMSS.zip`，包含：`zhimareview.log` 当前文件 + 最近的轮转备份（或最近 1–2 个）、`crash.log`、一份 `summary.txt`（版本、OS/Go/MyGo、日志级别、导出时间、说明「已脱敏，提交前请检查」）。**不**自动包含 `config.json`、`session.json`、`recent`、known_hosts、任何密码。默认只生成本地文件，**不上传**；导出前给出摘要/可预览（至少告知包含哪些文件与脱敏承诺），用户确认后再写。
  - 参考先例：VS Code Issue Reporter 让用户选择收集哪些信息并在浏览器预览后才提交；Signal Debug Log 先 Review、可 Save、再 Submit；Zed 提供 `copy system specs into clipboard` 与 `open log`；Apple 把崩溃 `.ips` 报告汇总到 Console 供查看。([VS Code 1.20 release notes](https://code.visualstudio.com/updates/v1_20), [Signal Support](https://support.signal.org/hc/en-us/articles/360007318591-Debug-Logs-and-Crash-Reports), [Zed Troubleshooting](https://zed.dev/docs/troubleshooting), [Apple Console 报告](https://support.apple.com/guide/console/reports-cnsl664be99a/mac))
- **本地保护边界**：日志明文存用户目录，不做应用级加密；依赖 OS 用户隔离 + 文件权限（目标 `0600`、目录 `0700`）。OWASP 要求文件日志设严格权限、限制访问、并考虑保留期到期删除/处置。当前 MyGo `PathLogs` 目录 `0755`、`crash.log` `0644` 是已知偏差，若要更严见第 6 节覆盖方案。([OWASP](https://cheatsheetseries.owasp.org/cheatsheets/Logging_Cheat_Sheet.html), [paths.go](https://github.com/egoist/mygo/blob/v1.0.0-beta.14/paths.go), [crash.go](https://github.com/egoist/mygo/blob/v1.0.0-beta.14/crash.go))
- **日志级别与诊断的可关闭性**：默认 Info 足够定位常见问题；不要用「关日志」解决隐私问题；用户要求清空日志时可删除/截断日志目录（诊断包导出后）。OWASP 建议在发布文档中说明日志机制并做保留期/删除。([OWASP](https://cheatsheetseries.owasp.org/cheatsheets/Logging_Cheat_Sheet.html))

---

## 6. 崩溃与 panic 的落盘

### 6.1 Go 语义与标准库能力

- **未恢复 panic 会杀进程**：Go 语言规范：panic 沿当前 goroutine 的 defer 向上展开到顶层，随后程序终止并报告 panic 值；`recover` 只能由同一 goroutine 的 defer 函数直接调用，且只停止该 goroutine 的 panic 序列。因此后台 goroutine 的未处理 panic 也会结束整个 app，不能用别处的 recover 兜。([Go Spec: Handling panics](https://go.dev/ref/spec#Handling_panics))
- **`debug.SetCrashOutput`**（Go 1.23+，仓库 1.27）：配置**一个额外文件**，让未处理的 panic 和其他致命错误在 stderr 之外也写入该文件；再次调用会覆盖前一个，传 `nil` 关闭；内部 `dup` 文件描述符，调用方可立即关闭 `f`；若与崩溃并发覆盖，旧文件可能残留部分进行中的输出。`debug.SetTraceback` 控制栈详细度（同 `GOTRACEBACK`）。([pkg.go.dev/runtime/debug](https://pkg.go.dev/runtime/debug#SetCrashOutput))
- **为什么必须落盘**：打包后的 GUI 应用 stderr 无处可去——macOS 从访达打开的应用 stderr 是 `/dev/null`，Windows GUI 应用没有 stderr（MyGo 文档原文）。`go run`/`mygo dev`/测试下终端可见 stderr，所以 MyGo 在这些构建下不写崩溃日志。([MyGo docs-zh/app.md](https://github.com/egoist/mygo/blob/v1.0.0-beta.14/docs-zh/app.md), [crash.go](https://github.com/egoist/mygo/blob/v1.0.0-beta.14/crash.go))

### 6.2 MyGo 已内建的行为（先直接用）

MyGo `App.Run()` 在入口调用 `logCrashes()`：对打包构建打开 `<PathLogs>/crash.log`（`O_WRONLY|O_CREATE|O_APPEND`, `0644`），把文件交给 `debug.SetCrashOutput(f, debug.CrashOptions{})`；每次崩溃追加在之前之后；启动时若已有 `crash.log` 超过 1 MB（`1<<20`）则截断归零；`mygo dev`/`go run`/`go test` 构建跳过。文档说明崩溃报告包含各 goroutine 栈。([crash.go](https://github.com/egoist/mygo/blob/v1.0.0-beta.14/crash.go), [app.go](https://github.com/egoist/mygo/blob/v1.0.0-beta.14/app.go), [MyGo docs-zh/app.md](https://github.com/egoist/mygo/blob/v1.0.0-beta.14/docs-zh/app.md))

**结论**：第一版直接用 MyGo 自带 `crash.log`，零代码；它和普通日志都在 `PathLogs`，满足「打包后能落盘」。边界：

- 仅追加、超 1 MB **下次启动时**清空，不保留更早的多次崩溃轮转——如果想保留上一次崩溃，需在启动时（或导出时）另存，或在日志方案里自行管理 `crash.prev.log`。([crash.go](https://github.com/egoist/mygo/blob/v1.0.0-beta.14/crash.go))
- 文件权限 `0644`、目录 `0755`，比普通日志宽松；若需收紧或改变位置，在 `WhenReady` 调用 `debug.SetCrashOutput(f, ...)` 覆盖（文档明确指引），`f` 用 `0600` 打开、`O_APPEND`，`SetCrashOutput` 会 dup fd，随后可关闭 `f`。注意它会**覆盖** MyGo 已设置的 crash 文件（只有一个额外文件槽位）。([MyGo docs-zh/app.md](https://github.com/egoist/mygo/blob/v1.0.0-beta.14/docs-zh/app.md), [runtime/debug](https://pkg.go.dev/runtime/debug#SetCrashOutput))
- `log.Fatal(err)`（`main.go` 末尾处理 `App.Run` 返回错误）若已 `slog.SetDefault` 会走 slog handler 后 `os.Exit(1)`；崩溃输出仍由 runtime 另行写入。([pkg.go.dev/log/slog](https://pkg.go.dev/log/slog), [main.go](../../main.go))

### 6.3 避免 panic 时泄漏路径/密码

`SetCrashOutput` 输出的是运行时原始报告，**没有过滤/脱敏钩子**；panic 值会原样打印（例如 `panic(err)` 的 `err.Error()` 全文），栈帧含构建时源文件路径/函数/参数槽。防护只能在源头：

1. **panic 值/错误文本永不包含密码、token、私钥、完整 URL userinfo**；连接/认证路径用分类错误（`err_kind`），不把原始 SSH 握手细节 panic 出去；不要把用户路径/文件名拼进 `panic("failed: "+path)`。
2. 业务代码不要随意 `panic` 用户输入；`recover` 只用于明确的 goroutine 边界且必须记录并上报（不能静默吞）。Go 规范说明 `recover` 只能停同 goroutine 的 panic，不能当全局兜底。([Go Spec](https://go.dev/ref/spec#Handling_panics))
3. 构建时可加 `-trimpath` 去掉本机构建目录出现在栈里的可能性（Go 工具链选项；本机路径通常只暴露构建者目录，不暴露用户路径，但 `-trimpath` 更干净）。
4. 崩溃文件与普通日志一样**默认不自动上传**；诊断包导出前提示用户检查，crash 文件可选包含（MyGo 的 `crash.log` 含 goroutine 栈与 panic 消息）。
5. 不要指望 `SetCrashOutput` 捕获所有异常：只处理「未处理 panic 和其他致命错误」；正常 `os.Exit`/`App.Exit` 不是崩溃。([runtime/debug](https://pkg.go.dev/runtime/debug#SetCrashOutput))

---

## 7. Go 生态选型与对本仓库的最小方案

### 7.1 选型对比

| 方案 | 依赖/状态 | 优点 | 代价/风险 | 结论 |
|---|---|---|---|---|
| 标准库 `log/slog` + `lumberjack.v2` | `gopkg.in/natefinch/lumberjack.v2` v2.2.1（MIT，2023-02 发布，pkg.go.dev 显示 1 万+ 模块引用，导入 12 包） | 标准结构化 JSON、级别/动态级别/With 全是 stdlib；lumberjack 提供成熟的大小轮转、MaxBackups/MaxAge/gzip、`io.WriteCloser`，直接接 `NewJSONHandler`；内部互斥锁 + 单进程假设符合本仓库 | 多一个直接依赖；版本较老但功能稳定；只支持单进程写（已有单实例锁）、不按天轮转；写错误需自包一层统计 | **推荐（最小）**。([slog](https://pkg.go.dev/log/slog), [lumberjack](https://pkg.go.dev/gopkg.in/natefinch/lumberjack.v2)) |
| 标准库 `slog` + 自写轮转 `io.Writer` | 零新增依赖 | 完全可控 | 要自己正确处理先关文件再改名（Windows 打开句柄不能直接改名）、时间戳命名、备份/天数清理、gzip 异步、并发写锁、写失败恢复；测试面积不小，轮转 bug 会丢日志或撑爆磁盘 | 第一版不值得；除非维护者明确不想加依赖。([lumberjack 源码](https://github.com/natefinch/lumberjack/blob/v2.2.1/lumberjack.go)) |
| `zap` / `zerolog` 等第三方结构化日志 | 额外依赖/适配器；slog 的第三方 handler 生态存在但非必要 | 极致性能、成熟轮转生态 | 本工具日志量极低（只记关键事件），性能不是瓶颈；多一套 API/依赖/配置 | 不选。Go 官方 blog 也说 `slog` 是统一前后端，可共享 handler；本项目 Go 1.27 已内置。([Go blog: slog](https://go.dev/blog/slog)) |

### 7.2 最小实施方案（建议照此拆）

#### A. 新增 `internal/applog`（或根包 `applog.go`）

1. `Init(dir string) (closeFn func(), err error)`：
   - `os.MkdirAll(dir, 0o755)`（若目录不存在）；`zhimareview.log` 交给 lumberjack：`MaxSize 5, MaxBackups 5, MaxAge 14, Compress true`。([lumberjack](https://pkg.go.dev/gopkg.in/natefinch/lumberjack.v2))
   - `safeWriter` 包住 lumberjack：`Write` 失败只原子计数并返回 `len(p), nil`；初始化失败则返回 discard logger，不阻塞开窗（OWASP：日志失败不得阻止应用运行）。([OWASP](https://cheatsheetseries.owasp.org/cheatsheets/Logging_Cheat_Sheet.html))
   - `levelVar := new(slog.LevelVar)`，默认 `Info`；环境变量 `ZHIMAREVIEW_LOG_LEVEL` 仅接受 `debug/info/warn/error`，非法回退；`HandlerOptions{Level: levelVar}`。
   - `runID := randomHex(4)`（8 hex，`crypto/rand`）；`logger := slog.New(slog.NewJSONHandler(w, opts)).With("run_id", runID)`；`slog.SetDefault(logger)`，返回 `closeFn` 关闭 lumberjack（可选）。([slog](https://pkg.go.dev/log/slog))
2. `main`/`openAppWindow` 启动处（`App.WhenReady` 回调开头、`openAppWindow()` 之前）：
   - `dir, err := mygo.App.Path(mygo.PathLogs)`；成功则 `applog.Init(dir)`，失败则 discard；这保证后续 `openAppWindow`、SSH 恢复、弹窗路径都能用 `slog.Default()`。([MyGo docs-zh/app.md](https://github.com/egoist/mygo/blob/v1.0.0-beta.14/docs-zh/app.md), [paths.go](https://github.com/egoist/mygo/blob/v1.0.0-beta.14/paths.go))
   - 记 `app_start`（Info）：`App.Name()`、`App.Version()`、`debug.ReadBuildInfo()` 的 `GoVersion`/`Main.Version`/`vcs.revision`（若可用）、`runtime.GOOS/GOARCH`、`os.Getpid()`、日志级别；不记 env/args。([runtime/debug](https://pkg.go.dev/runtime/debug#BuildInfo), [MyGo app.md](https://github.com/egoist/mygo/blob/v1.0.0-beta.14/docs-zh/app.md))
   - 测试/headless：`mygo.App.SetPath(mygo.PathLogs, t.TempDir())` 或在测试助手用 discard logger，避免污染真实日志目录（MyGo 自己测试也这样覆盖）。([MyGo paths_test / app.md](https://github.com/egoist/mygo/blob/v1.0.0-beta.14/docs-zh/app.md))
3. 崩溃：先用 MyGo 内建 `crash.log`；只在需要 `0600`/保留上次崩溃时，在 `WhenReady` 用 `debug.SetCrashOutput` 覆盖为 `<PathLogs>/crash.log`（`O_APPEND|O_CREATE|O_WRONLY`, `0600`）。([crash.go](https://github.com/egoist/mygo/blob/v1.0.0-beta.14/crash.go), [runtime/debug](https://pkg.go.dev/runtime/debug#SetCrashOutput))

#### B. 关键落点清单（在归属源记录，不重复记）

| 归属文件/函数 | 事件 | 级别 | 必带脱敏属性 | 备注 |
|---|---|---|---|---|
| `app.go` / `WhenReady` 初始化 | `app_start` | Info | 版本、runtime、run_id、pid、log_level | 只此一次 |
| `errdialog.go` `setErr` / `recordErr` | `ui.error` | Error | `err_id`、`err_kind`、标题分类、`op_id`（若有） | 生成诊断 ID；**不要**在 `errDialog` 渲染里记 |
| `transport.go` `dialAndEnter` / `retryRemoteConnect` / `restoreFailModal` / `applyRemoteRoot` | `remote.connect.ok/fail`、`remote.restore.fail`、`remote.hostkey.*` | Info/Error/Warn | `host_id`、port、`auth` 方式、`duration_ms`、`err_kind` | 失败边界统一生成 `errInfo` 与 `err_id`；不落密码/指纹 |
| `connectdialog.go` | 仅记录用户确认/取消主机密钥事件（若需） | Info | `host_id`、`hostkey_choice` | 不记表单内容 |
| `remote.go` fetch/pull/fetch-all | `fetch_all.start/done`、`fetch.fail`、`pull.fail` | Info/Error | `op_id`、仓库数、成功/失败数、`err_kind`、耗时 | 进度回调不是日志点；每仓库最终失败一条 |
| `diffview.go` / 写操作路径（staging/discard/revert） | `write.fail` / `write.done`（可选 `write.retry`） | Error/Info/Warn | `op_id`、操作类别、`repo_id`、file_count、`attempt`、`err_kind` | `index.lock` 退避重试只在发生重试/最终失败时记 |
| `watch.go` `startPoll` / `pollRefresh` / `stopWatch` | `poll.start`、`poll.stop`、`poll.fail`、`poll.recover` | Info/Info/Warn/Info | `err_kind`、`attempt`、失败持续轮数 | 15s 成功轮询不记；用 3.3 的状态转换 |
| `scan.go`（`CollectChangesChecked` 失败仓库） | `scan.repo_fail` / `scan.repo_recover` | Warn/Info | `repo_id`、`err_kind` | 仅在进入/离开失败态记 |
| `app.go` `SaveSession`/`SaveConfig`/`SaveRecent` 失败处 | `store.save_fail` | Warn | 文件类别、`err_kind` | 成功不记；不记路径/内容 |
| `history.go` / `search.go` / `fileview.go` 加载失败 | `history.load_fail`、`search.fail`、`file.load_fail` | Warn/Error | `repo_id`、`err_kind`、首次加载 vs 重读 | 预期取消不记 Error |
| `internal/fsx`、`internal/git` | 不直接写日志 | — | 返回 typed/分类 error（认证、主机密钥、连接、非零退出、锁冲突、不存在…） | 编排层已有 `op_id`/`err_id`，只在那里落盘，避免双记 |

#### C. 配置与运维参数

| 项 | 值 |
|---|---|
| 位置 | `mygo.App.Path(mygo.PathLogs)`（见 1.3） |
| 文件 | `zhimareview.log` + `zhimareview-<时间>.log[.gz]`；`crash.log` 由 MyGo 管理 |
| 格式 | JSON Lines，`slog.NewJSONHandler`；字段见 2.2 |
| 默认级别 | `Info`；`ZHIMAREVIEW_LOG_LEVEL=debug` 临时开 Debug |
| 滚动/保留 | `MaxSize 5 MB` / `MaxBackups 5` / `MaxAge 14 天` / `Compress true`；单条 detail ≤ 1 KB |
| 去重 | 轮询/扫描用状态转换 + 冷却（约 5 分钟/20 轮）；写重试按操作；不逐帧/逐轮 |
| 崩溃 | 先用 MyGo `crash.log`（打包构建）；需要 `0600`/轮转时 `WhenReady` 覆盖 `SetCrashOutput` |
| 用户入口 | 弹窗 `err_id` + 复制诊断信息；`帮助 > 打开日志文件夹`、`帮助 > 导出诊断包…`（zip：当前日志 + 最近备份 + crash.log + summary；不含 config/session/known_hosts） |
| 失败隔离 | `safeWriter` 计数并返回 `len(p), nil`；Init 失败用 discard logger；不因日志失败阻塞开窗 |

#### D. 验收/测试建议

- writer 注入失败（只读目录/满盘模拟）时：写日志不 panic、不阻塞调用链、失败计数递增、业务错误弹窗照常出现（对应 OWASP 的日志失败测试项）。([OWASP](https://cheatsheetseries.owasp.org/cheatsheets/Logging_Cheat_Sheet.html))
- JSONL 每行可被 `json.Unmarshal` 解析；`-race` 下多 goroutine 并发写无数据竞争（利用 slog 内置锁 + lumberjack 锁）。
- 轮转测试（可通过可注入 writer/小尺寸参数）；`LevelVar` 动态切换；`ZHIMAREVIEW_LOG_LEVEL` 非法值回退；诊断 ID 与弹窗/复制内容一致；错误弹窗重绘不重复写 `ui.error`；轮询连续失败只产生「首次 + 冷却 + 恢复」三条而非每 15s 一条。
- 脱敏测试：含 `$HOME` 路径、`ssh://user:pass@host/path` 形态的错误文本不会原样出现在日志或诊断包；`config.json`/`session.json`/known_hosts 不出现在 zip 清单。

---

## 8. 来源清单（均已实际打开核验）

**平台/规范/隐私**

- Apple File System Programming Guide — File System Basics: <https://developer.apple.com/library/archive/documentation/FileManagement/Conceptual/FileSystemProgrammingGuide/FileSystemOverview/FileSystemOverview.html>
- Apple File System Programming Guide — macOS Library Directory Details: <https://developer.apple.com/library/archive/documentation/FileManagement/Conceptual/FileSystemProgrammingGuide/MacOSXDirectories/MacOSXDirectories.html>
- Apple — Generating Log Messages from Your Code: <https://developer.apple.com/documentation/os/generating-log-messages-from-your-code>（正文经官方 JSON 接口读取）
- Apple — OSLogPrivacy: <https://developer.apple.com/documentation/os/oslogprivacy>（正文经官方 JSON 接口读取）
- Apple Support — 在 Mac 上的「控制台」中查看报告（.ips 崩溃报告等）: <https://support.apple.com/guide/console/reports-cnsl664be99a/mac>
- Microsoft — KNOWNFOLDERID（LocalAppData/RoamingAppData 路径）: <https://learn.microsoft.com/en-us/windows/win32/shell/knownfolderid>
- Microsoft — Store and retrieve settings and other app data: <https://learn.microsoft.com/en-us/windows/apps/develop/data/store-and-retrieve-app-data>
- Microsoft — Data redaction in .NET: <https://learn.microsoft.com/en-us/dotnet/core/extensions/data-redaction>
- freedesktop — XDG Base Directory Specification v0.8: <https://specifications.freedesktop.org/basedir-spec/latest/>
- OWASP Cheat Sheet Series — Logging Cheat Sheet: <https://cheatsheetseries.owasp.org/cheatsheets/Logging_Cheat_Sheet.html>
- W3C — Trace Context Recommendation (2021-11-23): <https://www.w3.org/TR/trace-context/>
- OpenTelemetry — Logs Data Model: <https://opentelemetry.io/docs/specs/otel/logs/data-model/>

**桌面应用一手源码/文档**

- VS Code 1.20 release notes（Extension logging、Open Logs Folder、Set Log Level、Issue Reporter）: <https://code.visualstudio.com/updates/v1_20>
- VS Code — environmentService.ts（logsHome）: <https://github.com/microsoft/vscode/blob/main/src/vs/platform/environment/common/environmentService.ts>
- VS Code — userDataPath.ts（各平台 userData 路径）: <https://github.com/microsoft/vscode/blob/main/src/vs/platform/environment/node/userDataPath.ts>
- VS Code — log.ts（LogLevel、1 秒同错去重、flush 接口）: <https://github.com/microsoft/vscode/blob/main/src/vs/platform/log/common/log.ts>
- VS Code — fileLog.ts（5 MB、5 备份、100 ms 缓冲）: <https://github.com/microsoft/vscode/blob/main/src/vs/platform/log/common/fileLog.ts>
- VS Code — bufferLog.ts（初始化前缓冲）: <https://github.com/microsoft/vscode/blob/main/src/vs/platform/log/common/bufferLog.ts>
- VS Code — spdlogLog.ts（6 × 5 MB 轮转）: <https://github.com/microsoft/vscode/blob/main/src/vs/platform/log/node/spdlogLog.ts>
- Zed — Troubleshooting（日志路径、open log、system specs）: <https://zed.dev/docs/troubleshooting>
- Zed — Debugging Crashes（minidump 与 metadata json）: <https://zed.dev/docs/development/debugging-crashes>
- Zed — crates/zlog/src/sink.rs（1 MB 轮转、同步互斥写）: <https://github.com/zed-industries/zed/blob/main/crates/zlog/src/sink.rs>
- Zed — crates/zlog/README.md（ZED_LOG 过滤）: <https://github.com/zed-industries/zed/blob/main/crates/zlog/README.md>
- GitHub Desktop — docs/installation.md（日志位置、按天文件名）: <https://github.com/desktop/desktop/blob/development/docs/installation.md>
- Signal Support — Debug Logs and Crash Reports: <https://support.signal.org/hc/en-us/articles/360007318591-Debug-Logs-and-Crash-Reports>（正文经官方 Help Center API 读取）

**Go / MyGo / 轮转库**

- Go 标准库 log/slog 文档: <https://pkg.go.dev/log/slog>
- Go Blog — Structured Logging with slog: <https://go.dev/blog/slog>
- Go 标准库 runtime/debug（SetCrashOutput、BuildInfo、SetTraceback）: <https://pkg.go.dev/runtime/debug>
- Go Language Specification — Handling panics: <https://go.dev/ref/spec#Handling_panics>
- MyGo v1.0.0-beta.14 — pkg.go.dev（PathLogs 等）: <https://pkg.go.dev/github.com/egoist/mygo@v1.0.0-beta.14#PathLogs>
- MyGo v1.0.0-beta.14 — paths.go: <https://github.com/egoist/mygo/blob/v1.0.0-beta.14/paths.go>
- MyGo v1.0.0-beta.14 — app.go（App.Run 调 logCrashes）: <https://github.com/egoist/mygo/blob/v1.0.0-beta.14/app.go>
- MyGo v1.0.0-beta.14 — crash.go（crash.log、1 MB、0644）: <https://github.com/egoist/mygo/blob/v1.0.0-beta.14/crash.go>
- MyGo v1.0.0-beta.14 — docs-zh/app.md（目录、崩溃、线程、单一实例）: <https://github.com/egoist/mygo/blob/v1.0.0-beta.14/docs-zh/app.md>
- lumberjack v2.2.1 — pkg.go.dev: <https://pkg.go.dev/gopkg.in/natefinch/lumberjack.v2>
- lumberjack v2.2.1 — 源码: <https://github.com/natefinch/lumberjack/blob/v2.2.1/lumberjack.go>

**本仓库（只读核对，未修改）**

- 固定依赖版本：[go.mod](../../go.mod)、[mygo.json](../../mygo.json)
- 现有错误弹窗与复制：[errdialog.go](../../errdialog.go)
- 单实例锁与启动：[main.go](../../main.go)、[app.go](../../app.go)（`userDataDir` 使用 `PathUserData`，日志应改用 `PathLogs`）
- 远程连接/恢复/轮询/写操作调用链：[transport.go](../../transport.go)、[remote.go](../../remote.go)、[watch.go](../../watch.go)、[scan.go](../../scan.go)、[diffview.go](../../diffview.go)
