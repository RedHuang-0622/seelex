package registry

// permission_net_switch_test.go —— 「允许联网」会话级开关的判定语义验收面。
//
// 事实源：docs/2026-12-18-allow-net-switch/plan.md §1.3（语义表）/ §4.2（用例表）。
// 纪律：
//   - 判定**只经真实 registry**（NewRegistryState + Registry.Dispatch），不自己拼 Judge；
//   - 语义表每一行都有对应用例，缺一行即视为未覆盖；
//   - 每一次被委派面的调用都断言 approvals==0（零审批卡）；
//   - reason 码取自**同一条判定链**（PermissionGate.judgePolicy 的 Decision），
//     不另写一份判据。

import (
	"context"
	"testing"

	toolspermission "github.com/RedHuang-0622/Seele/tools/permission"
	"github.com/RedHuang-0622/Seele/tools/permission/defaultpolicy"
)

// netSwitchDeniedReason 是上游沙箱轴的稳定原因码（defaultpolicy.ReasonEffectNotAllowed）：
// 效果表不含该工具需要的效果 ⇒ 直接拒绝，**不开审批卡**。
const netSwitchDeniedReason = defaultpolicy.ReasonEffectNotAllowed

// netSwitchProbe 造一条"真实 registry → 权限中间件 → Judge"的调用面，并把会话号
// 固定成 sess-net，便于逐行验证语义表。
func netSwitchProbe(t *testing.T, mode defaultpolicy.Mode) *judgeProbe {
	t.Helper()
	probe := newJudgeProbe(t, t.TempDir(), "", func(string) defaultpolicy.Mode { return mode }, "deny")
	return probe
}

// netSwitchDecision 取同一条判定链上的 Decision（Outcome + Reason）。
func netSwitchDecision(probe *judgeProbe, ctx context.Context, sessionID, tool, argsJSON string) toolspermission.Decision {
	return probe.gate.judgePolicy(sessionID, false).Decide(
		ctx, toolspermission.Call{Name: tool, ArgsJSON: argsJSON})
}

// TestAllowNetSwitchDeniesWebSearchWhenOff：语义表第 1 行左格——
// workspace_write 档 + 开关关 ⇒ web_search **deny**（effect_not_allowed），零审批卡。
//
// 这里钉的是"关着就是拒绝、而且是不开卡的拒绝"：它不是"先问一句再拒绝"。
func TestAllowNetSwitchDeniesWebSearchWhenOff(t *testing.T) {
	for _, mode := range []defaultpolicy.Mode{defaultpolicy.ModeConfirm, defaultpolicy.ModeAutoHigh} {
		mode := mode
		probe := netSwitchProbe(t, mode)
		ctx := toolspermission.WithSessionID(context.Background(), "sess-net")
		probe.gate.SetAllowNetFor("sess-net", false)

		err, ran, approvals := probe.call(ctx, "web_search", `{"query":"golang"}`)
		if err == nil || ran != 0 {
			t.Fatalf("[%s] 开关关时 web_search 必须被拒：err=%v ran=%d", mode, err, ran)
		}
		if approvals != 0 {
			t.Fatalf("[%s] 开关关时不得开审批卡：approvals=%d", mode, approvals)
		}
		decision := netSwitchDecision(probe, ctx, "sess-net", "web_search", `{"query":"golang"}`)
		if decision.Reason != netSwitchDeniedReason {
			t.Fatalf("[%s] 拒绝原因码 = %q，want %q", mode, decision.Reason, netSwitchDeniedReason)
		}
	}
}

// TestAllowNetSwitchLetsWebSearchPassInWorkspaceWrite：语义表第 1 行右格——
// workspace_write 档 + 开关开 ⇒ web_search **allow 且零审批卡**。
//
// 这是本批的核心验收：出网搜索是只读检索（Net + Routine），审批轴对它本来就不 ask；
// 挡住它的是沙箱轴，所以开关一开就应当立刻放行。
func TestAllowNetSwitchLetsWebSearchPassInWorkspaceWrite(t *testing.T) {
	for _, mode := range []defaultpolicy.Mode{defaultpolicy.ModeConfirm, defaultpolicy.ModeAutoHigh} {
		mode := mode
		probe := netSwitchProbe(t, mode)
		ctx := toolspermission.WithSessionID(context.Background(), "sess-net")
		probe.gate.SetAllowNetFor("sess-net", true)

		err, ran, approvals := probe.call(ctx, "web_search", `{"query":"golang"}`)
		if err != nil || ran != 1 {
			t.Fatalf("[%s] 开关开时 web_search 必须放行：err=%v ran=%d", mode, err, ran)
		}
		if approvals != 0 {
			t.Fatalf("[%s] 开关开时必须零审批卡：approvals=%d", mode, approvals)
		}
	}
}

