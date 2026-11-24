# Dream：离线记忆巩固 — 实现详细设计

> 状态：设计（未实施，未改任何代码）
> 版本：v1 草案
> 参考：本仓库 `docs/2026-08-06-agent-landscape-research/` 对 Claude Code **Auto Dream** 的调研（"24h 内 5 个会话，后台自动合并/去重/提炼"）；项目自身已有记忆基础设施

---

## 0. 它是什么，以及为什么现在该做

### 0.1 定义

**Dream 是一个离线的后台过程：读取已结束的会话，提炼出可被未来会话复用的知识，以 append-only + supersedes 语义写入记忆库，并重渲染 `MEMORY.md`。**

它不参与推理，不在关键路径上，不改变任何现有写入路径。它只做一件事：**把"这一刻学到的东西"从"必须留在上下文里"变成"已经存在磁盘上"。**

### 0.2 为什么现在做（三个理由，都不关于"新功能"）

**理由一：现在的记忆写入时机是错的。**

记忆目前只能由模型在会话中主动调用 `memory_write` 写入。而模型在长会话后段是什么状态？上下文已经被压缩过，注意力被 plan/task 栈帧占据（见 `01-context-hygiene.md` §2.4）——**它偏偏在最不适合做长期判断的时刻，被要求做长期判断**。

结果是：真该记住的东西没记，记下的多是一时兴起的中间结论。

**理由二：会话结束后，学到的东西就死了。**

`store/sessionstore.go` 把 transcript 完整落盘（append-only、可回放、可恢复）。这是很好的工程。但一份躺着的 transcript 只有两种命运：被下一次会话引用一次，或者永远没人读。

知识没有"沉淀"这个动作，只有"堆积"。

**理由三（最重要）：Dream 是"上下文卫生"的结构性解药。**

`01-context-hygiene.md` 的全部努力，都是在**减少进入 context 的垃圾**。但有一个根本矛盾没解决：

> 上下文预算有限 + 有些东西必须长期记住 = 只能在两者之间妥协。

Dream 打破这个矛盾：**只要保证"重要的东西夜里会被救回来"，上下文就可以更激进地丢弃。**

> **Dream 的价值不是"记住更多"，而是"允许忘记"。**

这句话应该刻在这个功能的 README 第一行。任何把 Dream 做成"记忆越多越好"的实现，都走反了。

---

## 1. 现有基础设施（可复用的部分，全部已存在）

这是本设计能落地的根本原因——**不需要造新存储**。

| 能力 | 位置 | 现状 |
|---|---|---|
| 记忆存储（append-only JSONL） | `store/memory/memory.go` | 已有 `add` / `update` / `remove`；`MarkdownFile = "MEMORY.md"`（L64）；注释明确"update supersedes the same id while keeping the old row" |
| 记忆投影 | `store/memory/memory.go` | 确定性重渲染 `MEMORY.md`，供人类与外部 agent 直读 |
| 记忆检索 | `store/memory/search.go` | 已有 search 实现 |
| 记忆作用域 | `store/memory/`、`backend/tool/memory/scope_dot.go` | `project` / `global` 两档 |
| 记忆工具面 | `backend/tool/memory/memory.go` | `memory_write` / `memory_read` / `memory_search` / `memory_delete` |
| 上下文注入 | `backend/engine/context/seelectx/memory/{block.go,memory.go}` | 按 query 选块（`Select`）与渲染（`RenderMemoryBlock`） |
| 会话存档（输入源） | `store/sessionstore.go` + `store/session/` | transcript / checkpoints / 工具结果，全部持久化 |
| 定时调度 | `backend/engine/schedule/schedule.go`、`store/schedule/file_store.go` | 已有 file-backed 调度存储 |
| 后台作业面 | `jobs`（`bash_bg` / `bg_manage` 同族） | 已有异步执行与句柄式回执 |

**结论：Dream = 一个新的离线消费者 + 一次复用现有写入语义。** 这正是它不会变成"第七轮重构"的原因。

---

## 2. 架构

### 2.1 数据流

