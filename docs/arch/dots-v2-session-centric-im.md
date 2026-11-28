# Dots v2：会话中心的常驻聊天管家、多 Dot 群聊、任务 KV 账本与提示词工程详细设计

状态：**已裁决（Decision-Complete）；M0–M2 已实施（2026-11-28，含 M2 收尾人设切换运行时），M3–M4 待实施**　裁决日期：2026-11-28（裁决 12–16 同日补录）
演进关系：取代 [`dots-storage-jurisdiction.md`](dots-storage-jurisdiction.md) 与 [`../2026-11-20-seelex-dot-im/plan.md`](../2026-11-20-seelex-dot-im/plan.md) 中「一 Dot 一单渠道一 `dots_message` 大锅饭会话」的旧假设；保留并扩展其「复用会话存储引擎、结构性管辖权拒绝、Dot 记忆隔离」三条基石。

---

## 0. 工程纪律

1. **契约先行（AGENTS.md §9）**：严格按「领域归属 → 聚合与不变式 → `contract/dto` & `contract/hub`（v30）→ 存储限界上下文 → 宿主/板 → 驱动（GUI / IM 协议口）→ 删除旧路径」顺序推进，严禁反向依赖。
2. **先红后绿**：第 3 章登记的 D1–D12 每一条缺陷必须先落地会失败的测试并保留首次失败输出，再写生产代码使之转绿；禁止放宽断言迁就实现。
3. **单一实现与防上帝模块（AGENTS.md §8 / §10）**：
   - 会话正文与压缩只用既有 `store` 会话引擎（`metadata/guide.json` + 事件分片 + `big_tool_result`），**绝不新建第二套聊天消息存储**；
   - 新增存储聚合必须落独立限界上下文包（`store/dot` 扩展与新包 `store/chatsession`），**严禁在根 `store.Router` / `jsonRepository` / `storeEngine` 上新增任何领域方法**（遵守 Store 方法数 ratchet）。
4. **物理拔手与全能管家定位（反“单工种 Dot”误区）**：
   - **Dot 是 `WorkerAgent` 的管家（Steward），绝不应该只负责单一工种的工作**。工种（后端、前端、测试、审查、设计）属于被调遣的 `WorkerAgent`（`RoleID`）；一个 Dot 管辖的是一组项目/一块业务领地（或服务特定用户），可以同时调遣任意工种的复数 `WorkerAgents` 协同完成任务。
   - **Dot 本体绝不负责看代码或改代码**：Dot 运行时严禁挂载 `read_file`、`write_file`、`edit_file`、`bash` 等工程工具；看代码、改代码、跑测试 100% 由其派出的 `WorkerAgent` 在目标项目工作区执行。
5. **会话唯一事实源与群聊不揽活铁律**：
   - 一条聊天会话（私聊、多 Dot 群聊、Dot 传唤会话）在磁盘上**只存一份**（`<dataRoot>/chat_sessions/<chat_session_id>/`）；
   - 群聊中用户未显式 `@` 的消息**只追加计入共享会话上下文，任何普通 Dot 严禁私自抢答或私自揽活**；仅在被用户显式 `@`（或由群内显式指定的唯一领导/协调 Dot 拆解派活并 `@`）时才触发响应。
6. **按需载入生命、主观摘要零注入与任务看板「知己直读、知人必问」铁律**：
   - Dot 只有在某个 `ChatSession` 被唤醒或打开时，才按 `ChatSessionID` 载入该单条会话上下文；
   - 每个参会 Dot 在自己的所有权表（`session_ownership`）中维护**基于自身角色视角的 `DreamDigest` 与 `OwnershipHash`**；该摘要**仅供跨会话查询工具（在会话 1 查会话 2）读取，严禁注入任何聊天回合的 System Prompt 或历史前缀**；
   - **任务 KV 看板（`TaskDispatchKV`）按 Dot 身份全局共享、跨 Dot 物理隔离**：同一个 Dot 无论切换到哪一个私聊或群聊窗口，均可直接读取自己的全部 `TaskDispatchKV`（“知道自己手头在干什么活，换窗口不忘”）；**严禁任何 Dot 直接读取其他 Dot 的 `TaskDispatchKV`**（越权直读必返 `cannot_read_other_dot_tasks`）——若要知道别的 Dot 做了什么工作，**必须通过群聊显式 `@对方` 或调用 `dot_summon` 发起对话询问**。
7. **外部公共 IM 阶段边界**：本阶段**暂不接入微信、飞书、钉钉等外部公共 IM 客户端实装**，仅在第 2.1 节固化外联技术选型方案并在契约层预留引用（`QuoteRef`）与点名（`Mentions`）协议字段，确保后续零破坏挂载。
8. **无损迁移与危险操作铁律（MEMORY.md）**：旧 `dots/<id>/dots_message/` 与 `dots_pointer.jsonl` 启动时幂等迁移映射为默认 `ChatSession` 与首版任务账本，原文件只读保留；任何触碰 `.seelex/` 或 `dist/` 的验证操作必须先查进程、先备份、先中文预警。
9. **进程拓扑复用与双应用名隔离（单一实现 + 装配分流）**：
   - **进程应用名显式区分**：新增薄壳入口 `infra/dot-sessiond/main.go` 编译为独立可执行文件 **`seelex-dot-sessiond`**（承载 Dot 聊天会话，`--role=dot-session`），与承载 WorkerAgent / 普通工程会话的 **`seelex-sessiond`** 在操作系统进程列表（任务管理器 / `ps`）中直观区分；两者**100% 复用同一个 `boot/sessiondapp.RunSessiond` 内核**，严禁复制第二份宿主代码（AGENTS.md §8）。
   - **唤醒与常驻复用既有 `Wake + DeliverTurn`**：主链路完全复用 `application/hub/server` 既有的 `handleTurnOn` → `if bound: DeliverTurn` / `if unbound: Wake(start seelex-dot-sessiond -> host.register 领 epoch+1 租约并从 store 恢复上下文) -> DeliverTurn` + `--idle-suspend` 常驻休眠机制；**拒绝**让 Hub 绕过活跃宿主直接并发写会话分片。仅当群聊处于 `dormant` 且收到未 `@` 消息时，Hub 写入会话级 `pending_context.jsonl` 惰性缓冲（不拉起进程），待下次 `@` 唤醒 `seelex-dot-sessiond` 时首步合并进分片。
   - **跨会话操作一律经 Hub 路由**：`seelex-dot-sessiond` 管理或派发其他会话（派发 Worker `seelex-sessiond`、传唤另一 `seelex-dot-sessiond`、中止/续跑任务会话）一律通过 **`tool calling → seelex-hub → target session`** 完成，不直接跨进程写其他会话磁盘或私拉孤儿子树。
10. **GUI 双形态界面与快捷键物理切分纪律**：`dots`（IM 聊天管家形态）与 `agent`（WorkerAgent 代码工程形态）严禁混用同一套全局无条件 `keydown` 监听器、工程右栏与 `@文件` 触发器；必须通过统一的模式路由表（`mode-keymap.js` 与 `data-workspace-mode` 投影壳）在前端彻底切分两套界面与两套快捷键。
11. **手术期分层编译**：删改前端控件（如 Composer 底栏按钮）、新增薄入口或协议字段时，按 前端 → Wails 桥 → Application → Contract → Infra 逐层验证 `go build ./...`、`go build -tags im ./...`、`go build -tags "gui,desktop,production" ./...` 与 `node --test gui/frontend/dist/*.test.mjs`。

---

## 1. 灵感 + 模型

### 1.1 外部灵感来源

| 来源 | 核心机制 | 本设计吸收点 |
|---|---|---|
| **Super-agent（Router 物理拔手）** | 顶层协调体物理剥夺文件读写与终端工具，只持路由知识与委派能力，迫使一切重活下沉给隔离 Worker | Dot 本体不看代码、不挂工程工具；只持「多项目路由说明」负责聊天、会话管理与向对应项目派发 WorkerAgents |
| **Matrix Room + Membership 模型** | Room（会话）是一等实体，日志全局唯一；Bot 通过成员表与权限位读写同一房间，不私自刷屏 | `ChatSession` 独立于单个 Dot 存在；多 Dot 共享一份会话记录，未 `@` 消息仅记入上下文、不私自揽活 |
| **Claude Code / Anthropic Agentic Search** | 放弃黑盒向量 RAG，采用「导航索引 → 确定性 `grep` → 派生只读子代理精读」白盒漏斗 | 跨聊天查询采用三阶白盒漏斗：查个人所有权 `DreamDigest`（含 LRU+TTL 热脏池）→ 分片 `grep` → 派生只读聊天总结子代理 |
| **Kubernetes `Job` + `OwnerReferences`** | 一条高层声明派生并追踪一组（1..N）执行单元，双向可追溯 | 任务发布 KV 表：`K` = 用户关键指令聊天消息锚点，`V` = 执行该任务的**复数** `[]WorkerAssignment` |

### 1.2 用户拍板裁决登记与目标领域模型（类图）

#### 关键设计裁决（2026-11-28 已拍板冻结）

