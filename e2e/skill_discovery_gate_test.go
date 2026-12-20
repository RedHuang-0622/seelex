package e2e

// skill_discovery_gate_test.go —— Skill 发现/激活契约的唯一门禁实现（plan §5.7）。
//
// 正向 TestSkillDiscoveryGatePositive 证明真实内置插件 + 合规合成 fixture 的目录/地址/
// when_to_use/可见性/激活/Trusted Active Skill/切插件链路可用；反向
// TestSkillDiscoveryGateNegative 用表驱动子用例证明越界、缺元数据、坏地址、正文泄露、
// 隐藏能力面、委派面 switch 限制（skill_activate 可见）、exclude 失效与 goal/未知技能
// 都会被门禁抓住；另含角色装配范围激活与提示词引导门禁用例。

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	toolspermission "github.com/RedHuang-0622/Seele/tools/permission"
	"github.com/RedHuang-0622/Seele/types"

	assemble "github.com/RedHuang-0622/seelex/backend/engine/assemble"
	visibility "github.com/RedHuang-0622/seelex/backend/engine/plugin/visibility"
	"github.com/RedHuang-0622/seelex/backend/engine/skill"
	registry "github.com/RedHuang-0622/seelex/backend/tool/registry"
	"github.com/RedHuang-0622/seelex/boot/sessiondapp"
	"github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/contract/dto"
	model "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/internal/host"
	"github.com/RedHuang-0622/seelex/internal/host/sessionadapter"
	prompt_layer "github.com/RedHuang-0622/seelex/kernel/prompt"
	"github.com/RedHuang-0622/seelex/kernel/state"
	task_context "github.com/RedHuang-0622/seelex/kernel/task"
)

var gateBuiltinPlugins = []string{
	"academic-writing", "default", "design-studio", "impeccable", "mbd-studio",
	"office", "product", "prompt-studio", "software-engineering", "teaching", "video-studio",
}

type gatePluginManifest struct {
	Name    string   `yaml:"name"`
	Include []string `yaml:"include"`
	Exclude []string `yaml:"exclude"`
}

type gateSkillMetadata struct {
	Description string `yaml:"description"`
	WhenToUse   string `yaml:"when_to_use"`
}

type gatePluginRecord struct {
	Name   string
	Def    visibility.Def
	Skills []skill.Skill
}

func gateStripBOM(raw []byte) string {
	return strings.TrimPrefix(string(raw), "\ufeff")
}

func gateSplitFrontMatter(raw []byte) ([]byte, []byte) {
	text := strings.ReplaceAll(gateStripBOM(raw), "\r\n", "\n")
	if !strings.HasPrefix(text, "---\n") {
		return nil, []byte(text)
	}
	rest := text[len("---\n"):]
	end := strings.Index(rest, "\n---\n")
	if end < 0 {
		return nil, []byte(text)
	}
	return []byte(rest[:end]), []byte(rest[end+len("\n---\n"):])
}

// gateValidateSkillMetadata 校验单个 SKILL.md 的 description/when_to_use 静态契约：
// description 经 trim/正文首行回退必须非空且 ≤1024 rune；when_to_use 存在则 ≤512。
func gateValidateSkillMetadata(pluginName, skillName string, raw []byte) (gateSkillMetadata, error) {
	header, body := gateSplitFrontMatter(raw)
	var meta gateSkillMetadata
	if len(header) > 0 {
		if err := yaml.Unmarshal(header, &meta); err != nil {
			return meta, &gateError{"frontmatter", pluginName + "/" + skillName, err.Error()}
		}
	}
	description := strings.TrimSpace(meta.Description)
	if description == "" {
		for _, line := range strings.Split(string(body), "\n") {
			line = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "#"))
			if line != "" {
				description = line
				break
			}
		}
	}
	if description == "" {
		return meta, &gateError{"description", pluginName + "/" + skillName, "missing or empty"}
	}
	if n := utf8.RuneCountInString(description); n > model.SkillDescriptionMaxRunes {
		return meta, &gateError{"description", pluginName + "/" + skillName, "overlong: " + itoa(n)}
	}
	if when := strings.TrimSpace(meta.WhenToUse); when != "" {
		if n := utf8.RuneCountInString(when); n > model.SkillWhenToUseMaxRunes {
			return meta, &gateError{"when_to_use", pluginName + "/" + skillName, "overlong: " + itoa(n)}
		}
	}
	return meta, nil
}

type gateError struct {
	Field   string
	Target  string
	Message string
}

func (e *gateError) Error() string {
	return e.Field + " " + e.Target + ": " + e.Message
}

func itoa(value int) string {
	if value == 0 {
		return "0"
	}
	var digits []byte
	for value > 0 {
		digits = append([]byte{byte('0' + value%10)}, digits...)
		value /= 10
	}
	return string(digits)
}

