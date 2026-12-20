package sessiondapp

import (
	"context"
	"testing"

	toolspermission "github.com/RedHuang-0622/Seele/tools/permission"
	"github.com/RedHuang-0622/Seele/types"

	toolreg "github.com/RedHuang-0622/seelex/backend/tool/registry"
	"github.com/RedHuang-0622/seelex/boot/shared"
)

// TestWorkerRoleAssemblyIsDelegatedTurnFace 钉住 Dot 派工 Worker 的角色装配面：
// 顶层无父、接受 Agent Profile spec、走既有 teammate 装配/被委派执行面（零审批卡、
// 按插件 include 收窄工具）。
func TestWorkerRoleAssemblyIsDelegatedTurnFace(t *testing.T) {
	const workerRole = "worker"
	table, ok := shared.RoleAssemblyFor(workerRole)
	if !ok {
		t.Fatalf("worker 角色未登记到 RoleAssembly（共享角色表缺少 worker）")
	}
	if table.RejectsParent != true || table.TeammateSpec != true || table.TeammateTurnFace != true {
		t.Fatalf("worker 角色装配面不符：%+v", table)
	}
	if table.RequiresParent || table.SubsessionIdentity || table.SubsessionScope {
		t.Fatalf("worker 是顶层会话，不得声明 subsession identity/scope：%+v", table)
	}
}

// TestWorkerRoleResolvesProfileWiring 钉住 --role=worker --spec 能把 Agent Profile
// 的 role_name/plugins/system_prompt/tools_policy 解析成生效 wiring，并能通过
// normalizeSessiond 的顶层参数校验（无父、不把 role_name 当装配 flag）。
func TestWorkerRoleResolvesProfileWiring(t *testing.T) {
	const workerRole = "worker"
	path := writeSpec(t, `{
	  "role_name": "backend-coding",
	  "plugins": ["default"],
	  "worker_plugin": "software-engineering",
	  "system_prompt": "后端工程子代理角色提示词",
	  "tools_policy": "readwrite",
	  "execution": {"surface": "hub", "session_id": "worker-1"}
	}`)
	wiring, err := resolveTeammateWiring(SessiondOptions{
		Version: "test", Role: workerRole, SpecPath: path,
	})
	if err != nil {
		t.Fatalf("resolveTeammateWiring(worker): %v", err)
	}
	if wiring.RoleName != "backend-coding" || wiring.ToolsPolicy != "readwrite" ||
		wiring.WorkerPlugin != "software-engineering" ||
		len(wiring.Plugins) != 1 || wiring.Plugins[0] != "software-engineering" ||
		wiring.SystemPrompt != "后端工程子代理角色提示词" || !wiring.FromSpec {
		t.Fatalf("worker wiring 未按 spec 落地（worker_plugin 应覆盖 profile plugins）：%+v", wiring)
	}
	normalized, err := normalizeSessiond(mergeTeammateWiring(SessiondOptions{
		Version: "test", Role: workerRole, SpecPath: "x.json", SessionID: "worker-1",
	}, wiring))
	if err != nil {
		t.Fatalf("worker 顶层参数校验不应失败：%v", err)
	}
	if normalized.RoleName != "" {
		t.Fatalf("worker 的 role_name 不应合并进装配 flag（会被 session 旗标校验误拒）：%q", normalized.RoleName)
	}
}

// TestWorkerLegacySpecDefaultsPluginToDefault 钉住旧 Worker spec 缺 worker_plugin 时：
// 生效插件是 default，插件面也收成单元素 [default]（不回退到 profile.plugins）。
func TestWorkerLegacySpecDefaultsPluginToDefault(t *testing.T) {
	const workerRole = "worker"
	path := writeSpec(t, `{
	  "role_name": "backend-coding",
	  "plugins": ["software-engineering"],
	  "system_prompt": "旧 Worker 提示词",
	  "tools_policy": "readwrite",
	  "execution": {"surface": "hub", "session_id": "worker-legacy"}
	}`)
	wiring, err := resolveTeammateWiring(SessiondOptions{
		Version: "test", Role: workerRole, SpecPath: path,
	})
	if err != nil {
		t.Fatalf("resolveTeammateWiring(legacy worker): %v", err)
	}
	if wiring.WorkerPlugin != "default" {
		t.Fatalf("旧 spec 缺 worker_plugin 应生效 default，实得 %q", wiring.WorkerPlugin)
	}
	if len(wiring.Plugins) != 1 || wiring.Plugins[0] != "default" {
		t.Fatalf("旧 spec 的 Worker 插件面必须是 [default]，实得 %v", wiring.Plugins)
	}
}

