# Host：Application 端口的宿主适配层

## 生态位

`internal/host` 把 Application 声明的窄端口实现到 Seelex Runtime、Engine、Store、
Workspace、Plugin 与 Skill。它位于组合根与领域实现之间，主要调用方是 `boot`；
Application 只看到 `contract` 与领域包定义的消费方接口。

## 职责与非职责

职责：

- 提供 `EnginePort`、`RuntimePort`、`SessionPort`、`WorkspacePort`、
  `PluginPort`、`SkillPort` 等宿主实现。
- 做具体类型到 contract/protocol DTO 的边界转换。
- 维护会话级 Engine 注册、在飞计数、待安装历史和退出释放协调。
- 把账号、审批、压缩、流式、角色权限、SSH、Goal 等应用端口接到唯一领域实现。

非职责：

- 不拥有 Session、Snapshot、Task、Goal 或 Workunit 业务状态机。
- 不实现存储原子写、工具权限判据或 LLM 循环。
- 不向前端暴露具体 Runtime/Store 类型。

## 文件结构

| 文件组 | 职责 |
|---|---|
| `engine_port.go` | 会话级 Engine 路由、历史安装、取消与内存释放。 |
| `runtime_port.go`、`runtime_narrow_ports.go` | Runtime 读面、任务、调度、子代理与策略端口。 |
| `sessionadapter/session_manager.go`、`conversationadapter/session_records.go` | Session Manager 与记录分页适配。 |
| `session_workspace_ports.go`、`workspaceadapter/environment.go` | Workspace、Git、环境表与会话 binding。 |
| `sessionadapter/role_permission_port.go`、`policyadapter/role_sessions.go` | 角色权限、SSH 路径与角色会话工厂。 |
| `executionadapter/account_admin.go`、`policyadapter/account_window.go` | 账号 CRUD、热注册与窗口策略。 |
| `compaction_index_port.go`、`conversationadapter/compressed_turn_store.go` | 上下文压缩与压缩轮次端口。 |
| `conversationadapter/conversation_stream.go`、`policyadapter/residency.go` | 流式输出、驻留与释放适配。 |
| `executionadapter/goal_coordinator.go`、`policyadapter/skill_activation.go` | Goal 与 Skill 宿主适配。 |
| `messages.go`、`error_presentation.go` | DTO 转换与错误呈现。 |

## 核心实现

- `EnginePort` 按 `sessionID` 维护独立 Engine；会话切换不再销毁其他会话。
- 历史替换遵循“锁内决定、锁外交接”的序号闸；在飞会话先登记 pending，
  收尾后安装，避免不同会话互相覆盖历史。
- 宿主面依赖（`EnginePortDeps`：历史交接 `PrepareHistory` + 会话本体释放
  `ReleaseSessionBundle`）随 `NewEnginePort` 构造一次给齐，没有构造后的补注入口。
  历史交接是生产正确性的必需依赖：应用层每回合把「system 行 + 窗口内事件」整份
  替换进引擎，框架下一次 restore 必须原样读回它——system 行只在应用装配的历史里，
  事件尾窗里没有；不交接，模型收到的请求就不带 system prompt（2026-11-24 至
  2026-12-19 的回归正是装配根重写时漏掉了当时的后置注入面）。
- `RuntimePort` 与 `SessionPort` 只做类型转换和窄转发，具体判据保留在 Runtime、
  Store、Kernel 或 Application owner。`RuntimePort.DocumentModelInput` 按会话媒体
  分区读回会话文档并委托 `attachment.PlanFor` 生成模型面向文本/诊断。
- 所有可选能力通过消费方窄接口或编译期断言识别，不以 `if kind/role` 在实现内
  区分层。

## 数据流与生命周期

```text
boot
  -> NewEnginePort / RuntimePort / SessionPort / WorkspacePort ...
  -> Application assembly
  -> Application owner 经 port 调用
  -> host 转换 DTO
  -> Runtime / Store / Workspace / Plugin 唯一实现
```

