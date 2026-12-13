# workunit：工作单元的契约声明与收尾分类

## 生态位

`backend/workunit` 提供被 [`backend/tool/registry`](../tool/registry/README.md)
（`JobSignals` / `ErrNestedSubagentForbidden`）、[`backend/tool/worktree`](../tool/worktree/README.md)
（`ErrUncommittedChanges` / `ErrMergeBlockedByMain` / `ClassifyFinish`）、
[`internal/telemetry`](../../internal/telemetry/README.md)（`ClipPreview` / `StagePreviewLimit`）
与 `boot/sessiondapp`（`Persistence` / `ErrNestedSubagentForbidden`）共用的工作单元契约声明与
收尾分类实现。

> **B10e 变更（2026-12-13）**：原先本包持有的进程内执行面生命周期宿主（`Host` / `Lifecycle` /
> `Unit` / `FinishPolicy`）、跨进程派发端口（`SubsessionSpawner` / `SubsessionLivenessPort` /
> `SceneFace` / `UnitFace` / `RecordFace`）与旧单元记录读面/恢复链（`SessionLedger` /
> `RecoveryStrategy` / `RestoreUnits` / `UnitReader` / `EncodeStages` / `DecodeStages`）
> 已随 B10e 下线删除；参见 [`docs/2026-12-12-child-session-management/plan.md`](../../docs/2026-12-12-child-session-management/plan.md) §4.11 B10e。

## 职责与非职责

- **职责**：
  - 定义持久化模式（`Persistence`：`ephemeral` / `bound`）与工作单元类别标注（`Kind`：`job` / `subagent`）；
  - 定义收尾分类结果（`Outcome` / `OutcomeKind`）、哨兵错误（`ErrUncommittedChanges` / `ErrMergeBlockedByMain`）与唯一分类函数 `ClassifyFinish`；
  - 定义作业面窄端口（`JobSubmitter` / `JobReader` / `JobController` / `JobSignals` / `Jobs`），并以编译期断言对齐 `Seele/jobs.Manager`；
  - 定义嵌套派发拒绝哨兵 `ErrNestedSubagentForbidden` 与阶段预览有界裁剪 `ClipPreview`。
- **非职责**：不装进程内执行面（`Run` / `Lifecycle`）、不派生子进程、不读写 `store/workunit` 单元记录，也不依赖任何具体宿主或存储实现。

## 文件与职责

| 文件 | 内容 |
|---|---|
| `contract.go` | `Persistence`、`Kind`、`Result`、`OutcomeKind`、`Outcome`、作业面四格与合成端口 `Jobs`（编译期断言 `var _ Jobs = (jobs.Manager)(nil)`） |
| `classify.go` | `ClassifyFinish(result, mergeErr)`、`ErrUncommittedChanges`、`ErrMergeBlockedByMain`、`IsUncommittedChanges`、`IsMergeBlockedByMain` |
| `ports.go` | `ErrNestedSubagentForbidden`（嵌套派发拒绝哨兵） |
| `progress.go` | `StagePreviewLimit`、`ClipPreview`（阶段预览有界裁剪） |
| `contract_test.go` / `progress_test.go` | 契约词表、作业面编译期断言与 `ClipPreview` 裁剪用例 |

## 依赖方向

本包不 import 任何内部实现包（仅依赖 Go 标准库与 `github.com/RedHuang-0622/Seele/jobs`）；
`backend/tool/worktree` 反向依赖本包的哨兵错误与 `ClassifyFinish`。

## 测试与验证

```text
go test ./backend/workunit -count=1
```

## 三、五条不变式

1. **现场是人的资产**：未提交产出的现场**不许**被框架悄悄丢；只有"回收"这一条路能拆现场，
   而回收只有一个入口（teammate 侧 = `team_close`）。
2. **认领先于 `Prune`**：重启回灌必须先认领现场（`Recover` 跑完再 `worktree.Prune`），否则
   "干净但还没合并"的现场会被当孤儿连分支一起删。
