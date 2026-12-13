# 会话指针、双向无环图与 hub 服务发现：迁移与修复计划（2026-12-12）

状态：**已实施（B1–B11 已完成，待 B12 真机验收，2026-12-13）**。按第 4 章的顺序分批进行；每一批先红后绿，验收门不通过不进入下一批。
长期模型部分（第 1、2 章）另有一份独立文档 [`../arch/session-lineage.md`](../arch/session-lineage.md)，内容与本文件这两章相同；本文件保留完整的七章，使每章的必备项都能在本文件内被找到并判定。
本计划取代 [`../2026-12-11-a2a-agent-actions/plan.md`](../2026-12-11-a2a-agent-actions/plan.md)。
来源：2026-12-12 对 `d57a7a77`（v33）与 `15aea832`（右栏页面体系）的评审，以及当天的裁决（第 6.5 节）。
行号基于 HEAD = `15aea832`。
工程纪律以 [`../../AGENTS.md`](../../AGENTS.md) 为准，第 0 章是本计划的加严条款。

---

## 0 工程纪律

- 契约先行、先红后绿、单一实现。每批交付附：红测首次失败输出、修后输出、删除/合并清单、未触碰文件。
- 一个 commit 一个主题；未经用户要求不 commit / push。
- **一张作业表**：下级会话是作业契约（`backend/tool/registry/job_contract.go`）里的一个执行体类别，管理走 `job_*` 动词。禁止第二套子代理管理工具、第二套句柄。
- **一条判定链**：会话指针与 Dot 会话指针共用同一份指针核（状态词表、操作词表、`AuthorizePointerOp`）。不许抄第二份。
- **hub 不存内容**：hub 不写会话正文，也不写任何会话的拓扑表与溯源。hub 只读两侧落盘的数据，建一张内存图索引。hub 自己的写入只有既有的索引与绑定表。
- **单写者**：每个会话目录里的每个模块头只有一个写者。上级会话的拓扑表由上级进程写；下级会话的溯源由下级进程首次启动时写。
- 图的不变量：无环；一条边在两侧都有记录且状态一致；违反即红（§5.2）。
- 旧派发系统按"并行路 → 切换 → 删除"三段走。**teamwork 整个删除**，只留 subagent；里程碑搬到上级会话的拓扑表上承载，保持可选。
- **等待下级的会话**：名下有在跑的下级的会话不进 LRU 淘汰名单，状态为 `pending`。这条事实从图索引推导，hub 重启后仍然成立。
- **两种关系不并图**：dot 管 agent 是图（Dot 指针）；agent 管 subagent，从 agent 看是森林。本方案不把两者并成一张图。
- 不许上调任何棘轮上限。新包若让闭包净增长，同批删等量旧包，或改放进已在闭包内的包。
  唯一例外（2026-12-12 用户裁决）：B2-1 指针核下沉使 dot-sessiond 与并集闭包各 +1（175→176、182→183；sessiond 不变，177）。理由是指针核从 `store/dot` 拆成独立包带来的**结构性增长**，不是放宽门禁。只此一次，不得顺手动别的上限或别的条目。
- 新工具四处同步：注册点、`backend/limit/policy/decls.go`、路由组、委派面名单。
- 删 hub 方法要同步九处（§5.1）；契约字段增删必须升 `ProtoVersion`。
- 真机验收前先备份 `.seelex` 数据根。重建 GUI 属危险操作，先按根目录 `MEMORY.md` 中文预警。
- 统一验收门（每批都跑）：

```text
go build ./... && go build -tags "gui,desktop,production" ./...
go vet ./...
go test ./... -count=1 -timeout=120s
node --test gui/frontend/dist/*.test.mjs
go test ./e2e/ ./contract/ ./test/ -count=1 -timeout=300s
git diff --check
```

Windows 本地不声称 `-race` 已执行。

---

## 1 灵感 + 模型

### 1.1 外部灵感来源

- **仓库内的 Dot 会话指针**（主要依据，用户指定参照）。`store/dot/pointer.go` 与 `store/dot/pointer_store.go`：归属方名下有一本追加式账本，一行一条指针，记"谁拥有或被分享了哪条会话"；按会话反查就知道自己受谁管辖；对会话做任何操作都先过唯一判定链。下级会话照这个形状做，只是拥有者从 Dot 换成上级会话。
- **仓库内的后台作业契约**。`backend/tool/registry/job_contract.go:10-30`：工具是 `bash`、执行是 `powershell`、进程控制在 agent 的 board 里；文字上三类执行体共用同一张登记表。下级会话回到这张表：工具是 `session_spawn`，执行是一个会话进程，控制在 agent 的 board 里。
- **服务发现**。hub 是注册中心：登记谁在线、按名查找、路由、需要时拉起；不存服务的内容。调用方自己保存"我依赖谁"的清单，启动时向注册中心发现。
- **引用计数与标记清除**。关闭一个父方只是解除它到子会话的那条边；子会话的最后一个父方也没了，才真正关闭。这让"多个父方"自然成立。
- **依赖图的拓扑遍历**。构建系统先造依赖再造目标，清理时反着来。启动和关闭对应同一张图的两种深度优先遍历。
- **森林与图是同一类数据的两种视角**。每个上级会话往下游看是一棵树，多个上级合起来是森林；站在 dot 往下看，它名下的 agent 可以被共享、被授权，所以是图。

### 1.2 目标领域模型的愿景

大白话：**上级会话与下级会话组成一张双向无环图。每个会话都记两样东西：我的上级是谁（溯源），我的下属有谁（拓扑）。hub 拿这张图做服务发现：启动一个会话，先沿着图把它的上级一个个叫起来；关闭一个会话，沿着图把后代一个个收掉。**

寓言：公司里的汇报关系。每个员工（会话）档案里写着"我向谁汇报"，每个经理（上级会话）手里有一张"我管谁"的名单。前台（hub）不替任何人保管名单，但复印了全公司的汇报关系图。要找某人干活，前台先确认他的上级都在岗，不在就先叫上级。要撤掉一个部门，前台顺着名单把下属一个个收掉；一个人若还向别的经理汇报，就不动他。里程碑照旧是计划里的东西，只是现在可以不写计划直接派人。

| 概念 | 落在哪 | 谁写 |
|---|---|---|
| 溯源（我的上级，可多个） | 下级会话自己档案（guide）里的 `parents` | 下级进程首次启动时，按启动参数写 |
| 拓扑（下属会话表加里程碑清单） | 上级会话目录里的模块头 `session_topology`：一行一条指针，外加一份里程碑清单 | 上级进程（它是自己会话的唯一写者） |
| 向上的指针 | 就是上级会话自己档案里的 `parents` | 同第一行 |
| 图索引 | hub 内存，启动时从两侧落盘数据重建，运行期由建档与宿主上报更新 | hub（派生数据，可从 store 重建） |
| agent 的 board | 该会话工作表格里"下级会话"类的作业行，挂载时向 hub 发现，读时对账 | agent 进程 |

**父方可以是多个。** 指针沿用"一个拥有者加若干被授权方"的结构：拥有者对该会话有全部操作权，被授权方按授权操作。当前的流程只产生一个父方，数据形状与遍历算法从第一天就按多父设计。

**role 决定谁能有下属、下属从哪里发现：**

| role | 装配表开关 | 下级从哪里发现 | 下级的进程角色 |
|---|---|---|---|
| `session`（agent） | `RegisterChildSessionTools: true` | hub 图索引里以它为拥有者的指针（`execution.subagent_list`） | `subsession` |
| `subsession`（下级自己） | 不装（`NestingGate`） | 无。它不再有下属，所以图只有两层 | — |
| `dot-session`（dot） | `RegisterChildSessionTools: true` | 派工账本（现有，不变） | 本方案不改，仍是顶层 `session`（Worker） |

**里程碑机制不变，计划里程碑是可选项。** teamwork 整个删除，里程碑改由上级会话的拓扑表承载：拓扑表里有一份里程碑清单（标题、依赖、状态），指针行上有一格记"这个下级属于哪个里程碑"。`session_spawn` 带里程碑时，下级挂到它下面，它依赖的里程碑没完成就被拦住；不带时下级直接挂在上级会话下。代理树里的"里程碑"一层照旧。

**等待下级的上级是 pending。** 上级自己没有在飞的回合、名下却有在跑的下级时，它的状态是 `pending`，并且不进 LRU 淘汰名单。这条事实从图索引推导，所以 hub 重启之后仍然成立。

**森林与图。** dot 管 agent 是图：Dot 指针里一个拥有者加若干被授权方，agent 之间可以被共享。agent 管 subagent，从 agent 看是一棵一棵的树，合起来是森林；数据形状允许一个下级有多个父方，是为以后的拓扑预留，当前的流程只产生一个父方。本方案不把这两种关系并成一张图。

### 1.3 需要达到的效果（可验收）

- **E1** hub 按档案拉起下级会话：`turn.on` 一个没有在线宿主的下级会话时，启动参数是 `--role=subsession` 且带 `--parent-upid`。
- **E2** 启动是深度优先遍历：启动一个会话之前，hub 先把它的上级逐个叫起来；已在线的不重复叫；菱形结构里每个节点只处理一次。
- **E3** 关闭是深度优先遍历：关闭一个会话时，先解除它到每个下属的边，最后一个父方也没了的下属被递归关闭，后代先于上级结束。
- **E4** 双向一致：每条边在上级的拓扑表和下级的溯源里都有记录，状态一致。hub 重启后图索引自动重建。
- **E5** 图无环：会造成环的边在写入之前被拒绝。
- **E6** 下级会话常驻可续跑：同一个下级会话可以被多次 `turn.on`，每次由它自己接着跑；不存在"上级进程内代跑一轮"。
- **E7** 宿主连接上的 `turn.on` / `turn.off` 必须过图：不是自己直接下属的会话一律 `SESSION_NOT_FOUND`；前端与驱动连接逐字不变。
- **E8** v33 的四个自报字段与配额删除，协议升 v34。
- **E9** agent 与 dot 用同一套作业工具：`session_spawn`、`job_send`、`job_list`、`job_output`、`job_kill`、`job_close`。装不装只由 `RoleAssembly` 决定。
- **E10** 不带里程碑也能派发并跑完；带里程碑时下级挂在里程碑下，它依赖的里程碑没完成时派发被拦。
- **E11** `session.list` 不再剔除下级会话；GUI 与 TUI 自己过滤。
- **E12** 执行面与 teamwork 删除：fork 派发、上级进程起子进程、进程内子代理树、独立记录、teamwork 整包在仓库零引用。
- **E13** 内置浏览器四项安全修复；「详细对话查看」可用；无零导入模块。
- **E14** 统一验收门全绿。
- **E15** 名下有在跑的下级的会话：状态为 `pending`，不在 LRU 候选里；hub 重启后仍然如此。

### 1.4 伪代码

```text
# —— 数据 ——
guide.Parents                            []string   # 溯源：我的上级（可多个；顶层为空）
guide.Launch                             启动信息   # kind、profile、tools_policy、workspace
上级会话 metadata/session_topology.json             # 拓扑：下属会话表加里程碑清单
    Pointer{ID, SessionID(下级), Owner(上级), Grants, State, MilestoneID?, CreatedAt, UpdatedAt}
    Milestone{ID, Title, DependsOn[], Status}

# —— 派发前的里程碑闸门（agent 进程，读写自己的拓扑表）——
if 给了 milestone:
    m = 拓扑表里的这个里程碑（没有就按标题新建一条）
    if m 已结束 or 任一 DependsOn 未完成: 拒绝，"里程碑未就绪"

# —— 状态推导（hub）——
status(s) = running             if s 自己有在飞回合
          = awaiting_approval   if s 卡在审批上
          = pending             if ChildrenOf(s) 里有在跑的
          = idle
LRU 候选 = 在线会话里 Busy 为假的；subsession_alive 这条理由改从图索引取

# —— 派发（agent 进程里的 session_spawn）——
created  = hub.session.create{child: {...}}              # hub：写索引行与内存图边，不动任何会话目录
receipt  = hub.turn.on{session_id: created.id, input}    # hub：先按图把上级叫齐（本例上级在线），再拉起并投递
我的拓扑表追加 Pointer{SessionID: created.id, Owner: 我, State: active}
jobs.put(kind=subagent, handle=created.id, title)

# —— hub 图索引（内存；启动时扫描所有会话的拓扑表与溯源重建）——
ParentsOf(s)   = 溯源里的 parents
ChildrenOf(s)  = 拓扑表里 State 为 active 的行
WouldCycle(p, c) = 从 p 沿溯源向上走，会不会碰到 c

Start(target):                        # 深度优先：先上级，后自己
    if visited(target): return
    for p in ParentsOf(target): if !running(p): Start(p)
    wake(target)

Close(node):                          # 深度优先：先后代，后自己
    if visited(node): return
    for row in 拓扑表(node) where active:
        row.State = end                              # 写回 node 的会话目录（此时 node 的宿主已停，hub 是唯一写者）
        从 row.SessionID 的溯源里去掉 node
        if 溯源为空: Close(row.SessionID)
    archive(node)

authorizeHostTurn(conn, target):
    requester = hostRequesterOf(conn)
    requester ∈ ParentsOf(target) 才放行，否则 SESSION_NOT_FOUND

# —— 作业工具（backend/tool/registry，经端口落到 hub）——
job_send(handle, message): hub.turn.on{session_id: handle, input}      # 进程不在时触发 Start
job_output(handle, wait_ms?): 轮询 execution.subagent_list，返回状态与最近一轮的回复
job_kill(handle):  hub.turn.off{session_id: handle}
job_close(handle): hub.Close(handle)
# 挂载与每回合开始：作业表向 hub 发现结果对账，补齐自己拓扑表里缺的行
```

