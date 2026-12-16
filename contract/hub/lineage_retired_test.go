package hub_test

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/contract/hub"
)

// lineage_retired_test.go —— 契约 v34（docs/2026-12-12-child-session-management/plan.md §4.3，缺陷 D7）。
//
// v33 用四个**自报字段**表达会话从属关系（调用方自己说"我的上级是谁"）：全仓只有 Dot 派工
// 工具在发其中一个，且从不落盘。v34 把它们删掉，换成「调用方带 `child` 即作为下级建档；
// 上级是谁由 hub 从连接身份取」。本文件用反射钉住四件事：
//
//   - 四个 v33 字段在形状上**不存在**（不是 omitempty 藏起来，是没有这一格）；
//   - `SessionCreateParams.Child` 在，且 `ChildLaunchParams` 的七格齐全；
//   - `ProtoVersion` 是 34（删字段是破坏性变更，必须升版，让旧端显式拒绝而不是半懂）；
//   - 带旧键的帧仍能解码（旧键被忽略，不报错）。
//
// 为什么用反射而不是"编译不过就算"：字段被删后任何引用都是编译错误，编译器钉得住"没人再写"，
// 却钉不住"没人再加回来"——反射断言正是给"加回来"亮红的那一条。同理，本文件对**尚未落地**
// 的新符号只经反射与解析函数取，不直接点名：直接点名的话，红只剩一句编译错误，
// 看不到「字段还在、版本还是 33」这半边。

// v33RetiredFields 是「形状 → 被删字段名」的清单，本文件唯一一份。
var v33RetiredFields = []struct {
	shape  any
	field  string
	reason string
}{
	{hub.SessionEntry{}, "ParentSessionID", "索引行的所属对象：从属关系改由两侧落盘的拓扑表与溯源承载"},
	{hub.SessionCreateParams{}, "ParentSessionID", "建档时自报的父会话：改由 `child` 段 + 连接身份"},
	{hub.TurnOnParams{}, "RequesterSessionID", "自报的调用方会话：调用方只从连接身份取"},
	{hub.DotDispatchCreateParams{}, "OwnerSessionID", "派工自报的父会话：关系落在派工账本，不自报"},
}

func TestV33LineageFieldsAreRetired(t *testing.T) {
	for _, retired := range v33RetiredFields {
		shape := reflect.TypeOf(retired.shape)
		if _, ok := shape.FieldByName(retired.field); ok {
			t.Errorf("%s.%s 仍在契约里（v34 已删：%s）", shape.Name(), retired.field, retired.reason)
		}
	}
}

func TestSessionCreateParamsCarryChildLaunch(t *testing.T) {
	params := reflect.TypeOf(hub.SessionCreateParams{})
	field, ok := params.FieldByName("Child")
	if !ok {
		t.Fatalf("SessionCreateParams 没有 Child 段：v34 用它表达「作为调用方的下级建档」")
	}
	if tag := field.Tag.Get("json"); tag != "child,omitempty" {
		t.Fatalf("Child 的 json tag = %q，期望 child,omitempty", tag)
	}
	// 指针：nil = 顶层建档（不出现 `child` 键与出现一个空段不是一回事）。
	if field.Type.Kind() != reflect.Ptr {
		t.Fatalf("SessionCreateParams.Child 类型 = %s，期望指针（nil = 顶层建档）", field.Type)
	}
	child := field.Type.Elem()
	if child.Name() != "ChildLaunchParams" {
		t.Fatalf("SessionCreateParams.Child 的元素类型名 = %q，期望 ChildLaunchParams", child.Name())
	}

	// 八格齐全，snake_case，可选格 omitempty。
	// ParentCap 是 2026-12-07 用户裁决「子代理派发的权限按父封顶」的搬运格（父档只在
	// 派发那一刻拿得到，只能随建档档案交给子进程；本层不解读它）。
	want := map[string]string{
		"Kind":        "kind",
		"Title":       "title,omitempty",
		"Profile":     "profile,omitempty",
		"ToolsPolicy": "tools_policy,omitempty",
		"Workspace":   "workspace,omitempty",
		"ParentCap":   "parent_cap,omitempty",
		"Persistence": "persistence,omitempty",
		"MilestoneID": "milestone_id,omitempty",
	}
	if child.NumField() != len(want) {
		t.Errorf("ChildLaunchParams 字段数 = %d，期望 %d：%v", child.NumField(), len(want), want)
	}
	for name, tag := range want {
		got, exists := child.FieldByName(name)
		if !exists {
			t.Errorf("ChildLaunchParams 缺字段 %s", name)
			continue
		}
		if got.Tag.Get("json") != tag {
			t.Errorf("ChildLaunchParams.%s 的 json tag = %q，期望 %q", name, got.Tag.Get("json"), tag)
		}
	}
}

