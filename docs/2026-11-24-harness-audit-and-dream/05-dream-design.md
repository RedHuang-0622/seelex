# Dream：空闲期记忆巩固机制详细设计

> 状态：**设计提案（未修改任何生产代码）**　决策日期：2026-11-24
>
> 适用范围：回答三个核心工程问题——**什么时候 Dream（触发时机与门禁）**、**怎么 Dream（执行架构与四阶段流水线）**、**Dream 的范围是什么（三域隔离、内容边界与成本上限）**。
>
> 关联既有事实源：[`store/memory/README.md`](../../store/memory/README.md)、[`docs/arch/permission-model-v2.md`](../arch/permission-model-v2.md)、[`docs/arch/dots-storage-jurisdiction.md`](../arch/dots-storage-jurisdiction.md)、[`docs/arch/context-prefix-stability-l1.md`](../arch/context-prefix-stability-l1.md)、[`backend/engine/schedule/schedule.go`](../../backend/engine/schedule/schedule.go)、[`boot/sessiondapp/subsession_spawn.go`](../../boot/sessiondapp/subsession_spawn.go)。

---

## 0. 工程纪律（本设计的硬约束）

1. **契约先行（AGENTS.md §9）**：先在 `contract/dto` 定义 Dream 配置、状态快照、运行报告与事件 DTO，再由消费方定义窄端口；禁止把内部实现 struct 泄漏进契约层。
2. **单一实现（AGENTS.md §8）**：
   - 长期记忆存储**唯一复用 `store/memory`**（追加式 `memory.jsonl` + 确定性 `MEMORY.md`），禁止另造第二套记忆文件格式；
   - 后台子进程执行**唯一复用 `boot/sessiondapp` 跨进程 Subagent 机制**，禁止在主进程内硬起野 goroutine 调 LLM；
   - 权限裁决**唯一复用 `permission-model-v2` 不可改 Mandate**，禁止为 Dream 写特例 `if role == "dream"` 分支。
3. **Store DDD 边界（AGENTS.md §10）**：Dream 自身的水位与租约存储独立成叶子包 `store/dream/`（仅依赖标准库与 `store/root`），**严禁**在 `store/` 根包、`Router`、`sessionstore.go` 或 `SessionGranularStore` 上新增任何方法。
4. **零热路径侵入与零 KV-Cache 污染**：Dream 只在后台异步运行；不向活跃会话的 `WorkingHistory` 或 `memory_update` 纪元表插队；`store/memory` 的 `MEMORY.md` 保持确定性渲染，只在下一新会话或工具按需检索时可见。
5. **先红后绿**：每个里程碑先提交失败的契约/门禁测试（触发门禁、租约互斥、越权拦截、防递归自梦、脱敏拒写），再落生产实现。
6. **默认保守、不破坏用户数据**：功能通过 `wiring/config` 开关控制（初始默认 `dream.enabled = false` 灰度，稳定后可改默认开启）；所有记忆变更通过 `store/memory` 追加写入，保留完整审计历史，任何误写均可回滚。

---

## 1. 灵感来源、目标模型与落地方式

### 1.1 外部灵感来源

| 来源 | 核心机制 | Seelex 采纳什么 / 刻意改掉什么 |
|---|---|---|
| **Claude Code Auto-Dream** | 四阶段睡眠巩固（Orient → Gather → Consolidate → Prune & Index）；基于时间冷却 + 会话计数 + 文件锁的三重低成本门禁；只读扫描会话日志并维护索引化的 `MEMORY.md` | **采纳**：廉价前置门禁顺序（先判时间与计数，最后抢锁）、四阶段提示词与工作流、绝对日期规范化。<br>**改进**：Seelex 已有结构化 `store/memory`（带 ID、Tags、Seq、确定性渲染），不需要模型手拼 Markdown 文件，直接通过 `memory_write` / `memory_delete` 落账本，杜绝格式破坏。 |
| **Letta / MemGPT Sleep-time Compute** | 将「推理期记忆整理」从主对话热路径剥离到空闲期异步计算，用空闲算力换主会话更低延迟与更高信噪比 | **采纳**：空闲期检测（Idle Gate）+ 独立低成本模型路由（可配置轻量账号跑 Dream）。<br>**改进**：不引入向量库与复杂图数据库，保持与 `store/memory` 词法检索同源。 |
| **Seelex 既有架构（`permission-model-v2` + `dots-storage-jurisdiction`）** | 不可改派工单 Mandate（零审批卡）、`project / global / dot` 三域物理隔离 | **采纳**：Dream 是 `Sandbox=ReadOnly + Approval=Never + 显式工具白名单` 的标准委派子代理，完全服从三域管辖边界。 |

### 1.2 目标领域模型（愿景）

