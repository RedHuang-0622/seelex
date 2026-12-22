package policy

import (
	"context"
	"strings"
	"testing"

	toolspermission "github.com/RedHuang-0622/Seele/tools/permission"
	"github.com/RedHuang-0622/Seele/tools/permission/defaultpolicy"
)

// TestToolDeclTableIsWellFormed 钉住声明表本体（权限 v2 S1）：
// 一行一族、名字不重复、每份 Decl 都是上游封闭词表里的合法值。
//
// 为什么必须钉：声明是判定的输入，`Decl.Valid()` 不合法时上游 Judge 会 deny——
// 那是运行期才发现，而这里是装配前的结构门禁。
func TestToolDeclTableIsWellFormed(t *testing.T) {
	seen := map[string]string{}
	for _, row := range AllToolDeclRows() {
		if row.Package == "" {
			t.Errorf("声明行缺少 Package（供按包 review）: %v", row.Tools)
		}
		if len(row.Tools) == 0 {
			t.Errorf("声明行 %q 没有任何工具名", row.Package)
		}
		if !row.Decl.Valid() {
			t.Errorf("声明行 %q 的 Decl 不合法（Effect=%d Risk=%d PathArgs=%v）："+
				"Effect 必须非空且只含已定义位，Risk 必须在三档词表内",
				row.Package, row.Decl.Effect, row.Decl.Risk, row.Decl.PathArgs)
		}
		for _, name := range row.Tools {
			if name == "" {
				t.Errorf("声明行 %q 含空工具名", row.Package)
				continue
			}
			if prev, ok := seen[name]; ok {
				t.Errorf("工具 %q 被声明了两次（%q 与 %q）：声明表必须一份", name, prev, row.Package)
			}
			seen[name] = row.Package
		}
	}
	if len(seen) == 0 {
		t.Fatal("声明表为空：装配期每个工具都会失败，用例本身也失效")
	}
}

// TestDeclaredToolsAreRouted 钉住"声明表与路由组表同源"：
// 声明表里的每个静态工具都必须能被路由到一个组——否则它有了 Effect/Risk
// 却没有执行面归属，v2 的路由与判定会在两处各说一套。
func TestDeclaredToolsAreRouted(t *testing.T) {
	groups := DefaultPermissionGroupList()
	for _, name := range DeclaredToolNames() {
		if _, ok := RoutePermissionGroup(groups, name); !ok {
			t.Errorf("工具 %q 在声明表里，但路由组表里没有它：声明与路由必须同源", name)
		}
	}
}

// TestEveryRoutedToolNameIsDeclared 是上一条的反向：路由组表里的每个精确工具名
// 都必须在声明表里。两条合起来 = 声明与路由是同一批名字，不会出现"能路由但没有
// Effect/Risk"（v2 判定读不到事实）或"有声明但没有执行面"。
func TestEveryRoutedToolNameIsDeclared(t *testing.T) {
	for _, group := range DefaultPermissionGroupList() {
		for _, name := range group.Match {
			if strings.Contains(name, "*") {
				continue
			}
			if _, ok := LookupToolDecl(name); !ok {
				t.Errorf("路由组 %q 的工具 %q 没有 defaultpolicy.Decl：声明与路由必须同源", group.Name, name)
			}
		}
	}
}

// TestDynamicToolDeclIsConservative 钉住动态工具的保守口径：
// 宿主不知道 MCP / 插件工具真正碰什么，必须按最坏情况收窄。
func TestDynamicToolDeclIsConservative(t *testing.T) {
	decl := DynamicToolDecl()
	if !decl.Valid() {
		t.Fatalf("动态保守声明必须合法，实际 %#v", decl)
	}
	if decl.Effect&defaultpolicy.Proc == 0 {
		t.Errorf("动态工具必须要求 Proc 能力（可能拉起子进程），实际 Effect=%d", decl.Effect)
	}
	if decl.Risk < defaultpolicy.Dangerous {
		t.Errorf("动态工具至少按 Dangerous 定级，实际 Risk=%d", decl.Risk)
	}
}

