package integration

import (
	"errors"
	"sync"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/contract/protocol"
)

// 主会话权限模式的**跨重启归属**回归（P1-1：用户口径「这一 session 的权限设置」
// 必须记住）。
//
// 背景：模式落地时只写了 SessionUnit 内存槽，重启即回默认值。本文件用"共享同一份
// 会话级设置存储的两个 Service 实例"复现该缺口，再作为落盘实现的回归钉：写入必须
// 落到该会话的设置条目上，重新装配必须读回同一个模式（含「允许操作电脑」开关）。

// errProfileSettingRejected 是"会话级设置写盘失败"的桩错误。
var errProfileSettingRejected = errors.New("session setting write rejected")

// profileMemSessions 是带"会话级设置"持久化的内存会话桩：模拟 store 的项目级
// 会话元数据 blob 中 per-session 的权限模式与桌面开关条目，并在"重启前/重启后"
// 两个 Service 之间共享同一份数据。
type profileMemSessions struct {
	fakeSessions
	mu       sync.Mutex
	profiles map[string]string
	desktops map[string]bool
	nets     map[string]bool
}

func newProfileMemSessions() *profileMemSessions {
	return &profileMemSessions{profiles: map[string]string{}, desktops: map[string]bool{}, nets: map[string]bool{}}
}

// SessionPermissionProfile 读回会话级模式设置（空 = 该会话从未选择，回退进程默认）。
func (sessions *profileMemSessions) SessionPermissionProfile(sessionID string) (string, error) {
	sessions.mu.Lock()
	defer sessions.mu.Unlock()
	return sessions.profiles[sessionID], nil
}

// SetSessionPermissionProfile 写入会话级模式设置。
func (sessions *profileMemSessions) SetSessionPermissionProfile(sessionID, profile string) error {
	sessions.mu.Lock()
	defer sessions.mu.Unlock()
	if sessions.profiles == nil {
		sessions.profiles = map[string]string{}
	}
	sessions.profiles[sessionID] = profile
	return nil
}

// SessionPermissionAllowDesktop 读回会话级「允许操作电脑」开关（缺省 false）。
func (sessions *profileMemSessions) SessionPermissionAllowDesktop(sessionID string) (bool, error) {
	sessions.mu.Lock()
	defer sessions.mu.Unlock()
	return sessions.desktops[sessionID], nil
}

// SetSessionPermissionAllowDesktop 写入会话级「允许操作电脑」开关。
func (sessions *profileMemSessions) SetSessionPermissionAllowDesktop(sessionID string, allow bool) error {
	sessions.mu.Lock()
	defer sessions.mu.Unlock()
	if sessions.desktops == nil {
		sessions.desktops = map[string]bool{}
	}
	sessions.desktops[sessionID] = allow
	return nil
}

// SessionPermissionAllowNet 读回会话级「允许联网」开关（缺省 false）。
func (sessions *profileMemSessions) SessionPermissionAllowNet(sessionID string) (bool, error) {
	sessions.mu.Lock()
	defer sessions.mu.Unlock()
	return sessions.nets[sessionID], nil
}

// SetSessionPermissionAllowNet 写入会话级「允许联网」开关。
func (sessions *profileMemSessions) SetSessionPermissionAllowNet(sessionID string, allow bool) error {
	sessions.mu.Lock()
	defer sessions.mu.Unlock()
	if sessions.nets == nil {
		sessions.nets = map[string]bool{}
	}
	sessions.nets[sessionID] = allow
	return nil
}

func (sessions *profileMemSessions) profileFor(sessionID string) string {
	sessions.mu.Lock()
	defer sessions.mu.Unlock()
	return sessions.profiles[sessionID]
}

