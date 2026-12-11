package hub

import (
	"context"
	"strings"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// agent_lineage.go —— 会话从属关系（docs/2026-12-11-a2a-agent-actions/plan.md）。
//
// 这套会话管理工具只需要知道两件事，两者都从**同一份索引**读出来：
//
//	所属对象   = SessionEntry.ParentSessionID（建档时写入，持久化，重启后仍可判定）
//	所管理对象 = 索引里 ParentSessionID==父 的行 + 父行 Subsessions 投影
//
// 本文件是这两项判据的**唯一实现**：祖先链、是否后代、子对象计数。它们只读索引，
// 不写任何东西，也不参与调度/淘汰（写权仍只由租约决定）。hub 的 session.create /
// turn.on / dot.dispatch 都调用这里，不允许各自再写一份父子判定。
//
// subsession 兼容：主 agent 的子代理不是 session.create 建的（走
// host.subsession.spawned 落索引投影），它的 session id 与上报里的 sub_id 是同一个
// 字面量（boot/sessiondapp 的 SubSessionID）。所以「目标行没有父链」时还要看父行的
// Subsessions 投影——否则真实宿主的子会话永远被判成越权。

// MaxLineageDepth 是祖先链上溯的硬上限（防脏数据成环、防一条链把一次请求拖成无界读）。
const MaxLineageDepth = 16

// Ancestors 返回 sessionID 的祖先链（最近的在最前），沿 ParentSessionID 上溯。
//
// maxDepth <= 0 时用 MaxLineageDepth。遇到空父、索引缺行、重复节点（成环）即停；
// 返回值是副本，调用方可以随意持有。
func Ancestors(index SessionIndex, sessionID string, maxDepth int) []string {
	if index == nil {
		return nil
	}
	if maxDepth <= 0 {
		maxDepth = MaxLineageDepth
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return nil
	}
	ctx := context.Background()
	seen := map[string]bool{sessionID: true}
	ancestors := make([]string, 0, 4)
	current := sessionID
	for depth := 0; depth < maxDepth; depth++ {
		entry, err := index.Get(ctx, current)
		if err != nil {
			return ancestors
		}
		parent := strings.TrimSpace(entry.ParentSessionID)
		if parent == "" || seen[parent] {
			return ancestors
		}
		ancestors = append(ancestors, parent)
		seen[parent] = true
		current = parent
	}
	return ancestors
}

// IsDescendant 判断 requester 是否是 child 的祖先（即 requester 能管 child）。
//
// 判据只有一条：requester 在 child 的祖先链上。subsession 兼容分支见文件头：
// 目标行没有父链时，若某父行的 Subsessions 含该 sub_id，且那行父行是 requester
// 或 requester 的后代，同样算后代。
//
// 空 requester 返回 false：调用方（turn.on）把空值解释为「旧驱动路径，不校验」，
// 不在这里把缺省糊成放行。
func IsDescendant(index SessionIndex, child, requester string) bool {
	if index == nil {
		return false
	}
	child = strings.TrimSpace(child)
	requester = strings.TrimSpace(requester)
	if child == "" || requester == "" {
		return false
	}
	if containsSessionID(Ancestors(index, child, 0), requester) {
		return true
	}
	// subsession 兼容：child 可能不在索引里（只做过 spawned 上报），或者自己落了
	// 一行但父链只在父行的投影里（host.register 不写 parent_session_id）。
	// 两种情况都按「父行管着这个 sub_id」判，子进程的 session id == sub_id。
	entries, err := index.List(context.Background())
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if !hasSubsession(entry.Subsessions, child) {
			continue
		}
		if entry.SessionID == requester {
			return true
		}
		if containsSessionID(Ancestors(index, entry.SessionID, 0), requester) {
			return true
		}
	}
	return false
}

// ChildrenCount 返回 parent 名下**可管理的子对象数**（配额判据用）：
// 索引里 ParentSessionID==parent 的行数 + 父行 Subsessions 投影的条数。
//
// 与 session.create 的配额判据同源：两者一起回答「这个父会话还能不能再开一个」。
func ChildrenCount(index SessionIndex, parent string) int {
	if index == nil {
		return 0
	}
	parent = strings.TrimSpace(parent)
	if parent == "" {
		return 0
	}
	entries, err := index.List(context.Background())
	if err != nil {
		return 0
	}
	total := 0
	for _, entry := range entries {
		if entry.SessionID == parent {
			total += len(entry.Subsessions)
		}
		if strings.TrimSpace(entry.ParentSessionID) == parent {
			total++
		}
	}
	return total
}

func containsSessionID(sessionIDs []string, want string) bool {
	for _, sessionID := range sessionIDs {
		if sessionID == want {
			return true
		}
	}
	return false
}

func hasSubsession(subsessions []contracthub.SubsessionSummary, subID string) bool {
	for _, summary := range subsessions {
		if strings.TrimSpace(summary.SubID) == subID {
			return true
		}
	}
	return false
}
