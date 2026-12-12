package teamwork

// tool_shapes.go 是 leader 编排工具的**形状面**（P21-21「域方法随类型走」：从
// `backend/engine/assemble/runtime_teamwork_schema.go` 整份搬进本域；plan §2.7 把
// `runtime_teamwork*.go` 列为 `backend/multiagent/teamwork/` 的目标）。
//
// 描述与参数面向**提示词**：leader 的 skill（plugins/default/teamwork）按这里的形状调用，
// 因此 schema 既是准入面也是文档面。装配层只留一句注册（名字 + 描述 + schema + handler）。
//
// 门禁咬合：`test/tool_face_prompt_consistency_test.go` 从**注册面**扫工具名并与 leader 的 SKILL
// 对账——工具名常量因此声明在这里（注册点跨包引用它），扫描器按声明包名解析。

const (
	// Goal 计划面唯一规范工具名（旧 subagent_* 执行面与 team_* 别名已删除）。
	GoalPlanToolName      = "goal_plan"
	GoalWorkToolName      = "goal_work"
	GoalItemToolName      = "goal_item"
	GoalMilestoneToolName = "goal_milestone"
	GoalJoinToolName      = "goal_join"
	GoalCloseToolName     = "goal_close"
)

func TeamPlanDescription() string {
	return "Define or replace the team's hard orchestration plan (milestones, members and the work inside them). " +
		"Milestones are barriers and milestones[].depends_on is the order fact between them: a milestone may only be " +
		"arranged after every milestone it depends on is done, so you lay out one milestone at a time. Inside one " +
		"milestone the Work Items run in parallel following their own depends_on DAG (one Work Item = one teammate = " +
		"one Session + one git worktree). There are no stages: the stage-era shape is retired, and every order fact " +
		"lives in milestones[].depends_on plus work_items[].depends_on. " +
		"One role per teammate; built-in roles (main/user) are refused; the member ceiling is enforced. " +
		"ASSEMBLE EVERY MEMBER EXPLICITLY: give each member its own plugins[] instead of leaving it empty. " +
		"Empty plugins means inherit-host — the teammate is narrowed by whatever plugin the host happens to have " +
		"active AND gets no skill catalog injected into its system prompt, so it starts from the bare role frame " +
		"with no domain knowledge. Declaring plugins is what actually assembles that teammate's capability face and " +
		"its system prompt: the tool face becomes the intersection of its permission face and that plugin set, and " +
		"the set's skills (name + description) are appended to its system prompt every round. A teammate has no " +
		"free-form system prompt field: writing the discipline into a plugin's prompt / a skill description and " +
		"naming that plugin here IS how you assemble the teammate's standing instructions — declare it, don't " +
		"describe it in the dispatch text. Keep the set minimal (ceiling limits.plugins.per_teammate, default 3); " +
		"unknown names, duplicates and over-ceiling sets are refused explicitly (never silently trimmed). " +
		"A member may carry per-member execution params: max_turns caps that teammate's own role rounds " +
		"(omitted = the assembly default, 12). It rides the whole dispatch chain (member entry -> " +
		"WorkerRequest.MaxTurns -> role round session config); it is per-teammate, so tightening one does " +
		"not touch the others. " +
		"Anchors: docs/arch/teamwork-leader-worker-architecture.md §4.6."
}

