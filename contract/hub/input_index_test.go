package hub_test

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/hub"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

// TestSessionInputIndexParamsRoundTrip 钉住 v32 的参数形状与校验：
// 线上一格 {session_id}，空会话号显式拒绝（不静默成空索引）。
func TestSessionInputIndexParamsRoundTrip(t *testing.T) {
	params := hub.SessionInputIndexParams{SessionID: "s-1"}
	raw, err := json.Marshal(params)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if string(raw) != `{"session_id":"s-1"}` {
		t.Fatalf("参数 JSON = %s，期望 {\"session_id\":\"s-1\"}", raw)
	}
	var decoded hub.SessionInputIndexParams
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if decoded.SessionID != "s-1" {
		t.Fatalf("SessionID = %q", decoded.SessionID)
	}
	if err := decoded.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if err := (hub.SessionInputIndexParams{}).Validate(); !errors.Is(err, hub.ErrMissingSessionID) {
		t.Fatalf("空 session_id 的错误 = %v，期望 ErrMissingSessionID", err)
	}
}

// TestSessionInputIndexMethodRegistered 钉住方法名身份与方向。
func TestSessionInputIndexMethodRegistered(t *testing.T) {
	if hub.MethodSessionInputIndex != "session.input_index" {
		t.Fatalf("MethodSessionInputIndex = %q", hub.MethodSessionInputIndex)
	}
	direction, ok := hub.MethodDirectionOf(hub.MethodSessionInputIndex)
	if !ok || direction != hub.DirectionDriverToBoard {
		t.Fatalf("方向 = %q,%v，期望 driver_to_board", direction, ok)
	}
}

// TestSessionInputIndexResultShapeRoundTrip 钉住回执直接复用 protocol 形状：
// loaded / window / reply_summary 等刻度字段必须原样往返，不被板子截断成空索引。
func TestSessionInputIndexResultShapeRoundTrip(t *testing.T) {
	index := protocol.SessionInputIndex{
		SessionID:  "s-1",
		Total:      738,
		InputCount: 1,
		Window: protocol.SessionInputWindow{
			Offset: 538, Count: 200, Total: 738, HasMore: true, WindowSize: 200,
		},
		Items: []protocol.SessionInputIndexRow{{
			Round: 1, MessageID: "m-1", Offset: 0, Seq: 3,
			Summary: "hello", Chars: 5, ReplySummary: "hi", ReplyChars: 2, Loaded: false,
		}},
	}
	raw, err := json.Marshal(index)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var decoded protocol.SessionInputIndex
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if decoded.SessionID != "s-1" || decoded.Total != 738 || decoded.InputCount != 1 {
		t.Fatalf("回执头字段漂移: %+v", decoded)
	}
	if decoded.Window != index.Window {
		t.Fatalf("window = %+v，期望 %+v", decoded.Window, index.Window)
	}
	if len(decoded.Items) != 1 || decoded.Items[0] != index.Items[0] {
		t.Fatalf("items = %+v，期望 %+v", decoded.Items, index.Items)
	}
}