### 1.5 采用的设计模式

| 模式 | 解决什么问题 |
|---|---|
| 指针账本（归属方名下、追加式、可反查） | 与 Dot 同一套管辖模型；多个父方天然成立 |
| 两侧落盘 + 派生索引 | 每个会话自己持有拓扑与溯源；hub 只读，可随时重建 |
| 深度优先遍历（带已访问集） | 启动与关闭在无环图上语义明确，菱形结构不重复处理 |
| 解除边加引用计数 | 关闭一个父方不误伤仍有其他父方的会话 |
| 作业契约（既有） | 下级会话与后台 `bash` 同一张表、同一套动词 |
| 消费者定义的窄端口 + 装配处选实现 | 作业工具只认一个端口；agent 的实现走 hub 会话管理，dot 的实现走派工账本 |
| 角色装配表新增一个开关 | 一份工具实现，agent 与 dot 共用 |

### 1.6 需要改动的文件（分层清单，本节不排顺序）

- **存储**：新增 `store/pointer`（指针核，从 `store/dot/pointer.go` 下沉）；`store/dot/pointer.go` 改为引用指针核；新增 `store/sessiontopology`（下属会话表与里程碑清单的读写）；`store/internal/layout/layout.go`（guide 加溯源与启动信息、登记 `ModuleSessionTopology`）；`store/session/writescope.go`、`store/session_scan.go`。删除 `store/teamwork`。
- **契约** `contract/hub`：`session.go`、`board.go`、`hostevents.go`、`dot_dispatch.go`、`subsession.go`、`version.go`、`methods.go`。`contract/protocol/state.go`；`contract/dto/session_status.go`（加 `pending`）；`contract/dto` 里的 teamwork 类型（删）。
- **hub** `application/hub`：`agent_lineage.go`（删）→ `lineage.go`（新），新增 `session_graph.go`（图索引与遍历），`ports.go`，`reindex.go`。`application/hub/server`：`hostlink.go`、`methods.go`、`lru.go`、`lru_rpc.go`、`subagent_rpc.go`、`dot_dispatch_rpc.go`、`server.go`，新增 `lineage_sources.go`。`application/hub/units/sessionunit/eviction.go`。`boot/hubapp`：`hub_launch.go`、`hub.go`、`hub_reclaim.go`，新增下级启动 spec 的写入与按档案拉起。
- **作业契约** `backend/tool/registry`：`job_contract.go`、`job_verbs.go`、`job_tools.go`、`job_subagent.go`（删）、`router.go`。`backend/limit/policy` 三个文件。`kernel/prompt/assets/planact_harness.go`。
- **sessiond** `boot/shared/role_assembly.go`；`boot/sessiondapp`：`sessiond.go`、`sessiond_host.go`、`sessiond_assembly.go`，新增 hub 适配器与拓扑表写入；执行面文件按 §4.11 处理。
- **删除与改接** `backend/multiagent/teamwork`（整包删）；`kernel/board/projection.go` 的里程碑行改从拓扑表取；`gui/frontend/dist/agent-tree.js` 的里程碑节点改读拓扑表。
- **dot** `boot/dotsessiondapp`：新增账本适配器。`boot/sessiondapp/dot_steward_contract.go`。
- **application 读面**：`application/execution/{subagent.go,subagentview/coordinator.go,table/runtime.go}`、`application/session/{attach.go,viewstate/coordinator.go,cold/publish.go,draft_entry.go,history/attach_host.go,query/runtime.go}`、`application/assembly/{session_scope.go,service_assembler_session_cold.go,service_assembler_session_draft.go}`、`application/workspace/switch/workspace.go`、`gui/bridge_team.go`。
- **前端** `gui/frontend/dist`：§4.9 列出的文件，新增会话列表过滤模块。`tui/sidebar.go`、`tui/live_events.go`。
- **门禁** `e2e`：新增 `child_session_gate_test.go`、`lineage_role_sources_test.go`、`session_graph_test.go`；更新既有台账。

---

## 2 调研依据与架构

### 2.1 依据摘要

- **Dot 指针的形状**：`Pointer{ID, SessionID, WorkspaceID, Owner, Grants, State}`（`store/dot/pointer.go:85-94`）；状态 `active | end | orphan | session_gone`；操作 `start | continue | end | delete | share | revoke`；唯一判定链 `AuthorizePointerOp`（`:246`）。存储是 `dots/<owner>/dots_pointer.jsonl` 加折叠表（`store/dot/pointer_store.go:18-26`），`FindBySession` 反查、`ListForDot` 列下属。hub 经端口 `DotSessionPointers` 使用（`application/hub/dots.go:68-84`）。
- **作业契约现状**：`job_*` 在 `job_verbs.go:117-120` 注册，只认 `bt-*`；`job_list` 遇到子代理句柄直接跳过（`:172`）；`requireOwnedJobHandles`（`job_tools.go:149-165`）对子代理句柄报错。契约文字说"同一张登记表"，实现是两张表。
- **作业表是进程内的**：`async_exec.go:143,170`。下级会话比 agent 活得久，所以 board 行要能从 hub 重新发现。
- **hub 今天只会拉两种角色**：`boot/hubapp/hub_launch.go:169-184`。`Wake`（`application/hub/server/lru.go:323-381`）对下级会话同样走这条路，拉出一个不带父身份的顶层宿主。
- **父子投影只在内存**：`reindex.go:256-265` 保留 `IsSubsession`（来自 guide）但不重建 `Subsessions`；`MarkDormant`（`eviction.go:36-37`）清空父行投影；`host.subsession.exited`（`lru_rpc.go:341`）移除条目。
- **下级今天靠盯上级进程活着**：`subsession_parentwatch.go:66-106` 每秒复查父 PID，父没了自己退出；上级关机时 `reapSubsessions`（`sessiond_host.go:941-946`）统一收尸。
- **计划与派发绑在一起**：`backend/multiagent/teamwork/coordinator.go:25-30` 没有计划即报"先用 goal_plan"；`items.go:323-341` 派发先查计划与里程碑。
- **里程碑只在 teamwork 里有实现**：类型在 `contract/dto/teamwork_plan.go:30`，数据在 `store/teamwork`；项目看板的里程碑行也读它（`kernel/board/projection.go:32-33,85-86`），前端树的里程碑节点来自它（`gui/frontend/dist/agent-tree.js:109-120,147`）。删掉 teamwork 之后，里程碑必须另找承载。
- **会话列表的过滤在 hub**：`methods.go:223-231`。GUI 与 TUI 里 `is_subsession` 零引用；`protocol.SessionInfo`（`contract/protocol/state.go:1003`）没有这个字段。
- **状态词表里没有 pending**：会话状态只有 draft、idle、running、queued、awaiting_approval、archived、restoring（`contract/dto/session_status.go`）。状态事实由 hub 统一给出（`application/hub/server/session_status_facts.go:32,91`）。忙闲理由 `subsession_alive` 来自进程内计数（`application/hub/units/sessionunit/residency.go:381-383`），重启后不重建：`contract/hub/timeline.go:155-156` 明确把它排除在外，理由是子进程随上级宿主一起没了。下级改由 hub 管理之后这个理由不再成立。
- **宿主连接可以发请求**：`sessiond_host.go:408` 的 `register` 就是经 `h.client.Call` 发的；hub 的 `dispatch`（`server.go:669-701`）不按连接方向拦方法；回执由 `readLoop` 直接配对。唤醒类调用要用长超时（`driver/hubclient/client.go:290-293`）。
- **会话目录的模块头机制已存在**：`store/internal/layout` 的 `Head{ModuleID, CommitID, Checksum, Payload}`，按模块加锁、原子写；`ModuleTeamwork` 是先例。

### 2.2 图与遍历

```mermaid
flowchart BT
  G["祖父会话"]
  P1["上级会话 P1"]
  P2["上级会话 P2<br/>被授权的共同父方"]
  C["下级会话 C"]
  D["C 的下级 D"]
  D -->|"溯源"| C
  C -->|"溯源"| P1
  C -->|"被授权"| P2
  P1 -->|"溯源"| G
  P2 -->|"溯源"| G
  G -. "拓扑表：P1、P2" .-> P1
  P1 -. "拓扑表：C" .-> C
  C -. "拓扑表：D" .-> D
```

实线是溯源（下级 → 上级），虚线是拓扑表（上级 → 下级）。关闭 P1：解除 P1 → C，C 还有 P2，不关；关闭 P2：C 的溯源为空，递归关闭 C，再关闭 D。

这张图只画会话之间的关系。dot 与 agent 之间是另一套关系（Dot 指针：一个拥有者加若干被授权方，是图），不并进来。

图里画了四层，是为了说明算法按任意深度工作。当前下级不能再有下级（`NestingGate`），实际只有两层：上级会话与它的下级。

### 2.3 包级架构图

```mermaid
flowchart TB
  subgraph contract["contract 零依赖"]
    HUB["contract/hub<br/>SessionCreateParams.Child<br/>v34"]
    PROTO["contract/protocol<br/>SessionInfo.IsSubsession"]
  end
  subgraph store["store"]
    CORE["pointer<br/>指针核：词表、规整、折叠、判定链"]
    DOTP["dot/pointer_store.go<br/>Dot 会话指针账本"]
    SP["sessiontopology<br/>下属会话表与里程碑"]
    LAYOUT["internal/layout<br/>guide 的 parents 与 launch<br/>ModuleSessionTopology"]
  end
  subgraph apphub["application/hub"]
    GRAPH["session_graph.go<br/>图索引、Start、Close、WouldCycle"]
    LINEAGE["lineage.go"]
    REINDEX["reindex.go"]
  end
  subgraph hubsrv["application/hub/server"]
    SRV["session.create / turn.on / turn.off<br/>session.list / execution.subagent_list"]
  end
  subgraph hubapp["boot/hubapp"]
    LAUNCH["按档案拉起"]
    LEDGER["派工账本"]
  end
  subgraph registry["backend/tool/registry"]
    JOBS["session_spawn / job_send<br/>job_list / job_output / job_kill / job_close"]
    PORT["ChildSessions 端口"]
  end
  subgraph sessiond["boot/sessiondapp"]
    ADPT["hub 适配器"]
    TOPO["拓扑表写入"]
    CHILD["下级会话常驻"]
  end
  subgraph dots["boot/dotsessiondapp"]
    DADPT["账本适配器"]
  end
  DOTP --> CORE
  SP --> CORE
  SP --> LAYOUT
  JOBS --> PORT
  PORT --> ADPT
  PORT --> DADPT
  ADPT --> SRV
  TOPO --> SP
  DADPT --> LEDGER
  SRV --> GRAPH
  SRV --> LAUNCH
  REINDEX --> SP
  GRAPH --> LAYOUT
```

### 2.4 时序图

派发：

