package assemble

import (
	"testing"

	"github.com/RedHuang-0622/seelex/backend/engine/skill"
)

// TestSkillInfosOfCarriesDescriptorAndAddress（D5）：skillInfosOf 必须与
// Skill.ToInfo() 同源，不得只复制 Name/Description（跨实现一致性）。
func TestSkillInfosOfCarriesDescriptorAndAddress(t *testing.T) {
	items := []skill.Skill{{
		Name: "review", Description: "review code", WhenToUse: "when reviewing",
		FilePath: "/opt/skills/review/SKILL.md", RootDir: "/opt/skills/review",
		Prompt: "review prompt body",
	}}
	infos := skillInfosOf(items)
	if len(infos) != 1 {
		t.Fatalf("skillInfosOf len = %d", len(infos))
	}
	got := infos[0]
	want := items[0].ToInfo()
	if got.Name != "review" || got.Description != "review code" || got.WhenToUse != "when reviewing" {
		t.Fatalf("descriptor fields lost: %+v", got)
	}
	if got.Address == nil || got.Address.SkillFile != want.Address.SkillFile || got.Address.RootDir != want.Address.RootDir {
		t.Fatalf("address diverged: got=%+v want=%+v", got.Address, want.Address)
	}
	if got.Prompt != want.Prompt {
		t.Fatalf("prompt diverged: got=%q want=%q", got.Prompt, want.Prompt)
	}
}
