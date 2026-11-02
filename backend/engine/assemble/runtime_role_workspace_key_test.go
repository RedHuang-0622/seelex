package assemble

import (
	"context"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// TestRoleSessionCarriesMainSessionWorkspaceKey 钉住角色（teammate）会话的落盘键：
//
// 角色会话是「一个 Work Item 一个 Session」的独立会话号，落盘时 framework
// DurableHistory 需要一个**确定的** workspace 键。此前角色引擎的历史构造器
// （newPreparedHistory）不注入 resolver，DurableHistory.workspace() 于是回退到
// Router 的**活跃写作用域**——也就是用户此刻在看哪个项目。teammate 回合跑在别的
// 视图/草稿会话时（活跃作用域 = 空项目），它的历史就被写进默认项目格：会话目录
// 因此在默认项目里凭空长出一行，左栏显示成「未关联会话」，且 ID 一看就是
// "别的会话下的子代理"（<main>-<team>-<role>-wi-<item>）。
//
// 判据：角色会话的键在开会话那一刻就钉成主会话的项目，之后不随视图漂移。
func TestRoleSessionCarriesMainSessionWorkspaceKey(t *testing.T) {
	runtime, _, _ := newRoleTurnRuntime(t)
	defer runtime.Shutdown()
	runtime.SetSessionWorkspace("sess-main", "project-main")
	// 视图此刻停在"任务会话"（没有项目）：活跃写作用域为空。
	if router := runtime.HistoryRouter(); router != nil {
		router.SetWorkspace("")
	}

	if _, err := runtime.runRoleRound(context.Background(), runtime.employeeSpec(
		"sess-main", "impl", "role-impl", dto.ToolPolicyReadWrite,
		"本轮工作正文：把横排记录改成竖排",
	)); err != nil {
		t.Fatalf("runRoleRound: %v", err)
	}

	if got := runtime.sessionWorkspaceID("role-impl"); got != "project-main" {
		t.Fatalf("角色会话落盘键 = %q, want %q（回退活跃作用域会把历史写进默认项目，"+
			"左栏随即多出一行「未关联会话」）", got, "project-main")
	}
}

// TestRoleSessionKeepsEmptyKeyWhenMainUnbound 反向判据：主会话本身没有项目
// （真正的任务会话）时，角色会话也不得凭空造一个项目键。
func TestRoleSessionKeepsEmptyKeyWhenMainUnbound(t *testing.T) {
	runtime, _, _ := newRoleTurnRuntime(t)
	defer runtime.Shutdown()
	if router := runtime.HistoryRouter(); router != nil {
		router.SetWorkspace("project-stale-view")
	}

	if _, err := runtime.runRoleRound(context.Background(), runtime.employeeSpec(
		"sess-main", "impl", "role-impl", dto.ToolPolicyReadWrite, "做一件事",
	)); err != nil {
		t.Fatalf("runRoleRound: %v", err)
	}

	if got := runtime.sessionWorkspaceID("role-impl"); got != "" {
		t.Fatalf("主会话未绑定项目时角色会话键 = %q, want 空（不得回退到 %q）",
			got, "project-stale-view")
	}
}
