package e2e

import (
	"reflect"
	"sort"
	"testing"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/boot/shared"
)

// sessiond_role_assembly_gate_test.go —— 角色装配表与协议方法面的契约门禁（M1）。
//
// 三条判据：
//
//  1. 表与协议常量逐字一致：每张表的 Methods 必须 ⊆ 宿主协议方法全集，
//     且三张表的并集 = 全集（不许有方法变成任何角色都不可达）。
//  2. M1 基线：三张表都声明全集——查表不改变行为。裁剪发生在 M5/M6，
//     届时必须**显式**改本断言（改成逐角色期望集），不得静默放宽。
//  3. 表字段不许有死字段：每个字段至少被一张表非零使用，否则删字段。

// sessiondProtocolMethods 是宿主调用面的协议方法全集，逐个引用 apphub 常量
// （不抄字面量）：表里存字符串，判据钉在常量上，常量改名即红。
func sessiondProtocolMethods() []string {
	return []string{
		apphub.UnitMethodSessionSnapshot, apphub.UnitMethodSessionHistory,
		apphub.UnitMethodSessionInputIndex, apphub.UnitMethodSessionEvents,
		apphub.UnitMethodGoalPause, apphub.UnitMethodGoalContinue,
		apphub.UnitMethodToolRecordBoard, apphub.UnitMethodReferenceResult, apphub.UnitMethodRoleSessionRead,
		apphub.UnitMethodAccountList, apphub.UnitMethodAccountSelect, apphub.UnitMethodAccountBalance,
		apphub.UnitMethodWorkspaceRead,
		apphub.UnitMethodQueueReorder, apphub.UnitMethodQueueRecall, apphub.UnitMethodQueueCommit, apphub.UnitMethodMessageEdit,
		apphub.UnitMethodHistorySearch, apphub.UnitMethodPromptOptimize,
		apphub.UnitMethodConversationView, apphub.UnitMethodConversationChat, apphub.UnitMethodConversationRecover,
		apphub.UnitMethodPolicyRead, apphub.UnitMethodPolicyWrite,
		apphub.UnitMethodWorkspaceWrite, apphub.UnitMethodMediaAttach, apphub.UnitMethodMediaResolve,
		apphub.UnitMethodMediaRead, apphub.UnitMethodMediaAttachDocument,
		apphub.UnitMethodMediaResolveDocument, apphub.UnitMethodMediaReadDocument,
		apphub.UnitMethodWorkItemBoard, apphub.UnitMethodWorkItemWrite,
		apphub.UnitMethodScheduleList, apphub.UnitMethodScheduleEdit,
		apphub.UnitMethodAccountDetails, apphub.UnitMethodAccountUpsert,
		apphub.UnitMethodAccountDelete, apphub.UnitMethodAccountWindow,
		apphub.UnitMethodSessionFork, apphub.UnitMethodSessionDelete,
		apphub.UnitMethodSessionArchive, apphub.UnitMethodSessionMeta,
		apphub.UnitMethodSettingsApply, apphub.UnitMethodSettingsSnapshot,
		apphub.UnitMethodBrowserAction,
	}
}

func sortedCopy(in []string) []string {
	out := append([]string(nil), in...)
	sort.Strings(out)
	return out
}

func TestHostInvocationsMatchRoleAssemblyTable(t *testing.T) {
	protocol := sortedCopy(sessiondProtocolMethods())
	roles := shared.RoleAssemblyRoles()
	if len(roles) == 0 {
		t.Fatalf("boot/shared 没有登记任何角色装配表")
	}
	union := map[string]struct{}{}
	for _, role := range roles {
		table, ok := shared.RoleAssemblyFor(role)
		if !ok {
			t.Fatalf("角色 %q 查不到装配表（RoleAssemblyRoles 与 RoleAssemblyFor 不一致）", role)
		}
		if table.Role != role {
			t.Errorf("角色 %q 的装配表 Role 字段是 %q：查表键必须与表自述一致", role, table.Role)
		}
		declared := sortedCopy(table.Methods)
		if len(declared) == 0 {
			t.Errorf("角色 %q 的装配表没有声明任何调用面方法", role)
		}
		// 判据 1a：不得声明协议之外的方法。
		known := map[string]struct{}{}
		for _, method := range protocol {
			known[method] = struct{}{}
		}
		for _, method := range declared {
			if _, ok := known[method]; !ok {
				t.Errorf("角色 %q 声明了协议之外的方法 %q（application/hub 没有这个 UnitMethod 常量）", role, method)
			}
			union[method] = struct{}{}
		}
		// 判据 2（M5 起逐角色精确期望集）：
		// - session / subsession：保持协议全集；
		// - dot-session：按 plan §2.4.6 Q2 取证结果，仅保留必需方法，其余显式 NotProvided。
		wantMethods := protocol
		if role == shared.SessiondRoleDotSession {
			wantMethods = sortedCopy([]string{
				"account.balance", "account.delete", "account.details", "account.list", "account.upsert", "account.window",
				"conversation.chat", "conversation.recover", "conversation.view",
				"history.search",
				"media.attach", "media.attach_document", "media.read", "media.read_document", "media.resolve", "media.resolve_document",
				"policy.read", "policy.write",
				"prompt.optimize",
				"queue.recall", "queue.reorder", "queue.commit",
				"session.delete", "session.edit_and_fork", "session.events", "session.history",
				"session.input_index", "session.snapshot",
				"settings.apply", "settings.snapshot",
				"tool_record.board",
				"workspace.read",
			})
		}
		if !reflect.DeepEqual(declared, wantMethods) {
			t.Errorf("角色 %q 的调用面方法集与期望集不同：\n声明=%v\n期望=%v",
				role, declared, wantMethods)
		}
	}
	// 判据 1b：并集必须覆盖全集（不许有方法变成任何角色都不可达）。
	for _, method := range protocol {
		if _, ok := union[method]; !ok {
			t.Errorf("协议方法 %q 不被任何角色装配表声明：它会变成永远不可达的死方法", method)
		}
	}
	if got := shared.ProtocolInvokeMethods(); !reflect.DeepEqual(sortedCopy(got), protocol) {
		t.Errorf("ProtocolInvokeMethods()=%v 与协议全集 %v 不一致", got, protocol)
	}
}

// TestRoleAssemblyFieldsAreAllUsed 是反孤立门禁：装配表的每个字段至少被一张表
// 非零使用，否则删字段（不留"看起来有、其实没人用"的死字段）。
func TestRoleAssemblyFieldsAreAllUsed(t *testing.T) {
	roles := shared.RoleAssemblyRoles()
	tables := make([]shared.RoleAssembly, 0, len(roles))
	for _, role := range roles {
		table, ok := shared.RoleAssemblyFor(role)
		if !ok {
			t.Fatalf("角色 %q 查不到装配表", role)
		}
		tables = append(tables, table)
	}
	typ := reflect.TypeOf(shared.RoleAssembly{})
	for i := 0; i < typ.NumField(); i++ {
		field := typ.Field(i)
		used := false
		for _, table := range tables {
			value := reflect.ValueOf(table).Field(i)
			switch value.Kind() {
			case reflect.Bool:
				used = used || value.Bool()
			case reflect.String:
				used = used || value.String() != ""
			case reflect.Slice:
				used = used || value.Len() > 0
			default:
				t.Fatalf("字段 %s 的类型 %s 没有判据：请扩展本门禁", field.Name, value.Kind())
			}
		}
		if !used {
			t.Errorf("装配表字段 %s 没有任何角色非零使用：删掉它，或让真正需要的角色登记它", field.Name)
		}
	}
}
