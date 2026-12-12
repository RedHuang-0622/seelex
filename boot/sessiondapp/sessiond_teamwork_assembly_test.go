package sessiondapp

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/internal/pluginstest"
)

// TestRunSessionAssemblyOmitsInProcessExecutionFace 是 B9 切换后 `session` 装配面的事实：
// 不再注册进程内派发执行面（`subagents_*` / 旧 `subagent_*`）与 teamwork 计划面
// （`goal_plan` / `goal_work` / `goal_item` / `goal_join` / `goal_close`、`team_*`）。
// 派活走作业契约（session_spawn / job_* / goal_milestone，见
// TestSessionRoleExposesOnlyJobContractTools）。
func TestRunSessionAssemblyOmitsInProcessExecutionFace(t *testing.T) {
	pluginstest.SkipIfMissing(t)
	t.Setenv("SEELEX_PLUGINS", filepath.Join("..", "..", "plugins"))
	dataRoot := t.TempDir()
	storePath := filepath.Join(dataRoot, "sessions")
	assembly, err := RunSessionAssembly(storePath, "s-teamwork-host", "")
	if err != nil {
		t.Fatalf("RunSessionAssembly: %v", err)
	}
	defer assembly.Close()

	registered := make(map[string]bool)
	for _, tool := range assembly.Runtime.AllTools() {
		registered[tool.Name] = true
	}
	for _, name := range []string{
		"subagents_dispatch", "subagents_list", "subagents_output", "subagents_send",
		"subagents_settle", "subagents_kill", "subagents_close",
		"subagent_dispatch", "subagent_message", "subagent_context", "subagent_items",
		"subagent_accept", "subagent_fail", "subagent_recover",
		"goal_plan", "goal_work", "goal_item", "goal_join", "goal_close",
		"team_plan", "team_work", "team_item", "team_join", "team_close", "team_dispatch",
	} {
		if registered[name] {
			t.Errorf("session 装配面仍注册旧执行面工具 %s（B9：改走作业契约）", name)
		}
	}
	for name := range registered {
		if strings.HasPrefix(name, "subagent_") || strings.HasPrefix(name, "subagents_") ||
			strings.HasPrefix(name, "team_") {
			t.Errorf("session 装配面仍注册旧执行面工具 %s（前缀判据）", name)
		}
	}
	// 基础工具面没有被停装误伤。
	for _, name := range []string{"read_file", "write_file", "bash"} {
		if !registered[name] {
			t.Errorf("session 装配面缺少基础工具 %s（停装不该波及内建工具面）", name)
		}
	}
}
