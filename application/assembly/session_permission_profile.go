package assembly

// session_permission_profile.go — 权限模式的**宿主适配 + 门面转发**。
//
// 判据与编排本体在 `kernel/limit/profile`：生效模式解析、会话级持久化（读/写/落地/
// 恢复）与"视图快照重算"的口径都在那边，本文件只剩三件事：
//  1. `serviceProfileHost`：把 Service 的会话槽、视图锁、执行门、进程默认模式实现成
//     `profile.Deps` 需要的窄端口；
//  2. 原方法名保留为一行转发（`persistPermissionProfile` /
//     `readStoredPermissionProfile` / `applyStoredPermissionProfile` /
//     `restorePermissionProfileFor`），外部与 core 内部调用点零改动；
//  3. 主会话权限模式的**落点说明**（历史结论，逐字保留）。
//
// # 为什么落点是"会话级用户设置"而不是 SessionRecord
//
// 这是实测结论，不是设计偏好：现行存储布局（v8/S20）下 record 通道已退役——
// SaveRecordRaw 只把 payload 里的 status/title 写穿到目录面，LoadRecordRaw 交回的
// 是 derivedRecordPayload 派生的 (version/id/status/updated_at/conversation)。
// 往 SessionRecord 加字段既写不进去也读不回来。会话级用户设置落在项目级会话元数据
// blob（与置顶/别名/排序位同一份存储），它的存在理由恰好就是我们要的：不随回合结束的
// 整体重建被覆盖、跨重启保留。
//
// 旧档位→四模式的映射不在这里实现：`ExternalPorts.PermissionLegacyProfile` 由组合根
// 注入（唯一实现 backend/limit/policy.ProfileForLegacyTier），应用层不 import backend。

