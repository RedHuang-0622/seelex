package registry

// permission_reason_preservation_test.go —— 权限拒绝原因码透传：
// Judge/Policy 的 Decision.Reason 经框架 Gate 落到 DenialError.Reason，
// 再经被委派面的 AccessRefusal 文案带到宿主呈现层（errorpresentation 按原因码分类）。

import (
	"context"
	"errors"
	"strings"
	"testing"

	frameworktools "github.com/RedHuang-0622/Seele/tools"
	toolspermission "github.com/RedHuang-0622/Seele/tools/permission"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

// fixedReasonPolicy 是测试用的最小 Policy：固定返回一个带原因码的判定。
type fixedReasonPolicy struct {
	outcome toolspermission.Action
	reason  string
}

func (p fixedReasonPolicy) Decide(context.Context, toolspermission.Call) toolspermission.Decision {
	return toolspermission.Decision{Outcome: p.outcome, Reason: p.reason}
}

// TestGateDenialErrorCarriesPolicyReason：Gate 把 Policy 的原因码带到 DenialError，
// 且不影响 errors.Is 语义与旧文案兼容。
func TestGateDenialErrorCarriesPolicyReason(t *testing.T) {
	t.Run("deny 携带原因码", func(t *testing.T) {
		gate := &toolspermission.Gate{
			Policy:            fixedReasonPolicy{outcome: toolspermission.ActionDeny, reason: "outside_roots"},
			DenyWithoutPrompt: true,
		}
		err := gate.Decide(context.Background(), "write_file", frameworktools.ToolMeta{}, `{}`)
		var denial *toolspermission.DenialError
		if !errors.As(err, &denial) {
			t.Fatalf("err = %T %v, want *DenialError", err, err)
		}
		if denial.Reason != "outside_roots" {
			t.Fatalf("DenialError.Reason = %q, want outside_roots", denial.Reason)
		}
		if !errors.Is(err, frameworktools.ErrPermissionDenied) {
			t.Fatalf("errors.Is(ErrPermissionDenied) = false for %v", err)
		}
		if !strings.Contains(err.Error(), ": outside_roots") {
			t.Fatalf("err.Error() = %q, want reason suffix", err.Error())
		}
	})

	t.Run("ask 无审批时携带原因码", func(t *testing.T) {
		gate := &toolspermission.Gate{
			Policy: fixedReasonPolicy{outcome: toolspermission.ActionAsk, reason: "always_ask"},
		}
		err := gate.Decide(context.Background(), "memory_delete", frameworktools.ToolMeta{}, `{}`)
		var denial *toolspermission.DenialError
		if !errors.As(err, &denial) || denial.Reason != "always_ask" {
			t.Fatalf("err = %T %v, want DenialError with always_ask", err, err)
		}
	})

	t.Run("ask 被拒绝时携带原因码", func(t *testing.T) {
		gate := &toolspermission.Gate{
			Policy: fixedReasonPolicy{outcome: toolspermission.ActionAsk, reason: "high_risk"},
			Approval: func(*toolspermission.ApprovalContext) (*toolspermission.ApprovalResponse, error) {
				return &toolspermission.ApprovalResponse{Choice: "deny"}, nil
			},
		}
		err := gate.Decide(context.Background(), "bash", frameworktools.ToolMeta{}, `{}`)
		var denial *toolspermission.DenialError
		if !errors.As(err, &denial) || denial.Reason != "high_risk" {
			t.Fatalf("err = %T %v, want DenialError with high_risk", err, err)
		}
	})

	t.Run("无原因码保持旧文案", func(t *testing.T) {
		gate := &toolspermission.Gate{
			Policy:            fixedReasonPolicy{outcome: toolspermission.ActionDeny},
			DenyWithoutPrompt: true,
		}
		err := gate.Decide(context.Background(), "write_doc", frameworktools.ToolMeta{}, `{}`)
		want := `permission denied: cannot complete the invocation of tool "write_doc"`
		if err == nil || err.Error() != want {
			t.Fatalf("err = %v, want %q", err, want)
		}
	})
}

// TestDelegatedRefusalKeepsJudgeReason：真实 registry → Judge 的拒绝原因码经
// AccessRefusal 文案保留，供呈现层识别 sandbox_escape / always_ask。
func TestDelegatedRefusalKeepsJudgeReason(t *testing.T) {
	root := t.TempDir()
	probe := newJudgeProbe(t, root, dto.PermissionTierFull, nil, "allow")
	ctx := delegatedProbeCtx("sess-reason")

	cases := []struct {
		name     string
		tool     string
		argsJSON string
		reason   string
	}{
		{
			name:     "sandbox escape",
			tool:     "bash",
			argsJSON: `{"command":"perl -e 'print 1'"}`,
			reason:   "sandbox_escape",
		},
		{
			name:     "always ask",
			tool:     "memory_delete",
			argsJSON: `{}`,
			reason:   "always_ask",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err, ran, approvals := probe.call(ctx, tc.tool, tc.argsJSON)
			if err == nil || ran != 0 || approvals != 0 {
				t.Fatalf("%s: err=%v ran=%d approvals=%d, want refusal without prompt", tc.tool, err, ran, approvals)
			}
			var refusal *AccessRefusal
			if !errors.As(err, &refusal) {
				t.Fatalf("%s: want *AccessRefusal, got %T %v", tc.tool, err, err)
			}
			var denial *toolspermission.DenialError
			if !errors.As(err, &denial) || denial.Reason != tc.reason {
				t.Fatalf("%s: cause DenialError = %+v, want reason %q", tc.tool, denial, tc.reason)
			}
			if !strings.Contains(err.Error(), tc.reason) {
				t.Fatalf("%s: refusal text %q missing reason %q", tc.tool, err.Error(), tc.reason)
			}
		})
	}
}
