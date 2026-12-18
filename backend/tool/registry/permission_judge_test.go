package registry

// permission_judge_test.go —— 权限 v2（S2）判定接线的验收面。
//
// 事实源：docs/arch/permission-model-v2.md §4.2（矩阵）/ §5（验证）；
// 交付口径见 docs/arch/permission-v2-program.md §2.3（S2）。
//
// 纪律：
//   - 判定**只经真实 registry**（NewRegistryState + Registry.Dispatch），不直接调
//     Judge——接线漏了（Policy 没挂上 / Enforcer 还在）必须在这里红；
//   - 断言的是**行为三态**（allow / ask / deny），不是 reason code 的字符串；
//   - 被委派面的每一次调用都断言 approvals==0（零审批卡）。

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	frameworktools "github.com/RedHuang-0622/Seele/tools"
	toolspermission "github.com/RedHuang-0622/Seele/tools/permission"
	"github.com/RedHuang-0622/Seele/tools/permission/defaultpolicy"
	"github.com/RedHuang-0622/Seele/types"
	security "github.com/RedHuang-0622/seelex/backend/limit/gate"
	"github.com/RedHuang-0622/seelex/backend/limit/policy"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

// judgeProbeTools 是矩阵用到的工具（全部在静态声明表里；名字与 decls.go 同源）。
var judgeProbeTools = []string{
	"read_file", "write_file", "bash", "job_list", "job_kill",
	"computer_click", "im_send", "memory_delete", "web_search",
	"task_complete",
	"session_spawn", "job_send",
	"scheduled_task_manage",
	"dot_summon", "dot_chat_create", "dot_chat_invite", "dot_chat_leave",
	"dot_dispatch_workers", "dot_cancel_dispatch", "dot_resume_worker",
}

// judgeProbeProvider 是一张只有名字与计数的工具面（行为断言只看"执行了几次"）。
type judgeProbeProvider struct {
	name  string
	names []string
	runs  map[string]*int64
	mu    sync.Mutex
}

func (p *judgeProbeProvider) ProviderName() string {
	if p.name == "" {
		return "judge-probe"
	}
	return p.name
}

func (p *judgeProbeProvider) Tools() []frameworktools.ToolEntry {
	entries := make([]frameworktools.ToolEntry, 0, len(p.names))
	for _, name := range p.names {
		counter := p.counter(name)
		entries = append(entries, frameworktools.ToolEntry{
			Definition: types.Tool{Type: "function", Function: types.ToolFunction{Name: name}},
			Handler: frameworktools.HandlerFunc(func(context.Context, string) (string, error) {
				atomic.AddInt64(counter, 1)
				return "ok", nil
			}),
		})
	}
	return entries
}

func (p *judgeProbeProvider) counter(name string) *int64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.runs == nil {
		p.runs = map[string]*int64{}
	}
	if p.runs[name] == nil {
		value := int64(0)
		p.runs[name] = &value
	}
	return p.runs[name]
}

// judgeProbe 是一条"真实 registry → 权限中间件 → Judge"的调用面。
type judgeProbe struct {
	registry    *RegistryState
	gate        *PermissionGate
	provider    *judgeProbeProvider
	approvals   int64
	handler     toolspermission.ApprovalHandler
	lastRequest toolspermission.ApprovalRequest
}

// newJudgeProbe 造一条真实装配：ProjectScope 绑定 root（生产同源），可写根与目标
// 解析走 PathFactsFor（与工具 handler 同一实现），声明表由 NewRegistryState 注入。
//
// approvalChoice 是审批处理器对每一张卡的答复（"allow" / "deny"）；矩阵用 "deny"，
// 这样"ask"与"deny"在行为上可区分（ask=开了卡但被拒、deny=压根没开卡）。
func newJudgeProbe(t *testing.T, root, tier string, mode func(string) defaultpolicy.Mode, approvalChoice string) *judgeProbe {
	t.Helper()
	scope := security.NewProjectScope()
	if root != "" {
		if err := scope.Bind(root); err != nil {
			t.Fatalf("绑定项目根 %q: %v", root, err)
		}
	}
	probe := &judgeProbe{
		gate: &PermissionGate{
			SessionFromContext: toolspermission.SessionIDFromContext,
			Paths:              PathFactsFor(Deps{ProjectScope: scope, SessionKey: toolspermission.SessionIDFromContext}),
			ModeFor:            mode,
		},
	}
	probe.handler = func(ctx *toolspermission.ApprovalContext) (*toolspermission.ApprovalResponse, error) {
		atomic.AddInt64(&probe.approvals, 1)
		probe.lastRequest = ctx.Request
		return &toolspermission.ApprovalResponse{RequestID: ctx.Request.ID, Choice: approvalChoice}, nil
	}
	probe.gate.Set(policy.DefaultPermissionConfig(), probe.handler)
	if tier != "" {
		// 兼容旧用例的入参：先按唯一映射折成四模式（四模式 id 原样）。
		profile := tier
		if mapped, ok := policy.ProfileForLegacyTier(tier); ok {
			profile = mapped
		}
		if err := probe.gate.SetPermissionProfileFor("", profile); err != nil {
			t.Fatalf("设置模式 %q: %v", tier, err)
		}
	}
	probe.provider = &judgeProbeProvider{names: judgeProbeTools}
	probe.registry = NewRegistryState(0, probe.gate, 0, "", nil, nil, nil)
	if err := probe.registry.Registry.Register(probe.provider); err != nil {
		t.Fatalf("注册探针工具面: %v", err)
	}
	return probe
}

// call 走一次真实调度，返回 (错误, 工具真正执行次数, 审批卡数量)。
func (p *judgeProbe) call(ctx context.Context, name, argsJSON string) (error, int, int) {
	counter := p.provider.counter(name)
	atomic.StoreInt64(counter, 0)
	atomic.StoreInt64(&p.approvals, 0)
	_, err := p.registry.Registry.Dispatch(ctx, frameworktools.ToolCall{Name: name, ArgumentsJSON: argsJSON})
	return err, int(atomic.LoadInt64(counter)), int(atomic.LoadInt64(&p.approvals))
}

// verdict 把"错误 / 执行次数 / 卡数"折成矩阵里的三态。
func verdict(err error, ran, approvals int) string {
	switch {
	case err == nil && ran == 1 && approvals == 0:
		return "allow"
	case err != nil && ran == 0 && approvals == 1:
		return "ask"
	case err != nil && ran == 0 && approvals == 0:
		return "deny"
	default:
		return fmt.Sprintf("mixed(err=%v ran=%d approvals=%d)", err, ran, approvals)
	}
}

