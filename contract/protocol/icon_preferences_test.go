package model

import "testing"

// 图标集词表是**闭合**的：未知词必须显式失败（写路径），不许静默降级成内置默认。
func TestNormalizeIconSetRejectsUnknown(t *testing.T) {
	t.Parallel()

	for _, raw := range []string{"builtin", "material-symbols", " Material-Symbols ", "BUILTIN", " builtin "} {
		got, err := NormalizeIconSet(raw)
		if err != nil {
			t.Fatalf("NormalizeIconSet(%q) 应成功，得到错误: %v", raw, err)
		}
		if got != IconSetBuiltIn && got != IconSetMaterialSymbols {
			t.Fatalf("NormalizeIconSet(%q) 归一结果不在词表内: %q", raw, got)
		}
	}

	for _, raw := range []string{"", "   ", "cdn", "material", "material_symbols", "google-icons", "material-symbol"} {
		if got, err := NormalizeIconSet(raw); err == nil {
			t.Fatalf("NormalizeIconSet(%q) 应显式失败，却得到 %q", raw, got)
		}
	}
}

// 覆盖语法只有一份词法：`<source>:<name>`，source 闭合，name 是安全 slug。
func TestParseIconOverrideSpec(t *testing.T) {
	t.Parallel()

	ok := []struct {
		raw    string
		source string
		name   string
	}{
		{"builtin:star", IconOverrideSourceBuiltIn, "star"},
		{"material-symbols:rocket_launch", IconOverrideSourceMaterialSymbols, "rocket_launch"},
		{"custom:my-logo", IconOverrideSourceCustom, "my-logo"},
		{"  custom:logo_2  ", IconOverrideSourceCustom, "logo_2"},
	}
	for _, tc := range ok {
		source, name, err := ParseIconOverrideSpec(tc.raw)
		if err != nil {
			t.Fatalf("ParseIconOverrideSpec(%q) 应成功: %v", tc.raw, err)
		}
		if source != tc.source || name != tc.name {
			t.Fatalf("ParseIconOverrideSpec(%q) = (%q,%q)，期望 (%q,%q)", tc.raw, source, name, tc.source, tc.name)
		}
	}

	bad := []string{
		"", "   ",
		"rocket_launch",         // 缺 source
		"cdn:rocket",            // 未知 source
		"custom:",               // 空 name
		":star",                 // 空 source
		"custom:../evil",        // 路径逃逸
		"custom:a/b",            // 路径分隔符
		"custom:a\\b",           // Windows 路径分隔符
		"custom:C:\\evil",       // 盘符
		"custom:..",             // 上级目录
		"material-symbols:Star", // 大写不在 slug 内
		"material-symbols:a b",  // 空格
	}
	for _, raw := range bad {
		if source, name, err := ParseIconOverrideSpec(raw); err == nil {
			t.Fatalf("ParseIconOverrideSpec(%q) 应显式失败，却得到 (%q,%q)", raw, source, name)
		}
	}
}

// 读面是给前端的权威投影：Clone 后调用方独占，不共享内部 map。
func TestIconPreferencesCloneIsIndependent(t *testing.T) {
	t.Parallel()

	original := IconPreferences{
		Set: IconSetMaterialSymbols,
		Overrides: map[string]IconOverride{
			"send": {Spec: "material-symbols:rocket_launch", Status: IconOverrideStatusOK},
		},
	}
	clone := original.Clone()
	clone.Overrides["send"] = IconOverride{Spec: "builtin:star", Status: IconOverrideStatusOK}
	clone.Overrides["terminal"] = IconOverride{Spec: "custom:logo", Status: IconOverrideStatusOK}

	if original.Overrides["send"].Spec != "material-symbols:rocket_launch" {
		t.Fatalf("Clone 不得共享内部 map: %+v", original.Overrides)
	}
	if _, leaked := original.Overrides["terminal"]; leaked {
		t.Fatal("Clone 不得把新增项写回原件")
	}
}
