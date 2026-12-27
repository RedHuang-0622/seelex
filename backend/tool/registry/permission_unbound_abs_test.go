package registry

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	toolspermission "github.com/RedHuang-0622/Seele/tools/permission"
	security "github.com/RedHuang-0622/seelex/backend/limit/gate"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

func TestPermissionJudgeUnboundFallbackAllowsAbsoluteWriteViaApproval(t *testing.T) {
	sandboxBase := t.TempDir()
	explicitRoot := t.TempDir()
	outsideFile := filepath.Join(t.TempDir(), "unbound_test.txt")
	argsBytes, err := json.Marshal(map[string]string{"path": outsideFile})
	if err != nil {
		t.Fatal(err)
	}
	argsJSON := string(argsBytes)

	scope := security.NewProjectScope()
	scope.SetUnboundFallback(func(sessionKey string) (string, error) {
		dir := filepath.Join(sandboxBase, sessionKey)
		return dir, os.MkdirAll(dir, 0o755)
	})
	if err := scope.BindFor("s-explicit", explicitRoot); err != nil {
		t.Fatalf("BindFor s-explicit: %v", err)
	}

	probe := newJudgeProbe(t, "", dto.PermissionTierManual, nil, "allow")
	probe.gate.Paths = PathFactsFor(Deps{
		ProjectScope: scope,
		SessionKey:   toolspermission.SessionIDFromContext,
	})

	// 1. Explicitly bound project MUST still deny outside absolute writes (0 approvals, 0 runs).
	explicitCtx := toolspermission.WithSessionID(context.Background(), "s-explicit")
	if callErr, ran, approvals := probe.call(explicitCtx, "write_file", argsJSON); callErr == nil {
		t.Fatalf("explicitly bound project must deny outside absolute write_file, got: err=nil ran=%d approvals=%d", ran, approvals)
	} else if ran != 0 || approvals != 0 {
		t.Fatalf("explicitly bound denial must not prompt or run: err=%v ran=%d approvals=%d", callErr, ran, approvals)
	}

	// 2. Unbound fallback session MUST NOT hit outside_roots; confirm mode prompts for approval and runs on allow.
	unboundCtx := toolspermission.WithSessionID(context.Background(), "s-unbound")
	callErr, ran, approvals := probe.call(unboundCtx, "write_file", argsJSON)
	if callErr != nil {
		t.Fatalf("unbound fallback session write_file with absolute path should pass via approval, got: %v", callErr)
	}
	if approvals != 1 || ran != 1 {
		t.Fatalf("unbound fallback session write_file should prompt once and run once: approvals=%d ran=%d", approvals, ran)
	}
}