**一句话定位**：Dream 是 Seelex 在**系统空闲时自动唤醒的只读记忆整理师**——它定期回看近期结束的会话轨迹，将散落的工程决策、踩坑经验与用户偏好提炼、去重、纠偏并沉淀到 `store/memory` 长期账本，同时清理过时条目，让未来的新会话「越用越懂项目、越用越懂你」，且全程不打扰用户、不污染主会话前缀缓存。

#### 核心三问总览

```text
┌─────────────────────────────────────────────────────────────────────────┐
│  1. 什么时候 Dream（When）                                               │
│     自动触发 = 4 道短路门禁全通过（冷却 ≥ 24h → 空闲 ≥ 15m → 新会话 ≥ 5   │
│                → 抢占 scope 租约锁）                                     │
│     手动触发 = 用户执行 /dream 或点击 GUI「整理记忆」（绕过冷却与空闲门） │
├─────────────────────────────────────────────────────────────────────────┤
│  2. 怎么 Dream（How）                                                    │
│     跨进程 Ephemeral Subagent + 只读沙箱 Mandate（仅放行 read/grep +      │
│     memory_write/delete）按 4 阶段执行：                                 │
│     [1.Orient 盘点] → [2.Gather 采信号] → [3.Consolidate 合并纠偏]       │
│     → [4.Prune & Commit 剪枝与推进水位]                                  │
├─────────────────────────────────────────────────────────────────────────┤
│  3. Dream 的范围是什么（Scope）                                          │
│     三域严格物理隔离：project（按工作区）| global（跨项目）| dot（按Dot） │
│     只写不可再推导事实（决策/不变式/踩坑/偏好），严禁代码符号与密钥       │
│     单次硬上限：≤20 会话 / ≤40k 输入 / ≤15 轮 / ≤25 写操作 / ≤5 分钟     │
└─────────────────────────────────────────────────────────────────────────┘
```

#### 问题一：什么时候 Dream（触发时机与四道门禁）

触发检测挂在常驻调度循环（复用 `backend/engine/schedule` 或 `sessiond` 周期巡检，默认每 `5m` 轻检一次），按**从最廉价到最昂贵**的顺序执行 4 道短路门禁（前 3 道纯内存/单文件 stat，零 LLM 调用）：

| 顺序 | 门禁名称 | 默认判据（可配置） | 目的 | 手动 `/dream` 是否跳过 |
|---|---|---|---|---|
| **G1** | **开关与冷却门（Time Gate）** | `dream.enabled == true` 且 `now - state.last_success_at >= 24h` | 防止高频反复整理浪费 token | 可跳过冷却期 |
| **G2** | **空闲门（Idle Gate）** | 目标作用域内 **0 个活跃/流式/待审批会话**，且 `now - last_session_activity >= 15m` | 绝不与用户抢 API 限流/CPU，绝不在用户刚停顿思考时介入 | 可跳过（只要无写入冲突） |
| **G3** | **信号量门（Delta Gate）** | 自 `state.watermark` 以来，新增**合格已结束会话数 ≥ 5**（或累计新增实质用户轮次 ≥ 20） | 没干什么新活就不做无意义的空转 | 至少有 1 条未处理会话才跑 |
| **G4** | **独占租约门（Lease Lock Gate）** | 原子创建/续约 `<scope_dir>/dream.lock`（含 `pid`、`run_id`、`expires_at = now + 30m`） | 防止多进程/定时与手动并发写同一作用域 | **不可跳过**（强互斥） |

> **什么算「合格会话」？**
> - 必须已进入稳定态（非运行中、非等待审批）；
> - 至少包含 1 轮有效助手输出或工具调用；
> - **强排除**：`session_kind == "dream"` 的历史 Dream 子会话（**彻底杜绝「梦中做梦」的无限递归**）以及被立即取消的空会话。

#### 问题二：怎么 Dream（四阶段巩固流水线）

1. **执行隔离**：主进程 `kernel/dream.Coordinator` 通过门禁后，向 `boot/sessiondapp` 派发一个 `ephemeral` 跨进程子代理（标记 `session_kind = "dream"`，不进入主侧栏会话列表，可在后台任务/Dream 审计日志中回看）。
2. **不可改权限 Mandate**：
   - `SandboxMode = ReadOnly`（物理禁止修改工作区代码、禁止 `bash`、禁止 `computer_*`、禁止出网）；
   - `ApprovalPolicy = Never`（后台静默运行，零审批卡）；
   - **显式工具白名单（共 7 个工具）**：`read_file`、`grep`、`list_dir`（仅用于核验旧记忆是否与当前代码矛盾）、`memory_search`、`memory_read`、`memory_write`、`memory_delete`（且 `scope` 参数被 Mandate 硬绑定为本次目标作用域，跨作用域写入直接返回 `Deny`）。
