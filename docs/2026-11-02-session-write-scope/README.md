# 多进程写臂 · 写权边界 · LRU 配置键（P3 `wi-p3-store`）

> 实施依据：`docs/arch/session-split-implementation-spec.md` §1 D11/D12/D13、§4 P3。
> 本文只记**本轮做了什么、判据落在哪**，设计理由以规格为准。

## 0. 三句话结论

1. `runtime.allow_multi_process` 的两个写臂都已接线（hub 与 sessiond 各强开一份），未开时第二个进程的拒绝文案**点出键名与配置文件路径**。
2. 写权边界落在存储层：会话宿主只写自己承载的那一个会话，跨会话破坏性操作（删除 / 保留策略淘汰）**显式拒绝**（`ErrCrossSessionWrite`），不做文件锁。
3. `runtime.max_live_hosts`（4）/ `runtime.max_idle_minutes`（15）进 `kernel/limit.RuntimeLimits`：出厂值、`WithDefaults`、取值面校验、测试齐全。

## 1. 多进程写臂（D11）

| 写者 | 位置 | 行为 |
|---|---|---|
| hub | `boot/hub_journal.go`（`buildHostEventJournal`） | `OpenStores(..., storeroot.Settings{AllowMultiProcess: &true})`——事件库与 epoch 行共用 sessiond 的那个数据根 |
| sessiond | `boot/sessiond_assembly.go`（`sessionHostRuntimeLimits`） | **强制** `AllowMultiProcess=true`：宿主与 hub 同根，关掉只会把宿主锁在门外 |

**未开时的拒绝文案**（判据 3 贴原文，`boot/runtime.go` 的 `guardMultiProcess`）：

```text
数据根 <dataRoot> 正被另一个 Seelex 实例独占（pid=<pid> program=<exe> host=<host>）：默认单实例。
要允许并行启动，在 config/seelex.yaml 设 limits.runtime.allow_multi_process: true
（代价：多个进程共用同一数据根，失去跨进程写者串行化，一致性由使用者负责）
```

判据落在 `boot/multiprocess_guard_test.go`：两臂（拒绝 + 打开后放行）与文案里的三个锚点
（`limits.runtime.allow_multi_process`、`config/seelex.yaml`、`pid=`）。

## 2. 写权边界（D11 + D12）

- `store/writescope.go`：`WriteScope{Role, SessionID}`，`nil` / `Role=hub` = 全权；
  `SessionScope(sessionID)` = 宿主臂。越界返回 `ErrCrossSessionWrite`（`errors.Is` 判定），
  文案说清"想写谁 / 我是谁 / 该由 hub 做"。
- 判据落点（**一处写路径 + 三处破坏性操作**）：
  - `store/module_heads.go` 的 `ensureLayoutGuide`——所有写（message/event/lifecycle/栈/压缩）
    都先经过它，所以"只写自己那一个会话"在这一个函数里就守住了；
  - `store/sessionstore.go` 的 `jsonRepository.Delete`、`store/fork_store.go` 的
    `deleteSession`（会话删除）、`store/retention.go` 的 `lRUDelete`（保留策略淘汰）。
- 装配：`store.OpenStoresScoped` / `Config.WriteScope` / `boot.InitStoreScoped`，
  `boot.RunSessionAssembly(storePath, sessionID)` 用 `store.SessionScope(sessionID)` 打开。
  hub 与单进程主程序继续走 `InitStore`（= nil，全权）——**没有第二套存储**。
- 子引擎（`subagent_*` / 角色子树）不继承 scope：它们的根就从主会话目录里派生，物理上写不到别人的会话。
- **不做文件锁**：同会话双写仍由 lease + epoch 拦（`EPOCH_STALE`），见判据 4。

## 3. LRU 配置键（D13）

| 键 | 字段 | 出厂 | 取值面 | 0 的语义 |
|---|---|---|---|---|
| `runtime.max_live_hosts` | `RuntimeLimits.MaxLiveHosts` | 4 | `[1,64]` | 未配置 → 4 |
| `runtime.max_idle_minutes` | `RuntimeLimits.MaxIdleMinutes` | 15 | `[1,1440]` | 未配置 → 15 |

- 越界（负数/超大）在 `LoadLimits` **显式报错**（不静默夹取：夹取会让"我写了 999"看不出来）。
- 读法唯一：`MaxLiveHostsOrDefault()` / `MaxIdleMinutesOrDefault()`（与 `ReleaseWindow` 同口径）。
- `allow_multi_process` 是 bool，`WithDefaults` 不得把它抬成 true（多进程是知情选择）。
- 判据：`kernel/limit/limits_runtime_hosts_test.go`（出厂值 / 解析 / 部分配置 / 缺失 / 边界 1·64·1·1440 / 负数与超大拒绝 / 出厂档生效值）。

## 4. 判据与证据

| 判据 | 测试 | 说明 |
|---|---|---|
| 1) 两宿主并发写不同会话各 1000 条，无交叉污染 | `store/writescope_test.go` `TestScopedHostsConcurrentDifferentSessionsNoContamination` | 逐条校验落点 + seq 严格递增 + 物理文件不含对端前缀。该版 2×1000 趟提交在本机约 3–4 分钟（每趟 fsync ~120ms），`-short` 下跳过；同形状的 100 条常驻版 `...Small` 常跑 |
| 2) 删/淘汰别人的会话显式拒绝 | `TestScopedHostRefusesForeignDestructiveOps` | 覆盖删除、保留策略淘汰、写别人的会话三臂；并证明自己的会话照常可删可淘汰 |
| 3) 未开多进程时文案让用户知道改哪个键 | `boot/multiprocess_guard_test.go` `TestGuardMultiProcessNamesTheKeyToChange` | 故意用 `t.Logf` 打印原文，作证据用 |
| 4) 多进程降级为诊断态后，同会话双写仍被 `EPOCH_STALE` 拦住 | `store/writescope_test.go` `TestMultiProcessDegradedKeepsEpochFencing` | 两个句柄共用数据根（锁已退化）→ `LEASE_HELD` → 到期接管 epoch+1 → 旧 epoch 复活得 `ErrLeaseStale` 且线上码 `EPOCH_STALE` |
| 5) 新键 defaults + 边界；`go test ./store/... -race` 不回归 | `kernel/limit/limits_runtime_hosts_test.go` | 见 §3 |

## 5. 未做 / 已知边界

- **索引重建、退役（archive）、LRU 淘汰判定本身**不在本工作项：它们由 `wi-p3-reindex` / `wi-p3-lru` 落地；本项只保证"要么 hub 做，要么显式拒绝"。
- 写权边界只覆盖走 `storeEngine` 的会话数据面。项目看板、workunit、teamwork 等领域包各有自己的落点，本轮未加同一道闸（它们不承载会话正文；需要时按同一 `WriteScope` 扩展，不新造判据）。
- `guarded` 的是**进程级**引擎；子代理/角色子树引擎故意不设 scope（它们在主会话目录内）。