// TestJobToolsDeclSplitObservationVsControl 钉住 job_* 声明按副作用拆成两行：
//   - job_list / job_output 是只读观测面：读取本会话作业状态/输出（job_output 的
//     消费游标属于会话内读取），不创建也不终止外部进程，所以 Effect=FSRead；
//   - job_kill / job_close 是控制面：终止进程树 / 销项并 GC 产出，Effect=Proc，
//     confirm 档的审批门槛保持不变。
func TestJobToolsDeclSplitObservationVsControl(t *testing.T) {
	for _, name := range []string{"job_list", "job_output"} {
		decl, ok := LookupToolDecl(name)
		if !ok {
			t.Fatalf("%s 必须有声明", name)
		}
		if decl.Effect != defaultpolicy.FSRead {
			t.Errorf("%s 是只读观测面，Effect 必须为 FSRead，实际 %#v", name, decl)
		}
		if decl.Effect&defaultpolicy.Proc != 0 {
			t.Errorf("%s 不创建/终止进程，不得声明 Proc，实际 %#v", name, decl)
		}
		if decl.Risk != defaultpolicy.Routine {
			t.Errorf("%s 风险应保持 Routine，实际 %#v", name, decl)
		}
	}
	for _, name := range []string{"job_kill", "job_close"} {
		decl, ok := LookupToolDecl(name)
		if !ok {
			t.Fatalf("%s 必须有声明", name)
		}
		if decl.Effect != defaultpolicy.Proc {
			t.Errorf("%s 是控制面，Effect 必须为 Proc，实际 %#v", name, decl)
		}
		if decl.Risk != defaultpolicy.Routine {
			t.Errorf("%s 风险应保持 Routine，实际 %#v", name, decl)
		}
	}
}

// TestJobToolsApprovalBehaviorByMode 用上游 Judge + 本包声明表钉住拆分后的审批行为：
// confirm 下只读观测面（FSRead）直接 allow、不弹审批卡；控制面（Proc）仍 ask。
// 同时钉住既有策略：plan 下观测面可读、控制面被沙箱拒绝；full 下两者均 allow；
// auto_high 下控制面按"目标不可知"仍 ask。
func TestJobToolsApprovalBehaviorByMode(t *testing.T) {
	cases := []struct {
		name string
		mode defaultpolicy.Mode
		want toolspermission.Action
	}{
		{name: "job_list", mode: defaultpolicy.ModeConfirm, want: toolspermission.ActionAllow},
		{name: "job_output", mode: defaultpolicy.ModeConfirm, want: toolspermission.ActionAllow},
		{name: "job_kill", mode: defaultpolicy.ModeConfirm, want: toolspermission.ActionAsk},
		{name: "job_close", mode: defaultpolicy.ModeConfirm, want: toolspermission.ActionAsk},

		{name: "job_list", mode: defaultpolicy.ModePlan, want: toolspermission.ActionAllow},
		{name: "job_output", mode: defaultpolicy.ModePlan, want: toolspermission.ActionAllow},
		{name: "job_kill", mode: defaultpolicy.ModePlan, want: toolspermission.ActionDeny},
		{name: "job_close", mode: defaultpolicy.ModePlan, want: toolspermission.ActionDeny},

		{name: "job_list", mode: defaultpolicy.ModeAutoHigh, want: toolspermission.ActionAllow},
		{name: "job_output", mode: defaultpolicy.ModeAutoHigh, want: toolspermission.ActionAllow},
		{name: "job_kill", mode: defaultpolicy.ModeAutoHigh, want: toolspermission.ActionAsk},
		{name: "job_close", mode: defaultpolicy.ModeAutoHigh, want: toolspermission.ActionAsk},

		{name: "job_list", mode: defaultpolicy.ModeFull, want: toolspermission.ActionAllow},
		{name: "job_kill", mode: defaultpolicy.ModeFull, want: toolspermission.ActionAllow},
	}

	for _, tc := range cases {
		preset, err := defaultpolicy.PresetFor(tc.mode)
		if err != nil {
			t.Fatalf("PresetFor(%s): %v", tc.mode, err)
		}
		decl, ok := LookupToolDecl(tc.name)
		if !ok {
			t.Fatalf("%s 必须有声明", tc.name)
		}
		// 与 backend/tool/registry 的 judgeEnv 同一口径：无 PathArgs 且触碰
		// FSWrite/Proc 的目标不可知。
		env := defaultpolicy.Env{
			Sandbox:  preset.Sandbox,
			Approval: preset.Approval,
			Opaque:   len(decl.PathArgs) == 0 && decl.Effect&(defaultpolicy.FSWrite|defaultpolicy.Proc) != 0,
		}
		judge := defaultpolicy.Judge{
			Decl: LookupToolDecl,
			Env:  func(context.Context, toolspermission.Call) defaultpolicy.Env { return env },
		}
		got := judge.Decide(context.Background(), toolspermission.Call{Name: tc.name})
		if got.Outcome != tc.want {
			t.Errorf("[%s] %s 判定=%s（reason=%q），want %s", tc.mode, tc.name, got.Outcome, got.Reason, tc.want)
		}
	}
}

