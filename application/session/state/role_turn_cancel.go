package sessionstate

// role_turn_cancel.go — 进程内 role/teammate 回合的**活登记表**
// （docs/arch/goal-auto-continue.md §2.8.8，急停 C5）。
//
// 为什么要有它：角色/teammate 回合是进程内执行面（`runRoleRound` 自己造
// `context.WithCancel` 的 turnCtx），它**不是**一条聊天回合，所以既没有
// `SessionUnit.ChatState().Running`，也没有 `SessionUnit.CancelFunc()`。急停的
// push 通道（`ContinuationApplication.PauseAndInterrupt` → `InterruptInFlight`）
// 要停掉它们，就必须有一个按角色会话 ID 登记的取消面。
//
// 三条边界：
//   - **不建 SessionUnit**：登记成单元会让 `UnitIDs` / `Live` / "任意会话在跑"
//     的判据把空闲角色误读成在跑聊天回合（residency、视图切换、状态机都会跟着误判）；
//   - **不另立取消判据**：取消仍只有 `CancelRunningTurns` 一处，它先看会话单元、
//     再看本表；
//   - **token 世代号**：同一角色会话的下一轮可能在上一条 release 之前登记（角色
//     会话被释放后重开、或并发路径交错），旧 release 只清自己那一项，不误伤新回合。
//
// 枚举（`LiveRoleTurnIDs`）是 push 通道的"子会话来源"：存储侧的
// `RoleSessionsPort.ListRoleSessions` 返回的是 `role_<hash>/goal_<hash>` 目录名
// （审计/测试面，哈希不可逆），不能拿来当执行面会话 ID。

import (
	"context"
	"sort"
	"strings"
)

// roleTurnRegistration 是活登记表的一项（actor 独占）。
type roleTurnRegistration struct {
	// mainSessionID 是这一轮归属的主会话：push 通道按主会话枚举在飞角色回合。
	mainSessionID string
	cancel        context.CancelFunc
	// token 是登记世代；release 必须匹配它才执行删除。
	token uint64
}

// RegisterRoleTurn 登记一个在飞的进程内 role/teammate 回合，返回只清理本项的
// release（幂等；domain 已关闭或参数缺失时是 no-op）。
//
// 调用时机（唯一写点）：`runRoleRound` 拿到回合闸门之后、真正跑这一轮之前；
// 正常结束（含失败/被取消）时立即 release。空闲角色不登记，因此不会被急停误杀。
func (domain *Domain) RegisterRoleTurn(mainSessionID, roleSessionID string, cancel context.CancelFunc) func() {
	if domain == nil || cancel == nil {
		return func() {}
	}
	roleSessionID = strings.TrimSpace(roleSessionID)
	if roleSessionID == "" {
		return func() {}
	}
	reply := domain.call(domainCmd{
		kind:    domainCmdRegisterRoleTurn,
		sid:     roleSessionID,
		mainSID: strings.TrimSpace(mainSessionID),
		cancel:  cancel,
	})
	token := reply.token
	return func() {
		domain.call(domainCmd{kind: domainCmdReleaseRoleTurn, sid: roleSessionID, token: token})
	}
}

// LiveRoleTurnIDs 返回某主会话名下**此刻在飞**的 role/teammate 回合会话 ID
// （排序稳定，便于回执与用例）。push 通道以它作为子会话来源。
func (domain *Domain) LiveRoleTurnIDs(mainSessionID string) []string {
	if domain == nil {
		return nil
	}
	ids := domain.call(domainCmd{
		kind:    domainCmdRoleTurnIDs,
		mainSID: strings.TrimSpace(mainSessionID),
	}).ids
	sort.Strings(ids)
	return ids
}

// takeRoleTurnCancel 取走某角色会话的取消函数（取走即注销：同一个在飞回合
// 只会被报告一次已中断；回合自己的 release 随后是 no-op）。
func (domain *Domain) takeRoleTurnCancel(roleSessionID string) context.CancelFunc {
	if domain == nil || strings.TrimSpace(roleSessionID) == "" {
		return nil
	}
	return domain.call(domainCmd{
		kind: domainCmdTakeRoleTurn,
		sid:  strings.TrimSpace(roleSessionID),
	}).roleTurnCancel
}