3. **信号提取策略（防上下文爆炸）**：
   - **绝不把 20 个原始 200k transcript 塞给模型**！
   - `kernel/dream/extractor.go` 在启动子代理前，先用确定性 Go 代码从目标会话提取**紧凑信号包（Signal Digest，硬上限 30k tokens）**：
     - 若会话存在 `CompactStack` 压缩帧 → 优先取各帧 `Chapter2` 摘要 + 尾窗未压缩轮次；
     - 若无压缩帧 → 提取用户消息、最终助手结论、包含错误/重试的工具结果摘要、以及用户显式纠偏句（如"不要…"、"改成…"、"记住…"）；
     - 剥离大段源码贴片、base64 图片与超长 stdout。
4. **四阶段提示词协议**（落盘于 `kernel/prompt/assets/assets/dream/consolidate.md`，支持外部覆盖）：
   - **Phase 1 — Orient**：阅读当前作用域折叠后的 `MEMORY.md` 全文及配额余量（如 `142 / 200 entries`），盘点已有条目 ID 与主题分布；
   - **Phase 2 — Gather Signal**：通读本次提供的增量会话信号包，识别跨轮次反复出现的决策、踩坑、架构约束与用户纠正；
   - **Phase 3 — Consolidate**：
     - 若候选事实涉及特定文件/模块，先用 `read_file`/`grep` 核验当前代码是否仍成立（防止把已删除的历史方案当现行事实写入）；
     - 优先 `memory_write(action="update", id=...)` 合并进已有同主题条目，避免碎片化；仅当确属新主题时 `add`；
     - 相对时间一律改写为绝对 ISO 日期（如 `2026-11-24`）；
   - **Phase 4 — Prune & Summary**：
     - 当 `entries > 170`（85% 水位）时，主动合并相似条目并 `memory_delete` 已过时/被代码变更推翻的条目；
     - 输出结构化 JSON 结项摘要（`added_ids`、`updated_ids`、`removed_ids`、`skipped_reason`），由宿主验证并推进水位。
5. **账本行数压实（Compaction of `memory.jsonl`）**：
   - `store/memory` 的 `MaxFoldRows = 4000`（`store/memory/memory.go:95`）。当 Dream 结项后检测到 `ledger_rows > 3200`（80% 阈值），由宿主代码（非 LLM）执行一次**确定性账本快照归档**：把旧 `memory.jsonl` 原子重命名为 `memory.jsonl.<timestamp>.archive`，再把当前折叠终态逐条写为新的精简 `memory.jsonl`，`MEMORY.md` 逐字节不变。

#### 问题三：Dream 的范围是什么（三域隔离、内容与成本边界）

##### A. 作用域隔离矩阵（完全对齐 `store/memory` 三域）

| 作用域 | 输入信号源（只读） | 输出写入落点（唯一） | 隔离规则 | 典型沉淀内容 |
|---|---|---|---|---|
| **`project`** | 仅绑定到该 `workspace_id` 的主会话 + 已验收 Subagent 摘要 | `<项目根>/.seelex/memory/project/` | **按项目根严格隔离**；禁止读取其他工作区会话 | 项目架构决策与理由、构建/测试环境坑点、模块不变式、被否决的设计方案 |
| **`global`** | 跨项目所有主会话的「用户偏好/工具链」信号摘要（脱敏项目细节） | `<数据根>/memory/global/` | 不写具体仓库私有业务；仅当偏好在 **≥2 个会话**重复出现或用户显式声明时才升格写入 | 用户回复风格偏好、常用操作系统/Shell 事实、个人通用工程纪律 |
| **`dot`** | 仅归属该 `dot_id` 的 Dot 对话会话 | `<数据根>/dots/<dot_id>/dots_memory/` | **最高隔离级别**（遵循 `dots-storage-jurisdiction.md`）：绝不读主会话、绝不向 `project`/`global` 泄漏 | 该 Dot 专属人格/联系人上下文、领域长期事实 |

##### B. 内容准入与禁区（Write Guard）

| 类别 | 准入规则 | 强制拦截手段 |
|---|---|---|
| **✅ 必须保留** | ① 决策 + 理由（Why）；② 不可从代码静态推导的运行/实验事实；③ 被拒绝的方案与原因；④ 模块不变式与踩坑；⑤ 用户显式纠正的协作偏好 | 提示词正向引导 + `source` 字段强制注明来源 `session_id` 与日期 |
| **❌ 严禁写入** | ① 纯代码事实（函数在哪一行、有哪些字段——代码随时会变，应现读）；② 一次性任务状态/临时待办；③ 密钥/Token/DSN/私钥/个人敏感凭据；④ Dream 自身的运行记录 | 宿主在 `memory_write` 拦截层做**确定性正则密钥扫描**（命中 `sk-`、`ghp_`、`BEGIN PRIVATE KEY` 等直接拒绝并返回脱敏提示） |

##### C. 成本与资源红线