// TestPermissionProfileSurvivesSessionReload：选 full → 重新装配（= 重启）→ 仍是
// full，且执行门按该会话的模式解析。
func TestPermissionProfileSurvivesSessionReload(t *testing.T) {
	store := newProfileMemSessions()

	before := newLegacyTestService(t, &fakeEngine{}, withTestSessions(store))
	if _, _, err := before.components.policyApplication.SetPermissionProfile(string(dto.PermissionProfileFull)); err != nil {
		t.Fatalf("SetPermissionProfile(full): %v", err)
	}
	if got := store.profileFor("session-1"); got != string(dto.PermissionProfileFull) {
		t.Fatalf("会话级设置里的模式 = %q, want %q（模式必须写入会话持久设置）", got, dto.PermissionProfileFull)
	}
	before.components.lifecycleApplication.Shutdown()

	after := newLegacyTestService(t, &fakeEngine{}, withTestSessions(store))
	if got := viewSnapshot(t, after.components.frontendSnapshot).Runtime.PermissionProfile; got != string(dto.PermissionProfileFull) {
		t.Fatalf("重启后 Runtime.PermissionProfile = %q, want %q", got, dto.PermissionProfileFull)
	}
	if !after.fullAccessForSession("session-1") {
		t.Fatal("重启后执行门模式未恢复：fullAccessForSession(session-1) = false")
	}
	if profile := after.permissionProfileForSession("session-1"); profile != string(dto.PermissionProfileFull) {
		t.Fatalf("重启后 permissionProfileForSession = %q, want %q", profile, dto.PermissionProfileFull)
	}
}

// TestPermissionProfileReloadKeepsConfirmChoice：显式选了 confirm 也必须记住——它不同于
// "从未选择"（后者回退进程默认，可能是 -permission 给的更高档）。
func TestPermissionProfileReloadKeepsConfirmChoice(t *testing.T) {
	store := newProfileMemSessions()

	before := newLegacyTestService(t, &fakeEngine{}, withTestSessions(store))
	if got := store.profileFor("session-1"); got != "" {
		t.Fatalf("初始不该有模式条目：%q", got)
	}
	if _, _, err := before.components.policyApplication.SetPermissionProfile(string(dto.PermissionProfileConfirm)); err != nil {
		t.Fatalf("SetPermissionProfile(confirm): %v", err)
	}
	if got := store.profileFor("session-1"); got != string(dto.PermissionProfileConfirm) {
		t.Fatalf("显式 confirm 未落盘：%q", got)
	}
	before.components.lifecycleApplication.Shutdown()

	after := newLegacyTestService(t, &fakeEngine{}, withTestSessions(store))
	if got := after.permissionProfileForSession("session-1"); got != string(dto.PermissionProfileConfirm) {
		t.Fatalf("重启后模式 = %q, want confirm", got)
	}
}

// TestPermissionAllowDesktopSurvivesReload：「允许操作电脑」同样跨重启记住，且与模式
// 互不覆盖（full + 开关关 = 除电脑外全通）。
func TestPermissionAllowDesktopSurvivesReload(t *testing.T) {
	store := newProfileMemSessions()

	before := newLegacyTestService(t, &fakeEngine{}, withTestSessions(store))
	if _, _, err := before.components.policyApplication.SetPermissionProfile(string(dto.PermissionProfileFull)); err != nil {
		t.Fatalf("SetPermissionProfile(full): %v", err)
	}
	if _, err := before.components.policyApplication.SetAllowDesktop(true); err != nil {
		t.Fatalf("SetAllowDesktop(true): %v", err)
	}
	before.components.lifecycleApplication.Shutdown()

	after := newLegacyTestService(t, &fakeEngine{}, withTestSessions(store))
	if got := after.permissionProfileForSession("session-1"); got != string(dto.PermissionProfileFull) {
		t.Fatalf("重启后模式 = %q, want full", got)
	}
	if !after.permissionAllowDesktopForSession("session-1") {
		t.Fatal("重启后「允许操作电脑」开关未恢复")
	}
}

// TestPermissionAllowNetSurvivesReload：「允许联网」与「允许操作电脑」同一套会话级持久化，
// 跨重启记住且与模式互不覆盖。
func TestPermissionAllowNetSurvivesReload(t *testing.T) {
	store := newProfileMemSessions()

	before := newLegacyTestService(t, &fakeEngine{}, withTestSessions(store))
	if _, _, err := before.components.policyApplication.SetPermissionProfile(string(dto.PermissionProfileConfirm)); err != nil {
		t.Fatalf("SetPermissionProfile(confirm): %v", err)
	}
	if enabled, err := before.components.policyApplication.SetAllowNet(true); err != nil || !enabled {
		t.Fatalf("SetAllowNet(true) = %v, %v", enabled, err)
	}
	if got := store.nets["session-1"]; !got {
		t.Fatal("「允许联网」开关必须写入会话级设置")
	}
	before.components.lifecycleApplication.Shutdown()

	after := newLegacyTestService(t, &fakeEngine{}, withTestSessions(store))
	if got := after.permissionProfileForSession("session-1"); got != string(dto.PermissionProfileConfirm) {
		t.Fatalf("重启后模式 = %q, want confirm", got)
	}
	if !projectedAllowNet(t, after, "session-1") {
		t.Fatal("重启后「允许联网」开关未恢复")
	}
	if projectedAllowDesktop(t, after, "session-1") {
		t.Fatal("联网开关恢复不得顺手打开「允许操作电脑」")
	}
}