| 议题 | 裁决结论 |
|---|---|
| **1. `DreamDigest` 归属** | **跟 Dot 所有权表走（主观视角摘要）**：每个参会 Dot 在 `dots/<dot_id>/session_ownership` 中按自身角色职责提炼并存储自己的 `DreamDigest`，不搞全群大锅饭摘要。 |
| **2. 未巩固热会话兜底** | **启用 `HeadContentHash != DigestContentHash` 热脏候选池 + `LRU + TTL 时限`**：刚聊完尚未跑 Dream 的会话按「最近活跃时间在 `DirtyTTL` 内且位于 `LRU Top-K`」纳入检索候选并附最近消息首行预览，超期或超容量自动滑出候选池。 |
| **3. 多 Dot 群聊唤醒与派活** | **未 `@` 仅记入上下文，严禁私自揽活与抢答**：普通消息落盘进共享会话分片供后续上下文读取；只有用户显式 `@` 时目标 Dot 才响应。群聊可配置唯一**领导/协调 Dot（`CoordinatorDotID`）**负责拆解派活，普通成员 Dot 绝不越位揽活或随意回答。 |
| **4. 外部公共 IM 范围** | **本阶段列举外联方案并冻结协议口，暂不接入微信/飞书/钉钉实装**：先把 GUI 原生 Dots 工作台、群聊/传唤、存储与派活闭环做透。 |
| **5. Dot 的本质定位（全能管家 vs 工种 Worker）** | **Dot 是 `WorkerAgent` 的管家，不绑定单一工种且不亲自看代码**：不能把一个 Dot 窄化成“只会写后端”或“只会写前端”的单工种工具人；一个 Dot 依靠「多项目合并路由说明」统筹调度手下多种 `RoleID`（后端/前端/测试/审查等）的 `WorkerAgents` 去对应项目看代码和改代码。 |
| **6. 提示词优化交互** | **弹出可编辑对比预览卡片 + 双向联动回填**：点击优化后弹出卡片展示原文与优化稿，**卡片内草稿与目标输入框内容均支持修改并同步回填**（覆盖 Dot 提示词、Subagent Role 运维页、主聊天输入框三处）。 |
| **7. 进程拓扑与消息投递（架构拍板）** | **双产物名同内核 + 复用 `Hub Wake/DeliverTurn` + 跨会话全经 Hub**：<br>① **应用名区分**：`ChatSession` 由独立命名的 `seelex-dot-sessiond`（一会话一常驻进程，`--idle-suspend` 保活）承载，Worker 任务会话由 `seelex-sessiond` 承载，任务管理器一目了然，底层共享同一份 `sessiondapp` 实现；<br>② **投递模型裁决**：采用**复用现行 `user → gateway/GUI → hub → (已在线直接 DeliverTurn | 未在线 Wake 拉起 seelex-dot-sessiond 读 store 恢复上下文后再 DeliverTurn)`**，保护 `SessionLease + epoch` 单写者不变式；唯独群聊 `dormant` 且未 `@` 时写轻量 `pending_context.jsonl` 免唤醒，下次 `@` 唤醒时由 `seelex-dot-sessiond` 首步归并；<br>③ **跨会话调度**：Dot 派发 Worker 或传唤其他会话一律走 `tool calling → hub → target session`。 |
| **8. 任务 KV 看板可见性边界** | **同 Dot 跨会话共享、跨 Dot 询问可见（知己直读，知人必问）**：`TaskDispatchKV` 归属于派活的 `Dot` 本体而非单一聊天窗口——该 Dot 在自己参与的任意会话窗口均可直读自身全部进行中/已结案任务（切换窗口不失忆）；但对其他 Dot 物理不可见，想知道其他 Dot 做了什么必须 `@对方` 或 `dot_summon` 发消息询问。 |
| **9. 公共职责名录与同条消息多 `@` 协同** | **公开同事职责目录（`DotRoster`）+ 双分支串行接力**：<br>① 系统维护全局只读的 **Dot 公共职责信息表（`DotRoster`：各 Dot 的 ID、名称、职责简介与所管辖项目边界，不含私有记忆与私有任务进度）**，让每个 Dot 知道其他同事负责什么；<br>② 当同一条群消息同时 `@Dot-A @Dot-B` 时，按 `@` 顺序串行唤醒：**若用户在 `@` 中已明确切分各自工作范围，则双方直接各自认领并派发 Worker 开工**；**若工作范围模糊或存在职责交界，则先依据 `DotRoster` 在群内互 `@` 讨论明确各自边界，达成一致后再各自派工**（防重复派工与漏项，受 `MaxA2ATurns` 封顶兜底）。 |
| **10. GUI 双页面界面与快捷键切分** | **Dot 聊天页（IM 形态）与 WorkerAgent 聊天页（IDE 工程形态）彻底切分**：两者的左栏、顶栏、右栏、输入框控件、`@` 触发器与全局快捷键完全分离（详见 `§2.5` 对照表）；从 Dot 任务 KV 看板点击某个 Worker 时自动切换至 WorkerAgent 工程界面，并提供顶栏面包屑一键跳回原聊天指令 `K`。 |
| **11. Worker 完工双路广播与看板未读/已读状态机** | **派活落盘订阅 + 完工双路广播（前端 + 订阅看板置 `unread` → 消费后转 `read`）**：`TaskDispatchKV` 持久化记录订阅关系；Worker 完成/失败时，Hub **同时广播给前端观察者与订阅该 Worker 的任务看板**，将看板对应项置为 **`unread`（未读交付）**；待管家消费汇报或用户在看板点阅后原子流转为 **`read`（已读）**。 |
| **12. 订阅持久化与 `T-RESUME` 断电恢复** | **禁止纯内存订阅表**：Hub 启动时直接从磁盘 `dots/*/task_dispatch_kv.json` 折叠重建 `worker_session_id → (owner_dot_id, dispatch_id)` 反向索引；重启前仍标 `running` 但宿主已退出的 Worker 自动按 `T-RESUME` 置为 **`interrupted + unread`**，确保断电/重启绝不漏通知。 |
| **13. 用户中途变卦与在途 Worker 级联刹停** | **管家配备 `dot_cancel_dispatch` 刹车工具**：用户中途喊停或改需求时，管家调该工具经 Hub 对关联的复数在途 `seelex-sessiond` 下发 `turn.off(interrupt)`，回收未合并 `worktree`，并将看板置为 `cancelled + read` 防止已作废任务继续刷屏或污染代码。 |
| **14. Worker 撞高危权限墙的「管家代问 → 授权续跑」** | **Worker 保持零审批卡，管家代问提权**：Worker 越出默认 `Mandate` 时不向群聊乱弹底层命令卡，而是以 `blocked_permission + unread`（附所需权限事实）停机回传看板；管家在聊天窗口用人话引用原指令向用户确认，获用户回复同意后携带 `consent_message_id` 调用 `dot_resume_worker` 显式升级该任务 `Mandate` 续跑。 |
| **15. 废除 `DefaultMaxBoundDots=8` 身份上限** | **身份零开销、驻留预算归会话池**：移除旧代码对 Dot 创建/绑定数量的 `8` 个硬上限；改为对活跃 `seelex-dot-sessiond` 会话进程池施行 `--idle-suspend` 休眠与并发驻留 LRU 上限管控。 |
| **16. 群聊删除 `OwnerDot` 自动顺位继承** | **有存活管家不死群**：删除某个 Dot 时，若其拥有的多 Dot 群聊内仍有其他在册 Dot，自动按「`CoordinatorDotID` 优先 → 最早加入 `MemberDot` 次之」顺位继承 `OwnerDotID` 并写审计流水；仅当群内已无任何存活 Dot 时才归档为 `orphan` 只读。 |

#### 领域类图（`classDiagram`）

```mermaid
classDiagram
    class Dot {
        +string ID
        +string Name
        +string PluginName
        +string CustomSystemPrompt
        +ProjectRoutingBundle ProjectMap "仅作派工路由说明，Dot不看代码"
        +DotMemoryRef ExclusiveMemory
        +DreamStateRef ExclusiveDream
    }

    class ProjectRoutingBundle {
        +ProjectRouteEntry[] Projects
        +string MergedRoutingSummary "多项目职责边界与合并说明"
    }

    class DotRosterDirectory {
        +DotPublicProfile[] Profiles "全局只读公开名录：谁负责哪些项目与职责(不含私有进度)"
        +LookupPeers(dotIDs) DotPublicProfile[]
    }

    class ProjectRouteEntry {
        +string WorkspaceID
        +string ProjectName
        +string ResponsibilityNote "什么样的活派给该项目的Worker"
    }

    class ExternalEndpointSpec {
        +string EndpointID
        +string Platform "gui | telegram | feishu_planned | dingtalk_planned | wecom_planned"
        +string RoomOrChatID
    }

    class ChatSession {
        +string SessionID
        +string SessionHash
        +string HeadContentHash
        +uint64 HeadEventSeq
        +string Kind "direct | group | dot_a2a"
        +string Title
        +string OwnerDotID
        +string CoordinatorDotID "可选领导Agent：仅负责派活不乱抢答"
        +ExternalEndpointSpec ExternalEndpoint
        +time CreatedAt
        +time LastActiveAt
    }

    class DotSessionOwnership {
        +string DotID
        +string SessionID
        +string OwnershipHash "sha256(dot_id + session_id + role)"
        +string Role "owner | coordinator | member"
        +string[] Grants "read | speak | dispatch | manage"
        +string DigestContentHash "上次Dream更新摘要时的HeadContentHash"
        +uint64 DigestWatermarkSeq
        +string SubjectiveDreamDigest "主观视角摘要：仅跨会话查询工具可读"
        +time LastTouchedAt "供热脏候选池 LRU+TTL 判定"
    }

    class DirtyCandidateLRU {
        +int MaxEntries "默认 8"
        +duration TTL "默认 24h"
        +SelectActiveDirty(owned, now) DotSessionOwnership[]
    }

    class ChatMessage {
        +string MessageID
        +uint64 EventSeq
        +SenderRef Sender
        +string Text
        +QuoteRef ReplyTo "引用被回复消息"
        +MentionRef[] Mentions "显式@特定人或Dot"
        +string[] MediaRefs
    }

    class QuoteRef {
        +string SourceSessionID
        +string SourceMessageID
        +string SenderName
        +string Excerpt
    }

    class MentionRef {
        +string TargetKind "dot | human | all"
        +string TargetID
        +string DisplayName
    }

    class TaskDispatchKV {
        +string DispatchID
        +string OwnerDotID "归属派活管家Dot：本Dot跨窗口共享，他Dot禁直读"
        +DispatchKey Key
        +WorkerAssignment[] Workers
        +string AggregateState "running | review | settled | partial_failed"
        +string BoardReadState "none | unread | read (订阅Worker完工置unread，消费后置read)"
        +int UnreadCount
    }

    class DispatchKey {
        +string ChatSessionID
        +string KeyMessageID
        +uint64 KeyEventSeq
        +string InstructionSummary
    }

    class WorkerAssignment {
        +string WorkerSessionID
        +string RoleID "工种归属Worker(backend/frontend/test等)，Dot是管家"
        +string TargetWorkspaceID "Worker真正挂载看代码/改代码的项目"
        +string WorktreePath
        +string Status "pending | running | blocked_permission | done | failed | interrupted | cancelled"
        +string BlockedReason "撞权限墙时的结构化原因(供管家代问用户)"
        +string DeliveryReadState "none | unread | read"
        +string OutputRef
    }

    Dot "1" *-- "1" ProjectRoutingBundle : 持有项目派工地图(不挂代码工具)
    DotRosterDirectory "1" o-- "0..*" Dot : 汇总公开职责名录供多@协商分工
    Dot "1" *-- "0..*" TaskDispatchKV : 内部全会话共享看板(知人须@或传唤询问)
    ChatSession "1" *-- "1..*" DotSessionOwnership : Hash确权 + 各Dot主观Dream摘要
    Dot "1" -- "0..*" DotSessionOwnership : 基于会话维持生命(按需载入)
    DotSessionOwnership ..> DirtyCandidateLRU : HeadHash!=DigestHash 时受 LRU+TTL 约束
    ChatSession "1" *-- "0..*" ChatMessage : 唯一一份共享会话分片
    ChatMessage "0..1" --> "0..1" QuoteRef : 必带被回复消息引用(支持跨窗口)
    ChatMessage "0..*" *-- "0..*" MentionRef : 对特定人说话显式@
    ChatSession "1" -- "0..*" TaskDispatchKV : 锚定指令来源会话K
    TaskDispatchKV "1" *-- "1" DispatchKey : K=用户关键指令聊天记录
    TaskDispatchKV "1" *-- "1..*" WorkerAssignment : V=复数WorkerAgents(负责看/改代码)
```

### 1.3 需要达到的效果（可验收口径）

1. **纯管家物理隔离**：Dot 会话的工具注册表中不包含任何代码文件读写与命令执行工具；所有代码查阅与修改均通过派发目标项目下的 `WorkerAgent` 完成。
2. **会话按需载入与多窗口隔离**：一个 Dot 可同时持有多个单聊、群聊与跨 Dot 传唤会话的所有权/参与权；每次仅载入当前被唤醒的那一条 `ChatSession` 分片，彻底杜绝雷霆上下文。
3. **群聊静默记账与 `@` 精确唤醒**：群聊中人类未 `@` 任何 Dot 的发言只落盘进 `ChatSession` 作为上下文，零 Dot 抢答或私自揽活；显式 `@DotX` 时才唤醒 `DotX`（或唤醒被点名的领导 Agent 进行任务拆解派发）。
4. **一室多 Dot 共享单份分片 + 所有权 Hash 确权**：多 Dot 群聊或 `dot_summon` 传唤会话在磁盘只存一份 `ChatSession`；客场 `member` Dot 删除会话结构性返回 `guest_cannot_delete`。
5. **主观 `DreamDigest` + `LRU+TTL` 脏池 + 精细 `grep` + 子代理总结**：
   - Dream 按每个 Dot 视角独立更新各自 `session_ownership` 里的 `SubjectiveDreamDigest`（**严禁注入聊天上下文前缀**）；
   - 在会话 1 查会话 2 时，先查主观摘要与满足 `LRU + TTL` 的未巩固热脏会话锁定目标，再做分片 `grep`，仍搜不到则派生只读聊天总结子代理精读目标分片并回传 `QuoteRef`。
