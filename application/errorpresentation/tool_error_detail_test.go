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
			toolName: "subagent_manage",
			err:      errors.New(`subagent_manage: handle "bt-2" does not belong to subagent table`),
			wantAny:  []string{"wrong_job_table", "bg_job_manage", "subagent_manage"},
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
