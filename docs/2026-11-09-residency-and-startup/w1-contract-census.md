# W1 契约普查台账（105 方法 / 35 接口）

> 用途：W1 契约搬家的施工基线。**口径以代码为准**：`gui/dependencies.go` 的 105 个方法签名。
> 本台账由 readonly 清点角色产出、由 leader 落盘（该角色无写盘工具，是派活时的权限配置失误，
> 不是"交了空活"）。数字已逐条与代码对过：**35 接口 / 105 方法**。
>
> 配套：`WORK-PLAN.md` §W1、`board-migration-plan.md` §1（逐端口判定）/ §2.1（unit 映射）/ §8.2（形状统一规则）。

## 1. 三类计数（本轮实测，与旧文档不一致处已在此更正）

| 事实 | 数 | 旧文档 |
|---|---|---|
| 接口 | **35** | 35 ✓ |
| 方法 | **105** | 105 ✓（但 §1 逐端口计数相加是 108，见 §5） |
| 带 `ctx` | **26** | — |
| 不带 `ctx` | **79** | 79 ✓ |
| 返回 `error` | **89** | — |
| 不返回 `error` | **16** | 17（**旧数字错**，见 §4） |

## 2. 三条类型事实（决定搬家时 import 怎么写）

1. **`contract/protocol` 目录的包名是 `model`**（`contract/protocol/state.go:2`）。所以
   `driver/port` 引用它必须显式别名：`protocol "github.com/.../contract/protocol"`。
   `middle/protocol/model` 只是二次别名层（`middle/protocol/model/model.go:25,50,57,82,94,95`），
   而 `driver/port` **不许** import `middle`（`test/driver_imports_test.go` 的 forbidden 列表含 middle）。
2. **`application.Suggestion` 是二段链**：`application/application.go:25` =
   `application/input/suggestions.go:28` = `contract/dto/suggestion.go:30`。
   `application.PromptLayer`（:112）= `application/prompt/stack.go:14` = `contract/dto/prompt_layer.go:7`。
3. **`application.Subscription` 是唯一落在 contract 之外的真身**：`application/application.go:105` =
   `kernel/event/hub.go:183`（struct，带 `Events <-chan Event` 与三个未导出闭包）。
   `kernel` 同样是 `driver/port` 的 forbidden import → **三条 `Subscribe*` 无法直搬**，
   必须接板侧 `observer.register/ack` 通道（= WORK-PLAN W2，唯一"改造而非搬运"的契约）。

## 3. 105 方法台账

列：`ctx` = 当前是否带 `context.Context`；`err` = 当前是否返回 `error`；`unit` = 板侧归属
（`LOCAL` = 永不过界，见 `driver/port/local.go`）。