// TestJudgeMatrixMainPlane 是 §4.2 的 4 模式 × 动作矩阵（真实 registry）。
//
// 七个动作覆盖五类 Effect 与三档 Risk。实际结论按**上游 Judge + 本宿主 Env**落，
// 与设计文档表格的差异写在 docs/arch/permission-model-v2.md §4.3 的实测段：
//   - 根外写：ProjectScope 仍是工具的真实边界（解析失败 ⇒ 宿主报 escape ⇒ deny），
//     任何模式都不放行（full_access 只放宽判定沙箱，不放宽项目作用域）；
//   - Desktop / Net：workspace_write 的 Effect 表不含它们，所以非 full 模式是 **deny**
//     （不是文档表格里的 ask）；"允许操作电脑/网络"还没有产品开关；
//   - Proc 的 Routine/Dangerous 行在 auto_high 都是 ask：命令目标不可知（Opaque），
//     自主编辑模式下"编辑自治、执行先问"。
func TestJudgeMatrixMainPlane(t *testing.T) {
	root := t.TempDir()
	actions := []struct {
		label    string
		tool     string
		argsJSON string
	}{
		{label: "FSRead/Routine（根内）", tool: "read_file", argsJSON: `{"path":"a.txt"}`},
		{label: "FSWrite/Routine（根内）", tool: "write_file", argsJSON: `{"path":"a.txt"}`},
		{label: "FSWrite/Routine（根外）", tool: "write_file", argsJSON: `{"path":"../outside.txt"}`},
		{label: "Proc/Routine（目标不可知）", tool: "job_kill", argsJSON: `{"handle":"bt-1"}`},
		{label: "Proc/Dangerous（命令）", tool: "bash", argsJSON: `{"command":"npm install"}`},
		{label: "Desktop/Dangerous", tool: "computer_click", argsJSON: `{}`},
		{label: "Net/Irreversible + AlwaysAsk", tool: "im_send", argsJSON: `{}`},
	}
	want := map[defaultpolicy.Mode]map[string]string{
		defaultpolicy.ModeConfirm: {
			"FSRead/Routine（根内）":           "allow",
			"FSWrite/Routine（根内）":          "ask",
			"FSWrite/Routine（根外）":          "deny",
			"Proc/Routine（目标不可知）":          "ask",
			"Proc/Dangerous（命令）":           "ask",
			"Desktop/Dangerous":            "deny",
			"Net/Irreversible + AlwaysAsk": "deny",
		},
		defaultpolicy.ModeAutoHigh: {
			"FSRead/Routine（根内）":           "allow",
			"FSWrite/Routine（根内）":          "allow",
			"FSWrite/Routine（根外）":          "deny",
			"Proc/Routine（目标不可知）":          "ask",
			"Proc/Dangerous（命令）":           "ask",
			"Desktop/Dangerous":            "deny",
			"Net/Irreversible + AlwaysAsk": "deny",
		},
		defaultpolicy.ModePlan: {
			"FSRead/Routine（根内）":           "allow",
			"FSWrite/Routine（根内）":          "deny",
			"FSWrite/Routine（根外）":          "deny",
			"Proc/Routine（目标不可知）":          "deny",
			"Proc/Dangerous（命令）":           "deny",
			"Desktop/Dangerous":            "deny",
			"Net/Irreversible + AlwaysAsk": "deny",
		},
		defaultpolicy.ModeFull: {
			"FSRead/Routine（根内）":           "allow",
			"FSWrite/Routine（根内）":          "allow",
			"FSWrite/Routine（根外）":          "deny",
			"Proc/Routine（目标不可知）":          "allow",
			"Proc/Dangerous（命令）":           "allow",
			"Desktop/Dangerous":            "deny",
			"Net/Irreversible + AlwaysAsk": "ask",
		},
	}

	for _, mode := range defaultpolicy.AllModes() {
		mode := mode
		probe := newJudgeProbe(t, root, "", func(string) defaultpolicy.Mode { return mode }, "deny")
		ctx := toolspermission.WithSessionID(context.Background(), "sess-matrix")
		for _, action := range actions {
			err, ran, approvals := probe.call(ctx, action.tool, action.argsJSON)
			got := verdict(err, ran, approvals)
			if expected := want[mode][action.label]; got != expected {
				decision := probe.gate.judgePolicy("sess-matrix", false).Decide(
					ctx, toolspermission.Call{Name: action.tool, ArgsJSON: action.argsJSON})
				t.Fatalf("[%s] %s（%s）：判定 = %s（err=%v，judge=%q/%s），want %s",
					mode, action.label, action.tool, got, err, decision.Outcome, decision.Reason, expected)
			}
		}
	}
}

// TestJudgeLegacyTierMappingDrivesModes 钉住旧档位 → 四模式的迁移表（S0 的迁移义务，
// 文档 §1.4 / §4.2 D9）：映射只有一处实现（policy.ProfileForLegacyTier，内部调上游
// MigrateLegacyTier），判定路径经它生效。
func TestJudgeLegacyTierMappingDrivesModes(t *testing.T) {
	cases := []struct {
		tier string
		mode defaultpolicy.Mode
	}{
		{dto.PermissionTierManual, defaultpolicy.ModeConfirm},
		{dto.PermissionTierEdit, defaultpolicy.ModeAutoHigh},
		{dto.PermissionTierAuto, defaultpolicy.ModeAutoHigh},
		{dto.PermissionTierFull, defaultpolicy.ModeFull},
	}
	for _, tc := range cases {
		if got := policy.ProfileForLegacyTierMode(tc.tier); got != tc.mode {
			t.Fatalf("档位 %q → 模式 %q，want %q", tc.tier, got, tc.mode)
		}
	}

	root := t.TempDir()
	ctx := context.Background()
	manual := newJudgeProbe(t, root, dto.PermissionTierManual, nil, "deny")
	if got := verdict(manual.call(ctx, "write_file", `{"path":"a.txt"}`)); got != "ask" {
		t.Fatalf("manual 档写文件 = %s, want ask（manual → confirm）", got)
	}
	edit := newJudgeProbe(t, root, dto.PermissionTierEdit, nil, "deny")
	if got := verdict(edit.call(ctx, "write_file", `{"path":"a.txt"}`)); got != "allow" {
		t.Fatalf("edit 档写文件 = %s, want allow（edit → auto_high）", got)
	}
	full := newJudgeProbe(t, root, dto.PermissionTierFull, nil, "deny")
	if got := verdict(full.call(ctx, "write_file", `{"path":"a.txt"}`)); got != "allow" {
		t.Fatalf("full 档写文件 = %s, want allow（full → full_access）", got)
	}
}

// TestDesktopSwitchGatesDesktopCallsEvenInFull：「允许操作电脑」是 Judge 之外的收窄
// 开关——默认拒绝 Desktop 调用；开启后按 full 放行（其他模式仍受沙箱与审批约束）。
func TestDesktopSwitchGatesDesktopCallsEvenInFull(t *testing.T) {
	root := t.TempDir()
	ctx := context.Background()

	closed := newJudgeProbe(t, root, dto.PermissionTierFull, nil, "deny")
	if got := verdict(closed.call(ctx, "computer_click", `{}`)); got != "deny" {
		t.Fatalf("full + 桌面开关关 = %s, want deny（不操控电脑）", got)
	}
	if got := verdict(closed.call(ctx, "write_file", `{"path":"a.txt"}`)); got != "allow" {
		t.Fatalf("full + 桌面开关关，文件写 = %s, want allow（除电脑操作外都可）", got)
	}

	open := newJudgeProbe(t, root, dto.PermissionTierFull, nil, "deny")
	open.gate.SetAllowDesktopFor("", true)
	if got := verdict(open.call(ctx, "computer_click", `{}`)); got != "allow" {
		t.Fatalf("full + 桌面开关开 = %s, want allow（完全访问）", got)
	}

	// 计划模式下桌面仍拒绝（沙箱 read_only 不含 Desktop），开关不是"绕过模式"。
	plan := newJudgeProbe(t, root, dto.PermissionTierManual, func(string) defaultpolicy.Mode {
		return defaultpolicy.ModePlan
	}, "deny")
	plan.gate.SetAllowDesktopFor("", true)
	if got := verdict(plan.call(ctx, "computer_click", `{}`)); got != "deny" {
		t.Fatalf("plan + 桌面开关开 = %s, want deny（模式仍然收窄）", got)
	}
}

