# BDD：SSH 远程支持（fsx 传输第二实现与远程 git）

连接 SSH 主机，经 SFTP 浏览远程目录树并查看远程文件（第一片）；远程 git
（发现/状态/diff/历史/搜索）、远程写操作与轮询刷新已接入（切片 3/4）。
第一片（选择器 + fsx 抽象）见 [bdd-dirpicker.md](bdd-dirpicker.md)。

## 范围与边界

- 做：连接管理（host/user/密码表单）、默认密钥与密码认证、未知主机指纹确认、
  远程目录浏览、远程文件只读查看、远程根的会话/最近列表持久化（`ssh://user@host[:port]/path` 编码）；
  服务器档案（非秘密连接配置：`user@host:port` + 认证方式 `keys`/`password`）
  持久化到 `ssh_servers.json`，入口页「连接远程…」变为已保存服务器列表，密钥
  服务器一键自动建连直达目录选择器，密码服务器每次连接重新输入密码（密码永不
  保存、不缓存跨操作），未知主机确认可显式写入 `known_hosts` 使同一服务器只
  确认一次（2026-12-22 修订）。
- 切片 3/4 追加（2026-12-18）：远程 git 全面接入（仓库发现/status/diff/历史/
  搜索按 ssh:// 前缀路由远程 exec）、远程写操作（暂存/撤销/整文件还原/git
  checkout，index.lock 退避随写互斥生效）、轮询刷新（15s，无文件监听）。
- 不做（显式边界，后续切片）：ssh-agent 认证
  （Windows 管道需额外依赖）、加密私钥的口令输入（明确报错）、自定义私钥
  路径（只用 `~/.ssh` 默认密钥）、远程 Markdown
  内引用的图片（按本地路径加载必然失败）、Windows 远程主机——远程仅支持
  POSIX 路径（决策 2026-12-18）：盘符路径（`C:/…`）的 ssh:// 规格在
  ParseRoot 明确报错（最近列表/会话恢复/选择器确认都落到显式错误），
  远程 git 层的 find/env 命令串也只在 POSIX shell 下成立。
- 密码边界（2026-12-22 再次确认）：密码不写入 `ssh_servers.json`、
  `session.json`、`recent.json`、`config.json`、日志或诊断包，也不做钥匙串
  或跨操作内存缓存；密码只存在于连接模态到本次建连调用之间。
- 远程搜索可取消（2026-12-18 完成此前待办）：`SSH.Output` 加 ctx，
  取消时关闭 session channel——客户端立即放弃等待，真实 sshd 会随之
  终止远端子进程（尽力而为语义：夹具只验证客户端侧立即返回）；本地
  搜索的取消语义经 `RunContext`/`runRemote` 延伸到远程。
- 新增直接依赖：`github.com/pkg/sftp`（SFTP 客户端事实标准）；`golang.org/x/crypto`
  由间接转直接。

## 交互契约

- 服务器档案：`ssh_servers.json` 保存非秘密配置（`user`/`host`/`port`/
  `auth`），身份 key 是规范化 `user@host:port`（host 小写、默认端口归一 22），
  同目标更新不重复；结构上没有密码字段。读取损坏降级为空列表，文件权限 `0600`。
- 入口页「连接远程…」打开**已保存服务器列表**（无服务器时显示单行空态提示
  「还没有保存的服务器」），底部动作是「取消」与「新建连接…」；每行是紧凑
  卡片：最前面是认证图标（密钥绿/密码橙，tooltip/无障碍名标明认证方式），
  后面紧跟目标左对齐等宽主文本，不展示冗余行为说明；行 hover 时右侧显示浮动编辑（铅笔）与移除（叉）图标，静止时
  点击穿透到整行连接。默认点击整行连接 SSH；编辑/移除图标只执行各自动作，不
  触发连接。编辑打开预填目标与认证方式的「编辑连接」模态，保存更新原档案
  （改目标时移除旧身份档案），关闭后回到刷新后的列表；移除先弹「移除服务器」
  二次确认（显示目标，取消不改列表），确认后才删除档案（不触碰 `known_hosts`
  与其他目录记录）。列表超长时限高滚动并左右对称让出滚动条槽。