| # | 接口.方法 | ctx | err | owner 包 | unit |
|---|---|---|---|---|---|
| 1 | Accounts.AddAccount | Y | Y | `application/admin` | accountunit |
| 2 | Accounts.AccountDetails | N | Y | `application/admin` | accountunit |
| 3 | Accounts.UpdateAccount | N | Y | `application/admin` | accountunit |
| 4 | Accounts.DeleteAccount | N | Y | `application/admin` | accountunit |
| 5 | Accounts.AccountBalance | Y | Y | `application/admin` | accountunit |
| 6 | Accounts.SelectAccount | Y | Y | `application/admin` | accountunit |
| 7 | Accounts.SetAccountWindow | Y | Y | `application/admin` | accountunit |
| 8 | Switches.SetFullAccess | N | N | `application/policy` | policyunit |
| 9 | Switches.SetPermissionTier | N | Y | `application/policy` | policyunit |
| 10 | Switches.SwitchEffort | N | Y | `application/policy` | policyunit |
| 11 | Switches.SetReasoningEffort | N | Y | `application/policy` | policyunit |
| 12 | Switches.SetLoopLimit | N | Y | `application/policy` | policyunit |
| 13 | Switches.SetSessionReleaseWindow | N | Y | `application/policy` | policyunit |
| 14 | Switches.SessionReleaseWindow | N | N | `application/policy` | policyunit |
| 15 | Switches.SwitchPlugin | Y | Y | `application/policy` | policyunit |
| 16 | Goals.GoalPause | Y | Y | `application/goal` | goalunit |
| 17 | Goals.GoalContinue | Y | Y | `application/goal` | goalunit |
| 18 | RoleSettings.RolePermissionVector | N | Y | `application/policy` | policyunit |
| 19 | RoleSettings.SetRolePermissionVector | N | Y | `application/policy` | policyunit |
| 20 | RoleSettings.RoleDefaultVector | N | Y | `application/policy` | policyunit |
| 21 | RoleSettings.SetRoleDefaultVector | N | Y | `application/policy` | policyunit |
| 22 | RoleSettings.RoleAccount | N | Y | `application/policy` | policyunit |
| 23 | RoleSettings.SetRoleAccount | N | Y | `application/policy` | policyunit |
| 24 | RoleSettings.RoleInheritMainAgent | N | Y | `application/policy` | policyunit |
| 25 | RoleSettings.SetRoleInheritMainAgent | N | Y | `application/policy` | policyunit |
| 26 | RoleSettings.RoleSSHUserSpaces | N | Y | `application/policy` | policyunit |
| 27 | RoleSettings.RoleDefaultSSHUserSpaces | N | Y | `application/policy` | policyunit |
| 28 | RoleSettings.SetRoleSSHUserSpaces | N | Y | `application/policy` | policyunit |
| 29 | RoleSettings.SetRoleSessionSSHUserSpaces | N | Y | `application/policy` | policyunit |
| 30 | Completion.Suggestions | N | N | `application/input` | LOCAL |
| 31 | History.LoadMoreHistory | N | Y | `application/history` | conversationunit |
| 32 | History.LoadLatestHistory | N | Y | `application/history` | conversationunit |
| 33 | ViewSnapshot.Snapshot | N | N | `application/session/viewstate` | sessionunit |
| 34 | ViewEvents.Subscribe | N | N | `application/session/viewstate` | boardunit（推送路由） |
| 35 | ViewEvents.SubscribeSession | N | Y | `application/session/viewstate` | boardunit（推送路由） |
| 36 | ViewEvents.SubscribeSessionWithReplay | N | Y | `application/session/viewstate` | boardunit（推送路由） |
| 37 | SessionCatalog.ListSessions | N | N | `application/session/query` | sessionunit |
| 38 | SessionCatalog.SnapshotOf | N | Y | `application/session/query` | sessionunit |
| 39 | SessionCatalog.GetSessionTranscript | N | Y | `application/session/query` | sessionunit |
| 40 | SessionCatalog.SessionInputIndex | N | Y | `application/session/query` | sessionunit |
| 41 | SessionCatalog.WaitCatalogRefresh | Y | Y | `application/session/query` | LOCAL（装配内部等待） |
| 42 | DraftStarter.Begin | N | Y | `application/session` | sessionunit |
| 43 | SessionResumer.Resume | N | Y | `application/session` | sessionunit |
| 44 | SessionForker.ForkLatest | N | Y | `application/session` | sessionunit |
| 45 | SessionDeleter.Delete | N | Y | `application/session` | sessionunit |
| 46 | SessionArchiver.Archive | N | Y | `application/session` | sessionunit |
| 47 | SessionMetaWriter.SetSessionMeta | N | Y | `application/session` | sessionunit |
| 48 | SessionSubmitter.SubmitToSession | Y | Y | `application/session` | turnunit |
| 49 | SessionSubmitter.SubmitToSessionWithImages | Y | Y | `application/session` | turnunit |
| 50 | Submitter.Submit | Y | Y | `application/input` | LOCAL |
| 51 | TurnControl.BeginGracefulShutdown | N | N | `application/lifecycle` | boardunit（收尾编排） |
| 52 | TurnControl.AnyChatRunning | N | N | `application/lifecycle` | LOCAL（本进程视图态） |
| 53 | TurnControl.CancelAllChats | N | N | `application/lifecycle` | boardunit（收尾编排） |
| 54 | TurnControl.CancelChat | N | N | `application/lifecycle` | turnunit |
| 55 | TurnControl.WaitForIdle | Y | Y | `application/lifecycle` | LOCAL（本进程视图态） |
| 56 | InteractionResolver.Resolve | Y | Y | `application/session` | turnunit |
| 57 | Prompts.Layers | N | N | `application/prompt` | LOCAL |
| 58 | PerfReader.PerfStats | N | N | `application/observability` | LOCAL |
| 59 | MessageEdit.EditUserMessageAndFork | Y | Y | `application/conversation/edit` | conversationunit |
| 60 | Queue.ReorderQueuedInput | N | Y | `application/conversation` | conversationunit |
| 61 | Queue.RecallQueuedInput | N | Y | `application/conversation` | conversationunit |
| 62 | ConversationSessions.View | Y | Y | `application/conversation` | conversationunit |
| 63 | ConversationSessions.Chat | Y | Y | `application/conversation` | conversationunit |
| 64 | ConversationSessions.Recover | Y | Y | `application/conversation` | conversationunit |
| 65 | HistorySearch.SearchHistory | Y | Y | `application/conversation/search` | conversationunit |
| 66 | References.ToolResultContent | N | Y | `application/reference` | referenceunit |
| 67 | WorkspaceCatalog.WorkspaceEnvironments | N | Y | `application/workspace` | workspaceunit |
| 68 | WorkspaceCatalog.SetWorkspaceEnvironment | N | Y | `application/workspace` | workspaceunit |
| 69 | WorkspaceCatalog.DeleteWorkspaceEnvironment | N | Y | `application/workspace` | workspaceunit |
| 70 | WorkspaceCatalog.SetDefaultWorkspaceEnvironment | N | Y | `application/workspace` | workspaceunit |
| 71 | WorkspaceCatalog.WorkspaceGitRepos | N | Y | `application/workspace` | workspaceunit |
| 72 | WorkspaceCatalog.GitLog | N | Y | `application/workspace` | workspaceunit |
| 73 | WorkspaceCatalog.Changes | N | Y | `application/workspace` | workspaceunit |
| 74 | WorkspaceCatalog.Diff | N | Y | `application/workspace` | workspaceunit |
| 75 | WorkspaceCatalog.CommitDetail | N | Y | `application/workspace` | workspaceunit |
| 76 | WorkspaceCatalog.CommitFileContent | N | Y | `application/workspace` | workspaceunit |
| 77 | WorkspaceCatalog.CreateWorkspaces | N | Y | `application/workspace` | workspaceunit |
| 78 | WorkspaceActions.CreateWorkspace | N | Y | `application/workspace/switch` | workspaceunit |
| 79 | WorkspaceActions.BindWorkspace | N | Y | `application/workspace/switch` | workspaceunit |
| 80 | WorkspaceActions.UnbindWorkspace | N | N | `application/workspace/switch` | workspaceunit |
| 81 | WorkspaceActions.Tree | N | Y | `application/workspace/switch` | workspaceunit |
| 82 | WorkspaceActions.FileCount | N | Y | `application/workspace/switch` | workspaceunit |
| 83 | WorkspaceActions.FileContent | N | Y | `application/workspace/switch` | workspaceunit |
| 84 | WorkspaceActions.WriteFile | N | Y | `application/workspace/switch` | workspaceunit |
| 85 | ComposerMedia.AttachUserImage | Y | Y | `backend/tool/io/media` | mediaunit |
| 86 | ComposerMedia.MediaFilePath | Y | Y | `backend/tool/io/media` | mediaunit |
| 87 | ComposerMedia.ResolveUserImages | Y | Y | `backend/tool/io/media` | mediaunit |
| 88 | ComposerMedia.ReadUserImage | Y | Y | `backend/tool/io/media` | mediaunit |
| 89 | ScheduledTasks.ScheduleTask | Y | Y | `application/admin/scheduler` | scheduleunit |
| 90 | ScheduledTasks.UpdateScheduledTask | Y | Y | `application/admin/scheduler` | scheduleunit |
| 91 | ScheduledTasks.CancelScheduledTask | N | Y | `application/admin/scheduler` | scheduleunit |
| 92 | WorkItems.WorkItemExecution | Y | Y | `application/execution` | workitemunit |
| 93 | WorkItems.TeammateInspection | Y | Y | `application/execution` | workitemunit |
| 94 | WorkItems.SessionLive | N | N | `application/execution` | workitemunit |
| 95 | WorkItems.SessionPage | N | N | `application/execution` | workitemunit |
| 96 | WorkItems.UpdateWorkItemStatus | N | Y | `application/execution` | workitemunit |
| 97 | Subagents.Detail | N | Y | `application/execution` | subagentunit |
| 98 | Subagents.ClearTree | N | Y | `application/execution` | subagentunit |
| 99 | RoleSessionReader.RoleSnapshot | N | Y | `contract.RoleSessionsPort` | roleunit |
| 100 | ToolRecords.Board | N | N | `application/execution/toolrecord` | toolrecordunit |
| 101 | ToolRecords.Enabled | N | N | `application/execution/toolrecord` | toolrecordunit |
| 102 | ToolRecords.SetEnabled | N | Y | `application/execution/toolrecord` | toolrecordunit |
| 103 | SessionSSH.State | N | Y | `application/session` | sshunit |
| 104 | SessionSSH.SetAllowed | N | Y | `application/session` | sshunit |
| 105 | SessionSSH.SetEnv | N | Y | `application/session` | sshunit |

