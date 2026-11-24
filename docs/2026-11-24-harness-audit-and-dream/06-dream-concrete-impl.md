# Dream 具体落地改动方案（面向真实代码的逐文件实施蓝图）

> 状态：**实施蓝图（未修改生产代码）**　日期：2026-11-24
>
> 定位：结合 [`docs/2026-11-24-harness-deepening/05-dream-design.md`](../2026-11-24-harness-deepening/05-dream-design.md) 的**「允许忘记 + 小切口可逆 + Evidence/Confidence/Inbox」**核心判断，与本仓库真实源码结构（`store/memory/memory.go`、`backend/tool/memory/memory.go`、`Seele/seelectx.QuickChat`、`backend/engine/schedule`、`boot/sessiondapp`）做**精确对齐**，给出可直接动手的逐文件 struct、接口、算法、接线点与红测清单。

---

## 0. 核心架构决策：为什么 M1 用 `QuickChat` 离线流水线，而不是起全量 ReAct 子代理？

对比两种执行形态后，**明确选择「Go 确定性编排 + `seelectx.QuickChat` 结构化提取」作为 V1 实现**（而不是上来就起一个带 7 把工具的跨进程 ReAct 子代理）：

| 维度 | 方案 A：Go 编排 + `QuickChat`（**推荐，V1 采用**） | 方案 B：跨进程 ReAct Subagent |
|---|---|---|
| **安全性与可控性** | **所有写盘、去重、`observed > inferred`、SecretGuard、配额剪枝全部由 Go 确定性代码执行**，模型只产出只读 JSON 候选，零越权写盘可能 | 依赖模型多轮工具调用自律，需扩展 Mandate 并承担 loop 失控风险 |
| **Token 成本** | 单次巩固固定 **1–3 次**无工具调用（~15k–30k input），成本可精确封顶 | 每次 ReAct 携带系统提示 + 工具 schema 多轮累加，成本高 3–5 倍 |
| **复用度** | `backend/engine/assemble/runtime_context.go:278` 已经在用 `seelectx.NewQuickChat(r.completer)` 做压缩器，**现成可复用** | 需改 `subsession_spawn.go` + `policy/mandate` + `SessionKind` 多处接线 |
| **可测性** | 注入一个 fake `QuickCompleter` 返回 JSON 即可毫秒级跑完 100% 逻辑单测 | 需起子进程或搭重型桩 |

> **唯一需要碰文件系统的核验**：对 `pointer` / `fact` 候选中提到的相对路径，Go 侧直接用只读 `os.Stat` 验证路径是否仍存在于工作区——**零额外 LLM 轮次，零写盘风险**。

---

## 1. 与现有源码的精确对齐（修正示意字段名）

