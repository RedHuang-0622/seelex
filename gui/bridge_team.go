package gui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/RedHuang-0622/seelex/contract/dto"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

const (
	asyncWorkRowPrefix        = "async:"
	maxAsyncDetailOutputBytes = 16 << 10
)

// SubagentSessionDetail 返回子代理节点详情（会话记录 + 上下文快照 +
// 功能打点；条目详情弹窗唯一的数据面）。
//
// split 形态下 Subagents 端口为未接线桩（执行域子会话改走 hub/sessiond 独立进程），
// 此时若统一会话读面 Conversation 已接线，则回退到 conversation.view 读取目标子会话
// 并投影为 protocol.SubagentDetail。
func (bridge *Bridge) SubagentSessionDetail(nodeID, sessionID string) (*protocol.SubagentDetail, error) {
	ctx := bridge.requestContext()
	var subagentErr error
	if bridge.deps.Subagents != nil {
		detail, err := bridge.deps.Subagents.Detail(ctx, nodeID)
		if err == nil {
			return detail, nil
		}
		subagentErr = err
	}
	if handle, ok := asyncJobHandle(nodeID); ok {
		return bridge.asyncJobDetailFromSnapshot(ctx, strings.TrimSpace(nodeID), handle, subagentErr)
	}
	if bridge.deps.Conversation != nil {
		targetID := strings.TrimSpace(nodeID)
		if targetID == "" {
			targetID = strings.TrimSpace(sessionID)
		}
		if targetID != "" {
			page, viewErr := bridge.deps.Conversation.View(
				ctx,
				dto.ConversationSessionRef{
					Kind:      dto.ConversationMain,
					SessionID: targetID,
				},
				dto.ConversationViewRequest{
					Offset: 0,
					Limit:  200,
				},
			)
			if viewErr == nil {
				return projectSessionPageToSubagentDetail(targetID, page), nil
			}
			if subagentErr == nil {
				return nil, viewErr
			}
		}
	}
	if subagentErr != nil {
		return nil, subagentErr
	}
	return nil, errors.New("当前 Application 未装配子代理详情读面")
}

func asyncJobHandle(nodeID string) (string, bool) {
	trimmed := strings.TrimSpace(nodeID)
	if !strings.HasPrefix(trimmed, asyncWorkRowPrefix) {
		return "", false
	}
	handle := strings.TrimSpace(strings.TrimPrefix(trimmed, asyncWorkRowPrefix))
	if handle == "" {
		return "", false
	}
	return handle, true
}

func (bridge *Bridge) asyncJobDetailFromSnapshot(ctx context.Context, rowID, handle string, fallbackErr error) (*protocol.SubagentDetail, error) {
	if bridge.deps.ViewSnapshot == nil {
		if fallbackErr != nil {
			return nil, fallbackErr
		}
		return nil, errors.New("当前 Application 未装配快照读面，无法读取后台任务详情")
	}
	snapshot, err := bridge.deps.ViewSnapshot.Snapshot(ctx)
	if err != nil {
		return nil, err
	}
	var matched *protocol.WorkItem
	for index := range snapshot.Runtime.WorkTable {
		row := &snapshot.Runtime.WorkTable[index]
		if row.SourceID == rowID || row.ID == rowID {
			matched = row
			break
		}
	}
	if matched == nil {
		return &protocol.SubagentDetail{
			Async: &protocol.SubagentAsyncRun{
				Handle: handle,
				Found:  false,
			},
		}, nil
	}
	return projectAsyncWorkItemToDetail(*matched, handle), nil
}

