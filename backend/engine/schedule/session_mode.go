package schedule

// session_mode.go — 定时任务的**会话落点模式**（new_session / continue_task）。
//
// 判据只有这一份：定义归一（normalizeSpec → normalizeScheduledSession）把模式与
// 目标会话收敛成"TargetSessionID 就是这次触发要落到的会话"；执行面（装配根的
// ScheduledPromptExecutor）只读它，不再按旧 SessionID 分支。

import (
	"errors"
	"fmt"
	"strings"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// normalizeScheduledSession 归一"这次触发落到哪条会话"——落点判据的**唯一一份**。
//
//   - 显式 `new_session`：每次新开会话；同时给了会话目标就**显式拒绝**（"新开"与
//     "指定会话"是互相矛盾的定义，不静默挑一个）；
//   - `continue_task`：必须有一个目标会话（`target_session_id`，缺省取旧字段
//     `session_id`）；
//   - 空模式（旧定义）：有会话目标 → `continue_task`（旧语义就是"投给那条会话"），
//     否则 `new_session`（默认）。
//
// 两格冲突（target 与旧 SessionID 不同）同样显式拒绝。归一后 TargetSessionID 一定
// 是真正的落点，执行面只读它，不再按 SessionID 分支。
func normalizeScheduledSession(spec ScheduledTaskSpec) (string, string, error) {
	target := strings.TrimSpace(spec.TargetSessionID)
	legacy := strings.TrimSpace(spec.SessionID)
	if target == "" {
		target = legacy
	} else if legacy != "" && legacy != target {
		return "", "", fmt.Errorf("target_session_id %q 与 session_id %q 冲突", target, legacy)
	}
	rawMode := strings.TrimSpace(spec.SessionMode)
	mode, err := dto.NormalizeScheduledSessionMode(rawMode)
	if err != nil {
		return "", "", err
	}
	if rawMode == "" && target != "" {
		mode = dto.ScheduledSessionModeContinue
	}
	switch mode {
	case dto.ScheduledSessionModeContinue:
		if target == "" {
			return "", "", errors.New("continue_task 需要 target_session_id（要落到的那条既有会话）")
		}
	case dto.ScheduledSessionModeNew:
		if target != "" {
			return "", "", errors.New("new_session 不接受目标会话（要继续既有任务会话请用 continue_task + target_session_id）")
		}
	}
	return string(mode), target, nil
}
