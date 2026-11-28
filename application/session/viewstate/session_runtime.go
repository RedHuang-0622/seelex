package view_state

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"time"

	session "github.com/RedHuang-0622/seelex/application/session/state"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/kernel/sessionpolicy"
)

// ProjectDraftWorkspaceLocked injects the active draft's workspace binding
// into the visible session-workspace projection.
func (c *Coordinator) ProjectDraftWorkspaceLocked(snapshot *protocol.Snapshot) {
	if c == nil || snapshot == nil || c.draftView == nil {
		return
	}
	draftID, draftWorkspaceID := c.draftView()
	if draftID == "" {
		return
	}
	workspaceID := ""
	switch {
	case snapshot.Session.Draft && snapshot.Session.ID == draftID:
		if snapshot.CurrentWorkspace != nil {
			workspaceID = snapshot.CurrentWorkspace.ID
		}
	case draftWorkspaceID != "":
		workspaceID = draftWorkspaceID
	}
	if workspaceID == "" {
		return
	}
	if snapshot.SessionWorkspaces == nil {
		snapshot.SessionWorkspaces = make(map[string]string, 1)
	}
	snapshot.SessionWorkspaces[draftID] = workspaceID
}

// WithLiveSessionRowsLocked appends running/queued/awaiting sessions that are
// not yet persisted into the directory projection.
func (c *Coordinator) WithLiveSessionRowsLocked(rows []protocol.SessionInfo) []protocol.SessionInfo {
	if c == nil || c.units == nil {
		return rows
	}
	ids := c.units.UnitIDs()
	if len(ids) == 0 {
		return rows
	}
	draftID := ""
	if c.draftView != nil {
		draftID, _ = c.draftView()
	}
	listed := make(map[string]struct{}, len(rows))
	for _, row := range rows {
		listed[row.ID] = struct{}{}
	}
	live := make([]protocol.SessionInfo, 0, len(ids))
	for _, sessionID := range ids {
		if sessionID == "" || sessionID == draftID {
			continue
		}
		// 子代理 / teammate 的执行会话**不补行**（2026-10-30 用户口径）。
		//
		// 这条补行本是给"首轮在跑、还没落盘"的**用户会话**用的（否则新建会话要等
		// 回合收尾才出现在列表里）。但子代理会话也跑在本进程、状态同样是 running，
		// 于是派活之后左侧列表立刻多出一条**读不出正文**的条目——用户看到的就是
		// 「显示了条目却也看不到内容」。判据与目录投影同一份
		// （sessionpolicy.IsDerivedSessionID），两处不许各自认一遍形态。
		if switching.IsDerivedSessionID(sessionID) {
			continue
		}
		if _, ok := listed[sessionID]; ok {
			continue
		}
		status := c.SessionStatusLocked(sessionID)
		name := ""
		if c.titleForSession != nil {
			name = c.titleForSession(sessionID)
		}
		unit := c.units.Unit(sessionID)
		switch status {
		case protocol.SessionStatusRunning, protocol.SessionStatusQueued, protocol.SessionStatusAwaitingApproval:
		default:
			// A materialized first-request session has a title before its first
			// durable seq exists. Surface it immediately; otherwise the row is
			// missing until the turn starts or the first message commits.
			if name == "" || unit == nil || !unit.Resident() {
				continue
			}
		}
		row := protocol.SessionInfo{ID: sessionID, Name: name, UpdatedAt: time.Now()}
		live = append(live, row)
	}
	if len(live) == 0 {
		return rows
	}
	sort.Slice(live, func(i, j int) bool { return live[i].ID < live[j].ID })
	return append(live, rows...)
}

// EnrichDirectoryRowsLocked overlays session status, approval count and
// residency onto directory rows.
func (c *Coordinator) EnrichDirectoryRowsLocked(rows []protocol.SessionInfo) []protocol.SessionInfo {
	if c == nil {
		return rows
	}
	draftID := ""
	if c.draftView != nil {
		draftID, _ = c.draftView()
	}
	if draftID != "" {
		filtered := rows[:0]
		for _, row := range rows {
			if row.Status == protocol.SessionStatusDraft && row.ID != draftID {
				continue
			}
			filtered = append(filtered, row)
		}
		rows = filtered
	}
	for index := range rows {
		if draftID != "" && rows[index].ID == draftID {
			rows[index].Status = protocol.SessionStatusDraft
			continue
		}
		sessionID := rows[index].ID
		rows[index].Status = c.SessionStatusLocked(sessionID)
		// 目录标题回填：新建会话会造成目录行重建，旧会话的目录标题丢成
		// 空 Name，前端只好退化显示 ID。此处仅在 Name 缺失时从标题表
		// 回填；已有目录标题、用户 alias 一律不覆盖。
		if rows[index].Name == "" && c.titleForSession != nil {
			rows[index].Name = c.titleForSession(sessionID)
		}
		if unit := c.units.Unit(sessionID); unit != nil {
			rows[index].ApprovalCount = unit.PendingApprovalCount()
			rows[index].Resident = unit.Resident()
		}
	}
	return rows
}

