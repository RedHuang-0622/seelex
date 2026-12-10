package assemble

import (
	"context"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/backend/engine/skill"
	seenode "github.com/RedHuang-0622/seelex/backend/tool/node"
	"github.com/RedHuang-0622/seelex/internal/model"
)

// ── 节点预算参数注入（A3，docs/2026-08-03-subagent-fork-architecture/plan.md §7.3）

// TestNodeBudgetPrefersNodeInput 验证节点级 budget 优先于 limits 默认值：
// input.budget.max_loops/max_output_tokens 覆盖，缺省字段回退。
func TestNodeBudgetPrefersNodeInput(t *testing.T) {
	runtime := newTestRuntime(t)
	defer runtime.Shutdown()

	// 缺省（无 budget）：回退 limits（默认 384）。
	if b := runtime.node.Budget(seenode.SeelexNodeInput{ID: "a", Input: "x"}); b.MaxLoops != 384 {
		t.Fatalf("default max_loops = %d, want 384", b.MaxLoops)
	}

	// 部分覆盖：只指定 max_loops，max_output_tokens 保持 limits。
	in := seenode.SeelexNodeInput{ID: "a", Input: "x", Budget: &seenode.NodeBudgetInput{MaxLoops: 8}}
	b := runtime.node.Budget(in)
	if b.MaxLoops != 8 {
		t.Fatalf("budget max_loops = %d, want 8", b.MaxLoops)
	}
	if b.MaxOutputTokens <= 0 {
		t.Fatalf("fallback max_output_tokens = %d, want > 0", b.MaxOutputTokens)
	}
}

// ── skill 能力接入（A2，plan.md §7.2）────────────────────────────────

// TestNodeSkillBlocksInjected 验证装配 skill 目录 actor 后，节点 PromptBlocks
// 含目录块（全部技能名称）与激活块（与节点目标匹配的完整指令）。
func TestNodeSkillBlocksInjected(t *testing.T) {
	runtime := newTestRuntime(t)
	defer runtime.Shutdown()

	registry := skill.NewRegistry()
	registry.Register(skill.Skill{Name: "code-impl", Description: "execute code changes per plan", Prompt: "## code-impl instructions\nmake the change"})
	registry.Register(skill.Skill{Name: "readme-skill", Description: "generate README docs", Prompt: "## readme instructions\nwrite the docs"})
	runtime.SetSkillRegistry(registry)

	// registry 已装配、输入 "audit" 无激活匹配 → 静态系统章程 + 动态任务块 + 目录块 = 3 块。
	noBlocks := runtime.node.PromptBlocks(seenode.SeelexNodeInput{ID: "a", Input: "audit"})
	if len(noBlocks) != 3 {
		t.Fatalf("blocks = %d, want 3 (node-charter-system + node-charter + skill catalog)", len(noBlocks))
	}

	// 装配后：目录块含全部技能名；激活块含匹配技能的完整指令。
	// （输入命中 code-impl 描述的 "code changes" 词。）
	blocks := runtime.node.PromptBlocks(seenode.SeelexNodeInput{ID: "a", Input: "execute code changes and verify"})
	var catalog, active bool
	for _, b := range blocks {
		switch b.Name {
		case "node-skill-catalog":
			catalog = true
			if len(b.Messages) != 1 || b.Messages[0].Content == nil {
				t.Fatalf("catalog block malformed: %+v", b)
			}
			for _, want := range []string{"code-impl", "readme-skill"} {
				if !strings.Contains(*b.Messages[0].Content, want) {
					t.Errorf("catalog missing skill %q", want)
				}
			}
		case "node-skill-active":
			active = true
			if b.Messages[0].Content == nil || !strings.Contains(*b.Messages[0].Content, "code-impl instructions") {
				t.Errorf("active block must carry matched skill instructions:\n%s", *b.Messages[0].Content)
			}
		}
	}
	if !catalog {
		t.Error("skill catalog block must be injected")
	}
	if !active {
		t.Error("matched skill active block must be injected (input mentions 'commit' → code-impl)")
	}
}

// ── 子代理章程（Claude Code 风格，plan.md §7.5 升级）─────────────────

// TestNodeCharterBlock 验证子代理章程结构化提示词：Role/Context/Task/
// Investigation/Constraints/Verification 六段齐全，含收尾协议与工作强度
// 预判（强度过大可再开子代理）。
func TestNodeCharterBlock(t *testing.T) {
	runtime := newTestRuntime(t)
	defer runtime.Shutdown()

	blocks := runtime.node.PromptBlocks(seenode.SeelexNodeInput{ID: "inspect", Input: "audit"})
	var sysCharter, userTask string
	for _, b := range blocks {
		if len(b.Messages) == 0 || b.Messages[0].Content == nil {
			continue
		}
		switch b.Name {
		case "node-charter-system":
			if b.Messages[0].Role != "system" {
				t.Fatalf("node-charter-system role = %q, want system", b.Messages[0].Role)
			}
			sysCharter = *b.Messages[0].Content
		case "node-charter":
			if b.Messages[0].Role != "user" {
				t.Fatalf("node-charter role = %q, want user", b.Messages[0].Role)
			}
			userTask = *b.Messages[0].Content
		}
	}
	if sysCharter == "" || userTask == "" {
		t.Fatalf("both node-charter-system and node-charter must be present (sys=%d user=%d)", len(sysCharter), len(userTask))
	}
	for _, want := range []string{
		"# Role", "# Context", "# Task", "# Investigation", "# Constraints", "# Verification",
		"git add -A && git commit", "git rebase", "禁止 merge",
		"单层派发边界", SubagentsDispatchToolName, // 单层边界 → 不得再派
		"不修改/新增任何测试文件",
	} {
		if !strings.Contains(sysCharter, want) {
			t.Errorf("system charter missing %q:\n%s", want, sysCharter)
		}
	}
	for _, want := range []string{"# Subagent Task", "seelex/inspect", "audit"} {
		if !strings.Contains(userTask, want) {
			t.Errorf("user task block missing %q:\n%s", want, userTask)
		}
	}
}

// ── 子代理可见工具面（A1，plan.md §7.1）─────────────────────────────

// TestSubAgentSeesFullToolSurface 验证子代理可见完整工具面（skill/MCP 等
// 普通工具可见），仅全局状态工具排除；Dispatch 侧复核一致。
func TestSubAgentSeesFullToolSurface(t *testing.T) {
	runtime := newTestRuntime(t)
	defer runtime.Shutdown()
	runtime.RegisterBuiltins()
	registerNamedTool(t, runtime, "mcp_demo_tool")

	subCtx := seenode.WithSceneScope(context.Background(), seenode.SceneScope{
		SceneID: "left", Role: model.RoleSubAgent, BranchID: "left",
	})
	visible := toolNames(runtime.VisibleTools(subCtx))
	if !containsName(visible, "mcp_demo_tool") {
		t.Errorf("subagent tools = %v, missing full-surface tool mcp_demo_tool", visible)
	}
	if containsName(visible, "plan_load") || containsName(visible, "task_complete") {
		t.Errorf("subagent tools = %v, must exclude global-state tools", visible)
	}
}