- 新建连接模态标题「新建连接」：目标框（`user@host`，兼容 `ssh `、`ssh://`
  与 `:端口`）+ 认证方式显式开关（密钥认证/密码认证）；密钥方式提示使用
  `~/.ssh` 默认密钥 id_ed25519/id_ecdsa/id_rsa，密码方式只提示「密码不保存，
  连接时再输入」而不收集密码。底部动作是「取消」与「保存」：**保存不是连接**
  ——校验目标后按规范化目标新增/更新档案（密码认证只保存认证方式，不拨号），
  关闭新建弹窗并回到原地刷新后的服务器列表，由用户在列表里选择服务器再建连；
  校验失败留在弹窗内提示，取消不改档案。
- 选择服务器：密钥档案直接后台建连，成功后打开远程目录选择器（起始位置 =
  远程主目录）；密码档案不先尝试空密码密钥拨号，直接打开密码模态。该模态的
  SSH 地址与认证方式来自已保存档案，**只读展示、不可编辑**，只有密码输入框
  可操作（密码不保存）；输入密码连接成功后打开远程目录选择器。新建/编辑连接
  以及无档案的失败重试仍可编辑目标与认证方式。选择目录进入工作区复用浏览
  连接，不再二次询问。
- 模态栈（`modalManager` + `mountModal`）：服务器列表、连接/新建弹窗与目录
  选择器是 workspace 级可叠模态，后开者在栈顶；打开连接/新建弹窗**不关闭**
  下层服务器列表，关闭/Esc/取消顶层后自动回到仍打开的服务器列表；连接成功
  时关闭连接与服务器列表再打开选择器/目标根；关闭下层模态会连带从顶向下
  关闭其上模态。
- 最近列表/会话恢复按档案认证方式分流：最近列表点击密钥档案自动建连、密码
  档案直接打开预填目标的密码模态（输入密码后直达目标根）；重启恢复的远程
  tab 不自动弹密码模态：密钥档案/无档案旧记录后台主动拨号尝试一次（成功
  进入目标根，失败保留 work 断线空状态与根目录名，不弹窗不重试），密码
  档案先保持 work 断线空状态与根目录名（会话继续持久化），等用户点
  「重新连接」或顶栏刷新后再打开预填密码模态；取消模态只留空状态，tab 名
  与会话保留。无档案的旧远程记录同样先尝试默认密钥，失败只留断线空状态
  （不弹窗、不重试），连接成功后补建档案。
- 主机密钥：`known_hosts` 已有的主机自动校验；未知主机首次连接显示 SHA256
  指纹，勾选「信任此主机并写入 known_hosts」（默认勾选）后点「信任并连接」，
  连接成功写入 `known_hosts`，下次连接不再确认；取消勾选则仅本次信任、不写盘。
  记录不符（服务器重装/换机导致的密钥轮换）走二次确认：模态正文固定五行——
  错误提示（危险色短句）、标签「known_hosts 记录」、「旧：指纹」、「新：指纹」、
  勾选「我已确认主机身份，更新 known_hosts 记录并连接」；确认后以该密钥重连并
  更新记录文件（用户显式授权，绝不静默跳过校验）。
- 连接成功 → 打开远程目录选择器（起始位置 = 远程主目录），选择器全部既有交互不变
  （进入/上级/顶层根列表=`/`/路径模糊搜索/错误口径）。
- 选定远程目录 → 进入工作态：标题与最近列表为 `ssh://` 编码根；文件查看可用，
  工作区左栏切到文件列表视图时远程文件树经 SFTP 按需加载（默认 diff 视图不读目录）；
  git 经 ssh:// 前缀路由远程 exec，改动树/项目卡/历史与本地同语义（切片 3）。
- 最近列表/会话里的远程根：显示与本地同款的目录行（路径为主体，行尾
  `[ssh://user@host:port]` 徽标，默认端口省略）；点击/恢复时按档案分流重新建连。
- 重连失败：回选择态并自动打开连接模态（目标预填、错误行内显示；若失败原因
  是认证失败且无档案，默认切到密码方式），输入密码连接成功后直接进入目标根，
  不绕浏览；模态里改过目标则回落浏览流程；成功后的认证方式写回档案
  （2026-12-17 修订，替代初版错误弹窗死端）。
