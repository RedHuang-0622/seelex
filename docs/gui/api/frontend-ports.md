# 前端对接的后端端口清单

> 读者：做前端页面重构的子代理。**先读本清单，再动手**——它回答"这个页面要接哪些后端端口、哪些已有、哪些缺"。
> 事实源：代码（`gui/bridge_*.go` / `contract/**` / `gui/frontend/dist/protocol.js`）。本文档是**投影**，与代码不一致时以代码为准，并回头修本文档。
> 刷新方式：`python scripts/check_gui_ports.py --verbose`（对齐检查）、`python scripts/port_census.py`（重新生成 `gui/frontend/dist/port-census.html`）。
> 最近核对（2026-12-11，队列与子代理方案落地后重新生成）：Bridge 导出 **135** 个方法、前端字面调用 **104**、invoke 调用点 **149**（其中 **未解析 2**）、EventsOn 通道 **3**。`port-census.html` 已重新生成，`python scripts/port_census.py --check` 退出码 0。
> `check_gui_ports.py --verbose` 的 149 个调用点里，字面 145、`composerSubmitPlan` 动态分发 2、方法名为变量的 2 —— 后两类是动态分发而非缺失端口，重构时注意别把它们当成字面调用漏掉。

---

## 0. 三类端口

| 类 | 载体 | 前端消费点 |
|---|---|---|
| **调用** | Wails `Bridge` 方法（`gui/run_wails.go` 只 Bind `Bridge`） | `invoke("方法名", ...)` |
| **事件** | `seelex:event`（主事件流）、`seelex:ready`（订阅换代基线快照）、`seelex:terminal`（终端输出） | `protocol.js` → `client-state.js` reducer |
| **快照** | `protocol.Snapshot` 字段 | `snapshot-shape.js` / 各视图模块 |

事件流实现：`gui/view_stream.go` 的 `frameViewStream.pump`（帧 → `protocol.Event`，gap → `resync.required`）。

---

## 1. 消息队列（本次改造的核心）

### 1.1 现状端口

| 能力 | 端口 | 位置 |
|---|---|---|
| 提交单条（带提交身份） | `SubmitToSessionWithReceipt(sessionID, text, imageRefs, clientMsgID) (dto.ChatReceipt, error)` | `gui/bridge_session.go:119` |
| 提交（图片+文档） | `SubmitToSessionWithAttachments(sessionID, text, imageRefs, documentRefs, clientMsgID)` | `gui/bridge_session.go:154` |
| 换序 | `ReorderQueuedInput(sessionID, from, to) error` | `gui/bridge_session.go:201`（**已降级为废弃别名壳**：行为逐字不变 + deprecated 告警；前端已零调用，删除里程碑登记在 `application/conversation/queue.go` 与 `queue_append_only_test.go` 的登记表） |
| 撤回 | `RecallQueuedInput(sessionID, index) (string, error)` | `gui/bridge_session.go:208`（同上，已降级） |
| 取消整轮 | `CancelChat(requestID) (bool, error)` | `gui/bridge.go:757` |
| 编辑已发消息并 fork | `EditUserMessageAndFork(parentSessionID, protocol.EditUserMessageForkRequest)` | `gui/bridge_session.go:84` |
| 快照字段 | `chat.running` / `chat.queued_count` / `chat.input_queue`（字符串兼容）/ `chat.input_queue_items`（带 `client_msg_ids`） | `contract/protocol/state.go:291-299` |
| 事件 | `chat.changed`（整份 `ChatState` 替换） | `contract/protocol/event.go:28` |

### 1.2 本次新增（契约已落地，接线见 M2）

| 能力 | 端口 | 位置 |
|---|---|---|
| **整批提交进就绪队列** | `QueueCommit(sessionID, items []protocol.QueueCommitItem) (protocol.QueueCommitReceipt, error)` | **已落地**：桥面 `gui/bridge_session.go:210`；hub `application/hub/server/queue_rpc.go:21`（方法名 `queue.commit`，`contract/hub/methods.go:88`）；driver `driver/port/conversation.go:89`；应用层 `application/conversation/queue.go:190` |
| 批次条目（wire） | `QueueCommitItem{client_msg_id, content, image_refs, document_refs}` | `contract/protocol/queue_commit.go`（只传 ref，不传字节） |
| 批次条目（宿主内） | `dto.QueueCommitItem{client_msg_id, content, images, documents}` | `contract/dto/queue_commit.go`（**附件 ref 由目标宿主解析**，不在桥面解析：会话媒体分区在目标宿主，桥面解析会让同一附件被解析两次、失败点分散成两处判据） |
| 回执 | `QueueCommitReceipt{accepted, session_id, enqueued, skipped}` | `contract/protocol/queue_commit.go`（`accepted=false` = 整批被拒，未入队任何一条） |

