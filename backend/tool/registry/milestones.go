package registry

// milestones.go —— `goal_milestone` 的注册与工具面（B6 遗留：里程碑搬家）。
//
// 领域归属：里程碑的落盘 owner 是 store/sessiontopology（`Topology.Milestones`），
// 本包只定义消费者端口 `Milestones` 与工具形状；实现由装配处注入。工具名保留，
// 语义收窄为「在上级会话自己的拓扑表里增改里程碑（标题、依赖、状态）」：
// 不再要求先有计划，也不再声明成员与工作项。
//
// 注册只有这一处：teamwork 那边不再注册同名工具（见 backend/multiagent/teamwork/README.md）。

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

const goalMilestoneToolName = "goal_milestone"

// RegisterMilestoneTools 注册 `goal_milestone`：仅当里程碑端口装配时注册。
// 角色差异由调用点（`Deps.RegisterChildSessionTools`）判定，本函数不读角色名。
func (r *Router) RegisterMilestoneTools() {
	if r == nil || r.deps.Milestones == nil {
		return
	}
	r.deps.RegisterTool(goalMilestoneToolName, goalMilestoneDescription(), goalMilestoneSchema(), r.scopedGoalMilestone)
}

func goalMilestoneDescription() string {
	return "Declare or update ONE milestone in this session's own topology table " +
		"(title, dependencies, status). No plan, milestone roster, or work item is needed — " +
		"call it whenever the milestone structure changes. Matching is by id first, then title; " +
		"an unknown title creates a new milestone whose id is derived from the title. " +
		"depends_on names other milestone ids and may point at milestones declared later; " +
		"session_spawn refuses a milestone whose dependencies are not complete. " +
		"status accepts any non-empty word (the settled vocabulary is not fixed yet)."
}

func goalMilestoneSchema() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"id":    map[string]interface{}{"type": "string", "description": "里程碑 ID；给 ID 或标题至少一个（更新时优先按 ID 匹配）"},
			"title": map[string]interface{}{"type": "string", "description": "里程碑标题；新建时若没有 ID 则由标题派生稳定 ID"},
			"depends_on": map[string]interface{}{
				"type":        "array",
				"items":       map[string]interface{}{"type": "string"},
				"description": "前置里程碑 ID；可指向尚未登记的里程碑（闸门在 session_spawn 前判定）",
			},
			"status": map[string]interface{}{"type": "string", "description": "里程碑状态（词表待定稿；非空字符串原样保存，空 = 更新时保持原值）"},
		},
	}
}

type goalMilestoneInput struct {
	ID        string   `json:"id"`
	Title     string   `json:"title"`
	DependsOn []string `json:"depends_on"`
	Status    string   `json:"status"`
}

// scopedGoalMilestone 把一次增改落到 Milestones 端口。参数校验只做「标题与 ID 不能都缺」，
// 匹配与落盘判据全在端口实现（唯一的一份）。
func (r *Router) scopedGoalMilestone(ctx context.Context, argsJSON string) (string, error) {
	var input goalMilestoneInput
	if trimmed := strings.TrimSpace(argsJSON); trimmed != "" {
		if err := json.Unmarshal([]byte(trimmed), &input); err != nil {
			return "", fmt.Errorf("%s: invalid args: %w", goalMilestoneToolName, err)
		}
	}
	id := strings.TrimSpace(input.ID)
	title := strings.TrimSpace(input.Title)
	if id == "" && title == "" {
		return "", fmt.Errorf("%s: title 或 id 至少给一个（不需要先有计划）", goalMilestoneToolName)
	}
	if r.deps.Milestones == nil {
		return "", fmt.Errorf("%s: 里程碑端口未装配", goalMilestoneToolName)
	}
	saved, err := r.deps.Milestones.Upsert(ctx, Milestone{
		ID:        id,
		Title:     title,
		DependsOn: input.DependsOn,
		Status:    strings.TrimSpace(input.Status),
	})
	if err != nil {
		return "", fmt.Errorf("%s: %w", goalMilestoneToolName, err)
	}
	encoded, err := json.Marshal(map[string]interface{}{
		"ok": true,
		"milestone": map[string]interface{}{
			"id":         saved.ID,
			"title":      saved.Title,
			"depends_on": saved.DependsOn,
			"status":     saved.Status,
		},
	})
	if err != nil {
		return "", fmt.Errorf("%s: 编码回执失败: %w", goalMilestoneToolName, err)
	}
	return string(encoded), nil
}

// milestoneGate 在上级进程里查里程碑就绪性；返回要写进指针行的里程碑 ID。
//
// 未就绪的拒绝文案必须点名未完成的依赖（plan §4.8 改动 2）。
// 供 child_sessions.go 的 session_spawn 在调 Spawn 端口之前判。
func (r *Router) milestoneGate(ctx context.Context, idOrTitle string) (string, error) {
	if r.deps.Milestones == nil {
		return "", fmt.Errorf("%s: 里程碑端口未装配，无法校验 %q", sessionSpawnToolName, idOrTitle)
	}
	milestone, ready, err := r.deps.Milestones.Ready(ctx, idOrTitle)
	if err != nil {
		return "", fmt.Errorf("%s: 查询里程碑 %q 失败: %w", sessionSpawnToolName, idOrTitle, err)
	}
	if !ready {
		deps := strings.Join(milestone.DependsOn, "、")
		if deps == "" {
			return "", fmt.Errorf("%s: 里程碑未就绪：%q 尚未完成", sessionSpawnToolName, displayMilestone(milestone, idOrTitle))
		}
		return "", fmt.Errorf("%s: 里程碑未就绪：依赖 %s 未完成", sessionSpawnToolName, deps)
	}
	if milestone.ID != "" {
		return milestone.ID, nil
	}
	return idOrTitle, nil
}

func displayMilestone(milestone Milestone, fallback string) string {
	if milestone.Title != "" {
		return milestone.Title
	}
	if milestone.ID != "" {
		return milestone.ID
	}
	return fallback
}