// TestAllowNetSwitchCannotOpenPlanProfile：语义表第 2 行——
// plan 档（read_only 沙箱）**永不可联网**：开关开也仍然 deny。
//
// 上游 SandboxReadOnly.Effects 恒为 FSRead，不接受 netEnabled；宿主不得绕过它。
func TestAllowNetSwitchCannotOpenPlanProfile(t *testing.T) {
	probe := netSwitchProbe(t, defaultpolicy.ModePlan)
	ctx := toolspermission.WithSessionID(context.Background(), "sess-net")
	probe.gate.SetAllowNetFor("sess-net", true)

	err, ran, approvals := probe.call(ctx, "web_search", `{"query":"golang"}`)
	if err == nil || ran != 0 {
		t.Fatalf("plan 档开关开时 web_search 仍必须被拒：err=%v ran=%d", err, ran)
	}
	if approvals != 0 {
		t.Fatalf("plan 档不得开审批卡：approvals=%d", approvals)
	}
	decision := netSwitchDecision(probe, ctx, "sess-net", "web_search", `{"query":"golang"}`)
	if decision.Reason != netSwitchDeniedReason {
		t.Fatalf("plan 档拒绝原因码 = %q，want %q", decision.Reason, netSwitchDeniedReason)
	}
}

// TestAllowNetSwitchNeverOpensDelegatedPlane：语义表第 4 行——
// 被委派面（子代理 / worker / teammate）**恒不出网**：开关开着也 deny，且零审批卡。
func TestAllowNetSwitchNeverOpensDelegatedPlane(t *testing.T) {
	probe := netSwitchProbe(t, defaultpolicy.ModeFull)
	ctx := delegatedProbeCtx("sess-net-worker")
	probe.gate.SetAllowNetFor("", true)
	probe.gate.SetAllowNetFor("sess-net-worker", true)

	err, ran, approvals := probe.call(ctx, "web_search", `{"query":"golang"}`)
	if err == nil || ran != 0 {
		t.Fatalf("被委派面 web_search 必须被拒：err=%v ran=%d", err, ran)
	}
	if approvals != 0 {
		t.Fatalf("被委派面零审批卡：approvals=%d", approvals)
	}
	assertAccessRefusal(t, err, "web_search", AccessRefusalReasonOutsideGrant)
}

// TestAllowNetSwitchHasNoEffectUnderFullProfile：语义表第 3 行——
// full 档（full_access 沙箱）恒含 Net：开关开或关都是 allow，开关**无实际作用**。
func TestAllowNetSwitchHasNoEffectUnderFullProfile(t *testing.T) {
	for _, allow := range []bool{false, true} {
		allow := allow
		probe := netSwitchProbe(t, defaultpolicy.ModeFull)
		ctx := toolspermission.WithSessionID(context.Background(), "sess-net")
		probe.gate.SetAllowNetFor("sess-net", allow)

		err, ran, approvals := probe.call(ctx, "web_search", `{"query":"golang"}`)
		if err != nil || ran != 1 {
			t.Fatalf("[full, allow_net=%v] web_search 必须放行：err=%v ran=%d", allow, err, ran)
		}
		if approvals != 0 {
			t.Fatalf("[full, allow_net=%v] 必须零审批卡：approvals=%d", allow, approvals)
		}
	}
}

// TestAllowNetDefaultsOffAndIsPerSession：开关默认关、会话间不泄漏、且**注入读面优先**
// 于本门会话槽（与「允许操作电脑」同一套机制，不另造状态表）。
func TestAllowNetDefaultsOffAndIsPerSession(t *testing.T) {
	state := &PermissionGate{}
	if state.AllowNetForSession("s1") {
		t.Fatal("联网开关默认必须是 false")
	}
	if state.allowNet("s1") {
		t.Fatal("judgePolicy 的联网读面默认必须是 false（fail-closed）")
	}
	state.SetAllowNetFor("s1", true)
	if !state.AllowNetForSession("s1") || !state.allowNet("s1") {
		t.Fatal("写入 true 后联网开关应为 true")
	}
	if state.AllowNetForSession("s2") {
		t.Fatal("联网开关不得跨会话泄漏")
	}
	if got := state.PermissionProfileFor("s1"); got != "confirm" {
		t.Fatalf("联网开关不得改变模式：%q", got)
	}
	// 注入读面优先：组合根注入的读面盖过本门会话槽（fail-closed 只在**两者都缺**时生效）。
	state.AllowNetFor = func(string) bool { return false }
	if state.allowNet("s1") {
		t.Fatal("注入读面存在时必须优先于本门会话槽")
	}
}
