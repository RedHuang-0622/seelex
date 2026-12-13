package dto

import (
	"encoding/json"
	"reflect"
	"sort"
	"testing"
)

var pluginAssemblyWireKeys = []string{
	"role", "mode", "plugins", "plugin_count",
	"skill_count", "skill_catalog_runes", "skill_catalog_tokens_est",
	"plugin_face_tools", "total_tools",
	"plugin_face_faulted", "plugin_face_missing", "plugin_face_note",
	"yellow", "yellow_reason",
}

func decodeAssemblyWireKeys(t *testing.T, value any) []string {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	var fields map[string]any
	if err := json.Unmarshal(encoded, &fields); err != nil {
		t.Fatalf("decode %s: %v", encoded, err)
	}
	keys := make([]string, 0, len(fields))
	for key := range fields {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func TestPluginAssemblyViewWireKeysAreFrozen(t *testing.T) {
	full := PluginAssemblyView{
		Role: "exec", Mode: "replace", Plugins: []string{"docs"}, PluginCount: 1,
		SkillCount: 2, SkillCatalogRunes: 100, SkillCatalogTokensEst: 25,
		PluginFaceTools: 3, TotalTools: 81,
		PluginFaceFaulted: true, PluginFaceMissing: []string{"docs"}, PluginFaceNote: "失灵",
		Yellow: true, YellowReason: "超 6k",
	}
	want := append([]string(nil), pluginAssemblyWireKeys...)
	sort.Strings(want)
	if got := decodeAssemblyWireKeys(t, full); !reflect.DeepEqual(got, want) {
		t.Fatalf("装配读数的 wire 键漂了：\n got %v\nwant %v", got, want)
	}
	if got := decodeAssemblyWireKeys(t, PluginAssemblyView{}); len(got) != 0 {
		t.Fatalf("全零值不该下发任何键（全部 omitempty），得到 %v", got)
	}
}
