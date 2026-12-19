# MCP 工具延迟加载：`mcp_search` / `mcp_call`（2026-12-18）

状态：**设计稿，待评审；未实施**（用户裁决 2026-12-18：本工作包只出开发文档，不动手开发）。
裁决日期：2026-12-18
事实源：[`backend/engine/mcp/`](../../backend/engine/mcp/README.md)（MCP 生命周期）、
[`backend/engine/assemble/runtime_tool_epoch.go`](../../backend/engine/assemble/runtime_tool_epoch.go)
（工具纪元与冻结）、[`kernel/context/prefix_key.go`](../../kernel/context/prefix_key.go)（前缀键与哨兵）、
[`backend/limit/policy/decls.go`](../../backend/limit/policy/decls.go)（权限声明表）、
上游 `github.com/RedHuang-0622/Seele/tools/permission/defaultpolicy`（`Judge` 判据，本仓不重写）。
外部依据：[MiniMax Code 技术报告](https://github.com/MiniMax-AI/minimax-code/blob/main/docs/MiniMax_Code_Technical_Report_ZH.pdf) §3.2 与附录 D.1。

本文是写给执行者的**验收清单**：每一条都要能被执行并被判定（[AGENTS.md §12](../../AGENTS.md)）。

## 术语

| 术语 | 含义 |
|---|---|
| wire 工具集 | 随每次模型请求内联发送的顶层 `tools` 数组（完整 JSON Schema） |
| 内联集 | 留在 wire 工具集里的工具 |
| 延迟集 | 从 wire 工具集拿掉、只能经 `mcp_call` 调用的 MCP 工具 |
| 信封 | `mcp_call` 工具本身：自己不产生副作用，只把调用转交给真名条目并让它走完整判定链 |
| 目录 | 延迟集的 `server` / `tool` / 一行描述（不含参数 Schema） |
| 纪元（epoch） | 会话级工具目录版本号；wire 工具集只在纪元变化时改写（既有机制） |

---

## 0 工程纪律

1. **契约先行**：顺序固定为 领域归属 → 契约 → struct → 下游影响 → 红测 → 实现 → 删除重复路径。
   本包新增的契约只有三类：`limits` 六个配置键、两个静态工具声明、`kernel/task` 的哨兵渲染签名；
   **不改** JSON / 事件 / 持久化 schema，**不升** `ProtoVersion`。
2. **先红后绿**：§3 每条缺陷各配至少一枚会失败的用例；先跑出失败证据再写实现；不许改测试迁就实现。
3. **单一实现**（本包**不新建**的东西）：
   - 可见性判定只用既有的 `Policy.Filter`（[`policy.go:60`](../../backend/tool/registry/policy.go)），信封不另写可见性检查；
   - 权限判定只走上游 `defaultpolicy.Judge`，信封不得出现第二份判据；
   - 前缀冻结只复用既有 `frozenToolRuntime` + `tools_epoch` + 哨兵（[`runtime_tool_epoch.go`](../../backend/engine/assemble/runtime_tool_epoch.go)、[`prefix_key.go`](../../kernel/context/prefix_key.go)），不建第二套"窗口冻结"；
   - Schema token 估算只用既有 `summarizeSingleTool.SchemaTokens`（[`runtime_tool_decl.go:61`](../../backend/engine/assemble/runtime_tool_decl.go)）；
   - 分词只保留一份实现：新检索的 `Tokenize` 由 `seelectx/memory` 的 `tokenize` **移入**零依赖叶子包，不写第四份。
4. **默认拒绝不放松**：延迟加载只改"模型何时看到 Schema"，不改"调用是否被允许"。
   必须有用例证明：四种模式下经 `mcp_call` 的判定结果与直接调用**逐字一致**，`strict` 沙箱档对 MCP 工具的 fail-closed 分类不变。
5. **默认值即安全基线**：`mcp_defer_mode` 出厂 `off`（行为逐字不变）；切 `auto` 是一个独立里程碑里的显式语义变更。
   配置拼写错误不得被当成"没配"（与 `limits.sandbox` 同纪律：启动期报错）。
6. **commit 边界**：一个里程碑 = 若干单一主题 commit；验收门全绿才提交，message 带本文件路径与里程碑 ID；
   不自动 commit / push / 改历史；跳过 dev 构建须先问。
7. **备份与危险操作**：不动用户数据（`.seelex/`、`config/accounts.yaml`、`config/mcp.yaml`、`dist/` 内副本）；
   不读、不打印真实配置；任何 `clean` / `reset` / 删除前先读根 `MEMORY.md` 并向用户预警。
8. **每次提交后的 GUI 冒烟**：本包改动涉及工具面，按 [AGENTS.md §14](../../AGENTS.md) 在**每个 commit 后**
   跑六项功能冒烟并回报证据；FAIL 则先修再继续。
9. **迁移与告警义务**：切 `auto` 属于显式语义变更——已加载 MCP 的会话在升级后首个回合会经历一次
   wire 工具集变化（纪元 +1、一次缓存失效）；口径写进根 `CHANGELOG.md` 的 Unreleased 段与 §4.1 的验收门。
10. **上游不改**：`vendor/github.com/RedHuang-0622/Seele` 零改动；所有适配经 Seelex 侧的装饰器与装配完成。
11. **质量门禁**：每个"省 token"的里程碑必须**成对**报告：(a) wire 工具 Schema token 变化；
    (b) 脚本化引擎回放的任务通过率不下降；(c) 请求数增量（搜索多出的轮次）。只报 (a) 不算通过。

---

## 1 灵感 + 模型

### 1.1 外部灵感来源（谁这么做过、抄哪一条）

| 来源 | 机制 | 我们抄哪一条 |
|---|---|---|
| **MiniMax Code 技术报告 §3.2**（Tool Search） | 核心工具内联；MCP / 插件的扩展工具在"数量 > 64 或 Schema > `min(27 500, 0.15 × window)` token"时**整族**转延迟加载；模型经 `tool_search`（BM25）取 Schema、经 `mcp_invoke` 执行；每次请求附 ≤ 2k token 的服务端分组目录 | ① 预算触发、整族转延迟、核心工具永不延迟；② 搜索结果作为**工具结果留在历史**，不改顶层工具列表；③ 信封调用走与直接调用**同一套**校验 / 钩子 / 权限门禁；④ 目录恒在，防止"工具被藏起来" |
| 同上 §3.4 + 附录 D.1（窗口冻结） | 工具声明与目录按压缩窗口冻结，窗口中途变更只在尾部追加通知；工具变更后未缓存输入 −95.9% | 只抄"变更走尾部通知"的判据——Seelex 的 `tools_epoch` + 哨兵已是同一判据的实现，直接复用 |
| 同上 §3.2（跨语言召回实测） | 中文查英文 Schema 的 Recall@5 仅 0.111，精确名称匹配 24/24 | 检索必须"精确名置顶 + 目录兜底"，不能只靠 BM25 top-k |
| **Seelex 自身的 Skill 机制**（[`skill_catalog.go`](../../kernel/prompt/skill_catalog.go)、[`tools.go:1119`](../../boot/sessiondapp/tools.go)） | 系统提示只放 `name: description` 目录；正文经 `skill_activate` 才进上下文 | "目录常驻、正文按需"的渐进披露；MCP 工具的"正文"就是参数 Schema |

**不抄**：程序化工具调用（PTC / `run_code`）、服务端工具搜索（绑定单一厂商）、学习型检索器、参数类型自动修复
（上游 `tools/mcp` Handler 不做 Schema 校验、参数原样透传，没有"校验前修复"这个落点）。

### 1.2 目标领域模型（愿景描述）

#### 「把 MCP 当 Skill」——同构与不同构

| 环节 | Skill（现状） | MCP 工具（目标） |
|---|---|---|
| 目录 | `## Available Skills`：`name: description`，永不携带正文 | 哨兵块内一行 `server: tool, tool…`（预算内带一行描述）+ `mcp_list` / `mcp_search` 随时可查 |
| 正文 / Schema | `skill_activate` 后作为可信技能段注入 | `mcp_search` 命中后作为**工具结果**进入历史 |
| 执行 | 无调用入口（指令包） | `mcp_call(server, tool, arguments)`，由宿主以**真名条目**执行 |
| 触发变更的前缀代价 | 激活 = 尾部追加 | 搜索 = 尾部追加；**wire 工具集不变** |

不同构的一处必须讲清：Skill 没有"执行面"，而 MCP 工具每一次调用都要过权限判定。
所以信封不是"第二套调用方式"，而是"让真名条目自己走完既有中间件链"的转交点。

#### 愿景

> MCP server 一旦连接，它的工具**不再自动进入每轮请求**。模型看到的是一份很小的目录；
> 需要时搜索一次拿到 Schema，再经统一入口调用；调用时权限、审批、审计全部按**真名**发生，
> 与今天的直接调用没有任何差别。

归属（AGENTS §9.1）：

- **属于** MCP 域（`backend/engine/mcp`）：已连接 / 已登记 server 的工具目录、`server + tool → 注册表条目名` 的唯一解析、预算切分、检索编排、加载回执。
- **属于** 装配域（`backend/engine/assemble`）：wire 适配器（剥离延迟集）、调用适配器（只复核可见性）、会话级延迟集快照、直接命名的结构化提示。
- **属于** 上下文域（`kernel/context` + `kernel/task`）：哨兵携带延迟目录段。
- **属于** 限制域（`kernel/limit`、`backend/limit/policy`）：配置键与校验、两个新工具的声明 / 分封 / 执行分类。
- **属于** `boot/sessiondapp`：两个工具的注册点与 `mcp_load` / `mcp_list` 回执接线。
- **刻意不属于**：前端（不改 reducer 与 wire）、hub（不感知）、store（无持久化变更）、
  `dot-sessiond`（Dot 无 MCP，两个新工具不进白名单）、上游 Seele。

聚合与不变式：

- **I-1**：延迟集 ⊆ MCP 目录条目；静态工具面（现有 102 个声明）永不延迟。
- **I-2**：wire 工具集与 token 计量目录同源——同一个切分结果，不得各算一次。
- **I-3**：`mcp_call` 只能到达延迟集内的条目；解析不到、未延迟、对当前会话不可见，三种情况都是结构化拒绝。
- **I-4**：经 `mcp_call` 的判定 ≡ 直接调用的判定（同声明、同两旋钮、同审批卡真名）。
- **I-5**：延迟集随会话的 wire 冻结一起冻结；只在纪元变化时改写。

### 1.3 需要达到的效果（可验收）

1. **E1 省钱**：`mcp_defer_mode != off` 且 MCP 面超预算时，wire 工具 Schema token 满足
   `before − after ≥ 0.9 × mcpSchemaTokens`（确定性判据，不依赖具体数值），且静态面每个工具仍在 wire。
2. **E2 判定不变**：`plan` → `deny(effect_not_allowed)`；`confirm` → `ask(state_change)` 且审批卡 `ToolName` 为真名；
   `auto_high` → `ask(high_risk)`；`full` → `allow`。四模式经 `mcp_call` 与直接调用结果逐字一致。
3. **E3 兼容**：`off` 模式下 wire 工具集（名字、顺序、Schema 字节）与改动前逐项一致。
4. **E4 前缀稳定**：一次 `mcp_search` + 一次 `mcp_call` 之后，下一轮请求的字符级前缀探针 `UnexpectedMiss = 0`
   （复用既有探针形态，见 [`context-prefix-stability-l1.md`](../arch/context-prefix-stability-l1.md)）。
5. **E5 纪元纪律**：一次 `mcp_load` 仍只让每个会话的 `tools_epoch` +1；目录段随同一条哨兵追加，不额外 +1。
6. **E6 可发现**：模型在只有目录、没有任何先验知识的情况下，能经 `mcp_search`（含空查询列目录）找到并调用指定工具
   （脚本化引擎全链用例）。
7. **E7 名字稳定**：`server + tool` 在连接 1 个或多个 server 时解析到同一条目（延迟面内）。

### 1.4 伪代码（判定 / 调用链的关键分支）

```go
// ── 预算与切分（backend/engine/mcp/budget.go，纯函数 + Manager 的条目名快照）──
func ResolveBudget(cfg DeferConfig, window int) Budget {
    return Budget{
        SchemaTokens:   min(cfg.SchemaTokens, window*cfg.SchemaWindowPercent/100),
        MaxInlineTools: cfg.MaxInline,
    }
}

func (m *Manager) SplitBudget(views []ToolView, cfg DeferConfig, window int) BudgetSplit {
    if cfg.Mode == Off { return BudgetSplit{Inline: views} }          // 现状逐字不变
    mcp := views ∩ m.entryNames()                                     // I-1：只有 MCP 条目可延迟
    b := ResolveBudget(cfg, window)
    if cfg.Mode != On && len(mcp) <= b.MaxInlineTools && sum(mcp.SchemaTokens) <= b.SchemaTokens {
        return BudgetSplit{Inline: views}                             // 小面保持内联
    }
    return BudgetSplit{Inline: views − mcp, Deferred: mcp}            // 整族转延迟
}

// ── wire 适配器与调用适配器（backend/engine/assemble，两个上游 RegistryRuntime，同一个注册表）──
wirePolicy := func(ctx, tools) {                                      // 给 agent 的那个
    filtered := visibilityPolicy.Filter(ctx, tools)                   // 既有可见性，唯一一份
    split    := mcpManager.SplitBudget(withTokens(filtered), cfg, window)
    r.deferredBySID[session(ctx)] = split.Deferred                    // 会话级延迟集快照（I-5）
    return split.Inline
}
callPolicy := visibilityPolicy.Filter                                 // 只给 mcp_call 用的那个

// ── 直接点名一个延迟工具（frozenToolRuntime.Dispatch 的错误分支）──
if errors.Is(err, bridge.ErrToolNotVisible) && r.deferredBySID[sid].Has(name) {
    return "", fmt.Errorf("tool %q is deferred (MCP): fetch its schema with mcp_search "+
        "and call it through mcp_call", name)
}

// ── mcp_call 处理器（只做转交；判定发生在内层条目的链上）──
func callMCP(ctx, server, tool, arguments) {
    entry, ok := mcpManager.EntryName(server, tool)                   // 唯一名字解析点（E7）
    if !ok                       { return ErrUnknownMCPTool }
    if !deferredSet(ctx).Has(entry) { return ErrNotDeferred(entry) }  // I-3
    return callAdapter.Dispatch(ctx, entry, arguments)
    // callAdapter = 上游 RegistryRuntime：先按 callPolicy 复核可见性，再进注册表中间件链：
    // 事件 → 执行面 → 路径门 → 权限门（Judge 读真名 + 真声明）→ 诊断 → MCP Handler
}

// ── mcp_search 处理器（backend/engine/mcp/search.go）──
func search(query, server, offset, limit) Result {
    docs := mcpManager.Catalog()                                      // 只含当前会话可见条目
    if query == "" { return page(groupByServer(docs), offset) }       // 目录模式：恒可用
    if hit := exactName(docs, query, server); hit != nil {            // 精确名置顶
        return Result{Hits: [hit]}
    }
    hits := textindex.BM25(docs, textindex.Tokenize(query), k1=1.2, b=0.75, fieldWeights)
    return truncate(hits, limit, cfg.SearchResultTokens)              // 超预算截尾并置 truncated
}
```

哨兵渲染（`kernel/task`）：

```text
⟦toolset⟧ epoch=7
可用: bash, read_file, …, mcp_call, mcp_search
本纪元新增: mcp_call, mcp_search
本纪元移除: (无)
延迟加载(MCP): playwright: browser_click — 点击元素, browser_navigate — 导航, …
⟦/toolset⟧
```

目录段按 `mcp_catalog_tokens` 预算填充；超预算的 server 折叠为一行 `<server>: N 个工具（用 mcp_search 查询）`；
目录文本同样过 `escapeToolsetDelimiters`，`Digest` 覆盖整块字节。

### 1.5 采用的设计模式

| 模式 | 解决什么问题 |
|---|---|
| Decorator（既有 `notesProvider` 同款思路） | 不改上游 MCP provider，也不改框架合约，在 Seelex 侧读出带注记的目录 |
| Ports & Adapters（两个上游 `RegistryRuntime` 适配器） | "给模型看的"与"允许调用的"两个面共用同一注册表、同一 `Policy.Filter`，差别只有一层"剥延迟集"的函数 |
| 纯函数切分（`ResolveBudget` / `SplitBudget` / `RenderToolsSentinelWithDeferred`） | 预算、目录、哨兵都可被用例直接断言；无 I/O、无锁 |
| Progressive disclosure（目录 → Schema → 调用） | 与 Skill 目录同一思路：发现不泄全文 |
| 能力端口（`DeferredToolCatalogPort`，可选接口） | 上下文域只在装配域实现了该端口时才渲染目录段；未实现时行为与今天一致 |
| Append-only 哨兵（复用） | 工具面变化不改写前缀字节，只在尾部追加一条内部事件 |

### 1.6 需要改动的文件（分层清单）

| 层 | 文件 | 改动 |
|---|---|---|
| 限制域 | [`kernel/limit/limits.go`](../../kernel/limit/limits.go) | 六个配置键 + 默认值 + 启动期校验 |
| 限制域 | [`backend/limit/policy/decls.go`](../../backend/limit/policy/decls.go) | 新增一行：`mcp_search`、`mcp_call`（`FSRead` / `Routine`，注释写明"信封自身无副作用"） |
| 限制域 | [`backend/limit/policy/policy.go`](../../backend/limit/policy/policy.go)、[`execution_class.go`](../../backend/limit/policy/execution_class.go)、[`tool_meta.go`](../../backend/limit/policy/tool_meta.go) | 两工具分封进 `ro`；执行分类 `pure`；`mcp_search` 进并发安全白名单 |
| MCP 域 | `backend/engine/mcp/budget.go`（新） | `DeferConfig` / `Budget` / `SplitBudget` |
| MCP 域 | `backend/engine/mcp/catalog.go`（新） | `Catalog` / `EntryName` / 条目名快照 |
| MCP 域 | `backend/engine/mcp/search.go`（新） | 检索编排（精确名置顶 → BM25 → 截断） |
| MCP 域 | `backend/engine/mcp/receipt.go`（新） | 加载回执与 server 列表的纯渲染 |
| 装配域 | [`runtime_build.go`](../../backend/engine/assemble/runtime_build.go) | 构造 wire / call 两个适配器 |
| 装配域 | `backend/engine/assemble/runtime_tool_defer.go`（新） | `wireToolPolicy`、会话级延迟集快照、`CallDeferredMCP` / `SearchMCP` 转发 |
| 装配域 | [`runtime_tool_epoch.go`](../../backend/engine/assemble/runtime_tool_epoch.go) | `Dispatch` 错误分支：延迟工具的结构化提示 |
| 装配域 | [`runtime_session_release.go`](../../backend/engine/assemble/runtime_session_release.go) | 会话释放时一并删除延迟集快照 |
| 上下文域 | [`kernel/task/context_epochs.go`](../../kernel/task/context_epochs.go) | `RenderToolsSentinelWithDeferred`；原 `RenderToolsSentinel` 变为其 `nil` 委托 |
| 上下文域 | [`kernel/context/prefix_key.go`](../../kernel/context/prefix_key.go) | 渲染哨兵时经可选端口取目录段 |
| 检索叶子 | `kernel/textindex/tokenize.go`、`bm25.go`（新） | `Tokenize`（自 `seelectx/memory` 移入）、`BM25` |
| 组合根 | [`boot/sessiondapp/tools.go`](../../boot/sessiondapp/tools.go) | 注册两个工具；`mcp_load` / `mcp_list` 回执接入 |
| 配置示例 | [`config/seelex.yaml`](../../config/seelex.yaml)、[`config/mcp.example.yaml`](../../config/mcp.example.yaml) | 键、默认值、注释与调用方式说明 |
| 文档 | 根 `README.md` / `README_EN.md`（工具名计数 102 → 104）、各模块 README、`CHANGELOG.md` | 与实现同步 |

**下游影响矩阵**

| 下游 | 生产者 → 消费者 | 存储 / wire | 前端 reducer | 兼容口径 |
|---|---|---|---|---|
| wire `tools` | 装配域 → agent 循环 | 无 schema 变化，内容变少 | 不涉及 | `off` 逐字一致；`auto` 为显式语义变更（§0.9） |
| token 计量 / `ContextUsageView` | `kernel/context` → 状态页 | 不变 | **不改**：`tool_schema` 分段自然变小 | 纯读数变化 |
| 哨兵（内部事件，`WireMaterial`） | `kernel/context` → transcript | **加法**：块内新增行；旧行无此段 | 不涉及 | `ParseToolsSentinel` 只认定界与 epoch，旧行照常通过；Digest 覆盖新字节 |
| 工具行事件 | `toolhooks/projection.go` → hub → 前端 | 不变 | **不改**：行名仍是信封名 `mcp_call`，参数里带 `server` / `tool` | 展示 refinements 另议（§4.5 Q2） |
| 审批卡 | 权限门（内层真名）→ broker → 前端 | 不变 | **不改**：`ToolName` 即真名 | 与直接调用同形 |
| 超大结果归档 | 控制器按事件大小判定 → `result_ref` | 不变 | 不改 | 与工具名无关，须有用例钉住 |
| 插件生命周期 | `plugin/manager.go` → `AttachMCPServer` | 不变 | 不改 | 插件激活仍即时连接；其工具按同一预算规则决定是否延迟 |
| `dot-sessiond` | 白名单 | 不变 | 不改 | 两工具不在白名单，物理拔手 |
| 结构门禁 | `test/`、`e2e/` | — | — | 自动覆盖；闭包棘轮若 +1 需登记理由（§5.1） |

---

## 2 调研依据与架构

### 2.1 外部条款摘要

MiniMax Code 技术报告（同一模型、八款 Harness、230 任务）中与本包直接相关的实测：

| 条款 | 数值 | 对本包的含义 |
|---|---|---|
| 162 个 MCP 工具全量内联 | 46 168 token / 请求；占输入约 60%，缓存命中下仍是加权成本最大单项（约 40%） | 扩展工具的 Schema 是"每轮重复付费"的静态前缀 |
| 延迟加载阈值 | 数量 > 64 或 Schema > `min(27 500, 0.15 × window)` | 阈值沿用为初始值，M0 基线后校准（§4.5 Q1） |
| 延迟加载效果（162 工具） | 输入 1 016k → 545k；加权成本 −43.8%（95% CI [−64.3%, −25.8%]）；通过率 +4.5 pt | 省钱主收益；质量不降才成立 |
| 延迟加载代价 | 每会话请求数 13.3 → 16.8（+26%）；调用错误 0.13 → 0.26 | 必须在质量门禁里成对报告（§0.11） |
| 目录的作用 | 无目录 −11.6%，有目录 −39.2%；首次有效调用 6.3 → 3.8 轮 | 目录不是可选项 |
| 单 MCP 工具占用 | 内联约 285 token → 延迟后约 12 token | 持有成本降一个数量级以上 |
| 窗口冻结 | 工具变更后前缀字节一致率 0% → 100%，未缓存输入 −95.9% | Seelex 既有纪元 + 哨兵已是此机制 |
| 跨语言召回 | 中文查英文 Schema：Recall@5 = 0.111；精确名 24/24 | 检索设计的第一约束 |

### 2.2 包级架构图

```mermaid
flowchart LR
    subgraph BOOT["boot/sessiondapp"]
        T["tools.go<br/>注册 mcp_search / mcp_call<br/>mcp_load / mcp_list 回执"]
    end
    subgraph ASM["backend/engine/assemble"]
        FR["runtime_tool_epoch.go<br/>frozenToolRuntime"]
        DF["runtime_tool_defer.go<br/>wireToolPolicy / callAdapter<br/>会话级延迟集快照"]
        RM["runtime_mcp.go<br/>宿主转发面"]
    end
    subgraph MCP["backend/engine/mcp"]
        MG["mcp.go Manager"]
        BUD["budget.go<br/>SplitBudget"]
        CAT["catalog.go<br/>Catalog / EntryName"]
        SRC["search.go"]
        RCP["receipt.go"]
    end
    subgraph REG["backend/tool/registry"]
        POL["policy.go Filter"]
        PG["permission_judge.go<br/>Judge 读真名与真声明"]
        TD["tool_decl.go<br/>动态保守声明"]
    end
    subgraph KC["kernel/context · kernel/task"]
        PK["prefix_key.go<br/>frozenToolsFor / 哨兵"]
        CE["context_epochs.go<br/>RenderToolsSentinelWithDeferred"]
        TC["token_counter.go"]
    end
    subgraph IDX["kernel/textindex"]
        TK["Tokenize"]
        BM["BM25"]
    end
    subgraph UP["上游 Seele（vendor，不改）"]
        BRR["agent/bridge RegistryRuntime"]
        TR["tools.Registry 中间件链"]
        MP["tools/mcp Provider"]
    end
    T --> RM
    RM --> MG
    RM --> DF
    DF --> BUD
    MG --> CAT
    RM --> SRC
    SRC --> CAT
    SRC --> IDX
    FR --> DF
    DF --> POL
    DF --> BRR
    BRR --> TR
    TR --> PG
    PG --> TD
    MG --> MP
    MG --> TR
    PK --> FR
    PK --> CE
    PK --> TC
    DF -. "DeferredToolCatalogPort" .-> PK
```

依赖方向（全部单向，均为既有方向的延伸）：`boot → assemble → {mcp, registry} → kernel/*`；
`mcp → kernel/textindex`、`mcp → kernel/limit`；**禁止** `kernel/* → backend/*`、`mcp → assemble`、前端 / hub 感知本包。

### 2.3 数据流 / 时序图

```mermaid
sequenceDiagram
    autonumber
    participant M as 模型
    participant AG as agent 循环
    participant FR as frozenToolRuntime
    participant RG as tools.Registry
    participant SR as mcp_search 处理器
    participant CL as mcp_call 处理器
    participant CA as callAdapter
    participant MC as MCP 域
    participant J as 权限门 Judge
    participant SV as MCP server

    Note over M,FR: wire 工具集 = 静态面 + mcp_search + mcp_call，延迟工具不在其中
    M->>AG: mcp_search(query)
    AG->>FR: Dispatch
    FR->>RG: 外层链，信封声明 FSRead/Routine 判 allow
    RG->>SR: Execute
    SR->>MC: Catalog 与检索
    SR-->>M: 命中条目的完整 parameters，作为工具结果进入历史
    M->>AG: mcp_call(server, tool, arguments)
    AG->>FR: Dispatch
    FR->>RG: 外层链，信封判 allow
    RG->>CL: Execute
    CL->>MC: EntryName(server, tool) 与延迟集校验
    CL->>CA: Dispatch(真名, arguments)
    CA->>CA: 按 Policy.Filter 复核可见性
    CA->>RG: Dispatch(真名)
    RG->>J: Decide(真名, 真声明, 原始参数)
    alt plan 模式
        J-->>CL: deny effect_not_allowed
    else confirm 或 auto_high
        J->>J: 审批卡，ToolName 为真名
        J-->>CL: 用户决定
    else full 模式
        J-->>CL: allow
    end
    RG->>SV: tools/call
    SV-->>CL: 结果原文
    CL-->>M: 结果原文，与直接调用同形
```

跨包边界与判定发生点：

- **预算判定**发生在 `assemble`（wire 适配器）调用 `mcp.SplitBudget` 处，每次会话冻结 wire 工具集时执行一次；
- **可见性**发生两次且是同一份 `Policy.Filter`：外层（wire，含剥离）与内层（调用复核）；
- **权限判定**只发生一次：内层条目的中间件链，名字与声明都是真名条目的；
- **目录进上下文**只有两条路：哨兵（纪元变化时）与工具结果（`mcp_search` / `mcp_load` / `mcp_list`）。

### 2.4 决策流（切分）

```mermaid
flowchart TD
    A["可见工具全集 V = Policy.Filter 对注册表公开快照"] --> B{"mcp_defer_mode == off?"}
    B -- 是 --> I["内联 = V，延迟 = 空。现状逐字不变"]
    B -- 否 --> C["M = V 中属于 MCP 目录的条目"]
    C --> D{"mode == on<br/>或 count(M) 大于 max_inline<br/>或 schemaTokens(M) 大于 budget"}
    D -- 否 --> I
    D -- 是 --> E["内联 = V − M，延迟 = M，整族转延迟"]
    E --> F["budget = min(schema_tokens, 窗口 × window_percent%)"]
    F --> G["写会话级延迟集快照，wire 工具集变化触发纪元 +1 与一条哨兵"]
```

---

## 3 现状与缺陷

### 3.1 现状结构

MCP 工具进入模型请求的三条入口，终点相同：

| 入口 | 位置 | 行为 |
|---|---|---|
| `mcp.yaml` 冷启动 | [`tools.go:560`](../../boot/sessiondapp/tools.go) `RegisterMCPLoadTool` → [`mcp.go:201`](../../backend/engine/mcp/mcp.go) `Load` | 登记不连接；`mcp_load` 后 attach + `tools/list` |
| `mcp_create` + `mcp_load` | [`tools.go:843`](../../boot/sessiondapp/tools.go) | 同上，内存态 |
| 插件激活 | [`manager.go:426`](../../backend/engine/plugin/manager.go) `attachLocked` → [`mcp.go:95`](../../backend/engine/mcp/mcp.go) `Attach` | **即时**拉起进程并注册，server 名为 `<plugin>__<server>` |

汇聚链：

1. **注册**：[`mcp.go:262`](../../backend/engine/mcp/mcp.go) `refreshTools` → [`runtime_tools.go:29`](../../backend/engine/assemble/runtime_tools.go)
   `mcpRegistryAdapter.Register`：整个 provider 注册进注册表，并为每个工具登记保守声明
   （[`tool_decl.go:48`](../../backend/tool/registry/tool_decl.go)，`Proc` / `Dangerous`，[`decls.go:401`](../../backend/limit/policy/decls.go)）。
2. **wire**：[`runtime_build.go:267`](../../backend/engine/assemble/runtime_build.go) 用 `visibilityPolicy.Filter` 构造 `RegistryRuntime`，
   再套 `frozenToolRuntime`（`:276`）；`VisibleTools` = 可见面全量，含每个工具的完整 `parameters`
   （[`runtime_tool_epoch.go:25`](../../backend/engine/assemble/runtime_tool_epoch.go)）。
3. **计量**：[`coordinator.go:663`](../../kernel/context/coordinator.go) → `CountFixedTokens`
   （[`token_counter.go:123`](../../kernel/task/token_counter.go)：`tool_token_overhead + name + description + SchemaTokens`），
   落在 `ContextUsageView.tool_schema` 分段。
4. **纪元与哨兵**：工具面变化 → [`runtime_tools.go:429`](../../backend/engine/assemble/runtime_tools.go) `InvalidateToolEpochs`
   （全会话纪元 +1）→ 回合边界追加一条 `⟦toolset⟧` 块（[`prefix_key.go:176`](../../kernel/context/prefix_key.go)、
   [`context_epochs.go:249`](../../kernel/task/context_epochs.go)）。
5. **调用**：[`runtime_tool_epoch.go:49`](../../backend/engine/assemble/runtime_tool_epoch.go) → 上游 `RegistryRuntime.Dispatch`
   （[`registry_runtime.go:96`](../../vendor/github.com/RedHuang-0622/Seele/agent/bridge/registry_runtime.go) 复核可见性）→
   `Registry.Dispatch` → 该条目的中间件链 → 权限门以**条目名**判定
   （[`registry_state.go:421`](../../backend/tool/registry/registry_state.go)、[`permission_judge.go:79`](../../backend/tool/registry/permission_judge.go)）。

既有取舍已记录在案：[catalog 冻结 + 哨兵限权](../arch/context-prefix-stability-l1.md) 的代价是"请求里常驻全量工具定义"。
本包不改这条取舍的冻结部分，只把"全量"收回到预算内。

### 3.2 编号缺陷表

| 编号 | 现象 | 根因（`文件:行`） | 能证明它的红测 |
|---|---|---|---|
| **D1** | MCP 工具一旦注册，其完整 Schema 常驻此后每轮请求；无任何预算闸 | [`mcp.go:262`](../../backend/engine/mcp/mcp.go) 整 provider 注册；[`runtime_build.go:267`](../../backend/engine/assemble/runtime_build.go) wire = 可见面全量 | `TestMCPToolsOverBudgetAreDeferredFromWire` |
| **D2** | 模型没有"按需取 Schema"的入口，也没有工具级目录（只有 server 级的 `mcp_list` 计数） | [`tools.go:890`](../../boot/sessiondapp/tools.go) `mcp_list` 只回 `name / loaded / alive / tools` | `TestMCPListReceiptExposesToolCatalog` |
| **D3** | 没有统一调用入口，无法在"工具不在 wire"的前提下调用 | 注册面无此工具（[`test/tool_meta_declaration_test.go`](../../test/tool_meta_declaration_test.go) 的扫描面可证） | `TestMCPInvokeJudgesUnderRealToolNameAndDecl` |
| **D4** | 条目名随已连接 server 数量漂移：单 server 用裸名，多 server 加 `server__` 前缀 | 上游 [`provider.go:186`](../../vendor/github.com/RedHuang-0622/Seele/tools/mcp/provider.go) `multiServer` 分支；[`notes.go:58`](../../backend/engine/mcp/notes.go) 已为其写了前缀兼容 | `TestMCPEntryNameIsStableAcrossServerCount` |
| **D5** | 工具面 Schema 预算不可配、不可校验 | [`limits.go:141`](../../kernel/limit/limits.go) 仅有 `tool_token_overhead`（估算常数），无预算键 | `TestMCPDeferLimitsRejectUnknownModeAndRanges`、`TestDeferBudgetIsMinOfTokensAndWindowPercent` |
| **D6** | 仓库已有三份同口径 `tokenize`；新检索若自带分词即第四份 | [`memory.go:167`](../../backend/engine/context/seelectx/memory/memory.go)、[`search.go:116`](../../store/memory/search.go)、[`search.go:129`](../../store/artifact/search.go) | `TestTokenizerHasNoFourthImplementation` |
| **D7** | 哨兵只列可用工具名，无法表达"存在但需先取 Schema"的工具 | [`context_epochs.go:249`](../../kernel/task/context_epochs.go) `RenderToolsSentinel` 只有 `available / added / removed` | `TestToolsSentinelCarriesDeferredCatalogWithinBudget` |
| **D8** | 加载回执不告知调用方式，模型在延迟模式下会直接点名一个不在 wire 的工具 | [`tools.go:591`](../../boot/sessiondapp/tools.go) 固定文案"请重新发起需要这些工具的任务" | `TestMCPLoadReceiptTeachesDeferredCallPath` |
| **D9** | 分词实现散落，检索质量口径（ASCII 词 + CJK 2-gram）没有唯一的归属包 | 同 D6 | `TestTokenizeMatchesMemorySearchRule`（搬迁前特征测试） |

说明：D4 在 `off` 模式下保持现状并登记为已知边界；本包只在延迟面内用 `EntryName` 吸收漂移（E7）。

### 3.3 缺陷与用例的对应关系

| 用例 | 覆盖缺陷 | 断言要点 |
|---|---|---|
| `TestMCPToolsOverBudgetAreDeferredFromWire` | D1 | 合成 40 工具假 provider：wire 面不含延迟工具；`CountFixedTokens` 满足 E1；静态面全在 wire |
| `TestWireToolsAndTokenAccountingShareOneSplit` | D1 / I-2 | 计量目录与 wire 面的名字集合逐项相等 |
| `TestMCPDeferOffKeepsWireToolsByteIdentical` | E3 | `off` 下名字、顺序、Schema 字节与基线逐项一致 |
| `TestMCPListReceiptExposesToolCatalog` | D2 | 已连接 server 回工具名与一行描述；未连接只回名字 |
| `TestMCPInvokeJudgesUnderRealToolNameAndDecl` | D3 / E2 | 四模式判定；审批卡 `ToolName` 为真名 |
| `TestMCPInvokeDecisionEqualsDirectCallAcrossModes` | I-4 | 同一输入经两条路径，决定、理由码、错误文本逐字相等 |
| `TestMCPInvokeRefusesNonDeferredAndUnknownTargets` | I-3 | 内联工具、未知 server / tool 均结构化拒绝且不触达 handler |
| `TestMCPInvokeRejectsInvisibleTargetForSession` | I-3 | 插件面不含该 server 的会话调用 → `ErrToolNotVisible` 同形错误 |
| `TestMCPEntryNameIsStableAcrossServerCount` | D4 / E7 | 1 个与 2 个 server 下 `(server, tool)` 解析到同一条目且调用成功 |
| `TestMCPDeferLimitsRejectUnknownModeAndRanges` | D5 | 非法 mode、`percent ∉ (0,100]`、`tokens <= 0` 均启动期报错 |
| `TestDeferBudgetIsMinOfTokensAndWindowPercent` | D5 | `min` 关系与边界值 |
| `TestTokenizerHasNoFourthImplementation` | D6 | 源码扫描：`store/` 之外不得存在第二个 `func tokenize(`；`store/` 两处进台账 |
| `TestTokenizeMatchesMemorySearchRule` | D9 | 搬迁前后对同一组用例输出逐项相等（特征测试） |
| `TestToolSearchExactNameRanksFirst` | 1.1 | 精确名命中置顶，BM25 分数不参与排序 |
| `TestToolSearchCJKQueryFallsBackToCatalog` | 1.1 | 中文查询无命中时返回目录页与提示，而不是空结果 |
| `TestToolSearchResultStaysWithinBudget` | E1 | 结果 Schema 总量不超过 `mcp_search_result_tokens`，截断置 `truncated` |
| `TestToolsSentinelCarriesDeferredCatalogWithinBudget` | D7 | 预算内逐工具、超预算折叠为计数；`ParseToolsSentinel` 通过；`Digest` 覆盖 |
| `TestToolsSentinelEscapesDelimitersInCatalog` | D7 | 目录文本含 `⟦` 时被转义，块仍可解析 |
| `TestMCPLoadReceiptTeachesDeferredCallPath` | D8 | 延迟模式下回执含目录、`mcp_search` → `mcp_call` 顺序 |
| `TestDeferredToolDirectCallReturnsStructuredHint` | D8 | 直接点名延迟工具 → 含"deferred"与两工具名的错误 |
| `TestMCPCallOversizedResultIsArchivedAsReference` | 下游矩阵 | 信封路径的大结果同样归档为 `result_ref` |

---

## 4 里程碑与测试

### 4.1 里程碑（每步带验收门，不通过不进下一步）

| 里程碑 | 内容 | 验收门 |
|---|---|---|
| **M0 基线与红测** | 不动生产代码。写齐 §3.3 全部用例；加一枚探针用例 `TestProbeToolFaceSchemaBaseline`（以 `SEELEX_MCP_DEFER_PROBE=1` 启用，否则 `t.Skip`）量出**静态工具面 Schema token** 与**合成 MCP 面**的基线（`t.Logf` 输出），并把数字写回本文 §3.1 | §6 表中全部用例为**红**，且失败原因与缺陷描述一致（不是编译错误或用例自身写错）；探针数字落盘；`go vet ./...` 绿 |
| **M1 延迟面骨架** | 配置键与校验；`budget.go` / `catalog.go` / `receipt.go`；wire 与 call 两个适配器；会话级延迟集快照；`mcp_call`；`mcp_search` 最小版（空查询列目录 + 精确 / 前缀名命中，**不含 BM25**）；`frozenToolRuntime.Dispatch` 提示。出厂仍 `off` | D1、D3、D4、D5、D8 对应用例转绿；`TestMCPDeferOffKeepsWireToolsByteIdentical` 绿；一致性用例绿；`go test ./backend/... ./kernel/... ./boot/... -count=1` 绿；提交后 §14 冒烟全绿 |
| **M2 检索与目录** | `kernel/textindex`（移入 `tokenize` + BM25）；`search.go` 完整版；哨兵目录段（`kernel/task` + `kernel/context`）；`mcp_load` / `mcp_list` 回执；**出厂切 `auto`**；两工具 description 写入调用顺序教学 | D2、D6、D7、D9 对应用例转绿；`seelectx/memory` 内 `tokenize` 零残留；E4 探针用例 `UnexpectedMiss = 0`；E5 纪元用例绿；全链用例 `TestMCPDeferSearchThenCallReachesFakeServer` 绿；脚本化回放通过率不降（§5.5）；§14 冒烟全绿 |
| **M3 验收与文档** | 根 README / README_EN 计数、各模块 README 与函数索引（`python scripts/gen_core_readme_index.py`）、`config/seelex.yaml` 注释、`CHANGELOG.md` Unreleased 段、`backend/engine/mcp/README.md` 的「延迟加载」小节；`store/` 两处 `tokenize` 的归并登记（走 [external-change-protocol](../2026-10-27-store-ddd-split/external-change-protocol.md)，**不在本包执行**） | 文档链接全通（`python scripts/check_readme_refs.py`）；`test/tool_meta_declaration_test.go` 点名两工具已分封且已声明；全量 `go test ./... -count=1 -timeout=120s` 与 CI 口径一致；交付清单含 §0.3 的"删除 / 合并清单" |

每个里程碑的子代理任务包按 AGENTS §11：扁平、最小上下文、文件单车道；`runtime_build.go`、`tools.go`、
`decls.go`、`policy.go`、`prefix_key.go` 为单车道文件。

### 4.2 新增测试设置

- **假 MCP 源**：沿用 [`notes.go`](../../backend/engine/mcp/notes.go) 已支持的 `providerSource` 假实现
  （`ProviderName` / `ServerNames` / `Tools`），不经真实 MCP 进程；合成工具按"名称 + 描述 + N 个字符串参数"
  生成，Schema token 由真实 `summarizeSingleTool` 计算（不自己估）。
- **矩阵**：`mode ∈ {off, on, auto}` × `工具数 ∈ {0, 10, 40, 100}` × `权限模式 ∈ {confirm, auto_high, plan, full}`
  × `server 数 ∈ {1, 2}`；断言项见 §3.3。
- **结构断言**：
  - 依赖：`backend/engine/mcp` 不得 import `backend/engine/assemble`、`application`、`gui`、`tui`；
  - 单一实现：`TestTokenizerHasNoFourthImplementation`（源码扫描，台账只许收缩）；
  - 教学：`TestMCPDeferToolsAreTaughtToTheModel`——两工具 description 同时出现对方名字与"先 search 后 call"的顺序词。
- **边界**：预算恰好等于阈值（不延迟）、超 1 token（延迟）、`limit` 上限、目录文本含定界符、`server` 名含 `__`。
- **并发**：`TestMCPDeferConcurrentSearchAndCall`——N 个 goroutine 同时搜索 / 调用 / 触发 `InvalidateToolEpochs`，
  在 `-race` 下无竞态且每次调用要么成功要么结构化拒绝。

### 4.3 旧测试翻新清单

| 文件 | 处置 | 说明 |
|---|---|---|
| [`backend/engine/assemble/mcp_provider_test.go`](../../backend/engine/assemble/mcp_provider_test.go) | 保留 | 小面内联 + `off` 语义不变；延迟变体另起文件 |
| [`backend/engine/assemble/mcp_integration_test.go`](../../backend/engine/assemble/mcp_integration_test.go) | 保留 | 只测熔断通道与栈，不涉及 wire |
| [`backend/engine/assemble/runtime_tool_epoch_test.go`](../../backend/engine/assemble/runtime_tool_epoch_test.go) | 保留 + 追加 | 不改既有三条；新增直接点名提示用例 |
| [`backend/engine/assemble/tool_schema_tokens_test.go`](../../backend/engine/assemble/tool_schema_tokens_test.go) | 保留 | 计量口径不变 |
| [`backend/engine/mcp/notes_test.go`](../../backend/engine/mcp/notes_test.go) | 保留 | 装饰器不改 |
| [`kernel/task/context_epochs_test.go`](../../kernel/task/context_epochs_test.go) | 保留 + 追加 | `TestToolSentinelRoundTripRejectsTruncation` 必须仍绿 |
| [`kernel/context`](../../kernel/context) 前缀相关用例 | 保留 + 追加 | 新增 E4 / E5 用例 |
| [`test/tool_meta_declaration_test.go`](../../test/tool_meta_declaration_test.go) | **不改** | 自动把两工具纳入分封与声明判据 |
| [`test/tool_face_prompt_consistency_test.go`](../../test/tool_face_prompt_consistency_test.go) | **不改** | 其匹配族不含 `mcp_*`；教学写在 description，另由教学用例钉住 |
| [`backend/engine/context/seelectx/memory`](../../backend/engine/context/seelectx/memory) 的 `tokenize` 用例 | **改写**（M2） | 随函数迁入 `kernel/textindex`，原包留一行转发直到 M3 归零 |
| 根 `README.md` / `README_EN.md`（3 处计数） | 改写（M3） | 102 → 104 个工具名，行数同步 |

### 4.4 登记的后续批次（不在本包）

| 事项 | 归属 | 删除 / 落地里程碑 |
|---|---|---|
| 插件激活时的 MCP server 改为懒连接（现在即时拉进程） | `backend/engine/plugin` + MCP 域 | 待单独立项；本包的延迟加载使"连接"与"暴露 Schema"解耦，是其前置 |
| 按 MCP `readOnlyHint` 细化动态声明（现在一律 `Proc` / `Dangerous`） | `backend/limit/policy` + `backend/tool/registry` | 待单独立项；可让只读 MCP 工具在 `plan` 模式可用 |
| `store/memory`、`store/artifact` 两处 `tokenize` 改调 `kernel/textindex` | store 域（走外部变更协议） | 登记台账；归零命令见 §5.1 |
| `seelectx/memory` 的一行转发 | `backend/engine/context` | M3 归零 |

### 4.5 待用户裁决

- **Q1 阈值与出厂档**：是否沿用 MiniMax 的 `27 500 token / 15% 窗口 / 64 个`，待 M0 基线数字出来后定。
- **Q2 对话行展示**：`mcp_call` 行是否在标题里显示内层真名（涉及前端，本包默认不改）。
- **Q3 工具命名**：本文用 `mcp_search` / `mcp_call`（与既有 `mcp_load` / `mcp_list` / `mcp_create` 同族）；
  若预期将来把插件工具也纳入延迟面，可改为 `tool_search` / `tool_call`。改名成本在 M2 前很低。
- **Q4 `auto` 是否对子会话同样生效**：默认是（同一套装配），如需只对主会话启用请在 M1 前说明。

---

## 5 验证与保障

### 5.1 lint 与结构门禁清单

| 门禁 | 命令 | 本包关注点 |
|---|---|---|
| 格式 / 静态 | `gofmt -l .`、`go vet ./...` | — |
| 注册面分封与声明 | `go test ./test/ -run 'TestEveryRegisteredTool' -v` | 两工具必须被点名已分封、已声明 |
| 文件命名 | `go test ./e2e/ -run SemanticFileName -v` | 新文件只用语义名（`budget.go`、`catalog.go`…），不得带里程碑编号 |
| 闭包棘轮 | `go test ./e2e/ -run 'Sessiond' -v` | `kernel/textindex` 进入 sessiond 闭包；若计数 +1，登记理由：零依赖纯函数叶子包，被 MCP 域消费 |
| 单一实现棘轮 | `go test ./test/ -run 'TestNoSecond\|TestSingle' -v` | 不新增判据副本 |
| 文档链接 | `python scripts/check_readme_refs.py` | 模块 README 与本文 |
| 模块索引 | `python scripts/gen_core_readme_index.py` | 受影响包的函数索引刷新 |
| 前端 | `node --test gui/frontend/dist/*.test.mjs` | 前端零改动，应保持全绿 |
| 分词台账归零（后续批次） | `TestTokenizerHasNoFourthImplementation` 的台账项减至 0 | 见 §4.4 |

### 5.2 性能（热路径基准 + 目标值）

| 基准 | 目标 |
|---|---|
| `BenchmarkSplitBudget`（200 工具） | P50 ≤ 50 µs，0 次分配（除返回切片） |
| `BenchmarkToolSearch`（200 条目，CJK 查询） | P50 ≤ 2 ms；索引只在注册表版本变化时重建（缓存键 = `toolCatalogVersion`） |
| `BenchmarkFrozenVisibleToolsWithDeferral` | 相对现状不劣化超过 10% |
| `BenchmarkWireTokenCount` | 断言 E1 的确定性判据，不断言墙钟 |

`-race` 与 `pprof` 采样分离：基准在无 `-race` 下跑 6 轮取中位数。

### 5.3 锁竞争

- 结构断言：`mcp_call` 处理器在**不持有**注册表写锁、不持有会话锁的情况下调用 `callAdapter.Dispatch`
  （上游 `Dispatch` 仅在取条目时持读锁，随后释放）。
- 会话级延迟集快照用 `atomic.Pointer` 整体替换，读侧无锁；写侧只在 wire 冻结时发生。
- 并发一致性：§4.2 的并发用例 + `-race`；`InvalidateToolEpochs` 与在途调用交错时，调用结果只能是
  "按旧快照成功"或"按新纪元结构化拒绝"，不得出现半更新视图。

### 5.4 数据竞争

`-race` 范围：`./backend/engine/mcp/... ./backend/engine/assemble/... ./kernel/textindex/... ./kernel/task/... ./kernel/context/...`。
竞态面：延迟集快照、条目名快照、检索索引缓存、纪元表。Linux CI 的全量 `-race -covermode=atomic -coverpkg=./...` 照跑；
Windows 本地若 `CGO_ENABLED=0` 不得声称 race 已执行。

### 5.5 上游接入口（证明新能力被链路真正消费）

| 能力 | 消费者 | 证明用例 |
|---|---|---|
| `mcp_search` | 模型（经 agent 循环） | `test/mcp_defer_full_chain_test.go`：`TestMCPDeferSearchThenCallReachesFakeServer`——脚本化引擎先发 `mcp_search` 再发 `mcp_call`，假 MCP 源断言收到正确 `server / tool / arguments` |
| `mcp_call` 的判定 | 权限门 | `TestMCPInvokeDecisionEqualsDirectCallAcrossModes` |
| 哨兵目录段 | 模型 | `TestToolsSentinelCarriesDeferredCatalogWithinBudget` + E4 探针 |
| 配置键 | 装配 | `TestMCPDeferModeFlipsWireTools`：同一运行时下 `off` → `on` 触发一次纪元 +1 且仅一次 |

**质量门禁回放**：同一份脚本化任务集分别以"直接调用"与"先搜后调"两条路径回放，
断言通过率相等，并记录请求数增量（预期 +1 至 +2 轮）与 wire token 降幅。
真实模型的 A/B 成本口径（`τ = 未缓存输入 + α_c·缓存输入 + α_o·输出`）作为 M3 的可选人工冒烟，不作硬门禁。

### 5.6 反孤立门禁

- **新词表项必须有消费者**：`mcp_search`、`mcp_call` 必须出现在自身的 description 教学里并注册进会话宿主
  （`TestMCPDeferToolsAreTaughtToTheModel`）；`DeferConfig` 六个键必须各有一枚改变行为的用例。
- **被删符号必须零引用**：`seelectx/memory.tokenize` 迁出后，`grep -rn "func tokenize(" backend/` 零命中；
  `RenderToolsSentinel` 保留为委托壳（有调用方），不新增第二个渲染实现。

---

## 6 红测复跑

复跑命令（M0 时全部应**红**；对应里程碑完成后转**绿**）：

```bash
go test ./backend/engine/mcp/... -run 'TestMCPEntryNameIsStableAcrossServerCount|TestDeferBudgetIsMinOfTokensAndWindowPercent|TestMCPLoadReceiptTeachesDeferredCallPath' -v -count=1
go test ./backend/engine/assemble/ -run 'TestMCPToolsOverBudgetAreDeferredFromWire|TestWireToolsAndTokenAccountingShareOneSplit|TestMCPDeferOffKeepsWireToolsByteIdentical|TestMCPInvoke|TestMCPListReceiptExposesToolCatalog|TestDeferredToolDirectCallReturnsStructuredHint|TestMCPCallOversizedResultIsArchivedAsReference|TestMCPDeferModeFlipsWireTools' -v -count=1
go test ./kernel/limit/ -run 'TestMCPDeferLimitsRejectUnknownModeAndRanges' -v -count=1
go test ./kernel/task/ -run 'TestToolsSentinel' -v -count=1
go test ./kernel/textindex/ -run 'TestTokenizeMatchesMemorySearchRule' -v -count=1
go test ./test/ -run 'TestTokenizerHasNoFourthImplementation|TestMCPDeferSearchThenCallReachesFakeServer|TestMCPDeferToolsAreTaughtToTheModel|TestEveryRegisteredTool' -v -count=1
```

> 包路径以 M0 落地时的实际位置为准；`kernel/textindex` 在 M2 之前不存在，该行届时才会由"无法导入"变为可运行。

| 缺陷 | 用例 | 期望（改前 → 改后） | 未转绿时的归属 |
|---|---|---|---|
| D1 | `TestMCPToolsOverBudgetAreDeferredFromWire` | 红（wire 含延迟工具）→ 绿（M1） | `backend/engine/assemble` wire 适配器 |
| D1 / I-2 | `TestWireToolsAndTokenAccountingShareOneSplit` | 红 → 绿（M1） | 同上 |
| E3 | `TestMCPDeferOffKeepsWireToolsByteIdentical` | 绿 → 绿（基线用例，全程不得变红） | 同上 |
| E5 | `TestMCPDeferModeFlipsWireTools` | 红 → 绿（M1） | 同上（纪元 +1 且仅一次） |
| D2 | `TestMCPListReceiptExposesToolCatalog` | 红 → 绿（M2） | `backend/engine/mcp/receipt.go` + `boot/sessiondapp/tools.go` |
| D3 / E2 / I-4 | `TestMCPInvokeJudgesUnderRealToolNameAndDecl`、`TestMCPInvokeDecisionEqualsDirectCallAcrossModes` | 红 → 绿（M1） | `runtime_tool_defer.go` + `runtime_build.go` |
| I-3 | `TestMCPInvokeRefusesNonDeferredAndUnknownTargets`、`TestMCPInvokeRejectsInvisibleTargetForSession` | 红 → 绿（M1） | 同上 |
| D4 / E7 | `TestMCPEntryNameIsStableAcrossServerCount` | 红 → 绿（M1） | `backend/engine/mcp/catalog.go` |
| D5 | `TestMCPDeferLimitsRejectUnknownModeAndRanges`、`TestDeferBudgetIsMinOfTokensAndWindowPercent` | 红 → 绿（M1） | `kernel/limit`、`budget.go` |
| D6 / D9 | `TestTokenizerHasNoFourthImplementation`、`TestTokenizeMatchesMemorySearchRule` | 红 → 绿（M2；特征测试先行，迁移前后都绿才算通过） | `kernel/textindex` |
| 1.1 | `TestToolSearchExactNameRanksFirst`、`TestToolSearchCJKQueryFallsBackToCatalog`、`TestToolSearchResultStaysWithinBudget` | 红 → 绿（M2） | `backend/engine/mcp/search.go` |
| D7 | `TestToolsSentinelCarriesDeferredCatalogWithinBudget`、`TestToolsSentinelEscapesDelimitersInCatalog` | 红 → 绿（M2） | `kernel/task/context_epochs.go`、`kernel/context/prefix_key.go` |
| D8 | `TestMCPLoadReceiptTeachesDeferredCallPath`、`TestDeferredToolDirectCallReturnsStructuredHint` | 红 → 绿（M1） | `receipt.go`、`runtime_tool_epoch.go` |
| 接入口 | `TestMCPDeferSearchThenCallReachesFakeServer` | 红 → 绿（M2） | `test/` |

判定标准是**行为变正确**，不是"断言被放宽"：任何用例若因实现困难而需要修改断言，先停手上报，不得改测试迁就实现。