## 4. 16 个既无 `ctx` 也无 `error` 的方法（W1 第二批要逐个定案）

`Switches.SetFullAccess`、`Switches.SessionReleaseWindow`、`Completion.Suggestions`、
`ViewSnapshot.Snapshot`、`ViewEvents.Subscribe`、`TurnControl.BeginGracefulShutdown`、
`TurnControl.AnyChatRunning`、`TurnControl.CancelAllChats`、`TurnControl.CancelChat`、
`Prompts.Layers`、`PerfReader.PerfStats`、`WorkspaceActions.UnbindWorkspace`、
`WorkItems.SessionLive`、`WorkItems.SessionPage`、`ToolRecords.Board`、`ToolRecords.Enabled`。

判定口径（不是"全都该补"）：**过界的方法必须有 `ctx` + `error`**（跨进程是一次可能失败的
远程调用）；`LOCAL` 的那几格保持进程内形状（补 `ctx` 只是装饰，审美规则"抽象被真实用例
驱动"）。逐条判定结果写在 W1 第二批的提交里。

## 5. 旧文档的三处计数漂移（已在本台账更正，正文同步改）

1. `board-migration-plan.md` §1 的逐端口"方法"列相加是 **108**，与实际的 105 不符：
   `WorkItems` 记 8 实 5、`ToolRecords` 记 1 实 3、`Subagents` 记 1 实 2、`SessionSSH` 记 6 实 3。
