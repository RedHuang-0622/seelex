package hub

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// 本文件是 P2（`wi-p2-host`）的宿主面形状：宿主把回合事实 append 给板，
// 板落盘后再扇出给观察者；板把 turn.on 翻译成 host.deliver 下发给宿主。
//
// 为什么形状放在 contract：两侧（sessiond 与 hub）各自编解码同一份结构，
// 只要有一侧自己写一份，字段名与语义就会漂——漂了以后表现为"事件收得到但
// 时间线断了"，属于最难查的一类故障。

// 宿主事件种类（放进 `event` 推送的 payload.kind）。
//
// 只列 P2 真正会产生的几种。词表是**封闭**的：未知种类显式拒绝，
// 因为"推了一条没人认识的 kind"等于让驱动静默丢事件。
const (
	// HostEventTurnStarted：回合开始（真实起止以它为准，accepted 只是受理，D16）。
	HostEventTurnStarted = "turn.started"
	// HostEventItemDelta：回合内的一条增量（模型输出片段）。
	HostEventItemDelta = "item.delta"
	// HostEventTurnCompleted：回合正常结束。
	HostEventTurnCompleted = "turn.completed"
	// HostEventTurnInterrupted：回合被中断（host.interrupt 或 drain 到点）。
	HostEventTurnInterrupted = "turn.interrupted"
	// HostEventTurnFailed：回合以错误结束（不假装成功）。
	HostEventTurnFailed = "turn.failed"
	// HostEventNotice：宿主的一条给人看的说明（不进回合时间线）。
	HostEventNotice = "notice"
	// HostEventApprovalOpened：一个决策点开始等人（板侧的 awaiting_approval）。
	//
	// 为什么要进事件库：待批审批是**未结案的事实**，只记在 hub 内存里，重启后
	// 那笔待批就凭空消失——人会以为自己错过了什么，或者更糟：板子把仍在等人的
	// 会话当成空闲，LRU 一淘汰就把决策点连同宿主一起收掉。
	HostEventApprovalOpened = "approval.opened"
	// HostEventApprovalClosed：那个决策点结案了（选了哪个选项）。
	HostEventApprovalClosed = "approval.closed"
	// HostEventApprovalVoided：**人**把一笔开着的决策点作废了（孤儿处置，v4 新增）。
	//
	// 为什么不能复用 approval.closed：closed 说的是"人对着选项拍了板"。作废没有
	// 选项——它说的是"这张卡不再算数"。把它记成 closed 就等于替人写了一票
	// （账本上会显示有人同意/拒绝过），这是本仓库最不能犯的错。
	//
	// 为什么必须落盘：作废是**事实**。只清内存的话，hub 一重启，`OpenBusyFacts`
	// 会把这张卡从盘上折回来，作废过的决策点复活——人以为自己处理过，实际没有。
	HostEventApprovalVoided = "approval.voided"
	// HostEventApprovalReattached：**人**把一笔孤儿审批重新挂上了（v4 新增）。
	//
	// 语义是"它仍有效、继续等人拍板"，与 voided 相反：卡片留在板上、会话继续被
	// awaiting_approval 挡住。记这条的作用是让"人已经认领过这张卡"成为跨重启的
	// 事实——否则重启后它又会被当成无主的孤儿，等于让同一个人重复处置同一张卡。
	HostEventApprovalReattached = "approval.reattached"
	// HostEventJobStarted：一个后台作业起跑（板侧的 background_jobs）。
	//
	// 心跳里的 busy_reasons 是**快照**，10s 一次：短于一个心跳周期的作业在控制板上
	// 完全看不见。作业的起/止走事件（先落盘、再推），于是它既立刻可见，也能从盘上重建。
	HostEventJobStarted = "job.started"
	// HostEventJobFinished：那个后台作业收口（终态由执行体判定，不按墙钟猜）。
	HostEventJobFinished = "job.finished"
	// HostEventApplication：会话执行体把应用层事件转发给板。
	//
	// 宿主协议已有的 turn.* / item.* 是**传输级**事实；应用层还需要
	// message.added、tool.started/completed、subagent.*、team.* 等语义事件。
	// 用一层明确 envelope 承载，避免把两套词表混在同一个 kind 命名空间里。
	HostEventApplication = "application.event"
	// HostEventSessionStatus：宿主上报一次会话聊天态观察，由 hub 的**唯一账本**
	// 执行转换判据并落盘（2026-12-10 状态事实 owner 收口）。
	//
	// 为什么不放在 `application.event` 里：它不是应用层语义事件，而是**观察面事实**
	// 的上报（"我观察到 running/active/failure"）；板必须消费它（更新账本），而不是
	// 原样扇出给驱动。混进应用事件词表会让"板消费"与"板转发"两种语义长成同一种。
	HostEventSessionStatus = "session.status"
	// HostEventSessionViewed：用户打开了该会话（清未读；**不清**模型原因失败）。
	HostEventSessionViewed = "session.status.viewed"
	// HostEventSessionForget：会话被删除（账本墓碑；删除即清绿点/红点）。
	HostEventSessionForget = "session.status.forget"
)

