# SSH 连接生命周期：死链检测与手动断线重连

背景：诊断 5cf4b576（run 4f2a1d2b）。SSH 连接在休眠/NAT 超时/服务端重启后静默
断链，应用在 8 小时里每 15 秒重试失败（`connection lost: EOF`），从未重连，
模型被清空、错误反复弹窗，只能重启应用恢复。

## 归属源

| 职责 | 归属 | 理由 |
|---|---|---|
| 死链检测（keepalive、连接关闭信号） | `fsx.SSH`（传输层） | 它持有 ssh client，唯一能探测；规则不该散在消费方 |
| 断链后的重连编排 | `workspace`（transport.go） | 它持有 remote/path/服务器档案与既有建连管线，重连是建连的再入 |
| 失败不清空模型 | `git.FindReposChecked` + `scan.go` | 「读不了」与「没有仓库」是两个事实，规则归扫描层 |
| 失败呈现收敛 | 各 apply 守卫 + 断线态视图 | 弹窗只留给用户主动操作，断线由状态呈现 |

## 传输层（internal/fsx/ssh.go）

- `Done() <-chan struct{}`：连接失活信号。唯一关闭者是 Dial 里的
  `client.Wait()` goroutine（对端断开/网络错误/被 Close 都会让它返回），
  无并发关闭问题。`nil`（手构零值 SSH）= 无信号。
- keepalive：每 30s 发 `keepalive@openssh.com`（wantReply，10s 超时），
  连续 2 次失败判死并主动 `client.Close()`——让 Wait 返回、`Done()` 触发、
  在途调用拿到错误。作用：检出 NAT/防火墙静默半开（TCP 不 RST，Wait 永不
  返回）。参数在 **Dial 时快照到连接对象**（`keepaliveConfig`），运行中的
  goroutine 只读快照，测试改包级变量不与之竞态；探测函数同样可替换。
- `Close` 幂等且对已断开的连接返回 nil（EOF / `sftp.ErrSSHFxConnectionLost` /
  `net.ErrClosed` 视为成功）：keepalive 判死先关 client、持有方随后 Close 是
  收尾而非失败。
- 接口约定（结构子类型，不新增导出的具名接口）：`interface{ Done() <-chan struct{} }`。
  应用层经 `remoteConnDone` 探测；测试假连接按需实现。

## 重连编排（transport.go）

workspace 状态（唯一写点 transport.go；`enterLocalRoot` 同步收尾）：

- `conn connState`：连接可用性三态——`connIdle` / `connReconnecting`（手动
  重连拨号在途，轮询短路、读失败静默、主区空态 spinner） /
  `connDisconnected`（断线态，等用户点「重新连接」或刷新）。`down()`
  是「连接不可用」的唯一谓词。三态取代两个 bool：组合里那个非法态被消掉。
- `connRev`：连接状态变化信号。主区 landing 空态订阅它（diff/文件加载态
  随 `mainRev` 重建时直接读 `conn.down()`），不借项目卡/扫描的 rev 顺带
  刷新；左侧栏空态保持普通提示，顶栏不显示连接徽标。
- `reconnectGen`：重连世代。手动重连、换根与重连落地（`resumeRemoteRoot`）
  推进；迟到结果作废，落地还核对目标根/远程未变。
- `transportGen`：连接世代。换根与重连落地推进；在途的**文件/目录读取
  全部**（`loadDir`、`reloadDirs`、`reloadOpenFile`、`openFileAt`）捕获它，
  落地不一致即作废（`loadDir` 作废时复位在途标记）——旧连接迟到的成功或
  失败都不覆盖新内容、不弹窗。

流程：

1. 远程根落地（`applyRemoteRoot`）后 `watchRemoteDone` 挂失活监听：后台
   goroutine 等 `Done()`，经 `post` 回主线程调 `handleRemoteDisconnect`。
2. `handleRemoteDisconnect` 守卫（closed / 换根 / 连接已被替换 / 已在该状态）
   → 停轮询 → 直接落 `connDisconnected`，不自动重连（密钥与密码档案一致；
   2026-12-30 用户决策取消自动退避重连）。
3. 失败分类：读失败落地经 `noteTransportFailure` 统一判定——连接已断（三态
   非 idle）或错误是 SFTP 终态失活（`fsx.IsConnLost`：`sftp.ErrSSHFxConnectionLost`，
   pkg/sftp 在首次失败后把连接标记为关闭）时按断线口径静默；SFTP 终态失活
   在连接仍显示正常时直接走 `handleRemoteDisconnect` 落断线态，不等 keepalive
   判死。裸 EOF/exec 错误可能只属于单条会话，不升级为断线。
4. 用户点击「重新连接」或刷新（`reconnectManually`）：密钥档案经
   `dialReconnect` 发起**一次**手动拨号（置 `connReconnecting`，失败回落
   `connDisconnected` 等用户再次点击，不自动重试）；密码档案开预填当前根的
   密码模态。切 tab/窗口聚焦的自动刷新在断线态直接跳过。
5. 成功 `resumeRemoteRoot`：推进 `reconnectGen`（作废在途尝试）、关旧连接
   （收尾 SFTP）、换新连接并重注册、保留
   目录缓存/文件与 diff 会话/旧模型，重读打开内容、重扫、重启轮询、重新挂
   失活监听。与 `applyRemoteRoot`（进新根、重置目录会话）是两条路径；
   密码模态 `pendingRoot` 续接时，若当前已停在该根的断线态且
   `transportGen != 0` 则显式走 resume（connectdialog 分流），否则走重置进入。
