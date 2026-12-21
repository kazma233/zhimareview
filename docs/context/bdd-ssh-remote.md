# BDD：SSH 远程支持（fsx 传输第二实现与远程 git）

连接 SSH 主机，经 SFTP 浏览远程目录树并查看远程文件（第一片）；远程 git
（发现/状态/diff/历史/搜索）、远程写操作与轮询刷新已接入（切片 3/4）。
第一片（选择器 + fsx 抽象）见 [bdd-dirpicker.md](bdd-dirpicker.md)。

## 范围与边界

- 做：连接管理（host/user/密码表单）、默认密钥与密码认证、未知主机指纹确认、
  远程目录浏览、远程文件只读查看、远程根的会话/最近列表持久化（`ssh://user@host[:port]/path` 编码）。
- 切片 3/4 追加（2026-12-18）：远程 git 全面接入（仓库发现/status/diff/历史/
  搜索按 ssh:// 前缀路由远程 exec）、远程写操作（暂存/撤销/整文件还原/git
  checkout，index.lock 退避随写互斥生效）、轮询刷新（15s，无文件监听）。
- 不做（显式边界，后续切片）：ssh-agent 认证
  （Windows 管道需额外依赖）、加密私钥的口令输入（明确报错）、远程 Markdown
  内引用的图片（按本地路径加载必然失败）、Windows 远程主机——远程仅支持
  POSIX 路径（决策 2026-12-18）：盘符路径（`C:/…`）的 ssh:// 规格在
  ParseRoot 明确报错（最近列表/会话恢复/选择器确认都落到显式错误），
  远程 git 层的 find/env 命令串也只在 POSIX shell 下成立。
- 远程搜索可取消（2026-12-18 完成此前待办）：`SSH.Output` 加 ctx，
  取消时关闭 session channel——客户端立即放弃等待，真实 sshd 会随之
  终止远端子进程（尽力而为语义：夹具只验证客户端侧立即返回）；本地
  搜索的取消语义经 `RunContext`/`runRemote` 延伸到远程。
- 新增直接依赖：`github.com/pkg/sftp`（SFTP 客户端事实标准）；`golang.org/x/crypto`
  由间接转直接。

## 交互契约

- 入口页新增「连接远程…」：模态单个目标框（`user@host`，兼容 `ssh ` 前缀与
  `ssh://` 写法及 `:端口`），密码可空（空则用 `~/.ssh` 默认密钥
  id_ed25519/id_ecdsa/id_rsa 逐个尝试）。
- 主机密钥：`known_hosts` 已有的主机自动校验；未知主机首次连接失败并显示 SHA256 指纹，
  模态内勾选「信任并连接」后重连成功——信任仅本次连接生效，不写 `known_hosts`。
  记录不符（服务器重装/换机导致的密钥轮换）走二次确认：模态正文固定五行——
  错误提示（危险色短句）、标签「known_hosts 记录」、「旧：指纹」、「新：指纹」、
  勾选「我已确认主机身份，更新 known_hosts 记录并连接」；确认后以该密钥重连并
  更新记录文件（用户显式授权，绝不静默跳过校验）。
- 连接成功 → 打开远程目录选择器（起始位置 = 远程主目录），选择器全部既有交互不变
  （进入/上级/顶层根列表=`/`/跳转/错误口径）。
- 选定远程目录 → 进入工作态：标题与最近列表为 `ssh://` 编码根；文件查看可用，
  工作区左栏切到文件列表视图时远程文件树经 SFTP 按需加载（默认 diff 视图不读目录）；
  git 经 ssh:// 前缀路由远程 exec，改动树/项目卡/历史与本地同语义（切片 3）。
- 最近列表/会话里的远程根：显示与本地同款的目录行（路径为主体，行尾
  `[ssh://user@host:port]` 徽标，默认端口省略）；点击/恢复时重新建连。
- 重连失败：回选择态并自动打开连接模态（目标预填、错误行内显示），输入密码
  连接成功后直接进入目标根，不绕浏览；模态里改过目标则回落浏览流程
  （2026-12-17 修订，替代初版错误弹窗死端）。
- 重启恢复的远程根建连失败（含根规格无法解析）：先弹「无法恢复远程工作区」
  提醒模态交代原因，[重连] 转上述连接模态（目标预填续接），[取消]/Esc/点背景
  关闭该 tab——恢复失败的 tab 留着只会重复失败（2026-12-20 修订）。
- 远程下不启动文件监听（本地 watch 语义不适用），刷新走 15s 轮询；
  git 扫描照常——远程发现/采集经 ssh:// 路由（切片 4）。

## 场景

### Feature: SSH 连接（fsx.SSH，经进程内 SSH+SFTP 服务器验证）

#### Scenario: 密码认证成功连接
```gherkin
Given 进程内 SSH 服务器接受密码 pw
When Dial(remote, password=pw)
Then 连接成功，ReadDir/Home/ReadFile 可用
```

