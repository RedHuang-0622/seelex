package integration

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/application/execution/subagentview"
	"github.com/RedHuang-0622/seelex/backend/engine/assemble"
	"github.com/RedHuang-0622/seelex/backend/workunit"
	"github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/contract/dto"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/kernel/state"
)

// e2eSubagentEngine 仅暴露 subagentview.Coordinator 消费的只读引擎端口，
// 直接委托给真实的 *assemble.Runtime，确保测试覆盖真实 SubAgentTree -> SubagentDetail 链路。
type e2eSubagentEngine struct {
	contract.ChatEngine
	rt *assemble.Runtime
}

func (e e2eSubagentEngine) SubAgentTree() []dto.SubAgentTreeNode {
	return e.rt.SubAgentTree()
}

func (e e2eSubagentEngine) NodeSessionConversation(nodeID string) ([]contract.EngineMessage, bool) {
	return nil, false
}

func (e e2eSubagentEngine) NodeContextSnapshot(nodeID string) (*dto.ContextSnapshot, bool) {
	return nil, false
}

func (e e2eSubagentEngine) NodeWorktreeInfoFor(nodeID string) (dto.NodeWorktreeInfo, bool) {
	return dto.NodeWorktreeInfo{}, false
}

type e2eControlledProc struct {
	pid     int
	release chan struct{}
	mu      sync.Mutex
	killed  string
	exit    workunit.SubsessionExit
}

func (p *e2eControlledProc) PID() int { return p.pid }

func (p *e2eControlledProc) Wait() workunit.SubsessionExit {
	<-p.release
	p.mu.Lock()
	defer p.mu.Unlock()
	exit := p.exit
	if p.killed != "" {
		// 复刻 boot/sessiondapp/subsession_spawn.go:828 的真实行为：
		// Kill 后 Wait 返回不包裹 context.Canceled 的错误文本。
		exit.Err = errors.New("subsession 被父进程终止：" + p.killed)
	}
	return exit
}

func (p *e2eControlledProc) Kill(reason string) error {
	p.mu.Lock()
	if p.killed == "" {
		p.killed = reason
		close(p.release)
	}
	p.mu.Unlock()
	return nil
}

type e2eSubsessionSpawner struct {
	mu       sync.Mutex
	procs    map[string]*e2eControlledProc
	started  map[string]chan struct{}
	readback map[string]workunit.SubsessionReadback
}

func newE2ESubsessionSpawner() *e2eSubsessionSpawner {
	return &e2eSubsessionSpawner{
		procs:    map[string]*e2eControlledProc{},
		started:  map[string]chan struct{}{},
		readback: map[string]workunit.SubsessionReadback{},
	}
}

func (s *e2eSubsessionSpawner) prepare(subID string) (*e2eControlledProc, <-chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ch := make(chan struct{})
	proc := &e2eControlledProc{
		pid:     6000 + len(s.procs),
		release: make(chan struct{}),
		exit:    workunit.SubsessionExit{PID: 6000 + len(s.procs), ExitCode: 0},
	}
	s.procs[subID] = proc
	s.started[subID] = ch
	return proc, ch
}

func (s *e2eSubsessionSpawner) Spawn(_ context.Context, req workunit.SubsessionSpawnRequest) (workunit.SubsessionProcess, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	proc := s.procs[req.SubSessionID]
	if proc == nil {
		proc = &e2eControlledProc{pid: 6100, release: make(chan struct{}), exit: workunit.SubsessionExit{PID: 6100}}
		close(proc.release)
	}
	if ch := s.started[req.SubSessionID]; ch != nil {
		select {
		case <-ch:
		default:
			close(ch)
		}
	}
	return proc, nil
}

func (s *e2eSubsessionSpawner) ReadbackOf(subID string) (workunit.SubsessionReadback, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rb, ok := s.readback[subID]
	return rb, ok
}

func findTreeNodeE2E(nodes []dto.SubAgentTreeNode, id string) (dto.SubAgentTreeNode, bool) {
	for _, node := range nodes {
		if node.ID == id {
			return node, true
		}
		if found, ok := findTreeNodeE2E(node.Children, id); ok {
			return found, true
		}
	}
	return dto.SubAgentTreeNode{}, false
}