2. 同文 §3 的"75 个方法面"是早期估算，实际要覆盖的是 **105**（§1 表里的 28 个过界端口合计 89
   个方法；`LOCAL` 的 16 个不过界）。
3. 同文 §2.1 把 `scheduleunit` 的 owner 写成 `store/schedule`，实际 owner 是
   `application/admin/scheduler.SchedulerApplication`（`store/schedule` 只是它的存储面）。

## 6. DTO 真身映射（搬家时逐条照这个写，别照 `application.*` 写）

**已经在用 `dto.*` 的（gui 签名里逐字出现，不需要换算）**：`ComposerImageRequest`、
`ComposerImage`、`ComposerImageData`、`ConversationSessionRef`、`ConversationViewRequest`、
`SessionRecordPage`、`ConversationChatRequest`、`ChatReceipt`、`SessionRecovery`、`SearchResult`、
`GitReposResult`、`GitLogResult`、`WorkspaceChangesResult`、`WorkspaceDiffQuery`、
`WorkspaceDiffResult`、`GitCommitDetail`、`FileContent`、`WorkspaceCreateRequest`、
`WorkspaceCreateBatchResult`、`TreeListing`、`TreeCount`、`FileWriteResult`、
`ScheduledTaskSpec`、`ScheduledTaskStatus`、`WorkItemExecutionView`、`TeammateInspectionView`、
`TeammateSessionLiveView`、`RoleSnapshot`。

**写成 `application.*` 但真身在 `contract/dto`**：`AccountDraft`（`application.go:87` =
`contract/dto/account.go:28`）、`AccountAddResult`（:88 = `:43`）、`AccountDetails`（:89 = `:52`）、
`AccountUpdate`（:90 = `:64`）、`AccountBalance`（:91 = `:77`）。

**写成 `application.*`、真身在 `contract/protocol`（包名 `model`）**：`Snapshot`（:37 =
`contract/protocol/state.go:15`）、`SessionSnapshot`（:38 = `state.go:1104`）、`TranscriptEvent`
（:62 = `context.go:87`）、`SessionInfo`（:94 = `state.go:1033`）、`SessionMeta`（:95 =
`state.go:1051`）、`PerfStats`（:67 = `state.go:265`）、`SubagentDetail`（:78 = `state.go:642`）、
`ToolRecordBoard`（:68 = `state.go:843`）。

**写成 `model.*` 直传（同一份真身）**：`SessionInputIndex`（`session_input_index.go:15`）、
`EditUserMessageForkRequest`（`fork.go:64`）、`EditUserMessageForkResult`（`fork.go:76`）、
`ToolResultPage`（`state.go:252`）、`WorkspaceEnvironmentInfo`（`state.go:973`）、
`WorkspaceEnvironmentChange`（`state.go:987`）、`SessionSSHInfo`（`state.go:1007`）。

**唯一不能直搬的**：`application.Subscription`（= `kernel/event/hub.go:183`）→ W2 接 observer 通道。

## 7. ctx 施工的实测代价（W1 第二批，2026-11-03）

第一批 4 个方法（`References.ToolResultContent` + `SessionSSH.State/SetAllowed/SetEnv`）
走完整链路，实测每一格牵动 **4–6 个文件**：

1. `driver/port` 的接口签名；
2. owner 实现（`application/reference`、`application/session/ssh.go`）；
3. 装配根与桥面的调用点（`gui/bridge.go` 用**既有的** `bridge.requestContext()`，
   `application/assembly/service_assembler.go` 用 `context.Background()`——它没有请求域）；
4. 测试面（`gui` 两组 `fakeApplication`、`application/assembly/integration` 的六个探针）。

