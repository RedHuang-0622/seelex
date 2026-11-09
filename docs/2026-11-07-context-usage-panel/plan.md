# feat 开发文档：会话上下文用量占比面板（context-usage-panel）

状态：**M1+M2 已实现（2026-11-07，未 commit）**——快照投影 + 前端占比图 + wire schema 计量落地；M3/M4 暂缓。本文是一次性工作包，不冒充长期事实来源；实现完成后以代码与测试为准（`kernel/context/usage_view.go`、`gui/frontend/dist/context-usage-bar.js`、`backend/engine/assemble/runtime_tools.go` 的 `summarizeTools`）。

预览沙盘：见同轮对话内嵌的交互预览（分段占比图 + 图例表 + 工具错误占比 + 压缩模拟）。

---

## 0. 大白话开场（先说人话）

把一次 LLM 请求想象成**一个行李箱**：

- 系统提示词、工具 schema 是**你每次出门都必带的打底衣物**（固定层，稳定、可缓存）；
- messages 历史是**一路旅行攒下的旧衣服**（历史层，越攒越多）；
- draft（当轮输入）是**手上正往里塞的那一件**；
- work board 是**放在背包里还没塞进箱子的清单**——没塞进去（未注入）你也该知道它有多大；
- 压缩（compaction）是** vacuum 压缩袋**：把旧衣服抽成一小包（compact seq）；
- 压缩触发线是**箱子上的红线**：过了线就必须压缩；
- 幻觉缓冲（安全预留）是**红线之后强制留出的空隙**——不是给你装的，是防止拉链崩开（模型挤压输出、产生幻觉）。

这个面板就是**给箱子装一个透明刻度尺**：横向柱状占比图，一眼看清每类东西占多少、离红线多远、压缩袋里装了多少，以及**搬运工（缓存）有多少行李根本不用重新搬**（缓存命中）。

## 1. 行业对照（方案的学名）

| 本方案部件 | 学名/行业先例 |
|---|---|
| 横向分段占比图 | Claude Code `/context`、OpenAI Playground token breakdown |
| 缓存命中 | Anthropic prompt caching（`cache_read_input_tokens` / `cache_creation_input_tokens`）；类比 PG buffer cache hit ratio |
| 压缩触发线 + 安全预留 | JVM GC 触发线 + survivor 区预留；PG autovacuum 阈值 |
| board `active_seq` 未注入可见 | Flink watermark——"进度指示，不是内容本体"，先看到、后注入 |
| 本地前缀复用（L1） | 客户端 KV 前缀缓存；provider 缓存命中目前只有这个**代理指标** |

## 2. 主要计算发生的 role（归属裁决）

**主算力在 sessiond 进程内的 `kernel/context` Coordinator + `kernel/task` 计量器**，不在 GUI、不在 hub、不在 Seele 引擎：

| 计算项 | Owner | 证据 |
|---|---|---|
| 分区计量（system/压缩区/保护窗/尾部/当轮） | `kernel/context`（`ContextZones`，layout.go:158+） | 已实现 |
| 事前估算 + 真实 usage EMA 校准 | `kernel/task`（`CalibratedTokenCounter`，token_counter.go:59-177） | 已实现 |
| 压缩判据（hard 阈值/强制/窗口策略） | `kernel/context/coordinator.go:767-776` | 已实现 |
| 预算推导（base/divisor/hard/target） | `kernel/task/token_counter.go:241-272` | 已实现 |
| 工具成败与错误原因归因 | `application/execution/toolrecord`（Reason 关键词归因） | 已实现 |
| 原始 usage 产出 | Seele 引擎 `session.Loop` 回调 + telemetry（仅 3 个整数：prompt/completion/total） | 已实现 |
| 前端 | **零计算，纯渲染**（GUI 宪法） | — |

刻意不属于：`gui/`（不复制状态机）、`backend/engine/assemble`（只接线不解析 usage）、hub（只扇出不计算）。

## 3. 探针盘点：当前有什么、还缺什么

### 3.1 已有探针/计量设施

