package sessiondapp

// sessiond_role_tool_face_test.go —— B9 切换的装配判据（plan §4.10）。
//
// `session` 角色装配后，工具面里与派发相关的只剩**作业契约**：
// `session_spawn` / `job_send` / `job_list` / `job_output` / `job_kill` / `job_close`
// 与 `goal_milestone`；旧执行面（`subagents_*`、旧 `subagent_*`）与 teamwork 计划面
// （`goal_plan` / `goal_work` / `goal_item` / `goal_join` / `goal_close`、`team_*`）一个都不留。
//
// 判据打在真实装配上（RunRoleAssembly 与 Serve 走同一个 runSessionAssemblyWithScope），
// 并在注册表面而不是可见性上断言：goal_* 计划面本来就会被 GoalActive 门禁隐藏，
// "没注册"与"注册了但不可见"是两件事。

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	toolreg "github.com/RedHuang-0622/seelex/backend/tool/registry"
	"github.com/RedHuang-0622/seelex/boot/shared"
)

// jobContractChildSessions 是 session 角色的子会话端口替身（本用例只验注册面，
// 不调用任何端口方法）。
type jobContractChildSessions struct{}

func (jobContractChildSessions) Spawn(context.Context, toolreg.SpawnRequest) (toolreg.ChildSession, error) {
	return toolreg.ChildSession{}, nil
}

func (jobContractChildSessions) Send(context.Context, string, string) error { return nil }

func (jobContractChildSessions) List(context.Context) ([]toolreg.ChildSession, error) {
	return nil, nil
}

func (jobContractChildSessions) Output(context.Context, string, time.Duration) (toolreg.ChildSessionOutput, error) {
	return toolreg.ChildSessionOutput{}, nil
}

func (jobContractChildSessions) Stop(context.Context, string) error  { return nil }
func (jobContractChildSessions) Close(context.Context, string) error { return nil }

// jobContractMilestones 是里程碑端口替身：非 nil 才会注册 goal_milestone。
type jobContractMilestones struct{}

func (jobContractMilestones) List(context.Context) ([]toolreg.Milestone, error) {
	return nil, nil
}

func (jobContractMilestones) Ready(context.Context, string) (toolreg.Milestone, bool, error) {
	return toolreg.Milestone{}, false, nil
}

func (jobContractMilestones) Upsert(_ context.Context, milestone toolreg.Milestone) (toolreg.Milestone, error) {
	return milestone, nil
}

func TestSessionRoleExposesOnlyJobContractTools(t *testing.T) {
	seedMinimalPluginRoot(t)
	dataRoot := t.TempDir()
	storePath := filepath.Join(dataRoot, "sessions")
	if err := os.MkdirAll(storePath, 0o755); err != nil {
		t.Fatal(err)
	}
	assembly, err := RunRoleAssembly(storePath, "s-session-role", shared.SessiondRoleSession,
		DotChildSessionPorts{
			Children:   jobContractChildSessions{},
			Milestones: jobContractMilestones{},
		})
	if err != nil {
		t.Fatalf("session 角色真实装配失败: %v", err)
	}
	defer assembly.Close()

	registered := make(map[string]bool)
	for _, tool := range assembly.Runtime.AllTools() {
		registered[tool.Name] = true
	}

	// 作业契约工具面必须在：派发、追问、观测、终止、销项与里程碑。
	for _, name := range []string{
		"session_spawn", "job_send", "job_list", "job_output", "job_kill", "job_close",
		"goal_milestone",
	} {
		if !registered[name] {
			t.Errorf("session 角色装配后缺作业契约工具 %q", name)
		}
	}

	// 旧执行面与 teamwork 计划面必须一个都不在（B9 切换；B10 才删实现）。
	forbidden := []string{
		"subagents_dispatch", "subagents_list", "subagents_output", "subagents_send",
		"subagents_settle", "subagents_kill", "subagents_close",
		"subagent_dispatch", "subagent_message", "subagent_context", "subagent_items",
		"subagent_accept", "subagent_fail", "subagent_recover",
		"goal_plan", "goal_work", "goal_item", "goal_join", "goal_close",
		"team_plan", "team_work", "team_item", "team_join", "team_close", "team_dispatch",
	}
	for _, name := range forbidden {
		if registered[name] {
			t.Errorf("session 角色仍注册旧执行面工具 %q（B9：只剩作业契约）", name)
		}
	}
	// 前缀兜底：旧的 subagent_* / subagents_* 别名不得以任何变体残留。
	for name := range registered {
		if strings.HasPrefix(name, "subagent_") || strings.HasPrefix(name, "subagents_") ||
			strings.HasPrefix(name, "team_") {
			t.Errorf("session 角色仍注册旧执行面工具 %q（前缀判据）", name)
		}
	}
}