```mermaid
sequenceDiagram
  participant M as agent 进程
  participant S as hub
  participant G as 图索引
  participant K as 下级会话进程
  M->>S: session.create{child}（宿主连接）
  S->>G: 记边 我 → 新会话
  S-->>M: 新会话行
  M->>S: turn.on{session_id, input}
  S->>G: Start：上级都在线
  S->>K: 拉起（--role=subsession --parent-upid --spec）
  K->>K: 首次启动，把溯源与启动信息写进自己的档案
  K->>S: host.register 带 Parent
  S->>K: host.deliver
  S-->>M: accepted
  M->>M: 自己的拓扑表追加一行
```

续跑（下级进程不在，上级也已休眠）：

```mermaid
sequenceDiagram
  participant M as agent 进程
  participant S as hub
  participant G as 图索引
  participant P as 上级的上级
  participant K as 下级会话进程
  M->>S: turn.on{session_id: 下级}
  S->>G: Start(下级)：上级在线
  S->>K: Wake 按档案拉起
  K->>S: host.register
  S->>K: host.deliver
  Note over S,K: 若上级不在线，Start 先递归唤醒 P，再回到 M，最后才是 K
```

重启恢复：

```mermaid
sequenceDiagram
  participant S as hub 启动
  participant D as store 扫描
  participant G as 图索引
  S->>D: 扫每个会话目录
  D-->>S: guide 的 parents 与 launch、拓扑表
  S->>G: 两侧取并集建图，逐边核对
  S->>S: 不一致的边记日志，以拓扑表为准
```

---

## 3 现状与缺陷

### 3.1 现状结构

- **派活在上级进程里**：`subagents_*` 把活变成上级进程内的后台作业（`bs-*` / `bteam-*`），由上级 sessiond 自己起子进程、等它退出、读回记录。派发必须先有计划。
- **hub 只有内存投影**：子进程注册时进上级会话索引行的 `Subsessions`，冷启动不重建。
- **v33 加了四个自报字段**，全仓只有 Dot 派工工具在发其中一个。
- **两套作业表**：后台 `bash` 走 `job_*`，子代理走 `subagents_*`。
- **Dot 那一侧已经有指针模型**（拓扑表、反查、判定链），下级会话这一侧没有对应物。

### 3.2 编号缺陷表

| # | 现象 | 根因（文件:行） | 能证明它的红测 |
|---|---|---|---|
| D1 | 「详细对话查看」点击抛 `ReferenceError` | `gui/frontend/dist/app.js:3747`；`:12-16` 没导入 | `app-imports-resolved.test.mjs` |
| D2 | `go vet ./...` 红、`go test ./tui/` 编译失败 | `tui/queue_edit_test.go:92` | `go vet ./...` |
| D3 | 任意网页无需手势即可让 agent 跑回合 | `page-web.js:155`；`app.js:2061-2069`、`:8144-8153` | `page-web.test.mjs` |
| D4 | URL 白名单不排除宿主自身源；回传不校验 origin | `page-web.js:37-48`、`:150` | `page-web.test.mjs` |
| D5 | 非 driving 动作不限流 | `embed-bridge.js:63` | `embed-bridge.test.mjs` |
| D6 | `ask-agent` 与回车不是同一条链 | `app.js:8144-8153`；`composer-input.js:78-79` | `web-action-bridge.test.mjs` |
| D7 | v33 父链零生产调用方、不落盘 | `application/hub/reindex.go:256-265`；`driver/hubclient/session.go:31-37` | `contract/hub` 反射用例 |
| D8 | 宿主连接上的 `turn.on` 不带字段就跳过校验 | `hostlink.go:308`、`:331-340` | `lineage_rpc_test.go` 矩阵 |
| D9 | 配额没接线 | `methods.go:314-319`；`server.go:135-138` | 配额接线用例 |
| D10 | 派工建档与 `session.create` 重复 | `dot_dispatch_rpc.go:161-176` | 建档原语源码门禁 |
| D11 | 孤立模块与只剩定义的控制器 | `explorer-pages.js` 等三个零导入 | `dist-module-reachability.test.mjs` |
| D12 | 内联 CSS 不在门禁扫描范围 | `page-files.js:50` 等 | 模块级 CSS 门禁 |
| D13 | 文档与代码不一致 | 见 §4.12 | 人工核对 |
| D14 | `subagents_close` 对 `bteam-*` 不归档却写已归档 | `runtime_subagent_manage.go:197-209` | 随执行面删除 |
| D15 | hub 把下级会话按顶层角色拉起 | `boot/hubapp/hub_launch.go:169-184`；`lru.go:357-361` | `TestWakeLaunchesChildWithChildRole` |
| D16 | 下级一进程一活，没有续跑形态 | `boot/sessiondapp/sessiond.go:608-616`、`:627-652` | 「无 task 启动的下级接受两次投递」 |
| D17 | 父子关系不落盘、只有上级一侧的内存投影 | `eviction.go:36-37`；`reindex.go:256-265`；`lru_rpc.go:341` | `TestGraphIndexSurvivesReindex` |
| D18 | 子代理作业与后台作业两张表、两套管理工具 | `job_verbs.go:13-14`、`:172`；`job_tools.go:149-165` | `job_list` 对下级句柄不再报错 |
| D19 | 追问由上级进程代跑；临时派发的下级无法追问 | `runtime_subsession_spawner.go:74-89`；`runtime_subagents_tools.go:261` | `job_send` 之后 hub 收到对该下级的 `turn.on` |
| D20 | 派发必须先有计划或工作项 | `coordinator.go:25-30`；`items.go:323-341` | 「不带计划派发并跑完」 |
| D21 | 会话列表在 hub 剔除下级；前端零过滤 | `methods.go:223-231` | `TestSessionListKeepsChildRows` |
| D22 | 下级完工后没有读结果与等待的通道 | `boot/hubapp/hub_dot_dispatch.go:36-38` | `job_output{wait_ms}` |
| D23 | 代理树读上级进程内存树，与 hub 脱节 | `agent-tree.js:12-13`；`contract/protocol/state.go:361-363` | 树的数据源门禁 |
| D24 | 下级靠盯上级进程 PID 活着；上级一收机就统一收尸 | `subsession_parentwatch.go:66-106`；`sessiond_host.go:941-946` | 「上级宿主消失后下级仍在跑」 |
| D25 | 启动与关闭不看图：拉下级不拉上级，关上级时下级的归宿无人管 | `hostlink.go:381-386`；`methods.go` 的删除路径无级联 | `session_graph_test.go` 的四条遍历用例 |
| D26 | 下级会话这一侧没有指针模型，管辖判据无持久依据 | `application/hub/agent_lineage.go` 整文件 | `TestBothSidesStayConsistent` |
| D27 | 上级在等下级时状态显示为空闲；`subsession_alive` 重启后丢失 | `contract/dto/session_status.go`（没有 pending）；`contract/hub/timeline.go:155-156` | `TestParentWithRunningChildrenIsPendingAndNotEvictable`；`TestSubsessionAliveSurvivesReindex` |
| D28 | 计划、成员、工作项、派发绑成一个后端，拆不开也换不掉 | `backend/multiagent/teamwork` 整包；`store/teamwork` | 删除后的零引用门禁 |

### 3.3 缺陷与步骤的对应

| 步骤 | 覆盖的缺陷 |
|---|---|
| S0 | D2 |
| B1 | D7 |
| B2 | D17、D25、D26 |
| B3 | D15 |
| B4 | D8、D9、D10、D21、D27 |
| B5 | D16、D24 |
| B6 | D18、D19、D20、D22 |
| B8 | D21、D23 |
| B9、B10 | D14、D28 |
| F1 | D1 |
| F2 | D3–D6 |
| F3 | D11 |
| F4 | D12 |
| B11 | D13 |

### 3.4 现状：agent 如何管理 subagent

> 术语：只说 subagent。teammate、subsession、fork 出来的子会话都是它的实现名。

一句话：**主 agent 用一套工具管理 subagent：先把活写成计划，再把活派出去变成上级进程里的后台作业；每个 subagent 是一个独立的子会话，由上级 sessiond 拉起一个子进程跑一回合，上级进程等它退出、读回它写的记录。hub 只做登记簿和路由。**

| 阶段 | 工具 | 实际发生什么 | 证据 |
|---|---|---|---|
| 排计划 | `goal_plan`、`goal_milestone`、`goal_work`、`goal_item` | 声明成员、里程碑、工作项 | `backend/multiagent/teamwork/tool_shapes.go:17-31` |
| 派活 | `subagents_dispatch`；带 item 或 `subagent_dispatch` | 登记作业并立刻返回句柄 | `backend/engine/assemble/runtime_subagents_tools.go:104-180` |
| 起子进程 | 自动 | 上级 sessiond 自己拉起，一个进程只跑一回合 | `boot/sessiondapp/subsession_spawn.go:501-520` |
| 追问 | `subagents_send`（要 role 加 item） | 上级进程内部就地跑完 | `runtime_subsession_spawner.go:74-89` |
| 验收 | `subagents_settle`、`subagent_accept`、`subagent_fail` | 给工作项写验收结论 | `runtime_subagents_tools.go:389-399` |
| 终止、归档 | `subagents_kill`、`subagents_close` | kill 取消整批；close 对两类句柄不对称（D14） | `runtime_subagent_manage.go:192-212`、`:262-298` |

与后台 `bash` 以及目标的对照：

| | 后台 `bash` | subagent（现状） | subagent（目标） |
|---|---|---|---|
| 工具 | `bash_bg` | `subagents_dispatch` | `session_spawn` |
| 执行体 | agent 进程的子进程 | 上级 sessiond 起的子进程，一回合一个 | hub 拉起的会话进程，常驻 |
| 进程控制在哪 | agent 的 board（`job_*`） | 上级进程内的作业表（`subagents_*`） | agent 的 board（`job_*`） |
| 关系记在哪 | 不需要 | 上级进程内存树加 hub 内存投影 | 上级的拓扑表加下级的溯源，两侧落盘 |
| 派发前要不要计划 | 不要 | 要 | 可选 |

### 3.5 现状对照：dot 管 worker

Worker 是普通的顶层工程会话，由 hub 建档、拉起并投首回合；自己不知道被谁派。结果只以状态回到派工账本。

| 管理动作 | dot 管 worker（现状） | 目标（agent 与 dot 相同） |
|---|---|---|
| 观察 | 只有账本状态 | `job_list` |
| 结果 | 输出引用恒为空 | `job_output` |
| 追问 | 只有撞权限墙时的 `dot_resume_worker` | `job_send` |
| 停止、归档 | `dot_cancel_dispatch` 级联刹停；无归档 | `job_kill`、`job_close` |
| 关系记在哪 | 账本；v33 的内存字段 | dot：账本不变；agent：拓扑表 |

### 3.6 删除清单与保留清单

来源：2026-12-12 的只读盘点。整套约 105 个非测试文件、2.28 万行，另有约 2.5 万行测试。**teamwork 整个删除**；里程碑改由上级会话的拓扑表承载。

**删除：**

| 组件 | 位置 | 行数 | 废止时的约束 |
|---|---|---|---|
| 团队编排域（整包） | `backend/multiagent/teamwork` | 5462 | 调用方只有 assemble 与 `boot/sessiondapp` |
| 团队计划账本 | `store/teamwork` | 604 | 另有 `boot/hubapp`（回收）与 `internal/host/runtime_narrow_ports.go` 在用，先改接再删 |
| fork 执行编排 | `backend/tool/fork` | 656 | 只被 assemble 与 `multiagent/subagent` 引用 |
| 派发端口 | `application/workstream`、`internal/host/workstream_ports.go` | 263 | 只在 `boot/sessiondapp/sessiond_assembly.go:391-395` 构造 |
| 子代理会话与树（进程内那套） | `backend/multiagent/subagent` | 2955 | 调用方只有 assemble 与 `boot/sessiondapp` |
| 子代理作业登记 | `backend/tool/registry/job_subagent.go` | 171 | 调用方只有 assemble |
| 起子进程与收尸 | `boot/sessiondapp/subsession_spawn.go`、`subsession_parentwatch.go`、`subsession_readback.go`、`subsession_progress.go`、`subsession_scene_tool_events.go` | 1873 | 引用都在 `boot/sessiondapp` 内 |
| 子侧记录、详情与团队装配 | `boot/sessiondapp/sessiond_record.go`、`sessiond_subagent_detail.go`、`hub_session_resetter.go`、`teamwork_assembly.go` | 895 | 同上 |
| 装配胶水 | `backend/engine/assemble` 的 `runtime_subagent*.go`、`runtime_subsession_spawner.go`、`runtime_teamwork*.go`、`workunit_*.go`、`teamwork_job_*.go` 等 32 个文件 | 6499 | 读面被 application 层直接调用 |
| 单元记录存储 | `store/workunit` | 479 | `backend/workunit` 与 `backend/tool/worktree` 在用，只删记录部分 |
| teamwork 工具 | `goal_plan`、`goal_work`、`goal_item`、`goal_join`、`goal_close`；`subagent_dispatch`、`subagent_message`、`subagent_context`、`subagent_items`、`subagent_accept`、`subagent_fail`、`subagent_recover`；`subagents_*` 七个 | — | `goal_milestone` 这个名字留下，语义收窄（见下） |

