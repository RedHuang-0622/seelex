package assemble

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/backend/engine/agentprofile"
	"github.com/RedHuang-0622/seelex/backend/workunit"
	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/internal/testutil"
	"path/filepath"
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

	out, err := r.runForkSubagent(context.Background(), "node-single", "check single path", "", 10)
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
