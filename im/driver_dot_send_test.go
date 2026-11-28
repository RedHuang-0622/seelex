package im

import (
	"context"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

// stubAdapterForQuote 记录 Send 收到的出站消息（D5 透传断言）。
type stubAdapterForQuote struct {
	Adapter
	sent []Outgoing
}

func (s *stubAdapterForQuote) Platform() string { return "stub" }
func (s *stubAdapterForQuote) Send(_ context.Context, msg Outgoing) error {
	s.sent = append(s.sent, msg)
	return nil
}

// TestDotSendCarriesQuoteAndMentions —— D5 驱动侧：dot.send 载荷的引用与 @
// 无损透传到平台出站面（防腐契约；外部平台 adapter 据此渲染）。
func TestDotSendCarriesQuoteAndMentions(t *testing.T) {
	adapter := &stubAdapterForQuote{}
	// 同包直构最小 Driver：路由表已含 dot-1 → chat 100（不走 refreshRoutes 的 RPC 面）。
	driver := &Driver{adapter: adapter, rt: newRoutes()}
	driver.rt.mu.Lock()
	driver.rt.sessions["s-dot-1"] = route{dotID: "dot-1", chatID: "100"}
	driver.rt.mu.Unlock()
	driver.handleDotSend(context.Background(), protocol.DotSendEvent{
		DotID: "dot-1", DotName: "atlas", Text: "结论如下", ReplyTo: "m-9",
		Quote: &dto.QuoteRef{SourceSessionID: "cs-dm", SourceMessageID: "m088", SenderName: "Alice"},
		Mentions: []dto.MentionRef{
			{TargetKind: dto.MentionTargetDot, TargetID: "dot-2", DisplayName: "平台域管家"},
		},
	})
	if len(adapter.sent) != 1 {
		t.Fatalf("出站消息数 = %d", len(adapter.sent))
	}
	out := adapter.sent[0]
	if out.Quote == nil || out.Quote.SourceMessageID != "m088" {
		t.Fatalf("Quote 未透传：%+v", out.Quote)
	}
	if len(out.Mentions) != 1 || out.Mentions[0].TargetID != "dot-2" {
		t.Fatalf("Mentions 未透传：%+v", out.Mentions)
	}
}