**保留：**

- **subagent 这个模型**：下级会话是作业契约里的一个执行体类别，由 hub 建档、拉起、投递，关系记在会话指针里。`backend/multiagent/subagent` 里进程内的树与会话工厂属于被替换的实现，不保留。
- **里程碑机制**：搬到上级会话的拓扑表（里程碑清单加指针行上的 `MilestoneID`）。代理树的"里程碑"一层照旧；`session_spawn{milestone}` 可选。
- `goal_begin` / `goal_update` / `goal_status` / `goal_done`（会话自己的目标跟踪）、`read_batch`（批量读作业）、`agent_*`（Agent Profile 管理）。
- `backend/workunit` 里被工具注册表、worktree、telemetry 共用的声明。

**里程碑搬家后的改接点：**

- 工具：`goal_milestone` 收窄为"在上级会话的拓扑表里增改里程碑"，不再要求先有计划，也不再有成员与工作项。
- 闸门：`session_spawn{milestone}` 派发前在上级进程里查里程碑是否就绪（没结束、依赖的里程碑都已完成）。
- 项目看板：`kernel/board/projection.go` 的里程碑行（`:16,85-86`）改从拓扑表取，取不到就不落这一行。
- 前端：`agent-tree.js` 的里程碑节点（`:109-120,147`）改读拓扑表里的里程碑清单与指针行。

application 层直接调用旧树的位置（删除前必须先改读 hub）：`ClearSubagentTree` 八处、`SubAgentTree()` 三处、`SubagentTreeEvents()` 一处、`RestoreSubagentAnchors` 三处、`ResumeInterruptedSubagents` 一处、`ReclaimSubsession` 三处（逐处清单见第三版 §3.6）。

前端读 `runtime.subagent_tree` 的位置：`agent-tree.js:12`、`page-subagent.js:74`、`page-status.js:141-246`、`right-overview.js:132`、`activity-status.js:95-130`、`subagent-graph.js:164,309,353`、`protocol.js:323`、`snapshot-shape.js:24`、`plan-dsl.js:992`、`app.js:1639-1731,3604,4463`。


---

## 4 里程碑与测试

### 4.0 依赖向与修改顺序

依赖方向：**绿基线 → 设计文档 → 契约 → 存储 → hub → 子宿主 → 作业工具 → dot → 前端 → 切换 → 删除 → 批量运维 → 文档 → 真机验收。**

后端线（B1–B7）与前端线（F1–F4）文件互斥，可以并行；两线在 B8 汇合。

```mermaid
flowchart TD
  S0["S0 修 TUI 测试桩"] --> S1["S1 设计文档入库"]
  S1 --> B1["B1 契约 v34"]
  B1 --> B2["B2 指针核下沉与会话指针"]
  B2 --> B3["B3 hub 按档案拉起下级"]
  B3 --> B4["B4 hub 图判据与列表"]
  B4 --> B5["B5 下级会话常驻"]
  B5 --> B6["B6 作业契约统一"]
  B6 --> B7["B7 dot 接入同一套工具"]
  S1 --> F1["F1 详细对话查看"]
  F1 --> F2["F2 内置浏览器安全"]
  F2 --> F3["F3 清孤立并重复"]
  F3 --> F4["F4 CSS 门禁补盲"]
  B7 --> B8["B8 前端过滤与代理树"]
  F4 --> B8
  B8 --> B9["B9 切换"]
  B9 --> B10["B10 删除执行面与 teamwork"]
  B10 --> B11["B11 文档同步"]
  B11 --> B12["B12 真机验收"]
```

| 序 | 步骤 | 前置 | commit 主题 |
|---|---|---|---|
| S0 | 修 TUI 测试桩 | 无 | `test(tui): implement QueueCommit on the queue edit fake` |
| S1 | 设计文档入库 | 无 | `docs: session pointer graph and hub service discovery plan` |
| B1 | 契约 v34 | S0、S1 | `feat(contract): replace the v33 lineage fields with child session registration (v34)` |
| B2 | 指针核下沉；会话指针与图索引 | B1 | 两个 commit，见 §4.4 |
| B3 | hub 按档案拉起下级 | B2 | `feat(hubapp): launch child sessions with the child role` |
| B4 | hub 图判据与列表 | B3 | `feat(hub): judge host turns by the session graph and stop hiding child rows` |
| B5 | 下级会话常驻 | B4 | `feat(sessiondapp): run child sessions resident under hub management` |
| B6 | 作业契约统一 | B5 | `feat(registry,sessiondapp): manage child sessions through the job contract` |
| B7 | dot 接入同一套工具 | B6 | `feat(dotsessiondapp): manage dispatch workers through the job contract` |
| F1 | 修「详细对话查看」 | S0、S1 | `fix(gui): import requestPage for the subagent detail page` |
| F2 | 内置浏览器安全 | F1 | `fix(gui): gate the web action bridge to loopback and route ask-agent through the composer` |
| F3 | 清孤立、并重复 | F2 | `refactor(gui): delete orphaned modules and collapse duplicate page helpers` |
| F4 | CSS 门禁补盲 | F3 | `test(gui): bring inline module CSS under the constitution gates` |
| B8 | 前端过滤与代理树 | B7、F4 | `feat(gui,tui): filter child sessions client side and source the agent tree from the hub` |
| B9 | 切换 | B8 | `feat(sessiondapp): stop installing the in-process dispatch system` |
| B10 | 删除执行面与 teamwork | B9 | 分五批，见 §4.11 |
| B13 | 批量子会话派发与批量运维 | B10 | 分批，见 §4.15（B10 之后、B11 之前） |
| B11 | 文档同步 | B10、B13 | `docs: sync session graph, web bridge and page system docs` |
| B12 | 真机验收 | B11 | 无提交 |

### 4.1 S0：修 TUI 测试桩

- **独占文件**：`tui/queue_edit_test.go`。
- **改动**：给 `queueFakeApp` 补 `QueueCommit`；加编译期断言 `var _ port.Queue = (*queueFakeApp)(nil)`。
- **红 → 绿**：`go vet ./...` 由红转绿。

### 4.2 S1：设计文档入库

- **做什么**：本方案入库；`docs/2026-12-11-a2a-agent-actions/plan.md` 标"已被取代"；`docs/README.md` 加索引行。
- **验收**：相对链接都存在；§6.4 的裁决项有结论后才进入 B1。

### 4.3 B1：契约 v34

- **独占文件**：`contract/hub/{board.go,session.go,hostevents.go,dot_dispatch.go,subsession.go,version.go}` 及测试。
- **改动**：
  1. 删除 v33 的四个字段：`SessionEntry.ParentSessionID`、`SessionCreateParams.ParentSessionID`、`TurnOnParams.RequesterSessionID`、`DotDispatchCreateParams.OwnerSessionID`。
  2. `SessionCreateParams` 增加 `Child *ChildLaunchParams{Kind, Title, Profile, ToolsPolicy, Workspace, Persistence, MilestoneID?}`。出现即表示"作为调用方的下级建档"；上级是谁不从参数取，hub 从连接身份取。
  3. `SubagentListResult` 的条目补上 board 需要的字段：会话 ID、标题、状态、最近一轮的终态、所属的里程碑。
  4. `contract/dto/session_status.go` 加 `SessionStatusPending`；状态词表仍然只有契约里这一份。
  5. `ProtoVersion` 改 34；`read_test.go` 的 `previous` 改 33。
- **先红后绿**：`contract/hub/lineage_retired_test.go` 用反射断言四字段不存在、`Child` 存在、版本为 34、带旧键的帧能解码。

### 4.4 B2：指针核下沉；会话指针与图索引

**领域归属**：会话指针属于会话域，是独立的聚合（"谁管辖哪条会话"），不塞进会话结构体，与 Dot 指针同一条纪律。不变量：无环；一条边两侧都有记录且状态一致；指针状态只在封闭词表内。

**B2-1 指针核下沉**（纯搬迁，行为零变化）

- **独占文件**：新增 `store/pointer/pointer.go`（由 `store/dot/pointer.go` 下沉，原文件删除）；`store/dot`、`boot/hubapp/hub_dot_sessions.go` 的调用点；相关测试。
- **落位说明**：指针核不放 `store/internal/`。Go 的 internal 规则只允许 `store/...` import，而板侧 `boot/hubapp` 必须直接引用判定链且不许留转发层，所以它必须是 `store/pointer`；仍按机制包对待（只依赖标准库与 `store/root`，不 import 根 `store`、领域包、Application、Backend）。
- **改动**：把 `Pointer`、状态与操作词表、`JurisdictionError`、`Normalize*`、`FoldPointers`、`AuthorizePointerOp` 原样移到指针核；`store/dot` 与调用点直接引用指针核，不留转发层。
- **验收**：`go test ./store/dot/... ./boot/hubapp/... ./application/hub/... -count=1` 逐字保持绿；`grep -rn "func AuthorizePointerOp" store` 只有一处。

**B2-2 会话指针与图索引**

- **独占文件**：新增 `store/sessiontopology/`；`store/internal/layout/layout.go`、`store/session/writescope.go`、`store/session_scan.go`；`application/hub/ports.go`、`reindex.go`，新增 `application/hub/session_graph.go`；`boot/hubapp/hub.go` 的装配点。
- **改动**：
  1. guide 增加可选块：`Parents []string`（溯源）与 `Launch`（启动信息），全部 `omitempty`。
  2. 模块头 `ModuleSessionTopology`：上级会话的下属会话表，一行一条指针核的 `Pointer`，指针行带一格 `MilestoneID`；同一份头里还有一份里程碑清单（标题、依赖、状态）。
  3. `ScannedSession` 带上溯源、启动信息与拓扑表。
  4. `application/hub` 定义窄端口 `SessionTopology{ListTopo, ReadProvenance, WriteTopo}`，实现在 `store/sessiontopology`，装配处注入。
  5. `session_graph.go`：内存图索引、`ParentsOf`、`ChildrenOf`、`WouldCycle`、`Start`、`Close`。遍历只依赖这两个读法，不认识存储细节。
  6. `Reindex` 扫描两侧并取并集建图；逐边核对，不一致的记日志并以拓扑表为准。
- **先红后绿**（`application/hub/session_graph_test.go`）：
  1. `TestGraphIndexSurvivesReindex`：盘上写好上级的拓扑表与下级的溯源，`Reindex` 之后 `ParentsOf` 与 `ChildrenOf` 正确。
  2. `TestStartWakesAncestorsFirst`：三级都休眠，启动最下级，唤醒顺序是祖父、上级、下级。
  3. `TestStartVisitsDiamondOnce`：菱形结构里每个节点只唤醒一次。
  4. `TestCloseCascadesDepthFirst`：关闭上级，后代先于上级结束。
  5. `TestCloseWithSharedChildKeepsItUntilLastParent`：关闭 P1，C 仍 active 且溯源只剩 P2；关闭 P2，C 被关闭。
  6. `TestWouldCycleRefusesAncestorEdge`。
  7. `TestBothSidesStayConsistent`：经建档路径产生的边两侧都有；模拟一侧写失败，下次对账补齐。
- **跨实现一致性**：同一份指针输入分别经 Dot 指针与会话指针跑判定链，结论必须相同（AGENTS §8.6）。
- **落地记录（2026-12-12）**：`boot/hubapp` 的装配落在既有的 `hub.go` 与 `hub_index.go`，没有新建文件——M10 门禁只许收缩，禁止生产代码新增 import 根 `store` 的文件，而装配面必须持有 `*store.Stores`。`store/sessiontopology` 未进入二进制闭包（棘轮数值不变）。`store/session/writescope.go` 无需改动（溯源的读改写在 `layout.UpdateGuide` 的档案锁内完成）。

