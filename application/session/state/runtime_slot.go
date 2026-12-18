package sessionstate

import (
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/contract/protocol"
)

// ComposerText 返回本会话未发送输入草稿正文。
func (unit *SessionUnit) ComposerText() string {
	if unit == nil {
		return ""
	}
	unit.mu.Lock()
	defer unit.mu.Unlock()
	return unit.Composer.Text
}

// SetComposerText 写入本会话未发送输入草稿（调用方负责持久化；空正文
// 仍更新时间戳，表示草稿曾存在后清空）。
func (unit *SessionUnit) SetComposerText(text string, updatedAt time.Time) {
	if unit == nil {
		return
	}
	unit.mu.Lock()
	unit.Composer.Text = text
	unit.Composer.UpdatedAt = updatedAt
	unit.mu.Unlock()
}

// EffortLevel 返回本会话选择的 effort 级别（空 = 未选择，回退进程默认）。
func (unit *SessionUnit) EffortLevel() string {
	if unit == nil {
		return ""
	}
	unit.mu.Lock()
	defer unit.mu.Unlock()
	return unit.Effort
}

// SetEffortLevel 写入本会话的 effort 选择（运行守卫由调用方持有：目标会话
// idle 时才允许变更）。
func (unit *SessionUnit) SetEffortLevel(level string) {
	if unit == nil {
		return
	}
	unit.mu.Lock()
	unit.Effort = level
	unit.mu.Unlock()
}

// PermissionProfile 返回本会话的权限模式选择（ok=false = 未选择，回退进程
// 默认）。G4：每个会话保存自己的选择，切换/新建后互不覆盖。
func (unit *SessionUnit) PermissionProfile() (profile string, ok bool) {
	if unit == nil {
		return "", false
	}
	unit.mu.Lock()
	defer unit.mu.Unlock()
	return unit.permissionProfile, unit.permissionProfileSet
}

// SetPermissionProfile 写入本会话的权限模式选择（chat 起点按生效模式同步引擎门；
// 未选择会话回退进程默认，不继承其它会话的遗留模式）。
func (unit *SessionUnit) SetPermissionProfile(profile string) {
	if unit == nil {
		return
	}
	unit.mu.Lock()
	unit.permissionProfile = profile
	unit.permissionProfileSet = true
	unit.mu.Unlock()
}

// PermissionAllowDesktop 返回本会话的「允许操作电脑」开关（ok=false = 无会话单元，
// 等价默认 false；开关与模式选择相互独立，不能拿 permissionProfileSet 当读取门禁，
// 否则从未显式选过模式的新会话会永远读回 false）。
func (unit *SessionUnit) PermissionAllowDesktop() (allow bool, ok bool) {
	if unit == nil {
		return false, false
	}
	unit.mu.Lock()
	defer unit.mu.Unlock()
	return unit.permissionAllowDesktop, true
}

// SetPermissionAllowDesktop 写入本会话的「允许操作电脑」开关。
func (unit *SessionUnit) SetPermissionAllowDesktop(allow bool) {
	if unit == nil {
		return
	}
	unit.mu.Lock()
	unit.permissionAllowDesktop = allow
	unit.mu.Unlock()
}

// PermissionAllowNet 返回本会话的「允许联网」开关（ok=false = 无会话单元，等价默认
// false；与模式选择相互独立，不能拿 permissionProfileSet 当读取门禁）。
func (unit *SessionUnit) PermissionAllowNet() (allow bool, ok bool) {
	if unit == nil {
		return false, false
	}
	unit.mu.Lock()
	defer unit.mu.Unlock()
	return unit.permissionAllowNet, true
}

// SetPermissionAllowNet 写入本会话的「允许联网」开关。
func (unit *SessionUnit) SetPermissionAllowNet(allow bool) {
	if unit == nil {
		return
	}
	unit.mu.Lock()
	unit.permissionAllowNet = allow
	unit.mu.Unlock()
}

// FullAccessMode 是模式的**兼容派生读面**（ok=false = 未选择，回退进程默认）：
// full 模式 ⇔ 旧的全权开启。便于既有调用/测试按二元口径读会话选择。
func (unit *SessionUnit) FullAccessMode() (on bool, ok bool) {
	profile, ok := unit.PermissionProfile()
	if !ok {
		return false, false
	}
	return profile == string(dto.PermissionProfileFull), true
}

// SetFullAccessMode 是**兼容写面**：true → full 模式、false → confirm 模式。
// 它**不改**「允许操作电脑」开关（二者独立）。
func (unit *SessionUnit) SetFullAccessMode(on bool) {
	unit.SetPermissionProfile(dto.PermissionProfileFromFullAccess(on))
}

// SetRuntimeState 把一次运行时投影写入本会话槽（深拷贝：投影的 slice
// 与调用方后续写入互不 alias）。
func (unit *SessionUnit) SetRuntimeState(state model.RuntimeState) {
	if unit == nil {
		return
	}
	unit.mu.Lock()
	unit.Runtime = model.CloneRuntimeState(state)
	unit.mu.Unlock()
}

// RuntimeState 返回本会话运行时投影槽的深拷贝（无槽内容时返回零值）。
func (unit *SessionUnit) RuntimeState() model.RuntimeState {
	if unit == nil {
		return model.RuntimeState{}
	}
	unit.mu.Lock()
	defer unit.mu.Unlock()
	return model.CloneRuntimeState(unit.Runtime)
}

// RuntimeStateLoaded 报告本会话运行时投影槽是否已写入过（区分「槽为空」
// 与「尚未投影」；判断依据是任意会话专属/投影字段非零，而非零值字段语义）。
func (unit *SessionUnit) RuntimeStateLoaded() bool {
	if unit == nil {
		return false
	}
	unit.mu.Lock()
	defer unit.mu.Unlock()
	runtime := unit.Runtime
	return runtime.Model != "" || runtime.Plugin != "" ||
		runtime.Effort != "" || len(runtime.VisibleTools) > 0 ||
		len(runtime.Skills) > 0 || runtime.Tokens != "" ||
		runtime.Plan != nil || len(runtime.WorkTable) > 0
}

// SnapshotRevision 返回本会话快照修订号（未发生任何会话事件时为 0）。
func (unit *SessionUnit) SnapshotRevision() uint64 {
	if unit == nil {
		return 0
	}
	unit.mu.Lock()
	defer unit.mu.Unlock()
	return unit.Revision
}

// BumpSnapshotRevision 递增并返回本会话快照修订号（INV-G5：会话级修订推进，与
// 进程 Snapshot.Revision 分离；调用方负责在发布会话事件时同步使用返回值）。
func (unit *SessionUnit) BumpSnapshotRevision() uint64 {
	if unit == nil {
		return 0
	}
	unit.mu.Lock()
	unit.Revision++
	revision := unit.Revision
	unit.mu.Unlock()
	return revision
}
