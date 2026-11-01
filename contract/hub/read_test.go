package hub_test

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract/hub"
)

// 判据 4（契约侧，wi-p5-approval-truth → wi-p5-orphan）：ProtoVersion 升到 4，
// 且**任何旧版本**客户端握手都得到 VERSION_UNSUPPORTED**——不是静默降级、
// 不是"先试试看"。
//
// 为什么 v1/v2/v3 都必须被拒：v3 给 ApprovalEventPayload 加了可选 `interaction`
// 投影（v2 板子读不懂 → 待批卡"在但没选项"）；v4 又加了 `host_upid` 与两个
// 新方法名 `orphan.list` / `orphan.dispose`（旧板子只认得出方法表里的名字，
// 会把孤儿卡当成"没有孤儿"）。半懂状态比直接拒绝更难查，所以版本必须逐字相等。
func TestProtoVersionFourRejectsOldClientsWithVersionUnsupported(t *testing.T) {
	if hub.ProtoVersion != 4 {
		t.Fatalf("ProtoVersion = %d，期望 4（孤儿处置口新增两个方法名 + 审批载荷带开卡宿主）", hub.ProtoVersion)
	}
	// v4 是**两处**扩展合起来的版本：`wi-p5-approval-truth` 的审批事实、
	// `wi-p5-proposal` 的十字段提案（`InteractionView.proposal`）、以及
	// `wi-p5-orphan` 的孤儿处置口（`host_upid` + `orphan.list` / `orphan.dispose`）。
	// 旧板子读不懂其中任何一项，都会退化成"有按钮没证据"或"看不见谁能处置"，所以统一拒。
	for _, version := range []int{1, 2, 3} {
		frame := []byte(`{"v":` + strconv.Itoa(version) + `,"id":"c1","method":"hello","params":{"install_id":"i-1"}}`)
		if _, err := hub.DecodeFrame(frame); !errors.Is(err, hub.ErrVersionMismatch) {
			t.Fatalf("v%d 帧未被拒绝：err = %v", version, err)
		} else if !strings.Contains(err.Error(), hub.ErrCodeVersionUnsupported) {
			t.Fatalf("v%d 的版本拒绝错误里没有 %s 语义：%v", version, hub.ErrCodeVersionUnsupported, err)
		}
		// 反向：编码侧同样不许把旧版本帧写出去。
		if _, err := hub.EncodeFrame(hub.Frame{V: version, Method: hub.MethodHello}); !errors.Is(err, hub.ErrVersionMismatch) {
			t.Fatalf("编码 v%d 帧未被拒绝：%v", version, err)
		}
	}
	// 本版本帧正常（含本轮新增/沿用的两个只读方法与两个孤儿处置方法）。
	if _, err := hub.DecodeFrame([]byte(`{"v":4,"id":"c2","method":"session.snapshot","params":{"session_id":"s1"}}`)); err != nil {
		t.Fatalf("v4 帧被拒绝：%v", err)
	}
	if _, err := hub.DecodeFrame([]byte(`{"v":4,"id":"c3","method":"orphan.list","params":{}}`)); err != nil {
		t.Fatalf("v4 的 orphan.list 帧被拒绝：%v", err)
	}
	// 旧板子的身份（proto_version=3）与当前二进制不兼容：HubUPID.Validate 显式拒绝。
	stale := hub.HubUPID{InstallID: "i-1", PID: 1, StartedAt: time.Now(), BootID: "b-1", ProtoVersion: 3}
	if err := stale.Validate(); err == nil {
		t.Fatal("proto_version=3 的 HubUPID 通过校验：版本漂移必须显式失败")
	}
}

