# contract/hub

## 生态位

控制板（`seelex-hub`）、驱动（GUI/TUI/bot/debug）与会话宿主（`seelex-sessiond`）之间的**线协议契约**：
身份、写权、观察者、会话索引项、错误码、方法名，以及 JSONL 帧编解码。

依赖方向：只依赖 Go 标准库与同层的 `contract/dto`（`contract/protocol` 的会话元数据一处），**不得 import `backend/` 或 `application/`**（契约不反向依赖实现）。
实施依据：`../../docs/arch/session-split-implementation-spec.md` §1（D9/D10/D15/D16/D25）与 §3；
背景理由见 `../../docs/arch/control-board-and-driver-api.md`。

## 形状（§3 冻结项，逐字实现）

| 文件 | 内容 |
|---|---|
| `version.go` | `ProtoVersion`（值不在这里重写：唯一版本事实是同文件末尾常量 + 版本史）：帧头 `v`、`HubUPID.ProtoVersion`、endpoint 文件的 `proto_version` 只用这一个常量（D25） |
| `identity.go` | `UPID{SessionID,Epoch,PID,StartedAt}`、`HubUPID{InstallID,PID,StartedAt,BootID,ProtoVersion}`、`Lease{SessionID,Epoch,UPID,ExpiresAt}` + 校验（D9/D10） |
| `sessionid.go` | 根会话/派生执行会话的线上身份判据；`session.list` 隐藏派生行，索引仍保留路由项。 |
| `host.go` | `host.register` / `host.heartbeat` 的请求与回执唯一线上形状，带 Validate。 |
| `eventchannel.go` | `host.event.publish` 与 `session.events` 的实时/持久事件边界形状。 |
| `attach.go` | `session.attach`（v23；v24 增可选 `no_wake`）：驱动回会话的一次原子挂接——回执 = 基线一屏 + 宿主视图现场 + source_seq 水位 + 书签后持久补读页 + 宿主期号；缓存期号不匹配显式 `resync=full`。`no_wake=true`（后台书签轮询）时宿主未绑定不拉起宿主进程，直接回 `HOST_UNREACHABLE`。 |
| `subsession.go` | 子进程状态词表与 `SubsessionSummary`（自 v34 起带 board 读数 `session_id` / `title` / `status` / `last_turn_status` / `milestone_id`，全部可省略，缺 = 没有上报）；v35 删除了旧的 `host.subsession.*` 与 `execution.subagent_detail` 五个方法 |
| `frontend.go` | `frontend.close`：frontend 请求 hub 吊销自身连接并终止对应 PID。 |
| `lease.go` | 宿主租约时长与续租节奏的唯一常量：`LeaseTTL`、`HeartbeatInterval`。 |
| `tool_record_reads.go` | P1 分组读面的请求/回执形状：tool record、tool reference、role session。 |
| `account_reads.go` | 账户非秘密读/选择形状与 `workspace.read{op}` 聚合形状。 |
| `board.go` | `SessionState` 六态、`BusyReason` / `PinReason` 五条不可淘汰理由（D14）、`ObservationFilter`、`Observation`、`SessionEntry`（含 2026-12-11 F4 的可选读时投影格 `status` / `approval_count` / `unread` / `failure_kind`；缺字段 = 没有事实，不是"空闲/未读=false"）。v33 的 `parent_session_id` 已在 v34 删除，旧键解码时忽略 |
| `session.go` | `session.create/resume/evict/pin/unpin` 的参数与回执；`SessionCreateParams.Child`（`ChildLaunchParams`，v34）：出现即「作为调用方的下级建档」，上级由板子从连接身份取，不从参数取 |
| `subsession.go` | 子会话与 `execution.subagent_list` 读面形状；`SubsessionSummary` 自 v34 起带 board 读数 `session_id` / `title` / `status` / `last_turn_status` / `milestone_id`（全部可省略，缺 = 没有上报） |
| `dot_dispatch.go` | `dot.dispatch.{create,list,cancel,resume}` 的参数与回执；Worker 与 Dot master 的关系在派工账本，参数里没有父会话（v33 的 `owner_session_id` 已删） |
| `hostevents.go` | 宿主事件词表与 `HostEvent` 形状；F4 增三种**板消费型**观察：`session.status`（`SessionStatusObservation`）、`session.status.viewed`、`session.status.forget`——它们进状态账本，不进会话时间线 |
| `errors.go` | 13 个协议错误码 + `ProtocolError{code,message,remedy,data}`；本地拒绝码 `UNKNOWN_METHOD` 不在 13 个之内 |
| `methods.go` | §3 四张表的方法常量与方向查询（驱动↔板、宿主↔板，v35 起方法总数为 107），未知方法一律拒绝 |
| `frame.go` | 一行一条 JSON：`v/id/method/params/result/error`；未知字段忽略、未知方法显式拒绝、`MaxFrameBytes = 4MiB`；`Frame` 类型与 `New*Frame` 构造、`FrameWriter`（在写锁外完成编码，锁内只 write+Flush；提供 `WriteRequestFrame` / `WriteResultFrame` 直接编码路径）、`FrameReader`（单块整行直接解码、跨块按上限拼接）；写/编码错误携带字节数（`FrameWireBytes`），不再为分类重新编码整帧 |
| `frame_encode.go` | `AppendFrame` / `AppendRequestFrame` / `AppendResultFrame` 字节兼容编码器：按字段顺序直写、复用已编码 `RawMessage`（只在旧 compact 会改写字节时回退 `json.Marshal`）、`json.Encoder` 经追加式 writer 直写帧缓冲（池化、归还上限 256KiB） |
| `frame_decode.go` | `DecodeFrame` 快速解码：一次 `json.Valid` + 顶层字段扫描，`params`/`result` 各只拷贝一次；与 `encoding/json` 语义对齐（重复键、null no-op、未知字段忽略、转义键、版本/方法/超限校验） |

## 判据（`go test ./contract/hub/...`）

