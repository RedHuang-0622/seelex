// Package profile 是「主会话权限模式」的落点：会话级持久化、生效模式解析，以及
// 执行门 / 审批面 / 视图快照的同步口径。
//
// 落点沿革：判据与编排本体于 2026-10-16 随 M5-R-limitc 从
// `application/assembly/{session_permission_tier.go,session_scope.go,service_interaction.go}`
// **接收者转移**到 kernel/limit（plan §2.8）；权限 v2 M3（2026-11-22）把「档位
// （tier）」整体替换为上游四模式（profile），包名随语义改为 profile。
//
// 依赖全是契约与窄端口（结构满足即可）：本包不 import `application/*`、不 import
// `session`、也不 import `backend/*`，并且不持有任何状态——会话槽、执行门、审批面、
// 快照都由宿主经端口代劳。旧档位值 → 模式的映射由装配处经 `MapLegacy` **注入**
// （唯一实现在 backend/limit/policy.ProfileForLegacyTier，本包不抄第二份）。
package profile

import (
	"strings"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// SettingStore 是会话级用户设置端口（结构满足 `session.SessionSettingPort`）。
// nil = 未装配：模式退回内存态，与落盘前语义一致（最小宿主与测试桩不因此报错）。
type SettingStore interface {
	SessionPermissionProfile(sessionID string) (string, error)
	SessionPermissionAllowDesktop(sessionID string) (bool, error)
	SessionPermissionAllowNet(sessionID string) (bool, error)
	SetSessionPermissionProfile(sessionID, profile string) error
	SetSessionPermissionAllowDesktop(sessionID string, allow bool) error
	SetSessionPermissionAllowNet(sessionID string, allow bool) error
}

// Units 是会话槽的读写口（Unit 自带锁）。
type Units interface {
	UnitPermissionProfile(sessionID string) (string, bool)
	SetUnitPermissionProfile(sessionID, profile string)
	UnitPermissionAllowDesktop(sessionID string) (bool, bool)
	SetUnitPermissionAllowDesktop(sessionID string, allow bool)
	UnitPermissionAllowNet(sessionID string) (bool, bool)
	SetUnitPermissionAllowNet(sessionID string, allow bool)
}

// View 是视图侧读写口。
//
// `SnapshotSessionID` / `WriteProfile` 由**已经持有视图锁**的调用方使用（实现方不得
// 再取锁）；`ViewSessionID` 由实现方自行持锁，只该在锁外调用。
type View interface {
	ViewSessionID() string
	SnapshotSessionID() string
	WriteProfile(sessionID, profile string, allowDesktop, allowNet bool)
}

// Gate 把目标会话的生效模式与两个能力开关（「允许操作电脑」「允许联网」）写进执行门
// （按会话解析）。nil = 不装配。
type Gate func(sessionID, profile string, allowDesktop, allowNet bool)

// AutoApproval 是审批面的**窄可选**端口：只需要"按会话开关自动放行"这一件事
// （结构满足 `contract.ApprovalBroker` / `backend/limit/approval.ApprovalBroker`，
// 所以宿主无需适配层）。nil = 无审批面。
type AutoApproval interface {
	SetPermissionAutoApprovalFor(sessionID string, on bool)
}

// Deps 是模式用例需要的宿主能力面；全部零依赖可空（空 = 降级而不是报错）。
type Deps struct {
	Settings SettingStore
	Units    Units
	Approval AutoApproval
	View     View
	Gate     Gate
	// DefaultProfile 返回进程默认模式（装配期捕获；空 = confirm）。
	DefaultProfile func() string
	// MapLegacy 把旧档位值折成四模式（ok=false = 未识别/空）。
	//
	// 唯一映射实现在 backend/limit/policy.ProfileForLegacyTier，由装配处注入；
	// nil = 未装配映射：旧值一律 fail-closed 到 confirm（绝不放宽）。
	MapLegacy func(raw string) (string, bool)
}

// fold 把任意持久化值（四模式或旧档位）折成合法模式。
//
// 空/未知值一律 fail-closed 到 confirm：拿不到用户选过的模式时绝不放宽。
func (d Deps) fold(raw string) string {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	if trimmed == "" {
		return string(dto.PermissionProfileConfirm)
	}
	if dto.ValidPermissionProfile(trimmed) {
		return trimmed
	}
	if d.MapLegacy != nil {
		if mapped, ok := d.MapLegacy(trimmed); ok && dto.ValidPermissionProfile(mapped) {
			return mapped
		}
	}
	return string(dto.PermissionProfileConfirm)
}

// EffectiveProfile 返回指定会话生效的权限模式（G4：会话槽优先；未选择回退进程默认）。
//
// 取值口径与执行门一致（SyncGateFor 写进门的正是本函数的结果），因此快照重算出来的
// 值就是 chat 起点会写进门的那个值。
func (d Deps) EffectiveProfile(sessionID string) string {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID != "" && d.Units != nil {
		if value, ok := d.Units.UnitPermissionProfile(sessionID); ok && value != "" {
			return d.fold(value)
		}
	}
	if d.DefaultProfile != nil {
		if def := d.DefaultProfile(); strings.TrimSpace(def) != "" {
			return d.fold(def)
		}
	}
	return string(dto.PermissionProfileConfirm)
}

// EffectiveAllowDesktop 返回指定会话的「允许操作电脑」开关（默认 false）。
func (d Deps) EffectiveAllowDesktop(sessionID string) bool {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID != "" && d.Units != nil {
		if allow, ok := d.Units.UnitPermissionAllowDesktop(sessionID); ok {
			return allow
		}
	}
	return false
}

// EffectiveAllowNet 返回指定会话的「允许联网」开关（默认 false）。
//
// 它是上游 Env.AllowNet 的宿主取值：workspace_write 档的沙箱效果表只有在这个开关
// 为 true 时才含 Net（read_only 永不含、full_access 恒含——那两档由上游说了算）。
func (d Deps) EffectiveAllowNet(sessionID string) bool {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID != "" && d.Units != nil {
		if allow, ok := d.Units.UnitPermissionAllowNet(sessionID); ok {
			return allow
		}
	}
	return false
}

// FullAccessFor 是模式的**兼容派生读面**：full 模式 ⇔ 旧的全权开启。
// 注意它与「允许操作电脑」无关：full + 开关关闭 = 除电脑操作外全通。
func (d Deps) FullAccessFor(sessionID string) bool {
	return d.EffectiveProfile(sessionID) == string(dto.PermissionProfileFull)
}

// Persist 把模式写进会话级设置（"" = 清除该会话的选择）。
// 未装配设置端口时返回 nil：内存态模式是受支持的降级形态，不是错误。
func (d Deps) Persist(sessionID, profile string) error {
	if d.Settings == nil {
		return nil
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return nil
	}
	return d.Settings.SetSessionPermissionProfile(sessionID, profile)
}

// PersistAllowDesktop 把「允许操作电脑」开关写进会话级设置。
func (d Deps) PersistAllowDesktop(sessionID string, allow bool) error {
	if d.Settings == nil {
		return nil
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return nil
	}
	return d.Settings.SetSessionPermissionAllowDesktop(sessionID, allow)
}

// PersistAllowNet 把「允许联网」开关写进会话级设置。
func (d Deps) PersistAllowNet(sessionID string, allow bool) error {
	if d.Settings == nil {
		return nil
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return nil
	}
	return d.Settings.SetSessionPermissionAllowNet(sessionID, allow)
}

// Read 读取该会话持久化的权限模式（"" = 从未选择 / 未装配设置端口 / 读失败）。
//
// 含磁盘读，调用方不得持有宿主的视图锁。读失败按"未选择"处理：模式是增强项，
// 读不到只该退化成进程默认，不该阻断会话切换与恢复。
//
// 旧值映射发生在这里：会话里只有 legacy `permission_tier` 时，经注入的 MapLegacy
// 折成四模式；未知/空值 fail-closed 到 confirm（返回非空值，因此 ApplyStored 会把它
// 落进槽——脏值不会变成"看起来没选过"）。
func (d Deps) Read(sessionID string) string {
	profile, _ := d.readStored(sessionID)
	return profile
}

// readStored 是 Read 的唯一实现，额外回报"这一条是旧档位折来的"（legacy 非空）：
// RestoreFor 用它做一次性写回（doc §4.1 S5），避免把同样的判断再写一遍。
func (d Deps) readStored(sessionID string) (profile, legacy string) {
	if d.Settings == nil {
		return "", ""
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return "", ""
	}
	raw, err := d.Settings.SessionPermissionProfile(sessionID)
	if err != nil {
		return "", ""
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", ""
	}
	if dto.ValidPermissionProfile(strings.ToLower(raw)) {
		return strings.ToLower(raw), ""
	}
	// 只有"确实被映射成合法模式"的值才算 legacy：未知值虽然也会 fold 成 confirm
	// 用于内存态，但**不得**写回覆盖用户数据（写回是持久的，fold 只是本次生效）。
	if d.MapLegacy != nil {
		if mapped, ok := d.MapLegacy(strings.ToLower(raw)); ok && dto.ValidPermissionProfile(mapped) {
			return mapped, raw
		}
	}
	return d.fold(raw), ""
}

// ReadAllowDesktop 读取该会话的「允许操作电脑」开关（未装配/读失败 = false）。
func (d Deps) ReadAllowDesktop(sessionID string) bool {
	if d.Settings == nil {
		return false
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return false
	}
	allow, err := d.Settings.SessionPermissionAllowDesktop(sessionID)
	if err != nil {
		return false
	}
	return allow
}

// ReadAllowNet 读取该会话的「允许联网」开关（未装配/读失败 = false）。
func (d Deps) ReadAllowNet(sessionID string) bool {
	if d.Settings == nil {
		return false
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return false
	}
	allow, err := d.Settings.SessionPermissionAllowNet(sessionID)
	if err != nil {
		return false
	}
	return allow
}

// ApplyStored 把持久化模式与两个能力开关落到该会话的内存槽 + 执行门 + 审批自动放行，
// 并把**视图会话**的生效模式重算进进程快照。
//
// 只写内存态（会话槽/门/审批表/快照字段各自持锁），不阻塞 I/O，因此调用方可以在视图锁
// 临界区内的会话切换之后调用它，让紧随其后的运行时投影直接读到恢复后的模式。
//
// storedProfile 为空表示"从未选择"：**不写会话槽的模式**（未选择 = 回退进程默认），
// 但桌面开关与视图快照仍要落地/重算——切换会话后快照里若留着上一个会话的值，
// 用户看到的就是错的（"以为免审其实要问人"只是别扭，"以为要问人其实免审"是安全问题）。
func (d Deps) ApplyStored(sessionID, storedProfile string, allowDesktop, allowNet bool) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return
	}
	trimmed := strings.TrimSpace(storedProfile)
	if trimmed != "" {
		d.setUnitProfile(sessionID, d.fold(trimmed))
	}
	d.setUnitAllowDesktop(sessionID, allowDesktop)
	d.setUnitAllowNet(sessionID, allowNet)
	d.SyncGateFor(sessionID)
	d.syncApproval(sessionID)
	if d.View == nil || d.View.SnapshotSessionID() != sessionID {
		// 非视图会话（后台冷加载等）：只落地它自己的槽，不改视图快照。
		return
	}
	d.SyncViewLocked(sessionID)
}

