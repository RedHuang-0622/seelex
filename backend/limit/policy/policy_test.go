package policy

import (
	"testing"

	frameworktools "github.com/RedHuang-0622/Seele/tools"
	toolspermission "github.com/RedHuang-0622/Seele/tools/permission"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// TestGroupTableShape 把**路由组表本体**钉住：组名、位、默认动作、顺序。
//
// 为什么这条必须存在：这张表就是安全边界（谁能路由到哪一族）。它从
// seelebridge/tools 归位时逐字节未改（见 m2-record.md 的 M2-C4 证据），
// 之后任何"顺手加一组/改一个位"都必须在用例里显式表态。
//
// 顺序也是判据：路由是 LMRW（最后匹配胜出），窄组必须排在会匹配同名工具的宽组之后。
func TestGroupTableShape(t *testing.T) {
	type want struct {
		name    string
		mode    uint8
		action  toolspermission.Action
		firstMa string // 该组的第一条 Match 模式（顺序也是口径）
	}
	cases := []want{
		{GroupRO, BitRead, toolspermission.ActionAllow, "read_file"},
		{GroupRW, BitRead | BitWrite, toolspermission.ActionAllow, "write_file"},
		{GroupRWSession, BitRead | BitWrite, toolspermission.ActionAllow, "compact_context"},
		{GroupRWDesktop, BitRead | BitWrite, toolspermission.ActionAsk, "computer_click"},
		// ctl 组的默认动作是 allow：叫停/挂起/派生对**root**是放行的（员工与子代理
		// 在授权表里 ctl 位 = 0，所以它们仍然进不来）——这是迁移前的既有口径。
		{GroupCTL, BitExecute, toolspermission.ActionAllow, "task_complete"},
		// sched（2026-11-22）：定时任务运维的**窄组**。位取 x（能执行这一类运维
		// 动作），默认 allow（授权者在位即免审批）；放在 ctl 之后、adm 之前——LMRW
		// 下窄组必须排在会匹配同名工具的宽组之后。它只承载 scheduled_task_manage，
		// 不放宽 ctl（subagents_dispatch / team_* / im_send 仍只属 ctl）。
		{GroupSched, BitExecute, toolspermission.ActionAllow, "scheduled_task_manage"},
		// M3/M4 新增窄组 agent_manage：管理 Agent Profile 目录（agent_list/get/create/update/delete），
		// 与 ctl 分离，子代理整族不可见。
		{GroupAgentManage, BitExecute, toolspermission.ActionAllow, "agent_list"},
		{GroupADM, BitAll, toolspermission.ActionAsk, "switch_plugin"},
		{GroupBash, BitExecute, toolspermission.ActionAllow, "bash"},
	}
	groups := DefaultPermissionGroupList()
	if len(groups) != len(cases) {
		t.Fatalf("路由组数 = %d，want %d（新增一组必须同时改这里说明理由）", len(groups), len(cases))
	}
	for index, expect := range cases {
		got := groups[index]
		if got.Name != expect.name {
			t.Fatalf("第 %d 组 = %q，want %q（顺序即语义）", index, got.Name, expect.name)
		}
		if got.Mode != expect.mode {
			t.Errorf("组 %s 的位 = %d，want %d", got.Name, got.Mode, expect.mode)
		}
		if got.Default != expect.action {
			t.Errorf("组 %s 的默认动作 = %q，want %q", got.Name, got.Default, expect.action)
		}
		if len(got.Match) == 0 || got.Match[0] != expect.firstMa {
			t.Errorf("组 %s 的第一条模式 = %v，want 首条 %q", got.Name, got.Match, expect.firstMa)
		}
	}
}

// TestLegacyTierMappingIsSingleSource 钉住"旧档位→四模式的映射只有一份"：
// 权限 v2 M3 起档位目录已删除，本包只保留映射（profile_migrate.go）——四旧值逐条
// 对应上游 Mode，未知值不给默认。
func TestLegacyTierMappingIsSingleSource(t *testing.T) {
	cases := map[string]string{
		dto.PermissionTierManual: string(dto.PermissionProfileConfirm),
		dto.PermissionTierEdit:   string(dto.PermissionProfileAutoHigh),
		dto.PermissionTierAuto:   string(dto.PermissionProfileAutoHigh),
		dto.PermissionTierFull:   string(dto.PermissionProfileFull),
	}
	for legacy, want := range cases {
		got, ok := ProfileForLegacyTier(legacy)
		if !ok || got != want {
			t.Fatalf("ProfileForLegacyTier(%q) = %q, %v；want %q, true", legacy, got, ok, want)
		}
	}
	if got, ok := ProfileForLegacyTier("superuser"); ok {
		t.Fatalf("未知档位 %q 映射成功（%q）——必须 ok=false 交给调用方 fail-closed", "superuser", got)
	}

	// ResolveProfileValue：空 → confirm；四模式原样；旧值折算；未知 false。
	if got, ok := ResolveProfileValue("  "); !ok || got != string(dto.PermissionProfileConfirm) {
		t.Fatalf("空值 = %q, %v；want confirm, true", got, ok)
	}
	if got, ok := ResolveProfileValue(" PLAN "); !ok || got != string(dto.PermissionProfilePlan) {
		t.Fatalf("PLAN = %q, %v；want plan, true", got, ok)
	}
	if got, ok := ResolveProfileValue(dto.PermissionTierAuto); !ok || got != string(dto.PermissionProfileAutoHigh) {
		t.Fatalf("legacy auto = %q, %v；want auto_high, true", got, ok)
	}
	if _, ok := ResolveProfileValue("superuser"); ok {
		t.Fatal("未知值不得被静默接受")
	}
}

// TestDeclaredToolMetaNeverGuesses 钉住"派生不出来就不猜"：
// 未分封的名字返回零值簇属（框架退回名字路由），不是"猜一个组"。
func TestDeclaredToolMetaNeverGuesses(t *testing.T) {
	declared := DeclaredToolMeta("read_file")
	if len(declared.Groups) != 1 || declared.Groups[0] != GroupRO {
		t.Fatalf("read_file 的簇属 = %+v，want 命中 %s", declared, GroupRO)
	}
	if declared.Kind != frameworktools.ToolKindRead {
		t.Errorf("read_file 的 Kind = %q，want read", declared.Kind)
	}
	unknown := DeclaredToolMeta("mcp__third_party__tool")
	if len(unknown.Groups) != 0 || unknown.Kind != "" || unknown.Resource != "" {
		t.Fatalf("未分封工具的簇属 = %+v，want 零值（不猜）", unknown)
	}
}
