# 工具域（工具轮）轮级状态聚合

> 一次性工作包（AGENTS.md §2「一次性工作包」）。本文件是**设计与验收清单**，不是长期事实来源；
> 已实现的最终事实以 `gui/frontend/dist/components.js` 与
> `gui/frontend/dist/tool-domain-status.test.mjs` 为准。

## 0 工程纪律

- **契约先行**：本变更只改渲染层的 class / attribute（新增 `data-tool-domain-*` 只读属性），
  不改 Snapshot、Event、JSON、持久化格式与后端协议；因此没有 wire 兼容面需要迁移。
- **先红后绿**：红测先写（`gui/frontend/dist/tool-domain-status.test.mjs`，本次新建），
  首次运行 5 红 2 绿（2 绿是"不许回退"的守卫：失败染色规则仍在、单条失败仍保留失败态）。
- **单一实现**：轮级状态的判据只有一份——`components.js:914 aggregateToolDomainStatus`；
  视图层（`conversation-view.js`）不重算、不复述，只逐字复制渲染结果。
  成员状态的判据仍然只有 `components.js:1205 statusMeta` 一份。
- **删除顺序**：旧的"取最后一条成员当状态代表"路径被**整体替换**（不保留兼容分支、
  不留 fallback），因此不存在"新旧两套判据并存"的窗口期。
- **编译门槛**：`node --check gui/frontend/dist/components.js`；
  前端全量 `node --test (Get-ChildItem gui/frontend/dist/*.test.mjs | ForEach-Object { $_.FullName })`。
- **备份与用户数据**：本变更不读写 `.seelex/`、`config/*.yaml`、`dist/` 产物，不触发
  `make clean/release/rebuild-gui`。
- **commit 边界**：一个 commit = 一个主题（轮级状态语义）。**本次不自动 commit/push**，由根 Agent 收口。
- **兼容与告警口径**：轮级容器不再携带 `is-error` 等成员状态类（旧行为可见差异），
  失败信息改为"成员行自身 + 折叠摘要计数"，无持久化/协议告警面。

## 1 灵感 + 模型

### 1.1 外部灵感来源

| 来源 | 抄哪一条 |
|---|---|
| GitHub Actions job conclusion | 一个 job 的结论由**所有 step 的结论聚合**得出（任一 step 失败 → job 失败），而不是"最后一个 step 的结论"。 |
| Kubernetes Pod phase | Pod 是聚合根，phase 由容器状态派生；单个容器失败不会把"另一个容器的成功状态"改写成失败。 |
| Ant Design `Badge` 聚合态 | 汇总区用一枚中性 Badge 表达"其中 N 项异常"，而不是把整个汇总区涂成异常色。 |

### 1.2 目标领域模型（愿景）

工具域（工具轮）是**一个聚合根**：一轮连续工具调用属于同一轮；域里的每一条成员是
该轮的**子实体**。

- 成员状态：成员自己的属性（成功 / 失败 / 运行中 / 已取消），由 `statusMeta` 判定，
  渲染在**成员行自己**的节点上。
- 轮级状态：**聚合根的派生属性**，由全部成员聚合得出，渲染在**域容器**上，
  但用与成员状态类**不重名**的域级 class（`tool-domain-has-error` 等）表达——
  父容器不持有子条目的状态 class，因此父容器永远无法命中子条目节点。

### 1.3 需要达到的效果（可验收）

1. 轮级状态与成员顺序**无关**：`[success, error]` 与 `[error, success]` 得到同一轮级状态。
2. 域容器不带 `is-error` / `is-success` / `is-running` / `is-cancelled`：
   展开区里**成功的子条目**不会被父域的失败态染红（`.tool-state` / `.tool-symbol`）。
3. 单条工具失败仍然保留失败态（`is-error` + "失败"），失败信息不被抹掉。
4. running 只落在自己那条成员行上；父域与其它成员不得像在跑。
5. 折叠摘要给出本轮失败计数（如"失败 1/3"），失败信息不从摘要里消失。

### 1.4 伪代码（判定 / 调用链的关键分支）

