package plugin

// curated_permission_tiers.go —— 旧插件 preset 允许声明的权限档词表（legacy）。
//
// 权限 v2 S4 起产品面是四模式（confirm/auto_high/plan/full），但
// `plugins/curated.yaml` 的既有 preset 仍写 manual/edit/auto/full。这里用 dto 的
// legacy 常量而不是第二份字面量；preset 迁移到 permission_profile 后整块删除。
//
// 单独成文件而不是挂在 curated.go：curated.go 已贴住 BM001 文件预算，词表本身
// 与"读 curated 源"不是同一职责。

import "github.com/RedHuang-0622/seelex/contract/dto"

var curatedPermissionTiers = map[string]bool{
	dto.PermissionTierManual: true, dto.PermissionTierEdit: true,
	dto.PermissionTierAuto: true, dto.PermissionTierFull: true,
}