func projectAsyncWorkItemToDetail(row protocol.WorkItem, handle string) *protocol.SubagentDetail {
	state := asyncStateFromWorkItem(row)
	running := state == dto.AsyncStateRunning.String()
	status := asyncNodeStatusFromState(state)
	logPath := ""
	for _, candidate := range row.Attachments {
		if trimmed := strings.TrimSpace(candidate); trimmed != "" {
			logPath = trimmed
			break
		}
	}
	output, windowed, logBytes, tail := readAsyncLogTail(logPath, maxAsyncDetailOutputBytes)
	elapsed := asyncWorkItemElapsed(row, running)
	exitCode := -1
	if !running {
		if parsed, ok := parseExitCodeFromTrace(row.Trace); ok {
			exitCode = parsed
		} else if status == protocol.NodeCompleted {
			exitCode = 0
		} else {
			exitCode = 1
		}
	}
	summary := ""
	if !running && len(row.Trace) > 0 {
		summary = strings.TrimSpace(row.Trace[len(row.Trace)-1].Evidence)
	}
	job := &protocol.SubagentAsyncRun{
		Handle:         handle,
		Kind:           "process",
		State:          state,
		Command:        extractAsyncCommand(row.Description, handle),
		Description:    strings.TrimSpace(row.Task),
		LogPath:        logPath,
		LogBytes:       logBytes,
		ExitCode:       exitCode,
		Summary:        summary,
		Tail:           tail,
		Output:         output,
		OutputWindowed: windowed,
		Found:          true,
		StartedAt:      row.StartedAt,
		EndedAt:        row.EndedAt,
	}
	detail := &protocol.SubagentDetail{
		Running: running,
		Status:  status,
		Elapsed: elapsed,
		Goal:    job.Description,
		Summary: summary,
		Trace:   append([]protocol.WorkTracePoint(nil), row.Trace...),
		Async:   job,
	}
	if status == protocol.NodeFailed && summary != "" {
		detail.Error = summary
	}
	return detail
}

func asyncStateFromWorkItem(row protocol.WorkItem) string {
	if len(row.Trace) > 0 {
		switch strings.ToLower(strings.TrimSpace(row.Trace[len(row.Trace)-1].Status)) {
		case "running":
			return dto.AsyncStateRunning.String()
		case "done", "completed":
			return dto.AsyncStateDone.String()
		case "killed":
			return dto.AsyncStateKilled.String()
		case "failed", "error":
			return dto.AsyncStateFailed.String()
		}
	}
	switch strings.ToLower(strings.TrimSpace(row.Status)) {
	case "running", "doing", "active", "pending", "queued", "retry":
		return dto.AsyncStateRunning.String()
	case "completed", "done", "success":
		return dto.AsyncStateDone.String()
	case "killed":
		return dto.AsyncStateKilled.String()
	default:
		return dto.AsyncStateFailed.String()
	}
}

func asyncNodeStatusFromState(state string) protocol.NodeStatus {
	switch state {
	case dto.AsyncStateRunning.String():
		return protocol.NodeRunning
	case dto.AsyncStateDone.String():
		return protocol.NodeCompleted
	case dto.AsyncStateFailed.String(), dto.AsyncStateKilled.String():
		return protocol.NodeFailed
	default:
		return protocol.NodeUnknown
	}
}

func asyncWorkItemElapsed(row protocol.WorkItem, running bool) string {
	if !row.StartedAt.IsZero() {
		var d time.Duration
		if running || row.EndedAt.IsZero() {
			d = time.Since(row.StartedAt)
		} else {
			d = row.EndedAt.Sub(row.StartedAt)
		}
		if d < 0 {
			d = 0
		}
		return formatAsyncDuration(d)
	}
	return strings.TrimSpace(row.Elapsed)
}

func formatAsyncDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	if d < time.Second {
		return fmt.Sprintf("%dms", d.Milliseconds())
	}
	if d < time.Minute {
		return fmt.Sprintf("%.1fs", d.Seconds())
	}
	totalSec := int(d.Seconds())
	mins := totalSec / 60
	remSec := totalSec % 60
	if mins < 60 {
		return fmt.Sprintf("%dm%02ds", mins, remSec)
	}
	hours := mins / 60
	remMin := mins % 60
	return fmt.Sprintf("%dh%02dm", hours, remMin)
}

func extractAsyncCommand(description, handle string) string {
	text := strings.TrimSpace(description)
	text = strings.TrimPrefix(text, "后台命令:")
	text = strings.TrimSpace(text)
	if handle != "" {
		text = strings.TrimSuffix(text, "（handle="+handle+"）")
		text = strings.TrimSuffix(text, "(handle="+handle+")")
	}
	return strings.TrimSpace(text)
}

func parseExitCodeFromTrace(trace []protocol.WorkTracePoint) (int, bool) {
	for index := len(trace) - 1; index >= 0; index-- {
		evidence := trace[index].Evidence
		pos := strings.Index(evidence, "exit ")
		if pos < 0 {
			continue
		}
		rest := strings.TrimSpace(evidence[pos+len("exit "):])
		fields := strings.Fields(rest)
		if len(fields) == 0 {
			continue
		}
		if code, err := strconv.Atoi(strings.TrimRight(fields[0], "·,;)）")); err == nil {
			return code, true
		}
	}
	return 0, false
}

