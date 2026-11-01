# application/hub/server

## 职责定位

控制板的 **RPC 服务端**（P1 / `wi-p1-index`）：把 `contract/hub` 的 JSONL 帧协议架在命名管道上，
把索引类方法接到 `application/hub.SessionIndex`，并对没接线的方法**显式拒绝**。

依赖方向：`application/hub/server → application/hub → contract/hub`，只依赖 Go 标准库 +
`golang.org/x/sys`（Windows 系统调用）。不 import `backend/`，不做业务判定。

本里程碑**不做**：观察者推送（`wi-p1-push`）、租约 RPC（`wi-p1-lease`）、宿主面（P2）、权限判定。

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

已接线：`hello` · `session.list` · `session.create` · `board.state`（`ImplementedMethods()` 是对外声明）。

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
| 管道返回真索引内容 | `server.TestSessionListReturnsIndexContent`、`TestBoardStateReturnsIndexContentAndIdentity`、`boot.TestHubServesSessionIndexOverPipe` |
| 退出删 endpoint / 陈旧接管 | `boot.TestHubShutdownRemovesEndpointAndReleasesLock`、`TestHubTakesOverStaleEndpoint`、`TestEndpointStatusIsLiveOnlyWhenAllThreeAgree` |