func waitTreeNodeStatusE2E(t *testing.T, rt *assemble.Runtime, subID string, want dto.SubAgentNodeStatus) dto.SubAgentTreeNode {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if node, ok := findTreeNodeE2E(rt.SubAgentTree(), subID); ok && node.Status == want {
			return node
		}
		time.Sleep(10 * time.Millisecond)
	}
	node, ok := findTreeNodeE2E(rt.SubAgentTree(), subID)
	t.Fatalf("SubAgentTree[%q] = %q (found=%v), want %q", subID, node.Status, ok, want)
	return dto.SubAgentTreeNode{}
}

func newE2EStatusHarness(t *testing.T) (*assemble.Runtime, *subagentview.Coordinator, *e2eSubsessionSpawner) {
	t.Helper()
	rt, err := assemble.NewRuntime(assemble.RuntimeConfig{
		StorePath: t.TempDir(),
	})
	if err != nil {
		t.Fatalf("assemble.NewRuntime: %v", err)
	}
	t.Cleanup(func() { rt.Shutdown() })

	spawner := newE2ESubsessionSpawner()
	rt.SetSubsessionSpawner(spawner)

	core := &state.Core{
		Deps: contract.Dependencies{
			Engine: e2eSubagentEngine{rt: rt},
		},
	}
	view := subagentview.NewCoordinator(subagentview.Deps{
		Core: core,
		Limits: func() dto.ViewLimits {
			return dto.ViewLimits{PlanNodeEvents: 100, EvidenceChars: 800}
		},
	})
	return rt, view, spawner
}

