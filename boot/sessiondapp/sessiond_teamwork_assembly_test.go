package sessiondapp

import (
	"context"
	"github.com/RedHuang-0622/seelex/internal/pluginstest"
	"path/filepath"
	"testing"
)

func TestRunSessionAssemblyRegistersTeamworkToolsInSplitHost(t *testing.T) {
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
	for _, tool := range assembly.Runtime.VisibleTools(context.Background()) {
		registered[tool.Name] = true
	}
	// M3 可见性门禁：其余 goal_* 计划面在 goal active 时才可见（此处未开 goal）。
	// 子代理执行面与 jobs_manage 不随 goal 门禁隐藏。
	for _, name := range []string{
		"subagent_dispatch", "subagent_message", "subagent_context", "subagent_items",
		"subagent_accept", "subagent_fail", "subagent_recover",
		"subagent_manage",
	} {
		if !registered[name] {
			t.Errorf("split sessiond did not register %s", name)
		}
	}
	for _, name := range []string{"goal_plan", "goal_work", "goal_milestone", "goal_close"} {
		if registered[name] {
			t.Errorf("%s 在未开 Goal 时不应可见（M3 可见性门禁）", name)
		}
	}
}
