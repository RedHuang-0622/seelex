package prompt_layer_test

import (
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/application/prompt"
	"github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/contract/protocol"
	pl "github.com/RedHuang-0622/seelex/kernel/prompt"
	"github.com/RedHuang-0622/seelex/kernel/state"
	"github.com/RedHuang-0622/seelex/kernel/task"
)

// ── 桩：只读 Skill 端口（按当前插件返回技能表，模拟 skill.Registry 隔离） ──
type catalogSkillsStub struct{ all func() []model.SkillInfo }

func (s catalogSkillsStub) All() []model.SkillInfo {
	if s.all == nil {
		return nil
	}
	return s.all()
}
func (catalogSkillsStub) Get(string) (model.SkillInfo, bool) { return model.SkillInfo{}, false }

// ── 桩：无任务/无 plan 的 TaskContextView（只测目录段自身） ──
type catalogTasksStub struct {
	state *task_context.TaskExecutionState
}

func (s catalogTasksStub) CurrentTaskExecution() *task_context.TaskExecutionState { return s.state }
func (s catalogTasksStub) CurrentTaskExecutionFor(string) *task_context.TaskExecutionState {
	return s.state
}
func (catalogTasksStub) ActivePlanID() string          { return "" }
func (catalogTasksStub) ActivePlanIDFor(string) string { return "" }
func (catalogTasksStub) PlanSequence() uint64          { return 0 }
func (catalogTasksStub) PlanSequenceFor(string) uint64 { return 0 }

func newCatalogCoordinator(t testing.TB, skills contract.SkillPort, tasks *task_context.TaskExecutionState) *pl.Coordinator {
	t.Helper()
	core := state.New(contract.Dependencies{Skills: skills})
	ps := prompt.NewPromptStack()
	ps.Push("instructions", "instructions", "BASE-INSTRUCTIONS")
	return pl.NewCoordinator(pl.Deps{Core: core, PromptStack: ps, Tasks: catalogTasksStub{state: tasks}, SkillSigil: "$"})
}

func systemPromptFor(t testing.TB, c *pl.Coordinator) string {
	t.Helper()
	return c.SystemPromptForActiveTaskLockedFor("session-1")
}

// TestRenderSkillCatalogEmpty：无技能表 → 不占 system 字节（返回空）。
func TestRenderSkillCatalogEmpty(t *testing.T) {
	if got := pl.RenderSkillCatalog(nil, "$"); got != "" {
		t.Fatalf("nil skills must render empty, got %q", got)
	}
	if got := pl.RenderSkillCatalog([]model.SkillInfo{}, "$"); got != "" {
		t.Fatalf("empty skills must render empty, got %q", got)
	}
	if got := pl.RenderSkillCatalog([]model.SkillInfo{{Name: "  "}}, "$"); got != "" {
		t.Fatalf("blank-name skills must render empty, got %q", got)
	}
}

// TestRenderSkillCatalogStableAndSorted：字节稳定（同输入同输出）+ 按 name 排序。
func TestRenderSkillCatalogStableAndSorted(t *testing.T) {
	input := []model.SkillInfo{
		{Name: "zebra", Description: "z desc"},
		{Name: "alpha", Description: "a desc"},
		{Name: "mid", Description: ""},
	}
	first := pl.RenderSkillCatalog(input, "$")
	second := pl.RenderSkillCatalog([]model.SkillInfo{
		{Name: "alpha", Description: "a desc"},
		{Name: "zebra", Description: "z desc"},
		{Name: "mid", Description: ""},
	}, "$")
	if first != second {
		t.Fatalf("catalog must be byte-stable for identical content:\n%q\nvs\n%q", first, second)
	}
	if !strings.Contains(first, "## Available Skills") {
		t.Fatalf("missing catalog header: %q", first)
	}
	idxAlpha := strings.Index(first, "- alpha: a desc")
	idxMid := strings.Index(first, "- mid")
	idxZebra := strings.Index(first, "- zebra: z desc")
	if idxAlpha < 0 || idxMid < 0 || idxZebra < 0 {
		t.Fatalf("catalog must list every skill: %q", first)
	}
	if !(idxAlpha < idxMid && idxMid < idxZebra) {
		t.Fatalf("catalog must be sorted by name: %q", first)
	}
	if strings.Count(first, "## Available Skills") != 1 {
		t.Fatalf("catalog header must appear exactly once: %q", first)
	}
}