**语义边界（重构必读）**：
- **编辑队列（queued）= 前端本地事实**：排序、退回编辑、删除**全部本地**，不产生任何后端写，因此不需要端口。
- **就绪队列（pending）= 服务端权威、append-only**：只有 `QueueCommit` 追加；loop 每轮清空并后插入上下文。
- `chat.queued_count` **只能由后端写**，前端不得覆盖（现状 `client-state.js` 在覆盖，属缺陷 D2）。

### 1.3 缺口

- 没有"取消单条**已入就绪队列**的输入"端口（按 append-only 口径，这是**刻意没有**，不是漏）。
- 没有"编辑排队中输入"端口（同上；编辑只发生在编辑队列）。

---

## 2. 子代理页（重构为独立页面，不是子页）

### 2.1 已有端口

| 能力 | 端口 | 位置 | 前端 |
|---|---|---|---|
| 详情 | `SubagentSessionDetail(nodeID, sessionID) (*protocol.SubagentDetail, error)` | `gui/bridge_team.go:20` | 已用（**当前每 1.5s 轮询整份**） |
| 树（快照） | `runtime.subagent_lists` → hub `execution.subagent_list` 回执集合（每会话一份 `{session_id, subsessions[]}`；条目为 `SubsessionSummary`：`sub_id`/`session_id`/`title`/`status`/`last_turn_status`/`milestone_id`） | `contract/hub/subsession.go`（`SubagentListResult` / `SubsessionSummary`） | 唯一入口 `agent-tree-source.js`（`app.js` / `subagent-graph.js` / `page-subagent.js` / `page-status.js` / `right-overview.js` / `activity-status.js` / `plan-dsl.js` 只消费它的树） |
| 拓扑增量 | 无独立 `board=subagent` 树投影（旧 `runtime.subagent_tree` 通道已从前端删除）；子树变化随 `execution.subagent_list` 回执刷新 | `contract/protocol/event.go:29`（`board.changed` 仍承载 `teamwork` 与工作表格行） | `protocol.js`（不再回写树） |
| 节点状态事件 | `subagent.changed`（`{node_id, node, plan_status, progress}`） | `contract/protocol/event.go:22` | `protocol.js:227` |
| 工具事件 | `subagent.tool.started` / `subagent.tool.completed`（`dto.SubagentToolEvent`） | `contract/protocol/event.go:23-24` | `protocol.js:232`（每节点上限 100） |
| 工作台行 | `runtime.work_table`（`protocol.WorkItem`，含 `role` / `assignee` / `trace`） | `contract/protocol/state.go:1068`、`:779` | `work-table.js` |
| 工作项执行视图 | `WorkItemExecution(mainSessionID, itemID, offset, limit)` | `gui/bridge_team.go:94` | 已用 |
| 角色快照 | `AgentTeamRoleSnapshot(sessionID, roleName, roleSessionID)` | `gui/bridge_team.go:52` | 已用 |
| 角色会话实时 | `TeammateSessionLive` / `TeammateSessionLivePage` | `gui/bridge_team.go:81` / `:88` | **前端未调用** |
| 清树 | `ClearSubagentTree()` | `gui/bridge_team.go:31` | **前端未调用** |

### 2.2 本次新增（**已全部落地并验收**）

| 能力 | 端口 | 位置 |
|---|---|---|
| **详情 role** | `SubagentDetail.Role` | `contract/protocol/state.go:697`（已回填，唯一来源 = `SubAgentTreeNode.Role`） |
| **如实活性** | `dto.RecoveryUnobserved`（"在跑 · 内容不在本进程"） | `contract/dto/conversation_session.go:148` |
| 活性唯一判据 | `subagent.ResolveLiveness(LivenessEvidence) LivenessState` | `backend/multiagent/subagent/liveness.go` |
| 跨进程存活窄端口 | `workunit.SubsessionLivenessPort{ SubagentAlive(subID string) bool }` | `backend/workunit/ports.go`（实现由 `boot/sessiondapp` 的活进程登记簿装配；未装配 = `nil` → 回落 `unobserved`，读不到 ≠ 已停） |
| 详情读面接入点 | `subagentConversationRecords` + 证据采集 | `backend/engine/assemble/runtime_subagent_observability.go`（从 `runtime_agent_conversation.go` 迁出，**唯一一份**；只采集读数、不含判据） |

