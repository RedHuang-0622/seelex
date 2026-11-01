package hub_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract/hub"
)

// 判据 5（契约侧）：ProtoVersion 升到 2，且**旧版本客户端握手得到
// VERSION_UNSUPPORTED**——不是静默降级、不是"先试试看"。
func TestProtoVersionTwoRejectsOldClientWithVersionUnsupported(t *testing.T) {
	if hub.ProtoVersion != 2 {
		t.Fatalf("ProtoVersion = %d，期望 2（新增 session.snapshot/session.history 必须升版）", hub.ProtoVersion)
	}
	// 旧驱动（v1）发来的任何一条帧：帧层就拒绝，错误链带 VERSION_UNSUPPORTED 语义。
	oldHello := []byte(`{"v":1,"id":"c1","method":"hello","params":{"install_id":"i-1"}}`)
	if _, err := hub.DecodeFrame(oldHello); !errors.Is(err, hub.ErrVersionMismatch) {
		t.Fatalf("旧版本帧未被拒绝：err = %v", err)
	} else if !strings.Contains(err.Error(), hub.ErrCodeVersionUnsupported) {
		t.Fatalf("版本拒绝的错误里没有 %s 语义：%v", hub.ErrCodeVersionUnsupported, err)
	}
	// 反向：新驱动写 v1 帧同样不该出线（编码侧拦）。
	if _, err := hub.EncodeFrame(hub.Frame{V: 1, Method: hub.MethodHello}); !errors.Is(err, hub.ErrVersionMismatch) {
		t.Fatalf("编码旧版本帧未被拒绝：%v", err)
	}
	// 新版本帧正常。
	if _, err := hub.DecodeFrame([]byte(`{"v":2,"id":"c2","method":"session.snapshot","params":{"session_id":"s1"}}`)); err != nil {
		t.Fatalf("v2 帧被拒绝：%v", err)
	}
	// 旧板子的身份（proto_version=1）与当前二进制不兼容：HubUPID.Validate 显式拒绝。
	stale := hub.HubUPID{InstallID: "i-1", PID: 1, StartedAt: time.Now(), BootID: "b-1", ProtoVersion: 1}
	if err := stale.Validate(); err == nil {
		t.Fatal("proto_version=1 的 HubUPID 通过校验：版本漂移必须显式失败")
	}
}

// 判据 5（契约侧）：两个新方法是驱动→板的已知方法，且方向查询一致。
func TestReadMethodsAreKnownDriverToBoard(t *testing.T) {
	for _, method := range []string{hub.MethodSessionSnapshot, hub.MethodSessionHistory} {
		if !hub.IsKnownMethod(method) {
			t.Fatalf("IsKnownMethod(%q) = false", method)
		}
		direction, ok := hub.MethodDirectionOf(method)
		if !ok || direction != hub.DirectionDriverToBoard {
			t.Fatalf("MethodDirectionOf(%q) = %q,%v，期望 driver_to_board", method, direction, ok)
		}
	}
	// interaction.answer 从 v1 起就在表里；本轮接实现，不改名不换向。
	if direction, ok := hub.MethodDirectionOf(hub.MethodInteractionAnswer); !ok || direction != hub.DirectionDriverToBoard {
		t.Fatalf("interaction.answer 方向变了：%q,%v", direction, ok)
	}
	// 新方法必须能构造请求帧（构造即过 IsKnownMethod 白名单）。
	if _, err := hub.NewRequestFrame("c1", hub.MethodSessionHistory, hub.SessionHistoryParams{SessionID: "s1", BeforeSeq: 40, Limit: 10}); err != nil {
		t.Fatalf("构造 session.history 请求失败：%v", err)
	}
}

// 窗口口径只有一处：NormalizeReadLimit 只做收敛，不引入第二个默认值。
func TestNormalizeReadLimitFollowsWindow(t *testing.T) {
	window := 200 // kernel/limit 出厂值 limits.history_window
	cases := []struct {
		limit int
		want  int
	}{
		{0, window},  // 不说 = 用窗口
		{-1, window}, // 负数 = 用窗口（参数校验另拦 <0，这里保证不放大）
		{50, 50},     // 小于窗口 = 原样
		{window, window},
		{window + 1, window}, // 不许放大小窗口
	}
	for _, c := range cases {
		if got := hub.NormalizeReadLimit(c.limit, window); got != c.want {
			t.Fatalf("NormalizeReadLimit(%d, %d) = %d，期望 %d", c.limit, window, got, c.want)
		}
	}
	if got := hub.NormalizeReadLimit(0, 0); got != hub.DefaultReadLimit {
		t.Fatalf("窗口未装配且 limit=0 时 = %d，期望 %d", got, hub.DefaultReadLimit)
	}
	if got := hub.NormalizeReadLimit(10, 0); got != 10 {
		t.Fatalf("窗口未装配时 10 条被改写成 %d", got)
	}
}

