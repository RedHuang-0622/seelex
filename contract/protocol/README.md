# contract/protocol

## 生态位

`contract/protocol`（Go 包名 `model`）是 Snapshot、Event payload、会话记录和
前后端共享视图形状的权威纯契约层。主要调用方为 `backend`、`middle`、
`application` 与测试适配器；`middle/protocol/model` 在迁移期保留同身份 alias。

## 职责与非职责

- 做：定义版本化 wire 结构、枚举别名、JSON tag，以及只操作这些值类型的
  防御性 clone / 格式化 helper。
- 不做：不读写存储、不创建事件通道、不持有锁或可变全局状态，也不依赖
  backend、middle、application。

## 目录结构

| 文件 | 职责 |
|---|---|
| `state.go` | Snapshot、会话、消息、Runtime、Plan、WorkItem 与 clone helper。`ToolCall` 刻意不带工具分类字段（`Kind` 已退役，2026-11-11）：分类判据唯一在权限路由组表（`backend/limit/policy.RoutePermissionGroup`），前端按工具名查 `RuntimeState.tool_permission_groups` 目录取权限组）。 |
| `skill.go` | `SkillInfo`（`name`/`description`/`when_to_use`/`address` 只增字段，`Prompt` 保持 `json:"-"`）与 `SkillAddress`（`skill_file`/`root_dir`）只增值对象；含目录/元数据字段折叠与截断的唯一 helper（`FoldSkillField` / `NormalizeSkillField`）及 rune 上限常量。 |
| `context.go` | Task checkpoint、transcript 与 active skill 投影。 |
| `fork.go` | 会话 fork 请求与血缘 DTO。 |
| `event_units.go` | 完整协议轮次切分、Event 段落边界与 fork cut 的唯一实现。 |
| `conversation_window.go` | 对话游标计数与工具轮判据（`IsToolTurnMessage` / `IsDialogueMessage` / `DurableConversationCount`，system 引导行与工具轮都不占游标）、头/尾有界窗口的唯一实现。 |
| `conversation_projection.go` | `TranscriptEvent → Message` 可见投影的唯一实现与策略（`ProjectConversationEvents` / `ConversationProjectionPolicy`）；前端直接消费，`kernel/session` 只留同名兼容转发。 |
| `session_input_index.go` | 会话输入索引只读形状。 |
| `toolcall_status_record.go` | 工具调用存档词到契约枚举的唯一转换点。 |
| `visible_output.go` | 流式可见正文的 think 块过滤（状态型 helper 的唯一实现）。 |
| `icon_preferences.go` | 图标集闭合词表（`builtin` / `material-symbols`）、覆盖规格语法（`<source>:<name>`）与 `IconPreferences` 读面 DTO；语义名不进后端。 |

## 核心实现

结构体字段与 JSON tag 原样来自 `middle/protocol/model` 的 BM-002 迁移。
契约枚举直接复用 `contract/dto`，不维护第二份词表。clone helper 保持原实现的
切片、map、指针与嵌套节点深拷贝语义。

可见消息 ID 与 transcript 事件坐标必须同源：`MessageOriginOf` 优先使用事件行
已有的 `MessageID`，否则由事件 `Seq` 生成 `message-<seq>`。不可见 internal
事件不会让实时 delta 与持久 user 行各自派号；助手流式占位使用独立的
`turn:<request_id>:assistant` 身份，由最终 `message.added` 的持久 ID 收敛。

会话目录（2026-12-12 子会话管理）：`SessionInfo.IsSubsession`（JSON
`is_subsession`）标记下级会话。hub 的 `session.list` **保留**这些行，过滤是
客户端的事——GUI 用 `session-list-filter.js` 的 `sessionListRows`，TUI 用
`tui/sidebar.go` 的 `sessionRowVisible`；字段缺失按顶层处理。状态词
`pending`（名下有在跑的下级、自己没有在飞回合的上级）以
`SessionStatusPending` 别名暴露，词表仍只有 `contract/dto` 一份。

