package hub

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"time"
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
	// HostEventJobStarted：一个后台作业起跑（板侧的 background_jobs）。
	//
	// 心跳里的 busy_reasons 是**快照**，10s 一次：短于一个心跳周期的作业在控制板上
	// 完全看不见。作业的起/止走事件（先落盘、再推），于是它既立刻可见，也能从盘上重建。
	HostEventJobStarted = "job.started"
	// HostEventJobFinished：那个后台作业收口（终态由执行体判定，不按墙钟猜）。
	HostEventJobFinished = "job.finished"
)

// HostEventKinds 返回宿主事件词表。
//
// 前六种是回合时间线；后四种是 **busy 事实**（决策点与后台作业的起止）。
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
		HostEventJobStarted,
		HostEventJobFinished,
	}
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
}

// JobEventPayload 是 job.started / job.finished 的载荷。
//
// Handle 是作业句柄（与 bg_manage 的 handle 同一字面量）；Kind/Title 只给读面用
// （"t3 秒的短作业在干什么"），不参与 busy 判定。
type JobEventPayload struct {
	Handle string `json:"handle"`
	Kind   string `json:"kind,omitempty"`
	Title  string `json:"title,omitempty"`
	Epoch  uint64 `json:"epoch,omitempty"`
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
	Accepted  int      `json:"accepted"`
	StoredSeq []uint64 `json:"stored_seq"`
}

// HostInput 是一次回合的用户输入。
type HostInput struct {
	Text        string   `json:"text"`
	Attachments []string `json:"attachments,omitempty"`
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
type TurnOnParams struct {
	SessionID   string    `json:"session_id"`
	ClientMsgID string    `json:"client_msg_id,omitempty"`
	Input       HostInput `json:"input"`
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
