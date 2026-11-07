package server

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// live_event_probe_test.go — 探针的判据：
//  1. application.event(message.delta) 能解出 message_id / delta_chars（只报长度）；
//  2. 损坏 payload 不 panic，字段按"没解到"留空（"-"）；
//  3. 探针关闭（环境变量未设）时零输出。

// probeServer 是只挂日志出口的最小 Server：探针只消费 s.logf，
// 其它装配槽位对它不可见，因此不需要完整 harness。
func probeServer() (*Server, *bytes.Buffer) {
	buf := &bytes.Buffer{}
	return &Server{opts: Options{Out: buf}}, buf
}

// probeAppEvent 构造一条 application.event(message.delta) 的 live 事件。
func probeAppEvent(envelopeInner string, at time.Time) contracthub.HostLiveEvent {
	return contracthub.HostLiveEvent{
		Kind:      contracthub.HostEventApplication,
		SourceSeq: 12,
		At:        at,
		Payload:   json.RawMessage(envelopeInner),
	}
}

// TestLiveEventProbeDecodesMessageDelta —— message.delta 事件要能解出
// message_id 与 delta_chars；正文一个字都不许出现在日志里。
func TestLiveEventProbeDecodesMessageDelta(t *testing.T) {
	t.Setenv(liveEventProbeEnv, liveEventProbeFieldValue)
	s, buf := probeServer()
	event := probeAppEvent(
		`{"kind":"message.delta","revision":3,"request_id":"chat-1","payload":{"message_id":"turn:t1:assistant","delta":"你好 world"}}`,
		time.Date(2026, 11, 6, 0, 0, 0, 0, time.UTC),
	)
	s.probeLiveEventPublish(contracthub.UPID{SessionID: "session-probe"}, []contracthub.HostLiveEvent{event}, []uint64{7})
	line := buf.String()
	for key, want := range map[string]string{
		"session_id=session-probe":     "会话归属",
		"host_kind=application.event":  "宿主事件种类",
		"app_kind=message.delta":       "应用层种类",
		"delivery_seq=7":               "投递序号",
		"source_seq=12":                "来源序号",
		"request_id=chat-1":            "请求归属",
		"message_id=turn:t1:assistant": "消息身份",
		"delta_chars=8":                "正文字符计数（你好 world = 8 runes）",
		"payload_bytes=":               "载荷尺寸",
	} {
		if !strings.Contains(line, key) {
			t.Errorf("诊断行缺 %s（%q）:\n%s", want, key, line)
		}
	}
	if strings.Contains(line, "你好") || strings.Contains(line, "world") {
		t.Errorf("诊断行泄漏了正文:\n%s", line)
	}
	if lines := strings.Split(strings.TrimRight(line, "\n"), "\n"); len(lines) != 1 {
		t.Errorf("每个事件只打一行，实际 %d 行:\n%s", len(lines), line)
	}
}

// TestLiveEventProbeCorruptPayloadDoesNotPanic —— 损坏/形状不符的 payload
// 必须完整走完每条事件：不 panic，字段按"没解到"显示 "-"。
func TestLiveEventProbeCorruptPayloadDoesNotPanic(t *testing.T) {
	t.Setenv(liveEventProbeEnv, liveEventProbeFieldValue)
	s, buf := probeServer()
	events := []contracthub.HostLiveEvent{
		{Kind: contracthub.HostEventApplication, Payload: json.RawMessage(`{broken`)},
		{Kind: contracthub.HostEventApplication, Payload: json.RawMessage(`null`)},
		{Kind: contracthub.HostEventApplication, Payload: json.RawMessage(`[1,2]`)},
		{Kind: contracthub.HostEventApplication, Payload: json.RawMessage(`{"kind":"message.delta"}`)},
		{Kind: contracthub.HostEventItemDelta, Payload: json.RawMessage(`{broken`)},
		{Kind: contracthub.HostEventItemDelta},
	}
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("损坏 payload 使探针 panic: %v", r)
		}
	}()
	s.probeLiveEventPublish(contracthub.UPID{SessionID: "session-corrupt"}, events, []uint64{1, 2, 3, 4, 5, 6})
	out := buf.String()
	if lines := strings.Split(strings.TrimRight(out, "\n"), "\n"); len(lines) != len(events) {
		t.Fatalf("每条事件一行，实际 %d 行:\n%s", len(lines), out)
	}
	if !strings.Contains(out, "app_kind=-") || !strings.Contains(out, "message_id=-") || !strings.Contains(out, "turn_id=-") {
		t.Errorf("损坏 payload 的字段应显示 \"-\":\n%s", out)
	}
	if strings.Contains(out, "delta_chars=0") && !strings.Contains(out, "item.delta") {
		t.Errorf("没带 delta 的字段不应显示计数 0:\n%s", out)
	}
}

// TestLiveEventProbeDisabledPrintsNothing —— 门禁未开时零输出（也不进任何分支改语义）。
func TestLiveEventProbeDisabledPrintsNothing(t *testing.T) {
	t.Setenv(liveEventProbeEnv, "")
	s, buf := probeServer()
	s.probeLiveEventPublish(contracthub.UPID{SessionID: "session-silent"},
		[]contracthub.HostLiveEvent{probeAppEvent(`{"kind":"message.delta","payload":{"message_id":"m","delta":"hi"}}`, time.Time{})},
		[]uint64{1})
	if buf.Len() != 0 {
		t.Fatalf("探针关闭时应零输出，实际:\n%s", buf.String())
	}
}