// gateValidateSkillAddress 校验地址是 loader 规范化后的真实绝对路径且不逃逸 root。
func gateValidateSkillAddress(info model.SkillInfo) error {
	if info.Address == nil {
		return &gateError{"address", info.Name, "missing"}
	}
	file := strings.TrimSpace(info.Address.SkillFile)
	root := strings.TrimSpace(info.Address.RootDir)
	if file == "" || root == "" {
		return &gateError{"address", info.Name, "skill_file/root_dir required"}
	}
	if !filepath.IsAbs(file) || filepath.Clean(file) != file {
		return &gateError{"address", info.Name, "skill_file must be clean absolute path: " + file}
	}
	if !filepath.IsAbs(root) || filepath.Clean(root) != root {
		return &gateError{"address", info.Name, "root_dir must be clean absolute path: " + root}
	}
	fileInfo, err := os.Stat(file)
	if err != nil || fileInfo.IsDir() {
		return &gateError{"address", info.Name, "skill_file missing or not a file: " + file}
	}
	rootInfo, err := os.Stat(root)
	if err != nil || !rootInfo.IsDir() {
		return &gateError{"address", info.Name, "root_dir missing or not a directory: " + root}
	}
	rel, err := filepath.Rel(root, file)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return &gateError{"address", info.Name, "skill_file escapes root_dir"}
	}
	return nil
}

func gateRequireMainAgentSkillActivate(pluginName string, visible bool) error {
	if !visible {
		return &gateError{"skill_activate", pluginName, "main-agent capability surface hides skill_activate"}
	}
	return nil
}

func gateProbeTools() []types.Tool {
	names := []string{"skill_activate", "read_file", "bash", "switch_plugin", "switch_mode"}
	tools := make([]types.Tool, 0, len(names))
	for _, name := range names {
		tools = append(tools, types.Tool{Type: "function", Function: types.ToolFunction{Name: name}})
	}
	return tools
}

func gateToolNames(tools []types.Tool) []string {
	names := make([]string, 0, len(tools))
	for _, tool := range tools {
		names = append(names, tool.Function.Name)
	}
	return names
}

func gateHasName(names []string, want string) bool {
	for _, name := range names {
		if name == want {
			return true
		}
	}
	return false
}

func gateLoadManifest(path string) (gatePluginManifest, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return gatePluginManifest{}, err
	}
	header, _ := gateSplitFrontMatter(raw)
	if len(header) == 0 {
		return gatePluginManifest{}, &gateError{"plugin.md", path, "missing front matter"}
	}
	var manifest gatePluginManifest
	if err := yaml.Unmarshal(header, &manifest); err != nil {
		return manifest, &gateError{"plugin.md", path, err.Error()}
	}
	return manifest, nil
}

// gateScanPluginRoot 扫描插件根：每个插件目录必须有合法 plugin.md 与至少一个 SKILL.md；
// 元数据与地址逐项门禁；缺失/零技能直接报错（不静默 skip）。
func gateScanPluginRoot(root string) ([]gatePluginRecord, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, &gateError{"plugins", root, err.Error()}
	}
	records := make([]gatePluginRecord, 0, len(entries))
	seenPlugins := make(map[string]bool)
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		pluginName := entry.Name()
		pluginDir := filepath.Join(root, pluginName)
		manifestPath := filepath.Join(pluginDir, "plugin.md")
		if _, err := os.Stat(manifestPath); err != nil {
			return nil, &gateError{"plugin.md", pluginName, "missing: " + err.Error()}
		}
		manifest, err := gateLoadManifest(manifestPath)
		if err != nil {
			return nil, err
		}
		manifestName := strings.TrimSpace(manifest.Name)
		if manifestName == "" {
			manifestName = pluginName
		}
		skillEntries, err := os.ReadDir(pluginDir)
		if err != nil {
			return nil, &gateError{"skills", pluginName, err.Error()}
		}
		skillDirs := 0
		seenSkills := make(map[string]bool)
		for _, skillEntry := range skillEntries {
			if !skillEntry.IsDir() {
				continue
			}
			skillMD := filepath.Join(pluginDir, skillEntry.Name(), "SKILL.md")
			raw, err := os.ReadFile(skillMD)
			if err != nil {
				continue
			}
			skillDirs++
			if seenSkills[skillEntry.Name()] {
				return nil, &gateError{"skill", pluginName + "/" + skillEntry.Name(), "duplicate skill name"}
			}
			seenSkills[skillEntry.Name()] = true
			if _, err := gateValidateSkillMetadata(pluginName, skillEntry.Name(), raw); err != nil {
				return nil, err
			}
		}
		if skillDirs == 0 {
			return nil, &gateError{"skills", pluginName, "no SKILL.md discovered"}
		}
		loaded, err := skill.LoadPluginDir(pluginDir)
		if err != nil {
			return nil, &gateError{"skills", pluginName, err.Error()}
		}
		if len(loaded) == 0 || len(loaded) != skillDirs {
			return nil, &gateError{"skills", pluginName, "scanned " + itoa(skillDirs) + " dirs but loaded " + itoa(len(loaded))}
		}
		for _, item := range loaded {
			info := item.ToInfo()
			if err := gateValidateSkillAddress(info); err != nil {
				return nil, err
			}
			if utf8.RuneCountInString(info.Description) > model.SkillDescriptionMaxRunes ||
				utf8.RuneCountInString(info.WhenToUse) > model.SkillWhenToUseMaxRunes {
				return nil, &gateError{"metadata", info.Name, "truncation invariant broken"}
			}
		}
		records = append(records, gatePluginRecord{
			Name:   manifestName,
			Def:    visibility.Def{Name: manifestName, Include: manifest.Include, Exclude: manifest.Exclude},
			Skills: loaded,
		})
		seenPlugins[manifestName] = true
	}
	for _, expected := range gateBuiltinPlugins {
		if !seenPlugins[expected] {
			return nil, &gateError{"plugins", expected, "builtin plugin directory missing"}
		}
	}
	return records, nil
}

