package agentprofile

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

func builtinAgentsDir(t *testing.T) string {
	t.Helper()
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot resolve caller")
	}
	repoRoot := filepath.Dir(filepath.Dir(filepath.Dir(filepath.Dir(thisFile))))
	return filepath.Join(repoRoot, "agents")
}

func TestMainAgentProfileExists(t *testing.T) {
	reg, err := NewRegistry(builtinAgentsDir(t), "", "")
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	p, ok := reg.Get("main-agent")
	if !ok {
		t.Fatal("expected builtin main-agent profile to exist")
	}
	if p.Kind != KindMain || p.Origin != OriginBuiltin || p.PromptHash == "" {
		t.Fatalf("unexpected main-agent profile: %+v", p)
	}
}

func TestMainAgentProfileIsNotDispatchable(t *testing.T) {
	reg, err := NewRegistry(builtinAgentsDir(t), "", "")
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	if _, err := reg.ResolveForDispatch("main-agent"); !errors.Is(err, ErrProfileNotDispatchable) {
		t.Fatalf("expected ErrProfileNotDispatchable, got %v", err)
	}
	gp, err := reg.ResolveForDispatch("general-purpose")
	if err != nil || gp.ID != "general-purpose" {
		t.Fatalf("expected general-purpose dispatchable, got %+v err=%v", gp, err)
	}
}

func TestUserProfileOverridesBuiltin(t *testing.T) {
	userDir := t.TempDir()
	projectDir := t.TempDir()

	write := func(root, id, body string) {
		dir := filepath.Join(root, id)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		raw := "---\nid: " + id + "\nkind: subagent\nplugins:\n  - default\n---\n\n" + body + "\n"
		if err := os.WriteFile(filepath.Join(dir, "agent.md"), []byte(raw), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	write(userDir, "general-purpose", "user override prompt")
	reg, err := NewRegistry(builtinAgentsDir(t), userDir, "")
	if err != nil {
		t.Fatalf("NewRegistry user override: %v", err)
	}
	p, _ := reg.Get("general-purpose")
	if p.SystemPrompt != "user override prompt" || p.Origin != OriginUser {
		t.Fatalf("expected user override, got %+v", p)
	}

	// project > user > builtin
	write(projectDir, "general-purpose", "project override prompt")
	reg2, err := NewRegistry(builtinAgentsDir(t), userDir, projectDir)
	if err != nil {
		t.Fatalf("NewRegistry project override: %v", err)
	}
	p2, _ := reg2.Get("general-purpose")
	if p2.SystemPrompt != "project override prompt" {
		t.Fatalf("expected project override to beat user, got %+v", p2)
	}
}

func TestAgentCreateRejectsDuplicateAndBuiltinImmutable(t *testing.T) {
	userDir := t.TempDir()
	reg, err := NewRegistry(builtinAgentsDir(t), userDir, "")
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	if _, err := reg.Create(dto.AgentProfile{ID: "general-purpose", SystemPrompt: "dup"}); !errors.Is(err, ErrProfileDuplicate) {
		t.Fatalf("expected ErrProfileDuplicate, got %v", err)
	}
	if err := reg.Delete("general-purpose"); !errors.Is(err, ErrBuiltinImmutable) {
		t.Fatalf("expected ErrBuiltinImmutable, got %v", err)
	}
	created, err := reg.Create(dto.AgentProfile{ID: "custom-reviewer", SystemPrompt: "review carefully"})
	if err != nil || created.PromptHash == "" {
		t.Fatalf("Create custom profile failed: %+v err=%v", created, err)
	}
	if err := reg.Delete("custom-reviewer"); err != nil {
		t.Fatalf("Delete user profile failed: %v", err)
	}
}

type recordingRegistrar struct {
	names []string
}

func (r *recordingRegistrar) RegisterTool(name, _ string, _ map[string]interface{}, _ func(context.Context, string) (string, error)) {
	r.names = append(r.names, name)
}

func TestAgentListToolRegistered(t *testing.T) {
	reg, err := NewRegistry(builtinAgentsDir(t), "", "")
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	rec := &recordingRegistrar{}
	RegisterTools(rec, reg)
	if len(rec.names) != 5 {
		t.Fatalf("expected 5 agent_* tools registered, got %v", rec.names)
	}
}