代理树数据源（2026-12-12 B8-3）：`RuntimeState.SubagentLists`（JSON
`subagent_lists`）承载 `execution.subagent_list` 的回执集合（每会话一份
`{session_id, subsessions}`），由 split GUI 驱动读取后填充；前端
`agent-tree-source.js` 只按它 + `sessions` 目录建树，`runtime.subagent_tree`
在 GUI 侧已零引用。回执形状的 owner 是 `contract/hub.SubagentListResult`，但 hub
反向依赖本包（import 会成环），所以这里以 `[]json.RawMessage` 原样承载回执
JSON，不镜像第二份字段声明；跨包一致性由
`state_subagent_lists_test.go` 把 hub 回执写进快照再解回来钉住。

## 数据流

领域协调器构造本包值类型，Application 组装 Snapshot，`middle/protocol/event`
封装增量；GUI/TUI 只消费同一份 JSON 形状。本包本身不发布或持久化数据。

## 依赖方向

只允许标准库和 `contract/dto`。禁止 import `backend`、`middle`、
`application`、`store` 或 UI 包。

## 并发与兼容语义

本包类型是值语义容器，不提供线程安全保证；持有者负责锁。字段增删、JSON
重命名或 revision/seq 含义变化都属于 wire 变更。`middle/protocol/model` 的
alias 与这里同身份，不经过 JSON 转换。

## 扩展方式

先在 `contract/dto` 复用已有枚举与纯词表，再按主题加入本包；不得把行为状态机
带进来。新增跨前端字段时同步 GUI schema、reducer 和协议测试。

## Review 指南

- JSON tag 是否与迁移前逐字一致。
- 是否出现第二份 clone 或状态词转换实现。
- 是否引入 middle/backend/application 依赖。
- 共享 slice/map 是否在 clone 时仍被浅共享。

## 测试与验证

`middle/protocol/model` 的现存 wire/clone 用例通过 alias 继续覆盖本实现；另跑：

```text
go test ./contract/protocol ./middle/protocol/model -count=1
go test ./contract -run 'TestBM00' -count=1
```

## 文件与函数索引

> 由源码 doc 注释自动提取（首行摘要）；描述源码行为，与实现保持同步。
> 刷新方式：`python scripts/gen_core_readme_index.py`。

### continuation_state.go

- `func DeriveContinuationLedger(goalID string, records []ContinuationAttempt) ContinuationLedger` — DeriveContinuationLedger 把某一 goal 的续跑记录派生成读面。
- `func ContinuationKey(goalID, requestID string) string` — ContinuationKey 是续跑记录的幂等键：(goal, 被中断的那次 request)。
- `func (state SessionContinuationState) ApplyTo(record *SessionExecutionRecord)` — ApplyTo 把活状态投影到会话存档的 execution 块（落盘面与活状态只有这一处转换）。
- `func SessionContinuationStateOf(record SessionExecutionRecord) SessionContinuationState` — SessionContinuationStateOf 从会话存档的 execution 块读回活状态（冷加载方向）。

### conversation_projection.go

- `func ProjectConversationEvents(events []TranscriptEvent, policy ConversationProjectionPolicy) []Message` — ProjectConversationEvents 是 TranscriptEvent 到可见 Message 的唯一投影。
- `func toolCallHistoryStatus(callID string, answered map[string]bool) dto.ToolEventStatus` — toolCallHistoryStatus 是"历史里一条 tool_call 没有结果行时是什么状态"的唯一
- `func messageKindForEvent(event TranscriptEvent) string` — messageKindForEvent 把事件类别映射为可见消息的多线谱类别；旧数据 Kind

### conversation_window.go

- `func IsToolTurnMessage(message Message) bool` — IsToolTurnMessage reports whether a projected message represents a tool turn
- `func IsDialogueMessage(message Message) bool` — IsDialogueMessage reports whether a message counts as a dialogue turn in
- `func DurableConversationCount(messages []Message) int` — DurableConversationCount returns the number of visible rows that participate
- `func BoundConversationTail(messages []Message, window int) []Message` — BoundConversationTail keeps the tail window with system and durable rows
- `func BoundConversationHead(messages []Message, window int) []Message` — BoundConversationHead keeps the head window with system and durable rows

