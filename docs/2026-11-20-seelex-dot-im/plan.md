# Seelex Dot-IM：常驻 IM 会话与 master/worker 派发详细设计（设计门禁稿）

创建：2026-11-20 · 状态：**已实现（2026-11-21 用户拍板 M0–M3 + GUI 管理面板；交付证据与偏差登记见 [`record.md`](record.md)。M4 的 IM 侧 /dot create 与媒体转换链按 record.md §3 的裁决未做）。** 本文是 AGENTS.md §9 设计门禁的产出：
领域归属 → 聚合与不变式 → 契约 → struct → 下游影响 → 红测 → 迁移，全部先于生产代码。
任何一行在拍板前不构成待办。

- 外部调研（dots 是什么、说法核对）：[`docs/research/2026-11-20-dots-session-management-survey.md`](../research/2026-11-20-dots-session-management-survey.md)
- 上游头脑风暴（原话口径 + Q1–Q6）：[`docs/2026-10-13-seelex-dot-a2a-star-topology/README.md`](../2026-10-13-seelex-dot-a2a-star-topology/README.md)
- 协议基线（不动）：[`docs/2026-09-07-seele-a2a-framework-req/ds-a2a-protocol.md`](../2026-09-07-seele-a2a-framework-req/ds-a2a-protocol.md)
- 常驻基线（沿用）：[`docs/2026-11-09-residency-and-startup/README.md`](../2026-11-09-residency-and-startup/README.md)

---

## 0. 一句话口径（先定死，后面全部由它推导）

**Dot = 一个常驻的 master 会话（sessiond 域）+ 一个可生灭的 IM 驱动（frontend 域）+ 若干由
teamwork 派发的任务会话（worker）。聊天与任务是同一会话账本下的两种类别（`ConversationKind`），
不是一个双账本系统。**

由它推导的三条修正（对应用户原想法的两处偏差）：

1. **master 不在 frontends**。仓库常驻铁律：`持久化运行只由 hub 与 sessiond 承担；frontend 是
   可随时生灭的驱动`（residency §0）。IM 连接器在 frontend 域（它随时会断线、重启），
   master 的 agent 循环在常驻域（sessiond 会话宿主）。用户"关掉 IM"= 驱动离开，会话照跑。
2. **master 不是"seelex 的 MCP 使用者"**（今天）。Seelex 目前只有 MCP client 面（`config/mcp.yaml`
   加载外部 server），没有把自身能力暴露成 MCP server 的面；对外暴露走 hub 自有帧协议
   （43 方法）。master 复用 **teamwork 的派发链路**（jobs/WorkerRequest），这是现成的；
   "Seelex-MCP server 面"是星形拓扑远程高管的独立工作项，不阻塞本设计。
3. **"两个会话管理"是两种会话类别**。聊天窗口 = `ConversationSessionRef{Kind: main}`；
   任务窗口 = `{Kind: teammate}`（既有三 Kind 词表 main/subagent/teammate 原样复用）。
   任务会话**独立上下文、独立压缩、独立预算**（这是刻意优于 OpenDots"原会话定时轮次"的选择，
   理由见调研报告 §5.4），但账本、权限、投影只有一套。

---

## 1. 领域归属（§9.1：说清属于谁，也说清不属于谁）

