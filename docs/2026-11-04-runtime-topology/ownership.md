# 运行拓扑 unit ownership（T0）

> 状态：T0 冻结文档。这里记录**当前已实现边界**与**目标归属**；未落地的包必须明确标为规划，
> 不能把规划写成既成事实。机器台账在
> [`test/runtime_topology_baseline_test.go`](../../test/runtime_topology_baseline_test.go)。

## 1. 总不变式

```text
supervisor/launcher
  ├─ hub         : 只拥有板侧路由、观察者、租约与板生命周期投影
  ├─ sessiond    : 拥有会话执行、持久化与目标状态的唯一真相
  └─ frontend    : 只拥有本地视图，只消费 contract 与 driver/port
```

任何 unit 都不是跨进程状态副本。unit 的职责是承接**板侧独立不变量**；如果实现只剩
`return host.invoke(...)`，它只是 route/adapter，不是领域 owner。

会话恢复的完整链路与三类语义见
[`session-recovery.md`](session-recovery.md)：用户恢复请求走
`frontend → hub → sessiond`，会话内容与 Runtime 由 sessiond 从 store 恢复；hub 只负责
归属路由、epoch/租约和崩溃接管时补写 `turn.interrupted`。

## 2. Unit 归属

### boardunit

| 项 | 口径 |
|---|---|
| 一句话不变量 | 在册、路由、租约协调与收尾只由板维护一份可读投影，且不包含会话、账号或模型判据。 |
| owner | `application/hub/units/boardunit`；已实现承载可观测（`hosts[]` / `frontends[]`）。 |
| 所属协议方法 | 已实现或直接服务：`observer.register`、`observer.ack`、`observer.unregister`、`board.state`、`board.shutdown`、`host.register`、`host.heartbeat`、`host.deregister`、`host.drained`。 |
| 允许依赖 | 标准库、`contract/*`、`application/hub` 根包；不得 import `application/hub/server`。 |
| 明确不搬的状态 | 会话执行、会话历史、账号选择、模型解析、Runtime、Tool Calling、数据库实现；连接、帧、写超时与 `connState`。 |

当前包只接管承载登记表的投影与判据；租约执行、路由和向连接写帧仍属于
`application/hub/server` 的传输执行面。

### sessionunit

| 项 | 口径 |
|---|---|
| 一句话不变量 | 板只能决定“这个会话此刻为什么仍应驻留或可以被淘汰”，不能复制会话执行与持久化状态。 |
| owner | `application/hub/units/sessionunit`；已实现驻留/淘汰理由、忙闲事实与待批卡投影。 |
| 所属协议方法 | 已实现或直接服务：`session.list`、`session.evict`、`session.pin`、`session.unpin`；`session.create`、`session.resume`、`session.snapshot`、`session.history` 的会话真相仍由 sessiond 提供。 |
| 允许依赖 | 标准库、`contract/*`、`application/hub` 根包；不得 import `application/hub/server`。 |
| 明确不搬的状态 | 会话正文与事件持久化、Runtime、ReActLoop、Tool Calling、压缩记录、前台翻页窗口与选中会话。用户恢复命令只由板路由到 sessiond；内容恢复与 hot/restoring/cold 分支不进入 unit。 |

`sweep`、`evictLocked`、`Wake`、`markDormant` 需要连接路由与宿主命令，继续留在 server；
unit 只拥有候选与理由判据。

### subagentunit

| 项 | 口径 |
|---|---|
| 一句话不变量 | 子代理读面是索引投影的副本，进度幂等键固定为 `(sub_id, seq)`，进度更新不参与子代理计数。 |
| owner | `application/hub/units/subagentunit`；已实现列表投影与进度合并判据。 |
| 所属协议方法 | `execution.subagent_list`、`host.subsession.progress`；`host.subsession.spawned` / `host.subsession.exited` 的计数写入路径仍由 server 执行。 |
| 允许依赖 | 标准库、`contract/*`、`application/hub` 根包；不得 import `application/hub/server`。 |
| 明确不搬的状态 | 子代理实际执行、子会话进程、宿主本进程树、索引行的读取/改写骨架、路由连接与日志。 |

### turnunit（规划，未建包）

| 项 | 口径 |
|---|---|
| 一句话不变量 | 板只拥有回合受理/取消的路由状态；回合执行与完成事实属于 sessiond。 |
| owner | 目标为 `application/hub/units/turnunit`；当前未实现，不得以空包或别名冒充。 |
| 所属协议方法 | 规划归属：`turn.on`、`turn.off`、`interaction.answer`。 |
| 允许依赖 | 未来实现只允许标准库、`contract/*` 与 `application/hub` 根包。 |
| 明确不搬的状态 | ReActLoop、Tool Calling、模型调用、会话正文、持久化与最终完成判定。 |

