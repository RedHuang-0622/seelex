package integration

import (
	"context"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// session_permission_profile_test.go — 主会话权限模式（profile）在 application 层的
// 验收：选择归属会话单元、投影按会话读取、非法值报错不改模式、旧全权兼容壳等价映射、
// 「允许操作电脑」是独立开关。
//
// 迁移说明：原先读 `permissionProfileForSession` / `fullAccessForSession` 两个未导出
// 转发方法。它们的唯一消费者就是运行时投影（view 协调器的 CurrentPermissionProfile /
// CurrentAllowDesktop / CurrentFullAccess），所以这里改读 CollectRuntimeProjectionFor
// 的字段——同一判据、同一来源。

// projectedProfile 返回指定会话的运行时投影里生效的权限模式。
func projectedProfile(t *testing.T, service *legacyTestService, sessionID string) string {
	t.Helper()
	return service.components.view.CollectRuntimeProjectionFor(context.Background(), sessionID).Runtime.PermissionProfile
}

// projectedFullAccess 返回指定会话的运行时投影里生效的全权派生位。
func projectedFullAccess(t *testing.T, service *legacyTestService, sessionID string) bool {
	t.Helper()
	return service.components.view.CollectRuntimeProjectionFor(context.Background(), sessionID).Runtime.FullAccess
}

// projectedAllowDesktop 返回指定会话的运行时投影里「允许操作电脑」开关。
func projectedAllowDesktop(t *testing.T, service *legacyTestService, sessionID string) bool {
	t.Helper()
	return service.components.view.CollectRuntimeProjectionFor(context.Background(), sessionID).Runtime.AllowDesktop
}

// projectedAllowNet 返回指定会话的运行时投影里「允许联网」开关。
func projectedAllowNet(t *testing.T, service *legacyTestService, sessionID string) bool {
	t.Helper()
	return service.components.view.CollectRuntimeProjectionFor(context.Background(), sessionID).Runtime.AllowNet
}

// TestPermissionProfileOwnershipPerSession：模式选择归属进 SessionUnit——每个会话保存
// 自己的模式，切换/新建后互不覆盖；未选择会话回退进程默认模式。
func TestPermissionProfileOwnershipPerSession(t *testing.T) {
	service := newLegacyTestService(t, &fakeEngine{})
	sessionA := viewSnapshot(t, service.components.frontendSnapshot).Session.ID

	effective, _, err := service.components.policyApplication.SetPermissionProfile(string(dto.PermissionProfileAutoHigh))
	if err != nil {
		t.Fatalf("SetPermissionProfile(auto_high): %v", err)
	}
	if effective != string(dto.PermissionProfileAutoHigh) {
		t.Fatalf("SetPermissionProfile(auto_high) = %q, want auto_high", effective)
	}
	if unit := service.sessions.Unit(sessionA); unit == nil {
		t.Fatal("session A unit missing")
	} else if profile, ok := unit.PermissionProfile(); !ok || profile != string(dto.PermissionProfileAutoHigh) {
		t.Fatalf("session A profile not owned by unit: profile=%q ok=%v", profile, ok)
	}
	if got := projectedProfile(t, service, sessionA); got != string(dto.PermissionProfileAutoHigh) {
		t.Fatalf("projected profile(A) = %q, want auto_high", got)
	}
	if projectedFullAccess(t, service, sessionA) {
		t.Fatal("auto_high 不得被当成旧全权（full_access 应为 false）")
	}

	if err := service.components.sessionDrafts.entry.Begin(); err != nil {
		t.Fatalf("BeginNewSession: %v", err)
	}
	draftID := viewSnapshot(t, service.components.frontendSnapshot).Session.ID
	if unit := service.sessions.Unit(draftID); unit == nil {
		t.Fatal("draft unit missing")
	} else if _, ok := unit.PermissionProfile(); ok {
		t.Fatal("draft must start without a profile choice")
	}
	// 未选择的草稿回退进程默认（confirm），不继承 A 的 auto_high。
	if got := projectedProfile(t, service, draftID); got != string(dto.PermissionProfileConfirm) {
		t.Fatalf("unset draft profile = %q, want confirm（进程默认）", got)
	}
	if got := projectedProfile(t, service, sessionA); got != string(dto.PermissionProfileAutoHigh) {
		t.Fatalf("A's profile must survive BeginNewSession: %q", got)
	}
}

// TestPermissionProfileProjectionPerSession：运行时投影按会话读取生效模式（view 协调器
// 经 CurrentPermissionProfile 注入），并携带四模式目录供前端渲染列表。
func TestPermissionProfileProjectionPerSession(t *testing.T) {
	service := newLegacyTestService(t, &fakeEngine{})
	sessionA := viewSnapshot(t, service.components.frontendSnapshot).Session.ID
	if _, _, err := service.components.policyApplication.SetPermissionProfile(string(dto.PermissionProfilePlan)); err != nil {
		t.Fatalf("SetPermissionProfile(plan): %v", err)
	}
	if err := service.components.sessionDrafts.entry.Begin(); err != nil {
		t.Fatalf("BeginNewSession: %v", err)
	}
	draftID := viewSnapshot(t, service.components.frontendSnapshot).Session.ID

	projectionA := service.components.view.CollectRuntimeProjectionFor(context.Background(), sessionA)
	if projectionA.Runtime.PermissionProfile != string(dto.PermissionProfilePlan) {
		t.Fatalf("projection of A profile = %q, want plan", projectionA.Runtime.PermissionProfile)
	}
	if len(projectionA.Runtime.PermissionProfiles) == 0 {
		t.Fatal("projection must carry the profile catalog for the frontend list")
	}
	projectionDraft := service.components.view.CollectRuntimeProjectionFor(context.Background(), draftID)
	if projectionDraft.Runtime.PermissionProfile != string(dto.PermissionProfileConfirm) {
		t.Fatalf("projection of unset draft profile = %q, want process default confirm", projectionDraft.Runtime.PermissionProfile)
	}
}

// TestSetPermissionProfileForCreatesRoutedSessionUnit covers the split-host path:
// the hub may set a profile before the sessiond application has activated that
// session. The write must still create the routed unit and update the gate.
func TestSetPermissionProfileForCreatesRoutedSessionUnit(t *testing.T) {
	service := newLegacyTestService(t, &fakeEngine{})
	effective, foldedFrom, err := service.components.policyApplication.SetPermissionProfileFor("session-route", string(dto.PermissionProfileAutoHigh))
	if err != nil {
		t.Fatalf("SetPermissionProfileFor(auto_high): %v", err)
	}
	if effective != string(dto.PermissionProfileAutoHigh) || foldedFrom != "" {
		t.Fatalf("effective profile = %q, folded = %q, want auto_high/\"\"", effective, foldedFrom)
	}
	if got := service.permissionProfileForSession("session-route"); got != string(dto.PermissionProfileAutoHigh) {
		t.Fatalf("routed session profile = %q, want auto_high", got)
	}
}

// TestSetPermissionProfileRejectsUnknown：非法模式 id 报错且**不改变**当前模式。
func TestSetPermissionProfileRejectsUnknown(t *testing.T) {
	service := newLegacyTestService(t, &fakeEngine{})
	sessionA := viewSnapshot(t, service.components.frontendSnapshot).Session.ID
	if _, _, err := service.components.policyApplication.SetPermissionProfile(string(dto.PermissionProfileFull)); err != nil {
		t.Fatalf("SetPermissionProfile(full): %v", err)
	}
	if _, _, err := service.components.policyApplication.SetPermissionProfile("superuser"); err == nil {
		t.Fatal("未知模式应当报错")
	}
	if got := projectedProfile(t, service, sessionA); got != string(dto.PermissionProfileFull) {
		t.Fatalf("非法值不得改变当前模式：got %q, want full", got)
	}
}

// TestSetFullAccessCompatMapsToProfile：旧全权开关是模式的兼容壳（true ⇔ full，
// false ⇔ confirm），且投影同步 full_access 派生位；它**不**顺手打开桌面开关。
func TestSetFullAccessCompatMapsToProfile(t *testing.T) {
	service := newLegacyTestService(t, &fakeEngine{})
	sessionA := viewSnapshot(t, service.components.frontendSnapshot).Session.ID

	if enabled, err := service.components.policyApplication.SetFullAccess(true); err != nil || !enabled {
		t.Fatal("SetFullAccess(true) 应返回 true（full 模式生效）")
	}
	if got := projectedProfile(t, service, sessionA); got != string(dto.PermissionProfileFull) {
		t.Fatalf("SetFullAccess(true) 后模式 = %q, want full", got)
	}
	if !projectedFullAccess(t, service, sessionA) {
		t.Fatal("full 模式应派生 full_access=true")
	}
	if projectedAllowDesktop(t, service, sessionA) {
		t.Fatal("SetFullAccess(true) 不得顺手打开「允许操作电脑」")
	}
	projection := service.components.view.CollectRuntimeProjectionFor(context.Background(), sessionA)
	if !projection.Runtime.FullAccess || projection.Runtime.PermissionProfile != string(dto.PermissionProfileFull) {
		t.Fatalf("投影 = full_access:%v profile:%q, want true/full",
			projection.Runtime.FullAccess, projection.Runtime.PermissionProfile)
	}

	if enabled, err := service.components.policyApplication.SetFullAccess(false); err != nil || enabled {
		t.Fatal("SetFullAccess(false) 应返回 false（confirm 模式）")
	}
	if got := projectedProfile(t, service, sessionA); got != string(dto.PermissionProfileConfirm) {
		t.Fatalf("SetFullAccess(false) 后模式 = %q, want confirm", got)
	}
}

// TestRuntimeStateProjectsAllowNet：「允许联网」开关按会话投影进运行时快照
// （RuntimeState.AllowNet → wire `allow_net`），与模式互不覆盖，且默认 false。
//
// 关键场景：会话**从未显式选过模式**（新会话回退进程默认 confirm）时，开关也必须真的
// 生效并投影——如果开关写槽后读面仍按"模式是否选过"判断 ok，用户看到的就是"点了开
// 还是关"，后续 chat 起点同步执行门还会把 runtime 里的 true 改回 false。
func TestRuntimeStateProjectsAllowNet(t *testing.T) {
	service := newLegacyTestService(t, &fakeEngine{})
	sessionA := viewSnapshot(t, service.components.frontendSnapshot).Session.ID
	if projectedAllowNet(t, service, sessionA) {
		t.Fatal("联网开关默认必须是 false")
	}
	if enabled, err := service.components.policyApplication.SetAllowNet(true); err != nil || !enabled {
		t.Fatalf("SetAllowNet(true) = %v, %v", enabled, err)
	}
	if !projectedAllowNet(t, service, sessionA) {
		t.Fatal("联网开关开启后运行时投影应为 true")
	}
	if got := projectedProfile(t, service, sessionA); got != string(dto.PermissionProfileConfirm) {
		t.Fatalf("联网开关不得改变模式：%q", got)
	}
	if projectedAllowDesktop(t, service, sessionA) {
		t.Fatal("联网开关不得顺手动「允许操作电脑」")
	}
	// 再切模式后开关仍是 true（读面不能因为换模式丢值）。
	if _, _, err := service.components.policyApplication.SetPermissionProfile(string(dto.PermissionProfileFull)); err != nil {
		t.Fatalf("SetPermissionProfile(full): %v", err)
	}
	if !projectedAllowNet(t, service, sessionA) {
		t.Fatal("切模式不得丢掉已开启的联网开关")
	}
	if _, err := service.components.policyApplication.SetAllowNet(false); err != nil {
		t.Fatalf("SetAllowNet(false): %v", err)
	}
	if projectedAllowNet(t, service, sessionA) {
		t.Fatal("联网开关关闭后投影应为 false")
	}
}

// TestSetAllowDesktopIsIndependentSwitch：「允许操作电脑」按会话投影，与模式互不覆盖，
// 且默认 false。
func TestSetAllowDesktopIsIndependentSwitch(t *testing.T) {
	service := newLegacyTestService(t, &fakeEngine{})
	sessionA := viewSnapshot(t, service.components.frontendSnapshot).Session.ID
	if projectedAllowDesktop(t, service, sessionA) {
		t.Fatal("桌面开关默认必须是 false")
	}
	if _, _, err := service.components.policyApplication.SetPermissionProfile(string(dto.PermissionProfileFull)); err != nil {
		t.Fatalf("SetPermissionProfile(full): %v", err)
	}
	if projectedAllowDesktop(t, service, sessionA) {
		t.Fatal("切到 full 模式不得自动打开桌面开关")
	}
	if enabled, err := service.components.policyApplication.SetAllowDesktop(true); err != nil || !enabled {
		t.Fatalf("SetAllowDesktop(true) = %v, %v", enabled, err)
	}
	if !projectedAllowDesktop(t, service, sessionA) {
		t.Fatal("桌面开关开启后投影应为 true")
	}
	if got := projectedProfile(t, service, sessionA); got != string(dto.PermissionProfileFull) {
		t.Fatalf("桌面开关不得改变模式：%q", got)
	}
}