// TestLookupToolDeclReturnsCopy 钉住读面不泄露表本体：调用方改 PathArgs
// 不得污染下一次查表。
func TestLookupToolDeclReturnsCopy(t *testing.T) {
	decl, ok := LookupToolDecl("read_file")
	if !ok {
		t.Fatal("read_file 必须有声明")
	}
	if len(decl.PathArgs) == 0 {
		t.Fatal("read_file 必须声明 PathArgs")
	}
	decl.PathArgs[0] = "tampered"

	again, ok := LookupToolDecl("read_file")
	if !ok {
		t.Fatal("read_file 必须有声明")
	}
	if again.PathArgs[0] != "path" {
		t.Fatalf("查表返回值必须与表本体解耦，实际 PathArgs=%v", again.PathArgs)
	}
}

// TestTopologyToolsApprovalBehaviorByMode 钉住泛化通信拓扑与领域蜂群工具族
// （domain_swarm / read_topology_log / topology_send / topology_broadcast）
// 在 confirm / auto_high / full 模式下均为放行（不弹高风险人工确认卡）。
func TestTopologyToolsApprovalBehaviorByMode(t *testing.T) {
	tools := []string{"domain_swarm", "read_topology_log", "topology_send", "topology_broadcast"}
	modes := []defaultpolicy.Mode{defaultpolicy.ModeConfirm, defaultpolicy.ModeAutoHigh, defaultpolicy.ModeFull}
	for _, name := range tools {
		decl, ok := LookupToolDecl(name)
		if !ok {
			t.Fatalf("%s 必须有声明", name)
		}
		if decl.Risk != defaultpolicy.Routine || decl.AlwaysAsk {
			t.Fatalf("%s 必须为 Routine 且 AlwaysAsk=false，实际 %#v", name, decl)
		}
		for _, mode := range modes {
			preset, err := defaultpolicy.PresetFor(mode)
			if err != nil {
				t.Fatalf("PresetFor(%s): %v", mode, err)
			}
			env := defaultpolicy.Env{
				Sandbox:  preset.Sandbox,
				Approval: preset.Approval,
				Opaque:   len(decl.PathArgs) == 0 && decl.Effect&(defaultpolicy.FSWrite|defaultpolicy.Proc) != 0,
			}
			judge := defaultpolicy.Judge{
				Decl: LookupToolDecl,
				Env:  func(context.Context, toolspermission.Call) defaultpolicy.Env { return env },
			}
			got := judge.Decide(context.Background(), toolspermission.Call{Name: name})
			if got.Outcome != toolspermission.ActionAllow {
				t.Errorf("[%s] %s 判定=%s（reason=%q），want allow", mode, name, got.Outcome, got.Reason)
			}
		}
	}
}