- 单次扫描上限：`MaxSessionsPerRun = 20`（超出则按时间顺序分批推进水位，下次再续）；
- 单次信号包预算：`MaxSignalTokens = 30,000`；
- 子代理执行上限：`MaxLoops = 15`、`MaxOpsPerRun = 25`（单次最多 25 次 `memory_write`/`memory_delete`）、`Timeout = 5m`；
- 账号路由：支持 `dream.account` 配置独立低价模型（如 Haiku / DeepSeek-Chat / Flash），默认回退当前主账号；
- **用户抢占优先**：若 Dream 运行期间用户发起了前台会话，不强杀已近尾声的巩固（因其跨进程且不锁主会话），但通过低优先级/可配置 `cancel_on_user_active` 避免抢占并发配额。

---

### 1.3 需要达到的效果（可验收口径）

1. **触发可解释**：任意时刻查询 `DreamStatus(scope)` 都能明确返回当前处于哪个门禁（如 `waiting_cooldown` / `waiting_idle` / `waiting_sessions(3/5)` / `running` / `completed`），无黑盒行为。
2. **零主链路损耗**：主会话发送消息的 P99 延迟、KV-Cache `prefix_key` 均不受 Dream 运行影响（0 次因 Dream 触发前缀失效）。
3. **严防递归与并发**：Dream 子会话永不计入下次触发计数；双进程同时触发同一作用域时，严格只有一个拿到租约，另一个干净跳过。
4. **越权即拒**：Dream 子代理尝试调用 `write_file`、`bash`、或向非目标 `scope` 写记忆时，100% 被 `permission-model-v2` Mandate 拒绝且不弹任何审批卡。
5. **崩溃可恢复且幂等**：在 Phase 3 中途杀掉 Dream 子进程后，租约过期可自动回收；下次重跑不会推进丢数据的水位，也不会制造重复 ID 条目。
6. **账本永不撑爆**：`memory.jsonl` 达到 80% `MaxFoldRows` 时自动安全归档压实，且压实前后 `MEMORY.md` SHA-256 逐字节一致。
7. **密钥零泄漏**：含真实格式 API Key 的会话片段经 Dream 处理时，确定性守门器 100% 拦截写入。
8. **审计透明**：每次 Dream 产出可读摘要（扫描了哪几个会话、新增/更新/删除了哪些 ID、耗时与 token），用户可在 GUI/TUI 一键回看或撤销。

---

### 1.4 伪代码（关键判据与调用链）

#### A. 触发门禁 `EvaluateGate`（短路求值）

```go
func (c *Coordinator) EvaluateGate(ctx context.Context, target ScopeTarget, manual bool) GateDecision {
    if !c.cfg.Enabled && !manual {
        return GateDecision{Allow: false, Reason: "disabled"}
    }
    state, err := c.dreamStore.LoadState(target.BaseDir, target.Scope)
    if err != nil {
        return GateDecision{Allow: false, Reason: "state_read_error", Err: err}
    }

    // G1: 冷却门（手动可跳过）
    if !manual && !state.LastSuccessAt.IsZero() && c.clock.Now().Sub(state.LastSuccessAt) < c.cfg.Cooldown {
        return GateDecision{Allow: false, Reason: "waiting_cooldown", NextEligibleAt: state.LastSuccessAt.Add(c.cfg.Cooldown)}
    }

    // G2: 空闲门（手动可跳过；自动必须全空闲）
    if !manual {
        activity := c.sessionProbe.ScopeActivity(ctx, target)
        if activity.ActiveCount > 0 || activity.PendingApprovalCount > 0 {
            return GateDecision{Allow: false, Reason: "scope_busy"}
        }
        if c.clock.Now().Sub(activity.LastActivityAt) < c.cfg.IdleThreshold {
            return GateDecision{Allow: false, Reason: "waiting_idle"}
        }
    }

    // G3: 信号量门（排除 session_kind == "dream" 与空会话）
    candidates := c.sessionProbe.ListEligibleSince(ctx, target, state.WatermarkTS, state.ProcessedIDs, c.cfg.MaxSessionsPerRun)
    minSessions := c.cfg.MinSessions
    if manual {
        minSessions = 1
    }
    if len(candidates) < minSessions && countUserTurns(candidates) < c.cfg.MinUserTurns {
        return GateDecision{Allow: false, Reason: "insufficient_signal", PendingSessions: len(candidates)}
    }

    return GateDecision{Allow: true, Candidates: candidates, State: state}
}
```

#### B. 执行与崩溃安全提交 `RunDreamCycle`

