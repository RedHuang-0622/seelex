package sessiondapp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	toolspermission "github.com/RedHuang-0622/Seele/tools/permission"

	assemble "github.com/RedHuang-0622/seelex/backend/engine/assemble"
	"github.com/RedHuang-0622/seelex/backend/engine/skill"
	model "github.com/RedHuang-0622/seelex/contract/protocol"
)

type skillLookupAdapter struct{ registry *skill.Registry }

func (lookup skillLookupAdapter) Get(name string) (model.SkillInfo, bool) {
	item, ok := lookup.registry.Get(name)
	if !ok {
		return model.SkillInfo{}, false
	}
	return item.ToInfo(), true
}

func newSkillActivateTestRuntime(t *testing.T) *assemble.Runtime {
	t.Helper()
	path := filepath.Join(t.TempDir(), "accounts.yaml")
	content := "roles:\n  agent:\n    - model: test-model\n      base_url: http://localhost\n      api_key: test-key-not-used\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	runtime, err := assemble.NewRuntime(assemble.RuntimeConfig{AccountsPath: path, ToolCallTimeout: 30 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	runtime.SetPermissionConfig(toolspermission.PermissionConfig{Mode: toolspermission.ModeFullAccess},
		func(*toolspermission.ApprovalContext) (*toolspermission.ApprovalResponse, error) {
			return &toolspermission.ApprovalResponse{Choice: "allow"}, nil
		})
	t.Cleanup(runtime.Shutdown)
	return runtime
}

func registerSkillActivateForTest(t *testing.T, runtime *assemble.Runtime, registry *skill.Registry) {
	t.Helper()
	activator := skill.NewActivator(skill.ActivateDeps{Skills: skillLookupAdapter{registry: registry}})
	RegisterSkillActivateTool(runtime, registry, func(name string) (skill.Skill, error) {
		info, err := activator.Activate(name)
		if err != nil {
			return skill.Skill{}, err
		}
		return skill.Skill{Name: info.Name, Description: info.Description, WhenToUse: info.WhenToUse, Prompt: info.Prompt}, nil
	})
}

// TestSkillActivateReturnsAddressAndDescription（D3）：成功返回带 description、
// address.skill_file/root_dir 与 instructions。
func TestSkillActivateReturnsAddressAndDescription(t *testing.T) {
	root := t.TempDir()
	skillDir := filepath.Join(root, "review")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	skillFile := filepath.Join(skillDir, "SKILL.md")
	if err := os.WriteFile(skillFile, []byte("---\ndescription: review code\n---\n\nreview body\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	registry := skill.NewRegistry()
	registry.SetPluginSkills("active-plugin", []skill.Skill{{
		Name: "review", Description: "review code", WhenToUse: "when reviewing",
		FilePath: skillFile, RootDir: skillDir, Prompt: "review body",
	}})
	registry.ActivatePlugin("active-plugin")
	runtime := newSkillActivateTestRuntime(t)
	registerSkillActivateForTest(t, runtime, registry)

	raw, err := runtime.Agent().DirectDispatch(context.Background(), "skill_activate", `{"name":"review","reason":"audit"}`)
	if err != nil {
		t.Fatalf("skill_activate returned error: %v", err)
	}
	var result struct {
		Status       string              `json:"status"`
		Skill        string              `json:"skill"`
		Description  string              `json:"description"`
		Reason       string              `json:"reason"`
		Instructions string              `json:"instructions"`
		Address      *model.SkillAddress `json:"address"`
	}
	if err := json.Unmarshal([]byte(raw), &result); err != nil {
		t.Fatalf("decode result %q: %v", raw, err)
	}
	if result.Status != "activated" || result.Skill != "review" || result.Description != "review code" {
		t.Fatalf("unexpected result: %+v (raw=%s)", result, raw)
	}
	if result.Address == nil || result.Address.SkillFile != skillFile || result.Address.RootDir != skillDir {
		t.Fatalf("address missing/mismatch: %+v (raw=%s)", result.Address, raw)
	}
	if result.Instructions != "review body" || result.Reason != "audit" {
		t.Fatalf("instructions/reason mismatch: %+v", result)
	}
}

// TestSkillActivateUnknownSkillOnlyListsActivePlugin：未知技能 available 只含当前
// 激活插件名；goal 不可由模型激活；空白名字明确报错。
func TestSkillActivateUnknownSkillOnlyListsActivePlugin(t *testing.T) {
	registry := skill.NewRegistry()
	registry.SetPluginSkills("active-plugin", []skill.Skill{
		{Name: "review", Description: "review code", FilePath: "/abs/review/SKILL.md", RootDir: "/abs/review"},
		{Name: "goal", Description: "goal skill", FilePath: "/abs/goal/SKILL.md", RootDir: "/abs/goal"},
	})
	registry.SetPluginSkills("other-plugin", []skill.Skill{{Name: "beta", Description: "other"}})
	registry.ActivatePlugin("active-plugin")
	runtime := newSkillActivateTestRuntime(t)
	registerSkillActivateForTest(t, runtime, registry)

	raw, err := runtime.Agent().DirectDispatch(context.Background(), "skill_activate", `{"name":"beta"}`)
	if err != nil {
		t.Fatalf("unknown skill call error: %v", err)
	}
	var unknown struct {
		Status    string   `json:"status"`
		Skill     string   `json:"skill"`
		Available []string `json:"available"`
	}
	if err := json.Unmarshal([]byte(raw), &unknown); err != nil {
		t.Fatal(err)
	}
	if unknown.Status != "unknown_skill" || unknown.Skill != "beta" {
		t.Fatalf("unexpected unknown result: %+v", unknown)
	}
	if strings.Join(unknown.Available, ",") != "goal,review" {
		t.Fatalf("available must only list active plugin skills sorted: %v", unknown.Available)
	}

	raw, err = runtime.Agent().DirectDispatch(context.Background(), "skill_activate", `{"name":"goal"}`)
	if err != nil {
		t.Fatalf("goal call error: %v", err)
	}
	var denied struct {
		Status string `json:"status"`
		Reason string `json:"reason"`
	}
	if err := json.Unmarshal([]byte(raw), &denied); err != nil {
		t.Fatal(err)
	}
	if denied.Status == "activated" || !strings.Contains(denied.Reason, "not model-activatable") {
		t.Fatalf("goal must be rejected: %+v (raw=%s)", denied, raw)
	}

	if _, err := runtime.Agent().DirectDispatch(context.Background(), "skill_activate", `{"name":"   "}`); err == nil {
		t.Fatal("blank skill name must be an explicit error")
	}
}
