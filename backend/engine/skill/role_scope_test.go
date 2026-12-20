package skill

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	model "github.com/RedHuang-0622/seelex/contract/protocol"
)

// TestRoleScopedSkillLookupUsesAssemblyNotActivePlugin：角色装配集合非空时
// VisibleSkillsFor/GetForAssembly 只读这些插件（忽略全局 activePlugin），
// 空集合回退到 activePlugin 既有行为（主代理兼容）。
func TestRoleScopedSkillLookupUsesAssemblyNotActivePlugin(t *testing.T) {
	registry := NewRegistry()
	registry.SetPluginSkills("alpha", []Skill{{Name: "alpha-skill", Description: "alpha", Prompt: "alpha body"}})
	registry.SetPluginSkills("beta", []Skill{{Name: "beta-skill", Description: "beta", Prompt: "beta body"}})
	registry.SetPluginSkills("gamma", []Skill{{Name: "gamma-skill", Description: "gamma", Prompt: "gamma body"}})
	registry.ActivatePlugin("gamma")

	scoped := registry.VisibleSkillsFor([]string{"alpha", "beta"})
	if names := skillNames(scoped); strings.Join(names, ",") != "alpha-skill,beta-skill" {
		t.Fatalf("role assembly skills = %v, want [alpha-skill beta-skill]", names)
	}
	if _, ok := registry.GetForAssembly([]string{"alpha", "beta"}, "alpha-skill"); !ok {
		t.Fatal("alpha-skill must resolve inside the role assembly")
	}
	if _, ok := registry.GetForAssembly([]string{"alpha", "beta"}, "gamma-skill"); ok {
		t.Fatal("active-plugin skill must not resolve outside the role assembly")
	}

	// 空角色集合：回退到既有 activePlugin 行为（主代理回归）。
	if names := skillNames(registry.VisibleSkillsFor(nil)); strings.Join(names, ",") != "gamma-skill" {
		t.Fatalf("empty role assembly must fall back to active plugin, got %v", names)
	}
	if _, ok := registry.GetForAssembly(nil, "gamma-skill"); !ok {
		t.Fatal("empty role assembly must resolve active-plugin skills")
	}
	if _, ok := registry.GetForAssembly(nil, "alpha-skill"); ok {
		t.Fatal("empty role assembly must not resolve non-active skills")
	}
}

// TestRoleScopedSkillLookupFirstPluginWinsAndHydratesPrompt：多插件同名技能按
// 入参顺序先到先得（与 PluginSkillsFor 同一判据），并像 Get 一样按需加载正文。
func TestRoleScopedSkillLookupFirstPluginWinsAndHydratesPrompt(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "review", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("---\ndescription: beta review\n---\n\nbeta prompt body\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	beta := Skill{Name: "review", Description: "beta review", FilePath: file, RootDir: filepath.Dir(file), promptLazy: true}
	registry := NewRegistry()
	registry.SetPluginSkills("alpha", []Skill{{Name: "review", Description: "alpha review", Prompt: "alpha body"}})
	registry.SetPluginSkills("beta", []Skill{beta})

	first := registry.VisibleSkillsFor([]string{"alpha", "beta"})
	if len(first) != 1 || first[0].Description != "alpha review" {
		t.Fatalf("first plugin must win duplicate skill name, got %+v", first)
	}
	got, ok := registry.GetForAssembly([]string{"beta"}, "review")
	if !ok {
		t.Fatal("beta review must resolve from beta scope")
	}
	if got.Description != "beta review" || got.Prompt != "beta prompt body" {
		t.Fatalf("scoped lookup must hydrate lazy prompt from FilePath: %+v", got)
	}
}

// TestActivatorScopedErrorMessage：角色装配范围的未知技能错误必须说明角色插件范围，
// 不冒充 active plugin；空名/goal 拒绝语义保持。
func TestActivatorScopedErrorMessage(t *testing.T) {
	applied := 0
	activator := NewActivator(ActivateDeps{
		Skills: fakeLookup{skills: map[string]model.SkillInfo{"alpha-skill": {Name: "alpha-skill"}}},
		Apply:  func(model.SkillInfo) { applied++ },
		Scope:  "role plugin assembly [alpha]",
	})
	if _, err := activator.Activate("gamma-skill"); err == nil ||
		err.Error() != `unknown skill "gamma-skill" in role plugin assembly [alpha]` {
		t.Fatalf("scoped unknown error = %v", err)
	}
	if _, err := activator.Activate(" "); err == nil || err.Error() != "skill name is required" {
		t.Fatalf("blank name error = %v", err)
	}
	if _, err := activator.Activate("goal"); err == nil ||
		err.Error() != `skill "goal" is not model-activatable` {
		t.Fatalf("goal must stay non-activatable: %v", err)
	}
	if applied != 0 {
		t.Fatalf("rejected names must not apply, got %d", applied)
	}
}

func skillNames(items []Skill) []string {
	names := make([]string, 0, len(items))
	for _, item := range items {
		names = append(names, item.Name)
	}
	return names
}