```go
func (c *Coordinator) RunDreamCycle(ctx context.Context, target ScopeTarget, manual bool) (dto.DreamRunReport, error) {
    decision := c.EvaluateGate(ctx, target, manual)
    if !decision.Allow {
        return dto.DreamRunReport{Status: dto.DreamSkipped, Reason: decision.Reason}, nil
    }

    // G4: 原子抢占作用域租约（PID + TTL 30m；死进程自动回收）
    lease, acquired, err := c.dreamStore.TryAcquireLease(target.BaseDir, target.Scope, c.cfg.LeaseTTL)
    if err != nil || !acquired {
        return dto.DreamRunReport{Status: dto.DreamSkipped, Reason: "lease_held"}, err
    }
    defer c.dreamStore.ReleaseLease(lease)

    c.events.Publish(dto.DreamEvent{Kind: "started", Scope: target.Scope, TargetID: target.ID})

    // 1. 确定性提取信号包（不喂原始 200k transcript）
    signalBundle, err := c.extractor.BuildDigest(ctx, decision.Candidates, c.cfg.MaxSignalTokens)
    if err != nil {
        return c.failRun(target, lease.RunID, err)
    }

    // 2. 构造不可改只读 Mandate（仅允许读工作区 + 写目标 scope 的 memory）
    mandate := policy.Mandate{
        Sandbox:        policy.SandboxReadOnly,
        Approval:       policy.ApprovalNever,
        AllowedTools:   []string{"read_file", "grep", "list_dir", "memory_search", "memory_read", "memory_write", "memory_delete"},
        LockedMemScope: target.Scope,
        MaxToolOps:     c.cfg.MaxOpsPerRun,
    }

    // 3. 复用跨进程 Ephemeral Subagent 执行 4 阶段巩固
    runCtx, cancel := context.WithTimeout(ctx, c.cfg.RunTimeout)
    defer cancel()
    outcome, err := c.spawner.SpawnDreamSubsession(runCtx, DreamSpawnSpec{
        RunID:        lease.RunID,
        SessionKind:  "dream", // 关键：永不计入后续信号扫描
        Target:       target,
        Account:      c.cfg.AccountOverride,
        MaxLoops:     c.cfg.MaxLoops,
        Mandate:      mandate,
        SignalDigest: signalBundle,
    })
    if err != nil {
        // 失败不推进水位，等待下次重试；已写入的合法账本行天然幂等
        return c.failRun(target, lease.RunID, err)
    }

    // 4. 若账本行数超 80% 上限，执行确定性压实（MEMORY.md 逐字节不变）
    if outcome.LedgerRows > int(float64(storememory.MaxFoldRows)*0.8) {
        _ = storememory.CompactLedger(target.BaseDir, target.Scope)
    }

    // 5. 原子推进水位与审计记录
    nextState := advanceWatermark(decision.State, decision.Candidates, outcome)
    if err := c.dreamStore.SaveStateAtomic(target.BaseDir, target.Scope, nextState); err != nil {
        return c.failRun(target, lease.RunID, err)
    }
    c.events.Publish(dto.DreamEvent{Kind: "completed", Scope: target.Scope, Report: outcome.Report})
    return outcome.Report, nil
}
```

### 1.5 采用的设计模式

| 设计模式 | 解决的问题 |
|---|---|
| **Four-Stage Short-Circuit Gate** | 把 99% 的周期巡检拦截在零成本内存/stat 判断层，避免空跑 LLM |
| **Watermarked Cursor + Processed Set** | 处理会话按完成时间乱序、分批上限（≤20）与失败不丢数据的幂等续扫 |
| **File Lease with PID + TTL** | 无外部数据库前提下，解决多实例/定时与手动并发的分布式互斥与崩溃自愈 |
| **Isolated Subagent Mandate** | 复用既有跨进程隔离与 `permission-model-v2`，保证 Dream 物理只读、零审批弹窗 |
| **Deterministic Signal Extractor** | 将非结构化长对话压缩为有界信号包，防止上下文溢出与成本失控 |
| **Projection-Only UI Event** | 通过 `middle/protocol` 单向推送轻状态，前端只消费 DTO（`A17`），不耦合业务状态机 |

### 1.6 需要改动的文件（分层清单，不写里程碑）

| 层级 | 包 / 文件路径 | 职责与改动内容 |
|---|---|---|
| **契约层** | `contract/dto/dream.go`（新增） | `DreamConfig`、`DreamScope`、`DreamStatus`、`DreamRunReport`、`DreamEvent` 封闭词表与 DTO |
| **存储层（独立叶子包）** | `store/dream/state.go`, `lease.go`, `README.md`（新增） | `dream_state.json` 原子读写、`dream.lock` PID+TTL 租约、仅依赖标准库与 `store/root` |
| **存储层（扩展）** | `store/memory/compact.go`（新增） | `CompactLedger(baseDir, scope)`：行数超阈值时归档旧 JSONL 并重放终态，保证 `MEMORY.md` 逐字节不变 |
| **领域核心层** | `kernel/dream/coordinator.go`, `gate.go`, `extractor.go`, `secret_guard.go`, `ports.go`, `README.md`（新增） | 四道门禁判据、信号提取器、密钥正则守门、水位推进与编排（纯接口依赖） |
| **提示词资产** | `kernel/prompt/assets/assets/dream/consolidate.md` + `promptassets.go`（扩展） | 四阶段巩固提示词模板（Orient/Gather/Consolidate/Prune）及 `Validate()` 启动期校验 |
| **权限层** | `backend/limit/policy/mandate.go`（扩展） | 为 `Mandate` 增加 `LockedMemScope` 与 `MaxToolOps` 约束（通用能力，非 Dream 特例） |
| **执行与调度装配** | `boot/sessiondapp/dream_spawner.go`（新增）、`wiring/config/flags.go`、`wiring/bootstrap/` | 复用 `subsession_spawn.go` 派生 `session_kind=dream` 子进程；挂接周期触发器与 `/dream` 命令入口 |
| **协议与前端** | `middle/protocol/`、`gui/frontend/dist/` | 广播 `DreamEvent`；状态栏新增 `A17` 静默指示与「Dream 审计历史 / 手动整理」入口 |

