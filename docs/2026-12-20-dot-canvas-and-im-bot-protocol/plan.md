# Dot 放射式 Canvas 拓扑与 IM 机器人协议（文件/卡片）调研与数据建模

状态：**调研与建模稿，待评审/实施**　日期：2026-12-20
范围：Dot 前端拓扑 Canvas（Dot→Worker 放射图 + 未来 IM 端点）与 Dot↔IM 机器人协议/interface（通知卡片、交互/问询卡片、文件）。
不实施：本文不写生产代码；先冻结数据模型与边界，再拆实现批次。

---

## 0. 工程纪律

1. **单一事实源**：Canvas 只是 Application 现有读模型的纯投影——Dot 仍然来自 Dot 注册表、Worker 来自派工账本（`TaskDispatch` / `WorkerAssignment`）、IM 绑定来自 `DotChannel`；不新增第二份会话/任务存储，不在前端推断状态机。
2. **不复制 Worker 正文**：与既有按需加载纪律一致；图节点只带摘要与引用（`workerSessionId` / `dispatchId`），点击后走现有 `jumpToWorkerSession` / `SubagentDetail` 按需加载；禁止把 Worker 对话/文件注入 Canvas 数据。
3. **契约先行且分层**：
   - 画布 DSL（`seelex.dot-topology-graph/v1`）是前端纯数据模型 → 纯布局/纯渲染；
   - IM 机器人协议是平台无关中间层（`contract/dto` + 事件/端口），平台 JSON（飞书 Card JSON 2.0 / Slack Block Kit）只出现在 adapter；
   - 审批/问询卡片复用既有 `InteractionView` + `interaction.answer`，不建第二套审批状态机。
4. **增量演进**：所有 wire 字段只增不删；`DotSendEvent` 旧字段（`text/media_refs/quote/mentions`）保留，卡片/文件为可选增量字段；旧 driver 必须能读到 `text` fallback 而不是静默丢消息。
5. **前端宪法**：Canvas 遵守 `docs/gui/FRONTEND-CONSTITUTION.md`（状态语义、动效用途、`prefers-reduced-motion`、焦点/键盘可达、Canvas 必须有可访问文本列表镜像）；不引入无消费者字段（§12 反孤立门禁）。
6. **安全边界**：卡片不接受任意 HTML/JS/原始 URL 路径；动作只允许回调或 http(s) 链接；文件只引用 `media` 存储 ref，不把二进制塞进事件；动作 token 用不透明随机值，不把 session id 直接暴露在平台卡片 payload；平台回调做身份/白名单、绑定校验、幂等与超时处理。
7. **先红后绿**：每个数据模型/协议函数先落 schema/纯函数测试与正反边界用例，再接 UI/adapter；无实现前不把规划写成事实。

---

## 1. 链路评测与数据模型

### 1.1 修复后 Dot→Worker 链路评测（2026-12-20）

数据来源：pass@3 套件 `dot-worker-pass3-30swe-20261220`（3 attempt × 30 题，Worker `role_id=backend-coding`、`plugin=software-engineering`；前序修复 `dfe5d4c2` / `3f1bb8eb`）。

| 指标 | Attempt 1 | Attempt 2 | Attempt 3（重跑） |
|---|---:|---:|---:|
| resolved / 30 | 9 | 11 | 10 |
| pass@1 | 0.3000 | 0.3667 | 0.3333 |
| 30 Worker 装配 `plugins=[software-engineering]` | 30/30 | 30/30 | 30/30 |
| Worker toolset 含 `skill_activate` | 30/30 | 30/30 | 30/30 |
| Worker `skill_activate` 实际调用 | **0** | **0** | **0** |
| Dot 审批卡 / Worker 审批卡 | 8 / 0 | 8 / 0 | 9 / 0 |
| 终态 completed | 30/30 | 30/30 | 30/30 |

- 汇总：**pass@3 = 0.4000（12/30 至少一次解决）**，加权 pass@3 = **0.4058**；3/3 全过 6 题，2/3 通过 6 题。
- 链路结论：
  1. **Dot→Hub→Worker 插件装配链已通**：账本 `plugin=software-engineering`、Worker 启动 spec/wiring、工具面收窄 30/30 一致；
  2. **Worker 委派面零审批卡**：worker approvals 全为 0，Dot 侧仅派发审批；
  3. **Skill 激活链路（评测时）**：`skill_activate` 名字出现在 Worker toolset 记录中，但当时委派面策略仍结构性隐藏它，且三批 90 个 Worker 实际调用为 0（主工具仍是 bash/read_file/edit_file/grep_search）。2026-12-20 后续已裁决并实现 Worker/子代理开放 `skill_activate`（按角色装配插件集合限定）；后续需复跑短测确认 Worker 主动激活与描述触发效果，并继续做 skill 召回/元数据优化。
