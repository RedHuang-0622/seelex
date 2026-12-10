package assemble

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"path/filepath"
	"strings"

	"github.com/RedHuang-0622/seelex/backend/engine/agentprofile"
	"github.com/RedHuang-0622/seelex/backend/engine/plugin/visibility"
	"github.com/RedHuang-0622/seelex/backend/tool/fork"
	"github.com/RedHuang-0622/seelex/backend/workunit"
	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/internal/testutil"
)

type fakeM2Spawner struct {
	mu       sync.Mutex
	reqs     []workunit.SubsessionSpawnRequest
	readback map[string]workunit.SubsessionReadback
}

type fakeM2Proc struct {
	pid  int
	exit workunit.SubsessionExit
}

func (p fakeM2Proc) PID() int                      { return p.pid }
func (p fakeM2Proc) Wait() workunit.SubsessionExit { return p.exit }
func (p fakeM2Proc) Kill(string) error             { return nil }

func (f *fakeM2Spawner) Spawn(_ context.Context, req workunit.SubsessionSpawnRequest) (workunit.SubsessionProcess, error) {
	f.mu.Lock()
	f.reqs = append(f.reqs, req)
	f.mu.Unlock()
	return fakeM2Proc{pid: 4242, exit: workunit.SubsessionExit{PID: 4242, ExitCode: 0}}, nil
}

func (f *fakeM2Spawner) ReadbackOf(subID string) (workunit.SubsessionReadback, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	rb, ok := f.readback[subID]
	return rb, ok
}

func TestSubagentUsesSubsessionSpawner(t *testing.T) {
	r := &Runtime{}
	spawner := &fakeM2Spawner{
		readback: map[string]workunit.SubsessionReadback{
			"node-1": {Status: dto.SubAgentDone.String(), Summary: "child process summary", EndedAt: time.Now()},
		},
	}
	r.SetSubsessionSpawner(spawner)

	out, err := r.DispatchSubagentUnit(context.Background(), dto.SubagentDispatchItem{
		ID:          "node-1",
		Profile:     "backend-coding",
		Goal:        "inspect api",
		Persistence: dto.SubagentPersistenceEphemeral,
	})
	if err != nil {
		t.Fatalf("DispatchSubagentUnit failed: %v", err)
	}
	if out != "child process summary" {
		t.Fatalf("got summary %q, want %q", out, "child process summary")
	}
	if len(spawner.reqs) != 1 {
		t.Fatalf("expected 1 spawn call, got %d", len(spawner.reqs))
	}
	if spawner.reqs[0].Kind != workunit.KindSubagent || spawner.reqs[0].Persistence != workunit.PersistenceEphemeral {
		t.Fatalf("unexpected spawn kind/persistence: %+v", spawner.reqs[0])
	}
}

func TestDispatchRecordsProfileHash(t *testing.T) {
	r := &Runtime{}
	spawner := &fakeM2Spawner{
		readback: map[string]workunit.SubsessionReadback{
			"node-2": {Status: dto.SubAgentDone.String(), Summary: "ok", EndedAt: time.Now()},
		},
	}
	r.SetSubsessionSpawner(spawner)

	_, err := r.DispatchSubagentUnit(context.Background(), dto.SubagentDispatchItem{
		ID:      "node-2",
		Profile: "backend-coding",
		Goal:    "write unit test",
	})
	if err != nil {
		t.Fatalf("DispatchSubagentUnit failed: %v", err)
	}
	if len(spawner.reqs) != 1 {
		t.Fatalf("expected 1 spawn call, got %d", len(spawner.reqs))
	}
	if spawner.reqs[0].ProfileID != "backend-coding" || spawner.reqs[0].ProfileHash == "" {
		t.Fatalf("expected non-empty ProfileID and ProfileHash, got id=%q hash=%q", spawner.reqs[0].ProfileID, spawner.reqs[0].ProfileHash)
	}
}

// TestDispatchSubagentUnitRejectsUnknownPlugin 钉住派发期显式拒绝未知插件：
// 未知插件过去要等子进程 Faulted 成"空工具面"才被发现；现在必须在 spawn 之前拒。
func TestDispatchSubagentUnitRejectsUnknownPlugin(t *testing.T) {
	r := &Runtime{}
	plugins := visibility.NewManager()
	if err := plugins.Define("default", "baseline", nil, nil); err != nil {
		t.Fatalf("Define: %v", err)
	}
	r.plugins = plugins
	spawner := &fakeM2Spawner{
		readback: map[string]workunit.SubsessionReadback{
			"node-ghost": {Status: dto.SubAgentDone.String(), Summary: "must not run", EndedAt: time.Now()},
		},
	}
	r.SetSubsessionSpawner(spawner)

	_, err := r.DispatchSubagentUnit(context.Background(), dto.SubagentDispatchItem{
		ID:      "node-ghost",
		Profile: "ghost-role",
		Goal:    "should never spawn",
		Plugins: []string{"default", "no-such-plugin"},
	})
	if err == nil {
		t.Fatal("expected dispatch to reject unknown plugin, got nil error")
	}
	if !strings.Contains(err.Error(), "ghost-role") || !strings.Contains(err.Error(), "no-such-plugin") {
		t.Fatalf("error must name role and missing plugin, got %v", err)
	}
	if len(spawner.reqs) != 0 {
		t.Fatalf("unknown plugin must be rejected before spawn, got %d spawn calls", len(spawner.reqs))
	}
}