3. **收尾分类只有一份**：`ClassifyFinish`。同一件"跑完了但没合进去"，不许在一条路上是警告、
   在另一条路上是判死（旧实现就是这样漂移的）。
4. **恢复说明只有一族**：`RecoveryNote` 的稳定前缀 + `system` 注入 role；三层在审计里因此是
   同一种东西，而不是三份自造说明。
5. **策略不是实现，只是调用点**：`Immediate` 与 `AtTeamClose` 调的是**同一个** `Lifecycle.Reclaim`
   ——析构只有一份（拆现场 + 清会话 + 回收作业），差别只在什么时候调：subagent 收尾当场调，
   teammate 留到整队收口调。

## 四、会话恢复（重启回灌）

1. **形状一致**：一个工作单元 = 一条 `store/workunit.Record`（`NodeID` 定位：
   subagent 是节点 id，teammate 是 `<role>-<itemID>`）；记录里的 `History` / `StagesJSON` /
   `ContextJSON` / `Worktree` 就是"跑到哪、现场在哪"。
2. **运行期落盘**：跑着就写（进程中断可从最近一次记录恢复），落定再写终态。
3. **认领先于 `Prune`**（不变式 2）。
4. **回灌 + 恢复说明**：历史灌回执行面并注入 `RecoveryNote`；记录说 `running/queued` 而本进程
   没有它的执行面 ⇒ **中断**，记进 `Resume.Interrupted`，交上层重跑或人工处置。

## 五、测试与验证

```powershell
go vet ./backend/workunit/
go test ./backend/workunit/ -count=1
go test ./e2e/ -run TestWorkunitPortGate -count=1   # 装配与作业面的机械门禁（含阴性对照）
```

用例守着的是**语义**而不是实现细节：分类表（含"两种收尾失败同时具备 → 未提交优先"）、
`AtTeamClose` 不得自己拆现场、`SessionLedger` 与既有存储的同名同签名（编译期断言）、
恢复说明的前缀族与有界性；`progress_test.go` 守读面（打点编解码只有一份、折算不编造事实、
按 nodeID 的读法与归属过滤）；`e2e/workunit_ports_test.go` 守装配（实现里没有按层分支与具体
类型、每个实现都带编译期断言、契约包 **import worktree 零命中**）。

生命周期实现自己的行为判据（重入交回零值结论、合并只做一次、落定才按策略回收、恢复的粒度）
由装配侧那几条跨层用例钉住（`backend/engine/assemble/workunit_single_path_test.go` 等）——
它们跑的是**真现场 + 真账本**，因此留在装配包的测试里，不在这里重写一遍假实现。

## 六、文件与函数索引

### contract.go

| 类型 / 函数 | 签名 | 摘要 |
|---|---|---|
| `Kind` / `KindJob` `KindSubagent` `KindTeammate` | `type Kind string` | 层链的标注（描述性，不是分支判据） |
| `Scene` / `Result` / `Outcome` / `Ownership` / `Progress`（见 `progress.go`） | `type ... struct` | 现场 / 一轮结果 / 收尾结论 / 归属读数 |
| `OutcomeKind` + `OutcomeSettled` `OutcomeUncommitted` `OutcomeMergeBlocked` `OutcomeFailed` | `type OutcomeKind string` | 收尾分类的词汇表（三层唯一一份） |
| `Unit` | `interface` | 一层的**读数**：`Kind` / `ID` / `SessionPath` / `Policy` / `Owns` |
| `Lifecycle` | `interface` | 父实现的契约面：`Begin` / `Finish` / `Reclaim` / `Recover` / `AlreadySettled` / `Notice` |
| `Jobs` / `JobSubmitter` / `JobReader` / `JobController` / `JobSignals` | `interface` | 作业面四格 + 合成（`jobs.Manager` 结构上满足，编译期断言钉住） |
| `FinishPolicy` / `Immediate` / `AtTeamClose` | `interface` | 层间唯一的策略差异：什么时候回收（调的是同一个 `Reclaim`） |
| `Immediate.AfterFinish` | `func (Immediate) AfterFinish(ctx context.Context, lifecycle Lifecycle, u Unit) error` | 落定即回收（subagent） |
| `AtTeamClose.AfterFinish` | `func (AtTeamClose) AfterFinish(context.Context, Lifecycle, Unit) error` | 不做事：回收留给 team_close（teammate） |

