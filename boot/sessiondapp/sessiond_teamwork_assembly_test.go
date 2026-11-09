package sessiondapp

import (
	"context"
	"path/filepath"
	"testing"
)

func TestRunSessionAssemblyRegistersTeamworkToolsInSplitHost(t *testing.T) {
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
	for _, name := range []string{
		"team_plan", "team_work", "team_dispatch", "team_context",
		"team_accept", "team_milestone", "team_close", "jobs_manage",
	} {
		if !registered[name] {
			t.Errorf("split sessiond did not register %s", name)
		}
	}
}