- 重启恢复的远程 tab 不自动弹密码模态/拨号失败提醒（密钥档案与无档案旧记录
  后台尝试一次，失败留断线空状态）；仅根规格无法解析（Windows 盘符路径）时
  保持 work 断线空状态与根目录名并弹「无法恢复远程工作区」提醒模态交代原因，
  [重连] 打开手动连接模态，[取消]/Esc/点背景只收起模态留空状态
  （2026-12-30 修订：取消自动弹窗/自动重试，取消不关 tab）。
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

#### Scenario: 未知主机显式确认后写入 known_hosts，下次不再确认
```gherkin
Given known_hosts 为空
And 连接模态已显示未知主机指纹
When 用户保持「信任此主机并写入 known_hosts」勾选并点击「信任并连接」
Then 以信任态重连成功
And 该主机公钥写入 known_hosts
When 再次连接同一主机（trust=false）
Then 自动通过主机密钥校验，不再显示指纹确认
```

#### Scenario: 未知主机仅本次信任不写盘
```gherkin
Given known_hosts 为空
And 连接模态已显示未知主机指纹
When 用户取消勾选「信任此主机并写入 known_hosts」并点击「信任并连接」
Then 本次连接成功
But known_hosts 未写入该主机记录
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

#### Scenario: 连接远程入口打开服务器列表
```gherkin
Given 入口选择态
When 点击「连接远程…」
Then 打开已保存服务器列表模态（空列表显示「还没有保存的服务器」），有「新建连接…」入口
```

#### Scenario: 新建连接只保存并回到刷新后的列表
```gherkin
Given 入口选择态，服务器列表为空
When 点击「连接远程…」→「新建连接…」，输入 root@example.com，选择密码认证并点击「保存」
Then 不发起任何 SSH 拨号
And 新建弹窗关闭，服务器列表模态仍打开并刷新出 root@example.com 行（密码徽标）
And 服务器档案按规范化目标 root@example.com:22 保存（auth=password，无密码字段）
When 在列表中点击该服务器
Then 打开预填目标的密码模态，密码输入框自动聚焦，输入密码连接成功后才打开远程目录选择器
```

#### Scenario: 关闭连接弹窗回到服务器列表
```gherkin
Given 服务器列表有两条服务器档案
When 点击其中一条打开连接模态（密码档案直接开密码模态；密钥档案失败转预填模态）
Then 服务器列表保持在连接模态下层
When 点击「取消」/Esc/关闭连接模态
Then 只关闭顶层连接模态，服务器列表仍打开并显示原列表
```

#### Scenario: 密钥服务器档案一键直达目录选择器
```gherkin
Given 已保存 root@example.com 的密钥认证档案
When 入口页点击「连接远程…」并选择该服务器
Then 无需填写连接表单，后台以默认密钥建连
And 连接成功打开远程目录选择器，选择目录进入工作区不再二次询问
```

#### Scenario: 密码服务器每次连接重新输入密码
```gherkin
Given 已保存 u@h:2222 的密码认证档案（档案不含密码）
When 入口页点击「连接远程…」并选择该服务器
Then 不尝试空密码密钥拨号，直接打开密码模态，密码输入框自动聚焦
And SSH 地址与认证方式只读展示（不可编辑/切换），只有密码输入框可操作
When 输入密码并连接成功
Then 打开远程目录选择器
And ssh_servers.json / session.json / recent.json / config.json 与日志均不含该密码
When 重启应用后再次选择该服务器
Then 再次要求输入密码
```

#### Scenario: 最近列表与会话恢复按档案认证方式分流
```gherkin
Given 最近列表/会话记录远程根 ssh://u@h:2222/srv/proj
And 该目标有密钥认证档案
When 点击最近根
Then 自动以默认密钥建连，无模态；成功进入目标根
When 重启恢复
Then 后台主动以默认密钥尝试一次：成功直接进入目标根；失败保留 work 断线空状态与根目录名，不弹窗不重试
Given 该目标有密码认证档案
When 点击最近根
Then 直接打开目标预填的密码模态，输入密码成功后直达目标根
When 重启恢复
Then 不自动弹密码模态，保持 work 断线空状态与根目录名
When 点重新连接或顶栏刷新
Then 打开预填目标的密码模态（密码框聚焦），成功后续接目标根
When 取消密码模态后点击顶栏刷新
Then 仍留在 work 空状态与 tab 名，刷新重新拉起同一目标的密码模态
```

#### Scenario: 编辑服务器档案
```gherkin
Given 服务器列表有一条密钥认证档案 u@h:2222
When 鼠标悬停该行并点击右侧浮动编辑图标
Then 打开预填 u@h:2222 / 密钥认证的「编辑连接」模态，服务器列表保持在下层
And 不发起 SSH 拨号
When 改为密码认证并点击「保存」
Then 档案按原身份更新为 auth=password（不保存密码、不拨号）
And 编辑弹窗关闭，回到刷新后的服务器列表
When 编辑时把目标改为 u@h2:2222 并保存
Then 旧身份 u@h:2222 档案移除，只保留 u@h2:2222，不产生重复条目
```

#### Scenario: 移除服务器档案需二次确认
```gherkin
Given 服务器列表有两条档案
When 鼠标悬停其中一行并点击行尾的移除图标
Then 弹出「移除服务器」确认模态（显示目标），列表保持在下层
And 档案尚未删除
When 点击「取消」/Esc/点背景
Then 确认模态关闭，档案与列表不变
When 再次点击移除并确认「移除」
Then 该档案从 ssh_servers.json 与列表移除，另一条保留，服务器列表保持打开
And known_hosts 与最近目录记录不变
```

#### Scenario: 移除图标静止时不可误触
```gherkin
Given 服务器列表有两条档案
Then 行尾移除图标静止时不显示
When 未悬停该行时点击移除图标位置
Then 不触发移除
When 悬停该行
Then 移除图标显示并可点击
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
When 点击「选择」并切换左栏到文件列表视图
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