```text
aggregateToolDomainStatus(members):
    counts = { total, error, running, cancelled, success }
    for member in members:
        phase = statusMeta(member.status, member.error).phase   // 成员判据唯一一份
        counts[phase] += 1
    phase = counts.error > 0     ? "error"                        // 失败优先
           : counts.running > 0  ? "running"
           : counts.cancelled > 0 ? "cancelled"
           : "success"
    meta = statusMeta(phase, "")                                  // 标签/图标仍走既有词表
    return {
        phase,
        counts,
        busy: counts.running > 0,                                 // aria-busy 语义
        status: { phase, label, icon,
                  className: phase == "success" ? "" : "tool-domain-has-" + phase },
        badge: phase == "success" ? "" : meta.label + " " + counts[phase] + "/" + counts.total,
        note:  "（本轮 N 次失败，N 次仍在运行）"
    }

renderToolCall(tool, …, domainMembers, …):
    domain  = domainMembers.length > 1 ? aggregateToolDomainStatus(domainMembers) : null
    status  = domain ? domain.status : statusMeta(tool.status, tool.error)
    // 域容器：class 只有 tool-run + 域级 class + tool-call-row + tool-domain
    //        （**没有** is-error / is-success / is-running / is-cancelled）
    // 成员行（renderToolDomainParts 内部）：class = tool-run + 自己的 is-* + tool-call-row
```

### 1.5 采用的设计模式

| 模式 | 解决什么 |
|---|---|
| Aggregate（聚合根派生状态） | 轮级状态只从成员状态派生一次，顺序无关；杜绝"最后一条说了算"。 |
| 命名空间隔离 class（`tool-domain-has-*`） | 让"父容器表达自己"与"成员表达自己"在 class 层面不可互相命中，CSS 后代选择器因此安全。 |
| Null Object（无异常时 class 为空串） | 全部成功时域容器不带任何状态 class，避免出现"伪成功"标记。 |
| 单一渲染入口（`renderToolDomainParts`） | 成员行 HTML 只渲染一次，append-only 补丁继续复用；本变更不改这条路径的结构。 |

### 1.6 需要改动的文件（分层清单）

| 层 | 文件 | 改动 |
|---|---|---|
| 渲染 | `gui/frontend/dist/components.js` | 新增 `aggregateToolDomainStatus`；`renderToolCall` 的域容器改用轮级聚合；`groupConversationItems` 注释澄清 `current` 只是身份代表。 |
| 测试（新建） | `gui/frontend/dist/tool-domain-status.test.mjs` | 轮级语义红/绿用例（7 条）。 |
| 测试（翻新） | `gui/frontend/dist/conversation-tool-domain-append.test.mjs`、`gui/frontend/dist/consistency.test.mjs` | 把"轮级状态来自最后一条成员"的旧断言翻新为新语义（见 §4 旧测试翻新清单）。 |
| 文档 | `gui/frontend/README.md` | 工具域行与 `components.js` 行的状态语义描述定点替换。 |
| 设计 | `docs/2026-12-18-tool-domain-status-aggregation/plan.md` | 本文件。 |

**不改动**：`styles.css`（本设计不需要改 CSS 即可满足"父域不染红子条目"；可选收紧草案见交付报告）、
`conversation-view.js`（append-only 补丁路径只复制渲染结果，不重算状态）、任何 Go 文件。

## 2 调研依据与架构

### 2.1 外部条款摘要

- **FRONTEND-CONSTITUTION §1.4 / §1.5 表**：「状态 running → done/error」的作用范围是
  "对应状态文字、图标和局部底色"，不推动父面板；「连续工具调用推进」只动"当前工具域的单行摘要"。
- **FRONTEND-CONSTITUTION §5.2（Shimmer 语义）**：「作用对象：只有该工具条目自己的工具名字段；
  父工具域运行不得让展开区里的 completed/error/cancelled 子条目继承动画」——父域不得替子条目表态。
- **FRONTEND-CONSTITUTION §7.3（单一事实源）**：「工具状态判定继续使用后端权威 status 与既有状态词表，
  不为动画新增第二套 status 映射」——轮级聚合复用 `statusMeta` 的词表。
- **AGENTS.md §8（复用与单一实现纪律）**：同一件事不许有第二份实现；一份判据 = 一处函数。
- **AGENTS.md §9（契约优先）**：本变更不触碰跨层契约，只在渲染层内部收口状态语义。

### 2.2 包级架构（依赖方向）

```mermaid
graph LR
  subgraph render["gui/frontend/dist（渲染层）"]
    model["components.js<br/>renderConversationModel"]
    group["components.js<br/>groupConversationItems<br/>（members + current 身份代表）"]
    agg["components.js<br/>aggregateToolDomainStatus<br/>★ 轮级判据唯一实现"]
    meta["components.js<br/>statusMeta<br/>（成员状态词表唯一一份）"]
    call["components.js<br/>renderToolCall"]
    parts["components.js<br/>renderToolDomainParts<br/>（成员行唯一入口）"]
    view["conversation-view.js<br/>append-only 补丁<br/>（不重算状态）"]
    css["styles.css<br/>.tool-run.is-error .tool-state<br/>（后代选择器）"]
  end
  model --> group
  group --> agg
  agg --> meta
  model --> parts
  parts --> call
  model --> call
  call -->|"轮级容器：中性 class + data-tool-domain-*"| css
  parts -->|"成员行：各自的 is-* 状态类"| css
  model -->|"domainRows"| view
  view -->|"逐字复制 class / 复制 textContent"| model
```