| 能力 | 归属 | 为什么 | 刻意不属于 |
|---|---|---|---|
| Dot 身份与绑定（dot ↔ channel ↔ master 会话） | **新包 `store/dot`**（新领域、新生命周期、可独立维护） | 绑定关系需要原子持久化与审计，workspace binding 管的是项目绑定，语义不同 | 不塞进 `store/workspace`、不塞进 session 聚合 |
| master 的 agent 循环 | `boot/sessiondapp` 承载的常驻会话（`--role=session` + Dot 身份 spec） | 沿用 residency 口径：会话宿主承载一切会话 | 不在 `boot/frontendapp` 做 agent 循环；不动 hub |
| IM 连接器（Telegram/Slack/… ↔ driver/port） | **新前端驱动包 `im/`**（与 `gui/`、`tui/`、`headless/` 平级的第四驱动） | headless 已证明"无窗口参考消费者"模式可复制 | `im/` 禁 import `application/*`、`backend/*`、`store/*`（门禁既有） |
| worker 派发/观察/收口 | `backend/multiagent/teamwork` 既有（Dispatch/observe/fetch/Settle/Close） | 复用单一实现，不造第二份派发链路 | 不新增第二条 A2A 协议；不改 DS-A2A 信封 |
| worker 现场（worktree） | `backend/tool/worktree` + `backend/workunit` 既有 | 合并/释放判据已有唯一实现 | 不在 `im/` 或 master 里做 git 机械 |
| 角色工厂（Dot = 身份包） | `backend/engine/plugin` + `store/role` 既有 | plugin.md front matter + 正文提示词 + 技能注入就是身份包 | 不新建提示词存储；凭据仍只在 `accounts.yaml` |
| 多媒体解析 | master 会话内后台工具（登记进既有 `bg_manage` 作业表） | 异步作业语义与 bash_bg/fork_subagents 同族，复用一张登记表 | 不做驱动侧解析（驱动只下载与上传文件） |
| 定时/主动任务 | `backend/engine/schedule` 既有（`PromptExecutor` → `StartScheduledSession`） | 主动研究=定时任务+只读工具面，机制现成 | 不新建调度器 |
| 审批 | 既有 approval broker + `approval.opened` 事件 + orphan 处置 | 链路已有，IM 驱动只是又一个消费端 | 不做 IM 侧旁路审批 |

**聚合与不变式**（拍板前需确认）：

- **Dot 聚合**：`Dot{ID, Name, PluginName, ChannelRef, MasterSessionID, Status}`。
  不变式：一个 Dot 同一时刻至多一个活跃 master 会话；master 会话删除 ⇒ Dot 置 `unbound`；
  channel 换绑必须走显式命令（防串线）。
- **ID 唯一键纪律**（Review 清单）：channel 身份（平台 chat id / thread id）只用于展示与
  **路由查找的索引**；binding 与存储操作的唯一键仍是 `DotID` 与 `SessionID`。
- **项目 scope**：Dot 绑定一个项目；master 与其全部 worker 的会话、worktree、媒体文件都
  经 `ProjectScope` 落在该项目根内。跨项目派发是显式升级项，不在本设计内。

---

## 2. 架构定位与总图

### 2.1 总拓扑（三域常驻 + 第四驱动）

```
 IM 平台（Telegram / Slack / 钉钉 / …）
        │  ↑↓ 消息 / 媒体 / 审批卡
 ┌──────┴───────────────┐
 │  im/  （第四驱动，frontend 域，可生灭）          │
 │  ChannelAdapter（按平台）→ 统一 im 事件面        │
 │  只渲染 + 只发命令（driver/port + hubclient）    │
 └──────────┬───────────┘
            │ driver/port（既有统一端口 + 新增 im 投影面）
            ▼
 ┌──────────────────────┐
 │  seelex-hub（板，常驻）│  索引 / 租约 / LRU / 观察者扇出 / orphan 处置
 └──────┬───────────────┘
        │ host.* 上行下行（register/heartbeat/deliver/spawn/drain/kill）
        ▼
 ┌──────────────────────────────────────────────────┐
 │  seelex-sessiond --role=session（master 常驻会话）  │
 │  ├─ Dot 身份 spec（plugin 身份包 / 提示词 / 工具面） │
 │  ├─ 聊天回合（Kind=main，用户可见）                  │
 │  ├─ 派发工具面 → teamwork Coordinator（jobs）       │
 │  ├─ 媒体后台工具 → bg_manage 登记表                 │
 │  └─ TeammateQueue 尾插（结果不 push 忙会话）        │
 └──────┬───────────────────────────────────────────┘
        │ WorkerRequest（既有载荷）+ host.subsession.spawn（补生产发送方）
        ▼
 ┌──────────────────────────────────────────────────┐
 │  任务会话（worker）                                │
 │  进程内 teammate  或  sessiond --role=subsession   │
 │  ├─ 一件一 WorkItem 一现场（worktree strict）       │
 │  ├─ 产出三件套：worktree Finish(rebase→merge)      │
 │  │   + OutputStore 正文 + workunit 终态记录         │
 │  └─ 结果经 jobs observe/fetch + settle 回 master   │
 └──────────────────────────────────────────────────┘
```

### 2.2 一条消息的完整旅程（聊天）