- `TestUPIDUniquenessIsFourSegment`：四段联合唯一（同 PID 不同 `StartedAt` 是两个身份）；
- `TestHubUPIDValidateRejectsMissingBootID`：缺 `boot_id` 返回 `ErrMissingBootID`；
- `TestDecodeFrameIgnoresUnknownFields` / `TestDecodeFrameRejectsUnknownMethod`：未知字段忽略、未知方法拒绝；
- `TestErrorCodesMatchSpecTable`：13 个错误码与 §3 逐字一致（表驱动，顺序也一致）；
- `TestVersionHistoryIsSingleTruth`：版本史的每个版本号只一条、`ProtoVersion` 等于最大版本号、版本号从 1 起连续无跳号（两个 Work Item 并发各自把上一版升到同一个号时立刻红）。
- `TestFrameJSONLRoundTrip`：中文与 64KB 长字段往返一致；
- `TestGoldenFrameWireBytes` / `TestDirectFrameEncodingMatchesLegacyPaths` / `TestDirectAppendEncodeErrors`（`frame_codec_test.go`）：
  golden wire 字节与旧 `json.Marshal` 路径逐字一致，直接编码（params/result 不经 RawMessage）与旧路径等字节，
  编码失败/超限显式分类；
- `TestDecodeFrameSemanticsMatchEncodingJSON` / `TestFrameReaderSingleChunkAndBoundaries`：快速解码与
  `encoding/json` 语义一致（重复键、null、未知字段/转义键、非法帧、版本/方法/超限边界、无换行尾帧）；
- `TestFrameWriterConcurrentOrderingAndAtomicLines` / `TestWriteFrameEncodesOutsideWriteLock`：
  并发写帧行原子且单写者顺序保持；底层写阻塞持锁时非法帧仍在锁外立即编码失败；
- `TestDirectResultWriteAllocationBudget`：直接写回执不再为每帧分配一份 payload 大小的 RawMessage；
- `TestMethodTablesMatchSpec` / `TestSessionEntryVocabularyAndValidation` / `TestLeaseValidation`：词表与自身一致性。
- `TestProtoVersionRejectsOldClientsWithVersionUnsupported`：当前帧可用、**上一档也必须被拒**（按常量推导历史版本，不写死列表）；
- `TestV33LineageFieldsAreRetired` / `TestSessionCreateParamsCarryChildLaunch` / `TestSubagentListEntriesCarryBoardFields` / `TestProtoVersionIs35` / `TestFramesWithRetiredKeysStillDecode` / `TestSessionStatusPendingExists`（v34–v35，`lineage_retired_test.go`）：v33 四字段已删、`child` 建档段七格齐全、`SubsessionSummary` 的 board 读数、版本为 35、带旧键的帧仍能解码、`pending` 在唯一的会话状态词表里；
- `TestSubsessionSummaryUpdatedAtOmitsNilKey`：`SubsessionSummary.UpdatedAt`（`*time.Time`）nil 时不落键——零值时刻不许出现在回执里；
- `TestSessionEntryCloneCopiesSubsessionUpdatedAt`：`SessionEntry.Clone` 连指针字段一起深拷贝（锁外返回的副本不许与索引共用时刻）。
- `TestHostRegisterContractRoundTripAndValidation` / `TestHostHeartbeatContractRoundTripAndValidation`：
  四类 host 形状的 JSON 往返、nil `parent` 不落键与基础校验。
- `TestDerivedSessionIDVocabulary`：根会话与派生执行会话的线上身份词表；`session.list`
  隐藏派生项，索引与路由仍保留。
- `TestUPIDParseKey`：`UPID.Key()` 的严格四段解析；空段、错误 epoch/PID/时间和前后空白全部覆盖。
- v19 新增 `host.event.publish` / `session.events`；实时事件只进 lane，持久补读由
  sessiond 的 message store 回答，并携带独立 `source_seq`。
- v21 曾新增 `host.subsession.reclaim`，已于 v35（B10c）连同 `host.subsession.{spawn,spawned,progress}` 与 `execution.subagent_detail` 一起退役删除。
- v22 新增 `frontend.close`；hub 以 hello 上报的 frontend 身份与 PID 作为唯一关闭目标，
  单个关闭不影响其他 frontend/sessiond。
- v34（下级会话建档段，`docs/2026-12-12-child-session-management/plan.md` §4.3）：
  删 v33 的四个自报从属字段（`SessionEntry.parent_session_id` /
  `SessionCreateParams.parent_session_id` / `TurnOnParams.requester_session_id` /
  `DotDispatchCreateParams.owner_session_id`）；加 `SessionCreateParams.child`、
  `SubsessionSummary` 的 board 读数、会话可见状态 `pending`（词表在 `contract/dto`）。
  方法名零新增。
- v35（退役旧子会话派发与详情协议方法，`docs/2026-12-12-child-session-management/plan.md` §4.11 B10c）：
  删 5 个旧协议方法（`host.subsession.spawn`、`host.subsession.spawned`、
  `host.subsession.progress`、`host.subsession.reclaim`、`execution.subagent_detail`），
  方法总数由 112 收敛至 **107**。子会话改由 hub 统一建档、拉起与投递，旧进程内派生/上报/详情隧道整体退场。
- v24 `session.attach` 参数新增可选 `no_wake`（bool，缺省 false）：true = 后台书签
  轮询，宿主未绑定时板子直接回 `HOST_UNREACHABLE`、**不得**拉起宿主进程——被 LRU
  淘汰的会话若被轮询唤醒复活，板上会出现"唤醒↔淘汰"死循环。可选字段新增、向后
  兼容；旧驱动不带该字段时语义与 v23 完全一致（前台，照常唤醒）。
- v9 新增 `goal.pause` / `goal.continue`；v10 批量新增
  `tool_record.board`、`reference.tool_result`、`role_session.read`；v11 新增
  `account.list/select/balance` 与 `workspace.read`。这些方法都只经
  `host.invoke` 落到 sessiond owner；账户凭据字段不进入线上形状。

## 不做什么

- 不做线程/队列/重放（P1 `wi-p1-push`）；不做 lease 持久化与 epoch 上浮（`wi-p0-lease` 的 store 侧）。
- 不定义对外 Thread/Turn/Item 抽象（D8：本轮只做内部协议）。
- 不发放权限：权限判定仍在宿主侧（`contract/approval.go` 那条链），本包只描述"谁有权写"。

## 文件与函数索引

> 由源码 doc 注释自动提取（首行摘要）；描述源码行为，与实现保持同步。
> 刷新方式：`python scripts/gen_core_readme_index.py`。

### account_reads.go

- `func (p AccountRouteParams) Validate() error`
- `func (p AccountRefParams) Validate() error`
- `func (p WorkspaceReadParams) Validate() error`

### account_reads_test.go

- `func TestWorkspaceReadValidationCoversEveryOp(t *testing.T)`
- `func TestAccountWireShapesCarryNoCredentialField(t *testing.T)`
- `func TestAccountAndWorkspaceRouteValidation(t *testing.T)`

### account_write.go

- `func (p AccountUpsertParams) Validate() error`