```
┌─────────────────────────────────────────────────────────────┐
│ 触发层  手动 dream_run  /  定时（默认每日 idle）  /  会话结束后延迟 │
└───────────────────────────┬─────────────────────────────────┘
                            ▼
┌─────────────────────────────────────────────────────────────┐
│ 窗口选取  DreamWindow：最近 K 个「已结束且未 dream 过」的会话      │
│           幂等键 = 每个会话的内容哈希（sessionID + head + 长度）    │
└───────────────────────────┬─────────────────────────────────┘
                            ▼
┌─────────────────────────────────────────────────────────────┐
│ 提取     逐会话提取 Candidate（fact/decision/preference/gotcha/pointer）│
│          只读 transcript：用户消息 + 决策点 + 终态；跳过工具原文     │
└───────────────────────────┬─────────────────────────────────┘
                            ▼
┌─────────────────────────────────────────────────────────────┐
│ 归并     按 Subject 去重 → 判定 supersede / 丢弃 / 新增          │
│          与既有 memory.jsonl 对比（同一 Subject 走 update 语义）    │
└───────────────────────────┬─────────────────────────────────┘
                            ▼
┌─────────────────────────────────────────────────────────────┐
│ 落盘     写 memory.jsonl（带 dream_id / source / confidence）     │
│          确定性重渲染 MEMORY.md                                 │
└───────────────────────────┬─────────────────────────────────┘
                            ▼
┌─────────────────────────────────────────────────────────────┐
│ 报告     .seelex/dream/<dream_id>/report.md + run.json         │
│          可审计、可整体回滚                                       │
└─────────────────────────────────────────────────────────────┘
```

### 2.2 三条不可违反的原则

| 原则 | 内容 | 违反后果 |
|---|---|---|
| **输入只读** | Dream 永不修改会话记录、永不修改 `config/` | 破坏事实层，无法回滚 |
| **只 append** | 删除一律走 supersede，物理行永不删 | 与现有语义冲突，丢失审计 |
| **整批可回滚** | 一次 run 的写入全部带 `dream_id`，可整批标 superseded | 无法从错误巩固中恢复 |

---

## 3. 数据结构

### 3.1 记忆行扩展（向后兼容）

在现有 memory 行上加字段，**全部可选**，旧行照常解析：

```go
// store/memory — 扩展现有行结构（示意）
type MemoryRow struct {
    ID         string    `json:"id"`
    Scope      Scope     `json:"scope"`       // project | global
    Text       string    `json:"text"`
    Supersedes string    `json:"supersedes,omitempty"`
    CreatedAt  time.Time `json:"created_at"`

    // ↓ Dream 新增，全部 omitempty
    Origin     string    `json:"origin,omitempty"`      // "session" | "dream"
    DreamID    string    `json:"dream_id,omitempty"`    // 归属哪一次巩固
    Subject    string    `json:"subject,omitempty"`     // 去重键：这条记忆"关于什么"
    Kind       string    `json:"kind,omitempty"`        // fact|decision|preference|gotcha|pointer
    Confidence string    `json:"confidence,omitempty"`  // observed | inferred
    Evidence   []Evidence `json:"evidence,omitempty"`
}

type Evidence struct {
    SessionID string `json:"session_id"`
    FromTurn  int    `json:"from_turn"`
    ToTurn    int    `json:"to_turn"`
    Quote     string `json:"quote"`        // ≤200 字的原文片段
}
```

**为什么要 `Evidence`**：这是 Dream 与"模型随口总结"的分界线。**每一条梦里来的记忆都能点回原话**。没有 evidence 的候选禁止入库。

### 3.2 一次巩固的记录