// TestWorkerCannotSwitchPlugin 钉住 Worker 委派面的能力面边界（2026-12-20 用户裁决）：
// switch_plugin / switch_mode 对 Worker 回合 ctx 结构性不可见；skill_activate 可见且
// 可调用（激活范围限定为角色装配插件集合），干活工具仍可见（权限/插件收窄另行生效）。
func TestWorkerCannotSwitchPlugin(t *testing.T) {
	table, ok := shared.RoleAssemblyFor("worker")
	if !ok {
		t.Fatal("worker 角色未登记")
	}
	wiring := TeammateWiring{
		RoleName: "backend-coding", ToolsPolicy: "readwrite",
		Plugins: []string{"software-engineering"}, WorkerPlugin: "software-engineering",
	}
	base := toolspermission.WithSessionID(context.Background(), "s-worker")
	ctx := roleTurnContext(base, "s-worker", wiring, fakeAssembler{}, table)
	tools := make([]types.Tool, 0, 6)
	for _, name := range []string{"switch_plugin", "switch_mode", "skill_activate", "read_file", "bash", "get_time"} {
		tools = append(tools, types.Tool{Type: "function", Function: types.ToolFunction{Name: name}})
	}
	policy := toolreg.NewPolicy(toolreg.PolicyDeps{
		ToolFace: productionGate(t).ToolFaceForContext,
		PluginFace: func(_ context.Context, input []types.Tool) []types.Tool {
			return input
		},
	})
	visible := nameSet(policy.Filter(ctx, tools))
	for _, hidden := range []string{"switch_plugin", "switch_mode"} {
		if visible[hidden] {
			t.Fatalf("Worker 委派面仍看得到 %q：%v", hidden, visibleNames(policy.Filter(ctx, tools)))
		}
	}
	for _, kept := range []string{"skill_activate", "read_file", "bash"} {
		if !visible[kept] {
			t.Fatalf("Worker 委派面必须保留 %q：%v", kept, visibleNames(policy.Filter(ctx, tools)))
		}
	}
}

// TestRoleTurnContextAppliesWorkerDelegatedPlane 钉住 Application 发起的回合
// （后台作业终态续跑 = chat-* 回合）也能拿到 Worker 的权限轴与能力轴：
// 否则续跑会作为普通前台会话开审批卡（挂着 awaiting_approval 躲过 LRU），
// 同时丢掉按插件装配的工具面。
func TestRoleTurnContextAppliesWorkerDelegatedPlane(t *testing.T) {
	table, ok := shared.RoleAssemblyFor("worker")
	if !ok {
		t.Fatal("worker 角色未登记")
	}
	wiring := TeammateWiring{
		RoleName:    "backend-coding",
		ToolsPolicy: "readwrite",
		Plugins:     []string{"software-engineering"},
	}
	base := toolspermission.WithSessionID(context.Background(), "s-worker")
	ctx := roleTurnContext(base, "s-worker", wiring, fakeAssembler{}, table)

	if got := toolreg.RolePluginsFromContext(ctx); len(got) != 1 || got[0] != "software-engineering" {
		t.Fatalf("worker 回合 ctx 丢失插件装配轴：%v", got)
	}
	gate := productionGate(t)
	policy := toolreg.NewPolicy(toolreg.PolicyDeps{
		ToolFace: gate.ToolFaceForContext,
		PluginFace: func(_ context.Context, tools []types.Tool) []types.Tool {
			return tools
		},
	})
	visible := nameSet(policy.Filter(ctx, teammateFaceTools()))
	if visible["switch_plugin"] {
		t.Fatalf("worker 回合 ctx 未被判为被委派面：switch_plugin 仍可见（%v）", visibleNames(policy.Filter(ctx, teammateFaceTools())))
	}
	plain := nameSet(policy.Filter(base, teammateFaceTools()))
	if !plain["switch_plugin"] {
		t.Fatal("阴性对照失败：普通会话不该隐藏 switch_plugin")
	}
}