// TestPermissionProfileWithoutSettingPortStaysInMemory：未装配会话级设置端口的最小宿主
// （测试桩 / 旧装配）不得让切模式报错——模式退回内存态语义，与落盘前一致。
func TestPermissionProfileWithoutSettingPortStaysInMemory(t *testing.T) {
	service := newLegacyTestService(t, &fakeEngine{})
	effective, _, err := service.components.policyApplication.SetPermissionProfile(string(dto.PermissionProfileFull))
	if err != nil {
		t.Fatalf("未装配设置端口时切模式不得失败: %v", err)
	}
	if effective != string(dto.PermissionProfileFull) {
		t.Fatalf("生效模式 = %q, want full", effective)
	}
	if profile := service.permissionProfileForSession("session-1"); profile != string(dto.PermissionProfileFull) {
		t.Fatalf("内存态模式 = %q, want full", profile)
	}
}

// TestPermissionProfileSettingPortErrorSurfaces：会话级设置写失败必须显式报错且**不改**
// 内存态模式（否则用户看到"已切全权"，重启后又变回去，且没有任何失败面）。
func TestPermissionProfileSettingPortErrorSurfaces(t *testing.T) {
	store := &failingProfileSessions{profileMemSessions: newProfileMemSessions()}
	service := newLegacyTestService(t, &fakeEngine{}, withTestSessions(store))

	if _, _, err := service.components.policyApplication.SetPermissionProfile(string(dto.PermissionProfileFull)); err == nil {
		t.Fatal("设置写失败时切模式必须报错")
	}
	if got := service.permissionProfileForSession("session-1"); got == string(dto.PermissionProfileFull) {
		t.Fatalf("写失败后模式不得变成 full（当前 %q）", got)
	}
	if got := viewSnapshot(t, service.components.frontendSnapshot).Runtime.PermissionProfile; got == string(dto.PermissionProfileFull) {
		t.Fatalf("写失败后快照模式不得变成 full（当前 %q）", got)
	}
}

type failingProfileSessions struct {
	*profileMemSessions
}

func (sessions *failingProfileSessions) SetSessionPermissionProfile(string, string) error {
	return errProfileSettingRejected
}

// TestBeginNewSessionMirrorsDraftPermissionProfile：**新建会话**必须把新会话的生效
// 模式重算进视图快照。
//
// 回归场景（2026-09-28 实机发现）：「开启新会话的时候总是出现最初的权限档位和实际
// 权限挡位不符」——BeginNewSession 清会话/Plan/聊天态，却把上一句模式字段留在快照里，
// 于是新会话的 chip 显示的是**上一个会话**的模式，而实际生效的是新会话回退到的进程
// 默认模式。与 2026-09-17 的切会话路径同一不变量（见
// TestPermissionProfileSwitchMirrorsViewSnapshot），只是当时漏了这条入口。
func TestBeginNewSessionMirrorsDraftPermissionProfile(t *testing.T) {
	store := newProfileMemSessions()
	service := newLegacyTestService(t, &fakeEngine{}, withTestSessions(store))
	runtime := service.Deps.Runtime.(*fakeRuntime)
	sessionA := viewSnapshot(t, service.components.frontendSnapshot).Session.ID
	if _, _, err := service.components.policyApplication.SetPermissionProfile(string(dto.PermissionProfileFull)); err != nil {
		t.Fatalf("SetPermissionProfile(full): %v", err)
	}
	if got := viewSnapshot(t, service.components.frontendSnapshot).Runtime.PermissionProfile; got != string(dto.PermissionProfileFull) {
		t.Fatalf("前置：视图会话模式 = %q, want full", got)
	}
	if !viewSnapshot(t, service.components.frontendSnapshot).Runtime.FullAccess {
		t.Fatal("前置：full 模式应派生 full_access=true")
	}

	if err := service.components.sessionDrafts.entry.Begin(); err != nil {
		t.Fatalf("BeginNewSession: %v", err)
	}
	draftID := viewSnapshot(t, service.components.frontendSnapshot).Session.ID
	if draftID == "" || draftID == sessionA {
		t.Fatalf("草稿会话 ID 异常：%q（上一个 %q）", draftID, sessionA)
	}
	// 新会话没有模式选择 → 回退进程默认（confirm）。快照必须显示这个值，
	// 而不是上一个会话的 full。
	if got := viewSnapshot(t, service.components.frontendSnapshot).Runtime.PermissionProfile; got != string(dto.PermissionProfileConfirm) {
		t.Fatalf("新建会话后快照模式 = %q, want confirm（不得留着上一个会话的模式）", got)
	}
	if viewSnapshot(t, service.components.frontendSnapshot).Runtime.FullAccess {
		t.Fatal("新建会话后快照 full_access 仍为 true（危险方向：chip 说免审、实际要问人）")
	}
	if got := service.permissionProfileForSession(draftID); got != string(dto.PermissionProfileConfirm) {
		t.Fatalf("草稿生效模式 = %q, want confirm（进程默认）", got)
	}
	// 执行门按会话解析：草稿起点写的是自己的模式，上一个会话的 full 不被改动。
	service.syncFullAccessFor(draftID)
	if runtime.FullAccessFor(draftID) {
		t.Fatal("草稿的执行门模式应为 confirm")
	}
	if !runtime.FullAccessFor(sessionA) {
		t.Fatal("新建会话不得改掉上一个会话的执行门模式")
	}
}