### conversation_window_test.go

- `func TestDurableConversationCountExcludesToolTurns(t *testing.T)` — TestDurableConversationCountExcludesToolTurns 钉住对话游标的计数判据：
- `func TestConversationWindowKeepsSystemAndDurableRowsSeparately(t *testing.T)`

### event_units.go

- `func CompleteEventUnits(events []TranscriptEvent) [][]TranscriptEvent` — CompleteEventUnits splits a transcript into visible protocol units: user
- `func EventParagraphs(events []TranscriptEvent) []EventParagraph` — EventParagraphs derives paragraph boundaries from CompleteEventUnits.
- `func ParagraphEnd(events []TranscriptEvent, seq uint64) (uint64, bool)` — ParagraphEnd returns the inclusive end of the paragraph containing seq.
- `func IsParagraphBoundary(events []TranscriptEvent, seq uint64) bool` — IsParagraphBoundary reports whether seq ends a complete paragraph.
- `func userEventUnit(events []TranscriptEvent, start int) ([]TranscriptEvent, int)`
- `func toolEventUnit(events []TranscriptEvent, start int) ([]TranscriptEvent, int, bool)`

### icon_preferences.go

- `func IconSetIDs() []string` — IconSetIDs 返回可选图标集（顺序即设置面的展示顺序）。
- `func NormalizeIconSet(raw string) (string, error)` — NormalizeIconSet 归一图标集 id：去空白、忽略大小写；未知词**显式失败**。
- `func ParseIconOverrideSpec(raw string) (source string, name string, err error)` — ParseIconOverrideSpec 解析覆盖规格 `<source>:<name>`。
- `func (p IconPreferences) Clone() IconPreferences` — Clone 深拷贝读面：调用方独占返回的 map，不与内部状态共享。

### icon_preferences_test.go

- `func TestNormalizeIconSetRejectsUnknown(t *testing.T)` — 图标集词表是**闭合**的：未知词必须显式失败（写路径），不许静默降级成内置默认。
- `func TestParseIconOverrideSpec(t *testing.T)` — 覆盖语法只有一份词法：`<source>:<name>`，source 闭合，name 是安全 slug。
- `func TestIconPreferencesCloneIsIndependent(t *testing.T)` — 读面是给前端的权威投影：Clone 后调用方独占，不共享内部 map。

### message.go

- `func MessageOriginOf(event TranscriptEvent) MessageOrigin` — MessageOriginOf 把一条 transcript 事件行映射成可见消息的归属（含随行图片）。

### proposal.go

- `func (e *ProposalInvalidError) Error() string`
- `func (e *ProposalInvalidError) Is(target error) bool` — Is 让 `errors.Is(err, ErrProposalIncomplete)` 成立（调用方不必解指针）。
- `func (p Proposal) Validate() error` — Validate 逐项校验十字段；返回 *ProposalInvalidError（包着 ErrProposalIncomplete）。
- `func (p Proposal) validateTouches(invalid *ProposalInvalidError)`
- `func isGrade(name string) bool`
- `func (t Touches) category(name string) []string`
- `func isTouchCategory(name string) bool`
- `func (p Proposal) Complete() bool` — Complete 报告十字段是否齐备（`Validate() == nil`）。
- `func (p Proposal) UnknownFields() []string` — UnknownFields 列出被显式申报为 unknown 的项（卡片上要如实标出来）。
- `func (p Proposal) ExpiredAt(at time.Time) bool` — ExpiredAt 报告提案在给定时刻是否已过期（过期 = 默认不执行，§3.3 追认行）。

### proposal_test.go