### 4.5 B3：hub 按档案拉起下级

- **独占文件**：`application/hub/server/lru.go`、`boot/hubapp/hub_launch.go`，新增 `boot/hubapp/hub_child_launch.go`。
- **改动**：
  1. `Wake` 之前先走 `Start`：上级不在线的先递归唤醒。
  2. `buildLaunchCommand` 增加第三个分支：行是下级会话时角色取 `subsession`，追加 `--kind`、`--parents`、`--profile` 等装配参数，以及按档案写的启动 spec（沿用 `boot/hostspec.Spec`，`Task` 留空）。下级首次启动时按这些参数把自己的溯源与启动信息写进档案。
  3. Agent Profile 的解析复用 `backend/engine/agentprofile` 的 `ResolveForDispatch`。
- **先红后绿**：`TestWakeLaunchesChildWithChildRole`（当前红：`--role=session`）。表驱动再钉三种反例：无溯源的顶层会话逐字不变、Dot 会话逐字不变、档案里的 profile 不存在时显式失败。
- **落地记录（2026-12-12）**：下级启动分支在 `boot/hubapp/hub_launch.go`（`buildChildLaunchCommand` / `writeChildSpec`）；父 UPID 取图里第一个在线的上级宿主（`Wake` 的 `Start` 已把它们叫齐），无上级在线或无溯源时显式失败。`agentprofile` 新增 `ResolveBuiltinDir`（由 `boot/sessiondworkerapp` 下沉，单一实现），hub 与 Worker 工具面共用。`infra/sessiond` 新增 `--parents`（`SessiondOptions.Parents`）供 B5 写档案；B3 只带参数，不写溯源。

### 4.6 B4：hub 图判据与列表

- **独占文件**：`application/hub/agent_lineage.go`（删）→ `lineage.go`（新）；`application/hub/server/{hostlink.go,methods.go,dot_dispatch_rpc.go,server.go,subagent_rpc.go}`，新增 `lineage_sources.go`；`boot/dotsessiondapp/sessiond_dot_dispatch.go`；`boot/hubapp/hub.go`、`hub_reclaim.go`。
- **改动**：
  1. `lineage_sources.go`：`hostRequesterOf(conn)`（只认已注册的宿主连接）；两个拓扑源（普通会话 → 图索引；Dot 管家会话 → 派工账本）；`authorizeHostTurn`。内核不出现角色名。
  2. `handleTurnOn` 与 `handleTurnOff` 恢复 `connState` 形参并过判据。拒绝沿用 `ErrCodeSessionNotFound`。
  3. `handleSessionCreate` 实现 §1.4 的建档：校验调用方、嵌套闸门、每父配额（新选项 `ChildSpawnMaxPerParent`，在 `boot/hubapp` 从配置接线）、`WouldCycle`、写索引行与内存图边。hub 不写任何会话目录。
  4. `rootSessionEntries` 不再剔除 `IsSubsession`；下级会话行不参与空草稿裁剪。
  5. 删除父会话走 `Close` 的深度优先遍历。`hub_reclaim.go` 的归属判定从"计划成员"改为图索引。
  6. `spawnDispatchWorker` 与 `handleSessionCreate` 的建档并入同一个原语。
  7. 状态事实加 `pending`：上级自己没有在飞回合、图索引里它名下有在跑的下级时给出 `pending`；优先级在 `running` 与 `awaiting_approval` 之后。`subsession_alive` 这条忙闲理由改从图索引取，`Residency.Reasons` 不再读进程内计数。
- **先红后绿**（`application/hub/server/lineage_rpc_test.go`）：`TestHostConnectionMayTurnOnOwnChild`、`TestHostConnectionCannotTurnOnStranger`、`TestChildConnectionCannotDriveAnySession`、`TestFrontendConnectionTurnOnUnchanged`、`TestDotMasterConnectionMayTurnOnLedgerWorker`、`TestTurnOffUsesSameLineageJudgment`、`TestChildCreateRefusedForChildConnection`、`TestChildSpawnQuotaIsWired`、`TestSessionListKeepsChildRows`、`TestParentDeleteCascadesDepthFirst`、`TestParentWithRunningChildrenIsPendingAndNotEvictable`、`TestSubsessionAliveSurvivesReindex`；`e2e/lineage_role_sources_test.go` 的 `TestLineageSourcesCoverAssemblyRoles`。
- **落地记录（2026-12-12）**：判据在 `lineage_sources.go`（两个拓扑源：会话图 + Dot 派工账本）；`ChildSpawnMaxPerParent` 已进 `hubsrv.Options`，出厂值 8，配置键随 B11 补。删除级联走 `Graph.Close`，每个后代复用 `deleteSessionRows`（淘汰 → 删数据 → 移除索引行）。**本批未做、留给后续批次的两条**：`hub_reclaim.go` 的归属判定仍按团队计划成员（teamwork 仍在，B10 改接图索引）；`spawnDispatchWorker` 与 `handleSessionCreate` 的建档尚未并成一个原语。
- **旧测试翻新**：`application/hub/server/server_test.go` 的 `TestSessionListExcludesRegisteredSubsessionWithArbitraryID` 改写为 `...Keeps...`（旧口径被 E11 反转）。

### 4.7 B5：下级会话常驻

- **独占文件**：`boot/sessiondapp/{sessiond.go,sessiond_host.go,sessiond_assembly.go}`、`boot/shared/{role_assembly.go,sessiond.go}`、`application/hub/server/lru_rpc.go`、`application/hub/units/sessionunit/` 的忙闲记账。
- **改动**：
  1. 下级会话全部由 `host.deliver` 驱动，不再走"一进程一活"的 handed-turn 路径。
  2. 下级首次启动时把溯源与启动信息写进自己的档案。
  3. 下级不再监视上级进程 PID；上级关机也不再统一收尸。上级宿主异常消失时下级继续跑。
  4. 上级进程在派发后向自己的拓扑表追加指针行，并把变更上报 hub。
  5. 上级在等下级时状态为 `pending`，并且不在 LRU 候选里；判据从图索引取，hub 重启后仍然成立。下级运行期间上级必须在线，与启动遍历的语义一致。
- **先红后绿**：「无 task 启动的下级接受两次投递」；「上级宿主消失后下级仍在跑」；「上级首次启动后档案里有溯源」；「拓扑表追加后 hub 的图索引立即可见」。
- **落地记录（2026-12-12）**：hub 拉起的下级 spec 不带 `Task`，`serveHost` 直接进 `host.Serve()` 收件循环，已天然支持多次 `host.deliver`（步骤 1 的形态成立）；新增 `sessiond_provenance.go` 在装配后、首条记录前写溯源（`--parents` 加启动信息，纯函数 `provenanceFromLaunch` 有用例），并在 `--parents` 非空时跳过父进程监控（步骤 3）。步骤 4 由 `SubsessionSpawnerOptions.OnChildSpawned` → `recordChildPointer` → `AppendPointerIn` 落地（同一 child 幂等）；B6 的 `session_spawn` 复用同一写入口。真机验证（上级被淘汰后下级仍在跑、重启后档案有溯源）留给 B12。

### 4.8 B6：作业契约统一

- **领域归属**：作业契约在 `backend/tool/registry`；"我名下有哪些下级"的判据在 hub 的图索引。registry 只认端口。
- **独占文件**：`backend/tool/registry/{job_contract.go,job_verbs.go,job_tools.go,router.go}`，删除 `job_subagent.go`；新增 `backend/tool/registry/child_sessions.go`；`boot/sessiondapp/child_sessions_hub.go`；`boot/shared/role_assembly.go`；`backend/limit/policy/{decls.go,policy.go,policy_shell.go}`；`kernel/prompt/assets/planact_harness.go`。
- **改动**：
  1. registry 定义端口 `ChildSessions{Spawn, Send, List, Output, Stop, Close}`。
  2. 新增 `session_spawn`，与 `bash_bg`、`read_batch` 并列，受同一个 async 开关。可选参数 `milestone`：给了就把里程碑 ID 写进指针行，下级挂在里程碑下；派发前在上级进程里过里程碑闸门。
  3. 新增 `job_send`：只对下级会话类作业有效。
  4. `job_*` 接受下级会话句柄；删除跨表拒绝与跳过。`job_output` 对下级会话类增加可选的 `wait_ms`（上限 30 秒）。
  5. 挂载与每回合开始时，作业表向端口对账，重建作业行并补齐拓扑表里缺的行。
  6. 装配表新增 `RegisterChildSessionTools`；`session` 角色置 true。
  7. 权限：`session_spawn` 与 `job_send` 进委派面名单。审批只在委派面问一次。
  8. **里程碑搬家**：`goal_milestone` 这个工具名保留，语义收窄为在上级会话的拓扑表里增改里程碑（标题、依赖、状态），不再要求先有计划，也不再有成员与工作项。
- **先红后绿**：
  1. `job_list` 对下级句柄不再报错。
  2. 「不带计划派发一个下级并跑完」。
  3. 「带里程碑派发，下级挂在里程碑下；它依赖的里程碑没完成时被拦住」。
  4. `job_send` 之后 hub 收到对该下级的 `turn.on`，上级进程内没有多跑一轮。
  5. `job_output{wait_ms}` 在下级回合结束后返回终态与回复。
  6. 「回合进行中经宿主连调用 hub 不死锁」。
  7. 「不带里程碑派发，不产生里程碑」。
  8. 「`goal_milestone` 不需要先有计划」。
- **落地记录（2026-12-12，B6-1 registry 批）**：端口 `ChildSessions` 与 `Milestones` 在 `backend/tool/registry/child_sessions.go`；`Deps` 增 `RegisterChildSessionTools`/`ChildSessions`/`Milestones`；`session_spawn`/`job_send` 与 `job_output{wait_ms}`（夹取 0–30000）落地，跨表拒绝与 subagent 跳过已删（旧口径用例改写为「未登记句柄报错 + 已登记子代理句柄可管理」）。对账入口 `Router.ReconcileChildSessions` 已导出，生产接线在 B6-2。`goal_milestone` 收窄与 hub/dot 适配器留 B6-2/B7。两项 registry 侧裁决：`Deps.RegisterChildSessionTools` 保留（registry 不认识角色名）；`job_send` 暂进 AlwaysAsk 委派面。
- **落地记录（2026-12-12，B6-2 接线批）**：`boot/sessiondapp/child_sessions_hub.go` 实现两个端口（`ChildSessions` 与 `Milestones` 的 `List` 同名不同返回，按 Go 类型规则拆成两个结构共享同一绑定）；`Spawn`=create+turn.on+`AppendPointerIn`、`Send`=turn.on、`Stop`=turn.off、`Close`=archive、`List`=subagent_list、`Output` 700ms 轮询、`Ready` 读拓扑表并回填未完成依赖。`execution.subagent_list` 合并图索引子会话（B8 代理树数据源）；`session.create` 的 `MilestoneID` 已写进图边。`RuntimeConfig`/`Runtime.SetChildSessionPorts` 是最小注入面，`BeforeTurn` 每回合对账。`store/sessiontopology` 增 `ReadIn`/`UpdateIn` 两个显式作用域原语（boot 层命名不了 `layout.Scope`）。**`goal_milestone` 收窄未做**：它要求先停 teamwork 的工具注册，跨进 B10，建议独立批次"里程碑搬家 + 收窄"。
- **落地记录（2026-12-12，里程碑搬家批）**：落盘单点 = `store/sessiontopology.UpsertMilestoneIn`（按 ID 优先、标题其次，依赖去重且允许悬空，状态词表待定稿）；注册单点 = registry `RegisterMilestoneTools`（仅 `RegisterChildSessionTools` 且 `Milestones != nil` 时注册，与 `session_spawn` 同一 async 分支）；旧注册点 `backend/engine/assemble/runtime_goal_tools.go` 的那一行已删。参数 shape 由旧 `{id,content}` 改为 `{id?,title?,depends_on?,status?}`（`title` 取代 `content`，`id` 可选，标题派生稳定 ID），旧名不做 alias。dot 侧 `Milestones` 仍为 nil：带里程碑的 `session_spawn` 在 dot 显式失败。