6. 重启恢复的远程 tab 不自动弹密码模态（`restoreRemoteRoot` →
   `holdRestoredRemote`），先保持 `connDisconnected` 空状态与根目录名；
   密钥档案/无档案旧记录后台主动拨号尝试一次（成功进入，失败留断线空状态
   不弹窗不重试）；密码档案等用户点击重新连接或刷新后按上条分流打开密码模态。

## 失败呈现

- 断线期间 `pollRefresh` 直接短路（不再发起注定失败的远端读取）。
- 弹窗只留给用户主动操作：文件（`applyFile`）、diff（`applyDiffLoad`）、
  提交历史（`applyCommits`/`applyReloadedCommits`/`applyCommitPage`/
  `applyAllCommits`/`applyCommitDetail`）的读失败都经 `noteTransportFailure`
  判定，断线/SFTP 终态失活不弹窗（保留上一版内容等恢复）；切 tab/窗口聚焦
  的自动刷新 `refreshOnDemand` 在断线态直接跳过。
  首次打开文件就失败的会话：断线态保持加载态、主区改显示断线提示，重连
  落地后由重读接管；非断线的失败关掉会话回空态再弹错（不留 kind 为空、
  ed 为 nil 的会话，避免重挂主区撞上空编辑器状态）。
- 断线状态只在主区空态提示：主区 landing、diff、文件加载态的重连中只显示
  spinner，断线态显示「连接已断开 + 重新连接」；左侧 diff/目录栏空态保持
  普通「没有找到 git 仓库 / 无改动 / 空目录」，顶栏不再显示连接状态徽标。
  断线文案常量 `connDownTitle`/`connReconnectLabel` 与动作
  `reconnectManually` 集中在主区空态一份。断线期间 `loadDir`/`reloadDirs`
  短路，重连落地经 `ensureDirView` 恢复目录视图。
- `errKind` 增加 `connection_lost`（"connection lost" / "EOF" /
  "use of closed network connection"），日志可区分断链与普通命令失败。

## 扫描层：失败 ≠ 无仓库

- `git.FindReposChecked` 把远程 find 失败上抛（`FindRepos` 保留为忽略错误的
  兼容入口）；本地逐目录吞错的既有口径不变。
- `rescan` 的 `scanResult.findErr` 非空时 `applyScanFindFailure`：保留旧
  `repos/changes`，按根 key `scan:root:<HashID(root)>` 走失败冷却日志（根间
  隔离：别的根成功扫描不会误清本根失败态）；成功扫描经 `applyScanStateSeq`
  记 `scan.root_recover`。
- watch 只服务本地根（远程走轮询）；本地发现不会整轮失败，兜底扫描维持
  `FindRepos`。

## BDD 场景

见 [bdd-ssh-remote.md](bdd-ssh-remote.md)：静默断链落断线态、手动重连失败
回落断线态、重启恢复密钥尝试一次/密码档案不自动弹窗、密码档案不自动重连、
扫描失败不清模型、迟到结果作废。

## 测试映射

| 场景 | 测试 |
|---|---|
| 主动 Close / 对端断开触发 Done | `TestSSHDoneSignalsClose` / `TestSSHDoneSignalsServerDisconnect` |
| keepalive 判死 / 活连接不受影响 | `TestSSHKeepaliveDetectsDeadLink` / `TestSSHKeepaliveKeepsLiveConnection` |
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
| 断线期间历史刷新静默 | `TestDisconnectSuppressesHistoryRefresh` |
| SFTP 终态失活立即落断线态 | `TestSFTPConnLostTriggersImmediateDisconnect` |
| 断线态刷新=手动重连 / 自动刷新跳过 | `TestRefreshWhenDisconnectedTriggersReconnect` / `TestRefreshOnDemandSkippedWhenDisconnected` |
| 迟到读取失败作废 | `TestStaleReadFailureDiscardedAfterReconnect` |
| 目录懒加载迟到作废 | `TestStaleDirLoadDiscardedAfterReconnect` |
| 断线期间目录读取短路、重连后恢复目录视图 | `TestDisconnectSkipsDirLoadsAndResumesAfterReconnect` |
| 换成本地根后迟到重连作废 | `TestRemoteReconnectAfterLocalRootDiscarded` |
| 首次打开失败的会话收尾 | `TestFirstFileOpenFailureClosesSession` / `TestFirstFileOpenFailureDuringDisconnect` |
| diff 首次打开失败呈现 | `TestFirstDiffOpenFailureStates` |

## 已知边界

- 远程 git 命令（`SSH.Output`）在断链瞬间可能返回执行错误而非失败分类码；
  这些错误只在弹窗路径暴露，断链态下已静默。已打开 diff 的重读失败保留
  上一版（既有口径）。
- 运行中连接失活不自动重连、不自动尝试密码（2026-12-30 用户决策，断线态
  等手动点击）；重启恢复仅密钥档案/无档案旧记录后台主动尝试一次。
- 失活检测依赖 keepalive 周期（默认 30s）：半开连接最多约 1 分半（2 次
  失败 × 30s + 10s 超时）才被判定，期间轮询读失败按静默处理。