- `func TestProposalRejectsEachMissingField(t *testing.T)` — 判据 1（契约侧，wi-p5-proposal）：十字段缺任何一项，契约**显式拒绝**，
- `func TestProposalAcceptsExplicitUnknown(t *testing.T)` — 判据 1（另一半）：显式 `unknown` 是**合法**的——人必须能区分"没填"（拒绝）
- `func TestProposalRejectsUnknownReversibilityWord(t *testing.T)` — 可逆性是一等属性（§3.3）：词表外的一律拒绝，不许自造第四种说法。
- `func TestProposalTouchesRequirePerCategoryDeclaration(t *testing.T)` — touches 的四格是"各自"必填或显式 unknown：一格空着又不能申报 unknown，
- `func TestProposalExpiresAtFormatAndExpiry(t *testing.T)` — expires_at 只认 RFC3339 或 unknown；填了但不合法要拒绝（不能当"不过期"）。
- `func completeProposal() model.Proposal`
- `func contains(values []string, want string) bool`
- `func TestProposalRejectsFogOnDeclaredImpact(t *testing.T)` — 判据（wi-p5b-proposal / §3.4）：影响面是**论断**，必须标档；带值的格标成
- `func TestProposalRequiresGradeOnDeclaredImpact(t *testing.T)` — 带值的影响面格**没有档位**同样拒绝：不标档等于让人自己猜这句话靠不靠谱。
- `func TestProposalRejectsGradeOutsideVocabulary(t *testing.T)` — 档位只认三档；自造字面量（"大概"、"high"）一律拒绝，不许拿风险档冒充档位。
- `func TestProposalAllowsFogOnUnknownImpactGrid(t *testing.T)` — 空着并申报 unknown 的格可以标 fog：那一格没有论断，"说不清"就是它的档位。

### queue_commit_test.go

- `func TestQueueCommitItemWireShape(t *testing.T)`
- `func TestQueueCommitItemOmitsEmptyOptionalRefs(t *testing.T)` — 可选引用缺席时不得落空键（否则前端分不清"没带附件"与"带了空附件"）。
- `func TestQueueCommitReceiptWireShape(t *testing.T)`

### state.go

- `func ExplicitCompactionOrigin(origin string) bool` — ExplicitCompactionOrigin 报告该来源是否为显式要求（用户 /compact 或模型
- `func CompactionRangeLabel(messageFrom, messageTo string, eventFrom, eventTo uint64) string` — CompactionRangeLabel 把压缩区间（消息号 + transcript 事件序号）渲染成一句
- `func messageRangeLabel(from, to string) string` — messageRangeLabel 渲染消息号区间：单号不写 `..`，只有一端就只写一端。
- `func CloneWorkItems(items []WorkItem) []WorkItem` — CloneWorkItems 返回工作表格行的深拷贝（并发读者安全；供快照克隆与事件发布）。

### skill.go

- `func FoldSkillField(value string) string` — FoldSkillField 把任意空白（含换行）折叠为单个空格并 trim：目录字段单行化的唯一判据。
- `func NormalizeSkillField(value string, maxRunes int) string` — NormalizeSkillField 折叠空白并按 rune 上限截断；超限保留前缀并以 `…` 结尾。

### state_clone.go

- `func CloneSnapshot(snapshot Snapshot) Snapshot` — CloneSnapshot returns an independent copy suitable for concurrent readers.
- `func CloneSessionForkRef(ref *SessionForkRef) *SessionForkRef` — CloneSessionForkRef 返回会话血缘的独立副本。
- `func CloneRuntimeState(runtime RuntimeState) RuntimeState` — CloneRuntimeState returns an independent copy of mutable runtime slices.
- `func CloneTeamworkBoardView(view *dto.TeamworkBoardView) *dto.TeamworkBoardView` — CloneTeamworkBoardView 深拷贝团队看板投影：切片**与元素内嵌的切片**都要独立。
- `func CloneWorkTableBatches(batches []WorkTableBatch) []WorkTableBatch` — CloneWorkTableBatches 深拷贝批次头（Counts map 必须独立，避免并发读者
- `func cloneSkillInfos(skills []SkillInfo) []SkillInfo` — cloneSkillInfos 深拷贝技能投影（Address 指针按值复制）。
- `func clonePluginInfos(plugins []PluginInfo) []PluginInfo` — clonePluginInfos 深拷贝插件投影（含各插件随包 Skill 目录）。
- `func cloneSubAgentTree(nodes []dto.SubAgentTreeNode) []dto.SubAgentTreeNode` — cloneSubAgentTree 深拷贝子代理树投影（快照克隆不改旧快照的契约）。
- `func clonePlanNodes(nodes []PlanNode) []PlanNode`