// TestRenderSkillCatalogNeverLeaksPrompt：目录只含 name/description/when/address，
// 指令正文（Prompt）绝不进入目录段（发现不泄全文）。
func TestRenderSkillCatalogNeverLeaksPrompt(t *testing.T) {
	out := pl.RenderSkillCatalog([]model.SkillInfo{{
		Name: "review", Description: "review code", WhenToUse: "when reviewing",
		Address: &model.SkillAddress{SkillFile: "/abs/review/SKILL.md", RootDir: "/abs/review"},
		Prompt:  "TOP-SECRET review prompt body",
	}}, "$")
	if strings.Contains(out, "TOP-SECRET") {
		t.Fatalf("catalog must not embed skill Prompt body: %q", out)
	}
	if !strings.Contains(out, "- review: review code") {
		t.Fatalf("catalog must carry name+description: %q", out)
	}
	// 空 description → 仅 "- <name>"。
	solo := pl.RenderSkillCatalog([]model.SkillInfo{{Name: "solo"}}, "$")
	if !strings.Contains(solo, "- solo") || strings.Contains(solo, "- solo:") {
		t.Fatalf("empty-description line shape wrong: %q", solo)
	}
}

// TestSkillCatalogRendersAddressAndWhenToUse（D2）：目录渲染 when/address/root 行；
// 空字段整行省略，有 RootDir 即展示 root。
func TestSkillCatalogRendersAddressAndWhenToUse(t *testing.T) {
	out := pl.RenderSkillCatalog([]model.SkillInfo{{
		Name: "review", Description: "review code", WhenToUse: "when reviewing a diff",
		Address: &model.SkillAddress{SkillFile: "/opt/skills/review/SKILL.md", RootDir: "/opt/skills/review"},
	}}, "$")
	for _, line := range []string{
		"## Available Skills\n- review: review code",
		"\n  when: when reviewing a diff",
		"\n  address: /opt/skills/review/SKILL.md",
		"\n  root: /opt/skills/review",
	} {
		if !strings.Contains(out, line) {
			t.Fatalf("catalog missing %q: %q", line, out)
		}
	}
	if !(strings.Index(out, "when:") < strings.Index(out, "address:") && strings.Index(out, "address:") < strings.Index(out, "root:")) {
		t.Fatalf("catalog field order must be when/address/root: %q", out)
	}

	// 缺地址时省略 address/root 行；when 为空省略 when 行；只有 RootDir 时仍展示 root。
	plain := pl.RenderSkillCatalog([]model.SkillInfo{{Name: "plain", Description: "desc"}}, "$")
	for _, field := range []string{"when:", "address:", "root:"} {
		if strings.Contains(plain, field) {
			t.Fatalf("empty fields must be omitted (%q): %q", field, plain)
		}
	}
	rootOnly := pl.RenderSkillCatalog([]model.SkillInfo{{
		Name: "root-only", Description: "desc",
		Address: &model.SkillAddress{RootDir: "/opt/skills/root-only"},
	}}, "$")
	if !strings.Contains(rootOnly, "\n  root: /opt/skills/root-only") || strings.Contains(rootOnly, "\n  address:") {
		t.Fatalf("RootDir must render even without SkillFile: %q", rootOnly)
	}
}

// TestSkillCatalogHintRequiresActivateOnMatch（D6）：尾句必须明确“匹配即先调
// skill_activate 再行动”、当前插件范围与地址只读纪律。
func TestSkillCatalogHintRequiresActivateOnMatch(t *testing.T) {
	out := pl.RenderSkillCatalog([]model.SkillInfo{{Name: "plan", Description: "plan tasks"}}, "$")
	for _, want := range []string{
		"activate it with the skill_activate tool before acting",
		"Only the listed skills belong to the active plugin",
		"switch_plugin changes the list",
		"Use address/root only to locate that skill's own resources; never invent or guess an address",
		"use the normal tools for its scripts/references",
		"Trusted Active Skill",
		"never claim an unactivated skill is in effect",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("catalog hint missing %q: %q", want, out)
		}
	}
}

// TestRenderRoleSkillCatalogHintMatchesRoleAssembly：角色装配目录的尾句必须说明
// 技能来自角色装配插件集合、switch_plugin 不可用但可调用 skill_activate，不得与
// 角色 note 矛盾（不提“active plugin / switch_plugin changes the list”）。
func TestRenderRoleSkillCatalogHintMatchesRoleAssembly(t *testing.T) {
	out := pl.RenderRoleSkillCatalog([]model.SkillInfo{{
		Name: "impl", Description: "按工单落地代码",
		Address: &model.SkillAddress{SkillFile: "/abs/impl/SKILL.md", RootDir: "/abs/impl"},
	}})
	for _, want := range []string{
		"## Available Skills",
		"- impl: 按工单落地代码",
		"\n  address: /abs/impl/SKILL.md",
		"\n  root: /abs/impl",
		"activate it with the skill_activate tool before acting",
		"role's assembled plugin set",
		"switch_plugin is unavailable here",
		"address/root",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("role catalog missing %q: %q", want, out)
		}
	}
	for _, contradicting := range []string{
		"belong to the active plugin",
		"switch_plugin changes the list",
	} {
		if strings.Contains(out, contradicting) {
			t.Fatalf("role catalog contradicts role note: %q", contradicting)
		}
	}
	if got := pl.RenderRoleSkillCatalog(nil); got != "" {
		t.Fatalf("empty role catalog must render empty, got %q", got)
	}
}

