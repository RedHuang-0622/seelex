package model

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestSkillInfoJSONShape 钉住 wire 契约：新增字段为 snake_case，Prompt 永不进 JSON。
func TestSkillInfoJSONShape(t *testing.T) {
	data, err := json.Marshal(SkillInfo{
		Name: "review", Description: "review code", WhenToUse: "when reviewing",
		Address: &SkillAddress{SkillFile: "/abs/review/SKILL.md", RootDir: "/abs/review"},
		Prompt:  "TOP-SECRET",
	})
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, want := range []string{`"when_to_use":"when reviewing"`, `"skill_file":"/abs/review/SKILL.md"`, `"root_dir":"/abs/review"`} {
		if !strings.Contains(text, want) {
			t.Fatalf("SkillInfo JSON missing %q: %s", want, text)
		}
	}
	if strings.Contains(text, "TOP-SECRET") || strings.Contains(text, "Prompt") {
		t.Fatalf("SkillInfo JSON leaked Prompt: %s", text)
	}
}

// TestCloneSnapshotDetachesSkillAddress 钉住地址指针的克隆语义：快照是并发共享值，
// Runtime.Skills / Plugins[].Skills 的 Address 必须各自独立。
func TestCloneSnapshotDetachesSkillAddress(t *testing.T) {
	address := &SkillAddress{SkillFile: "/abs/review/SKILL.md", RootDir: "/abs/review"}
	source := Snapshot{
		Runtime: RuntimeState{
			Skills: []SkillInfo{{Name: "review", Address: address}},
			Plugins: []PluginInfo{{
				Name:   "p",
				Skills: []SkillInfo{{Name: "review", Address: address}},
			}},
		},
	}
	cloned := CloneSnapshot(source)
	cloned.Runtime.Skills[0].Address.RootDir = "/mutated"
	cloned.Runtime.Plugins[0].Skills[0].Address.RootDir = "/mutated-plugin"
	if address.RootDir != "/abs/review" {
		t.Fatalf("clone shares address pointer with source: root=%q", address.RootDir)
	}
	if source.Runtime.Skills[0].Address == cloned.Runtime.Skills[0].Address ||
		source.Runtime.Plugins[0].Skills[0].Address == cloned.Runtime.Plugins[0].Skills[0].Address {
		t.Fatal("clone must allocate independent SkillAddress values")
	}
}

func TestNormalizeSkillFieldFoldsAndTruncates(t *testing.T) {
	if got := NormalizeSkillField("  a\nb\tc  ", 10); got != "a b c" {
		t.Fatalf("fold = %q", got)
	}
	got := NormalizeSkillField("界界界界界界", 4)
	if got != "界界界…" || len([]rune(got)) != 4 {
		t.Fatalf("truncate = %q", got)
	}
}