// TestBeginNewSessionRestoresPersistedDraftProfile：草稿槽位是**可复用**的（切走再
// 新建会恢复同一份早分配 SID），槽位里之前选的模式必须随槽位一起恢复——即使该会话
// 单元已被卸载（模式只存在于会话级设置里）。快照/会话槽/执行门三者同源。
func TestBeginNewSessionRestoresPersistedDraftProfile(t *testing.T) {
	store := newProfileMemSessions()
	service := newLegacyTestService(t, &fakeEngine{}, withTestSessions(store))
	if err := service.components.sessionDrafts.entry.Begin(); err != nil {
		t.Fatalf("BeginNewSession: %v", err)
	}
	draftID := viewSnapshot(t, service.components.frontendSnapshot).Session.ID
	if _, _, err := service.components.policyApplication.SetPermissionProfile(string(dto.PermissionProfileAutoHigh)); err != nil {
		t.Fatalf("SetPermissionProfile(auto_high): %v", err)
	}
	if got := store.profileFor(draftID); got != string(dto.PermissionProfileAutoHigh) {
		t.Fatalf("草稿模式未写进会话级设置：%q", got)
	}

	// 切走 + 卸载草稿单元：内存槽没了，模式只剩持久设置一份。
	service.ViewMu.Lock()
	service.Core.Snapshot.Session = model.SessionState{ID: "session-other"}
	service.ViewMu.Unlock()
	service.sessions.Remove(draftID)
	if unit := service.sessions.Unit(draftID); unit != nil {
		t.Fatal("前置：卸载后草稿单元不该还在")
	}

	// 再次新建：恢复同一份槽位，模式必须从持久设置读回。
	if err := service.components.sessionDrafts.entry.Begin(); err != nil {
		t.Fatalf("BeginNewSession(恢复槽位): %v", err)
	}
	if got := viewSnapshot(t, service.components.frontendSnapshot).Session.ID; got != draftID {
		t.Fatalf("草稿槽位未复用：%q → %q", draftID, got)
	}
	if got := viewSnapshot(t, service.components.frontendSnapshot).Runtime.PermissionProfile; got != string(dto.PermissionProfileAutoHigh) {
		t.Fatalf("恢复草稿槽位后快照模式 = %q, want auto_high", got)
	}
	unit := service.sessions.Unit(draftID)
	if unit == nil {
		t.Fatal("恢复槽位后草稿单元缺失")
	}
	if profile, ok := unit.PermissionProfile(); !ok || profile != string(dto.PermissionProfileAutoHigh) {
		t.Fatalf("恢复槽位后会话槽模式 = %q ok=%v, want auto_high", profile, ok)
	}
}