6. **回复引用与 `@` 一等公民化**：Agent 回复时必须支持绑定被回复消息 `ReplyTo`（`QuoteRef`），专门对某人或某 Dot 说话时生成结构化 `@`（`Mentions`）。
7. **任务发布 `K → []Workers` 跨窗口自享与跨 Dot 隔离闭环**：宿主自动将「用户关键指令聊天记录 `K`」映射到「复数 `[]WorkerAssignment` `V`」并挂在派活 `Dot` 名下；该 Dot 在任意聊天窗口均可直读自身全部任务进度（换窗口不忘在干什么活），而其他 Dot 调用直读接口必得结构性拒绝（必须通过群聊 `@` 或 `dot_summon` 向该 Dot 发出询问）。
8. **创建时多项目合并说明与自定义提示词**：创建/编辑 Dot 时可关联多个项目并填写/优化「多项目合并路由说明」与自定义系统提示词。
9. **可编辑对比预览卡片式提示词优化**：在 **Dot 提示词、Subagent Role 运维页、Composer 用户输入框** 三处点击优化，弹出对比预览卡片，支持在卡片和输入框中双向修改并确认回填。
10. **输入框底栏净化**：从 `#composer-template` 左下角删除「命令面板（`#command-button`）」与「运行状态（`#runtime-button`）」两个图标按钮。
11. **GUI 双形态界面与快捷键彻底切分**：Dot 聊天页呈现纯粹 IM 协作界面与 IM 快捷键（`@成员/Dot` 点名、引用回复条、会话速跳、群职责与任务 KV 右栏，屏蔽终端/代码树/沙箱权限条）；WorkerAgent 页面保留完整代码工程界面与工程快捷键（`@文件`、`Ctrl+\`` 终端、`Ctrl+S` 保存、Git 变更树与沙箱四档），跨态跳转无缝可逆。

### 1.4 关键判定与调用链伪代码

```go
// 1. Hub 入站路由、单写者唤醒复用与群聊静默记账（保护 SessionLease + epoch）
func HubHandleChatInbound(ctx context.Context, session *ChatSession, msg ChatMessage) (TurnReceipt, error) {
    wakeDots, reason := ResolveWakeDots(session, msg, session.ConsecutiveA2ATurns)
    _, _, hostAlive := hub.hostConn(session.SessionID)

    // 分支 A：群聊未 @ 任何 Dot（无需跑 LLM 回合）
    if len(wakeDots) == 0 {
        if hostAlive {
            // seelex-dot-sessiond 已在线：发 append_only 帧由唯一写者顺手落盘，不触发 LLM
            return hub.DeliverContextAppendOnly(session.SessionID, msg)
        }
        // 进程未起（dormant）：写入会话旁路缓冲 pending_context.jsonl，零进程开销免唤醒！
        return TurnReceipt{Accepted: true, Mode: reason}, chatSessionStore.AppendDormantInbox(session.SessionID, msg)
    }

    // 分支 B：需要 Dot 响应 —— 100% 复用现行 handleTurnOn + Wake(seelex-dot-sessiond)
    if !hostAlive {
        // 拉起 seelex-dot-sessiond → host.register(epoch+1) → 首步将 pending_context.jsonl 归并入正式分片并恢复上下文
        if _, err := hub.Wake(ctx, session.SessionID, "dot.chat.turn"); err != nil {
            return TurnReceipt{}, err
        }
    }
    // 若同时 @ 多个 Dot（len(wakeDots) > 1），附带同批被 @ 同事的公开职责名录 DotRoster：
    //   - 用户已明确各自范围 → 按序串行直接认领并各自派发 Worker 开工；
    //   - 范围未划清/职责交叠 → 先在群内互 @ 讨论定界，定清后再各自派工（受 MaxA2ATurns 兜底）。
    peerRoster := dotStore.PublicRosterOf(wakeDots)
    return hub.DeliverSequentialTurnsWithRoster(session.SessionID, msg, wakeDots, peerRoster)
}

// 2. 纯管家进程装配（seelex-dot-sessiond，--role=dot-session）与独立 hubclient 上行通道
func ExecuteDotTurnInDotSessiond(ctx context.Context, dotID DotID, chatSessionID SessionID, input TurnInput) error {
    if err := AuthorizeChatSession(dotID, chatSessionID, OpSpeak); err != nil {
        return err // 核验 OwnershipHash，越权直接返回 not_in_jurisdiction
    }
    dot := dotStore.MustLoad(dotID)
    dotCtx := toolmemory.WithDotConversation(ctx, string(dotID))
    // 上行通道采用独立 driver/hubclient 连接（Kind="dot-steward"），与 host.register 的 duplex 下行投递链解耦防死锁
    allowedTools := DotStewardToolWhitelist(stewardHubClient) // 绝不含 read_file / write_file / edit_file / bash
    // 共享分片按当前被唤醒 Dot 视角重映射：仅本 Dot 历史行保留 role=assistant，其它 Dot 发言折叠内部工具调用并映射为 role=user "[发言人: Dot-X]"
    messages := ProjectSharedTranscriptForDot(chatSessionStore.LoadEvents(chatSessionID), dotID)
    sysPrompt := ComposeDotStewardPrompt(dot.PluginPrompt, dot.CustomSystemPrompt, dot.ProjectMap, LoadDotCoreMemory(dotID))
    return sessionEngine.RunProjectedTurn(dotCtx, Scope{ProjectID: "chat:" + string(chatSessionID), SessionID: string(chatSessionID)}, sysPrompt, messages, allowedTools, input)
}

// 3. 跨聊天三阶白盒检索（主观 DreamDigest + LRU/TTL 热脏池 → 精细 Grep → 只读聊天总结子代理）
func QueryAcrossOwnedSessions(ctx context.Context, caller DotID, currentSessionID SessionID, req CrossChatQuery, now time.Time) (ChatSearchResult, error) {
    owned := ownershipStore.ListVerifiedByDot(caller, ExcludeSession(currentSessionID))

    // Step 1a：匹配已由 Dream 生成的主观视角摘要 SubjectiveDreamDigest
    digestMatched := MatchBySubjectiveDigest(owned, req.TopicKeywords)
    // Step 1b：兜底纳入未跑 Dream（HeadContentHash != DigestContentHash）且满足 LRU(Top-K) + TTL 时限的热脏会话
    hotDirty := SelectHotDirtySessionsLRU(owned, now, cfg.DirtyTTL, cfg.MaxDirtyLRU)
    targetPool := MergeUniqueSessions(digestMatched, hotDirty)

    // Step 2：对候选池执行确定性分片词法/正则 Grep
    grepPool := targetPool
    if len(grepPool) == 0 {
        grepPool = owned
    }
    hits := GrepSessionShards(grepPool, req.Pattern, req.Sender, req.TimeRange, req.ContextLines)
    if len(hits) > 0 || !req.AllowSubagentFallback {
        return ChatSearchResult{Mode: "digest_and_grep", Hits: hits}, nil
    }

    // Step 3：词法仍搜不到时，对 Top 候选聊天会话派出只读总结子代理阅读聊天分片并返回精确摘要 + QuoteRef
    candidates := CapCandidates(targetPool, owned, cfg.MaxInspectSubagents)
    summaries := RunReadonlyChatSummarySubagents(ctx, candidates, req.Question)
    return ChatSearchResult{Mode: "chat_subagent_summary", Summaries: summaries}, nil
}

// 4. Dream 周期更新各 Dot 独立主观视角摘要（唯一摘要写入口）
func RefreshSubjectiveDigestsInDream(ctx context.Context, dot Dot) error {
    for _, rec := range ownershipStore.ListVerifiedByDot(dot.ID) {
        headHash, headSeq := chatSessionStore.HeadHashAndSeq(rec.SessionID)
        if headHash == rec.DigestContentHash {
            continue // Hash 未变，幂等跳过
        }
        // 注入该 Dot 的角色定位，提炼贴合其职责视角的高密度导航摘要
        digest := ExtractRolePerspectiveDigest(ctx, dot.RoleSummary(), rec.SessionID, rec.DigestWatermarkSeq, headSeq)
        ownershipStore.UpdateDigestAtomic(dot.ID, rec.SessionID, headHash, headSeq, digest)
    }
    return nil
}

// 5. 任务发布 KV 绑定与落盘订阅（禁止纯内存订阅：反向索引直接由磁盘 task_dispatch_kv 派生）
func DispatchWorkersForChatInstruction(dotID DotID, key DispatchKey, specs []WorkerDispatchSpec) (TaskDispatchKV, error) {
    if err := AuthorizeChatSession(dotID, key.ChatSessionID, OpDispatchWorker); err != nil {
        return TaskDispatchKV{}, err
    }
    assignments := make([]WorkerAssignment, 0, len(specs))
    for _, spec := range specs {
        workerSessionID := spawnProjectWorkerSubagent(spec.TargetWorkspaceID, spec.RoleID, spec.TaskPrompt)
        assignments = append(assignments, WorkerAssignment{
            WorkerSessionID:   workerSessionID,
            RoleID:            spec.RoleID,
            TargetWorkspaceID: spec.TargetWorkspaceID,
            Status:            "running",
            DeliveryReadState: "none",
        })
    }
    // 落盘即自动刷新磁盘反向索引 worker_session_id -> (dotID, dispatchID)，Hub 重启可无损折叠恢复
    return dispatchStore.UpsertWorkersForKey(dotID, key, assignments)
}

// 5b. 任务 KV 看板读取与已读确认边界：本 Dot 跨会话全局共享直读，跨 Dot 结构性拒绝并引导发消息询问
func QueryDotTaskBoard(callerDotID DotID, targetDotID DotID, filter TaskFilter, markRead bool) ([]TaskDispatchKV, error) {
    if targetDotID != "" && targetDotID != callerDotID {
        return nil, JurisdictionRefusalWithRemedy(
            "cannot_read_other_dot_tasks",
            "不能直接读取其它 Dot 的任务看板；请在共享群聊中 @"+string(targetDotID)+" 或调用 dot_summon 发起会话向对方询问",
        )
    }
    records, err := dispatchStore.ListByOwnerDot(callerDotID, filter)
    if err == nil && markRead {
        dispatchStore.MarkDeliveredItemsRead(callerDotID, records)
        hub.BroadcastFrontendEvent("dot.board.read_updated", map[string]any{"dot_id": callerDotID})
    }
    return records, err
}

// 5c. 用户中途变卦刹停与 Worker 撞权限墙后的授权续跑
func CancelDispatchedWorkers(ctx context.Context, callerDotID DotID, dispatchID string) error {
    rec := dispatchStore.MustLoadOwned(callerDotID, dispatchID) // 非本管家派发直接拒绝
    for _, w := range rec.ActiveWorkers() {
        _ = hub.InterruptHost(w.WorkerSessionID, "", true)
        _ = worktreeCleaner.DiscardUnmerged(w.TargetWorkspaceID, w.WorktreePath)
    }
    dispatchStore.MarkDispatchCancelledAndRead(callerDotID, dispatchID)
    hub.BroadcastFrontendEvent("dot.board.cancelled", map[string]any{"dot_id": callerDotID, "dispatch_id": dispatchID})
    return nil
}

func ResumeBlockedWorkerWithConsent(ctx context.Context, callerDotID DotID, workerSessionID SessionID, consentMsgID string, upgradedMandate Mandate) error {
    rec := dispatchStore.MustVerifyBlockedOwner(callerDotID, workerSessionID)
    if !chatSessionStore.VerifyHumanMessageExists(rec.Key.ChatSessionID, consentMsgID) {
        return JurisdictionRefusal("missing_human_consent_anchor") // 必须携带真实的人类确认消息锚点才允许提权续跑
    }
    dispatchStore.MarkWorkerResumed(callerDotID, workerSessionID)
    return hub.ResumeWorkerWithMandate(ctx, workerSessionID, upgradedMandate)
}

// 6. Worker 终态/权限受阻双路广播与 Hub 冷启动 T-RESUME 自愈
func OnWorkerSessionTerminal(ctx context.Context, workerSessionID SessionID, finalStatus string, detail string) error {
    // 从持久化反向索引定位所有订阅该 Worker 的看板，置 DeliveryReadState = unread（含 done / failed / blocked_permission）
    boards := dispatchStore.NotifySubscribedBoardsWorkerDone(workerSessionID, finalStatus, detail, ReadStateUnread)
    for _, record := range boards {
        hub.BroadcastFrontendEvent("dot.board.worker_settled", map[string]any{
            "dot_id":       record.OwnerDotID,
            "dispatch_id":  record.DispatchID,
            "worker_id":    workerSessionID,
            "status":       finalStatus,
            "read_state":   "unread",
            "unread_count": record.UnreadCount,
        })
        if finalStatus != "blocked_permission" && !record.IsAllSettledOrAnyFailed() {
            continue // 正常进行中等待同单其余并行 Worker 齐套；若撞权限墙则立即唤醒管家代问用户
        }
        notice := BuildDispatchSettlementOrConsentPrompt(record.Key, record.Workers)
        _ = hub.DeliverOrQueueSystemCallback(ctx, record.Key.ChatSessionID, record.OwnerDotID, notice)
    }
    return nil
}

func RecoverInflightDispatchesOnHubBoot(dataRoot string) error {
    // T-RESUME：Hub 冷启动扫描全部 task_dispatch_kv，重建反向索引并将已无活宿主的 running Worker 置为 interrupted + unread
    return dispatchStore.MarkOrphanedRunningWorkersInterruptedUnread(dataRoot, hub.IsHostAlive)
}

// 7. 删除 Dot 时的群聊所有权自动顺位继承（有存活管家不死群）
func OnDotDeletedReassignChatSessions(dataRoot string, deletedDotID DotID) error {
    for _, sess := range chatSessionStore.ListByOwner(dataRoot, deletedDotID) {
        successor := sess.PickSuccessorDot(deletedDotID) // 优先 CoordinatorDotID，次选最早加入的存活 MemberDot
        if successor == "" {
            chatSessionStore.MarkOrphanReadonly(dataRoot, sess.SessionID)
            continue
        }
        chatSessionStore.TransferOwnerAtomic(dataRoot, sess.SessionID, successor)
        dotAuditStore.AppendOwnerTransferred(dataRoot, sess.SessionID, deletedDotID, successor)
    }
    return nil
}
```