| 设施 | 位置 | 说明 |
|---|---|---|
| 冷启动分段探针 | `boot/sessiondapp/sessiond_assembly.go:176-188`（`[probe] stage=… ms=…`） | stderr 输出，hub 落盘 `logs/sessiond-launch-*.log`（hub_launch_log.go） |
| live 事件诊断探针 | `application/hub/server/live_event_probe.go` | `SEELEX_LIVE_EVENT_PROBE=1` 门控 |
| pprof | `main_pprof.go`（build tag `pprof`，:6060） | 含 mutex/block 采样 |
| 请求级 usage | Seele `session/loop.go:297/327` → `kernel/task` `RecordLLMComplete`（task_context_state.go:383-392） | **只有 PromptTokens/CompletionTokens/TotalTokens 三个整数** |
| 分区计量 | `kernel/context/layout.go`（五区 `ContextZones`：stable_prefix/compacted/protected_window/tail/current_input） | **只进压缩帧元数据**（compaction_frame.go:130-146），不进实时前端投影 |
| 固定/流式二分估算 | `kernel/task/token_counter.go:110-139`（`CountFixed`/`CountStream`） | 工具 schema 用 **64 token/工具常数**近似 |
| 本地前缀复用命中 | `kernel/context/prefix_key.go:341` → `ContextCacheView`（contract/dto/context_cache.go） → 快照 `runtime.context_cache` | 自我声明"本地复用事实，非 provider usage" |
| 字节级前缀归因计量器 | `kernel/context/prefixprobe/`（LCPBytes/Divergence/Counters） | **生产只接了 BuildKey**，Observe/Counters 只在测试里跑 |
| 工具统计台账 | `application/execution/toolrecord`（9 类原因稳定词表） + `ToolRecordBoard` RPC | 按需拉取，刻意不进快照（V10 裁决） |
| 累计 token 读数 | `internal/host/engine_port.go:1066-1100` | 全部 llm.after 累加，是"累计消耗"，**不是"当前上下文占用"** |

### 3.2 缺的探针（本 feat 要补的清单）

| 编号 | 缺口 | 打通层级 | 里程碑 |
|---|---|---|---|
| **P1** | 分区计量的**实时前端投影**：ContextZones/ContextLayout 只活在压缩帧里，前端拿不到 | owner 投影（viewstate）+ DTO + schema | **M1** |
| **P2** | 工具 schema **wire 字节级计量**：替换 64 token/工具常数，按实际冻结目录 JSON schema 估 | `kernel/task` `CountFixed` | **M2 已实现**（schema 折算在 `summarizeTools` 就地完成，随目录缓存） |
| **P3** | **provider 真实 cached_tokens 通路**：Seele vendor 在响应解析处就丢弃了缓存字段（全 vendor grep `cached_tokens` 零命中；semconv 只有 input/output 两个属性） | **跨仓库三层**：Seele strategy 解析 → telemetry semconv → `LLMInfo.Usage` → TokenAudit → DTO | **M3** |
| **P4** | prefixprobe 计数器接生产读取面（字节级前缀断裂归因，诊断 L1 命中为什么掉） | `kernel/context` 读取面 | M4（可选） |
| **P5** | board 未注入段的 token 预估：`BoardSnapshot.active_seq` 只是水印，未注入时没有 token 来源 | worktable 注入路径（`composeRequestTail`）旁路预估 | **M1 直接粗估 + M2 行级信封校准**（+4/行，与 CountMessage 单条结构底噪同口径） |

**一句话结论**：分段占比图的**服务端原料基本齐了**（五区计量 + 预算各线 + compact_seq + toolrecord 占比），缺的是把计量结果**投影到前端实时快照**（P1）；**缓存命中目前只有 L1 本地前缀复用这一个代理指标**，provider 真 cached_tokens 在 Seele 模块的解析层就不存在（P3，跨仓库）。

## 4. 数据 journey（引擎 → 像素）