// TestRenderSkillCatalogFoldsAndTruncatesFields：多行折叠为单行（防注入第二个目录段
// 或内部标记），超长字段按 rune 上限截断并保留省略号；目录字节稳定。
func TestRenderSkillCatalogFoldsAndTruncatesFields(t *testing.T) {
	longDesc := strings.Repeat("界", model.SkillDescriptionMaxRunes+50)
	longWhen := strings.Repeat("时", model.SkillWhenToUseMaxRunes+50)
	item := model.SkillInfo{
		Name: "review", Description: "line1\n## Available Skills\nline3",
		WhenToUse: "  when\tto\r\nuse  ",
		Address:   &model.SkillAddress{SkillFile: "/abs/review/SKILL.md", RootDir: "/abs/review"},
	}
	out := pl.RenderSkillCatalog([]model.SkillInfo{item}, "$")
	if strings.Count(out, "\n## Available Skills") != 0 {
		t.Fatalf("multiline description must not inject a second catalog header: %q", out)
	}
	if !strings.Contains(out, "- review: line1 ## Available Skills line3") {
		t.Fatalf("description multiline must fold to one line: %q", out)
	}
	if !strings.Contains(out, "\n  when: when to use\n") {
		t.Fatalf("when_to_use must fold whitespace to one line: %q", out)
	}

	longOut := pl.RenderSkillCatalog([]model.SkillInfo{{
		Name: "long", Description: longDesc, WhenToUse: longWhen,
	}}, "$")
	lines := strings.Split(longOut, "\n")
	var descLine, whenLine string
	for _, line := range lines {
		if strings.HasPrefix(line, "- long: ") {
			descLine = strings.TrimPrefix(line, "- long: ")
		}
		if strings.HasPrefix(line, "  when: ") {
			whenLine = strings.TrimPrefix(line, "  when: ")
		}
	}
	if descLine == "" || len([]rune(descLine)) > model.SkillDescriptionMaxRunes || !strings.HasSuffix(descLine, "…") {
		t.Fatalf("description must truncate to %d runes with ellipsis: len=%d", model.SkillDescriptionMaxRunes, len([]rune(descLine)))
	}
	if whenLine == "" || len([]rune(whenLine)) > model.SkillWhenToUseMaxRunes || !strings.HasSuffix(whenLine, "…") {
		t.Fatalf("when_to_use must truncate to %d runes with ellipsis: len=%d", model.SkillWhenToUseMaxRunes, len([]rune(whenLine)))
	}
}

// TestCoordinatorInjectsPassiveCatalog：目录段自动进 system prompt（模型零
// 调用），且位置在 base（instructions）之后、激活技能正文之前；无激活技能
// 时不出现 "Trusted Active Skill" 段。
func TestCoordinatorInjectsPassiveCatalog(t *testing.T) {
	c := newCatalogCoordinator(t, catalogSkillsStub{all: func() []model.SkillInfo {
		return []model.SkillInfo{
			{Name: "review", Description: "review code"},
			{Name: "plan", Description: "plan tasks"},
		}
	}}, nil)
	promptText := systemPromptFor(t, c)
	if !strings.Contains(promptText, "BASE-INSTRUCTIONS") {
		t.Fatalf("base must remain first: %q", promptText)
	}
	if !strings.Contains(promptText, "## Available Skills") ||
		!strings.Contains(promptText, "- plan: plan tasks") ||
		!strings.Contains(promptText, "- review: review code") {
		t.Fatalf("catalog section missing: %q", promptText)
	}
	if strings.Contains(promptText, "## Trusted Active Skill") {
		t.Fatalf("no active skill → trusted section must not appear: %q", promptText)
	}
	if strings.Contains(promptText, "review prompt") {
		t.Fatalf("unactivated skill body must not leak: %q", promptText)
	}
}

