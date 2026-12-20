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
	toolreg "github.com/RedHuang-0622/seelex/backend/tool/registry"
	model "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/internal/host"
)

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
	port := host.NewSkillActivationPort()
	skillsPort := host.SkillPort{Registry: registry}
	RegisterSkillActivateTool(runtime, registry, func(ctx context.Context, name string) (skill.Skill, error) {
		info, err := port.ActivateScoped(name, skillsPort, toolreg.RolePluginsFromContext(ctx), nil)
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

// TestSkillActivateRoleAssemblyScope：角色装配集合（ctx 的 RolePlugins）非空时，
// 候选与激活范围限定为该集合（忽略 activePlugin）；装配外技能返回 unknown_skill
// 与角色范围内的 available，提示说明角色装配范围而非 active plugin。
func TestSkillActivateRoleAssemblyScope(t *testing.T) {
	root := t.TempDir()
	alphaDir := filepath.Join(root, "alpha-skill")
	if err := os.MkdirAll(alphaDir, 0o755); err != nil {
		t.Fatal(err)
	}
	alphaFile := filepath.Join(alphaDir, "SKILL.md")
	if err := os.WriteFile(alphaFile, []byte("---\ndescription: alpha desc\n---\n\nalpha body\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	registry := skill.NewRegistry()
	registry.SetPluginSkills("alpha", []skill.Skill{{
		Name: "alpha-skill", Description: "alpha desc", FilePath: alphaFile, RootDir: alphaDir, Prompt: "alpha body",
	}})
	registry.SetPluginSkills("beta", []skill.Skill{{
		Name: "beta-skill", Description: "beta desc", FilePath: "/abs/beta/SKILL.md", RootDir: "/abs/beta", Prompt: "beta body",
	}})
	registry.SetPluginSkills("gamma", []skill.Skill{{
		Name: "gamma-skill", Description: "gamma desc", FilePath: "/abs/gamma/SKILL.md", RootDir: "/abs/gamma", Prompt: "gamma body",
	}})
	registry.ActivatePlugin("gamma")
	runtime := newSkillActivateTestRuntime(t)
	if err := runtime.DefinePlugin("alpha", "alpha", nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := runtime.DefinePlugin("beta", "beta", nil, nil); err != nil {
		t.Fatal(err)
	}
	registerSkillActivateForTest(t, runtime, registry)

	roleCtx := toolreg.WithRolePlugins(context.Background(), []string{"alpha", "beta"})
	raw, err := runtime.Agent().DirectDispatch(roleCtx, "skill_activate", `{"name":"gamma-skill"}`)
	if err != nil {
		t.Fatalf("unknown skill call error: %v", err)
	}
	var unknown struct {
		Status    string   `json:"status"`
		Available []string `json:"available"`
		Hint      string   `json:"hint"`
	}
	if err := json.Unmarshal([]byte(raw), &unknown); err != nil {
		t.Fatal(err)
	}
	if unknown.Status != "unknown_skill" || strings.Join(unknown.Available, ",") != "alpha-skill,beta-skill" {
		t.Fatalf("role-scoped available wrong: %+v (raw=%s)", unknown, raw)
	}
	if !strings.Contains(unknown.Hint, "assembled plugin") || !strings.Contains(unknown.Hint, "cannot switch_plugin") {
		t.Fatalf("role-scoped hint must explain assembly scope and switch_plugin restriction: %q", unknown.Hint)
	}

	raw, err = runtime.Agent().DirectDispatch(roleCtx, "skill_activate", `{"name":"alpha-skill"}`)
	if err != nil {
		t.Fatalf("scoped activation call error: %v", err)
	}
	var activated struct {
		Status       string `json:"status"`
		Skill        string `json:"skill"`
		Instructions string `json:"instructions"`
	}
	if err := json.Unmarshal([]byte(raw), &activated); err != nil {
		t.Fatal(err)
	}
	if activated.Status != "activated" || activated.Skill != "alpha-skill" || activated.Instructions != "alpha body" {
		t.Fatalf("role-scoped skill must activate: %+v (raw=%s)", activated, raw)
	}

	// 无角色装配的普通路径仍按 activePlugin（主代理兼容）。
	raw, err = runtime.Agent().DirectDispatch(context.Background(), "skill_activate", `{"name":"alpha-skill"}`)
	if err != nil {
		t.Fatalf("active-plugin fallback call error: %v", err)
	}
	if err := json.Unmarshal([]byte(raw), &unknown); err != nil {
		t.Fatal(err)
	}
	if unknown.Status != "unknown_skill" || strings.Join(unknown.Available, ",") != "gamma-skill" {
		t.Fatalf("active-plugin fallback must ignore role assembly: %+v (raw=%s)", unknown, raw)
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
