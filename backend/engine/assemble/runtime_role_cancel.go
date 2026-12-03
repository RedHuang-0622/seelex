package assemble

// runtime_role_cancel.go — 进程内 role/teammate 回合的取消登记窄口
// （急停 C5；docs/arch/goal-auto-continue.md §2.8.8）。
//
// 方向：登记表的实现在**应用层会话域**（`application/session/state` 的
// `Domain.RegisterRoleTurn`），由组合根（boot/sessiondapp）注入。本层只持一个
// 函数值——backend 不 import application（BM-004 预算为空），也不在这里复制一份
// 登记表判据。
//
// 语义：`runRoleRound` 在回合闸门内、真正开跑之前登记，这一轮返回（成功/失败/
// 被取消）时立即注销；空闲角色从不登记。急停的 push 通道经会话域的
// `LiveRoleTurnIDs` 枚举 + `CancelRunningTurns` 取消（唯一判据仍在会话域）。

import (
	"context"
	"strings"
)

// SetRoleTurnCancelRegistrar 注入"在飞 role 回合取消登记"的实现（nil = 取消订阅）。
//
// 调用方：装配根把会话域的 `RegisterRoleTurn` 方法值交进来。测试也可用它注入
// 一个记录型窄口，验证"登记 → 枚举 → 取消"整链而不起真实 LLM。
func (r *Runtime) SetRoleTurnCancelRegistrar(
	register func(mainSessionID, roleSessionID string, cancel context.CancelFunc) (release func()),
) {
	if r == nil {
		return
	}
	state := r.roleTurnState()
	state.mu.Lock()
	state.registerCancel = register
	state.mu.Unlock()
}

// roleTurnCancelRegistrar 取当前登记口（只读函数字段；调用方应在拿回合闸门**之前**
// 取它，避免在 roundGate 叶子锁内再取 roleTurnsMu）。
func (r *Runtime) roleTurnCancelRegistrar() func(mainSessionID, roleSessionID string, cancel context.CancelFunc) func() {
	if r == nil {
		return nil
	}
	state := r.roleTurnState()
	state.mu.Lock()
	register := state.registerCancel
	state.mu.Unlock()
	return register
}

// registerRoleTurn 调登记口登记一轮；登记口缺省时返回非 nil 的 no-op，调用点
// 因此不需要判空（"没装配"与"这一轮不登记"对回合本身是同一件事）。
func registerRoleTurn(
	register func(mainSessionID, roleSessionID string, cancel context.CancelFunc) func(),
	mainSessionID, roleSessionID string,
	cancel context.CancelFunc,
) func() {
	if register == nil || cancel == nil {
		return func() {}
	}
	release := register(strings.TrimSpace(mainSessionID), roleSessionID, cancel)
	if release == nil {
		return func() {}
	}
	return release
}
