# backend/tool/schedule — 定时任务运维工具面

## 生态位

`backend/tool/schedule` 是**定时任务运维**在模型面上的形状：两把工具

| 工具 | 动作 | 路由组 | 谁能用 |
|---|---|---|---|
| `scheduled_task_board` | `list` / `history` | `ro`（只读、免审批） | 所有主体：主代理、子代理、员工 |
| `scheduled_task_manage` | `create` / `update` / `enable` / `disable` / `delete` / `run_now` | `ctl`（循环控制面） | 现由主代理（root）持有；子代理/员工在 `ctl` 断位 |

它只管**形状**（工具名、描述、JSON schema、入参映射、周期描述、错误语义），
状态与判据全部由宿主注入的 `Port` 转发到 `backend/engine/schedule`。

| 层 | 谁 | 管什么 |
|---|---|---|
| 形状 | 本包 | 工具名 / 描述 / schema / 参数映射 / 回执投影 / 周期描述 |
| 状态与判据 | `backend/engine/schedule` | 任务定义、排期、最小周期、白名单命令、触发与恢复 |
| 装配 | `boot/sessiondapp`（`schedule_tools.go`） | `*assemble.Runtime` 结构满足 `Port`（编译期断言） |
| 存储 | `store/schedule`（全局 JSONL） | `<数据根>/.seelex/scheduled-tasks.jsonl`，append-only |

## 文件结构

| 文件 | 职责 |
|---|---|
| `schedule_tools.go` | 工具名/动作词表、`Port`、注册入口、两个 handler、入参 → `dto.ScheduledTaskSpec` 映射 |
| `schemas.go` | 两把工具的 JSON schema 与模型面描述（对外契约的唯一一份） |
| `views.go` | 快照 → 模型面投影：周期描述、归属、上次运行、写操作回执；`specFromStatus`（enable/disable 还原完整定义） |

## 为什么是"全局看板"而不是新建一份看板存储

定时任务的**定义**在 Seelex 里本来就是全局单一份：`<数据根>/.seelex/scheduled-tasks.jsonl`
不按项目分区、不按会话分片，冷启动 `Restore` 读回的就是全部任务。所以"全局看板"=
把这份既有台账投影成**所有 agent 都能读**的只读视图，而不是另建一张按会话归属的表。
本包不持久化任何东西：读走 `ScheduledTasksSnapshot`，写走调度器既有的
`ScheduleTask` / `UpdateScheduledTask` / `CancelScheduledTask` / `RunScheduledTaskNow`。

`run_now` 也不是第二条执行路径：调度器把这条任务的到期时刻拉到当前，由既有的
tick → `executeTask` 执行并回写，本包不自己起 goroutine。

## 入参与出参

### `scheduled_task_board`

```json
{"action": "list"}
{
  "count": 2,
  "tasks": [{
    "id": "sched_...", "name": "每日站会", "kind": "prompt",
    "schedule": "每天 09:00",
    "enabled": true, "running": false, "one_shot": false,
    "run_count": 3, "last_status": "ok",
    "last_run_at": "2026-11-21T09:00:00+08:00",
    "next_run_at": "2026-11-22T09:00:00+08:00",
    "last_result": "已新建会话 s-1 发起",
    "owner": {"session_mode": "continue_task", "target_session_id": "sched-task", "permission_tier": "full"},
    "prompt": "总结昨天的改动"
  }],
  "commands": [{"key": "auto_get_jobs", "label": "…", "description": "…"}]
}
```

`owner` 是**归属投影**：全局任务没有"项目所有者"，有的是落点与装配——落点模式
`session_mode`（`new_session` / `continue_task`）、`target_session_id`（continue_task
要落到的那条既有任务会话）、显式绑定的旧字段 `session_id`、`workspace_id`、上次实际
落到的 `last_session_id`、触发时的 `permission_tier`。`commands` 是 `kind=command`
的合法白名单键（与调度器登记的是同一份）。

```json
{"action": "history", "id": "sched_...", "limit": 20}
{
  "task_id": "sched_...", "name": "…", "schedule": "每天 09:00", "run_count": 3,
  "last_run": {"status": "ok", "at": "…", "result": "…", "session_id": "s-1"},
  "recent_log": ["[09:00:00] 运行开始", "[09:00:01] 运行完成"]
}
```

`history` 返回的是调度器状态里**有界的运行日志尾部**（`LogTail`，最多 20 条）
加上「上次运行」的投影，不是持久化审计流水：日志只活在进程内，重启后只剩
`run_count` 与上次结果（本域不落盘运行输出，命令输出可能含敏感内容）。

