package visibility

import "testing"

// visibility_skill_activate_test.go —— D1 红测：11 个内置插件的主代理可执行能力面
// 必须可见 skill_activate（include 不再收走它）。include 列表取自各插件 plugin.md
// 的声明口径（8 个插件没列 skill_activate，修复前必红）。

func builtinPluginDefsForSkillActivate() []Def {
	return []Def{
		{Name: "academic-writing", Include: []string{"get_time", "read_file", "grep_search", "glob", "write*", "edit*", "bash", "web_search"}},
		{Name: "default", Include: nil},
		{Name: "design-studio", Include: []string{"get_time", "read_file", "grep_search", "glob", "write*", "edit*", "bash"}},
		{Name: "impeccable", Include: nil},
		{Name: "mbd-studio", Include: []string{"switch_plugin", "switch_mode", "get_time", "read_file", "grep_search", "glob", "write*", "edit*", "bash"}},
		{Name: "office", Include: []string{"switch_plugin", "switch_mode", "skill_activate", "get_time", "read_file", "grep_search", "glob", "write*", "edit*", "bash"}},
		{Name: "product", Include: []string{"get_time", "read_file", "grep_search", "glob", "web_search", "write*", "edit*", "bash", "bash_bg", "job_list", "job_output", "job_kill", "job_close"}},
		{Name: "prompt-studio", Include: []string{"get_time", "read_file", "grep_search", "glob", "write*", "edit*", "bash"}},
		{Name: "software-engineering", Include: []string{"get_time", "read_file", "grep_search", "glob", "write*", "edit*", "bash", "bash_bg", "job_list", "job_output", "job_kill", "job_close"}},
		{Name: "teaching", Include: []string{"get_time", "read_file", "grep_search", "glob", "write*", "edit*", "bash", "bash_bg", "job_list", "job_output", "job_kill", "job_close"}},
		{Name: "video-studio", Include: []string{"get_time", "read_file", "grep_search", "glob", "write*", "edit*", "bash", "bash_bg", "job_list", "job_output", "job_kill", "job_close"}},
	}
}

func TestSkillActivateVisibleForEveryActivePluginMainAgent(t *testing.T) {
	defs := builtinPluginDefsForSkillActivate()
	if len(defs) != 11 {
		t.Fatalf("内置插件矩阵应为 11 个，got %d", len(defs))
	}
	probe := faceTestTools("skill_activate", "read_file", "bash")
	for _, def := range defs {
		def := def
		t.Run(def.Name, func(t *testing.T) {
			if !VisibleName([]Def{def}, "skill_activate") {
				t.Fatalf("插件 %q 主代理能力面不可见 skill_activate（include=%v）", def.Name, def.Include)
			}
			manager := NewManager()
			if err := manager.Define(def.Name, def.Description, def.Include, def.Exclude); err != nil {
				t.Fatal(err)
			}
			if err := manager.Activate(def.Name); err != nil {
				t.Fatal(err)
			}
			got := faceTestNames(manager.Filter(probe))
			if !faceTestHasName(got, "skill_activate") {
				t.Fatalf("插件 %q Filter 后不可见 skill_activate：%v", def.Name, got)
			}
		})
	}
}