### 1.5 采用的设计模式

| 设计模式 | 应用位置 | 解决的具体问题 |
|---|---|---|
| **Capability Stripping（物理拔手）** | `boot/sessiondapp` Dot 工具白名单 | 从装配根杜绝 Dot 越位读改代码，保证 Dot 轻量纯粹只做会话管家与跨项目派工路由 |
| **Room-Actor 分离 + 主观视图索引** | `store/chatsession` vs `store/dot/ownership` | 聊天消息分片全局存一份防分裂；`DreamDigest` 按各 Dot 角色视角独立存索引，兼顾省存储与检索精准度 |
| **带 TTL 的有界 LRU 热脏缓冲** | `store/dot/ownership_lru.go` | 解决刚聊完尚未触发 Dream 的热会话跨窗口可查问题，同时用 TTL + 容量上限防止久远脏会话撑爆候选池 |
| **三阶白盒漏斗检索** | `backend/tool/dotchat` | `DreamDigest` 定位 → 分片 `grep` → 聊天只读子代理精读，零向量黑盒幻觉且零聊天前缀污染 |
| **双向联动预览卡片（Preview-and-Apply Card）** | `gui/frontend/dist/prompt-optimizer-card.js` | 提示词优化既不盲目覆盖用户原文，又允许在预览卡与原输入框双端微调后一键回填 |

### 1.6 需要改动的文件（分层清单）

| 分层 | 文件路径 | 动作与职责 |
|---|---|---|
| **契约层** | `contract/dto/dot.go` | 扩展 `DotSpec`（`CustomPrompt`、`ProjectMap ProjectRoutingBundle`）、`ChatSessionView`、`DotOwnershipDigestView`、`QuoteRef`、`MentionRef`、`TaskDispatchKVView` |
| **契约层** | `contract/dto/prompt_optimize.go`（新增） | 定义 `PromptOptimizeRequest{TargetKind, Draft, ContextMeta}` 与 `PromptOptimizeResult{Original, Optimized, Rationale}` |
| **契约层** | `contract/hub/dot.go`、`methods.go`、`version.go` | 协议升至 `v30`：`dot.edit` 增加 `update`；新增 `dot.chat.{list,create,invite,summon,leave,delete}`、`dot.dispatch.list`、`prompt.optimize` |
| **契约层** | `contract/protocol/dot.go` | `DotSendEvent` 补齐 `ChatSessionID`、`Quote *dto.QuoteRef`、`Mentions []dto.MentionRef`（同步冻结未来外部 IM 适配器消费契约） |
| **存储机制层** | `store/root/dot_conversation.go`、`store/internal/layout/layout.go` | 新增保留项目前缀 `chat:<chat_session_id>` 映射至 `<dataRoot>/chat_sessions/<chat_session_id>/`；保留旧 `dot:<dot_id>` 兼容只读 |
| **存储领域层** | `store/chatsession/{session.go,grep.go,README.md}`（新增包） | 管理单份 `ChatSession` 元数据（含 `OwnerDotID`、`CoordinatorDotID`、群成员表）与受管辖分片确定性 `Grep` |
| **存储领域层** | `store/dot/{dot.go,ownership.go,ownership_lru.go,dispatch_kv.go,migrate_v2.go,README.md}` | 移除 `DefaultMaxBoundDots=8` 身份上限；持久化多项目路由说明与自定义提示词；实现 `OwnershipHash` + 主观 `DreamDigest` + `LRU+TTL` 热脏池；实现持久化订阅 `task_dispatch_kv`（含 `T-RESUME` 恢复）与旧数据幂等迁移 |
| **工具与内核** | `backend/tool/dotchat/{digest_lookup.go,grep.go,inspect.go,summon.go,dispatch_ctl.go,README.md}`（新增包） | 注册 Dot 专属管家工具：`dot_session_digest_lookup`、`dot_chat_grep`、`dot_chat_inspect`、`dot_summon`、`dot_cancel_dispatch`（级联刹停）、`dot_resume_worker`（带人类确认锚点提权续跑） |
| **工具与内核** | `boot/sessiondapp/{sessiond_dot_tools.go,tools.go,dream_wiring.go}` | 装配 Dot 纯管家工具白名单（剥离代码读写/终端工具）；注入 `WithDotConversation`；打通 `ScopeDot` Dream 同时刷新长期记忆与主观 `DreamDigest` |
| **应用与优化** | `application/promptopt/{service.go,README.md}`（新增包） | 复用 `agents/prompt-optimizer` 准则与 `QuickChat` 实现三场景（`dot_system` / `subagent_role` / `user_composer`）提示词诊断与改写 |
| **入口与构建层** | `infra/dot-sessiond/main.go`（新增薄壳，<=80 行）、`boot/shared/sessiond.go`、`internal/startup/`、`scripts/{build-dev.sh,build-dev-selftest.sh,build-jobs.sh,build-layout.ps1,release.sh,start.sh,version-surface-check.sh}`、`Makefile` | 新增独立进程名产物 `seelex-dot-sessiond`（`--role=dot-session`），同步更新全部 P0 构建/发布产物门禁表，100% 委托 `sessiondapp.RunSessiond` |
| **板与路由** | `boot/hubapp/{hub_dots.go,hub_dot_chats.go,hub_dot_dispatch.go,hub_launch.go}`、`application/hub/server/hostlink.go` | `SessiondLauncher` 按会话类型分流拉起 `seelex-dot-sessiond` vs `seelex-sessiond`；复用 `Wake + DeliverTurn` 并增加休眠群聊 `pending_context.jsonl` 惰性入箱；拦截 `tool calling → hub` 派发请求自动写 `TaskDispatchKV` |
| **IM 防腐契约** | `im/{adapter.go,driver.go}` | 升级 `Incoming/Outgoing` 结构支持 `QuoteRef` 与 `Mentions`（外部新平台本阶段不实装） |
| **GUI 桥与前端** | `gui/{bridge_dots.go,bridge_prompt.go}`、`gui/frontend/dist/{index.html,styles.css,app.js,dot-view.js,dot-chat-shell.js,mode-keymap.js,roles-view.js,prompt-optimizer-card.js}` | 新增 `mode-keymap.js` 与 `dot-chat-shell.js` 切分 Dot IM 界面/快捷键与 WorkerAgent 工程界面/快捷键；落地可编辑对比预览卡片联动回填；删除 `#command-button` 与 `#runtime-button` |

---

## 2. 调研依据与架构

### 2.1 外部公共 IM 外联方案列举与技术备忘（本阶段仅固化方案与协议口，暂不实装接入）

按用户裁决，当前阶段聚焦内部 Dots 会话与工作台能力闭环，暂不接入微信、飞书、钉钉等外部公共 IM 程序。以下调研结论作为后续外联阶段的权威选型清单保留，`im/adapter.go` 的 `Incoming/Outgoing` 已据此预留 `QuoteRef`（引用）与 `Mentions`（`@`）字段：

| 目标平台 | 合规接入路径（优先官方 API，拒绝客户端破解） | 推荐 GitHub 开源项目 / SDK | 未来接入时的关键协议要点 |
|---|---|---|---|
| **飞书（Feishu）** | 企业自建 Bot **WebSocket 长连接模式**（免公网 IP、免域名） | 官方：`github.com/larksuite/oapi-sdk-go/v3`（`larkws` + `service/im/v1`） | 事件回调须 **3s 内秒回 ACK**（驱动内存入队异步转 `turn.on`）；原生支持 `im.Message.Reply` 引用回复与 `<at user_id="ou_xxx">` |
| **钉钉（DingTalk）** | 开放平台机器人 **Stream 模式**（WebSocket 长连接，免公网穿透） | 官方：`github.com/open-dingtalk/dingtalk-stream-sdk-go` | 凭 `ClientID + ClientSecret` 直连，SDK 自带重连；入站解析 `atUsers` 触发群聊唤醒，出站映射 `atUserIds` 与引用格式 |
| **企业微信（WeCom）** | 官方 **智能机器人 WebSocket 长连接**（`wss://openws.work.weixin.qq.com`，外部群可直接加个人微信好友） | 开源：`github.com/seastart/wecom-aibot-go` / `github.com/go-sphere/wecom-aibot-go-sdk` | 凭 `BotID + Secret` 建连（免回调 AES 加解密），通过 `aibot_msg_callback` / `aibot_respond_msg` 收发流式与 `@` 消息 |
| **个人微信（WeChat）** | 官方无免企业认证公开 API；采用**进程外标准协议网关桥接**（严禁在 Seelex 内置客户端破解/DLL Hook） | ① 进程外 **OneBot v11 WebSocket** 开源网关；<br>② 可选独立桥接 `github.com/eatmoreapple/openwechat`（桌面 Web 扫码热登录） | 通过独立桥进程隔离腾讯 Web 协议新号限制与风控；驱动层只消费标准 WebSocket 事件帧与二维码状态 |

### 2.2 Dots 演进前后架构对比与目标进程拓扑

#### 2.2.1 改造前（v26/v29 现状）vs 改造后（v30 目标态）架构变化图