func gateSkillInfos(skills []skill.Skill) []model.SkillInfo {
	infos := make([]model.SkillInfo, 0, len(skills))
	for _, item := range skills {
		infos = append(infos, item.ToInfo())
	}
	return infos
}

func gateRegisterSkillActivate(t *testing.T, runtime *assemble.Runtime, reg *skill.Registry) {
	t.Helper()
	port := host.NewSkillActivationPort()
	skillsPort := host.SkillPort{Registry: reg}
	sessiondapp.RegisterSkillActivateTool(runtime, reg, func(ctx context.Context, name string) (skill.Skill, error) {
		info, err := port.ActivateScoped(name, skillsPort, registry.RolePluginsFromContext(ctx), nil)
		if err != nil {
			return skill.Skill{}, err
		}
		return skill.Skill{Name: info.Name, Description: info.Description, WhenToUse: info.WhenToUse, Prompt: info.Prompt}, nil
	})
}

func gateNewRuntime(t *testing.T) *assemble.Runtime {
	t.Helper()
	path := filepath.Join(t.TempDir(), "accounts.yaml")
	content := "roles:\n  agent:\n    - model: test-model\n      base_url: http://localhost\n      api_key: test-key-not-used\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	runtime, err := assemble.NewRuntime(assemble.RuntimeConfig{AccountsPath: path, ToolCallTimeout: 30 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	runtime.SetPermissionConfig(toolspermission.PermissionConfig{Mode: toolspermission.ModeFullAccess},
		func(*toolspermission.ApprovalContext) (*toolspermission.ApprovalResponse, error) {
			return &toolspermission.ApprovalResponse{Choice: "allow"}, nil
		})
	t.Cleanup(runtime.Shutdown)
	return runtime
}

type gateActivateResult struct {
	Status       string              `json:"status"`
	Skill        string              `json:"skill"`
	Description  string              `json:"description"`
	Reason       string              `json:"reason"`
	Instructions string              `json:"instructions"`
	Available    []string            `json:"available"`
	Hint         string              `json:"hint"`
	Address      *model.SkillAddress `json:"address"`
}

func gateDispatchActivate(t *testing.T, runtime *assemble.Runtime, name string) gateActivateResult {
	t.Helper()
	return gateDispatchActivateWithContext(t, runtime, context.Background(), name)
}

func gateDispatchActivateWithContext(t *testing.T, runtime *assemble.Runtime, ctx context.Context, name string) gateActivateResult {
	t.Helper()
	raw, err := runtime.Agent().DirectDispatch(ctx, "skill_activate", `{"name":`+quoteJSON(name)+`,"reason":"gate"}`)
	if err != nil {
		t.Fatalf("skill_activate(%q) dispatch error: %v", name, err)
	}
	var result gateActivateResult
	if err := json.Unmarshal([]byte(raw), &result); err != nil {
		t.Fatalf("decode skill_activate result %q: %v", raw, err)
	}
	return result
}

func quoteJSON(value string) string {
	encoded, _ := json.Marshal(value)
	return string(encoded)
}

