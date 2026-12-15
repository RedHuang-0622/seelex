// Package context_runtime owns provider context assembly and control:
// token budgeting, compaction, result-refs, provider-cache normalization and
// recoverable provider interruption. The Coordinator reads task/session/
// prompt/view capabilities only through consumer-declared ports injected by
// the composition root.
package context_runtime

import (
	"context"
	"errors"

	"github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/kernel/session"
	"github.com/RedHuang-0622/seelex/kernel/state"
	"github.com/RedHuang-0622/seelex/kernel/task"
)

// TaskPort 是 context 域对 task 域的窄端口。
type TaskPort interface {
	ActivePlanProjectionLocked() *model.ActivePlanProjection
	ActivePlanProjectionLockedFor(sessionID string) *model.ActivePlanProjection
	BuildTaskCheckpointLocked(*task_context.TaskExecutionState) model.TaskCheckpoint
	RecordContextCompactionLocked(string, model.ContextCompaction) bool
	StoreToolResultLocked(string, string) model.StoredToolResult
	StoreToolResultForLocked(string, string, string) model.StoredToolResult
	CountTranscriptEvent(model.TranscriptEvent) int
	CurrentTaskExecution() *task_context.TaskExecutionState
	CurrentTaskExecutionFor(sessionID string) *task_context.TaskExecutionState
	// LastContextCompactionFor 取"最后一次上下文压缩记录"的**副本**：活状态
	// （CurrentTaskExecutionFor 返回的指针）在锁外读字段会与记录写入撞车（-race 实测），
	// 读"最后一次记录"这一类字段走这里。
	LastContextCompactionFor(sessionID string) (model.ContextCompaction, bool)
	// BeginSessionContextMaintenanceLocked 为没有在飞回合的会话（冷加载、刚
	// 清空）打开会话级上下文维护身份，返回该身份；空串 = 没拿到（已有在飞
	// 回合），调用方必须按既有纪元路径处理。调用方持有 Core.ViewMu。
	BeginSessionContextMaintenanceLocked(sessionID string) string
	// EndSessionContextMaintenanceLocked 撤销维护身份，保留压缩产生的上下文
	// 状态（版本/压缩记录/checkpoint）。调用方持有 Core.ViewMu。
	EndSessionContextMaintenanceLocked(sessionID, requestID string)
	Transcript() []model.TranscriptEvent
	TranscriptFor(sessionID string) []model.TranscriptEvent
	TranscriptLenFor(sessionID string) int
	TranscriptSeqAtFor(sessionID string, index int) (uint64, bool)
	RememberCheckpointLocked(model.TaskCheckpoint)
	ResultRefsByCallID() map[string]string
	ResultRefsByCallIDFor(sessionID string) map[string]string
	TokenCounterName() string
	CountRequestTokens(string, []contract.EngineMessage, string, []model.Tool) int
	// CountFixedTokens 只计固定装配（引擎级 system 前缀 + 工具 schema）：压缩
	// 动不了它，因此不进压缩阀门，只由物理窗口兜底约束。
	CountFixedTokens(string, []model.Tool) int
	// CountStreamTokens 只计阀门管辖的对话流（历史协议单元 + 当轮输入）。
	CountStreamTokens([]contract.EngineMessage, string) int
	CountTextTokens(string) int
	PlanStack() []model.SessionPlanFrame
	PlanStackFor(sessionID string) []model.SessionPlanFrame
	ActivePlanID() string
	ActivePlanIDFor(sessionID string) string
	SessionIDForRequest(requestID string) string
	RecordContextControlFailure(requestID string, err error)
	TakeContextControlFailure(requestID string) error
}

// SessionPort 是 context 域对会话域的窄端口（压缩 checkpoint 落盘）。
type SessionPort interface {
	// PersistCurrentSession 在显式 location（workspace 键）下持久化指定
	// 会话（阶段 0：压缩 checkpoint 落盘按会话键，不依赖全局写作用域）。
	PersistCurrentSession(session_runtime.Location, string) error
}

// PromptPort 是 context 域对 prompt 域的窄端口。
type PromptPort interface {
	SystemPromptForActiveTaskLocked() string
	// SystemPromptForActiveTaskLockedFor 返回指定会话活跃任务 system prompt
	// （多会话并行）。
	SystemPromptForActiveTaskLockedFor(sessionID string) string
}

// ViewPort 是 Snapshot revision bump 窄接口。
type ViewPort interface {
	BumpLocked() uint64
}

// HistoryPort 是 provider 缓存归一化窄接口（sessionID 指明目标会话）。
type HistoryPort interface {
	PrepareProviderHistoryFor(sessionID string) error
}

