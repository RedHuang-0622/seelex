package team

// member_assembly_test.go —— P4「装配裁决只有一处」的判据。
//
// 要钉的规则（一句话）：**显式声明非空则用显式，否则用 Profile 兜底**；提示词例外，
// 永远归 Profile。这条规则以前散在两处（`ResolvePluginAssembly` 管 plugins，
// spawner 手写管其余三格），于是 fork 面与 team 面各算一次——同一个角色在两条路上
// 可能拿到两套工具面。这里用表驱动把每一格的优先级钉死。

import (
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

func TestResolveMemberAssemblyPriority(t *testing.T) {
	profile := dto.AgentProfile{
		ID:           "probe-role",
		SystemPrompt: "你是探查员",
		Plugins:      []string{"default", "probe-kit"},
		ToolsPolicy:  "readonly",
		ModelPolicy:  "fast",
	}
	cases := []struct {
		name     string
		declared dto.TeamMember
		want     dto.TeamMember
	}{
		{
			name:     "什么都没写 = 全按 Profile 兜底",
			declared: dto.TeamMember{},
			want: dto.TeamMember{
				RoleName: "probe-role", SystemPrompt: "你是探查员",
				Plugins: []string{"default", "probe-kit"}, ToolsPolicy: "readonly", ModelPolicy: "fast",
			},
		},
		{
			name:     "计划声明 plugins = 计划优先（Profile 的装配被替换，不合并）",
			declared: dto.TeamMember{Plugins: []string{"backend"}},
			want: dto.TeamMember{
				RoleName: "probe-role", SystemPrompt: "你是探查员",
				Plugins: []string{"backend"}, ToolsPolicy: "readonly", ModelPolicy: "fast",
			},
		},
		{
			name:     "计划声明 tools_policy = 计划优先",
			declared: dto.TeamMember{ToolsPolicy: "readwrite"},
			want: dto.TeamMember{
				RoleName: "probe-role", SystemPrompt: "你是探查员",
				Plugins: []string{"default", "probe-kit"}, ToolsPolicy: "readwrite", ModelPolicy: "fast",
			},
		},
		{
			name:     "提示词永远归 Profile（计划里的片段盖不掉人设）",
			declared: dto.TeamMember{SystemPrompt: "半句补充"},
			want: dto.TeamMember{
				RoleName: "probe-role", SystemPrompt: "你是探查员",
				Plugins: []string{"default", "probe-kit"}, ToolsPolicy: "readonly", ModelPolicy: "fast",
			},
		},
		{
			name:     "计划给了角色名就用计划的",
			declared: dto.TeamMember{RoleName: "leader"},
			want: dto.TeamMember{
				RoleName: "leader", SystemPrompt: "你是探查员",
				Plugins: []string{"default", "probe-kit"}, ToolsPolicy: "readonly", ModelPolicy: "fast",
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ResolveMemberAssembly(tc.declared, profile)
			if got.RoleName != tc.want.RoleName {
				t.Fatalf("RoleName = %q, want %q", got.RoleName, tc.want.RoleName)
			}
			if got.SystemPrompt != tc.want.SystemPrompt {
				t.Fatalf("SystemPrompt = %q, want %q", got.SystemPrompt, tc.want.SystemPrompt)
			}
			if got.ToolsPolicy != tc.want.ToolsPolicy || got.ModelPolicy != tc.want.ModelPolicy {
				t.Fatalf("策略 = %q/%q, want %q/%q",
					got.ToolsPolicy, got.ModelPolicy, tc.want.ToolsPolicy, tc.want.ModelPolicy)
			}
			if len(got.Plugins) != len(tc.want.Plugins) {
				t.Fatalf("Plugins = %v, want %v", got.Plugins, tc.want.Plugins)
			}
			for i := range got.Plugins {
				if got.Plugins[i] != tc.want.Plugins[i] {
					t.Fatalf("Plugins = %v, want %v", got.Plugins, tc.want.Plugins)
				}
			}
		})
	}
}

// TestResolveMemberAssemblyEmptyProfileKeepsDeclared：Profile 没装任何东西时，
// 裁决不得把计划里的声明清空（"没装配"不是"装配了空集"的反面）。
func TestResolveMemberAssemblyEmptyProfileKeepsDeclared(t *testing.T) {
	got := ResolveMemberAssembly(dto.TeamMember{
		RoleName: "leader", Plugins: []string{"backend"}, ToolsPolicy: "readwrite",
	}, dto.AgentProfile{ID: "general-purpose"})
	if got.RoleName != "leader" || got.ToolsPolicy != "readwrite" || len(got.Plugins) != 1 || got.Plugins[0] != "backend" {
		t.Fatalf("空 Profile 把声明清掉了：%+v", got)
	}
}