### tool_result_page.go

- `func WireToolResultRef(callID string) string` — WireToolResultRef 由工具调用 ID 构造 wire 结果引用。
- `func WireToolResultCallID(ref string) (string, bool)` — WireToolResultCallID 解析 wire 结果引用；非 wire 形状或空调用 ID 一律返回 false，
- `func NodeResultRef(ref string) (string, bool)` — NodeResultRef parses a `node:<nodeID>:...` subagent result reference.
- `func BuildPage(result StoredToolResult, offset, limit int, contains string) ToolResultPage` — BuildPage applies contains filtering, byte pagination and UTF-8 boundary
- `func EncodePage(result StoredToolResult, offset, limit int, contains string) (string, error)` — EncodePage keeps the model-facing read_tool_result JSON shape.
- `func utf8Start(value string, index int) int`
- `func utf8End(value string, index int) int`

### tool_result_page_test.go

- `func TestWireToolResultRefRoundTripsThroughCallID(t *testing.T)`
- `func TestWireToolResultCallIDRejectsNonWireShape(t *testing.T)`

### toolcall_status_record.go

- `func ToolCallStatusOfRecord(word string) dto.ToolEventStatus` — ToolCallStatusOfRecord 是"工具调用视图词"这一格在**记录/边界那一侧**的唯一转换点：
- `func (c *ToolCall) UnmarshalJSON(data []byte) error` — UnmarshalJSON 是这一格的落盘读法：`status` 按**词**读，经 ToolCallStatusOfRecord 折一次；

### visible_output.go

- `func NewVisibleOutputStream(requestID string) *VisibleOutputStream`
- `func (stream *VisibleOutputStream) RequestID() string` — RequestID 返回该输出流绑定的请求 ID（跨包只读访问）。
- `func (stream *VisibleOutputStream) Text() string` — Text 返回本请求已累积的可见正文（空串 = 还没有可见正文）。
- `func (stream *VisibleOutputStream) Consume(chunk string) string`
- `func (stream *VisibleOutputStream) filter(chunk string) string` — filter 是 think 块过滤本体：返回本分片里真正可见的正文。
- `func StripThoughtBlocks(value string) string`
- `func trailingTagPrefix(value, tag string) string`

### work_board.go

- `func BoardKinds() []BoardKind` — BoardKinds returns every board kind in stable display order.
- `func (kind BoardKind) IsKnown() bool` — IsKnown reports whether the board kind belongs to the closed vocabulary.
- `func (mutation BoardMutation) IsKnown() bool` — IsKnown reports whether the mutation belongs to the closed vocabulary.
- `func CloneBoardChanged(changed BoardChanged) BoardChanged` — CloneBoardChanged returns a deep copy safe for publication to concurrent
- `func CloneBoardSnapshot(snapshot BoardSnapshot) BoardSnapshot` — CloneBoardSnapshot returns a deep copy safe for concurrent readers.
- `func CloneBoardSnapshots(snapshots []BoardSnapshot) []BoardSnapshot` — CloneBoardSnapshots clones a board snapshot list.
- `func ApplyBoardChanged(previous BoardSnapshot, changed BoardChanged) BoardSnapshot` — ApplyBoardChanged folds one incremental board change into a snapshot.
- `func ComposeWorkItems(boards []BoardSnapshot) []WorkItem` — ComposeWorkItems flattens domain boards for GUI/TUI display. Teamwork is

### work_board_test.go

- `func TestBoardKindsAndMutationsAreClosedVocabularies(t *testing.T)`
- `func TestBoardChangedWireCarriesBothWatermarks(t *testing.T)`
- `func TestBoardClonesDoNotShareRows(t *testing.T)`
- `func TestWorkTableViewCarriesDomainBoards(t *testing.T)`
