// 角色工具/回合事件的发布与回调：把 teammate 的工具活动、回合结束、系统提示与
// 工程根绑定推给观察者。
//
// 为什么单独成文件：`runtime_role_turn.go` 已到行数预算（contract/architecture_test.go
// 的 oversizedFileBudget，「要长大先拆」）。这一组是「往外发事件/存回调」的纯推送面，
// 与回合执行主循环无交叉，整块搬出只改位置、不改一行逻辑。

package assemble

import (
	"strings"

	teamdomain "github.com/RedHuang-0622/seelex/backend/multiagent/team"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

// publishRoleToolActivity 把一条员工工具活动交给观察者（未订阅 = 丢弃，不排队、不落盘）。
//
// 单向：只有后端 → 观察面。观察者不得回写本 Runtime 的状态（它是"正在发生什么"的
// 播报，不是控制面），因此这里在锁外调用，避免把订阅方的耗时带进回合路径。
func (r *Runtime) publishRoleToolActivity(activity dto.RoleToolActivity) {
	if r == nil {
		return
	}
	r.roleToolMu.Lock()
	observer := r.roleToolObserver
	r.roleToolMu.Unlock()
	if observer == nil {
		return
	}
	observer(activity)
}

// SetRoleToolCallback 注入**员工回合**工具活动的观察者（nil = 取消订阅）。
//
// 与 SetSubagentToolCallback 对称：那条把子代理工具活动投影到 Plan 节点，这条把员工
// 回合的工具活动投影到角色会话。装配根（main.go）把它接到 application 的
// HandleRoleToolActivity，再作为会话级事件下发。
func (r *Runtime) SetRoleToolCallback(callback func(dto.RoleToolActivity)) {
	if r == nil {
		return
	}
	r.roleToolMu.Lock()
	r.roleToolObserver = callback
	r.roleToolMu.Unlock()
}

// SetRoleTurnEndCallback 注入**员工回合收口**的观察者（nil = 取消订阅）。
//
// 存在理由（2026-10-19 方向 C）：工具记录走阶梯提交 —— 角色会话在做工期间只往
// 自己的暂存里累加，**这一轮结束时**才一次性交给主会话累计。回合边界只有本层知道
// （runRoleRound 的返回点），所以由这里通知一次；同步调用（返回即已入账）。
func (r *Runtime) SetRoleTurnEndCallback(callback func(mainSessionID, roleSessionID string)) {
	if r == nil {
		return
	}
	r.roleTurnEndMu.Lock()
	r.roleTurnEndObserver = callback
	r.roleTurnEndMu.Unlock()
}

// publishRoleTurnEnd 通知"这一轮员工回合收口了"（未订阅 = 丢弃，不排队、不落盘）。
func (r *Runtime) publishRoleTurnEnd(mainSessionID, roleSessionID string) {
	if r == nil {
		return
	}
	r.roleTurnEndMu.Lock()
	observer := r.roleTurnEndObserver
	r.roleTurnEndMu.Unlock()
	if observer == nil {
		return
	}
	observer(strings.TrimSpace(mainSessionID), strings.TrimSpace(roleSessionID))
}

// roleTurnSystemPrompt 组装员工回合的系统提示：**已登记的员工提示词优先**
// （Agent Team 面板"员工入职 → 提示词"），未登记时给一段最小的角色框架（明确
// "你是谁、这一轮要产出什么"），不冒充业务设定。
func (r *Runtime) roleTurnSystemPrompt(roleName string) string {
	if prompt := r.rolePromptFor(roleName); prompt != "" {
		return prompt
	}
	// 未登记提示词时的最小角色框架在域包（不冒充业务设定）。
	return teamdomain.DefaultRoleTurnPrompt(roleName)
}

// bindRoleProjectRoot 把角色会话的工具路径根对齐到主会话的项目根：角色读的
// 是同一个项目。不绑根时 FileSystem 工具无根可解析（ProjectScope 刻意没有
// "回落到进程工作目录"的兜底），角色回合的读工具会直接失败。
func (r *Runtime) bindRoleProjectRoot(mainSessionID, roleSessionID string) {
	if r == nil || r.projectScope == nil {
		return
	}
	if r.projectScope.RootFor(roleSessionID) != "" {
		return
	}
	root := r.projectScope.RootFor(mainSessionID)
	if root == "" {
		return
	}
	_ = r.projectScope.BindFor(roleSessionID, root)
}