// SessionStatusObservation 是 `session.status` 的载荷：一次**观察**，不是结论。
//
// 结论（未读只在该转换上打标、running 清除失败分类、视图会话不标未读）由 hub 的
// `store/sessionstatus.Table.NoteChat` 判；宿主只报它亲眼看到的四格。
// SessionID 不在载荷里：写权租约按会话授予，板用 `upid.session_id` 作为唯一键
// （一个宿主进程只承载它自己的会话，跨会话上报在 LiveBridge 处就被丢弃）。
type SessionStatusObservation struct {
	// Running 是权威 ChatState 的回合运行态。
	Running bool `json:"running"`
	// Active 报告观察时刻该会话是不是宿主的视图会话（true = 人就在看它，不标未读）。
	Active bool `json:"active,omitempty"`
	// FailureKind 是宿主对终态错误的"模型原因"分类（空 = 不是模型原因 / 还没失败）。
	FailureKind string `json:"failure_kind,omitempty"`
}

// HostEventKinds 返回宿主事件词表。
//
// 前六种是回合时间线；中间七种是 **busy 事实**（决策点与后台作业的起止、以及
// 人对孤儿决策点的处置）；最后三种是**展示状态事实**的上报（hub 消费，不转发）。
// 它们的共同点：都是"盘上必须留下、重启后要能重建"的事实，而不是易失读数。
func HostEventKinds() []string {
	return []string{
		HostEventTurnStarted,
		HostEventItemDelta,
		HostEventTurnCompleted,
		HostEventTurnInterrupted,
		HostEventTurnFailed,
		HostEventNotice,
		HostEventApprovalOpened,
		HostEventApprovalClosed,
		HostEventApprovalVoided,
		HostEventApprovalReattached,
		HostEventJobStarted,
		HostEventJobFinished,
		HostEventApplication,
		HostEventSessionStatus,
		HostEventSessionViewed,
		HostEventSessionForget,
	}
}

// ApplicationEventPayload 是 application.event 的载荷。
//
// Kind/Payload 保留应用层原始事件，只由前端 reducer 解释；宿主和板不复制
// message/tool/team 的业务判据。Revision/RequestID 一并保留，前端仍可按
// 原有快照陈旧规则处理。
type ApplicationEventPayload struct {
	Kind      string          `json:"kind"`
	Revision  uint64          `json:"revision,omitempty"`
	RequestID string          `json:"request_id,omitempty"`
	Payload   json.RawMessage `json:"payload,omitempty"`
}