```
Seele 引擎(session.Loop 回调 llm.after + telemetry)
  → kernel/task RecordLLMComplete（usage → TokenAudit.ActualPromptTokens，EMA 校准）
  → kernel/context Coordinator（分区 ContextZones、压缩判据、prefix_key/context_l1）
  → [M1 新增] viewstate 投影：ContextUsageView 拼进 runtime.context_usage
      （先例：ContextCacheView 走 coordinator.go:303-305 同一条投影线）
  → split：sessiond FrontendSnapshot 整体过线（port.Snapshot.View，sessiond_reads.go:62-90）
    mono ：application/session/viewstate 直出
  → gui/bridge.go startRelay：seelex:ready 基线 + seelex:event 逐条（bridge.go:301/325）
  → Wails WebView → runtime-events.js → client-state.js/protocol.js reducer
  → 新渲染件 context-usage-bar.js（照 tool-record-board.js 纯渲染件模式）
  → 右栏状态页 DOM
工具统计：sessiond ToolRecordBoard RPC（application/hub/server/methods.go:85）→ 前端按需拉取（已有，不新建）
```

## 5. 契约先行（先定 DTO/port，再写实现）

### 5.1 新 DTO：`contract/dto/context_usage.go`

```go
// ContextUsageView 报告当前会话上下文占用的分段视图。
// 口径与 ContextCacheView 相同：回合级派生投影，随 turn 变化；
// tool 统计仍走 ToolRecordBoard RPC，不在这里重复。
type ContextUsageView struct {
    Available   bool               `json:"available"`
    UpdatedAt   string             `json:"updated_at"`
    Window      int                `json:"window"`              // 账号档 context_window
    Budget      int                `json:"budget"`              // base − base/divisor
    HardLine    int                `json:"hard_line"`           // 压缩触发线（budget × hard_percent）
    TargetLine  int                `json:"target_line"`         // 压缩后目标线（budget × target_percent）
    SafetyGap   int                `json:"safety_gap"`          // 幻觉缓冲（base/divisor）
    CompactSeq  int                `json:"compact_seq"`         // PrefixWorld.CompactSeq
    Zones       []ContextUsageZone `json:"zones"`               // 分段，稳定顺序见 5.2
    Estimated   int                `json:"estimated_prompt"`    // 校准后估算
    Actual      int                `json:"actual_prompt"`       // 最近一次真实 usage（可为 0）
}

type ContextUsageZone struct {
    Kind     string `json:"kind"`      // system | compacted | tool_schema | history | current_input | board
    Tokens   int    `json:"tokens"`
    Messages int    `json:"messages"`
    Injected bool   `json:"injected"`  // board 未注入时 false（可见但不算占用）
    Source   string `json:"source"`    // estimated | calibrated | actual
}
```

- 顺序契约（前端渲染序，与柱状图一一对应）：`system → compacted → tool_schema → history → current_input → board`；剩余、触发线、安全缓冲由前端从 Window/Budget/HardLine 推导，**不进 zones**。
- `board.Injected=false` 时 Tokens 为**粗估**（按 `BoardSnapshot.active_seq` 对应行集的字符数 × 脚本感知系数估算，source=estimated）；不计入占用百分比与触发线判定（2026-11-07 裁决）。

### 5.2 用户手绘图 ↔ 分段映射

| 柱状图段 | zone kind | 数据来源 | 现状 |
|---|---|---|---|
| 系统提示词 | `system` | `CountFixed` stable prefix 部分 | 半有（估算，含在 fixed 里需拆出） |
| active compact seq | `compacted` | 压缩栈（`ContextCompaction` 栈 + `PrefixWorld.CompactSeq`） | 有计量，无投影 |
| tool schema | `tool_schema` | `CountFixed` 工具信封 | 半有（64/工具常数，M2 换 wire 字节） |
| messages（历史） | `history` | `protected_window` + `tail` 区 | 半有 |
| draft（当前会话/当轮输入） | `current_input` | `current_input` 区（`composeRequestTail`） | 半有 |
| now board active seq（未注入可见） | `board` | `BoardSnapshot.active_seq` 水印 + 行集字符粗估 | **M1 直接粗估**（2026-11-07 裁决） |
| 剩余上下文 | （推导） | Budget − used | 可推导 |
| 压缩触发线 | （推导） | `HardThreshold`（出厂 hard=90%） | 有 |
| 幻觉缓冲 | （推导） | `SafetyReserve = base/divisor`（出厂 divisor=10） | 有 |