// TestDesktopSwitchGatesDelegatedPlane：被委派面同样受桌面开关约束，且零审批卡。
func TestDesktopSwitchGatesDelegatedPlane(t *testing.T) {
	root := t.TempDir()
	probe := newJudgeProbe(t, root, dto.PermissionTierFull, nil, "allow")
	probe.gate.SetAllowDesktopFor("", false)
	ctx := delegatedProbeCtx("sess-desktop-delegated")
	err, ran, approvals := probe.call(ctx, "computer_click", `{}`)
	if err == nil || ran != 0 {
		t.Fatalf("被委派面桌面调用 err=%v ran=%d，want 拒绝且不执行", err, ran)
	}
	if approvals != 0 {
		t.Fatalf("被委派面桌面调用开了 %d 张卡，want 0（execution plane has no human）", approvals)
	}
}

// TestRegistryApprovalRequestFilledByFramework：ask 仍走**既有审批通道**，请求由
// 框架填齐（ID / 会话 / 工具 / 超时 / Preview / 选项）。判定换 Judge 不改审批契约。
func TestRegistryApprovalRequestFilledByFramework(t *testing.T) {
	root := t.TempDir()
	probe := newJudgeProbe(t, root, dto.PermissionTierManual, nil, "allow")
	handler := probe.gate.Middleware(time.Second)("bash", frameworktools.ToolMeta{},
		frameworktools.HandlerFunc(func(context.Context, string) (string, error) { return "ok", nil }))
	ctx := toolspermission.WithSessionID(context.Background(), "sess-approval")
	if _, err := handler.Execute(ctx, `{"command":"python x.py"}`); err != nil {
		t.Fatalf("批准后应执行：%v", err)
	}
	got := probe.lastRequest
	if got.ID == "" || got.SessionID != "sess-approval" || got.ToolName != "bash" {
		t.Fatalf("审批请求字段未由框架填齐：%+v", got)
	}
	if got.Timeout != time.Second || got.Preview == "" || len(got.Options) == 0 {
		t.Fatalf("审批请求缺超时/预览/选项：%+v", got)
	}
}

// TestJudgeAskExecutesAfterApproval：主代理面的 ask 走既有审批通道——批了才执行，
// 恰好开一张卡（DenyWithoutPrompt 只关"拒绝也开卡"，不关 ask）。
func TestJudgeAskExecutesAfterApproval(t *testing.T) {
	root := t.TempDir()
	probe := newJudgeProbe(t, root, dto.PermissionTierManual, nil, "allow")
	ctx := toolspermission.WithSessionID(context.Background(), "sess-approve")
	err, ran, approvals := probe.call(ctx, "write_file", `{"path":"a.txt"}`)
	if err != nil || ran != 1 || approvals != 1 {
		t.Fatalf("confirm 档写文件批准后应执行一次、恰好一张卡：err=%v ran=%d approvals=%d", err, ran, approvals)
	}
}

// TestAlwaysAskCannotBeBypassedInFullMode：full_access × never 仍然问一次
// （Decl.AlwaysAsk 是结构性标记，Judge 自己返回 ask，不依赖框架 lift）。
func TestAlwaysAskCannotBeBypassedInFullMode(t *testing.T) {
	root := t.TempDir()
	probe := newJudgeProbe(t, root, dto.PermissionTierFull, nil, "allow")
	ctx := toolspermission.WithSessionID(context.Background(), "sess-always")

	for _, tool := range []string{"im_send", "memory_delete"} {
		err, ran, approvals := probe.call(ctx, tool, `{}`)
		if err != nil || ran != 1 || approvals != 1 {
			t.Fatalf("full 档 %s 也必须问一次：err=%v ran=%d approvals=%d", tool, err, ran, approvals)
		}
	}
}

// TestAlwaysAskDelegatedPlaneDenies：同一个结构性标记在被委派面折成拒绝
// （没有人类可问），且给出结构化理由。
func TestAlwaysAskDelegatedPlaneDenies(t *testing.T) {
	root := t.TempDir()
	probe := newJudgeProbe(t, root, dto.PermissionTierFull, nil, "allow")
	ctx := delegatedProbeCtx("sess-always-worker")

	for _, tool := range []string{"im_send", "memory_delete"} {
		err, ran, approvals := probe.call(ctx, tool, `{}`)
		if err == nil || ran != 0 {
			t.Fatalf("%s: 被委派面必须拒绝（Ask→Deny）：err=%v ran=%d", tool, err, ran)
		}
		if approvals != 0 {
			t.Fatalf("%s: 被委派面零审批卡，approvals=%d", tool, approvals)
		}
		assertAccessRefusal(t, err, tool, AccessRefusalReasonOutsideGrant)
	}
}

// TestJudgeSandboxEscapeDeniedInEveryMode：逃逸构造（子壳 / 解释器 / 下载即执行）
// 在任何模式都被拒——这是文本兜底唯一**永远**硬拦的一类。
func TestJudgeSandboxEscapeDeniedInEveryMode(t *testing.T) {
	root := t.TempDir()
	for _, mode := range defaultpolicy.AllModes() {
		mode := mode
		probe := newJudgeProbe(t, root, "", func(string) defaultpolicy.Mode { return mode }, "allow")
		ctx := toolspermission.WithSessionID(context.Background(), "sess-escape")
		err, ran, approvals := probe.call(ctx, "bash", `{"command":"bash -c \"echo hi\""}`)
		if err == nil || ran != 0 {
			t.Fatalf("[%s] 逃逸构造必须被拒：err=%v ran=%d", mode, err, ran)
		}
		if approvals != 0 {
			t.Fatalf("[%s] 逃逸构造不得开审批卡（直接拒绝），approvals=%d", mode, approvals)
		}
	}
}

// delegatedProbeCtx 造一个被委派执行面 ctx（派工单 + 会话号，与角色回合同形）。
// parentCap 留空 = 不设父子上限（父是主会话 / Dot master 那一支）。
func delegatedProbeCtx(sessionID string) context.Context {
	return WithDelegatedExecution(
		toolspermission.WithSessionID(context.Background(), sessionID),
		"worker", dto.ToolPolicyReadWrite, "",
	)
}

// delegatedProbeCtxWithCap 是带**父会话权限档**的被委派面 ctx：父档是四模式 id
// （confirm / auto_high / plan / full；worker agent 在派下一层时就是这条路径）。
func delegatedProbeCtxWithCap(sessionID, parentCap string) context.Context {
	return WithDelegatedExecution(
		toolspermission.WithSessionID(context.Background(), sessionID),
		"worker", dto.ToolPolicyReadWrite, parentCap,
	)
}

// approvalCardMarkers 是审批卡渲染的稳定片段（GUI/IM 卡片共用）。被委派者拿到的
// 拒绝理由里一个都不许出现——审批卡文案只留在人类通道。
var approvalCardMarkers = []string{"⏸", "需要你拍板", "回复编号拍板", "风险："}

// assertAccessRefusal 断言拒绝是结构化 AccessRefusal（可归类为权限拒绝），且文案
// 里不夹带审批卡内容。
func assertAccessRefusal(t *testing.T, err error, tool, reason string) {
	t.Helper()
	if !errors.Is(err, frameworktools.ErrPermissionDenied) {
		t.Fatalf("%s: 拒绝必须可归类为 ErrPermissionDenied，err=%v", tool, err)
	}
	var refusal *AccessRefusal
	if !errors.As(err, &refusal) {
		t.Fatalf("%s: 被委派面的拒绝必须是 AccessRefusal，得到 %T: %v", tool, err, err)
	}
	if refusal.Tool != tool || refusal.Reason != reason {
		t.Fatalf("%s: 结构化拒绝字段不符：%+v", tool, refusal)
	}
	for _, marker := range approvalCardMarkers {
		if strings.Contains(err.Error(), marker) {
			t.Fatalf("%s: 拒绝理由里出现了审批卡文案 %q：%v", tool, marker, err)
		}
	}
}