import (
	"strings"

	applicationpolicy "github.com/RedHuang-0622/seelex/application/policy"
	session "github.com/RedHuang-0622/seelex/application/session/state"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

// profileDeps 装配模式用例的宿主面（每次调用构造一次值语义的 Deps；无状态、无锁）。
func (service *Service) profileDeps() applicationpolicy.ProfileDeps {
	if service == nil {
		return applicationpolicy.ProfileDeps{}
	}
	return applicationpolicy.ProfileDeps{
		Settings:       service.settingPort(),
		Units:          serviceProfileUnits{service: service},
		Approval:       service.Approval,
		View:           serviceProfileView{service: service},
		Gate:           service.profileGate(),
		DefaultProfile: func() string { return service.PermissionProfileDefault },
		MapLegacy:      service.permissionLegacyProfile,
	}
}

// profileGate 返回"把模式与两个能力开关写进执行门"的闭包；宿主没装配运行面时整步
// no-op（与迁移前同口径）。
func (service *Service) profileGate() applicationpolicy.ProfileGate {
	if service == nil {
		return nil
	}
	return func(sessionID, profile string, allowDesktop, allowNet bool) {
		if service.Deps.Runtime == nil {
			return
		}
		_ = service.Deps.Runtime.SetPermissionProfileFor(sessionID, profile)
		service.Deps.Runtime.SetAllowDesktopFor(sessionID, allowDesktop)
		service.Deps.Runtime.SetAllowNetFor(sessionID, allowNet)
	}
}

// settingPort 返回会话端口的可选"会话级用户设置"扩展（未装配 = 模式退回内存态）。
func (service *Service) settingPort() session.SessionSettingPort {
	if service == nil || service.Deps.Sessions == nil {
		return nil
	}
	port, ok := service.Deps.Sessions.(session.SessionSettingPort)
	if !ok {
		return nil
	}
	return port
}

// serviceProfileUnits 把会话域实现成 profile.Units（Unit 自带锁，这里不加锁）。
type serviceProfileUnits struct{ service *Service }

func (units serviceProfileUnits) UnitPermissionProfile(sessionID string) (string, bool) {
	unit := units.service.sessions.Unit(sessionID)
	if unit == nil {
		return "", false
	}
	return unit.PermissionProfile()
}

func (units serviceProfileUnits) SetUnitPermissionProfile(sessionID, profile string) {
	if unit := units.service.sessions.Unit(sessionID); unit != nil {
		unit.SetPermissionProfile(profile)
	}
}

func (units serviceProfileUnits) UnitPermissionAllowDesktop(sessionID string) (bool, bool) {
	unit := units.service.sessions.Unit(sessionID)
	if unit == nil {
		return false, false
	}
	return unit.PermissionAllowDesktop()
}

func (units serviceProfileUnits) SetUnitPermissionAllowDesktop(sessionID string, allow bool) {
	if unit := units.service.sessions.Unit(sessionID); unit != nil {
		unit.SetPermissionAllowDesktop(allow)
	}
}

func (units serviceProfileUnits) UnitPermissionAllowNet(sessionID string) (bool, bool) {
	unit := units.service.sessions.Unit(sessionID)
	if unit == nil {
		return false, false
	}
	return unit.PermissionAllowNet()
}

func (units serviceProfileUnits) SetUnitPermissionAllowNet(sessionID string, allow bool) {
	if unit := units.service.sessions.Unit(sessionID); unit != nil {
		unit.SetPermissionAllowNet(allow)
	}
}

// serviceProfileView 把视图侧读写面实现成 profile.View（锁语义由 profile.Deps 的注释约定）。
type serviceProfileView struct{ service *Service }

func (view serviceProfileView) ViewSessionID() string { return view.service.currentViewSessionID() }

func (view serviceProfileView) SnapshotSessionID() string {
	return view.service.Core.Snapshot.Session.ID
}

func (view serviceProfileView) WriteProfile(sessionID, effective string, allowDesktop, allowNet bool) {
	view.service.Core.Snapshot.Runtime.PermissionProfile = effective
	view.service.Core.Snapshot.Runtime.AllowDesktop = allowDesktop
	view.service.Core.Snapshot.Runtime.AllowNet = allowNet
	view.service.Core.Snapshot.Runtime.FullAccess = dto.PermissionProfileIsFullAccess(effective)
}

// persistPermissionProfile 把模式写进会话级设置（"" = 清除该会话的选择）。
func (service *Service) persistPermissionProfile(sessionID, profile string) error {
	return service.profileDeps().Persist(sessionID, profile)
}

// persistPermissionAllowDesktop 把「允许操作电脑」开关写进会话级设置。
func (service *Service) persistPermissionAllowDesktop(sessionID string, allow bool) error {
	return service.profileDeps().PersistAllowDesktop(sessionID, allow)
}

// persistPermissionAllowNet 把「允许联网」开关写进会话级设置。
func (service *Service) persistPermissionAllowNet(sessionID string, allow bool) error {
	return service.profileDeps().PersistAllowNet(sessionID, allow)
}

// readStoredPermissionProfile 读取该会话持久化的权限模式（"" = 从未选择 / 未装配 / 读失败）。
func (service *Service) readStoredPermissionProfile(sessionID string) string {
	return service.profileDeps().Read(sessionID)
}

// applyStoredPermissionProfile 把持久化模式与两个能力开关落到该会话的内存槽 + 执行门 +
// 审批自动放行，并把视图会话的生效模式重算进进程快照。两个开关同源读自会话设置。
func (service *Service) applyStoredPermissionProfile(sessionID, storedProfile string) {
	deps := service.profileDeps()
	sessionID = strings.TrimSpace(sessionID)
	deps.ApplyStored(sessionID, storedProfile, deps.ReadAllowDesktop(sessionID), deps.ReadAllowNet(sessionID))
}

// restorePermissionProfileFor 读回并落地该会话的模式与桌面开关（非锁内衔接场合的便捷入口）。
func (service *Service) restorePermissionProfileFor(sessionID string) {
	service.profileDeps().RestoreFor(sessionID)
}

// syncViewPermissionProfileLocked 把 sessionID 的**生效模式**重算进进程快照，保证
// 「快照里的模式 == 该会话真正生效的模式」。调用方持有 Core.ViewMu，本方法不读盘。
//
// 不变量与理由（含 2026-09-17 切会话路径与"进入新会话"漏算那次的方向不对称风险）逐字保留在
// `kernel/limit/profile.Deps.SyncViewLocked`（M5-R-limitc 接收者转移）；本方法只转发。
func (service *Service) syncViewPermissionProfileLocked(sessionID string) {
	service.profileDeps().SyncViewLocked(sessionID)
}
