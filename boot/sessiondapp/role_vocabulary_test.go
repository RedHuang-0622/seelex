package sessiondapp

import "github.com/RedHuang-0622/seelex/boot/shared"

// role_vocabulary_test.go —— 角色词表的**测试侧**别名。
//
// 生产文件不再导出角色常量（内核不认角色，角色差异只在 boot/shared 的装配表里）；
// 用例仍按名字写，读的是 boot/shared 那一份事实源。
const (
	SessiondRoleSession    = shared.SessiondRoleSession
	SessiondRoleSubsession = shared.SessiondRoleSubsession
	SessiondRoleDotSession = shared.SessiondRoleDotSession
)
