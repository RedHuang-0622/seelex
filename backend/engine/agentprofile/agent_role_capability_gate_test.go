package agentprofile

// 本文件是 Agent Role 能力面的**唯一判据实现**（AGENTS.md §8「单一实现」）。
//
// 它回答四个问题：
//  1. 每个内置角色的 tools_policy / workspace_mode 是否落在闭集里；
//  2. domain 是否能解析到真实插件（或登记过的别名）；
//  3. 角色声明的 requires 是否能被它装配的插件真正兑现；
//  4. 反向核对：插件 include 里的工具名必须是真实注册名，角色不得再声明运行时
//     不消费的 skills 字段。
//
// 设计：docs/arch/agent-role-capability-model.md。判定只发生在 CI；运行时加载器
// 只负责枚举 fail-closed 与 requires 解析，本文件不反向依赖 skill 运行时。
//
// 判据（与设计文档 §1.2 逐字对应）：
//
//	bash    ⇒ tools_policy != readonly 且 某插件 include 为空或含 bash
//	write   ⇒ tools_policy != readonly 且 某插件 include 为空或含 write*/edit*
//	net     ⇒ 失败（委派面 AllowNet 恒 false）
//	mcp:x   ⇒ 某插件 mcp_servers 声明 x
//	skill:x ⇒ x 在插件技能集合里
//	domain  ⇒ 是插件名，或在别名表 {baseline: default, hardware: mbd-studio}

import (
	"path"
	"sort"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/backend/engine/plugin"
	"github.com/RedHuang-0622/seelex/backend/limit/policy"
	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/internal/pluginstest"
)

// roleDomainAliases 是 domain 的历史别名：值本身没有同名插件，必须显式映射。
// 新增别名只能在这里登记——否则 domain 又变成"写了没人解析"的死字段。
var roleDomainAliases = map[string]string{
	"baseline": "default",
	"hardware": "mbd-studio",
}

// roleCapabilityCase 是一个角色的期望装配面。它刻意不复述 requires 的完整内容
// （那份事实在 agent.md 里），只钉住"这个岗位必须兑现哪些能力"的契约命题：
// 少了就红，多了不红（角色可以声明更多可兑现需求）。
type roleCapabilityCase struct {
	id        string
	policy    string
	workspace string
	domain    string // 解析后的插件名
	plugins   []string
	requires  []string // 必须出现的 requires（前缀/全等）
	forbid    []string // 禁止出现的 requires（前缀匹配）
	// forbidWords 扫描 description + 系统提示词：删掉的错误承诺不得残留。
	forbidWords []string
}

