package server

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

type fakeDispatchSettlement struct {
	payload map[string]any
}

func (f *fakeDispatchSettlement) OnWorkerTurnTerminal(context.Context, string, string, []contracthub.HostEvent) map[string]any {
	return f.payload
}

// TestWorkerSettledBroadcastsBoardEventWithKindPayload 钉住 Worker 终态广播的帧形状：
// 帧 kind 必须是 board.event，业务 kind 放在载荷里；把业务 kind 当帧 kind 会被
// Fanout 判成 unknown push kind 丢弃，前端的实时看板就永远收不到刷新。
func TestWorkerSettledBroadcastsBoardEventWithKindPayload(t *testing.T) {
	push := apphub.NewFanout(apphub.FanoutOptions{Now: func() time.Time { return fixedNow }})
	leases := apphub.NewMemoryLeases()
	leases.Now = func() time.Time { return fixedNow }
	settlement := &fakeDispatchSettlement{payload: map[string]any{
		"dot_id": "dot-1", "dispatch_id": "dsp-1", "status": "done", "aggregate": "done",
	}}
	h := newHarnessWithOptions(t, Options{
		Index:              apphub.NewMemoryIndex(),
		Leases:             leases,
		Push:               push,
		DispatchSettlement: settlement,
		Now:                func() time.Time { return fixedNow },
	})
	host := h.dialAndHello()
	upid := mustRegister(t, host, hostRun("s-worker-board", 0, fixedNow)).Lease.UPID
	driver := h.dialAndHello()
	registerBoardObserver(t, driver, "obs-dot-board")

	payload, _ := json.Marshal(map[string]any{"turn_id": "t-1"})
	host.mustRequest(contracthub.MethodHostEventPublish, contracthub.HostEventPublishParams{
		UPID: upid,
		Events: []contracthub.HostLiveEvent{{
			Kind: contracthub.HostEventTurnCompleted, Payload: payload,
		}},
	})

	event, ok := readBoardEvent(t, driver, 2*time.Second)
	if !ok {
		t.Fatal("Worker 终态没有广播 board.event（帧 kind 误填业务 kind 会被 Fanout 丢弃）")
	}
	if event["kind"] != "dot.board.worker_settled" {
		t.Fatalf("广播载荷 kind = %v，want dot.board.worker_settled（%+v）", event["kind"], event)
	}
	if event["dot_id"] != "dot-1" || event["dispatch_id"] != "dsp-1" || event["status"] != "done" {
		t.Fatalf("广播载荷丢失结算字段：%+v", event)
	}
}

type fakeBoardEventDotRegistry struct {
	apphub.DotRegistry
	dots map[string]dto.DotView
}

func (r *fakeBoardEventDotRegistry) List(context.Context) ([]dto.DotView, error) {
	out := make([]dto.DotView, 0, len(r.dots))
	for _, v := range r.dots {
		out = append(out, v)
	}
	return out, nil
}

func (r *fakeBoardEventDotRegistry) Create(_ context.Context, spec dto.DotSpec, projectID string) (dto.DotView, error) {
	if r.dots == nil {
		r.dots = map[string]dto.DotView{}
	}
	id := "dot-" + spec.Name
	v := dto.DotView{ID: id, Name: spec.Name, Plugin: spec.Plugin, Project: projectID, Status: "unbound"}
	r.dots[id] = v
	return v, nil
}

func (r *fakeBoardEventDotRegistry) BindMaster(_ context.Context, id, sessionID string) (dto.DotView, error) {
	v := r.dots[id]
	v.Status = "bound"
	v.MasterSessionRef = &dto.ConversationSessionRef{Kind: dto.ConversationMain, SessionID: sessionID}
	r.dots[id] = v
	return v, nil
}

func (r *fakeBoardEventDotRegistry) UnbindMaster(_ context.Context, id string) (dto.DotView, error) {
	v := r.dots[id]
	v.Status = "unbound"
	v.MasterSessionRef = nil
	r.dots[id] = v
	return v, nil
}

func (r *fakeBoardEventDotRegistry) Delete(_ context.Context, id string) error {
	delete(r.dots, id)
	return nil
}

func (r *fakeBoardEventDotRegistry) Limit() int { return 8 }

type fakeBoardEventChatManager struct {
	sessions map[string]dto.ChatSessionView
}

func (m *fakeBoardEventChatManager) List(context.Context, string) ([]dto.ChatSessionView, error) {
	return nil, nil
}

func (m *fakeBoardEventChatManager) Create(_ context.Context, input apphub.ChatCreateInput) (dto.ChatSessionView, error) {
	if m.sessions == nil {
		m.sessions = map[string]dto.ChatSessionView{}
	}
	v := dto.ChatSessionView{
		SessionID:  "cs-group-1",
		Kind:       dto.DotChatKind(input.Kind),
		Title:      input.Title,
		OwnerDotID: input.OwnerDotID,
		Members:    append([]string{input.OwnerDotID}, input.Members...),
	}
	m.sessions[v.SessionID] = v
	return v, nil
}

func (m *fakeBoardEventChatManager) Invite(context.Context, string, string, string, string) (dto.ChatSessionView, error) {
	return dto.ChatSessionView{}, nil
}

func (m *fakeBoardEventChatManager) Leave(context.Context, string, string) (dto.ChatSessionView, error) {
	return dto.ChatSessionView{}, nil
}

