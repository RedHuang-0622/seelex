package promptassets

import (
	"strings"
	"testing"
)

func TestSystemAssetsContainEvidenceAndAuthorityRules(t *testing.T) {
	instructions := SystemInstructions()
	if lines := strings.Count(instructions, "\n") + 1; lines > 100 {
		t.Fatalf("system instructions too long: %d lines (want <= 100)", lines)
	}
	for _, forbidden := range []string{"plan_load", "plan_run", "plan_clear", "plan_status", "task_check_node"} {
		if strings.Contains(instructions, forbidden) {
			t.Fatalf("system instructions must not mention retired tool %q", forbidden)
		}
	}
	for _, required := range []string{"Evidence Before Conclusions", "Hypothesis", "visual-answer", "Task Terminal Protocol", "task_complete", "task_needs_user_decision", "task_failed", "Long-Running Commands", "bash_bg", "Available Skills", "skill_activate", "unactivated skill"} {
		if !strings.Contains(instructions, required) {
			t.Fatalf("system instructions missing %q", required)
		}
	}
}

func TestPromptCompletionHarness(t *testing.T) {
	if err := ValidatePlanActHarness(); err != nil {
		t.Fatal(err)
	}
}

func TestDreamExtractAssetValidationAndRender(t *testing.T) {
	if err := Validate(); err != nil {
		t.Fatalf("Validate() failed: %v", err)
	}
	rendered := DreamExtract(DreamExtractData{
		Scope:        "project",
		SessionCount: 3,
		Today:        "2026-11-24",
	})
	for _, want := range []string{
		"scope=project",
		"3 finished sessions",
		"2026-11-24",
		"observed",
		"inferred",
		"evidence",
	} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("DreamExtract missing %q in:\n%s", want, rendered)
		}
	}
}
