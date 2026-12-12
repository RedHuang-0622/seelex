package server

// lineage_sources.go —— 宿主连接发起的 turn.on / turn.off 的归属判据（B4 / E7）。
//
// 判据只有一条：**一条宿主连接只能驱动自己直接下属的会话**。来源按连接身份取，
// 不从参数自报（v33 的 `requester_session_id` 已随契约 v34 删除）。
//
// 两个拓扑源（同一个判定点、按会话角色取来源）：
//   - 普通会话：会话指针图（application/hub.SessionGraph）里 target 的上级清单；
//   - Dot 管家会话：它按派工账本管辖 Worker——沿用 v29 的唯一判定链
//     （DotSessionPointers.Authorize），不抄第二份。
//
// 不是宿主连接（驱动 / 前端）不受这条判据约束：它们是用户面，行为逐字不变。

import (
	"context"
	"fmt"
	"strings"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// hostRequesterOf 反查宿主连接代表的会话身份。
//
// 返回 isSub=true 表示这是一条**下级会话**的连接：它自己不驱动任何会话
// （E7：下级连接一律 SESSION_NOT_FOUND）。ok=false 表示这条连接不是任何会话的宿主。
func (s *Server) hostRequesterOf(conn *connState) (requester string, isSub bool, ok bool) {
	if s == nil || conn == nil {
		return "", false, false
	}
	sessionID, parent, found := s.hostOrigin(conn)
	if !found {
		return "", false, false
	}
	return strings.TrimSpace(sessionID), parent != nil, true
}

// authorizeHostTurn 判定一条连接能不能对 target 发起回合。
//
// 返回 nil 表示放行；否则是应当原样回给调用方的协议错误（沿用 SESSION_NOT_FOUND：
// "不是你的会话"与"没有这个会话"在调用方面前不作区分，避免探测）。
func (s *Server) authorizeHostTurn(ctx context.Context, conn *connState, target string) *contracthub.ProtocolError {
	requester, isSub, isHost := s.hostRequesterOf(conn)
	if !isHost {
		return nil // 驱动 / 前端连接：不受图判据约束
	}
	if isSub {
		return lineageRefusal(target, "下级会话不能驱动任何会话")
	}
	if requester == "" {
		return lineageRefusal(target, "宿主连接没有归属会话")
	}
	// 源一：会话指针图（普通会话）。
	if s.opts.Graph != nil {
		for _, parent := range s.opts.Graph.ParentsOf(target) {
			if parent == requester {
				return nil
			}
		}
	}
	// 源二：Dot 派工账本（管家会话 → Worker）。
	if s.opts.Dots != nil && s.opts.DotPointers != nil {
		if dot, found, err := s.opts.Dots.BySession(ctx, requester); err == nil && found {
			if _, authErr := s.opts.DotPointers.Authorize(ctx, dot.ID, target, "continue"); authErr == nil {
				return nil
			}
		}
	}
	return lineageRefusal(target, fmt.Sprintf("%s 不是 %s 的直接上级", requester, target))
}

func lineageRefusal(target, reason string) *contracthub.ProtocolError {
	return protocolError(contracthub.ErrCodeSessionNotFound,
		fmt.Sprintf("会话 %q 不属于这条连接的管辖范围", target),
		reason)
}

// runningChildrenOf 返回图索引里 sessionID 名下**正在跑回合**的下级。
//
// "在跑"只认宿主上报的观察（statusLedger.Running）：它是跨重启仍有事实的读面，
// 与 pending 状态"重启后仍然成立"的要求一致。
func (s *Server) runningChildrenOf(sessionID string) []string {
	if s == nil || s.opts.Graph == nil || s.statusLedger == nil {
		return nil
	}
	var running []string
	for _, edge := range s.opts.Graph.ChildrenOf(sessionID) {
		if edge.ChildID == "" {
			continue
		}
		if s.statusLedger.Running(edge.ChildID) {
			running = append(running, edge.ChildID)
		}
	}
	return running
}

// DefaultChildSpawnMaxPerParent 是每父在册下级上限的出厂值（配置键随 B11 文档同步）。
const DefaultChildSpawnMaxPerParent = 8

func (s *Server) childSpawnLimit() int {
	if s.opts.ChildSpawnMaxPerParent < 0 {
		return -1 // 负数 = 不设上限（测试装配）
	}
	if s.opts.ChildSpawnMaxPerParent == 0 {
		return DefaultChildSpawnMaxPerParent
	}
	return s.opts.ChildSpawnMaxPerParent
}
