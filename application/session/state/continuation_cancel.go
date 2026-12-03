package sessionstate

// continuation_cancel.go — push 通道（⏸ 即时中断）在会话域这一侧的**唯一**取消面
// （docs/arch/goal-auto-continue.md §2.8.3）。
//
// 它停的是**子会话的回合**（teammate / subagent 会话），语义等同输入框里那个红色
// 停止键：立刻 cancel 那一轮，不等轮边界、不走轮询。主会话自己正在跑的这一轮不在
// 这里——那是用户停止（CancelChat）的事，暂停从不打断当前这一轮。
//
// 两种在飞形态、同一条判据（顺序固定）：
//  1. **会话单元**：有 `SessionUnit` 且 `ChatState().Running`、带 `CancelFunc`——
//     走单元自带的取消面（原有行为，逐字不变）；
//  2. **进程内 role/teammate 回合**：没有会话单元，登记在 `role_turn_cancel.go`
//     的活登记表里（键 = 角色会话 ID）——取走取消函数并 cancel。
//
// 只取消**确实在跑**的：没注册 unit、没登记活回合、或回合已结束的会话不进返回值
// ——不假装停掉了谁。

// CancelRunningTurns 立刻取消给定会话的在飞回合，返回真被取消的会话 ID。
func CancelRunningTurns(domain *Domain, sessionIDs []string) []string {
	if domain == nil || len(sessionIDs) == 0 {
		return nil
	}
	interrupted := make([]string, 0, len(sessionIDs))
	for _, sessionID := range sessionIDs {
		cancelled := false
		// 1) 会话单元：聊天回合自带的取消面（原有行为，逐字不变）。
		unit := domain.Unit(sessionID)
		if unit != nil && unit.ChatState().Running {
			if cancel := unit.CancelFunc(); cancel != nil {
				cancel()
				cancelled = true
			}
		}
		// 2) 活登记表：role/teammate 回合不是会话单元，取消面只在这里。
		// 两格都查而不是二选一：同一个 ID 上同时有一条聊天回合与一轮 role 回合
		// （理论上可能）时，急停必须都停掉；返回值仍只记一次。
		if cancel := domain.takeRoleTurnCancel(sessionID); cancel != nil {
			cancel()
			cancelled = true
		}
		if cancelled {
			interrupted = append(interrupted, sessionID)
		}
	}
	return interrupted
}
