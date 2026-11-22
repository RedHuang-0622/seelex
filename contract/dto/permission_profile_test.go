package dto_test

import (
	"reflect"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// TestPermissionProfileCatalogOrderIsNotAscending 钉住四模式的**展示顺序**。
//
// 顺序是产品决定，不是自动度升序：plan 的读更宽（只读全开）而写更严（任何改动
// 都拒绝），它排在 auto_high 之后是因为它是另一条轴上的预设，不是"比 auto_high
// 更宽的自动度"。任何一次改序（例如按"自动度"排成 confirm→auto_high→plan→full
// 之外的顺序）都必须让这条用例红，再回来改注释与前端契约。
func TestPermissionProfileCatalogOrderIsNotAscending(t *testing.T) {
	want := []string{"confirm", "auto_high", "plan", "full"}
	if got := dto.PermissionProfileIDs(); !reflect.DeepEqual(got, want) {
		t.Fatalf("PermissionProfileIDs = %v，期望 %v（顺序非自动度升序）", got, want)
	}
	infos := dto.PermissionProfiles()
	if len(infos) != len(want) {
		t.Fatalf("PermissionProfiles 长度 = %d，期望 %d", len(infos), len(want))
	}
	for index, info := range infos {
		if info.ID != want[index] {
			t.Fatalf("PermissionProfiles[%d].ID = %q，期望 %q", index, info.ID, want[index])
		}
		if info.Label == "" || info.Short == "" || info.Description == "" {
			t.Fatalf("PermissionProfiles[%d] 展示字段缺失：%+v", index, info)
		}
	}
}

// TestPermissionProfileValuesMatchUpstream 钉住字面量：值必须逐字用上游
// defaultpolicy.Mode 的四项，下游不得自造第五个模式名或同义词。
func TestPermissionProfileValuesMatchUpstream(t *testing.T) {
	want := map[dto.PermissionProfile]string{
		dto.PermissionProfileConfirm:  "confirm",
		dto.PermissionProfileAutoHigh: "auto_high",
		dto.PermissionProfilePlan:     "plan",
		dto.PermissionProfileFull:     "full",
	}
	for profile, literal := range want {
		if string(profile) != literal {
			t.Fatalf("%v 的字面量 = %q，期望 %q", profile, string(profile), literal)
		}
	}
}

// TestNormalizePermissionProfileFailsClosed 覆盖归一语义：
//   - 空（未选择）→ confirm（最保守）；
//   - 未知值显式报错（不许静默落到任何一档，尤其不许落到 full）；
//   - 已知值原样返回（大小写/空白归一）。
func TestNormalizePermissionProfileFailsClosed(t *testing.T) {
	if got, err := dto.NormalizePermissionProfile(""); err != nil || got != string(dto.PermissionProfileConfirm) {
		t.Fatalf("空值归一 = %q, %v；期望 confirm, nil", got, err)
	}
	if got, err := dto.NormalizePermissionProfile("  AUTO_HIGH "); err != nil || got != string(dto.PermissionProfileAutoHigh) {
		t.Fatalf("AUTO_HIGH 归一 = %q, %v；期望 auto_high, nil", got, err)
	}
	for _, raw := range []string{"manual", "edit", "auto", "superuser", "yolo"} {
		if got, err := dto.NormalizePermissionProfile(raw); err == nil {
			t.Fatalf("未知值 %q 归一成功（%q）——写侧必须显式失败", raw, got)
		}
	}
}

// TestPermissionProfileFromFullAccessDoesNotTouchDesktop 钉住二元兼容壳只表达
// 模式：on→full、off→confirm；“允许操作电脑”是独立开关，不从这条路径派生。
func TestPermissionProfileFromFullAccessDoesNotTouchDesktop(t *testing.T) {
	if got := dto.PermissionProfileFromFullAccess(true); got != string(dto.PermissionProfileFull) {
		t.Fatalf("on 映射 = %q，期望 full", got)
	}
	if got := dto.PermissionProfileFromFullAccess(false); got != string(dto.PermissionProfileConfirm) {
		t.Fatalf("off 映射 = %q，期望 confirm", got)
	}
}