术语澄清（防混淆）：压缩里的 `compact_seq`（PrefixWorld/ContextL1）与 work board 的 `active_seq`（看板水印，work_board.go:63）**是两个无关概念**；柱状图上"active compact seq"指前者，"now board active seq"指后者。

### 5.3 缓存命中口径：本期不做（2026-11-07 用户裁决）

- 本期不展示任何缓存命中读数（含 L1 本地前缀复用代理），布局仅预留读数位。
- 诚实口径保留备查：未来启用时，L1 复用（`runtime.context_cache`）与 provider cached_tokens 是两套读数，禁止互相冒充——`context_cache.go:3-4` 已自我声明"本地复用事实，非 provider usage"。
- M3（provider cached_tokens 通路）与 M4（prefixprobe 读取面）随本裁决**暂缓**，见 §7。

### 5.4 传输通道（已裁决：快照投影，2026-11-07）

分段用量走**快照投影**，照 `ContextCacheView` 先例进 `runtime.context_usage`。需要澄清：**这不是"通过存储做多读单写"**——快照链路不经过 store 磁盘，多读单写发生在内存读模型上：

- **写侧（单写者）**：sessiond 进程内的 viewstate 投影 coordinator 是唯一写者。回合中 `kernel/context` 算出分段 → coordinator 更新内存投影 → revision 单调推进 → 发 `snapshot.changed`（bridge.go:301/325 是 GUI 侧的基线与逐条出口）。每回合最多一次写，不存在并发写。
- **读侧（多读者）**：GUI/TUI 各持一份快照副本。首帧整份基线（`seelex:ready`），之后逐条增量；读者回执 `AckEvents` 游标（bridge.go:486-508），落后走重放窗口补发，缺口过大投 `resync.required` 整份重取。读者多、读落后都不碰写者。
- **store 的角色**：`store/` 只持久化会话内容（transcript、压缩帧、tool-record.jsonl），前端从不直接读 store；快照是内存物化视图，store 只是进程重启后的重建源，不在读取路径上。

类比：CQRS 读模型 + change stream——单写者更新读模型，读者靠"基线 + 增量 + 回执"收敛。选它做"及时统计"的原因：每回合推一次 revision，事件驱动刷新，零轮询；V10 裁决禁止的是"每次调用都推进 revision 的高频派生计数"，回合级用量不属此列。

- **工具统计 → 沿用 `ToolRecordBoard` RPC**：已存在且前端已有看板（tool-record-board.js），**不建第二份实现**（§8 复用纪律）；本 feat 只做"柱状图下方的错误原因占比与工具计数联动展示"，数据同一来源。

### 5.5 统计口径：会话粒度（2026-11-07 用户裁决）

- `ContextUsageView` 只报**当前会话**的分段，不跨会话聚合、不汇总项目级。
- 其他会话沿用会话目录的 `token_count`（累计消耗口径），与本面板的"当前占用"口径明确区分。
- 前端切会话即重取该会话视图，随快照 revision 自然失效，无需额外缓存失效逻辑。

### 5.6 装配与依赖方向

```
contract/dto/context_usage.go          （零依赖 DTO）
kernel/context                         （计量 owner，已有）
application/session/viewstate          （投影 owner：ContextUsageViewFor，照 ContextCacheViewFor）
driver/port                            （窄端口 + 编译期断言）
boot/monoapp                           （一行转发适配，受 test/mono_adapter_shape_test.go 门禁）
application/hub/server + sessiondapp   （split：FrontendSnapshot 自动携带，无新 RPC）
gui/dependencies.go + gui/bridge.go    （窄端口格 + 快照透传）
gui/frontend/dist/context-usage-bar.js （纯渲染件）
```

禁止反向依赖：`kernel/context` 不 import viewstate；viewstate 不 import gui；DTO 不 import 任何实现。

## 6. 前端规格（占比图）