### account_write_test.go

- `func TestP5ReadShapesCannotCarryCredentials(t *testing.T)`

### attach.go

- `func (p SessionAttachParams) Validate() error` — Validate 校验参数形状。

### attach_test.go

- `func TestSessionAttachParamsValidate(t *testing.T)` — session.attach（v23，B3）判据：Attach 是驱动回会话的**一次原子挂接**——
- `func TestSessionAttachMethodIsDriverToBoardRead(t *testing.T)`
- `func TestSessionAttachResultShape(t *testing.T)`

### board.go

- `func SessionStates() []SessionState` — SessionStates 返回全部合法状态（按状态机顺序）。
- `func (s SessionState) IsKnown() bool` — IsKnown 判断状态是否是契约内的取值（未知状态必须显式拒绝，不得当"空闲"）。
- `func BusyReasons() []BusyReason` — BusyReasons 返回全部五条 busy 理由（按决策 D14 顺序）。
- `func (b BusyReason) IsKnown() bool` — IsKnown 判断理由是否是契约词表内的取值。
- `func (f ObservationFilter) Matches(sessionID, projectRoot string) bool` — Matches 判断某会话是否落在订阅范围内（纯谓词，不做排序/缓存）。
- `func (o Observation) Validate() error` — Validate 校验注册形状：id/driver/kind 必填，QueueCap 必须为正（0 会被读成"无界"）。
- `func (o Observation) Subscribes(kind string) bool` — Subscribes 判断观察者是否订阅了某种推送。
- `func (o Observation) Clone() Observation` — Clone 深拷贝观察者（切片与游标表），避免实现方与调用方共享可变状态。
- `func HostPhases() []string` — HostPhases 返回全部合法阶段（顺序 = 生命周期顺序）。
- `func IsKnownHostPhase(phase string) bool` — IsKnownHostPhase 判断阶段是否在词表内。空串**不合法**：心跳要么报一个真实
- `func (e SessionEntry) Validate() error` — Validate 校验索引行的形状：会话 ID 必须与 UPID 同源，状态必须在词表内，
- `func (e SessionEntry) Busy() bool` — Busy 判断索引行当前是否不可淘汰（任一 busy 理由或任一 pin 理由）。
- `func (e SessionEntry) Clone() SessionEntry` — Clone 深拷贝索引行（切片），供实现方在锁外返回。

### browser.go

- `func (p ToolCapabilitiesSetParams) Validate() error`
- `func (p BrowserActionParams) Validate() error`

### document.go

- `func (p MediaAttachDocumentParams) Validate() error` — Validate 校验文档分片：必填、非负 offset、固定 Kind、单帧上限与**按大小**的
- `func (p MediaResolveDocumentParams) Validate() error` — Validate 校验批量读面：会话必填、refs 非空。
- `func (p MediaReadDocumentParams) Validate() error` — Validate 校验单份读面：会话与 ref 必填。

### document_test.go

- `func documentAttachParams(name, mime string) hub.MediaAttachDocumentParams`
- `func TestDocumentFormatOfRecognizesFormats(t *testing.T)` — TestDocumentFormatOfRecognizesFormats 钉住身份与两条大小线的同源关系：
- `func TestDocumentFormatOfNeverRejects(t *testing.T)` — TestDocumentFormatOfNeverRejects 是本轮缺陷的回归判据：不认的扩展名、老格式
- `func TestDocumentFormatOfMismatchPrefersExtension(t *testing.T)` — TestDocumentFormatOfMismatchPrefersExtension：改名伪装时以扩展名为准（用户的
- `func TestDocumentSizeNoticeSoftLine(t *testing.T)` — TestDocumentSizeNoticeSoftLine：软线只提示、不拒绝；文案里必须带官网依据。
- `func TestMediaAttachDocumentRejectsOversizeChunk(t *testing.T)` — TestMediaAttachDocumentRejectsOversizeChunk：单帧必须是 512 KiB 上限，
- `func TestMediaAttachDocumentSizeLines(t *testing.T)` — TestMediaAttachDocumentSizeLines：硬线对所有身份同值（100 MiB），边界处恰好
- `func TestMediaAttachDocumentAcceptsMarkdownAndCode(t *testing.T)` — TestMediaAttachDocumentAcceptsMarkdownAndCode 是本轮缺陷的协议侧回归判据：
- `func TestMediaAttachDocumentRequiresFields(t *testing.T)` — TestMediaAttachDocumentRequiresFields：必填、非负 offset 与固定 Kind。
- `func TestComposerDocumentJSONRoundTrip(t *testing.T)` — TestComposerDocumentJSONRoundTrip：文档卡与上传请求的 wire 形状。
- `func TestMediaAttachDocumentResultOmitsNilDocument(t *testing.T)` — TestMediaAttachDocumentResultOmitsNilDocument：非 Finish 分片的回执只带
- `func TestDocumentIngestViewJSONOmitEmpty(t *testing.T)` — TestDocumentIngestViewJSONOmitEmpty：解析状态视图的缺省字段不落键，
- `func TestDocumentIngestPhaseVocabulary(t *testing.T)` — TestDocumentIngestPhaseVocabulary：状态机四态与事件 kind 是跨层词表。
- `func TestDocumentMethodsRegistered(t *testing.T)` — TestDocumentMethodsRegistered：三个方法名是驱动 → 板身份，未知方法必须显式拒绝。
- `func TestMediaResolveAndReadDocumentValidate(t *testing.T)` — TestMediaResolveAndReadDocumentValidate：读面的必填校验；Resolve 支持批量 refs。
- `func TestComposerDocumentDataJSON(t *testing.T)` — TestComposerDocumentDataJSON：读回的字节按 base64 走 JSON（与图片读面同一口径）。

### dot.go

- `func (p DotListParams) Validate() error` — Validate 校验参数形状（ProjectID 可空）。
- `func (p DotEditParams) Validate() error` — Validate 校验逐 op 的必填格。
- `func (p DotSessionListParams) Validate() error`
- `func (p DotSessionOpParams) Validate(method string) error`
- `func (p DotShareParams) Validate() error`
- `func (p DotRevokeParams) Validate() error`
- `func (p DotDispatchListParams) Validate() error`
- `func (p PromptOptimizeParams) Validate() error`

### dot_dispatch.go