**一条计划没算到的连带面**：部分 owner 同时实现 `contract` 的**进程内宿主端口**，
给 owner 加 `ctx` 会连带改那些端口与它们的实现，而那些端口永远没有取消源：

| owner | 同时实现的宿主端口 | 连带面 |
|---|---|---|
| `application/admin.AccountApplication` | `contract.AccountAdminPort`（`ports_account.go:49`） | + `internal/host/account_admin.go` + 其 fake |
| `application/admin/scheduler.SchedulerApplication` | `contract.RuntimePort` | + 运行时实现 + `gui` 的 chain runtime fake |

所以 79 个方法不能一口吃下：先把不撞宿主端口的 4 格落地（`bb5d0f16`），
余下 75 个的推进口径待拍板（WORK-PLAN §2 的 D 台账会记这一条）。
## 8. A / B 口径的实测样板（2026-11-03，policyunit 两格）

**目的**：给"79 个方法补 ctx 怎么落"提供**读数**，不是论证。采样范围取 `driver/port/policy.go`
的 `Switches.SetPermissionTier` 与 `Switches.SwitchEffort` 两格（都已有 `error`、都缺 `ctx`），
owner = `application/policy.SwitchApplication`。两版都实测到各自能到的最远处，然后**全部回退**
（本文件只是读数，不落代码）。

### 8.1 A 版（计划原文：owner 也补 ctx）

改动按"剥洋葱"逐层浮现，`go build` 每次都只报**当前第一层**：

| 层 | 改到的文件 |
|---|---|
| 1 | `driver/port/policy.go`、`application/policy/switch.go` |
| 2 | `application/assembly/command.go`、`application/assembly/service_assembler_applications.go`、`tui/tui.go` |
| 3 | `gui/bridge.go`、`headless/dependencies.go`（**第二份同形声明** `PermissionTierSwitcher`）、`headless/headless.go` |
| 4 | `e2e/scenario/harness.go` |
| 测试面（vet） | `application/policy/switch_external_test.go`、`tui/queue_edit_test.go`、`tui/tui_test.go`、`gui/dependencies_test.go`、`gui/bridge_test.go`、`application/assembly/integration/` 下 6 个（`service_effort_wire`、`service_interaction_guard`、`service_knobs`、`service_knobs_smoke`、`session_effort`、`session_permission_tier` ×2、`legacy_service`） |

**2 个方法 ≈ 8 个生产文件 + 约 12 个测试文件 ≈ 20 个**，且未跑到绿（继续修只会更多）。
按 75 个方法线性外推 ≈ **7–10 文件/方法**，总量 500+ 文件——比最初估的 200+ 还高一档。

两处**只能造一个空 ctx**（这就是"装饰形参"的证据）：
- `tui/tui.go:218`、`:336`：Bubble Tea 的更新函数没有 `ctx`；
- `headless/headless.go:311`：命令行入口同样没有请求域。

### 8.2 B 版（boot 侧纯形状适配器）

| 文件 | 性质 |
|---|---|
| `driver/port/policy.go` | 契约面加 `ctx`（A/B 都要） |
| `boot/mono_policy_adapter.go`（新增，9 行转发） | 形状对齐，`ctx` 明确丢弃 |
| `boot/frontend_gui.go` | mono 绑定改走适配器 |
| `gui/bridge.go` | 2 处改 `bridge.requestContext()`（A/B 都要） |
| `tui/tui.go` | 2 处 `context.Background()`（A/B 都要） |
| `gui/bridge_test.go`、`gui/dependencies_test.go`、`tui/tui_test.go`、`tui/queue_edit_test.go` | 测试假实现（A/B 都要）；`gui/dependencies_test.go` 另需一份**测试内同构适配器**（测试包不能 import boot） |

**9 个文件，且跑到全绿**：`go build -tags "gui desktop production" ./...`=0、`go vet`（同 tags）=0、
`go test ./gui/ ./tui/ ./application/policy/`=0。
`application/assembly/**`、`headless/**`、`e2e/**`、`application/policy/switch.go` **一行未动**。

### 8.3 两版的差在哪（一句话）

**共同成本**（不是选项差异）：port 声明 + 前端的 ctx 供给 + 测试假实现——B 里面已经占 6/9。
**差异成本**：A 还要把 `ctx` 灌进 owner、`application/assembly` 的内部调用面、`headless` 的
第二份窄接口、`e2e` harness，以及十来个直接调 owner 的测试；B 用一个 9 行适配器把这些全省掉。

### 8.4 建议与代价

