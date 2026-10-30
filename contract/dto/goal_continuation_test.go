package dto

import (
	"encoding/json"
	"reflect"
	"testing"
)

func boolPtr(value bool) *bool { return &value }
func intPtr(value int) *int    { return &value }

// TestGoalContinuationPolicyNilMeansInherit 锁住"三态"：显式 false 必须留在
// wire 上（否则"这张目标别再自己跑了"会被读成"继承全局"），nil 必须整键消失。
func TestGoalContinuationPolicyNilMeansInherit(t *testing.T) {
	explicitOff, err := json.Marshal(GoalContinuationPolicy{Enabled: boolPtr(false)})
	if err != nil {
		t.Fatal(err)
	}
	if string(explicitOff) != `{"enabled":false}` {
		t.Fatalf("显式 false 的 wire = %s, want {\"enabled\":false}", explicitOff)
	}

	unset, err := json.Marshal(GoalContinuationPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	if string(unset) != `{}` {
		t.Fatalf("未指定字段不应出现在 wire 上, got %s", unset)
	}

	if (&GoalContinuationPolicy{Enabled: boolPtr(false)}).Declares() != true {
		t.Fatal("显式 false 也是覆盖，Declares 必须为 true")
	}
	if (&GoalContinuationPolicy{}).Declares() != false {
		t.Fatal("全 nil 不是覆盖，Declares 必须为 false")
	}
	var nilPolicy *GoalContinuationPolicy
	if nilPolicy.Declares() != false {
		t.Fatal("nil 策略不是覆盖")
	}
}

// TestGoalContinuationControlViewWireShape 锁住按钮判据视图的键名与"零值也下发"：
// 前端读的是确定的 bool/int，不是 undefined；disabled 判据只能来自 can_pause /
// can_continue。
func TestGoalContinuationControlViewWireShape(t *testing.T) {
	raw, err := json.Marshal(GoalContinuationControlView{Enabled: false, MaxAttempts: 3})
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"attempts", "can_continue", "can_pause", "enabled", "max_attempts", "paused",
	}
	if got := sortedKeys(fields); !reflect.DeepEqual(got, want) {
		t.Fatalf("GoalContinuationControlView wire fields = %v, want %v", got, want)
	}
}

// TestParseGoalSeq 锁住与前端 goalActiveSeq 同一口径的正则 `^g-(\d+)$`。
func TestParseGoalSeq(t *testing.T) {
	cases := []struct {
		id   string
		seq  int
		ok   bool
		note string
	}{
		{id: "g-1", seq: 1, ok: true},
		{id: "g-42", seq: 42, ok: true},
		{id: "  g-7  ", seq: 7, ok: true, note: "前后空白先 trim（与前端 id.trim() 一致）"},
		{id: "g-0", seq: 0, ok: true, note: "g-0 形态合法，序号是否可用由调用方决定"},
		{id: "", ok: false},
		{id: "g-", ok: false},
		{id: "g-1a", ok: false},
		{id: "g-1x", ok: false, note: "数字部分必须是纯 ASCII 数字，trailing 字符一律不认"},
		{id: "goal-1", ok: false},
		{id: "G-1", ok: false, note: "大小写敏感：真前缀只有小写 g-"},
		{id: "g-+1", ok: false},
		{id: "g--1", ok: false},
		{id: "g- 1", ok: false},
		{id: "g-99999999999999999999999", ok: false, note: "溢出 int 不猜"},
		{id: "custom-id", ok: false},
	}
	for _, item := range cases {
		seq, ok := ParseGoalSeq(item.id)
		if ok != item.ok || (ok && seq != item.seq) {
			t.Errorf("ParseGoalSeq(%q) = (%d, %v), want (%d, %v) %s",
				item.id, seq, ok, item.seq, item.ok, item.note)
		}
	}
}

// TestGoalFrameViewCarriesContinuationButtons 锁住"按钮判据挂在每一帧上、渲染在
// 目标面板内部"：frame.continuation 存在时给出 can_pause/can_continue，nil 时整键消失。
func TestGoalFrameViewCarriesContinuationButtons(t *testing.T) {
	governance := GoalGovernanceView{
		Active: true,
		GoalID: "g-2",
		Stack: []GoalFrameView{{
			ID: "g-2", Title: "goal", Status: "active", Active: true,
			Continuation: &GoalContinuationControlView{
				Enabled: true, Paused: true, CanPause: false, CanContinue: true,
				Attempts: 1, MaxAttempts: 3,
			},
		}},
	}
	raw, err := json.Marshal(governance)
	if err != nil {
		t.Fatal(err)
	}
	var wire struct {
		Stack []map[string]json.RawMessage `json:"stack"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	if len(wire.Stack) != 1 {
		t.Fatalf("stack 帧数 = %d, want 1: %s", len(wire.Stack), raw)
	}
	continuation, ok := wire.Stack[0]["continuation"]
	if !ok {
		t.Fatalf("帧上缺 continuation: %s", raw)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(continuation, &fields); err != nil {
		t.Fatal(err)
	}
	if string(fields["can_continue"]) != "true" || string(fields["can_pause"]) != "false" {
		t.Fatalf("按钮判据 wire = %s", continuation)
	}

	plain, err := json.Marshal(GoalFrameView{ID: "g-3", Title: "goal"})
	if err != nil {
		t.Fatal(err)
	}
	var plainFields map[string]json.RawMessage
	if err := json.Unmarshal(plain, &plainFields); err != nil {
		t.Fatal(err)
	}
	if _, present := plainFields["continuation"]; present {
		t.Fatalf("nil 按钮视图不该出现在 wire 上: %s", plain)
	}
}

// TestGoalRecordContinuationRoundTrip 锁住 per-goal 策略跟随 record 存档：
// 落盘再读回后仍是"显式 false + 上限 1"，不会被折成 nil 或全局默认。
func TestGoalRecordContinuationRoundTrip(t *testing.T) {
	record := GoalRecord{
		ID: "g-3", Title: "goal", Statement: "s", Status: GoalActive,
		Continuation: &GoalContinuationPolicy{Enabled: boolPtr(false), MaxAttempts: intPtr(1)},
	}
	raw, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	var restored GoalRecord
	if err := json.Unmarshal(raw, &restored); err != nil {
		t.Fatal(err)
	}
	if restored.Continuation == nil {
		t.Fatalf("continuation 丢了: %s", raw)
	}
	if restored.Continuation.Enabled == nil || *restored.Continuation.Enabled {
		t.Fatalf("显式 false 没保住: %+v", restored.Continuation)
	}
	if restored.Continuation.MaxAttempts == nil || *restored.Continuation.MaxAttempts != 1 {
		t.Fatalf("max_attempts 没保住: %+v", restored.Continuation)
	}

	plain := GoalRecord{ID: "g-4", Title: "goal", Statement: "s", Status: GoalActive}
	rawPlain, err := json.Marshal(plain)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(rawPlain, &fields); err != nil {
		t.Fatal(err)
	}
	if _, present := fields["continuation"]; present {
		t.Fatalf("nil 策略不该出现在 wire 上: %s", rawPlain)
	}
}