### classify.go

| 函数 | 签名 | 摘要 |
|---|---|---|
| `ClassifyFinish` | `func ClassifyFinish(result Result, mergeErr error) Outcome` | 三层唯一一份收尾分类（顺序即语义） |
| `IsUncommittedChanges` / `IsMergeBlockedByMain` | `func IsUncommittedChanges(err error) bool` | 两个哨兵的判据（唯一一份） |
| `remedyFor` | `func remedyFor(kind OutcomeKind) string` | 每一类结论的处置办法（非落定必带） |
| `boundedTo` / `bounded` | `func boundedTo(text string, limit int) string` | 说明按 rune 裁到有界 |
| `Outcome.Settled` | `func (o Outcome) Settled() bool` | 这次收尾算不算落定（可进验收） |
| `Outcome.String` | `func (o Outcome) String() string` | 日志 / 看板投影（`kind: notice`） |

### session.go

| 函数 | 签名 | 摘要 |
|---|---|---|
| `SessionLedger` | `interface` | 会话记录端口（`*store/workunit.SessionStore` 结构上满足） |
| `Resume.Empty` | `func (r Resume) Empty() bool` | 这次回灌什么都没发生（正常读数） |
| `InFlight` | `func InFlight(status string) bool` | "记录说自己在跑"的唯一判据（词表引 `dto.SubAgent*`） |
| `RecoveryNote` | `func RecoveryNote(kind Kind, record storeworkunit.Record) string` | 恢复说明的唯一构建器（事实在前、动作在后，有界） |
| `StatusQueued` / `StatusRunning` | `const` | "在跑"子集（直接引契约枚举） |

### progress.go

| 函数 | 签名 | 摘要 |
|---|---|---|
| `EncodeStages` / `DecodeStages` | `func EncodeStages(stages []Stage) []byte` | 打点载荷的唯一一份编解码（空表 = 零值） |
| `ClipPreview` | `func ClipPreview(text string) string` | 预览裁剪的唯一一份实现（按 rune，三层转调） |
| `ProgressOf` | `func ProgressOf(kind Kind, record storeworkunit.Record) Progress` | 记录 → 进度读数的唯一一份折算 |
| `NewUnitReader` | `func NewUnitReader(ledger SessionLedger, projectID, mainSessionID string, kind Kind, owned func(storeworkunit.Record) bool) *UnitReader` | 建一层面向 nodeID 的读面（`owned` = 归属过滤） |
| `UnitReader.Read` | `func (r *UnitReader) Read(nodeID string) (Progress, bool, error)` | 读一件事的进度读数（无记录 = found=false） |
| `UnitReader.Records` / `Record` | `func (r *UnitReader) Records() ([]storeworkunit.Record, error)` | 原始记录清单 / 单条（层专有格只有这里读得到） |
| `UnitReader.List` | `func (r *UnitReader) List() ([]Progress, error)` | 本读面全部读数（按 NodeID 稳定排序） |

### ports.go

| 类型 | 签名 | 摘要 |
|---|---|---|
| `SceneFace` | `interface` | 现场端口：`BeginScene` / `MergeScene` / `ReleaseScene` / `AdoptScenes` / `SceneRegistered` |
| `UnitFace` | `interface` | 编排闸门 + 账本端口：`Owned` / `Settled` / `SettleUnit` / `ReclaimUnit` / `RecoverUnits` |
| `RecordFace` | `interface` | 会话记录端口：`Status` / `Readout` / `SaveRecord` / `SettleRecord` / `Clear` |

### lifecycle.go