选 **B**：契约面（跨进程形状）唯一且带 `ctx`；引擎面与宿主端口不因"本地没有取消源"而多出
永不读的形参；适配器零判据、W8 split 转缺省之后整文件删除。代价是**多一层显式转发**，
并被 `boot` 的注释与（建议补的）AST 门禁钉住"只许一行转发"。

选 **A** 的理由也成立（想一处声明、不引入适配层），但要用"引擎 API 永久带上装饰形参 +
500+ 文件 diff"换。
## 9. 16 个"既无 ctx 也无 error"的方法：影响面清账（2026-11-03）

W1 第二批的机械部分（79 个无 ctx 方法里的 61 个）已落地；剩下这一批**不能机械做**，
因为它不是"加两个形参"，而是回答一个语义问题：**一个 owner 根本不会失败的方法，
驱动面该不该声明 `error`？**

### 9.1 清单（逐条实测：是否暴露 Wails、前端 `invoke("X")` 调用点数）

| # | 方法 | 过界？ | owner | Wails 暴露 | JS `invoke` |
|---|---|---|---|---|---|
| 1 | `Switches.SetFullAccess` | 过界 | `application/policy` | ✅ | 0 |
| 2 | `Switches.SessionReleaseWindow` | 过界 | `application/policy` | ✅ | 2 |
| 3 | `ViewSnapshot.Snapshot` | 过界 | `application/session/viewstate` | ✅ | 4 |
| 4 | `ViewEvents.Subscribe` | 过界 | `application/session/viewstate` | ❌ | 0 |
| 5 | `SessionCatalog.ListSessions` | 过界 | `application/session/query` | ✅ | 0 |
| 6 | `TurnControl.BeginGracefulShutdown` | 过界 | `application/lifecycle` | ❌ | 0 |
| 7 | `TurnControl.AnyChatRunning` | LOCAL | `application/lifecycle` | ❌ | 0 |
| 8 | `TurnControl.CancelAllChats` | 过界 | `application/lifecycle` | ❌ | 0 |
| 9 | `TurnControl.CancelChat` | 过界 | `application/lifecycle` | ✅ | 1 |
| 10 | `WorkspaceActions.UnbindWorkspace` | 过界 | `application/workspace/switch` | ✅ | 1 |
| 11 | `WorkItems.SessionLive` | 过界 | `application/execution` | ❌ | 0 |
| 12 | `WorkItems.SessionPage` | 过界 | `application/execution` | ❌ | 0 |
| 13 | `ToolRecords.Board` | 过界 | `application/execution/toolrecord` | ❌ | 0 |
| 14 | `ToolRecords.Enabled` | 过界 | `application/execution/toolrecord` | ❌ | 0 |
| 15 | `Completion.Suggestions` | LOCAL | `application/input` | ✅ | 2 |
| 16 | `PerfReader.PerfStats` | LOCAL | `application/observability` | ✅ | 1 |

**关键读数**：真正会被前端看见的只有 **6 格**（#1/#2/#3/#5/#9/#10/#15/#16 里 JS 有调用的
是 2/3/9/10/15/16 共 6 格，合计 `invoke` 调用点 **11 处**）；另外 **9 格**根本不暴露给
Wails（纯 Go 调用面），改形状零前端风险。

### 9.2 三条落法（代价差一个数量级）

| 方案 | 做法 | 改动面 | 风险 |
|---|---|---|---|
| **① 按能力声明（不补 error）** | 驱动面签名与 owner 一致（`Snapshot() T`）；跨进程时"调用失败"由**传输层**表达（连接断/宿主不在走 `LOCAL_*` 码，不走返回值） | **0 文件** | 契约面出现"有的方法能失败、有的不能"，且 split 形态下 `Snapshot` 真的可能拿不到数据——那时只能返零值，等于**静默失败**（C10 明令禁止"边缘失败不说"） |
| **② 补 error + 适配器合成 nil** | 驱动面统一带 `error`；mono 适配器 `return owner.X(), nil`（"本进程内永不失败"写成断言） | 驱动面 16 格 + 适配器 16 行 + 11 处 JS `try/catch` | 断言"永不失败"是**会过期的事实**：哪天 owner 开始失败，没人回来改适配器，就变成永远报 nil 的假成功 |
| **③ 补 error + owner 也补（A 方案对这批生效）** | owner 方法真返回 error，适配器忠实转发 | 16 格 × 4–6 文件 + `contract` 宿主端口（`ViewSnapshot`/`ToolRecords` 等）+ `internal/host` + 全部 fake + 11 处 JS | 语义最真；但改动面回到 A 的量级，且这批里有一半是"短查询"，加 error 只是把 panic/零值换成 error |

### 9.3 我的判断（需要你拍板，我不替你选）

