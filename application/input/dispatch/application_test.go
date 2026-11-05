package dispatch

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/contract"
	model "github.com/RedHuang-0622/seelex/contract/protocol"
)

type testCommand struct {
	called bool
	args   []string
}

func (command *testCommand) Name() string        { return "test" }
func (command *testCommand) Description() string { return "test command" }
func (command *testCommand) Execute(_ context.Context, args []string) (contract.CommandResult, error) {
	command.called, command.args = true, args
	return contract.CommandResult{}, nil
}

func TestDispatchActivatesSkillAndRoutesToolExecution(t *testing.T) {
	skillArgs := ""
	toolCalls := 0
	sessionIDs := []string{}
	application := New(Deps{
		Skill: func(name string) (model.SkillInfo, bool) {
			return model.SkillInfo{Name: name}, name == "review"
		},
		ActivateSkill: func(_ context.Context, _ model.SkillInfo, args []string) error {
			if strings.Join(args, " ") != "strict" {
				t.Fatalf("skill args = %v", args)
			}
			skillArgs = strings.Join(args, " ")
			return nil
		},
		Tool: ToolDeps{
			SessionIDFromContext: func(context.Context) string { return "session-a" },
			VisibleTools: func(context.Context) []model.Tool {
				return []model.Tool{{Name: "read_file"}}
			},
			Dispatch: func(_ context.Context, sessionID, name, args string) (string, error) {
				toolCalls++
				sessionIDs = append(sessionIDs, sessionID)
				if name != "read_file" || args != `{"path":"README.md"}` {
					t.Fatalf("tool dispatch = %q %q", name, args)
				}
				return "ok", nil
			},
			Persist: func(sessionID string) error {
				sessionIDs = append(sessionIDs, "persist:"+sessionID)
				return nil
			},
		},
	})

	if err := application.Dispatch(context.Background(), "/review strict"); err != nil {
		t.Fatal(err)
	}
	if skillArgs != "strict" {
		t.Fatalf("skill args = %q", skillArgs)
	}
	if err := application.Dispatch(context.Background(), `/read_file {"path":"README.md"}`); err != nil {
		t.Fatal(err)
	}
	if toolCalls != 1 {
		t.Fatalf("tool calls = %d", toolCalls)
	}
	if got := strings.Join(sessionIDs, ","); got != "session-a,persist:session-a" {
		t.Fatalf("tool lifecycle = %s", got)
	}
}

func TestDispatchRoutesCommandsAndRejectsUnknownNames(t *testing.T) {
	command := &testCommand{}
	var notices []string
	application := New(Deps{
		Command: func(name string) (contract.Command, bool) {
			return command, name == "test"
		},
		Notice: func(message string) { notices = append(notices, message) },
	})
	if err := application.Dispatch(context.Background(), "/test one two"); err != nil {
		t.Fatal(err)
	}
	if !command.called || strings.Join(command.args, ",") != "one,two" {
		t.Fatalf("command call = %v %v", command.called, command.args)
	}
	if err := application.Dispatch(context.Background(), "/missing"); err == nil || !strings.Contains(err.Error(), "missing") {
		t.Fatalf("unknown slash error = %v", err)
	}
	_ = notices
}

func TestDispatchSkillRejectsMissingSkillWithoutConversationFallback(t *testing.T) {
	var notices []string
	application := New(Deps{
		Skill: func(string) (model.SkillInfo, bool) { return model.SkillInfo{}, false },
		ActivateSkill: func(context.Context, model.SkillInfo, []string) error {
			t.Fatal("missing Skill must not activate")
			return nil
		},
		Notice: func(message string) { notices = append(notices, message) },
	})
	err := application.DispatchSkill(context.Background(), "missing", []string{"payload"}, "")
	if err == nil || !strings.Contains(err.Error(), "missing") {
		t.Fatalf("missing Skill error = %v", err)
	}
	if len(notices) != 1 || !strings.Contains(notices[0], "未知 Skill: missing") {
		t.Fatalf("missing Skill notice = %v", notices)
	}
}

func TestToolFailureStillPersistsProjectedError(t *testing.T) {
	var calls []string
	application := New(Deps{
		Tool: ToolDeps{
			SessionIDFromContext: func(context.Context) string { return "session-a" },
			VisibleTools: func(context.Context) []model.Tool {
				return []model.Tool{{Name: "write_file"}}
			},
			Dispatch: func(context.Context, string, string, string) (string, error) {
				calls = append(calls, "tool")
				return "", errors.New("permission denied")
			},
			Persist: func(string) error {
				calls = append(calls, "persist")
				return nil
			},
		},
	})
	err := application.Dispatch(context.Background(), `/write_file {"path":"a.txt"}`)
	if err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("tool error = %v", err)
	}
	if got := strings.Join(calls, ","); got != "tool,persist" {
		t.Fatalf("tool failure lifecycle = %s", got)
	}
}
