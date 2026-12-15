package errorpresentation

import (
	"errors"
	"strings"
	"testing"
)

func TestPresentToolErrorSurfacesActionableReason(t *testing.T) {
	cases := []struct {
		name     string
		toolName string
		err      error
		wantAny  []string
	}{
		{
			name:     "edit anchor not found",
			toolName: "edit_file",
			err:      errors.New(`edit_file: old_string not found in "pkg/cmd/repo/edit.go"`),
			wantAny:  []string{"anchor_not_found", "read_file"},
		},
		{
			name:     "read_file size limit",
			toolName: "read_file",
			err:      errors.New(`read_file: file "big.log" size (2097152 bytes) exceeds configured limit (1048576 bytes); use read_tool_result`),
			wantAny:  []string{"file_size_limit", "read_tool_result"},
		},
		{
			name:     "invalid args",
			toolName: "read_file",
			err:      errors.New(`read_file: start_line 99 exceeds file length 12`),
			wantAny:  []string{"invalid_arguments"},
		},
		{
			name:     "bash non-zero exit",
			toolName: "bash",
			err:      errors.New(`bash: exit status 1`),
			wantAny:  []string{"command_failed"},
		},
		{
			name:     "cross table job handle mismatch",
			toolName: "subagents_list",
			err:      errors.New(`subagents: handle "bt-2" does not belong to subagent table`),
			wantAny:  []string{"wrong_job_table", "job_output", "subagents_list"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := PresentToolError(tc.toolName, tc.err)
			for _, needle := range tc.wantAny {
				if !strings.Contains(got, needle) {
					t.Fatalf("PresentToolError(%q, %v) = %q, missing %q", tc.toolName, tc.err, got, needle)
				}
			}
		})
	}
}

// TestPresentToolErrorDistinguishesTimeoutBudgetAndPermissionReasons 覆盖真实预检
// 错误：串行预算拒绝、命令超时、以及权限拒绝原因码（sandbox_escape / outside_roots /
// always_ask / 未知原因）。普通 exit status 失败不得被误判成超时。
func TestPresentToolErrorDistinguishesTimeoutBudgetAndPermissionReasons(t *testing.T) {
	cases := []struct {
		name     string
		toolName string
		err      error
		wantAny  []string
		wantNone []string
	}{
		{
			name:     "serial budget rejected (zh)",
			toolName: "bash",
			err: errors.New(`bash: timeout 180s 超过串行预算 2 minutes；预期跑得更久的命令改用 bash_bg 派发` +
				`（后台受管：派发即返回受理回执，取回走 job_output(handle, consume=true)，终止走 job_kill(handle)）`),
			wantAny:  []string{"serial_budget_rejected", "bash_bg", "2 分钟", "更窄", "定向测试"},
			wantNone: []string{"command_timeout", "command_failed"},
		},
		{
			name:     "command timeout after duration",
			toolName: "bash",
			err:      errors.New(`bash: timeout after 1m55s`),
			wantAny:  []string{"command_timeout", "bash_bg"},
			wantNone: []string{"serial_budget_rejected", "command_failed"},
		},
		{
			name:     "command timed out",
			toolName: "bash",
			err:      errors.New(`bash: command timed out while waiting`),
			wantAny:  []string{"command_timeout"},
			wantNone: []string{"serial_budget_rejected"},
		},
		{
			name:     "deadline exceeded",
			toolName: "bash",
			err:      errors.New(`context deadline exceeded`),
			wantAny:  []string{"command_timeout"},
			wantNone: []string{"serial_budget_rejected"},
		},
		{
			name:     "plain exit status stays command_failed",
			toolName: "bash",
			err:      errors.New(`bash: exit status 1: --- FAIL: TestFoo`),
			wantAny:  []string{"command_failed"},
			wantNone: []string{"command_timeout", "serial_budget_rejected"},
		},
		{
			name:     "delegated sandbox escape keeps reason",
			toolName: "bash",
			err: errors.New(`permission denied (delegated execution): tool "bash" is outside the grant for subject "worker" ` +
				`(reason outside_grant); refused inside the sandbox boundary, no human approval requested: ` +
				`permission denied: cannot complete the invocation of tool "bash": sandbox_escape`),
			wantAny:  []string{"permission_denied[sandbox_escape]", "perl -e", "edit_file", "write_file"},
			wantNone: []string{"permission_denied[outside_roots]", "[access_denied]"},
		},
		{
			name:     "main plane sandbox escape keeps reason",
			toolName: "bash",
			err:      errors.New(`permission denied: cannot complete the invocation of tool "bash": sandbox_escape`),
			wantAny:  []string{"permission_denied[sandbox_escape]", "edit_file", "write_file"},
			wantNone: []string{"permission_denied[outside_roots]"},
		},
		{
			name:     "outside roots",
			toolName: "write_file",
			err: errors.New(`permission denied (delegated execution): tool "write_file" is outside the grant for subject "worker" ` +
				`(reason outside_grant); refused inside the sandbox boundary, no human approval requested: ` +
				`permission denied: cannot complete the invocation of tool "write_file": outside_roots`),
			wantAny:  []string{"permission_denied[outside_roots]", "路径越界"},
			wantNone: []string{"permission_denied[sandbox_escape]", "[access_denied]"},
		},
		{
			name:     "always ask",
			toolName: "memory_delete",
			err: errors.New(`permission denied (delegated execution): tool "memory_delete" is outside the grant for subject "worker" ` +
				`(reason outside_grant); refused inside the sandbox boundary, no human approval requested: ` +
				`permission denied: cannot complete the invocation of tool "memory_delete": always_ask`),
			wantAny:  []string{"permission_denied[always_ask]", "人工确认"},
			wantNone: []string{"permission_denied[sandbox_escape]", "[access_denied]"},
		},
		{
			name:     "unknown permission reason still carries code",
			toolName: "custom_tool",
			err:      errors.New(`permission denied: cannot complete the invocation of tool "custom_tool": custom_policy_reason`),
			wantAny:  []string{"access_denied", "custom_policy_reason"},
			wantNone: []string{"permission_denied[sandbox_escape]", "permission_denied[outside_roots]"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := PresentToolError(tc.toolName, tc.err)
			for _, needle := range tc.wantAny {
				if !strings.Contains(got, needle) {
					t.Fatalf("PresentToolError(%q, %v) = %q, missing %q", tc.toolName, tc.err, got, needle)
				}
			}
			for _, needle := range tc.wantNone {
				if strings.Contains(got, needle) {
					t.Fatalf("PresentToolError(%q, %v) = %q, unexpectedly contains %q", tc.toolName, tc.err, got, needle)
				}
			}
		})
	}
}
