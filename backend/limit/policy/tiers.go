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
// 词表在 contract/dto）。权限 v2 S3a 起"展开成组→位"的格位表已删除：判定改由上游
// defaultpolicy.Judge 的两旋钮承担，档位只是旧持久化键的读面，经 MigrateLegacyTier
// 折算成模式。S3b 又删除了 `TierVector`：档位的权限向量不再有消费者，本文件只保留
// 档位目录转发与档位键占位，等 S4 与四模式芯片同批替换。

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

// TierPreset 是档位键的占位（权限 v2 S3b）。
//
// 原来的 `Groups` 字段（授予的路由组 = 权限向量）只被 `TierVector` 读取；判定切到
// 两旋钮后 TierVector 删除，字段随之删除。表体与键集合保留到 S4：四模式芯片替换
// 档位入口时按这份键集合做迁移（见 docs/arch/permission-model-v2.md §4.1）。
type TierPreset struct{}

// DefaultPermissionTiers 返回档位目录（跨层词表的唯一事实在 dto）。
func DefaultPermissionTiers() []dto.PermissionTierInfo {
	return dto.PermissionTiers()
}

// tierPresets 保留档位键集合（manual/edit/auto/full），值在 S3b 已无内容。
//
// 它不再被任何运行时读面消费；保留是为了让 S4 的四模式迁移有唯一的键清单，
// 避免届时就地新建第二份枚举。
var tierPresets = map[string]TierPreset{
	dto.PermissionTierManual: {},
	dto.PermissionTierEdit:   {},
	dto.PermissionTierAuto:   {},
	dto.PermissionTierFull:   {},
}