```
用户在 IM 发 "帮我重构 store 分片逻辑"
  → im 驱动：平台回调 → ChannelAdapter 归一（发送者/文本/媒体引用）
  → 鉴权（channel token 白名单）→ 映射 DotID → hub session.turn.submit（Kind=main）
  → master 会话回合：必要时光调 media_parse（后台）或直接派发：
      dispatch → WorkerRequest{Role, WorkItemID, Goal, SystemPrompt, Worktree…}
  → worker 任务会话干活（独立上下文）→ Finish 合并 + OutputStore
  → master 回合边界从 TeammateQueue 读走摘要 → 转呈用户
  → im 驱动订阅事件（conversation.appended / approval.opened / workunit 终态）
  → IM 平台推送文本 / 文件 / 审批卡
```

### 2.3 生命周期视角（谁生谁灭）

| 实体 | 生 | 灭 | 备注 |
|---|---|---|---|
| IM 驱动进程 | 用户配置 channel 后由 supervisor 拉起 | 任意时刻（断线/崩溃/升级），**不影响会话** | 重连后从平台拉离线消息 + hub 事件 revision 重放 |
| master 会话宿主 | 首次 Dot 消息或显式创建；hub 可按需拉起 | 只走 quit 级联 / drain / LRU 驱逐（pinned 见 §6.3） | 一 Dot 一会话一进程 |
| worker 任务会话 | master dispatch | Settle/Close 四步退场（既有） | 进程内或 subsession 进程 |
| Dot 身份 | `/dot create` | `/dot delete`（结束访问 + 记忆删除语义，对齐 OpenAI 帮助页口径） | 删除前中文预警（MEMORY.md 铁律） |

---

## 3. 会话管理设计

### 3.1 两种会话类别的真实关系

```
              同一会话账本 / 同一套权限主体表 / 同一套投影
   ┌────────────────────────────┬──────────────────────────────┐
   │ 聊天会话（master 主会话）      │ 任务会话（worker）              │
   │ Kind=main                   │ Kind=teammate（或 subagent）    │
   │ 上下文=用户对话+系统注入       │ 上下文=WorkerRequest+作业事件     │
   │ 压缩/预算独立                 │ 压缩/预算独立                    │
   │ 生命周期=Dot 常驻             │ 生命周期=一件一收口              │
   └────────────────────────────┴──────────────────────────────┘
          ↑ TeammateQueue 尾插 + 回合边界读走 ↓ jobs observe/fetch
```

- master 会话就是**今天的 leader**（teamwork 主会话）加两条新能力：IM 入口与常驻身份。
- 任务会话就是今天的 teammate/subsession，**不新建**。
- 用户在 IM 里看到的"和 Dot 的对话"= main 会话投影；"/activity" 或任务线程 = teammate 投影
  （`dto.ConversationSessionRef` 原样复用，IM 驱动按 Kind 映射到平台 thread/topic）。

### 3.2 master 常驻会话（新增能力点）

1. **Dot 身份 spec**：sessiond 启动参数既有 `--plugin/--system-prompt-file/--tools-policy/
   --permission-group/--spec`（`boot/sessiond_spec.go`，0600 读完即删）——master 会话用同一
   机制装配身份包。**新增的只有一件事**：`--spec` 里加 `dot` 字段（DotID + channel 摘要），
   使会话知道自己是谁（用于 IM 语境的称呼、主动播报路由）。
2. **lease 与 LRU**：master 会话宿主进 hub 租约体系；**pinned 位**（契约缺口 C-3）：
   pinned 宿主不进 LRU 驱逐候选，空闲时降频心跳（沿用 `sessiond_idle.go` 的休眠思路）。
   unpinned 的普通会话行为完全不变。
3. **恢复**：沿用恢复词表 `live/cold/interrupted/missing` 与 T-RESUME 约定——重启后未收尾
   worker 落 `interrupted` 不伪造结果，恢复说明 `role=system`，幂等重跑。
4. **master 的工具面**（装配表差异，不改实现分支）：
   - 派发/观察/收口：teamwork leader 既有工具（命名是否改 `dot_*` 见 §10 N2）；
   - 媒体：`media_parse`（新，见 3.5）；
   - 定时：schedule 既有工具（主动任务=定时+只读面）；
   - 发送：`im_send`（新，经驱动端口回 IM；文本/文件/图片引用）。

### 3.3 聊天回合与 IM 事件流

- 下行（用户→master）：IM 回调 → 驱动鉴权 → `session.turn.submit`。**幂等**：驱动为每条
  平台消息生成稳定 `corr`（平台 message id），重连重放时按 corr 去重（对齐 DS-A2A 幂等纪律）。
