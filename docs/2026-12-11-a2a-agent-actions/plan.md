# A2A = hub 会话系统复用（父子从属关系）

> 状态：**已被取代**（2026-12-12）。现行方案见 [`../2026-12-12-child-session-management/plan.md`](../2026-12-12-child-session-management/plan.md)，长期模型见 [`../arch/session-lineage.md`](../arch/session-lineage.md)。本文件保留作历史记录，不再作为实施依据。

> 历史背景（原 2026-12-11 设计，已被上文替代方案取代）：以下内容仅作历史参考。
> **不要新增 agent.* 平行系统**。复用一个系统——就是 hub 管理 session 的那一套；
> 区别只是「Dot session 管理 worker agent」与「worker agent 管理 subagent」，
> 同一个系统复用，**处理好从属（父子）关系**即可。
> 已裁决语义（沿用）：message = pending 队列、发送即入队、不可撤回；调用者只能操作自己的后代；并发配额可配置；对外协议优先 A2A。
> 事实源：`application/hub/server/hostlink.go`（`turn.on`/Wake/DeliverTurn）、`application/hub/server/dot_dispatch_rpc.go`（`spawnDispatchWorker`）、`contract/hub/session.go`、`contract/hub/state.go`、`boot/sessiondapp/subsession_spawn.go`。

## 0 工程纪律

- **不造第二套系统**：spawn = `session.create`；message = `turn.on`；生命周期 = hub session 索引 + Wake/DeliverTurn。禁止新增 `agent.spawn` / `agent.message` 之类平行方法（A1 已加，需回滚）。
- 从属关系是**唯一新增事实**：父子会话关系持久化进 session 索引，重启后仍可判定。
- 先红后绿：契约/索引/路由用例先失败再实现。
- 只加不删既有方法；若必须删 A1 的平行方法，按“未发布可回滚”处理并恢复协议版本号。
- 不 commit / push。

## 1 模型

### 1.1 一个系统，两种父子

```text
Dot master 会话 ──session.create(parent=dot session)──▶ worker 会话
worker 会话     ──session.create(parent=worker session)──▶ subagent 会话
```

- 两层都用 `session.create`（带 `parent_session_id`）+ `turn.on`（发消息/跑回合）。
- 区别只在 `parent_session_id` 指向谁；hub 不按层写分支（判据只有“父会话是谁”）。

### 1.2 从属关系

- `SessionEntry` 增加可选 `parent_session_id`（`json:"parent_session_id,omitempty"`）。
- 父子链由索引派生：`ancestors(child)` 沿 `parent_session_id` 上溯；**持久化**，宿主重启后仍可判定。
- 配额：每个父会话的并发子会话上限可配置（Server 选项 / 会话级参数，缺省沿用现有并发上限）。
- 作用域：`turn.on` 携带 `requester_session_id`（或由 A2A 端点从 token 注入），hub 校验 requester 是目标会话的祖先；否则拒绝（不泄露他人会话是否存在）。

### 1.3 两个能力如何表达

| 能力 | 表达 | 语义 |
|---|---|---|
| 开子 agent | `session.create {parent_session_id, workspace_id?, title?}` + 可选首回合 `turn.on` | 复用既有“建档 + 绑定 + Wake + 投递”机械；不新增 spawn 方法 |
| 给子 agent 发消息 | `turn.on {session_id: child, input}` | **fire-and-forget（bash-bg 式 mailbox）**：受理即返回，不阻塞、不等回合完成；pending 队列、client_msg_id 幂等、不可撤回 |
| 从属关系 | 只注册两件事：**所属对象**（`parent_session_id`）与**所管理的对象**（父行的 `Subsessions` + 索引中 `parent_session_id==父` 的行） | 两项登记后，其余全部复用 hub session 工具；不新增端点/平行系统 |

> 2026-12-11 收敛：**只处理 hub 暴露的 session 管理工具**；不造 `agent.*`、不造 HTTP A2A 端点（如未来需要，仅做同名方法映射的薄壳，另行决定）。

### 1.4 伪代码

```text
# 开子会话
session.create{parent_session_id: P, workspace_id: W, title: T}
  validate parent exists; quota(parent) not exceeded
  Index.Put(SessionEntry{session_id: C, parent_session_id: P, state: dormant, ...})
  WorkspaceBinder.BindSessionWorkspace(C, W)
  Wake(C); return C

# 发消息
turn.on{session_id: C, requester_session_id: R, client_msg_id, input}
  assert R in ancestors(C)          # 从属关系唯一判据
  Wake(C); DeliverTurn(C, turnID, clientMsgID, input)   # pending 队列

# 外部端点
POST /a2a {method:"turn.on", params:{session_id:C, requester_session_id:R, ...}}
  token -> R; 断言 R 为 C 的祖先；其余字段原样转发
```

## 2 现状与改造点

| # | 现状 | 改造 |
|---|---|---|
| S1 | `session.create` 无父关系 | 增加可选 `parent_session_id`；索引持久化 |
| S2 | Dot 派 worker 用 `spawnDispatchWorker`（建档+Wake+投递），**没写父关系** | 建档时写 `parent_session_id = Dot master 会话`；其余机械不动 |
| S3 | 主 agent 的子代理是 subsession 进程（`host.subsession.spawn`，父身份是 UPID） | 在 `host.subsession.spawned` 落索引时补 `parent_session_id = 父会话`；spawn/收尸机制不动 |
| S4 | `turn.on` 不校验请求者与目标的从属 | 增加 `requester_session_id` + 祖先校验（空 requester 保持既有驱动路径兼容） |
| S5 | 无外部 A2A 端点 | 环回 JSON-RPC，方法名同名，token→requester，作用域校验 |
| S6 | A1 新增的 `agent.spawn` / `agent.message` / `host.subsession.input` 是平行系统 | **回滚**：恢复 v32 契约形态（方法表/版本史/测试计数），删除 agent_actions 形状 |

## 3 实施顺序（一次落地）

1. 回滚 A1 的平行方法（契约恢复 v32；`agent_actions.go` 删除；相关测试恢复）。
2. 契约：`SessionEntry.ParentSessionID` + `session.create` 参数可选 `parent_session_id` + `turn.on` 参数可选 `requester_session_id`（只加不删）。
3. hub：建档写父关系；`turn.on` 祖先校验；配额（每父可配）；`spawnDispatchWorker` 写父；`host.subsession.spawned` 落索引写父。
4. A2A 端点：环回 JSON-RPC（同名方法）+ token→requester + 作用域；boot/hubapp 接线（开关/token/日志不打印 token）。
5. 前端 `web:*` 页面：通过端点调用 `turn.on`（技能页面的“用户选项 → 本体会话”），端点信息由宿主注入（postMessage 或查询参数，token 不进 URL 日志）。
6. 测试：索引父链、配额、祖先校验、Dot 派工写父、subsession spawned 写父、A2A 越权/伪造/合法、端口冒烟。

## 4 验证

- `go test ./contract/hub/... ./application/hub/... ./application/a2a/... ./test/ -count=1`
- `go build ./...`、`go vet ./...`、gofmt 干净。
- 用例必须证明：同一套 `session.create`/`turn.on` 同时服务 Dot→worker 与 worker→subagent；父链在重启后仍可判定；越权被拒。

## 5 待确认（实现前）

1. `requester_session_id` 的默认行为：为空时保持旧驱动路径（不校验）是否可接受？（兼容 vs 安全）
2. 配额落位：进程级选项还是会话级参数？缺省值沿用哪一组（`max_members/max_jobs`）？
3. A2A 端点由 hub 进程还是 GUI 进程托管？（影响 token 分发与生命周期）