// TestDelegatedPlaneNeverOpensApprovalCard：被委派面**任何**调用都不产生审批卡：
// 沙箱内放行、沙箱外拒绝，两条路都不经过人类。
func TestDelegatedPlaneNeverOpensApprovalCard(t *testing.T) {
	root := t.TempDir()
	probe := newJudgeProbe(t, root, dto.PermissionTierManual, nil, "allow")
	ctx := delegatedProbeCtx("sess-worker")

	allowed := []struct {
		tool     string
		argsJSON string
	}{
		{"read_file", `{"path":"a.txt"}`},
		{"write_file", `{"path":"a.txt"}`},
		{"bash", `{"command":"mkdir -p out"}`},
		{"scheduled_task_manage", `{}`},
		// ctl 工具不再由**判定**拒绝：声明只剩 Effect/Risk，能力面收窄由 tools.Policy
		// 的可见性投影承担（子代理看不到 task_complete）。这条断言让该语义变化可见。
		{"task_complete", `{}`},
	}
	for _, tc := range allowed {
		err, ran, approvals := probe.call(ctx, tc.tool, tc.argsJSON)
		if err != nil || ran != 1 {
			t.Fatalf("%s: 沙箱内应当放行（mandate）：err=%v ran=%d", tc.tool, err, ran)
		}
		if approvals != 0 {
			t.Fatalf("%s: 被委派面零审批卡，approvals=%d", tc.tool, approvals)
		}
	}

	denied := []struct {
		tool     string
		argsJSON string
	}{
		{"write_file", `{"path":"../outside.txt"}`},   // 可写根之外
		{"computer_click", `{}`},                      // Desktop 不在 workspace_write
		{"web_search", `{}`},                          // Net 默认关
		{"bash", `{"command":"bash -c \"echo hi\""}`}, // 逃逸构造
	}
	for _, tc := range denied {
		err, ran, approvals := probe.call(ctx, tc.tool, tc.argsJSON)
		if err == nil || ran != 0 {
			t.Fatalf("%s: 沙箱外必须拒绝：err=%v ran=%d", tc.tool, err, ran)
		}
		if approvals != 0 {
			t.Fatalf("%s: 被委派面零审批卡，approvals=%d", tc.tool, approvals)
		}
		assertAccessRefusal(t, err, tc.tool, AccessRefusalReasonOutsideGrant)
	}
}

// TestDelegatedPlaneIgnoresHostMode：mandate 不是宿主模式——宿主切 full 不给被委派
// 者桌面/网络，宿主停在 manual 也不把被委派者的写/执行降级成拒绝。
func TestDelegatedPlaneIgnoresHostMode(t *testing.T) {
	root := t.TempDir()
	ctx := delegatedProbeCtx("sess-worker")

	fullHost := newJudgeProbe(t, root, dto.PermissionTierFull, nil, "allow")
	if err, ran, approvals := fullHost.call(ctx, "computer_click", `{}`); err == nil || ran != 0 || approvals != 0 {
		t.Fatalf("宿主 full 不得把桌面能力传染给被委派面：err=%v ran=%d approvals=%d", err, ran, approvals)
	}
	manualHost := newJudgeProbe(t, root, dto.PermissionTierManual, nil, "allow")
	if err, ran, approvals := manualHost.call(ctx, "write_file", `{"path":"a.txt"}`); err != nil || ran != 1 || approvals != 0 {
		t.Fatalf("宿主 manual 不得把被委派面的写降级：err=%v ran=%d approvals=%d", err, ran, approvals)
	}
}

// TestDelegatedPlaneMandateKnobsComeFromDispatchOrder 是"委派面两个判定旋钮来自派工单"
// 的**阴性对照**（补在 TestDelegatedPlaneIgnoresHostMode 旁边，不改它的断言）：
//
//	无父档上限时 Approval 恒为 never（执行面零审批卡，宿主装了什么审批处理器都开不出卡）；
//	Sandbox 取自派工单（readonly → read_only，readwrite / 未收窄 → workspace_write）。
//
// 两处必须说同一个数：判定面读到的沙箱（knobsFor，真判定读它）与审计留痕面的读数
// （DelegatedMandateAudit，会话首事件写它）——留痕若与判定分叉，审计读到一档、实际
// 判在另一档，这份留痕就成了假的。**两边各算各的（不共用函数）**，一致性靠这条测试
// 钉住（用户裁决："解耦的东西直接不抽象出来一个共用函数"）。
// 行为侧再由真实 registry 钉一次：read_only 派工单下写盘被拒（零审批卡），readwrite
// 派工单下放行。
func TestDelegatedPlaneMandateKnobsComeFromDispatchOrder(t *testing.T) {
	root := t.TempDir()
	cases := []struct {
		name   string
		policy string
		want   defaultpolicy.SandboxMode
		// writeAllowed 是 read_only / workspace_write 的行为侧证（沙箱档不是摆设）。
		writeAllowed bool
	}{
		{"readonly 派工单", dto.ToolPolicyReadonly, defaultpolicy.SandboxReadOnly, false},
		{"readwrite 派工单", dto.ToolPolicyReadWrite, defaultpolicy.SandboxWorkspaceWrite, true},
		{"未收窄（mandate 取缺省）", dto.ToolPolicyInherit, defaultpolicy.SandboxWorkspaceWrite, true},
	}
	for _, tc := range cases {
		// 宿主停在全权模式：委派面的旋钮**不得**被它传染（对照的一半）。
		probe := newJudgeProbe(t, root, dto.PermissionTierFull, nil, "allow")
		ctx := WithDelegatedExecution(
			toolspermission.WithSessionID(context.Background(), "sess-worker"), "worker", tc.policy, "")

		env := probe.gate.knobsFor(ctx, "sess-worker", true)
		if env.Approval != defaultpolicy.ApprovalNever {
			t.Fatalf("[%s] 无父档上限时委派面必须 Approval=never（零审批卡），实得 %q", tc.name, env.Approval)
		}
		if env.Sandbox != tc.want {
			t.Fatalf("[%s] 委派面判定沙箱档 = %q，want %q（取自派工单）", tc.name, env.Sandbox, tc.want)
		}
		// 留痕面只报沙箱那一格（审批不是旋钮，不落留痕）。
		if auditSandbox := DelegatedMandateAudit(tc.policy, ""); auditSandbox != string(env.Sandbox) {
			t.Fatalf("[%s] 审计留痕沙箱 %q 与判定沙箱 %q 不同源：留痕会骗人",
				tc.name, auditSandbox, env.Sandbox)
		}
		// 工具面同源（封顶后的沙箱允许什么，工具面就露什么）。
		if got, want := probe.gate.ToolFaceForContext(ctx, "write_file"),
			tc.want.Allows(defaultpolicy.FSWrite, false); got != want {
			t.Fatalf("[%s] write_file 工具面 = %v，want %v（工具面必须与判定的沙箱同源）", tc.name, got, want)
		}

		err, ran, approvals := probe.call(ctx, "write_file", `{"path":"a.txt"}`)
		if approvals != 0 {
			t.Fatalf("[%s] 被委派面零审批卡，approvals=%d", tc.name, approvals)
		}
		if tc.writeAllowed {
			if err != nil || ran != 1 {
				t.Fatalf("[%s] 沙箱内写应放行：err=%v ran=%d", tc.name, err, ran)
			}
			continue
		}
		if err == nil || ran != 0 {
			t.Fatalf("[%s] read_only 派工单下的写盘必须被拒：err=%v ran=%d", tc.name, err, ran)
		}
		assertAccessRefusal(t, err, "write_file", AccessRefusalReasonOutsideGrant)
	}
}