- 上行（master→用户）：驱动订阅既有事件流（`conversation.appended` / `approval.opened` /
  workunit 终态 / 里程碑），按 Kind 与 thread 绑定转发。**断线不丢**：平台侧天然
  store-and-forward（2026-10-13 Q2 的"读法乙"：渠道只当地址与身份，重投靠平台+corr 去重）。
- **流式与节流**：IM 不适合逐 token 推送；驱动按回合节流（如每 2-4s 一条编辑消息或分段推送），
  这是驱动侧策略，不进协议。

### 3.4 任务派发与结果回传（全部复用，零新链路）

- 派发：master → `Coordinator.Dispatch/DispatchItemWith`（既有：先 `BindWorkspace` 建
  worktree，再 `jobs.Declare+Start`）。
- 观察：jobs `observe/fetch`（消费式增量）+ `TeammateQueue` 尾插——**不 push 忙会话**铁律
  原样生效：master 正在跟用户聊天时，worker 结果排队，回合边界读走再转呈。
- 收口：`SettleWorkItem/MergeWorkItem/AcceptItem/FailItem/Recover/Close` 既有四步退场。
- 产出三件套（既有）：worktree `Finish`（rebase→merge 回主项目）、`OutputStore` 正文文件、
  workunit 终态记录。master 转呈用户时给出：合并结果（分支/提交）+ 文档链接/文件 + 摘要。
- 审批：worker `ask_approve` → `approval.opened` 事件 → IM 驱动渲染审批卡（平台支持按钮则
  按钮，否则 Yes/No 文本指令）→ 处置回执走既有审批回执面。孤儿审批走既有 `orphan.list/
  dispose`（驱动重连后补看）。

### 3.5 多媒体：获取与异步解析

```
IM 附件（图片/PDF/DOCX/XLSX…）
  → 驱动下载 → 落项目根内 media 目录（ProjectScope 之内，路径不进聊天文本）
  → turn.submit 携带媒体引用（契约缺口 C-1）
  → master 可先回一句"收到，正在解析"，media_parse 后台作业开工（bg_manage 登记）
  → 解析完成 → 摘要+引用以受信注入区进 master 上下文（对齐 DS-A2A §5 注入纪律）
  → master 需要时在下一轮转述/引用
```

- 解析能力按文件类型装配：图片走 vision 模型档位；文档走文本抽取（OnlyOffice/转换链既有
  plugin 可挂，`plugins/onlyoffice/` 已在仓库）。
- **方向不反**：`im_send` 允许发送文件/图片引用（worker 产出的文档、截图），上传由驱动完成；
  大文件上限与分片由平台 adapter 决定。
- 媒体文件是用户数据：清理类命令不得触碰（MEMORY.md 铁律自动覆盖）。

### 3.6 Activity（进度观察面）

- `/activity`（IM 命令）→ 驱动读 workunit/teamwork 持久投影 → 任务列表
  `In progress / Scheduled / Completed`（对齐 OpenAI Activity View 分类，用既有投影，不新造）。
- 主动播报：master 可在关键里程碑（checkpoint/settle/approval）主动发 IM 消息
  （"It turns to you for decisions"），播报频率由 Dot 身份包的提示词约束。

### 3.7 主动研究（proactive，M4）

- schedule 定时任务 + **只读工具面**：主动期只装配只读组（检索/读文件/读投影），不挂写权与
  IM 发送之外的动作——对齐 OpenAI"proactive research 只读"的安全口径。
- 主动产物默认进 OutputStore + IM 摘要，敏感动作必走审批。

---

## 4. 角色工厂：Dot = plugin 身份包

用户说法"工厂模式按命名+提示词创建角色，本质一致，差异在 plugin"——**成立，且机制已存在**，
本设计只补"master 侧身份包"这一半：

```
plugins/<dot-name>/
  plugin.md        # front matter: include/exclude 工具面 + mcp_servers；正文 = 人设提示词
  <skill>/SKILL.md # 技能（目录注入 system prompt，沿用 per_teammate 上限与黄牌预算）
```