// TestSubagentListEntriesCarryBoardFields —— `execution.subagent_list` 的条目要喂得上 board：
// 会话 ID、标题、可见状态、最近一轮的终态、所属里程碑，五格都要在形状里。
func TestSubagentListEntriesCarryBoardFields(t *testing.T) {
	summary := reflect.TypeOf(hub.SubsessionSummary{})
	want := map[string]string{
		"SessionID":      "session_id,omitempty",
		"Title":          "title,omitempty",
		"Status":         "status,omitempty",
		"LastTurnStatus": "last_turn_status,omitempty",
		"MilestoneID":    "milestone_id,omitempty",
	}
	for name, tag := range want {
		got, ok := summary.FieldByName(name)
		if !ok {
			t.Errorf("SubsessionSummary 缺字段 %s（board 需要它）", name)
			continue
		}
		if got.Tag.Get("json") != tag {
			t.Errorf("SubsessionSummary.%s 的 json tag = %q，期望 %q", name, got.Tag.Get("json"), tag)
		}
	}
	if status, _ := summary.FieldByName("Status"); status.Type != reflect.TypeOf(dto.SessionStatus(0)) {
		t.Errorf("SubsessionSummary.Status 类型 = %s，期望 dto.SessionStatus（可见状态词表只有那一份）", status.Type)
	}
	if last, _ := summary.FieldByName("LastTurnStatus"); last.Type != reflect.TypeOf(dto.TurnStatus(0)) {
		t.Errorf("SubsessionSummary.LastTurnStatus 类型 = %s，期望 dto.TurnStatus（回合词表只有那一份）", last.Type)
	}

	// 带五格的条目是合法回执；旧条目（五格全缺）照旧合法。
	var full hub.SubsessionSummary
	if err := json.Unmarshal([]byte(`{"sub_id":"sub-1","session_id":"sess-child-1","title":"实现渲染件",`+
		`"status":"pending","last_turn_status":"completed","milestone_id":"ms-render"}`), &full); err != nil {
		t.Fatalf("带 board 字段的条目解不开：%v", err)
	}
	if full.SessionID != "sess-child-1" || full.Title != "实现渲染件" || full.MilestoneID != "ms-render" {
		t.Fatalf("带 board 字段的条目没解对：%+v", full)
	}
	if want, _ := dto.ParseSessionStatus("pending"); full.Status != want {
		t.Fatalf("条目 status = %q，期望 pending", full.Status)
	}
	if want, _ := dto.ParseTurnStatus("completed"); full.LastTurnStatus != want {
		t.Fatalf("条目 last_turn_status = %q，期望 completed", full.LastTurnStatus)
	}
	if err := full.Validate(); err != nil {
		t.Fatalf("带 board 字段的条目被 Validate 拒了：%v", err)
	}
	var old hub.SubsessionSummary
	if err := json.Unmarshal([]byte(`{"sub_id":"sub-2","state":"running"}`), &old); err != nil {
		t.Fatalf("旧条目解不开：%v", err)
	}
	if err := old.Validate(); err != nil {
		t.Fatalf("旧条目被 Validate 拒了：%v", err)
	}
}

func TestProtoVersionIs35(t *testing.T) {
	if hub.ProtoVersion != 35 {
		t.Fatalf("ProtoVersion = %d，期望 35（v35：退役 5 个旧子会话协议方法）", hub.ProtoVersion)
	}
}

// TestFramesWithRetiredKeysStillDecode —— 旧键在解码时被**忽略**而不是报错：v33 的帧
// 从未落盘，但同机可能还跑着旧进程；它发来的键不能让新板把整帧判成 BAD_FRAME。
func TestFramesWithRetiredKeysStillDecode(t *testing.T) {
	frames := []struct {
		name   string
		frame  string
		target any
	}{
		{"session.create",
			`{"v":` + jsonInt(hub.ProtoVersion) + `,"id":"c1","method":"session.create","params":{"session_id":"child","parent_session_id":"parent"}}`,
			&hub.SessionCreateParams{}},
		{"turn.on",
			`{"v":` + jsonInt(hub.ProtoVersion) + `,"id":"c2","method":"turn.on","params":{"session_id":"child","requester_session_id":"parent","input":{"text":"hi"}}}`,
			&hub.TurnOnParams{}},
		{"dot.dispatch.create",
			`{"v":` + jsonInt(hub.ProtoVersion) + `,"id":"c3","method":"dot.dispatch.create","params":{"owner_dot_id":"d1","key_session_id":"s","key_message_id":"m","owner_session_id":"dot-master","workers":[]}}`,
			&hub.DotDispatchCreateParams{}},
	}
	for _, one := range frames {
		decoded, err := hub.DecodeFrame([]byte(one.frame))
		if err != nil {
			t.Errorf("%s：带旧键的帧被拒：%v（旧键应被忽略）", one.name, err)
			continue
		}
		if err := decoded.DecodeParams(one.target); err != nil {
			t.Errorf("%s：带旧键的参数解不开：%v", one.name, err)
		}
	}
	// 索引行同理：带 `parent_session_id` 的行要能读回。
	var entry hub.SessionEntry
	if err := json.Unmarshal([]byte(`{"session_id":"child","state":"dormant","parent_session_id":"parent"}`), &entry); err != nil {
		t.Fatalf("带旧键的索引行解不开：%v", err)
	}
	if entry.SessionID != "child" {
		t.Fatalf("索引行没解对：%+v", entry)
	}
}

// TestSessionStatusPendingExists —— 「等待下级的上级是 pending」这句事实要有词可落；
// 词表仍然只有 `contract/dto` 这一份（这里只引，不另写）。
func TestSessionStatusPendingExists(t *testing.T) {
	parsed, ok := dto.ParseSessionStatus("pending")
	if !ok {
		t.Fatalf("dto 会话可见状态词表认不下 pending：SessionStatusPending 没加进唯一的词表")
	}
	if word := parsed.String(); word != "pending" {
		t.Fatalf("ParseSessionStatus(pending).String() = %q，期望 pending", word)
	}
	// 线上形状：`SessionEntry.status` 用同一个词。
	var entry hub.SessionEntry
	if err := json.Unmarshal([]byte(`{"session_id":"parent","status":"pending"}`), &entry); err != nil {
		t.Fatalf("status=pending 的索引行解不开：%v", err)
	}
	if entry.Status != parsed {
		t.Fatalf("索引行 status = %q，期望 pending", entry.Status)
	}
}

func jsonInt(value int) string {
	data, _ := json.Marshal(value)
	return string(data)
}
