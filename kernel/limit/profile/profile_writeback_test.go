package profile

// profile_writeback_test.go —— 权限 v2 S5：旧档位的一次性写回。
//
// 判据（docs/arch/permission-model-v2.md §4.1 S5）：
//   - 会话里只有 legacy `permission_tier` 时，恢复一次即写回 profile；
//   - 已经是四模式的会话**不产生任何写入**（迁移只发生一次，不是每次恢复都写盘）；
//   - 映射失败/未知值不得写回（fail-closed 到 confirm 只发生在内存态，不覆盖用户数据）。

import (
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

type writeBackStore struct {
	stored string
	writes []string
}

func (s *writeBackStore) SessionPermissionProfile(string) (string, error) { return s.stored, nil }
func (s *writeBackStore) SessionPermissionAllowDesktop(string) (bool, error) {
	return false, nil
}
func (s *writeBackStore) SetSessionPermissionProfile(_, value string) error {
	s.stored = value
	s.writes = append(s.writes, value)
	return nil
}
func (s *writeBackStore) SetSessionPermissionAllowDesktop(string, bool) error { return nil }
func (s *writeBackStore) SessionPermissionAllowNet(string) (bool, error)      { return false, nil }
func (s *writeBackStore) SetSessionPermissionAllowNet(string, bool) error     { return nil }

// testLegacyMap 是测试替身：生产环境注入的是 policy.ProfileForLegacyTier
// （内部调上游 MigrateLegacyTier），kernel 不反向依赖 backend，所以这里给同语义的桩。
func testLegacyMap(raw string) (string, bool) {
	switch raw {
	case dto.PermissionTierManual:
		return string(dto.PermissionProfileConfirm), true
	case dto.PermissionTierEdit, dto.PermissionTierAuto:
		return string(dto.PermissionProfileAutoHigh), true
	case dto.PermissionTierFull:
		return string(dto.PermissionProfileFull), true
	default:
		return "", false
	}
}

func TestRestoreForWritesBackLegacyTierOnce(t *testing.T) {
	store := &writeBackStore{stored: dto.PermissionTierEdit}
	deps := Deps{Settings: store, MapLegacy: testLegacyMap}

	deps.RestoreFor("session-legacy")
	if len(store.writes) != 1 || store.writes[0] != string(dto.PermissionProfileAutoHigh) {
		t.Fatalf("写回 = %v, want [auto_high]", store.writes)
	}
	if store.stored != string(dto.PermissionProfileAutoHigh) {
		t.Fatalf("stored = %q, want auto_high", store.stored)
	}

	// 第二次恢复：已经是模式，不得再写（迁移只发生一次）。
	deps.RestoreFor("session-legacy")
	if len(store.writes) != 1 {
		t.Fatalf("第二次恢复又写了一次：%v", store.writes)
	}
}

func TestRestoreForDoesNotWriteBackValidProfile(t *testing.T) {
	store := &writeBackStore{stored: string(dto.PermissionProfilePlan)}
	deps := Deps{Settings: store, MapLegacy: testLegacyMap}

	deps.RestoreFor("session-profile")
	if len(store.writes) != 0 {
		t.Fatalf("已是四模式的会话不该写回：%v", store.writes)
	}
}

func TestRestoreForDoesNotWriteBackUnknownValue(t *testing.T) {
	store := &writeBackStore{stored: "sudo"}
	deps := Deps{Settings: store, MapLegacy: testLegacyMap}

	deps.RestoreFor("session-dirty")
	if len(store.writes) != 0 {
		t.Fatalf("未知值不得覆盖用户数据：%v", store.writes)
	}
}