### policyunit（规划，未建包）

| 项 | 口径 |
|---|---|
| 一句话不变量 | 板只拥有策略视图与审计投影；最终权限判定始终在宿主侧。 |
| owner | 目标为 `application/hub/units/policyunit`；当前未实现。若扩容后仅做转发，则不是 owner，只进入 route/adapter 表。 |
| 所属协议方法 | `policy.read`、`policy.write`、`policy.changed` 推送。 |
| 允许依赖 | 未来实现只允许标准库、`contract/*` 与 `application/hub` 根包。 |
| 明确不搬的状态 | 权限最终裁决、策略文件写入、账号凭据、审批执行与会话运行状态。 |

### goalunit（空转发，不建包）

| 项 | 口径 |
|---|---|
| 一句话不变量 | 目标的当前状态由 sessiond 的 `application/goal` / `kernel/goal` 拥有；板若只转发，就没有独立领域不变量。 |
| owner | 真实状态 owner 是 sessiond；板侧没有 goalunit owner。规划中的 `goal.pause` / `goal.continue` 只登记为 route/adapter。 |
| 所属协议方法 | 规划路由：`goal.pause`、`goal.continue`（尚未加入协议）。 |
| 允许依赖 | 路由适配只允许契约与宿主 `host.invoke` 注册表；不得在板侧复制目标状态机。 |
| 明确不搬的状态 | 目标生命周期、暂停/继续判定、Goal 持久化与恢复。 |

只有出现板侧独立的、无法由 sessiond 判定的目标不变量时，才重新评估建包。

### conversationunit（规划，未建包）

| 项 | 口径 |
|---|---|
| 一句话不变量 | 板最多拥有分页窗口、队列与编辑编排的板侧部分；对话正文、原子编辑结果及恢复状态只能有一个 owner，即 sessiond。 |
| owner | 目标为 `application/hub/units/conversationunit`；当前未实现。若仅路由，归 route/adapter。 |
| 所属协议方法 | 规划归属：`queue.reorder`、`queue.recall`、`session.edit_and_fork`、`history.search`、`conversation.view`、`conversation.chat`、`conversation.recover`。 |
| 允许依赖 | 未来实现只允许标准库、`contract/*` 与 `application/hub` 根包。 |
| 明确不搬的状态 | 对话正文存储、分叉事务、压缩记录、会话 Runtime、前端选中项与滚动锚点。`conversation.recover` 只是 routed read，不得在板侧执行 cold load。 |

### 空转发 unit 清单

| unit | 当前结论 | 合并/删除方向 |
|---|---|---|
| goalunit | **不是 owner**：状态在 sessiond，板侧只转发。 | 不建包；`goal.pause/continue` 放 route/adapter 表。 |
| policyunit | 当前没有板侧独立策略判据。 | 扩容时先做 route/adapter；只有出现审计/视图不变量才建包。 |
| conversationunit | 当前没有板侧独立正文状态。 | 先做 route/adapter；只有队列/窗口不变量跨调用方稳定后才建包。 |
| turnunit | 当前回合状态在 sessiond。 | 先做 route/adapter；只有板侧受理状态出现独立不变式才建包。 |

## 3. 前端本地状态边界

以下状态永远不属于任何 hub unit：

- 当前选中会话；
- 翻页窗口与滚动锚点；
- 输入草稿与本地幂等序号；
- GUI/TUI/headless 的展示 DTO 与 reducer 状态。

前端只消费统一 `port.Push` 投影；三个前端不得各自解释 `HostEvent.Kind/Payload`。

## 4. T0 机器台账

`test/runtime_topology_baseline_test.go` 以 `go list -deps` 的真实闭包为准：

- `infra/hub` 与 `infra/sessiond` 的禁止依赖集合必须与台账**逐字相等**；
- 新增禁止依赖立即变红；
- 依赖消失也会变红，要求同步删除台账项，保证台账只收缩、不变成过期事实；
- `hubForbiddenDeps`、`sessiondForbiddenDeps`、`frontendForbiddenDeps` 先用合成依赖列表
  自证判据，不依赖当前生产闭包恰好覆盖所有分支。

台账记录的是 T0 开工时的真实污染，不是目标态。后续批次应逐项删除，而不是扩大基线。

## 5. 不变量审查问题

1. 这个判断能否由 sessiond 或实际 owner 单独决定？能，则板侧不应保存副本。
2. 新代码是否只剩 `return host.invoke(...)`？是，则放 route/adapter，不建 unit。
3. unit 是否 import 了 `application/hub/server`、连接、帧或前端实现？是，边界错误。
4. 是否复制了权限、凭据、目标状态、正文或 Runtime 判据？是，停止实现并回到归属设计。
5. 新增协议方法是否只改一处 wire 形状，并由宿主注册表白名单认领？否，不得扩容。