```mermaid
flowchart TB
    subgraph BEFORE["改造前（v26 / v29 现状：一 Dot 一单桶会话 + 进程/工具混装）"]
        direction TB
        B_IN["GUI / 单一 Telegram 渠道<br/>(1 Dot 仅能绑 1 个 chat_id)"]
        B_HUB["seelex-hub"]
        B_PROC["seelex-sessiond (与工程会话同名)<br/>固定单会话 s-&lt;dot_id&gt;<br/>混挂全套代码读写 + bash 工具"]
        B_STORE["dots/&lt;dot_id&gt;/dots_message/<br/>所有聊天对象混写同一桶(雷霆上下文)<br/>WithDotConversation 未接线 / Dream 拦截"]
        B_SUB["子进程 seelex-sessiond (--role=subsession)<br/>由父会话本地直接拉起(绑死父 JobObject)<br/>dots_pointer.Register 生产零调用"]

        B_IN --> B_HUB --> B_PROC
        B_PROC --> B_STORE
        B_PROC -->|"父子强绑定(父退子亡)"| B_SUB
    end

    subgraph AFTER["改造后（v30 目标态：会话中心单份账本 + 纯管家双进程分流 + Hub 闭环派工）"]
        direction TB
        A_IN["GUI 多窗口 & 多 Dot 群聊 / 预留多平台协议口<br/>(支持引用 QuoteRef + 显式 @ Mentions)"]
        A_HUB["seelex-hub（控制板仲裁中枢）<br/>1. 复用 Wake + DeliverTurn (休眠群未 @ 写 pending_context 免唤醒)<br/>2. 拦截派活写 TaskDispatchKV (K=指令消息 → V=复数 Workers)<br/>3. 监听 Worker 终态异步回传结案通知"]
        A_DOT["seelex-dot-sessiond (独立进程名 --role=dot-session)<br/>一 ChatSession 一进程 | 物理剥离代码与 bash 工具<br/>同室多 Dot 按 @ 切换人设与角色视角重映射"]
        A_CHAT["chat_sessions/&lt;chat_session_id&gt;/<br/>全局单份共享分片 + 各 Dot 主观 DreamDigest(含 LRU+TTL 脏池)"]
        A_WK["seelex-sessiond (独立进程名 Worker 执行体)<br/>归 Hub 独立租约托管(脱离聊天进程树)<br/>挂载目标项目 WorkspaceID 代码工具 + worktree"]

        A_IN --> A_HUB
        A_HUB -->|"Wake / DeliverTurn"| A_DOT
        A_DOT -->|"epoch 单写"| A_CHAT
        A_DOT -->|"hubclient(Kind=dot-steward)<br/>tool calling → Hub"| A_HUB
        A_HUB -->|"按项目路由拉起 1..N 个 Worker"| A_WK
        A_WK -.->|"终态事件触发 K 结案回传"| A_HUB
    end
```

#### 2.2.2 目标态包级与跨进程调用拓扑图

```mermaid
flowchart TB
    subgraph FE["User / Gateway / Frontend 驱动域（可随时生灭）"]
        GUI["seelex-gui / seelex-tui<br/>Dots 群聊与窗口工作台 / 提示词对比预览卡"]
        IM["seelex-im（Gateway）<br/>adapter.go 冻结 QuoteRef+Mentions 防腐契约"]
    end

    subgraph HUB["seelex-hub（单实例控制板：路由 / 租约仲裁 / Wake / 结案回调）"]
        HTURN["handleTurnOn + Wake（既有复用）<br/>在线直投 DeliverTurn | 离线拉起宿主等 register 后投递"]
        HINBOX["Dormant 群聊旁路缓冲<br/>未 @ 且宿主未起时写 pending_context.jsonl 免唤醒"]
        HDISP["跨会话路由与派发结案中枢<br/>校验管辖权 → 写 TaskDispatchKV → 唤醒目标会话 → 监听终态回传"]
    end

    subgraph DOTPROC["seelex-dot-sessiond（独立应用名进程：--role=dot-session，常驻/idle-suspend）"]
        SD["Dot 纯聊天管家运行时（一 ChatSession 一进程）<br/>物理剥离代码工具 | 首步归并 pending_context | 多 Dot 历史视角重映射"]
        TDOT["管家工具面（经独立 hubclient Kind=dot-steward 上行）<br/>dot_dispatch_workers | dot_summon | dot_session_digest_lookup | dot_chat_grep | im_send"]
    end

    subgraph WKPROC["seelex-sessiond（独立应用名进程：--role=session|subsession，Worker 执行面）"]
        WK["WorkerAgent 工程运行时<br/>挂载目标 WorkspaceID 代码读写/bash 工具 + 独立 git worktree"]
    end

    subgraph STORE["持久化限界上下文（遵守 AGENTS.md §10）"]
        SDOT["store/dot<br/>Dot 身份 + 多项目路由地图 + 主观 OwnershipDigest(含LRU+TTL脏池) + TaskDispatchKV"]
        SCHAT["store/chatsession + 会话引擎(chat:&lt;id&gt;)<br/>单份共享消息分片（由 seelex-dot-sessiond 持 epoch 单写者租约）"]
        SWK["sessions-json/<br/>Worker 任务会话分片（由 seelex-sessiond 持租约单写）"]
        SMEM["store/memory & store/dream<br/>dots/&lt;dot_id&gt;/{dots_memory,dream}"]
    end

    GUI -->|"turn.on / dot.*"| HTURN
    IM -->|"turn.on"| HTURN
    HTURN -->|"已在线: DeliverTurn<br/>未在线: Launch seelex-dot-sessiond"| SD
    HTURN -.->|"群聊未 @ 且离线"| HINBOX
    HINBOX -.->|"下次 Wake 时首步合并"| SD
    SD --> TDOT
    TDOT -->|"hubclient RPC"| HDISP
    HDISP -->|"Launch / Deliver"| WK
    WK -.->|"turn.completed / failed"| HDISP
    HDISP -->|"dot_summon 或 Worker 结案唤醒"| HTURN
    HDISP --> SDOT
    SD --> SCHAT
    SD --> SMEM
    WK --> SWK
```

### 2.3 核心时序图：群聊静默记账、显式 `@` 唤醒、跨会话检索与多项目复数 Worker 派发

```mermaid
sequenceDiagram
    participant Alice as "用户 Alice"
    participant GUI as "Seelex GUI (Dots 群聊窗口)"
    participant Hub as "Hub (群聊仲裁与派工路由)"
    participant ChatStore as "store/chatsession (唯一共享分片)"
    participant DotPM as "Dot-总管 (纯聊天管家，无代码工具)"
    participant OwnIdx as "store/dot (主观DreamDigest + LRU脏池)"
    participant Workers as "WorkerAgents [后端Worker@项目A, 前端Worker@项目B]"
    participant KV as "store/dot (TaskDispatchKV)"

    Alice->>GUI: "大家先把登录页超时改成 30 分钟"（未 @ 任何 Dot，msg_id=m201）
    GUI->>Hub: 提交群消息 m201
    Hub->>ChatStore: 追加 m201 至共享分片（计入上下文）
    Hub-->>GUI: ResolveWakeDots = []（未 @ 不私自揽活，全员静默）

    Alice->>GUI: "@Dot-总管 结合昨天私聊说的鉴权方案，安排人把上面那条改了"（msg_id=m202, reply_to=m201）
    GUI->>Hub: 提交群消息 m202（mentions=[Dot-总管]）
    Hub->>ChatStore: 追加 m202 至共享分片
    Hub->>DotPM: 仅唤醒 Dot-总管（载入本群分片[含 m201,m202] + 多项目路由说明，不注入其它会话摘要）

    Note over DotPM,OwnIdx: 跨会话三阶查询（主观摘要 + LRU/TTL 脏池 → 精细 Grep → 聊天子代理总结）
    DotPM->>OwnIdx: 1. dot_session_digest_lookup("鉴权方案")
    OwnIdx-->>DotPM: 命中主观摘要 + 热脏池候选: cs_dm_alice
    DotPM->>ChatStore: 2. dot_chat_grep(cs_dm_alice, "鉴权|token|超时")
    ChatStore-->>DotPM: 返回原话片段与 QuoteRef{cs_dm_alice, msg_id=m088}

    Note over DotPM,KV: Dot 不看代码，按多项目路由说明派发复数 WorkerAgents
    DotPM->>Hub: 派发任务(K={cs_group, m202}, Specs=[backend@项目A, frontend@项目B])
    Hub->>KV: 写入 TaskDispatchKV: K(m202) -> V=[worker_s1(项目A), worker_s2(项目B)]
    Hub->>Workers: Worker 各自进入项目 A / 项目 B 的 worktree 读代码、改代码、跑单测

    DotPM->>GUI: 回复群消息(reply_to=m202, mentions=[@Alice], quote=m088, text="已引用私聊鉴权结论，分别派给项目A后端与项目B前端 2 个 Worker 执行")
```

### 2.4 磁盘物理存储布局（v30 目标态）

```text
<数据根 .seelex>/
├─ chat_sessions/                        # 会话中心：所有单聊/群聊/Dot传唤会话的唯一物理事实源
│  ├─ _index/
│  │  ├─ sessions.jsonl                  # 会话创建/归档/领导Dot设置追加账本
│  │  └─ sessions.json                   # 原子折叠表：session_id -> {owner_dot, coordinator_dot, members}
│  └─ <chat_session_id>/                 # 100% 复用既有 store 会话引擎（layout seam: chat:<id>）
│     ├─ metadata/{guide,message,event,compaction,...}.json
│     └─ big_tool_result/
├─ dots/                                 # Dot 身份、个人主观所有权摘要索引、私有记忆与任务 KV 账本
│  ├─ _audit/dot-events.jsonl
│  └─ <dot_id>/
│     ├─ dot.json                        # 身份 + CustomSystemPrompt + ProjectMap(多项目路由说明，不看代码)
│     ├─ session_ownership.jsonl         # 个人所有权与主观摘要账本：{session_id, ownership_hash, role, digest_hash, subjective_dream_digest, last_touched_at}
│     ├─ session_ownership.json          # 原子折叠表（含 LRU+TTL 热脏判定元数据；仅供跨会话工具读，禁入聊天前缀）
│     ├─ task_dispatch_kv.jsonl          # 任务 KV 追加账本：K(关键聊天指令锚点) -> V([]WorkerAssignment)
│     ├─ task_dispatch_kv.json           # 原子折叠索引（按 K 正查复数 []Workers，按 worker_session 反查 K）
│     ├─ dots_memory/                    # 该 Dot 独占长期记忆（memory.jsonl + MEMORY.md）
│     ├─ dream/                          # 该 Dot 独占巩固状态（同步更新长期记忆 + 刷新个人主观 dream_digest）
│     └─ dots_message/                   # [v29 兼容只读] 首次启动幂等迁入 chat_sessions/ 后冻结
└─ sessions-json/                        # 真正看代码/改代码的 Worker 任务会话与普通工程会话（不变）
```

### 2.5 GUI 双形态切分规格：Dot 聊天页面（IM 形态）vs WorkerAgent 页面（IDE 工程形态）

当前前端（`gui/frontend/dist/app.js`）仅用 `dataset.workspaceMode` 切换了左栏列表，主区顶栏、右栏（资源管理器/终端）、输入框（`@文件` 补全、沙箱四档、「允许操作电脑」）以及全局 `document.addEventListener("keydown")`（如 `Ctrl+\`` 弹终端）全部混用未切分。v30 按下表在前端做硬隔离：

#### 2.5.1 界面布局与交互语义切分表

