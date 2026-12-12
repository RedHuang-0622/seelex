package server

// session_status_facts.go —— 展示状态事实在板侧的**唯一归属与读时投影**（F4）。
//
// 事实 owner 是 hub：sessiond 只上报观察（`session.status` / `.viewed` / `.forget`），
// 板把观察喂给 `SessionStatusLedger`（唯一判据 + 唯一写者），再把结果并进
// `session.list` / `board.state` 的行。驱动与前端只消费行，不推断、不伪造。
//
// 为什么状态事实**不进 live lane**：它不是会话时间线内容（前端没有 reducer），
// 而是"目录变了"的触发源。板消费后广播一条 `@board` 的 `sessions.changed`，
// 前端重读权威 `session.list`——广播不是第二份事实通道。

import (
	"encoding/json"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// applySessionStatusFacts 消费一批宿主事件里的状态事实，返回应进入 live lane 的
// 其余事件与已经消费的条数。
//
// 语义：
//   - `session.status`：跑一次 `NoteChat`（转换判据在账本里）。账本变化**或运行态
//     变化**都要广播——前者是绿/红点，后者是侧栏的"进行中"蓝点；
//   - `session.status.viewed`：清未读（不清失败分类）；
//   - `session.status.forget`：墓碑；
//   - 其它 kind 原样返回（板不解释）。
//
// 账本未装配时仍**消费**这三类事件（它们不该冒充成会话事件扇出），只是没有账可写。
func (s *Server) applySessionStatusFacts(sessionID string, events []contracthub.HostLiveEvent) ([]contracthub.HostLiveEvent, int) {
	if len(events) == 0 {
		return events, 0
	}
	forwarded := make([]contracthub.HostLiveEvent, 0, len(events))
	consumed := 0
	changed := false
	for _, event := range events {
		switch event.Kind {
		case contracthub.HostEventSessionStatus:
			consumed++
			if s.statusLedger == nil {
				continue
			}
			var observation contracthub.SessionStatusObservation
			if err := json.Unmarshal(event.Payload, &observation); err != nil {
				// 可选事实：坏载荷不拖垮整批实时事件；出声并丢弃这一条。
				s.logf("session.status 载荷无法解析（session=%s）：%v", sessionID, err)
				continue
			}
			before := s.statusLedger.Running(sessionID)
			ledgerChanged := s.statusLedger.NoteChat(sessionID, observation.Running, observation.Active, observation.FailureKind)
			if ledgerChanged || before != observation.Running {
				changed = true
			}
		case contracthub.HostEventSessionViewed:
			consumed++
			if s.statusLedger == nil {
				continue
			}
			if s.statusLedger.MarkViewed(sessionID) {
				changed = true
			}
		case contracthub.HostEventSessionForget:
			consumed++
			if s.statusLedger == nil {
				continue
			}
			if s.statusLedger.Forget(sessionID) {
				changed = true
			}
		default:
			forwarded = append(forwarded, event)
		}
	}
	if changed {
		if err := s.statusLedger.Flush(); err != nil {
			// 内存事实已经更新；落盘失败不阻塞读面，下一次变化会重试整批待落表。
			s.logf("status ledger flush failed（session=%s）：%v", sessionID, err)
		}
		s.scheduleStatusBroadcast(sessionID)
	}
	return forwarded, consumed
}

// enrichStatusFacts 把状态事实并进要返回的行（**只在返回值上并**，不写回索引）。
//
// 顺序即语义：ApprovalCount/Status 来自驻留事实（进程内 + 盘上重建），
// Unread/FailureKind 来自账本（跨重启持久）。两者都没有时行保持零值/缺省。
func (s *Server) enrichStatusFacts(entries []contracthub.SessionEntry) []contracthub.SessionEntry {
	for index := range entries {
		entry := &entries[index]
		if s.residency != nil {
			entry.ApprovalCount = s.residency.ApprovalCount(entry.SessionID)
		}
		observedRunning := false
		if s.statusLedger != nil {
			observedRunning = s.statusLedger.Running(entry.SessionID)
		}
		// 名下有在跑的下级、自己没有在飞的回合 → pending（B4/D27）。事实从图索引推导，
		// hub 重启后由账本里宿主的运行观察重算，仍然成立。
		pending := len(s.runningChildrenOf(entry.SessionID)) > 0
		entry.Status = visibleStatusOf(*entry, observedRunning, pending)
		if s.statusLedger != nil {
			if unread, failureKind, ok := s.statusLedger.Facts(entry.SessionID); ok {
				entry.Unread = unread
				entry.FailureKind = failureKind
			}
		}
	}
	return entries
}

// visibleStatusOf 从驻留理由与账本的运行期观察派生可见状态：审批 > 运行 > 空闲。
//
// 词表是 `dto.SessionStatus`（契约唯一一份）；这里只做"哪一格优先"的判定，
// 不把宿主进程状态机（SessionEntry.State）翻译成它。
//
// 运行态有两个**同义**证据：账本的 `session.status` 观察（宿主 ChatState），
// 与驻留的 `turn_active`（turn.* 事件）。任一为真即"在跑"；账本未装配时只剩后者。
func visibleStatusOf(entry contracthub.SessionEntry, observedRunning bool, pending bool) dto.SessionStatus {
	awaiting := entry.ApprovalCount > 0
	running := observedRunning
	for _, reason := range entry.BusyReasons {
		switch reason {
		case contracthub.BusyReasonAwaitingApproval:
			awaiting = true
		case contracthub.BusyReasonTurnActive:
			running = true
		}
	}
	switch {
	case awaiting:
		return dto.SessionStatusAwaitingApproval
	case running:
		return dto.SessionStatusRunning
	case pending:
		return dto.SessionStatusPending
	default:
		return dto.SessionStatusIdle
	}
}

// scheduleStatusBroadcast 登记一次"目录变了"，由合并窗口决定何时真正推送。
func (s *Server) scheduleStatusBroadcast(sessionID string) {
	if s == nil || s.opts.Push == nil || s.statusBroadcast == nil {
		return
	}
	s.statusBroadcast.schedule(sessionID, s.publishStatusChanged)
}

// publishStatusChanged 推一条板级 `sessions.changed`（@board 保留流）。
//
// 载荷只带"哪些会话变了"与时间：前端据此重读权威快照，不从广播载荷里取事实。
func (s *Server) publishStatusChanged(sessionIDs []string) {
	s.publishBoardEvent(contracthub.MethodBoardEvent, "", map[string]any{
		"kind":        "sessions.changed",
		"session_ids": sessionIDs,
		"at":          s.opts.Now().UTC().Format(time.RFC3339Nano),
	})
}
