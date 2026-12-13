package test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/internal/pluginstest"
)

func repoRootFromTest(t *testing.T) string {
	t.Helper()
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot resolve caller path")
	}
	return filepath.Dir(filepath.Dir(thisFile))
}

func TestTeamSkillDeleted(t *testing.T) {
	pluginstest.SkipIfMissing(t)
	p := filepath.Join(repoRootFromTest(t), "plugins", "default", "teamwork", "SKILL.md")
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatalf("expected plugins/default/teamwork/SKILL.md to be deleted, stat err=%v", err)
	}
}

func TestGoalSkillOwnsOrchestrationTools(t *testing.T) {
	pluginstest.SkipIfMissing(t)
	p := filepath.Join(repoRootFromTest(t), "plugins", "default", "goal", "SKILL.md")
	raw, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("read goal SKILL.md: %v", err)
	}
	text := string(raw)
	required := []string{
		"goal_begin", "goal_milestone",
		"session_spawn", "job_send", "job_output", "job_close",
	}
	for _, name := range required {
		if !strings.Contains(text, name) {
			t.Errorf("plugins/default/goal/SKILL.md missing orchestration tool %q", name)
		}
	}
}