func TeamPlanSchema() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"team_id": map[string]interface{}{"type": "string", "description": "团队标识（同一团队的计划整份替换）"},
			"version": map[string]interface{}{"type": "integer", "minimum": 1, "description": "计划版本（缺省 1）"},
			"members": map[string]interface{}{
				"type":        "array",
				"description": "在编 teammate（一角色一 teammate，禁止重复）",
				"items": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"role":            map[string]interface{}{"type": "string"},
						"role_session_id": map[string]interface{}{"type": "string", "description": "缺省由 (team_id, role) 派生"},
						"worktree":        map[string]interface{}{"type": "string", "description": "git worktree 指派名（缺省回退共享主工作区）"},
						"plugins": map[string]interface{}{
							"type": "array", "items": map[string]interface{}{"type": "string"},
							"description": "这个 teammate 的能力装配（**默认就写，别留空**）。写了的集合**替换**宿主那一份：工具面 = 权限面 ∩ 该插件集，且该集合的技能目录（name+description）每轮追加进它的 system prompt。**留空/缺失 = 继承宿主**：工具面按宿主当时激活的那个插件收窄，且**技能目录不注入**——teammate 只剩默认角色框架，领域纪律与做法一律不知道。teammate 没有自由文本 system prompt 字段，所以「让它按某套规矩干」的落点就是：把纪律写进插件提示词 / 技能描述，然后在这里点名该插件。上限 limits.plugins.per_teammate（缺省 3）；未知名 / 重复 / 超限一律**显式拒绝**（不静默忽略、不截断、不去重）。只收窄**权限面**、不相对宿主装配收窄：声明一个 include/exclude 皆空的插件 = 拿到全工具面。对已开着的角色会话自下一轮生效",
						},
						"max_turns": map[string]interface{}{
							"type": "integer", "minimum": 1,
							"description": "这个 teammate 自己的角色回合上限（可选）。缺省 = 装配层默认（12）。它是「一个工作单元自己的执行参数」在 teammate 层的落点：随载荷走完整条透传链，派发时带了、执行时不许丢；给紧了不会影响别的成员。",
						},
						"tools_policy": map[string]interface{}{"type": "string", "description": "权责档 readonly|readwrite（缺省继承宿主默认）"},
						"permission_groups": map[string]interface{}{
							"type": "object", "description": "路由组 → 位（逐格分配，优先于档位）",
							"additionalProperties": map[string]interface{}{"type": "integer"},
						},
					},
					"required": []string{"role"},
				},
			},
			"milestones": map[string]interface{}{
				"type":        "array",
				"description": "里程碑：屏障（depends_on 是里程碑之间的顺序唯一事实）；里程碑内的工作项按各自 depends_on 并行",
				"items": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"id":   map[string]interface{}{"type": "string", "description": "里程碑 id（计划内唯一）"},
						"name": map[string]interface{}{"type": "string", "description": "里程碑名称"},
						"depends_on": map[string]interface{}{
							"type": "array", "items": map[string]interface{}{"type": "string"},
							"description": "前置里程碑 id（屏障：未 done 的里程碑不进入可排活）",
						},
						"required": map[string]interface{}{
							"type": "array", "items": map[string]interface{}{"type": "string"},
							"description": "这个里程碑需要哪些在编角色（只做校验，不参与顺序判定）",
						},
					},
					"required": []string{"id"},
				},
			},
		},
		"required": []string{"team_id", "members", "milestones"},
	}
}

func TeamWorkDescription() string {
	return "Arrange the work INSIDE one milestone: append work items (name / role / description / goal / depends_on). " +
		"Milestones are barriers — a milestone may only be arranged after every milestone it depends on is done, " +
		"so you plan one milestone at a time instead of laying out the whole run up front. depends_on is a within-milestone " +
		"DAG (the V-model edge exec -> test_case lives here). One work item = one teammate = one Session + one git worktree."
}

func TeamWorkSchema() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"milestone": map[string]interface{}{"type": "string", "description": "里程碑 id（须已在 goal_plan 的 milestones 里）"},
			"items": map[string]interface{}{
				"type":        "array",
				"description": "工作项：名称 / 描述 / 达成目标 / 执行 teammate / 里程碑内依赖",
				"items": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"id":          map[string]interface{}{"type": "string", "description": "工作项 id（整份计划唯一；依赖与验收都以它为准）"},
						"role":        map[string]interface{}{"type": "string", "description": "执行它的 teammate（须在编）"},
						"name":        map[string]interface{}{"type": "string", "description": "工作名称"},
						"description": map[string]interface{}{"type": "string", "description": "工作描述"},
						"goal":        map[string]interface{}{"type": "string", "description": "达成目标（验收判据的正文）"},
						"depends_on":  map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "string"}, "description": "同里程碑内的前置工作项 id"},
					},
					"required": []string{"id", "role", "name"},
				},
			},
		},
		"required": []string{"milestone", "items"},
	}
}

