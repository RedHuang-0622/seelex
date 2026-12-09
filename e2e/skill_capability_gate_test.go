package e2e

// 本文件是 Skill 能力面治理的**唯一判据实现**（AGENTS.md §8「单一实现」）。
//
// 它回答三个问题：
//  1. 每个 SKILL.md 是否声明了自己的能力类别（runtime）；
//  2. 声明为 cli/external 的能力是否真的存在（entry/requires）、插件工具面是否给得起（bash/写工具）；
//  3. 正文引用的技能内资源（scripts/helpers/references/agents/lib/...）是否真的落盘。
//
// 设计：docs/arch/skill-capability-model.md。运行时加载器不读这些新字段，
// 判定只发生在 CI；因此本文件不反向依赖 skill 运行时，也不修改 loader。

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/internal/pluginstest"
	"gopkg.in/yaml.v3"
)

type skillCapabilityFrontMatter struct {
	Name     string   `yaml:"name"`
	Runtime  string   `yaml:"runtime"`
	Entry    string   `yaml:"entry"`
	Requires []string `yaml:"requires"`
}

type pluginToolFaceFrontMatter struct {
	Include    []string `yaml:"include"`
	MCPServers []struct {
		Name string `yaml:"name"`
	} `yaml:"mcp_servers"`
}

var (
	// 允许作为技能资源的目录词表：只有这些前缀下的文件才要求"必须落盘"。
	// 目的：不把 SKILL.md 里作为**目标项目示例**出现的 src/index.ts、__main__.py
	// 误判为技能自己的资源。
	skillResourceRef = regexp.MustCompile(`(?:^|/)(scripts|helpers|references|agents|lib|eval-viewer|templates|assets)/[^\s` + "`" + `<>${}*|~]+\.(?:py|sh|ps1|js|mjs|cjs|ts|md)$`)
	executableRef    = regexp.MustCompile(`\.(?:py|sh|ps1|js|mjs|cjs|ts)$`)
	codeSpan         = regexp.MustCompile("`([^`\n]+)`")
)

func TestSkillCapabilityGate(t *testing.T) {
	pluginstest.SkipIfMissing(t)
	pluginRoot := pluginstest.Dir()
	repoRoot, err := filepath.Abs(filepath.Join(pluginRoot, ".."))
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}

	pluginEntries, err := os.ReadDir(pluginRoot)
	if err != nil {
		t.Fatalf("read plugins root: %v", err)
	}
	checked := 0
	for _, pluginEntry := range pluginEntries {
		if !pluginEntry.IsDir() {
			continue
		}
		pluginName := pluginEntry.Name()
		pluginDir := filepath.Join(pluginRoot, pluginName)
		toolFace := loadPluginToolFace(t, pluginDir)

		skillEntries, err := os.ReadDir(pluginDir)
		if err != nil {
			t.Fatalf("read plugin %s: %v", pluginName, err)
		}
		for _, skillEntry := range skillEntries {
			if !skillEntry.IsDir() {
				continue
			}
			skillDir := filepath.Join(pluginDir, skillEntry.Name())
			skillMD := filepath.Join(skillDir, "SKILL.md")
			if _, err := os.Stat(skillMD); err != nil {
				continue
			}
			checked++
			skillName := skillEntry.Name()
			t.Run(pluginName+"/"+skillName, func(t *testing.T) {
				checkSkillCapability(t, repoRoot, pluginName, pluginDir, skillDir, skillMD, toolFace)
			})
		}
	}
	if checked == 0 {
		t.Fatal("没扫到任何 SKILL.md——能力门禁的扫描口径失效")
	}
}

func loadPluginToolFace(t *testing.T, pluginDir string) pluginToolFaceFrontMatter {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(pluginDir, "plugin.md"))
	if err != nil {
		t.Fatalf("read plugin.md: %v", err)
	}
	var face pluginToolFaceFrontMatter
	if err := yaml.Unmarshal(frontMatterBytes(raw), &face); err != nil {
		t.Fatalf("parse plugin.md front matter: %v", err)
	}
	return face
}

