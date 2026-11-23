package dto

import "testing"

// TestSandboxModeFor 钉住配置归一口径：空 = cwd_gate（迁移期默认、行为不变）；
// 未知取值 fail closed（拼写错误不许被当成"没配"）。
func TestSandboxModeFor(t *testing.T) {
	cases := []struct {
		in   string
		want SandboxMode
		ok   bool
	}{
		{"", SandboxCWDGate, true},
		{"  ", SandboxCWDGate, true},
		{"off", SandboxOff, true},
		{"cwd_gate", SandboxCWDGate, true},
		{"STRICT", SandboxStrict, true},
		{"bogus", "", false},
	}
	for _, tc := range cases {
		got, err := SandboxModeFor(tc.in)
		if tc.ok && (err != nil || got != tc.want) {
			t.Fatalf("SandboxModeFor(%q) = (%q, %v)，期望 (%q, nil)", tc.in, got, err, tc.want)
		}
		if !tc.ok && err == nil {
			t.Fatalf("SandboxModeFor(%q) 应该报错（未知档位不许静默）", tc.in)
		}
	}
}

// TestSandboxProviderFor 钉住 provider 词表与同样的 fail closed 口径。
func TestSandboxProviderFor(t *testing.T) {
	if got, err := SandboxProviderFor(""); err != nil || got != SandboxProviderAuto {
		t.Fatalf("空 provider 应归一为 auto，实际 (%q, %v)", got, err)
	}
	if _, err := SandboxProviderFor("nope"); err == nil {
		t.Fatal("未知 provider 应该报错")
	}
	for _, name := range []string{"native", "windows_restricted", "bwrap", "seatbelt"} {
		if _, err := SandboxProviderFor(name); err != nil {
			t.Fatalf("provider %q 应合法：%v", name, err)
		}
	}
}

// TestCapabilityErrorShape 钉住结构化能力错误：strict fail closed 的唯一出口
// 必须能说出 provider、要求的档位与缺失的能力清单。
func TestCapabilityErrorShape(t *testing.T) {
	err := &CapabilityError{Provider: "native", Required: "strict", Missing: []string{"filesystem", "network"}}
	if err.Error() == "" || err.Provider != "native" || len(err.Missing) != 2 {
		t.Fatalf("CapabilityError 形状不完整：%v", err)
	}
}

// TestExecutionSummaryStableFields 钉住执行摘要的最小字段集：provider/isolation/
// policy_hash 是"审批组合 = 执行组合"核对链的三根柱子，任何一列为空都让链断。
func TestExecutionSummaryStableFields(t *testing.T) {
	summary := ExecutionSummary{Provider: "native", Isolation: "cwd_gate", PolicyHash: "abc123"}
	if summary.Provider == "" || summary.Isolation == "" || summary.PolicyHash == "" {
		t.Fatal("ExecutionSummary 三根柱子不允许为空")
	}
}