// roleCapabilityCases 覆盖全部内置角色。新增角色必须同时在这里登记，
// 否则 TestRoleCapabilityGate 的覆盖性检查会红。
var roleCapabilityCases = []roleCapabilityCase{
	{
		id: "art-direction", policy: "readonly", workspace: "ephemeral", domain: "design-studio",
		requires: []string{"skill:theme-factory"},
	},
	{
		id: "backend-coding", policy: "readwrite", workspace: "bound", domain: "software-engineering",
		requires: []string{"bash", "write"},
	},
	{
		// 只读评审升 readwrite 才能拿到 bash 跑构建/测试；提示词自我约束不写源文件。
		id: "code-reviewer", policy: "readwrite", workspace: "ephemeral", domain: "software-engineering",
		requires: []string{"bash", "skill:code-reviewer"},
	},
	{
		id: "de-ai-writing", policy: "readwrite", workspace: "ephemeral", domain: "academic-writing",
		requires: []string{"write", "skill:humanizer-zh"},
	},
	{
		// 设计文档 R5：design-studio 没有 figma MCP server，角色不得再承诺 MCP。
		id: "figma-operator", policy: "readwrite", workspace: "bound", domain: "design-studio",
		requires: []string{"bash", "write"},
		forbid:   []string{"mcp:figma"},
		forbidWords: []string{
			"MCP",
		},
	},
	{
		// R6：mbd-studio 的真实能力是 Modelica + FreeCAD，不含固件/PCB。
		id: "firmware-embedded", policy: "readwrite", workspace: "bound", domain: "mbd-studio",
		requires:    []string{"bash", "write", "mcp:model", "skill:modelica"},
		forbidWords: []string{"固件", "PCB", "寄存器"},
	},
	{
		// R7：前端品味审查必须带确定性检测器插件。
		id: "frontend-taste-review-coding", policy: "readwrite", workspace: "bound", domain: "software-engineering",
		plugins:  []string{"impeccable"},
		requires: []string{"bash", "write", "skill:impeccable"},
	},
	{
		id: "general-purpose", policy: "readwrite", workspace: "ephemeral", domain: "default",
		requires: []string{"bash", "write"},
	},
	{
		// R6：删掉 PCB/电路承诺，收敛到 FreeCAD 机械 CAD。
		id: "hardware-cad", policy: "readwrite", workspace: "bound", domain: "mbd-studio",
		requires:    []string{"bash", "write", "mcp:cad", "skill:cad-core"},
		forbidWords: []string{"PCB", "电路"},
	},
	{
		// R10：委派面不联网，检索承诺必须降级为离线核对。
		id: "literature-verification", policy: "readwrite", workspace: "ephemeral", domain: "academic-writing",
		requires:    []string{"bash", "write"},
		forbidWords: []string{"外部检索", "联网", "网络检索"},
	},
	{
		id: "main-agent", policy: "readwrite", workspace: "inherit", domain: "default",
		requires: []string{"bash", "write"},
	},
	{
		// 纯文本评审：只消费 FSRead，不需要执行能力，也没有可兑现的 skill 需求。
		id: "paper-review", policy: "readonly", workspace: "ephemeral", domain: "academic-writing",
	},
	{
		id: "paper-writing", policy: "readwrite", workspace: "bound", domain: "academic-writing",
		requires: []string{"bash", "write"},
	},
	{
		// R4：PDF 解析/批注需要执行面，readonly 只剩 FSRead。
		id: "pdf-review", policy: "readwrite", workspace: "ephemeral", domain: "academic-writing",
		requires: []string{"bash", "write"},
	},
	{
		id: "poster-design", policy: "readwrite", workspace: "bound", domain: "design-studio",
		requires: []string{"bash", "write", "skill:canvas-design"},
	},
	{
		id: "product-manager", policy: "readwrite", workspace: "ephemeral", domain: "product",
		requires: []string{"write", "skill:spec-driven-development"},
	},
	{
		id: "prompt-optimizer", policy: "readonly", workspace: "ephemeral", domain: "prompt-studio",
		requires: []string{"skill:prompt-engineer"},
	},
	{
		id: "teacher", policy: "readonly", workspace: "ephemeral", domain: "teaching",
		requires: []string{"skill:ai-socratic-tutor"},
	},
	{
		id: "test-case-building", policy: "readwrite", workspace: "bound", domain: "software-engineering",
		requires: []string{"bash", "write", "skill:test-master"},
	},
	{
		id: "ux-researcher", policy: "readonly", workspace: "ephemeral", domain: "product",
		requires: []string{"skill:ux-researcher"},
	},
	{
		id: "video-editing", policy: "readwrite", workspace: "bound", domain: "video-studio",
		requires: []string{"bash", "write", "skill:clip-skills"},
	},
	{
		id: "video-production", policy: "readwrite", workspace: "bound", domain: "video-studio",
		requires: []string{"bash", "write", "skill:video-use"},
	},
	{
		// R4：DOCX 解析/批注需要执行面。
		id: "word-review", policy: "readwrite", workspace: "ephemeral", domain: "academic-writing",
		requires: []string{"bash", "write"},
	},
}

// pluginFace 是一个角色装配面的并集（多插件 include/exclude/mcp/skills 合并）。
type pluginFace struct {
	includeAll bool
	include    []string
	mcp        map[string]struct{}
	skills     map[string]struct{}
}

func (f pluginFace) hasBash() bool {
	if f.includeAll {
		return true
	}
	for _, token := range f.include {
		if strings.TrimSpace(token) == "bash" {
			return true
		}
	}
	return false
}

func (f pluginFace) hasWriter() bool {
	if f.includeAll {
		return true
	}
	for _, token := range f.include {
		token = strings.TrimSpace(token)
		if strings.HasPrefix(token, "write") || strings.HasPrefix(token, "edit") {
			return true
		}
	}
	return false
}

func (f pluginFace) hasMCP(name string) bool {
	_, ok := f.mcp[name]
	return ok
}

func (f pluginFace) hasSkill(name string) bool {
	_, ok := f.skills[name]
	return ok
}