// SessionStatusLocked projects the visible status of one session.
func (c *Coordinator) SessionStatusLocked(sessionID string) protocol.SessionStatus {
	if sessionID == "" {
		return protocol.SessionStatusDraft
	}
	facts := session.VisibleStatusFacts{Restoring: c.IsRestoringLocked(sessionID)}
	unit := c.units.Unit(sessionID)
	if unit != nil {
		chat := unit.ChatState()
		facts.HasUnit = true
		facts.PendingApprovalCount = unit.PendingApprovalCount()
		facts.Running = chat.Running
		facts.PendingRequests = len(unit.PendingRequests())
		facts.QueuedCount = chat.QueuedCount
	}
	return session.ProjectVisibleStatus(facts)
}

// IsRestoringLocked reports whether a session is in the cold-restore shell.
func (c *Coordinator) IsRestoringLocked(sessionID string) bool {
	if c == nil {
		return false
	}
	_, ok := c.restoring[sessionID]
	return ok
}

// SetRestoringLocked marks a session as entering cold restore.
func (c *Coordinator) SetRestoringLocked(sessionID string) {
	if c.restoring == nil {
		c.restoring = make(map[string]struct{})
	}
	c.restoring[sessionID] = struct{}{}
}

// ClearRestoringLocked removes the restore shell and wakes waiters.
func (c *Coordinator) ClearRestoringLocked(sessionID string) {
	delete(c.restoring, sessionID)
	c.signalRestoreLocked()
}

func (c *Coordinator) signalRestoreLocked() {
	if c.restoreSig == nil {
		c.restoreSig = make(chan struct{})
		return
	}
	close(c.restoreSig)
	c.restoreSig = make(chan struct{})
}

// RestoreSignalLocked returns the current restore-change signal.
func (c *Coordinator) RestoreSignalLocked() <-chan struct{} {
	if c.restoreSig == nil {
		c.restoreSig = make(chan struct{})
	}
	return c.restoreSig
}

func (c *Coordinator) nextViewEpochLocked() uint64 {
	c.viewEpoch++
	return c.viewEpoch
}

// NextViewEpochLocked advances the view activation clock.
func (c *Coordinator) NextViewEpochLocked() uint64 {
	return c.nextViewEpochLocked()
}

// MarkSessionViewIntentLocked records a new per-session activation intent.
func (c *Coordinator) MarkSessionViewIntentLocked(sessionID string) uint64 {
	if c.sessionViewIntent == nil {
		c.sessionViewIntent = make(map[string]uint64)
	}
	intent := c.nextViewEpochLocked()
	c.sessionViewIntent[sessionID] = intent
	return intent
}

// MarkSessionViewIntent records activation intent while taking the view lock.
// 返回本次领到的**全局视图序号**（视图归属 CAS 的令牌）。
func (c *Coordinator) MarkSessionViewIntent(sessionID string) uint64 {
	c.ViewMu.Lock()
	epoch := c.MarkSessionViewIntentLocked(sessionID)
	c.ViewMu.Unlock()
	return epoch
}

// SessionViewIntentLocked returns the latest activation intent for a session.
func (c *Coordinator) SessionViewIntentLocked(sessionID string) uint64 {
	return c.sessionViewIntent[sessionID]
}