func readAsyncLogTail(logPath string, maxBytes int64) (output string, windowed bool, logBytes int64, tail string) {
	if strings.TrimSpace(logPath) == "" || maxBytes <= 0 {
		return "", false, 0, ""
	}
	file, err := os.Open(logPath)
	if err != nil {
		return "", false, 0, ""
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return "", false, 0, ""
	}
	size := info.Size()
	if size <= 0 {
		return "", false, 0, ""
	}
	if size > maxBytes {
		windowed = true
		if _, err := file.Seek(size-maxBytes, io.SeekStart); err != nil {
			return "", false, size, ""
		}
	}
	raw, err := io.ReadAll(io.LimitReader(file, maxBytes))
	if err != nil {
		return "", windowed, size, ""
	}
	if windowed {
		for len(raw) > 0 && !utf8.Valid(raw[:min(len(raw), utf8.UTFMax)]) && !utf8.RuneStart(raw[0]) {
			raw = raw[1:]
		}
	}
	output = string(raw)
	for _, line := range strings.Split(strings.TrimRight(output, "\r\n"), "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			tail = trimmed
		}
	}
	return output, windowed, size, tail
}

func projectSessionPageToSubagentDetail(targetID string, page dto.SessionRecordPage) *protocol.SubagentDetail {
	sessionID := strings.TrimSpace(page.SessionID)
	if sessionID == "" {
		sessionID = targetID
	}
	status, running := subagentStatusFromSessionStatus(page.Status)
	messages := make([]protocol.Message, 0, len(page.Records))
	for _, rec := range page.Records {
		messages = append(messages, conversationRecordToMessage(rec))
	}
	return &protocol.SubagentDetail{
		SessionID:    sessionID,
		Running:      running,
		Status:       status,
		Elapsed:      subagentElapsedFromRecords(page.Records, running),
		Conversation: messages,
	}
}

// subagentElapsedFromRecords 用会话记录的时刻现算子会话耗时（路线 A，零契约变更）。
//
// 为什么在桥侧现算：契约里的子会话摘要是 `SubsessionSummary`，唯一时间格 `UpdatedAt`
// 的语义是「最后一次更新」而不是开始时刻，没有 started_at/finished_at；详情的
// `SubagentDetail.Elapsed` 却是一个**存在**的字段（`contract/protocol/state.go`），
// 前端信息卡的「耗时」那一格读的就是它。
//
// 口径：
//   - 终态：`max(At) − min(At)`（这一串记录最早到最晚的跨度）；
//   - 运行中：`time.Since(min(At))`（页面既有的 1.5s 轮询会重算，不另开定时器）；
//   - **不足两条带时间的记录 → 留空**：量不出跨度就如实留空让前端显示「—」，
//     回 "0s" 是把「只有一个时刻」说成一个具体数值。
//
// 格式化复用 formatAsyncDuration，不另写第二份。
func subagentElapsedFromRecords(records []dto.ConversationRecord, running bool) string {
	earliest, latest := time.Time{}, time.Time{}
	stamped := 0
	for _, rec := range records {
		if rec.At.IsZero() {
			continue
		}
		stamped++
		if earliest.IsZero() || rec.At.Before(earliest) {
			earliest = rec.At
		}
		if latest.IsZero() || rec.At.After(latest) {
			latest = rec.At
		}
	}
	if stamped < 2 {
		return ""
	}
	if running {
		return formatAsyncDuration(time.Since(earliest))
	}
	return formatAsyncDuration(latest.Sub(earliest))
}

func subagentStatusFromSessionStatus(raw string) (protocol.NodeStatus, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "running", "progressing", "active":
		return protocol.NodeRunning, true
	case "pending":
		return protocol.NodePending, false
	case "queued":
		return protocol.NodeQueued, false
	case "completed", "done", "idle", "archived":
		return protocol.NodeCompleted, false
	case "failed", "error":
		return protocol.NodeFailed, false
	case "aborted", "interrupted":
		return protocol.NodeAborted, false
	case "canceled", "cancelled":
		return protocol.NodeCanceled, false
	default:
		if parsed, ok := dto.NodeStatusFromFramework(raw); ok {
			return parsed, parsed == protocol.NodeRunning
		}
		return protocol.NodeUnknown, false
	}
}