- 证据：`<eval-root>/runs/dot-worker-pass3-30swe-20261220/pass3_summary.json`、`attempt-{1,2,3}/`、Worker `data/sessions-json` 与 `data/runtime/logs/sessiond-launch-*.log`。

### 1.2 外部灵感与边界

| 来源 | 抄什么 | 不抄什么 |
|---|---|---|
| 现有 `gui/frontend/dist/subagent-graph.js`（schema `seelex.subagent-graph/v1`） | DSL（nodes/edges/groups）→ 纯布局函数 → Canvas 2D 渲染分层；五态状态色、identicon、缩放/平移/命中/点击详情；根节点固定思路 | 不复用“时间线/里程碑依赖”布局：Dot→Worker 无时间线，只做放射式；不复制第二份 Canvas 渲染器（抽出共享渲染基础） |
| 飞书 **Card JSON 2.0** | `schema: "2.0"` + `header`（title/subtitle/template）+ `body.elements`（markdown/button/div/...）；按钮 `value` 触发 `card.action.trigger`；回调含 `event.action.value/tag/form_value/operator`、`event.context.open_message_id/open_chat_id`；卡片 30KB 上限；更新 token 时限 | 不把飞书原始 JSON 作为 Seelex 契约（平台适配器才理解）；不依赖自定义机器人回调（官方自定义机器人只支持 URL 跳转，正式回调需应用机器人） |
| 飞书文件/图片消息 | 文件先 upload 得 `file_key` 再 `msg_type=file`；图片先 upload 得 `img_key`（卡片内不允许外链图片） | 不在事件里携带二进制；不在业务模型出现 `file_key`（由 adapter 临时持有） |
| Slack **Block Kit** | `blocks/actions/action_id/value`、`block_actions` 回调载荷；能力差异（表单/file input 仅在 modal 等）说明必须做能力协商与 fallback | 不照搬 Slack 专属 block 形状进核心 DTO |
| Seelex 现有 `im/` | `Adapter` 只谈平台事实；`CorrLedger` 幂等；`DotSendEvent` 事件隧道；审批编号回复 fallback | 不在 driver 里写平台 JSON；不把 `im.Adapter` 变成万能平台接口 |