// CompactionIndexRequest 是一次「把装配层压缩产出的帧推进会话压缩栈」的入参：
// 全部是压缩那一刻已经在手的事实，不含任何需要接收方重算的量。
//
// 为什么区间只给 EventSeq / MessageID 而不给单元下标：装配层手里的权威事实就是
// EventSeq（TranscriptPrefixRange 的产物），而"单元下标"属于持久化事件流的空间
// （store.CompleteEventUnits 会跳过孤儿 tool 与未知角色，因此两者不是减法
// 关系）。让接收方或检索侧按 Seq 反查，才不会出现第二个单元空间生产者
// （见 seelexctx/search 的 eventSeqUnitRange）。
type CompactionIndexRequest struct {
	// Overflow 是被折出保留窗口的完整协议单元原文（wire 素材，按序）。
	Overflow []contract.EngineMessage
	// UnitCount 是 Overflow 里的完整协议单元数（0 → 由接收方切分推导）。
	UnitCount int
	// ReplayHistory 是**上一次真实请求的历史字节**（前缀重放素材）。它与
	// SystemPrompt/Tools 一起决定重放请求能否命中 provider 前缀缓存；必须来自
	// 产出该请求的同一条装配路径，不能从事件流重拼（seelexctx/replay.go 的
	// 字节级一致性契约）。空 → 接收方走本地确定性压缩，不消耗模型 token。
	ReplayHistory []contract.EngineMessage
	// EventFrom/EventTo 是被折区间的 transcript 事件序号（含端点；0 = 无边界可记）。
	EventFrom uint64
	EventTo   uint64
	// MessageFrom/MessageTo 是被折区间的 UI 消息号（可空）。
	MessageFrom string
	MessageTo   string
	// PrecomputedSummary 是调用方**在压缩之前**已经拿到的模型读后感（前缀重放
	// 厚摘要）。非空 → 接收方直接把它当本次压缩的 Chapter 2，不再调用模型：同一
	// 份重放素材、同一次压缩只该有一次模型调用，而「这次到底有没有读后感」必须
	// 在改写上下文之前就知道（见 compactionReadbackProbe）。
	//
	// 语义是 **Chapter 2 正文**：读数闸回执天然带整份两章节摘要，交到这里之前按
	// Chapter2Body 归一化（assemble.ReadbackCompactionSummary 已经在出口一侧
	// 对齐）。整份摘要当正文用会让帧出现双重标题，且再读回来时正文被裁成空。
	PrecomputedSummary string
	// PrecomputedSummarySource 是上面那份读后感的来源（replay | local；空 →
	// 按 replay）。PrecomputedSummaryNote 是"它为什么不是模型读后感"（空 = 是模型
	// 读后感）。两者与正文一起交下去：预读落在本地确定性压缩上时，帧要如实写
	// local + 那条原因，而不是盖成 replay 再把原因丢掉——那正是「压缩看起来成功、
	// 帧却是空骨架、模型为什么没被叫到又查不到」的成因。
	PrecomputedSummarySource string
	PrecomputedSummaryNote   string
	// RequestID 是触发这次压缩的回合标识（可空；冷加载维护身份也带前缀标识）。
	RequestID string
}

// CompactionIndexReceipt.SummarySource 的协议字面量：只有 replay 才是**一次成功
// 的模型回读**，local 是本地确定性压缩（拿不到模型读后感）。装配层据此决定这次
// 压缩要不要改写 agent 的上下文（见 compactionReadbackProbe 的注释）。
const (
	CompactionSummarySourceReplay = "replay"
	CompactionSummarySourceLocal  = "local"
)

// CompactionIndexReceipt 是推帧的回执。
type CompactionIndexReceipt struct {
	// SegmentID 是栈帧标识（read_compressed_turn 的必选入参、快照记录与栈帧的
	// 互链键）。空 = 没有推成帧。
	SegmentID string
	// Summary 是栈帧的两章节摘要正文（Markdown 读后感）。帧正文**原样嵌入**它，
	// 绝不另写一份——两份措辞会漂移，而栈帧才是权威。
	Summary string
	// SummarySource 是摘要来源：replay（前缀重放厚摘要）| local（本地确定性压缩）。
	// 它是"重放到底成没成"的唯一证据：两次尝试都失败会静默落回 local。
	SummarySource string
	// SummaryNote 说明"这次为什么没有模型摘要"（空 = 有模型摘要）。local 有三种
	// 来路（开关关闭 / 无重放素材 / 重放调用失败，后者还带真实报错），只有
	// summary_source 一个标记读不出是哪一种；这份 note 由压缩 DAG 记下、经栈帧证据
	// 带上来，最终写进帧正文，让帧自己回答"模型为什么没被叫到"。
	SummaryNote string
}

// ErrCompactionIndexUnavailable 表示索引面不可用（Runtime 缺失或未装配压缩栈）。
// 它是**降级**信号而非故障：调用方据此把 SegmentID 留空、门禁 Detail 记明原因，
// 压缩与请求照常。
var ErrCompactionIndexUnavailable = errors.New("context_runtime: compaction index is unavailable")

