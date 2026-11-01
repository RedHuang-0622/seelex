# application/hub/server

## 职责定位

控制板的 **RPC 服务端**（P1 / `wi-p1-index`）：把 `contract/hub` 的 JSONL 帧协议架在命名管道上，
把索引类方法接到 `application/hub.SessionIndex`，并对没接线的方法**显式拒绝**。

依赖方向：`application/hub/server → application/hub → contract/hub`，只依赖 Go 标准库 +
`golang.org/x/sys`（Windows 系统调用）。不 import `backend/`，不做业务判定。

本里程碑**不做**：观察者推送（`wi-p1-push`）、会话宿主主循环（P2）、事件落盘（P2）、权限判定。
写权租约的 RPC 面（`wi-p1-lease`）已在这里接线，见下文「租约仲裁」。

## 传输：为什么是命名管道 + overlapped

| 项 | 取值 | 理由 |
|---|---|---|
| Windows | `\\.\pipe\seelex-hub`（`PIPE_ACCESS_DUPLEX`） | 不开端口、不需要防火墙例外（决策 D7） |
| Unix | `$XDG_RUNTIME_DIR/seelex-hub.sock`（0600） | 同机、按用户隔离 |
| 帧 | 一行一条 JSON，`FrameReader`（不用 `bufio.Scanner`） | 默认 64KB 行上限会把大帧顶爆 |
| 句柄 | **`FILE_FLAG_OVERLAPPED`** | 不是性能取舍：同步句柄上阻塞中的 `ConnectNamedPipe`/`ReadFile` 无法被 `CloseHandle` 打断（本机实测到死锁），而 hub 必须能被 Shutdown 立刻收掉。overlapped 之后 Accept 等事件、连接交给 `os.NewFile` 走 IOCP，Close 自动 `CancelIoEx` |

每个客户端一个管道实例（`PIPE_UNLIMITED_INSTANCES`）。客户端也用 overlapped 打开，
否则驱动退出时会卡在自己的阻塞读上。

## 握手与非静默失败

- 第一条帧必须是 `hello`，带 `install_id`（与 endpoint 派生的值一致）与可选的 `expected_hub`；
- `expected_hub` 五段逐段比对：`proto_version` 不符 → `VERSION_UNSUPPORTED`；其余不符 → `HUB_MISMATCH`；
- 帧 `v` 不符（解码期）→ `VERSION_UNSUPPORTED`；契约外方法名 → `UNKNOWN_METHOD`；
- 契约内但未接线 → `METHOD_NOT_IMPLEMENTED`（本地码，带 remedy 指向对应工作项）；
- 身份/版本不符是致命错误（回错后关连接）；帧结构没坏的拒绝不关连接。

已接线：`hello` · `session.list` · `session.create` · `board.state` · `host.register` ·
`host.heartbeat` · `host.append` · `host.deregister`（`ImplementedMethods()` 是对外声明）。

## 租约仲裁（`wi-p1-lease`，决策 D9/D12/D28）

epoch 的真相**只在 store**（`<dataRoot>/sessions-json/lease/session-<hash>/lease_epoch.json`）。
本包的 `hosts` 表只记「哪条连接被告知持有哪一版租约」（撤销推送要有收件人），
它不参与「谁是写者」的判定——每次判定都问 `application/hub.LeaseArbiter`。

| 项 | 取值 | 依据 |
|---|---|---|
| `LeaseTTL` | 30s | 同时是「崩溃→可接管」的等待上界，与 P2「30s 内接管」同一个数（因此不需要判活） |
| `HeartbeatInterval` | 10s（= TTL/3） | 与 `store/root/data_root_lock.go` 的 `stale_after/3` 续租口径一致（夹 10s–120s） |
| TTL 可否由对端指定 | **不可以** | 否则「我不想被接管」会变成一个可以自己声明的权利 |

失败映射（`leaseErrorRules` 是唯一映射表，判等只用 `errors.Is`，不看文案）：

| 端口/存储判据 | 线上码 | 说明 |
|---|---|---|
| `ErrLeaseHeld` | `LEASE_HELD` | 错误体 `error.data.holder` 带当前持有者（epoch/pid/started_at/到期） |
| `ErrLeaseStale` | `EPOCH_STALE` | 旧宿主复活：一律先拒，绝不覆盖 |
| `ErrLeaseNotFound` | `EPOCH_STALE` | 「没有有效租约」与「epoch 落后」对写者同一句话：用 epoch=0 重新 register |
| `contracthub.ErrorCodeOf(err)` 非空 | 原样透出 | store 已包好的线上身份不再二次猜测 |
| 其余 | `LEASE_INTERNAL`（本地码） | 装配/存储故障不冒充租约冲突 |

接管与撤销：竞争方用 `epoch=0` 申请即得 store 的 `旧值+1`；**授予的那一刻**向同会话
仍在连着的旧持有者推 `host.lease_revoked`（载荷含 `revoked_epoch`/`current_epoch`/`reason`）。
断连不释放租约（断线可能只是管道坏了）；崩溃由 TTL 到期接管，**不用 PID 判活**。

## 单实例 + endpoint 发现（见 `boot/hub*.go`）

- 锁：Windows 命名互斥体 `Local\seelex-hub-<install_id>`；Unix `flock`。**先抢锁，再碰 endpoint**。
- 发现文件：`<stateDir>/hub.endpoint.json`，六字段与实施规格 §3 逐字一致；临时文件 + `rename` 原子发布；退出即删。
- 陈旧判定三条（缺一不可）：`boot_id` 相符、pid 存活（沿用 `store/root.ProcessAlive`）、
  进程真实启动时间与 `started_at` 相差 ≤5s。**只听 pid 不够**：PID 会复用，`boot_id` 会变。

## 判据 → 测试

| 判据 | 测试 |
|---|---|
| 第二个 hub 显式退出且不改 endpoint | `boot.TestSecondHubFailsWithoutTouchingEndpoint` |
| `HUB_MISMATCH` / `VERSION_UNSUPPORTED` / 未知方法 | `server.TestHelloRejectsWrongExpectedHub`、`TestHelloRejectsWrongProtoVersion`、`TestUnknownMethodIsRejectedWithoutKillingConnection` |
| 未实现方法显式拒绝 | `server.TestNotImplementedMethodsAreExplicit` |
| 判据1 同会话双注册 → `LEASE_HELD` 带持有者 | `server.TestLeaseRegisterConflictReportsCurrentHolder`、`TestLeaseRegisterConflictAcrossProcesses`（真子进程） |
| 判据2 旧 epoch `append`/`heartbeat` → `EPOCH_STALE` | `server.TestLeaseStaleEpochIsRejectedOnAppendAndHeartbeat` |
| 判据3 过期接管拿 旧+1 且旧持有者收 `lease_revoked` | `server.TestLeaseTakeoverRevokesOldHolderAndBumpsEpoch` |
| 判据4 错误码映射表逐条 | `server.TestLeaseErrorCodeMappingTable` |
| 管道返回真索引内容 | `server.TestSessionListReturnsIndexContent`、`TestBoardStateReturnsIndexContentAndIdentity`、`boot.TestHubServesSessionIndexOverPipe` |
| 退出删 endpoint / 陈旧接管 | `boot.TestHubShutdownRemovesEndpointAndReleasesLock`、`TestHubTakesOverStaleEndpoint`、`TestEndpointStatusIsLiveOnlyWhenAllThreeAgree` |
