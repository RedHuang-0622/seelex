package registry

// child_session_output.go — job_output / job_kill / job_close 的下级会话分支与状态归一。

import (
	"context"
	"fmt"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// childJobOutput 走 ChildSessions.Output：有界等待、不持有会话锁（plan §5.3）。
func (r *Router) childJobOutput(ctx context.Context, child ChildSession, wait time.Duration) (string, error) {
	if r.deps.ChildSessions == nil {
		return "", fmt.Errorf("job: 下级会话端口未装配")
	}
	result, err := r.deps.ChildSessions.Output(ctx, child.SessionID, wait)
	if err != nil {
		return "", fmt.Errorf("job_output: %w", err)
	}
	handle := result.SessionID
	if handle == "" {
		handle = child.SessionID
	}
	state := childOutputAsyncState(result.State)
	status := "finished"
	if state == dto.AsyncStateRunning {
		status = "running"
	}
	return string(mustEncodePayload(asyncPayload{
		Status: status, Handle: handle, Kind: "child_session",
		State:   state,
		Output:  result.Reply,
		Summary: result.Title,
		Hint:    "下级会话的最近一轮读数；需要继续对话用 job_send，停止用 job_kill，归档用 job_close。",
	})), nil
}

// childOutputAsyncState 将下级会话端口返回的状态词（AsyncState / TurnStatus / SessionStatus）
// 明确归一为 dto.AsyncState（running / done / failed / killed / unknown），避免把
// TurnStatus（completed/interrupted/progressing）或 SessionStatus（idle/queued/pending）
// 直接喂给 dto.ParseAsyncState 误落成 unknown。
func childOutputAsyncState(raw string) dto.AsyncState {
	if state, ok := dto.ParseAsyncState(raw); ok {
		return state
	}
	if turn, ok := dto.ParseTurnStatus(raw); ok {
		switch turn {
		case dto.TurnProgressing:
			return dto.AsyncStateRunning
		case dto.TurnCompleted, dto.TurnIdle:
			return dto.AsyncStateDone
		case dto.TurnFailed:
			return dto.AsyncStateFailed
		case dto.TurnInterrupted:
			return dto.AsyncStateKilled
		case dto.TurnBlocked, dto.TurnNeedsUserDecision:
			return dto.AsyncStateUnknown
		default:
			return dto.AsyncStateUnknown
		}
	}
	if status, ok := dto.ParseSessionStatus(raw); ok {
		switch status {
		case dto.SessionStatusRunning, dto.SessionStatusQueued,
			dto.SessionStatusPending, dto.SessionStatusRestoring,
			dto.SessionStatusAwaitingApproval:
			return dto.AsyncStateRunning
		case dto.SessionStatusIdle, dto.SessionStatusArchived:
			return dto.AsyncStateDone
		default:
			return dto.AsyncStateUnknown
		}
	}
	return dto.AsyncStateUnknown
}

func (r *Router) childJobKill(ctx context.Context, child ChildSession) (string, error) {
	if r.deps.ChildSessions == nil {
		return "", fmt.Errorf("job: 下级会话端口未装配")
	}
	if err := r.deps.ChildSessions.Stop(ctx, child.SessionID); err != nil {
		return "", fmt.Errorf("job_kill: %w", err)
	}
	return string(mustEncodePayload(asyncPayload{
		Status: "killed", Handle: child.SessionID, Kind: "child_session",
		State: asyncStateKilled,
		Hint:  "下级会话已停止；已产出内容保留，归档用 job_close。",
	})), nil
}

func (r *Router) childJobClose(ctx context.Context, child ChildSession) (string, error) {
	if r.deps.ChildSessions == nil {
		return "", fmt.Errorf("job: 下级会话端口未装配")
	}
	if err := r.deps.ChildSessions.Close(ctx, child.SessionID); err != nil {
		return "", fmt.Errorf("job_close: %w", err)
	}
	return string(mustEncodePayload(asyncPayload{
		Status: "retired", Handle: child.SessionID, Kind: "child_session",
		State: asyncStateDone,
		Hint:  "下级会话已归档（归档不删正文）。",
	})), nil
}

// clampChildWait 把 job_output{wait_ms} 收进 [0, 30s]。
func clampChildWait(waitMS int) time.Duration {
	if waitMS <= 0 {
		return 0
	}
	wait := time.Duration(waitMS) * time.Millisecond
	if wait > childOutputWaitCap {
		return childOutputWaitCap
	}
	return wait
}

func mustEncodePayload(payload asyncPayload) []byte {
	encoded, err := encodeAsync(payload)
	if err != nil {
		return []byte(`{"status":"error"}`)
	}
	return encoded
}
