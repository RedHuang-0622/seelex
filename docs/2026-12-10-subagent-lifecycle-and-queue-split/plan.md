# 子代理生命周期治理 + 消息队列拆状态（2026-12-10）

> 状态：设计稿（未实施）。口径来源：用户 2026-12-10 指令。
> 前置事实：`C:\Users\redre\Desktop\issue.md`（本轮调研定位的四组缺陷）。

本方案回答两件事：

1. **子代理不再"跑完即销项"**：`success` 只表示"这一轮工作做完了"，生命周期结束只能由 main agent
   显式 `subagents_close` 推动；派发工具统一为一个、支持批量与复合参数、按设置做授权校验。
2. **消息队列拆成两个状态**：`queue_draft`（未定，本地，可拖拽/可编辑/不计入 loop 诊断）
   与 `pending`（已定，服务端权威，loop 扫描）。不再有"乐观行 vs 权威行"两套下标。

---

## 一、子代理生命周期

### 1.1 三套状态必须解耦（当前是混在一起的）

| 面 | 状态 | 谁改 | 现在的问题 |
|---|---|---|---|
| **工作结果** | `queued/running/done/failed/interrupted` | 执行面 | 被当成生命周期终点 |
| **作业行** | 内存/板子作业句柄，`bg_manage(op=done)` 收口 | 调用方 | 收口时**删掉子代理记录**（`runtime_tools.go:156` → `releaseSubagentRecord`） |
| **生命周期** | 新增 `closed` | **只有 main agent 显式 close** | 现在不存在 |

目标状态机：

```
派发 ──► running ──► success / failed / interrupted        （工作结果，可续跑）
                        │
                        └──► closed   （唯一销项途径：subagents_close）
```

- `success` 之后：Session、记录、上下文、worktree **全部保留**；可以继续 `subagent_message` 追问，
  也可以原 id 重派（`EnsureNode` 已有"终态复用则重置 queued"的语义）。
- `closed` 之后：记录**归档而不删除**（修"销项即删"——正文落点只有一份，删索引等于删取回入口）；
  worktree 按 1.5 释放；Session 转为只读可查，不再派活。
- `bg_manage(op=done)` 只收口**作业行**，不再触碰子代理记录（这条钩子要拆掉）。

### 1.2 新工具：`subagents_close`

```jsonc
{
  "ids":    ["verify-commit", "audit"],   // 与 scope 二选一/可组合
  "scope":  "finished",                   // finished | all | tree:<rootID>
  "force":  false                         // true 才允许关闭 running（先 kill 作业再关）
}
```

- 返回逐条结果：`{id, closed: bool, reason: "closed"|"running"|"unknown"|"not-finished"}`。
- 默认拒绝关闭 running 的子代理（`reason="running"`），`force=true` 时先 `op=kill` 再关。
- `scope:"tree:<rootID>"` 关闭整棵子树（含后代）。这是"拓扑 close"的唯一入口。
- 幂等：已 closed 的 id 再关返回 `closed:true, reason:"closed"`。

### 1.3 派发工具：一个工具，批量与单次同一路径

入参（新口径，旧字段名在一版内兼容映射）：

```jsonc
{
  "subagents": [
    {
      "name":    "verify-commit",       // 稳定 id（旧 id），缺省由 prompt 哈希生成
      "role":    "general-purpose",     // 旧 profile；受角色列表约束
      "worktree": true,                 // 可选；设置未开启时必须省略（见 1.4）
      "prompt":  "核实 ec145e47 …",      // 旧 goal
      "context": {                      // 可选：注入初始上下文
        "files":  ["gui/frontend/dist/components.js"],
        "notes":  "只读任务，不要改文件",
        "session": "s-…"                // 可选：继承某会话的上下文切片
      },
      "max_loops": 40
    }
  ],
  "max_concurrency": 2,
  "timeout_sec": 1200
}
```

规则：

- `len(subagents) == 1` 就是"单次派发"，**不存在两条执行路径**（同一个 `Tool.Handle`，同一套校验）。
- 同批内 `name` 必须唯一（否则 `E_DUP_NAME`），逐条命名缺失时按 `prompt` 的 sha256 前 8 位补齐。
- 校验顺序（fail fast，整批拒绝，不部分派发）：
  1. `name` 唯一性 → 2. `role` 经 `profiles.ResolveForDispatch` → 3. **worktree 授权**
  → 4. 插件可见性（`validateDispatchPlugins`）→ 5. `max_loops` 不越进程天花板 → 6. 并发上限。
