package sessiondapp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	toolmemory "github.com/RedHuang-0622/seelex/backend/tool/memory"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	kernelevent "github.com/RedHuang-0622/seelex/kernel/event"
)

// sessiond_dot_tools_test.go —— master 专属工具面的判据：
//   - im_send：发布 EventDotSend（application.event 隧道的唯一出口）+ 空消息拒绝
//     + 超长拒绝（不静默截断）；
//   - media_parse：text 正文读回（有界）、图片元数据、未接线 mime 显式失败；
//   - 面 = 身份：非 master 装配点不带工具（registerDotTools 跳过）。

// stubRuntime 是 dotToolRegister 的桩：记下注册的工具。
type stubRuntime struct {
	tools map[string]func(context.Context, string) (string, error)
}

func newStubRuntime() *stubRuntime {
	return &stubRuntime{tools: map[string]func(context.Context, string) (string, error){}}
}

func (s *stubRuntime) RegisterTool(name, _ string, _ map[string]interface{}, handler func(context.Context, string) (string, error)) {
	s.tools[name] = handler
}

func (s *stubRuntime) call(t *testing.T, name, argument string) (string, error) {
	t.Helper()
	handler, ok := s.tools[name]
	if !ok {
		t.Fatalf("工具 %q 未注册（已注册 %v）", name, s.toolNames())
	}
	return handler(context.Background(), argument)
}

func (s *stubRuntime) toolNames() []string {
	names := make([]string, 0, len(s.tools))
	for name := range s.tools {
		names = append(names, name)
	}
	return names
}

// stubSink 是 dotEventSink 的桩：记下发布的事件。
type stubSink struct {
	events []kernelevent.Event
}

func (s *stubSink) PublishLive(event kernelevent.Event) error {
	s.events = append(s.events, event)
	return nil
}

// stubMedia 是 dotMediaReader 的桩。
type stubMedia struct {
	image dto.ComposerImageData
	err   error
}

func (s *stubMedia) ReadUserImage(ctx context.Context, _, _ string) (dto.ComposerImageData, error) {
	return s.image, s.err
}

func TestIMSendPublishesDotSendEvent(t *testing.T) {
	runtime := newStubRuntime()
	sink := &stubSink{}
	registerIMSendToolOn(runtime, sink, "s-master", DotIdentity{ID: "dot-1", Name: "atlas"}, "")

	result, err := runtime.call(t, "im_send", `{"text":"It turns to you for decisions","reply_to":"m-9","media_refs":["media:abc"]}`)
	if err != nil {
		t.Fatalf("im_send: %v", err)
	}
	if !strings.Contains(result, `"sent"`) {
		t.Fatalf("回执不符：%s", result)
	}
	if len(sink.events) != 1 {
		t.Fatalf("发布事件数 = %d", len(sink.events))
	}
	event := sink.events[0]
	if event.Kind != kernelevent.EventDotSend || event.SessionID != "s-master" {
		t.Fatalf("事件身份不符：kind=%s session=%s", event.Kind, event.SessionID)
	}
	var send protocol.DotSendEvent
	if err := json.Unmarshal(event.Payload, &send); err != nil {
		t.Fatalf("载荷解析: %v", err)
	}
	if send.DotID != "dot-1" || send.DotName != "atlas" || send.ReplyTo != "m-9" ||
		len(send.MediaRefs) != 1 || send.MediaRefs[0] != "media:abc" || send.Text == "" {
		t.Fatalf("DotSendEvent 字段不符：%+v", send)
	}
}

func TestIMSendRejectsEmptyAndOversized(t *testing.T) {
	runtime := newStubRuntime()
	sink := &stubSink{}
	registerIMSendToolOn(runtime, sink, "s-master", DotIdentity{ID: "dot-1", Name: "atlas"}, "")

	if _, err := runtime.call(t, "im_send", `{}`); err == nil {
		t.Fatal("空消息应拒绝")
	}
	oversized := `{"text":"` + strings.Repeat("字", maxIMSendTextRunes+1) + `"}`
	if _, err := runtime.call(t, "im_send", oversized); err == nil {
		t.Fatal("超长正文应拒绝（不静默截断）")
	}
	if len(sink.events) != 0 {
		t.Fatalf("被拒的消息不该发布事件（%d 条）", len(sink.events))
	}
}

func TestMediaParseTextImageAndUnknown(t *testing.T) {
	runtime := newStubRuntime()
	media := &stubMedia{image: dto.ComposerImageData{
		Ref: "media:doc", MimeType: "text/plain",
		DataBase64: base64.StdEncoding.EncodeToString([]byte("README 内容\n第二行")),
	}}
	registerMediaParseToolOn(runtime, media, "s-master")

	result, err := runtime.call(t, "media_parse", `{"ref":"media:doc"}`)
	if err != nil {
		t.Fatalf("media_parse(text): %v", err)
	}
	if !strings.Contains(result, "README 内容") || !strings.Contains(result, `"text"`) {
		t.Fatalf("text 读回不符：%s", result)
	}

	media.image = dto.ComposerImageData{Ref: "media:img", MimeType: "image/png", Bytes: 42}
	result, err = runtime.call(t, "media_parse", `{"ref":"media:img"}`)
	if err != nil {
		t.Fatalf("media_parse(image): %v", err)
	}
	if !strings.Contains(result, `"image"`) || !strings.Contains(result, "vision") {
		t.Fatalf("image 元数据回执不符：%s", result)
	}

	media.image = dto.ComposerImageData{Ref: "media:pdf", MimeType: "application/pdf", Bytes: 9}
	if _, err := runtime.call(t, "media_parse", `{"ref":"media:pdf"}`); err == nil {
		t.Fatal("未接线的 mime 应显式失败（不假装解析成功）")
	}
}

