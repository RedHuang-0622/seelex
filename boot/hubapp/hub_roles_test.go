package hubapp

import (
	"strings"
	"testing"
)

// TestHubRoleResolverRewritesUnknownRoleToGeneralPurpose 覆盖 hub 侧派发期角色校验
// 的注入实现：存在的内置角色原样通过；未知角色与语法非法的角色都回退到通用子代理
// general-purpose，并带出点名角色的违规说明。
func TestHubRoleResolverRewritesUnknownRoleToGeneralPurpose(t *testing.T) {
	resolver := newHubRoleResolver(t.TempDir())

	if effective, fault := resolver.ResolveSubagentRole("backend-coding"); fault != "" || effective != "backend-coding" {
		t.Fatalf("存在的角色必须原样通过，得 effective=%q fault=%q", effective, fault)
	}
	effective, fault := resolver.ResolveSubagentRole("no-such-role")
	if effective != "general-purpose" || !strings.Contains(fault, "no-such-role") {
		t.Fatalf("未知角色必须回退 general-purpose 并点名，得 effective=%q fault=%q", effective, fault)
	}
	effective, fault = resolver.ResolveSubagentRole("../evil")
	if effective != "general-purpose" || !strings.Contains(fault, "语法非法") {
		t.Fatalf("语法非法的角色必须回退 general-purpose 并被语法检查拒绝，得 effective=%q fault=%q", effective, fault)
	}
}