// ApprovalEventPayload 是 approval.opened / approval.closed 的载荷。
//
// DecisionID 是这笔审批的身份（与 host.approval.open 的 decision_id 同一字面量）：
// 重建靠它把 open 与 close 折成"这一笔还开着 / 已结案"。
type ApprovalEventPayload struct {
	DecisionID string `json:"decision_id"`
	// OptionID 只在结案时出现（板不解释业务，只说"选了哪个"）。
	OptionID string `json:"option_id,omitempty"`
	// Epoch 是上报这件事的那一任宿主（0 = 老数据没记）。
	Epoch uint64 `json:"epoch,omitempty"`
	// Interaction 是这笔决策点的**可读投影**（question/options/risk/tool/preview/
	// timeout），由宿主随 `host.approval.open` 一起报上来（v3 新增，可选）。
	//
	// 为什么要进载荷、而不是只留在板的内存里：待批事实属于"重启后仍要重建"的
	// 事实（wi-p4-busy-durable 已经把它落了盘）。只记 decision_id 时，重放后板上
	// 知道"有一笔审批开着"，却不知道它在问什么、有哪些选项——`session.snapshot`
	// 的 `interaction` 只能为空，人根本拍不了板。带上投影，重启就等于把那张卡
	// 原样放回来。
	//
	// 缺席（老宿主的旧数据）**不是错误**：那时板上只剩"这笔在等人"这个事实，
	// 读面必须如实显示投影缺失，不许自己编一张卡。
	Interaction *InteractionView `json:"interaction,omitempty"`
	// HostUPID 是**开这张卡的那一任宿主**身份（v4 新增，可选；老数据没有）。
	//
	// 孤儿判定必须能指名"谁的卡"：只有 epoch 时，判断"那一任宿主还在不在"
	// 要拿会话当期号去比，而会话可能已经被新宿主接管（epoch+1）——此时
	// "epoch 不等"是推断，不是事实。带上完整 UPID（含 pid + started_at），
	// 才能机械地比对"开卡时那个进程还在不在注册表里"。
	HostUPID *UPID `json:"host_upid,omitempty"`
}

// ApprovalDispositionPayload 是 approval.voided / approval.reattached 的载荷
// （v4 新增：人对孤儿审批的处置事实）。
//
// 为什么不复用 ApprovalEventPayload：那是"宿主上报的一件事"，主体是宿主；这里
// 是"人做出的一个处置"，主体是人。混在一个形状里，审计就得靠 kind 猜谁写的。
type ApprovalDispositionPayload struct {
	DecisionID string `json:"decision_id"`
	// Action 取值见 dto.DecisionDispositions()（void / reattach）。
	Action string `json:"action"`
	// Actor 是拍板处置的人（surface/名字），处置必须记名。
	Actor string `json:"actor,omitempty"`
	// Reason 是人给的处置理由（可空：允许"我已知悉"式处置，但理由列存在）。
	Reason string `json:"reason,omitempty"`
	// LedgerID 是决策账本里那条 orphan_dispose 条目的 ID。
	// 填它是为了让盘面事实与账本**对得上号**：审计能从时间线一步跳到账本行。
	LedgerID string `json:"ledger_id,omitempty"`
}

// JobEventPayload 是 job.started / job.finished 的载荷。
//
// Handle 是作业句柄（与 job_* 的 handle 同一字面量）；Kind/Title 只给读面用
// （"t3 秒的短作业在干什么"），不参与 busy 判定。State/ExitCode/TailSummary 在
// job.finished 时携带执行体判定的终态摘要，供板侧与回填读面消费。
type JobEventPayload struct {
	Handle      string `json:"handle"`
	Kind        string `json:"kind,omitempty"`
	Title       string `json:"title,omitempty"`
	Epoch       uint64 `json:"epoch,omitempty"`
	State       string `json:"state,omitempty"`
	ExitCode    int    `json:"exit_code,omitempty"`
	TailSummary string `json:"tail_summary,omitempty"`
}

// IsHostEventKind 判断种类是否在词表内。
func IsHostEventKind(kind string) bool {
	for _, known := range HostEventKinds() {
		if known == kind {
			return true
		}
	}
	return false
}

// IsTerminalTurnEvent 判断该事件是否标志回合已结束（宿主据此清 in-flight 标记）。
func IsTerminalTurnEvent(kind string) bool {
	switch kind {
	case HostEventTurnCompleted, HostEventTurnInterrupted, HostEventTurnFailed:
		return true
	default:
		return false
	}
}