- 横向堆叠柱：总宽 = Window；段序见 5.2；剩余为中性轨道色；`HardLine` 处一条纵向红线 + 数值标注；线后为安全缓冲斜纹段；`TargetLine` 次级刻度可选。
- 段内标注：占比 ≥8% 的段直接标 `占比% + token 数`；小段 hover/聚焦出 tooltip（kind/tokens/messages/source）。
- 图例表：`|部分|颜色|占比|`（追加 tokens 列），行与段双向高亮联动。
- 缓存命中：**本期不展示**（2026-11-07 裁决），布局预留读数位；启用时沿用诚实口径（见 5.3）。
- board 段：未注入时斜纹渲染并标注"（未注入，粗估）"，粗估来自 active_seq 行集字符估算；注入后才计入占用。
- 工具联动区：总数/成功/失败计数 + 错误原因占比横条（9 类稳定词表词序），数据同一 `ToolRecordBoard` 调用，与柱状图"遥相辉映"= 同一会话、同一时间窗的两次取数。
- 无障碍：柱状图 `role="img"` + aria-label 汇总各段占比；数字变化走宪法 A14（250ms）；reduced-motion 下内容完整。
- 宪法红线自查：无布局属性动画、无循环动画、时长/缓动只进 styles.css token 区、`seelex-motion` 就近声明。

## 7. 里程碑（每批一个可解释能力面）

| 里程碑 | 内容 | 红测先行 | 预估规模 |
|---|---|---|---|
| **M1（已实现 2026-11-07）** | P1 + board 粗估：`contract/dto/context_usage.go` + `protocol` Runtime 字段 + owner `kernel/context/usage_view.go`（装配点留存 + 差分工具 schema + board 粗估）+ `kernel/task` 事实访问器 + viewstate 投影 + mono/split 双通路 + 渲染件 `context-usage-bar.js` + right-sidebar/CHANGELOG 登记 | 红测：`kernel/context/usage_view_test.go`（编译失败即红）→ 转绿；集成验收 `application/assembly/integration/context_usage_view_test.go` | Go ~330 行 + JS ~300 行 |
| **M2（已实现 2026-11-07）** | P2 计量精度：`summarizeTools` 在目录折叠处一次序列化 Parameters 计成 `Tool.SchemaTokens`（随冻结目录缓存）→ `model.Tool.SchemaTokens`（`json:"-"`，不进前端 wire）→ `RuntimePort.VisibleTools` 透传 → `CountFixed` 按信封预留 + name + desc + wire schema 估算（零值回退旧常数口径）；board 粗估加行级信封（+4/行，与 CountMessage 单条结构底噪同口径）；依赖边 `assemble → seelectx/tokens` 显式入冻结预算 | 红测：`kernel/task/token_counter_schema_test.go` + `backend/engine/assemble/tool_schema_tokens_test.go`（编译失败即红）→ 转绿 | ~120 行 |
| **M3（暂缓）** | P3 provider cached_tokens：跨仓库（Seele upstream 改 strategy 解析 + semconv + Usage 扩展）→ 本仓库 TokenAudit/DTO 接收 → 缓存命中读数上线。**随"缓存命中本期不做"裁决暂缓** | 启用时先写 semconv 断言红测 | 跨仓库 |
| **M4（暂缓）** | P4 prefixprobe Observe 接生产读取面：字节级前缀断裂归因。**随缓存命中暂缓** | 启用时先写 divergence 归因红测 | ~200 行 |

删除清单义务：M1 落地时，`SessionRuntime.tokens` 字符串口径保留但标注"累计消耗"；若后续被 context_usage 完全取代，登记删除里程碑与归零命令（兼容台账）。

## 8. 下游影响矩阵

| 影响面 | 变更 | 兼容性 |
|---|---|---|
| 快照 wire | `runtime` 新增 `context_usage`（可空指针，向后兼容） | 旧前端忽略新键，逐字兼容 |
| `docs/gui/schemas/snapshot.schema.json` + `docs/gui/examples/` | 先改 Schema 再改实现（登记规则 2） | 必做 |
| 前端 `snapshot-shape.js` 键表 | 新增 `context_usage`；**顺带补上已漂移的 `context_cache`/`boards`** | 必做 |
| `protocol.js`/`client-state.js` | 无新事件 kind（复用 `snapshot.changed`），无改动 | — |
| mono/split | viewstate 投影自动双通路；split 经 FrontendSnapshot.View 免改动 | 必须双端集成各一测 |
| 工具统计 | 复用 ToolRecordBoard，零变更 | — |
| Seele vendor | M3 跨仓库，本仓库 go.mod 升版 | 单列 |