func checkSkillCapability(t *testing.T, repoRoot, pluginName, pluginDir, skillDir, skillMD string, face pluginToolFaceFrontMatter) {
	t.Helper()
	raw, err := os.ReadFile(skillMD)
	if err != nil {
		t.Fatalf("read SKILL.md: %v", err)
	}
	var fm skillCapabilityFrontMatter
	if err := yaml.Unmarshal(frontMatterBytes(raw), &fm); err != nil {
		t.Fatalf("parse SKILL.md front matter: %v", err)
	}
	body := string(raw)

	includeAll := len(face.Include) == 0
	hasBash := includeAll || containsTool(face.Include, "bash")
	hasWriter := includeAll || containsPrefix(face.Include, "write") || containsPrefix(face.Include, "edit")
	hasMCP := len(face.MCPServers) > 0

	switch strings.TrimSpace(fm.Runtime) {
	case "":
		t.Errorf("缺少 runtime 声明：必须是 native|cli|external|prompt（见 docs/arch/skill-capability-model.md）")
	case "cli":
		entry := cleanRef(fm.Entry)
		if entry == "" {
			t.Errorf("runtime=cli 必须声明 entry")
			break
		}
		entryPath := filepath.Join(skillDir, filepath.FromSlash(entry))
		if info, statErr := os.Stat(entryPath); statErr != nil || info.IsDir() {
			t.Errorf("runtime=cli 的 entry 不存在：%s", entry)
		}
		if !strings.Contains(body, entry) && !strings.Contains(body, filepath.Base(entry)) {
			t.Errorf("entry %q 没有被正文引用（孤儿入口：模型不知道何时调用它）", entry)
		}
		if len(fm.Requires) == 0 {
			t.Errorf("runtime=cli 必须声明 requires（解释器/外部依赖）")
		}
		if !hasBash {
			t.Errorf("runtime=cli 需要插件 %s 的 include 给 bash（当前 include=%v）", pluginName, face.Include)
		}
		if !hasWriter {
			t.Errorf("runtime=cli 会产出文件，需要插件 %s 的 include 给 write*/edit*（当前 include=%v）", pluginName, face.Include)
		}
	case "external":
		if len(fm.Requires) == 0 {
			t.Errorf("runtime=external 必须声明 requires（外部 CLI/MCP 名）")
		}
		if !hasBash && !hasMCP {
			t.Errorf("runtime=external 需要 bash（或插件声明 mcp_servers）；插件 %s 的 include=%v", pluginName, face.Include)
		}
	case "prompt":
		for _, ref := range referencedResources(body) {
			if executableRef.MatchString(ref) {
				t.Errorf("runtime=prompt 的技能不得引用可执行资源 %q：要么补 CLI 声明为 cli，要么删掉执行承诺", ref)
			}
		}
	case "native":
		// native 只靠宿主工具；引用到的技能资源仍必须存在（由下方统一检查）。
	default:
		t.Errorf("未知 runtime=%q：必须是 native|cli|external|prompt", fm.Runtime)
	}

	for _, ref := range referencedResources(body) {
		if !executableRef.MatchString(ref) && !strings.HasSuffix(ref, ".md") {
			continue
		}
		if resolveSkillResource(repoRoot, pluginDir, skillDir, ref) {
			continue
		}
		t.Errorf("正文引用的资源不存在：%s（解析顺序 skill 目录 → 插件目录 → 仓库根）", ref)
	}
}

// referencedResources 只抽取「技能资源目录词表」下的路径，避免把目标项目示例
// （src/index.ts、__main__.py）当成技能资源。
func referencedResources(body string) []string {
	seen := map[string]struct{}{}
	var out []string
	for _, match := range codeSpan.FindAllStringSubmatch(body, -1) {
		for _, token := range strings.Fields(match[1]) {
			token = strings.Trim(token, "\"'(),;:")
			if !skillResourceRef.MatchString(token) {
				continue
			}
			if _, ok := seen[token]; ok {
				continue
			}
			seen[token] = struct{}{}
			out = append(out, token)
		}
	}
	sort.Strings(out)
	return out
}

// resolveSkillResource 按 skill → plugin → repo 三层解析，并接受上游常见的
// `skills/<name>/scripts/x.py` 写法（截到资源目录前缀再解析）。
func resolveSkillResource(repoRoot, pluginDir, skillDir, ref string) bool {
	candidates := []string{cleanRef(ref)}
	if idx := resourcePrefixIndex(ref); idx > 0 {
		candidates = append(candidates, ref[idx:])
	}
	for _, candidate := range candidates {
		for _, base := range []string{skillDir, pluginDir, repoRoot} {
			path := filepath.Join(base, filepath.FromSlash(candidate))
			if info, err := os.Stat(path); err == nil && !info.IsDir() {
				return true
			}
		}
	}
	return false
}

func resourcePrefixIndex(ref string) int {
	for _, dir := range []string{"scripts/", "helpers/", "references/", "agents/", "lib/", "eval-viewer/", "templates/", "assets/"} {
		if idx := strings.Index(ref, "/"+dir); idx >= 0 {
			return idx + 1
		}
	}
	return -1
}

func cleanRef(ref string) string {
	ref = strings.TrimSpace(ref)
	ref = strings.TrimPrefix(ref, "./")
	ref = strings.ReplaceAll(ref, "\\", "/")
	return ref
}

func containsTool(list []string, want string) bool {
	for _, item := range list {
		if strings.TrimSpace(item) == want {
			return true
		}
	}
	return false
}

func containsPrefix(list []string, prefix string) bool {
	for _, item := range list {
		if strings.HasPrefix(strings.TrimSpace(item), prefix) {
			return true
		}
	}
	return false
}

func frontMatterBytes(raw []byte) []byte {
	text := strings.TrimPrefix(string(raw), "\ufeff")
	if !strings.HasPrefix(text, "---\n") {
		return nil
	}
	rest := text[len("---\n"):]
	end := strings.Index(rest, "\n---\n")
	if end < 0 {
		return nil
	}
	return []byte(rest[:end])
}