### 4.9 B7、B8

**B7 dot 接入同一套工具**

- **独占文件**：`boot/dotsessiondapp/`（新增账本适配器）、`boot/sessiondapp/dot_steward_contract.go`、`boot/shared/role_assembly.go`。
- **改动**：`dot-session` 角色置 `RegisterChildSessionTools: true`；适配器以派工账本为清单。`dot_resume_worker` 与 `job_send` 并成一条路，撞权限墙仍要人类同意锚点。`dot_task_board`、`dot_cancel_dispatch` 保留。
- **先红后绿**：`TestDotStewardGetsChildSessionTools`、`TestDotJobOutputReadsWorkerReply`、`TestDotJobSendUsesTurnOn`；既有 `hub_dot_dispatch_test.go` 保持绿；`TestDotSessiondClosureIsStrictlySmallerThanSessiond` 仍绿。
- **落地记录（2026-12-12）**：`boot/dotsessiondapp/dot_dispatch_ledger.go` 实现 `ChildSessions`（`List` = `dot.dispatch.list`；`Spawn` = 既有 `dot.dispatch.create`→`spawnDispatchWorker`；`Send` 与 `dot_resume_worker` 共用 `sendDispatchWorkerCommand`；`Output` = 账本状态 + `session.snapshot` 最近一条回复；`Stop`/`Close` = `dot.cancel.dispatch`）。dot 角色走该工厂，**不注入 hub 版子会话适配器**；Worker 仍是顶层会话、不带 parents、不写会话图（裁决 16）。`Milestones` 在 dot 侧为 nil：带里程碑的 `session_spawn` 在工具层显式失败（账本没有里程碑）。闭包棘轮零变化（179 / 177）。四条待收口：账本无 profile/tools_policy 列（`Spawn` 诚实降级）、`Close` 与 `Stop` 同语义（账本无归档）、`RunRoleAssembly` 是为门禁新增的生产导出、`Output` 在 Worker 宿主离线时正文为空。


**B8 前端过滤与代理树**

- **独占文件**：`contract/protocol/state.go`、`driver/port`、`driver/hubclient`、`gui` 桥面、`gui/frontend/dist`（§1.6 列出的文件），新增 `gui/frontend/dist/session-list-filter.js`；`tui/sidebar.go`、`tui/live_events.go`。
- **改动**：`SessionInfo` 加 `IsSubsession` 与 `pending` 状态；GUI 与 TUI 的会话列表按它过滤。代理树的子代理节点改读 `execution.subagent_list`；里程碑一层改读拓扑表里的里程碑清单与指针行，不带里程碑的下级直接挂在上级会话下。`runtime.subagent_tree` 的全部消费点改掉。
- **先红后绿**：`session-list-filter.test.mjs`；`agent-tree-source.test.mjs`（含"不带里程碑的下级挂在上级下"）；TUI 过滤用例。

### 4.10 B9：切换

- **独占文件**：`boot/shared/role_assembly.go`、`boot/sessiondapp/sessiond_assembly.go`。
- **改动**：`session` 角色停装执行面与 teamwork（`InstallDispatchPort`、`InstallSubsessionSpawner`、`SubsessionProgressReporter`、`AttachSubSessionStore`、`AssembleTeamwork` 置 false）；`subsession` 角色停写旧记录。
- **先红后绿**：`TestSessionRoleExposesOnlyJobContractTools`：工具面有 `session_spawn`、`job_*` 与 `goal_milestone`；没有 `subagents_*`，也没有 `goal_plan` 一族与旧的 `subagent_*`（当前红）。`go test ./test/ -count=1` 全绿。
- **落地记录（2026-12-12，B9 切换批）**：`session` 角色把 `InstallDispatchPort`、`InstallSubsessionSpawner`、`SubsessionProgressReporter`、`AttachSubSessionStore`、`AssembleTeamwork` 置 false；`WritesSubsessionRecord` 字段删除（零引用）并停挂 `sessiond.go` 的旧记录写者。`subagents_*` 由 `RegisterBuiltins` 无条件注册，B9 在 boot 侧用既有 `Runtime.RetainInlineTools` 物理剥离（`!AssembleTeamwork` 时执行），B10a 再删注册实现。翻新用例：`TestRunSessionAssemblyOmitsInProcessExecutionFace`（原断言旧面存在）、派工器强制/记录写者用例改用 subsession 角色装配表。`test/` 全量与 e2e 角色/闭包门禁绿。


### 4.11 B10：删除执行面与 teamwork（分五批，每批一个 commit，批次内先做 front-review 列全文件）

| 批 | 删除什么 | 转绿证据 |
|---|---|---|
| a | `subagents_*` 与旧 `subagent_*` 工具、fork 编排、派发端口、`job_subagent.go`、旧子代理作业管理函数 | 标识符零引用；闭包棘轮名单收紧 |
| b | `backend/multiagent/teamwork` 整包、`backend/multiagent/subagent`、assemble 的执行面与 teamwork 胶水 | `runtimeAssemblyInventory` 同步；里程碑搬家后的用例全绿 |
| c | `boot/sessiondapp` 的 `subsession_*`、记录、详情与团队装配文件；hub 的 `host.subsession.spawn`（命令）、`host.subsession.spawned`、`host.subsession.progress`、`host.subsession.reclaim`、`execution.subagent_detail` | 协议升 v35；九处同步清单全绿 |
| d | `store/teamwork`、`kernel/board` 的 teamwork 投影、application 层读面与 `runtime.subagent_tree` | `contract/protocol` 的 `TeamworkBoard` 字段删除；前端零引用门禁 |
| e | 共用包里的执行面部分：`store/workunit` 的记录、`backend/workunit` 的派发相关声明 | 只许收缩的门禁全绿；`god_type_methods.json` 收紧 |

**落地记录（2026-12-13，B10a）**：删除 `backend/tool/fork`（1226 行）、`application/workstream`（355 行）、`internal/host/workstream_ports.go`、`runtime_subagents_tools.go`、`runtime_subagent_manage.go`、`job_subagent.go` 与旧执行面测试；`InstallDispatchPort` 字段删除；权限/路由/委派名单/提示词/README 同步；新门禁 `e2e/deleted_subagent_surface_gate_test.go` 钉住零引用。闭包上限收紧到 182 / 177 / 175。**B9 遗留缺口（B10c 必须收口）**：子侧旧记录写者停挂后，父补写的失败原因只有 `子进程退出(exit=N)`，预算等原因留在子 stderr——`boot/sessiondapp/integration` 的预算用例已改为记录该缺口；B10c 的父侧回读要把子 stderr 的失败原因带上来。`application/goal.InFlightDispatches` 暂时无生产者，B10b 接新作业端口或同批删除。`Runtime.runForkSubagent` 仅剩测试消费者，随 B10b 执行面一起删。

**落地记录（2026-12-13，B10b–B10e）**：
- **B10b（旧 agent-team 整体下线）**：删除 `backend/multiagent/{subagent,teamwork,agentsession,resume}`、`backend/tool/node` 及 `backend/engine/assemble` 的 teamwork/subagent 执行面胶水；`contract.RuntimePort` 与 `internal/host` 对应成员退役。
- **B10c（wire 协议升 v35 与 sessiond 子会话文件清理）**：删除 `host.subsession.{spawn,spawned,progress,reclaim}` 与 `execution.subagent_detail` 五个协议方法（协议升 v35，方法总数 107），删除 `boot/sessiondapp` 的 `subsession_*`、`teamwork_assembly.go` 与 `hub_session_resetter.go`。
- **B10d（store/teamwork 与剩余读面清理）**：删除 `store/teamwork` 整包、`kernel/board/teamwork_plan.go`、`application/execution/{subagent.go,subagentview/,board/teamworkboard/}` 与 `contract/protocol` 的 `TeamworkBoard` 字段及 `runtime.subagent_tree`。
- **B10e（共用包执行面收口）**：精简 `store/workunit` 为最小 worktree 恢复投影（删除 `store/workunit_roots.go` 与 `subagents/` 单元记录存储），清理 `backend/workunit` 的旧生命周期/派发接口，`storeEngine` 方法数收紧至 140，`facadeClosureAllowListMax` 收紧至 88，双二进制闭包收紧至 169 / 164 / 162。

- 顺序有硬约束：b 之前里程碑必须已经在拓扑表上可用（B6 完成）；d 之前 `hub_reclaim.go` 必须已经改读图索引（B4 完成）。
- **批次重排（2026-12-13，实施中发现）**：`backend/multiagent/subagent` 被**进程内契约**钉住（`contract.RuntimePort` 的树/恢复/fork 成员 + `internal/host` 的编译期断言），只删实现只能造空壳（§8 红线）。因此 b/c/d 的边界调整为：**b 合并为「旧 agent-team 整体下线」**——契约成员退役与实现删除同批完成，一次删 `backend/multiagent/{subagent,teamwork,agentsession,resume}`、`backend/tool/node` 与 assemble 执行面；**c** 只做 wire 协议（`host.subsession.*`、`execution.subagent_detail`）与 sessiond 子会话文件，升 v35；**d** 只做 `store/teamwork`、看板投影与剩余读面。契约退役是进程内 API 删除，无数据迁移；wire 兼容口径仍在 c。
- 每批先写会红的零引用门禁再删；台账条目同步移除；被删的测试随实现同批删。
- **D14 的处置**：不单独修。若 B9 之前需要发版，补上 `bteam-*` 分支的归档与释放，并在 release notes 写明。


### 4.12 B11、B12

**B11 文档同步（已完成，2026-12-13）**

- 后端 README：`application/hub/README.md`、`application/hub/server/README.md`（图索引、判据、列表口径、`pending`、`subsession_alive`、`ChildSpawnMaxPerParent`、v35 退场方法）、`contract/hub/README.md`（v34、v35、方法总数 107）、`store/sessiontopology/README.md`、`store/pointer/README.md`、`store/dot/README.md`、`store/workunit/README.md`（最小 worktree 恢复投影）、`store/role/README.md`、`store/README.md`、`backend/tool/registry/README.md`、`backend/workunit/README.md`、`backend/tool/worktree/README.md`、`backend/engine/assemble/README.md`、`application/assembly/README-*.md`、`application/execution/README.md`、`boot/sessiondapp/README.md`、`boot/dotsessiondapp/README.md`、`kernel/{goal,limit/loop,prompt/assets}/README.md`、`internal/stablehash/README.md`。
- 前端与架构文档：`gui/frontend/README.md`、`docs/arch/frontend-page-model.md`（`buildAgentTree`）、`docs/arch/session-lineage.md`、`docs/gui/modules/{right-sidebar,trajectory-view,conversation-rendering,terminal-panel}.md` 与 `docs/gui/design/qoder-skin/MOTION-LANGUAGE.md`（清理已退场 `dock-layout.js` 现存引用）、`docs/2026-12-11-a2a-agent-actions/plan.md`、`docs/2026-12-11-main-agent-tree-and-region-pages/plan.md`、`docs/README.md`。

**B12 真机验收**

- 派发与续跑：`session_spawn` 不带计划派一个下级，`job_output{wait_ms}` 读到回复；`job_send` 追加要求；把下级与上级都休眠后再 `job_send`，hub 先拉上级再拉下级。
- 遍历：删除上级会话时提示会一并关闭几个下级，关闭后它们都不在线。
- 里程碑：带里程碑派发，代理树里下级挂在里程碑下；依赖未满足的里程碑仍被拦住；不带里程碑派发，树里不出现里程碑。
- 等待状态：派发后上级不跑回合时，状态显示 `pending`，重启 hub 后仍是 `pending`，下级跑完回到 `idle`。
- 重启：重启 hub，图索引、代理树与 `job_list` 完整。
- 界面：下级不出现在 GUI 与 TUI 的会话列表；「详细对话查看」可用。
- dot：管家用 `job_output` 读到 Worker 的回复。
- 内置浏览器走查与浏览器冒烟同前。

### 4.13 新增测试设置