func TeamItemDescription() string {
	return "Adjust one work item that has NOT started yet (role / name / description / goal / depends_on). " +
		"Started work (running / review) and finished work (done / failed) are settled facts — adjust them by writing a new " +
		"item instead, never by rewriting history."
}

func TeamItemSchema() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"id":          map[string]interface{}{"type": "string", "description": "工作项 id"},
			"role":        map[string]interface{}{"type": "string", "description": "改派给谁（留空 = 不动）"},
			"name":        map[string]interface{}{"type": "string"},
			"description": map[string]interface{}{"type": "string"},
			"goal":        map[string]interface{}{"type": "string"},
			"depends_on":  map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "string"}},
		},
		"required": []string{"id"},
	}
}

func TeamJoinDescription() string {
	return "Bounded join: wait up to budget_ms for the given handles, then return their read-only records. " +
		"Use it only at a real dependency point; it observes but never consumes output."
}

func TeamJoinSchema() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"handles":   map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "string"}},
			"budget_ms": map[string]interface{}{"type": "integer", "minimum": 0, "description": "等待上限（毫秒；缺省/0 = 5000）"},
		},
		"required": []string{"handles"},
	}
}

func TeamMilestoneDescription() string {
	return "Declare a milestone and write its content. The predicate is a dependency edge, not wall time: every stage in " +
		"`after` must have dispatched at least one teammate."
}

func TeamMilestoneSchema() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"id":      map[string]interface{}{"type": "string"},
			"content": map[string]interface{}{"type": "string", "description": "里程碑内容（由 leader 撰写）"},
		},
		"required": []string{"id", "content"},
	}
}

func TeamCloseDescription() string {
	return "Close the whole plan (goal_close): every enrolled member runs the same four close steps (reclaim its jobs → " +
		"release its worktree(s) → clear its session contents → keep it on the roster) — this is the ONE place that reclaims " +
		"jobs, so job output stays on the table until here — then the team board is sealed (closed/team.close), " +
		"the plan is marked closed and a close audit line is written. Idempotent: a second call returns already_closed=true " +
		"and neither re-seals nor re-audits. Takes no arguments: closure is a team-level act — it is the ONLY way a round ends " +
		"(the old per-member exit tool has been removed). " +
		"Refused while any work item is unsettled (running / awaiting review / failed): closing is the one place that tears down every " +
		"per-item worktree, so settle the account first — finish review an item awaiting review, wait for a running item's " +
		"receipt (or kill the job), and resolve a failed item's worktree by hand (conflicts, rebase, merge) before accepting it."
}

func TeamCloseSchema() map[string]interface{} {
	return map[string]interface{}{
		"type":       "object",
		"properties": map[string]interface{}{},
	}
}

func TeamContextDescription() string {
	return "Read each member's work context (roster entry + its job row + optional body) — a READ-ONLY surface: it " +
		"never dispatches, reclaims or consumes. Body is read with a NON-consuming read (jobs.Manager.Peek): the cursor " +
		"does not advance and a terminal job is not retired, so 'take a look at a member' never turns unread content into " +
		"read. Body is off by default and bounded per member (default 4KB, hard cap 32KB)."
}

func TeamContextSchema() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"roles": map[string]interface{}{
				"type": "array", "items": map[string]interface{}{"type": "string"},
				"description": "只看这些角色（缺省 = 全部在编成员）",
			},
			"include_body": map[string]interface{}{
				"type":        "boolean",
				"description": "是否取作业正文（缺省 false；取法是非消费读，不推进游标）",
			},
			"max_bytes": map[string]interface{}{
				"type": "integer", "minimum": 1, "maximum": 32768,
				"description": "逐成员正文预算（字节；缺省 4096，上限 32768）",
			},
		},
	}
}