func (m *fakeBoardEventChatManager) Summon(_ context.Context, caller, target, _ string) (dto.ChatSessionView, error) {
	return dto.ChatSessionView{SessionID: "cs-a2a-1", Kind: "dot_a2a", OwnerDotID: caller, Members: []string{caller, target}}, nil
}

func (m *fakeBoardEventChatManager) Delete(_ context.Context, sessionID, _ string) error {
	delete(m.sessions, sessionID)
	return nil
}

// TestDotLifecycleAndChatBroadcastSessionsChanged 钉住 Dot 建档/群聊增删的
// sessions.changed 板级广播：前端任务列表与 SSE 客户端必须实时收到刷新信号。
func TestDotLifecycleAndChatBroadcastSessionsChanged(t *testing.T) {
	push := apphub.NewFanout(apphub.FanoutOptions{Now: func() time.Time { return fixedNow }})
	dots := &fakeBoardEventDotRegistry{}
	chats := &fakeBoardEventChatManager{}
	h := newHarnessWithOptions(t, Options{
		Index:               apphub.NewMemoryIndex(),
		Leases:              apphub.NewMemoryLeases(),
		Push:                push,
		Dots:                dots,
		ChatSessionsManager: chats,
		Now:                 func() time.Time { return fixedNow },
	})
	requester := h.dialAndHello()
	driver := h.dialAndHello()
	registerBoardObserver(t, driver, "obs-dot-sessions")

	// 1. dot.edit create 必须广播 sessions.changed（带 s-dot-alpha）。
	requester.mustRequest(contracthub.MethodDotEdit, contracthub.DotEditParams{
		Op:   contracthub.DotOpCreate,
		Spec: &dto.DotSpec{Name: "alpha"},
	})
	ev, ok := readBoardEvent(t, driver, 2*time.Second)
	if !ok || ev["kind"] != "sessions.changed" {
		t.Fatalf("dot.edit create 应广播 sessions.changed，实际 ok=%v ev=%+v", ok, ev)
	}

	// 2. dot.chat.create 必须广播 sessions.changed。
	requester.mustRequest(contracthub.MethodDotChatCreate, contracthub.DotChatCreateParams{
		OwnerDotID: "dot-alpha",
		Kind:       dto.DotChatKindGroup,
		Title:      "测试群聊",
	})
	ev, ok = readBoardEvent(t, driver, 2*time.Second)
	if !ok || ev["kind"] != "sessions.changed" {
		t.Fatalf("dot.chat.create 应广播 sessions.changed，实际 ok=%v ev=%+v", ok, ev)
	}

	// 3. dot.chat.delete 必须广播 sessions.changed。
	requester.mustRequest(contracthub.MethodDotChatDelete, contracthub.DotChatDeleteParams{
		SessionID:  "cs-group-1",
		ActorDotID: "dot-alpha",
	})
	ev, ok = readBoardEvent(t, driver, 2*time.Second)
	if !ok || ev["kind"] != "sessions.changed" {
		t.Fatalf("dot.chat.delete 应广播 sessions.changed，实际 ok=%v ev=%+v", ok, ev)
	}
}

// TestDotDispatchPartialRejectionStillBroadcastsBoardEvent 钉住部分派发成功时
// 不得因为同批有被拒 Worker 而漏发 dot.board.dispatched。
func TestDotDispatchPartialRejectionStillBroadcastsBoardEvent(t *testing.T) {
	push := apphub.NewFanout(apphub.FanoutOptions{Now: func() time.Time { return fixedNow }})
	board := &fakeDispatchBoard{dispatchID: "dsp-partial"}
	binder := &fakeDispatchBinder{bindings: map[string]string{}}
	h := newHarnessWithOptions(t, Options{
		Index:           apphub.NewMemoryIndex(),
		Leases:          apphub.NewMemoryLeases(),
		Push:            push,
		DispatchBoard:   board,
		WorkspaceBinder: binder,
		ResolveSubagentRole: func(role string) (string, string) {
			if role == "bad-role" {
				return "", "角色不存在"
			}
			return "general-purpose", ""
		},
		Now: func() time.Time { return fixedNow },
	})
	requester := h.dialAndHello()
	driver := h.dialAndHello()
	registerBoardObserver(t, driver, "obs-dot-partial")

	resp := requester.request(contracthub.MethodDotDispatchCreate, contracthub.DotDispatchCreateParams{
		OwnerDotID:         "dot-alpha",
		KeySessionID:       "s-dot-alpha",
		KeyMessageID:       "m-1",
		InstructionSummary: "部分派发测试",
		Workers: []contracthub.DotDispatchWorkerSpec{
			{RoleID: "", TargetWorkspaceID: "ws-1", TaskPrompt: "ok"},
			{RoleID: "bad-role", TargetWorkspaceID: "ws-1", TaskPrompt: "reject"},
		},
	})
	if resp.Error == nil {
		t.Fatal("预期部分拒绝返回错误")
	}
	ev, ok := readBoardEvent(t, driver, 2*time.Second)
	if !ok || ev["kind"] != "dot.board.dispatched" {
		t.Fatalf("部分派发成功仍应广播 dot.board.dispatched，实际 ok=%v ev=%+v", ok, ev)
	}
}