- 这批里**真的会失败**的其实只有少数：`SetFullAccess`（写盘）、`UnbindWorkspace`（切工作区）、
  `CancelChat`（停回合）、`PerfStats`（读计数）、`Snapshot`（读快照）、`Suggestions`（读补全）。
  它们今天用"零值 / 空串 / 静默"表示失败——这正是 C10 说的"边缘失败不许不说"。
- 另 9 格不暴露 Wails、且是纯内存读（`AnyChatRunning`/`Board`/`Enabled`/`SessionLive`…），
  给它们加 error 属于**形式主义**，我建议永远不加，并把这条例外写进契约注释。
- 折中方案（我倾向）：**只对上述 6 格按 ③ 做**（owner 真返回 error，因为它真的会失败），
  其余 10 格保持 ① 并在 `driver/port` 注释里逐条写明"为什么不带 error"（纯内存读 / LOCAL 状态位）。
  这样既不制造假成功，也不做形式主义。

### 9.4 这件事与 W4 的关系

6 格里有 4 格（`Snapshot`/`Suggestions`/`PerfStats`/`SessionReleaseWindow`）也是将来
split 形态下要跨进程的读法，它们的 `error` 语义正好与 W4 的 v8 方法表同批定：
**跨进程读法返回 error，本地状态位不返回**。所以这批建议排在 W4 之前、与 v8 一起实现，
避免同一批签名改两次。
## 10. W2 开工前清账：`Subscribe*` 接 `observer` 通道

> 本节是 W2 的**设计前置**：先把两侧现状与对接形状钉住（逐条 file:line 实测），
> 再决定改哪里。W2 是 WORK-PLAN 里唯一"要改造而非搬运"的契约项。

### 10.1 驱动侧的帧通道**已经存在**（不用新造）

`driver/port/port.go:96-150` 已有完整观察者面：

| 要素 | 位置 | 形状 |
|---|---|---|
| 注册 | `port.Observations.Observe(ctx, ObservationOptions) (<-chan Push, error)` | `port.go:228` |
| 回执 | `port.Observations.Ack(ctx, cursors map[string]uint64) error` | `port.go:229` |
| 注册参数 | `ObservationOptions{ObserverID, DriverID, Kind, SessionIDs, ProjectRoot, QueueCap, FromCursor}` | `port.go:98-105` |
| 帧 | `Push{Method, SessionID, Seq, Params json.RawMessage}` | `port.go:130-135` |
| 帧种类 | `event` / `session_state` / `board_event` / `gap` / `replay` / `synced` / `error` + 驱动本地 `local.gap` | `port.go:110-125` |

线上方法表同名（`contract/hub/methods.go:20-22` `observer.register/ack/unregister`，
`:55` `event`），板侧有 handler（`application/hub/server/hostlink_test.go:118` 就在打
`MethodObserverRegister`）。**结论：协议与端口两侧都齐了，缺的是接线与消费。**

### 10.2 两侧现状不对称（这是 W2 的全部工作量）

| 前端 | 拿到事件的方式 | 证据 |
|---|---|---|
| **TUI（split）** | ✅ 已走帧通道：`observer.register` → `Observations.Observe` → `pump` 翻成 `event.Event`。纪律是**只做叫醒**（收到就重取快照，不拼本地增量） | `boot/tui_hub_events.go:37-95` |
| **GUI（mono）** | ❌ 仍是**活对象订阅**：`gui/dependencies.go:162` 的 `ViewEvents.SubscribeSessionWithReplay(...)` 返回 `application.Subscription`（= `kernel/event.Subscription`，不可序列化） | `gui/bridge.go:297`、`gui/dependencies.go:162` |

而且 GUI 那套不是"叫醒即重取"，它自带一套**投递/回执协议**：
`delivery_seq` 去重、渲染层 ack、`armResend` 超时重推、`catchUpRenderer` 按重放窗口
增量补取（`gui/bridge.go:276-300`、`:341-380`）。

**mono 侧没有 `Observations` 实现**：全仓唯一实现是 `driver/hubclient/client.go:428`，
只在 split 侧绑定（`boot/driver_ports.go:104`）。装配表里也没有板
（`application/assembly/components.go` 只有 `ProjectBoard` 投影，不是 hub 板）。

### 10.3 对接映射（概念 1:1，语义要选一处为准）

| GUI 现有（活对象） | 板侧（帧通道） |
|---|---|
| `SubscribeSessionWithReplay(sid, buf, window)` 的会话过滤 | `ObservationOptions.SessionIDs = []string{sid}` |
| 重放窗口 | `ObservationOptions.FromCursor` + `replay → synced` 帧 |
| `eventSubscriptionBuffer` | `ObservationOptions.QueueCap`（队满丢最新并推 `gap`） |
| 渲染层 ack / `ackedSeq` | `Observations.Ack(cursors)` |
| `resubscribe()` 换键 + `Close()` 旧订阅 | `observer.unregister` + 重新 register（携带 `FromCursor`） |

