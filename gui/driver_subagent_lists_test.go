package gui

// driver_subagent_lists_test.go —— B8-3：GUI 快照填充 `runtime.subagent_lists`。
//
// 判据（plan §4.9 B8 / `gui/frontend/dist/agent-tree-source.js`）：
//   · 代理树的唯一数据源是 `execution.subagent_list` 回执集合（每会话一份
//     `{session_id, subsessions}`），桥面必须把它填进快照的 `runtime.subagent_lists`；
//   · 递归读下级：根会话的回执里带 `session_id` 的条目要继续查（带 visited 去重、
//     深度上限 3 层），否则孙辈永远不会出现在树上；
//   · 树是**派生读面**：任一层读失败只上报一行、保留已取到的部分，不让整份快照失败
//     （否则一次子代理读抖动会把整个界面打成空白）。
//
// 同一个列表读法只有一份：`port.Subagents.SubagentList`（hubclient 已实现），本测试
// 用假端口证明装配器把它接进了快照，不在 gui 里另拼 hub 方法。

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/driver/port"
)

// stubSubagentLister 是 `port.Subagents` 的假实现：按会话回放回执，并记下调用顺序。
type stubSubagentLister struct {
	replies map[string]contracthub.SubagentListResult
	errs    map[string]error
	calls   []string
}

var _ port.Subagents = (*stubSubagentLister)(nil)

func (s *stubSubagentLister) SubagentList(_ context.Context, sessionID string) (contracthub.SubagentListResult, error) {
	s.calls = append(s.calls, sessionID)
	if err := s.errs[sessionID]; err != nil {
		return contracthub.SubagentListResult{}, err
	}
	return s.replies[sessionID], nil
}

func subagentSummary(subID, sessionID string) contracthub.SubsessionSummary {
	return contracthub.SubsessionSummary{
		SubsessionIdentity: contracthub.SubsessionIdentity{SubID: subID},
		SessionID:          sessionID,
		Title:              subID,
		Status:             dto.SessionStatusRunning,
	}
}

func newSubagentSnapshotDeps(t *testing.T, lister port.Subagents) (Dependencies, *reportRecorder) {
	t.Helper()
	reports := &reportRecorder{}
	deps, view := DriverDependencies(DriverPortSet{
		Catalog:   &stubCatalog{},
		Reads:     &stubReads{snapshot: port.Snapshot{SessionID: "root"}},
		Lifecycle: &stubLifecycle{},
		Turns:     &stubTurns{},
		Answers:   &stubAnswers{},
		Subagents: lister,
	}, DriverOptions{DriverID: "seelex-gui", InitialSessionID: "root", Report: reports.record})
	if view == nil {
		t.Fatalf("DriverDependencies 没有交出驱动侧视图状态")
	}
	return deps, reports
}

func decodeSubagentLists(t *testing.T, raw []json.RawMessage) []contracthub.SubagentListResult {
	t.Helper()
	receipts := make([]contracthub.SubagentListResult, 0, len(raw))
	for index, entry := range raw {
		var receipt contracthub.SubagentListResult
		if err := json.Unmarshal(entry, &receipt); err != nil {
			t.Fatalf("subagent_lists[%d] 不是可解回的 execution.subagent_list 回执：%v（原文 %s）", index, err, entry)
		}
		receipts = append(receipts, receipt)
	}
	return receipts
}

func receiptSessionIDs(receipts []contracthub.SubagentListResult) []string {
	ids := make([]string, len(receipts))
	for index, receipt := range receipts {
		ids[index] = receipt.SessionID
	}
	return ids
}