核对 [`store/memory/memory.go:108-166`](../../store/memory/memory.go#L108-L166) 真实源码，现有长期记忆的真实结构如下（**已有 `project / global / dot` 三域**）：

- 现有 `Row`：`Seq`, `ID`, `Action` (`add|update|remove`), `Title`, `Body`, `Tags`, `Source`, `CreatedAt`
- 现有 `Entry`：`ID`, `Title`, `Body`, `Tags`, `Source`, `Seq`, `CreatedAt`, `UpdatedAt`
- 现有 `Change`：`Scope`, `ID`, `Action`, `Title`, `Body`, `Tags`, `Source`
- 现有硬上限：`MaxEntries = 200`、`MaxFoldRows = 4000`、`MaxBodyBytes = 8192`、`MaxSourceBytes = 200`

因此，**不需要重造 `MemoryRow`**，只需在真实 `Row` / `Entry` / `Change` 上追加全 `omitempty` 可选字段即可 100% 向后兼容旧账本。

---

## 2. 逐文件具体改动清单（按实现顺序）

### 改动 1：`store/memory/memory.go`（扩展真实结构 + Inbox 确定性渲染）

**改动位置**：[`store/memory/memory.go:107-167`](../../store/memory/memory.go#L107-L167) 及 `Fold()` / `Render()`。

```go
// 新增封闭词表（全部可选，空值 = 传统会话手工写入，向后 100% 兼容）
const (
    OriginSession = "session"
    OriginDream   = "dream"

    ConfidenceObserved = "observed" // 原文可引用，直接生效
    ConfidenceInferred = "inferred" // 推断项，进 MEMORY.md 待确认区（Inbox）

    KindFact       = "fact"
    KindDecision   = "decision"
    KindPreference = "preference"
    KindGotcha     = "gotcha"
    KindPointer    = "pointer"
)

// Evidence 钉住每条 Dream 记忆的原始出处（无 Evidence 的 Dream 候选禁止入库）。
type Evidence struct {
    SessionID string `json:"session_id"`
    FromTurn  int    `json:"from_turn"`
    ToTurn    int    `json:"to_turn"`
    Quote     string `json:"quote"` // ≤200 rune，写入前由 Validate 校验
}
```

在现有 `Row`（L108）、`Entry`（L128）、`Change`（L158）末尾**仅追加**以下 `omitempty` 字段：

```go
    Origin     string     `json:"origin,omitempty"`     // "" | "session" | "dream"
    DreamID    string     `json:"dream_id,omitempty"`   // 归属哪一次 Dream（用于整批回滚）
    Kind       string     `json:"kind,omitempty"`       // fact|decision|preference|gotcha|pointer
    Confidence string     `json:"confidence,omitempty"` // "" | "observed" | "inferred"
    Evidence   []Evidence `json:"evidence,omitempty"`
```

**`Render(scope string, entries []Entry) string` 确定性分区规则**（保持 `TestRenderIsByteStable` 全绿）：
1. 有效条目（`Confidence != ConfidenceInferred`）按原样按 `ID` 升序渲染在主区块；
2. 推断条目（`Confidence == ConfidenceInferred`）统一渲染在末尾 `## 待确认（Dream 推断，未生效）` 分区，同样按 `ID` 升序、**绝不输出时间戳或绝对路径**；
3. `Search(state, query, limit)` 默认过滤 `Confidence == ConfidenceInferred`（避免未经确认的推断污染召回），除非显式传 `includeInbox`。

---

### 改动 2：`store/memory/dream_ops.go`（新增，约 160 行：整批回滚 + 账本压实）

1. **`RollbackDream(baseDir, scope, dreamID string) (RollbackReceipt, error)`**：
   - 加 `lockFor(ledger)` 锁，读全量 `rows`；
   - 找出所有 `row.DreamID == dreamID` 涉及的唯一 `ID` 集合（按 ID 升序处理，保证确定性）；
   - 对每个 `id` 向前扫描它**在本次 `dreamID` 之前的最后一条有效状态**：
     - 若之前不存在（本次是 `add`）→ 追加一条 `ActionRemove` 行（`Source: "rollback:" + dreamID`）；
     - 若之前存在（本次是 `update` 或 `remove`）→ 追加一条 `ActionUpdate`（或 `ActionAdd` 若刚被 remove）行，**逐字段恢复之前那条的 `Title/Body/Tags/Source/Kind/Confidence/Evidence`**（`Source: "rollback:" + dreamID`）；
   - 重折叠并 `WriteAtomic(MEMORY.md)`。**绝不物理删除任何一行**，完整保留审计链。
2. **`CompactLedger(baseDir, scope string) (CompactReceipt, error)`**：
   - 解决 `MaxFoldRows = 4000` 满后卡死问题：当 `len(rows) > 3200`（80% 水位）时调用；
   - 先算压实前 `beforeMD := Render(scope, entries)`；
   - 将旧 `memory.jsonl` 复制/重命名为 `memory.jsonl.<YYYYMMDD-HHMMSS>.archive`；
   - 把当前折叠后的 `entries`（按 ID 升序）以 `Seq = 1..N`、`Action = ActionAdd` 原子写入新 `memory.jsonl`；
   - 断言压实后 `Render(scope, reFolded) == beforeMD`（**逐字节恒等守门**），不等则返回 error 并回退旧文件。

---

### 改动 3：`store/dream/`（新建独立叶子包，遵守 `AGENTS.md` §10 铁律）

> 依赖约束：**仅允许 import 标准库 + `store/root`**；严禁在 `store/` 根包或 `sessionstore.go` 上加任何方法。

落点路径（完全镜像 `store/memory` 的三域布局，互不碰撞）：
- `project`：`<项目根>/.seelex/dream/project/{state.json, dream.lock, runs/<dream_id>/{run.json, report.md}}`
- `global`：`<数据根>/dream/global/{state.json, dream.lock, runs/<dream_id>/...}`
- `dot`：`<数据根>/dots/<dot_id>/dream/{state.json, dream.lock, runs/<dream_id>/...}`

文件清单：
1. **`store/dream/state.go`**：
   ```go
   type SessionMark struct {
       SessionID   string    `json:"session_id"`
       HeadSeq     uint64    `json:"head_seq"`
       ContentHash string    `json:"content_hash"`
       ProcessedAt time.Time `json:"processed_at"`
       DreamID     string    `json:"dream_id"`
   }
   type State struct {
       Scope             string                 `json:"scope"`
       LastSuccessAt     time.Time              `json:"last_success_at,omitempty"`
       LastWindowHash    string                 `json:"last_window_hash,omitempty"`
       WatermarkTS       time.Time              `json:"watermark_ts,omitempty"`
       ProcessedSessions map[string]SessionMark `json:"processed_sessions,omitempty"`
   }
   ```
   提供 `LoadState(baseDir, scope)`（文件不存在返回零值 `State`，遵循 `docs/arch/absent-state-reads.md` 空值档）与 `SaveStateAtomic(baseDir, scope, state)`（调用 `storeroot.WriteAtomic`）。
2. **`store/dream/lease.go`**：
   - `TryAcquireLease(baseDir, scope, runID string, ttl time.Duration) (Lease, bool, error)`：
     - 使用 `os.OpenFile(lockPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)` 原子抢锁；
     - 若文件已存在：读入旧 `Lease{RunID, PID, ExpiresAt}`，若 `now.After(ExpiresAt)` 或 `pidAlive(old.PID) == false`（Windows 用 `OpenProcess` / Unix 用 `kill(pid, 0)`），则先删死锁再重试一次 `O_EXCL`；否则返回 `(Lease{}, false, nil)`。
   - `ReleaseLease(lease Lease) error`：仅当磁盘上锁文件的 `RunID == lease.RunID` 时才删除（防误删他人刚接管的锁）。
3. **`store/dream/report.go`**：原子写出 `runs/<dream_id>/run.json` 与人读 `report.md`（列出扫描会话、新增/更新/淘汰/进 Inbox/跳过的逐条理由与一键回滚命令）。

---

### 改动 4：`contract/dto/dream.go`（零依赖契约层）

定义对外稳定的 DTO 与封闭词表：
- `DreamTrigger`：`manual` | `scheduled` | `idle_auto`
- `DreamConfig`：`Enabled bool`（默认 `false`）、`Cooldown time.Duration`（默认 `24h`）、`IdleThreshold time.Duration`（默认 `15m`）、`MinSessions int`（默认 `5`）、`MinUserTurns int`（默认 `20`）、`MaxSessionsPerRun int`（默认 `5`，上限 `20`）、`MaxCalls int`（默认 `8`）、`MaxInputTokens int`（默认 `120_000`）、`MaxSessionTokens int`（默认 `8_000`）、`AccountOverride string`（可选低价模型账号）
- `DreamGateDecision`：`Allow bool`、`Reason string`（`disabled` / `waiting_cooldown` / `scope_busy` / `waiting_idle` / `insufficient_signal` / `window_already_processed` / `lease_held`）、`PendingSessions int`、`NextEligibleAt time.Time`
- `DreamRunReport`：`DreamID`、`Scope`、`Trigger`、`WindowHash`、`Sessions []string`、`Partial bool`、`Added []string`、`Updated []string`、`Inbox []string`、`Removed []string`、`Skipped []DreamSkipItem`、`UsedCalls int`、`UsedTokens int`、`DurationMS int64`、`ReportPath string`、`Rollbacked bool`

---

### 改动 5：`kernel/dream/`（核心领域包，纯接口驱动）

| 文件 | 行数预估 | 核心职责与精确算法 |
|---|---:|---|
| `ports.go` | ~70 | 定义 5 个窄端口：`SessionSource`（只读列候选会话 + 读裁剪后事件）、`MemoryLedger`（复用 `store/memory`）、`DreamStore`（复用 `store/dream`）、`Completer`（复用 `seelectx.QuickChat`）、`PathChecker`（只读 `os.Stat` 验证工作区路径） |
| `gate.go` | ~110 | **四道短路门禁** `EvaluateGate(ctx, target, trigger)`：<br>① `G1` 开关 + `24h` 冷却（`manual` 跳过）<br>② `G2` 活跃/待审批会话 == 0 且空闲 `≥15m`（`manual` 跳过）<br>③ `G3` 拉取未处理或 `content_hash` 已变化的合格会话（**过滤空会话与 `session_kind=="dream"`**）；检查 `WindowHash != state.LastWindowHash`（**幂等早退**）<br>④ `G4` 抢占 `dream.lock` 租约（任何触发都不可跳过） |
| `extractor.go` | ~180 | **确定性信号裁剪器** `ExtractSessionDigest(events, maxTokens=8000)`：<br>• 若有 `CompactStack` 帧：取各帧 `Chapter2` + 尾窗未压缩轮；<br>• 无压缩帧：保留全部 `user` 消息 + 每轮 `assistant` 末尾结论段 + 工具调用 `name + ok/err`（**彻底跳过 tool output 正文与 `reasoning_content`**，直接砍掉 ~90% 无效字节）；<br>• 计算确定性 `ContentHash = sha256(normalized_digest)` 与 `WindowHash = sha256(sorted(sid:head:hash))` |
| `secret_guard.go` | ~65 | **确定性密钥守门** `ContainsSecret(text string) (bool, string)`：匹配 `sk-[A-Za-z0-9_-]{16,}`、`ghp_[A-Za-z0-9]{20,}`、`AIza[0-9A-Za-z_-]{20,}`、`BEGIN .* PRIVATE KEY`、`Bearer [A-Za-z0-9._-]{20,}`、`dsn://user:pass@` 等；命中即硬拒并记 `Skipped{Reason: "secret_detected"}` |
| `merger.go` | ~170 | **确定性归并裁决器**（核心纪律写死在 Go 代码里）：<br>1. `len(c.Evidence) == 0` → `skip("missing_evidence")`<br>2. `ContainsSecret(c.Title + c.Body)` → `skip("secret_detected")`<br>3. 若 `c.Kind == pointer` 且包含相对路径，`PathChecker.Exists(path) == false` → `skip("path_not_found")`<br>4. 查找既有条目（先按归一化 `ID`，再按 `Tags + Title` 高相似度匹配）：<br>   • **硬规则**：`existing.Confidence == observed && c.Confidence == inferred` → `skip("inferred_cannot_override_observed")`<br>   • 正文等价 → `skip("duplicate")`<br>   • `c.Confidence == inferred` → 强制以 `Confidence=inferred` 写入 Inbox 区，绝不直接覆盖生效区<br>   • `c.Confidence == observed && c.Salience >= 0.65` → `ActionAdd` 或 `ActionUpdate`（带 `Origin="dream"`, `DreamID`） |
| `coordinator.go` | ~200 | 串联全流程：预算计数器（`UsedCalls <= MaxCalls`、`UsedTokens <= MaxInputTokens`，超预算设 `Partial=true` 优雅收尾并仅推进已处理完的会话水位）→ 调 `store/memory.Apply` → 若 `Rows > 3200` 调 `CompactLedger` → 写 `report.md + run.json` → 原子更新 `state.json` → 释放租约 |

---

### 改动 6：`kernel/prompt/assets/assets/dream/extract.md`（约 45 行，高信噪比提取提示词）

```markdown
You are Seelex's offline memory consolidator.
Your job is NOT to remember everything — it is to rescue only high-value knowledge so future sessions can safely forget raw history.

Input:
1. Existing memory index (id, kind, confidence, title) for scope={{.Scope}}.
2. Compacted digests of {{.SessionCount}} finished sessions.

Output STRICT JSON array of candidates (empty [] if nothing worth keeping):
[
  {
    "id": "lowercase-kebab-anchor",
    "kind": "gotcha | decision | preference | fact | pointer",
    "confidence": "observed | inferred",
    "salience": 0.0,
    "title": "<=120 chars summary",
    "body": "<=400 chars: conclusion + WHY + impact. Use absolute dates ({{.Today}}), never 'yesterday'.",
    "tags": ["tag1", "tag2"],
    "evidence": [{"session_id": "...", "from_turn": 1, "to_turn": 2, "quote": "<=200 chars verbatim"}]
  }
]

Rules:
- Reuse an existing `id` when updating/superseding an already-recorded topic.
- Prioritize `gotcha` (traps that would be hit again) and `decision` (with WHY).
- NEVER output secrets/tokens/passwords, transient task TODOs, or fragile line numbers.
- Every candidate MUST include at least one verbatim `evidence` quote.
```

---

### 改动 7：装配接线点（最小改动面）

1. **`boot/sessiondapp/tools.go`**（L290 `RegisterMemoryTools` 旁）：
   - M1 注册两把轻量运维工具（或在 `/dream` 斜杠命令层暴露，不强塞进默认主会话 83 工具面！）：
     - `/dream`（手动触发当前工作区 `project` 作用域巩固，支持 `/dream --scope=global`、`/dream --dry-run`）；
     - `/dream rollback <dream_id>`（整批回滚并输出回滚回执）；
     - `/dream status`（查看四道门禁当前状态与最近 5 次报告路径）。
   > **刻意不把 `dream_run` 暴露给主会话 LLM 自动调用**：防止模型在聊到一半时自己调 `dream_run` 陷入额外开销；用户主动 `/dream` 或后台定时器才是唯一合法触发源。
2. **`backend/engine/schedule/schedule.go`**（M2 阶段）：注册一个内置只读 tick（默认每 `5m` 对活跃工作区调一次 `dreamCoord.RunCycle(ctx, target, dto.DreamTriggerScheduled)`，绝大部分时候在 G1/G2 1ms 内短路退出）。
3. **`wiring/config/`**：新增 `dream.enabled`（默认 `false`）、`dream.account`（可选指定低价模型账号）、`dream.cooldown`、`dream.min_sessions` 配置项。

---

## 3. 分阶段交付计划（严格防膨胀）

| 阶段 | 范围 | 验收标准（硬门禁） |
|---|---|---|
| **M1（首发最小闭环）** | `store/memory` 字段扩展 + `dream_ops.go` + `store/dream` + `kernel/dream` + `/dream` 手动命令（含 `--dry-run` 与 `rollback`） | 1. 同窗口跑 2 次，第 2 次 `len(Applied) == 0`；<br>2. `RollbackDream` 后 `MEMORY.md` 逐字节回到执行前；<br>3. `TestRenderIsByteStable` 与全部 `store/memory` 旧测试无回归；<br>4. 不改主会话 `assembler.go` 一行代码 |
| **M2（定时 + 可观测）** | 接入 `backend/engine/schedule` 周期巡检 + `dream_state.json` 冷却/信号门 + GUI 状态栏「昨夜巩固了 N 条」（`A17`）+ 审计弹窗一键回滚 | 1. 默认 `dream.enabled=false`；开启后冷却期内 0 次 LLM 调用；<br>2. GUI 可见最近巩固摘要并可一键回滚 |
| **M3（空闲自动 + 三域全开）** | 接入 `sessiond` 空闲检测（G2）+ `global` 跨项目偏好升格 + `dot` 独立域巩固 | 1. 活跃会话中绝不触发；<br>2. `project / global / dot` 四实例并发零串写；<br>3. 超预算（`MaxCalls=8` / `MaxInputTokens=120k`）干净停在 `Partial=true` |

---

## 4. 必须先红后绿的 6 条核心单测

1. **`TestDreamIdempotentSameWindow`**：对同一批 5 个模拟会话连续跑两次 `RunCycle`，断言第 1 次 `len(Added) > 0`，第 2 次 `Reason == "window_already_processed"` 且 `len(Added) == 0`。
2. **`TestDreamObservedNeverOverriddenByInferred`**：先写入一条 `Confidence=observed` 的记忆 `id=build-tags`，再让 Dream 产出同 ID 的 `Confidence=inferred` 候选，断言被 `skip("inferred_cannot_override_observed")`，原条目字节不变。
3. **`TestDreamRollbackRestoresExactMarkdownBytes`**：记录执行前 `MEMORY.md` SHA-256 → 跑一次含 `add` + `update` + `remove` 的 Dream → 调 `RollbackDream(dreamID)` → 断言 `MEMORY.md` SHA-256 与执行前**完全一致**，且 `memory.jsonl` 行数只增不减。
4. **`TestDreamSecretGuardBlocksCredentials`**：注入含 `sk-proj-...`、`ghp_...`、`BEGIN PRIVATE KEY` 的候选，断言 100% 落入 `Skipped` 且账本无任何新增行。
5. **`TestDreamLeaseMutualExclusionAndDeadPIDRecovery`**：16 goroutine 并发抢同一作用域租约仅 1 胜出；写入一个已退出 PID 的锁文件后断言下一次抢锁成功回收。
6. **`TestDreamCompactLedgerPreservesRenderBytes`**：向账本追加 3,400 次 `update` 触发 `CompactLedger`，断言归档文件生成、新账本行数降至 `len(Entries)`，且压实前后 `MEMORY.md` 逐字节完全一致。

---

## 5. 明确「别做的事」（防第七轮重构）

1. **别引入向量库 / Embedding / SQLite**：`store/memory` 现有的 JSONL + 词法 2-gram 检索（`store/memory/search.go`）已足够覆盖 200 条精选记忆，引入向量库只会制造双事实源与跨平台编译负担。
2. **别把 `dream_run` 注册成主会话模型的常用工具**：主会话不需要自己决定什么时候做梦，保持工具面干净（对应 `01-context-hygiene`）。
3. **别在 `store/` 根包或 `sessionstore.go` 上加任何 Dream 方法**：Dream 状态与租约严格留在独立叶子包 `store/dream/`。
4. **别在 M1 就默认开启后台自动扣费**：必须先通过 M1 手动 `/dream` 验证提炼质量、回滚与成本上限，再在 M2/M3 灰度放开自动触发。
5. **别把未经确认的 `inferred` 记忆直接塞进默认检索结果**：必须经 Inbox 区隔，防止模型幻觉自我强化。