**判据边界（重构必读）**：`live`（本进程能拿到会话内容）/ `unobserved`（记录说在跑但本进程无内容通道，且无任何"已停"证据）/ `dead`（确认已停）。**"看不到"绝不能显示成"已中断"**，树与工作表也**不得**把 `interrupted` 折成 `failed`（M4 已修；前端文案见 `gui/frontend/dist/agent-conversation-view.js` 的 `RECOVERY_LABEL`）。

### 2.3 缺失（重构前需决策）

| 能力 | 现状 |
|---|---|
| 子代理**实时内容流** | 契约有 `dto.SubagentLiveEvent` / `SubagentLiveHistoryPage`（`contract/dto/subagent_live.go`）、后端有 `live_dispatch.go` 的 `Subscribe`，但**只有测试在用**；Wails 桥面未暴露；`SubagentDetailStreamStart/Stop` 与 `seelex:subagent_live` **已删除**（`gui/README.md`、`gui/frontend/README.md`、`gui/bridge_test.go` 禁流式断言）。**根因**：跨进程派发下父进程没有事件上行通道，先解上行再接桥面，否则只是空流。 |
| 中断 / 恢复 / 重试 | 无"中断某子代理"端口。现有 `CancelChat`（主会话回合）、`ClearSubagentTree`（未接线且无回执）、Dot 专用取消/续跑。 |
| 日志分页 | `SubagentAsyncRun` 只有有界尾窗 + 宿主绝对路径 `LogPath`（GUI 不可直读）。 |
| 长会话分页 | `SubagentDetail.Conversation` 经截断（单条 ≤ `evidence_chars`、总 ≤ 50 条）。 |
| `execution.subagent_list` / `execution.subagent_detail` | 契约层已有（`contract/hub/methods.go:57` / `:66`）。`execution.subagent_detail` 经 `SubagentSessionDetail` 上线；**`execution.subagent_list` 仍缺 Wails Bridge 方法**（B8-2 缺口）：前端数据源已切到 `runtime.subagent_lists`（形状 = `SubagentListResult` 集合），但 gui 的 `DriverPortSet` 尚未注入 `port.Subagents`，需要 Go 侧补一格桥面并在快照/推送里填充该键。`subagent-panel.js` 已于 2026-12-12 删除（`dist-module-reachability.test.mjs`）。 |

---

## 3. 其余页面

### 3.1 状态页

| 能力 | 端口 |
|---|---|
| 快照 | `Snapshot()`（`gui/bridge.go:729`）、`SnapshotOf(sessionID)`（**未消费**） |
| 上下文用量 / 缓存 | `snapshot.runtime.context_cache`、`snapshot.task.context_compactions` |
| 账号 | `AccountDetails` / `AccountBalance` / `AccountRoles`（`gui/bridge_policy.go:13-71`） |
| 性能 / 提示词层 | `PerfStats` / `PromptLayers`（`gui/bridge.go:952` / `:957`） |
| 事件 | `runtime.changed`、`compaction.progress` |

### 3.2 工作台页

| 能力 | 端口 |
|---|---|
| 目标 | `GoalPause()` / `GoalContinue()`（`gui/bridge_session.go:246` / `:252`，**前端未消费**） |
| 作业行 | `runtime.teamwork_board`、`board.changed(board=teamwork)`、`task.changed` |
| 工具记录 | `ToolRecordBoard()` / `SetToolRecordEnabled(bool)` / `ToolResultContent(ref, offset, limit)`（`gui/bridge_team.go:113-132`） |
| 团队观察 | `TeammateInspection(mainSessionID, role)`（`gui/bridge_team.go:104`） |

### 3.3 资源页 / Git 页

| 能力 | 端口 |
|---|---|
| 工作区 | `WorkspaceTree` / `WorkspaceFileCount` / `WorkspaceFileContent` / `WorkspaceWriteFile`（`gui/bridge_workspace.go:7-89`） |
| Git | `WorkspaceGitRepos` / `WorkspaceGitLog` / `WorkspaceChanges` / `WorkspaceDiff` / `WorkspaceGitCommitDetail` / `WorkspaceGitCommitFileContent` |
| 文件预览 | 现有 `.code-split` 四态（预览 / 分隔 / 副页独占 / 28px 竖轨），宽度记忆 `seelex.preview-pane-width`，拖拽分隔条 + 键盘 ±24px |

**重构提示**：资源查看与 Git 查看现在是同一子页里的页签，重构后拆成两个平级页面，端口本身够用，只需重新分配路由。

### 3.4 会话 / 设置 / 终端

