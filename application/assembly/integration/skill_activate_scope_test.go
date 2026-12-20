package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/backend/engine/skill"
	"github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/internal/host"
)

// TestActivateSkillScopedUsesAssembledPlugins：角色范围激活走既有 Activator +
// applySkill 路径，但技能表来自角色装配插件集合（不是全局 activePlugin）；空集合
// 回退到 activePlugin 行为（主代理回归）。
func TestActivateSkillScopedUsesAssembledPlugins(t *testing.T) {
	registry := skill.NewRegistry()
	registry.SetPluginSkills("alpha", []skill.Skill{{
		Name: "alpha-skill", Description: "alpha", Prompt: "alpha prompt",
	}})
	registry.SetPluginSkills("beta", []skill.Skill{{
		Name: "beta-skill", Description: "beta", Prompt: "beta prompt",
	}})
	registry.SetPluginSkills("gamma", []skill.Skill{{
		Name: "gamma-skill", Description: "gamma", Prompt: "gamma prompt",
	}})
	registry.ActivatePlugin("gamma")

	service := newLegacyTestService(t, &fakeEngine{}, func(deps *contract.Dependencies) {
		deps.Skills = host.SkillPort{Registry: registry}
	})
	defer service.components.lifecycleApplication.Shutdown()

	info, err := service.components.policyApplication.ActivateSkillScoped("alpha-skill", []string{"alpha", "beta"})
	if err != nil {
		t.Fatalf("ActivateSkillScoped(alpha-skill): %v", err)
	}
	if info.Name != "alpha-skill" || info.Prompt != "alpha prompt" {
		t.Fatalf("scoped activation returned %+v", info)
	}
	if got := service.promptStack.Describe(); !strings.Contains(got, "alpha-skill") {
		t.Fatalf("scoped activation must push the skill layer through applySkill: %q", got)
	}

	// 装配外技能（包括全局 active plugin 的技能）不得解析。
	if _, err := service.components.policyApplication.ActivateSkillScoped("gamma-skill", []string{"alpha", "beta"}); err == nil {
		t.Fatal("out-of-assembly skill must be rejected")
	} else if !strings.Contains(err.Error(), "role plugin assembly") {
		t.Fatalf("scoped unknown error must name role plugin assembly, got %v", err)
	}
	if got := service.promptStack.Describe(); strings.Contains(got, "gamma-skill") {
		t.Fatalf("rejected skill must not push a layer: %q", got)
	}

	// 空角色集合：回退到 activePlugin（主代理既有行为）。
	info, err = service.components.policyApplication.ActivateSkillScoped("gamma-skill", nil)
	if err != nil {
		t.Fatalf("ActivateSkillScoped(empty scope) fallback failed: %v", err)
	}
	if info.Name != "gamma-skill" {
		t.Fatalf("fallback returned %+v", info)
	}
}

// TestActivateSkillScopedHydratesLazyPrompt：生产插件技能是 metadata-only 加载
// （正文懒加载），角色范围激活必须经 GetForAssembly 补全正文，不能把空 Prompt
// 压进 skill 层或返回给模型。
func TestActivateSkillScopedHydratesLazyPrompt(t *testing.T) {
	pluginDir := filepath.Join(t.TempDir(), "alpha")
	skillDir := filepath.Join(pluginDir, "lazy-skill")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"),
		[]byte("---\ndescription: lazy skill\n---\n\nLAZY BODY\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	loaded, err := skill.LoadPluginDirMetadata(pluginDir)
	if err != nil {
		t.Fatalf("LoadPluginDirMetadata: %v", err)
	}
	if len(loaded) != 1 || loaded[0].Prompt != "" {
		t.Fatalf("metadata load must be lazy: %+v", loaded)
	}
	registry := skill.NewRegistry()
	registry.SetPluginSkills("alpha", loaded)
	registry.ActivatePlugin("other")

	service := newLegacyTestService(t, &fakeEngine{}, func(deps *contract.Dependencies) {
		deps.Skills = host.SkillPort{Registry: registry}
	})
	defer service.components.lifecycleApplication.Shutdown()

	info, err := service.components.policyApplication.ActivateSkillScoped("lazy-skill", []string{"alpha"})
	if err != nil {
		t.Fatalf("ActivateSkillScoped(lazy-skill): %v", err)
	}
	if info.Prompt != "LAZY BODY" {
		t.Fatalf("scoped activation must hydrate lazy prompt, got %q", info.Prompt)
	}
	for _, layer := range service.promptStack.Layers() {
		if layer.Kind == "skill" && layer.Name == "lazy-skill" && layer.Text != "LAZY BODY" {
			t.Fatalf("applySkill pushed empty/wrong body: %q", layer.Text)
		}
	}
}
