package profile

import (
	"errors"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// 本文件钉的是**宿主端口契约**（判据在 profile.go，只有一份）：
// 生效模式解析与回退、旧档位经注入映射折成模式、未知值 fail-closed、
// 落地动作的落点（槽/门/审批面）、桌面开关的默认与持久化、
// 未装配端口的降级语义、非视图会话不写快照。

type fakeUnits struct {
	profiles map[string]string
	desktops map[string]bool
	nets     map[string]bool
	sets     []string
	deskSets []string
	netSets  []string
}

func (units *fakeUnits) UnitPermissionProfile(sessionID string) (string, bool) {
	value, ok := units.profiles[sessionID]
	return value, ok
}

func (units *fakeUnits) SetUnitPermissionProfile(sessionID, profile string) {
	if units.profiles == nil {
		units.profiles = map[string]string{}
	}
	units.profiles[sessionID] = profile
	units.sets = append(units.sets, sessionID+"="+profile)
}

func (units *fakeUnits) UnitPermissionAllowDesktop(sessionID string) (bool, bool) {
	value, ok := units.desktops[sessionID]
	return value, ok
}

func (units *fakeUnits) SetUnitPermissionAllowDesktop(sessionID string, allow bool) {
	if units.desktops == nil {
		units.desktops = map[string]bool{}
	}
	units.desktops[sessionID] = allow
	value := "off"
	if allow {
		value = "on"
	}
	units.deskSets = append(units.deskSets, sessionID+"="+value)
}

func (units *fakeUnits) UnitPermissionAllowNet(sessionID string) (bool, bool) {
	value, ok := units.nets[sessionID]
	return value, ok
}

func (units *fakeUnits) SetUnitPermissionAllowNet(sessionID string, allow bool) {
	if units.nets == nil {
		units.nets = map[string]bool{}
	}
	units.nets[sessionID] = allow
	value := "off"
	if allow {
		value = "on"
	}
	units.netSets = append(units.netSets, sessionID+"="+value)
}

type fakeView struct {
	viewID     string
	snapshotID string
	writes     []string
}

func (view *fakeView) ViewSessionID() string { return view.viewID }

func (view *fakeView) SnapshotSessionID() string { return view.snapshotID }

func (view *fakeView) WriteProfile(sessionID, profile string, allowDesktop, allowNet bool) {
	desktop := "off"
	if allowDesktop {
		desktop = "on"
	}
	net := "off"
	if allowNet {
		net = "on"
	}
	view.writes = append(view.writes, sessionID+"="+profile+"/"+desktop+"/"+net)
}

type fakeSettings struct {
	stored    map[string]string
	desktops  map[string]bool
	nets      map[string]bool
	readErr   error
	writeErr  error
	writes    []string
	deskWrits []string
	netWrits  []string
}

func (settings *fakeSettings) SessionPermissionProfile(sessionID string) (string, error) {
	if settings.readErr != nil {
		return "", settings.readErr
	}
	return settings.stored[sessionID], nil
}

func (settings *fakeSettings) SessionPermissionAllowDesktop(sessionID string) (bool, error) {
	if settings.readErr != nil {
		return false, settings.readErr
	}
	return settings.desktops[sessionID], nil
}

func (settings *fakeSettings) SetSessionPermissionProfile(sessionID, profile string) error {
	if settings.writeErr != nil {
		return settings.writeErr
	}
	if settings.stored == nil {
		settings.stored = map[string]string{}
	}
	settings.stored[sessionID] = profile
	settings.writes = append(settings.writes, sessionID+"="+profile)
	return nil
}

func (settings *fakeSettings) SetSessionPermissionAllowDesktop(sessionID string, allow bool) error {
	if settings.writeErr != nil {
		return settings.writeErr
	}
	if settings.desktops == nil {
		settings.desktops = map[string]bool{}
	}
	settings.desktops[sessionID] = allow
	value := "off"
	if allow {
		value = "on"
	}
	settings.deskWrits = append(settings.deskWrits, sessionID+"="+value)
	return nil
}

func (settings *fakeSettings) SessionPermissionAllowNet(sessionID string) (bool, error) {
	if settings.readErr != nil {
		return false, settings.readErr
	}
	return settings.nets[sessionID], nil
}

func (settings *fakeSettings) SetSessionPermissionAllowNet(sessionID string, allow bool) error {
	if settings.writeErr != nil {
		return settings.writeErr
	}
	if settings.nets == nil {
		settings.nets = map[string]bool{}
	}
	settings.nets[sessionID] = allow
	value := "off"
	if allow {
		value = "on"
	}
	settings.netWrits = append(settings.netWrits, sessionID+"="+value)
	return nil
}

type fakeApproval struct {
	auto []string
}

func (approval *fakeApproval) SetPermissionAutoApprovalFor(sessionID string, on bool) {
	value := "off"
	if on {
		value = "on"
	}
	approval.auto = append(approval.auto, sessionID+"="+value)
}

// legacyMap 模拟装配处注入的唯一映射实现（生产是
// backend/limit/policy.ProfileForLegacyTier → defaultpolicy.MigrateLegacyTier）。
func legacyMap(raw string) (string, bool) {
	switch raw {
	case "manual":
		return string(dto.PermissionProfileConfirm), true
	case "edit", "auto":
		return string(dto.PermissionProfileAutoHigh), true
	case "full":
		return string(dto.PermissionProfileFull), true
	default:
		return "", false
	}
}

// TestEffectiveProfilePrefersSlotThenDefault：会话槽优先；未选择回退进程默认；
// 都没有 = confirm。槽里的旧值经注入映射折算。
func TestEffectiveProfilePrefersSlotThenDefault(t *testing.T) {
	units := &fakeUnits{profiles: map[string]string{"s1": string(dto.PermissionProfileAutoHigh)}}
	deps := Deps{Units: units, DefaultProfile: func() string { return string(dto.PermissionProfileFull) }}

	if got := deps.EffectiveProfile("s1"); got != string(dto.PermissionProfileAutoHigh) {
		t.Fatalf("会话槽应优先，got %q", got)
	}
	if got := deps.EffectiveProfile("s2"); got != string(dto.PermissionProfileFull) {
		t.Fatalf("未选择应回退进程默认，got %q", got)
	}
	if got := (Deps{Units: units}).EffectiveProfile("s2"); got != string(dto.PermissionProfileConfirm) {
		t.Fatalf("没有默认时应回退 confirm，got %q", got)
	}
	if got := (Deps{}).EffectiveProfile("s2"); got != string(dto.PermissionProfileConfirm) {
		t.Fatalf("空 Deps 也应安全回退 confirm，got %q", got)
	}
}

// TestEffectiveProfileFoldsLegacySlotValue：会话槽里若是旧档位值，经注入映射折成
// 模式（本包不抄第二份映射表）。
func TestEffectiveProfileFoldsLegacySlotValue(t *testing.T) {
	units := &fakeUnits{profiles: map[string]string{"s1": dto.PermissionTierAuto}}
	deps := Deps{Units: units, MapLegacy: legacyMap}
	if got := deps.EffectiveProfile("s1"); got != string(dto.PermissionProfileAutoHigh) {
		t.Fatalf("legacy auto 应折成 auto_high，got %q", got)
	}
	for _, raw := range []string{"manual", "edit", "full"} {
		units.profiles["s1"] = raw
		if got := deps.EffectiveProfile("s1"); got == "" {
			t.Fatalf("legacy %q 折算为空", raw)
		}
	}
	// 未知值 fail-closed 到 confirm（未装配映射时也一样）。
	units.profiles["s1"] = "superuser"
	if got := deps.EffectiveProfile("s1"); got != string(dto.PermissionProfileConfirm) {
		t.Fatalf("未知值应 fail-closed 到 confirm，got %q", got)
	}
	if got := (Deps{Units: units}).EffectiveProfile("s1"); got != string(dto.PermissionProfileConfirm) {
		t.Fatalf("未注入映射的未知值应 fail-closed 到 confirm，got %q", got)
	}
	// 未注入映射时已知旧值也 fail-closed（不猜）。注意 "full" 在旧档位与四模式里
	// 字面量相同、本身就是合法模式，所以这里用只在旧词表里出现的 "edit"。
	units.profiles["s1"] = dto.PermissionTierEdit
	if got := (Deps{Units: units}).EffectiveProfile("s1"); got != string(dto.PermissionProfileConfirm) {
		t.Fatalf("未注入映射的 legacy edit 不许静默放宽，got %q", got)
	}
}

// TestApplyProfileTouchesSlotGateAndApproval：一次落地写三处（槽 / 门 / 审批面），
// 桌面开关跟着落槽与门。
func TestApplyProfileTouchesSlotGateAndApproval(t *testing.T) {
	units := &fakeUnits{}
	approval := &fakeApproval{}
	gates := []string{}
	deps := Deps{
		Units:    units,
		Approval: approval,
		Gate: func(sessionID, profile string, allowDesktop, allowNet bool) {
			desktop := "off"
			if allowDesktop {
				desktop = "on"
			}
			net := "off"
			if allowNet {
				net = "on"
			}
			gates = append(gates, sessionID+"="+profile+"/"+desktop+"/"+net)
		},
	}

	deps.ApplyProfile("s1", string(dto.PermissionProfileFull), false, true)
	if len(units.sets) != 1 || units.sets[0] != "s1=full" {
		t.Fatalf("会话槽应被写，got %v", units.sets)
	}
	if len(units.netSets) != 1 || units.netSets[0] != "s1=on" {
		t.Fatalf("联网开关应落到会话槽，got %v", units.netSets)
	}
	if len(gates) != 1 || gates[0] != "s1=full/off/on" {
		t.Fatalf("执行门应按会话写（含两个能力开关），got %v", gates)
	}
	if len(approval.auto) != 1 || approval.auto[0] != "s1=on" {
		t.Fatalf("full 模式应打开审批自动放行，got %v", approval.auto)
	}
	// 门未装配时其余两处照旧（降级而不是报错）。
	deps.Gate = nil
	deps.ApplyProfile("s2", string(dto.PermissionProfileConfirm), false, false)
	if len(approval.auto) != 2 || approval.auto[1] != "s2=off" {
		t.Fatalf("confirm 模式应关掉自动放行，got %v", approval.auto)
	}
}

// TestApplyStoredFoldsDirtyValueAndMirrorsView：存储脏值 fail-closed 到 confirm 并
// 落槽；视图快照仍要重算；非视图会话只落自己的槽、不写视图快照。
func TestApplyStoredFoldsDirtyValueAndMirrorsView(t *testing.T) {
	units := &fakeUnits{}
	view := &fakeView{snapshotID: "s1"}
	deps := Deps{
		Units: units, View: view, MapLegacy: legacyMap,
		DefaultProfile: func() string { return string(dto.PermissionProfileConfirm) },
	}

	deps.ApplyStored("s1", "superuser", false, false)
	if len(units.sets) != 1 || units.sets[0] != "s1=confirm" {
		t.Fatalf("脏值应 fail-closed 到 confirm 并落槽，got %v", units.sets)
	}
	if len(view.writes) != 1 || view.writes[0] != "s1=confirm/off/off" {
		t.Fatalf("视图快照仍要重算成生效模式，got %v", view.writes)
	}

	// 旧档位值：经映射折成 auto_high。
	deps.ApplyStored("s1", dto.PermissionTierEdit, false, false)
	if len(units.sets) != 2 || units.sets[1] != "s1=auto_high" {
		t.Fatalf("legacy edit 应折成 auto_high，got %v", units.sets)
	}
	if view.writes[1] != "s1=auto_high/off/off" {
		t.Fatalf("快照应重算成新模式，got %v", view.writes)
	}

	// 空值：不写模式槽，但桌面开关与快照仍落地。
	deps.ApplyStored("s2", "", true, true)
	if len(units.sets) != 2 {
		t.Fatalf("空值不得写模式槽，got %v", units.sets)
	}
	if len(units.deskSets) != 3 || units.deskSets[2] != "s2=on" {
		t.Fatalf("桌面开关应落到会话槽，got %v", units.deskSets)
	}
	if len(view.writes) != 2 {
		t.Fatalf("非视图会话不得改视图快照，got %v", view.writes)
	}
}

// TestSyncViewLockedOnlyForViewSession：只有当前视图会话会被写；空 ID 不写。
func TestSyncViewLockedOnlyForViewSession(t *testing.T) {
	units := &fakeUnits{
		profiles: map[string]string{"s1": string(dto.PermissionProfileFull)},
		desktops: map[string]bool{"s1": true},
	}
	view := &fakeView{snapshotID: "s1"}
	deps := Deps{Units: units, View: view}

	deps.SyncViewLocked("s2")
	deps.SyncViewLocked("  ")
	if len(view.writes) != 0 {
		t.Fatalf("非视图会话/空 ID 不得写快照，got %v", view.writes)
	}
	deps.SyncViewLocked("s1")
	if len(view.writes) != 1 || view.writes[0] != "s1=full/on/off" {
		t.Fatalf("视图会话应重算成生效模式与桌面开关，got %v", view.writes)
	}
}

// TestAllowDesktopDefaultsOffAndPersists：「允许操作电脑」默认 false；持久化后读回。
func TestAllowDesktopDefaultsOffAndPersists(t *testing.T) {
	units := &fakeUnits{}
	if got := (Deps{Units: units}).EffectiveAllowDesktop("s1"); got {
		t.Fatal("桌面开关默认必须是 false")
	}
	if got := (Deps{}).EffectiveAllowDesktop("s1"); got {
		t.Fatal("空 Deps 的桌面开关必须是 false")
	}

	settings := &fakeSettings{}
	deps := Deps{Settings: settings}
	if got := deps.ReadAllowDesktop("s1"); got {
		t.Fatal("未写入时读回应是 false")
	}
	if err := deps.PersistAllowDesktop("s1", true); err != nil {
		t.Fatal(err)
	}
	if !deps.ReadAllowDesktop("s1") {
		t.Fatal("写入 true 后应读回 true")
	}
	settings.readErr = errors.New("unreadable")
	if deps.ReadAllowDesktop("s1") {
		t.Fatal("读失败必须 fail-closed 到 false")
	}
}

// TestAllowNetDefaultsOffAndPersists：「允许联网」默认 false；持久化后读回；
// 读失败 fail-closed 到 false（它决定能不能出网，绝不按"宽松"猜）。
func TestAllowNetDefaultsOffAndPersists(t *testing.T) {
	units := &fakeUnits{}
	if got := (Deps{Units: units}).EffectiveAllowNet("s1"); got {
		t.Fatal("联网开关默认必须是 false")
	}
	if got := (Deps{}).EffectiveAllowNet("s1"); got {
		t.Fatal("空 Deps 的联网开关必须是 false")
	}

	settings := &fakeSettings{}
	deps := Deps{Settings: settings}
	if got := deps.ReadAllowNet("s1"); got {
		t.Fatal("未写入时读回应是 false")
	}
	if err := deps.PersistAllowNet("s1", true); err != nil {
		t.Fatal(err)
	}
	if !deps.ReadAllowNet("s1") {
		t.Fatal("写入 true 后应读回 true")
	}
	settings.readErr = errors.New("unreadable")
	if deps.ReadAllowNet("s1") {
		t.Fatal("读失败必须 fail-closed 到 false")
	}
}

// TestPersistAndReadDegradeWithoutSettings：未装配端口 = 内存态降级（不报错、读回空）。
func TestPersistAndReadDegradeWithoutSettings(t *testing.T) {
	deps := Deps{}
	if err := deps.Persist("s1", string(dto.PermissionProfileFull)); err != nil {
		t.Fatalf("未装配端口不该报错：%v", err)
	}
	if got := deps.Read("s1"); got != "" {
		t.Fatalf("未装配端口应读回空，got %q", got)
	}
	if err := deps.PersistAllowDesktop("s1", true); err != nil {
		t.Fatalf("未装配端口不该报错：%v", err)
	}
	if err := deps.PersistAllowNet("s1", true); err != nil {
		t.Fatalf("未装配端口不该报错：%v", err)
	}

	settings := &fakeSettings{}
	deps = Deps{Settings: settings}
	if err := deps.Persist(" ", string(dto.PermissionProfileFull)); err != nil {
		t.Fatalf("空会话 ID 是 no-op，不该报错：%v", err)
	}
	if len(settings.writes) != 0 {
		t.Fatalf("空会话 ID 不该写盘，got %v", settings.writes)
	}
	if err := deps.Persist("s1", string(dto.PermissionProfileFull)); err != nil {
		t.Fatal(err)
	}
	if got := deps.Read("s1"); got != string(dto.PermissionProfileFull) {
		t.Fatalf("读回应等于写入值，got %q", got)
	}

	// 写盘失败要显式冒泡（调用方据此整步不改）；读失败按"未选择"。
	settings.writeErr = errors.New("disk full")
	if err := deps.Persist("s1", string(dto.PermissionProfileAutoHigh)); err == nil {
		t.Fatal("写盘失败必须报错")
	}
	settings.readErr = errors.New("unreadable")
	if got := deps.Read("s1"); got != "" {
		t.Fatalf("读失败按未选择处理，got %q", got)
	}
}

// TestReadMapsLegacyTier 覆盖"旧持久化只有 tier 时读出正确 profile"的端到端读面：
// 存储返回旧值，Read 经注入映射折成模式；未知值 fail-closed 到 confirm。
func TestReadMapsLegacyTier(t *testing.T) {
	settings := &fakeSettings{stored: map[string]string{
		"s-manual": dto.PermissionTierManual,
		"s-edit":   dto.PermissionTierEdit,
		"s-auto":   dto.PermissionTierAuto,
		"s-full":   dto.PermissionTierFull,
		"s-dirty":  "superuser",
	}}
	deps := Deps{Settings: settings, MapLegacy: legacyMap}
	want := map[string]string{
		"s-manual": string(dto.PermissionProfileConfirm),
		"s-edit":   string(dto.PermissionProfileAutoHigh),
		"s-auto":   string(dto.PermissionProfileAutoHigh),
		"s-full":   string(dto.PermissionProfileFull),
		"s-dirty":  string(dto.PermissionProfileConfirm),
	}
	for sessionID, expected := range want {
		if got := deps.Read(sessionID); got != expected {
			t.Fatalf("Read(%s) = %q，期望 %q", sessionID, got, expected)
		}
	}
}