func conversationRecordToMessage(rec dto.ConversationRecord) protocol.Message {
	role := strings.TrimSpace(rec.Role)
	msg := protocol.Message{
		ID:               rec.ID,
		Role:             role,
		Content:          rec.Content,
		Kind:             string(rec.Kind),
		ReasoningContent: rec.Reasoning,
		CreatedAt:        rec.At,
	}
	switch rec.Kind {
	case dto.ConversationRecordUser:
		if msg.Role == "" {
			msg.Role = "user"
		}
	case dto.ConversationRecordSystem:
		if msg.Role == "" {
			msg.Role = "system"
		}
	case dto.ConversationRecordAssistant, dto.ConversationRecordReasoning:
		if msg.Role == "" {
			msg.Role = "assistant"
		}
	case dto.ConversationRecordToolCall:
		if msg.Role == "" {
			msg.Role = "assistant"
		}
		msg.Tool = &protocol.ToolCall{
			ID:        rec.ToolCallID,
			Name:      rec.ToolName,
			Arguments: rec.Content,
			Status:    protocol.ToolCallStatusOfRecord(rec.Status),
		}
	case dto.ConversationRecordToolResult:
		if msg.Role == "" {
			msg.Role = "tool"
		}
		msg.Tool = &protocol.ToolCall{
			ID:     rec.ToolCallID,
			Name:   rec.ToolName,
			Result: rec.Content,
			Error:  rec.Error,
			Status: protocol.ToolCallStatusOfRecord(rec.Status),
		}
	}
	return msg
}

// ClearSubagentTree 清空子代理树（工作区「子代理」分区清空按钮）。
func (bridge *Bridge) ClearSubagentTree() error {
	return bridge.deps.Subagents.ClearTree(bridge.requestContext())
}

// UpdateWorkItemStatus 更新工作表格任务状态（参数透传；业务校验在
// application 层，Bridge 不维护状态）。
func (bridge *Bridge) UpdateWorkItemStatus(id, status string) error {
	return bridge.deps.WorkItems.UpdateWorkItemStatus(bridge.requestContext(), id, status)
}

// AgentTeamRoleSnapshot 读取某个角色会话的只读观察面（成员行「查看会话」/ 团队看板
// 「员工会话」入口）：EXEC（main）与 ADVISOR（tl）等角色各自有独立会话，前端据此把
// 两个 agent 的真实行分开显示，而不是把角色正文混进主会话。只读，不写任何状态。
//
// 方法名**保留不改**（2026-10-12 J-1a 的显式口径）：前端 `gui/frontend/dist/app.js`
// 按这个名字调 RPC，改名等于给并行条目制造一次无谓联动。它是**通用角色会话只读
// 观察面**，与已经退场的 Agent Team 装配面无关。
//
// 2026-10-12 起 `role_session_id` 必填，调用方自己给：此前"只带 role_name"的回退是
// 从成员表（`AgentTeamView`）反解角色会话号——那张成员表已随装配面退场，回退没有
// 事实来源，所以这里**不再有回退**（缺号即报错，不再猜）。
func (bridge *Bridge) AgentTeamRoleSnapshot(sessionID, roleName, roleSessionID string) (dto.RoleSnapshot, error) {
	if bridge.deps.RoleSessions == nil {
		return dto.RoleSnapshot{}, errors.New("当前 Application 未装配角色会话读面")
	}
	roleName = strings.TrimSpace(roleName)
	if roleName == "" {
		return dto.RoleSnapshot{}, errors.New("角色名不能为空")
	}
	session := bridge.roleSessionTarget(sessionID)
	if session == "" {
		return dto.RoleSnapshot{}, errors.New("当前没有可查看的角色会话")
	}
	roleSessionID = strings.TrimSpace(roleSessionID)
	if roleSessionID == "" {
		return dto.RoleSnapshot{}, fmt.Errorf("角色 %s 还没有独立会话（role_session_id 必填）", roleName)
	}
	return bridge.deps.RoleSessions.RoleSnapshot(bridge.requestContext(), session, roleName, roleSessionID)
}