| 文件 | 类型 | 覆盖 |
|---|---|---|
| `gui/frontend/dist/app-imports-resolved.test.mjs` | 结构断言 | D1 |
| `gui/frontend/dist/dist-module-reachability.test.mjs` | 结构断言 | D11 |
| `gui/frontend/dist/session-list-filter.test.mjs` | 行为 | D21 |
| `gui/frontend/dist/agent-tree-source.test.mjs` | 结构与行为 | D23、里程碑可选 |
| `contract/hub/lineage_retired_test.go` | 反射与兼容 | D7 |
| `application/hub/session_graph_test.go` | 行为矩阵 | D17、D25、D26 |
| `application/hub/server/lineage_rpc_test.go` | 行为矩阵 | D8、D21 |
| `e2e/lineage_role_sources_test.go` | 跨表一致性 | 角色表与拓扑源表 |
| `e2e/child_session_gate_test.go` | 结构门禁 | §5.2 |
| `store/pointer/consistency_test.go` | 跨实现一致性 | Dot 与会话指针同一输入同结论 |
| `store/sessiontopology/milestone_test.go` | 行为 | 里程碑清单与闸门 |
| `boot/hubapp/hub_child_launch_test.go` | 行为 | D15 |
| `backend/tool/registry/child_sessions_test.go` | 行为矩阵 | D18–D20、D22 |

### 4.14 旧测试翻新清单

| 范围 | 处置 |
|---|---|
| `application/hub/agent_lineage_test.go` | 删除 |
| `application/hub/server/agent_lineage_rpc_test.go` | 重写为 `lineage_rpc_test.go` |
| `boot/dotsessiondapp/sessiond_dot_dispatch_test.go` | 改：去掉 `owner_session_id` 断言 |
| `contract/hub/read_test.go`、`hub_test.go` | 改：版本、`previous`、方法总数（v34、v35 两次） |
| `application/hub/server/server_test.go` 的 `want` 列表 | 改：随方法增删 |
| `test/driver_rest_faces_test.go`、`test/driver_ports_grade_test.go` | 改：台账随读面增删 |
| `store/dot` 的指针用例 | **保留**，随指针核搬到 `store/pointer` 的部分原样跟过去 |
| `e2e/testdata/sessiond_binary_closure_allowlist.json` 及旧符号台账 | 改：只许收紧 |
| `contract/runtime_migration_test.go` 的 `runtimeAssemblyInventory` | 改：被删文件移出 |
| `store/testdata/god_type_methods.json` | 改：只许收紧 |
| `backend/multiagent/teamwork`、`store/teamwork` 的用例 | 删除（随实现）；里程碑相关的断言改写到拓扑表的用例里 |
| `gui/frontend/dist` 的 `subagent-panel.test.mjs`、`explorer-pages.test.mjs`、`endpoint-quota.test.mjs` | 删除（随模块） |
| `agent-conversation-routing.test.mjs`、六个 `legacy-*-zero-reference.test.mjs` | 保留 |

### 4.15 B13：批量子会话派发与批量运维（B10 之后）

**领域归属**：批量是「上级会话一次派发/管理多个下级」的应用用例。判据仍然只有 hub 的图有：每父在册配额、无环、嵌套闸门、归属。批次本身是**派生视图**，不是事实源——事实仍是每个会话与两侧落盘的指针；批次可以丢，会话不能丢。

**为什么判据必须在 hub 成批，而不是客户端起协程扇出**（两条硬理由，不是性能偏好）：

1. **每父配额是跨对象不变量**。N 个并发的 `session.create{child}` 各自过一遍配额，必然超卖；要防超卖就得在 hub 里对父加一把锁，把 N 个请求串行——那等于用 N 次往返换同一把锁。参照物：PostgreSQL 的多行 `INSERT` 是服务端一条语句内判定；Kubernetes 的 `create` 是逐对象，因为对象之间没有跨对象的硬不变量；本用例有，所以落在 hub。
2. **部分失败与批次身份只有一处能定义**。客户端扇出时，"哪些成功、哪些失败、失败原因怎么聚合"要在 hub 适配器和 dot 适配器各写一遍（两份同义聚合），且工具回执一旦丢掉，批次就没有任何稳定身份供 `job_kill` 使用。

**接口形态：只有批量，没有单次（2026-12-13 裁决）**

子会话管理面的每个请求与回执都是**数组对数组**：`toolcall(object[]) -> result[]`，长度 ≥ 1、一一对应（除整批格式错误外，逐项结果同序同长）。单次操作就是长度 1 的批量——**不保留并行的单次形态**，避免同一业务出现两套形状、两套判据入口。`session.create` 上的 `Child *ChildLaunchParams`（v34 临时加的可选段）随 v36 删除；它从未发布，无迁移成本。

**mailbox fire 协议（v36 规范，先于批量实现敲定）**

「fire」指：请求只表示**已入该会话的待跑队列**，不等待回合开始或结束。逐条规范：

1. **回执形状**：`{items:[{session_id?, accepted: bool, turn_id?, error?:{code,message}}]}`，与请求同序同长。`accepted=true` 只表示入队成功；回合的真实起止由事件给出（`turn.started` / `turn.completed|failed|interrupted`，带 `turn_id`）。
2. **原子性分两层**：整批请求的结构/身份错误（未知方法、缺父、非直接上级、批次超上限）→ **整批拒绝**，零入队；逐项业务拒绝（每父配额、嵌套闸门、无环、里程碑未就绪、会话不存在）→ 该项 `accepted=false` 并给 `error`，**其余项照常**。这条与 PostgreSQL 单语句批量同构：语句级失败全无，行级失败部分成功。
3. **幂等**：每项可带 `client_msg_id`；同 `(session_id, client_msg_id)` 重复投递返回**同一个** `turn_id`，不重复入队（沿用 v33 `turn.on` 的既有语义，不新造）。
4. **顺序**：同一会话的 mailbox 是 FIFO、服务端 append-only；**不保证跨会话顺序**——批量里第 3 项可能先于第 1 项开始。
5. **背压**：每会话待跑队列有上限（沿用现有 pending 队列上限；不新增第二个数）。超限的项 `accepted=false, error.code=BUSY`，不阻塞其余项、不阻塞整批。
6. **失败可见**：受理后的失败（宿主崩溃、回合失败）**不会**回写到这次 fire 的回执（回执已出线），只以事件与 `job_output` 的终态呈现。调用方不得把 `accepted` 当成功。
7. **停机语义**：板收尾（`board.shutdown`）期间整批 `CAPABILITY_MISSING`；已受理的项照常收尾落盘。

**协议（v36）**

- 新增 `session.create_children{children:[ChildLaunchParams...], batch_id?}` → `{batch_id, items:[{session_id, accepted, turn_id?, error?}]}`。建档与首回合投递是**一个** fire 请求：每项先建档（父会话粒度锁内先算整批配额余量，再逐项过嵌套闸门/无环/里程碑闸门），成功的项写索引行 + 内存图边，随后逐项投递首回合；任何一项的投递失败只回填该项 `accepted=false`，不撤销已建档案（档案是事实，投递是动作）。
- 新增 `execution.subagent_send{sends:[{session_id, text, client_msg_id?}]}` → 逐项 fire 回执（规范同上）。后续追问走它，不再借 `turn.on` 的单次形态做管理面。
- 新增 `execution.subagent_stop{session_ids:[...]}` → `{items:[{session_id, stopped, error?}]}`。**输入是会话 ID 数组，不接 `batch_id`**：批次只是读面过滤器，停止的对象必须是具体会话（避免"批中批"的判据分叉）。先对全部目标发停止信号，再逐个汇总，不让某一项的 drain 阻塞下一项。
- 驱动/前端仍在用的单次面 `session.create`、`turn.on`、`turn.off` **逐字不变**（E7 判据继续管它们）；管理面（子会话）只有批量。

**工具面（数组对数组，一个工具名一个形态）**

- `session_spawn{children:[{title, input, profile?, tools_policy?, milestone?, client_msg_id?}]}` → `{children:[{handle?, accepted, error?}]}`（长度同请求；只有 `accepted` 项有 `handle`）。仍 fire：建档 + 投首回合后立刻返回。
- `job_send{sends:[{handle, text, client_msg_id?}]}` → 逐项 fire 回执。
- `job_kill{session_ids:[...]}` / `job_close{session_ids:[...]}` → 逐项 `{session_id, ok, error?}`；长度同请求。
- `job_output{session_ids:[...], wait_ms?}` → 逐项当前状态与回复；`wait_ms` 是**整批预算**（上限 30s），不是每项 30s。
- `job_list{state?, batch_id?}`：`batch_id` 只做**读过滤**（批次内的会话行）；`job_list` 的输出仍是数组。
- 审批：上述入口在委派面**问一次**（按一次调用问，不按项问）。

**批次身份的生命周期（v1 的取舍，明确写清）**：`batch_id` 由 hub 生成（父进程不生成，避免两处 ID 词法），只存 hub 内存并随回执返回，**不落盘**；它只是 `job_list` 的读过滤键与回执里的分组标签。停止/输出/关闭一律按会话 ID 数组操作，所以批次丢失不影响任何运维动作。若以后需要"跨重启按批过滤"，二期在拓扑表的指针行加可选 `batch_id`（由上级进程写，仍然单写者），本批不做。

**执行编排**：hub 内**逐项执行**——`Start` 只跑一次（上级叫齐），随后逐项 wake/deliver；并行度只用协程包住"投递"这一段，建档判定始终在同一把父锁内串行。不做"客户端多协程调单次方法"的形态（理由见上）。

**先红后绿**（`application/hub/server`、`backend/tool/registry`、两个适配器）：

1. 长度 1 即单次：一项请求的回执是一元数组（证明"批量覆盖单次"）；
2. 全成功：3 项回执同序同长、都有 `session_id`/`turn_id`，索引与图各 3 条边；
3. 配额边界：余量 2、请求 3 → 前 2 项 `accepted=true`、第 3 项 `error.code=QUOTA`，已建档案与边保留；
4. 逐项闸门：一项 milestone 未就绪只拒该项；
5. 并发两批对同一父：两批总成功数不超过配额（同一把父锁）；
6. 整批拒绝：非直接上级/缺父/批次超上限 → 回执里零入队（每项都是同一整批错误或请求级错误码）；
7. 幂等：同 `(session_id, client_msg_id)` 的项重复请求返回同一 `turn_id`；
8. 批量 stop：三项都在跑 → 全停并逐项回执；一项已停 → 该项幂等成功；
9. 批量 output：整批预算到期即返回已有结果（不逐项等 30s）；
10. `job_list{batch_id}` 只回本批；批次不可跨父；
11. dot 适配器：账本批量派发/停止逐项回执，部分失败可读。

**版本与门禁同步**：v36 升 `ProtoVersion`（新增两个方法：`contract/hub/methods.go`、`version.go`、`read_test.go` 的 `previous`、`hub_test.go` 的方法总数与版本史、`server` 的 handler 表与 `want`、驱动端口与实现、`test/driver_*_test.go` 台账——九处清单同 §5.1）；`e2e/sessiond_role_assembly_gate_test.go` 的方法全集期望更新；权限声明与路由组按"新增工具四处同步"，但**工具名不变**，因此只加参数分支。

**已由 2026-12-13 裁决敲定**：只有批量形态（长度 ≥ 1）、mailbox fire 语义如上、`batch_id` 仅作读过滤、批量 stop 只接受会话 ID 数组。

**仍需你确认的两点（给了默认）**：

1. 每会话待跑队列上限沿用现有 pending 队列上限，不新增配置键（默认：沿用）。
2. `job_output` 的整批预算能否按"项数 × 单次上限"放大（例如 8 项 → 240s）还是固定 30s（默认：固定 30s，超时返回已有结果）。

**占用文件**：`contract/hub`、`application/hub/server`、`backend/tool/registry`、`boot/sessiondapp/child_sessions_hub.go`、`boot/dotsessiondapp/dot_dispatch_ledger.go`、`kernel/prompt/assets`、`backend/limit/policy`、`test/`、`e2e/` 台账。

---

## 5 验证与保障

### 5.1 既有门禁与本方案的交点