| 界面区域 | Dot 聊天页面（`workspaceMode = "dots"`，纯 IM 协作与运维形态） | WorkerAgent / 工程页面（`workspaceMode = "agent"`，代码 IDE 形态） |
|---|---|---|
| **顶栏与主区头栏** | **IM 会话头栏**：显示当前私聊/群聊标题、驻群 Dots 几何头像组、领导 Dot 徽标、「邀请/传唤 Dot」按钮；**隐藏**顶栏「终端（`#terminal-button`）」、代码变更胶囊与主区「轨迹（Trajectory）」页签 | **工程工作台头栏**：保留 `对话 \| 轨迹` 页签切换、顶栏终端按钮、代码变更概览胶囊；若由 Dot 任务 KV 看板跳入，顶部额外渲染 **`← 返回原聊天窗口（指令 K）` 面包屑条** |
| **左栏（Left Panel）** | 上半区：**Dot 身份卡片栏**（新建/切换/编辑多项目路由说明与自定义提示词）；下半区：**会话窗口列表**（私聊 / 多 Dot 群聊 / 传唤会话，带未读提示与最新消息预览） | 按项目工作区分组的工程任务会话与 Worker 会话列表、定时任务、子代理 Role 与 Plugin 管理页 |
| **消息流气泡** | **IM 多主体气泡**：区分人类成员与不同驻群 Dot 头像/名字，一等渲染 **「引用回复块（点击定位原消息）」** 与高亮 **`@成员 / @Dot` chip**，消息悬浮条提供「引用回复」动作 | **工程回合流**：渲染推理折叠块、代码工具调用卡、Diff 块、终端输出与文件引用 chip |
| **输入框（Composer）** | 1. 上沿挂载 **「正在引用回复：`发送者: 摘要` ×」横条**；<br>2. 输入 `@` 触发 **本会话群成员 / 驻群 Dot / 公共名录点名补全**（生成 `MentionRef`，**严禁弹代码文件路径**）；<br>3. `+` 号仅用于添加聊天图片/跨会话引用；<br>4. 底栏仅留 **`+` 号 + 提示词优化按钮 + 发送/停止**（**隐藏**代码沙箱四档与「允许操作电脑」勾选框，因为 Dot 物理无代码/桌面权限） | 1. 上沿挂载 `@文件` 工作区相对路径引用 chip 条与图片缩略图条；<br>2. 输入 `@` 触发 **工作区代码文件路径补全（`FILE_REF_TRIGGER`）**；<br>3. `+` 号打开工作区文件选择器；<br>4. 底栏展示 **`+` 号 + 权限四档（确认/自主/计划/完全）+ 允许操作电脑 + 思考强度 + 提示词优化按钮 + 发送/停止**（已删 `#command-button` 与 `#runtime-button`） |
| **右栏（Right Dock）** | **彻底隐藏「资源管理器（Git 变更/代码树/提交记录）」与「终端」**；专属渲染三页：<br>1. **`会话成员与职责`**（群成员、领导 Dot、`DotRoster` 公开职责边界）；<br>2. **`本 Dot 任务 KV 看板`**（跨窗口共享的 `K → []Workers`，点击任一 Worker 自动切到 `agent` 工程页面查看其代码与终端）；<br>3. **`专属记忆与 Dream`**（`dots_memory` 条目、主观摘要水位、手动触发/回滚 Dream） | 渲染完整工程四页：<br>`状态与用量` \| `工作台（Todo / 子代理 / 后台作业）` \| `资源管理器（变更 / 文件树 / 提交记录）` \| `集成终端（xterm）` |

#### 2.5.2 快捷键路由切分表（由 `mode-keymap.js` 唯一分发，严禁跨态串扰）

| 快捷键 | Dot 聊天页面（`mode = "dots"`）行为 | WorkerAgent 工程页面（`mode = "agent"`）行为 |
|---|---|---|
| **`Ctrl + \`` / `Ctrl + Shift + \``** | **拦截禁用（No-op）**：绝不拉起或新建工程终端 | 展开/收起右栏集成终端 / 新建终端实例 |
| **`Ctrl + S`** | 若当前打开 Dot 设定/多项目说明抽屉则保存设定，否则拦截免误触 | 保存右侧文件预览编辑器中的代码修改 |
| **`Ctrl + K`** | 打开 **IM 快速跳转框**（搜聊天窗口、搜群、搜 Dot 发起传唤） | 打开 **工程命令面板**（搜斜杠命令、切换项目/会话） |
| **`@`（输入框内）** | 唤起 **群内成员 / Dot 点名列表**（`MentionRef`） | 唤起 **代码工作区文件路径补全**（`FileReference`） |
| **`Alt + ↑ / ↓`（或 `Ctrl + 1..9`）** | 在当前 Dot 的多个聊天窗口（私聊/群聊）间快速上下切换 | 在当前项目的多个工程/Worker 会话间切换 |
| **`Ctrl + Shift + R`（或气泡点按 `R`）** | 引用当前高亮/最近一条聊天消息，挂载到输入框顶部引用回复条 | 无（工程页不设 IM 引用回复条） |
| **`Ctrl + Shift + P`（或优化图标）** | 弹出当前输入框/Dot 提示词的**可编辑对比预览优化卡** | 弹出当前工程指令/Role 提示词的**可编辑对比预览优化卡** |
| **`Esc`** | 按优先级依次关闭：`@点名弹层` → `提示词预览卡` → **取消输入框顶部「正在引用回复」条** | 按优先级依次关闭：`@文件补全` → `命令面板` → `提示词预览卡` → `文件预览未保存提示` |
| **`Ctrl + Shift + M`** | 在 **Dot 聊天形态** 与 **WorkerAgent 工程形态** 之间显式切换（回到各自上次停留会话） | 同左（双向对称切换） |

---

## 3. 现状与缺陷

### 3.1 现状结构审视

当前代码停留在「1 个 Dot = 1 条绑死在 `dots/<id>/dots_message/` 的全功能会话」：
- 身份与工作区：[store/dot/dot.go](../../store/dot/dot.go) 第 73–92 行，`Dot` 只有单 `ChannelRef`、单 `ProjectID`、无自定义提示词与多项目路由地图；且 Dot 会话默认挂载了全套文件读写与工程工具，未与 Worker 做物理拔手隔离。
- 会话与群聊：[application/hub/server/dot_rpc.go](../../application/hub/server/dot_rpc.go) 第 180–186 行，硬编码单会话 `s-<dot_id>`，不支持多对象窗口隔离、多 Dot 共享单份群聊分片、未 `@` 静默记账或跨 Dot 传唤。
- 检索与派活账本：无 `session_ownership` 主观摘要与 `LRU+TTL` 热脏检索链；`hub_dot_sessions.go:70` 的指针 `Register` 生产零调用且不支持 `K(关键消息) → V(复数 Workers)`。

### 3.2 编号缺陷表（先红后绿）

| 编号 | 现象描述 | 根因定位（`文件:行`） | 证明缺陷的红测名称 |
|---|---|---|---|
| **D1** | Dot 会话内调用 `memory_write` 报越权或误写项目目录，独占记忆在生产环境失效 | `backend/tool/memory/scope_dot.go:24` 的 `WithDotConversation` 在 `boot/sessiondapp` 零调用 | `TestDotTurnInjectsDotMemoryScopeEndToEnd` |
| **D2** | 对 Dot 执行 `/dream` 或离线巩固被直接报错拦截，无法巩固记忆与更新会话主观摘要 | `boot/sessiondapp/dream_wiring.go:231-233` 显式拒绝 `ScopeDot` | `TestDreamRefreshesDotMemoryAndSubjectiveOwnershipDigest` |
| **D3** | 一个 Dot 无法持有多个独立聊天对象的会话窗口，所有对话混进单一 `s-<dot_id>` | `store/dot/dot.go:78` + `dot_rpc.go:182` 单会话绑定 | `TestSingleDotMaintainsIsolatedSessionsPerChatTarget` |
| **D4** | 多 Dot 群聊/传唤无单份共享会话载体，缺少“未 `@` 静默不揽活、同时多 `@` 按公共职责名录协商定界或直接开工、客场禁删”机制 | `contract/hub/dot.go:148-169` 无群聊/传唤、公开职责名录与多 `@` 串行协同逻辑 | `TestMultiDotGroupSilentMultiMentionNegotiateAndOwnerJurisdiction` |
| **D5** | 消息收发不支持绑定被回复原消息引用（`QuoteRef`）与对特定成员显式 `@`（`Mentions`） | `contract/hub/hostevents.go:236` 与 `sessiond_dot_tools.go:29-37` 缺引用与 `@` 结构 | `TestDotReplyCarriesQuoteRefAndExplicitMentions` |
| **D6** | 跨会话回忆缺少「个人主观 `DreamDigest` + `LRU+TTL` 热脏池 → 精细 `grep` → 聊天子代理总结」工具链，或误把摘要塞进聊天前缀 | 无 `session_ownership` 索引、`LRU+TTL` 筛选器与 `backend/tool/dotchat` | `TestCrossChatSubjectiveDigestLRUGrepSubagentZeroPromptLeak` |
| **D7** | 派发复数 Worker 后账本为空，未实现「同 Dot 跨窗口共享直读 `K → []Workers`、跨 Dot 物理隔离须询问」边界 | `boot/hubapp/hub_dot_sessions.go:70` 生产零调用；无 `dot_task_board` 自身跨窗口直读与跨 Dot 拒绝判据 | `TestTaskDispatchKVSharedAcrossOwnSessionsAndIsolatedAcrossDots` |
| **D8** | Dot 会话与 Worker 会话混用同一进程名 `seelex-sessiond` 且未剥离代码读写工具，跨会话调度未统一收敛经 Hub 路由 | 缺 `infra/dot-sessiond` 薄入口与 `--role=dot-session` 纯管家装配分支 | `TestDotSessiondProcessIsolationAndCodeToolStripping` |
| **D9** | 创建 Dot 无法配置多项目路由合并说明，Dot 不知道有哪些项目及各自职责边界 | `contract/dto/dot.go:70-75` `DotSpec` 无 `ProjectMap` | `TestDotCreatePersistsMultiProjectRoutingSummary` |
| **D10** | 创建/运维 Dot 不支持自定义系统提示词与 `update` 编辑操作 | `boot/hubapp/hub_launch.go:240-273` 只读 `plugin.md`；`dot.go:26-33` 缺 `update` | `TestDotCustomPromptPersistsAndUpdatesCleanly` |
| **D11** | Dot 提示词、Role 运维页与主输入框缺少「弹出可编辑对比预览卡片并双向联动回填」的提示词优化能力 | `agents/prompt-optimizer/agent.md` 未服务化；前端无对比预览回填卡片组件 | `TestPromptOptimizerPreviewCardEditsAndSyncsAllThreeTargets` |
| **D12** | GUI 输入框左下角残留冗余的「命令面板」与「运行状态」两个图标按钮 | `gui/frontend/dist/index.html:284-285` 仍渲染 `#command-button` 与 `#runtime-button` | `TestComposerToolbarRemovesCommandAndRuntimeButtons` |
| **D13** | GUI 在 Dot 聊天页面与 WorkerAgent 工程页面混用同一套工程界面（终端/代码树/沙箱条/`@文件`）与全局快捷键（`Ctrl+\`` 等），未做双形态切分 | `gui/frontend/dist/app.js:270-304,6434,8042` 仅切换左栏，未按 `workspaceMode` 隔离壳层、输入触发器与快捷键路由 | `TestGUIWorkspaceModeSplitsLayoutComposerAndKeybindings` |
| **D14** | 旧 `DefaultMaxBoundDots=8` 错误限制 Dot 身份数、删除 `OwnerDot` 令存活多 Dot 群聊变死群、且缺在途 Worker 级联刹停/权限代问续跑/`T-RESUME` 看板恢复 | `store/dot/dot.go:53`、`dot_rpc.go:138` 及缺 `dispatch_ctl` 与启动恢复钩子 | `TestDotLifecycleNoIdentityCapOwnerTransferCancelAndConsentResume` |

### 3.3 缺陷与验证层级对应关系