依赖方向未变：`conversation-view.js` 仍是渲染结果的消费者，状态判据不向视图层下沉。

### 2.3 数据流 / 时序（判定发生点）

```mermaid
sequenceDiagram
  participant S as 会话消息（连续 tool）
  participant M as renderConversationModel
  participant G as groupConversationItems
  participant A as aggregateToolDomainStatus
  participant R as renderToolCall
  participant P as renderToolDomainParts
  participant V as conversation-view（append-only）

  S->>M: messages[]
  M->>G: items
  G-->>M: {members[], current=最后一条（仅身份代表）}
  M->>A: members[]
  A->>A: 逐成员 statusMeta → counts（判定点）
  A-->>M: {phase, counts, status.className=tool-domain-has-*, badge, note, busy}
  M->>P: members（窗口内成员行）
  P->>R: 每条成员（各自 statusMeta → 自己的 is-*）
  M->>R: 域行（domainMembers=members 全体）
  R-->>V: 域行 HTML（无成员状态类）+ domainRows
  V->>V: 复制外壳 class / 摘要 textContent / 成员行按 key 打补丁
```

判定点只有两处：成员相在 `statusMeta`，轮级相在 `aggregateToolDomainStatus`。

## 3 现状与缺陷

### 3.1 现状结构（修复前）

- `components.js:510 groupConversationItems` 把连续工具收敛成一条 `kind: "tools"` 项，
  `current` 取 `pendingTools.at(-1)`（最后一条成员）。
- `components.js:962 renderToolCall` 用 `statusMeta(tool.status, tool.error)`（即 `current` 的状态）
  给**域容器**写 `is-error` / `is-success` / `is-running` / `is-cancelled`，并用它算
  `aria-busy`、角标与 `data-motion-phase`。
- `styles.css` 的失败染色是**后代**选择器：
  `.tool-run.is-error .tool-state`（:1416）、`.tool-run.is-error .tool-symbol`（:5859）、
  `.tool-call-row.is-error .tool-call-summary`（:1445）、`.tool-run.is-cancelled .tool-state`（:1417）。
  域容器在成员行的祖先链上，因此域容器的状态类会命中**所有**成员的状态字与图标。

### 3.2 缺陷表

| # | 现象 | 根因（文件:行） | 会失败的用例 |
|---|---|---|---|
| D1 | `[success, error]` 整轮红、`[error, success]` 整轮绿——轮级状态随最后一条顺序静默翻转 | `components.js:523`（`current: latest`）+ `components.js:971` 旧实现直接取 `current.status` 作轮级状态 | `tool-domain-status.test.mjs` → 「轮级状态由成员聚合得出，不随最后一条成员顺序翻转」 |
| D2 | 域容器带 `is-error` 时，展开区里**成功**子条目的 `.tool-state` / `.tool-symbol` 一并变红（父容器抢走子条目的状态） | `components.js:971`（轮级 class 复用成员状态类）+ `styles.css:1416/5859/1445`（后代选择器） | `tool-domain-status.test.mjs` → 「轮级容器不承载成员状态类：成功子条目不被父域的失败态污染」 |
| D3 | 域容器带 `is-running` / `is-cancelled` 时，父域像在跑 / 把子条目的状态字压成 muted | `components.js:971` + `styles.css:1201`（`is-running` 命中摘要）、`styles.css:1417`（`is-cancelled` 压暗后代状态字） | `tool-domain-status.test.mjs` → 「running 只落在自己那条成员行上」 |
| D4 | 折叠摘要没有失败信息：最后一条成功时，"本轮失败过"整轮看不出来 | `components.js:941`（旧角标只写 `running ? status.label : ""`） | `tool-domain-status.test.mjs` → 「折叠摘要给出本轮失败计数，失败信息不从摘要里消失」 |

**没有红测的缺陷不算缺陷**：D1–D4 各有对应用例名（上表最右列），且首次运行即失败。

## 4 里程碑与测试

### 4.1 里程碑（每步带验收门，不通过不进下一步）