// TeammateSessionLive 读取**当前 teammate 会话**的实时只读投影（"这件事的会话此刻在
// 说什么"）——团队看板里点开一个工作项/一位 teammate 时用它，而不是读会话库。
//
// 为什么要单开一个读面（2026-10-04 用户口径：查看 teammate 的会话"全是历史会话"）：
// 员工的角色会话是落盘的长期历史（跨工作项、跨轮次）；而一 Work Item 有**自己的会话**
// （一 Work Item 一套 Session + worktree），那一轮活是**进程内执行面**（刻意不接
// DurableHistory）——从会话库读它只会读到主会话的历史。
//
// 只读，不写任何状态；会话不在本进程里 → Running=false 的视图（调用方据此如实说明，
// 而不是假装"看到的是空的当前会话"）。
func (bridge *Bridge) TeammateSessionLive(roleSessionID string) (dto.TeammateSessionLiveView, error) {
	return bridge.teammateSessionLive(roleSessionID, 0, 0, false)
}

// TeammateSessionLivePage 是同一份读数的**分页读法**（有界窗口 + 分页）：前端"翻页"用
// 它（offset 从该会话第一条算起；limit<=0 → 后端默认页大小）。与 TeammateSessionLive
// 共用同一份裁剪/分页判据，桥只做参数归一与转发，不缓存、不推导第二份事实。
func (bridge *Bridge) TeammateSessionLivePage(roleSessionID string, offset, limit int) (dto.TeammateSessionLiveView, error) {
	return bridge.teammateSessionLive(roleSessionID, offset, limit, true)
}

// WorkItemExecution is the single server read for WorkItem details and the
// teammate WorkItem progress/session page.
func (bridge *Bridge) WorkItemExecution(mainSessionID, itemID string, offset, limit int) (dto.WorkItemExecutionView, error) {
	if bridge.deps.WorkItems == nil {
		return dto.WorkItemExecutionView{}, errors.New("当前 Application 未装配工作项读面")
	}
	return bridge.deps.WorkItems.WorkItemExecution(bridge.requestContext(), strings.TrimSpace(mainSessionID), strings.TrimSpace(itemID), dto.ConversationViewRequest{
		Offset: offset, Limit: limit,
	})
}

// TeammateInspection returns prompt, plugin, limit, and permission details.
func (bridge *Bridge) TeammateInspection(mainSessionID, role string) (dto.TeammateInspectionView, error) {
	if bridge.deps.WorkItems == nil {
		return dto.TeammateInspectionView{}, errors.New("当前 Application 未装配工作项读面")
	}
	return bridge.deps.WorkItems.TeammateInspection(bridge.requestContext(), strings.TrimSpace(mainSessionID), strings.TrimSpace(role))
}

// ToolResultContent 按 result_ref 分页读回完整工具输出（快照被截断的
// 工具输出，"加载完整输出"数据源；参数透传，业务校验在 application 层）。
func (bridge *Bridge) ToolResultContent(resultRef string, offset, limit int) (protocol.ToolResultPage, error) {
	return bridge.deps.References.ToolResultContent(bridge.requestContext(), resultRef, offset, limit)
}

// ToolRecordBoard 返回工具记录看板（会话级读数：当前视图会话自己的累计）。
//
// 走"按需拉取"而不是快照：快照是**会话作用域**的可重放状态，把进程级计数塞进去会
// 让"重放一份会话快照"听起来像"重放这台机器的计数"（与 PerfStats 同一条理由）。
func (bridge *Bridge) ToolRecordBoard() protocol.ToolRecordBoard {
	if bridge.deps.ToolRecords == nil {
		return protocol.ToolRecordBoard{}
	}
	return bridge.deps.ToolRecords.Board(bridge.requestContext())
}

// SetToolRecordEnabled 开关工具记录计数（设置里那一个开关；返回生效值）。
//
// 未装配记录面的宿主显式报错（而不是静默返回 false）：用户按了开关却什么都没发生，
// 比"这个宿主不支持"更坏。
func (bridge *Bridge) SetToolRecordEnabled(enabled bool) (bool, error) {
	if bridge.deps.ToolRecords == nil {
		return false, fmt.Errorf("工具记录未装配（宿主不支持计数开关）")
	}
	return bridge.deps.ToolRecords.SetEnabled(bridge.requestContext(), enabled)
}