映射是齐的——**所以 W2 不是设计新协议，而是决定"哪一套游标语义为准"**。

### 10.4 决策点（需要授权，代价差一个量级）

- **(甲) 换成板语义**：GUI 的 `delivery_seq`/ack/resend 协议改为板的
  `FromCursor` + `replay/synced` + `observer.ack`。一套语义，W8 split 默认时直接可用。
  改动：`gui/dependencies.go`（删 `ViewEvents` 端口）+ `gui/bridge.go` 事件管道
  + 前端 relay 的 ack 约定 + 一批测试。
- **(乙) 保留 GUI 自有协议**，只在其下加一层"叫醒 + 重取"适配（`Observations` 之上）。
  改动小，但**两套游标语义并存到 W8**——正是 D2 反对的"第三份真相"。

我倾向 **(甲)**：这套仓库反复用"第三份真相"否掉过方案，而 `delivery_seq` 与板的
`seq/cursor` 说的是同一件事（"我已经处理到哪"），并存必然漂移。

### 10.5 切片（每片一提交、两套构建标签都跑）

1. **mono 侧 `Observations` 适配器**（进程内把 `Session.View` 的订阅翻成 `<-chan port.Push`，
   叫醒语义 + `local.gap`；`Ack` 在进程内无队列，注释写明为什么是空实现）；
2. **GUI 事件管道改走帧通道**（按 10.4 拍板的口径）；
3. **删 `gui/dependencies.go` 的 `ViewEvents` 端口 + D18 那 2 格结案**
   （`ViewEvents.SubscribeSession/SubscribeSessionWithReplay` 从"挂账"变为"由帧通道替代，永不进 port"）。

> 片 1 与 10.4 的选项无关（两种选项都需要它），可以先做；片 2 依赖拍板。
## 11. W4（协议 v8）开工前实测：它**不是**"从接口签名机械映射"

plan §8.6 把 B4 估成"26–30 条方法，从接口签名机械映射，DTO 直接别名"。开工前逐条实测，
结论是**这个估计漏了一层**：协议方法不是签名搬过来就能用，它需要一条"板 → 宿主"的执行
通路，而这条通路今天不存在。

### 11.1 三条实测证据

1. **板侧的读面只有两个方法**：`application/hub/ports.go:145` 的 `SessionReads` 只有
   `Snapshot` / `History`。105 个前端方法里，板能直接答的只有落在这两个方法上的那几条。
2. **板今天直接链 `store`**：`boot/hub.go:285` 的 `Reads:` 由 `boot/hub_reads.go:101` 的
   `storeSessionReads{reads: store.NewSessionReads(...)}` 提供——也就是"读"是**板进程自己
   查库**，不是"转发给 sessiond"。这正是迁移要拆掉的耦合（板是网关不是引擎）。
3. **没有任何"板 → 宿主任意方法"的通路**：宿主到板的方法表里只有
   `host.register / heartbeat / append / approval.* / subsession.* / drained / deregister`
   （`contract/hub/methods.go`），都是**固定语义的事实上报**，没有能让板把
   `session.fork` 这类命令转给 sessiond 再拿回结果的通道。

### 11.2 结论与对顺序的影响

- v8 的 26–30 条方法**不能先落协议、后接通路**：那样出来的是一批只会回
  `METHOD_NOT_IMPLEMENTED` 的 handler——形式上有方法、实际什么都没做，正是 C10 反对的
  "看起来能调"。
- 所以 **W3 的 unit 骨架与"板 → 宿主"执行通路是 W4 的硬前置**，不是并列项。plan §8.5 的
  批次顺序（B3 在前、B4 在后）本来就是对的，但**它的工作量口径要改**：
  B4 的大头不是"方法签名"（那确实机械），而是"每条方法的执行通路 + 板侧状态归属"。
- 也因此，`sessionunit` 这批 8 条方法（`session.{fork,delete,archive,meta}`、
  `session.edit_and_fork`、`queue.{reorder,recall}`、`tool_record.board`）**必须跟着
  sessionunit 的执行通路一起落**，不能先升版本。

### 11.3 下一步的唯一正确顺序

1. 先做"板 → 宿主"执行通路（含板侧 unit 归属），先只服务**一条**读方法打通端到端；
2. 通则成立后再一次性把 B4 的方法按 unit 铺开、同批升 v8（D15 的"一次升版"仍然成立）；
3. 期间**不升 ProtoVersion**——升了却答不出来的方法会让驱动侧产生"能调"的错觉。