#### Scenario: 默认密钥认证
```gherkin
Given 服务器接受密钥认证，客户端默认密钥目录含对应私钥
When Dial(remote, password="") 且 SSH_HOME 指向夹具目录
Then 连接成功
```

#### Scenario: 认证失败在错误中可见
```gherkin
Given 服务器要求密码 pw，客户端给了错误密码且无可用密钥
When Dial
Then 返回错误，错误信息含认证失败原因
```

#### Scenario: 主机不可达
```gherkin
Given 目标端口无监听
When Dial
Then 返回连接错误
```

#### Scenario: 未知主机显示指纹，信任后可连
```gherkin
Given known_hosts 为空
When Dial(remote, trust=false)
Then 返回 UnknownHostError，Fingerprint 是服务器公钥的 SHA256
When Dial(remote, trust=true)
Then 连接成功
```

#### Scenario: known_hosts 已登记的主机自动通过
```gherkin
Given known_hosts 文件含服务器公钥行
When Dial(remote, trust=false)
Then 连接成功（不显示确认）
```

#### Scenario: 记录不符二次确认后更新并连接
```gherkin
Given known_hosts 里是另一把公钥（服务器重装过）
When Dial(remote, trust=false)
Then 返回 HostKeyMismatchError，携带旧记录指纹与本次出示指纹及新公钥本体
When 模态并列展示新旧指纹，用户勾选更新并连接
Then Dial 以信任态重连成功，known_hosts 该主机记录替换为新公钥
```

#### Scenario: SFTP 目录语义与本地实现一致
```gherkin
Given 服务器根目录下有子目录与文件
When ReadDir
Then Entry 带 Name/IsDir/Symlink，与 Local 语义一致（过滤排序归调用方）
And ReadFile 返回字节内容
```

### Feature: 应用内连接与远程工作区

#### Scenario: 连接远程入口
```gherkin
Given 入口选择态
When 点击「连接远程…」并在目标框输入 root@example.com，连接成功
Then 连接模态关闭，打开远程目录选择器，起始位置为远程主目录
```

#### Scenario: 连接失败留在连接模态
```gherkin
Given 连接模态已打开
When 输入不可达主机并点连接
Then 模态保持打开，错误显示在模态内
```

#### Scenario: 选定远程根进入工作区
```gherkin
Given 已连接远程，选择器在远程目录 /srv/proj
When 点击「选择此目录」并切换左栏到文件列表视图
Then 工作态，根编码为 ssh://user@host/srv/proj，标题显示远程路径
And 左栏文件列表视图列出远程条目，点开远程文本文件显示内容（默认 diff 视图不发起目录读取）
```

#### Scenario: 远程 git 状态与历史（切片 3）
```gherkin
Given 远程根 /srv/proj 内有 git 仓库（经 ssh:// 前缀路由远程 exec）
When 扫描落地
Then 改动树/项目卡列出远程仓库与其改动（一条 find 发现，porcelain 解析同本地）
And 提交历史、文件 diff（含远程对象与工作区文件读取）可用
```

#### Scenario: 远程搜索（切片 3）
```gherkin
Given 远程根 /srv/proj 内有 git 仓库
When SearchNames/SearchContents（经 ssh:// 前缀路由远程 exec）
Then 命中与本地同一解析口径（ls-files/grep 的 porcelain 输出一致，含未跟踪文件）
```

#### Scenario: 远程搜索取消
```gherkin
Given 远程内容搜索在途
When 用户改写查询（搜索的 ctx 取消）
Then 客户端立即放弃等待（Output 关闭 session channel），不等旧 exec 跑完
And 旧结果被世代守卫丢弃，新查询照常启动；连接与 SFTP 不受影响
```

#### Scenario: 远程写操作（切片 4）
```gherkin
Given 远程仓库有未暂存改动
When 暂存/撤销暂存/还原此块/整文件还原
Then 写命令经写互斥与 index.lock 退避在远程执行，落盘经 SFTP
```

#### Scenario: 轮询刷新（切片 4）
```gherkin
Given 工作区在远程根，watch 不启动
When 每 15 秒一轮 pollRefresh
Then 打开的 diff/文件重读、仓库改动重采集（内容没变不动）；文件列表视图激活时另有已加载目录重读，隐藏时跳过并在切回文件视图时刷新
```

#### Scenario: 远程 diff 读取失败不落成空旧侧
```gherkin
Given 远程工作区打开了某个改动文件的 diff
When 重读时旧侧 git 对象读取执行失败（SSH exec 被拒/连接错误）
Then 保留上一版正确的 diff，不显示成整文件新增，等下一轮重读恢复
And 首次打开时读取失败则退出加载态并明确报错
And 远程 exec 按连接限流，并发轮询不把 sshd MaxSessions 顶满
```

