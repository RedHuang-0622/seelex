package dto

import "strings"

// permission.go 是「员工权限装配」的跨层词汇：**路由组名 + 位值**。
//
// 生态位：权责模型（主体 × 路由组 × 位 × 动作）的可执行形态在
// backend/tool/registry（PermissionGate / EmployeePermission）；这里只放**前端与后端
// 共用的那一份字面量**——前端要按组渲染"逐格装配"的权限面板，后端要在写入侧
// 校验这些格子，两边必须是同一个集合，否则一个拼写错误会静默变成"没分配"。
//
// 唯一事实：组名与位值的字面量定义在这里，backend/tool/registry 的 Group* / bit*
// 常量是它们的别名（不是第二份定义）。任何一侧新增组名，另一侧跟着改别名即可。

// 路由组名（与 seele.yaml permission.groups 的默认组分封一致）。
const (
	PermissionGroupRO        = "ro"         // 读簇：不改任何共享状态
	PermissionGroupRW        = "rw"         // 写簇：项目文件 + 自有工作台
	PermissionGroupRWSession = "rw_session" // 写簇：本会话可变 transcript
	PermissionGroupRWDesktop = "rw_desktop" // 写簇：共享外设（一块桌面）
	PermissionGroupCTL       = "ctl"        // 叫停 loop 簇：结束 / 挂起 / 派生 / 装载执行结构
	// PermissionGroupADM 是内部路由组：承载改变能力面本身的工具（插件 / Skill /
	// MCP 装载等）。它不是用户可勾选的权限标签；旧 admin / adm 读取时迁移为 bash。
	PermissionGroupADM = "adm"
	// PermissionGroupBash 是命令执行能力：bash / bash_bg / job_*。
	// 它与文件写入分开，避免“能改文件”被误读成“能执行任意 shell”。
	PermissionGroupBash = "bash"
	// PermissionGroupSched 是**定时任务运维**窄组：创建 / 修改 / 启停 / 删除 /
	// 立即运行定时任务（scheduled_task_manage）。
	//
	// 生态位：它改的是**调度台账**（任务定义与运行节奏），不是项目文件、不是会话
	// 工作台、也不是团队循环控制流。之所以不与 ctl 同组：ctl 还承载 subagents_dispatch
	// / team_* / im_send 这些"谁有权编排、谁有权对外发言"的控制面，放宽 ctl 等于
	// 顺手把控制面开放给子代理；worker 要的是"管理自动化任务"这一件事，就该只开这
	// 一件事。只读看板 scheduled_task_board 仍在 ro 组（所有主体都能看）。
	PermissionGroupSched = "sched"
	// PermissionGroupAgentManage 是 Agent Profile 目录运维窄组（agent_list/get/create/update/delete）。
	PermissionGroupAgentManage = "agent_manage"
)

// 位值（r=4 / w=2 / x=1，与 Seele 权限框架的位口径同源）。
const (
	PermissionBitRead    uint8 = 4
	PermissionBitWrite   uint8 = 2
	PermissionBitExecute uint8 = 1
	PermissionBitAll     uint8 = PermissionBitRead | PermissionBitWrite | PermissionBitExecute
)

// PermissionGroupNames 返回规范组序（装配面板的"格子顺序"）。
//
// 返回的是新切片：调用方随自己的展示需要排序/裁剪，不会改到这份词表本身。
func PermissionGroupNames() []string {
	return []string{
		PermissionGroupRO, PermissionGroupRW, PermissionGroupRWSession,
		PermissionGroupRWDesktop, PermissionGroupCTL, PermissionGroupBash,
		// sched（定时任务运维）同样追加在末尾：既有组序是装配面板的格子顺序，
		// 新增窄组不重排老组。
		PermissionGroupSched,
	}
}

// ValidPermissionGroup 报告 group 是否是已知路由组。
//
// 为什么必须枚举（而不是"未知组名给 0 位"）：装配期的一个拼写错误
// （"readonly" 当成组名、"rw-project"）在运行时等价于"这一格没分配"——用户以为
// 给员工开了写项目，实际什么都没开，而且没有任何报错面。写入侧报错，装配方
// 立刻看得见。
func ValidPermissionGroup(group string) bool {
	for _, name := range PermissionGroupNames() {
		if group == name {
			return true
		}
	}
	return false
}