### `scheduled_task_manage`

| action | 必填 | 语义 |
|---|---|---|
| `create` | `name` `kind` + 周期（`period_unit`/`period_value` 或 `interval_seconds`）或 `run_at`；`command` / `prompt` 按类型 | 创建并落盘；`enabled` 缺省 `true`，`session_mode` 缺省 `new_session` |
| `update` | `id` + 与 create 同一套定义字段 | **整体替换**（PUT）；`enabled` / `session_mode` / `target_session_id` 缺省保留当前值 |
| `enable` / `disable` | `id` | 从快照还原完整定义后整体写回；一次性任务显式拒绝 |
| `delete` | `id` | 取消并移除（写墓碑行，重启后不复活） |
| `run_now` | `id` | 立即排入一次执行（异步；之后用 `history` 看结果） |

`update` 是整体替换：缺的字段落零值，由调度器的 `normalizeSpec` 显式拒绝不完整
定义——本包不替模型猜类型、不做部分合并。`enabled` / `session_mode` /
`target_session_id` 是三个例外（缺省保留当前值），避免一次编辑把任务静默停掉、
或把 `continue_task` 的目标会话洗成零值。**显式给了 `session_mode` 就必须重新给
`target_session_id`**：换模式不继承旧目标（`new_session` + 旧 target 是矛盾定义）。

### 落点模式（`session_mode`）

| 取值 | 语义 |
|---|---|
| `new_session`（缺省，也是空值） | 每次触发**新开一条会话**跑这一轮；`workspace_id` 决定新会话的项目装配 |
| `continue_task` | **继续既有的任务会话**：把 prompt 投给 `target_session_id` 那条会话，保持它的上下文与 worktree |

词表封闭（`dto.ScheduledSessionModes`），未知值显式拒绝。旧字段 `session_id` 仍被
接受：只给 `session_id` 的定义在归一后等同 `continue_task` + `target_session_id`
（行为与历史一致）；`new_session` 与任何目标会话同时出现会被拒绝。

实现位置（一份判据、不是两份）：

| 层 | 位置 | 管什么 |
|---|---|---|
| 词表 / 默认值 | `contract/dto` 的 `NormalizeScheduledSessionMode` / `ScheduledSessionModes` | `new_session` / `continue_task`，空 = `new_session` |
| 定义归一 | `backend/engine/schedule` 的 `normalizeScheduledSession` | 模式 ↔ 目标会话的搭配、旧 `session_id` 兼容、冲突拒绝 |
| 触发执行 | `boot/sessiondapp` 的 `ScheduledPromptExecutor` | `continue_task` → `SubmitToSession(target)`；其余 → `StartScheduledSession`（新会话） |

`run_now` 的三条显式拒绝来自调度器：任务不存在 / 已停用（先 `enable`）/ 正在运行
（同一任务不重叠执行）。

## 错误语义

- 参数不是合法 JSON、`action` 为空或未知：显式报错并列出可选动作；
- `id` 必填的动作缺 `id`、`history` / `update` / `enable` / `disable` 找不到任务：
  显式报错，不返回空历史、不返回零值定义；
- `run_at` 不是 RFC3339：显式报错（不按本地时区猜）；
- 定义本身不合法（周期搭配、最小周期、白名单命令、未知类型、未知插件/档位）：
  调度器的 `normalizeSpec` 报错原样上抛，本包不改写、不兜底。

## 依赖方向

允许：标准库、`contract/dto`（任务快照、定义与运行状态词表）。
不允许：依赖 `backend/engine/schedule`（域实现）、`boot`、`application`——本包只认
`Port`；不允许直接读写 `.seelex` 下的任何文件。

## Review 指南

- 读面是否只做投影：出现任何"重算排期 / 过滤任务归属 / 自建存储"就是越界；
- `enable` / `disable` 是否从快照还原**完整**定义（周期任务的快照 `RunAt` 是下次运行
  时间，照抄会把它改成一次性任务）；
- 新增动作是否只有一个路由组：读动作进 `ro`、写动作进 `ctl`，且
  `policy.DefaultPermissionGroupList` 与本文档同步；
- 工具是否只在 master 分支注册：它必须注册在进程级 Runtime 上，worker 任务会话共用。

## 测试与验证

```text
go test ./backend/tool/schedule/ -count=1
go test ./test/ -run TestEveryRegisteredToolDeclaresGroups -count=1   # 分封门禁
```
