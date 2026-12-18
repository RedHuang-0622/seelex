package hubclient

// mono_only.go —— 四组完整端口仍不能跨进程交付，但 workspace 只读子集已上线的台账。
//
// 为什么这份台账在客户端、而且带着类型而不是只有文字：它是**判据的一半**。
// `test/driver_policy_workspace_mono_only_test.go` 逐行读走 `MonoOnlyFaces()`，把四组面的
// 三处对照（端口声明 / 板侧 handler / 线上方法）钉在一条**真管道**（真板 + 真客户端）上。
// 哪天其中任一格悄悄接上，那条用例立刻变红，逼着同一批里把端口实现、`boot.DriverPorts`
// 字段、关键/边缘定性与台账一起补齐，而不是"线上有了但没人知道"。
//
// 2026-11-08 mono 前端形态退役后的现状：宽接口的唯一实现者是 **split GUI 的组合式
// 实现**（`gui/driver_deps.go` 的 `driverSwitches`/`driverWorkspaceCatalog`/
// `driverRoleSettings`/`driverWorkspaceActions`：驱动侧视图 + 窄动作子集拼出宽面），
// `RoleSettings` 另由本包 `Client` 线上实现（policy.go 编译期断言）。"mono 独占实现者"
// 的旧叙事已失真；台账保留的是另一半事实——**完整宽接口的方法集仍未作为线上方法
// 交付**，本文件名保留只为与判据用例同名对账。
//
// 三处对照（写作时的事实，逐格可核）：
//
//	| 面 | 端口声明 | 板侧 handler | 线上方法 | 本包实现 | 结论 |
//	|---|---|---|---|---|---|
//	| `Switches`（策略旋钮 + 插件切换/重扫） | `driver/port/policy.go` | `handlePolicyRead/Write` | `policy.read/write` | `SwitchActions` 实现显式会话子集 | **已上线；宽接口由 split GUI 组合实现** |
//	| `RoleSettings`（2 方法：角色默认账号） | `driver/port/policy.go` | 同上 | 同上 | 实现本接口 | **已上线** |
//	| `WorkspaceCatalog`（7 方法） | `driver/port/workspace.go` | `handleWorkspaceRead` | `workspace.read` | **只读子集经 WorkspaceReadActions 实现** | **部分上线；写方法未上线** |
//	| `WorkspaceActions`（7 方法） | `driver/port/workspace.go` | `handleWorkspaceRead/Write` | `workspace.read/write` | `WorkspaceWriteActions` 实现显式会话子集 | **已上线；宽接口由 split GUI 组合实现** |
//
// 口径（C3）：**不新增协议方法**。plan §1/§3 给这两组留的线上形状是
// `policy.{read,write}`(+`policy.changed`)、`workspace.read{op}` / `workspace.write{op}`，
// 但那些方法今天在 `contract/hub` 里**不存在**。因此本包：
//
//   - **不写**任何"先摆在这里、等线上有方法再填"的方法。空壳比没有更糟：驱动会以为
//     这一面接上了，而事实是每次调用都失败（且失败点离真因很远）。
//   - 不参与 `boot.DriverPorts`：那四格**不加**字段（D17：字段有了、线上没实现 = 恒 nil
//     装饰字段）。台账 `test/driver_ports_grade_test.go` 对这四格的定性是 `portNextBatch`
//     + "未上线"，本文件是同一事实在客户端侧的证词，不是第二份判据。
//
// 这份台账什么时候该删：`contract/hub/methods.go` 里出现 `policy.*` / `workspace.*` 的那一天。
// 那一天的第一个信号就是 `TestPolicyWorkspaceFacesAreMonoOnly` 变红——**先接线，再删本文件**，
// 顺序反过来会造出"台账说没接、线上已经接了"的第三种状态。

import "github.com/RedHuang-0622/seelex/driver/port"