```go
type DreamRun struct {
    ID         string        `json:"id"`          // dream-<ulid>
    StartedAt  time.Time     `json:"started_at"`
    FinishedAt time.Time     `json:"finished_at"`
    Trigger    string        `json:"trigger"`     // manual | scheduled | post_session
    Window     DreamWindow   `json:"window"`
    Budget     DreamBudget   `json:"budget"`
    Partial    bool          `json:"partial"`     // 超预算提前结束
    Applied    []string      `json:"applied"`     // 写入的 memory id
    Superseded []string      `json:"superseded"`
    Skipped    []SkipReason  `json:"skipped"`
    Rollbacked bool          `json:"rollbacked"`
}

type DreamWindow struct {
    Sessions []SessionRef `json:"sessions"`   // 读了哪些会话
    Hash     string       `json:"hash"`       // 输入指纹，作幂等键
}

type SessionRef struct {
    ID      string `json:"id"`
    Head    string `json:"head"`        // 会话最终 commit/序号
    Turns   int    `json:"turns"`
    Content string `json:"content_hash"` // 参与提取的内容哈希
}

type DreamBudget struct {
    MaxCalls  int `json:"max_calls"`   // 默认 8
    UsedCalls int `json:"used_calls"`
    MaxTokens int `json:"max_tokens"`  // 默认 120000
    UsedTokens int `json:"used_tokens"`
}
```

### 3.3 候选

```go
type Candidate struct {
    Kind       MemoryKind  // fact | decision | preference | gotcha | pointer
    Scope      Scope       // project | global
    Subject    string      // 去重键（规范化后的短语，如 "build:gui flags"）
    Text       string      // 记忆正文，≤ 400 字
    Evidence   []Evidence  // 必须非空
    Confidence Confidence  // observed | inferred
    Salience   float64     // 0..1
}
```

**`Kind` 的语义**（这个分类决定了什么值得记）：

| Kind | 含义 | 例子 |
|---|---|---|
| `fact` | 项目里可验证的确定事实 | "`gui` 构建需要 `-tags gui,desktop,production`" |
| `decision` | 做过的取舍及其理由 | "选 JSON v8 而非 SQLite，因为要先跑通单机闭环" |
| `preference` | 用户偏好（只从明确表述提取） | "用户要求文档默认中文" |
| `gotcha` | 踩过的坑（最高价值） | "`store` 包并发测试在全仓并行时会 flaky，单跑绿" |
| `pointer` | 去哪找东西 | "权限判据在 `backend/limit/policy/decls.go`" |

`gotcha` 权重最高——**因为它是唯一一种"不记下来就一定会再踩一次"的知识**。

---

## 4. 关键算法

### 4.1 提取：怎么让模型只读该读的

Dream 的输入处理必须**主动裁剪**，否则单次巩固就会吃掉整个预算：

```
每个会话的输入 = 
  ✓ 所有 user 消息（全文，通常很短）
  ✓ 所有 assistant 的「结论段」（turn 末尾的自然语言，不含 tool_call 参数）
  ✓ 所有 tool 的 name + status（跳过 output 正文）
  ✓ 会话终态（task checkpoints / goal 结果）
  ✗ 工具输出正文（用 result_ref 跳过，需要时再按需读单条）
  ✗ 中间推理（reasoning 原文不读）
```

依据：会话里 90% 的字节是工具输出（这正是 `01-context-hygiene.md` §2.5 说的问题）。**Dream 如果读全量 transcript，就是在用最贵的方式犯同样的错。**

### 4.2 去重与 supersede 判定

以 `Subject` 为键，而非文本哈希：

```
for each candidate C:
    existing = memory.FindBySubject(C.Scope, C.Subject)
    if existing == nil:
        if C.Salience >= THRESHOLD and C.Confidence == observed:
            apply(add)
        else:
            skip(reason)          // 进 inbox，见 §4.4
    else if sameContent(existing.Text, C.Text):
        skip(duplicate)
    else if C.Confidence == observed and existing.Confidence == inferred:
        apply(update, supersedes=existing.ID)   // 观察覆盖推断：允许
    else if C.Confidence == inferred and existing.Confidence == observed:
        skip(weaker)                             // 推断不得覆盖观察
    else:
        apply(update, supersedes=existing.ID)    // 同强度：新证据胜
```

**核心规则：`observed` 永远不被 `inferred` 覆盖。** 这条规则一旦破，记忆库会被模型自己的幻觉慢慢蛀空。

### 4.3 幂等

幂等键 = `DreamWindow.Hash`（所有输入会话的 `content_hash` 排序后哈希）。

- 同一批会话重复 dream → 第二次 `Applied` 必为 0；
- 会话内容变了（续聊）→ 哈希变 → 允许重新巩固，但旧记忆由 §4.2 的 supersede 处理。