// 参数校验：空会话号 / 空交互号 / 空选项一律显式拒绝（不得"默认同意"）。
func TestReadParamsValidateRejectsEmptyCoordinates(t *testing.T) {
	if err := (hub.SessionSnapshotParams{}).Validate(); !errors.Is(err, hub.ErrMissingSessionID) {
		t.Fatalf("空 session_id 未被拒绝：%v", err)
	}
	if err := (hub.SessionSnapshotParams{SessionID: "s1", Limit: -1}).Validate(); !errors.Is(err, hub.ErrInvalidReadLimit) {
		t.Fatalf("负数 limit 未被拒绝：%v", err)
	}
	if err := (hub.SessionHistoryParams{SessionID: "  "}).Validate(); !errors.Is(err, hub.ErrMissingSessionID) {
		t.Fatalf("空白 session_id 未被拒绝：%v", err)
	}
	if err := (hub.InteractionAnswerParams{SessionID: "s1"}).Validate(); !errors.Is(err, hub.ErrMissingInteraction) {
		t.Fatalf("空 interaction_id 未被拒绝：%v", err)
	}
	if err := (hub.InteractionAnswerParams{SessionID: "s1", InteractionID: "d1"}).Validate(); !errors.Is(err, hub.ErrMissingOptionID) {
		t.Fatalf("空 option_id 未被拒绝：%v", err)
	}
	if err := (hub.InteractionAnswerParams{SessionID: "s1", InteractionID: "d1", OptionID: "approve"}).Validate(); err != nil {
		t.Fatalf("合法参数校验失败：%v", err)
	}
}

// 帧往返：三个方法的请求/回执都能过 JSONL（含待决项与行身份）。
func TestReadFramesRoundTrip(t *testing.T) {
	rows := []hub.ConversationRow{
		{RowSeq: 41, RowID: "row-41", Role: "user", Content: "往上滚一点就跳页——中文往返"},
		{RowSeq: 42, RowID: "row-42", Role: "assistant", Content: "anchor"},
	}
	snapshot := hub.SessionSnapshotResult{
		SessionID: "sess-1",
		State:     hub.SessionStateActive,
		Title:     "会话一",
		Rows:      rows,
		Window: hub.ReadWindow{
			Limit: 200, WindowSize: 200, HasMore: true, SeamFound: false, NextBeforeSeq: 41,
		},
		Interaction: &hub.InteractionView{
			ID: "dec-1", Question: "允许写主工作区吗？",
			Options:   []hub.InteractionOption{{ID: "approve", Label: "同意"}, {ID: "deny", Label: "拒绝"}},
			Risk:      "high",
			ToolName:  "bash",
			Preview:   "git commit -m x",
			TimeoutMS: 90000,
		},
		GeneratedAt: time.Now().UTC(),
	}
	frame, err := hub.NewResultFrame("c1", snapshot)
	if err != nil {
		t.Fatalf("构造 snapshot 回执失败：%v", err)
	}
	encoded, err := hub.EncodeFrame(frame)
	if err != nil {
		t.Fatalf("编码失败：%v", err)
	}
	back, err := hub.DecodeFrame(encoded)
	if err != nil {
		t.Fatalf("解码失败：%v", err)
	}
	var decoded hub.SessionSnapshotResult
	if err := back.DecodeResult(&decoded); err != nil {
		t.Fatalf("回执解码失败：%v", err)
	}
	if len(decoded.Rows) != 2 || decoded.Rows[0].RowID != "row-41" || decoded.Rows[0].Content != rows[0].Content {
		t.Fatalf("行往返不一致：%+v", decoded.Rows)
	}
	if decoded.Window.NextBeforeSeq != 41 || !decoded.Window.HasMore || decoded.Window.SeamFound {
		t.Fatalf("窗口往返不一致：%+v", decoded.Window)
	}
	if decoded.Interaction == nil || decoded.Interaction.ID != "dec-1" || len(decoded.Interaction.Options) != 2 ||
		decoded.Interaction.Options[0].ID != "approve" || decoded.Interaction.Risk != "high" {
		t.Fatalf("待决项往返不一致：%+v", decoded.Interaction)
	}

	// interaction.answer 的参数往返（幂等键必须上线）。
	request, err := hub.NewRequestFrame("c2", hub.MethodInteractionAnswer,
		hub.InteractionAnswerParams{SessionID: "sess-1", InteractionID: "dec-1", OptionID: "approve", ClientMsgID: "m-1"})
	if err != nil {
		t.Fatalf("构造 interaction.answer 失败：%v", err)
	}
	requestLine, err := hub.EncodeFrame(request)
	if err != nil {
		t.Fatalf("编码 interaction.answer 失败：%v", err)
	}
	requestBack, err := hub.DecodeFrame(requestLine)
	if err != nil {
		t.Fatalf("解码 interaction.answer 失败：%v", err)
	}
	var answer hub.InteractionAnswerParams
	if err := requestBack.DecodeParams(&answer); err != nil {
		t.Fatalf("参数解码失败：%v", err)
	}
	if answer.SessionID != "sess-1" || answer.InteractionID != "dec-1" || answer.OptionID != "approve" || answer.ClientMsgID != "m-1" {
		t.Fatalf("裁决参数往返不一致：%+v", answer)
	}
}