- 错误码（结构化，GUI 直接展示）：`E_ROLE_UNKNOWN` / `E_WORKTREE_NOT_PERMITTED` /
  `E_PLUGIN_INVISIBLE` / `E_LOOP_CEILING` / `E_DUP_NAME` / `E_EMPTY_BATCH`。
- 兼容期：`id/profile/goal` 与 `name/role/prompt` 双读，双写一版后在下一版移除旧名。

### 1.4 worktree 授权（把"描述"变成"设置"）

新增设置项（`seele.yaml` + 设置页）：

```yaml
subagents:
  worktree:
    enabled: false        # 默认关：与当前实现一致（现在根本没建过 worktree）
    retain_days: 7
```

- `enabled=false` 且入参出现 `worktree` 字段（无论 true/false）→ 返回
  `E_WORKTREE_NOT_PERMITTED`，文案明确："用户未在设置中开启 subagents.worktree，请去掉 worktree 参数"。
  注意：**出现即报错**，不是忽略——否则调用方会以为自己拿到了隔离。
- `enabled=true` 且 `worktree=true` → 真建（复用 `backend/tool/worktree`），把子代理的
  project scope 指向该 worktree，派发收据里回填 `worktree` 路径与分支。
- `enabled=true` 且 `worktree=false`/省略 → 共享主工作区，收据里必须显式标记
  `workspace: "main"`（禁止静默）。
- 顺带修正：工具描述里 `worktree-isolated` 这种无条件承诺要按设置动态生成。

### 1.5 关闭时的资源处置

| 资源 | close 时 | 依据 |
|---|---|---|
| worktree | 释放（`git worktree remove`），有未合并改动则保留并回报 | 与 work-item 的 release 判据同源 |
| 记录 `subagents/<mainID>-<subID>.json` | **归档**（`state=closed`），不删 | 修 issue.md §2.1 |
| Session | 保留只读；`subagent_message` 拒绝新的派活 | 用户原话："你不知道啥时候会需要继续" |
| 作业行 | 若还在跑先 kill，再收口 | 与 `subagents_close(force)` 一致 |

---

## 二、消息队列拆状态

### 2.1 现在的病根（issue.md §1）

队列只有一份状态，既当"用户还没定稿的草稿"又当"loop 要扫描的待发项"：

- 前端有乐观投影（`client-state.js projectOptimisticSubmissions`），后端有权威队列，
  **两套下标**导致撤回/换序要在"投影下标 vs 队列下标"之间换算，错一格就 out of range；
- durable 镜像没有 remove/reorder（`SessionQueuePort` 五个方法里没有），撤回/换序无法落盘；
- `queueMarkConsumed` 按"全部 queued 项"标记，把被撤回的条目也标成本轮已发。

### 2.2 目标：两个状态、一次提交

```
input_bar ──键入/回车──► queue_draft (queued, 未定)
                            │  拖拽换序 / 拉回输入框改内容 / 删除      ← 全部本地，不打后端
                            │
                         mind send（用户点发送 或 主代理显式 promote）
                            ▼
                     pending (determined, 服务端权威)
                            │  loop scan（只扫这一段）
                            ▼
                        consumed（本轮）
```

关键约定：

1. **`queue_draft` 是本地事实**：只存前端 store（并可选镜像到会话 draft 文件），
   任何增删改序都不产生后端写。因此它天然可拖拽、可编辑——不需要下标换算。
2. **`queue_draft` 不进入 loop 诊断**：`queued_count` / "消息队列行数" 只统计 `pending`。
   草稿只在 GUI 上可见，对 loop 完全不可见（避免 loop 把草稿当待发项）。
3. **`mind send` 是一次整批提交**：`queue.commit(session_id, items[], client_msg_id[])`。
   服务端一次性写入内存队列 + durable 镜像（带真实 `requestID`），保留顺序。
   提交是幂等的：同 `client_msg_id` 重复提交不重复入队。
4. **`pending` 的编辑（撤回/换序）走服务端**，且**镜像必须同步**（新增
   `QueueRemoveWorkspace` / `QueueReorderWorkspace`，或一条 `QueueReplaceWorkspace`）。
   这条修掉 issue.md §1.2~1.5。
5. **乐观投影下线**：`projectOptimisticSubmissions` 里 `optimisticQueue` 那一段整体删除，
   投影只剩"服务端权威 pending"。`recall-local` 与 `recall` 的两种撤回语义随之合并为
   "从 draft 拉回输入框"（纯本地）与"撤回 pending"（服务端）各一颗、文案不同。

### 2.3 wire 变更（一版双写）