#### Scenario: 重启恢复的无法解析根规格先交代原因
```gherkin
Given session.json 有无法解析的远程根 tab（如 Windows 盘符远程路径）
When 重启恢复
Then tab 保持 work 断线空状态与根目录名，弹「无法恢复远程工作区」提醒模态显示原因
When 点击 [重连]
Then 打开手动连接模态（目标为空可手输，不预填 pendingRoot）
When 点击 [取消]（或 Esc/点背景）
Then 只收起模态，tab 仍留在 work 空状态且不关闭
```

#### Scenario: 本地行为零变化
```gherkin
Given 本地根（无 ssh:// 前缀）
When 选择/进入/浏览
Then 行为与本轮实现前一致（spec 解析对纯路径原样透传）
```

#### Scenario: 连接静默断链后落断线态（2026-12-30 取消自动重连）
```gherkin
Given 远程工作区连接已建立（密钥或密码档案）
When 对端断开（ssh.Conn.Wait 返回）或 keepalive 连续失败判死（TCP 半开）
Then 轮询停止、直接落显式断线态，不自动拨号、不弹错误弹窗
And 仅主区空态显示「连接已断开」与「重新连接」入口（左侧 diff/目录栏
    显示普通空态如无仓库/无改动/空目录，顶栏不显示连接状态徽标），模型保留
When 用户点击重新连接
Then 密钥档案发起一次手动拨号；密码档案打开预填当前根的密码模态
And 成功后同根落地：目录缓存、打开的文件/diff 会话与旧模型保留，
    重读打开内容、重扫、重启轮询
```

#### Scenario: 手动重连失败回落断线态（2026-12-30）
```gherkin
Given 连接已断开（密钥档案）
When 用户点击重新连接且手动拨号失败
Then 回落显式断线态，不自动重试、不弹错误弹窗，模型保留，空态仍可再次点重新连接
When 用户再次点击且拨号成功
Then 同根落地保留会话
```

#### Scenario: 密码档案断线不自动重连（2026-12-23）
```gherkin
Given 工作区连接按密码档案建立
When 连接失活
Then 不发起任何自动拨号（密码永不缓存），直接落显式断线态
And 手动重连开密码模态（目标/认证只读、预填当前根）
```

#### Scenario: 扫描失败不清空模型（2026-12-23）
```gherkin
Given 远程工作区已有仓库与改动模型
When 一轮扫描的仓库发现整体失败（连接失活/无连接）
Then repos/changes 保留上一版，不显示「没有找到 git 仓库」
And 日志记 scan.root_fail（冷却），恢复后记 scan.root_recover，不再产生伪 repo_recover
```

#### Scenario: 旧连接的迟到结果作废（2026-12-23）
```gherkin
Given 重连已落地、新连接可用
When 旧连接的在途文件/目录读取迟到返回（含失败）
Then 结果被丢弃：不覆盖新内容、不弹错误（transportGen 守卫；目录懒加载
     作废时复位在途标记）
And 迟到的重连结果按 reconnectGen + 目标根守卫作废并关闭连接
```