---

## 2. 调研依据与架构

### 2.1 既有积木盘点（源码核对结论）

| 能力需求 | Seelex 现有实现（直接复用） | 缺口 |
|---|---|---|
| 长期记忆存储 | [`store/memory/memory.go`](../../store/memory/memory.go)：`project`/`global`/`dot` 三域、`memory.jsonl` 追加账本、`MEMORY.md` 字节确定性渲染、`MaxEntries=200`、`MaxFoldRows=4000` | 缺少达到 `MaxFoldRows` 时的自动归档压实函数 `CompactLedger` |
| 周期调度器 | [`backend/engine/schedule/schedule.go`](../../backend/engine/schedule/schedule.go)：单循环 `time.Ticker` actor + 优雅停机 | 可直接注册内置系统级 Dream 巡检 tick，或复用 `sessiond` 的 `SweepInterval` |
| 跨进程子代理 | [`boot/sessiondapp/subsession_spawn.go`](../../boot/sessiondapp/subsession_spawn.go) & [`backend/engine/assemble/runtime_subsession_spawner.go`](../../backend/engine/assemble/runtime_subsession_spawner.go) | 需增加 `SessionKind` 标记以过滤 Dream 自产会话 |
| 权限沙箱 | [`docs/arch/permission-model-v2.md`](../arch/permission-model-v2.md)：`ReadOnly` + `Never` Mandate | 需补 `LockedMemScope`（把 `memory_write` 锁死在单作用域）与 `MaxToolOps` |
| 会话历史压缩帧 | `kernel/context/compaction_stack.go` & `store/session` | 需提供一个只读窄端口 `ListEligibleSince` 给 `kernel/dream` |

### 2.2 包级架构图（严格单向依赖）

```mermaid
flowchart TD
    subgraph UI["前端消费面 (TUI / GUI / Headless)"]
        GUI["gui/frontend/dist (A17 状态栏 + 审计弹窗)"]
        TUI["tui (/dream 命令)"]
    end

    subgraph WIRE["装配与宿主层"]
        BOOT["wiring/bootstrap + boot/sessiondapp"]
        SCHED["backend/engine/schedule (周期巡检)"]
        SPAWN["boot/sessiondapp/dream_spawner (跨进程子代理)"]
    end

    subgraph KERNEL["核心领域层"]
        KD["kernel/dream (Gate + Extractor + Coordinator + SecretGuard)"]
        KP["kernel/prompt/assets (dream/consolidate.md)"]
        POL["backend/limit/policy (ReadOnly Mandate)"]
    end

    subgraph CONTRACT["零依赖契约与协议"]
        DTO["contract/dto (DreamConfig / Report / Event)"]
        PROTO["middle/protocol (Event Stream)"]
    end

    subgraph STORE["独立存储叶子包 (无反向依赖)"]
        SD["store/dream (dream_state.json + dream.lock)"]
        SM["store/memory (memory.jsonl + MEMORY.md)"]
        SS["store/session (只读 transcript / compact 帧)"]
        SR["store/root (WriteAtomic)"]
    end

    GUI --> PROTO
    TUI --> BOOT
    BOOT --> SCHED
    BOOT --> KD
    BOOT --> SPAWN
    SCHED --> KD
    KD --> DTO
    KD --> PROTO
    KD --> KP
    SPAWN --> POL
    SPAWN --> SM
    KD -.窄端口.-> SD
    KD -.窄端口.-> SS
    KD -.窄端口.-> SM
    SD --> SR
    SM --> SR
```

### 2.3 数据流与时序图（完整一次 Dream 周期）