- `func (spec DotDispatchWorkerSpec) Validate() error`
- `func (p DotDispatchCreateParams) Validate() error`
- `func (p DotCancelDispatchParams) Validate() error`
- `func (p DotResumeWorkerParams) Validate() error`
- `func (p DotChatListParams) Validate() error`
- `func (p DotChatCreateParams) Validate() error`
- `func containsID(ids []string, id string) bool`
- `func (p DotChatInviteParams) Validate() error`
- `func (p DotChatSummonParams) Validate() error`
- `func (p DotChatLeaveParams) Validate() error`
- `func (p DotChatDeleteParams) Validate() error`

### dot_test.go

- `func TestDotEditParamsOpVocabulary(t *testing.T)` — TestDotEditParamsOpVocabulary 钉住 op 词表与逐 op 必填格（未知 op 显式拒绝）。
- `func TestDotHostInputDotOptional(t *testing.T)` — TestDotHostInputDotOptional 钉住 C-1：HostInput.dot 是可选段——不带它 = v25 行为
- `func TestHostRegisterPinnedOptional(t *testing.T)` — TestHostRegisterPinnedOptional 钉住 C-3：pinned 是可选 bool，缺省 false = 旧行为；
- `func TestDotListRoundTrip(t *testing.T)` — TestDotListRoundTrip 钉住 C-2：DotView 的 wire 形状（Name 展示、ref 复用

### errors.go

- `func ErrorCodes() []string` — ErrorCodes 按 §3 的表格顺序返回全部 13 个协议错误码（返回副本，调用方可排序）。
- `func IsKnownErrorCode(code string) bool` — IsKnownErrorCode 判断 code 是否在 13 个协议错误码内。
- `func (e *ProtocolError) Error() string` — Error 让 ProtocolError 可当普通 error 使用。
- `func NewProtocolError(code, message string) *ProtocolError` — NewProtocolError 构造协议错误；code 必须是 13 个协议错误码之一（否则 panic 级 bug）。
- `func NewUnknownMethodError(method string) *ProtocolError` — NewUnknownMethodError 构造"未知方法"的本地拒绝。
- `func (e *ProtocolError) WithRemedy(remedy string) *ProtocolError` — WithRemedy 追加处置建议（链式，返回同一指针）。
- `func ErrorCodeOf(err error) string` — ErrorCodeOf 从错误链里取出协议错误码；不是 ProtocolError 则返回空串。
- `func IsErrorCode(err error, code string) bool` — IsErrorCode 判断错误链上是否携带指定协议错误码。
- `func WrapProtocolError(code, message string, cause error) error` — WrapProtocolError 把底层错误包装成协议错误并保留原因（errors.Is/As 仍可穿透）。

### eventchannel.go

- `func (event HostLiveEvent) Validate() error` — Validate checks the transport-level shape. The event kind vocabulary remains
- `func (params SessionEventsParams) Validate() error` — Validate checks the minimum request shape.

### eventchannel_test.go

- `func TestHostLiveEventValidateRejectsEmptyKindAndInvalidPayload(t *testing.T)`
- `func TestHostEventPublishWireCarriesSourceAndDeliverySeq(t *testing.T)`
- `func TestSessionEventsParamsValidate(t *testing.T)`
- `func TestSessionEventsResultWireKeepsSourceSeq(t *testing.T)`

### frame.go

- `func (e *encodeError) Error() string`
- `func (e *encodeError) Unwrap() error`
- `func wrapEncodeError(err error) error`
- `func IsEncodeError(err error) bool` — IsEncodeError 报告错误是否发生在帧的**本地编码阶段**（校验/JSON 序列化），
- `func (e *FrameTooLargeError) Error() string` — Error 与既有的 EncodeFrame 超限文案逐字一致。
- `func (e *FrameTooLargeError) Unwrap() error` — Unwrap 让 errors.Is(err, ErrFrameTooLarge) 成立。
- `func (e *frameWriteError) Error() string`
- `func (e *frameWriteError) Unwrap() error`
- `func FrameWireBytes(err error) int` — FrameWireBytes 返回一个帧错误携带的线上字节数（含换行）；
- `func (f Frame) IsRequest() bool` — IsRequest 判断这是否是一条命令/通知（有 method）。
- `func (f Frame) IsResponse() bool` — IsResponse 判断这是否是一条回执（有 error 或 result，且无 method）。
- `func (f Frame) Failed() bool` — Failed 判断回执是否携带错误。
- `func (f Frame) DecodeParams(target any) error` — DecodeParams 把 params 解到目标结构（同样忽略未知字段）。
- `func (f Frame) DecodeResult(target any) error` — DecodeResult 把 result 解到目标结构。
- `func (e *UnknownMethodError) Error() string` — Error 实现 error。
- `func (e *UnknownMethodError) Unwrap() error` — Unwrap 让 errors.Is(err, ErrUnknownMethod) 成立。
- `func (e *UnknownMethodError) ProtocolError() *ProtocolError` — ProtocolError 把未知方法转成可回给对端的 error 对象。
- `func IsUnknownMethod(err error) bool` — IsUnknownMethod 判断错误链上是否是"未知方法"。
- `func validateFrameForEncode(frame *Frame) error`
- `func EncodeFrame(frame Frame) ([]byte, error)` — EncodeFrame 把一帧编成一行 JSON（**不带**换行；换行由 FrameWriter 补）。
- `func NewRequestFrame(id, method string, params any) (Frame, error)` — NewRequestFrame 构造一条命令帧（params 为 nil 时不写 params 字段）。
- `func NewResultFrame(id string, result any) (Frame, error)` — NewResultFrame 构造一条成功回执。
- `func NewErrorFrame(id string, protocol *ProtocolError) Frame` — NewErrorFrame 构造一条失败回执。
- `func NewFrameWriter(w io.Writer) *FrameWriter` — NewFrameWriter 包一层缓冲写（关闭/结束时必须 Flush）。
- `func (w *FrameWriter) WriteFrame(frame Frame) error` — WriteFrame 编码并写出一帧（含换行），随后立即 Flush——
- `func (w *FrameWriter) WriteRequestFrame(id, method string, params any) error` — WriteRequestFrame 直接编码并写出一条命令帧（不经 RawMessage 二次编码）。
- `func (w *FrameWriter) WriteResultFrame(id string, result any) error` — WriteResultFrame 直接编码并写出一条成功回执（不经 RawMessage 二次编码）。
- `func (w *FrameWriter) writeAppended(encode func([]byte) ([]byte, error)) error`
- `func releaseFrameBuf(bufPtr *[]byte, line []byte)`
- `func (w *FrameWriter) Flush() error` — Flush 把缓冲刷到底层写。
- `func NewFrameReader(r io.Reader) *FrameReader` — NewFrameReader 包一层缓冲读。
- `func (r *FrameReader) ReadFrame() (Frame, error)` — ReadFrame 读下一帧。行尾 EOF 也照常交付最后一帧；完全没有内容才返回 io.EOF。
- `func (r *FrameReader) readLine() ([]byte, error)`