| | master 身份包 | worker 身份包 |
|---|---|---|
| 载体 | master 常驻会话 `--spec` | teammate WorkerRequest（进程内）或 `--spec`（subsession） |
| 人设来源 | plugin 正文 + 技能目录 | 同一机制（`runtime_role_plugins.go` 既有） |
| 能力面 | 派发/媒体/发送/定时/只读研究 | 按 WorkItem 装配（插件只收窄，永不放宽权限——既有硬规则） |
| 凭据 | 不经 plugin；仍在 accounts.yaml（Q4 铁律：能力落在凭据层） | 同左；worker git 凭据默认只读远端 |

- 创建入口：IM 侧 `/dot create <name> --plugin <pkg>`；`plugin_create`/`skill_create` 现成
  工具可让 Dot **自己维护**自己的身份包（写侧落 `Loader.PrimaryRoot`，需人审发布——对齐
  OpenDots Automatic Learning 的"审核后发布"）。
- 注册表：`store/role` RoleSpec 沿用（roles.json 原子替换 + draft WAL）。

---

## 5. 契约设计（新增/修改清单，先于实现）

### 5.1 新增包

| 包 | 内容 | 门禁 |
|---|---|---|
| `store/dot` | Dot 绑定记录（JSONL 追加 + 原子 head，对齐 store 家族惯例）；**只存绑定与状态，不含业务判据** | 领域包禁 import 根 store/application/backend；锁注册用领域 `ModuleID` |
| `im/` | 第四前端驱动：ChannelAdapter 接口 + 首发平台实现 + driver/port 消费 + 节流投影 | 禁 import `application/backend/store`（既有 tui 门禁同款）；README 十项齐 |

### 5.2 契约缺口（每条都要先红后绿）

| # | 缺口 | 形态 | 归属 |
|---|---|---|---|
| C-1 | **回合输入的媒体引用字段**：`turn.submit` 帧携带 `{media_ref: [{path, kind, mime}]}` | `contract/hub` 方法 payload 增量，ProtoVersion 只加不删 | contract/hub |
| C-2 | **Dot 投影 DTO**：`dto.DotView{ID,Name,Plugin,Channel,Status,MasterSessionRef}`（驱动消费；ID 可展示名遮蔽，防裸 id 回归——GUI QA 三轮教训） | `contract/dto` 新文件 | contract/dto |
| C-3 | **宿主 pinned 位**：`host.register` 载荷加 `pinned` + hub 侧 LRU 跳过 pinned（空闲降频心跳沿用 idle 机制） | `contract/hub` 增量 + `application/hub/server/lru.go` 判据 | hub |
| C-4 | **`im_send` / `media_parse` 工具注册**：`backend/tool/registry` + `backend/limit/policy` 组表分封（不进工具面 = 不可路由的既有口径） | 既有两表新增行 | backend/tool + limit |
| C-5 | **dot 字段进 `--spec`**：`boot/sessiond_spec.go` spec struct 加 `Dot{ID,Name}`（读完即删纪律不变） | boot 增量 | boot |

**不新增**：A2A 协议信封（DS-A2A 不动）、派发链路（teamwork 不动）、审批协议（broker 不动）、
hub 新方法族（C-1/C-3 是既有方法 payload 的只增字段）。

### 5.3 下游影响矩阵

| 影响面 | 谁受影响 | 变化 | 兼容性 |
|---|---|---|---|
| hub 协议 | `contract/hub`、`application/hub/server` | C-1/C-3 payload 增量 + pinned 判据 | 旧驱动不传新字段 = 行为不变（默认零值） |
| 前端 | `gui/`、`tui/` | 无必须改动；可选消费 `dto.DotView` | 逐字兼容 |
| store | 新 `store/dot` | 新领域包 | 零既有面变化 |
| 会话宿主 | `boot/sessiondapp` | spec 加 dot 字段；工具注册两行 | 无 spec 变化时行为不变 |
| 权限 | `backend/limit/policy` | 新工具组表行（im_send/media_parse 分封） | 缺位=不可路由，旧语义不变 |
| 测试 | `test/` | 新增仓库级用例（见 §7） | 只增 |
| 文档 | `im/README.md`、`store/dot/README.md`、`boot/sessiondapp/README.md`、`backend/multiagent/teamwork/README.md`（master 生态位一句） | 同步 | — |

---

## 6. 服务器常驻方案（服务器 7×24 跑一个 Seelex）

### 6.1 进程拓扑（服务器形态）