```mermaid
sequenceDiagram
    autonumber
    participant Tick as Scheduler / Manual /dream
    participant Coord as kernel/dream.Coordinator
    participant StoreD as store/dream (State & Lease)
    participant Sess as store/session (ReadOnly)
    participant Sub as Subagent Process (ReadOnly Mandate)
    participant Mem as store/memory (JSONL + MEMORY.md)
    participant UI as GUI/TUI (middle/protocol)

    Tick->>Coord: TriggerCheck(scopeTarget, manual)
    Coord->>StoreD: LoadState(baseDir, scope)
    Note over Coord: G1 冷却门 (≥24h) → G2 空闲门 (≥15m)
    Coord->>Sess: ListEligibleSince(watermark, excludeKind="dream")
    Note over Coord: G3 信号量门 (≥5 会话 或 ≥20 轮)
    Coord->>StoreD: TryAcquireLease(pid, ttl=30m)
    StoreD-->>Coord: Lease(runID) acquired

    Coord->>UI: Publish DreamEvent(started)
    Coord->>Sess: Extract SignalDigest (CompactFrames + Tail, ≤30k tok)
    Coord->>Sub: SpawnDreamSubsession(Mandate=ReadOnly+LockedScope)

    Note over Sub: Phase 1 Orient: 读当前 MEMORY.md 与配额
    Sub->>Mem: memory_read(scope)
    Note over Sub: Phase 2 Gather: 扫描增量 SignalDigest
    Note over Sub: Phase 3 Consolidate: 核验代码 & 合并纠偏
    Sub->>Sub: read_file / grep (只读核验)
    Sub->>Mem: memory_write(update/add) [经 SecretGuard + LockedScope]
    Note over Sub: Phase 4 Prune: 清理过时/超配额条目
    Sub->>Mem: memory_delete(stale_id)
    Sub-->>Coord: DreamOutcome(added/updated/removed, ledgerRows)

    opt ledgerRows > 3200 (80% MaxFoldRows)
        Coord->>Mem: CompactLedger (归档旧 JSONL, MEMORY.md 字节不变)
    end
    Coord->>StoreD: SaveStateAtomic(newWatermark, processedIDs, report)
    Coord->>StoreD: ReleaseLease(runID)
    Coord->>UI: Publish DreamEvent(completed, report)
```

---

## 3. 现状与缺陷

### 3.1 现状结构

当前 Seelex 的长期记忆能力完全依赖「会话内模型主动调用 `memory_write` / `memory_delete`」（`store/memory` + `instructions.md:105-108`），缺乏任何后台自动回顾与维护机制。

### 3.2 编号缺陷表