Engine 与 Session 状态按会话创建；LRU 驱逐、会话卸载、归档和删除必须同步释放
框架 Session、上下文、历史与宿主映射。关闭路径不得留下订阅、锁等待或后台闭包。

## 依赖方向

- 允许依赖 Application 定义的端口、`contract`、`contract/dto`、
  `middle/protocol`、Kernel、Backend、Store 与 `internal/*` 基础设施。
- Application、Kernel、Store、Backend 不得反向 import `internal/host`。
- 适配器只依赖其直接实现所需的端口；禁止新增万能 Deps 或按调用方复制业务判据。

## 并发、存储与错误语义

- 会话 ID 是路由与存储唯一键；显示名称不参与 binding。
- Engine 历史与在飞计数必须同锁读取；网络/LLM 调用不得持锁。
- 历史替换必须保留最后决定序号，防止过期交接覆盖新会话。
- 宿主实现（`PrepareHistory` / `ReleaseSessionBundle`）只在 `port.mu` 之外被调
  （`runHandoff`）：持端口锁调宿主会让全进程会话排在它后面，宿主回读端口即自锁。
- Store/Workspace 调用携带显式 project scope，不得借用当前 active scope。
- 可选能力未装配时返回明确错误或使用已声明的空能力语义，不静默伪造成功。

## 扩展方式

新增 Application 端口时先在消费方定义最小接口，再在本包找现有类型是否能结构满足；
只有无法结构满足时才增加薄适配器。新适配器必须写编译期断言、局部用例和模块 README，
并说明旧面、新面、删除条件和归零验证。

## Review 指南

- `EnginePort` 是否又新增会话级散字段、裸 map 或重复历史判据。
- 是否把业务状态机搬进 host，而不是只转换类型和转发。
- 并发替换是否会覆盖更晚的历史、锁内是否发生 I/O。
- 新增的端口构造点是否把 `EnginePortDeps` 两格都接上（生产装配必须全接；空 deps
  只属于纯内存历史的用例替身）。
- 释放是否同时覆盖 Engine、Session、Context、历史与 Store 映射。
- DTO 转换是否漏字段、复制指针共享或泄露 Seele/Store 具体类型。
- 可选能力失败是否被静默降级。

## 测试与验证

```text
go test ./internal/host -count=1
go test ./internal/host -run 'Handoff|PrepareHistory|ReleaseSessionBundle' -count=1 -v   # 历史交接机制
go test ./boot/sessiondapp -run 'TestAssemblyModelRequestCarriesSystemPrompt|TestAssemblyReleaseSessionBundleReachesRuntime' -count=1 -v   # 生产装配入口真的接上了
go test ./application/assembly/{architecture,integration} -count=1
go test ./e2e/ -run 'Boundary|Store|Facade|Session' -count=1
```

## 文件与函数索引

> 由源码 doc 注释自动提取（首行摘要）；描述源码行为，与实现保持同步。
> 刷新方式：`python scripts/gen_core_readme_index.py`。

### compaction_index_port.go

- `func (port RuntimePort) PushCompactionFrame( ctx context.Context, sessionID string, request context_runtime.CompactionIndexRequest, ) (context_runtime.CompactionIndexReceipt, error)` — PushCompactionFrame 实现 context_runtime.CompactionIndexPort：把装配层压缩产出的
- `func (port RuntimePort) ReadbackCompactionSummary( ctx context.Context, sessionID string, request context_runtime.CompactionIndexRequest, ) (context_runtime.CompactionIndexReceipt, error)` — ReadbackCompactionSummary 实现 context_runtime 的窄可选探针

### conversationadapter_compat.go

- `func NewConversationStreamPort() applicationconversation.StreamOutputPort` — Compatibility constructors for callers not yet redirected to
- `func NewSessionRecordsPort() applicationconversation.SessionRecordsPort`
- `func NewCompressedTurnStore(target any) applicationreference.CompressedTurnStore`

### engine_port.go

