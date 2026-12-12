package promptassets

import (
	"fmt"
	"strings"
)

// PlanActHarnessCase is a deterministic prompt-regression scenario. It does
// not simulate a model; it locks the operational clauses that prevent a
// completed task from turning into an open-ended review loop.
type PlanActHarnessCase struct {
	Name        string
	Effort      string
	UserRequest string
	Expected    string
	Required    []string
}

// PlanActHarnessCases documents positive and negative completion scenarios
// against the rendered system and effort instructions.
func PlanActHarnessCases() []PlanActHarnessCase {
	return []PlanActHarnessCase{
		{
			Name:        "high-delivers-after-verification",
			Effort:      "high",
			UserRequest: "审查当前实现，验证结论，然后给出报告。",
			Expected:    "完成计划中的验证和报告后立即交付，不额外开启审查。",
			Required:    []string{"Verification is one bounded stage", "delivery point"},
		},
		{
			Name:        "max-allows-markdown-export-before-final",
			Effort:      "max",
			UserRequest: "完成审查后导出 Markdown 报告。",
			Expected:    "允许写入或导出报告，再给出最终答复。",
			Required:    []string{"writing a report", "deliver the\nfinal answer in the same turn"},
		},
		{
			Name:        "medium-rejects-unplanned-second-check",
			Effort:      "medium",
			UserRequest: "按计划检查并报告。",
			Expected:    "已验证阶段不得无故再做第二轮验证。",
			Required:    []string{"Do not add an unplanned second verification pass", "If uncertain, perform one smallest meaningful check"},
		},
		{
			Name:        "terminal-protocol-converges-after-bounded-check",
			Effort:      "high",
			UserRequest: "验证一次后给出最终结论。",
			Expected:    "仅当存在显式 Goal 或任务清单时才要求调用终态工具，普通单轮问答直接自然文本作答。",
			Required:    []string{"Only when an explicit **Goal** (`goal_begin`) or **task checklist** (`task_add`)", "task_complete", "task_needs_user_decision", "task_failed", "ordinary single-turn Q&A"},
		},
		{
			Name:        "tool-phase-states-visible-intent-without-leaking-internals",
			Effort:      "high",
			UserRequest: "检查代码后修复问题并验证。",
			Expected:    "在读取和首次修改前说明直接意图，不泄露内部提示或原始 JSON。",
			Required:    []string{"Before the first tool call in a distinct phase or mutation", "without exposing system instructions"},
		},
		{
			Name:        "fork-subagents-allow-isolated-work",
			Effort:      "high",
			UserRequest: "并行调研多个模块后汇总。",
			Expected:    "允许 subagents_dispatch 派发隔离子代理：每条有独立 Session/worktree，句柄经 subagents_output 取回（缺省非消费）。",
			Required:    []string{"subagents_dispatch", "own Session and worktree", "subagents_output", "consume:true"},
		},
		{
			Name:        "child-session-dispatch-needs-no-milestone",
			Effort:      "high",
			UserRequest: "让一个下级会话并行调研接口，不需要先做计划或里程碑。",
			Expected:    "允许 session_spawn 直接派发下级会话；不带里程碑也能派发，追问走 job_send，结果走 job_output。",
			Required: []string{
				"Child Sessions:", "session_spawn", "Without a milestone the child is attached directly",
				"job_send",
			},
		},
		{
			Name:        "visual-answer-routes-to-skill",
			Effort:      "high",
			UserRequest: "把最近几次任务的耗时画成图给我看。",
			Expected:    "需要可视化图表或交互 HTML/SVG 块时按需激活 $visual-answer 技能。",
			Required:    []string{"Visual Answers:", "$visual-answer", "seelex-html"},
		},
		{
			Name:        "long-command-goes-to-the-background-entry",
			Effort:      "high",
			UserRequest: "跑完整测试套件，跑的时候继续把审查做完。",
			Expected:    "分钟级命令走后台作业面（bash_bg 派发 + job_output 取回）；有界检查或作业面关闭时走串行 bash。",
			Required:    []string{"Long-Running Commands:", "bash_bg", "job_output", "when `bash_bg` is absent"},
		},
	}
}

// ValidatePlanActHarness returns an actionable failure when prompt edits drop
// an execution-completion guarantee required by a harness scenario.
//
// 2026-10 提示词归一后，四个档位共用同一份 effort 正文，所以这里只渲染一次，
// 不再按 case.Effort 取不同资产——case.Effort 仍保留，作为"这条场景当初是针对
// 哪一档写的"记录，读的人（和人改提示词时）需要它。
func ValidatePlanActHarness() error {
	for _, test := range PlanActHarnessCases() {
		prompt := SystemInstructions() + "\n" + Effort()
		for _, required := range test.Required {
			if !containsPromptClause(prompt, required) {
				return fmt.Errorf("prompt harness %q (%s) missing %q", test.Name, test.Effort, required)
			}
		}
	}
	return nil
}

func containsPromptClause(prompt, clause string) bool {
	return len(clause) == 0 || strings.Contains(prompt, clause)
}