// TestViewSnapshotFillsSubagentListsRecursively 钉住：根 → 子 → 孙三层回执都进快照，
// 同一会话被两条条目指向时只读一次（visited 去重），顺序是发现顺序。
func TestViewSnapshotFillsSubagentListsRecursively(t *testing.T) {
	lister := &stubSubagentLister{replies: map[string]contracthub.SubagentListResult{
		"root": {
			SessionID: "root",
			Subsessions: []contracthub.SubsessionSummary{
				subagentSummary("c1", "child"),
				subagentSummary("c2", "child"), // 同一会话：只该继续查一次
			},
		},
		"child": {
			SessionID:   "child",
			Subsessions: []contracthub.SubsessionSummary{subagentSummary("g1", "grand")},
		},
		"grand": {
			SessionID:   "grand",
			Subsessions: []contracthub.SubsessionSummary{},
		},
	}}
	deps, _ := newSubagentSnapshotDeps(t, lister)

	snapshot, err := deps.ViewSnapshot.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("快照读取失败：%v", err)
	}
	receipts := decodeSubagentLists(t, snapshot.Runtime.SubagentLists)
	if got, want := receiptSessionIDs(receipts), []string{"root", "child", "grand"}; !equalStrings(got, want) {
		t.Fatalf("subagent_lists 的会话与顺序不对：got %v want %v", got, want)
	}
	if got, want := lister.calls, []string{"root", "child", "grand"}; !equalStrings(got, want) {
		t.Fatalf("递归读的调用序列不对（visited 没去重？）：got %v want %v", got, want)
	}
	if receipts[1].Subsessions[0].Title != "g1" {
		t.Fatalf("下级回执的摘要字段没有原样带进快照：%+v", receipts[1].Subsessions)
	}
}

// TestViewSnapshotCapsSubagentListDepth 钉住深度上限：链式 a→b→c→d 只读三层。
func TestViewSnapshotCapsSubagentListDepth(t *testing.T) {
	lister := &stubSubagentLister{replies: map[string]contracthub.SubagentListResult{
		"root": {SessionID: "root", Subsessions: []contracthub.SubsessionSummary{subagentSummary("b", "b")}},
		"b":    {SessionID: "b", Subsessions: []contracthub.SubsessionSummary{subagentSummary("c", "c")}},
		"c":    {SessionID: "c", Subsessions: []contracthub.SubsessionSummary{subagentSummary("d", "d")}},
		"d":    {SessionID: "d", Subsessions: []contracthub.SubsessionSummary{}},
	}}
	deps, _ := newSubagentSnapshotDeps(t, lister)

	snapshot, err := deps.ViewSnapshot.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("快照读取失败：%v", err)
	}
	receipts := decodeSubagentLists(t, snapshot.Runtime.SubagentLists)
	if got, want := receiptSessionIDs(receipts), []string{"root", "b", "c"}; !equalStrings(got, want) {
		t.Fatalf("深度上限没生效：got %v want %v", got, want)
	}
	if got, want := lister.calls, []string{"root", "b", "c"}; !equalStrings(got, want) {
		t.Fatalf("深度上限之外的会话也被读了：got %v want %v", got, want)
	}
}

// TestViewSnapshotKeepsPartialSubagentListsOnFailure 钉住：某一层读失败只上报、
// 保留已有回执，快照整体不失败（代理树是派生读面）。
func TestViewSnapshotKeepsPartialSubagentListsOnFailure(t *testing.T) {
	lister := &stubSubagentLister{
		replies: map[string]contracthub.SubagentListResult{
			"root": {SessionID: "root", Subsessions: []contracthub.SubsessionSummary{subagentSummary("c1", "child")}},
		},
		errs: map[string]error{"child": errors.New("SESSION_NOT_FOUND: child 不在")},
	}
	deps, reports := newSubagentSnapshotDeps(t, lister)

	snapshot, err := deps.ViewSnapshot.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("子代理列表读失败不该让整份快照失败：%v", err)
	}
	receipts := decodeSubagentLists(t, snapshot.Runtime.SubagentLists)
	if got, want := receiptSessionIDs(receipts), []string{"root"}; !equalStrings(got, want) {
		t.Fatalf("失败层的已取回执没有保留：got %v want %v", got, want)
	}
	joined := strings.Join(reports.messages, "\n")
	if !strings.Contains(joined, "execution.subagent_list") || !strings.Contains(joined, "child") {
		t.Fatalf("读失败没有经 report 通道点名会话与 RPC：%q", joined)
	}
}

// TestViewSnapshotWithoutSubagentPortLeavesListsEmpty 钉住未装配时的诚实行为：
// 不 panic、不编造回执。
func TestViewSnapshotWithoutSubagentPortLeavesListsEmpty(t *testing.T) {
	deps, _ := newSubagentSnapshotDeps(t, nil)
	snapshot, err := deps.ViewSnapshot.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("快照读取失败：%v", err)
	}
	if len(snapshot.Runtime.SubagentLists) != 0 {
		t.Fatalf("没有 Subagents 端口却产出了回执：%v", snapshot.Runtime.SubagentLists)
	}
}

func equalStrings(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for index := range got {
		if got[index] != want[index] {
			return false
		}
	}
	return true
}
