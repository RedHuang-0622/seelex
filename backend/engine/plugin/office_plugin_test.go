package plugin

// office_plugin_test.go —— office 插件的装载与 office.yaml 契约门禁。
//
// 为什么在 plugin 包里测：office.yaml 是插件的**数据面判据**（套件优先级/可打开
// 扩展名/各平台打开方式），不是 Go 包的实现细节。这里的职责只有两条：
//   1. 插件目录仍能被 Loader 装载（plugin.md front matter 合法、技能名合法）；
//   2. office.yaml 仍满足 open_office.py 依赖的形状（Python 侧只有极小的 YAML
//      子集解析器，所以用完整解析器在这里兜底；两边漂移时这条先红）。

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/RedHuang-0622/Seele/types"

	"github.com/RedHuang-0622/seelex/backend/engine/plugin/visibility"
	"gopkg.in/yaml.v3"
)

type officeYAMLSuite struct {
	Label   string         `yaml:"label"`
	Skill   string         `yaml:"skill"`
	Windows map[string]any `yaml:"windows"`
	Linux   map[string]any `yaml:"linux"`
	Mac     map[string]any `yaml:"mac"`
}

type officeYAMLConfig struct {
	SchemaVersion int                        `yaml:"schema_version"`
	Priority      []string                   `yaml:"priority"`
	Extensions    []string                   `yaml:"extensions"`
	Kinds         map[string][]string        `yaml:"kinds"`
	Suites        map[string]officeYAMLSuite `yaml:"suites"`
}

func readOfficeYAML(t *testing.T) officeYAMLConfig {
	t.Helper()
	path := filepath.Join(repoPluginsDir(t), "office", "office.yaml")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read office.yaml: %v", err)
	}
	var config officeYAMLConfig
	if err := yaml.Unmarshal(data, &config); err != nil {
		t.Fatalf("parse office.yaml: %v", err)
	}
	return config
}

func TestOfficePluginAndOpenScriptLoad(t *testing.T) {
	root := repoPluginsDir(t)
	loaded, err := NewLoader(root).Load("office")
	if err != nil {
		t.Fatalf("load office plugin: %v", err)
	}
	if got := len(loaded.Include); got == 0 {
		t.Fatal("office plugin.md 必须声明 include 工具面")
	}
	// 单回合验收（切插件 → 激活 $open → 跑脚本）依赖 skill_activate 在工具面里；
	// 缺了它模型只能退回 read_file 读 SKILL.md（能用，但不是设计口径）。
	for _, name := range []string{
		"switch_plugin", "switch_mode", "skill_activate", "get_time",
		"read_file", "grep_search", "glob", "write*", "edit*", "bash",
	} {
		if !containsString(loaded.Include, name) {
			t.Errorf("office include 缺 %q（现有：%v）", name, loaded.Include)
		}
	}
	wantSkills := map[string]bool{
		"open": true, "onlyoffice": true, "office365": true, "wps": true, "libreoffice": true,
	}
	names := map[string]bool{}
	for _, item := range loaded.Skills {
		names[item.Name] = true
	}
	for name := range wantSkills {
		if !names[name] {
			t.Errorf("office 插件缺技能 %q（现有：%v）", name, names)
		}
	}
	script := filepath.Join(root, "office", "open", "open_office.py")
	if info, err := os.Stat(script); err != nil || !info.Mode().IsRegular() {
		t.Fatalf("打开脚本必须与技能同目录：%s（err=%v）", script, err)
	}
}

func TestOfficeYAMLPriorityAndSuitesAgree(t *testing.T) {
	config := readOfficeYAML(t)
	if config.SchemaVersion != 1 {
		t.Fatalf("schema_version = %d，期望 1", config.SchemaVersion)
	}
	wantPriority := []string{"office365", "wps", "onlyoffice", "libreoffice"}
	if !reflect.DeepEqual(config.Priority, wantPriority) {
		t.Fatalf("priority = %v，期望 %v（改优先级要同步 office.yaml 与本用例）", config.Priority, wantPriority)
	}
	for _, name := range config.Priority {
		suite, ok := config.Suites[name]
		if !ok {
			t.Errorf("priority 引用了未定义的套件 %q", name)
			continue
		}
		if suite.Label == "" || suite.Skill == "" {
			t.Errorf("套件 %q 必须同时有 label 与 skill", name)
		}
		if len(suite.Windows) == 0 && len(suite.Linux) == 0 && len(suite.Mac) == 0 {
			t.Errorf("套件 %q 没有任何平台的探测/打开声明", name)
		}
	}
}

func TestOfficeYAMLKindsCoverOpeningExtensions(t *testing.T) {
	config := readOfficeYAML(t)
	if len(config.Extensions) == 0 {
		t.Fatal("extensions 不能为空（脚本只接受这里列出的扩展名）")
	}
	seen := map[string]bool{}
	for _, kind := range config.Kinds {
		for _, ext := range kind {
			seen[ext] = true
		}
	}
	for _, ext := range []string{".docx", ".xlsx", ".pptx"} {
		if !seen[ext] {
			t.Errorf("kinds 必须覆盖 %s（否则脚本拒绝该文件）", ext)
		}
		if !containsString(config.Extensions, ext) {
			t.Errorf("extensions 必须包含 %s", ext)
		}
	}
}

// TestOfficeIncludeFiltersNativeToolSurface 钉住 office 插件的工具面收窄：
// include 之外的原生工具（computer/agent/web_search/bash_bg…）必须不可见，
// include 内的（含 skill_activate）必须放行。否则"切到 office"只是换了个名字，
// 工具面仍然全开（实测踩过：回合里还能调 computer_windows）。
func TestOfficeIncludeFiltersNativeToolSurface(t *testing.T) {
	root := repoPluginsDir(t)
	loaded, err := NewLoader(root).Load("office")
	if err != nil {
		t.Fatalf("load office plugin: %v", err)
	}
	manager := visibility.NewManager()
	if err := manager.Define(loaded.Name, loaded.Description, loaded.Include, loaded.Exclude); err != nil {
		t.Fatalf("define visibility: %v", err)
	}
	if err := manager.Activate(loaded.Name); err != nil {
		t.Fatalf("activate visibility: %v", err)
	}
	names := []string{
		"switch_plugin", "switch_mode", "skill_activate", "get_time",
		"read_file", "grep_search", "glob", "write_file", "edit_file", "bash",
		"computer_windows", "agent_create", "web_search", "bash_bg", "job_output",
	}
	tools := make([]types.Tool, 0, len(names))
	for _, name := range names {
		tools = append(tools, types.Tool{Type: "function", Function: types.ToolFunction{Name: name}})
	}
	got := map[string]bool{}
	for _, tool := range manager.Filter(tools) {
		got[tool.Function.Name] = true
	}
	for _, name := range names[:10] {
		if !got[name] {
			t.Errorf("include 内工具不可见：%q", name)
		}
	}
	for _, name := range names[10:] {
		if got[name] {
			t.Errorf("include 外工具仍可见：%q", name)
		}
	}
}
