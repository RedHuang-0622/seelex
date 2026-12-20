# internal/host/sessionadapter

## 生态位

把会话存储 Router、会话粒度仓库和会话状态适配给 Application/Runtime 的窄端口。
调用方是 sessiond 组合根与 `internal/host` 兼容层。

## 职责

- 持有 Router 绑定、workspace 写作用域和保存/恢复回调。
- 将项目作用域下的会话、队列、分叉、记录与 SSH 状态读写适配为应用端口。

## 非职责

- 不拥有会话状态机；状态与恢复分支仍在 `application/session/*`。
- 不拥有持久化格式、原子写或项目绑定；这些在 `store/*` 与 `store/workspace`。
- 不直接连接 hub；进程边界由 `internal/hubwire` 与 sessiondapp 负责。

## 兼容与删除

`internal/host.SessionManager` 与 `internal/host.SessionPort` 是本地类型别名，
`NewSessionManager` 是单行构造转发。调用方全部改到本包后删除这三个兼容面。

## 验证

```text
go test ./internal/host/... ./application/session/... ./store/session/...
go test ./boot/sessiondapp/... -count=1
go build ./...
```

## 文件与函数索引

> 由源码 doc 注释自动提取（首行摘要）；描述源码行为，与实现保持同步。
> 刷新方式：`python scripts/gen_core_readme_index.py`。

### role_permission_port.go

- `func (port SessionPort) rolePermissionStore() *storerole.PermissionStore` — rolePermissionStore 返回本端口的登记存储（存储未装配时 nil）。
- `func (port SessionPort) rolePermissionProject(sessionID string) string` — rolePermissionProject 解析会话归属的项目（登记的键是 (项目, 角色)）。
- `func (port SessionPort) RoleAccount(sessionID, role string) (string, bool, error)` — RoleAccount 实现 roleDefaultPort：读单个角色的默认账号；第二个返回值报告
- `func (port SessionPort) SetRoleAccount(sessionID, role, account string) error` — SetRoleAccount 实现 roleDefaultPort：写一个角色的默认账号。

### session_manager.go

- `func NewSessionManager() *SessionManager`
- `func (m *SessionManager) WithRouter(router *store.Router) *SessionManager`
- `func (m *SessionManager) Router() *store.Router`
- `func (m *SessionManager) SetWorkspace(workspaceID string)`
- `func (m *SessionManager) Workspace() string`
- `func (m *SessionManager) InjectSaveLoad(saveFn, loadFn func(sessionID string) error)`
- `func (m *SessionManager) SaveCommitWorkspace(projectID, sessionID string, commit store.Commit) error`
- `func (m *SessionManager) SaveCurrent(sessionID string) error`
- `func (m *SessionManager) Resume(sessionID string) error`

### session_port.go