// HostEvent 是宿主 append 的一条事件（落盘与推送的同一份数据）。
//
// Seq **不在这里**：推送序号由板的扇出器分配（D15），落盘序号由板的
// 事件库分配——两个编号各有主人，宿主不许自带（自带就等于两边各自编号）。
type HostEvent struct {
	Kind    string          `json:"kind"`
	At      time.Time       `json:"at,omitempty"`
	Payload json.RawMessage `json:"payload,omitempty"`
}

// Validate 校验种类与 payload 形状。
func (e HostEvent) Validate() error {
	if !IsHostEventKind(strings.TrimSpace(e.Kind)) {
		return fmt.Errorf("hub: host event kind=%q 不在词表内（%v）", e.Kind, HostEventKinds())
	}
	if len(bytes.TrimSpace(e.Payload)) > 0 && !json.Valid(e.Payload) {
		return fmt.Errorf("hub: host event kind=%q 的 payload 不是合法 JSON", e.Kind)
	}
	return nil
}

// HostAppendParams 是 `host.append` 的参数。
type HostAppendParams struct {
	UPID   UPID        `json:"upid"`
	Events []HostEvent `json:"events"`
}

// HostAppendResult 是 `host.append` 的成功回执。
//
// StoredSeq 是**落盘序号**（事件库里那一行的 seq），与推送 seq 不同源：
// 落盘序号是真相（重启后仍在），推送 seq 是本进程的投递计数（重启从 1 起）。
// 宿主拿到它只用于"确认这一段确实落了盘"，不拿它当推送序号。
type HostAppendResult struct {
	Accepted    int      `json:"accepted"`
	StoredSeq   []uint64 `json:"stored_seq,omitempty"`
	DeliverySeq []uint64 `json:"delivery_seq,omitempty"`
}

// DotTurnContext 是 Dot master 会话一次回合的**渠道上下文**（v26 新增，可选段）。
//
// 为什么挂在 HostInput 而不是 TurnOnParams：turn.on 与 host.deliver 共用 HostInput
// 这一份输入形状——挂在 Input 上，板转发时不需逐字段搬运新段（转发整份 Input），
// 幂等键（ClientMsgID）也不受影响。
//
// Media 是**引用**不是内容（N3 起草倾向）：媒体由驱动先经 media.attach 上传拿到
// ref，再在这里引用；大文件上限与分片由平台 adapter 与 media.attach 既有配额管。
type DotTurnContext struct {
	// DotID 是这条消息路由到的 Dot（im 驱动按 channel 反查后写上）。
	DotID string `json:"dot_id,omitempty"`
	// SenderName 是发送者展示名（v30 D4：群聊静默入账与消息头渲染用；防裸 id）。
	SenderName string `json:"sender_name,omitempty"`
	// ChatSessionID 是这条消息所属聊天会话（v30 D4）：群聊仲裁与静默记账的
	// 路由键；空 = 非 ChatSession（v26 语义不变）。
	ChatSessionID string `json:"chat_session_id,omitempty"`
	// Mentions 是显式 @ 点名（v30 D4）：群聊唤醒判据的唯一结构化来源——
	// 未 @ 不揽活铁律；target_kind=dot 时 TargetID 是 DotID，all 展开为成员表。
	Mentions []dto.MentionRef `json:"mentions,omitempty"`
	// WakeDots 是仲裁结论的**有序 wake 列表**（v30 M2 尾巴，S05/S06）：hub 端
	// ResolveChatTurn 产出（按 @ 出现顺序去重、@all 已按成员表展开、human 已滤除），
	// 随输入送达宿主。宿主按序串行切人设跑子回合，**绝不重算判据**（AGENTS §8.3：
	// 同一判据只允许 application/hub/chat_arbiter.go 一处）。空 = 非仲裁投递
	// （旧行为：单回合、宿主固定人设不变）。
	WakeDots []string `json:"wake_dots,omitempty"`
	// Quote 是本消息的引用锚（v30 D5 入站面；与 DotSendEvent.Quote 对称）。
	Quote *dto.QuoteRef `json:"quote,omitempty"`
	// Channel 是消息来自的渠道（展示与回复路由索引；唯一键仍是 DotID）。
	Channel *dto.DotChannel `json:"channel,omitempty"`
	// ReplyTo 是平台侧消息 id（回复锚点；master 经 dot.send 回传时原样带回）。
	ReplyTo string `json:"reply_to,omitempty"`
	// Media 是本回合携带的媒体引用（已在 media.attach 落盘的 ref）。
	Media []DotMediaRef `json:"media,omitempty"`
}

