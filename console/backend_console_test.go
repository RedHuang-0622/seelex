package console

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/application"
	"github.com/RedHuang-0622/seelex/application/event"
	toolreg "github.com/RedHuang-0622/seelex/backend/tool/registry"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

type backendConsoleFake struct {
	hub       *application.EventHub
	submitted string
	waited    bool
}

type backendWorkspaceFake struct {
	snapshot application.Snapshot
	created  struct{ name, root string }
	boundID  string
}

func (fake *backendWorkspaceFake) Snapshot() (application.Snapshot, error) {
	return fake.snapshot, nil
}
func (fake *backendWorkspaceFake) CreateWorkspace(name, rootPath, _ string) error {
	fake.created.name, fake.created.root = name, rootPath
	return nil
}
func (fake *backendWorkspaceFake) BindWorkspace(workspaceID string) error {
	fake.boundID = workspaceID
	return nil
}

func newBackendConsoleFake() *backendConsoleFake {
	return &backendConsoleFake{hub: event.NewEventHub()}
}

func (fake *backendConsoleFake) Submit(_ context.Context, text string) error {
	fake.submitted = text
	return nil
}

func (fake *backendConsoleFake) WaitForIdle(context.Context) error {
	fake.waited = true
	return nil
}

func (fake *backendConsoleFake) Subscribe(buffer int) application.Subscription {
	return fake.hub.Subscribe(buffer)
}

func TestBackendEventLoggerLogsToolStagesWithoutPayloadContent(t *testing.T) {
	t.Parallel()
	var output bytes.Buffer
	now := time.Unix(0, 0)
	logger := NewEventLogger(&output, func() time.Time { return now })
	logger.LogSubmit("do not print this input")

	started, err := json.Marshal(application.Message{ID: "tool-1", Role: "tool", Tool: &application.ToolCall{ID: "bash-1", Name: "bash", Status: dto.ToolEventRunning, Arguments: `{"command":"secret-command"}`}})
	if err != nil {
		t.Fatal(err)
	}
	logger.LogEvent(application.Event{Kind: application.EventMessageAdded, RequestID: "request-1"})
	now = now.Add(12 * time.Millisecond)
	logger.LogEvent(application.Event{Kind: application.EventToolStarted, RequestID: "request-1", Payload: started})
	completed, err := json.Marshal(application.Message{ID: "tool-1", Role: "tool_result", Tool: &application.ToolCall{ID: "bash-1", Name: "bash", Status: dto.ToolEventSuccess, Result: "secret-result", Duration: 7 * time.Millisecond}})
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(7 * time.Millisecond)
	logger.LogEvent(application.Event{Kind: application.EventToolCompleted, RequestID: "request-1", Payload: completed})

	got := output.String()
	if !strings.Contains(got, "stage=tool.started tool=bash") || !strings.Contains(got, "stage=tool.completed tool=bash status=success tool_duration=7ms result_bytes=13") {
		t.Fatalf("tool stage log = %q", got)
	}
	if strings.Contains(got, "secret-command") || strings.Contains(got, "secret-result") || strings.Contains(got, "do not print this input") {
		t.Fatalf("diagnostic log exposed payload content: %q", got)
	}
}

func TestBackendEventLoggerLogsTeamChangedStage(t *testing.T) {
	t.Parallel()
	var output bytes.Buffer
	now := time.Unix(0, 0)
	logger := NewEventLogger(&output, func() time.Time { return now })

	// 团队事实变更（装配/顺序/入职）在一次性探针里必须是可见的一行：`@` 召唤成功
	// 现在只由 team.changed 表示（不再借 snapshot.changed）。
	logger.LogEvent(application.Event{Kind: application.EventTeamChanged})
	if got := output.String(); !strings.Contains(got, "stage=team.changed") {
		t.Fatalf("team.changed stage log = %q", got)
	}
}

func TestBackendConsolePromptSubmitsAndWaitsForIdle(t *testing.T) {
	t.Parallel()
	fake := newBackendConsoleFake()
	var output bytes.Buffer
	if err := Run(context.Background(), Dependencies{Submission: fake, Turn: fake, Events: fake}, "inspect", time.Second, strings.NewReader(""), &output); err != nil {
		t.Fatal(err)
	}
	if fake.submitted != "inspect" || !fake.waited {
		t.Fatalf("backend prompt calls = submitted:%q waited:%v", fake.submitted, fake.waited)
	}
	if !strings.Contains(output.String(), "stage=submit input_chars=7") || !strings.Contains(output.String(), "stage=chat.idle") {
		t.Fatalf("backend prompt log = %q", output.String())
	}
}

func TestOpenBackendOutputUsesStdoutWithoutLogPath(t *testing.T) {
	t.Parallel()
	output, closeOutput, err := OpenOutput("")
	if err != nil {
		t.Fatal(err)
	}
	if output != os.Stdout {
		t.Fatalf("default diagnostic output = %T, want os.Stdout", output)
	}
	if err := closeOutput(); err != nil {
		t.Fatal(err)
	}
}

func TestBackendEventLoggerLogsBashStagesWithoutCommandContent(t *testing.T) {
	t.Parallel()
	var output bytes.Buffer
	now := time.Unix(0, 0)
	logger := NewEventLogger(&output, func() time.Time { return now })
	logger.LogBashEvent(toolreg.BashDiagnosticEvent{Stage: "bash.process.started", Shell: "bash.exe"})
	now = now.Add(15 * time.Millisecond)
	logger.LogBashEvent(toolreg.BashDiagnosticEvent{Stage: "bash.process.exited", Shell: "bash.exe", ExitCode: 1})

	got := output.String()
	if !strings.Contains(got, "stage=bash.process.started shell=bash.exe") || !strings.Contains(got, "stage=bash.process.exited shell=bash.exe exit_code=1") {
		t.Fatalf("bash diagnostic log = %q", got)
	}
	if strings.Contains(got, "secret-command") {
		t.Fatalf("bash diagnostic log exposed command content: %q", got)
	}
}

func TestBackendEventLoggerLogsToolHookStagesWithoutPayloadContent(t *testing.T) {
	t.Parallel()
	var output bytes.Buffer
	logger := NewEventLogger(&output, func() time.Time { return time.Unix(0, 0) })
	logger.LogToolHookEvent(application.ToolHookDiagnosticEvent{Stage: "toolhook.complete.project.done", Name: "bash"})
	if got := output.String(); !strings.Contains(got, "stage=toolhook.complete.project.done tool=bash") || strings.Contains(got, "secret-command") {
		t.Fatalf("tool hook diagnostic log = %q", got)
	}
}

func TestBindBackendProjectUsesExistingWorkspaceOrCreatesOne(t *testing.T) {
	t.Parallel()
	root := t.TempDir()

	// 读面（ViewSnapshot）与写面（WorkspaceBinder）是两个独立窄端口，
	// 这里由同一个替身结构满足；生产装配（wiring/bootstrap）传的是两个不同 owner。
	existing := &backendWorkspaceFake{snapshot: application.Snapshot{Workspaces: []application.WorkspaceInfo{{ID: "workspace-1", RootPath: root}}}}
	if err := BindProject(existing, existing, root); err != nil {
		t.Fatal(err)
	}
	if existing.boundID != "workspace-1" || existing.created.root != "" {
		t.Fatalf("existing project binding = %+v", existing)
	}

	created := &backendWorkspaceFake{}
	if err := BindProject(created, created, root); err != nil {
		t.Fatal(err)
	}
	if created.created.root == "" || created.created.name == "" || created.boundID != "" {
		t.Fatalf("created project binding = %+v", created)
	}
}
