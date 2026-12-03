package assembly

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/RedHuang-0622/seelex/application/assembly/continuation"
	applicationexecution "github.com/RedHuang-0622/seelex/application/execution"
	applicationgoal "github.com/RedHuang-0622/seelex/application/goal"
	goaldomain "github.com/RedHuang-0622/seelex/kernel/goal"
)

// 自动续跑的装配入口：把既有组件作为端口值交给 application/assembly/continuation
// 子包（判据在 application/execution，事实源在各自的域）。
// 接线清单与语义：docs/arch/goal-auto-continue.md §2.8.8。

// sessionIdleForAsyncTrigger reports whether a session can start a completion
// turn. A missing unit is deliberately treated as unavailable.
func (service *Service) sessionIdleForAsyncTrigger(sessionID string) bool {
	service.ViewMu.RLock()
	defer service.ViewMu.RUnlock()
	if service.closed || service.draining {
		return false
	}
	unit := service.sessions.Unit(sessionID)
	if unit == nil {
		return false
	}
	return !unit.ChatState().Running
}

// goalContinuationGate 返回**缓存的**续跑 gate 实例（Service 上只有一份）。
//
// 为什么要缓存：⏸/⟳ 的写入口按一次键就要用一次 gate，每次现拼一遍 deps 只是白造
// 闭包；workTableRuntime 那一条接线不受影响（它在装配时拿的是自己那份实例，两者都
// 只读同一份事实源——gate 自身无状态）。
func (service *Service) goalContinuationGate() *applicationexecution.ContinuationApplication {
	service.goalContinuationMu.Lock()
	defer service.goalContinuationMu.Unlock()
	if service.goalContinuation == nil {
		service.goalContinuation = service.continuationGate()
	}
	return service.goalContinuation
}

// pauseGoalContinuation / continueGoalContinuation 是 **pull 通道**的写入口
// （goal 域把用户按下的 ⏸/⟳ 转到这里）：Pause 只写暂停位、Continue 只清位，
// 两者都**不**打断正在跑的回合、也**不**立即起回合（那是 push 通道的
// PauseAndInterrupt / Resume，本契约明确不用）。
//
// 2026-12-03 用户裁决：goal 的 ⏸ 保持原设定——它不是急停；急停是输入框的红色
// 停止键（`turn.off` + host 杀子进程）。暂停位只能由 goal 的“继续/恢复”清除，
// 用户发消息不算恢复（见 kernel/task.ClearStopIntentFor 的注释）。
func (service *Service) pauseGoalContinuation(sessionID string) error {
	return service.writeGoalContinuation(sessionID, true)
}

// continueGoalContinuation 是 ⟳：只清暂停位。
func (service *Service) continueGoalContinuation(sessionID string) error {
	return service.writeGoalContinuation(sessionID, false)
}

func (service *Service) writeGoalContinuation(sessionID string, pause bool) error {
	if strings.TrimSpace(sessionID) == "" {
		return applicationgoal.ErrContinuationUnavailable
	}
	gate := service.goalContinuationGate()
	if gate == nil {
		return applicationgoal.ErrContinuationUnavailable
	}
	// 写位：只落层二状态（绑定当前 goal），不碰任何在飞回合。
	if pause {
		gate.Pause(sessionID)
		return nil
	}
	gate.Continue(sessionID)
	return nil
}

// continuationGate 组装续跑 gate。
func (service *Service) continuationGate() *applicationexecution.ContinuationApplication {
	return continuation.New(continuation.Ports{
		Tasks:        service.components.tasks,
		Goals:        service.components.goalApplication,
		Sessions:     service.sessions,
		RoleSessions: service.components.roleSessions,
		Idle:         service.sessionIdleForAsyncTrigger,
		Submit:       service.components.conversationTurn.submission.SubmitFor,
		Audit: func(sessionID string, entry applicationexecution.ContinuationAudit) {
			detail := strings.TrimSpace(entry.Detail)
			if entry.Truncated {
				detail = strings.TrimSpace(detail + " truncated=true")
			}
			if entry.Manual {
				detail = strings.TrimSpace(detail + " manual=true")
			}
			_ = service.components.goalApplication.AuditFor(context.Background(), sessionID, goaldomain.AuditEntry{
				Kind:   goaldomain.EventKind(entry.Kind),
				GoalID: entry.GoalID,
				At:     time.Now().Unix(),
				Reason: entry.Reason,
				Detail: strings.TrimSpace(detail + " attempt=" + strconv.Itoa(entry.Attempt)),
			})
		},
	})
}
