package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

func handleSessionFork(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	var params contracthub.SessionForkParams
	if err := frame.DecodeParams(&params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "session.fork 参数无法解析: "+err.Error(), "检查 parent_session_id")
	}
	raw, refusal := s.invokeOwner(ctx, params.ParentSessionID, contracthub.MethodSessionFork, apphub.UnitMethodSessionFork, params)
	if refusal != nil {
		return nil, refusal
	}
	var child string
	if err := json.Unmarshal(raw, &child); err != nil {
		return nil, protocolError(LocalCodeReadFailed, "session.fork 回执非法: "+err.Error(), "宿主必须回 child session id")
	}
	return &contracthub.SessionForkResult{ChildSessionID: child}, nil
}

// handleSessionDelete 是 `session.delete`（B-删除改设计）：删除是**管理操作**，
// 不为它唤醒 sessiond。三步：
//  1. 会话若挂着活宿主 → 先淘汰（busy = 有回合在跑，显式拒绝；淘汰会 drain/kill
//     那个再无用处的 sessiond 进程）；无宿主则幂等跳过；
//  2. 持久数据由 hub 直接删（SessionDataDeleter，按 project 作用域删会话目录）
//     ——宿主侧删除要在进程内装配后才能做，等于为一个删除拉起整个宿主；
//  3. 移除索引行（派生数据，重启后扫盘也不会再出现它）。
//
// 数据删除端未装配（无 store）时：运行中会话仍可走宿主侧删除；休眠会话显式
// 回 HOST_UNREACHABLE，不假装删掉。
func handleSessionDelete(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	var params contracthub.SessionDeleteParams
	if err := frame.DecodeParams(&params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "session.delete 参数无法解析: "+err.Error(), "检查 session_id")
	}
	sessionID := strings.TrimSpace(params.SessionID)
	if sessionID == "" {
		return nil, protocolError(contracthub.ErrCodeSessionNotFound, "session.delete 缺少 session_id",
			"删除必须指名会话：板不会替你猜一个")
	}
	// 索引准入先于任何宿主/存储动作：它回答"删除目标是否存在"。没有这一道，
	// 未知 ID 会一路落到静态删除器并被误报成 READ_FAILED。
	if _, err := s.opts.Index.Get(ctx, sessionID); err != nil {
		if errors.Is(err, apphub.ErrSessionNotFound) {
			return nil, protocolError(contracthub.ErrCodeSessionNotFound,
				fmt.Sprintf("会话 %q 不存在", sessionID),
				"先刷新会话列表；索引是删除管理的准入事实")
		}
		return nil, protocolError(LocalCodeReadFailed, "读取会话索引失败: "+err.Error(),
			"索引是派生数据；先修复索引读取，再重试删除")
	}
	// 删除父会话先按图收掉后代（B4/E3）：深度优先、先后代后上级；每个被收掉的后代
	// 走与单条删除相同的三步（淘汰 → 删数据 → 移除索引行）。没有图索引时行为不变。
	if s.opts.Graph != nil {
		if result, closeErr := s.opts.Graph.Close(ctx, sessionID, apphub.CloseHooks{
			Archive: func(ctx context.Context, id string) error {
				if id == sessionID {
					return nil // 根节点由本 handler 自己删（错误码与广播都在下面）
				}
				return s.deleteSessionRows(ctx, id)
			},
		}); closeErr != nil {
			return nil, protocolError(contracthub.ErrCodeHostUnreachable,
				"删除父会话时收掉下级失败: "+closeErr.Error(),
				"下级可能仍有回合在跑；等它结束再删，或先 job_kill 再删父会话（已解除的边不会回滚）")
		} else if len(result.Archived) > 1 {
			s.logf("session.delete：级联关闭 %d 个下级（%v）", len(result.Archived)-1, result.Archived)
		}
	}
	if _, _, bound := s.hostBindingOf(sessionID); bound {
		// 运行中：宿主先清自己的进程内状态与存储目录，随后由本流程淘汰进程。
		if _, refusal := s.invokeOwner(ctx, sessionID, contracthub.MethodSessionDelete, apphub.UnitMethodSessionDelete, params); refusal != nil {
			return nil, refusal
		}
		if err := s.evict(ctx, sessionID, apphub.EvictionRequested); err != nil {
			var busy *SessionBusyError
			if errors.As(err, &busy) {
				return nil, protocolError(contracthub.ErrCodeSessionBusy,
					busy.Error(), busyRemedy(busy.Reasons))
			}
			return nil, protocolError(contracthub.ErrCodeHostUnreachable, "删除后淘汰宿主失败: "+err.Error(),
				"宿主可能已经退出；存储已删除，租约到期由 TTL 兜底")
		}
	} else if s.dataDeleter != nil {
		if err := s.dataDeleter.DeleteSessionData(ctx, sessionID); err != nil &&
			!errors.Is(err, apphub.ErrSessionDataNotFound) {
			return nil, protocolError(LocalCodeReadFailed, "删除会话存储失败: "+err.Error(),
				"存储目录可能被占用；重试或手工检查数据根")
		}
	} else {
		return nil, protocolError(contracthub.ErrCodeHostUnreachable,
			fmt.Sprintf("会话 %q 当前没有已注册宿主，且板未装配存储删除端", sessionID),
			"休眠会话删除需要 hub 装配 --store-path（SessionDataDeleter）")
	}
	if err := s.opts.Index.Remove(ctx, sessionID); err != nil {
		return nil, protocolError(LocalCodeReadFailed, "删除索引行失败: "+err.Error(),
			"索引是派生数据；存储已删除，重启后扫盘自愈")
	}
	// 账本墓碑（F4）：删除即清绿点/红点。管理操作不再依赖"执行删除的那个 sessiond"
	// 顺手 Forget——休眠会话根本没有宿主进程，但它那一格事实也必须消失。
	if s.statusLedger != nil && s.statusLedger.Forget(sessionID) {
		if err := s.statusLedger.Flush(); err != nil {
			s.logf("session.delete 后账本落墓碑失败（session=%s）：%v", sessionID, err)
		}
	}
	// Dot 聚合不变式（v26）：master 会话删除 ⇒ Dot 置 unbound。判据来源只有
	// 这里（会话删除的 owner）；解绑失败不回滚删除（会话已经没了），但必须留痕
	// ——一个 bound 却没有 master 的 Dot 会骗过 dot.start 的唯一性检查。
	if s.opts.Dots != nil {
		if dot, ok, listErr := s.opts.Dots.BySession(ctx, sessionID); listErr == nil && ok {
			if _, unbindErr := s.opts.Dots.UnbindMaster(ctx, dot.ID); unbindErr != nil {
				s.logf("session.delete 后解绑 Dot 失败（dot=%s master=%s）：%v", dot.ID, sessionID, unbindErr)
			} else {
				s.logf("session.delete：dot %s 已置 unbound（master=%s）", dot.ID, sessionID)
			}
		}
	}
	// Dot 指针墓碑不变式（v29，D5）：任务会话删除后，对应指针留 session_gone 墓碑。
	if s.opts.DotPointers != nil {
		if changed, goneErr := s.opts.DotPointers.MarkSessionGone(ctx, sessionID); goneErr != nil {
			s.logf("session.delete 后打指针墓碑失败（session=%s）：%v", sessionID, goneErr)
		} else if changed {
			s.logf("session.delete：session %s 指针已打 session_gone 墓碑", sessionID)
		}
	}
	// 删除完成的事实走板级事件广播（@board 保留流）：**所有**前端据此清理各自
	// 的会话条目与本地缓存——不是只有发起删除的那一个。
	s.publishBoardEvent(contracthub.MethodBoardEvent, sessionID, map[string]any{
		"kind": "deleted", "session_id": sessionID,
	})
	return map[string]any{"deleted": true}, nil
}