### frame_codec_test.go

- `func goldenRequestFrame(t *testing.T) hub.Frame`
- `func goldenResultFrame(t *testing.T) hub.Frame`
- `func TestGoldenFrameWireBytes(t *testing.T)`
- `func TestDirectFrameEncodingMatchesLegacyPaths(t *testing.T)`
- `func TestDirectAppendEncodeErrors(t *testing.T)`
- `func TestDecodeFrameSemanticsMatchEncodingJSON(t *testing.T)`
- `func rawJSONEqual(a, b json.RawMessage) bool`
- `func compactJSON(raw []byte) ([]byte, error)`
- `func TestFrameReaderSingleChunkAndBoundaries(t *testing.T)`
- `func TestFrameWriterConcurrentOrderingAndAtomicLines(t *testing.T)`
- `func (w *blockingFrameWriter) Write(p []byte) (int, error)`
- `func TestWriteFrameEncodesOutsideWriteLock(t *testing.T)` — TestWriteFrameEncodesOutsideWriteLock 钉住 P2：校验/编码在写锁之外完成。
- `func TestDirectResultWriteAllocationBudget(t *testing.T)` — TestDirectResultWriteAllocationBudget 验证直接编码路径不再为每帧复制一份
- `func BenchmarkResultWriteLegacy(b *testing.B)`
- `func BenchmarkResultWriteDirect(b *testing.B)`
- `func BenchmarkFrameRawLegacy(b *testing.B)`
- `func BenchmarkFrameRawDirect(b *testing.B)`
- `func BenchmarkDecodeLargeLegacy(b *testing.B)`
- `func BenchmarkDecodeLargeFast(b *testing.B)`
- `func BenchmarkReadSmallLegacy(b *testing.B)`
- `func BenchmarkReadSmallDirect(b *testing.B)`
- `func benchResultPayload() any`
- `func benchResultWriteLegacy(b *testing.B)`
- `func benchResultWriteDirect(b *testing.B)`
- `func benchRawFrame() hub.Frame`
- `func benchFrameRawLegacy(b *testing.B)`
- `func benchFrameRawDirect(b *testing.B)`
- `func benchDecodeLine() []byte`
- `func benchDecodeLargeLegacy(b *testing.B)`
- `func benchDecodeLargeFast(b *testing.B)`
- `func benchSmallStream() []byte`
- `func benchReadSmallLegacy(b *testing.B)`
- `func benchReadSmallDirect(b *testing.B)`
- `func legacyReadLine(r interface { ReadSlice(byte) ([]byte, error) }) ([]byte, error)` — 旧 readLine 行为的最小参考实现（仅用于 A/B 基准，不进生产路径）。

### frame_decode.go

- `func DecodeFrame(line []byte) (Frame, error)` — DecodeFrame 解析一行 JSON。
- `func decodeFrameJSON(b []byte) (Frame, error)`
- `func skipJSONSpace(b []byte, i int) int`
- `func isJSONNull(val []byte) bool`
- `func scanJSONStringEnd(b []byte, start int) int` — scanJSONStringEnd 返回从 start（开引号）开始的 JSON 字符串的闭引号下标。
- `func scanJSONValueEnd(b []byte, start int) int` — scanJSONValueEnd 返回从 start 开始的 JSON 值结束后的下标（不含）。
- `func decodeFrameString(val []byte) (string, error)`
- `func decodeFrameInt(val []byte, out *int) error`

### frame_encode.go

- `func AppendFrame(dst []byte, frame Frame) ([]byte, error)` — AppendFrame 把一帧编码并追加到 dst（**不带**换行）。
- `func AppendRequestFrame(dst []byte, id, method string, params any) ([]byte, error)` — AppendRequestFrame 直接编码一条命令帧（params 为 nil 时不写 params 字段），
- `func AppendResultFrame(dst []byte, id string, result any) ([]byte, error)` — AppendResultFrame 直接编码一条成功回执（result 为 nil 时写 "result":null），
- `func checkEncodedSize(startLen, endLen int) error`
- `func appendFrameStart(dst []byte, v int, id, method string) []byte`
- `func appendRawJSON(dst []byte, raw json.RawMessage) ([]byte, error)` — appendRawJSON 追加一段已经是 JSON 的字节。语法非法显式报错；
- `func rawNeedsRewrite(raw []byte) bool` — rawNeedsRewrite 报告 json.Marshal(RawMessage)（内部走 escapeHTML 的 compact）
- `func appendValueJSON(dst []byte, v any) ([]byte, error)` — appendValueJSON 把一个 Go 值按 json.Marshal 的规则（escapeHTML=true）追加到 dst。
- `func (w *valueAppendWriter) Write(p []byte) (int, error)`
- `func appendJSONString(dst []byte, s string) []byte` — appendJSONString 按 encoding/json（escapeHTML=true）的规则转义并追加 JSON 字符串。

### goal.go

- `func (p GoalControlParams) Validate() error` — Validate requires an explicit session ID.

### host.go

- `func (p HostRegisterParams) Validate() error` — Validate checks the host identity and optional parent identity.
- `func (r HostRegisterResult) Validate() error` — Validate checks a granted lease when registration succeeded.
- `func (p HostHeartbeatParams) Validate() error` — Validate checks the writer identity and optional status vocabulary.
- `func (r HostHeartbeatResult) Validate() error` — Validate checks that a successful heartbeat renewed a valid lease.

### host_contract_test.go

- `func TestHostRegisterContractRoundTripAndValidation(t *testing.T)`
- `func TestHostHeartbeatContractRoundTripAndValidation(t *testing.T)`
- `func TestUPIDParseKey(t *testing.T)`
- `func roundTripJSON[T any](t *testing.T, value T, target *T, check func(*T))`
- `func testHostUPID() hub.UPID`
- `func testHostLease(upid hub.UPID, expiresSeconds int) hub.Lease`
- `func TestHostContractJSONTagsStayStable(t *testing.T)`

### hostevents.go