// TestDispatchSubagentUnitAllowsKnownPlugins 钉住合法输入不受影响：已定义插件照常派发。
func TestDispatchSubagentUnitAllowsKnownPlugins(t *testing.T) {
	r := &Runtime{}
	plugins := visibility.NewManager()
	if err := plugins.Define("default", "baseline", nil, nil); err != nil {
		t.Fatalf("Define: %v", err)
	}
	r.plugins = plugins
	spawner := &fakeM2Spawner{
		readback: map[string]workunit.SubsessionReadback{
			"node-known": {Status: dto.SubAgentDone.String(), Summary: "ok", EndedAt: time.Now()},
		},
	}
	r.SetSubsessionSpawner(spawner)

	if _, err := r.DispatchSubagentUnit(context.Background(), dto.SubagentDispatchItem{
		ID:      "node-known",
		Profile: "known-role",
		Goal:    "run",
		Plugins: []string{"default"},
	}); err != nil {
		t.Fatalf("DispatchSubagentUnit failed for known plugin: %v", err)
	}
	if len(spawner.reqs) != 1 {
		t.Fatalf("expected 1 spawn call, got %d", len(spawner.reqs))
	}
}

// TestValidateDispatchPluginsNilManager 钉住"未装配插件面"保持原样放行。
func TestValidateDispatchPluginsNilManager(t *testing.T) {
	if err := validateDispatchPlugins(nil, "any-role", []string{"ghost"}); err != nil {
		t.Fatalf("nil manager must keep legacy behavior, got %v", err)
	}
}

func TestSpawnerMandatoryNoFallback(t *testing.T) {
	r := &Runtime{}
	_, err := r.DispatchSubagentUnit(context.Background(), dto.SubagentDispatchItem{
		ID:   "node-3",
		Goal: "must fail without spawner",
	})
	if !errors.Is(err, workunit.ErrSubsessionSpawnerUnavailable) {
		t.Fatalf("expected ErrSubsessionSpawnerUnavailable, got %v", err)
	}
}

func TestSingleDispatchExecutionPath(t *testing.T) {
	r := &Runtime{}
	spawner := &fakeM2Spawner{
		readback: map[string]workunit.SubsessionReadback{
			"node-single": {Status: dto.SubAgentDone.String(), Summary: "via-spawner", EndedAt: time.Now()},
		},
	}
	r.SetSubsessionSpawner(spawner)

	out, err := r.runForkSubagent(context.Background(), "node-single", "check single path", "", 10, false)
	if err != nil {
		t.Fatalf("runForkSubagent failed: %v", err)
	}
	if out != "via-spawner" || len(spawner.reqs) != 1 {
		t.Fatalf("expected runForkSubagent to route through SubsessionSpawner, out=%q reqs=%d", out, len(spawner.reqs))
	}
}

func TestDispatchSubagentUnitMaterializesRealAgentProfile(t *testing.T) {
	reg, err := agentprofile.NewRegistry(filepath.Join(testutil.RepoRoot(), "agents"), "", "")
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	r := &Runtime{}
	spawner := &fakeM2Spawner{
		readback: map[string]workunit.SubsessionReadback{
			"wi-be-1": {Status: dto.SubAgentDone.String(), Summary: "done", EndedAt: time.Now()},
		},
	}
	r.SetSubsessionSpawner(spawner)
	r.SetAgentProfileRegistry(reg)

	// main-agent must be rejected by ResolveForDispatch (I5).
	if _, err := r.DispatchSubagentUnit(context.Background(), dto.SubagentDispatchItem{
		ID: "wi-main", Profile: "main-agent", Goal: "illegal",
	}); !errors.Is(err, agentprofile.ErrProfileNotDispatchable) {
		t.Fatalf("expected ErrProfileNotDispatchable for main-agent, got %v", err)
	}

	// backend-coding must materialize SystemPrompt, Plugins, ToolsPolicy, and PromptHash.
	if _, err := r.DispatchSubagentUnit(context.Background(), dto.SubagentDispatchItem{
		ID: "wi-be-1", Profile: "backend-coding", Goal: "implement handler",
	}); err != nil {
		t.Fatalf("DispatchSubagentUnit(backend-coding) failed: %v", err)
	}
	req := spawner.reqs[0]
	if req.Member.SystemPrompt == "" || len(req.Member.Plugins) == 0 || req.Member.Plugins[0] != "software-engineering" {
		t.Fatalf("expected materialized profile plugins/prompt, got %+v", req.Member)
	}
	if req.Member.ToolsPolicy != "readwrite" || req.ProfileHash == "" {
		t.Fatalf("unexpected tools_policy=%q hash=%q", req.Member.ToolsPolicy, req.ProfileHash)
	}
}

