package model_test

// state_subagent_lists_test.go —— B8-3：快照运行投影承载 `execution.subagent_list`
// 回执集合（`runtime.subagent_lists`）。
//
// 形状 owner 是 `contract/hub.SubagentListResult`：本包**不能** import `contract/hub`
// （hub 反向依赖本包，会成环），所以 `RuntimeState.SubagentLists` 原样承载回执 JSON
// 字节。本用例是那条跨包一致性的钉子——把 hub 回执写进快照、序列化、再解回 hub
// 类型，字段必须一字不差（防止"镜像 DTO 漂移"这类洞）。

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	model "github.com/RedHuang-0622/seelex/contract/protocol"
)

func TestRuntimeStateSubagentListsCarryHubReceipts(t *testing.T) {
	receipt := contracthub.SubagentListResult{
		SessionID: "root",
		Subsessions: []contracthub.SubsessionSummary{
			{
				SubsessionIdentity: contracthub.SubsessionIdentity{SubID: "sub-1", Role: "reviewer"},
				State:              contracthub.SubsessionStateRunning,
				SessionID:          "child",
				Title:              "审阅者",
				Status:             dto.SessionStatusRunning,
				LastTurnStatus:     dto.TurnCompleted,
				MilestoneID:        "ms-1",
			},
		},
	}
	raw, err := json.Marshal(receipt)
	if err != nil {
		t.Fatalf("序列化 hub 回执失败：%v", err)
	}

	snapshot := model.Snapshot{
		ProtocolVersion: model.ProtocolVersion,
		Session:         model.SessionState{ID: "root"},
		Runtime:         model.RuntimeState{SubagentLists: []json.RawMessage{raw}},
	}
	payload, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatalf("序列化快照失败：%v", err)
	}
	if !strings.Contains(string(payload), `"subagent_lists":[`) {
		t.Fatalf("快照 wire 里没有 runtime.subagent_lists：%s", payload)
	}

	var decoded struct {
		Runtime struct {
			SubagentLists []contracthub.SubagentListResult `json:"subagent_lists"`
		} `json:"runtime"`
	}
	if err := json.Unmarshal(payload, &decoded); err != nil {
		t.Fatalf("解回 hub 回执失败：%v", err)
	}
	if len(decoded.Runtime.SubagentLists) != 1 {
		t.Fatalf("subagent_lists 回执条数不对：%+v", decoded.Runtime.SubagentLists)
	}
	got := decoded.Runtime.SubagentLists[0]
	if got.SessionID != "root" || len(got.Subsessions) != 1 {
		t.Fatalf("回执身份丢失：%+v", got)
	}
	summary := got.Subsessions[0]
	if summary.SubID != "sub-1" || summary.SessionID != "child" || summary.Title != "审阅者" ||
		summary.Status != dto.SessionStatusRunning || summary.LastTurnStatus != dto.TurnCompleted ||
		summary.MilestoneID != "ms-1" || summary.Role != "reviewer" {
		t.Fatalf("回执摘要字段在快照往返后漂移：%+v", summary)
	}
}

func TestRuntimeStateSubagentListsAreOmittedWhenEmpty(t *testing.T) {
	payload, err := json.Marshal(model.Snapshot{})
	if err != nil {
		t.Fatalf("序列化空快照失败：%v", err)
	}
	if strings.Contains(string(payload), "subagent_lists") {
		t.Fatalf("空集合不该落 wire 键（omitempty）：%s", payload)
	}
}

// TestCloneSnapshotDetachesSubagentLists 钉住克隆语义：快照是并发共享值，
// 克隆出来的回执字节不能与源快照共用底层数组。
func TestCloneSnapshotDetachesSubagentLists(t *testing.T) {
	source := model.Snapshot{
		Runtime: model.RuntimeState{SubagentLists: []json.RawMessage{json.RawMessage(`{"session_id":"root"}`)}},
	}
	cloned := model.CloneSnapshot(source)
	original := string(source.Runtime.SubagentLists[0])
	cloned.Runtime.SubagentLists[0][0] = '['
	if string(source.Runtime.SubagentLists[0]) != original {
		t.Fatalf("CloneSnapshot 没有深拷贝 subagent_lists：源快照被克隆改动污染")
	}
}