| 里程碑 | 内容 | 验收门 |
|---|---|---|
| M1 契约与红测 | 写 `tool-domain-status.test.mjs`（7 条），冻结新语义 | 首次运行：**5 红 2 绿**（红=D1/D2/D3/D4 + 轮级顺序；绿=失败染色规则仍在、单条失败仍保留失败态） |
| M2 实现 | `aggregateToolDomainStatus` + `renderToolCall` 域路径改用聚合；域容器不带成员状态类 | `tool-domain-status.test.mjs` 全绿；`components.test.mjs` / `tool-running-motion.test.mjs` / `conversation-tool-domain-append.test.mjs` / `conversation-domain-regression.test.mjs` 全绿 |
| M3 旧测试翻新与文档 | 翻新两处编码旧语义的断言；README 定点替换 | 前端全量 `node --test` 1833/1833 通过；README 链接与事实一致 |
| M4 交付证据 | 本文件 §6 复跑记录 + 交付报告（CSS 可选收紧草案） | 红/绿命令原文入报告；未触碰他人独占文件 |

### 4.2 新增测试设置

`gui/frontend/dist/tool-domain-status.test.mjs`（7 条）：

| 用例 | 覆盖缺陷 | 判据形态 |
|---|---|---|
| 轮级状态由成员聚合得出，不随最后一条成员顺序翻转 | D1 | `data-tool-domain-phase` 相同 + 两种顺序的 class 列表 `deepEqual` |
| 轮级容器不承载成员状态类：成功子条目不被父域的失败态污染 | D2 | 域 class 不含四个成员状态类；成员各自带自己的状态类 |
| 失败染色规则仍是后代选择器（收紧为直接子代也兼容本用例） | D2（机制） | `cssRules` 里仍有 `is-error` + `.tool-state/.tool-symbol/.tool-call-summary` 的规则（将来收紧也兼容） |
| 单条工具失败仍保留失败态 | D2 反面 | 单行 `is-error` + "失败" |
| running 只落在自己那条成员行上 | D3 | 域容器无 `is-running`；只有一条成员 `is-running`；`aria-busy="true"` |
| 折叠摘要给出本轮失败计数，失败信息不从摘要里消失 | D4 | 摘要含"失败 1/2"；角标不借成员状态类染色 |
| 全部成功时轮级保持中性，摘要不挂失败角标 | D1/D2 | 轮级相 = success；域 class 无成员状态类 |

### 4.3 旧测试翻新清单

| 文件 | 处置 | 理由 |
|---|---|---|
| `gui/frontend/dist/conversation-tool-domain-append.test.mjs` | **改写**（首个用例的 4 条断言） | 旧断言"轮级状态类来自最新一条工具 / 跟着最新一条走"编码的正是 D1；改为 `data-tool-domain-phase` + "轮级容器不承载成员状态类" + 角标计数（append-only 补丁只复制 `textContent`，角标断言顺带验证补丁路径）。该文件是本轮另一工作者新建的未跟踪文件，改动**只限这一处断言块**，其余逐字保留。 |
| `gui/frontend/dist/consistency.test.mjs` | **改写**（T3.8 的 1 条计数断言 + 1 条新增断言） | 旧断言按"域容器 + 20 条成员 = 21 个 `tool-run is-success tool-call-row`"计数，隐含"域容器带成员状态类"；改为 20 条成员计数 + 域容器中性断言。 |
| `gui/frontend/dist/components.test.mjs` | 保留 | 其中工具域用例的成员全 success，断言的是摘要文案与成员可见性，与轮级状态语义无关。 |
| `gui/frontend/dist/tool-running-motion.test.mjs` | 保留 | 断言单条工具与"域内 running 成员"的 shimmer；域容器的 `is-running` 移除后，用例仍由**成员行**的 `data-motion-phase="running"` 与 `aria-busy="true"` 满足（轮级 `aria-busy` 取聚合的 `busy`）。 |
| `gui/frontend/dist/conversation-domain-regression.test.mjs` | 保留 | 不涉轮级状态类。 |

## 5 验证与保障

### 5.1 lint 与结构门禁

- `node --check gui/frontend/dist/components.js`（语法门槛）。
- `node --test gui/frontend/dist/*.test.mjs`（前端全量，含 `css-constitution-gates.mjs` 的宪法门禁）。
- 结构门禁（本文件即门禁）：`tool-domain-status.test.mjs` 断言域容器**不得**出现
  `is-error` / `is-success` / `is-running` / `is-cancelled`——将来任何人再把成员状态类加回
  域容器，用例立刻变红。
- 本仓库没有 eslint/prettier 配置（前端为原生 ESM + node:test），以 `node --check` + 用例为准。

### 5.2 性能

- 热路径：`renderConversationModel` 每帧渲染。轮级聚合是 **O(成员数)** 的一次遍历，
  且只对"成员数 > 1"的域发生；旧实现是 O(1)（直接取 `current`）。
