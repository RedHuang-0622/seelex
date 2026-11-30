package gui

import (
	"context"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// bridge_dot_board_test.go —— v30 M4/S19 补全的两条只读面与 dot.edit update 的桥判据：
// 桥只转发，管辖/词表判据都在板侧。

type stubDotTaskBoard struct {
	dotID    string
	markRead bool
	Records  []dto.TaskDispatchKVView
}

func (s *stubDotTaskBoard) ListDotDispatches(_ context.Context, dotID string, markRead bool) ([]dto.TaskDispatchKVView, error) {
	s.dotID, s.markRead = dotID, markRead
	return s.Records, nil
}

type stubDotChatSessions struct {
	dotID    string
	Sessions []dto.ChatSessionView
}

func (s *stubDotChatSessions) ListDotChatSessions(_ context.Context, dotID string) ([]dto.ChatSessionView, error) {
	s.dotID = dotID
	return s.Sessions, nil
}

// TestDotPanelTaskBoardAndChatSessionsForward —— dots 面板两条数据面原样转发。
func TestDotPanelTaskBoardAndChatSessionsForward(t *testing.T) {
	board := &stubDotTaskBoard{Records: []dto.TaskDispatchKVView{{
		DispatchID: "dsp-1", OwnerDotID: "dot-atlas", InstructionSummary: "把导出提速",
		Workers: []dto.WorkerAssignmentView{{WorkerSessionID: "ses-w1", Status: "running"}},
	}}}
	sessions := &stubDotChatSessions{Sessions: []dto.ChatSessionView{{
		SessionID: "cs-g", Kind: "group", Title: "全链路群", OwnerDotID: "dot-atlas",
		Members: []string{"dot-atlas", "dot-vesper"},
	}}}
	deps := newFakeApplication().deps()
	deps.DotTaskBoard = board
	deps.DotChatSessions = sessions
	bridge, err := NewBridge(deps, Options{ProjectRoot: t.TempDir()})
	if err != nil {
		t.Fatalf("NewBridge: %v", err)
	}

	records, err := bridge.DotTaskBoard("dot-atlas", true)
	if err != nil || len(records) != 1 || records[0].DispatchID != "dsp-1" {
		t.Fatalf("任务看板转发: %v %+v", err, records)
	}
	if board.dotID != "dot-atlas" || !board.markRead {
		t.Fatalf("markRead 必须透传（点阅即消费）: %+v", board)
	}
	listed, err := bridge.DotChatSessions("dot-atlas")
	if err != nil || len(listed) != 1 || len(listed[0].Members) != 2 {
		t.Fatalf("聊天窗口列表转发: %v %+v", err, listed)
	}
	if sessions.dotID != "dot-atlas" {
		t.Fatalf("dotID 透传: %q", sessions.dotID)
	}
}

type stubDotActions struct {
	unwiredDotActions
	updatedID   string
	updatedSpec dto.DotSpec
	View        dto.DotView
}

func (s *stubDotActions) DotUpdate(_ context.Context, id string, spec dto.DotSpec) (dto.DotView, error) {
	s.updatedID, s.updatedSpec = id, spec
	return s.View, nil
}

// TestDotUpdateForwardsIdentityFields —— dot.edit update 的身份字段原样转发
// （D11 第二处的保存路径：自定义提示词 + 多项目路由说明）。
func TestDotUpdateForwardsIdentityFields(t *testing.T) {
	actions := &stubDotActions{View: dto.DotView{ID: "dot-atlas", CustomPrompt: "新口径"}}
	deps := newFakeApplication().deps()
	deps.DotActions = actions
	bridge, err := NewBridge(deps, Options{ProjectRoot: t.TempDir()})
	if err != nil {
		t.Fatalf("NewBridge: %v", err)
	}
	view, err := bridge.DotUpdate("dot-atlas", "atlas", "atlas-pack", "你是结算域管家", "结算归我，网关归 vesper",
		[]dto.ProjectRouteEntry{{WorkspaceID: "proj-a", ResponsibilityNote: "结算与对账"}})
	if err != nil {
		t.Fatalf("DotUpdate: %v", err)
	}
	if view.ID != "dot-atlas" {
		t.Fatalf("回执投影: %+v", view)
	}
	if actions.updatedID != "dot-atlas" || actions.updatedSpec.CustomPrompt != "你是结算域管家" {
		t.Fatalf("自定义提示词未透传: %+v", actions)
	}
	if actions.updatedSpec.ProjectMap.MergedRoutingSummary != "结算归我，网关归 vesper" {
		t.Fatalf("路由说明未透传: %+v", actions.updatedSpec.ProjectMap)
	}
	if len(actions.updatedSpec.ProjectMap.Projects) != 1 ||
		actions.updatedSpec.ProjectMap.Projects[0].WorkspaceID != "proj-a" {
		t.Fatalf("逐项目路由行未透传: %+v", actions.updatedSpec.ProjectMap.Projects)
	}
}
