package server

import (
	"encoding/json"
	"fmt"
	"os"
	"time"
	"unicode/utf8"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// live_event_probe.go — `host.event.publish` 的**运行时诊断探针**（纯观测面）。
//
// 生态位：诊断 `host.event.publish` 每批事件转发成功后的事件形状（身份字段与
// 尺寸），排查"事件发了但前端没画出来"这类断链问题。它是**只读的诊断**：
// 不改任何语义、不写任何状态、不打印任何正文——delta 字符串只报 rune 计数，
// 正文/args/result 一律不进日志。
//
// 门禁：环境变量 `SEELEX_LIVE_EVENT_PROBE=1` 时才启用。未设置（或非 "1"）时
// 零输出、零语义变化——生产路径上多出的只是一次环境变量等值比较。
//
// 有界性的三道闸：
//  1. 字段值截断（liveProbeFieldMax），防超长 id 撑爆日志行；
//  2. 只解身份字段，不解正文——delta 只留 rune 计数；
//  3. 解码失败静默留空（与"字段没记"同一处理，绝不 panic）。
const (
	liveEventProbeEnv        = "SEELEX_LIVE_EVENT_PROBE"
	liveEventProbeFieldValue = "1"
	// liveProbeFieldMax 是单字段值的字符数上界（有界诊断，不是诊断正文）。
	liveProbeFieldMax = 64
)

// liveProbeEnabled 判断探针是否打开（每次调用都读环境变量：允许随环境变化，
// 不为诊断加缓存或锁）。
func liveProbeEnabled() bool {
	return os.Getenv(liveEventProbeEnv) == liveEventProbeFieldValue
}

// probeLiveEventPublish 在 `PublishHostLiveEvents` 成功后逐事件打印一行诊断。
// events 与 seqs 必须同序同长（`PublishHostLiveEvents` 的回执保证）；不保证时
// delivery_seq 记 0，绝不越界。
func (s *Server) probeLiveEventPublish(
	upid contracthub.UPID,
	events []contracthub.HostLiveEvent,
	seqs []uint64,
) {
	if !liveProbeEnabled() {
		return
	}
	for index, event := range events {
		var deliverySeq uint64
		if index < len(seqs) {
			deliverySeq = seqs[index]
		}
		fields := decodeLiveProbeFields(event.Kind, event.Payload)
		s.logf("live-event probe: at=%s session_id=%s host_kind=%s app_kind=%s delivery_seq=%d source_seq=%d turn_id=%s request_id=%s message_id=%s delta_chars=%s payload_bytes=%d",
			liveProbeAt(event.At),
			upid.SessionID,
			liveProbeValue(event.Kind),
			fields.appKind,
			deliverySeq,
			event.SourceSeq,
			fields.turnID,
			fields.requestID,
			fields.messageID,
			fields.deltaChars,
			len(event.Payload),
		)
	}
}

// liveProbeFields 是一条事件解出来的身份字段集合（每个字段都是"留空 = 没解到"）。
type liveProbeFields struct {
	appKind    string // application.event 的外层 envelope kind；其它事件为空（显示 "-"）
	turnID     string
	requestID  string
	messageID  string
	deltaChars string
}

// liveProbeInner 是身份载荷的最小投影：只声明诊断需要的字段，delta 用指针
// 区分"没带"与"空串"。
type liveProbeInner struct {
	TurnID    string  `json:"turn_id"`
	MessageID string  `json:"message_id"`
	Delta     *string `json:"delta"`
}

// decodeLiveProbeFields 从一条 host 事件的 payload 解出诊断身份字段。
//
// 判据分布：
//   - `application.event`：app_kind / request_id 在外层
//     `contracthub.ApplicationEventPayload` 信封，turn_id / message_id / delta
//     在信封的内层 payload（如 `message.delta` 的 identity + 正文）；
//   - 其它事件（如 `item.delta` / `turn.started`）：turn_id / message_id / delta
//     直接在顶层 payload；request_id 无顶层来源，恒为"没解到"。
//
// 任何一处解不出（payload 缺失、损坏、形状不符）都把对应字段留空，与
// "宿主没记这个字段"同一处理；`json.Unmarshal` 对非结构 payload 返回错误、
// 结构不会 panic，这正是"损坏 payload 不爆炸"的实现依据。
func decodeLiveProbeFields(kind string, payload json.RawMessage) liveProbeFields {
	fields := liveProbeFields{
		requestID:  liveProbeBlank,
		deltaChars: liveProbeBlank,
	}
	if kind == contracthub.HostEventApplication {
		envelope := decodeApplicationEnvelope(payload)
		fields.appKind = liveProbeValue(envelope.Kind)
		fields.requestID = liveProbeValue(envelope.RequestID)
		fields.fill(decodeLiveProbeInner(envelope.Payload))
		return fields
	}
	fields.fill(decodeLiveProbeInner(payload))
	return fields
}

// decodeApplicationEnvelope 解 application.event 外层信封；解不出返回零值
// （app_kind / request_id 按"没解到"处理，不 panic、不猜测）。
func decodeApplicationEnvelope(payload json.RawMessage) contracthub.ApplicationEventPayload {
	var envelope contracthub.ApplicationEventPayload
	if len(payload) > 0 {
		_ = json.Unmarshal(payload, &envelope)
	}
	return envelope
}

// decodeLiveProbeInner 解内层/顶层身份字段；解不出返回零值（字段留空）。
func decodeLiveProbeInner(payload json.RawMessage) liveProbeInner {
	if len(payload) == 0 {
		return liveProbeInner{}
	}
	var inner liveProbeInner
	// 解码失败 = 形状不符：字段按"没记"处理。
	_ = json.Unmarshal(payload, &inner)
	return inner
}

// fill 把身份投影折进字段集合：delta 只落 rune 计数（不落正文）。
func (f *liveProbeFields) fill(inner liveProbeInner) {
	f.turnID = liveProbeValue(inner.TurnID)
	f.messageID = liveProbeValue(inner.MessageID)
	if inner.Delta == nil {
		f.deltaChars = liveProbeBlank
		return
	}
	f.deltaChars = fmt.Sprintf("%d", utf8.RuneCountInString(*inner.Delta))
}

// liveProbeBlank 是"字段没解到"的占位（与"值为空串"区分开，日志里可读）。
const liveProbeBlank = "-"

// liveProbeValue 把解出的字符串格式化成字段值：空串 = 没解到 = "-"，
// 有值则截断到 liveProbeFieldMax 个字符。
func liveProbeValue(value string) string {
	if value == "" {
		return liveProbeBlank
	}
	return cutLiveProbeField(value)
}

// cutLiveProbeField 把超长字段截到 liveProbeFieldMax 个字符（rune 计数），
// 多余部分以省略号收尾——身份截断仍足够区分常见 id。
func cutLiveProbeField(value string) string {
	if utf8.RuneCountInString(value) <= liveProbeFieldMax {
		return value
	}
	runes := []rune(value)
	return string(runes[:liveProbeFieldMax]) + liveProbeEllipsis
}

// liveProbeEllipsis 是截断标记。
const liveProbeEllipsis = "…"

// liveProbeAt 把事件时间格式化成 RFC3339Nano；零值 = "-"。
func liveProbeAt(at time.Time) string {
	if at.IsZero() {
		return liveProbeBlank
	}
	return at.Format(time.RFC3339Nano)
}