- `func queueSessionHistory(engine ReactorEngine, history []types.Message) (bool, error)` — queueSessionHistory 把一次历史替换交给在飞会话的引擎自己排队。返回 false = 该引擎
- `func (port *EnginePort) armHandoffLocked(sessionID string, history []types.Message) historyHandoff` — armHandoffLocked 登记一次待交接。调用方必须持 port.mu；未注入宿主实现时不登记
- `func (port *EnginePort) runHandoff(handoff historyHandoff)` — runHandoff 在 port.mu **之外**把历史交给宿主。已被后续决定取代的那次直接丢弃。
- `func NewEnginePort(eng ReactorEngine, newEngine ReactorEngineFactory, tracer *telemetry.MemoryTracer, deps EnginePortDeps) *EnginePort` — NewEnginePort 构造会话路由端口。deps 是宿主面依赖（历史交接 / 本体释放），随构造
- `func (port *EnginePort) SessionBacked() bool` — SessionBacked 报告底层 reactor 是否为 session.Session。
- `func (port *EnginePort) ChatStream(ctx context.Context, input string, onChunk func(string)) (string, error)`
- `func (port *EnginePort) ChatStreamFor(sessionID string, ctx context.Context, input string, onChunk func(string)) (string, error)` — ChatStreamFor 是会话路由的 ChatStream：多会话并行执行时，runChat 用
- `func (port *EnginePort) engineForSessionLocked(sessionID string) ReactorEngine` — engineForSessionLocked 返回指定会话的引擎；未注册会话返回 nil（阶段 0：
- `func (port *EnginePort) HistoryFor(sessionID string) []contract.EngineMessage` — HistoryFor 返回指定会话引擎的历史（只读拷贝）。
- `func (port *EnginePort) RawHistoryFor(sessionID string) []types.Message` — RawHistoryFor 返回指定会话引擎的原始历史（只读拷贝）。
- `func (port *EnginePort) AppendHistoryFor(sessionID string, msg contract.EngineMessage)` — AppendHistoryFor 追加消息到指定会话引擎历史。
- `func (port *EnginePort) ClearHistoryFor(sessionID string)` — ClearHistoryFor 清空指定会话引擎历史。
- `func (port *EnginePort) SetSystemPromptFor(sessionID, prompt string)` — SetSystemPromptFor 设置**指定会话**引擎的 system prompt。
- `func (port *EnginePort) promptForSessionLocked(sessionID string) string` — promptForSessionLocked 取某会话该用的 system prompt：**会话自己的那一格优先**，
- `func (port *EnginePort) HasSession(sessionID string) bool` — HasSession 报告目标会话引擎是否已实例化。
- `func (port *EnginePort) ReleaseSessionBundle(sessionID string) bool` — ReleaseSessionBundle 释放指定会话的**桥侧会话本体**（框架 Session + 会话上下文
- `func (port *EnginePort) ReplaceHistoryFor(sessionID string, history []contract.EngineMessage) error` — ReplaceHistoryFor 是会话内历史替换（contract 版）：替换指定会话引擎
- `func (port *EnginePort) ReplaceRawHistoryFor(sessionID string, history []types.Message) error` — ReplaceRawHistoryFor 是 ReplaceHistoryFor 的原始消息版本。
- `func (port *EnginePort) AppendHistory(msg contract.EngineMessage)` — AppendHistory 追加消息到引擎内部对话历史。
- `func (port *EnginePort) ClearHistory()` — ClearHistory 清空活跃会话引擎历史。锁纪律同 ClearHistoryFor：port.mu 只解析
- `func (port *EnginePort) ReplaceHistory(sessionID string, history []contract.EngineMessage) error`
- `func (port *EnginePort) ReplaceRawHistory(sessionID string, history []types.Message) error`
- `func (port *EnginePort) replaceRawHistoryLocked(sessionID string, desired []types.Message) (historyHandoff, error)` — replaceRawHistoryLocked 是 ReplaceRawHistory 的锁内段：只动注册表并登记待交接，
- `func (port *EnginePort) replaceRawHistoryFor(sessionID string, history []types.Message) error` — ReplaceHistoryFor 是会话内历史替换（M2 后台并行）：替换指定会话引擎的
- `func (port *EnginePort) replaceRawHistoryForLocked(sessionID string, desired []types.Message) (historyHandoff, error)` — replaceRawHistoryForLocked 的锁内段：只动注册表并登记待交接，宿主调用在锁外
- `func (port *EnginePort) replaceTargetHistoryLocked(sessionID string, history []types.Message)` — replaceTargetHistoryLocked 就地重建目标会话引擎的历史（工厂不可用时的退路）。
- `func installHistoryInPlace(engine ReactorEngine, history []types.Message)` — installHistoryInPlace 用 history 重建 engine 的 provider 历史，保留该会话的引擎
- `func (port *EnginePort) armPendingLocked(sessionID string, history []types.Message)` — armPendingLocked 登记「该会话这次回合收尾之后要装的历史」。调用方必须持 port.mu
- `func (port *EnginePort) installPendingLocked(sessionID string) historyHandoff` — installPendingLocked 在该会话的最后一个在飞回合收尾时兑现登记的历史。调用方必须
- `func (port *EnginePort) activateLocked(sessionID string) bool` — activateLocked 把活跃别名（port.engine / port.sessionID）成对指向目标会话。
- `func (port *EnginePort) installSessionEngineLocked(sessionID string, history []types.Message) historyHandoff` — installSessionEngineLocked 为目标会话安装权威历史：优先创建全新引擎并
- `func canonicalEngineHistory(history []types.Message) []types.Message`
- `func (port *EnginePort) StartSession() string`
- `func (port *EnginePort) ActivateSession(sessionID string) error` — ActivateSession 把活跃引擎切换到目标会话（首次激活按需经工厂创建并
- `func (port *EnginePort) ResumeSession(sessionID string, history []contract.EngineMessage) error` — ResumeSession 为目标会话恢复引擎历史并切换为活跃引擎：会话已有引擎时
- `func (port *EnginePort) ResumeRawSession(sessionID string, history []types.Message) error` — ResumeRawSession 是 ResumeSession 的原始消息版本（框架消息类型）。
- `func (port *EnginePort) resumeRawSessionLocked(sessionID string, desired []types.Message) (historyHandoff, error)` — resumeRawSessionLocked 是 ResumeRawSession 的锁内段：只动注册表并登记待交接，
- `func (port *EnginePort) UnloadSession(sessionID string) error` — UnloadSession 释放指定会话的引擎实例（阶段 2 生命周期：unload 后重开走
- `func (port *EnginePort) SessionID() string`
- `func (port *EnginePort) SetSystemPrompt(prompt string)`
- `func (port *EnginePort) SetSessionMaxLoopsFor(sessionID string, loops int)` — SetSessionMaxLoopsFor 给指定会话钉一个自己的循环上限（application 的
- `func (port *EnginePort) loopsForLocked(sessionID string) int` — loopsForLocked 是"这个会话该用多少轮"的唯一读法：本会话钉了就用钉住的，否则回退
- `func (port *EnginePort) SetMaxLoops(n int)`
- `func (port *EnginePort) TraceText() string`
- `func (port *EnginePort) TokenCount() string`
- `func (port *EnginePort) TokenCountFor(sessionID string) string` — TokenCountFor 返回指定会话的 token 计数（G1/M8）：只累加带该会话
- `func writeSpanSnapshot(builder *strings.Builder, span telemetry.SpanSnapshot, depth int)` — writeSpanSnapshot 递归渲染遥测 span 树（trace 视图文本）。
- `func attrTelemetryInt(attributes telemetry.Attributes, key string) int`
- `func (port *EnginePort) History() []contract.EngineMessage`
- `func (port *EnginePort) RawHistory() []types.Message` — RawHistory 返回**活跃引擎**的原始历史（只读拷贝）。