// TestDelegatedPlaneParentCapClampsMandate 是上面那条一致性测试的**父子场景**扩展
// （2026-12-07 用户裁决："子代理派发这个权限要看父亲是什么样的…子不得大于等于父"，
// 以及"子代理必须 0 卡，越权直接否决不用上报，**派出的工单下面审批挡位直接干掉不用，
// 跟着权限档来**"）。
//
// 它钉住四件事：
//
//	① 上限搬的是**父会话的权限档**（四模式 id）：判定面解档 → PresetFor →
//	   沙箱 = stricter(请求沙箱, preset.Sandbox)（更严者胜）、审批 = preset.Approval；
//	   无上限（父是主会话 / Dot master 且全权）时两格都是恒等（审批回到 never）。
//	② 三面同源：knobsFor 的沙箱 == DelegatedMandateAudit（留痕，只一格）==
//	   ToolFaceForContext（工具面）。三者各算各的（不共用函数），一致性靠这里钉。
//	③ 审批不是旋钮：它只从父档预设里出来；**父档要人批 → 子的危险调用被拒**，
//	   且处置是 **deny**（approvals==0、AccessRefusal、无卡文案），不是 ask、不是卡。
//	④ 0 卡不变量不松：每一格都断言 approvals==0。
func TestDelegatedPlaneParentCapClampsMandate(t *testing.T) {
	root := t.TempDir()

	cases := []struct {
		name string
		// parentCap 是父会话的权限档（四模式 id）；"" = 不设上限。
		parentCap   string
		policy      string
		wantSandbox defaultpolicy.SandboxMode
		// wantApproval 是父档预设里的那一格（无上限时 = never）。
		wantApproval defaultpolicy.ApprovalPolicy
		// writeAllowed / bashAllowed 是"审批轴退化成一位"的实锤：
		// write_file 是 Routine、bash 是 Dangerous 且目标不可知。
		writeAllowed bool
		bashAllowed  bool
	}{
		{
			// 常规路径：父是主会话 / Dot master（按口径全权）→ 两格恒等，逐字不变。
			name: "父档 full × readwrite → 上限恒等（常规路径不动）", parentCap: string(defaultpolicy.ModeFull),
			policy: dto.ToolPolicyReadWrite, wantSandbox: defaultpolicy.SandboxWorkspaceWrite,
			wantApproval: defaultpolicy.ApprovalNever, writeAllowed: true, bashAllowed: true,
		},
		{
			// 父档 confirm（审批 all）：沙箱不动，写盘与 bash 都被拒（ask → deny）。
			name: "父档 confirm × readwrite → 危险调用被拒（deny，不是卡）", parentCap: string(defaultpolicy.ModeConfirm),
			policy: dto.ToolPolicyReadWrite, wantSandbox: defaultpolicy.SandboxWorkspaceWrite,
			wantApproval: defaultpolicy.ApprovalAll, writeAllowed: false, bashAllowed: false,
		},
		{
			// 两轴都取严：父 confirm（沙箱 ws_write）+ 请求档 readonly（更严）→ read_only。
			name: "父档 confirm × readonly → 沙箱取更严的那一档", parentCap: string(defaultpolicy.ModeConfirm),
			policy: dto.ToolPolicyReadonly, wantSandbox: defaultpolicy.SandboxReadOnly,
			wantApproval: defaultpolicy.ApprovalAll, writeAllowed: false, bashAllowed: false,
		},
		{
			// 父档 auto_high（审批 high）：沙箱不动 —— 写盘（Routine）放行、bash 被拒。
			name: "父档 auto_high × readwrite → 危险调用被拒、常规写放行", parentCap: string(defaultpolicy.ModeAutoHigh),
			policy: dto.ToolPolicyReadWrite, wantSandbox: defaultpolicy.SandboxWorkspaceWrite,
			wantApproval: defaultpolicy.ApprovalHigh, writeAllowed: true, bashAllowed: false,
		},
		{
			// 父档 plan（沙箱 read_only × 审批 high）：退到只读沙箱，两样都被拒。
			name: "父档 plan × readwrite → 沙箱被父档封到 read_only", parentCap: string(defaultpolicy.ModePlan),
			policy: dto.ToolPolicyReadWrite, wantSandbox: defaultpolicy.SandboxReadOnly,
			wantApproval: defaultpolicy.ApprovalHigh, writeAllowed: false, bashAllowed: false,
		},
		{
			// 不设上限（父档读面拿不到 / 旧装配面）：审批回到 never，一切照旧。
			name: "不设上限 × readwrite → 与裁决落地前逐字相同", parentCap: "",
			policy: dto.ToolPolicyReadWrite, wantSandbox: defaultpolicy.SandboxWorkspaceWrite,
			wantApproval: defaultpolicy.ApprovalNever, writeAllowed: true, bashAllowed: true,
		},
		{
			// 认不出的档 fail-closed 到 confirm（最严），绝不读成"没有上限"。
			name: "认不出的父档 → fail-closed 到 confirm", parentCap: "manual",
			policy: dto.ToolPolicyReadWrite, wantSandbox: defaultpolicy.SandboxWorkspaceWrite,
			wantApproval: defaultpolicy.ApprovalAll, writeAllowed: false, bashAllowed: false,
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			// 宿主停在全权模式：父档来自**显式搬运的那一格**，不是本进程的默认档
			//（TestDelegatedPlaneIgnoresHostMode 钉的语义没被推翻，见下面的阴性对照）。
			probe := newJudgeProbe(t, root, dto.PermissionTierFull, nil, "allow")
			ctx := WithDelegatedExecution(
				toolspermission.WithSessionID(context.Background(), "sess-child"),
				"worker", tc.policy, tc.parentCap)

			env := probe.gate.knobsFor(ctx, "sess-child", true)
			if env.Sandbox != tc.wantSandbox {
				t.Fatalf("封顶后沙箱档 = %q，want %q（更严者胜）", env.Sandbox, tc.wantSandbox)
			}
			if env.Approval != tc.wantApproval {
				t.Fatalf("审批档 = %q，want %q（跟着父档的预设来；无上限时 never）", env.Approval, tc.wantApproval)
			}
			// 留痕面只有沙箱一格，且必须与判定读到的那一格相同。
			if audit := DelegatedMandateAudit(tc.policy, tc.parentCap); audit != string(env.Sandbox) {
				t.Fatalf("审计留痕 mandate_sandbox = %q，判定沙箱 = %q：留痕会骗人", audit, env.Sandbox)
			}
			// 工具面同源：封顶后的沙箱允许什么，工具面就露什么。
			if got, want := probe.gate.ToolFaceForContext(ctx, "write_file"),
				tc.wantSandbox.Allows(defaultpolicy.FSWrite, false); got != want {
				t.Fatalf("write_file 工具面 = %v，want %v（工具面必须与封顶后的沙箱同源）", got, want)
			}

			// 行为侧：写盘（Routine）—— 只有审批档 = all 或沙箱 = read_only 时才拒。
			err, ran, approvals := probe.call(ctx, "write_file", `{"path":"a.txt"}`)
			if approvals != 0 {
				t.Fatalf("被委派面零审批卡，approvals=%d", approvals)
			}
			if tc.writeAllowed {
				if err != nil || ran != 1 {
					t.Fatalf("写盘应放行：err=%v ran=%d", err, ran)
				}
			} else if err == nil || ran != 0 {
				t.Fatalf("写盘必须被拒（父档封住）：err=%v ran=%d", err, ran)
			} else {
				assertAccessRefusal(t, err, "write_file", AccessRefusalReasonOutsideGrant)
			}

			// 行为侧：bash（Proc / Dangerous / 目标不可知）—— "父档要人批 → 直接否决"
			// 的实锤：处置是 deny（approvals==0 + AccessRefusal + 无卡文案），不是 ask。
			err, ran, approvals = probe.call(ctx, "bash", `{"command":"mkdir -p out"}`)
			if approvals != 0 {
				t.Fatalf("bash：被委派面零审批卡（越权直接否决，不上报），approvals=%d", approvals)
			}
			if tc.bashAllowed {
				if err != nil || ran != 1 {
					t.Fatalf("bash 应放行：err=%v ran=%d", err, ran)
				}
			} else if err == nil || ran != 0 {
				t.Fatalf("bash 必须被拒（父档封住）：err=%v ran=%d", err, ran)
			} else {
				assertAccessRefusal(t, err, "bash", AccessRefusalReasonOutsideGrant)
			}
		})
	}

	// 阴性对照：上限只管"父会话的档"，**不是**本进程的默认模式——同一份宿主
	// （full）+ 同一条派工单（readwrite），把父档从 ""（不设上限）换成 confirm，
	// 审批那一格必须不同。与 TestDelegatedPlaneIgnoresHostMode 相邻而不冲突：
	// 宿主档不封顶，父档封顶。
	probe := newJudgeProbe(t, root, dto.PermissionTierFull, nil, "allow")
	uncapped := WithDelegatedExecution(
		toolspermission.WithSessionID(context.Background(), "sess-child"), "worker", dto.ToolPolicyReadWrite, "")
	capped := delegatedProbeCtxWithCap("sess-child", string(defaultpolicy.ModeConfirm))
	if got := probe.gate.knobsFor(uncapped, "sess-child", true); got.Approval != defaultpolicy.ApprovalNever {
		t.Fatalf("不设上限时审批档应恒为 never，实得 %q", got.Approval)
	}
	if got := probe.gate.knobsFor(capped, "sess-child", true); got.Approval != defaultpolicy.ApprovalAll {
		t.Fatalf("父档 confirm 的预设应把审批档定在 all，实得 %q", got.Approval)
	}
}