// TestRoleCapabilityGate 逐角色推演 requires 与插件面的交集。先于运行时派发
// 暴露"声明了却拿不到"的能力，避免模型读到岗位说明书后空跑。
func TestRoleCapabilityGate(t *testing.T) {
	pluginstest.SkipIfMissing(t)
	agentsDir := builtinAgentsDir(t)

	reg, err := NewRegistry(agentsDir, "", "")
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	loadedPlugins, err := plugin.NewLoader(pluginstest.Dir()).LoadAll()
	if err != nil {
		t.Fatalf("plugin LoadAll: %v", err)
	}
	faces := make(map[string]pluginFace, len(loadedPlugins))
	for _, p := range loadedPlugins {
		face := pluginFace{
			includeAll: len(p.Include) == 0,
			include:    append([]string(nil), p.Include...),
			mcp:        make(map[string]struct{}, len(p.MCPServers)),
			skills:     make(map[string]struct{}, len(p.Skills)),
		}
		for _, server := range p.MCPServers {
			face.mcp[server.Name] = struct{}{}
		}
		for _, s := range p.Skills {
			face.skills[s.Name] = struct{}{}
		}
		faces[p.Name] = face
	}
	declaredTools := make(map[string]struct{})
	for _, name := range policy.DeclaredToolNames() {
		declaredTools[name] = struct{}{}
	}

	profiles := make(map[string]bool, len(reg.List()))
	for _, p := range reg.List() {
		profiles[p.ID] = true
	}

	cases := make(map[string]bool, len(roleCapabilityCases))
	for _, tc := range roleCapabilityCases {
		tc := tc
		if cases[tc.id] {
			t.Fatalf("roleCapabilityCases 重复登记角色 %q", tc.id)
		}
		cases[tc.id] = true
		t.Run(tc.id, func(t *testing.T) {
			assertRoleCapability(t, reg, faces, tc)
		})
	}
	for id := range profiles {
		if !cases[id] {
			t.Errorf("角色 %q 没有能力门禁用例：新增角色必须登记到 roleCapabilityCases", id)
		}
	}
	for id := range cases {
		if !profiles[id] {
			t.Errorf("roleCapabilityCases 引用了不存在的内置角色 %q", id)
		}
	}

	t.Run("plugin_include_names_resolve", func(t *testing.T) {
		// R3 的反向核对：include 里的名字必须是真实注册名（bg_manage 历史上是
		// bg_job_manage 的笔误，写错后工具永久不可见）。
		names := make([]string, 0, len(loadedPlugins))
		for name := range faces {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			face := faces[name]
			if face.includeAll {
				continue
			}
			for _, token := range face.include {
				token = strings.TrimSpace(token)
				if token == "" {
					t.Errorf("plugin %q include 含空工具名", name)
					continue
				}
				if strings.ContainsAny(token, "*?[") {
					if !matchAnyTool(token, declaredTools) {
						t.Errorf("plugin %q include 的通配符 %q 匹配不到任何真实注册工具", name, token)
					}
					continue
				}
				if _, ok := declaredTools[token]; !ok {
					hint := ""
					if token == "bg_manage" {
						hint = "（历史笔误：真实注册名是 bg_job_manage）"
					}
					t.Errorf("plugin %q include 含未注册工具名 %q%s；真实名单见 backend/limit/policy/decls.go",
						name, token, hint)
				}
			}
		}
	})
}

func assertRoleCapability(t *testing.T, reg *Registry, faces map[string]pluginFace, tc roleCapabilityCase) {
	t.Helper()
	p, ok := reg.Get(tc.id)
	if !ok {
		t.Fatalf("内置角色 %q 不存在", tc.id)
	}

	// 枚举面：loader 已 fail-closed；这里再断言一次"落地的值就是契约值"。
	if !validEnum(p.ToolsPolicy, toolsPolicyValues) {
		t.Errorf("tools_policy=%q 不在闭集 %v 内", p.ToolsPolicy, toolsPolicyValues)
	}
	if !validEnum(p.WorkspaceMode, workspaceModeValues) {
		t.Errorf("workspace_mode=%q 不在闭集 %v 内", p.WorkspaceMode, workspaceModeValues)
	}
	if p.ToolsPolicy != tc.policy {
		t.Errorf("tools_policy=%q，期望 %q（执行能力需要非 readonly）", p.ToolsPolicy, tc.policy)
	}
	if p.WorkspaceMode != tc.workspace {
		t.Errorf("workspace_mode=%q，期望 %q", p.WorkspaceMode, tc.workspace)
	}

	// R9：skills 字段运行时从不消费（SkillCatalog 只按插件渲染），声明即制造假象。
	if len(p.Skills) > 0 {
		t.Errorf("内置角色不得声明 skills（运行时未消费，见设计文档 R9）：%v", p.Skills)
	}

	resolvedDomain, err := resolveRoleDomain(p.Domain, faces)
	if err != nil {
		t.Errorf("domain 解析失败：%v", err)
	} else if resolvedDomain != tc.domain {
		t.Errorf("domain %q 解析为 %q，期望 %q", p.Domain, resolvedDomain, tc.domain)
	}

	for _, want := range tc.plugins {
		if !containsString(p.Plugins, want) {
			t.Errorf("plugins=%v 缺少 %q", p.Plugins, want)
		}
	}

	face := pluginFace{mcp: map[string]struct{}{}, skills: map[string]struct{}{}}
	for _, name := range p.Plugins {
		pluginFace, ok := faces[name]
		if !ok {
			t.Errorf("plugins 引用了不存在的插件 %q（派发期会被拒绝）", name)
			continue
		}
		face.includeAll = face.includeAll || pluginFace.includeAll
		face.include = append(face.include, pluginFace.include...)
		for server := range pluginFace.mcp {
			face.mcp[server] = struct{}{}
		}
		for skill := range pluginFace.skills {
			face.skills[skill] = struct{}{}
		}
	}

	for _, need := range p.Requires {
		assertRequirementRedeemable(t, p, face, need)
	}
	for _, want := range tc.requires {
		if !containsString(p.Requires, want) {
			t.Errorf("requires=%v 缺少 %q（岗位必须声明它真正依赖的能力）", p.Requires, want)
		}
	}
	for _, forbidden := range tc.forbid {
		for _, need := range p.Requires {
			if need == forbidden || strings.HasPrefix(need, forbidden+":") {
				t.Errorf("requires 不得声明 %q（该能力当前无法兑现）", forbidden)
			}
		}
	}

	// 删除的错误承诺不得以文字形式残留（R5/R6/R10 的文案面）。
	text := p.Description + "\n" + p.SystemPrompt
	for _, word := range tc.forbidWords {
		if strings.Contains(text, word) {
			t.Errorf("角色文案仍承诺 %q（已删除的能力不得只在声明里删掉）：%s", word, p.Description)
		}
	}
}