// 判据（wi-p5-proposal）：`InteractionView.proposal` 是**原样透传**——板子不解析、
// 不重排、不补默认值。这里用一份十字段 JSON 走一遍 payload 编解码 + 重放折叠，
// 要求字节与重放后的视图逐字相等（少一个字段就是"卡片上少了证据"）。
func TestApprovalPayloadCarriesProposalVerbatim(t *testing.T) {
	proposal := []byte(`{"intent":"调用工具 bash：go build ./...","lineage":["fact:tool:bash"],` +
		`"touches":{"commands":["go build ./..."],"unknown":["paths","hosts"]},` +
		`"blast_radius":"未申报；Risk=high 只是上界近似（Fog）。","reversibility":"unknown",` +
		`"rollback_plan":"未申报：放行前先立 checkpoint。","evidence_refs":["fact:tool-preview:go build ./..."],` +
		`"cost":"1 次工具调用；窗口 2m0s，超时后默认不执行。",` +
		`"idempotency_key":"tool:bash|session:s1|args:1122334455667788","expires_at":"2026-11-05T09:32:00Z"}`)
	payload, err := json.Marshal(hub.ApprovalEventPayload{
		DecisionID: "dec-proposal-1",
		Interaction: &hub.InteractionView{
			ID: "dec-proposal-1", Question: "允许执行 bash 吗", Risk: "high", ToolName: "bash",
			Options:  []hub.InteractionOption{{ID: "allow", Label: "同意"}},
			Proposal: proposal,
		},
	})
	if err != nil {
		t.Fatalf("编码载荷: %v", err)
	}
	facts := hub.OpenBusyFacts([]hub.JournalEvent{
		{Seq: 1, Kind: hub.HostEventApprovalOpened, Payload: payload},
	})
	if len(facts.Prompts) != 1 {
		t.Fatalf("带提案的审批投影 = %d 条，期望 1", len(facts.Prompts))
	}
	restored := facts.Prompts[0].Interaction
	if len(restored.Proposal) == 0 {
		t.Fatal("重放后 proposal 丢了：板子重启会渲染出有按钮没证据的卡（v4 升版要防的就是这个）")
	}
	if string(restored.Proposal) != string(proposal) {
		t.Fatalf("重放前后提案字节不等：\n前 %s\n后 %s", proposal, restored.Proposal)
	}
	if len(restored.Options) != 1 || restored.Options[0].ID != "allow" {
		t.Fatalf("重放后选项表 = %v", restored.Options)
	}
	t.Logf("透传读数：提案 %d 字节，重放后逐字相等；选项 %d 个", len(restored.Proposal), len(restored.Options))
}

// 判据 3（契约侧）：审批事实的载荷能带**可读投影**，并且重放扫描能把它折回来。
//
// 这是"hub 重启后待批投影重建不出来"（缺口 ③）在契约层的判据：只有
// ApprovalEventPayload 带上 interaction，OpenBusyFacts 才拿得到 question/options。
func TestApprovalPayloadCarriesProjectionThroughReplay(t *testing.T) {
	payload, err := json.Marshal(hub.ApprovalEventPayload{
		DecisionID: "dec-1",
		Interaction: &hub.InteractionView{
			ID: "dec-1", Question: "允许写主工作区吗？", Risk: "high", ToolName: "bash",
			Options: []hub.InteractionOption{{ID: "approve", Label: "同意"}, {ID: "deny", Label: "拒绝"}},
		},
	})
	if err != nil {
		t.Fatalf("编码载荷: %v", err)
	}
	facts := hub.OpenBusyFacts([]hub.JournalEvent{
		{Seq: 1, Kind: hub.HostEventApprovalOpened, Payload: payload},
	})
	if len(facts.Approvals) != 1 || facts.Approvals[0] != "dec-1" {
		t.Fatalf("未结案审批 = %v，期望 [dec-1]", facts.Approvals)
	}
	if len(facts.Prompts) != 1 {
		t.Fatalf("带投影的审批 = %d 条，期望 1（投影没随载荷回来）", len(facts.Prompts))
	}
	prompt := facts.Prompts[0]
	if prompt.DecisionID != "dec-1" || prompt.Interaction.Question != "允许写主工作区吗？" {
		t.Fatalf("重建出的投影 = %+v", prompt)
	}
	if len(prompt.Interaction.Options) != 2 || prompt.Interaction.Options[0].ID != "approve" {
		t.Fatalf("重建出的选项表 = %+v（顺序即界面顺序）", prompt.Interaction.Options)
	}
	// 老数据（只有 decision_id）：仍在 Approvals 里，但**不许**伪造投影。
	legacy := hub.OpenBusyFacts([]hub.JournalEvent{
		{Seq: 1, Kind: hub.HostEventApprovalOpened, Payload: []byte(`{"decision_id":"dec-old"}`)},
	})
	if len(legacy.Approvals) != 1 || len(legacy.Prompts) != 0 {
		t.Fatalf("老数据重建 = %+v，期望只有身份、没有投影", legacy)
	}
	// 结案后两样都消失（不能留下一条"结案了但卡还在"的记录）。
	closed := hub.OpenBusyFacts([]hub.JournalEvent{
		{Seq: 1, Kind: hub.HostEventApprovalOpened, Payload: payload},
		{Seq: 2, Kind: hub.HostEventApprovalClosed, Payload: []byte(`{"decision_id":"dec-1","option_id":"approve"}`)},
	})
	if len(closed.Approvals) != 0 || len(closed.Prompts) != 0 {
		t.Fatalf("结案后仍留 = %+v", closed)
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
