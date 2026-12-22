package registry

// milestones.go —— session_spawn 的领域蜂群/里程碑就绪闸门（保留对旧盘 session_topology.json 的兼容读取）。
// 旧独立工具已彻底退役，统一由 domain_swarm（topology_tools.go）声明并自动投影到 Milestones 读面。

import (
	"context"
	"fmt"
	"strings"
)

// milestoneGate 在上级进程里查领域蜂群/里程碑就绪性；返回要写进指针行的分组 ID。
//
// 未就绪的拒绝文案必须点名未完成的依赖（plan §4.8 改动 2）。
// 供 child_sessions.go 的 session_spawn 在调 Spawn 端口之前判。
func (r *Router) milestoneGate(ctx context.Context, idOrTitle string) (string, error) {
	if r.deps.Milestones == nil {
		return "", fmt.Errorf("%s: 领域蜂群/里程碑端口未装配，无法校验 %q", sessionSpawnToolName, idOrTitle)
	}
	milestone, ready, err := r.deps.Milestones.Ready(ctx, idOrTitle)
	if err != nil {
		return "", fmt.Errorf("%s: 查询领域蜂群/里程碑 %q 失败: %w", sessionSpawnToolName, idOrTitle, err)
	}
	if !ready {
		deps := strings.Join(milestone.DependsOn, "、")
		if deps == "" {
			return "", fmt.Errorf("%s: 领域蜂群/里程碑未就绪：%q 尚未完成", sessionSpawnToolName, displayMilestone(milestone, idOrTitle))
		}
		return "", fmt.Errorf("%s: 领域蜂群/里程碑未就绪：%q 的前置依赖 [%s] 尚未完成", sessionSpawnToolName, displayMilestone(milestone, idOrTitle), deps)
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