### engine_port_history_handoff_test.go

- `func (recorder *handoffRecorder) record(sessionID string, history []types.Message)`
- `func (recorder *handoffRecorder) snapshot() []string`
- `func handoffText(history []types.Message) string`
- `func handoffFrame(content string) []types.Message`
- `func (quietHandoffAgent) VisibleTools(context.Context) []types.Tool`
- `func (quietHandoffAgent) Dispatch(context.Context, string, string) (string, error)`
- `func (quietHandoffAgent) LLM() types.ChatCompleter`
- `func (quietHandoffCompleter) Complete(context.Context, []types.Message, []types.Tool) (types.Message, error)`
- `func (quietHandoffCompleter) CompleteStream(context.Context, []types.Message, []types.Tool, func(string)) (string, string, []types.ToolCall, error)`
- `func (quietHandoffCompleter) CompleteStreamEvents(ctx context.Context, messages []types.Message, tools []types.Tool, _ func(types.StreamEvent)) (string, string, []types.ToolCall, error)`
- `func newHandoffPort(t *testing.T, deps EnginePortDeps) *EnginePort` — newHandoffPort 起一个带安静引擎工厂的端口，宿主面依赖 = 记录器。
- `func TestEnginePortHandoffArmsHostOnEveryInstallPath(t *testing.T)` — TestEnginePortHandoffArmsHostOnEveryInstallPath 三条安装路径各自恰好兑现一次交接。
- `func TestPrepareHistoryIsCalledOutsidePortLock(t *testing.T)` — TestPrepareHistoryIsCalledOutsidePortLock 宿主实现在交接期间回读端口（HasSession 走
- `func TestSupersededHandoffIsDropped(t *testing.T)` — TestSupersededHandoffIsDropped 两次决定并发时，先决定的那个可能后交出去；被取代的
- `func TestReleaseSessionBundleForwardsToHost(t *testing.T)` — TestReleaseSessionBundleForwardsToHost 本体释放面只在构造时给了宿主实现才转发；

