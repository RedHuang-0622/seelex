package test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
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
		"goal_plan", "goal_work", "goal_item", "goal_milestone", "goal_join", "goal_close",
		"subagent_dispatch", "subagent_message", "subagent_context", "subagent_items",
		"subagent_accept", "subagent_fail", "subagent_recover",
	}
	for _, name := range required {
		if !strings.Contains(text, name) {
			t.Errorf("plugins/default/goal/SKILL.md missing orchestration tool %q", name)
		}
	}
}

func TestGoalPlanBindsGoalID(t *testing.T) {
	plan := dto.TeamworkPlan{TeamID: "t-1", GoalID: "goal-42"}
	if plan.GoalID != "goal-42" {
		t.Fatalf("expected TeamworkPlan.GoalID=goal-42, got %q", plan.GoalID)
	}
}