// DotMediaRef 是一个媒体引用（C-1）。
type DotMediaRef struct {
	// Ref 是媒体 ref（media.resolve / media.read 可解析的那一份字面量）。
	Ref string `json:"ref"`
	// Kind 是媒体类别（image/document/audio/video；未知值不拒绝——驱动侧词表）。
	Kind string `json:"kind,omitempty"`
	// Mime / Name 是展示与解析提示（media_parse 用），不参与路由。
	Mime string `json:"mime,omitempty"`
	Name string `json:"name,omitempty"`
}

// turnDotContextKey 是 ctx 上的 Dot 渠道上下文键（包私有；写读各一处）。
//
// 为什么挂在 contract：这条 ctx 链横跨宿主（sessiondapp 注入）与应用层回合事务
// （conversation 读它落用户行归属）——键必须住进两侧都依赖的零依赖层，否则
// 应用层读不到宿主的私有键（层次倒置）。
type turnDotContextKey struct{}

// WithTurnDotContext 把本次回合的 Dot 渠道上下文放进 ctx（host.deliver 边界注入；
// 缺席语义：非 Dot 回合不注入，读侧返回 nil = 旧行为逐字不变）。
func WithTurnDotContext(ctx context.Context, dot *DotTurnContext) context.Context {
	if dot == nil {
		return ctx
	}
	return context.WithValue(ctx, turnDotContextKey{}, dot)
}

// TurnDotContextFromContext 读回回合的 Dot 渠道上下文（没有 = nil = 缺席）。
func TurnDotContextFromContext(ctx context.Context) *DotTurnContext {
	dot, _ := ctx.Value(turnDotContextKey{}).(*DotTurnContext)
	return dot
}

// turnSpeakerKey 是 ctx 上的**人设主体**键（包私有；写读各一处）。
//
// TurnSpeaker 是"这一回合以哪个 Dot 的人设在跑"（dot_id；空 = 非 Dot/固定人设
// 回合）。它与 DotTurnContext.DotID 的分工：DotID 是消息**路由**到的 Dot（投递面），
// TurnSpeaker 是**执行**回合的人设（宿主 per-turn 切换后的结论）——多 @ 接力时
// 每一棒各不相同。应用层拿它给助手行落发言者归属（RoleName），供共享会话投影
// 判定"谁说的"（S02）。
type turnSpeakerKey struct{}

// WithTurnSpeaker 把本次回合的人设主体放进 ctx（宿主 persona 层注入）。
func WithTurnSpeaker(ctx context.Context, dotID string) context.Context {
	id := strings.TrimSpace(dotID)
	if id == "" {
		return ctx
	}
	return context.WithValue(ctx, turnSpeakerKey{}, id)
}

// TurnSpeakerFromContext 读回回合的人设主体（没有 = "" = 缺席）。
func TurnSpeakerFromContext(ctx context.Context) string {
	id, _ := ctx.Value(turnSpeakerKey{}).(string)
	return id
}

// HostInput 是一次回合的用户输入。
type HostInput struct {
	Text        string   `json:"text"`
	Attachments []string `json:"attachments,omitempty"`
	// Dot 是 Dot master 会话的渠道上下文（v26 新增，可选；nil = 旧行为逐字不变）。
	Dot *DotTurnContext `json:"dot,omitempty"`
}

