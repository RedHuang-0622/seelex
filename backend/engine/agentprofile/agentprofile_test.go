package agentprofile

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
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

// TestParseProfileRejectsUnknownToolsPolicy 钉住 fail-closed：写错一个策略词必须在
// 加载期报错，而不是静默落到更宽的权限面。错误文案必须点名 profile id 与非法值，
// 否则维护者拿着"invalid policy"看不到是哪份 agent.md 写错了哪个词。
func TestParseProfileRejectsUnknownToolsPolicy(t *testing.T) {
	raw := []byte("---\nid: typo-role\nkind: subagent\nplugins:\n  - default\ntools_policy: workspace_write\n---\n\nbody\n")
	_, err := ParseProfile(raw, OriginBuiltin)
	if err == nil {
		t.Fatal("expected unknown tools_policy to fail closed, got nil error")
	}
	if !strings.Contains(err.Error(), "typo-role") || !strings.Contains(err.Error(), "workspace_write") {
		t.Fatalf("error must name profile id and illegal value, got %v", err)
	}
}

// TestParseProfileRejectsUnknownWorkspaceMode 是同一条 fail-closed 判据的
// workspace_mode 分支。
func TestParseProfileRejectsUnknownWorkspaceMode(t *testing.T) {
	raw := []byte("---\nid: typo-workspace\nkind: subagent\nplugins:\n  - default\nworkspace_mode: persistant\n---\n\nbody\n")
	_, err := ParseProfile(raw, OriginBuiltin)
	if err == nil {
		t.Fatal("expected unknown workspace_mode to fail closed, got nil error")
	}
	if !strings.Contains(err.Error(), "typo-workspace") || !strings.Contains(err.Error(), "persistant") {
		t.Fatalf("error must name profile id and illegal value, got %v", err)
	}
}

// TestParseProfileDefaultsPolicyAndWorkspaceMode 钉住"空值仍是安全默认"：
// fail-closed 不能把省略字段误判成非法值。
func TestParseProfileDefaultsPolicyAndWorkspaceMode(t *testing.T) {
	raw := []byte("---\nid: minimal-role\nkind: subagent\nplugins:\n  - default\n---\n\nbody\n")
	p, err := ParseProfile(raw, OriginBuiltin)
	if err != nil {
		t.Fatalf("ParseProfile: %v", err)
	}
	if p.ToolsPolicy != "readonly" || p.WorkspaceMode != "ephemeral" {
		t.Fatalf("expected readonly/ephemeral defaults, got %q/%q", p.ToolsPolicy, p.WorkspaceMode)
	}
}

// TestProfileRequiresRoundTrip 钉住 requires 的解析、写回与再次解析一致。
func TestProfileRequiresRoundTrip(t *testing.T) {
	raw := []byte("---\n" +
		"id: gate-checker\n" +
		"kind: subagent\n" +
		"plugins:\n  - default\n" +
		"tools_policy: readonly\n" +
		"workspace_mode: ephemeral\n" +
		"requires:\n  - bash\n  - \"mcp:figma\"\n" +
		"---\n\ncheck capability\n")
	want := []string{"bash", "mcp:figma"}
	p, err := ParseProfile(raw, OriginUser)
	if err != nil {
		t.Fatalf("ParseProfile: %v", err)
	}
	if !reflect.DeepEqual(p.Requires, want) {
		t.Fatalf("parsed requires = %v, want %v", p.Requires, want)
	}
	out, err := FormatProfile(p)
	if err != nil {
		t.Fatalf("FormatProfile: %v", err)
	}
	again, err := ParseProfile(out, OriginUser)
	if err != nil {
		t.Fatalf("re-ParseProfile: %v", err)
	}
	if !reflect.DeepEqual(again.Requires, want) {
		t.Fatalf("round-tripped requires = %v, want %v", again.Requires, want)
	}
}

// TestCloneProfileKeepsRequires 钉住快照不可变性：读回的快照不能与注册表共享
// Requires 底层数组，否则调用方改一处等于改注册表。
func TestCloneProfileKeepsRequires(t *testing.T) {
	src := dto.AgentProfile{ID: "clone-role", Requires: []string{"bash"}}
	clone := cloneProfile(src)
	if !reflect.DeepEqual(clone.Requires, src.Requires) {
		t.Fatalf("clone lost requires: %v", clone.Requires)
	}
	clone.Requires[0] = "net"
	if src.Requires[0] != "bash" {
		t.Fatalf("clone shares requires backing array with source: %v", src.Requires)
	}
}

// TestRequiresDoesNotAffectPromptHash 钉住 requires 是目录元数据而非人设身份：
// 它变化不应让 PromptHash 漂移（否则每次补能力声明都会让派发快照看起来"人设变了"）。
func TestRequiresDoesNotAffectPromptHash(t *testing.T) {
	base := dto.AgentProfile{ID: "hash-role", Kind: KindSubagent, ToolsPolicy: "readonly", SystemPrompt: "body"}
	withRequires := base
	withRequires.Requires = []string{"bash", "mcp:figma"}
	if ComputeHash(base) != ComputeHash(withRequires) {
		t.Fatal("requires must not participate in ComputeHash (directory metadata, not persona identity)")
	}
}

type recordingRegistrar struct {
	names    []string
	handlers map[string]func(context.Context, string) (string, error)
}

func (r *recordingRegistrar) RegisterTool(name, _ string, _ map[string]interface{}, handler func(context.Context, string) (string, error)) {
	r.names = append(r.names, name)
	if r.handlers == nil {
		r.handlers = make(map[string]func(context.Context, string) (string, error))
	}
	r.handlers[name] = handler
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

func TestAgentListToolReturnsCompactSummaryOnly(t *testing.T) {
	reg, err := NewRegistry(builtinAgentsDir(t), "", "")
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	rec := &recordingRegistrar{}
	RegisterTools(rec, reg)
	handler := rec.handlers[AgentListToolName]
	if handler == nil {
		t.Fatal("agent_list handler not registered")
	}
	out, err := handler(context.Background(), `{}`)
	if err != nil {
		t.Fatalf("agent_list failed: %v", err)
	}
	var items []map[string]any
	if err := json.Unmarshal([]byte(out), &items); err != nil {
		t.Fatalf("unmarshal agent_list output: %v", err)
	}
	if len(items) == 0 {
		t.Fatal("expected non-empty agent_list items")
	}
	allowed := map[string]bool{"id": true, "name": true, "plugins": true}
	for _, item := range items {
		for k := range item {
			if !allowed[k] {
				t.Fatalf("agent_list returned unexpected field %q in %v (must only return id, name, plugins)", k, item)
			}
		}
		if strings.TrimSpace(item["name"].(string)) == "" {
			t.Fatalf("agent_list item missing name: %v", item)
		}
	}
}