// LatestViewIntentLocked 报告 epoch 是否仍是**全局最新**的视图请求（视图归属的 CAS 判据）。
//
// 为什么必须比全局而不是比按会话的那一份：视图只有一块。两个会话被同时请求切换时，
// 按会话的意图各自都"没被顶掉"，但屏幕上只能有一个——谁最后落笔就是谁。`viewEpoch`
// 是**全局单调时钟**（`nextViewEpochLocked` 每次 ++），所以"你领到的号仍是当前最大值"
// 恰好等价于"之后没有人再请求过切换"。
//
// 调用方必须持有 `ViewMu`（与提交 `Snapshot.Session` 同一临界区），否则判据与落笔之间
// 会再开一次窗口。
func (c *Coordinator) LatestViewIntentLocked(epoch uint64) bool {
	return epoch != 0 && epoch == c.viewEpoch
}

// RefreshRuntimeProjectionForSession samples outside the lock and applies the
// projection under it when a session is activated.
func (c *Coordinator) RefreshRuntimeProjectionForSession(sessionID string) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return
	}
	projection := c.CollectRuntimeProjectionFor(context.Background(), sessionID)
	c.ViewMu.Lock()
	c.ApplyRuntimeProjectionForLocked(sessionID, projection)
	c.ViewMu.Unlock()
}

// SetTurnSpeakerLocked 记录本回合的人设主体（回合开始时调用；speaker 为空 =
// 撤销该格——非 Dot 回合不留陈旧主体）。调用方必须持有 ViewMu。
func (c *Coordinator) SetTurnSpeakerLocked(sessionID, speaker string) {
	speaker = strings.TrimSpace(speaker)
	if speaker == "" {
		delete(c.turnSpeakers, sessionID)
		return
	}
	if c.turnSpeakers == nil {
		c.turnSpeakers = make(map[string]string)
	}
	c.turnSpeakers[sessionID] = speaker
}

// TurnSpeakerLocked 读本回合的人设主体（空 = 非 Dot/固定人设回合）。
// 调用方必须持有 ViewMu。
func (c *Coordinator) TurnSpeakerLocked(sessionID string) string {
	return strings.TrimSpace(c.turnSpeakers[sessionID])
}

// TurnRoleNameLocked 是本回合行归属落款的**唯一判据**：人设主体（Dot 群聊 =
// dot_id），缺席 = 固定人设 → main。调用方必须持有 ViewMu。
func (c *Coordinator) TurnRoleNameLocked(sessionID string) string {
	if speaker := c.TurnSpeakerLocked(sessionID); speaker != "" {
		return speaker
	}
	return protocol.RoleNameMain
}

// AppendAssistantPlaceholderAfterToolLocked appends one empty assistant row
// after a tool result unless the tail already is one.
func (c *Coordinator) AppendAssistantPlaceholderAfterToolLocked(sessionID string) *protocol.Message {
	emptyAssistantTail := false
	c.SessionViewReadLocked(sessionID, func(view *session.View) {
		if n := len(view.Conversation); n > 0 {
			last := view.Conversation[n-1]
			emptyAssistantTail = last.Role == "assistant" && last.Content == "" && last.Tool == nil
		}
	})
	if emptyAssistantTail {
		return nil
	}
	return c.AppendMessageWithOriginLockedFor(sessionID, "assistant", "", nil, protocol.MessageOrigin{
		RoleName: c.TurnRoleNameLocked(sessionID), RoleSessionID: sessionID,
		RoundID: c.tasks.RoleRoundFor(sessionID),
	})
}

// SessionViewEmptyLocked reports whether a session has no visible messages.
func (c *Coordinator) SessionViewEmptyLocked(sessionID string) bool {
	unit := c.units.Unit(sessionID)
	if unit == nil {
		return true
	}
	empty := true
	unit.View.Read(func(view *session.View) {
		empty = len(view.Conversation) == 0
	})
	return empty
}

// RecordReadFileForSessionLocked records/refreshes one read-file reference.
func (c *Coordinator) RecordReadFileForSessionLocked(sessionID, arguments string) {
	var input struct {
		Path string `json:"path"`
	}
	if json.Unmarshal([]byte(arguments), &input) != nil {
		return
	}
	input.Path = strings.TrimSpace(input.Path)
	if input.Path == "" {
		return
	}
	now := time.Now()
	c.SessionViewMutateLocked(sessionID, func(view *session.View) {
		for index := range view.ReadFiles {
			if view.ReadFiles[index].Path == input.Path {
				view.ReadFiles[index].ReadAt = now
				return
			}
		}
		view.ReadFiles = append(view.ReadFiles, protocol.ReadFileRef{Path: input.Path, ReadAt: now})
	})
	c.MirrorActiveViewLocked()
}