参考：飞书 [Card JSON 2.0](https://open.larkenterprise.com/document/feishu-cards/card-json-v2-structure)、[卡片回传交互回调](https://open.feishu.cn/document/feishu-cards/card-callback-communication)、[表单容器](https://open.larkenterprise.com/document/feishu-cards/feishu-card-cardkit/components/form)；Slack [block_actions payload](https://docs.slack.dev/reference/interaction-payloads/block_actions-payload)、[Block Kit blocks](https://docs.slack.dev/reference/block-kit/blocks)。

### 1.3 Dot 前端 Canvas 拓扑数据模型

#### 目标形态

- **分散式 Canvas（dispersed canvas）**：一张画布可以容纳多个 Dot 簇；每个 Dot 是一个放射中心，Worker 以辐射布局围绕它；IM 渠道作为“外部端点”挂在簇外侧，形成端到端连接。
- **无时间线**：不按时间/里程碑分层，不画时间轴；Worker 只按放射角度/环分布。注意：数据可保留 `updatedAt` 供服务端排序/稳定布局种子，但**布局函数不得把时间作为坐标轴**。
- **范围可缩放**：支持 `scope: "dot"`（单个 Dot 聚焦）和 `scope: "board"`（多 Dot 分散簇 + channel 端点）；数据来自同一 DSL 结构，不建第二套。

#### DSL 结构（`seelex.dot-topology-graph/v1`）

```text
DotTopologyGraphDSL {
  schema: "seelex.dot-topology-graph/v1"
  scope: "dot" | "board"
  revision?: uint64                  // 来自现有读面 revision/seq（可选，失效时全量重投影）
  roots: DotNode[]                   // 每个 Dot 一个放射中心
  nodes: (WorkerNode | ChannelNode)[]// 非根节点；按稳定 ID 索引
  edges: TopologyEdge[]              // delegation / channel 两类，无时间/依赖边
  counts: { dots, workers, channels, byStatus }
}

DotNode {
  id: "dot:<dotID>"                  // 稳定节点 ID；dotID 只作 key
  kind: "dot"; rawID: dotID
  label: dot.name                    // 展示；无裸 id
  subtitle: plugin/身份摘要
  sessionID?: masterSessionID        // 关联会话；不用于展示
  plugin?: string
  status: "bound"|"unbound"|...      // 来自 DotStatus/投影
  counts: { workers, running, failed, unread }
  channelIDs: string[]               // 关联 ChannelNode id
}

WorkerNode {
  id: "worker:<workerSessionID>"
  kind: "worker"; rawID: workerSessionID
  dotID: string
  dispatchID?: string
  label: "<role display> · <workspace display>"  // 不展示裸 ws-id/session-id
  role?: string                      // Agent Profile id（展示时查表）
  plugin?: string
  workspaceID?: string; workspaceLabel?: string
  status: "running"|"done"|"failed"|"cancelled"|"interrupted"|"blocked_permission"
  deliveryReadState?: "none"|"unread"|"read"
  unread?: boolean
  outputRef?: string                 // 仅引用，不带正文
  detailRef: { kind: "worker"; sessionID } // 点击按需加载
}

ChannelNode {
  id: "channel:<platform>:<chatKey>" // chatKey 需不可逆短标识/平台键，不直接上屏
  kind: "channel"; rawID?: string
  platform: "feishu"|"slack"|"telegram"|...
  label: "飞书 · 研发群" / channel.title（无标题用平台名+短标识）
  bindingStatus: "bound"|"unbound"|"error"
  dotIDs: string[]                   // 绑定到哪些 Dot（未来多端）
  external: true
  detailRef: { kind: "channel"; platform; chatKey }
}

TopologyEdge {
  id: "dot->worker:<sid>" | "dot<->channel:<platform>:<key>"
  from: "dot:<dotID>"
  to: "worker:<sid>" | "channel:<platform>:<key>"
  kind: "delegation" | "channel"
  direction: "out" | "bidirectional"
  status?: "running"|"done"|"failed"|"cancelled"|"interrupted"|"pending"
  dispatchID?: string
  label?: string                     // 可选极简文案，不默认显示裸 id
}
```

**约束**：
- `roots` 与 `nodes` 中所有 ID 唯一且稳定；`edges` 只能引用已存在节点；同一 `dot->worker` 至多一条 delegation 边；worker 只能属于一个 Dot（`dotID` 单值）；channel 可绑定多个 Dot 时形成多条 `channel` 边（未来多端）。
- 节点不携带 Worker 对话正文/工具输出/文件内容；`outputRef` 仅字符串引用。
- 状态规范化只复用既有五态/板状态判据（`normalizeGanttStatus`/worker status 词表），不得在 Canvas 重写一套状态归类。
- 展示名永远走 label/查表；`rawID`/`rawID` 映射只用于 key、路由与调试，不进可读文本。

#### 布局与渲染分层（禁止复制轮子）

```text
DotTopologyGraphDSL
  -> layoutDotTopologyGraph(dsl, viewport)   // 纯函数：径向/分散簇坐标、边路径、包围盒
  -> DotTopologyScene                      // positions, edgePaths, zoomBounds, hitboxes
  -> shared graph canvas renderer            // 复用 subagent-graph 的 Canvas 2D/DPR/缩放/命中/无障碍
```

- **单 Dot 放射布局**：Dot 在簇中心；Worker 按稳定排序放入同心环（例如每环 8/16 个槽，从 12 点方向顺时针；环间距由节点尺寸决定）；Worker 数量无上限，超出画布自动扩大 bounds/缩放，不设“只显示前 N 个”的截断；状态只改颜色/图标，不改变角度排序（避免重排跳动）。
- **多 Dot 分散布局**：每个 Dot 簇按确定性 2D 包装（网格/螺旋打包，按 Dot 稳定 ID/名称排序）分散放置；簇之间**不画时间/依赖边**；只保留 Dot→Worker 放射边与 Dot↔Channel 端到端边。Channel 节点放在其关联 Dot 簇的外侧扇区（多绑定放簇间/全局外圈），避免压在 Worker 环上。
- **边**：delegation 用径向直线/轻弧从 Dot 指向 Worker；channel 用带双向标记的曲线连接 Dot 与 Channel；无时间箭头/里程碑依赖。
- **交互**：拖动平移、滚轮/按钮缩放、fit；点击 Worker -> 现有 `jumpToWorkerSession`（保留返回面包屑）；点击 Dot -> 进入 Dot 会话；点击 Channel -> 打开渠道绑定信息（不暴露内部 session id）；hover/focus 显示 tooltip；键盘通过并列的可访问列表（DOM 文本镜像）导航，Canvas 本身 `role="img"` + 描述。
- **动效**：只按前端宪法 `Feedback/Continuity`；状态切换 150ms 色/图标变化；新节点入场一次淡入≤6px；不循环呼吸；reduced motion 降级静态。
- **复用与拆分**：把 `subagent-graph.js` 的平台无关 Canvas 能力（DPR、viewport、hit-test、zoom bar、图标缓存、事件清理）抽成单一共享模块（例如 `graph-canvas.js`），`subagent-graph.js` 只保留时间线/里程碑 DSL+布局，新增 `dot-topology-graph.js` 只提供 Dot DSL 构建 + 放射/分散布局；禁止复制一份 2000 行 Canvas 实现。

#### 数据流 / 事件 / 状态归属

```mermaid
flowchart LR
    REG["Dot 注册表 (dot.list / dot.json)"] --> BUILD["buildDotTopologyGraph (纯函数)"]
    LEDGER["派工账本 (dot.dispatch.list / TaskDispatch)"] --> BUILD
    CH["DotChannel 绑定"] --> BUILD
    SESS["会话状态/存在性 (sessions)"] --> BUILD
    BUILD --> DSL["DotTopologyGraphDSL (v1)"]
    DSL --> LAYOUT["layoutDotTopologyGraph (radial/dispersed)"]
    LAYOUT --> CANVAS["共享 graph canvas 渲染 + 可访问列表"]
    EV["dot.board.dispatched / worker_settled / cancelled + sessions.changed"] --> SYNC["刷新账本/重建 DSL"]
    SYNC --> BUILD
```

- **来源读取**：`dots` 用现有 Dot 列表/注册表投影；`workers` 用现有 `DotTaskBoard` 记录（`TaskDispatchKVView`/`WorkerAssignmentView`，含 2026-12-20 新增的 `plugin`）；`channels` 用 `DotChannel`；不新增后端表。若未来多 Dot 全量过大，再增加 `dot.topology.snapshot` 聚合读面（先不造）。
- **更新策略**：先做“事件触发刷新现有读面 → 纯函数重建 DSL/layout”的简单快照式（当前规模 1 Dot/30 Worker 足够）；`revision/seq` 或 worker 数超过阈值（如 >500）再评估增量 patch 事件 `TopologyDelta`；不在前端猜增量。
- **状态归属**：相机（pan/zoom）、选中节点、折叠/过滤是 **UI 本地临时状态**（不落盘、不进 snapshot）；业务状态永远来自板/账本。

### 1.4 Dot IM 机器人协议与 Interface

#### 分层与边界

```mermaid
flowchart LR
    DOT["Dot master 工具 (im_send/im_ask...)"]
    CORE["应用/事件层 (DotSendEvent + BotMessage)"]
    DRV["im.Driver (路由/幂等/能力/fallback/交互关联)"]
    ADP["平台 Adapter (飞书/Slack/Telegram)"]
    PLAT["外部 IM 平台"]
    CB["平台回调/webhook"]
    DOT --> CORE --> DRV --> ADP --> PLAT
    PLAT --> CB --> ADP2["Adapter 归一化 BotCallback/Incoming"] --> DRV --> CORE2["interaction.answer / turn.on"]
```

- **平台事实**只在 Adapter 层（飞书 JSON/Slack Block Kit/Telegram 文本/文件上传 API）；
- Driver 只做路由、幂等、能力判断、fallback、卡片/交互关联、重试/日志；
- 业务状态（Dot/会话/审批 `InteractionView`）仍在 board/application，不复制。

#### 平台无关数据类型（建议放 `contract/dto` + 事件扩展）

```go
// BotMessageKind 是封闭词表；一条消息一种主类型（与平台 msg_type 一一映射，便于幂等与回执）。
type BotMessageKind string
const (
    BotMessageText BotMessageKind = "text"
    BotMessageFile BotMessageKind = "file"
    BotMessageCard BotMessageKind = "card"
)

type BotMessage struct {
    SchemaVersion string        `json:"schema_version"` // "1"
    ID            string        `json:"id"`             // 幂等/对账键；Driver 可据此去重
    DotID         string        `json:"dot_id"`
    Channel       *dto.DotChannel `json:"channel,omitempty"` // 绑定目标；路由仍以 Dot 绑定为准
    ChatSessionID string        `json:"chat_session_id,omitempty"`
    ReplyTo       string        `json:"reply_to,omitempty"`
    Quote         *dto.QuoteRef `json:"quote,omitempty"`
    Mentions      []dto.MentionRef `json:"mentions,omitempty"`
    Kind          BotMessageKind `json:"kind"`
    Text          string        `json:"text,omitempty"`      // kind=text 正文，或非 text 的 fallback
    File          *BotFile      `json:"file,omitempty"`      // kind=file
    Card          *BotCard      `json:"card,omitempty"`      // kind=card
    FallbackText  string        `json:"fallback_text,omitempty"` // 平台不支持卡/动作时的确定性文本
    Corr          string        `json:"corr,omitempty"`
}

type BotFile struct {
    MediaRef string `json:"media_ref"` // 现有 media 存储引用；事件里不放二进制
    Name     string `json:"name,omitempty"`
    Mime     string `json:"mime,omitempty"`
    Size     int64  `json:"size,omitempty"`
    Caption  string `json:"caption,omitempty"`
}
```

**卡片模型**（只覆盖有消费者的必要子集，对应飞书 Card JSON 2.0 的 header/body.elements/button）：

```go
type BotCard struct {
    SchemaVersion string       `json:"schema_version"` // "1"
    CardID        string       `json:"card_id"`        // 不透明/稳定关联 key；不直接放 session id
    Kind          string       `json:"kind"`           // notification | interaction
    Header        *BotCardHeader `json:"header,omitempty"`
    Blocks        []BotCardBlock `json:"blocks,omitempty"`
    Actions       []BotCardAction `json:"actions,omitempty"`
    ExpiresAt     *time.Time   `json:"expires_at,omitempty"` // 仅交互卡；过期拒绝回调
    FallbackText  string       `json:"fallback_text,omitempty"`
}

type BotCardHeader struct {
    Title    string `json:"title"`
    Subtitle string `json:"subtitle,omitempty"`
    Tone     string `json:"tone,omitempty"` // info|success|warning|danger|neutral（不是平台颜色名）
}

type BotCardBlock struct {
    Kind   string        `json:"kind"` // text|markdown|fields|divider|image|file|callout
    Text   string        `json:"text,omitempty"`
    Fields []BotCardField `json:"fields,omitempty"`
    Media  *BotFile      `json:"media,omitempty"`
    Tone   string        `json:"tone,omitempty"`
}

type BotCardAction struct {
    ID       string          `json:"id"`       // 卡内唯一；回调映射到业务 option/动作
    Label    string          `json:"label"`
    Style    string          `json:"style,omitempty"` // default|primary|danger
    Behavior string          `json:"behavior"`        // callback|open_url
    URL      string          `json:"url,omitempty"`   // 仅 http(s)，且 behavior=open_url
    Token    string          `json:"token,omitempty"` // 回传用不透明 token（见关联账本）
    Confirm  *BotConfirm     `json:"confirm,omitempty"`
}
```

**交互/问询卡片**（复用现有审批/待决语义）：

- `BotCard.Kind = "interaction"`，由 `contracthub.InteractionView` 生成：
  - `CardID`/token ↔ `InteractionView.ID`（opaque token 关联，不直接把 session id 暴露给平台）；
  - `Blocks`：标题/问题、`tool_name`、`preview`、`risk`、`proposal`/`execution` 摘要；
  - `Actions`：每个 `InteractionOption` 一个 `callback` 按钮（`Action.ID` 可对回 `OptionID`；`Token` 为不透明随机串）；
  - `ExpiresAt` 来自 `TimeoutMS`（若有）；
  - `FallbackText` 由现有 `approvalCardText` 同款渲染（编号回复/取消），保证纯文本平台仍可答。
- **不新增第二套交互状态机**：平台回调经 Driver 校验/幂等后调用现有 `port.Answers.AnswerInteraction`（`interaction.answer`，`ClientMsgID` 用平台事件 ID），与 GUI 审批完全同一条路径；卡片更新/过期/取消只是 UI/投递层，不改变审批 broker 真值。
- 通知卡片：`Kind="notification"`，无 `Actions` 或只有 `open_url` 按钮；不产生回调/交互状态。

**回调归一化模型**：

```go
type BotCallback struct {
    Platform   string `json:"platform"`
    EventID    string `json:"event_id"`     // 平台事件唯一 id（幂等去重）
    CardID     string `json:"card_id"`      // 可选：若 adapter 能从 value/message 解析
    MessageID  string `json:"message_id"`   // 平台消息 id
    ChatID     string `json:"chat_id"`
    ActionID   string `json:"action_id"`    // 卡内动作 id 或 value token 解析结果
    Token      string `json:"token"`        // 不透明关联 token
    Actor      BotActor `json:"actor"`
    FormValues map[string]any `json:"form_values,omitempty"` // 未来表单输入
    ReceivedAt time.Time `json:"received_at"`
}

type BotActor struct {
    ID          string `json:"id"`          // 平台用户 id（仅内部映射/白名单）
    DisplayName string `json:"display_name,omitempty"`
}
```

- 飞书 `card.action.trigger` 映射（adapter 内部）：
  - `header.event_id` → `EventID`；`event.action.value/token` → `Token`/`ActionID`；
  - `event.action.tag` / `event.action.form_value` → 动作类型/`FormValues`；
  - `event.operator.open_id/user_id` → `Actor`；
  - `event.context.open_message_id/open_chat_id` → `MessageID`/`ChatID`；
  - 回调须在 3 秒内响应（toast/更新卡/保持），延迟更新用回调返回的 token（官方限制 30 分钟内最多 2 次更新）；超时/非法/未知 token 返回明确 toast，不改状态。
- Slack `block_actions` 映射：`actions[].action_id/value` → `ActionID`/`Token`，`user.id` → Actor，`container.channel_id/message.ts` → ChatID/MessageID，`trigger_id`/`response_url` 由 adapter 封装；能力差异经 `Capabilities` 声明。
- 防伪/防串线：Adapter 只回传 token 和平台上下文；Driver 用 **im 关联账本**（扩展现有 `im/corr.go` 的持久化能力，不新建第二份存储）查 token → `{dotID, chatID, messageID, cardID, interactionID, sessionID, actionIDs, expiresAt, state}`；校验 `ChatID`/`Actor` 白名单与绑定关系后再提交；重复事件（同 `EventID`/token+action 已处理）幂等返回已有结果。

**Adapter interface 演进**（保持最小面 + 可选能力）：

```go
type Capabilities struct {
    Text, Files, Cards, InteractiveCards, Forms, CardUpdate bool
    MaxFileBytes, MaxCardBytes int
}

type Adapter interface {
    Platform() string
    Capabilities() Capabilities                 // 新增：能力协商；老 adapter 可默认仅 Text
    Updates(ctx context.Context) <-chan Incoming
    Send(ctx context.Context, msg Outgoing) error // Outgoing 扩 Kind/File/Card/FallbackText；旧字段保留
    Close() error
}

// 可选扩展面（能力存在才断言；避免污染最小 Adapter）：
type CardUpdater interface { UpdateCard(ctx context.Context, ref BotMessageRef, card BotCard) error }
type CallbackResponder interface { AckCallback(ctx context.Context, cb BotCallback, resp BotCallbackResponse) error }
```

- 老 adapter（Telegram）不改协议也能运行：`Capabilities().Cards=false` → Driver 用 `FallbackText`/编号回复，现有 `approvalCardText` 保留为纯文本 fallback 的唯一渲染实现；`im.Adapter` 新增方法需提供默认兼容路径或可选接口。
- `DotSendEvent` 增量：保留现有字段，新增可选 `Message *dto.BotMessage`（或 `Card *dto.BotCard` / `File *dto.BotFile`），旧字段 `Text` 始终填 fallback；旧 driver 忽略新字段仍能发送文本；新 driver 按 capability 选择卡片/文件/文本。是否需要新事件 kind 由实现评估，原则是复用现有 `dot.send` 事件 lane，不新增 hub 方法。
- 模型侧工具面（后续实现）：
  - `im_send` 复用文本 + 可选 `files`（`media_ref` + caption；`media_refs` 保留兼容），不把二进制传参；
  - `im_ask`（或 `im_send` 的 `card` 分支）接收结构化 `question/options/risk/preview/timeout` 生成 `Interaction`/`BotCard`，由服务端构造卡片 JSON，不要求模型手写平台 JSON；
  - 通知卡可用 `im_card`/`im_send` 的 `card` 结构化参数（header/body/tone/actions），只允许封闭组件词表。

#### 文件发送生命周期

```mermaid
sequenceDiagram
    participant D as Dot tool
    participant E as application event (dot.send)
    participant DRV as im.Driver
    participant ADP as Platform Adapter
    participant P as IM Platform
    D->>E: BotMessage{kind:file, file:{media_ref,name,mime}, fallback_text}
    E->>DRV: dot.send (event lane / seq resync)
    DRV->>DRV: 路由 Dot→channel；校验 size/mime/能力
    DRV->>ADP: Send(Outgoing{Kind:file, File:...})
    ADP->>ADP: media.read(ref) 取流（不落事件）
    ADP->>P: 上传文件得 file_key，发送 msg_type=file
    ADP-->>DRV: SendReceipt{platform_message_id, ok/error}
    DRV-->>D: （可选）delivery receipt 日志/事件
```

- 文件源只认现有 `media` ref；Driver/Adapter 负责取流与平台上传，不让业务层接触平台 `file_key`；单个平台不支持文件/超限 → 显式失败反馈（日志/回执），不静默丢。
- 文件消息与卡片消息分开（飞书 `msg_type` 互斥；卡片内图片需 `img_key` 上传后填 `image_key`，adapter 负责映射；通知卡正文可含 `file` 摘要块）。

### 1.5 数据结构建模逻辑总结

| 层 | 代表结构 | 建模原则 | 禁止 |
|---|---|---|---|
| 领域事实 | `TaskDispatch`、`WorkerAssignment`、`DotChannel`、`InteractionView` | 单一 owner、ID 只作 key、状态词表复用 | 为 Canvas/卡片另存一份状态 |
| 读模型/DSL | `DotTopologyGraphDSL` | 纯投影、稳定 ID、显式 kind/union、展示名与 raw id 分离、无正文 | 前端推导状态机/把 RAW id 上屏 |
| 布局/视图 | `DotTopologyScene`、viewport、Canvas 交互 | 纯函数布局、二维径向/分散、无时间轴、UI 状态不落盘 | 复刻时间线布局、复制 Canvas 渲染器 |
| 机器人协议 | `BotMessage`、`BotCard`、`BotCardBlock/Action`、`BotFile`、`BotCallback` | 平台无关、封闭词表+校验、可 fallback、版本化、只引用 media ref | 平台 JSON/HTML/JS 入核心；二进制进事件 |
| 平台适配 | 飞书/Slack/Telegram adapter | 只做格式映射、上传/回调解析、能力声明、超时响应 | 业务判断/审批状态/dot 路由 |
| 交互关联 | `BotCallback` + im corr/卡片关联账本 | opaque token、幂等 EventID、actor/chat 绑定校验、过期拒绝 | 卡片 value 直接暴露 session id；重复执行动作 |

---

## 2. 架构与数据流

### 2.1 Canvas 数据流（见 §1.3 mermaid）

- 生产者：Dot 注册表（`dot.list`）、派工账本（`dot.dispatch.list`）、会话列表/状态、`DotChannel`；现有事件 `dot.board.dispatched` / `worker_settled` / `cancelled` / `sessions.changed` 触发刷新。
- 消费者：`dot-topology-graph.js`（build → layout → shared canvas renderer + DOM 可访问列表）；点击路由复用现有 `jumpToWorkerSession` / Dot chat / channel detail。
- 依赖方向：frontend 只消费 Application/DTO；不 import engine/store；核心 DTO 不依赖平台适配器。

### 2.2 IM 卡片/文件时序（见 §1.4 mermaid）

- 入站：平台回调 → Adapter 归一 `BotCallback` → Driver 关联/幂等/授权 → `interaction.answer`（或 Dot 回合），不新增第二套审批路径。
- 出站：`DotSendEvent`（文本/文件/卡片 + fallback）→ Driver 路由/能力/关联 → Adapter 平台发送 → 平台回执；文件仅传 media ref。
- 失败/降级：平台无卡片能力或卡片超限 → fallback 文本（编号选项）继续可用；平台回调超时/非法 token → 明确提示并保持原状态；旧 driver 读 `Text` fallback 不丢消息。

---

## 3. 现状与缺陷（待实现项）

| # | 现象/缺口 | 根因（文件:行） | 先写红测名（规划） |
|---|---|---|---|
| C1 | Dot 前端无放射式/分散式 Worker 拓扑 Canvas，只有左栏列表、右栏 TaskBoard/chips/指针 | `gui/frontend/dist/dot-view.js:457-496,1054-1137`；无 dot graph DSL/builder/layout | `TestDotTopologyGraphRadialLayoutNoTimeline`（`dot-topology-graph.test.mjs`，断言无时间轴字段/坐标、放射布局与稳定排序） |
| C2 | 多 Dot + IM Channel 端点无法在同一 Canvas 关联 | 无 `ChannelNode`/`DotTopologyGraphDSL`；`dot.list` 与 `DotChannel` 投影未进拓扑 | `TestDotTopologyGraphDispersedDotsAndChannels` + `TestDotTopologyGraphNoRawIdsInLabels` |
| C3 | `im.Adapter`/`Outgoing` 只能文本；无文件/卡片/能力协商 | `im/adapter.go:30-85`；`im/driver.go:389-480` | `TestIMAdapterCapabilitiesAndTextFallback` |
| C4 | Dot 只能发文本/媒体 refs，不能发结构化通知/问询卡片 | `boot/dotsessiondapp/sessiond_dot_tools.go:250-360`（`im_send` 仅 text/media_refs）；`contract/protocol/dot.go:26-62` 无 Card/File | `TestDotSendEventAcceptsCardAndFile` + `TestIMSendFilesCarriesMediaRefOnly` |
| C5 | 审批卡在 IM 只是编号文本；无交互卡片回调/关联/幂等 | `im/driver.go:436-563` `approvalCardText`/`tryAnswerPending` 编号回复；`im/corr.go` 无卡片 action token 关联 | `TestIMInteractionCardCallbackMapsToInteractionAnswer` + `TestIMCardCallbackIdempotentAndExpired` |
| C6 | 平台适配无卡片 fallback/更新/能力差异模型 | `im/telegram.go:255` 仅文本；无 `BotCard`/`CardUpdater`/`Capabilities` | `TestIMCardFallsBackToNumberedTextWhenUnsupported` + `TestIMCardActionURLAllowlist` |
| C7 | 现有 Canvas 渲染/hit-test 若复制到 Dot 会双实现 | `gui/frontend/dist/subagent-graph.js:1260-2040` 单文件耦合时间线 DSL 与渲染 | `TestDotTopologyGraphReusesSharedCanvasPrimitives`（结构门禁：无第二份 canvas 2d/zoom/hit-test 实现） |

---

## 4. 里程碑与测试（后续实施）

- **M0 契约与纯模型**：`bot.go` 平台无关 DTO（`BotMessage/BotFile/BotCard/BotCallback/BotCapabilities`，封闭词表/Validate/大小上限）；`DotSendEvent` 增量字段与旧字段 fallback 约定；前端 `dot-topology-graph.js` DSL builder（纯函数）+ 单测（Radial/Dispersed、稳定排序、无时间轴、无裸 id、无正文）。
- **M1 共享 Canvas 与 Dot 放射图**：抽取 `subagent-graph` 平台无关渲染能力为共享模块；`layoutDotTopologyGraph` 径向/分散布局与命中/缩放/无障碍列表；接入 Dots 工作台页/右栏；点击 Worker 走既有跳转；事件触发刷新。
- **M2 IM 接口 v2**：`Adapter.Capabilities`/可选 `CardUpdater`/`CallbackResponder`；`Outgoing` 扩展文件/卡片/fallback；`im.Driver` 路由/能力降级/关联账本（opaque token、幂等、过期、actor/chat 校验）；`im_send` 文件参数、`im_ask`/通知卡结构化参数；旧 Telegram 走文本 fallback。
- **M3 飞书适配（后续）**：Card JSON 2.0 映射（header/blocks/actions/value/token/回调/3s 响应/更新限制/30KB/上传 file_key/img_key）；能力声明；fake platform 测试；自定义机器人仅 URL 能力如实声明。
- 测试矩阵：正反对照（合法卡片/文件 vs 超长/非法 URL/未知 kind/无绑定 channel/过期 token/重放回调/跨 chat 伪造/Worker 无正文泄漏/无时间轴）；旧回归（approval numbering、corr 去重、subagent graph timeline 不变）。

---

## 5. 验证与保障

- 结构门禁：单一 Canvas 渲染基础（无重复 `getContext("2d")`/viewport/hit-test 实现）；DTO 封闭词表校验函数唯一；卡片 fallback 渲染复用 `approvalCardText` 一族；`DotTaskBoard`/ledger 无第二份 Worker 名册。
- 安全门禁：卡片 `url` 仅 `https?://`；不渲染 HTML/JS；`media_ref` 必须由 media 存储解析；callback token 不透明、不可猜；卡片文本中不出现 session/chat 内部 id 明文（仅展示名/短摘要）；日志不落 token/凭据。
- 性能：Canvas 纯布局 O(n)；30 Worker/单 Dot 单帧重排 <5ms 目标；多 Dot 打包可缓存按 signature；事件到达合并刷新（rAF/去抖），不得每事件重排全图；IM 卡片校验/关联账本 O(1) 查询；不将大文件读入内存直传（流式由 adapter）。
- 并发/竞态：Canvas 刷新与点击只读快照；IM 关联账本幂等写入在 Driver 单主循环/文件锁内；重复回调/超时并发不双答；`-race` 覆盖 im 包与前端 node 测试。
- 反孤立：`ChannelNode` 必须有 Canvas 消费者与点击详情；`BotFile`/`BotCard` 必须经 `im_send`/`im_ask` 真实产出并由 adapter fake 消费测试；无消费者的保留字段（如 form 输入）先不加入。
- 文档同步：`docs/gui/module_dotting.json`/schema（若新增 GUI 数据面）、`docs/gui/api/*`、`im/README.md`、`contract/*` README、`dot-view` 测试。

---

## 6. 红测复跑（规划）

1. 先写 §3 C1–C7 红测（纯函数/接口测试无需真实平台；IM 用 fake adapter 验证回调/幂等/fallback；Canvas 用 node:test 验证 DSL/layout/共享渲染门禁）；
2. 跑 `node --test gui/frontend/dist/dot-topology-graph.test.mjs`（初始红）→ 实现后绿；
3. 跑 `go test ./im ./contract/protocol ./backend/...` 定向测试（初始红）→ 实现后绿；
4. 复跑 `node --test gui/frontend/dist/*.test.mjs` 与 im/subagent graph 既有回归，确认旧文本审批/时间线 Canvas 不受影响；
5. 判定标准：行为正确（放射布局无时间轴、端点连接正确、卡片回调到既有 `interaction.answer`、文件仅传 media ref、fallback 可用），不是放宽断言；未转绿按 C1/C7→frontend、C3–C6→im/contract 归属。