### error_presentation.go

- `func NewErrorPresentationPort() contract.ErrorPresentationPort` — NewErrorPresentationPort exposes the Middle-owned error classification and
- `func (errorPresentationPort) Wrap(err error, code string) error`
- `func (errorPresentationPort) PresentToolError(toolName string, err error) string`

### executionadapter_compat.go

- `func NewGoalCoordinator(runtime contract.RuntimePort) *applicationgoal.Coordinator`

### host_boundary_test.go

- `func TestHostAdapterPackagesDoNotImportRootHost(t *testing.T)`

### messages.go

- `func restoreMessages(messages []contract.EngineMessage) []types.Message`
- `func ApprovalOption(choice string) model.InteractionOption`
- `func ApprovalAccepted(optionID string) bool`
- `func ConvertPermissionOptions(opts []toolspermission.ApproveOption) []model.InteractionOption` — convertPermissionOptions 将 permission.ApproveOption 转为 model.InteractionOption。

### policyadapter_compat.go

- `func NewAccountWindowPolicy() applicationadmin.AccountWindowPolicy`
- `func NewResidencyPort() applicationsession.ResidencyPort`
- `func NewRoleSessionsFactory() func(contract.SessionPort) contract.RoleSessionsPort`
- `func NewSkillActivationPort() applicationpolicy.SkillActivationPort`

### runtime_narrow_ports.go