- `func HostEventKinds() []string` — HostEventKinds 返回宿主事件词表。
- `func IsHostEventKind(kind string) bool` — IsHostEventKind 判断种类是否在词表内。
- `func IsTerminalTurnEvent(kind string) bool` — IsTerminalTurnEvent 判断该事件是否标志回合已结束（宿主据此清 in-flight 标记）。
- `func (e HostEvent) Validate() error` — Validate 校验种类与 payload 形状。
- `func WithTurnDotContext(ctx context.Context, dot *DotTurnContext) context.Context` — WithTurnDotContext 把本次回合的 Dot 渠道上下文放进 ctx（host.deliver 边界注入；
- `func TurnDotContextFromContext(ctx context.Context) *DotTurnContext` — TurnDotContextFromContext 读回回合的 Dot 渠道上下文（没有 = nil = 缺席）。
- `func WithTurnSpeaker(ctx context.Context, dotID string) context.Context` — WithTurnSpeaker 把本次回合的人设主体放进 ctx（宿主 persona 层注入）。
- `func TurnSpeakerFromContext(ctx context.Context) string` — TurnSpeakerFromContext 读回回合的人设主体（没有 = "" = 缺席）。

### hub_test.go

- `func startedAt(second int) time.Time`
- `func startedAtPtr(second int) *time.Time` — startedAtPtr 是 `SubsessionSummary.UpdatedAt`（`*time.Time`）的测试夹具：
- `func validUPID() hub.UPID`
- `func TestUPIDUniquenessIsFourSegment(t *testing.T)` — 判据 1：UPID 四段联合唯一——同 PID 不同 StartedAt 视为不同 UPID。
- `func TestHubUPIDValidateRejectsMissingBootID(t *testing.T)` — 判据 2：HubUPID 缺 BootID 时校验函数返回错误。
- `func TestDecodeFrameIgnoresUnknownFields(t *testing.T)` — 判据 3 前半：反序列化未知字段被忽略且不失败。
- `func TestDecodeFrameRejectsUnknownMethod(t *testing.T)` — 判据 3 后半：未知 method 返回显式错误，不得静默成功。
- `func TestErrorCodesMatchSpecTable(t *testing.T)` — 判据 4：13 个错误码齐全且与 §3 逐字一致（表驱动）。
- `func TestFrameJSONLRoundTrip(t *testing.T)` — 判据 5：JSONL 编解码往返一致（含 UTF-8 中文与 64KB 长字段）。
- `func TestMethodTablesMatchSpec(t *testing.T)` — 判据 6 的契约侧：方法表逐字对应 §3 的四张表。
- `func TestSessionEntryVocabularyAndValidation(t *testing.T)` — 词表：状态机六态 + 决策 D14 五条 busy 理由。
- `func TestLeaseValidation(t *testing.T)` — 判据 6 的契约侧：Lease 自身一致（同源、epoch 对齐、到期判定）。
- `func TestSubsessionIdentityValidate(t *testing.T)` — 判据 C：身份段**全空合法**（老宿主只发 sub_id），非法形状显式报错。
- `func TestHostSubsessionParamsValidate(t *testing.T)` — 判据 D：`host.subsession.spawned/exited` 的载荷——upid 必填，sub 可整段缺席。
- `func TestSubagentListShapes(t *testing.T)` — 判据 G：`execution.subagent_list` 参数/回执——空列表合法，坏摘要显式报错。
- `func TestSessionEntrySubsessionProjection(t *testing.T)` — 判据 H：索引行的 `subsessions` 是可选投影——空 = 老数据必须合法，
- `func TestSubsessionSummaryUpdatedAtOmitsNilKey(t *testing.T)` — 判据 I（v6，`wi-m5-version`）：`SubsessionSummary.UpdatedAt` 是 `*time.Time`——
- `func TestSessionEntryCloneCopiesSubsessionUpdatedAt(t *testing.T)` — 判据 J（v6）：`SessionEntry.Clone` 对指针字段也必须是深拷贝——clone 与原行不许
- `func TestWriteFrameMatchesEncodeFrameAndEnforcesMaxSize(t *testing.T)`
- `func TestMethodDirectionLookupZeroAllocAndMutationSafe(t *testing.T)`

### identity.go

- `func (u UPID) Normalize() UPID` — Normalize 把 StartedAt 归一到 UTC，使 UPID 可安全用作 map 键。
- `func (u UPID) IsZero() bool` — IsZero 判断是否是未经赋值的空身份。
- `func (u UPID) Validate() error` — Validate 校验四段均已赋值。Epoch 允许为 0（首个宿主由 store 分配，契约不代管）。
- `func (u UPID) Equal(other UPID) bool` — Equal 按四段比较（StartedAt 用 Time.Equal，避免 Location/单调时钟干扰）。
- `func (u UPID) Key() string` — Key 是 UPID 的规范化字符串键（UTC + RFC3339Nano），供日志与跨进程索引使用。
- `func ParseKey(key string) (UPID, error)` — ParseKey parses the canonical four-segment form produced by UPID.Key.
- `func SessionIDFromKey(key string) (string, bool)` — SessionIDFromKey returns the session ID only when the whole key is valid.
- `func (u UPID) String() string` — String 是展示格式 `<sid8>-e<epoch>-p<pid>-<startedAt>`（设计 §3.4）；
- `func ShortSessionID(sessionID string) string` — ShortSessionID 取会话 ID 前 8 个字符（展示用）。
- `func (h HubUPID) Validate() error` — Validate 校验五段；BootID 与 ProtoVersion 缺一即显式拒绝，不静默降级。
- `func (h HubUPID) Equal(other HubUPID) bool` — Equal 按五段比较。
- `func (h HubUPID) Key() string` — Key 是 HubUPID 的规范化字符串键。
- `func (l Lease) IsZero() bool` — IsZero 判断是否未持有租约。
- `func (l Lease) Validate() error` — Validate 校验租约自身一致：会话与 epoch 必须与 UPID 同源，到期时间必须存在。
- `func (l Lease) Expired(now time.Time) bool` — Expired 判断在给定时刻是否已过期（零值租约视为过期）。
- `func (l Lease) Holds(upid UPID) bool` — Holds 判断租约是否正是这条 UPID 的租约（会话 + epoch + 四段全等）。

### input_index_test.go

- `func TestSessionInputIndexParamsRoundTrip(t *testing.T)` — TestSessionInputIndexParamsRoundTrip 钉住 v32 的参数形状与校验：
- `func TestSessionInputIndexMethodRegistered(t *testing.T)` — TestSessionInputIndexMethodRegistered 钉住方法名身份与方向。
- `func TestSessionInputIndexResultShapeRoundTrip(t *testing.T)` — TestSessionInputIndexResultShapeRoundTrip 钉住回执直接复用 protocol 形状：

### invoke.go

