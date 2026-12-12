package tui

// session_list_filter_test.go —— TUI 侧的会话列表过滤（B8-1，plan E11）。
//
// hub 的 `session.list` 保留下级会话行；TUI 与 GUI 各自按 `is_subsession` 过滤。
// 判据只有一份：`sessionRowVisible`（tui/sidebar.go）。GUI 的同一语义在
// gui/frontend/dist/session-list-filter.js 的 `sessionListRows`；跨语言不能共用
// 代码，因此两边的用例钉同一张输入/输出表：下级剔除、顶层保留、pending 保留
// （缺字段 = 顶层；字段只认布尔 true）。

import (
	"context"
	"testing"
	"time"

	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/driver/port"
)

func TestSessionRowVisible(t *testing.T) {
	cases := []struct {
		name    string
		row     protocol.SessionInfo
		visible bool
	}{
		{
			name:    "下级会话不出现",
			row:     protocol.SessionInfo{ID: "child", Status: protocol.SessionStatusPending, IsSubsession: true},
			visible: false,
		},
		{
			name:    "顶层会话保留",
			row:     protocol.SessionInfo{ID: "parent", Status: protocol.SessionStatusIdle},
			visible: true,
		},
		{
			name:    "等待下级的上级保留且状态词正确",
			row:     protocol.SessionInfo{ID: "waiting", Status: protocol.SessionStatusPending},
			visible: true,
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := sessionRowVisible(testCase.row.IsSubsession); got != testCase.visible {
				t.Fatalf("sessionRowVisible(%v) = %v, want %v", testCase.row.IsSubsession, got, testCase.visible)
			}
			if testCase.visible && testCase.row.Status == protocol.SessionStatusPending {
				if label := testCase.row.Status.String(); label != "pending" {
					t.Fatalf("pending 行的状态词 = %q, want pending", label)
				}
			}
		})
	}
}

func TestPendingSessionsSkipSubsessions(t *testing.T) {
	model := Model{snapshot: protocol.Snapshot{Sessions: []protocol.SessionInfo{
		{ID: "child", Status: protocol.SessionStatusAwaitingApproval, IsSubsession: true, ApprovalCount: 1},
		{ID: "peer", Status: protocol.SessionStatusAwaitingApproval, ApprovalCount: 1},
	}}}
	pending := model.pendingSessions()
	if len(pending) != 1 || pending[0].ID != "peer" {
		t.Fatalf("pendingSessions = %v, want 只有顶层 peer", pending)
	}
	if model.pendingApprovalCount() != 1 {
		t.Fatalf("pendingApprovalCount = %d, want 1（下级会话的待批不进入上级计数）", model.pendingApprovalCount())
	}
}

type sessionListCatalogStub struct {
	rows []port.SessionSummary
}

func (stub sessionListCatalogStub) ListSessions(context.Context) ([]port.SessionSummary, error) {
	return stub.rows, nil
}

func TestEnterSessionSkipsSubsessionsWhenAutoSelecting(t *testing.T) {
	now := time.Now().UTC()
	client := NewDriverClient(DriverPortSet{Catalog: sessionListCatalogStub{rows: []port.SessionSummary{
		{SessionID: "child-newest", IsSubsession: true, LastActiveAt: now},
		{SessionID: "parent-older", LastActiveAt: now.Add(-time.Hour)},
	}}}, DriverOptions{})

	got, err := client.enterSession(context.Background())
	if err != nil {
		t.Fatalf("enterSession: %v", err)
	}
	if got != "parent-older" {
		t.Fatalf("enterSession = %q, want parent-older（自动选取不得落进下级会话）", got)
	}
}
