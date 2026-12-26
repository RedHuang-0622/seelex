package assembly

import (
	"context"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/kernel/state"
)

type testCommandRegistry struct {
	commands map[string]contract.Command
}

func newTestCommandRegistry() *testCommandRegistry {
	return &testCommandRegistry{commands: make(map[string]contract.Command)}
}

func (r *testCommandRegistry) Register(cmd contract.Command) error {
	r.commands[cmd.Name()] = cmd
	return nil
}

func (r *testCommandRegistry) Get(name string) (contract.Command, bool) {
	cmd, ok := r.commands[name]
	return cmd, ok
}

func (r *testCommandRegistry) All() []contract.Command {
	out := make([]contract.Command, 0, len(r.commands))
	for _, cmd := range r.commands {
		out = append(out, cmd)
	}
	return out
}

type noopSkillPort struct{ contract.SkillPort }

type noopRuntimePort struct{ contract.RuntimePort }

type noopEnginePort struct{ contract.ChatEngine }

func TestRegisterBuiltinCommandsWiresMemoryCommand(t *testing.T) {
	var calls [][]string
	registry := newTestCommandRegistry()
	svc := &Service{
		serviceState: &serviceState{
			Core: state.New(contract.Dependencies{
				Engine:  noopEnginePort{},
				Runtime: noopRuntimePort{},
				Skills:  noopSkillPort{},
			}),
			commands: registry,
			memoryCommand: func(_ context.Context, args []string) (string, error) {
				calls = append(calls, append([]string(nil), args...))
				return "mem:" + strings.Join(args, " "), nil
			},
		},
	}
	if err := svc.registerBuiltinCommands(); err != nil {
		t.Fatalf("registerBuiltinCommands: %v", err)
	}

	memCmd, ok := registry.Get("memory")
	if !ok {
		t.Fatal("missing /memory command")
	}

	cases := []struct {
		args     []string
		wantText string
	}{
		{[]string{"status"}, "mem:status"},
		{[]string{"now"}, "mem:consolidate"},
		{[]string{"consolidate"}, "mem:consolidate"},
		{[]string{"rollback", "cons-42"}, "mem:rollback cons-42"},
		{[]string{"pause"}, "mem:pause"},
		{[]string{"resume"}, "mem:resume"},
	}
	for _, tc := range cases {
		res, err := memCmd.Execute(context.Background(), tc.args)
		if err != nil {
			t.Fatalf("/memory %v error = %v", tc.args, err)
		}
		if res.Notice != tc.wantText {
			t.Fatalf("/memory %v notice = %q, want %q", tc.args, res.Notice, tc.wantText)
		}
		if strings.Contains(res.Notice, "记忆收敛功能未装配") {
			t.Fatalf("/memory %v unexpectedly returned unwired notice: %q", tc.args, res.Notice)
		}
	}
	if len(calls) != len(cases) {
		t.Fatalf("calls = %d, want %d", len(calls), len(cases))
	}

	// Legacy /dream should redirect to wired MemoryCommand with deprecation notice.
	dreamCmd, ok := registry.Get("dream")
	if !ok {
		t.Fatal("missing /dream command")
	}
	res, err := dreamCmd.Execute(context.Background(), []string{"status"})
	if err != nil {
		t.Fatalf("/dream status error = %v", err)
	}
	if !strings.Contains(res.Notice, "[已弃用]") || !strings.Contains(res.Notice, "mem:status") {
		t.Fatalf("/dream status notice = %q", res.Notice)
	}
}

func TestRegisterBuiltinCommandsMemoryFallsBackToLegacyDream(t *testing.T) {
	registry := newTestCommandRegistry()
	svc := &Service{
		serviceState: &serviceState{
			Core: state.New(contract.Dependencies{
				Engine:  noopEnginePort{},
				Runtime: noopRuntimePort{},
				Skills:  noopSkillPort{},
			}),
			commands: registry,
			dreamCommand: func(_ context.Context, args []string) (string, error) {
				return "fallback:" + strings.Join(args, " "), nil
			},
		},
	}
	if err := svc.registerBuiltinCommands(); err != nil {
		t.Fatalf("registerBuiltinCommands: %v", err)
	}
	memCmd, ok := registry.Get("memory")
	if !ok {
		t.Fatal("missing /memory command")
	}
	res, err := memCmd.Execute(context.Background(), []string{"status"})
	if err != nil {
		t.Fatalf("/memory status fallback error = %v", err)
	}
	if res.Notice != "fallback:status" {
		t.Fatalf("/memory status fallback notice = %q, want %q", res.Notice, "fallback:status")
	}
}
