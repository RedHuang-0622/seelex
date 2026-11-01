# application/hub

## 生态位

控制板（`seelex-hub`）的应用层端口面：会话索引、写权仲裁、观察者登记、会话→宿主路由。
依赖方向：`application/hub → contract/hub`（只依赖契约，不依赖 `backend/`）。

P0（`wi-p0-contract`）只交付**端口接口 + 内存实现骨架**：不含淘汰策略、事件扇出、
epoch 持久化——那些分别属于 `wi-p3-lru`、`wi-p1-push`、`wi-p0-lease` / `wi-p1-lease`。

## 端口

| 端口 | 方法 | 语义要求 |
|---|---|---|
| `SessionIndex` | `Put/Get/Remove/List` | Put 前跑 `SessionEntry.Validate`；只交副本；List 按 `SessionID` 稳定升序 |
| `LeaseArbiter` | `Acquire/Renew/Release/Current` | 冲突返回**当前持有者** + `ErrLeaseHeld`；同 UPID 重复 `Acquire` 幂等；旧/同 epoch 复活 `ErrLeaseStale` |
| `ObserverRegistry` | `Register/Get/Ack/Unregister/List` | 同 ID 重复登记 `ErrObserverExists`；`Ack` 只前进（乱序旧 seq 不回退游标） |
| `HostDirectory` | `Bind/Unbind/Lookup/List` | 一会话一宿主；换宿主 `ErrHostConflict`；旧 epoch `Unbind` → `ErrLeaseStale` |

端口错误与协议错误码是两套东西：端口回答"为什么失败"，`contract/hub` 的 13 个 code 回答
"回给对端的 `error.code` 是什么"；P1 的 RPC 层负责映射（`ErrLeaseHeld → LEASE_HELD` 等）。

## 内存实现

`NewMemoryIndex()` / `NewMemoryLeases()` / `NewMemoryObservers()` / `NewMemoryDirectory()`。
`MemoryLeases.Now` 可注入时钟（测试过期与 epoch+1 接管用），`nil` 时用 `time.Now`。

**不是**生产实现：进程重启即丢，且 epoch 不落盘——双写防护依赖 store 的 `lease_epoch`
（D9/D12）。判据见 `memory_test.go`（`go test ./application/hub/...`）。
