# Session 单一事件源与领域 Board 实施记录

> 状态：已实现，全量验证通过，未 commit/push。本文记录当前代码事实，不替代 `plan.md`。

## 2026-11-06 Goal 增量：P3 Todo/Task 冷恢复

状态：P0a/P0b/P1/P3 的定向门禁已实现；Goal 的 P4/P5 与 split 实机复测仍未完成。

- `store/task` 成为会话级 TaskRecord 聚合唯一 owner，文件为
  `<sessionRoot>/task-state.jsonl`；`store.Stores.TaskStates` 是生产装配入口。
- Application 新增 `TaskStateStore` 窄端口；sessiond/mono 组合根负责把 opaque
  session ID 解析为 project/session key，并维护单调 `revision`。
- task-change consumer 与 `NotePersistedFact` 都提交整份聚合；相同内容/水位幂等，
  内容变化推进 revision，watermark-only 更新保持 revision。
- 冷发布先加载 TaskRecord 聚合，再挂 context 和切 task registry；聚合缺失才回退
  旧 `SessionRecord.Tasks`，加载失败在挂接前显式终止。
- 新增真实 Assembly 三次启动用例，验证两次 sessiond 换代后 Todo 顺序/状态、
  Task ID/状态与 BatchID 不漂移。

证据：

```text
go test ./boot/sessiondapp -run '^TestRunSessionAssemblyRestoresTaskStateAcrossTwoGenerations$' -count=1
go test ./boot/sessiondapp ./application/session/cold ./application/execution/table ./application/execution/toolhooks -count=1
```

## 2026-11-06 Goal 增量：P5 Board 与团队收口

- 协议升到 v21，新增 `host.subsession.reclaim`。sessiond 的 `HubSessionResetter`
  只提交主会话与目标会话 ID，不再尝试在 D11 写权域内删除兄弟会话。
- hub 的 `hubSubsessionReclaimer` 从持久团队计划与绑定账本校验目标归属，
  主会话、外部会话和未绑定会话均拒绝；删除与 workspace unbind 在 hub 无写权域
  执行，重复回收幂等。
- WorkTable lifecycle 已分离刷新面：Task/async 只刷新 Todo/Task Board，
  TeamworkBoard 事件只刷新 Teamwork Board；全量 refresh 仅用于显式全量校正。
- subsession 记录装饰层原先把生产正文误认为旧 `host.item_delta`，现已改为消费
  `application.event(message.delta)` 并保留单版本 `item.delta` 兼容，修复
  teammate 有模型输出但终态 `Summary/ResultJSON` 为空的根因。

定向测试日志：`p5-targeted.log`、`p5-hubapp-reclaim.log`、
`p5-sessiond-reclaim.log`、`teammate-output-red.log`、`teammate-output-green.log`。

## 2026-11-06 Goal 增量：frontend 生命周期与全局关闭

- 协议升到 v22，新增 `frontend.close`。hub 从 hello 读取 frontend ID/PID，单个关闭
  先停 observer/连接，再终止该 PID；其他 frontend 与 sessiond 不受影响。
- `board.shutdown(wait=true)` 成为同步 barrier：先等全部在线 sessiond 退出，再由 hub
  吊销并终止全部 frontend，最后关闭 hub。
- 启动路径保持 frontend-first：frontend 进程进入后探测用户 state dir，已有在线 hub
  直接复用，缺失才初始化。
- Windows/Linux/macOS 使用同一 systray 菜单：`关闭当前前端` 与 `全局退出` 两个入口。
- 生产 `hubclient` hello 现在上报 frontend PID；此前只有手写测试 hello 带 PID，
  真实 GUI 的 `frontend.close` 会报“没有可关闭的 frontend 身份”。
- 最后一个 frontend 离开且没有在册 sessiond 时，`--exit-when-drained` hub 自退；
  仍有 sessiond 时 hub 保持，供后续 frontend 复用。host 兼容性探针断开不触发该判据。
- `frontend.close` RPC 失败时只做当前进程本地退出，不再回退到 `board.shutdown`，
  避免一次单前端关闭越界收掉 sessiond/hub。

定向测试日志：`frontend-lifecycle-targeted-2.log`。

## 已完成

- 协议升到 v20。sessiond 使用 `host.event.publish` 发布实时事件，hub 不保存第二份
  会话事件库；`host.append` 只保留方法名并返回显式迁移错误。
- 崩溃恢复只有一个写者：新 sessiond 在 register 后读取本机 in-flight 标记，先本地写
  `turn.interrupted`，再发布 live event。hub 只记录 takeover，不读旧 journal 补写。
- sessiond host facts 由 `HostFactWriter` 写入既有 append-only 事件库；execution fact
  与 host fact 共用唯一持久 seq，live event 携带同一 `source_seq`。
- workspace mutation 由 sessiond 写 `workspace.changed` 审计事实，回执携带
  `audit_seq`/`audit_error`；调用者身份由 hub 在 `host.invoke` 边界注入。
- settings owner 持久化到 hub state dir，scoped patch 使用统一 JSON merge；
  新宿主 register 读取完整 snapshot，delta 版本断档时 hub 主动下发完整 snapshot。
- 四个 Board（Todo/Task/Subagent/Teamwork）拥有独立 actor 和 snapshot。相同内容在
  `persisted_seq` 前进时仍发布 watermark-only 更新；actor 错误上抛，不静默吞。
- GUI/TUI 冷快照从 `Runtime.Boards` 组合 `WorkTableView`；TUI 切换会话会清空旧
  Board map。旧 `worktable.changed` 事件常量、GUI/TUI listener、协议白名单、后端
  publisher 与相关测试已删除。
- hub `framework-events.json` 变为只读 legacy `EventHistory`：保留迁移、旧 busy 与
  孤儿审批兼容；新孤儿处置以 decision ledger 为持久事实，并在读取时叠加到旧审批。

## 删除清单

| 旧实现 | 新唯一位置 |
|---|---|
| `boot/hubapp/hub_journal.go` / `hostEventJournal` | `boot/hubapp/hub_legacy_events.go` 只读 reader |
| `application/hub/hostappend.go` / `AppendHostEvents` | sessiond `HostFactWriter` + `host.event.publish` |
| hub register 内 `recoverAfterTakeover` 写链 | sessiond in-flight recovery |
| `kernel/worktable/worktable_publisher.go` | 四个 Board actor + frontend composition |
| `worktable.changed` 事件词表/listener/publisher | `board.changed` |
| 后端统一 WorkTable 快照 owner | `Runtime.Boards` + `WorkTableView` |

## 结构证据

```text
rg "hostEventJournal|AppendHostEvents" --glob '*.go' .
# 无结果

rg "worktable.changed" --glob '*.go' gui/frontend/dist
# 仅保留“旧事件已退出白名单”的删除门禁测试与迁移说明
```

根 store 生产 import 保持 14 条台账；新增 `internal/jsonpatch` 与六个 Board 包已按
facade 依赖闭包白名单登记，`internal/jsonpatch` 配备 README。

## 验证

- 定向红→绿：legacy journal + in-flight 同时存在时只产生一条 `turn.interrupted`；
  host fact 与 execution fact 交错时持久 seq 唯一递增。
- `go test ./... -count=1 -timeout=360s`：通过。
- `go build -tags "gui,desktop,production" ./...`：通过。
- `go vet ./...`：通过。
- `node --test gui/frontend/dist/*.test.mjs`：1112/1112 通过。
- `python scripts/check_gui_ports.py`：通过。
- `python scripts/check_readme_refs.py`：通过（仅报告仓库既有未链接文件提示）。