// MonoOnlyFace 是一格"端口已声明、线上还没有方法"的面。
type MonoOnlyFace struct {
	// Iface 是该接口的 typed nil 指针（`(*port.Switches)(nil)`）：只用来取 reflect 类型，
	// 不是可调用的实现——本台账钉的是"完整方法集未上线"，实现者（本包 Client 的
	// RoleSettings、split GUI 的组合式实现）不在此列出。
	Iface any
	// Name 是接口名，与 `driver/port` 里的类型名逐字一致（判据用例按它报错）。
	Name string
	// Owner 是唯一 owner 包（这个面的判据长在哪里，不是它搬到板上的位置）。
	Owner string
	// Unit 是板侧 unit（board-migration-plan §2.1 的映射表）。
	Unit string
	// PortMethods 是端口的方法数。它是**台账数字**：判据用例拿 reflect 与接口真实的
	// `NumMethod()` 对账，防止"接口加了方法、台账没跟"——那种漂移会让"这面要过界多少"
	// 从 8 格悄悄变成 9 格而没人复核。
	PortMethods int
	// Live 是完整端口里已经由显式动作接口交付的线上方法。
	Live []string
	// LiveIface 是承载这些方法的窄动作接口；完整宽接口仍不实现。
	LiveIface any
	// Planned 是 plan 给这个面留的线上方法名。今天**未定义**：判据用例拿它们分别撞
	// 契约（`IsKnownMethod`）、客户端（`Call` 本地拒绝）、板子（原始帧被明确拒绝），
	// 证明"线上没有"而不是"没人试过"。
	Planned []string
}

// MonoOnlyFaces 返回本批（policy 两组 + workspace 两组）的台账。
//
// 每次返回新切片：调用方拿去改不会污染下一轮的判据。
func MonoOnlyFaces() []MonoOnlyFace {
	return []MonoOnlyFace{
		{
			Iface: (*port.Switches)(nil),
			Name:  "Switches",
			Owner: "application/policy（SwitchApplication）",
			Unit:  "policyunit",
			// 9 → 11：policy 面在同一 owner（application/policy）下继续收拢插件面，
			// 新增 ReloadPlugins（重扫插件根并事务式应用差异）与 ReadPluginDocument
			// （按需读 plugin.md / README.md / SKILL.md）。两者都属于"当前插件面"，
			// 与既有 SwitchPlugin 同一判据；宽接口仍未整体作为线上方法交付。
			//
			// 11 → 12：新增 SetAllowNet（会话级「允许联网」开关）。它与既有的
			// SetAllowDesktop 是同一 owner 下的**并列**能力开关（同一判据族：会话级
			// 用户决定 + 写盘 + 运行时生效），不是新的一种旋钮；宽接口仍未整体
			// 作为线上方法交付。
			PortMethods: 12,
			Live:        []string{"policy.read", "policy.write"},
			LiveIface:   (*port.SwitchActions)(nil),
		},
		{
			Iface:       (*port.RoleSettings)(nil),
			Name:        "RoleSettings",
			Owner:       "application/policy（RoleApplication）",
			Unit:        "policyunit",
			PortMethods: 2,
			Live:        []string{"policy.read", "policy.write"},
			LiveIface:   (*port.RoleSettings)(nil),
		},
		{
			Iface:       (*port.WorkspaceCatalog)(nil),
			Name:        "WorkspaceCatalog",
			Owner:       "application/workspace（Application）",
			Unit:        "workspaceunit",
			PortMethods: 7,
			Live:        []string{"workspace.read"},
			LiveIface:   (*port.WorkspaceReadActions)(nil),
		},
		{
			Iface:       (*port.WorkspaceActions)(nil),
			Name:        "WorkspaceActions",
			Owner:       "application/workspace/switch（UseCase）",
			Unit:        "workspaceunit",
			PortMethods: 7,
			Live:        []string{"workspace.read", "workspace.write"},
			LiveIface:   (*port.WorkspaceWriteActions)(nil),
		},
	}
}
