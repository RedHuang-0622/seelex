package hub

import (
	"encoding/json"
	"errors"
	"testing"
	"time"
)

// session.attach（v23，B3）判据：Attach 是驱动回会话的**一次原子挂接**——
// 一次 RPC 同时带回"基线（快照一屏+视图现场）+ 水位 + 补读页 + 宿主期号"，
// 取代"先关旧订阅 → 拉快照 → 再开新订阅"的三段式（切换空窗的根）。
func TestSessionAttachParamsValidate(t *testing.T) {
	if err := (SessionAttachParams{SessionID: "s-1"}).Validate(); err != nil {
		t.Fatalf("合法参数被拒绝：%v", err)
	}
	if err := (SessionAttachParams{}).Validate(); !errors.Is(err, ErrMissingSessionID) {
		t.Fatalf("空会话号 = %v，期望 ErrMissingSessionID", err)
	}
	if err := (SessionAttachParams{SessionID: "s-1", Limit: -1}).Validate(); err == nil {
		t.Fatal("负数 limit 被放行，期望显式拒绝")
	}
}

func TestSessionAttachMethodIsDriverToBoardRead(t *testing.T) {
	direction, ok := MethodDirectionOf(MethodSessionAttach)
	if !ok {
		t.Fatalf("方法 %q 不在契约方法表内", MethodSessionAttach)
	}
	if direction != DirectionDriverToBoard {
		t.Fatalf("方向 = %s，期望 driver_to_board", direction)
	}
}

func TestSessionAttachResultShape(t *testing.T) {
	result := SessionAttachResult{
		SessionID:   "s-1",
		HostEpoch:   7,
		Watermark:   518,
		State:       SessionStateActive,
		Title:       "修窗户",
		Rows:        []ConversationRow{},
		Window:      ReadWindow{Limit: 50, WindowSize: 50},
		View:        json.RawMessage(`{"conversation_revision":518}`),
		Catchup:     &SessionEventsResult{SessionID: "s-1", NextAfterSeq: 520, HasMore: true},
		Resync:      ResyncAttachFull,
		GeneratedAt: time.Now().UTC(),
	}
	raw, err := json.Marshal(result)
	if err != nil {
		t.Fatalf("回执编码失败：%v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("回执不是合法 JSON：%v", err)
	}
	for _, key := range []string{"session_id", "host_epoch", "watermark", "rows", "view", "catchup", "resync"} {
		if _, ok := decoded[key]; !ok {
			t.Fatalf("回执缺少 %q 键", key)
		}
	}
}
