# kernel/dream

## 生态位

`kernel/dream` 是 Seelex 的**离线记忆巩固（Dream）核心领域包**，负责在空闲、定时或用户手动触发时，把已结束会话中的高价值知识提炼并安全归并到长期记忆账本（`store/memory`）。

主要调用方为应用层或调度装配层（如 `/dream` 命令处理器与后台巡检调度器），通过本包定义的 5 个窄端口注入具体实现，不反向依赖上层模块。

## 职责与非职责

- **职责**：
  1. 四道短路门禁（`G1` 开关与冷却 → `G2` 忙闲与空闲阈值 → `G3` 合格信号筛选与 `WindowHash` 幂等 → `G4` 排他租约锁）。
  2. 确定性信号裁剪（优先复用 `CompactFrames.Chapter2` + 尾窗；否则保留 `user` 消息、`assistant` 末尾结论段与 `ToolCalls` 名称状态，彻底跳过 `tool` output 正文与 `Reasoning`）。
  3. 确定性密钥守门（`ContainsSecret` 拦截 API Key、PAT、私钥块、Bearer Token、带密码 DSN）。
  4. 确定性归并裁决（无 `Evidence` 必拒、`pointer` 相对路径只读核验、**`observed` 永远不被 `inferred` 覆盖**、`inferred` 一律进 Inbox）。
  5. 预算封顶编排（单会话 ≤ 8k token、单批 ≤ `MaxCalls=8` / `MaxInputTokens=120k`，超限置 `Partial=true` 优雅收尾）。
- **非职责**：
  - 不直接读写磁盘上的 `memory.jsonl` 或 `state.json`/`dream.lock`（交由 `MemoryLedger` 与 `DreamStore` 端口）；
  - 不暴露主会话常用工具，也不在 `kernel/dream` 内做向量检索。

## 文件结构

| 文件 | 核心职责 |
|---|---|
| `ports.go` | 5 个窄端口（`SessionSource`、`MemoryLedger`、`DreamStore`、`Completer`、`PathChecker`）及领域值类型 |
| `gate.go` | `Gate.Evaluate` 四道短路门禁实现 |
| `extractor.go` | `ExtractSessionDigest`、`ComputeWindowHash` 确定性信号裁剪与哈希 |
| `secret_guard.go` | `ContainsSecret` 确定性凭证扫描 |
| `merger.go` | `MergeCandidates` 确定性归并裁决器 |
| `coordinator.go` | `Coordinator.RunCycle` / `InspectGate` 全流程编排与预算封顶 |
| `dream_test.go` / `extractor_test.go` / `merger_test.go` | 门禁矩阵、幂等、密钥守门、归并优先级、裁剪与预算截断单测 |

## 依赖方向

- **允许依赖**：标准库、`contract/dto`、`store/memory`（值类型与常量）。
- **禁止依赖**：`application/`、`backend/`、`boot/`、`gui/`、`store/dream`、`store/root`。

## 并发、安全与错误语义

- 并发互斥通过 `DreamStore.TryAcquireLease`（G4 门禁）保证同一作用域同一时刻至多一个写者，`RunCycle` 通过 `defer ReleaseLease` 释放。
- `OSPathChecker.Exists` 仅使用只读 `os.Stat`，并拦截绝对路径与 `..` 父目录逃逸。
- 首次提取即失败时直接返回错误且**不推进任何水位**；预算耗尽触发 `Partial=true` 时仅推进已处理完会话的 `ProcessedSessions`，不推进 `LastWindowHash`。

## Review 指南

1. `manual` 触发只能跳过 `G1` 与 `G2`，绝对不能跳过 `G3`（含 `WindowHash` 幂等与排除 `session_kind=="dream"`）和 `G4`（租约锁）。
2. `observed` 条目绝对不能被 `inferred` 候选覆盖；`inferred` 候选必须落入 Inbox。
3. 无 `Evidence` 或命中 `ContainsSecret` 的候选必须在 Go 裁决层直接拒收，不能依赖模型提示词自律。

## 测试与验证

```text
go test ./kernel/dream/... -count=1 -v
go vet ./kernel/dream/...
```

## 文件与函数索引

- `ports.go`
  - `(OSPathChecker).Exists(workDir, relPath string) bool` — 检查相对路径是否在工作区内存在且未逃逸。
- `secret_guard.go`
  - `ContainsSecret(text string) (bool, string)` — 确定性扫描常见凭证、私钥或带密码 DSN。
- `extractor.go`
  - `ExtractSessionDigest(transcript SessionTranscript, maxTokens int) (SessionDigest, error)` — 对单会话执行确定性信号裁剪与 token 封顶。
  - `ComputeWindowHash(digests []SessionDigest) string` — 对会话摘要集合计算顺序无关的窗口哈希。
- `gate.go`
  - `NewGate(sessions SessionSource, store DreamStore, now func() time.Time) *Gate` — 构造四道短路门禁评估器。
  - `(*Gate).Evaluate(ctx context.Context, target Target, trigger dto.DreamTrigger, cfg dto.DreamConfig, runID string, acquireLease bool) (GateResult, error)` — 按 G1→G4 顺序执行短路门禁。
- `merger.go`
  - `MergeCandidates(candidates []Candidate, existing []memory.Entry, target Target, dreamID string, checker PathChecker) MergePlan` — 执行纯 Go 确定性归并裁决。
- `coordinator.go`
  - `NewCoordinator(sessions SessionSource, ledger MemoryLedger, store DreamStore, completer Completer, checker PathChecker) *Coordinator` — 构造 Dream 编排协调器。
  - `(*Coordinator).InspectGate(ctx context.Context, target Target, trigger dto.DreamTrigger, cfg dto.DreamConfig) (dto.DreamGateDecision, error)` — 只读评估 G1→G3 门禁状态。
  - `(*Coordinator).RunCycle(ctx context.Context, target Target, trigger dto.DreamTrigger, cfg dto.DreamConfig) (dto.DreamRunReport, dto.DreamGateDecision, error)` — 执行完整的离线记忆巩固周期。

> v30（docs/arch/dots-v2-session-centric-im.md D2）：`Target.DotID` 在 Scope=dot 时非空——会话信号源据此把候选面收敛到 `dot:<dot_id>` 保留项目作用域（dots/<dot_id>/dots_message），绝不跨 Dot 串读；Dot 对话的巩固落点是 `dots/<dot_id>/{dots_memory,dream}/`。