| 函数 | 签名 | 摘要 |
|---|---|---|
| `NewHost` | `func NewHost(scenes SceneFace, units UnitFace, records RecordFace) *Host` | 构造（三格允许缺 = 宿主未装配） |
| `Host.Begin` | `func (h *Host) Begin(ctx context.Context, u Unit) (Scene, error)` | 建（或复用）现场；幂等；team 托管时顺手落"这一轮开始了" |
| `Host.AlreadySettled` | `func (h *Host) AlreadySettled(ctx context.Context, u Unit) (bool, error)` | **重入**的唯一判据（两层共用） |
| `Host.Finish` | `func (h *Host) Finish(ctx context.Context, u Unit, result Result, mergeErr error) (Outcome, error)` | 这一轮怎么结束：重入 → 合并一次 → 分类 → 按策略回收 |
| `Host.Reclaim` | `func (h *Host) Reclaim(ctx context.Context, u Unit) error` | 拆现场 + 清会话（+ team 侧回收作业）；唯一入口，幂等 |
| `Host.Recover` | `func (h *Host) Recover(ctx context.Context, u Unit) (Resume, error)` | 重启回灌：认领先于 Prune，按会话级粒度读回 |
| `Host.Notice` | `func (h *Host) Notice(outcome Outcome) string` | 把结论折成给人看的一行（非落定必带处置办法） |
| `Host.teamOwned` | `func (h *Host) teamOwned(ctx context.Context, u Unit) bool` | 唯一允许的"按层"判断：依据是归属读数，不是 `Kind` |

### 用例

| 文件 | 钉住什么 |
|---|---|
| `contract_test.go` | 收尾分类唯一一份 / 说明有界 / **层间差异只剩策略**（`TestFinishPolicyIsTheOnlyDifference`） |
| `session_test.go` | 会话账本的编译期断言 / 恢复说明陈述事实与下一步 / 空读数不算错误 |
| `progress_test.go` | 打点编解码往返与有界 / 折算只读不编造 / 按 nodeID 的读法与归属过滤 / 读面不许按层分支 |
| `progress_bench_test.go` | 读面五个基准（预览裁剪 / 编解码 / 折算 / 列表），供"读面变慢"时对照 |

## 文件与函数索引

> 由源码 doc 注释自动提取（首行摘要）；描述源码行为，与实现保持同步。
> 刷新方式：`python scripts/gen_core_readme_index.py`。

### classify.go

- `func IsUncommittedChanges(err error) bool` — IsUncommittedChanges 报告 err 是不是"现场收尾协议未执行"那一族（判据**唯一一份**）。
- `func IsMergeBlockedByMain(err error) bool` — IsMergeBlockedByMain 报告 err 是不是"合并被主工作区挡路"那一族（判据**唯一一份**）。
- `func ClassifyFinish(result Result, mergeErr error) Outcome` — ClassifyFinish 是三层**唯一一份**收尾分类：把"这一轮怎么结束的"归到四类之一。
- `func remedyFor(kind OutcomeKind) string` — remedyFor 返回该结论的处置办法（落定为空 —— 它走验收，不走处置）。
- `func boundedTo(text string, limit int) string` — boundedTo 把说明裁到有界长度（按 rune 裁，避免切断多字节字符）。
- `func bounded(text string) string` — bounded 把收尾说明裁到 Outcome 的长度上限。
- `func (o Outcome) Settled() bool` — Settled 报告一次收尾是否算"落定"（可以进验收）。
- `func (o Outcome) String() string` — String 便于日志与看板投影（`kind: notice`）。

### contract_test.go

- `func TestClassifyFinishIsTheOneClassification(t *testing.T)` — TestClassifyFinishIsTheOneClassification：收尾分类的唯一判据表。
- `func TestClassifyFinishNoticeIsBounded(t *testing.T)` — TestClassifyFinishNoticeIsBounded：说明必须有界。

### progress.go

- `func ClipPreview(text string) string` — ClipPreview 把一段正文压成有界的一行（按 rune 裁，避免切断多字节字符）。

### progress_test.go

- `func TestClipPreviewNormalizesAndTruncatesByRune(t *testing.T)`