```
supervisor / systemd（进程编排，重启退避，退出码归一）
  ├─ ensure: seelex-hub            （单实例锁 + --health）
  ├─ ensure: seelex-sessiond ×N    （--role=session：master 会话，pinned）
  │    └─ 按需: --role=subsession  （worker，一件一进程，跑完即收）
  └─ spawn:  im 驱动               （1..n 平台 adapter；崩溃自动重启；不影响会话）
```

- 服务器无托盘：托盘相关分支不适用（R6 的无托盘口径沿用）；`--exit-when-drained` 语义沿用，
  但 master pinned 宿主默认不 drained（除非 quit 级联）。
- IM 驱动是唯一"对外门"，**必须能安全重启**：重启期间平台消息缓存在平台侧，重连后拉取 +
  corr 去重；hub 事件从已确认 revision 重放（resync 既有语义）。

### 6.2 关机级联（quit 唯一真退出）

```
im 驱动收到 quit（或 supervisor stop）
  → 驱动断开（会话不受影响）
  → hub: master host.drain → 当前回合跑完 → 未收尾 worker 落 interrupted（T-RESUME）
  → host.drained → --exit-when-drained → hub 退 → supervisor 收尾
  → 超时兜底 host.kill 留痕（既有 R4）
```

- **IM 侧告知**：drain 开始时 master 给用户发"我要下线维护，未完成任务已挂起，回来会续跑"
  （播报属于 master 工具面，下线前主动调用）。

### 6.3 常驻与会话的边界

| 场景 | 行为 |
|---|---|
| IM 驱动崩溃 | 会话照跑（R2/R5）；平台消息缓存于平台；重连续传 |
| master 空闲 | idle 休眠降频心跳；pinned 不驱逐；来消息即醒（hub Wake） |
| master 崩溃 | supervisor 重启退避；resume 后 live/cold/interrupted 判定；IM 侧发恢复说明（system 语义，不伪造结果） |
| 服务器重启 | systemd 拉起 supervisor → hub → pinned masters resume → IM 驱动重连；全部幂等 |
| LRU 压力 | 普通（非 pinned）宿主照旧可驱逐——dots 不改变既有会话的驱逐权 |

### 6.4 安全边界

1. **鉴权在驱动**：channel token / 白名单 / 发送者身份映射是 `im/` 的职责；驱动是唯一把
   平台身份映射为 Dot 调用的面。hub 与会话只见"已鉴权的驱动命令"（对齐 remote-node 红线 2：
   "谁可以驱动我"的门在节点侧）。
2. **凭据不下平台**：git/远端凭据只在服务端；IM 消息永远不含 token（对齐 OpenDots
   "Credentials stay on the server"）。
3. **worker 凭据只读远端**（Q4 铁律落地）：基层 worker 的 git 远端凭据只读，高管发布走
   受控 branch + protected rules（本设计默认 worker=基层；高管=星形拓扑后续工作项）。
4. **审批必须到人**：`ask before action` 级动作必发 IM 审批卡；IM 长时间不应答 = 审批超时
   既有语义（broker 超时结案对称发布已修）。
5. **多用户隔离**：每 Dot 绑定一个 channel identity（或白名单集合）；Dot 之间不共享上下文；
   跨 Dot 派生（星形二级）不做（N7）。

---

## 7. 红测先行（先红后绿，逐条对应 §9 里程碑）

| # | 会红的用例（先写） | 断言 |
|---|---|---|
| R-D1 | 杀 IM 驱动进程后 master 会话仍在跑 | 驱动 pid 消失，`session.resume` 成功、历史连续（R1/R2 同构） |
| R-D2 | 断线期间的重复消息投递 | 同一平台 message id 重放 → corr 去重 → 只产生一个回合 |
| R-D3 | master 忙聊时 worker 完成 | 结果进 TeammateQueue，不中断当前回合；回合边界读走并转呈 |
| R-D4 | master 宿主被 kill 后重启 | 恢复词表判定正确；未收尾 worker=interrupted；恢复说明 role=system |
| R-D5 | worker 审批卡经 IM 批准 | approval.opened → IM 卡 → 处置回执 → worker 继续执行 |
| R-D6 | 媒体异步解析注入 | media_parse 完成 → 摘要进受信注入区 → 下一回合 master 可引用 |
| R-D7 | worker 凭据越权 | 只读凭据下 push 必须 fail（Q4 落测） |
| R-D8 | pinned 不被 LRU 驱逐 | 内存压力下 pinned 宿主存活、普通宿主照旧被驱逐 |
| R-D9 | 前端门禁 | `im/` 传递闭包不含 application/backend/store（tui 门禁同款） |