#### Scenario: 断线期间读失败静默（2026-12-23）
```gherkin
Given 连接处于重连中或断线态（含 SFTP 终态失活）
When 文件/diff/提交历史的自动读取失败
Then 不弹错误弹窗，保留上一版内容（列表不清空）
And 切 tab / 窗口聚焦触发的自动刷新直接跳过
```

#### Scenario: 断线态刷新触发手动重连（2026-12-23，2026-12-30 修订）
```gherkin
Given 连接已断开（任意档案）
When 用户点顶栏「刷新」
Then 密钥档案发起一次手动拨号（失败留断线态，不自动重试）；
     密码档案打开预填当前根的密码模态
And 重连成功同根恢复会话，不重置目录/文件/diff 状态
```

#### Scenario: SFTP 终态失活立即落断线态（2026-12-23，2026-12-30 修订）
```gherkin
Given 连接仍显示正常（keepalive 尚未判死）
When 一次读取返回 sftp.ErrSSHFxConnectionLost（pkg/sftp 首败即标记连接关闭）
Then 立即按断线处理落显式断线态，不等 keepalive 判死，不自动拨号
And 裸 EOF/exec 错误不升级为断线（可能只属于单条会话）
```

## 场景 → 测试映射

| 场景 | 测试 |
|---|---|
| 密码认证成功连接 | `TestSSHPasswordAuth` |
| 默认密钥认证 | `TestSSHKeyAuth` / `TestSSHKeyAuthTriesDefaultKeys` |
| 认证失败 | `TestSSHAuthFailure` |
| 主机不可达 | `TestSSHUnreachable` |
| 未知主机指纹与信任 | `TestSSHUnknownHostFingerprint`（信任重连同场景覆盖） |
| 未知主机确认写入 known_hosts / 仅本次不写 | `TestConnectRemoteUnknownHost` / `TestConnectRemoteUnknownHostOnceOnly` / `TestSSHUnknownHostPersistsKnownHosts` |
| known_hosts 自动通过 | `TestSSHKnownHostsPass` |
| 建连超时盖住握手 | `TestSSHHandshakeTimeout` |
| 记录不符二次确认更新 | `TestSSHHostKeyMismatchFingerprints` / `TestUpdateKnownHosts` / `TestUpdateKnownHostsCommaAlias` / `TestConnectRemoteMismatchConfirm` / `TestE2EHostKeyMismatchFlow` |
| SFTP 目录语义 | `TestSSHPasswordAuth`（含 ReadDir 语义与 ReadFile 字节） |
| 连接远程入口打开服务器列表 | `TestConnectRemoteEntryOpensServerList` |
| 新建连接保存档案 | `TestConnectRemoteOpensPicker` / `TestSSHServerStoreRoundtrip` |
| 服务器档案去重/归一/移除 | `TestSSHServerStoreUpsertDedupeNormalizes` |
| 新建连接只保存并回到刷新列表 | `TestNewServerSaveReturnsToList` / `TestConnectRemoteOpensPicker` |
| 关闭连接弹窗回到服务器列表 / 模态栈 | `TestConnectModalCancelReturnsToServerList` / `TestModalManagerCascadeClose` |
| 悬停编辑不触发连接 / 更新档案 / 改目标替换旧档案 | `TestServerListEditUpdatesProfile` / `TestServerListEditTargetReplacesOldProfile` |
| 密钥档案一键直达目录选择器 | `TestSavedKeyServerConnectsToPicker` / `TestSavedKeyServerUnknownHostConfirms` / `TestServerListCancelDiscardsInFlightKeyDial` |
| 密码档案每次输入密码且不保存 | `TestSavedPasswordServerPromptsPassword` / `TestPasswordNeverPersisted` |
| 密钥档案失败切密码并更新档案 | `TestKeyProfileAuthFailureSwitchPasswordUpdatesProfile` |
| 最近/会话恢复按档案分流 | `TestRecentPasswordProfilePromptsPassword` / `TestRestorePasswordProfileOpensPromptOnReconnect` / `TestRestoreKeyProfileAutoTriesOnce` |
| 无档案旧远程恢复 | `TestRestoreNoProfileAutoTriesOnceAndCreatesProfile` |
| 无档案旧远程行为不变 | `TestRemoteRootRecentAndReconnect` / `TestReconnectRetryWithPassword` |
| 移除服务器档案（悬停显示图标 + 二次确认） | `TestServerListRemoveKeepsOthersAndClosesNothing` / `TestServerListRemoveIconHoverOnly` |
| 认证图标在目标文字最前面 | `TestServerListAuthIconPrecedesTarget` |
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
| 重启恢复无法解析根规格提醒与重连 | `TestRestoreFailModalRetryOpensConnect` |
| 恢复失败取消留空状态 | `TestRestoreRemoteFailCancelKeepsEmptyState` |
| 重启恢复密码档案不自动弹窗、重连/刷新开模态 | `TestRestorePasswordProfileOpensPromptOnReconnect` / `TestRestorePasswordCancelKeepsTabAndRefreshReauth` |
| 重启恢复密钥档案主动尝试一次 | `TestRestoreKeyProfileAutoTriesOnce` / `TestRestoreKeyProfileAutoTryResetsRootState` |
| 重启恢复密钥尝试失败留断线态、手动重连 | `TestRestoreKeyProfileAutoTryFailureStaysDisconnected` |
| 连接模态打开目标为空 | `TestConnectOpensEmpty` |
| 密码模态/切密码认证聚焦密码框 | `TestRestorePasswordCancelKeepsTabAndRefreshReauth` / `TestConnectPasswordAuthFocusesPasswordInput` |
| 主动 Close / 对端断开触发 Done | `TestSSHDoneSignalsClose` / `TestSSHDoneSignalsServerDisconnect` |
| keepalive 判死主动断开 / 活连接不受影响 | `TestSSHKeepaliveDetectsDeadLink` / `TestSSHKeepaliveKeepsLiveConnection` |
| 失活信号经主线程队列接线 | `TestWatchRemoteDonePostsDisconnect` |
| 断链不自动重连、手动重连保留会话与模型 | `TestRemoteDisconnectStaysUntilManualReconnect` |
| 手动重连失败回落断线态、再次点击成功 | `TestRemoteDisconnectManualReconnectFailureStaysDisconnected` |
| 密码档案断线不自动拨号 | `TestRemoteDisconnectPasswordProfile` |
| 断线期间读失败不弹窗 | `TestRemoteDisconnectSuppressesPollErrors` |
| 断线态只在主区提示（左侧普通空态 / 无顶栏徽标） | `TestRemoteReconnectingStateVisible` / `TestRemoteDisconnectOpenFileStaysWithoutTopBarBadge` / `TestRemoteDisconnectOnlyMainShowsReconnect` |
| 迟到重连结果作废 | `TestRemoteReconnectStaleTargetDiscarded` |
| 旧连接迟到读作废 | `TestStaleFileReadDiscardedAfterReconnect` |
| 扫描发现失败保留模型 | `TestScanFindFailureKeepsModel` |
| 同根重连保留会话 | `TestConnectRemoteSameRootResumesSession` |
| 断链错误分类 | `TestErrKindConnectionLost` |
| 首次打开失败的会话收尾（断线/非断线） | `TestFirstFileOpenFailureClosesSession` / `TestFirstFileOpenFailureDuringDisconnect` |
| diff 首次打开失败呈现 | `TestFirstDiffOpenFailureStates` |
| 断线期间历史刷新静默 | `TestDisconnectSuppressesHistoryRefresh` |
| SFTP 终态失活立即落断线态 | `TestSFTPConnLostTriggersImmediateDisconnect` |
| 断线态刷新=手动重连 / 自动刷新跳过 | `TestRefreshWhenDisconnectedTriggersReconnect` / `TestRefreshOnDemandSkippedWhenDisconnected` |
| 迟到读取失败作废 | `TestStaleReadFailureDiscardedAfterReconnect` |
| 目录懒加载迟到作废 | `TestStaleDirLoadDiscardedAfterReconnect` |
| 断线期间目录读取短路、重连后恢复目录视图 | `TestDisconnectSkipsDirLoadsAndResumesAfterReconnect` |
| 换成本地根后迟到重连作废 | `TestRemoteReconnectAfterLocalRootDiscarded` |
| 扫描失败按根隔离 | `TestScanFindFailureKeepsModel` |
| 本地零变化 | 既有全部本地用例（回归网）+ spec 解析透传 `TestParseRootSpec` |
