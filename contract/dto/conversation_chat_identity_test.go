package dto

import (
	"encoding/json"
	"testing"
)

func TestConversationChatIdentityWireShape(t *testing.T) {
	request, err := json.Marshal(ConversationChatRequest{
		Message: "hello", ClientMsgID: "client-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	var requestWire map[string]any
	if err := json.Unmarshal(request, &requestWire); err != nil {
		t.Fatal(err)
	}
	if requestWire["client_msg_id"] != "client-1" {
		t.Fatalf("request wire = %s", request)
	}

	receipt, err := json.Marshal(ChatReceipt{
		Accepted: true, SessionID: "session-1", ClientMsgID: "client-1",
		TurnID: "turn-1", Queued: true, QueueIndex: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	var receiptWire map[string]any
	if err := json.Unmarshal(receipt, &receiptWire); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]any{
		"client_msg_id": "client-1", "turn_id": "turn-1",
		"queued": true, "queue_index": float64(2),
	} {
		if receiptWire[key] != want {
			t.Fatalf("receipt[%s] = %#v, want %#v (wire %s)", key, receiptWire[key], want, receipt)
		}
	}
}

// TestConversationChatDocumentRefsRoundTrip 钉住文档附件只以 ref 列表过 wire：
// `document_refs` 编码后可解码回同一批 ref（顺序不变），且纯文本请求**不带**这个键
// ——旧客户端/旧链路的请求字节一个都不变。
func TestConversationChatDocumentRefsRoundTrip(t *testing.T) {
	refs := []string{"doc:quarterly-1", "doc:budget-2"}
	encoded, err := json.Marshal(ConversationChatRequest{
		Message: "读这两份", ClientMsgID: "client-doc-1", DocumentRefs: refs,
	})
	if err != nil {
		t.Fatal(err)
	}
	var decoded ConversationChatRequest
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	if len(decoded.DocumentRefs) != len(refs) {
		t.Fatalf("document_refs round trip = %v, want %v (wire %s)", decoded.DocumentRefs, refs, encoded)
	}
	for i := range refs {
		if decoded.DocumentRefs[i] != refs[i] {
			t.Fatalf("document_refs[%d] = %q, want %q（顺序必须保留）", i, decoded.DocumentRefs[i], refs[i])
		}
	}

	// 兼容性：不带文档的请求不许多出 wire 字段。
	plain, err := json.Marshal(ConversationChatRequest{Message: "hello", ClientMsgID: "client-1"})
	if err != nil {
		t.Fatal(err)
	}
	var plainWire map[string]any
	if err := json.Unmarshal(plain, &plainWire); err != nil {
		t.Fatal(err)
	}
	if _, ok := plainWire["document_refs"]; ok {
		t.Fatalf("纯文本请求带出了 document_refs（旧 wire 形状被改变）: %s", plain)
	}
}
