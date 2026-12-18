package registry

// permission_net_switch.go —— 会话级「允许联网」开关的**状态面**。
//
// 它与「允许操作电脑」同构：进程级默认（空会话 ID）+ 会话级覆盖 + 注入读面优先。
// 判据只有上游一份（defaultpolicy.SandboxMode.Effects(netEnabled)）：本文件
// **不**判断"哪些档能出网"，只负责把用户的选择读出来送给它。
//
// 事实源：docs/2026-12-18-allow-net-switch/plan.md §1.3（语义表）。

// SetAllowNetFor 设置指定会话的「允许联网」开关（空会话 ID = 进程级默认）。
//
// 它不改变模式：模式决定沙箱档，开关只决定 workspace_write 档的沙箱效果表是否
// 含 Net（read_only 永不含、full_access 恒含——那两档由上游说了算）。
func (state *PermissionGate) SetAllowNetFor(sessionID string, allow bool) {
	state.mu.Lock()
	if state.sessionAllowNet == nil {
		state.sessionAllowNet = make(map[string]bool)
	}
	state.sessionAllowNet[sessionID] = allow
	state.mu.Unlock()
}

// AllowNetForSession 返回指定会话生效的「允许联网」开关（默认 false）。
func (state *PermissionGate) AllowNetForSession(sessionID string) bool {
	state.mu.RLock()
	defer state.mu.RUnlock()
	if allow, ok := state.sessionAllowNet[sessionID]; ok {
		return allow
	}
	return state.sessionAllowNet[""]
}