- `func (p HostInvokeParams) Validate() error` — Validate 只检查"这条调用有没有说自己要调谁"。

### lease_test.go

- `func TestLeaseTimingContract(t *testing.T)`

### lineage_retired_test.go

- `func TestV33LineageFieldsAreRetired(t *testing.T)`
- `func TestSessionCreateParamsCarryChildLaunch(t *testing.T)`
- `func TestSubagentListEntriesCarryBoardFields(t *testing.T)` — TestSubagentListEntriesCarryBoardFields —— `execution.subagent_list` 的条目要喂得上 board：
- `func TestProtoVersionIs35(t *testing.T)`
- `func TestFramesWithRetiredKeysStillDecode(t *testing.T)` — TestFramesWithRetiredKeysStillDecode —— 旧键在解码时被**忽略**而不是报错：v33 的帧
- `func TestSessionStatusPendingExists(t *testing.T)` — TestSessionStatusPendingExists —— 「等待下级的上级是 pending」这句事实要有词可落；
- `func jsonInt(value int) string`

### methods.go

- `func buildMethodDirectionIndex() map[string]MethodDirection`
- `func DriverToBoardMethods() []string` — DriverToBoardMethods 返回驱动 → 板的全部方法（§3 表二）。
- `func BoardToDriverMethods() []string` — BoardToDriverMethods 返回板 → 驱动的全部推送方法（§3 表二右列）。
- `func HostToBoardMethods() []string` — HostToBoardMethods 返回宿主 → 板的全部方法（§3 表三）。
- `func BoardToHostMethods() []string` — BoardToHostMethods 返回板 → 宿主的全部方法（§3 表四）。
- `func MethodsByDirection(direction MethodDirection) []string` — MethodsByDirection 返回某个方向的全部方法；未知方向返回 nil。
- `func MethodDirectionOf(method string) (MethodDirection, bool)` — MethodDirectionOf 查方法所属方向；未知方法返回 false（调用方必须显式拒绝）。
- `func IsKnownMethod(method string) bool` — IsKnownMethod 判断方法名是否在契约方法表内。

### orphan.go

- `func (b OrphanBasis) Reason() string` — Reason 把依据折成一句给人看的话（不是新事实，只是同一份事实的可读形式）。
- `func emptyAsUnknown(value string) string`
- `func (p OrphanDisposeParams) Validate() error` — Validate 校验参数：缺会话/决策点、未知处置结论一律显式拒绝。
- `func OrphanApprovals(sessions []SessionApprovals, live []UPID, now time.Time) []OrphanApproval` — OrphanApprovals 是**纯函数**：从"盘上还开着的审批"与"板侧活宿主表"里挑出孤儿。
- `func openerHostDown(approval OpenApproval, hosts []UPID) (bool, string)` — openerHostDown 判定开卡宿主是否已经不在活宿主表里，同时给出活宿主的展示标签。
- `func hostLabel(upid *UPID) string`

### orphan_test.go

- `func orphanUpid(sessionID string, epoch uint64, pid int) hub.UPID`
- `func openApprovalWith(decisionID string, at time.Time, opener *hub.UPID, epoch uint64) hub.OpenApproval`
- `func TestOrphanApprovalsNeedsBothFacts(t *testing.T)` — TestOrphanApprovalsNeedsBothFacts —— 开卡宿主还活着时**不是**孤儿。
- `func TestOrphanApprovalsNeverExpiresByAge(t *testing.T)` — TestOrphanApprovalsNeverExpiresByAge —— 时间不参与判定（第五条的机械证明）。
- `func TestOrphanApprovalsLegacyEpochOnly(t *testing.T)` — TestOrphanApprovalsLegacyEpochOnly —— 老数据没有 host_upid 时按期号判，判据仍可核对。
- `func TestOpenBusyFactsHonorsHumanDisposal(t *testing.T)` — TestOpenBusyFactsHonorsHumanDisposal —— 作废让卡消失、重新挂上只做认领标记。
- `func TestOrphanDisposeParamsValidate(t *testing.T)` — TestOrphanDisposeParamsValidate —— 缺会话/缺决策点/未知处置结论一律显式拒绝。
- `func mustJSON(t *testing.T, value any) json.RawMessage`

### policy.go

- `func (p PolicyParams) Validate() error`

### policy_ops_test.go

- `func TestPolicyParamsAcceptsPluginsReload(t *testing.T)` — TestPolicyParamsAcceptsPluginsReload 钉住新 op 的**线上可见性**：

### queue.go

- `func (p QueueReorderParams) Validate() error`
- `func (p QueueRecallParams) Validate() error`
- `func (p QueueCommitParams) Validate() error` — Validate 钉住整批提交的四条入参判据：会话非空、批次非空、每条 client_msg_id 与
- `func (p MessageEditParams) Validate() error`
- `func (p HistorySearchParams) Validate() error`
- `func ConversationRouteSessionID(ref dto.ConversationSessionRef) (string, error)` — ConversationRouteSessionID selects the sessiond that owns the conversation
- `func (p ConversationViewParams) Validate() error`
- `func (p ConversationChatParams) Validate() error`
- `func (p ConversationRecoverParams) Validate() error`

### queue_test.go

- `func validQueueCommitParams() hub.QueueCommitParams`
- `func TestQueueCommitParamsValidateAcceptsWellFormedBatch(t *testing.T)`
- `func TestQueueCommitParamsValidateRejectsMalformedBatch(t *testing.T)`
- `func TestQueueCommitResultCarriesReceipt(t *testing.T)` — 回执形状：是否接受 / 实际入队条数 / 被幂等跳过的条数 / 会话 id。

### read.go

- `func (p SessionSnapshotParams) Validate() error` — Validate 校验参数（空会话号与负数上限一律显式拒绝）。
- `func (p SessionHistoryParams) Validate() error` — Validate 校验参数。
- `func (p SessionInputIndexParams) Validate() error` — Validate 校验参数（空会话号显式拒绝，不静默成空索引）。
- `func (p InteractionAnswerParams) Validate() error` — Validate 校验参数。
- `func NormalizeReadLimit(limit, windowSize int) int` — NormalizeReadLimit 把驱动给的上限收敛到板子的窗口口径。

### read_test.go