// assertRequirementRedeemable 是设计文档 §1.2 判据的唯一实现。
func assertRequirementRedeemable(t *testing.T, p dto.AgentProfile, face pluginFace, need string) {
	t.Helper()
	kind, name := splitRequirement(need)
	switch kind {
	case "bash":
		if p.ToolsPolicy == "readonly" {
			t.Errorf("requires %q 与 tools_policy=readonly 冲突：readonly 只给 FSRead", need)
		}
		if !face.hasBash() {
			t.Errorf("requires %q 无法兑现：没有任何插件 include 为空或含 bash（include=%v）", need, face.include)
		}
	case "write":
		if p.ToolsPolicy == "readonly" {
			t.Errorf("requires %q 与 tools_policy=readonly 冲突：readonly 只给 FSRead", need)
		}
		if !face.hasWriter() {
			t.Errorf("requires %q 无法兑现：没有任何插件 include 为空或含 write*/edit*（include=%v）", need, face.include)
		}
	case "net":
		t.Errorf("requires %q 不可兑现：委派面 AllowNet 恒 false，请降级或登记例外", need)
	case "mcp":
		if name == "" {
			t.Errorf("requires %q 缺少 server 名", need)
			return
		}
		if !face.hasMCP(name) {
			t.Errorf("requires %q 无法兑现：装配的插件都没有声明 mcp server %q", need, name)
		}
	case "skill":
		if name == "" {
			t.Errorf("requires %q 缺少技能名", need)
			return
		}
		if !face.hasSkill(name) {
			t.Errorf("requires %q 无法兑现：装配插件的技能集合里没有 %q", need, name)
		}
	default:
		t.Errorf("未知 requires 词表项 %q（只允许 bash|write|mcp:<server>|skill:<name>）", need)
	}
}

// resolveRoleDomain 让 domain 落到真实插件：同名插件，或别名表里的映射目标。
func resolveRoleDomain(domain string, faces map[string]pluginFace) (string, error) {
	domain = strings.TrimSpace(domain)
	if domain == "" {
		return "", errDomainEmpty
	}
	if _, ok := faces[domain]; ok {
		return domain, nil
	}
	if target, ok := roleDomainAliases[domain]; ok {
		if _, exists := faces[target]; !exists {
			return "", &domainError{domain: domain, alias: target}
		}
		return target, nil
	}
	return "", &domainError{domain: domain}
}

func splitRequirement(need string) (string, string) {
	need = strings.TrimSpace(need)
	if idx := strings.Index(need, ":"); idx >= 0 {
		return strings.TrimSpace(need[:idx]), strings.TrimSpace(need[idx+1:])
	}
	return need, ""
}

func matchAnyTool(pattern string, declared map[string]struct{}) bool {
	for name := range declared {
		if matched, err := path.Match(pattern, name); err == nil && matched {
			return true
		}
	}
	return false
}

func containsString(list []string, want string) bool {
	for _, item := range list {
		if strings.TrimSpace(item) == want {
			return true
		}
	}
	return false
}

type domainError struct {
	domain string
	alias  string
}

func (e *domainError) Error() string {
	if e.alias != "" {
		return "domain " + e.domain + " 的别名目标插件 " + e.alias + " 不存在"
	}
	return "domain " + e.domain + " 既不是插件名，也不在别名表 {baseline: default, hardware: mbd-studio} 里"
}

var errDomainEmpty = &domainError{domain: ""}