---

## 8. 里程碑（每批可独立验收，先红后绿）

| 里程碑 | 内容 | 交付证据 |
|---|---|---|
| M0 契约与门禁 | C-1..C-5 契约增量 + `store/dot` + R-D2/R-D8/R-D9 红测基座 + 两包 README | 契约断言与门禁红→绿；无生产行为变化 |
| M1 常驻聊天闭环 | `im/` 驱动（首发一个平台）+ master 常驻会话（pinned/idle/恢复）+ 文本聊天往返 | R-D1/R-D3/R-D4 绿；关驱动会话照跑实机冒烟 |
| M2 派发与回传 | master 工具面接 teamwork（dispatch/observe/fetch/settle + worktree Finish）+ /activity | R-D3/R-D5 绿；端到端"聊天里派任务、收 PR 式结果"演示 |
| M3 多媒体与审批 | C-1 媒体引用 + media_parse + im_send 文件 + IM 审批卡 | R-D5/R-D6 绿 |
| M4 工厂与主动 | /dot create（plugin 身份包）+ schedule 主动研究（只读面） | 角色工厂演示；R-D7 绿 |

建议每里程碑一个 commit 主题（AGENTS.md §7）；M0 纯契约可先合。

---

## 9. 待拍板清单

**继承 2026-10-13 的 Q1–Q6**（原文见头脑风暴 §4）：Q1 Dot/Role 关系钉死、Q2 邮箱=transport
还是身份（本设计按"读法乙：渠道只当地址"起草）、Q3 发布边界、Q4 凭据层铁律（本设计强制）、
Q5 missing_bit 语义、Q6 桌面互斥。其中 **Q4 与 Q5 是 M0 前置**。

**新增**：

| # | 问题 | 起草倾向 |
|---|---|---|
| N1 | 首发哪个 IM 平台 | 抽象 `ChannelAdapter`，首发 1 个（Telegram bot 或 Slack 最省；微信/钉钉走企业渠道） |
| N2 | master 派发工具命名 | 复用团队既有工具名（单一实现纪律优先于命名美学） |
| N3 | C-1 媒体引用的具体帧形状 | `media_ref[]` 内联 vs 引用上传后的 media_id（建议后者，驱动管上传） |
| N4 | master pinned 的上限 | 每 hub 至多 N 个 pinned（防内存失控），超限拒绝创建并 IM 告知 |
| N5 | `store/dot` 是否并入 workspace binding | 建议独立小包（语义不同）；反对塞 workspace |
| N6 | IM 群聊（多人 chat 里 @dot） | M4 后；需发送者身份→权限主体的映射裁决（对齐 Q5） |
| N7 | Dot 派生 Dot（星形二级） | 本设计不做；留星形拓扑 |

---

## 10. 证据索引

- 代码锚点（2026-11-20 核实）：`backend/multiagent/teamwork/teamwork.go`（WorkerRequest/jobs.Scope）、
  `team_message_dispatch.go`/`team_message_runtime.go`（对话窗口与 ChatReceipt）、
  `contract/dto/conversation_session.go`（ConversationSessionRef/恢复词表）、
  `application/hub/server/lru.go`（sweep/evict/Wake）、`application/hub/server/lease.go`（租约/epoch）、
  `boot/sessiondapp/tools.go`（MCP 注册/定时执行器）、`boot/sessiond_spec.go`（--spec 机制）、
  `backend/tool/worktree/worktree_manager.go`（BeginNamedStrict/Finish）、
  `backend/workunit/lifecycle.go`（现场生命周期唯一实现）、
  `driver/port/port.go`（驱动端口面）、`contract/hub/methods.go`（43 方法/orphan）。
- 设计锚点：residency §0/§3（三域与目标拓扑）、subsession HANDOFF §4/§5（拓扑与门禁）、
  teamwork-leader-worker §0 D2/D9/D10、DS-A2A §3/§5（信封与受信注入）、
  2026-10-13 头脑风暴 §1/§4（原话与 Q1–Q6）、远程节点可行性 §5（暴露阶梯 L0–L3）。
- 外部来源：见调研报告 §7（OpenAI 公告/帮助中心、OpenDots README/博客、Promptessor/DataCamp）。