| 编号 | 现象 | 根因（`文件:行`） | 能证明它的红测 |
|---|---|---|---|
| **D1** | 跨会话的架构决策、用户纠正与踩坑散落在几十个历史会话 transcript 中，新会话频繁重犯同类错误 | 仅有被动工具写面，`store/memory` 无后台消费会话历史的巩固器（`store/memory/README.md:35`） | `TestDreamConsolidatesCrossSessionDecision`：给定 5 个含同一用户纠正的模拟会话，当前 `store/memory.Load` 返回 0 条 |
| **D2** | `memory.jsonl` 持续追加接近 `MaxFoldRows = 4000` 或 `MaxEntries = 200` 后，直接拒绝新增写入并卡死记忆能力 | [`store/memory/memory.go:92-95`](../../store/memory/memory.go#L92-L95) 设硬上限但无剪枝与账本压实路径 | `TestMemoryLedgerCompactionPreservesMarkdownBytes`：写入 3500 次 update 后，当前无 `CompactLedger` 可释放行数 |
| **D3** | 过时或彼此矛盾的记忆条目长期滞留 `MEMORY.md`，污染后续检索结果 | 缺少定期对照当前代码库核验并 `update/remove` 旧条目的闭环 | `TestDreamPrunesStaleMemoryAgainstRepo`：旧记忆声称文件 X 存在而仓库已删除，巩固后应被标记/移除 |
| **D4** | 若直接用现有 `subagent_dispatch` 跑后台整理，存在三大风险：① 子代理写坏源码或跨 `scope` 串写记忆；② 后台触发审批卡阻塞；③ Dream 自身会话被下次扫描导致递归自梦 | `backend/limit/policy` 的 Mandate 尚未支持 `LockedMemScope` 与 `MaxToolOps`；`store/session` 会话元信息无 `SessionKind` 过滤 | `TestDreamMandateDeniesCrossScopeAndCodeWrite` & `TestDreamExcludesSelfSessions` |
| **D5** | 多窗口/定时任务与手动 `/dream` 同时触发同一项目时，可能并发提炼同一批会话并重复写入 | 无作用域级跨进程租约锁（`store/memory/README.md:35` 明确注明「不做跨进程锁」） | `TestDreamLeaseMutualExclusionAndStaleRecovery`：双协程并发争抢同一作用域租约，断言仅 1 个执行 |
| **D6** | 会话中偶然出现的 API Key / Token 若被模型摘要写入 `memory_write`，会明文持久化进项目 `.seelex/memory/`（甚至被误提交进 git） | `store/memory/memory.go` 的 `Change.Validate()` 仅校验长度与字符集，无密钥模式拦截 | `TestDreamSecretGuardRejectsCredentialPayload`：含 `sk-...` / `ghp_...` 的写入请求必须返回显式错误 |

### 3.3 缺陷与用例对应关系

- `D1` → `kernel/dream/coordinator_test.go`（端到端桩测试）
- `D2` → `store/memory/compact_test.go`（账本压实 + `MEMORY.md` 字节恒等断言）
- `D3` → `kernel/dream/consolidate_contract_test.go`（只读核验与纠偏）
- `D4` → `backend/limit/policy/mandate_dream_test.go` + `kernel/dream/gate_test.go`
- `D5` → `store/dream/lease_test.go`（并发互斥 + 死 PID / TTL 过期回收）
- `D6` → `kernel/dream/secret_guard_test.go`（常见密钥正则矩阵）

---

## 4. 里程碑与测试

### 4.1 里程碑与验收门（每步不通过不进下一步）

| 里程碑 | 范围 | 核心交付 | 验收门（Gate） |
|---|---|---|---|
| **M0：契约与存储基座** | `contract/dto/dream.go`、`store/dream/`、`store/memory/compact.go` | 状态/租约原子读写、PID+TTL 回收、账本压实（保持 `MEMORY.md` 字节恒等） | `go test ./contract/... ./store/dream/... ./store/memory/... -count=1` 全绿；`store/dream` 零反向依赖门禁通过 |
| **M1：四道门禁与信号提取** | `kernel/dream/{gate,extractor,secret_guard}.go` | 冷却/空闲/信号量短路门禁、防递归自梦过滤、≤30k 信号包提取、密钥拦截 | `go test ./kernel/dream/... -count=1` 全绿；覆盖 12 组门禁边界矩阵与脱敏矩阵 |
| **M2：Mandate 收紧与提示词资产** | `backend/limit/policy`、`kernel/prompt/assets/assets/dream/consolidate.md` | `LockedMemScope` + `MaxToolOps`；四阶段提示词与启动期 `Validate()` | 越权写源码/跨作用域写记忆/超操作上限 100% 返回 `Deny` 且零审批卡 |
| **M3：跨进程执行与调度接线** | `boot/sessiondapp/dream_spawner.go`、`wiring/{config,bootstrap}` | 复用 `subsession_spawn` 执行 Dream；接入周期巡检与 `/dream` 手动命令；默认 `enabled=false` | 集成测试：模拟 5 个会话结束 + 空闲后自动完成一轮巩固，且主会话 `prefix_key` 零变化 |
| **M4：三域隔离（含 Dot）与可观测** | `middle/protocol`、`gui/frontend/dist`（`A17` 状态栏 + 审计弹窗） | `project`/`global`/`dot` 三域独立水位与隔离验证；GUI 静默指示与审计回看/撤销入口 | `TestDreamDotIsolation` 通过；`node --test gui/frontend/dist/motion-contract.test.mjs` 全绿 |
| **M5：真机压测与文档收口** | `test/` 仓库级集成用例、模块 `README.md` | 崩溃恢复演练（中途 kill 子进程）、长会话压测、同步 `store/dream/README.md` 与 `kernel/dream/README.md` | `gofmt -l .`、`go vet ./...`、`go build -tags "gui,desktop,production" ./...`、`go test ./...` 全绿 |

### 4.2 新增测试设置矩阵

1. **门禁矩阵测试（`gate_test.go`）**：覆盖 `disabled`、`cooldown_active`、`scope_busy`、`pending_approval`、`idle_too_short`、`sessions_below_min`、`only_dream_sessions`、`manual_bypass_cooldown`、`manual_empty_delta` 9 种状态。
2. **租约并发与崩溃测试（`lease_test.go`）**：16 goroutine 并发抢锁仅 1 胜出；写入伪造死亡 PID 或过期 TTL 锁文件可被安全接管；正常释放后立即可重入。
3. **三域隔离测试（`scope_isolation_test.go`）**：在同一 `.seelex` 根目录并发配置 `project`、`global`、`dot("dot-a")`、`dot("dot-b")`，断言四者水位、锁、信号源与写入账本互零交叉。
4. **结构与依赖门禁**：断言 `store/dream` 不 import `store` 根包 / `kernel` / `backend` / `application`；`store` 根包公开方法数 ratchet 保持不变（+0）。

### 4.3 旧测试翻新清单

| 既有测试文件 | 处置方式 | 理由 |
|---|---|---|
| `store/memory/store_test.go` | **保留** | 原有 `add/update/remove` 与 `TestScopesDoNotCollideInSharedSeelexDir` 契约完全不变 |
| `store/memory/memory_test.go` | **保留** | `TestRenderIsByteStable` 直接作为 Dream 压实后字节稳定性的基线守门 |
| `kernel/prompt/assets/promptassets_test.go` | **扩展** | 将新增的 `assets/dream/consolidate.md` 纳入 `Validate()` 断言 |
| `test/tool_meta_declaration_test.go` | **保留** | Dream 不新增全局工具，仅复用现有 `memory_*` 与只读文件工具 |
| `gui/frontend/dist/motion-contract.test.mjs` | **扩展** | M4 落地时补充 `A17` 静默呼吸点周期与 reduced-motion 降级断言 |
