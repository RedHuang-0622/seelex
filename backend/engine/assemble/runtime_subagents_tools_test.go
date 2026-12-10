package assemble

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/backend/tool/fork"
)

func TestTranslateSubagentsDispatchMapsVerbShapeToFork(t *testing.T) {
	input := subagentsDispatchInput{
		MaxConcurrency: 2,
		TimeoutSec:     1200,
		Subagents: []subagentsDispatchItem{
			{Name: "verify-commit", Role: "general-purpose", Prompt: "核实提交", Worktree: true, MaxLoops: 40},
			{Name: "audit", Prompt: "只读审计", Context: json.RawMessage(`{"notes":"不要改文件"}`)},
		},
	}
	encoded, err := translateSubagentsDispatch(input)
	if err != nil {
		t.Fatalf("translateSubagentsDispatch: %v", err)
	}
	var got fork.Input
	if err := json.Unmarshal([]byte(encoded), &got); err != nil {
		t.Fatalf("unmarshal fork input: %v", err)
	}
	if got.MaxConcurrency != 2 || got.TimeoutSec != 1200 {
		t.Fatalf("batch fields = %+v", got)
	}
	if len(got.Subagents) != 2 {
		t.Fatalf("subagents = %d", len(got.Subagents))
	}
	first := got.Subagents[0]
	if first.ID != "verify-commit" || first.Profile != "general-purpose" || first.Goal != "核实提交" {
		t.Fatalf("first spec = %+v", first)
	}
	if !first.Worktree || first.MaxLoops != 40 {
		t.Fatalf("first spec execution params = %+v", first)
	}
	second := got.Subagents[1]
	if second.ID != "audit" || !strings.Contains(second.Goal, "不要改文件") {
		t.Fatalf("context not folded into goal: %+v", second)
	}
}

func TestSubagentsDispatchRejectsDuplicateNames(t *testing.T) {
	r := &Runtime{}
	args := `{"subagents":[{"name":"dup","prompt":"a"},{"name":"dup","prompt":"b"}]}`
	_, err := r.subagentsDispatchHandler(context.Background(), args)
	if err == nil || !strings.Contains(err.Error(), "E_DUP_NAME") {
		t.Fatalf("want E_DUP_NAME, got %v", err)
	}
}

func TestSubagentsDispatchRejectsEmptyBatch(t *testing.T) {
	r := &Runtime{}
	_, err := r.subagentsDispatchHandler(context.Background(), `{"subagents":[]}`)
	if err == nil || !strings.Contains(err.Error(), "E_EMPTY_BATCH") {
		t.Fatalf("want E_EMPTY_BATCH, got %v", err)
	}
}

func TestDerivedSubagentNameStableAndDistinct(t *testing.T) {
	a := derivedSubagentName("same prompt")
	b := derivedSubagentName("same prompt")
	c := derivedSubagentName("other prompt")
	if a == "" || a != b || a == c {
		t.Fatalf("derived names not stable/distinct: %q %q %q", a, b, c)
	}
	if derivedSubagentName("  ") != "" {
		t.Fatal("blank prompt must yield empty name")
	}
}
