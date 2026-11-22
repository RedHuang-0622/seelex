package policy

// Deprecated: 判定已切到 defaultpolicy（权限 v2 S2；S3 删除本层的判定参与面）。

// tiers.go —— 主会话权限档位（tier）在 seelex 侧的**向量预设**。
//
// 2026-10-16 从 seelebridge/tools/permission_tiers.go 归位（M2-C4）；
// 2026-10-21 起档位不再是"删规则的表覆盖"，而是**一份权限向量**（预设）：
//
// 旧实现（已删除）：每个档位复制一份 PermissionConfig、按工具名剪掉若干 ask 规则、
// 逼出一个按档位预构建的 checker。它有两个结构性问题：
//   - 同一件事有两处判据：规则表（base）与剪过的规则表（tier）要永远保持"只差那几条"，
//     任何一侧新增 ask 规则都会让两边悄悄分叉；
//   - 档位与"位"脱钩：剪规则只改"问不问"，不改"有没有"，于是新能力面（组）进来时
//     档位不会被自动纳入审查。
//
// 历史实现（本文件保留的只剩预设表与读面）：档位就是**一组能力标签**（= 路由组名，
// 词表在 contract/dto）。权限 v2 S3a 起"展开成组→位"的判定面（vector.go 的
// CellsForVector）已删除：判定改由上游 defaultpolicy.Judge 的两旋钮承担，档位只是
// 旧持久化键的读面，经 MigrateLegacyTier 折算成模式。下面的预设表与 TierVector 在
// S3b（档位写面退场）之前仍被诊断/迁移用例读取，不再参与判定。

// 因此档位之间只差"给了哪几族能力"，不再有第二份规则表。危险命令（bash 的 deny
// 规则）与规则层的 ask 判定**不受档位影响**：deny 在任何档位下都硬拦（含 full，
// 这是旧实现 full=BypassAll 的一处收紧）。
//
// 分级（升序 = 自动度递增；id 是持久化键，不可改，语义由下面的预设表定义）：
//
//	manual  读 + 本会话工作台 + 控制流 + 定时任务运维   项目写与命令仍提权
//	edit    再加项目写（rw）                      文件写免审批，命令仍提权
//	auto    再加命令执行（bash）                  命令免审批，危险命令仍硬拦
//	full    全部公开组能力                        含共享桌面；仅危险命令硬拦
//
// 2026-10-25 起命令执行从 rw 拆到独立 bash 组，edit 与 auto 因此恢复可表达的
// 产品差异；内部 adm 路由组不进入公开档位向量。
//
// 2026-11-22 起定时任务写入口从 ctl 拆到独立 sched 窄组。sched 跟随 ctl 进入
// **所有**档位（含最窄的 manual）：它不是"更宽的自动度"，而是"我能不能管理自己
// 的自动化任务"——从 ctl 移走后若只在 full 出现，等于主代理在默认档位下静默
// 失去这项能力（行为回退），与用户裁决"master 也要有自动化任务管理"相反。

import (
	"github.com/RedHuang-0622/seelex/contract/dto"
)

// TierPreset 是一个档位的向量预设：授予的路由组（缺组 = 断位）。
type TierPreset struct {
	// Groups 是授予的路由组名（= 权限向量标签，唯一词表在 dto）。
	Groups []string
}

// DefaultPermissionTiers 返回档位目录（跨层词表的唯一事实在 dto）。
func DefaultPermissionTiers() []dto.PermissionTierInfo {
	return dto.PermissionTiers()
}

// tierPresets 是档位 → 向量的**唯一**预设表。
//
// 用有序切片而不是 map：档位目录的展示顺序由 dto 定，这里的顺序只影响"更宽的档
// 在更后面"这一可读性，不参与判定。
var tierPresets = map[string]TierPreset{
	dto.PermissionTierManual: {Groups: []string{GroupRO, GroupRWSession, GroupCTL, GroupSched}},
	dto.PermissionTierEdit:   {Groups: []string{GroupRO, GroupRWSession, GroupCTL, GroupSched, GroupRW}},
	dto.PermissionTierAuto:   {Groups: []string{GroupRO, GroupRWSession, GroupCTL, GroupSched, GroupRW, GroupBash}},
	dto.PermissionTierFull: {
		Groups: []string{
			GroupRO, GroupRWSession, GroupCTL, GroupSched, GroupRW, GroupRWDesktop, GroupBash,
		},
	},
}

// TierVector 返回档位的权限向量预设（= 该档授予的组）。
//
// 未识别 / 空档位按 manual 处理（写入侧 NormalizePermissionTier 已挡，这里只是
// 防御）：拿不到"用户选过的档"时回落到最窄的一档，绝不放宽。
//
// 返回新切片：调用方（执行面）可以随自己的需要拼接/加 `!tag`，不会改到预设本身。
func TierVector(tier string) []string {
	normalized, err := dto.NormalizePermissionTier(tier)
	if err != nil {
		normalized = dto.PermissionTierManual
	}
	preset, ok := tierPresets[normalized]
	if !ok {
		preset = tierPresets[dto.PermissionTierManual]
	}
	return append([]string(nil), preset.Groups...)
}