// NormalizePermissionGroups 规整一份"逐格装配"的权限：校验组名与位值，返回**独立
// 副本**（不共享调用方的 map）。
//
// 语义边界（就写在写入侧，免得运行时再猜）：
//   - 返回 nil 表示**没有显式装配**（空 map / nil）→ 装配期按 ToolsPolicy 档位派生；
//   - 非 nil（哪怕全是 0 位）表示**显式装配**→ 逐组以它为准（0 位 = 这一族能力
//     明确不开，而不是"继承默认"）。
//
// 这个区分是刻意的：`{"rw": 0}` 与"没写 rw"必须是两件事，否则"收回一格能力"
// 就没法表达——收回写权限会退化成继承默认（而默认可能恰好有写权限）。
func NormalizePermissionGroups(groups map[string]uint8) (map[string]uint8, error) {
	if len(groups) == 0 {
		// "没显式装配"用**空 map**而不是裸 `nil, nil` 表达：语义与 nil 完全等价
		// （调用方一律看 len，见 docs 里那条"空 map / nil 同类"），但静态门禁
		// 禁止非测试代码出现 `return nil, nil`（它通常是吞掉错误的信号）。
		return map[string]uint8{}, nil
	}
	normalized := make(map[string]uint8, len(groups))
	for group, bits := range groups {
		canonical := CanonicalPermissionGroup(group)
		if !ValidPermissionGroup(canonical) {
			return nil, &PermissionGroupError{Group: group, Reason: "未知路由组（取值见 dto.PermissionGroupNames）"}
		}
		if bits&^PermissionBitAll != 0 {
			return nil, &PermissionGroupError{Group: group, Reason: "位值越界（r=4 / w=2 / x=1，最大 7）"}
		}
		normalized[canonical] |= bits
	}
	return normalized, nil
}

// CanonicalPermissionGroup 把旧版保存值迁移到当前能力词表。
//
// 2026-11-22 起 `ssh.userspace` / `ssh` 随远端能力一并删除：未知组由
// NormalizePermissionGroups 显式报错，不做静默降级。
//
// 2026-10-25 起用户侧 `admin` 改名为 `bash`：命令执行与文件写入分离。旧
// `admin` / `adm` 继续可读，写入侧统一落成 `bash`；内部 adm 路由组仍承载能力面
// 管理工具，但不进入公开权限标签表。
func CanonicalPermissionGroup(group string) string {
	switch strings.ToLower(strings.TrimSpace(group)) {
	case "admin", "adm":
		return PermissionGroupBash
	default:
		return strings.ToLower(strings.TrimSpace(group))
	}
}

// PermissionProfile 是权限 v2 的**唯一产品词表**：上游 defaultpolicy.Mode 的四项
// 预设（confirm / auto_high / plan / full）。
//
// 它与旧档位（manual/edit/auto/full）不是并列的第二套产品面：旧档位只是历史
// 持久化键，读时经 backend/limit/policy.NormalizeProfileValue 折算成这里的值，
// 写入一律只写 profile。下游不得自造第五个模式名。
type PermissionProfile string

const (
	// PermissionProfileConfirm 变更前确认：workspace_write × approval=all。
	PermissionProfileConfirm PermissionProfile = "confirm"
	// PermissionProfileAutoHigh 自主编辑：workspace_write × approval=high。
	PermissionProfileAutoHigh PermissionProfile = "auto_high"
	// PermissionProfilePlan 计划模式：read_only × approval=high（读更宽、写更严）。
	PermissionProfilePlan PermissionProfile = "plan"
	// PermissionProfileFull 完全访问：full_access × approval=never。
	PermissionProfileFull PermissionProfile = "full"
)

// PermissionProfileInfo 是四模式展示目录项（前端按序渲染；id 是唯一事实）。
type PermissionProfileInfo struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Short       string `json:"short"`
	Description string `json:"description"`
}

