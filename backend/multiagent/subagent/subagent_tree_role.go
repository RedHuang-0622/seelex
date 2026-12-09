package session

// subagent_tree_role.go —— 子代理树的角色名写入。
//
// 为什么单独成文件：`subagent_tree.go` 已在上限之外（BM-001 冻结预算）；角色是
// GUI identicon 的稳定 seed，写入判据（只填空、不覆盖）单独放在这里，树的投影/注册
// 主体不因新增一格再长。

import "strings"

// EnsureNodeRole 给跨进程派发的节点补角色名（幂等、只填空不覆盖）。
// 与 EnsureNode 分开：角色是派发装配面的事实，只在派发方拿得到；注册路径
// （EnsureNode）不认识 Agent Profile。
func (s *SubagentTree) EnsureNodeRole(nodeID, role string) {
	if s == nil {
		return
	}
	nodeID = strings.TrimSpace(nodeID)
	role = strings.TrimSpace(role)
	if nodeID == "" || role == "" {
		return
	}
	s.mu.Lock()
	changed := false
	if node := s.nodes[nodeID]; node != nil && node.role == "" {
		node.role = role
		changed = true
	}
	s.mu.Unlock()
	if changed {
		s.notify()
	}
}