func handleSessionArchive(ctx context.Context, s *Server, conn *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	var params contracthub.SessionArchiveParams
	if err := frame.DecodeParams(&params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "session.archive 参数无法解析: "+err.Error(), "检查 session_id")
	}
	sessionID := strings.TrimSpace(params.SessionID)
	if sessionID == "" {
		return nil, protocolError(contracthub.ErrCodeSessionNotFound, "session.archive 缺少 session_id",
			"归档必须指名会话：板不会替你猜一个")
	}
	// 宿主连接必须过与 turn.on / turn.off 同一套归属判据（E7）：非直接下级一律 SESSION_NOT_FOUND。
	if refusal := s.authorizeHostTurn(ctx, conn, sessionID); refusal != nil {
		return nil, refusal
	}
	if s.opts.Index != nil {
		if _, err := s.opts.Index.Get(ctx, sessionID); err != nil {
			if errors.Is(err, apphub.ErrSessionNotFound) {
				return nil, protocolError(contracthub.ErrCodeSessionNotFound,
					fmt.Sprintf("会话 %q 不存在", sessionID),
					"先刷新会话列表；索引是归档管理的准入事实")
			}
			return nil, protocolError(LocalCodeReadFailed, "读取会话索引失败: "+err.Error(),
				"索引是派生数据；先修复索引读取，再重试归档")
		}
	}
	if s.opts.Graph != nil {
		requester, _, isHost := s.hostRequesterOf(conn)
		if isHost && requester != "" {
			remaining, detachErr := s.opts.Graph.DetachParent(ctx, requester, sessionID)
			if detachErr != nil {
				return nil, protocolError(contracthub.ErrCodeHostUnreachable,
					"解除父子边失败: "+detachErr.Error(),
					"稍后重试归档（已解除的边不会回滚）")
			}
			s.clearDetachedSubsession(ctx, requester, sessionID)
			if remaining > 0 {
				// 多父场景：仍有其它上级引用，只解除本上级边、不归档下级本身。
				return map[string]any{"archived": false, "detached": true}, nil
			}
		} else {
			for _, parentID := range s.opts.Graph.ParentsOf(sessionID) {
				if _, detachErr := s.opts.Graph.DetachParent(ctx, parentID, sessionID); detachErr != nil {
					return nil, protocolError(contracthub.ErrCodeHostUnreachable,
						"解除父子边失败: "+detachErr.Error(),
						"稍后重试归档（已解除的边不会回滚）")
				}
				s.clearDetachedSubsession(ctx, parentID, sessionID)
			}
		}
		closeRes, closeErr := s.opts.Graph.Close(ctx, sessionID, apphub.CloseHooks{
			Archive: func(ctx context.Context, id string) error {
				return s.archiveOneSession(ctx, id)
			},
		})
		for _, edge := range closeRes.EndedEdges {
			s.clearDetachedSubsession(ctx, edge.ParentID, edge.ChildID)
		}
		if closeErr != nil {
			var protoErr *contracthub.ProtocolError
			if errors.As(closeErr, &protoErr) {
				return nil, protoErr
			}
			return nil, protocolError(contracthub.ErrCodeHostUnreachable,
				"归档会话失败: "+closeErr.Error(),
				"请确认下级会话已停止或稍后重试")
		}
		return map[string]any{"archived": true}, nil
	}
	if err := s.archiveOneSession(ctx, sessionID); err != nil {
		var protoErr *contracthub.ProtocolError
		if errors.As(err, &protoErr) {
			return nil, protoErr
		}
		return nil, protocolError(contracthub.ErrCodeHostUnreachable, "归档会话失败: "+err.Error(), "")
	}
	return map[string]any{"archived": true}, nil
}