// TestDelegationPointsFollowSessionProfile：委派点（session_spawn / job_send）跟着
// 会话权限档走，不再结构性 AlwaysAsk（2026-12-17 用户裁决：「子代理派发权限要看
// 父亲…如果是 dot 那么肯定全权受理…子代理必须 0 卡，越权直接否决不用上报…跟着
// 权限档来」）。
//
//	full              → 放行、零审批卡（父全权 ⇒ 子全权）
//	confirm/auto_high → 仍问人一次（Effect 触碰状态 + Risk=Dangerous，最保守且自洽）
//	plan              → read_only 沙箱直接拒绝、零卡
func TestDelegationPointsFollowSessionProfile(t *testing.T) {
	root := t.TempDir()
	cases := []struct {
		profile string
		want    string
	}{
		{string(dto.PermissionProfileConfirm), "ask"},
		{string(dto.PermissionProfileAutoHigh), "ask"},
		{string(dto.PermissionProfilePlan), "deny"},
		{string(dto.PermissionProfileFull), "allow"},
	}
	for _, tc := range cases {
		probe := newJudgeProbe(t, root, tc.profile, nil, "deny")
		ctx := toolspermission.WithSessionID(context.Background(), "sess-delegator")
		for _, tool := range policy.DelegationTools() {
			if got := verdict(probe.call(ctx, tool, `{}`)); got != tc.want {
				t.Fatalf("[%s] %s 判定 = %s，want %s（委派点跟着权限档走）",
					tc.profile, tool, got, tc.want)
			}
		}
	}

	// 被委派面：父是 Dot master / 主会话（full，不设上限）→ 全权受理、零审批卡。
	fullParent := newJudgeProbe(t, root, dto.PermissionTierFull, nil, "allow")
	uncapped := delegatedProbeCtx("sess-delegated-worker")
	for _, tool := range policy.DelegationTools() {
		err, ran, approvals := fullParent.call(uncapped, tool, `{}`)
		if err != nil || ran != 1 || approvals != 0 {
			t.Fatalf("%s: 父全权时被委派面应放行且零卡：err=%v ran=%d approvals=%d",
				tool, err, ran, approvals)
		}
	}

	// 被委派面：父是 confirm/auto_high（worker 再派下一层 ≤ 父）→ 越权直接否决、
	// 结构化理由、零审批卡（不上报、不弹卡）。
	for _, parentCap := range []string{
		string(defaultpolicy.ModeConfirm),
		string(defaultpolicy.ModeAutoHigh),
	} {
		probe := newJudgeProbe(t, root, dto.PermissionTierFull, nil, "allow")
		capped := delegatedProbeCtxWithCap("sess-delegated-worker", parentCap)
		for _, tool := range policy.DelegationTools() {
			err, ran, approvals := probe.call(capped, tool, `{}`)
			if err == nil || ran != 0 || approvals != 0 {
				t.Fatalf("[父档 %s] %s：被委派面不得大于等于父：err=%v ran=%d approvals=%d",
					parentCap, tool, err, ran, approvals)
			}
			assertAccessRefusal(t, err, tool, AccessRefusalReasonOutsideGrant)
		}
	}

	// 阳性对照：父档显式 full 时，被委派面同样放行（上限是恒等）。
	fullCap := newJudgeProbe(t, root, dto.PermissionTierManual, nil, "allow")
	cappedFull := delegatedProbeCtxWithCap("sess-delegated-worker", string(defaultpolicy.ModeFull))
	for _, tool := range policy.DelegationTools() {
		err, ran, approvals := fullCap.call(cappedFull, tool, `{}`)
		if err != nil || ran != 1 || approvals != 0 {
			t.Fatalf("[父档 full] %s：应放行且零卡：err=%v ran=%d approvals=%d",
				tool, err, ran, approvals)
		}
	}
}

// TestAlwaysAskToolsStillAskUnderFullAccess：full 档的委派点放宽**绝不放宽**真正
// 对外 / 不可逆动作（im_send、memory_delete、dot_*、dot_dispatch_workers 等）。
// 这些工具仍带 AlwaysAsk，full 下照常开卡问人一次；委派点本身不再带 AlwaysAsk。
//
// 2026-12-18 用户裁决「出网搜索本质不用 ask」：web_search 退出这份清单——它是
// 只读检索（Net + Routine），不是对外投递动作，full 档直接放行、不开卡。
func TestAlwaysAskToolsStillAskUnderFullAccess(t *testing.T) {
	root := t.TempDir()
	probe := newJudgeProbe(t, root, dto.PermissionTierFull, nil, "deny")
	ctx := toolspermission.WithSessionID(context.Background(), "sess-irreversible")

	alwaysAsk := []string{
		"im_send", "memory_delete",
		"dot_summon", "dot_chat_create", "dot_chat_invite", "dot_chat_leave",
		"dot_dispatch_workers", "dot_cancel_dispatch", "dot_resume_worker",
	}
	for _, tool := range alwaysAsk {
		decl, ok := policy.LookupToolDecl(tool)
		if !ok || !decl.AlwaysAsk {
			t.Fatalf("%s 必须有 AlwaysAsk:true 声明（对外/不可逆）", tool)
		}
		if got := verdict(probe.call(ctx, tool, `{}`)); got != "ask" {
			t.Fatalf("[full] %s 仍必须开卡问一次：got=%s", tool, got)
		}
	}
	for _, tool := range policy.DelegationTools() {
		decl, ok := policy.LookupToolDecl(tool)
		if !ok || decl.AlwaysAsk {
			t.Fatalf("%s 是委派点，不得再声明 AlwaysAsk（跟着权限档走）", tool)
		}
		if got := verdict(probe.call(ctx, tool, `{}`)); got != "allow" {
			t.Fatalf("[full] %s 委派点应直接放行、不开卡：got=%s", tool, got)
		}
	}
	// 对称断言：web_search 不再是结构性 AlwaysAsk（2026-12-18 裁决），full 档直接放行。
	webDecl, ok := policy.LookupToolDecl("web_search")
	if !ok || webDecl.AlwaysAsk {
		t.Fatalf("web_search 不得再声明 AlwaysAsk（只读检索不是对外投递）：ok=%v decl=%+v", ok, webDecl)
	}
	if got := verdict(probe.call(ctx, "web_search", `{}`)); got != "allow" {
		t.Fatalf("[full] web_search 应直接放行、不开卡：got=%s", got)
	}
}

