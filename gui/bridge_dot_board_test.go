package gui

import (
	"context"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// bridge_dot_board_test.go —— v30 M4/S19 + Batch 2 的任务看板/聊天窗口桥判据：
// 桥只转发，管辖/词表判据都在板侧。

type stubDotTaskBoard struct {
	dotID       string
	markRead    bool
	cancelActor string
	cancelID    string
	resumeActor string
	resumeWork  string
	resumeMsg   string
	Records     []dto.TaskDispatchKVView
}

func (s *stubDotTaskBoard) ListDotDispatches(_ context.Context, dotID string, markRead bool) ([]dto.TaskDispatchKVView, error) {
	s.dotID, s.markRead = dotID, markRead
	return s.Records, nil
}

func (s *stubDotTaskBoard) CancelDotDispatch(_ context.Context, actorDotID, dispatchID string) (contracthub.DotCancelDispatchResult, error) {
	s.cancelActor, s.cancelID = actorDotID, dispatchID
	return contracthub.DotCancelDispatchResult{Interrupted: []string{"ses-w1"}}, nil
}

func (s *stubDotTaskBoard) ResumeDotWorker(_ context.Context, actorDotID, workerSessionID, consentMessageID, _ string) (contracthub.DotResumeWorkerResult, error) {
	s.resumeActor, s.resumeWork, s.resumeMsg = actorDotID, workerSessionID, consentMessageID
	return contracthub.DotResumeWorkerResult{Resumed: true}, nil
}

type stubDotChatSessions struct {
	dotID    string
	created  dto.ChatSessionView
	invited  string
	left     string
	deleted  string
	Sessions []dto.ChatSessionView
}

func (s *stubDotChatSessions) ListDotChatSessions(_ context.Context, dotID string) ([]dto.ChatSessionView, error) {
	s.dotID = dotID
	return s.Sessions, nil
}

func (s *stubDotChatSessions) CreateDotChat(_ context.Context, ownerDotID, kind, title, coordinatorDotID string, memberDotIDs []string) (dto.ChatSessionView, error) {
	s.created = dto.ChatSessionView{
		SessionID: "cs-new", Kind: dto.DotChatKind(kind), Title: title,
		OwnerDotID: ownerDotID, CoordinatorDotID: coordinatorDotID, Members: memberDotIDs,
	}
	return s.created, nil
}

func (s *stubDotChatSessions) InviteDotChat(_ context.Context, sessionID, _, dotID, _ string) (dto.ChatSessionView, error) {
	s.invited = sessionID + ":" + dotID
	return dto.ChatSessionView{SessionID: sessionID, Members: []string{dotID}}, nil
}

func (s *stubDotChatSessions) LeaveDotChat(_ context.Context, sessionID, dotID string) (dto.ChatSessionView, error) {
	s.left = sessionID + ":" + dotID
	return dto.ChatSessionView{SessionID: sessionID}, nil
}

func (s *stubDotChatSessions) DeleteDotChat(_ context.Context, sessionID, actorDotID string) error {
	s.deleted = sessionID + ":" + actorDotID
	return nil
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
	// Batch 2 写路径与派发干预转发
	created, err := bridge.DotChatCreate("dot-atlas", "group", "新群", "dot-vesper", []string{"dot-atlas", "dot-vesper"})
	if err != nil || created.SessionID != "cs-new" || created.CoordinatorDotID != "dot-vesper" {
		t.Fatalf("DotChatCreate 转发: %v %+v", err, created)
	}
	if _, err := bridge.DotChatInvite("cs-new", "dot-atlas", "dot-qa", "member"); err != nil || sessions.invited != "cs-new:dot-qa" {
		t.Fatalf("DotChatInvite 转发: %v %q", err, sessions.invited)
	}
	if _, err := bridge.DotChatLeave("cs-new", "dot-qa"); err != nil || sessions.left != "cs-new:dot-qa" {
		t.Fatalf("DotChatLeave 转发: %v %q", err, sessions.left)
	}
	if ok, err := bridge.DotChatDelete("cs-new", "dot-atlas"); err != nil || !ok || sessions.deleted != "cs-new:dot-atlas" {
		t.Fatalf("DotChatDelete 转发: %v %v %q", err, ok, sessions.deleted)
	}
	cancelRes, err := bridge.DotCancelDispatch("dot-atlas", "dsp-1")
	if err != nil || len(cancelRes.Interrupted) != 1 || board.cancelID != "dsp-1" {
		t.Fatalf("DotCancelDispatch 转发: %v %+v", err, cancelRes)
	}
	resumeRes, err := bridge.DotResumeWorker("dot-atlas", "ses-w1", "msg-human-1", "允许写文件")
	if err != nil || !resumeRes.Resumed || board.resumeMsg != "msg-human-1" {
		t.Fatalf("DotResumeWorker 转发: %v %+v", err, resumeRes)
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