// TestSubagentStatusE2ESplitLifecycle 端到端验证 split 形态（SubsessionSpawner）下：
// 派发 → 运行中（SubAgentTree + SubagentDetail）→ 成功/失败/取消/中断终态判定全链路一致。
func TestSubagentStatusE2ESplitLifecycle(t *testing.T) {
	t.Run("running_to_done_in_tree_and_detail_snapshot", func(t *testing.T) {
		rt, view, spawner := newE2EStatusHarness(t)
		proc, started := spawner.prepare("e2e-done")
		spawner.readback["e2e-done"] = workunit.SubsessionReadback{
			Status:  dto.SubAgentDone.String(),
			Summary: "all checks passed",
			EndedAt: time.Now(),
		}

		done := make(chan struct{})
		var out string
		var err error
		go func() {
			defer close(done)
			out, err = rt.DispatchSubagentUnit(context.Background(), dto.SubagentDispatchItem{
				ID:          "e2e-done",
				Goal:        "run checks",
				Persistence: dto.SubagentPersistenceEphemeral,
			})
		}()

		<-started
		waitTreeNodeStatusE2E(t, rt, "e2e-done", dto.SubAgentRunning)

		runningDetail, detailErr := view.SubagentDetail("e2e-done")
		if detailErr != nil {
			t.Fatalf("SubagentDetail(running) error: %v", detailErr)
		}
		if !runningDetail.Running || runningDetail.Status != protocol.NodeRunning {
			t.Fatalf("running detail = {Running:%v Status:%q}, want Running=true Status=%q",
				runningDetail.Running, runningDetail.Status, protocol.NodeRunning)
		}

		close(proc.release)
		<-done
		if err != nil {
			t.Fatalf("DispatchSubagentUnit failed: %v", err)
		}
		if out != "all checks passed" {
			t.Fatalf("output = %q, want %q", out, "all checks passed")
		}

		finishedNode := waitTreeNodeStatusE2E(t, rt, "e2e-done", dto.SubAgentDone)
		if finishedNode.Summary != "all checks passed" || finishedNode.EndedAt.IsZero() {
			t.Fatalf("finished tree node invalid: %+v", finishedNode)
		}

		doneDetail, detailErr := view.SubagentDetail("e2e-done")
		if detailErr != nil {
			t.Fatalf("SubagentDetail(done) error: %v", detailErr)
		}
		if doneDetail.Running || doneDetail.Status != protocol.NodeCompleted || doneDetail.Summary != "all checks passed" {
			t.Fatalf("done detail = %+v, want Running=false Status=%q Summary=%q",
				doneDetail, protocol.NodeCompleted, "all checks passed")
		}
	})

	t.Run("running_to_failed_in_tree_and_detail_snapshot", func(t *testing.T) {
		rt, view, spawner := newE2EStatusHarness(t)
		proc, started := spawner.prepare("e2e-fail")
		spawner.readback["e2e-fail"] = workunit.SubsessionReadback{
			Status:    dto.SubAgentFailed.String(),
			ErrorText: "unit tests failed",
			EndedAt:   time.Now(),
		}

		done := make(chan error, 1)
		go func() {
			_, err := rt.DispatchSubagentUnit(context.Background(), dto.SubagentDispatchItem{
				ID:   "e2e-fail",
				Goal: "verify build",
			})
			done <- err
		}()

		<-started
		waitTreeNodeStatusE2E(t, rt, "e2e-fail", dto.SubAgentRunning)
		close(proc.release)

		if err := <-done; err == nil || !strings.Contains(err.Error(), "unit tests failed") {
			t.Fatalf("expected failure error, got %v", err)
		}
		failedNode := waitTreeNodeStatusE2E(t, rt, "e2e-fail", dto.SubAgentFailed)
		if !strings.Contains(failedNode.Error, "unit tests failed") || failedNode.EndedAt.IsZero() {
			t.Fatalf("failed tree node invalid: %+v", failedNode)
		}

		failDetail, detailErr := view.SubagentDetail("e2e-fail")
		if detailErr != nil {
			t.Fatalf("SubagentDetail(failed) error: %v", detailErr)
		}
		if failDetail.Running || failDetail.Status != protocol.NodeFailed || !strings.Contains(failDetail.Error, "unit tests failed") {
			t.Fatalf("failed detail = %+v", failDetail)
		}
	})

	t.Run("cancel_transitions_running_to_interrupted", func(t *testing.T) {
		rt, view, spawner := newE2EStatusHarness(t)
		_, started := spawner.prepare("e2e-cancel")

		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			_, err := rt.DispatchSubagentUnit(ctx, dto.SubagentDispatchItem{
				ID:   "e2e-cancel",
				Goal: "long running audit",
			})
			done <- err
		}()

		<-started
		waitTreeNodeStatusE2E(t, rt, "e2e-cancel", dto.SubAgentRunning)
		cancel()

		err := <-done
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled error, got %v", err)
		}
		interruptedNode := waitTreeNodeStatusE2E(t, rt, "e2e-cancel", dto.SubAgentInterrupted)
		if interruptedNode.EndedAt.IsZero() {
			t.Fatalf("interrupted tree node must set EndedAt: %+v", interruptedNode)
		}

		cancelDetail, detailErr := view.SubagentDetail("e2e-cancel")
		if detailErr != nil {
			t.Fatalf("SubagentDetail(interrupted) error: %v", detailErr)
		}
		// 中断不再折成失败（缺陷 D8，2026-12-11）：中断的现场还在、可以重派。
		if cancelDetail.Running || cancelDetail.Status != protocol.NodeInterrupted {
			t.Fatalf("interrupted detail = {Running:%v Status:%q}, want Running=false Status=%q",
				cancelDetail.Running, cancelDetail.Status, protocol.NodeInterrupted)
		}
	})

	t.Run("readback_interrupted_preserves_interrupted_status", func(t *testing.T) {
		rt, _, spawner := newE2EStatusHarness(t)
		proc, started := spawner.prepare("e2e-rb-interrupted")
		spawner.readback["e2e-rb-interrupted"] = workunit.SubsessionReadback{
			Status:    dto.SubAgentInterrupted.String(),
			ErrorText: "child interrupted by signal",
			EndedAt:   time.Now(),
		}

		done := make(chan error, 1)
		go func() {
			_, err := rt.DispatchSubagentUnit(context.Background(), dto.SubagentDispatchItem{
				ID:   "e2e-rb-interrupted",
				Goal: "signal test",
			})
			done <- err
		}()

		<-started
		waitTreeNodeStatusE2E(t, rt, "e2e-rb-interrupted", dto.SubAgentRunning)
		close(proc.release)
		if err := <-done; err == nil {
			t.Fatal("expected error for interrupted readback")
		}
		node := waitTreeNodeStatusE2E(t, rt, "e2e-rb-interrupted", dto.SubAgentInterrupted)
		if !strings.Contains(node.Error, "child interrupted by signal") {
			t.Fatalf("interrupted node error = %q", node.Error)
		}
	})
}