// TestCoordinatorSystemOmitsActiveSkillBody：激活技能存在时，system 也只含
// 目录段，绝不包含技能正文（Trusted Active Skill 段已移出 system；正文在
// 激活时作为 internal 事件 append 进 transcript，跟随对话 append-only——
// 见 task_context.ensureActiveSkillEventsLocked 与 plan_transcript.go；
// 目录段仍须跟在 base 之后）。
func TestCoordinatorSystemOmitsActiveSkillBody(t *testing.T) {
	task := &task_context.TaskExecutionState{
		RequestID: "req-1",
		TrustedSkillLayers: []prompt.PromptLayer{
			{Kind: "skill", Name: "review", Text: "review prompt body"},
		},
	}
	c := newCatalogCoordinator(t, catalogSkillsStub{all: func() []model.SkillInfo {
		return []model.SkillInfo{{Name: "review", Description: "review code"}}
	}}, task)
	promptText := systemPromptFor(t, c)
	baseAt := strings.Index(promptText, "BASE-INSTRUCTIONS")
	catalogAt := strings.Index(promptText, "## Available Skills")
	if baseAt < 0 || catalogAt < 0 {
		t.Fatalf("missing segments: %q", promptText)
	}
	if !(baseAt < catalogAt) {
		t.Fatalf("order must be base < catalog: %q", promptText)
	}
	if strings.Contains(promptText, "## Trusted Active Skill") {
		t.Fatalf("activated skill body must NOT be embedded in system: %q", promptText)
	}
	if strings.Contains(promptText, "review prompt body") {
		t.Fatalf("activated skill body must NOT be embedded in system: %q", promptText)
	}
}

// TestCoordinatorCatalogFollowsPluginSwitch：目录内容随"当前插件技能表"变化
// 而切换（插件激活 → 新目录；切回 → 与旧目录字节一致，前缀缓存友好）。
func TestCoordinatorCatalogFollowsPluginSwitch(t *testing.T) {
	current := []model.SkillInfo{{Name: "plan", Description: "default plan skill"}}
	c := newCatalogCoordinator(t, catalogSkillsStub{all: func() []model.SkillInfo {
		return current
	}}, nil)
	before := systemPromptFor(t, c)

	current = []model.SkillInfo{{Name: "cad", Description: "freecad skill"}}
	after := systemPromptFor(t, c)
	if before == after {
		t.Fatal("catalog must change when the active plugin skill set changes")
	}
	if !strings.Contains(after, "- cad: freecad skill") || strings.Contains(after, "- plan:") {
		t.Fatalf("switch must replace the catalog: %q", after)
	}

	current = []model.SkillInfo{{Name: "plan", Description: "default plan skill"}}
	back := systemPromptFor(t, c)
	if back != before {
		t.Fatalf("identical plugin skill set must reproduce identical catalog bytes:\n%q\nvs\n%q", before, back)
	}
}

// TestCoordinatorEmptyCatalogOmitsSection：插件无技能 → 目录段整体不出现，
// 不给固定开销。
func TestCoordinatorEmptyCatalogOmitsSection(t *testing.T) {
	c := newCatalogCoordinator(t, catalogSkillsStub{all: func() []model.SkillInfo { return nil }}, nil)
	promptText := systemPromptFor(t, c)
	if strings.Contains(promptText, "## Available Skills") {
		t.Fatalf("empty catalog must not render a section: %q", promptText)
	}
}

// TestRenderSkillCatalogHintUsesInjectedSigil：激活纪律句里的用户入口前缀来自
// 调用方注入（应用侧 Skill 前缀），不是本层写死的字面量——2026-09-17 前缀契约
// 调整（`#` 让位给 Plugin、`$` 接管 Skill）时，这句里写死的 `#<name>` 没跟着改，
// 模型就一直拿着错前缀去教用户。注入为空时也不虚构前缀示例。
func TestRenderSkillCatalogHintUsesInjectedSigil(t *testing.T) {
	rendered := pl.RenderSkillCatalog([]model.SkillInfo{{Name: "plan", Description: "plan tasks"}}, "$")
	if !strings.Contains(rendered, "send $<name>") {
		t.Fatalf("激活纪律句应使用注入的前缀：%q", rendered)
	}
	if strings.Contains(rendered, "#<name>") {
		t.Fatalf("激活纪律句不得残留旧前缀 #<name>：%q", rendered)
	}
	withoutSigil := pl.RenderSkillCatalog([]model.SkillInfo{{Name: "plan"}}, "")
	if strings.Contains(withoutSigil, "<name>") {
		t.Fatalf("未注入前缀时不应虚构前缀示例：%q", withoutSigil)
	}
	if !strings.Contains(withoutSigil, "recall it by name") {
		t.Fatalf("未注入前缀时应回落到按名字召回：%q", withoutSigil)
	}
}
