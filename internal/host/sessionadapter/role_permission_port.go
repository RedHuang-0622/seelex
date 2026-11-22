package sessionadapter

// role_permission_port.go 是「角色默认账号」在装配侧的落地：把会话端口的
// `roleDefaultPort` 可选能力补齐——
//
//	RoleAccount / SetRoleAccount —— 角色默认使用的账号（键 (sessionID, role)，
//	                               按会话所属项目落盘在 store/role）
//
// 生态位（为什么是适配层）：
//   - 事实源只有一处：store/role.PermissionStore（按项目一份文件、一把文件锁）。
//     本文件只做"会话 → 项目 → 记录"的转发，不缓存第二份。
//   - 权限 v2 S3c（2026-11-22）删除了本文件里的权限向量读写、五层来源与继承
//     mainagent：判定已唯一收敛到 `defaultpolicy.Judge`（工具声明 + 两旋钮 +
//     被委派面 mandate），角色级权限向量不再有判定消费者，也不需要在这里列层。

import (
	"errors"
	"strings"

	storerole "github.com/RedHuang-0622/seelex/store/role"
)

// rolePermissionStore 返回本端口的登记存储（存储未装配时 nil）。
func (port SessionPort) rolePermissionStore() *storerole.PermissionStore {
	return port.RolePermissions
}

// rolePermissionProject 解析会话归属的项目（登记的键是 (项目, 角色)）。
//
// 与 SetSessionMeta / SetSessionPermissionProfile 同一条解析（granular 的
// ResolveProjectForSession）：归属按"数据实际所在"定位，不按当前活跃写作用域猜。
func (port SessionPort) rolePermissionProject(sessionID string) string {
	if port.Manager == nil {
		return ""
	}
	return port.granular().ResolveProjectForSession(sessionID)
}

// RoleAccount 实现 roleDefaultPort：读单个角色的默认账号；第二个返回值报告
// "是否定过"。
func (port SessionPort) RoleAccount(sessionID, role string) (string, bool, error) {
	storage := port.rolePermissionStore()
	if storage == nil {
		return "", false, errors.New("role account: session storage is not assembled")
	}
	return storage.RoleAccount(port.rolePermissionProject(sessionID), strings.TrimSpace(role))
}

// SetRoleAccount 实现 roleDefaultPort：写一个角色的默认账号。
func (port SessionPort) SetRoleAccount(sessionID, role, account string) error {
	storage := port.rolePermissionStore()
	if storage == nil {
		return errors.New("role account: session storage is not assembled")
	}
	return storage.SetRoleAccount(port.rolePermissionProject(sessionID), strings.TrimSpace(role), strings.TrimSpace(account))
}