// ApplyProfile 把**已校验**的模式与桌面开关落到会话槽 + 执行门 + 审批面（不改视图
// 快照；快照由调用方按自己的发布口径写）。session 切换恢复（ApplyStored）与用户显式
// 切模式（门面 SetPermissionProfile）共用这一处落地动作。
func (d Deps) ApplyProfile(sessionID, profile string, allowDesktop, allowNet bool) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return
	}
	d.setUnitProfile(sessionID, d.fold(profile))
	d.setUnitAllowDesktop(sessionID, allowDesktop)
	d.setUnitAllowNet(sessionID, allowNet)
	d.SyncGateFor(sessionID)
	d.syncApproval(sessionID)
}

// RestoreFor 读回并落地该会话的模式与桌面开关（非锁内衔接场合的便捷入口）。
func (d Deps) RestoreFor(sessionID string) {
	profile, legacy := d.readStored(sessionID)
	d.ApplyStored(sessionID, profile, d.ReadAllowDesktop(sessionID), d.ReadAllowNet(sessionID))
	if legacy != "" && profile != "" {
		// 一次性迁移写回（doc §4.1 S5）：只有旧档位的会话在恢复时改写为模式；
		// store 的 SetSessionPermissionProfile 同一次写入会清空 legacy 字段，因此
		// 下一次启动不会再走这条分支。写失败不阻断恢复——内存态已经按映射值生效，
		// 下一次启动重试即可。
		_ = d.Persist(sessionID, profile)
	}
}

