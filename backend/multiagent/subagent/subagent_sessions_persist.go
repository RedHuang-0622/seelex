package session

import (
	"encoding/json"
	"log"
	"strings"
	"time"

	frameworkSession "github.com/RedHuang-0622/Seele/session"
	"github.com/RedHuang-0622/Seele/types"
	"github.com/RedHuang-0622/seelex/backend/engine/context/seelectx"
	"github.com/RedHuang-0622/seelex/backend/workunit"
	storeworkunit "github.com/RedHuang-0622/seelex/store/workunit"
)

// 本文件是 SubagentSessions 的**落盘面**（与 subagent_sessions.go 的注册表面拆开，
// 同一 receiver、同包内互调，纯文件级拆分）：把节点当前内存态投影为 workunit
// Record 并写走落链。身份门、运行历史短临界区读、全量投影都在这一侧。

// persistLocked 把节点的当前内存态投影为 Record 并落盘
// （actor goroutine 内调用；best-effort，失败只记日志，不影响执行路径）。
//
// 节点会话身份（子会话 ID）未就绪时跳过本次投影：fork 派发序是先建 worktree 现场
// （AgentNode.Run 的 beginNodeWorktree→NoteWorktree）再创建并注册节点会话，注册前
// sessionIDs 还没有这个节点的子会话 ID；而记录文件名由 main+sub 两个 ID 拼成
// （store/workunit.Store.Write 的显式判据），缺一个就写不出可被主会话索引找到的记录，
// 落盘必然被拒并污染日志（2026-11-13 QA 现场）。跳过不丢数据：现场留在内存，注册/
// 阶段/终态的下一次 persist 按 buildRecordLocked 的**全量投影**幂等补写（同一条
// "未收口就留待补写"的思路，见 boot 侧结果回读的补终态）。
func (s *SubagentSessions) persistLocked(nodeID string) {
	if s.writer == nil || nodeID == "" {
		return
	}
	mainID := ""
	if s.mainSessionID != nil {
		mainID = s.mainSessionID()
	}
	if mainID == "" {
		return
	}
	if strings.TrimSpace(s.sessionIDs[nodeID]) == "" {
		return
	}
	record := s.buildRecordLocked(nodeID)
	record.MainSessionID = mainID
	projectID := s.writer.Store().ProjectID()
	if s.projectID != nil {
		projectID = s.projectID()
	}
	// 写走**链**：链上每一环增补自己这一层知道的事实（子代理那一环写身份），末端一次落盘。
	if err := s.writer.Save(projectID, mainID, record); err != nil {
		log.Printf("backend/multiagent/subagent: persist node session %q: %v", nodeID, err)
	}
}

// refreshLiveHistoryLocked 刷新并返回运行中节点的当前历史（actor goroutine 内
// 调用），**绝不阻塞**：Seele 把「整段 ChatStream 持有会话锁」换成了回合闸门 +
// 工作状态短临界区，`History()` 只取一次微秒级临界区，因此任何时刻都能直接读到
// 当前工作历史（旧实现要绕道 HistoryIfAvailable 的检查点快照，代价是最多滞后
// 一个检查点）。
//
// 空历史按空切片缓存（不是 nil）：调用方据"读到空"与"读不到"区分状态，nil 会让
// 「已注册但还没材料」看起来像「没注册」。
func (s *SubagentSessions) refreshLiveHistoryLocked(nodeID string, sess *frameworkSession.Session) []types.Message {
	if sess != nil {
		history := sess.History()
		if history == nil {
			history = []types.Message{}
		}
		s.liveHistories[nodeID] = history
	}
	return s.liveHistories[nodeID]
}

// buildRecordLocked 把节点当前内存态投影为 Record（actor goroutine 内调用）。
func (s *SubagentSessions) buildRecordLocked(nodeID string) storeworkunit.Record {
	record := storeworkunit.Record{
		SchemaVersion: storeworkunit.SchemaVersion,
		NodeID:        nodeID,
		SessionID:     s.sessionIDs[nodeID],
		Goal:          s.goals[nodeID],
		UpdatedAt:     time.Now().UTC(),
	}
	if sess := s.sessions[nodeID]; sess != nil {
		// 运行期落账读的就是会话当前工作历史（History 只取短临界区，**不再阻塞
		// actor**）：本函数由 RecordStage/RecordResult/NoteWorktree/NoteOutcome
		// 在节点运行期间触发，旧实现（会话锁持满整轮 + HistoryIfAvailable 检查点
		// 快照）让 actor 停在流式上（实测 28s），期间所有节点的详情与落账全部
		// 排队。现在读到的是权威工作历史本身。
		history := s.refreshLiveHistoryLocked(nodeID, sess)
		record.History = history
		record.ContextJSON, _ = json.Marshal(
			seelexctx.ExportSnapshotFromData(record.SessionID, record.Goal, len(history), s.trace),
		)
	} else if len(s.snapshots[nodeID]) > 0 {
		record.History = s.snapshots[nodeID]
		if snap := s.contextSnapshots[nodeID]; snap != nil {
			record.ContextJSON, _ = json.Marshal(snap)
		}
	} else if snap := s.contextSnapshots[nodeID]; snap != nil {
		record.ContextJSON, _ = json.Marshal(snap)
	}
	if stages := s.stages[nodeID]; len(stages) > 0 {
		record.StagesJSON, _ = json.Marshal(stages)
	}
	if result := s.results[nodeID]; result != nil {
		record.ResultJSON, _ = json.Marshal(result)
	}
	if wt, ok := s.worktrees[nodeID]; ok {
		record.Worktree = wt
	}
	if outcome, ok := s.outcomes[nodeID]; ok {
		record.Status = outcome.status
		record.Summary = outcome.summary
		record.Error = outcome.errMsg
	} else if _, running := s.sessions[nodeID]; running {
		// 词表只有一份（workunit.StatusRunning / StatusQueued）：这一格与"在跑"判据
		// （workunit.InFlight）是同一份事实，不许在这里再写一遍字面量。
		record.Status = workunit.StatusRunning.String()
	} else {
		record.Status = workunit.StatusQueued.String()
	}
	return record
}