| 旧 | 新 |
|---|---|
| `chat.input_queue_items` | `chat.queue_pending_items`（权威）+ `chat.queue_draft_items`（本地回显用） |
| `chat.queued_count` | `chat.pending_count`（只算 determined）+ `chat.draft_count`（仅 GUI） |
| 旧字段保留一版，值为"pending + draft 拼接"，供未升级的消费方 |

新增 RPC：`queue.commit`、`queue.recall`（改为按 `client_msg_id` 或 pending 下标）、
`queue.reorder`（同上）、`queue.draft.save`（可选，跨进程草稿）。

### 2.4 与 split 形态的关系（用户强调的点）

旧 mono 单进程里队列是进程内结构，"想怎么传就怎么传"；split 之后队列跨进程，
必须满足：

- **草稿归前端**（不跨进程），**已定项归服务端**（跨进程、可持久化、可恢复）；
- 每一次 draft→pending 只有一个入口（`queue.commit`），因此 `client_msg_id` 是唯一幂等键；
- loop 只信服务端 `pending`，不再需要"猜哪些是乐观行"。

---

## 三、实施切片（按依赖顺序，每片可独立验收）

| 片 | 内容 | 关键触点 | 验收 |
|---|---|---|---|
| **S1** | 派发工具统一入参（name/role/worktree/prompt/context + 批量）+ 结构化错误码 + 兼容映射 | `backend/tool/fork/types.go`、`tool.go`、`runtime_subagent.go` | 批量 3 条一次派发成功；role 不存在/重名/越界各自返回对应码 |
| **S2** | `subagents_close` 工具 + 生命周期 `closed` 态 + 拆掉"作业销项即删记录" | `runtime_subagent_manage.go`、`runtime_tools.go:156`、`subagent_tree.go` | success 后记录仍在；只有 close 才归档；`bg_manage(op=done)` 不再删记录 |
| **S3** | worktree 设置项 + 授权校验 + 真建 worktree 与 scope 绑定 | `seele.yaml` 解析、`backend/tool/worktree`、`application/limit/gate` | 未开启带 `worktree` → `E_WORKTREE_NOT_PERMITTED`；开启后子代理 cwd 落在 worktree |
| **S4** | 前端 draft store：可拖拽/可编辑/删除/不计入诊断 | `client-state.js`、`components.js`、`app.js` | 3 条草稿任意换序不触发任何 RPC；`pending_count` 保持 0 |
| **S5** | `queue.commit` + durable 镜像支持编辑 + loop 只扫 pending | `application/conversation/queue.go`、`kernel/session/queue_wire.go`、`store/queue_consume.go` | 撤中间一条后本轮失败，撤回内容**不**回到草稿；重启后不重发撤回项 |
| **S6** | 下线乐观投影与 `recall-local` 双口径 | `client-state.js`、`app.js` | 队列下标只有一套；issue.md §1.6 的 NaN 落点问题随之消失 |

---

## 四、待你拍板的四个口径（括号内是我的默认）

1. **draft 存哪**（默认：前端 localStorage；可选镜像到会话 draft 文件以跨进程存活）。
2. **谁能触发 draft→pending**（默认：只有用户点发送；主代理不自动 promote，避免"我没发却被发了"）。
3. **close 后 Session 是否可继续对话**（默认：只读可查、拒绝新派活；要继续就重派同 id）。
4. **旧字段兼容**（默认：双写一版，下一版移除 `id/profile/goal`）。

---

## 五、明确不做

- 不改 loop 的扫描语义（只改"它扫到哪一段"）。
- 不动 `subagent_dispatch`（工作项链）的 worktree 行为，只让 fork 面与它共用同一份授权判据。
- 不在本方案里做"子代理自动续跑"（重生/重试策略），只保证"关闭是显式动作、未关闭可续"。

---

## 六、工具面统一（2026-12-10 第二轮增补）

### 6.1 现状：一张人口，16 个工具名，三族动词

| 族 | 工具名 | 落点 |
|---|---|---|
| 普通派发 | `fork_subagents` | `runtime_subagent.go:375` |
| | `subagent_manage` | `runtime_subagent_manage.go:17` |
| goal 族 | `subagent_dispatch` `subagent_message` `subagent_context` `subagent_items` `subagent_accept` `subagent_fail` `subagent_recover` | `tool_shapes.go:23-29` |
| 计划结构 | `goal_plan` `goal_work` `goal_item` `goal_milestone` `goal_close` | `projection.go:366-367` |
| 目标栈 | `goal_begin` `goal_update` `goal_done` | `registry.go:951/969`、`tools.go:1071/1089` |

四处实锤耦合：