func gateWriteSyntheticPlugin(t *testing.T, root, pluginName, skillName, description, whenToUse, body string) (skill.Skill, string) {
	t.Helper()
	pluginDir := filepath.Join(root, pluginName)
	skillDir := filepath.Join(pluginDir, skillName)
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := "---\nschema_version: 1\nname: " + pluginName + "\ndescription: gate fixture\ninclude: []\nexclude: []\n---\n# " + pluginName + "\n"
	if err := os.WriteFile(filepath.Join(pluginDir, "plugin.md"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	skillMD := "---\ndescription: " + quoteYAML(description) + "\n"
	if whenToUse != "" {
		skillMD += "when_to_use: " + quoteYAML(whenToUse) + "\n"
	}
	skillMD += "---\n\n" + body + "\n"
	skillFile := filepath.Join(skillDir, "SKILL.md")
	if err := os.WriteFile(skillFile, []byte(skillMD), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "notes.txt"), []byte("RESOURCE-SENTINEL"), 0o644); err != nil {
		t.Fatal(err)
	}
	loaded, err := skill.LoadPluginDir(pluginDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded) != 1 {
		t.Fatalf("synthetic plugin loaded %d skills", len(loaded))
	}
	return loaded[0], pluginDir
}

func quoteYAML(value string) string {
	encoded, _ := json.Marshal(value)
	return string(encoded)
}

func gateSystemPromptForCatalog(t *testing.T, skills []model.SkillInfo) string {
	t.Helper()
	core := state.New(contract.Dependencies{Skills: gateCatalogPort{skills: skills}})
	ps := promptStub{}
	coordinator := prompt_layer.NewCoordinator(prompt_layer.Deps{
		Core: core, PromptStack: ps, Tasks: gateTasksStub{}, SkillSigil: "$",
	})
	return coordinator.SystemPromptForActiveTaskLockedFor("gate-session")
}

// gateCatalogPort / promptStub / gateTasksStub 只让目录段经真实 coordinator 组装。
type gateCatalogPort struct{ skills []model.SkillInfo }

func (port gateCatalogPort) All() []model.SkillInfo { return port.skills }
func (port gateCatalogPort) Get(string) (model.SkillInfo, bool) {
	return model.SkillInfo{}, false
}

type promptStub struct{}

func (promptStub) ClearKind(string)            {}
func (promptStub) Push(string, string, string) {}
func (promptStub) Render() string              { return "BASE" }

type gateTasksStub struct{}

func (gateTasksStub) CurrentTaskExecution() *task_context.TaskExecutionState { return nil }
func (gateTasksStub) CurrentTaskExecutionFor(string) *task_context.TaskExecutionState {
	return nil
}
func (gateTasksStub) ActivePlanID() string          { return "" }
func (gateTasksStub) ActivePlanIDFor(string) string { return "" }
func (gateTasksStub) PlanSequence() uint64          { return 0 }
func (gateTasksStub) PlanSequenceFor(string) uint64 { return 0 }

// TestSkillDiscoveryGatePositive 正向门禁：合规必须通过。
func TestSkillDiscoveryGatePositive(t *testing.T) {
	root := filepath.Join(repoRoot(), "plugins")
	records, err := gateScanPluginRoot(root)
	if err != nil {
		t.Fatalf("real builtin plugins violate discovery gate: %v", err)
	}
	if len(records) < len(gateBuiltinPlugins) {
		t.Fatalf("scanned %d plugins, want at least %d", len(records), len(gateBuiltinPlugins))
	}
	probe := gateProbeTools()
	for _, record := range records {
		record := record
		t.Run("plugin/"+record.Name, func(t *testing.T) {
			if err := gateRequireMainAgentSkillActivate(record.Name, visibility.VisibleName([]visibility.Def{record.Def}, "skill_activate")); err != nil {
				t.Fatal(err)
			}
			manager := visibility.NewManager()
			if err := manager.Define(record.Def.Name, record.Def.Description, record.Def.Include, record.Def.Exclude); err != nil {
				t.Fatal(err)
			}
			if err := manager.Activate(record.Def.Name); err != nil {
				t.Fatal(err)
			}
			if names := gateToolNames(manager.Filter(probe)); !gateHasName(names, "skill_activate") {
				t.Fatalf("plugin %q Filter surface = %v, missing skill_activate", record.Name, names)
			}

			catalog := prompt_layer.RenderSkillCatalog(gateSkillInfos(record.Skills), "$")
			if catalog == "" {
				t.Fatalf("plugin %q rendered empty catalog", record.Name)
			}
			second := prompt_layer.RenderSkillCatalog(gateSkillInfos(record.Skills), "$")
			if catalog != second {
				t.Fatalf("plugin %q catalog not byte-stable", record.Name)
			}
			for _, item := range record.Skills {
				info := item.ToInfo()
				if err := gateValidateSkillAddress(info); err != nil {
					t.Fatal(err)
				}
				if info.Description == "" {
					t.Fatalf("skill %q description empty", info.Name)
				}
				if !strings.Contains(catalog, "- "+info.Name+": "+info.Description) &&
					!strings.Contains(catalog, "- "+info.Name) {
					t.Fatalf("catalog missing skill %q entry: %q", info.Name, catalog)
				}
				if !strings.Contains(catalog, "\n  address: "+info.Address.SkillFile) {
					t.Fatalf("catalog missing address for %q: %q", info.Name, catalog)
				}
				if !strings.Contains(catalog, "\n  root: "+info.Address.RootDir) {
					t.Fatalf("catalog missing root for %q: %q", info.Name, catalog)
				}
				if info.WhenToUse != "" && !strings.Contains(catalog, "\n  when: ") {
					t.Fatalf("catalog missing when line for %q", info.Name)
				}
				if info.Prompt != "" && strings.Contains(catalog, info.Prompt) {
					t.Fatalf("catalog leaked prompt body for %q", info.Name)
				}
			}
		})
	}

	// 当前激活插件隔离 + 切插件只换目录 + 真实 system prompt 组装。
	reg := skill.NewRegistry()
	for _, record := range records {
		if err := reg.PublishPluginSkills(record.Name, record.Skills); err != nil {
			t.Fatal(err)
		}
	}
	ownFiles := make(map[string]map[string]bool, len(records))
	for _, record := range records {
		files := make(map[string]bool)
		for _, item := range record.Skills {
			files[item.FilePath] = true
		}
		ownFiles[record.Name] = files
	}
	for _, record := range records {
		reg.ActivatePlugin(record.Name)
		active := reg.All()
		if len(active) != len(record.Skills) {
			t.Fatalf("active plugin %q exposes %d skills, want %d", record.Name, len(active), len(record.Skills))
		}
		catalog := prompt_layer.RenderSkillCatalog(gateSkillInfos(active), "$")
		for _, line := range strings.Split(catalog, "\n") {
			if strings.HasPrefix(line, "  address: ") {
				file := strings.TrimPrefix(line, "  address: ")
				if !ownFiles[record.Name][file] {
					t.Fatalf("plugin %q catalog leaked foreign address %q", record.Name, file)
				}
			}
		}
		systemPrompt := gateSystemPromptForCatalog(t, gateSkillInfos(active))
		if !strings.Contains(systemPrompt, "## Available Skills") {
			t.Fatalf("direct plugin %q system prompt missing catalog: %q", record.Name, systemPrompt)
		}
		for _, item := range active {
			if item.Prompt != "" && strings.Contains(systemPrompt, item.Prompt) {
				t.Fatalf("system prompt leaked skill body for %q", item.Name)
			}
		}
	}

	// 合规合成 fixture：when_to_use + 资源根 + 目录地址。
	fixtureRoot := t.TempDir()
	fixtureSkill, fixturePluginDir := gateWriteSyntheticPlugin(t,
		fixtureRoot, "gate-fixture", "demo",
		"synthetic demo skill", "when testing synthetic discovery", "SYNTH-DEMO-BODY-SENTINEL")
	fixtureInfo := fixtureSkill.ToInfo()
	if err := gateValidateSkillAddress(fixtureInfo); err != nil {
		t.Fatal(err)
	}
	fixtureCatalog := prompt_layer.RenderSkillCatalog([]model.SkillInfo{fixtureInfo}, "$")
	for _, want := range []string{
		"- demo: synthetic demo skill",
		"\n  when: when testing synthetic discovery",
		"\n  address: " + fixtureInfo.Address.SkillFile,
		"\n  root: " + fixtureInfo.Address.RootDir,
	} {
		if !strings.Contains(fixtureCatalog, want) {
			t.Fatalf("fixture catalog missing %q: %q", want, fixtureCatalog)
		}
	}
	if strings.Contains(fixtureCatalog, "SYNTH-DEMO-BODY-SENTINEL") || strings.Contains(fixtureCatalog, "RESOURCE-SENTINEL") {
		t.Fatalf("fixture catalog leaked body/resource: %q", fixtureCatalog)
	}
	fixtureDef := visibility.Def{Name: "gate-fixture"}
	if err := gateRequireMainAgentSkillActivate(fixtureDef.Name, visibility.VisibleName([]visibility.Def{fixtureDef}, "skill_activate")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(fixturePluginDir, "demo", "notes.txt")); err != nil {
		t.Fatalf("fixture resource missing: %v", err)
	}

	// 用 skill_activate 激活 fixture → 返回 description/address/instructions →
	// 任务 transcript 落 Trusted Active Skill 正文（下一轮可见）。
	fixtureRegistry := skill.NewRegistry()
	fixtureRegistry.SetPluginSkills("gate-fixture", []skill.Skill{fixtureSkill})
	fixtureRegistry.ActivatePlugin("gate-fixture")
	runtime := gateNewRuntime(t)
	gateRegisterSkillActivate(t, runtime, fixtureRegistry)
	result := gateDispatchActivate(t, runtime, "demo")
	if result.Status != "activated" || result.Skill != "demo" || result.Description != "synthetic demo skill" {
		t.Fatalf("fixture activation failed: %+v", result)
	}
	if result.Address == nil || result.Address.SkillFile != fixtureInfo.Address.SkillFile ||
		result.Address.RootDir != fixtureInfo.Address.RootDir {
		t.Fatalf("fixture activation address mismatch: %+v want %+v", result.Address, fixtureInfo.Address)
	}
	if !strings.Contains(result.Instructions, "SYNTH-DEMO-BODY-SENTINEL") {
		t.Fatalf("fixture activation instructions missing body: %q", result.Instructions)
	}
	assertTrustedActiveSkillInTranscript(t, "gate-session", "demo", result.Instructions)

	// E12：skill_activate 不接受地址入参；伪造 address 参数不会覆盖 loader 的真实地址。
	forgedRaw, err := runtime.Agent().DirectDispatch(context.Background(), "skill_activate",
		`{"name":"demo","address":{"skill_file":"/etc/passwd","root_dir":"/"}}`)
	if err != nil {
		t.Fatalf("forged address call failed: %v", err)
	}
	var forged gateActivateResult
	if err := json.Unmarshal([]byte(forgedRaw), &forged); err != nil {
		t.Fatalf("decode forged result: %v", err)
	}
	if forged.Address == nil || forged.Address.SkillFile != fixtureInfo.Address.SkillFile ||
		forged.Address.RootDir != fixtureInfo.Address.RootDir {
		t.Fatalf("forged address must not override loader address: %+v", forged.Address)
	}

	// AdaptSkill 与 Skill.ToInfo 字段逐项一致（跨实现一致性）。
	adapted := sessionadapter.AdaptSkill(fixtureSkill)
	if adapted.Name != fixtureInfo.Name || adapted.Description != fixtureInfo.Description ||
		adapted.WhenToUse != fixtureInfo.WhenToUse || adapted.Prompt != fixtureInfo.Prompt {
		t.Fatalf("AdaptSkill diverged from ToInfo: %+v vs %+v", adapted, fixtureInfo)
	}
	if adapted.Address == nil || adapted.Address.SkillFile != fixtureInfo.Address.SkillFile ||
		adapted.Address.RootDir != fixtureInfo.Address.RootDir {
		t.Fatalf("AdaptSkill address diverged: %+v vs %+v", adapted.Address, fixtureInfo.Address)
	}

	// 切插件后目录只换成新插件技能。
	otherRoot := t.TempDir()
	otherSkill, _ := gateWriteSyntheticPlugin(t, otherRoot, "gate-other", "other-skill", "other plugin skill", "", "OTHER-BODY")
	reg2 := skill.NewRegistry()
	reg2.SetPluginSkills("gate-fixture", []skill.Skill{fixtureSkill})
	reg2.SetPluginSkills("gate-other", []skill.Skill{otherSkill})
	reg2.ActivatePlugin("gate-fixture")
	if catalog := prompt_layer.RenderSkillCatalog(gateSkillInfos(reg2.All()), "$"); !strings.Contains(catalog, "- demo:") || strings.Contains(catalog, "other-skill") {
		t.Fatalf("before switch catalog wrong: %q", catalog)
	}
	reg2.ActivatePlugin("gate-other")
	if catalog := prompt_layer.RenderSkillCatalog(gateSkillInfos(reg2.All()), "$"); !strings.Contains(catalog, "- other-skill:") || strings.Contains(catalog, "- demo:") {
		t.Fatalf("after switch catalog wrong: %q", catalog)
	}
}

func assertTrustedActiveSkillInTranscript(t *testing.T, sessionID, skillName, instructions string) {
	t.Helper()
	core := state.New(contract.Dependencies{})
	core.Snapshot.Session.ID = sessionID
	tasks := task_context.NewCoordinator(task_context.Deps{
		Core: core, CurrentSessionID: func() string { return sessionID },
	})
	taskState := task_context.NewTaskExecutionState("gate-request", "verify skill activation", "medium")
	core.ViewMu.Lock()
	tasks.ActivateTaskSkillsLocked(taskState, []dto.PromptLayer{{Kind: "skill", Name: skillName, Text: instructions}})
	core.ViewMu.Unlock()
	found := false
	for _, event := range tasks.TranscriptFor(sessionID) {
		if event.Role == "user" && strings.Contains(event.Content, task_context.ActiveSkillMarker) &&
			strings.Contains(event.Content, "## Trusted Active Skill: "+skillName) &&
			strings.Contains(event.Content, strings.TrimSpace(instructions)) {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("transcript missing Trusted Active Skill event for %q", skillName)
	}
}

// TestSkillDiscoveryGateNegative 反向门禁：违规必须被捕获/拒绝（表驱动子用例）。
func TestSkillDiscoveryGateNegative(t *testing.T) {
	t.Run("cross_plugin_leak", func(t *testing.T) {
		root := t.TempDir()
		skillA, _ := gateWriteSyntheticPlugin(t, root, "plugin-a", "review", "plugin A review", "", "A BODY")
		skillB, _ := gateWriteSyntheticPlugin(t, root, "plugin-b", "review", "plugin B review", "", "B BODY")
		onlyB, _ := gateWriteSyntheticPlugin(t, root, "plugin-b2", "beta", "only B", "", "B2 BODY")
		_ = skillB
		reg := skill.NewRegistry()
		reg.SetPluginSkills("plugin-a", []skill.Skill{skillA})
		reg.SetPluginSkills("plugin-b", []skill.Skill{skillB})
		reg.SetPluginSkills("plugin-b2", []skill.Skill{onlyB})
		reg.ActivatePlugin("plugin-a")
		catalog := prompt_layer.RenderSkillCatalog(gateSkillInfos(reg.All()), "$")
		if strings.Contains(catalog, "plugin B") || strings.Contains(catalog, "beta") {
			t.Fatalf("catalog leaked other plugin skill: %q", catalog)
		}
		if !strings.Contains(catalog, "- review: plugin A review") {
			t.Fatalf("catalog missing active plugin skill: %q", catalog)
		}
		info, ok := reg.Get("review")
		if !ok || info.Description != "plugin A review" {
			t.Fatalf("active plugin review resolved wrong: %+v ok=%v", info, ok)
		}
		runtime := gateNewRuntime(t)
		gateRegisterSkillActivate(t, runtime, reg)
		unknown := gateDispatchActivate(t, runtime, "beta")
		if unknown.Status != "unknown_skill" || strings.Join(unknown.Available, ",") != "review" {
			t.Fatalf("unknown skill must only list active plugin: %+v", unknown)
		}
	})

	t.Run("missing_or_overlong_metadata", func(t *testing.T) {
		cases := []struct {
			name    string
			raw     string
			wantErr bool
		}{
			{"missing_description", "---\nname: a\n---\n", true},
			{"empty_description", "---\ndescription: \"   \"\n---\n\n", true},
			{"overlong_description", "---\ndescription: \"" + strings.Repeat("a", model.SkillDescriptionMaxRunes+1) + "\"\n---\nbody\n", true},
			{"overlong_when_to_use", "---\ndescription: ok\nwhen_to_use: \"" + strings.Repeat("a", model.SkillWhenToUseMaxRunes+1) + "\"\n---\nbody\n", true},
			{"at_limits", "---\ndescription: \"" + strings.Repeat("a", model.SkillDescriptionMaxRunes) + "\"\nwhen_to_use: \"" + strings.Repeat("b", model.SkillWhenToUseMaxRunes) + "\"\n---\nbody\n", false},
			{"fallback_first_line", "---\nname: a\n---\n\n# heading fallback\nbody\n", false},
		}
		for _, tc := range cases {
			tc := tc
			t.Run(tc.name, func(t *testing.T) {
				_, err := gateValidateSkillMetadata("synthetic", "demo", []byte(tc.raw))
				if tc.wantErr && err == nil {
					t.Fatal("expected metadata gate failure, got nil")
				}
				if !tc.wantErr && err != nil {
					t.Fatalf("expected metadata gate pass, got %v", err)
				}
			})
		}
	})

	t.Run("bad_address", func(t *testing.T) {
		root := t.TempDir()
		good, _ := gateWriteSyntheticPlugin(t, root, "good", "demo", "valid", "", "body")
		goodInfo := good.ToInfo()
		if err := gateValidateSkillAddress(goodInfo); err != nil {
			t.Fatalf("valid address rejected: %v", err)
		}
		otherRoot := t.TempDir()
		if err := os.MkdirAll(otherRoot, 0o755); err != nil {
			t.Fatal(err)
		}
		cases := []struct {
			name  string
			info  model.SkillInfo
			isBad bool
		}{
			{"nil_address", model.SkillInfo{Name: "demo"}, true},
			{"missing_file", model.SkillInfo{Name: "demo", Address: &model.SkillAddress{SkillFile: filepath.Join(root, "missing", "SKILL.md"), RootDir: root}}, true},
			{"relative_file", model.SkillInfo{Name: "demo", Address: &model.SkillAddress{SkillFile: filepath.Join("skills", "demo", "SKILL.md"), RootDir: root}}, true},
			{"escapes_root", model.SkillInfo{Name: "demo", Address: &model.SkillAddress{SkillFile: goodInfo.Address.SkillFile, RootDir: otherRoot}}, true},
			{"fabricated_path", model.SkillInfo{Name: "demo", Address: &model.SkillAddress{SkillFile: filepath.Join(root, "good", "demo", "..", "..", "other", "SKILL.md"), RootDir: goodInfo.Address.RootDir}}, true},
			{"valid", goodInfo, false},
		}
		for _, tc := range cases {
			tc := tc
			t.Run(tc.name, func(t *testing.T) {
				err := gateValidateSkillAddress(tc.info)
				if tc.isBad && err == nil {
					t.Fatal("bad address passed gate")
				}
				if !tc.isBad && err != nil {
					t.Fatalf("valid address rejected: %v", err)
				}
			})
		}
	})

	t.Run("body_leak", func(t *testing.T) {
		out := prompt_layer.RenderSkillCatalog([]model.SkillInfo{{
			Name: "review", Description: "review code", WhenToUse: "when reviewing",
			Address: &model.SkillAddress{SkillFile: "/abs/review/SKILL.md", RootDir: "/abs/review"},
			Prompt:  "BODY-LEAK-SENTINEL",
		}}, "$")
		if strings.Contains(out, "BODY-LEAK-SENTINEL") {
			t.Fatalf("catalog leaked prompt body: %q", out)
		}
	})

	t.Run("hidden_skill_activate", func(t *testing.T) {
		if err := gateRequireMainAgentSkillActivate("synthetic-hidden", false); err == nil {
			t.Fatal("gate must reject a main-agent face that hides skill_activate")
		}
		root := filepath.Join(repoRoot(), "plugins")
		records, err := gateScanPluginRoot(root)
		if err != nil {
			t.Fatalf("scan builtin plugins: %v", err)
		}
		for _, record := range records {
			if err := gateRequireMainAgentSkillActivate(record.Name, visibility.VisibleName([]visibility.Def{record.Def}, "skill_activate")); err != nil {
				t.Fatal(err)
			}
		}
	})

	t.Run("delegated_surface", func(t *testing.T) {
		policy := registry.NewPolicy(registry.PolicyDeps{})
		tools := gateProbeTools()
		contexts := []context.Context{
			dto.WithSceneScope(context.Background(), dto.SceneScope{SceneID: "s1", Role: dto.RoleSubAgent}),
			registry.WithDelegatedExecution(context.Background(), "general-purpose", "readwrite", ""),
			registry.WithDelegatedExecution(context.Background(), "hardware-cad", "readwrite", "full"),
		}
		for _, ctx := range contexts {
			visible := gateToolNames(policy.Filter(ctx, tools))
			// 2026-12-20 用户裁决：委派面仍隐藏 switch_plugin/switch_mode，
			// 但 skill_activate 可见且可调用（激活范围由角色装配插件集合约束）。
			for _, hidden := range []string{"switch_plugin", "switch_mode"} {
				if gateHasName(visible, hidden) {
					t.Fatalf("delegated surface must not expose %s: %v", hidden, visible)
				}
			}
			if !gateHasName(visible, "skill_activate") {
				t.Fatalf("delegated surface must expose skill_activate: %v", visible)
			}
		}
	})

	t.Run("exclude_veto", func(t *testing.T) {
		def := visibility.Def{Name: "locked", Include: []string{"read_file"}, Exclude: []string{"skill_*"}}
		if visibility.VisibleName([]visibility.Def{def}, "skill_activate") {
			t.Fatal("exclude must veto skill_activate even on main agent")
		}
		manager := visibility.NewManager()
		if err := manager.Define(def.Name, def.Description, def.Include, def.Exclude); err != nil {
			t.Fatal(err)
		}
		if err := manager.Activate(def.Name); err != nil {
			t.Fatal(err)
		}
		if gateHasName(gateToolNames(manager.Filter(gateProbeTools())), "skill_activate") {
			t.Fatal("exclude veto failed on Manager.Filter")
		}
	})

	t.Run("unknown_or_goal", func(t *testing.T) {
		root := t.TempDir()
		goalSkill, _ := gateWriteSyntheticPlugin(t, root, "active", "goal", "goal skill", "", "GOAL BODY")
		reviewSkill, _ := gateWriteSyntheticPlugin(t, root, "active2", "review", "review skill", "", "REVIEW BODY")
		otherSkill, _ := gateWriteSyntheticPlugin(t, root, "other", "beta", "other skill", "", "OTHER BODY")
		reg := skill.NewRegistry()
		reg.SetPluginSkills("active", []skill.Skill{goalSkill})
		reg.SetPluginSkills("active2", []skill.Skill{reviewSkill})
		reg.SetPluginSkills("other", []skill.Skill{otherSkill})
		reg.ActivatePlugin("active")
		runtime := gateNewRuntime(t)
		gateRegisterSkillActivate(t, runtime, reg)
		goalResult := gateDispatchActivate(t, runtime, "goal")
		if goalResult.Status == "activated" || !strings.Contains(goalResult.Reason, "not model-activatable") {
			t.Fatalf("goal must be rejected from model activation: %+v", goalResult)
		}
		unknown := gateDispatchActivate(t, runtime, "beta")
		if unknown.Status != "unknown_skill" || strings.Join(unknown.Available, ",") != "goal" {
			t.Fatalf("unknown available must only contain active plugin skills: %+v", unknown)
		}
	})
}

// TestSkillDiscoveryGateRoleScopedActivation 钉住 2026-12-20 裁决的角色装配范围：
// 委派角色（subagent/teammate）按 ctx 的角色装配插件集合解析技能（忽略全局
// activePlugin）；装配外技能不可激活，available 只列装配集合内技能，提示说明
// 角色装配范围而非 active plugin。
func TestSkillDiscoveryGateRoleScopedActivation(t *testing.T) {
	root := t.TempDir()
	alphaSkill, _ := gateWriteSyntheticPlugin(t, root, "alpha", "alpha-skill", "alpha skill", "", "ALPHA BODY")
	betaSkill, _ := gateWriteSyntheticPlugin(t, root, "beta", "beta-skill", "beta skill", "", "BETA BODY")
	gammaSkill, _ := gateWriteSyntheticPlugin(t, root, "gamma", "gamma-skill", "gamma skill", "", "GAMMA BODY")
	reg := skill.NewRegistry()
	reg.SetPluginSkills("alpha", []skill.Skill{alphaSkill})
	reg.SetPluginSkills("beta", []skill.Skill{betaSkill})
	reg.SetPluginSkills("gamma", []skill.Skill{gammaSkill})
	reg.ActivatePlugin("gamma")

	runtime := gateNewRuntime(t)
	for _, pluginName := range []string{"alpha", "beta", "gamma"} {
		if err := runtime.DefinePlugin(pluginName, pluginName+" plugin", nil, nil); err != nil {
			t.Fatalf("DefinePlugin(%s): %v", pluginName, err)
		}
	}
	gateRegisterSkillActivate(t, runtime, reg)
	roleCtx := registry.WithRolePlugins(context.Background(), []string{"alpha", "beta"})

	activated := gateDispatchActivateWithContext(t, runtime, roleCtx, "alpha-skill")
	if activated.Status != "activated" || activated.Skill != "alpha-skill" {
		t.Fatalf("role-scoped activation from assembled plugins failed: %+v", activated)
	}
	if !strings.Contains(activated.Instructions, "ALPHA BODY") {
		t.Fatalf("role-scoped activation missing instructions: %q", activated.Instructions)
	}

	unknown := gateDispatchActivateWithContext(t, runtime, roleCtx, "gamma-skill")
	if unknown.Status != "unknown_skill" || strings.Join(unknown.Available, ",") != "alpha-skill,beta-skill" {
		t.Fatalf("out-of-assembly skill must be rejected with role-scoped available list: %+v", unknown)
	}
	if !strings.Contains(unknown.Hint, "assembled plugin") || !strings.Contains(unknown.Hint, "cannot switch_plugin") {
		t.Fatalf("unknown hint must explain role assembly scope and switch_plugin restriction: %q", unknown.Hint)
	}
}

// TestSkillDiscoveryGatePromptGuidance 钉住提示词面：所有 Agent Profile 正文、
// 默认系统提示词与 default 插件提示词都包含 Use skill_activate 的引导；角色提示词
// 不得残留“不能激活技能/看不到技能”类误导。
func TestSkillDiscoveryGatePromptGuidance(t *testing.T) {
	root := repoRoot()
	agentEntries, err := os.ReadDir(filepath.Join(root, "agents"))
	if err != nil {
		t.Fatalf("read agents dir: %v", err)
	}
	checked := 0
	for _, entry := range agentEntries {
		if !entry.IsDir() {
			continue
		}
		path := filepath.Join(root, "agents", entry.Name(), "agent.md")
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		header, body := gateSplitFrontMatter(raw)
		if len(header) == 0 || !strings.Contains(string(header), "id:") {
			t.Errorf("%s: front matter missing/invalid", path)
		}
		bodyText := string(body)
		for _, want := range []string{"Available Skills", "skill_activate"} {
			if !strings.Contains(bodyText, want) {
				t.Errorf("%s: missing skill guidance token %q", path, want)
			}
		}
		for _, forbidden := range []string{"cannot activate skills", "cannot switch plugins or activate skills"} {
			if strings.Contains(bodyText, forbidden) {
				t.Errorf("%s: still carries stale skill restriction %q", path, forbidden)
			}
		}
		checked++
	}
	if checked < 23 {
		t.Fatalf("scanned %d agent profiles, want >= 23", checked)
	}

	instructions, err := os.ReadFile(filepath.Join(root, "kernel", "prompt", "assets", "assets", "system", "instructions.md"))
	if err != nil {
		t.Fatalf("read system instructions: %v", err)
	}
	for _, want := range []string{"Available Skills", "skill_activate", "unactivated skill"} {
		if !strings.Contains(string(instructions), want) {
			t.Errorf("system instructions missing skill discipline token %q", want)
		}
	}

	pluginMD, err := os.ReadFile(filepath.Join(root, "plugins", "default", "plugin.md"))
	if err != nil {
		t.Fatalf("read plugins/default/plugin.md: %v", err)
	}
	pluginText := string(pluginMD)
	for _, want := range []string{"skill_activate", "desktop-discipline", "visual-answer", "ssh", "writing"} {
		if !strings.Contains(pluginText, want) {
			t.Errorf("plugins/default/plugin.md missing %q", want)
		}
	}
}
