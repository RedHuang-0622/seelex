package dotsessiondapp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	storedot "github.com/RedHuang-0622/seelex/store/dot"
)

// sessiond_dot_roster.go —— DotRoster 公共职责名录的**工具面**（v30 M2 尾巴，
// 裁决 9；S06/S06 协商定界的数据源）。
//
// 全局只读名录：各 Dot 的 ID、展示名与多项目派工路由说明（职责边界）。刻意
// 不含私有记忆与任务进度（"知己直读、知人必问"铁律，§0.6）。通道纪律：名录
// 只经**工具结果**到达模型——零注入门禁只豁免工具结果，名录字节严禁进
// system prompt 或历史前缀（gate：TestDotSessionSystemPromptNeverContainsOwnershipDigests）。

// registerDotRosterTool 注册 dot_roster（可测核心：吃窄接口）。
func registerDotRosterTool(runtime dotToolRegister, dots *storedot.Store, dataRoot string) {
	if runtime == nil || dots == nil {
		return
	}
	runtime.RegisterTool(
		"dot_roster",
		"读取 Dot 公共职责名录：每位同事负责什么、管辖哪些项目边界。与其它 Dot 分工不清"+
			"或职责交界模糊时，先查名录再在群里 @ 对方商定边界，避免重复派工或漏项。"+
			"名录不含同事的私有记忆与任务进度——那些必须 @ 对方或 dot_summon 询问。",
		map[string]interface{}{"type": "object", "properties": map[string]interface{}{}},
		func(ctx context.Context, _ string) (string, error) {
			registry, err := dots.Read(dataRoot)
			if err != nil {
				return "", fmt.Errorf("dot_roster 读注册表失败: %w", err)
			}
			profiles := make([]dotRosterProfile, 0, len(registry.Dots))
			for _, item := range registry.Dots {
				profile := dotRosterProfile{
					DotID:          item.ID,
					Name:           item.Name,
					Plugin:         strings.TrimSpace(item.PluginName),
					RoutingSummary: strings.TrimSpace(item.RoutingSummary),
				}
				if len(item.ProjectMap) > 0 {
					profile.Projects = make([]dotRosterProject, 0, len(item.ProjectMap))
					for _, route := range item.ProjectMap {
						profile.Projects = append(profile.Projects, dotRosterProject{
							WorkspaceID:        strings.TrimSpace(route.WorkspaceID),
							ProjectName:        strings.TrimSpace(route.ProjectName),
							ResponsibilityNote: strings.TrimSpace(route.ResponsibilityNote),
						})
					}
				}
				profiles = append(profiles, profile)
			}
			encoded, err := json.Marshal(map[string]any{"profiles": profiles})
			if err != nil {
				return "", err
			}
			return string(encoded), nil
		})
}

// dotRosterProfile 是名录里一位同事的公开档案（刻意最小：无私有面）。
type dotRosterProfile struct {
	DotID          string             `json:"dot_id"`
	Name           string             `json:"name,omitempty"`
	Plugin         string             `json:"plugin,omitempty"`
	RoutingSummary string             `json:"routing_summary,omitempty"`
	Projects       []dotRosterProject `json:"projects,omitempty"`
}

// dotRosterProject 是名录中该 Dot 管辖的一个工作区边界条目。
type dotRosterProject struct {
	WorkspaceID        string `json:"workspace_id"`
	ProjectName        string `json:"project_name,omitempty"`
	ResponsibilityNote string `json:"responsibility_note,omitempty"`
}
