package server

import (
	"strings"
	"testing"
)

// TestResolveDispatchWorkerRoleUsesInjectedResolver 覆盖 dot.dispatch.create 的
// 派发期角色判据（纯函数层）：空角色原样透传、合法角色原样透传、未知角色回退
// 通用子代理并带出违规说明；未装配校验面时原样落账。
func TestResolveDispatchWorkerRoleUsesInjectedResolver(t *testing.T) {
	resolver := func(role string) (string, string) {
		if role == "backend-coding" {
			return role, ""
		}
		return "general-purpose", "role " + role + " missing"
	}
	cases := []struct {
		name      string
		role      string
		resolve   func(string) (string, string)
		wantRole  string
		wantFault string
	}{
		{name: "empty role untouched", role: "  ", resolve: resolver, wantRole: ""},
		{name: "known role passes", role: "backend-coding", resolve: resolver, wantRole: "backend-coding"},
		{
			name: "unknown role falls back", role: "no-such-role", resolve: resolver,
			wantRole: "general-purpose", wantFault: "no-such-role",
		},
		{name: "no resolver keeps request", role: "backend-coding", resolve: nil, wantRole: "backend-coding"},
		{
			name: "resolver without effective keeps request", role: "backend-coding",
			resolve:  func(string) (string, string) { return "", "" },
			wantRole: "backend-coding",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			role, fault := resolveDispatchWorkerRole(tc.role, tc.resolve)
			if role != tc.wantRole {
				t.Fatalf("role = %q, want %q", role, tc.wantRole)
			}
			if (tc.wantFault == "") != (fault == "") || (tc.wantFault != "" && !strings.Contains(fault, tc.wantFault)) {
				t.Fatalf("fault = %q, want contains %q", fault, tc.wantFault)
			}
		})
	}
}
