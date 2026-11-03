package port

// policy.go —— 策略旋钮面（owner：`application/policy`；板侧 unit：policyunit）。
//
// 两个接口在这里并排放，是因为它们的**不变量是同一张表的两面**：`Switches` 是
// "当前生效值 + 即时旋钮"，`RoleSettings` 是同一张策略表的角色视图。plan §1 的
// 判定把 `RoleSettings` 的 12 个读写压成 `policy.read/write` 两个协议方法，正是
// 因为它们同源（不是 12 件事，是一个 state 的三个视图）。
//
// **关键/边缘在这一个 unit 内是混合的**（plan §4 的对齐规则）：读关键、写边缘
// （档位旋钮坏了只让那排按钮退场）。所以这里必须是两个接口而不是一个"全有或全无"
// 的宽接口——焊死之后就没法给读面配关键失败、给写面配兜底上报。
//
// 形状来源：`gui/dependencies.go` 的同名接口（D2）。这些方法原本都不带 ctx：
// 档位是即时旋钮，owner 从来没有读过那个形参。W1 的第二批（补 `ctx` + `error`）
// 逐个判定它们该不该有——判定结果写在这里，不许留"注释说有、签名说没有"。
//
// D23（2026-11-03 收口）：**ctx 一律补**。`error` 仍按 D21 逐格判定（只有真会失败的
// 6 格补），但 `ctx` 不作为可选项——端口是跨进程契约，W4 之后这些旋钮逐个走 D22
// 隧道，届时每格都要 `ctx`。`SetFullAccess` / `SessionReleaseWindow` 的 `ctx` 在
// mono 形态下由 `boot` 适配器丢弃并注明理由。

// 线上现状（W3 记账，C3）：这两面今天**没有任何线上方法**——`contract/hub` 的
// `DriverToBoardMethods()` 里没有 `policy.*`，`application/hub/server` 的 `methodHandlers`
// 里也没有任何 policy 条目。也就是说它们是**mono 专有声明**；上面那套"拆成两个接口"的
// 理由要等 W4 真把 `policy.read/write` 搬上协议才生效。本批**不新增协议方法**，
// 也**不摆空壳**（空壳会让驱动以为旋钮能转，而事实是每次调用都失败）。
// 逐格台账在 `driver/hubclient/mono_only.go`，机器判据在
// `test/driver_policy_workspace_mono_only_test.go`。

import (
	"context"
)

// Switches 是用户的策略旋钮（唯一 owner：`application/policy` 的 SwitchApplication）：
// 权限档位（全权开关 / manual·edit·auto·full 档）与 composer 底部的选择
// （推理强度 / 循环次数 / 会话驻留窗口 / effort / 插件切换）。
//
// 这些方法与 `Subscribe*` 不同：它们**不返回**活对象，全部是"设一下、读一下"，
// 跨进程之后仍然是同形（值的传输没有语义损失）。
type Switches interface {
	// SetFullAccess 切全权档并返回**真正生效**的值。它写盘（持久化档位 + 运行时
	// 档位 + 审批自动位），失败必须让调用方看见，所以带 error（D21）。
	SetFullAccess(ctx context.Context, on bool) (bool, error)
	SetPermissionTier(ctx context.Context, tier string) (string, error)
	SwitchEffort(ctx context.Context, level string) error
	SetReasoningEffort(ctx context.Context, effort string) error
	SetLoopLimit(ctx context.Context, limit int) error
	SetSessionReleaseWindow(ctx context.Context, window int) (int, error)
	// SessionReleaseWindow 是纯内存状态位读（owner 只回一个 int，不碰磁盘、不碰
	// 传输）：没有可失败的动作，因此不返回 error（D21）。
	SessionReleaseWindow(ctx context.Context) int
	SwitchPlugin(ctx context.Context, name string) error
}

// RoleSettings 是"设置 → 角色设置"的写读面（唯一 owner：`application/policy` 的
// RoleApplication）。
//
// 三条读路径（PermissionVector / PermissionRoles / RoleDefaultVector）与六条写路径都
// 只是把归一后的 (sessionID, role) 交给 owner：登记优先、缺失按五级链路解析这套判据
// 在 owner 里，端口一格都不重算。
//
// 角色默认向量（RoleDefaultVector / SetRoleDefaultVector）是**跨会话**的那一份，会话
// 登记压在它之上；explicit=false 表示这个角色没定过默认，此时 Vector 是链路解析结果。
// 空 account = 未设置，由账号池按角色选择；空向量 = 显式不给任何能力。
type RoleSettings interface {
	RolePermissionVector(ctx context.Context, sessionID, role string) ([]string, error)
	SetRolePermissionVector(ctx context.Context, sessionID, role string, vector []string) error
	RoleDefaultVector(ctx context.Context, sessionID, role string) ([]string, bool, error)
	SetRoleDefaultVector(ctx context.Context, sessionID, role string, vector []string) error
	RoleAccount(ctx context.Context, sessionID, role string) (string, bool, error)
	SetRoleAccount(ctx context.Context, sessionID, role, account string) error
	RoleInheritMainAgent(ctx context.Context, sessionID, role string) (bool, error)
	SetRoleInheritMainAgent(ctx context.Context, sessionID, role string, inherit bool) error
	RoleSSHUserSpaces(ctx context.Context, sessionID, role string) ([]string, error)
	RoleDefaultSSHUserSpaces(ctx context.Context, sessionID, role string) ([]string, error)
	SetRoleSSHUserSpaces(ctx context.Context, sessionID, role string, paths []string) error
	SetRoleSessionSSHUserSpaces(ctx context.Context, sessionID, role string, paths []string) error
}