- **存储与管辖权层（`store/chatsession`、`store/dot`）**：覆盖 D3、D4（存储与 Hash 确权）、D6（主观摘要与 LRU+TTL 脏池）、D7（KV 账本）、D9、D10。
- **宿主与工具层（`boot/sessiondapp`、`backend/tool/dotchat`、`application/promptopt`）**：覆盖 D1、D2、D5、D6（三阶工具链与零前缀注入）、D8（物理拔除代码工具）、D11（后端改写服务）。
- **控制板路由层（`boot/hubapp`、`application/hub/server`）**：覆盖 D4（未 `@` 静默记上下文与 `@` 唤醒仲裁）、D7（派发钩子自动登记）。
- **GUI 前端层（`gui/frontend/dist`）**：覆盖 D11（可编辑对比预览卡片联动回填）、D12（底栏删除守卫）、D13（Dot 聊天页与 WorkerAgent 工程页界面及快捷键彻底切分）。

---

## 4. 里程碑与测试

### 4.1 里程碑（每步设硬验收门，未过门禁不得进入下一步）

| 里程碑 | 交付范围 | 验收门（Gate） |
|---|---|---|
| **M0 契约 v30 + `seelex-dot-sessiond` 拔手隔离 + 记忆/Dream 修复 + 输入框净化** | 1. 落地 `contract/dto` 与 `contract/hub` v30 契约；<br>2. 新增薄入口 `infra/dot-sessiond` 产 `seelex-dot-sessiond`（`--role=dot-session`），剥离代码读写/终端工具，复用 `Wake + DeliverTurn`（D8）；<br>3. 注入 `WithDotConversation`（D1），打通 `ScopeDot` Dream（D2）；<br>4. 删除 `#composer-template` 中 `#command-button` 与 `#runtime-button`（D12）。 | D1、D2、D8、D12 红测转绿；产物 `seelex-dot-sessiond` 与 `seelex-sessiond` 编译及布局守卫全绿；`node --test gui/frontend/dist/*.test.mjs` 全绿。 |
| **M1 会话中心存储 `store/chatsession` + 主观所有权摘要（含 LRU+TTL）** | 1. 新增 `chat:<id>` layout seam 与 `store/chatsession` 单份共享会话；<br>2. `store/dot` 实现 `OwnershipHash`、个人主观 `DreamDigest`、`LRU+TTL` 热脏候选池、多项目路由说明（D9）、自定义提示词与 `dot.edit update`（D10）；<br>3. 旧 `dots_message/` 幂等无损迁移。 | D3、D9、D10 红测转绿；`store` 根包公开方法数 ratchet 零增长；`LRU+TTL` 边界淘汰单测全绿。 |
| **M2 多 Dot 群聊（未 `@` 不揽活）、Dot 传唤、引用/`@` 与三阶跨聊天检索** | 1. Hub 实现群聊未 `@` 静默记入上下文、显式 `@` / 领导 Dot 唤醒仲裁与 `dot_summon`（D4）；<br>2. 消息模型与 `im_send` 贯通 `QuoteRef` 引用与 `Mentions` `@`（D5）；<br>3. 落地 `dot_session_digest_lookup` → `dot_chat_grep` → `dot_chat_inspect` 三阶检索（D6）。 | D4、D5、D6 红测转绿；LLM 请求体抓包断言 `DreamDigest` 零上下文污染。 |
| **M3 任务发布 KV 账本（`K → []Workers`）、级联刹停、权限代问续跑与 `T-RESUME` 自愈** | 1. `store/dot/dispatch_kv.go` 落盘订阅账本、双向折叠索引与 Hub 启动 `T-RESUME` 恢复；<br>2. 落地双路完工广播（`unread → read`）、`dot_cancel_dispatch` 级联刹停回收 `worktree`、以及 `blocked_permission` 管家人话代问提权续跑（D7、D14）。 | D7、D14 红测与 `S13/S14/S21–S25` 全部转绿；100 并发派发与崩溃重启恢复零丢通知。 |
| **M4 双形态 GUI/快捷键切分 + 可编辑对比预览提示词优化卡收口** | 1. 落地 `mode-keymap.js` 与 `dot-chat-shell.js`，彻底切分 Dot IM 界面/快捷键与 WorkerAgent 工程界面/快捷键（含 `K→Worker` 跨态跳转与返回面包屑，D13）；<br>2. `application/promptopt` 接线 `prompt-optimizer-card.js` 弹出式可编辑对比预览卡，接入 **Dot 提示词、Role 运维页、Composer 输入框** 三处（D11）。 | D11、D13 红测与 `S17/S19/S20` 验收全绿；前端单测与全仓 `go test ./... -count=1` 全部通过。 |

### 4.2 新增测试设置与全量讨论边界验收矩阵（编码阶段硬性门禁）

本节汇总本次架构演进讨论确立的**全部 25 个核心与边界场景（`S01–S25`）**。编码实施阶段必须将每一条落地为自动化测试，**缺任一条或任一条未通过不得宣称对应里程碑完成**：

| 用例编号 | 所属里程碑 | 边界场景描述 | 核心输入与触发动作 | 强制验收断言（Expected） |
|---|---|---|---|---|
| **S01** | M1 | **单 Dot 多窗口按需载入（防雷霆上下文）** | 同一 `Dot-A` 持有私聊窗口 1、群聊窗口 2、传唤窗口 3，仅向窗口 1 发消息 | 仅载入窗口 1 分片；发往 LLM 的请求中零窗口 2/3 消息 |
| **S02** | M2 | **一室多 Dot 共享单份分片与角色视角重映射** | `Dot-A` 与 `Dot-B` 在同一群聊交替发言并含内部工具调用 | 磁盘仅一份 `chat_sessions/<id>/`；唤醒 `Dot-A` 时仅自身历史为 `assistant`，`Dot-B` 发言折叠工具调用后映射为 `user` `[发言人: Dot-B]` |
| **S03** | M1/M2 | **会话所有权 Hash 确权与客场禁删** | `OwnerDot`、`MemberDot` 与群外 `OutsiderDot` 分别尝试读/删会话 | `Owner` 可删；`Member` 可读/发但删除返 `guest_cannot_delete`；`Outsider` 读/grep 返 `not_in_jurisdiction` |
| **S04** | M2 | **群聊未 `@` 静默记账（严禁私自揽活）与休眠免唤醒** | 群处于在线/休眠两态下人类连发 3 条未 `@` 消息，随后第 4 条 `@Dot-A` | 前 3 条零 LLM 调用、休眠态写 `pending_context.jsonl` 不起进程；第 4 条唤醒 `Dot-A` 首步归并前 3 条并完整理解前文 |
| **S05** | M2 | **同时 `@多管家 Dot`（业务域范围已明确 → 直接串行认领并调遣多工种 Worker）** | 用户发 `"@Dot-交易域 把结算前后端一起改了，@Dot-平台域 把网关鉴权升级了"` | 按 `@` 序串行唤醒 `Dot-交易域` → `Dot-平台域`；各自作为管家直接向管辖项目调遣多工种（后端+前端/测试）Workers 开工，零多余互问 |
| **S06** | M2 | **同时 `@多管家 Dot`（管辖项目交界模糊 → 先互 `@` 讨论定界再各自派工）** | 用户发 `"@Dot-交易域 @Dot-平台域 把全链路导出慢的问题搞定"`（未划清项目归属） | 第 1 棒对照公开 `DotRoster` 管辖项目地图提出职责切分并 `@` 对方，商量定清项目边界后再各自调遣手下 Workers（不重复派同一活），超 `MaxA2ATurns` 停火 `@用户` |
| **S07** | M2 | **领导/协调 Dot 派活与普通成员不越位** | 群配置 `CoordinatorDotID`，用户 `@领导Dot` 下达综合性目标 | 领导 Dot 依据 `DotRoster` 拆解并 `@成员Dot` 派活；未被 `@` 的其余驻群 Dot 全程保持静默 |
| **S08** | M2 | **Dot 传唤另一 Dot（`dot_summon`）跨会话协作** | `Dot-A` 在处理任务时调用 `dot_summon` 传唤 `Dot-B` 咨询接口契约 | 经 Hub 创建/唤醒共享 `dot_a2a` 会话，`Dot-B` 应答后结果回流给 `Dot-A` |
| **S09** | M2 | **回复引用 `QuoteRef` 与显式 `@` `Mentions` 闭环** | Dot 回复某条历史指令并专门对群内某成员说话 | 消息结构完整保留 `ReplyTo(QuoteRef)`（含跨窗口引用）与 `Mentions`，GUI 与 `im/` 防腐契约无损透传 |
| **S10** | M0/M1 | **个人主观 `DreamDigest` 独立巩固与零上下文污染** | 同一群聊结束后分别触发 `Dot-交易域` 与 `Dot-平台域` 的 `ScopeDot` Dream | 两者在各自 `session_ownership` 中产出贴合各自管辖域视角的不同摘要；后续正常聊天 LLM 请求体中零 `DreamDigest` 字节泄露 |
| **S11** | M1 | **未跑 Dream 的热脏会话 `LRU + TTL` 边界淘汰** | 构造 15 条 `HeadHash != DigestHash` 会话（含超 `DirtyTTL` 项与超出 `MaxDirtyLRU` 项） | 跨窗口检索仅纳入未超期且最近活跃的 Top-K 热脏会话；Dream 刷新 `DigestHash` 后立即移出脏池 |
| **S12** | M2 | **跨聊天三阶白盒检索漏斗（摘要 → 精细 `grep` → 聊天总结子代理）** | 在窗口 1 询问窗口 2 聊过的约定（分别测试精确词命中与口语同义词未命中） | 精确词经主观摘要定位 + `grep` 直接返回；口语词未命中 `grep` 时自动派生只读子代理精读候选窗口并返回结论与 `QuoteRef` |
| **S13** | M3 | **任务发布 `K → []Workers` 订阅、双路完工广播与 `unread → read` 状态流转** | 一条用户指令消息 `K` 由管家 Dot 调遣 `[backend-worker@项目A, frontend-worker@项目B]` 并完成执行 | 派发时看板自动订阅两个 Worker；Worker 完工时**同时广播前端并把订阅看板状态置为 `unread`**；管家消费汇报（或看板确认查阅）后状态原子转为 `read` 并同步前端 |
| **S14** | M3 | **任务看板「知己直读、知人必问」边界** | `Dot-A` 在窗口 1 派活后切到窗口 2 查自身看板；同群 `Dot-B` 尝试直读 `Dot-A` 看板 | `Dot-A` 在窗口 2 完整读出自身全部进行中任务；`Dot-B` 直读必得 `cannot_read_other_dot_tasks` 并提示通过 `@Dot-A` 或 `dot_summon` 询问 |
| **S15** | M0/M3 | **双进程应用名隔离与 Dot 物理拔手（不看代码）** | 启动 Dot 聊天会话并派发 Worker 任务会话，检查系统进程名与注册工具表 | 聊天进程名为 `seelex-dot-sessiond` 且 100% 不含 `read_file/write_file/edit_file/bash`；Worker 进程名为 `seelex-sessiond` 且正常挂载目标项目工具与 `worktree` |
| **S16** | M1 | **创建/更新 Dot：多项目路由合并说明 + 自定义提示词** | 创建挂载 3 个项目的 Dot 并写入合并路由说明与自定义提示词，随后执行 `dot.edit update` | `dot.json` 原子持久化成功，唤醒后系统提示词准确合成身份包 + 自定义提示词 + 多项目路由地图 |
| **S17** | M4 | **三处提示词优化：弹出可编辑对比预览卡双向联动回填** | 在 Dot 提示词、Subagent Role 运维页、主聊天 Composer 分别触发提示词优化 | 弹出对比预览卡，卡片草稿与目标输入框双向支持编辑修改，点击确认同步回填，点击取消恢复原状 |
| **S18** | M0 | **输入框左下角按钮净空守卫** | 渲染 `#composer-template` 并扫描 DOM 与事件绑定 | `+` 号右侧的 `#command-button` 与 `#runtime-button` 彻底不存在，`+` 号、权限四档等其余控件功能完好 |
| **S19** | M4 | **GUI 双形态界面与跨态跳转隔离** | 在 `dots` 与 `agent` 形态间切换，并从 Dot 右栏 `TaskDispatchKV` 点击某个 Worker 再点顶栏返回 | `dots` 页隐藏终端/代码资源管理器/轨迹页签/沙箱四档与操作电脑开关，展示群头栏、引用条与任务 KV 看板；点 Worker 自动切入 `agent` 工程页并带 `← 返回原聊天指令 K` 面包屑 |
| **S20** | M4 | **GUI 双形态快捷键与 `@` 触发器物理隔离** | 在 `dots` 页与 `agent` 页分别按下 `Ctrl+\``、`Ctrl+K`、`Ctrl+Shift+R`、`Esc` 并输入 `@` | `dots` 页按 `Ctrl+\`` 绝不弹终端、输入 `@` 仅弹群成员/Dot 点名（绝不弹代码文件路径）、`Ctrl+Shift+R` 挂引用条、`Esc` 清引用；切回 `agent` 页后 `Ctrl+\`` 终端与 `@文件` 补全立即恢复 |
| **S21** | M3 | **Hub 重启后看板订阅不丢与 `T-RESUME` 中断自愈** | 派发 2 个 Worker（1 个在跑、1 个随断电退出）后重启 `seelex-hub` | 磁盘反向索引完整恢复订阅；已退出的在途 Worker 自动标 `interrupted + unread`，存活跑完的 Worker 仍正常触发双路 `unread` 广播 |
| **S22** | M3 | **用户中途变卦喊停（`dot_cancel_dispatch` 级联刹车）** | 管家派发 2 个跨项目 Worker 后，用户在聊天中喊停取消任务 | 管家调用 `dot_cancel_dispatch` 经 Hub 中断 2 个 `seelex-sessiond`、清理未合并 `worktree`，看板置 `cancelled + read` 不再误发完工通知 |
| **S23** | M3 | **Worker 撞高危权限墙 → 管家代问 → 携带人类锚点升级 `Mandate` 续跑** | Worker 执行越界动作触发拒绝；分别测试无人类确认强行续跑 vs 用户回复同意后携 `consent_message_id` 续跑 | Worker 零底层审批卡刷屏，以 `blocked_permission + unread` 回传看板；无真实人类确认锚点续跑被拒 `missing_human_consent_anchor`，带真实确认锚点成功升级 `Mandate` 跑完 |
| **S24** | M1 | **解除 8 个 Dot 身份上限 + 活跃会话池 LRU 预算** | 连续创建 12 个管家 Dot 并先后打开 10 个聊天窗口（设活跃宿主池上限为 6） | 12 个 Dot 全部创建成功不触发旧 `DefaultMaxBoundDots=8` 报错；最早空闲的聊天宿主按 LRU 休眠回收，历史分片完好 |
| **S25** | M1/M2 | **删除群 `OwnerDot` 自动顺位继承所有权（不死群）** | 在含 `[Dot-A(Owner), Dot-B(Coordinator), Dot-C(Member)]` 的群中删除 `Dot-A`，随后再删光剩余 Dot | 删 `Dot-A` 后 `Dot-B` 自动顺位继承 `OwnerDotID` 并落审计事件，群聊正常继续；全部 Dot 删空后会话才转为 `orphan` 只读归档 |