// TestRegisterDotToolsSkipsNonMaster —— 面即身份：非 master 装配点不带工具。
func TestRegisterDotToolsSkipsNonMaster(t *testing.T) {
	app := &SessiondApp{opts: SessiondOptions{SessionID: "s-plain"}}
	// wiring 零值（非 master）：registerDotTools 直接跳过——用一个 nil assembly
	// 证明它真的没被触碰（若是 master 路径，nil assembly 会 panic）。
	app.wiring = TeammateWiring{}
	app.registerDotTools(nil)
}

// TestDotReplyCarriesQuoteRefAndExplicitMentions —— D5（v30）：im_send 的引用
// 回复与显式 @ 是一等公民——结构完整保留到 dot.send 载荷（im 驱动 / GUI 无损
// 透传），坏锚点显式拒绝。
func TestDotReplyCarriesQuoteRefAndExplicitMentions(t *testing.T) {
	runtime := newStubRuntime()
	sink := &stubSink{}
	registerIMSendToolOn(runtime, sink, "s-group", DotIdentity{ID: "dot-1", Name: "atlas"}, "")

	result, err := runtime.call(t, "im_send", `{"text":"已引用私聊鉴权结论","reply_to":"m-9",`+
		`"quote":{"source_session_id":"cs-dm","source_message_id":"m088","sender_name":"Alice","excerpt":"登录超时 30 分钟"},`+
		`"mentions":[{"target_kind":"human","display_name":"Alice"},{"target_kind":"dot","target_id":"dot-2","display_name":"平台域管家"}]}`)
	if err != nil {
		t.Fatalf("im_send: %v", err)
	}
	if !strings.Contains(result, `"sent"`) {
		t.Fatalf("回执不符：%s", result)
	}
	if len(sink.events) != 1 {
		t.Fatalf("发布事件数 = %d", len(sink.events))
	}
	var send protocol.DotSendEvent
	if err := json.Unmarshal(sink.events[0].Payload, &send); err != nil {
		t.Fatalf("载荷解析: %v", err)
	}
	if send.Quote == nil || send.Quote.SourceSessionID != "cs-dm" || send.Quote.SourceMessageID != "m088" {
		t.Fatalf("QuoteRef 未保留：%+v", send.Quote)
	}
	if len(send.Mentions) != 2 || send.Mentions[1].TargetKind != dto.MentionTargetDot ||
		send.Mentions[1].TargetID != "dot-2" {
		t.Fatalf("Mentions 未保留：%+v", send.Mentions)
	}

	// 坏锚点显式拒绝（宁可报错，不静默降级成普通消息）。
	if _, err := runtime.call(t, "im_send", `{"text":"x","quote":{"source_session_id":"cs-dm"}}`); err == nil {
		t.Fatal("缺 source_message_id 的 quote 应拒绝")
	}
	if _, err := runtime.call(t, "im_send", `{"text":"x","mentions":[{"target_kind":"dot"}]}`); err == nil {
		t.Fatal("dot 点名缺 target_id 应拒绝")
	}
}

// stubSummonInvoker 记录 Invoke 入参（dot_summon 工具面断言）。
type stubSummonInvoker struct{ calls [][3]string }

func (s *stubSummonInvoker) Invoke(_ context.Context, caller, target, opening string) (string, error) {
	s.calls = append(s.calls, [3]string{caller, target, opening})
	return `{"session":{"session_id":"cs-a2a-x","kind":"dot_a2a"}}`, nil
}

// TestDotSummonToolInvokesUplink —— S08 工具面：传唤经上行通道（caller 来自
// ctx 的 Dot 对话标记）；不能传唤自己；缺参显式拒绝。
func TestDotSummonToolInvokesUplink(t *testing.T) {
	runtime := newStubRuntime()
	invoker := &stubSummonInvoker{}
	registerDotSummonTool(runtime, invoker)

	ctx := toolmemory.WithDotConversation(context.Background(), "dot-a")
	raw, err := runtime.tools["dot_summon"](ctx, `{"target_dot_id":"dot-b","opening_line":"咨询接口契约"}`)
	if err != nil {
		t.Fatalf("dot_summon: %v", err)
	}
	if !strings.Contains(raw, "cs-a2a-x") {
		t.Fatalf("回执应带 a2a 会话：%s", raw)
	}
	if len(invoker.calls) != 1 || invoker.calls[0] != [3]string{"dot-a", "dot-b", "咨询接口契约"} {
		t.Fatalf("上行调用不符：%+v", invoker.calls)
	}
	if _, err := runtime.tools["dot_summon"](ctx, `{"target_dot_id":"dot-a","opening_line":"x"}`); err == nil {
		t.Fatal("传唤自己应拒绝")
	}
	if _, err := runtime.tools["dot_summon"](ctx, `{"target_dot_id":"dot-b","opening_line":"  "}`); err == nil {
		t.Fatal("空开场白应拒绝")
	}
	plain := context.Background()
	if _, err := runtime.tools["dot_summon"](plain, `{"target_dot_id":"dot-b","opening_line":"x"}`); err == nil {
		t.Fatal("无 Dot 对话标记的 ctx 应拒绝")
	}
}
