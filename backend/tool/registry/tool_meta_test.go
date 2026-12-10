package registry

import (
	"github.com/RedHuang-0622/seelex/backend/limit/policy"
	"testing"

	frameworktools "github.com/RedHuang-0622/Seele/tools"
)

// DeclaredToolMeta 是打点 K-0 的**声明路径**：工具名 → 簇属，事实源是路由组表。
// 这组用例钉住三件事：
//   - 组名到簇属类别（Kind）的翻译口径（read/write/control/admin）；
//   - 未分封的名字**不猜**（返零值 ⇒ 判定退回名字路由，与 K-0 之前逐字一致）；
//   - 声明的 Groups 恰好是名字路由到的那个组（推导与路由不可能漂移）。
func TestDeclaredToolMetaFollowsRouteTable(t *testing.T) {
	cases := []struct {
		tool     string
		wantKind frameworktools.ToolKind
		want     string // 期望的组名；空 = 期望"未分封"
	}{
		{"read_file", frameworktools.ToolKindRead, policy.GroupRO},
		{"grep_search", frameworktools.ToolKindRead, policy.GroupRO},
		{"write_file", frameworktools.ToolKindWrite, policy.GroupRW},
		{"bash", frameworktools.ToolKindWrite, policy.GroupBash},
		{"compact_context", frameworktools.ToolKindWrite, policy.GroupRWSession},
		{"computer_click", frameworktools.ToolKindWrite, policy.GroupRWDesktop},
		{"task_complete", frameworktools.ToolKindControl, policy.GroupCTL},
		{"subagents_dispatch", frameworktools.ToolKindControl, policy.GroupCTL},
		{"switch_plugin", frameworktools.ToolKindAdmin, policy.GroupADM},
		{"mcp_custom_tool", "", ""}, // 动态第三方工具：不猜
	}
	for _, tc := range cases {
		meta := policy.DeclaredToolMeta(tc.tool)
		if tc.want == "" {
			if len(meta.Groups) != 0 || meta.Kind != "" {
				t.Errorf("%s 未分封应返零值簇属，得到 %+v", tc.tool, meta)
			}
			continue
		}
		if len(meta.Groups) != 1 || meta.Groups[0] != tc.want {
			t.Errorf("%s 声明簇 = %v, want [%s]", tc.tool, meta.Groups, tc.want)
		}
		if meta.Kind != tc.wantKind {
			t.Errorf("%s 声明类别 = %q, want %q", tc.tool, meta.Kind, tc.wantKind)
		}
		// 声明与名字路由必须同源：Groups[0] 就是 RoutePermissionGroup 的结果。
		group, routed := policy.RoutePermissionGroup(policy.DefaultPermissionGroupList(), tc.tool)
		if !routed || group.Name != meta.Groups[0] {
			t.Errorf("%s 声明簇 %v 与名字路由 %q(routed=%v) 不一致", tc.tool, meta.Groups, group.Name, routed)
		}
	}
}

// TestDeclaredToolMetaKeepsBitsZero 钉住"所需位只有一个事实源"：声明的 Bits 必须
// 留 0，让 checker 取组的 Mode。填一个数字进 Bits 就是第二个事实源——组 Mode 改了
// 而 Bits 没改，判定就与路由组表脱节，且没有任何报错面。
func TestDeclaredToolMetaKeepsBitsZero(t *testing.T) {
	for _, name := range []string{"read_file", "write_file", "bash", "switch_plugin", "task_complete"} {
		if meta := policy.DeclaredToolMeta(name); meta.Bits != 0 {
			t.Errorf("%s 的声明填了 Bits=%d：所需位必须由组 Mode 派生（单一事实源）", name, meta.Bits)
		}
	}
}

// TestSanitizeMetaDropsUnknownGroups 随位运算层在权限 v2 S3a 删除：它守的是旧
// checker 的"声明簇必须在本次配置里"这条读法（查不到组 ⇒ required 退化成 0 ⇒
// 静默放行）。判定 v2 不看 meta.Groups，只吃声明 + 两旋钮，sanitizeMeta 因此没有
// 作用对象（函数同批删除）。
