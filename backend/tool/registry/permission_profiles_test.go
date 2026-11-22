package registry

// permission_profiles_test.go — 权限模式**词表与写入校验**的收敛版（权限 v2 M3）。
//
// 旧的"档位阶梯 = 判定矩阵"用例已按 docs/arch/permission-model-v2.md §4.3 删除：
// 判定不再读档位向量，而是四模式展开的两旋钮（矩阵见 permission_judge_test.go 的
// TestJudgeMatrixMainPlane）。
//
// 这里还剩三件与判定矩阵无关、且长期成立的事实：
//   - 四模式目录（id 序 + 展示字段）是前端渲染的唯一来源，顺序**非自动度升序**；
//   - 写入侧拒绝未知模式且不改变当前值（绝不把一次拼错静默落成 confirm/full）；
//   - 「允许操作电脑」是独立开关，默认 false。

import (
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// TestProfileCatalogMirrorsDTO 钉住四模式目录（id 序 + 标签齐全），前端按它渲染列表。
func TestProfileCatalogMirrorsDTO(t *testing.T) {
	profiles := dto.PermissionProfiles()
	want := []string{
		string(dto.PermissionProfileConfirm),
		string(dto.PermissionProfileAutoHigh),
		string(dto.PermissionProfilePlan),
		string(dto.PermissionProfileFull),
	}
	if len(profiles) != len(want) {
		t.Fatalf("模式数量 = %d, want %d", len(profiles), len(want))
	}
	for index, info := range profiles {
		if info.ID != want[index] {
			t.Fatalf("模式[%d] = %q, want %q（顺序非自动度升序）", index, info.ID, want[index])
		}
		if info.Label == "" || info.Short == "" || info.Description == "" {
			t.Fatalf("模式 %q 的展示字段不完整：%+v", info.ID, info)
		}
	}
}

// TestSetPermissionProfileRejectsUnknown 钉住写入侧校验：非法模式报错且不改变当前值。
func TestSetPermissionProfileRejectsUnknown(t *testing.T) {
	state := &PermissionGate{}
	if err := state.SetPermissionProfileFor("s1", "superuser"); err == nil {
		t.Fatal("未知模式应当报错")
	}
	if got := state.PermissionProfileFor("s1"); got != string(dto.PermissionProfileConfirm) {
		t.Fatalf("非法模式写入后当前值 = %q, want confirm（不被改变）", got)
	}
	// 旧档位值不再被判定门接受（写入侧只写 profile；旧值由上层折算）。
	if err := state.SetPermissionProfileFor("s1", dto.PermissionTierAuto); err == nil {
		t.Fatal("旧档位值不得直接写入判定门（上层必须先折算）")
	}
	if err := state.SetPermissionProfileFor("s1", string(dto.PermissionProfileAutoHigh)); err != nil {
		t.Fatalf("合法模式写入失败: %v", err)
	}
	if got := state.PermissionProfileFor("s1"); got != string(dto.PermissionProfileAutoHigh) {
		t.Fatalf("写入 auto_high 后当前值 = %q", got)
	}
}

// TestAllowDesktopDefaultsOffAndIsPerSession：「允许操作电脑」按会话读，默认 false，
// 与模式互不覆盖。
func TestAllowDesktopDefaultsOffAndIsPerSession(t *testing.T) {
	state := &PermissionGate{}
	if state.AllowDesktopForSession("s1") {
		t.Fatal("桌面开关默认必须是 false")
	}
	if state.allowDesktop("s1") {
		t.Fatal("judgePolicy 的桌面读面默认必须是 false（fail-closed）")
	}
	state.SetAllowDesktopFor("s1", true)
	if !state.AllowDesktopForSession("s1") || !state.allowDesktop("s1") {
		t.Fatal("写入 true 后桌面开关应为 true")
	}
	if state.AllowDesktopForSession("s2") {
		t.Fatal("桌面开关不得跨会话泄漏")
	}
	if got := state.PermissionProfileFor("s1"); got != string(dto.PermissionProfileConfirm) {
		t.Fatalf("桌面开关不得改变模式：%q", got)
	}
}

// TestFullAccessCompatWritesProfilesOnly 钉住兼容壳：true→full / false→confirm，
// 且不写桌面开关。
func TestFullAccessCompatWritesProfilesOnly(t *testing.T) {
	state := &PermissionGate{}
	state.SetFullAccessFor("s1", true)
	if got := state.PermissionProfileFor("s1"); got != string(dto.PermissionProfileFull) {
		t.Fatalf("SetFullAccessFor(true) 后模式 = %q, want full", got)
	}
	if state.AllowDesktopForSession("s1") {
		t.Fatal("SetFullAccessFor 不得打开桌面开关")
	}
	state.SetFullAccessFor("s1", false)
	if got := state.PermissionProfileFor("s1"); got != string(dto.PermissionProfileConfirm) {
		t.Fatalf("SetFullAccessFor(false) 后模式 = %q, want confirm", got)
	}
}