- `func (port RuntimePort) SessionContextStoreFor(sessionID string) goaldomain.SessionContextPort` — SessionContextStoreFor 实现 application/assembly 的会话上下文存储取用面：goal 第五栈
- `func (port RuntimePort) SessionBoardsFor(sessionID string) *storeboard.BoundStore`
- `func (port RuntimePort) SetAccountWindow(name string, window int)` — SetAccountWindow 实现 contract.AccountWindowPort：界面「设置 → 账号」设的窗口经这里
- `func (port RuntimePort) SetRoleAccount(role, account string) error` — SetRoleAccount 把角色默认账号推到运行时账号管理器。
- `func (port RuntimePort) AccountWindowFor(name string) int` — AccountWindowFor 返回该账号**生效**的窗口（token；账号级 > 全局 > 账号档）。
- `func (port RuntimePort) AccountBalance(ctx context.Context, name string) (dto.AccountBalance, error)` — AccountBalance 实现 contract.AccountBalancePort：界面「设置 → 账户 → 查看余额」的
- `func accountBalanceDTO(name string, balance account.Balance, fetchedAt time.Time) dto.AccountBalance` — accountBalanceDTO 是纯映射（时间由调用方给）：域读数 → 界面契约。
- `func (port RuntimePort) WithPluginAssembly(ctx context.Context, plugins []string) context.Context` — WithPluginAssembly 实现 application/assembly 的「按轮插件装配」探测点（定时任务：
- `func (port RuntimePort) SetSessionReasoningEffort(effort string) int` — SetSessionReasoningEffort 实现 contract.ReasoningEffortPort：把会话档位对应的 wire

### runtime_port.go

- `func (port RuntimePort) DocumentModelInput( ctx context.Context, sessionID string, documents []dto.ComposerDocument, ) (string, error)` — DocumentModelInput 把已落盘的会话文档按 ref 读回并走唯一的内联判据
- `func (port RuntimePort) ToolPermissionGroups() map[string]string` — ToolPermissionGroups 转发引擎的「工具名 → 权限组」目录读数（判据唯一在
- `func (port RuntimePort) Model() string`
- `func (port RuntimePort) Provider() string`
- `func (port RuntimePort) ContextWindow() int`
- `func (port RuntimePort) MaxOutputTokens() int`
- `func (port RuntimePort) ActivePlugin() string`
- `func (port RuntimePort) FullAccess() bool`
- `func (port RuntimePort) SetFullAccess(on bool)`
- `func (port RuntimePort) SetFullAccessFor(sessionID string, on bool)`
- `func (port RuntimePort) PermissionProfile() string`
- `func (port RuntimePort) SetPermissionProfileFor(sessionID, profile string) error`
- `func (port RuntimePort) SetAllowDesktopFor(sessionID string, allow bool)`
- `func (port RuntimePort) SetAllowNetFor(sessionID string, allow bool)`
- `func (port RuntimePort) PerSessionExecution() bool`
- `func (port RuntimePort) SetRuntimeVisibilityProjection(projection assemble.RuntimeVisibilityProjection)`
- `func (port RuntimePort) BindProjectRoot(rootPath string) error`
- `func (port RuntimePort) UnbindProjectRoot()`
- `func (port RuntimePort) BindProjectRootFor(sessionID, rootPath string) error`
- `func (port RuntimePort) UnbindProjectRootFor(sessionID string)`
- `func (port RuntimePort) SetCurrentTaskBatch(sessionID, batchID string)`
- `func (port RuntimePort) TodoSnapshot() []dto.TodoItem`
- `func (port RuntimePort) SetTodoStatus(index int, status dto.TodoItemStatus) error`
- `func (port RuntimePort) TaskSnapshot() []dto.TaskRecord`
- `func (port RuntimePort) TaskSnapshotFor(sessionID string) []dto.TaskRecord`
- `func (port RuntimePort) ReleaseSessionAsync(sessionID string) int`
- `func (port RuntimePort) AsyncPendingFor(sessionID string) int`
- `func (port RuntimePort) AsyncRunsSnapshot() []dto.AsyncRunRecord`
- `func (port RuntimePort) AsyncOutputTail(handle string, maxBytes int) dto.AsyncOutputTail`
- `func (port RuntimePort) AsyncRunEvents() <-chan struct`
- `func (port RuntimePort) ChildSessionRunsSnapshot() []dto.AsyncRunRecord`
- `func (port RuntimePort) TaskAdd(spec dto.TaskSpec) (dto.TaskRecord, bool, error)`
- `func (port RuntimePort) TaskAddFor(sessionID string, spec dto.TaskSpec) (dto.TaskRecord, bool, error)`
- `func (port RuntimePort) ResolveTaskByKey(key string) (dto.TaskRecord, bool, error)`
- `func (port RuntimePort) ResolveTaskByKeyFor(sessionID, key string) (dto.TaskRecord, bool, error)`
- `func (port RuntimePort) TaskSetStatus(id string, status dto.TaskStatus, evidence string) (dto.TaskRecord, error)`
- `func (port RuntimePort) TaskSetStatusFor(sessionID, id string, status dto.TaskStatus, evidence string) (dto.TaskRecord, error)`
- `func (port RuntimePort) TaskAttachParticipant(id, participant string) (dto.TaskRecord, error)`
- `func (port RuntimePort) TaskChangedChannel() <-chan dto.TaskRecord`
- `func (port RuntimePort) TakeServedRoute(sessionID string) (dto.ServedRoute, bool)`
- `func (port RuntimePort) SwitchSessionTasks(sessionID string, records []dto.TaskRecord)`
- `func (port RuntimePort) SetSessionWorkspace(sessionID, workspaceID string)`
- `func (port RuntimePort) ScheduledCommands() []assemble.ScheduledCommandInfo`
- `func (port RuntimePort) ScheduledTasksSnapshot() []assemble.ScheduledTaskStatus`
- `func (port RuntimePort) ScheduleTask(ctx context.Context, spec assemble.ScheduledTaskSpec) (*assemble.ScheduledTaskStatus, error)`
- `func (port RuntimePort) UpdateScheduledTask(ctx context.Context, id string, spec assemble.ScheduledTaskSpec) (*assemble.ScheduledTaskStatus, error)`
- `func (port RuntimePort) CancelScheduledTask(id string) error`
- `func (port RuntimePort) SearchHistory(ctx context.Context, query string, limit int) (seelexctxsearch.Result, error)`
- `func (port RuntimePort) SelectAccount(name string) bool`
- `func (port RuntimePort) VisibleTools(ctx context.Context) []model.Tool`
- `func (port RuntimePort) Accounts() []model.AccountInfo`