#### Scenario: 最近列表与会话恢复远程根
```gherkin
Given 曾选定远程根
Then 最近列表与 session.json 记录 ssh:// 编码根
When 重启后点击该最近行
Then 重新建连并进入工作区；建连失败时自动打开连接模态（目标预填）重试，留在选择态
```

#### Scenario: 重启恢复失败先交代原因再重连
```gherkin
Given session.json 有远程根 tab，重启后自动拨号
When 建连失败（或根规格无法解析）
Then tab 回选择态，弹「无法恢复远程工作区」提醒模态显示原因
When 点击 [重连]
Then 打开连接模态（目标预填、pendingRoot 续接），连接成功直达目标根
When 点击 [取消]（或 Esc/点背景）
Then 关闭该 tab（关最后一个回选择态）
```

#### Scenario: 本地行为零变化
```gherkin
Given 本地根（无 ssh:// 前缀）
When 选择/进入/浏览
Then 行为与本轮实现前一致（spec 解析对纯路径原样透传）
```

## 场景 → 测试映射

| 场景 | 测试 |
|---|---|
| 密码认证成功连接 | `TestSSHPasswordAuth` |
| 默认密钥认证 | `TestSSHKeyAuth` / `TestSSHKeyAuthTriesDefaultKeys` |
| 认证失败 | `TestSSHAuthFailure` |
| 主机不可达 | `TestSSHUnreachable` |
| 未知主机指纹与信任 | `TestSSHUnknownHostFingerprint`（信任重连同场景覆盖） |
| known_hosts 自动通过 | `TestSSHKnownHostsPass` |
| 建连超时盖住握手 | `TestSSHHandshakeTimeout` |
| 记录不符二次确认更新 | `TestSSHHostKeyMismatchFingerprints` / `TestUpdateKnownHosts` / `TestUpdateKnownHostsCommaAlias` / `TestConnectRemoteMismatchConfirm` / `TestE2EHostKeyMismatchFlow` |
| SFTP 目录语义 | `TestSSHPasswordAuth`（含 ReadDir 语义与 ReadFile 字节） |
| 连接远程入口 | `TestConnectRemoteOpensPicker` |
| 连接目标解析 | `TestParseSshTarget` |
| 连接失败留模态 | `TestConnectRemoteFailureStaysOpen` |
| 选定远程根进工作区 | `TestRemoteRootEnterWorkMode` |
| 远程 git 退化（无注册连接按无仓库呈现） | `TestRemoteWorkModeGitEmpty` |
| 远程 git 状态/历史 | `TestRemoteRunStatus` / WSL E2E `TestE2ERemoteGit*` |
| 远程搜索 | `TestRemoteRunSearch` |
| 远程搜索取消（ctx 中断在途 exec） | `TestRemoteSearchCancel` / 传输层 `TestSSHOutputCancel` |
| 远程 exec 超时兜底不回归 | `TestSSHOutputTimeout` |
| 远程写操作 | `TestRemoteRunWrite` / `TestRemoteRestoreWrite` / `TestRemoteRunUnstage` |
| index.lock 退避随写互斥生效 | `TestWriteGitLockBackoff` |
| 轮询刷新 | `TestRemotePollRefresh`（含「内容没变不动」的缓存同一性断言） |
| 远程 diff 读取失败不落成空旧侧 | `TestRemoteReloadDiffKeepsSidesOnOldSideFailure` / `TestRemoteOpenDiffReadFailureShowsError` / `TestRemoteLoadSidesStagedFailure` / `TestLoadSidesUntrackedReadFailure` / `TestRemoteShowObjectReportsExecFailure` / `TestSSHExitStatusClassification` |
| 远程 exec 并发限流 | `TestSSHOutputLimitsConcurrentSessions` |
| 关 tab 时建连在途 | `TestDialResultOnClosedWorkspaceDiscarded` |
| 取消后迟到成功作废 | `TestFinishConnectStaleGenDiscardsConn` |
| 模态里改过目标回落浏览 | `TestConnectRemoteChangedTargetFallsBackToBrowse` |
| 重连路径主机密钥口径与首连一致 | `TestRetryRemoteConnectKeyErrorsShowConfirmUI` |
| Windows 盘符远程明确报错 | `TestUnsupportedRemoteDrivePath` |
| 最近列表与会话恢复远程根 | `TestRemoteRootRecentAndReconnect` |
| 重启恢复失败提醒模态与重连 | `TestRestoreRemoteFailModalAndRetry` |
| 恢复失败取消关 tab | `TestRestoreRemoteFailCancelClosesTab` |
| 连接模态打开目标为空 | `TestConnectOpensEmpty` |
| 本地零变化 | 既有全部本地用例（回归网）+ spec 解析透传 `TestParseRootSpec` |