// TestWebSearchNeedsNoApprovalUnderFullAccess：web_search 是只读检索，
// 2026-12-18 用户裁决「出网搜索本质不用 ask」→ 声明表不再带 AlwaysAsk。
//
// 三种情境一次钉住（断言的是行为三态，不是 reason 字符串）：
//   - full 档主代理面：allow，**零审批卡**（沙箱轴 full_access 含 Net，审批轴 never）；
//   - 非 full 档（confirm）：**deny** —— 来自沙箱效果表（workspace_write 不含 Net），
//     不是 ask、不是开卡；这是"沙箱轴"的既有行为，本次不改；
//   - 被委派面：deny + AccessRefusal，**零审批卡**（mandate 沙箱上限 workspace_write）。
func TestWebSearchNeedsNoApprovalUnderFullAccess(t *testing.T) {
	decl, ok := policy.LookupToolDecl("web_search")
	if !ok {
		t.Fatal("web_search 必须有声明")
	}
	if decl.AlwaysAsk {
		t.Fatalf("web_search 不得再声明 AlwaysAsk（只读检索不是对外投递）：%#v", decl)
	}
	if decl.Effect != defaultpolicy.Net || decl.Risk != defaultpolicy.Routine {
		t.Fatalf("web_search 的声明必须保持 Net + Routine：%#v", decl)
	}

	root := t.TempDir()
	ctx := toolspermission.WithSessionID(context.Background(), "sess-websearch")

	// ① full 档主代理面：直接放行，零审批卡。
	full := newJudgeProbe(t, root, dto.PermissionTierFull, nil, "deny")
	err, ran, approvals := full.call(ctx, "web_search", `{"query":"golang"}`)
	if got := verdict(err, ran, approvals); got != "allow" {
		t.Fatalf("full 档 web_search 应直接放行、零卡：got=%s（err=%v ran=%d approvals=%d）",
			got, err, ran, approvals)
	}

	// ② 非 full 档：被沙箱效果表拒绝（deny），不是开卡。
	confirm := newJudgeProbe(t, root, dto.PermissionTierManual, nil, "allow")
	err, ran, approvals = confirm.call(ctx, "web_search", `{"query":"golang"}`)
	if got := verdict(err, ran, approvals); got != "deny" {
		t.Fatalf("confirm 档 web_search 必须是 deny（沙箱轴，不是 ask）：got=%s（err=%v ran=%d approvals=%d）",
			got, err, ran, approvals)
	}

	// ③ 被委派面：deny + 结构化拒绝，零审批卡。
	worker := newJudgeProbe(t, root, dto.PermissionTierFull, nil, "allow")
	err, ran, approvals = worker.call(delegatedProbeCtx("sess-websearch-worker"), "web_search", `{"query":"golang"}`)
	if err == nil || ran != 0 {
		t.Fatalf("被委派面 web_search 必须被拒：err=%v ran=%d", err, ran)
	}
	if approvals != 0 {
		t.Fatalf("被委派面零审批卡：approvals=%d", approvals)
	}
	assertAccessRefusal(t, err, "web_search", AccessRefusalReasonOutsideGrant)
}

// TestJudgeIgnoresLegacyRuleTableAndEnforcer 钉住"只有一条判定"：旧规则表（checker）
// 与旧位挂载点（Enforcer）都不再参与——同一条 deny 规则在 full 模式下不生效。
//
// 这是**过渡期语义**（S3 删除旧层）：配置里的 permission.rules 在 S2 期间是惰性的。
// 它必须被显式钉住，否则"两条判据并存"会以"某条规则偶尔生效"的形式回归。
func TestJudgeIgnoresLegacyRuleTableAndEnforcer(t *testing.T) {
	root := t.TempDir()
	probe := newJudgeProbe(t, root, dto.PermissionTierFull, nil, "deny")
	probe.gate.Set(toolspermission.PermissionConfig{
		Mode: toolspermission.ModeManual,
		Rules: []toolspermission.PermissionRule{
			{ToolName: "write_file", Action: toolspermission.ActionDeny},
		},
	}, probe.handler)

	ctx := toolspermission.WithSessionID(context.Background(), "sess-legacy")
	err, ran, approvals := probe.call(ctx, "write_file", `{"path":"a.txt"}`)
	if err != nil || ran != 1 || approvals != 0 {
		t.Fatalf("旧规则层/Enforcer 仍在参与判定：err=%v ran=%d approvals=%d（want allow）", err, ran, approvals)
	}
}

// TestDelegatedPlaneConcurrentJudgementsStayIndependent：两个会话（full / plan）
// 并发判定互不污染（Judge 是纯函数，Env 的旋钮按会话解析）。
func TestDelegatedPlaneConcurrentJudgementsStayIndependent(t *testing.T) {
	root := t.TempDir()
	probe := newJudgeProbe(t, root, "", func(sessionID string) defaultpolicy.Mode {
		if sessionID == "sess-concurrent-full" {
			return defaultpolicy.ModeFull
		}
		return defaultpolicy.ModePlan
	}, "deny")

	const rounds = 32
	var wait sync.WaitGroup
	failures := make(chan string, 2*rounds)
	check := func(ctx context.Context, label string, wantErr bool) {
		defer wait.Done()
		for index := 0; index < rounds; index++ {
			err, _, approvals := probe.call(ctx, "write_file", `{"path":"a.txt"}`)
			if (err != nil) != wantErr {
				failures <- fmt.Sprintf("%s: err=%v wantErr=%v", label, err, wantErr)
				return
			}
			if approvals != 0 {
				failures <- fmt.Sprintf("%s: 不该开卡 approvals=%d", label, approvals)
				return
			}
		}
	}
	fullCtx := toolspermission.WithSessionID(context.Background(), "sess-concurrent-full")
	planCtx := toolspermission.WithSessionID(context.Background(), "sess-concurrent-plan")
	wait.Add(2)
	go check(fullCtx, "full", false)
	go check(planCtx, "plan", true)
	wait.Wait()
	close(failures)
	for failure := range failures {
		t.Fatalf("并发判定被污染：%s", failure)
	}
}

// TestDelegatedDenyAskMapsAskToDeny 是"被委派面 Ask→Deny"的**结构证据**：外壳在
// 策略层就把 ask 折成 deny（不依赖 Approval==nil 这条装配细节），reason 原样保留。
func TestDelegatedDenyAskMapsAskToDeny(t *testing.T) {
	askReason := "always_ask"
	wrapped := delegatedDenyAsk{inner: staticJudge{decision: toolspermission.Decision{
		Outcome: toolspermission.ActionAsk, Reason: askReason,
	}}}
	decision := wrapped.Decide(context.Background(), toolspermission.Call{Name: "im_send"})
	if decision.Outcome != toolspermission.ActionDeny {
		t.Fatalf("ask 必须折成 deny，得到 %q", decision.Outcome)
	}
	if decision.Reason != askReason {
		t.Fatalf("reason 必须原样保留，得到 %q", decision.Reason)
	}
	for _, outcome := range []toolspermission.Action{toolspermission.ActionAllow, toolspermission.ActionDeny} {
		pass := delegatedDenyAsk{inner: staticJudge{decision: toolspermission.Decision{Outcome: outcome}}}
		if got := pass.Decide(context.Background(), toolspermission.Call{}).Outcome; got != outcome {
			t.Fatalf("非 ask 的判定必须原样透传：%q → %q", outcome, got)
		}
	}
}