- `func TestProtoVersionRejectsOldClientsWithVersionUnsupported(t *testing.T)` — 判据 4（契约侧，wi-p5-approval-truth → wi-p5-orphan → wi-m5-version）：
- `func oldProtoVersions(current int) []int` — oldProtoVersions 给出"必须被拒"的全部历史版本（1..current-1，升序）。
- `func TestApprovalPayloadCarriesProposalVerbatim(t *testing.T)` — 判据（wi-p5-proposal）：`InteractionView.proposal` 是**原样透传**——板子不解析、
- `func TestApprovalPayloadCarriesProjectionThroughReplay(t *testing.T)` — 判据 3（契约侧）：审批事实的载荷能带**可读投影**，并且重放扫描能把它折回来。
- `func TestReadMethodsAreKnownDriverToBoard(t *testing.T)` — 判据 5（契约侧）：两个新方法是驱动→板的已知方法，且方向查询一致。
- `func TestNormalizeReadLimitFollowsWindow(t *testing.T)` — 窗口口径只有一处：NormalizeReadLimit 只做收敛，不引入第二个默认值。
- `func TestReadParamsValidateRejectsEmptyCoordinates(t *testing.T)` — 参数校验：空会话号 / 空交互号 / 空选项一律显式拒绝（不得"默认同意"）。
- `func TestReadFramesRoundTrip(t *testing.T)` — 帧往返：三个方法的请求/回执都能过 JSONL（含待决项与行身份）。

### resolve.go

- `func (p HostResolveParams) Validate() error` — Validate 校验下行参数（缺 upid / decision_id / option_id 一律拒绝）。

### sessionid.go

- `func IsDerivedSessionID(sessionID string) bool` — IsDerivedSessionID reports whether sessionID is an execution-only session
- `func isRootHubSessionID(id string) bool`
- `func allHubSessionHex(value string) bool`
- `func allHubSessionLetters(value string) bool`
- `func allHubSessionDigits(value string) bool`

### sessionid_test.go

- `func TestDerivedSessionIDVocabulary(t *testing.T)`

### shutdown.go

- `func (p BoardShutdownParams) Normalized() (BoardShutdownParams, bool)` — Normalized 归一化请求，并对词表外的 mode 显式失败（不把未知口径当 drain）。

### subsession.go

- `func SubsessionKinds() []string` — SubsessionKinds 返回全部合法子进程种类。
- `func IsKnownSubsessionKind(kind string) bool` — IsKnownSubsessionKind 判断 kind 是否在词表内（空串另行放行：老宿主不带 = 未知，不是错）。
- `func SubsessionStates() []string` — SubsessionStates 返回全部合法运行态。
- `func IsKnownSubsessionState(state string) bool` — IsKnownSubsessionState 判断 state 是否在词表内（空串 = 尚未上报，不是错）。
- `func (i SubsessionIdentity) IsZero() bool` — IsZero 判断身份是否整段缺席（hub 见它为空只跳过"登记子进程"，计数照旧，§3.2）。
- `func (i SubsessionIdentity) Validate() error` — Validate 校验身份段：**全空合法**；给了哪个字段就校验哪个字段的形状。
- `func (p HostSubsessionParams) Validate() error` — Validate 校验：父宿主身份必填且四段齐全；身份段可整段缺席（老宿主）。
- `func (p SubagentListParams) Validate() error` — Validate 校验列表参数：会话 ID 必填（空 = 让板子猜"全部会话"，这条读面没有那个语义）。
- `func (r SubagentListResult) Validate() error` — Validate 校验列表回执：会话 ID 必填，每一条摘要自身必须合法。
- `func (s SubsessionSummary) Validate() error` — Validate 校验摘要：`sub_id` 必填（没有它就无法去重、无法按 id 移除），

### timeline.go

- `func OpenTurns(events []JournalEvent) []OpenTurn` — OpenTurns 从时间线里挑出没有结局的回合，按 started 的 seq 升序。
- `func decodeTurnStarted(payload json.RawMessage) TurnStartedPayload` — decodeTurnStarted 解 turn.started 的载荷；坏 JSON 当"没有归属信息"，不静默丢弃这一轮。
- `func decodeTurnID(payload json.RawMessage) string` — decodeTurnID 取一条终止事件的 turn_id（解不出来返回空串，与"没记 turn_id"同一处理）。
- `func (f BusyFacts) Empty() bool` — Empty 报告这次扫描是否没有留下任何未结案事实。
- `func OpenBusyFacts(events []JournalEvent) BusyFacts` — OpenBusyFacts 从会话时间线重建"未结案的 busy 事实"。
- `func decodeApprovalPayload(payload json.RawMessage) ApprovalEventPayload` — decodeApprovalPayload 解一条审批载荷（解不出来返回零值 = 这条事实没有身份，
- `func decodeDecisionID(payload json.RawMessage) string` — decodeDecisionID 取审批载荷里的 decision_id（解不出来返回空串 = 这条事实没有身份，
- `func decodeHandle(payload json.RawMessage) string` — decodeHandle 取作业载荷里的句柄。

### timeline_busy_test.go

- `func busyEvent(seq uint64, kind string, payload any) JournalEvent`
- `func TestOpenBusyFactsFoldsApprovalsAndJobs(t *testing.T)` — TestOpenBusyFactsFoldsApprovalsAndJobs —— 开/关成对折叠，只留未结案的那些。
- `func TestOpenBusyFactsIsOrderIndependentAndIdempotent(t *testing.T)` — TestOpenBusyFactsIsOrderIndependentAndIdempotent —— 乱序（按 Seq 排序后扫）与重复
- `func TestOpenBusyFactsIgnoresNonBusyKinds(t *testing.T)` — TestOpenBusyFactsIgnoresNonBusyKinds —— 回合事件不产生 busy 事实：
- `func TestHostEventKindsIncludesBusyFacts(t *testing.T)` — TestHostEventKindsIncludesBusyFacts —— 词表是封闭的：busy 事实的 kind 必须在册，

### tool_record_reads.go

- `func (p ToolRecordParams) Validate() error`
- `func (p ReferenceToolResultParams) Validate() error`
- `func (p RoleSessionReadParams) Validate() error`

### version_history_test.go

- `func parseVersionHistory(t *testing.T, src string) []versionEntry` — parseVersionHistory 从 version.go 的注释里抽出全部 `- vN` 条目（按出现顺序）。
- `func TestVersionHistoryIsSingleTruth(t *testing.T)` — TestVersionHistoryIsSingleTruth 钉住"协议版本只有一个版本事实"，三条一起：

### workspace_write.go

- `func (p WorkspaceWriteParams) Validate() error`
- `func (p MediaAttachParams) Validate() error`
- `func (p MediaResolveParams) Validate() error`
- `func (p MediaReadParams) Validate() error`
- `func (p WorkItemParams) Validate() error`
- `func (p ScheduleParams) Validate() error`
