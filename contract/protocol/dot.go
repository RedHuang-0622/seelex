package model

import "github.com/RedHuang-0622/seelex/contract/dto"

// dot.go —— Dot 下行事件（master → IM 驱动）的 wire 契约。
//
// 设计事实源：docs/2026-11-20-seelex-dot-im/plan.md §3.2/§3.4（v26）；v30 扩展见
// docs/arch/dots-v2-session-centric-im.md（D5：QuoteRef 引用回复 + Mentions 显式
// @，成为聊天一等公民；同步冻结未来外部 IM 适配器消费契约）。master 会话里的
// `im_send` 工具经**既有** application.event 隧道（host.append / host.event.publish
// → 板落盘 → 观察者扇出）把这条事件送到订阅该会话的 im 驱动，驱动按 Channel
// 转发到 IM 平台——不新增 hub 方法、不新增宿主事件 kind（信封复用
// ApplicationEventPayload，Kind=dot.send）。
//
// 为什么是事件而不是 RPC：master（sessiond 宿主）与 IM 驱动（frontend）没有
// 直连；两者唯一的公共面就是板的会话事件 lane。事件天然带 Seq/revision、
// 断线重连后可从已确认 revision 重放（resync 语义），正好满足"驱动可随时
// 生灭、消息不丢"的常驻铁律（plan §2.3）。

// EventDotSend 通告"master 要向 IM 渠道发一条消息"（会话级事件；载荷不进快照，
// 发布端用 revision=0——与 team.changed 同口径，否则会被"快照比事件新"的陈旧
// 判据吃掉）。
const EventDotSend EventKind = "dot.send"

// DotSendEvent 是 dot.send 的载荷。
type DotSendEvent struct {
	// DotID 是发件 Dot 的身份（im 驱动据此找渠道绑定；唯一键纪律不变）。
	DotID string `json:"dot_id"`
	// DotName 是展示名（审批卡/消息头可显示；不参与路由）。
	DotName string `json:"dot_name,omitempty"`
	// ChatSessionID 是本消息所属聊天会话（v30）：多窗口/群聊的投递路由键；
	// 空 = v26 单桶会话（旧驱动兼容语义不变）。
	ChatSessionID string `json:"chat_session_id,omitempty"`
	// Text 是正文（纯文本；平台 adapter 负责转义/分段/节流）。
	Text string `json:"text,omitempty"`
	// MediaRefs 是要随消息发送的媒体引用（media: ref；im 驱动经 media.read 取回
	// 内容后上传平台。空 = 纯文本消息）。
	MediaRefs []string `json:"media_refs,omitempty"`
	// ReplyTo 是回复锚点（平台消息 id，来自该回合 HostInput.Dot.ReplyTo 的回传；
	// 空 = 新开一条消息）。
	ReplyTo string `json:"reply_to,omitempty"`
	// Quote 是结构化引用回复（v30 D5）：指向另一条聊天消息（支持跨会话窗口），
	// 消费端渲染引用块并定位原文。nil = 不带引用。
	Quote *dto.QuoteRef `json:"quote,omitempty"`
	// Mentions 是显式 @ 点名（v30 D5）：对特定成员/Dot 说话的结构化形式；
	// 空 = 无点名。
	Mentions []dto.MentionRef `json:"mentions,omitempty"`
	// Corr 是本消息关联的平台相关标识（与回合的 ClientMsgID 同源；对账用，不幂等）。
	Corr string `json:"corr,omitempty"`
}