type blockingM2Proc struct {
	pid     int
	release chan struct{}
	mu      sync.Mutex
	killed  string
	exit    workunit.SubsessionExit
}

func (p *blockingM2Proc) PID() int { return p.pid }

func (p *blockingM2Proc) Wait() workunit.SubsessionExit {
	<-p.release
	p.mu.Lock()
	defer p.mu.Unlock()
	exit := p.exit
	if p.killed != "" {
		// 复刻 boot/sessiondapp/subsession_spawn.go:828 的真实行为：
		// Kill 后 Wait 返回不包裹 context.Canceled 的 fmt.Errorf。
		exit.Err = errors.New("subsession 被父进程终止：" + p.killed)
	}
	return exit
}

func (p *blockingM2Proc) Kill(reason string) error {
	p.mu.Lock()
	if p.killed == "" {
		p.killed = reason
		close(p.release)
	}
	p.mu.Unlock()
	return nil
}

type lifecycleM2Spawner struct {
	mu       sync.Mutex
	spawnErr map[string]error
	readback map[string]workunit.SubsessionReadback
	started  map[string]chan struct{}
	procs    map[string]*blockingM2Proc
}

func newLifecycleM2Spawner() *lifecycleM2Spawner {
	return &lifecycleM2Spawner{
		spawnErr: map[string]error{},
		readback: map[string]workunit.SubsessionReadback{},
		started:  map[string]chan struct{}{},
		procs:    map[string]*blockingM2Proc{},
	}
}

func (s *lifecycleM2Spawner) prepare(subID string) (*blockingM2Proc, <-chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ch := make(chan struct{})
	proc := &blockingM2Proc{
		pid:     5000 + len(s.procs),
		release: make(chan struct{}),
		exit:    workunit.SubsessionExit{PID: 5000 + len(s.procs), ExitCode: 0},
	}
	s.started[subID] = ch
	s.procs[subID] = proc
	return proc, ch
}