## 9. docs/gui 登记清单（登记记录，2026-11-07）

| # | 登记项 | 状态 |
|---|---|---|
| 1a | `docs/gui/schemas/snapshot.schema.json`：`runtime.context_usage` 定义 | **豁免**（见下） |
| 1b | `docs/gui/schemas/session-snapshot.schema.json`：`runtime.properties.context_usage` 完整定义（分段顺序契约、injected 语义、诚实标注写入 description） | ✅ 已登记 |
| 2 | `docs/gui/examples/session-snapshot.json`：runtime.context_usage 示例 payload（六段 + board 未注入粗估），受 `e2e/docs_contract_test.go` 的 TestGUIDocumentContracts 校验 | ✅ 已登记 |
| 3 | `docs/gui/api/snapshots.md`：「会话运行读面 runtime.context_usage」一节（口径/契约序/推导段/injected/诚实标注/传输线） | ✅ 已登记 |
| 4 | `docs/gui/modules/right-sidebar.md`：状态子页归属 + 「上下文用量」小节 | ✅ 已登记（M1 批次） |
| 5 | `docs/gui/modules/client-state.md`：会话侧 runtime 键归属小节（含 `context_cache`/`boards`/`reasoning_effort`/`loop_limit` 漂移补登说明） | ✅ 已登记 |
| 6 | `docs/gui/CHANGELOG.md`：2026-11-07 条目（读面 + 面板 + M2 计量精度） | ✅ 已登记 |

**豁免决定（显式记录）**：原清单第 1 项写的 `snapshot.schema.json` 经核查是 **v2 workbench 快照形状**（`scope/generation_id/open_sessions/limits`，**不含 runtime 字段层**，`grep runtime` 零命中）——它不是本字段的登记位；`context_usage` 是会话粒度运行读面，正确登记位是 `session-snapshot.schema.json` 的 `runtime.properties`（`additionalProperties: false`，字段必须显式声明）。因此对 `snapshot.schema.json` 做出**豁免决定**，不登记；同层先例 `context_cache` 此前两处 schema 均未登记（既有缺口，本次顺带把 context_usage 一并登记到位，兄弟键的 schema 补登不在本工作包范围）。

## 10. Review 指南（最容易错的地方）

- `Zones` 顺序是契约：新增段只能追加尾部，前端不重排。
- `board.Injected=false` 的 token **不得计入占用百分比**，触发线判定用已注入集合。
- L1 复用 ≠ provider 缓存命中：未来启用时是两套读数、两套文案，禁止互相冒充（宪法诚实原则）；本期两者都不展示。
- `estimated` vs `actual`：EMA 校准因子跨会话共享还是会话私有，影响恢复后首读数（见 §11）。
- mono/split 双端都要有"快照含 context_usage"的集成证据，防止单端绿色假象。

## 11. 裁决记录（2026-11-07）

1. **传输通道**：分段用量走**快照投影**（内存读模型、多读者单写者，语义见 5.4；不是走存储的读写）。
2. **统计口径**：**会话粒度**——只报当前会话，不跨会话聚合（见 5.5）。
3. **缓存命中**：**本期不做**（含 L1 代理展示），M3/M4 暂缓（见 5.3、§7）。
4. **board 段**：M1 **直接给粗估**（active_seq 行集字符估算，未注入不计占用与触发线判定）。

仍开放：

- **EMA 校准因子作用域**：CalibratedTokenCounter 的因子按会话私有还是全局共享（影响恢复后首次读数偏差）。**2026-11-07 已提交用户裁决，未获答复**；实现维持现状——进程级全局单例因子（冷恢复/新会话首轮立即有校准、样本多收敛快；代价是 CJK/英文会话混跑互相拖拽）。若日后改会话私有，需把 factor/observed 搬进 TaskExecutionState 并处理持久化格式，另开批次。