- 目标值：工具域成员数上限为滑动窗口 20（`TOOL_DOMAIN_WINDOW_SIZE`），但聚合按**全体成员**
  计数（`item.members` 全量，一轮工具调用通常 < 100 条）；单帧额外开销 < 0.05ms 量级，
  且省掉一次状态判据重复计算。**未做基准测量**（见 §7 遗留风险）。

### 5.3 锁竞争

- 本变更是纯函数渲染，无共享可变状态、无锁；`conversation-view.js` 的 append-only 补丁路径
  未被触碰（域行外壳 class 仍逐字复制，成员行仍按 key 打补丁）。
- 结构断言：`conversation-tool-domain-append.test.mjs` 继续断言"域行节点身份不变、
  整块替换计数不增"。

### 5.4 数据竞争

- 不适用（无 goroutine / 无共享内存；纯前端渲染层）。
- 仓库为 Windows 本地，**未执行** `-race`（Go 侧未改动）。

### 5.5 上游接入口（证明新能力被链路真正消费）

| 能力 | 消费方 | 证明用例 |
|---|---|---|
| 轮级聚合状态 | `conversation-view.js` 的 append-only 补丁（逐字复制域行 class） | `conversation-tool-domain-append.test.mjs` → 「工具域更新不整块重建」 |
| 轮级角标计数 | 同一补丁路径（`patchToolDomainSummary` 只复制 `textContent`） | 同上（断言角标文本从"正在运行 2/2"更新为"正在运行 1/2"） |
| 成员各自状态 | 展开区成员行（`renderToolDomainParts`） | `tool-domain-status.test.mjs` → 「轮级容器不承载成员状态类」「running 只落在自己那条成员行上」 |

### 5.6 反孤立门禁

- 新增的 `data-tool-domain-phase` / `data-tool-domain-failures` / `data-tool-domain-running` /
  `data-tool-domain-count`：被 `tool-domain-status.test.mjs` 断言，且随域行外壳属性被
  `copyMessageRowAttributes` 逐字复制（视图层同步），不是孤立字段。
- 新增的域级 class `tool-domain-has-error` / `tool-domain-has-running` / `tool-domain-has-cancelled`：
  目前**没有 CSS 规则消费**（这是刻意的——它们只表达语义，不参与染色）。为避免"写了没人用"，
  用例直接断言它们的缺席/在场；后续若根 Agent 落地可选 CSS（见交付报告），这些类即成为消费方。
  **删除里程碑**：若最终决定不给域级 class 任何视觉表达，可把三个类名收敛成
  `data-tool-domain-phase` 一处属性，删除 class 通道（届时同步改本文件的用例）。

## 6 红测复跑

| 缺陷 | 红测 → 期望 | 归属 | 结果 |
|---|---|---|---|
| D1 | 「轮级状态由成员聚合得出，不随最后一条成员顺序翻转」→ 两种顺序得到同一 `data-tool-domain-phase` 与同一 class 列表 | 本次实现 | 转绿 |
| D2 | 「轮级容器不承载成员状态类：成功子条目不被父域的失败态污染」→ 域 class 不含成员状态类 | 本次实现 | 转绿 |
| D3 | 「running 只落在自己那条成员行上」→ 域容器不带 `is-running` | 本次实现 | 转绿 |
| D4 | 「折叠摘要给出本轮失败计数，失败信息不从摘要里消失」→ 摘要含"失败 1/2" | 本次实现 | 转绿 |
| 旧断言 D1 变体 | `conversation-tool-domain-append.test.mjs`「轮级状态类来自最新一条工具」 | 旧断言翻新 | 转绿（改写为新语义） |
| 旧断言 D2 变体 | `consistency.test.mjs`「21 个 `tool-run is-success tool-call-row`」 | 旧断言翻新 | 转绿（改为 20 + 域容器中性） |

复跑命令（Windows PowerShell）：

```powershell
node --test gui/frontend/dist/tool-domain-status.test.mjs gui/frontend/dist/components.test.mjs gui/frontend/dist/tool-running-motion.test.mjs gui/frontend/dist/conversation-tool-domain-append.test.mjs gui/frontend/dist/conversation-domain-regression.test.mjs
node --test (Get-ChildItem gui/frontend/dist/*.test.mjs | ForEach-Object { $_.FullName })
node --check gui/frontend/dist/components.js
```

判定标准是"**行为变正确**"而不是"断言被放宽"：翻新后的两条旧断言断言的是**新的**轮级语义
（聚合相 + 域容器中性 + 角标计数），不是把断言删掉或改成恒真。