// PermissionProfiles 返回四模式展示目录。
//
// **顺序不是自动度升序**：confirm → auto_high → plan → full。plan 排在
// auto_high 之后，因为 plan 的读更宽（只读全开）而写更严（任何改动都拒绝），
// 它不是"比 auto_high 更宽的自动度"，而是另一条轴上的预设。
func PermissionProfiles() []PermissionProfileInfo {
	return []PermissionProfileInfo{
		{ID: string(PermissionProfileConfirm), Label: "变更前确认", Short: "确认",
			Description: "项目写、命令与桌面操作都要先问；只读免审（默认）"},
		{ID: string(PermissionProfileAutoHigh), Label: "自主编辑", Short: "自主",
			Description: "项目文件写免问；高风险命令、桌面与对外操作仍先问"},
		{ID: string(PermissionProfilePlan), Label: "计划模式", Short: "计划",
			Description: "只读与提方案；任何改动、执行或桌面操作都拒绝"},
		{ID: string(PermissionProfileFull), Label: "完全访问", Short: "完全",
			Description: "全部能力放行；破坏性/逃逸构造仍由沙箱判据拦截（是否可操作电脑由独立开关决定）"},
	}
}

// PermissionProfileIDs 返回四模式 id 序列（展示顺序，装配/校验/测试用）。
func PermissionProfileIDs() []string {
	infos := PermissionProfiles()
	ids := make([]string, 0, len(infos))
	for _, info := range infos {
		ids = append(ids, info.ID)
	}
	return ids
}

// ValidPermissionProfile 报告 profile 是否是四模式之一。
func ValidPermissionProfile(profile string) bool {
	for _, info := range PermissionProfiles() {
		if info.ID == profile {
			return true
		}
	}
	return false
}

// NormalizePermissionProfile 规整四模式 id：空（未选择）→ confirm（最保守）；
// 未识别 → 报错。写入侧宁可显式失败，也不静默落到 full。
func NormalizePermissionProfile(profile string) (string, error) {
	normalized := strings.ToLower(strings.TrimSpace(profile))
	if normalized == "" {
		return string(PermissionProfileConfirm), nil
	}
	if ValidPermissionProfile(normalized) {
		return normalized, nil
	}
	return "", &PermissionProfileError{Profile: profile}
}

// PermissionProfileError 是四模式 id 非法（承载原值，便于界面直接报出用户输入）。
type PermissionProfileError struct{ Profile string }

func (e *PermissionProfileError) Error() string {
	if e == nil {
		return "权限模式非法"
	}
	return "权限模式 " + e.Profile + " 非法（取值见 dto.PermissionProfileIDs）"
}

// PermissionProfileIsFullAccess 报告 profile 是否等价旧 full_access。
func PermissionProfileIsFullAccess(profile string) bool {
	normalized, err := NormalizePermissionProfile(profile)
	return err == nil && normalized == string(PermissionProfileFull)
}

// PermissionProfileFromFullAccess 把旧二元口径映射成 profile（on → full，
// off → confirm）。
func PermissionProfileFromFullAccess(on bool) string {
	if on {
		return string(PermissionProfileFull)
	}
	return string(PermissionProfileConfirm)
}

// legacy: 仅读时映射。四模式（PermissionProfile）是唯一写入/展示词表；下面的
// 四个常量只是**旧持久化键的字面量**，只允许出现在“解析旧会话设置 / 旧定时任务
// 记录 / 旧插件 preset”的迁移分支里。它们不是第二套产品面，也不再有目录、校验函数
// 或归一函数——档位目录（PermissionTiers/Info/IDs/Normalize）已在权限 v2 M3 删除；
// 旧值→模式的唯一映射实现在 backend/limit/policy.ProfileForLegacyTier
// （调上游 defaultpolicy.MigrateLegacyTier：manual→confirm / edit,auto→auto_high /
// full→full）。未知/空值 fail-closed 到 confirm。
const (
	PermissionTierManual = "manual" // legacy → confirm
	PermissionTierEdit   = "edit"   // legacy → auto_high
	PermissionTierAuto   = "auto"   // legacy → auto_high
	PermissionTierFull   = "full"   // legacy → full
)

// PermissionGroupError 是权限格子规整失败（承载坏格子，便于装配方直接报出用户
// 填错的那一格，而不是一句"参数非法"）。
type PermissionGroupError struct {
	Group  string
	Reason string
}

func (e *PermissionGroupError) Error() string {
	if e == nil {
		return "权限格子非法"
	}
	return "权限格子 " + e.Group + " 非法: " + e.Reason
}