- `func (port SessionPort) resolveMetaProjectForWrite(sessionID string) string` — resolveMetaProjectForWrite 解析 session-meta.json 的写入项目作用域：
- `func (port SessionPort) MigrateSessionMeta(sessionID, toWorkspaceID string) error` — MigrateSessionMeta 把会话从空项目 "" 中的 session-meta.json 条目迁往绑定项目。
- `func (port SessionPort) SetSessionMeta(sessionID string, meta model.SessionMeta) error` — SetSessionMeta 实现 session.SessionMetaPort：写单个会话的展示元数据到其归属
- `func (port SessionPort) SessionMeta(sessionID string) (model.SessionMeta, error)` — SessionMeta 实现 session.SessionMetaPort：读单个会话的展示元数据。
- `func (port SessionPort) SessionPermissionProfile(sessionID string) (string, error)` — SessionPermissionProfile 实现 session.SessionSettingPort：读单会话的权限模式设置
- `func (port SessionPort) SetSessionPermissionProfile(sessionID, profile string) error` — SetSessionPermissionProfile 实现 session.SessionSettingPort：写单会话的权限模式设置
- `func (port SessionPort) SessionPermissionAllowDesktop(sessionID string) (bool, error)` — SessionPermissionAllowDesktop 实现 session.SessionSettingPort：读单会话的
- `func (port SessionPort) SetSessionPermissionAllowDesktop(sessionID string, allow bool) error` — SetSessionPermissionAllowDesktop 实现 session.SessionSettingPort：写单会话的
- `func (port SessionPort) SessionPermissionAllowNet(sessionID string) (bool, error)` — SessionPermissionAllowNet 实现 session.SessionSettingPort：读单会话的
- `func (port SessionPort) SetSessionPermissionAllowNet(sessionID string, allow bool) error` — SetSessionPermissionAllowNet 实现 session.SessionSettingPort：写单会话的
- `func (port SessionPort) applySessionMetas(projectID string, infos []model.SessionInfo) []model.SessionInfo` — applySessionMetas 把项目 blob 里的展示元数据盖到目录枚举结果上。缺 blob 或
- `func adaptSessionMetaToStore(meta model.SessionMeta) store.SessionDisplayMeta`
- `func adaptSessionMetaFromStore(meta store.SessionDisplayMeta) model.SessionMeta`
- `func (port *SessionPort) SetWorkspaceResolver(resolver func(sessionID string) string)` — SetWorkspaceResolver 注入会话绑定项目解析器（boot 装配点）。
- `func (port *SessionPort) SetProjectSource(source func() []string)` — SetProjectSource 注入已知项目列表（boot 装配点）。
- `func (port SessionPort) granular() *store.SessionGranularStore` — granular 返回会话粒度存储入口（Router 为物理布局，暴露层为
- `func (port SessionPort) AttachSessionContext(workspaceID, sessionID string) error` — AttachSessionContext 装配会话 context 模块（system prompt + 四栈）：
- `func (port SessionPort) sessionContextWorkspace(workspaceID, sessionID string) func() string` — sessionContextWorkspace 返回会话 context 落盘用的项目键解析器：
- `func (port SessionPort) DetachSessionContext()` — DetachSessionContext 解绑当前会话的 context 模块（离开会话时调用，
- `func (port SessionPort) SaveCurrent(id string) error`
- `func (port SessionPort) Resume(id string) error`
- `func (port SessionPort) SetWorkspace(workspaceID string)`
- `func (port SessionPort) Workspace() string`
- `func (port SessionPort) Delete(id string) error` — Delete 以会话粒度删除会话（resolve 项目绑定后整键删除）。
- `func (port SessionPort) LoadHistory(id string) ([]contract.EngineMessage, error)`
- `func (port SessionPort) LoadHistoryRange(id string, offset, limit int) ([]contract.EngineMessage, int, error)`
- `func (port SessionPort) MessageCount(id string) (int, error)`
- `func (port SessionPort) SaveSessionTitle(sessionID, title string) error` — SaveSessionTitle / SessionTitle 实现会话标题的持久化读写面
- `func (port SessionPort) SessionTitle(projectID, sessionID string) (string, bool, error)` — SessionTitle 按调用方给出的项目（目录枚举格）只读会话标题；projectID 为空
- `func (port SessionPort) FirstUserInputs(projectID, sessionID string, limit int) ([]string, bool, error)` — FirstUserInputs 实现 session_runtime.FirstUserInputPort：会话最早的若干条
- `func (port SessionPort) List() []model.SessionInfo` — List 返回项目索引下的会话列表（project = 会话集合）。
- `func (port SessionPort) SessionsOf(projectID string) []model.SessionInfo` — SessionsOf 实现 session_runtime.SessionGranularPort：按项目索引枚举会话。
- `func (port SessionPort) SaveSessionRecord(id string, record model.SessionRecord) error`
- `func (port SessionPort) SaveSessionRecordWorkspace(projectID, id string, record model.SessionRecord) error` — SaveSessionRecordWorkspace 在显式项目作用域下写会话 record（物理布局
- `func (port SessionPort) SaveSessionSnapshot( id string, providerHistory []contract.EngineMessage, record model.SessionRecord, events []model.TranscriptEvent, results []model.StoredToolResult, ) error`
- `func (port SessionPort) LoadEventRangeWorkspace(projectID, sessionID string, fromSeq, toSeq uint64) ([]store.Event, error)` — LoadEventRangeWorkspace 按 EventSeq 范围读取事件流（fork 切断点解析用）。
- `func (port SessionPort) LoadToolResultsWorkspace(projectID, sessionID string) ([]store.ToolResult, error)` — LoadToolResultsWorkspace 枚举会话 tool-results 通道全部结果（fork 深拷贝
- `func (port SessionPort) SaveSessionSnapshotWorkspace( projectID, sessionID string, providerHistory []contract.EngineMessage, record model.SessionRecord, events []model.TranscriptEvent, results []model.StoredToolResult, ) error` — SaveSessionSnapshotWorkspace 在显式项目作用域下原子写入会话快照
- `func (port SessionPort) LoadContextStateWorkspace(projectID, sessionID string) ([]byte, error)` — LoadContextStateWorkspace 读取会话 context 模块（显式项目作用域）。
- `func (port SessionPort) SaveContextStateWorkspace(projectID, sessionID string, state []byte) error` — SaveContextStateWorkspace 保存会话 context 模块（显式项目作用域；fork
- `func (port SessionPort) CurrentGenerationWorkspace(projectID, sessionID string) (string, error)` — CurrentGenerationWorkspace 返回会话当前已发布 generation（fork 血缘
- `func (port SessionPort) LoadTranscriptTailWorkspace(workspaceID, id string, tokenBudget, maxUnits int) ([]model.TranscriptEvent, error)`
- `func (port SessionPort) AssembleWireHistoryWorkspace(projectID, sessionID string, budget, k int) ([]contract.EngineMessage, bool, error)` — AssembleWireHistoryWorkspace 实现 session_runtime.SessionWireAssemblerPort：
- `func (port SessionPort) LifecycleRecoverWorkspace(projectID, sessionID string) (int, bool, error)` — LifecycleRecoverWorkspace 实现 session_runtime.SessionLifecycleRecoverPort。
- `func (port SessionPort) QueueEnqueueWorkspace(projectID, sessionID, requestID, content string, clientMsgIDs []string) error` — QueueEnqueueWorkspace 把一条排队输入（连同提交身份）镜像落盘（durable
- `func (port SessionPort) QueueMarkConsumedWorkspace(projectID, sessionID, turnID string, clientMsgIDs []string) error` — QueueMarkConsumedWorkspace 实现 durable queue 的「消费凭据」写入侧：
- `func (port SessionPort) QueueRemoveWorkspace(projectID, sessionID string, clientMsgIDs []string) error` — QueueRemoveWorkspace 把撤回的条目从 durable 队列镜像删除（撤回落盘）。
- `func (port SessionPort) QueueAppendBatchWorkspace(projectID, sessionID string, items []dto.QueueCommitItem) error` — QueueAppendBatchWorkspace 把一批排队输入按同一顺序追加到 durable 镜像（就绪
- `func (port SessionPort) QueueReorderWorkspace(projectID, sessionID string, orderedClientMsgIDs []string) error` — QueueReorderWorkspace 按新的排队顺序重排 durable 队列镜像（换序落盘）。
- `func (port SessionPort) QueueConfirmConsumedWorkspace(projectID, sessionID, turnID string) error` — QueueConfirmConsumedWorkspace 该轮 message 已发布 → 消费项出队。
- `func (port SessionPort) QueueFailConsumedWorkspace(projectID, sessionID, turnID string) error` — QueueFailConsumedWorkspace 该轮未发布（失败）→ 消费项内容回草稿并出队。
- `func (port SessionPort) QueueItemsWorkspace(projectID, sessionID string) ([]dto.QueueItem, bool, error)` — QueueItemsWorkspace 读 lifecycle 队列投影。
- `func (port SessionPort) QueueRecoverItemsWorkspace(projectID, sessionID string) (dto.QueueRecoveryReport, bool, error)` — QueueRecoverItemsWorkspace 重启恢复队列（条目级结果：重发项/出队项/待发项）。
- `func (port SessionPort) PendingMessageTailWorkspace(projectID, sessionID string) (dto.PendingMessageTailReport, bool, error)` — PendingMessageTailWorkspace 探测 message 通道草稿尾部（seq_draft 只读
- `func (port SessionPort) RecoverPendingMessageTailWorkspace(projectID, sessionID string) (dto.PendingMessageTailReport, bool, error)` — RecoverPendingMessageTailWorkspace 显式恢复草稿尾部（基座一致才发布）。
- `func (port SessionPort) DiscardPendingMessageTailWorkspace(projectID, sessionID string) (dto.PendingMessageTailReport, bool, error)` — DiscardPendingMessageTailWorkspace 显式丢弃草稿尾部。
- `func (port SessionPort) AppendDraftSnapshotWorkspace(projectID, sessionID string, events []model.TranscriptEvent) (dto.PersistedFact, bool, error)` — AppendDraftSnapshotWorkspace 把 transcript 后缀映射成 message 事件行并写入
- `func pendingTailDTO(report store.PendingTailReport) dto.PendingMessageTailReport` — pendingTailDTO 把存储层报告映射成跨层 DTO（正文行本身不跨层：应用侧只需要
- `func (port SessionPort) roleRouter(mainSessionID string) (*store.Router, string, error)`
- `func (port SessionPort) CreateRoleSession(mainSessionID, roleName, roleSessionID string, joinSeq uint64) (dto.RoleSessionInfo, error)`
- `func (port SessionPort) AppendRoleDraft(mainSessionID, roleName, roleSessionID string, rows []dto.RoleDraftRow) error`
- `func (port SessionPort) ReadRoleDraft(mainSessionID, roleName, roleSessionID string) ([]dto.RoleDraftRow, error)`
- `func (port SessionPort) SyncRoleDraft(mainSessionID, roleName, roleSessionID string, order []string) (dto.RoleDraftSyncResult, error)`
- `func (port SessionPort) AppendRoleSessionRows(mainSessionID, roleName, roleSessionID string, rows []dto.RoleRow) error`
- `func (port SessionPort) ReadRoleSessionRows(mainSessionID, roleName, roleSessionID string) ([]dto.RoleRow, error)`
- `func (port SessionPort) RoleSnapshot(mainSessionID, roleName, roleSessionID string) (dto.RoleSnapshot, error)`
- `func (port SessionPort) AssembleRoleWire(mainSessionID, roleName, roleSessionID string, budget, k int) (dto.RoleWireSnapshot, error)`
- `func (port SessionPort) SetLifecycleOrder(sessionID, policy string, roles []string) error`
- `func (port SessionPort) SetRoleLifecycle(mainSessionID, roleName, roleSessionID string, joinSeq uint64, ref *dto.CompactFrameRef) error`
- `func (port SessionPort) ListRoleSessions(mainSessionID string) ([]string, error)`
- `func (port SessionPort) ScheduleRegister(sessionID string, payload dto.ScheduleEventPayload) error`
- `func (port SessionPort) ScheduleCancel(sessionID string, payload dto.ScheduleEventPayload) error`
- `func (port SessionPort) ScheduleFire(sessionID string, payload dto.ScheduleEventPayload) error`
- `func storeRoleRows(rows []dto.RoleRow) []store.Event`
- `func roleRows(events []store.Event) []dto.RoleRow`
- `func storeRoleDraftRows(rows []dto.RoleDraftRow) []storerole.DraftRow`
- `func roleDraftRows(rows []storerole.DraftRow) []dto.RoleDraftRow`
- `func storeCompactRef(ref *dto.CompactFrameRef) *store.CompactRef`
- `func compactRef(ref *store.CompactRef) *dto.CompactFrameRef`
- `func roleSnapshot(snapshot store.RoleSnapshot) dto.RoleSnapshot`
- `func roleWireSnapshot(snapshot store.RoleWireSnapshot) dto.RoleWireSnapshot`
- `func (port SessionPort) LoadToolResultWorkspace(workspaceID, id, resultRef string) (model.StoredToolResult, error)`
- `func storeTranscriptEvents(events []model.TranscriptEvent) []store.Event`
- `func adaptTranscriptEvents(events []store.Event) []model.TranscriptEvent`
- `func adaptCompactionRecords(payloads []json.RawMessage) []model.ContextCompaction` — adaptCompactionRecords 把压缩记录通道的原始行还原成应用侧记录。解析不了的行
- `func (port SessionPort) LoadCompactionRecordsWorkspace(workspaceID, id string) ([]model.ContextCompaction, error)` — LoadCompactionRecordsWorkspace 读取会话的持久压缩记录（应用侧可见面事实源）。
- `func (port SessionPort) LoadSessionRecord(id string) (model.SessionRecord, error)`
- `func (port SessionPort) LoadSessionRecordWorkspace(workspaceID, id string) (model.SessionRecord, error)`
- `func (port SessionPort) LoadSessionResumeRecordWorkspace(workspaceID, id string) (model.SessionRecord, int, bool, error)` — LoadSessionResumeRecordWorkspace 是冷加载专用读面：有 compact 指针时只
- `func (port SessionPort) loadProjectedSessionRecord(workspaceID, sessionID string, fromSeq uint64) (model.SessionRecord, int, error)` — loadProjectedSessionRecord 读取原始 message 行，并调用 Kernel Session 的
- `func (port SessionPort) deriveSessionRecord(workspaceID, sessionID string) (model.SessionRecord, error)` — deriveSessionRecord 从该会话自身的事件流构造最小 SessionRecord（S20：
- `func (port SessionPort) LoadConversationRangeWorkspace(workspaceID, id string, offset, limit int) ([]model.Message, int, error)`
- `func decodeSessionRecord(payload []byte, sessionID string) (model.SessionRecord, error)`
- `func migrateSessionArchive(sessionID string, archive model.SessionArchive) model.SessionRecord`
- `func adaptGranularInfos(sessions []store.SessionInfo) []model.SessionInfo`
- `func AdaptPlugin(item plugin.Plugin) model.PluginInfo`
- `func AdaptSkill(item skill.Skill) model.SkillInfo` — 委托 `Skill.ToInfo()` 的唯一字段映射（含 when_to_use 与 address）
- `func (adapter turnStoreCommitAdapter) WriteArtifacts(_ context.Context, projectID, sessionID string, results []protocol.StoredToolResult) error`
- `func (adapter turnStoreCommitAdapter) WriteMessages(_ context.Context, projectID, sessionID string, events []protocol.TranscriptEvent) error`
- `func (adapter turnStoreCommitAdapter) WriteCompactions(_ context.Context, projectID, sessionID string, records []json.RawMessage) error`
- `func (port SessionPort) saveSessionTurnCommit( projectID, sessionID string, record model.SessionRecord, events []model.TranscriptEvent, results []model.StoredToolResult, ) error`

### session_status.go

- `func sessionStatusOfRecord(wire dto.SessionRecordStatus) dto.SessionStatus`

### transcript_identity_test.go

- `func TestStoreTranscriptEventsCarriesClientMsgIDs(t *testing.T)`
- `func TestAdaptTranscriptEventsCarriesClientMsgIDs(t *testing.T)`
