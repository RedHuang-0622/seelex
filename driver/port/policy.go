package port

// policy.go —— 策略旋钮面（owner：`application/policy`；板侧 unit：policyunit）。
//
// 两个接口在这里并排放：`Switches` 是"当前生效值 + 即时旋钮"，`RoleSettings` 是
// 角色设置里剩下的**账号默认**读写。plan §1 的判定把 `RoleSettings` 的读写压成
// `policy.read/write` 两个协议方法，沿用同一层端口。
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

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// Switches 是用户的策略旋钮（唯一 owner：`application/policy` 的 SwitchApplication）：
// 权限模式（confirm/auto_high/plan/full +「允许操作电脑」收窄开关）与 composer
// 底部的选择（推理强度 / 循环次数 / 会话驻留窗口 / effort / 插件切换）。
//
// 这些方法与 `Subscribe*` 不同：它们**不返回**活对象，全部是"设一下、读一下"，
// 跨进程之后仍然是同形（值的传输没有语义损失）。
type Switches interface {
	// SetFullAccess 切全权档并返回**真正生效**的值。它写盘（持久化模式 + 运行时
	// 模式 + 审批自动位），失败必须让调用方看见，所以带 error（D21）。
	// 它**不**自动打开「允许操作电脑」。
	SetFullAccess(ctx context.Context, on bool) (bool, error)
	// SetPermissionProfile 切视图会话的权限模式并返回真正生效的模式（四模式 id）。
	SetPermissionProfile(ctx context.Context, profile string) (string, error)
	// SetAllowDesktop 切视图会话的「允许操作电脑」开关并返回真正生效的值。
	SetAllowDesktop(ctx context.Context, on bool) (bool, error)
	// SetAllowNet 切视图会话的「允许联网」开关并返回真正生效的值。
	// 它不是第五个模式：只决定 workspace_write 档的沙箱效果表是否含 Net。
	SetAllowNet(ctx context.Context, on bool) (bool, error)
	SwitchEffort(ctx context.Context, level string) error
	SetReasoningEffort(ctx context.Context, effort string) error
	SetLoopLimit(ctx context.Context, limit int) error
	SetSessionReleaseWindow(ctx context.Context, window int) (int, error)
	// SessionReleaseWindow 是纯内存状态位读（owner 只回一个 int，不碰磁盘、不碰
	// 传输）：没有可失败的动作，因此不返回 error（D21）。
	SessionReleaseWindow(ctx context.Context) int
	SwitchPlugin(ctx context.Context, name string) error
	// ReloadPlugins 重扫插件根并事务式应用差异（GUI「插件 Skill」页刷新键）。
	// 与 SwitchPlugin 同一 owner（application/policy），因为两者都改变"当前插件面"：
	// 刷新不改激活态，但会重新加载被修改的插件。
	ReloadPlugins(ctx context.Context) error
	// ReadPluginDocument 按需读取插件的 plugin.md、README.md 或 Skill 的 SKILL.md。
	ReadPluginDocument(ctx context.Context, pluginName, kind, skillName string) (dto.PluginDocument, error)
}

// RoleSettings 是"设置 → 角色设置"的写读面（唯一 owner：`application/policy` 的
// RoleApplication）。
//
// 权限 v2 S3c（2026-11-22）删除了权限向量 / 角色默认向量 / 继承 mainagent 三条读写链：
// 判定已唯一收敛到 `defaultpolicy.Judge`，角色级权限向量不再有判定消费者。这里保留
// 的只有**角色默认账号**（启动期 `RestoreRoleAccounts` 消费；空 account = 未设置，
// 由账号池按角色选择）。
type RoleSettings interface {
	RoleAccount(ctx context.Context, sessionID, role string) (string, bool, error)
	SetRoleAccount(ctx context.Context, sessionID, role, account string) error
}