| 能力 | 端口 |
|---|---|
| 会话 | `ListSessions`（未消费）、`ResumeSession`、`BeginNewSession(InWorkspace)`、`DeleteSession`、`ArchiveSession`（未消费）、`SetSessionMeta`、`SessionInputIndex`、`SearchHistory`、`LoadMoreHistory` / `LoadLatestHistory`、`GetSessionTranscript`（未消费） |
| 事件流 | `AckEvents(seq)`、`ReplayEvents(sinceSeq)`、`SessionEvents` |
| 对话视图 | `ConversationView`（未消费）、`ConversationChat`、`RecoverConversation`（未消费） |
| 设置 | `SetPermissionProfile` / `SetAllowDesktop` / `SetFullAccess`、`SwitchEffort` / `SetReasoningEffort` / `SetLoopLimit`、`SetWindowAppearance` / `IconPreferences` / `SetIconPreferences`、`SwitchPlugin` / `ReloadPlugins` / `ReadPluginDocument` / `SetDefaultPlugin`、`ScheduleTask` / `UpdateScheduledTask` / `CancelScheduledTask`、`ConfigureTelemetry` / `TelemetryStatus` |
| 终端 | `TerminalOpen/Write/Resize/Close`、`TerminalList`（未消费）；事件 `seelex:terminal` |

### 3.5 进程级事件（`PROCESS_KINDS`）

`resync.required` / `sessions.changed` / `view.session.changed` / `error` / `app.exit_requested` / `board.event`（`protocol.js:19`）。

---

## 4. 事件 payload 速查

| 事件 | payload | 进快照？ |
|---|---|---|
| `subagent.changed` | `{node_id, node, plan_status, progress}` | 改 `runtime.plan` 节点 |
| `subagent.tool.started/completed` | `dto.SubagentToolEvent`（node_id/name/arguments/result/error/status/duration） | `runtime.plan.nodes[].tool_events`（上限 100） |
| `board.changed` | `protocol.BoardChanged`（board/mutation/rows/revision/active_seq/persisted_seq/payload） | `board=teamwork` → `runtime.teamwork_board`（工作表格行经 `composeSnapshotBoards` 合成；代理树由 `agent-tree-source.js` 读 `runtime.subagent_lists`，不再走 `board=subagent`） |
| `task.changed` | `{task_id, task}` | `runtime.work_table` 单行 upsert |
| `chat.changed` | 整份 `ChatState`（running/queued_count/input_queue_items/error） | 整份替换 |
| `runtime.changed` | 整份 `RuntimeState` | 整份替换 + `composeSnapshotBoards` |
| `team.changed` | 空载荷（revision=0，只作废面板缓存） | 否 |
| `teammate.tool.started/completed` | `dto.RoleToolActivity` | **不进快照** |
| `compaction.progress` | `{state, total}` | **不进快照** |

---

## 5. 文档漂移（重构前需更正）

| 文档 | 漂移 |
|---|---|
| `docs/gui/schemas/snapshot.schema.json` | 描述 workbench v2 形状（`scope` / `generation_id` / `captured_at` / `active_session_id` / `open_sessions` / `limits`），与真实 wire `protocol.Snapshot` 不符——是规划件，不是当前契约 |
| `docs/gui/modules/application-protocol.md` | 引用已不存在的 `application/state.go` / `chat.go` / `app.go`；事件权威面写 `middle/protocol/event.go`，现权威是 `contract/protocol/event.go` |
| `docs/gui/modules/desktop-bridge.md` §2 | 方法表只列约 11 个 Bridge 方法，实际 134 个；行号引用已漂移 |
| `docs/gui/modules/work-table.md` | 仍描述已退役的 `worktable.changed` 事件与 `application/core/work_table.go`；详情弹窗仍写"时间线"页签（`SubagentDetail` 已删 Timeline/Output/Stages） |
| `gui/frontend/dist/port-census.html` | 过期（`--check` 退出码 1）：页面显示 Bridge 115 / invoke 121，实际 134 / 151 |
| `docs/gui/api/http-api.md` | 自标"规划契约；桌面版仍用进程内 Wails Bridge"——**不是**现有端口清单 |

---

## 6. 重构前必须决策的三件事

1. **子代理实时内容**：是否先解跨进程事件上行，再开桥面订阅端口？（不做的话，副页面只能继续轮询整份详情。注：活性三态已落地，副页面至少能如实区分「在跑但内容不在本进程」与「已中断」。）
2. **`execution.subagent_list` / `execution.subagent_detail`**：`subagent_detail` 已映射（`SubagentSessionDetail`）；`subagent_list` 是 B8-2 的待补桥面——前端数据源已就绪（`runtime.subagent_lists`），缺的是 gui 侧注入 `port.Subagents` 并在快照/推送里填这个键。
3. **子代理拓扑的页面路由**：保留在子代理页内，还是独立成页？（数据源已定为 `agent-tree-source.js` 的代理树，即 hub `execution.subagent_list` 回执 + 权威会话目录。）
