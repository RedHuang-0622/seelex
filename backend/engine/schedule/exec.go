package schedule

// exec.go —— 定时任务**命令执行体**（2026-11-20 从 schedule.go 拆出：文件预算
// BM001「要长大先拆」；行为零变化）。执行纪律不变：
//   - 白名单（s.commands）是唯一授权面：不在册的命令键拒绝；
//   - argv 直传不经 shell；cwd 固定为登记的 WorkingDir；
//   - 环境清洗复用 sandbox.ScrubEnvironment（判据唯一实现在 backend/limit/sandbox，
//     定时任务不另持一份敏感名单）；
//   - 超时由 command.TimeoutSec（缺省 scheduledDefaultTimeout）决定。

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	security "github.com/RedHuang-0622/seelex/backend/limit/gate"
	"github.com/RedHuang-0622/seelex/backend/limit/sandbox"
	"github.com/RedHuang-0622/seelex/internal/winhide"
)

// runCommand 执行白名单命令：argv 直传（不经 shell），cwd 固定，
// 环境变量清洗（复用 sandbox.ScrubEnvironment——判据的唯一实现在 backend/limit/sandbox，
// 定时任务不另持一份敏感名单），带超时。
func (s *State) runCommand(t *task) (string, error) {
	s.mu.Lock()
	command, ok := s.commands[t.spec.Command]
	s.mu.Unlock()
	if !ok {
		return "", fmt.Errorf("命令 %q 不在白名单中", t.spec.Command)
	}
	if len(command.Argv) == 0 {
		return "", fmt.Errorf("命令 %q 未配置可执行参数", command.Key)
	}
	timeout := command.TimeoutSec
	if timeout <= 0 {
		timeout = scheduledDefaultTimeout
	}
	runCtx, cancel := context.WithTimeout(s.ctx, time.Duration(timeout)*time.Second)
	defer cancel()
	execCmd := exec.CommandContext(runCtx, command.Argv[0], command.Argv[1:]...)
	winhide.Apply(execCmd)
	execCmd.Dir = command.WorkingDir
	execCmd.Env = sandbox.ScrubEnvironment(os.Environ())
	security.ConfigureHiddenCommand(execCmd)
	output, err := execCmd.CombinedOutput()
	if err != nil {
		message := fmt.Sprintf("命令 %q 退出失败: %v", command.Key, err)
		if strings.TrimSpace(string(output)) != "" {
			message += "\n" + tailText(string(output), scheduledResultTail)
		}
		return "", errors.New(message)
	}
	return string(output), nil
}

// runPrompt 调用注入的执行器触发一次 agent 会话（扩展点）：执行器按
// "sessionID 空 = 新建会话（默认）/ 非空 = 投递既有会话"这条唯一判据落点，
// 并把实际落点会话号随结果回传。
