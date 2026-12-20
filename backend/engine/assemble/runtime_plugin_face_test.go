package assemble

import (
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/backend/engine/skill"
)

// TestTeammateSkillCatalogGuidesSkillActivate 钉住 2026-12-20 裁决下的角色目录：
// 委派角色不能 switch_plugin，但应被引导在任务匹配时调用 skill_activate 激活其
// 装配插件集合内的技能；角色 note 与目录尾句不得互相矛盾（不得声称目录属于
// active plugin / switch_plugin changes the list）。
func TestTeammateSkillCatalogGuidesSkillActivate(t *testing.T) {
	registry := skill.NewRegistry()
	registry.SetPluginSkills("backend", []skill.Skill{{
		Name: "impl", Description: "按工单落地代码",
		FilePath: "/opt/skills/impl/SKILL.md", RootDir: "/opt/skills/impl",
	}})
	catalog := TeammateSkillCatalog(registry, []string{"backend"})
	if !strings.Contains(catalog, "skill_activate") {
		t.Fatalf("role catalog must instruct skill_activate: %q", catalog)
	}
	if !strings.Contains(catalog, "cannot switch plugins") {
		t.Fatalf("role catalog must keep the switch_plugin restriction: %q", catalog)
	}
	if !strings.Contains(catalog, "plugin assembly") {
		t.Fatalf("role catalog must preserve plugin assembly context: %q", catalog)
	}
	for _, contradicting := range []string{
		"switch_plugin changes the list",
		"Only the listed skills belong to the active plugin",
		"cannot switch plugins or activate skills",
	} {
		if strings.Contains(catalog, contradicting) {
			t.Fatalf("role catalog contradicts delegated skill_activate: %q", contradicting)
		}
	}
}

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