// TestPermissionProfileSwitchMirrorsViewSnapshot：切到某会话时，**目标会话**的生效
// 模式必须重算进进程快照——chip 与运行面板读的就是快照里的 permission_profile。
//
// 回归场景（2026-09-17 实机发现）：切会话只落地会话槽、不重算快照时，快照里留着
// 上一个会话的模式。方向不对称：上一个是 full 而目标是 confirm，用户看到"免审"其实
// 要问人只是别扭；反过来"看着 confirm 其实免审"是安全问题。
func TestPermissionProfileSwitchMirrorsViewSnapshot(t *testing.T) {
	store := newProfileMemSessions()
	service := newLegacyTestService(t, &fakeEngine{}, withTestSessions(store))
	if err := store.SetSessionPermissionProfile("session-b", string(dto.PermissionProfileFull)); err != nil {
		t.Fatalf("seed session-b profile: %v", err)
	}

	// 与冷/热挂载同序：读盘在锁外，落地在拿到会话单元之后。
	switchView := func(sessionID string) {
		stored := service.readStoredPermissionProfile(sessionID)
		service.ViewMu.Lock()
		service.Core.Snapshot.Session = model.SessionState{ID: sessionID}
		service.sessions.SetActive(sessionID)
		service.sessionUnitLocked(sessionID)
		service.applyStoredPermissionProfile(sessionID, stored)
		service.ViewMu.Unlock()
	}

	switchView("session-b")
	if got := viewSnapshot(t, service.components.frontendSnapshot).Runtime.PermissionProfile; got != string(dto.PermissionProfileFull) {
		t.Fatalf("切到 session-b 后快照模式 = %q, want full（切换未重算视图快照）", got)
	}
	if !viewSnapshot(t, service.components.frontendSnapshot).Runtime.FullAccess {
		t.Fatal("切到 session-b 后快照 full_access = false, want true（兼容读面必须同步）")
	}
	if profile := service.permissionProfileForSession("session-b"); profile != string(dto.PermissionProfileFull) {
		t.Fatalf("session-b 生效模式 = %q, want full", profile)
	}

	// 切回没有持久模式的会话：快照必须回到进程默认，不得留着 session-b 的 full。
	switchView("session-a")
	if got := viewSnapshot(t, service.components.frontendSnapshot).Runtime.PermissionProfile; got == string(dto.PermissionProfileFull) {
		t.Fatalf("切到无模式会话后快照仍显示 full（%q）：显示与实际不一致", got)
	}
	if viewSnapshot(t, service.components.frontendSnapshot).Runtime.FullAccess {
		t.Fatal("切到无模式会话后快照 full_access 仍为 true（危险方向：看着要问人其实免审）")
	}
	if profile := service.permissionProfileForSession("session-a"); profile != string(dto.PermissionProfileConfirm) {
		t.Fatalf("session-a 生效模式 = %q, want confirm（进程默认）", profile)
	}
}

// TestPermissionProfileSwitchReadsLegacyTier：旧持久化只有 permission_tier 时，读面
// 经唯一映射折成模式（auto → auto_high），并落到槽/快照。
func TestPermissionProfileSwitchReadsLegacyTier(t *testing.T) {
	store := newProfileMemSessions()
	service := newLegacyTestService(t, &fakeEngine{}, withTestSessions(store))
	// 直接落一份"旧格式"：只有 permission_tier（模拟历史会话）。
	if err := store.SetSessionPermissionProfile("legacy-session", dto.PermissionTierAuto); err != nil {
		t.Fatalf("seed legacy tier: %v", err)
	}

	stored := service.readStoredPermissionProfile("legacy-session")
	if stored != string(dto.PermissionProfileAutoHigh) {
		t.Fatalf("旧档位读面 = %q, want auto_high（读时经唯一映射折算）", stored)
	}
	service.ViewMu.Lock()
	service.Core.Snapshot.Session = model.SessionState{ID: "legacy-session"}
	service.sessions.SetActive("legacy-session")
	service.sessionUnitLocked("legacy-session")
	service.applyStoredPermissionProfile("legacy-session", stored)
	service.ViewMu.Unlock()

	if got := viewSnapshot(t, service.components.frontendSnapshot).Runtime.PermissionProfile; got != string(dto.PermissionProfileAutoHigh) {
		t.Fatalf("旧档位会话快照模式 = %q, want auto_high", got)
	}
	if profile := service.permissionProfileForSession("legacy-session"); profile != string(dto.PermissionProfileAutoHigh) {
		t.Fatalf("旧档位会话生效模式 = %q, want auto_high", profile)
	}
}