// staticJudge 是判定桩（只用于外壳的结构断言）。
type staticJudge struct{ decision toolspermission.Decision }

func (j staticJudge) Decide(context.Context, toolspermission.Call) toolspermission.Decision {
	return j.decision
}

// TestJudgeUsesInjectedDeclarations：判定读的声明由注册表注入（静态 + 动态叠加层），
// 动态工具（MCP 等）拿到保守声明后照样能被判定，不是"没声明就静默放行"。
func TestJudgeUsesInjectedDeclarations(t *testing.T) {
	root := t.TempDir()
	probe := newJudgeProbe(t, root, dto.PermissionTierManual, nil, "deny")
	if probe.gate.Declarations == nil {
		t.Fatal("NewRegistryState 必须给权限门注入声明读面")
	}
	if _, ok := probe.gate.declLookup("mcp__probe__do"); ok {
		t.Fatal("未注册的动态工具不该有声明")
	}
	dynamic := &judgeProbeProvider{name: "judge-probe-dynamic", names: []string{"mcp__probe__do"}}
	// 注册适配器先登记保守声明，再挂载 provider（与生产装配同序）。
	probe.registry.DeclareProviderTools(dynamic)
	if err := probe.registry.Registry.Register(dynamic); err != nil {
		t.Fatalf("注册动态工具面: %v", err)
	}
	decl, ok := probe.gate.declLookup("mcp__probe__do")
	if !ok || decl.Effect != defaultpolicy.Proc || decl.Risk != defaultpolicy.Dangerous {
		t.Fatalf("动态工具必须拿到保守声明，得到 ok=%v decl=%+v", ok, decl)
	}
	// 动态工具在 confirm 模式下按 Dangerous + Opaque 走 ask（不是静默放行）。
	ctx := toolspermission.WithSessionID(context.Background(), "sess-dynamic")
	err, ran, approvals := probe.call(ctx, "mcp__probe__do", `{}`)
	if err == nil || ran != 0 || approvals != 1 {
		t.Fatalf("动态工具应走审批：err=%v ran=%d approvals=%d", err, ran, approvals)
	}
}

// TestJudgeResolvesWriteTargetsAgainstProjectRoot：判定拿到的目标就是 handler 会写的
// 那个绝对路径（同一份 resolveScopedPath），根外目标被识别为越界而不是"看起来在根内"。
func TestJudgeResolvesWriteTargetsAgainstProjectRoot(t *testing.T) {
	root := t.TempDir()
	probe := newJudgeProbe(t, root, dto.PermissionTierEdit, nil, "deny")
	ctx := toolspermission.WithSessionID(context.Background(), "sess-targets")

	targets, escaped := probe.gate.resolveTargets(ctx, defaultpolicy.Decl{
		Effect:   defaultpolicy.FSWrite,
		Risk:     defaultpolicy.Routine,
		PathArgs: []string{"path"},
	}, `{"path":"nested/file.txt"}`)
	if escaped || len(targets) != 1 {
		t.Fatalf("根内目标应解析为 1 个绝对路径：targets=%v escaped=%v", targets, escaped)
	}
	want := filepath.Join(root, "nested", "file.txt")
	if filepath.Clean(targets[0]) != filepath.Clean(want) {
		t.Fatalf("目标解析 = %q, want %q（必须与 handler 同源）", targets[0], want)
	}
	if _, escaped := probe.gate.resolveTargets(ctx, defaultpolicy.Decl{
		Effect:   defaultpolicy.FSWrite,
		Risk:     defaultpolicy.Routine,
		PathArgs: []string{"path"},
	}, `{"path":"../../etc/passwd"}`); !escaped {
		t.Fatal("根外目标必须被识别为逃逸（不能靠字符串前缀猜）")
	}
}

// TestPathArgsTargetsCoversDeclaredForms：路径参数抽取的唯一实现覆盖声明表里的三种
// 形态（字符串 / 字符串数组 / 对象数组字段）。路径门与权限门共用它。
func TestPathArgsTargetsCoversDeclaredForms(t *testing.T) {
	cases := []struct {
		name     string
		pathArgs []string
		argsJSON string
		want     []string
	}{
		{"字符串", []string{"path"}, `{"path":"a.txt"}`, []string{"a.txt"}},
		{"字符串数组", []string{"paths"}, `{"paths":["a.txt","b.txt"]}`, []string{"a.txt", "b.txt"}},
		{"对象数组字段", []string{"files[].path"}, `{"files":[{"path":"a.txt"},{"path":"b.txt"}]}`, []string{"a.txt", "b.txt"}},
		{"空值跳过", []string{"paths"}, `{"paths":["", "a.txt"]}`, []string{"a.txt"}},
		{"坏 JSON", []string{"path"}, `not-json`, nil},
		{"未声明参数", []string{"path"}, `{"other":"a.txt"}`, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := pathArgsTargets(tc.pathArgs, tc.argsJSON)
			if strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Fatalf("目标 = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestDelegatedPlaneDeniesDestructiveCommand —— 补住 S2 的一处回归：
//
// mandate 是 `workspace_write × never`，而 `defaultpolicy` 的 `never` 在**风险判定
// 之前**就返回 allow，于是 `rm -rf /` 这类破坏性命令会在被委派面被放行。旧实现靠
// 规则层的硬 deny 兜住；规则层在 S2 已退场，所以宿主必须把"破坏性"升级成"逃逸"
// （沙箱拒绝 + 结构化理由，零审批卡）。
//
// 对照：主代理面同一命令仍落审批（有人类在环），不得改成硬拒。
func TestDelegatedPlaneDeniesDestructiveCommand(t *testing.T) {
	root := t.TempDir()
	probe := newJudgeProbe(t, root, dto.PermissionTierManual, nil, "allow")
	ctx := delegatedProbeCtx("sess-worker")

	for _, command := range []string{"rm -rf /", "mkfs.ext4 /dev/sda", "shutdown -h now"} {
		err, ran, approvals := probe.call(ctx, "bash", fmt.Sprintf(`{"command":%q}`, command))
		if err == nil || ran != 0 {
			t.Fatalf("%q: 被委派面的破坏性命令必须被拒（err=%v ran=%d）", command, err, ran)
		}
		var refusal *AccessRefusal
		if !errors.As(err, &refusal) {
			t.Fatalf("%q: 必须是结构化拒绝（AccessRefusal），得到 %T", command, err)
		}
		if approvals != 0 {
			t.Fatalf("%q: 被委派面零审批卡，approvals=%d", command, approvals)
		}
	}

	// 对照：主代理面（自主编辑档，有人类）→ 问人一次，不硬拒。
	mainProbe := newJudgeProbe(t, root, dto.PermissionTierAuto, nil, "allow")
	err, ran, approvals := mainProbe.call(context.Background(), "bash", `{"command":"rm -rf /"}`)
	if err != nil || ran != 1 {
		t.Fatalf("主代理面破坏性命令应当经审批放行：err=%v ran=%d", err, ran)
	}
	if approvals != 1 {
		t.Fatalf("主代理面破坏性命令应当问人一次，approvals=%d", approvals)
	}
}