**验收断言**：同窗口跑两次，第二次 `len(Applied) == 0`。这条必须写成测试。

### 4.4 信任分级与 inbox

| Confidence | 定义 | 生效方式 |
|---|---|---|
| `observed` | 会话里有原文可直接引用 | `Salience ≥ 阈值` → **直接生效** |
| `inferred` | Dream 自己推导的 | **一律进 inbox**，等人工或后续 observed 确认 |

`inbox` 就是在 `MEMORY.md` 里单独一节：

```markdown
## 待确认（Dream 推断，未生效）
- [d3f2] 构建脚本可能需要先设 GOCACHE 到仓库外 — 依据：会话 x / turn 12-14
```

**为什么不一刀切全人工确认**：Gemini CLI 的 `/memory inbox` 模式是对的，但全人工 = 没人用。折中是**低风险自动生效、高风险进 inbox**。

---

## 5. 触发策略（三档，按风险递增）

| 档 | 触发 | 时机 | 建议 |
|---|---|---|---|
| **M1 手动** | 命令 / `dream_run` 工具 | 用户主动 | **首发只做这个** |
| **M2 定时** | 复用 `backend/engine/schedule` | 每日一次，设备空闲时 | v1.1 |
| **M3 自动** | 会话结束后延迟 N 分钟 + hub 空闲判定 | 无感 | v2，风险最高 |

**M3 为什么风险高**：它会在用户不知情时消耗 token 并改动记忆。必须满足三个条件才允许上线：
1. 有硬预算（§6）且超预算自动停；
2. 有整批回滚能力（§3.2）；
3. UI 上有可见的"昨夜巩固了 N 条"提示——**静默改用户记忆是不可接受的**。

---

## 6. 成本控制（这个功能最容易变成成本黑洞）

| 约束 | 默认值 | 说明 |
|---|---|---|
| 每批会话数 `K` | 5 | 与 Claude Code Auto Dream 的公开描述对齐 |
| 单次最大模型调用 | 8 次 | 提取 1 + 归并 1 + 复核 1，余量给长会话 |
| 单次最大输入 token | 120,000 | 超过即 `Partial=true` 停 |
| 单条会话最大读入 | 8,000 token | 超出按 §4.1 裁剪顺序丢弃低价值段 |
| 同一会话最小间隔 | 6 小时 | 防止反复 dream 同一会话 |

超预算时的行为是 **停止并标记 partial，已提取的候选**：

- `observed` 且 `Salience ≥ 阈值` → 照常写入（不浪费已花的成本）
- 其余 → 进 inbox 或丢弃

**绝不允许"超预算了所以草草收尾写一半"**——那是往记忆库里灌垃圾。

---

## 7. 安全边界

| 边界 | 规则 | 检测方式 |
|---|---|---|
| 路径 | 只读写项目根内 `.seelex/` 与本仓库文件；不得触碰项目外 | 复用现有 ProjectScope |
| 机密 | 不得读取/写入 `config/accounts.yaml`、`*.local.yaml`、`*.secret.yaml` | 复用 `MEMORY.md` 铁律清单 |
| 作用域 | `project` 记忆不得跨项目；`global` 仅允许 `observed` | 写入前 scope 校验 |
| 内容 | 记忆正文不得含 API key / token / DSN / 绝对路径 | 正则门禁 + 单测 |
| 权限 | Dream 以服务账号运行，不继承会话的权限档 | 装配时固定最小权限 |

---

## 8. 与 harness 的集成点（具体到包）

| 集成 | 位置 | 改动 |
|---|---|---|
| 存储 | `store/memory` | 加 §3.1 字段；加 `ListByDreamID` / `MarkSuperseded` |
| 输入 | `store/sessionstore.go` | **只读**，复用现有读接口，不改 |
| 调度 | `backend/engine/schedule` | 加一个 `dream` job kind |
| 执行 | jobs 面（后台作业） | Dream 以后台作业运行，句柄可查 |
| 注入 | `seelectx/memory` | **不改**——写入的还是同一份 jsonl，消费侧天然受益 |
| 工具 | `backend/tool/memory` | 新增 `dream_run` / `dream_report` / `dream_rollback` 三个 |
| 观测 | `.seelex/dream/<dream_id>/` | `run.json` + `report.md` |
| 门禁 | `e2e/dream_*.go` | §9 的验收断言 |