### 4.3 旧测试翻新清单

| 测试文件 | 处置动作 | 原因说明 |
|---|---|---|
| `boot/hubapp/hub_dot_conversation_test.go` | **改写** | 原断言“一 Dot 固定一条 `dots_message`”，升级为“按 `ChatSessionID` 落 `chat_sessions/<id>` + 旧 `dots_message` 幂等迁入” |
| `boot/hubapp/hub_dot_sessions_test.go` | **扩展保留** | 保留客场禁删管辖权基线，新增 `OwnershipHash` 与 `TaskDispatchKV`（`K` → 复数 `[]Workers`）断言 |
| `im/driver_test.go` | **扩展保留** | 保持既有 Telegram 驱动回归全绿，补充 `QuoteRef` 与 `Mentions` 透传断言 |
| `gui/dot_wiring_test.go`、`gui/frontend/dist/dot-view.test.mjs` | **改写** | 对齐多项目路由说明表单、自定义提示词、多窗口/群聊列表、任务 KV 渲染与提示词优化预览卡入口 |
| `gui/frontend/dist/composer-knobs.test.mjs` 及模板守卫测试 | **改写** | 同步删除 `#command-button` 与 `#runtime-button` 后的 DOM 契约断言 |
| `test/four_artifact_build_test.go`、`test/infra_imports_test.go` | **改写** | P0 产物门禁清单纳入新增的 `seelex-dot-sessiond` 薄壳入口并校验其仅依赖 `boot/sessiondapp` |

---

## 5. 验证与保障

- **Lint 与结构门禁**：
  - `gofmt -l .` 零输出、`go vet ./...` 零告警；单文件 `<= 500` 行；
  - Store 架构门禁：`go test ./e2e/ ./store/... -count=1` 确认 `Router`/`storeEngine` 公开方法数零新增，`store/chatsession` 与 `store/dot` 互不横向 import 且不反向依赖 `application/backend`；
  - IM 依赖门禁：`go test ./test/ -run TestIMImportsGate -count=1` 保持全绿。
- **性能基准**：
  - **所有权主观摘要 + 热脏 LRU 筛选**：`BenchmarkOwnershipDigestLookup200Sessions` `< 5ms`；
  - **定向分片 Grep**：`BenchmarkDotChatGrepTargetSessions` 在 20 个候选会话分片内词法检索 `< 20ms`；
  - **按需会话装载内存**：Dot 名下登记 100 个历史会话但仅 1 个活跃时，内存只驻留该 1 个活跃 `ChatSession`。
- **锁竞争与崩溃一致性**：
  - `ChatSession` 分片写锁按 `chat_session_id` 分片，多窗口并发聊天零互锁；
  - `session_ownership` 与 `task_dispatch_kv` 均采用「先追加 `.jsonl` Sync → 再原子替换 `.json` 折叠表」，崩溃截断半行可从 fold 完整自愈。
- **数据竞争检测**：
  - Linux CI 执行 `go test -race ./store/chatsession/... ./store/dot/... ./boot/hubapp/... ./boot/sessiondapp/... ./backend/tool/dotchat/... ./application/promptopt/...`。
- **上游接入口证明（防悬空实现）**：
  - `WithDotConversation` → `boot/sessiondapp` 回合入口调用；
  - `RefreshSubjectiveDigestsInDream` → `kernel/dream` 在 `ScopeDot` 周期尾调用；
  - `DispatchWorkersForChatInstruction` → 宿主派发子代理入口调用；
  - `PromptOptimizer.Optimize` → GUI `Bridge.OptimizePrompt` 消费并驱动三处对比预览卡。
- **反孤立、反越权看代码与反上下文污染门禁**：
  - `contract/hub` v30 新增方法全部进入 `hello.implemented` 并由 `contract/hub/read_test.go` 钉死；
  - **物理拔手门禁**：断言任何 Dot 聊天会话工具列表中零代码读写/终端工具；
  - **摘要零注入门禁**：拦截 Dot 聊天回合发往 LLM 的 `Messages`，断言 `SubjectiveDreamDigest` 字节绝不出现在系统提示词或对话前缀中；
  - **按钮净空门禁**：静态扫描 `gui/frontend/dist/index.html` 与 `app.js`，断言 `#command-button` 与 `#runtime-button` 零残留引用。

---

## 6. 红测复跑

| 缺陷编号 | 复跑验证命令 | 期望结果 | 未转绿时的责任归属包 |
|---|---|---|---|
| **D1** | `go test ./boot/sessiondapp/... -run TestDotTurnInjectsDotMemoryScopeEndToEnd -v -count=1` | PASS（写入落 `dots/<id>/dots_memory`） | `boot/sessiondapp` |
| **D2** | `go test ./boot/sessiondapp/... -run TestDreamRefreshesDotMemoryAndSubjectiveOwnershipDigest -v -count=1` | PASS（更新专属记忆并按 Dot 视角刷新 `SubjectiveDreamDigest`） | `boot/sessiondapp` / `store/dot` |
| **D3** | `go test ./boot/hubapp/... -run TestSingleDotMaintainsIsolatedSessionsPerChatTarget -v -count=1` | PASS（各聊天对象独立 `ChatSession` 按需载入） | `store/chatsession` / `boot/hubapp` |
| **D4** | `go test ./boot/hubapp/... -run TestMultiDotGroupSilentMultiMentionNegotiateAndOwnerJurisdiction -v -count=1` | PASS（未 `@` 静默、多 `@` 范围明确直接开工/模糊先协商定界、客场禁删） | `boot/hubapp` / `store/chatsession` |
| **D5** | `go test ./im/... ./boot/sessiondapp/... -run TestDotReplyCarriesQuoteRefAndExplicitMentions -v -count=1` | PASS（出入站完整保留 `QuoteRef` 与 `Mentions`） | `boot/sessiondapp` / `im` |
| **D6** | `go test ./backend/tool/dotchat/... -run TestCrossChatSubjectiveDigestLRUGrepSubagentZeroPromptLeak -v -count=1` | PASS（主观摘要+LRU/TTL脏池→grep→子代理全通，聊天前缀零泄露） | `backend/tool/dotchat` / `store/dot` |
| **D7** | `go test ./store/dot/... ./boot/hubapp/... -run TestTaskDispatchKVSharedAcrossOwnSessionsAndIsolatedAcrossDots -v -count=1` | PASS（本 Dot 换窗口仍直读自身 `K→[]Workers`；他 Dot 直读返 `cannot_read_other_dot_tasks` 引导询问） | `store/dot` / `boot/hubapp` |
| **D8** | `go test ./boot/hubapp/... ./boot/sessiondapp/... -run TestDotSessiondProcessIsolationAndCodeToolStripping -v -count=1` | PASS（`chat:` 会话由 `seelex-dot-sessiond` 承载且零代码工具，Worker 由 `seelex-sessiond` 承载） | `infra/dot-sessiond` / `boot/hubapp` / `boot/sessiondapp` |
| **D9** | `go test ./boot/hubapp/... -run TestDotCreatePersistsMultiProjectRoutingSummary -v -count=1` | PASS（多项目路由说明持久化并注入 Dot 提示词） | `store/dot` / `boot/hubapp` |
| **D10** | `go test ./boot/hubapp/... -run TestDotCustomPromptPersistsAndUpdatesCleanly -v -count=1` | PASS（自定义提示词创建与 `update` 正常生效） | `store/dot` / `application/hub/server` |
| **D11** | `go test ./application/promptopt/... ./gui/... -run TestPromptOptimizerPreviewCardEditsAndSyncsAllThreeTargets -v -count=1` | PASS（三处入口弹出可编辑对比预览卡并双向同步回填） | `application/promptopt` / `gui` |
| **D12** | `node --test gui/frontend/dist/*.test.mjs` | PASS（`#command-button` 与 `#runtime-button` 已彻底移除） | `gui/frontend/dist` |
| **D13** | `node --test gui/frontend/dist/mode-keymap.test.mjs gui/frontend/dist/dot-view.test.mjs` | PASS（`dots` 与 `agent` 两套界面、输入框 `@` 语义及快捷键完全隔离，零串扰） | `gui/frontend/dist` |
| **D14** | `go test ./store/dot/... ./boot/hubapp/... -run TestDotLifecycleNoIdentityCapOwnerTransferCancelAndConsentResume -v -count=1` | PASS（无 8 个身份锁、删 Owner 顺位继承、级联刹停、带人类锚点提权续跑与 `T-RESUME` 看板自愈全通） | `store/dot` / `store/chatsession` / `boot/hubapp` |

判定铁律：所有复跑必须因真实业务链路行为正确而转绿，严禁通过 `t.Skip`、放宽错误码匹配或删除边界断言通过门禁。