func (s *lifecycleM2Spawner) Spawn(_ context.Context, req workunit.SubsessionSpawnRequest) (workunit.SubsessionProcess, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.spawnErr[req.SubSessionID]; err != nil {
		return nil, err
	}
	proc := s.procs[req.SubSessionID]
	if proc == nil {
		proc = &blockingM2Proc{pid: 5100, release: make(chan struct{}), exit: workunit.SubsessionExit{PID: 5100}}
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

func (s *lifecycleM2Spawner) ReadbackOf(subID string) (workunit.SubsessionReadback, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rb, ok := s.readback[subID]
	return rb, ok
}

func waitSubagentTreeStatus(t *testing.T, r *Runtime, nodeID string, want dto.SubAgentNodeStatus) dto.SubAgentTreeNode {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		node := treeNode(t, r, nodeID)
		if node.ID == nodeID && node.Status == want {
			return node
		}
		time.Sleep(10 * time.Millisecond)
	}
	got := treeNode(t, r, nodeID)
	t.Fatalf("subagent %q status = %q (found=%v), want %q", nodeID, got.Status, got.ID != "", want)
	return dto.SubAgentTreeNode{}
}

func TestDispatchSubagentUnitTracksLifecycleInSubagentTree(t *testing.T) {
	t.Run("success_transitions_queued_to_running_to_done", func(t *testing.T) {
		r := newTestRuntime(t)
		defer r.Shutdown()
		spawner := newLifecycleM2Spawner()
		proc, started := spawner.prepare("node-ok")
		spawner.readback["node-ok"] = workunit.SubsessionReadback{
			Status:  dto.SubAgentDone.String(),
			Summary: "child done summary",
			EndedAt: time.Now(),
		}
		r.SetSubsessionSpawner(spawner)
		r.subagentTree.RegisterFork("sess-main", mainAgentNodeID, []fork.SubagentSpec{
			{ID: "node-ok", Goal: "audit module"},
		})

		done := make(chan struct{})
		var out string
		var err error
		go func() {
			defer close(done)
			out, err = r.DispatchSubagentUnit(context.Background(), dto.SubagentDispatchItem{
				ID:          "node-ok",
				Goal:        "audit module",
				Persistence: dto.SubagentPersistenceEphemeral,
			})
		}()

		<-started
		running := waitSubagentTreeStatus(t, r, "node-ok", dto.SubAgentRunning)
		if running.Goal != "audit module" {
			t.Fatalf("running node goal = %q, want %q", running.Goal, "audit module")
		}

		close(proc.release)
		<-done
		if err != nil {
			t.Fatalf("DispatchSubagentUnit failed: %v", err)
		}
		if out != "child done summary" {
			t.Fatalf("out = %q, want %q", out, "child done summary")
		}
		finished := treeNode(t, r, "node-ok")
		if finished.Status != dto.SubAgentDone {
			t.Fatalf("finished status = %q, want %q", finished.Status, dto.SubAgentDone)
		}
		if finished.Summary != "child done summary" || finished.EndedAt.IsZero() {
			t.Fatalf("finished node missing summary/endedAt: %+v", finished)
		}
		if got := r.subagentTree.SummaryFor("node-ok"); got != "child done summary" {
			t.Fatalf("SummaryFor(node-ok) = %q, want %q", got, "child done summary")
		}
	})

	t.Run("direct_dispatch_without_register_and_failure_status", func(t *testing.T) {
		r := newTestRuntime(t)
		defer r.Shutdown()
		spawner := newLifecycleM2Spawner()
		proc, started := spawner.prepare("node-fail")
		spawner.readback["node-fail"] = workunit.SubsessionReadback{
			Status:    dto.SubAgentFailed.String(),
			ErrorText: "provider 500",
			EndedAt:   time.Now(),
		}
		r.SetSubsessionSpawner(spawner)

		done := make(chan error, 1)
		go func() {
			_, err := r.DispatchSubagentUnit(context.Background(), dto.SubagentDispatchItem{
				ID:   "node-fail",
				Goal: "diagnose crash",
			})
			done <- err
		}()

		<-started
		running := waitSubagentTreeStatus(t, r, "node-fail", dto.SubAgentRunning)
		if running.Goal != "diagnose crash" {
			t.Fatalf("running node goal = %q, want %q", running.Goal, "diagnose crash")
		}

		close(proc.release)
		err := <-done
		if err == nil || !strings.Contains(err.Error(), "provider 500") {
			t.Fatalf("expected provider 500 error, got %v", err)
		}
		failed := treeNode(t, r, "node-fail")
		if failed.Status != dto.SubAgentFailed {
			t.Fatalf("failed status = %q, want %q", failed.Status, dto.SubAgentFailed)
		}
		if !strings.Contains(failed.Error, "provider 500") || failed.EndedAt.IsZero() {
			t.Fatalf("failed node missing error/endedAt: %+v", failed)
		}
	})

	t.Run("spawn_error_marks_failed", func(t *testing.T) {
		r := newTestRuntime(t)
		defer r.Shutdown()
		spawner := newLifecycleM2Spawner()
		spawner.spawnErr["node-spawn-err"] = errors.New("exec not found")
		r.SetSubsessionSpawner(spawner)
		r.subagentTree.RegisterFork("sess-main", mainAgentNodeID, []fork.SubagentSpec{
			{ID: "node-spawn-err", Goal: "spawn failure"},
		})

		_, err := r.DispatchSubagentUnit(context.Background(), dto.SubagentDispatchItem{
			ID:   "node-spawn-err",
			Goal: "spawn failure",
		})
		if err == nil || !strings.Contains(err.Error(), "exec not found") {
			t.Fatalf("expected spawn error, got %v", err)
		}
		failed := treeNode(t, r, "node-spawn-err")
		if failed.Status != dto.SubAgentFailed {
			t.Fatalf("spawn-failed node status = %q, want %q", failed.Status, dto.SubAgentFailed)
		}
	})

	t.Run("context_cancel_marks_interrupted", func(t *testing.T) {
		r := newTestRuntime(t)
		defer r.Shutdown()
		spawner := newLifecycleM2Spawner()
		_, started := spawner.prepare("node-cancel")
		r.SetSubsessionSpawner(spawner)
		r.subagentTree.RegisterFork("sess-main", mainAgentNodeID, []fork.SubagentSpec{
			{ID: "node-cancel", Goal: "long task"},
		})

		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			_, err := r.DispatchSubagentUnit(ctx, dto.SubagentDispatchItem{
				ID:   "node-cancel",
				Goal: "long task",
			})
			done <- err
		}()

		<-started
		waitSubagentTreeStatus(t, r, "node-cancel", dto.SubAgentRunning)
		cancel()

		err := <-done
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected error wrapping context.Canceled, got %v", err)
		}
		interrupted := treeNode(t, r, "node-cancel")
		if interrupted.Status != dto.SubAgentInterrupted {
			t.Fatalf("canceled node status = %q, want %q", interrupted.Status, dto.SubAgentInterrupted)
		}
		if interrupted.EndedAt.IsZero() {
			t.Fatalf("canceled node must record EndedAt: %+v", interrupted)
		}
	})
}