**关键点：上下文注入侧一行都不用改。** 这是复用现有 `memory.jsonl` 语义换来的最大红利。

---

## 9. 验收标准（可测，不接受"感觉对了"）

| # | 断言 | 测试位置 |
|---|---|---|
| 1 | **幂等**：同窗口跑两次，第二次 `Applied == 0` | `e2e/dream_idempotent_test.go` |
| 2 | **可回滚**：`rollback(dream_id)` 后 `memory.jsonl` 字节级等于运行前 | `e2e/dream_rollback_test.go` |
| 3 | **作用域隔离**：project A 的巩固不产生 global 记忆（除 observed） | `e2e/dream_scope_test.go` |
| 4 | **预算**：超限时 `Partial=true` 且无半成品写入 | `e2e/dream_budget_test.go` |
| 5 | **输入只读**：巩固前后会话文件哈希不变 | `e2e/dream_readonly_test.go` |
| 6 | **证据强制**：无 `Evidence` 的候选不入库 | `store/memory/dream_test.go` |
| 7 | **置信度单调**：`inferred` 永不覆盖 `observed` | `store/memory/dream_test.go` |
| 8 | **零介入**：M1 手动路径全程无需用户确认 | 手工 + 冒烟 |

第 2 条（字节级回滚）是这套设计的安全底线，**必须最先写**。

---

## 10. 分阶段落地

| 阶段 | 范围 | 交付标志 |
|---|---|---|
| **M1** | 手动 `dream_run`；只提取 `observed`；只写 `project` scope；出 report | 能对一次真实会话跑出可读报告，且回滚测试绿 |
| **M2** | 定时触发；去重/supersede；inbox 演示节 | 一周内每天自动跑，无误写 |
| **M3** | `global` scope；`inferred` + salience 打分 | 记忆库里出现被后续 observed 确认的推断 |
| **M4** | 会话结束后自动触发；与 `goal_done` 联动 | 用户能感知到"它记得上周的决定" |

**M1 就可以验证这个功能是否值得存在。** 如果 M1 跑三次之后，你发现提炼出来的东西你自己都不想去读——那就停在这里，不要做 M2。**这是本设计里唯一一条"允许失败"的建议。**

---

## 11. 反模式（明确不做的事）

| 不要做 | 原因 |
|---|---|
| ❌ 用 Dream 生成"会话总结给用户看" | 那是 UI 功能，塞进记忆库会污染记忆 |
| ❌ 让 Dream 建向量索引 / 做 RAG | `store/memory/search.go` 已有检索；Dream 只负责**写入质量**，不负责检索方式 |
| ❌ 让 Dream 修改代码或提交 | 它改的是记忆，不是仓库。一旦越界就是自治写代码，风险完全不同 |
| ❌ 追求"记忆条数增长" | 记忆库的价值是**准确率**，不是覆盖率。**一条错的记忆比十条缺失更贵** |
| ❌ 让 Dream 直接删记忆 | 只 supersede，永不物理删除 |
| ❌ 在会话中途同步跑 Dream | 它与推理无关，任何进入关键路径的做法都会拖慢交互 |

---

## 12. 一页摘要

> **Dream 把"记忆"从推理路径挪到离线路径。**
>
> 输入：已结束的会话（只读）。
> 处理：裁掉工具正文，只读用户消息、结论与终态；按 `Subject` 去重。
> 输出：`memory.jsonl` 追加（带 `dream_id` / `evidence` / `confidence`）+ 确定性重渲染 `MEMORY.md`。
> 保证：幂等、整批可回滚、输入只读、`inferred` 不覆盖 `observed`、硬预算。
> 价值：**不是记住更多，而是允许忘记。**
> 复用的既有设施：`store/memory` 的 append-only + supersedes、`store/sessionstore`、`backend/engine/schedule`、jobs 面。
> 不改的东西：会话写入路径、记忆工具语义、上下文装配。