// archiveOneSession 归档单个会话：仅在宿主当前在线时经宿主隧道执行归档，
// 绝不为归档无谓 Wake 休眠会话。
func (s *Server) archiveOneSession(ctx context.Context, sessionID string) error {
	if _, _, bound := s.hostConn(sessionID); bound {
		_, refusal := s.invokeOwner(ctx, sessionID, contracthub.MethodSessionArchive,
			apphub.UnitMethodSessionArchive, contracthub.SessionArchiveParams{SessionID: sessionID})
		if refusal != nil {
			return refusal
		}
		return nil
	}
	s.markDormant(ctx, sessionID)
	return nil
}

// clearDetachedSubsession 在父子边解除后同步清除上级节点上的残留子会话投影行与活跃标记，
// 避免 execution.subagent_list 在 job_close / session.archive 后继续吐出已关闭下级的空壳幽灵行。
func (s *Server) clearDetachedSubsession(ctx context.Context, parentID, childID string) {
	if parentID == "" || childID == "" {
		return
	}
	s.removeSubsession(ctx, parentID, childID)
	if s.residency != nil {
		s.residency.NoteSubsessionIdentified(parentID, childID, false)
	}
}

func handleSessionMeta(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	var params contracthub.SessionMetaParams
	if err := frame.DecodeParams(&params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "session.meta 参数无法解析: "+err.Error(), "检查 meta")
	}
	_, refusal := s.invokeOwner(ctx, params.SessionID, contracthub.MethodSessionMeta, apphub.UnitMethodSessionMeta, params)
	if refusal != nil {
		return nil, refusal
	}
	return &params.Meta, nil
}

// deleteSessionRows 删除**一行的会话**（不带级联）：淘汰活宿主 → 删存储 → 移除索引行
// → 账本墓碑。级联删除与单条删除共用这一段，判据不抄第二份。
func (s *Server) deleteSessionRows(ctx context.Context, sessionID string) error {
	if _, err := s.opts.Index.Get(ctx, sessionID); err != nil {
		if errors.Is(err, apphub.ErrSessionNotFound) {
			return nil // 已经不在索引里：幂等
		}
		return err
	}
	if _, _, bound := s.hostBindingOf(sessionID); bound {
		if err := s.evict(ctx, sessionID, apphub.EvictionRequested); err != nil {
			return fmt.Errorf("淘汰会话 %s: %w", sessionID, err)
		}
	} else if s.dataDeleter != nil {
		if err := s.dataDeleter.DeleteSessionData(ctx, sessionID); err != nil &&
			!errors.Is(err, apphub.ErrSessionDataNotFound) {
			return fmt.Errorf("删除会话 %s 的存储: %w", sessionID, err)
		}
	}
	if err := s.opts.Index.Remove(ctx, sessionID); err != nil {
		return fmt.Errorf("移除会话 %s 的索引行: %w", sessionID, err)
	}
	if s.statusLedger != nil && s.statusLedger.Forget(sessionID) {
		if err := s.statusLedger.Flush(); err != nil {
			s.logf("级联删除后账本落墓碑失败（session=%s）：%v", sessionID, err)
		}
	}
	s.publishBoardEvent(contracthub.MethodBoardEvent, sessionID, map[string]any{
		"kind": "deleted", "session_id": sessionID,
	})
	return nil
}
