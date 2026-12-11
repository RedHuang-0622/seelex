# 会话指针、双向无环图与 hub 服务发现

状态：**已接受的设计模型；代码尚未实现**（2026-12-12，第五版）。本文只描述目标模型、调研依据与架构，不描述当前代码行为。当前实现以源码与测试为事实来源。
实施计划：[`../2026-12-12-child-session-management/plan.md`](../2026-12-12-child-session-management/plan.md)（未实施，按其第 4 章顺序分批进行）。本文中的"§4""§5"等章节号指向该计划的对应章节。
行号基于 HEAD = `15aea832`。

本文的下文章节编号与实施计划一致（第 1 章模型、第 2 章调研与架构），以便互相引用。

参考的既有设计：[`dots-storage-jurisdiction.md`](dots-storage-jurisdiction.md)（Dot 会话指针的管辖模型）。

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

- **存储**：新增 `store/internal/pointer`（指针核，从 `store/dot/pointer.go` 下沉）；`store/dot/pointer.go` 改为引用指针核；新增 `store/sessiontopology`（下属会话表与里程碑清单的读写）；`store/internal/layout/layout.go`（guide 加溯源与启动信息、登记 `ModuleSessionTopology`）；`store/session/writescope.go`、`store/session_scan.go`。删除 `store/teamwork`。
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
    CORE["internal/pointer<br/>指针核：词表、规整、折叠、判定链"]
    DOTP["dot/pointer.go<br/>Dot 会话指针"]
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