### runtime_port_toolkind_test.go

- `func TestRuntimePortExposesToolPermissionGroups(t *testing.T)` — TestRuntimePortExposesToolPermissionGroups 钉住组合根转发壳的目录断链：

### session_workspace_ports.go

- `func (port PluginPort) ReloadPlugins(ctx context.Context) error` — ReloadPlugins 重新扫描插件根并事务式应用差异，再把本次发现的本机自建插件登记
- `func (port PluginPort) ReadPluginDocument(_ context.Context, pluginName, kind, skillName string) (dto.PluginDocument, error)` — ReadPluginDocument 按需读取已加载插件的 plugin.md、README.md 或指定 Skill 的 SKILL.md。
- `func (port PluginPort) Activate(ctx context.Context, name string) error`
- `func (port PluginPort) Deactivate(ctx context.Context) error`
- `func (port PluginPort) Current() (model.PluginInfo, bool)`
- `func (port PluginPort) All() []model.PluginInfo`
- `func (port PluginPort) pluginInfo(item plugin.Plugin) model.PluginInfo` — pluginInfo 把加载器的 Plugin 投影成应用模型，并补上「从哪来」两个面：
- `func (port SkillPort) Get(name string) (model.SkillInfo, bool)`
- `func (port SkillPort) All() []model.SkillInfo`
- `func NewTurnRowWriter(router *store.Router) *TurnRowWriter` — NewTurnRowWriter 绑定本进程打开的那一份存储（不另开数据根）。
- `func (writer *TurnRowWriter) AppendTurn( sessionID, turnID, input, reply string, clientMsgIDs []string, replyKnown bool, startedAt, finishedAt time.Time, ) error` — AppendTurn 落这一轮的行（幂等：同一 turn_id 重复投递不重复写）。

### sessionadapter_compat.go

- `func NewSessionManager() *SessionManager`