| 门禁 | 位置 | 触及它的地方 |
|---|---|---|
| 会话二进制闭包棘轮（184 / 179 / 177） | `e2e/sessiond_binary_boundary_test.go:136` | B2-1 登记 `store/pointer`（dot-sessiond 与并集各 +1）；B5 登记 `store/sessiontopology`（sessiond +2 = sessiontopology+pointer、dot-sessiond +1、并集 +1），理由：宿主首次启动写溯源、派发后写拓扑表，单写者要求由进程自己写盘。两次都是结构性增长（见 §0 例外）；B10 每批收紧 |
| 退役符号计数棘轮 | `e2e/sessiond_binary_boundary_test.go:188` | B10 逐批下调 |
| 角色装配表对协议全集、字段都要被用到 | `e2e/sessiond_role_assembly_gate_test.go:55,122` | 归零字段随批次删除；B10c 更新期望集 |
| hub 无角色过滤 | `e2e/sessiond_role_closure_test.go:107` | 必须保持绿 |
| assemble 生产文件归属登记 | `contract/runtime_migration_test.go:88` | 被删文件移出 |
| store 根包 import 棘轮与门面门禁 | `e2e/store_root_import_ratchet_test.go:18` | 新 store 包不 import 根 `store`；领域包之间不直接 import（共用部分放机制包） |
| store 归属门禁 | `e2e/store_ddd_*_gate_test.go` | 指针核搬迁后更新 dot 那一条 |
| God 类型方法面只收缩 | `store/god_type_ratchet_test.go:48` | B10e 收紧 |
| 工具声明与路由 | `test/tool_meta_declaration_test.go:34,76`、`backend/limit/policy/decls_test.go:48,60` | 新工具四处同步；`TestRegistrationScannerSeesEveryFamily` 里点名的 `subagents_dispatch` 换成 `session_spawn` |
| hub 方法表总数与版本史 | `contract/hub/hub_test.go:325`、`version_history_test.go` | v34、v35 |
| 文件命名 | `e2e/semantic_file_naming_gate_test.go:46` | 新文件名一律语义化 |

**删一个 hub 方法要同步的九处**：`contract/hub/methods.go`；`version.go`；`read_test.go`；`hub_test.go`；参数与回执形状文件；`application/hub/server/methods.go` 的 handler 表与 `server_test.go` 的 `want`；驱动端口与实现；台账（`test/driver_ports_grade_test.go`、`test/driver_rest_faces_test.go`）；调用方。

### 5.2 新增 lint 与结构门禁

放进 `e2e/child_session_gate_test.go`，每条带阴性对照：

1. `TestPointerJudgmentChainIsSingle`：`AuthorizePointerOp` 的函数定义全仓只有一处，在指针核。
2. `TestChildToolsFollowRoleAssembly`：`RegisterChildSessionTools` 为真的角色装配后恰含六个工具；其余角色一个都没有。
3. `TestJobContractHasOneTable`：`backend/tool/registry` 源码里不再有跨表拒绝的判据。
4. `TestSessiondDoesNotSpawnChildren`：`boot/sessiondapp` 的生产代码没有起 `seelex-sessiond` 子进程的派生器，也不向 hub 发 `host.subsession.spawn`。
5. `TestRetiredDispatchSymbolsDoNotGrow`：登记 `subagents_dispatch`、`bs-`、`bteam-`、`SubAgentTree`、`runtime.subagent_tree`，计数只降不升。
6. `TestHubWritesNoSessionContent`：`application/hub` 与 `boot/hubapp` 对 store 的写只经索引、绑定与既有的账本端口；不写任何会话目录的模块头（关闭时的拓扑表回写除外，且此时该会话宿主已停）。
7. `TestTeamworkIsGone`：`backend/multiagent/teamwork` 与 `store/teamwork` 目录不存在；`AssembleTeamwork` 字段已从装配表删除。
8. `TestMilestonesLiveInTheTopologyTable`：里程碑的类型定义只出现在拓扑表所在的包与契约里；`goal_milestone` 不依赖任何计划前置。
9. `TestPendingStatusIsDerivedFromGraph`：`pending` 只由图索引推导；`subsession_alive` 不再由进程内计数给出。

前端门禁：`legacy-subagent-dispatch-zero-reference.test.mjs`。

### 5.3 性能、锁、竞争

- **热路径**：`turn.on` 多一次图判据（内存查表）与一次 `Start` 遍历（图深度通常不超过 3）。目标单次增量小于 2ms。
- **对账**：每回合开始一次 `execution.subagent_list`。目标名册 16 条以内时小于 5ms。
- **有界等待**：`job_output{wait_ms}` 以 700ms 轮询；等待期间不持有会话锁。
- **锁**：`hostRequesterOf` 在 `hostMu` 内只取身份；图遍历在锁外。`ChildSpawnMaxPerParent` 的计数与建档在同一把父会话粒度的锁内完成。
- **数据竞争**：图索引的读写（`Reindex` 与在线请求并发）需要单独一把锁；`-race` 范围为 `./application/hub/... ./backend/tool/registry/... ./boot/...`（CI 的 Linux 执行）。
- **上游接入口**：图索引被 `Wake`、`authorizeHostTurn`、`Reindex`、删除级联四处消费，各有用例；作业端口被六个工具消费；`is_subsession` 被 GUI 与 TUI 的过滤消费。
- **反孤立**：模块可达性门禁；被删标识符零引用；里程碑工具必须有消费者（里程碑搬家的用例即证据）。

---

## 6 红测复跑

### 6.1 基线（2026-12-12 实测，HEAD = `15aea832`）

| 检查 | 结果 |
|---|---|
| `go build ./...`、`go build -tags "gui,desktop,production" ./...` | 通过 |
| `go test ./contract/hub/... ./application/hub/... ./boot/dotsessiondapp/ -count=1` | 全部 ok |
| `go test ./test/ -count=1` | ok（123s） |
| `node --test gui/frontend/dist/*.test.mjs` | 1678 / 1678 通过 |
| 文件命名门禁、gofmt | 通过 |
| `go vet ./...`、`go test ./tui/` | **红**（D2） |

### 6.2 复跑表

| 缺陷 | 红测 | 修前期望 | 未转绿时归属 |
|---|---|---|---|
| D1 | `app-imports-resolved.test.mjs` | 红：`requestPage` 未导入 | F1 |
| D2 | `go vet ./...` | 红：桩缺 `QueueCommit` | S0 |
| D3–D6 | `page-web.test.mjs`、`embed-bridge.test.mjs`、`composer-input.test.mjs`、`web-action-bridge.test.mjs` | 红 | F2 |
| D7 | `lineage_retired_test.go` | 红：字段存在、版本为 33 | B1 |
| D8、D9、D10 | `lineage_rpc_test.go` 矩阵与配额用例 | 红 | B4 |
| D11 | `dist-module-reachability.test.mjs` | 红：三个模块不可达 | F3 |
| D12 | 模块级 CSS 门禁 | 红 | F4 |
| D15 | `TestWakeLaunchesChildWithChildRole` | 红：`--role=session` | B3 |
| D16、D24 | 常驻与续跑两条用例 | 红 | B5 |
| D17、D25、D26 | `session_graph_test.go` 七条 | 红 | B2 |
| D18–D20、D22 | `child_sessions_test.go` 八条 | 红 | B6 |
| D21 | `TestSessionListKeepsChildRows`；`session-list-filter.test.mjs` | 红 | B4、B8 |
| D23 | `agent-tree-source.test.mjs` | 红 | B8 |
| D27 | `TestParentWithRunningChildrenIsPendingAndNotEvictable`、`TestSubsessionAliveSurvivesReindex` | 红 | B4、B5 |
| D28 | teamwork 删除后的零引用门禁 | 红 | B10 |
| D14 | — | 随 B10a 删除；零引用即转绿 | B10a |

判定标准是"行为变正确"，不是"断言被放宽"。

复跑命令：

```text
go test ./contract/hub/ -run 'LineageRetired|ProtoVersion' -v -count=1
go test ./application/hub/ -run 'Graph|Start|Close|Cycle|Consistent' -v -count=1
go test ./application/hub/server/ -run 'Lineage|Child|SessionList|ParentDelete' -v -count=1
go test ./boot/hubapp/ -run 'Child' -v -count=1
go test ./backend/tool/registry/ -run 'ChildSession|JobContract' -v -count=1
go test ./store/pointer/ -v -count=1
go test ./e2e/ -run 'ChildSession|LineageRoleSources' -v -count=1
node --test gui/frontend/dist/session-list-filter.test.mjs gui/frontend/dist/agent-tree-source.test.mjs
```

### 6.3 破坏性变更与迁移口径

- **契约**：v34 删除 v33 的四个可选字段（从未落盘，无数据迁移；旧键解码时忽略）。v35 删除五个协议方法。
- **release notes 口径**：下级会话改由 hub 建档、拉起与投递；上级与下级的关系两侧落盘；启动与关闭按图深度优先遍历；agent 与 dot 统一用作业工具管理下级；会话列表包含下级会话，由客户端过滤；teamwork 移除，里程碑改由拓扑表承载、可选；等待下级的会话状态为 `pending`。
- **旧 subagent 会话数据**：原样保留在盘上，不删、不改。它们没有溯源，不出现在代理树与 `job_list` 里。
- **旧数据的处置**（默认做法，可改）：Reindex 时，若某个会话目录下有旧的 `subagents/*.json` 记录而没有拓扑表，按文件名里的上级与下级会话 ID 一次性补写拓扑表，并在行上标 `Legacy: true`。补写后的下级在树里可见、可查看、可删除，不可续跑。这段读取代码登记删除里程碑：下个正式版之后移除。
- **guide 新键**：`parents` 与 `launch` 是可选键，旧版本读到会忽略。回滚后由新版创建的下级会话对旧版不可见。
- **旧的 teamwork 计划数据**（`store/teamwork` 的计划头）：原样保留在盘上，不删、不改。升级后不再读取，旧计划里的里程碑不再显示；其中仍未完成的里程碑由 agent 用 `goal_milestone` 重新登记。不做自动迁移。
- **`pending` 状态**：旧客户端收到未知状态词按 `unknown` 处理；hub 同时照常下发忙闲理由，所以旧客户端只是少一个状态显示，不影响淘汰判定。

### 6.4 待裁决

已由裁决定下的，不再列问：两侧都落盘；里程碑保留且可选，teamwork 整个删除；等待下级的会话不进 LRU、状态为 `pending`；dot 的关系不并入会话图。

仍需确认的（都给了默认做法，不阻塞开工）：

1. **多父之下的关闭语义**。本方案：关闭一个父方只是解除这条边，下级的最后一个父方也没了才递归关闭。当前的流程只产生一个父方，所以这条只在将来出现多父时才生效。**建议**：如此。
2. **里程碑的工具面**。本方案：保留 `goal_milestone` 这个名字，语义收窄为在拓扑表里增改里程碑（标题、依赖、状态），不再要求先有计划；`session_spawn{milestone}` 遇到不存在的里程碑时按标题新建。**建议**：如此。
3. **工具名**：`session_spawn`、`job_send` 是暂名。
4. **对话里的外网链接**：继续在应用内打开但只读，或交给系统浏览器。**建议**：前者。
5. **`conversation.chat` 是否加归属校验**：目前 hub 对它不过滤。**建议**：单独立项。

### 6.5 裁决记录（2026-12-12，按时间顺序）

1. **从属关系由 role 决定生效**；不建 v33 那样的 `parent_session_id`。
2. **teammate 就是 subagent**：描述里不再区分。
3. **`turn.on` 的调用方是包装成工具给到 agent 和 dot**。
4. **dot 管 agent 的方式对齐 agent 管 subagent**。
5. **改成 `turn.on` 继续跑**：上级进程内跑一轮的路不保留。
6. **整个工具面交给 hub，再把工具注册到 agent 和 dot**。
7. **subagent 对 hub 是需要管理的会话，显示由前端自己过滤**。
8. **agent 的子代理派发系统废止**：不通用、功能耦合。
9. **相关更改要用用例测试和 lint 约束**。
10. **agent 自己持有拓扑表 board**：与后台 `bash` 同一形状；这是服务发现的设计，hub 中间件不做微服务的内容存储。
11. **里程碑机制不变，计划里程碑是可选项**。
12. **父子会话是一个双向无环图**：子会话有对父会话的溯源；父会话存拓扑以及更上一级的指针；父方可以是多个。参照 dot 与 agent 现在的指针模式。
13. **启动和关闭本质就是对这张图的深度优先遍历**。
14. **teamwork 直接干掉，只留 subagent**：里程碑改由上级会话的拓扑表承载，保持可选。
15. **名下有在跑的下级的会话不进 LRU 淘汰名单，状态为 `pending`**。
16. **dot 管 agent 是图，agent 管 subagent 从 agent 看是森林**：两种关系本方案不并图，dot 的下级仍走派工账本。