// HostDeliverParams 是 `host.deliver`：板把一次 turn.on 投给宿主。
type HostDeliverParams struct {
	UPID        UPID      `json:"upid"`
	TurnID      string    `json:"turn_id"`
	ClientMsgID string    `json:"client_msg_id,omitempty"`
	Input       HostInput `json:"input"`
}

// HostInterruptParams 是 `host.interrupt`：只中断回合，不杀进程。
type HostInterruptParams struct {
	UPID       UPID   `json:"upid"`
	TurnID     string `json:"turn_id,omitempty"`
	ClearQueue bool   `json:"clear_queue,omitempty"`
}

// HostDrainParams 是 `host.drain`：淘汰前优雅收尾。
type HostDrainParams struct {
	UPID       UPID  `json:"upid"`
	DeadlineMS int64 `json:"deadline_ms,omitempty"`
}

// HostKillParams 是 `host.kill`：最后手段。
type HostKillParams struct {
	UPID   UPID   `json:"upid"`
	Reason string `json:"reason,omitempty"`
}

// HostDrainedParams 是 `host.drained`：宿主确认"不再接新活、尾已刷盘"。
//
// AckedSeq 是宿主最后落盘的一条推送 seq（没跑过活就是 0）——板用它判断
// "drain 之后还有没有在途写"，而不是凭时间猜。
type HostDrainedParams struct {
	UPID     UPID   `json:"upid"`
	AckedSeq uint64 `json:"acked_seq"`
	Reason   string `json:"reason,omitempty"`
}

// HostDeregisterParams 是 `host.deregister`：交还写权。
type HostDeregisterParams struct {
	UPID   UPID   `json:"upid"`
	Reason string `json:"reason,omitempty"`
}

// TurnOnParams 是驱动 `turn.on` 的参数（§4.2）。
//
// RequesterSessionID 是调用方自己的会话 id（v33 新增，可选）：非空时板子校验它
// 是目标会话的祖先（从属判据唯一在 application/hub.IsDescendant）；为空 = 旧驱动
// 路径，语义逐字不变（不校验）。投递仍是受理即返回的 fire-and-forget：Wake +
// DeliverTurn 后立刻回执，不等回合完成。
type TurnOnParams struct {
	SessionID          string    `json:"session_id"`
	ClientMsgID        string    `json:"client_msg_id,omitempty"`
	RequesterSessionID string    `json:"requester_session_id,omitempty"`
	Input              HostInput `json:"input"`
}

// TurnOnResult 是 `turn.on` 的回执。
//
// Accepted 只表示**板受理了命令**（已转发给宿主），不表示回合已开始或已成功；
// 真实起止以 event{turn.started} / event{turn.completed|turn.interrupted|turn.failed}
// 为准（D16）。
type TurnOnResult struct {
	Accepted bool   `json:"accepted"`
	TurnID   string `json:"turn_id"`
	Seq      uint64 `json:"seq"`
	// Mode 是受理模式（v30 D4）：空 = 正常唤醒跑回合；"silent_ledger" = 群聊
	// 未 @ 任何 Dot 的静默记账——消息只落共享上下文缓冲（pending_context），
	// 零唤醒、零 LLM，下次唤醒时由宿主首步归并。驱动据此把回合渲染成"已入账"。
	Mode string `json:"mode,omitempty"`
}

// TurnOffParams 是驱动 `turn.off` 的参数（mode 缺省 interrupt）。
type TurnOffParams struct {
	SessionID   string `json:"session_id"`
	ClientMsgID string `json:"client_msg_id,omitempty"`
	TurnID      string `json:"turn_id,omitempty"`
	Mode        string `json:"mode,omitempty"`
}

// 中断模式词表（只认这三种；未知模式显式拒绝）。
const (
	TurnOffModeInterrupt         = "interrupt"
	TurnOffModeCancelQueued      = "cancel_queued"
	TurnOffModeInterruptAndClear = "interrupt_and_clear"
)
