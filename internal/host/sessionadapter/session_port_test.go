package sessionadapter

import "testing"

import "github.com/RedHuang-0622/seelex/backend/engine/skill"

// TestAdaptSkillCarriesDescriptorAndAddress（D5）：AdaptSkill 必须委托唯一的
// Skill.ToInfo 映射，带出 when_to_use 与规范化地址。
func TestAdaptSkillCarriesDescriptorAndAddress(t *testing.T) {
	item := skill.Skill{
		Name: "review", Description: "review code", WhenToUse: "when reviewing",
		FilePath: "/opt/skills/review/SKILL.md", RootDir: "/opt/skills/review",
		Prompt: "review prompt body",
	}
	got := AdaptSkill(item)
	want := item.ToInfo()
	if got.Name != "review" || got.Description != "review code" {
		t.Fatalf("basic fields lost: %+v", got)
	}
	if got.WhenToUse != "when reviewing" {
		t.Fatalf("WhenToUse lost: %q", got.WhenToUse)
	}
	if got.Address == nil || got.Address.SkillFile != "/opt/skills/review/SKILL.md" || got.Address.RootDir != "/opt/skills/review" {
		t.Fatalf("Address lost: %+v", got.Address)
	}
	if got.Prompt != "review prompt body" {
		t.Fatalf("Prompt lost: %q", got.Prompt)
	}
	if got.WhenToUse != want.WhenToUse || got.Description != want.Description || got.Name != want.Name {
		t.Fatalf("AdaptSkill and ToInfo diverged: %+v vs %+v", got, want)
	}
}
