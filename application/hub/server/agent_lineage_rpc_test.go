package server

import (
	"context"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// 本文件钉住「hub 会话管理工具的从属关系」（docs/2026-12-11-a2a-agent-actions/plan.md）
// 的**板侧**判据：
//
//   - session.create 写 parent_session_id；父不存在/配额超限时显式拒绝；
//   - turn.on 的 requester_session_id 做祖先校验（越权与不存在同一个错误语义，不泄露存在性）；
//   - dot.dispatch.create 的 Worker 建档写父（Dot master 会话）；
//   - host.subsession.spawned 落下的投影可被从属判据识别。
//
// 这里不新增 spawn/message 机械：scaffold 全走既有 session.create / turn.on / Wake+DeliverTurn。

type lineageWorkspaceBinder struct{}

func (lineageWorkspaceBinder) BindSessionWorkspace(context.Context, string, string) error { return nil }
func (lineageWorkspaceBinder) SessionWorkspace(context.Context, string) (string, bool) {
	return "", false
}

// lineageDispatchBoard 是最小派发账本：Create 原样返回 worker 会话号，其余写面 no-op。
type lineageDispatchBoard struct {
	record dto.TaskDispatchKVView
}

func (b *lineageDispatchBoard) Create(_ context.Context, input apphub.DispatchCreateInput) (dto.TaskDispatchKVView, error) {
	b.record = dto.TaskDispatchKVView{
		DispatchID:         "dsp-lineage",
		OwnerDotID:         input.OwnerDotID,
		KeySessionID:       input.KeySessionID,
		KeyMessageID:       input.KeyMessageID,
		InstructionSummary: input.InstructionSummary,
	}
	for _, workerSessionID := range input.WorkerSessionIDs {
		b.record.Workers = append(b.record.Workers, dto.WorkerAssignmentView{
			WorkerSessionID: workerSessionID,
			Status:          "running",
		})
	}
	return b.record, nil
}

func (b *lineageDispatchBoard) List(context.Context, string, string, bool) ([]dto.TaskDispatchKVView, error) {
	return []dto.TaskDispatchKVView{b.record}, nil
}

func (b *lineageDispatchBoard) BeginCancel(context.Context, string, string) ([]dto.WorkerAssignmentView, bool, error) {
	return nil, true, nil
}

func (b *lineageDispatchBoard) Resume(context.Context, string, string, string, string) (dto.TaskDispatchKVView, error) {
	return b.record, nil
}

func (b *lineageDispatchBoard) DiscardWorkerWorktree(context.Context, string) error { return nil }
func (b *lineageDispatchBoard) MarkSpawnFailed(context.Context, string, string, string, string) error {
	return nil
}

func newLineageHarness(t *testing.T, quota int) *harness {
	t.Helper()
	leases := apphub.NewMemoryLeases()
	leases.Now = func() time.Time { return fixedNow }
	return newHarnessWithOptions(t, Options{
		Index: apphub.NewMemoryIndex(), Leases: leases,
		AgentSpawnMaxPerParent: quota,
		Now:                    func() time.Time { return fixedNow },
	})
}

// TestSessionCreateRecordsParentAndRefusesMissingParent —— 父子关系写进索引行；
// 父会话不存在时显式拒绝（不建一条无主的子会话）。
func TestSessionCreateRecordsParentAndRefusesMissingParent(t *testing.T) {
	h := newLineageHarness(t, 0)
	c := h.dialAndHello()
	mustPut(t, h.index, contracthub.SessionEntry{
		SessionID: "parent-1", State: contracthub.SessionStateActive,
	})

	created := decodeResult[contracthub.SessionCreateResult](t, c.mustRequest(contracthub.MethodSessionCreate,
		map[string]any{"title": "child", "parent_session_id": "parent-1"}))
	if created.Session.ParentSessionID != "parent-1" {
		t.Fatalf("session.create 没写 parent_session_id: %+v", created.Session)
	}
	if !created.Created {
		t.Fatalf("session.create 回执没说真的新建: %+v", created)
	}
	stored, err := h.index.Get(context.Background(), created.Session.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.ParentSessionID != "parent-1" {
		t.Fatalf("索引行 parent_session_id = %q，期望 parent-1", stored.ParentSessionID)
	}

	missing := c.request(contracthub.MethodSessionCreate, map[string]any{
		"title": "orphan", "parent_session_id": "no-such-parent",
	})
	expectCode(t, missing, contracthub.ErrCodeSessionNotFound)
	if missing.Error.Remedy == "" {
		t.Fatal("父会话不存在的拒绝必须带 remedy（告诉调用方先建父会话）")
	}
}

// TestSessionCreateRefusesOverQuota —— 每个父会话的子会话上限显式拒绝，错误原文写清怎么调。
func TestSessionCreateRefusesOverQuota(t *testing.T) {
	h := newLineageHarness(t, 1)
	c := h.dialAndHello()
	mustPut(t, h.index, contracthub.SessionEntry{
		SessionID: "parent-quota", State: contracthub.SessionStateActive,
	})
	first := decodeResult[contracthub.SessionCreateResult](t, c.mustRequest(contracthub.MethodSessionCreate,
		map[string]any{"parent_session_id": "parent-quota"}))
	if first.Session.ParentSessionID != "parent-quota" {
		t.Fatalf("第一个子会话应被接受: %+v", first.Session)
	}

	second := c.request(contracthub.MethodSessionCreate, map[string]any{
		"parent_session_id": "parent-quota",
	})
	expectCode(t, second, contracthub.ErrCodeSessionBusy)
	if second.Error.Remedy == "" {
		t.Fatal("配额拒绝必须带 remedy（写清把 agent_spawn_max_per_parent 调成 0 = 不限）")
	}
}

// TestTurnOnRequesterMustBeAncestor —— requester 在祖先链上才放行；
// 越权与不存在同一个错误语义（session_not_found，不泄露存在性）；空 requester 沿用旧驱动路径。
func TestTurnOnRequesterMustBeAncestor(t *testing.T) {
	h := newLineageHarness(t, 0)
	requester := h.dialAndHello()
	host := h.dialAndHello()
	mustPut(t, h.index, contracthub.SessionEntry{
		SessionID: "master-1", State: contracthub.SessionStateActive,
	})
	mustPut(t, h.index, contracthub.SessionEntry{
		SessionID: "child-1", ParentSessionID: "master-1",
		State: contracthub.SessionStateActive,
	})
	mustRegister(t, host, hostRun("child-1", 0, fixedNow.Add(-time.Minute)))

	allowed := requester.request(contracthub.MethodTurnOn, map[string]any{
		"session_id":           "child-1",
		"requester_session_id": "master-1",
		"client_msg_id":        "m-allowed",
		"input":                map[string]any{"text": "继续"},
	})
	expectAccepted(t, allowed)

	denied := requester.request(contracthub.MethodTurnOn, map[string]any{
		"session_id":           "child-1",
		"requester_session_id": "stranger",
		"client_msg_id":        "m-denied",
		"input":                map[string]any{"text": "越权"},
	})
	expectCode(t, denied, contracthub.ErrCodeSessionNotFound)

	// 旧驱动路径：不带 requester_session_id 时不校验（兼容）。
	legacy := requester.request(contracthub.MethodTurnOn, map[string]any{
		"session_id":    "child-1",
		"client_msg_id": "m-legacy",
		"input":         map[string]any{"text": "旧路径"},
	})
	expectAccepted(t, legacy)
}

func expectAccepted(t *testing.T, frame contracthub.Frame) {
	t.Helper()
	if frame.Error != nil {
		t.Fatalf("turn.on 被拒绝: %s / %s", frame.Error.Code, frame.Error.Message)
	}
	result := decodeResult[contracthub.TurnOnResult](t, frame)
	if !result.Accepted {
		t.Fatalf("turn.on 未受理: %+v", result)
	}
}

// TestDotDispatchWorkersCarryParentSession —— Dot 派工建的 Worker 会话把 Dot master
// 会话写成 parent_session_id（spawn 机械仍是既有建档+Wake+投递，不新增第二套）。
func TestDotDispatchWorkersCarryParentSession(t *testing.T) {
	board := &lineageDispatchBoard{}
	leases := apphub.NewMemoryLeases()
	leases.Now = func() time.Time { return fixedNow }
	h := newHarnessWithOptions(t, Options{
		Index: apphub.NewMemoryIndex(), Leases: leases,
		WorkspaceBinder: lineageWorkspaceBinder{},
		DispatchBoard:   board,
		Now:             func() time.Time { return fixedNow },
	})
	c := h.dialAndHello()
	mustPut(t, h.index, contracthub.SessionEntry{
		SessionID: "dot-master", State: contracthub.SessionStateActive,
	})

	result := decodeResult[contracthub.DotDispatchCreateResult](t, c.mustRequest(contracthub.MethodDotDispatchCreate,
		map[string]any{
			"owner_dot_id":        "dot-1",
			"key_session_id":      "chat-1",
			"key_message_id":      "msg-1",
			"owner_session_id":    "dot-master",
			"instruction_summary": "把导出提速",
			"workers": []map[string]any{{
				"target_workspace_id": "proj-a",
				"task_prompt":         "改结算域",
			}},
		}))
	if len(result.Record.Workers) != 1 {
		t.Fatalf("派发回执 worker 数 = %d", len(result.Record.Workers))
	}
	workerSessionID := result.Record.Workers[0].WorkerSessionID
	worker, err := h.index.Get(context.Background(), workerSessionID)
	if err != nil {
		t.Fatalf("Worker 会话没建档: %v", err)
	}
	if worker.ParentSessionID != "dot-master" {
		t.Fatalf("Worker %q 的 parent_session_id = %q，期望 dot-master",
			workerSessionID, worker.ParentSessionID)
	}
	// 从属判据同一份实现：master 能管自己派出的 Worker。
	if !apphub.IsDescendant(h.index, workerSessionID, "dot-master") {
		t.Fatal("Dot master 必须是其 Worker 的祖先（从属关系判据未生效）")
	}
}

// TestSubsessionSpawnedProjectionIsDetectable —— host.subsession.spawned 落下的投影
// 让「主 agent 的子代理」也能被从属判据认出来（子代理不是 session.create 建的）。
func TestSubsessionSpawnedProjectionIsDetectable(t *testing.T) {
	h := newLineageHarness(t, 0)
	host := h.dialAndHello()
	upid := mustRegister(t, host, hostRun("agent-parent", 0, fixedNow.Add(-time.Minute))).Lease.UPID

	host.mustRequest(contracthub.MethodHostSubsessionSpawn, contracthub.HostSubsessionParams{
		UPID: upid,
		Sub:  contracthub.SubsessionIdentity{SubID: "sub-agent-1", Role: "impl", Kind: "subagent"},
	})

	if !apphub.IsDescendant(h.index, "sub-agent-1", "agent-parent") {
		t.Fatal("已上报 spawned 的子代理必须被认作父会话的后代")
	}
	entry, err := h.index.Get(context.Background(), "agent-parent")
	if err != nil {
		t.Fatal(err)
	}
	if len(entry.Subsessions) != 1 || entry.Subsessions[0].SubID != "sub-agent-1" {
		t.Fatalf("父行 subsessions 投影 = %+v", entry.Subsessions)
	}
}