// CompactionIndexPort 是「压缩帧进会话压缩栈」的**窄可选**能力。
//
// 刻意做成可选（调用方类型断言探测，照 task_context.ContextBudgetFor 对
// contextLimitProvider 的既有姿势），而不是加进 contract.RuntimePort：加进大接口
// 会迫使每一个 fake/harness 都实现它，而断言失败时的正确行为本来就是"不索引"——
// 压缩照样成立、请求照样发出，只是少了检索入口。降级方向天然安全，因此不必
// 把它变成所有实现方的义务。
//
// 实现方必须自己处理压缩栈的链锚点校验（非首帧的 PrevSegmentID / PrevRequestFrom /
// PrevRequestTo 必须与栈顶逐一相等，见 store.PushCompact），调用方不代劳。
type CompactionIndexPort interface {
	// PushCompactionFrame 生成并压入一帧，返回回执。error 时调用方只记日志、
	// 不中断装配：索引缺失是降级，不是错误。
	PushCompactionFrame(ctx context.Context, sessionID string, request CompactionIndexRequest) (CompactionIndexReceipt, error)
}

// SessionLocator 是「会话 → 持久化定位」的只读窄能力（可选：调用方类型断言
// 探测，与 CompactionIndexPort 同一姿势；会话域 Coordinator 天然实现它）。
//
// 它存在的唯一理由是：会话级落盘键必须由**会话域**回答（绑定优先 + 按"数据
// 实际所在"遍历已知项目），而不是由 context 域按活跃视图猜。ok=false 表示
// 归属不明——压缩 checkpoint 必须**放弃落盘**，不得拿视图项目/默认项目顶上。
type SessionLocator interface {
	LocateSessionResolved(sessionID string) (session_runtime.Location, bool)
}

// CompactionGatePort 是异步压缩制备与显式压缩的互斥窄端口（消费方
// context_runtime 定义；实现是 application/conversation/context 的
// CompactionGate，composition root 注入）。gate 内部自取 Core.ViewMu，
// 调用点不得持锁（与显式路径同一锁纪律）。
//
// 双身份语义（v2 精校修正 #4）：gate 维护「显式压缩」与「异步制备」两个
// 身份——显式身份触发回合启动避让（turn_start 的 IsCompactingLocked），
// 异步身份不触发（D5 无感：Phase A 期间用户回合照常提交）；显式 Acquire
// 等待两类身份都空闲（防双份摘要 LLM），异步 TryAcquire 只要求显式空闲
// （D4：拿不到 → 本次不启动，下回合收尾再判）。
type CompactionGatePort interface {
	// TryAcquireAsyncCompaction 非阻塞申请异步制备身份：false = 显式压缩
	// 正占用（本次不启动）。
	TryAcquireAsyncCompaction(sessionID string) bool
	// ReleaseAsyncCompaction 释放异步制备身份并唤醒显式等待者。
	ReleaseAsyncCompaction(sessionID string)
	// ExplicitCompactionBusy 报告显式压缩是否正占用该会话（兑换前校验用）。
	ExplicitCompactionBusy(sessionID string) bool
}

// Deps 是 context_runtime 的装配输入。
type Deps struct {
	Core     *state.Core
	Tasks    TaskPort
	Sessions SessionPort
	Prompts  PromptPort
	View     ViewPort
	History  HistoryPort
	// CompactionIndex 是「压缩帧进会话压缩栈」的注入口（见 CompactionIndexPort）。
	// nil = 索引面未装配：压缩与本次请求照常成立，只是不推栈，帧正文与门禁如实
	// 写明"索引面未启用"，检索回读那一跳因此缺席。装配根源包在装配期用类型断言
	// 探测 Runtime 是否实现该窄接口（见 application/assembly/service_assembler.go）——
	// 探测失败的正确行为本来就是"不索引"，不该强迫每个 fake/harness 长出空方法。
	CompactionIndex CompactionIndexPort
	// WorkTableTraceBlock 返回打点表标记块（work_table 域；请求尾部只读
	// 注入）。sessionID 指明正在组装执行上下文的会话：打点必须取自该会话
	// 自己的 task scope，多会话并行时后台会话不得看到活跃会话的打点。
	WorkTableTraceBlock func(sessionID string) string
	// EnvironmentTraceBlock 返回项目工作环境块（名称、local/ssh 与地址）。
	// 它追加在当前输入之后，避免高频变化的项目配置污染 system 前缀。
	EnvironmentTraceBlock func(sessionID string) string
	// Boards 返回指定会话的 board 快照（work board active 行集，board 粗估
	// 用，见 usage_view.go）。nil = 读面未装配：ContextUsageViewFor 的 board
	// 段诚实缺席，不产出零值占位。
	Boards func(sessionID string) []model.BoardSnapshot
	// CompactionGate 是异步压缩制备与显式压缩的互斥端口（见
	// CompactionGatePort）。nil = 未装配：异步压缩整条通道不启用（回合收尾
	// 触发与边界兑换都直接跳过），同步压缩与显式 /compact 照常。
	CompactionGate CompactionGatePort
}
