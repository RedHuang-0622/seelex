# Seelex GUI long-session Computer Use result

日期：2026-11-06

本文件记录实际 GUI 观察与修复证据，不把剧本中的预期当成已通过结果。

## 现场

- 工作区：`C:\Users\redre\Documents\seelex-cu-long-session-2026-11-06`
- 隔离数据：`C:\Users\redre\Documents\seelex-cu-long-session-2026-11-06-data`
- GUI：同目录 `app\seelex_gui-fixed.exe`
- 修复后的会话宿主：`app\seelex-sessiond.exe`

## 启动拓扑发现

第一次只执行了：

```text
seelex_gui.exe -frontend gui -store ...\sessions -plugins G:\Program\go\seelex\plugins
```

进程表只有 `seelex_gui.exe`。原因是 GUI 未显式给 `-topology` 时默认 `mono`，
该轮不能证明 hub/sessiond 解耦。

补建 hub/sessiond 后改用：

```text
seelex_gui.exe -frontend gui -topology=split \
  -store ...\split-sessions \
  -plugins G:\Program\go\seelex\plugins
```

并设置：

```text
SEELEX_HUB_BIN=...\app\seelex-hub.exe
SEELEX_SESSIOND_BIN=...\app\seelex-sessiond.exe
SEELEX_HUB_STATE_DIR=...\data\hub
```

实测进程树：

| 进程 | 角色 | 观察 |
|---|---|---|
| `seelex_gui.exe` | 驱动/前端 | 只负责窗口与驱动端口 |
| `seelex-hub.exe` | 控制板 | 单实例、pipe、路由与宿主管理 |
| `seelex-sessiond.exe` | 会话宿主 | 父进程是 hub，承载具体 session |

因此 split 启动链和跨进程通信已经实际成立；此前“只有 GUI”不是 split 链路
自身静默降级，而是启动命令未指定 split。

## 已观察行为

1. 普通 `todo_init` 与三次 `task_add` 在聊天轨迹中成功。
2. 普通工具完成后，右侧工作台仍显示 `0/0 未完成` 和“暂时没有 todo 项”。
3. 后续打开/派生 subagent 后，工作台刷新为：
   - TODO：6 项，2 项未完成；
   - TASK：3 项，均为 pending；
   - SUBAGENT：2 项，均完成。
4. `subagents_dispatch` 返回 `bs-1`、`bs-2` 两个 job handle，说明后台派发本身成功。
5. `task_check_node` 报 `no task structure is loaded`；task:7/8/9 未真正转为完成。
6. 修复后的 Python fixture 测试实际为 `Ran 3 tests ... OK`，但这只证明 fixture
   代码，不证明 Seelex 的 task 状态已正确收口。

## 根因与修复

`board.changed` 的 payload 内 `revision` 是单 Board 本地序号；实际发布却把它
复用于会话事件 envelope。前端按快照会话 revision 丢弃“陈旧”事件，因此从 1
开始的 Board revision 被吞。subagent 刷新会触发新的整份快照或较高 revision
刷新，所以工作台此时才显形。

红灯用例：

```text
go test ./application/assembly/integration \
  -run '^TestBoardChangedCarriesViewRevision$' -count=1
```

修复前：

```text
board.changed event revision = 1, want a view revision greater than 41
```

修复后该用例通过。修复把 envelope revision 改为会话视图 revision：

- `application/execution/table/runtime.go`
- `application/assembly/service_assembler.go`

并新增前端协议用例，钉住“envelope revision”和“Board 本地 revision”独立。

## 已通过验证

```text
go test ./application/assembly/integration -count=1
go test ./application/execution/... -count=1
go test ./boot/sessiondapp -count=1
```

以上均通过。尚需用修复版 sessiond 重跑实际 GUI 普通 Todo/Task 更新，并继续
teammate 与冷恢复轮次。

## 后续实机复测

在修复版 GUI/sessiond 上重新建立空白项目会话，普通回合只调用
`todo_init` 与 `task_add`，没有调用 `subagents_dispatch`。回合完成后右侧工作台立即显示：

- TODO：`e2e-todo-a`、`e2e-todo-b`，`2/2 未完成`；
- TASK：`e2e-task-a`，状态 `pending`。