1. 同一动作两入口：`fork_subagents(subagents[])` vs `subagent_dispatch(role|item)`；
2. 同一"结束"两词两副作用：`subagent_manage(op=done)`（retire 且**删记录**）vs `subagent_accept`（释放 worktree、写回看板）；
3. 同一批人三视图：`op=observe`（作业行）/ `subagent_items`（甘特）/ `subagent_context`（花名册）；
4. 同一"看正文"两语义：`op=fetch`（推进游标、终态退役）vs `subagent_context(include_body)`（非消费 peek）。

四处隐藏耦合：

| 位置 | 现象 |
|---|---|
| `runtime_role_turn.go:676` | `teammateExcludedTools = ["fork_subagents"]`：递归边界靠工具名硬编码 |
| `runtime_subagent_resume.go:242/416` | `DirectDispatch("fork_subagents")`：工具名当内部 API |
| `policy.go:149-151` / `execution_class.go:66` | 两族塞进同一限流组，执行类只标了 `subagent_manage` |
| `decls.go:95/213/222/232/242` | 按调用方重复分配两族工具，可见性矩阵分裂 |
| `presentation.go:129` | `unknown handle` 兜底同时接住三个工具名：句柄族靠字符串猜 |

### 6.2 方案：一个工具 + `action`

```
subagents(action)
  dispatch | list | read | send | settle | kill | close | recover
```

| action | 合并 | 口径 |
|---|---|---|
| `dispatch` | `fork_subagents` + `subagent_dispatch` | 统一入参；`item` 给了就绑工作项（DAG 闸门），不给即自由派发；len==1 即单次 |
| `list` | `subagent_manage(observe)` + `subagent_items` + `subagent_context` | 一张表：id/name/role/state/gate/item/handle/workspace/started/ended |
| `read` | `subagent_manage(fetch)` + `subagent_context(include_body)` | **默认非消费**；`consume:true` 才推进游标 |
| `send` | `subagent_message` | item 由 id 反查 |
| `settle` | `subagent_accept` + `subagent_fail` | `outcome` 二选一，副作用一致 |
| `kill` | `subagent_manage(kill)` | 成果保留可读 |
| `close` | 新增 | 唯一销项途径 |
| `recover` | `subagent_recover` | —— |

不合并的边界：`goal_*`（目标栈 + DAG 结构）保留，但**不再拥有** dispatch/settle 等生命周期动词，只引用 id；
`bg_job_manage` 只认 `bt-*`，`subagents` 只认 `sa-*`。

迁移三步：① 旧名做别名壳（返回体带 `warnings:[deprecated …]`）；② 内部调用点改调 Go 层函数；
③ 一版后删旧名，可见性/限流/执行类矩阵按"工具 + action"重写。

### 6.3 切片调整

原 S1 改为 **统一工具面**：`subagents` 一工具 + `dispatch/list/read/send/settle/kill` + 旧名别名 +
句柄族单一化 + 解掉 6.1 的四处隐藏耦合。验收：同一批 3 条子代理 6 个 action 全程走通；
`list` 一表顶三视图；旧名调用只出 warning、行为零差异。S2（close + closed 态）、S3（worktree 设置）不变。

---

## 七、第三轮修订：工具面按动词拆分（取代 §6.2 的单工具方案）

决策依据（Claude Code 的 `Task*` 动词族与 `TaskOutput` 被废改 `Read`、Anthropic 的"互不重叠 / 可选参数>3 就拆 /
命名空间化"、OpenAI ≤20 工具预算、Berkeley·ToolLLM·MetaTool 的重叠代价）与 `bg_job_manage` 的完整拆解、
图标规范，集中记录在桌面文档 `job_manage-拆解方案与图标.md`。

最终工具集（11 个，零重叠）：

| 域 | 工具 |
|---|---|
| job（运维） | `job_list` `job_output` `job_kill` `job_close` |
| subagents | `subagents_dispatch` `subagents_list` `subagents_output` `subagents_send` `subagents_settle` `subagents_kill` `subagents_close` |

- 全局动词表：`list / output / dispatch / send / settle / kill / close`；`observe/fetch/done/retire` 废止。
- 两域共用四个动词的同一语义与字段名：`*_output` 默认非消费（`consume:true` 才推进）、`*_kill` 保留成果、
  `*_close` 归档不删、`*_list` 一表顶多视图。
- 状态词汇不变：`queued → running → settled(accept|fail) → closed`。
- §6.2 的 `subagents(action=…)` 方案作废；S1 的验收改为：11 个工具落位、旧名别名带 warning、
  `subagents_output` 连读两次内容一致、`job_close` 不删子代理记录。