// SyncViewLocked 把 sessionID 的**生效模式**重算进进程快照，保证「快照里的模式 ==
// 该会话真正生效的模式」。调用方持有视图锁，本方法不读盘。
//
// 它存在的理由是一条**不变量**，而不是某一条切换路径的补丁：快照里的
// Runtime.PermissionProfile/AllowDesktop/FullAccess 是 chip 与运行状态面板的唯一
// 读面，任何一次「视图指针换到另一个会话」都必须在同一次临界区里把这些字段重算成
// 本会话的值。漏掉一次，用户看到的就是**上一个会话的模式**——2026-09-17 的切会话
// 路径修过一次，但**进入新会话**这条路径当时漏了：新建会话只清了 Plan/会话/聊天态，
// 模式字段原样留着。方向不对称：上一个是 full 而新会话是 confirm 只是别扭；
// 反过来"看着确认其实全通"是安全问题。
func (d Deps) SyncViewLocked(sessionID string) {
	if d.View == nil {
		return
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" || d.View.SnapshotSessionID() != sessionID {
		return
	}
	d.View.WriteProfile(sessionID, d.EffectiveProfile(sessionID), d.EffectiveAllowDesktop(sessionID), d.EffectiveAllowNet(sessionID))
}

// SyncGateFor 按会话模式同步执行门（G4：chat 起点调用，保证每个会话都按自己的选择
// 运行——后台/新会话不继承其它会话的遗留模式）。
//
// 门是**按会话解析**的：本调用只写目标会话那一格，不会覆盖别的会话已生效的模式——历史
// 缺陷正是「进程级单布尔 + 起点同步」，B 会话起跑会把 A 会话的全权关掉，用户看到「点了
// 全权仍弹审批仍被拒」。
func (d Deps) SyncGateFor(sessionID string) {
	if d.Gate == nil {
		return
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return
	}
	d.Gate(sessionID, d.EffectiveProfile(sessionID), d.EffectiveAllowDesktop(sessionID), d.EffectiveAllowNet(sessionID))
}

func (d Deps) setUnitProfile(sessionID, profile string) {
	if d.Units != nil {
		d.Units.SetUnitPermissionProfile(sessionID, profile)
	}
}

func (d Deps) setUnitAllowDesktop(sessionID string, allow bool) {
	if d.Units != nil {
		d.Units.SetUnitPermissionAllowDesktop(sessionID, allow)
	}
}

func (d Deps) setUnitAllowNet(sessionID string, allow bool) {
	if d.Units != nil {
		d.Units.SetUnitPermissionAllowNet(sessionID, allow)
	}
}

// syncApproval 同步审批面：full 模式的会话切回来不该再问人（审批自动放行是会话级
// 决定）。桌面开关不影响这里——Desktop 调用由执行门的 desktopDeny 直接拒绝，不走审批。
func (d Deps) syncApproval(sessionID string) {
	if d.Approval == nil {
		return
	}
	d.Approval.SetPermissionAutoApprovalFor(sessionID, d.FullAccessFor(sessionID))
}