这证明普通工具路径不再依赖 subagent 才能刷新工作台。

## 实际发现的三个跨进程/组装阻塞

### 1. host.invoke 的 RPC context 被异步回合继承

`conversation.chat` 是受理型 RPC，但回合 context 原先从单次
`host.invoke` context 派生。处理函数返回后 `handleInvoke` 立即 cancel，
异步 runner 尚未进入 stream 就被取消。

红灯：

```text
go test ./boot/sessiondapp \
  -run '^TestHostInvokeTurnContextOutlivesRPC$' -count=1
```

修复前：`host.invoke did not detach ... context canceled`。
修复后：通过。`SessionP2Invocations` 的 Chat 入口改用
`context.WithoutCancel`，保留 context values，但回合寿命不再绑定单次 RPC。

### 2. ToolHook 捕获了 nil WorkTable runtime 的方法值

`workTableRuntime` 在 conversation turn 组件之后才构造，但装配代码提前保存了
`service.components.workTableRuntime.RefreshFromSources` 和
`NotePersistedFact` 的方法值。方法值捕获的是当时的 nil receiver，普通工具完成
因此调用空操作；subagent 生命周期走另一条刷新入口，才会事后补齐 Board。

红灯：

```text
go test ./application/assembly/integration \
  -run '^TestToolCompletionPopulatesBoardSnapshot$' -count=1
```

修复前：Todo Board 的 `Rows` 为空。修复后：通过。两个回调都改为延迟解析当前
runtime，并保留 nil guard。

### 3. runtime.changed 覆盖前端组合表

`runtime.changed` reducer 原先只替换 `snapshot.runtime`。后端 RuntimeState
携带 `boards`，但后端不再生成统一 `work_table`；直接替换会把已有
`work_table` 清空。

红灯：

```text
node --test gui/frontend/dist/board-domains.test.mjs
```

新增用例 `runtime.changed recomposes WorkTableView from domain boards`
修复前 actual `[]`，修复后从 Todo/Task Board 组合出两行。

## Teammate 实测

- 团队：`verify-release-readiness`；
- member：`verify`；
- milestone：`m1-verify`；
- work item：`wi-verify-tests-json`；
- 团队 Board、成员和工作项均成功投影；
- 成员 subsession 实际启动并上报了 `todo_status/glob/read_file/mcp_list/skills_list`
  等工具活动，但三轮 `bteam-1/2/3` 都在写出最终结果前退出；
- leader 只读复核后把工作项验收为 `done/100%`，团队 Board 显示
  `1/1` 工作项完成、里程碑 `100%`；
- `team_close` 被宿主守卫拒绝：清理 teammate 持久会话需要跨会话删除，
  当前 sessiond 受 D11 写作用域保护，不能执行；团队仍为 `active`。

这是明确失败，不是“团队验证通过”。主会话复核的 fixture 结果仍有效：

```text
python -m unittest discover -s tests -v
Ran 3 tests ... OK, EXIT=0

python src/release_check.py data/releases.csv
{"blocked": 2, "invalid": 1, "packages": ["cli","desktop","docs","parser","worker"],
 "ready": 2, "total": 5}, EXIT=2
```

## 冷恢复实测

停止 GUI、hub、全部 sessiond 后，以同一 `-store` 和同一 hub state 目录重启：

- 会话正文恢复；
- Teamwork Board 恢复，工作项仍有 `done/100%`、成员与审计都在；
- Todo/Task Board 没有恢复，工作台显示 `0/0` 和“暂时没有 todo 项”。

落盘探查只看到 message/team/tool-result 等模块，没有 TaskRecord 模块；当前
`saveSessionTurnCommit` 只写 tool result、messages 和 compactions，
`record.Tasks` 未进入 V8 存储。该缺口需要新增 task 事实持久化 owner 或明确的
冷重建协议，不能在 UI 层从聊天文本猜测。

## 当前未收口

1. Todo/Task 权威 TaskRecord 在 sessiond 冷恢复后没有持久来源。
2. `team_close` 缺少由 hub 执行的跨会话 teammate 会话回收 RPC。
3. readonly teammate 的 subsession 三轮均未产出最终结果；需要查其工具策略
   （无法运行 bash）和退出协议，不能以 leader 代跑冒充成员级成功。
