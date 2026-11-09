package toolhooks

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/application/event"
	view_state "github.com/RedHuang-0622/seelex/application/session/viewstate"
	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/contract/protocol"
	task_context "github.com/RedHuang-0622/seelex/kernel/task"
)

func TestProjectionStartOwnsSessionFallbackAndPublicationOrder(t *testing.T) {
	var calls []string
	projection := NewProjection(ProjectionDeps{
		Lock:                   &sync.Mutex{},
		SessionIDFromContext:   func(context.Context) string { return "" },
		CurrentSessionIDLocked: func() string { return "session-a" },
		IsActiveLocked:         func(string) bool { return true },
		Flush:                  func(string) { calls = append(calls, "flush") },
		EnsureToolTranscript: func(string, string, string, string) ToolCallProjection {
			calls = append(calls, "transcript")
			return ToolCallProjection{CallID: "call-1", MessageID: "message-1-0"}
		},
		AttributeNarration: func(string, string, string, string, string) {
			calls = append(calls, "narration")
		},
		StreamedAssistantText: func(string) string { return "stream" },
		AppendToolLocked: func(sessionID, name, id, arguments, messageID string, active bool) model.Message {
			calls = append(calls, "append")
			return model.Message{ID: messageID, Role: "tool", Tool: &model.ToolCall{ID: id}}
		},
		BumpRevision:        func() uint64 { calls = append(calls, "bump"); return 3 },
		CurrentRequestID:    func() string { return "turn-a" },
		BackgroundRequestID: func(string) string { return "" },
		PublishEvent: func(kind event.EventKind, revision uint64, requestID, sessionID string, _ any) {
			calls = append(calls, string(kind)+":"+sessionID)
		},
		RefreshWorkTable: func() { calls = append(calls, "worktable") },
		PublishRuntime: func(sessionID, requestID string) {
			calls = append(calls, "runtime:"+sessionID)
		},
	})

	projection.Start(context.Background(), "read_file", "call-1", `{}`)

	want := "flush,transcript,narration,append,bump,tool.started:session-a,worktable,runtime:session-a"
	if got := strings.Join(calls, ","); got != want {
		t.Fatalf("calls = %s\nwant  = %s", got, want)
	}
}

func TestProjectionUsesCanonicalToolIdentityForStartAndCompletion(t *testing.T) {
	var start toolhooksMessage
	var mutatedID, resultID, resultMessageID string
	projection := NewProjection(ProjectionDeps{
		Lock:                   &sync.Mutex{},
		SessionIDFromContext:   func(context.Context) string { return "session-a" },
		CurrentSessionIDLocked: func() string { return "session-a" },
		IsActiveLocked:         func(string) bool { return true },
		Flush:                  func(string) {},
		EnsureToolTranscript: func(string, string, string, string) ToolCallProjection {
			return ToolCallProjection{CallID: "call-real", MessageID: "message-7-0"}
		},
		AttributeNarration:    func(string, string, string, string, string) {},
		StreamedAssistantText: func(string) string { return "" },
		AppendToolLocked: func(_ string, _ string, id, _ string, messageID string, _ bool) model.Message {
			start = toolhooksMessage{id: id, messageID: messageID}
			return model.Message{ID: messageID, Role: "tool", Tool: &model.ToolCall{ID: id}}
		},
		BumpRevision:        func() uint64 { return 1 },
		CurrentRequestID:    func() string { return "turn-a" },
		BackgroundRequestID: func(string) string { return "" },
		CollectProjection:   func(string) view_state.RuntimeStateProjection { return view_state.RuntimeStateProjection{} },
		RecordToolTranscript: func(string, string, string, string, string, error) ToolResultProjection {
			return ToolResultProjection{Content: "ok", CallID: "call-real", MessageID: "message-8"}
		},
		ObserveTool:      func(task_context.ToolObservation) {},
		ToolStatus:       func(string, error) (dto.ToolEventStatus, string) { return dto.ToolEventSuccess, "" },
		BoundToolResult:  func(string, string) (string, string, bool, int) { return "ok", "", false, 0 },
		MutateTool:       func(_ string, id string, _ *model.ToolCall) { mutatedID = id },
		MirrorActiveView: func() {},
		AppendToolResultLocked: func(_ string, _ string, id, messageID, _ string, _ string, _ dto.ToolEventStatus, _ time.Duration, _ string, _ bool, _ int) model.Message {
			resultID, resultMessageID = id, messageID
			return model.Message{ID: messageID, Role: "tool_result"}
		},
		AppendAssistantPlaceholder: func(string) *model.Message { return nil },
		ApplyProjection:            func(string, view_state.RuntimeStateProjection) {},
		PublishEvent:               func(event.EventKind, uint64, string, string, any) {},
		RecordOutcome:              func(string, string, dto.ToolEventStatus, error) {},
		RefreshWorkTable:           func() {},
		NotifyProjectBoard:         func(string, error, string) {},
		PublishRuntime:             func(string, string) {},
	})

	projection.Start(context.Background(), "bash", "hook-synthetic", `{"command":"pwd"}`)
	if start.id != "call-real" || start.messageID != "message-7-0" {
		t.Fatalf("start projection = %+v，want canonical call + transcript message id", start)
	}

	projection.Complete(context.Background(), "bash", "hook-synthetic", `{"command":"pwd"}`, "ok", nil, time.Millisecond, nil)
	if mutatedID != "call-real" || resultID != "call-real" || resultMessageID != "message-8" {
		t.Fatalf("completion ids = mutate:%q result:%q/%q，want call-real/message-8", mutatedID, resultID, resultMessageID)
	}
}

type toolhooksMessage struct {
	id        string
	messageID string
}

// TestProjectionCompleteStampsToolKindFromPort 钉住：完成帧的 ToolCall.Kind 来自
// 装配注入的判据端口（唯一判据在 backend/tool/registry.KindOf，投影不自写判据）；
// 未装配端口时 Kind 回退空串（wire 兼容：旧事件无 kind）。
func TestProjectionCompleteStampsToolKindFromPort(t *testing.T) {
	newProjection := func(kindOf func(string) string) (*ProjectionApplication, **model.ToolCall) {
		var mutated *model.ToolCall
		projection := NewProjection(ProjectionDeps{
			Lock:                 &sync.Mutex{},
			SessionIDFromContext: func(context.Context) string { return "session-a" },
			IsActiveLocked:       func(string) bool { return true },
			Flush:                func(string) {},
			CollectProjection:    func(string) view_state.RuntimeStateProjection { return view_state.RuntimeStateProjection{} },
			RecordToolTranscript: func(string, string, string, string, string, error) ToolResultProjection {
				return ToolResultProjection{MessageID: "message-2", CallID: "call-1"}
			},
			CurrentRequestID: func() string { return "turn-a" },
			ObserveTool:      func(task_context.ToolObservation) {},
			ToolStatus:       func(string, error) (dto.ToolEventStatus, string) { return dto.ToolEventSuccess, "" },
			BoundToolResult:  func(string, string) (string, string, bool, int) { return "ok", "", false, 0 },
			MutateTool:       func(_ string, _ string, tool *model.ToolCall) { mutated = tool },
			MirrorActiveView: func() {},
			AppendToolResultLocked: func(string, string, string, string, string, string, dto.ToolEventStatus, time.Duration, string, bool, int) model.Message {
				return model.Message{}
			},
			AppendAssistantPlaceholder: func(string) *model.Message { return nil },
			ApplyProjection:            func(string, view_state.RuntimeStateProjection) {},
			BumpRevision:               func() uint64 { return 1 },
			PublishEvent:               func(event.EventKind, uint64, string, string, any) {},
			RecordOutcome:              func(string, string, dto.ToolEventStatus, error) {},
			RefreshWorkTable:           func() {},
			NotifyProjectBoard:         func(string, error, string) {},
			PublishRuntime:             func(string, string) {},
			ToolKindOf:                 kindOf,
		})
		return projection, &mutated
	}

	stub := func(name string) string {
		if name == "bash" {
			return "bash"
		}
		return "web"
	}
	projection, mutated := newProjection(stub)
	projection.Complete(context.Background(), "bash", "call-1", "{}", "ok", nil, time.Millisecond, nil)
	if mutated == nil || *mutated == nil {
		t.Fatal("Complete 必须经 MutateTool 更新完成帧")
	}
	if (*mutated).Kind != "bash" {
		t.Fatalf("完成帧的 Kind 必须取自注入的判据端口，得到 %q", (*mutated).Kind)
	}

	projection2, mutated2 := newProjection(nil)
	projection2.Complete(context.Background(), "bash", "call-2", "{}", "ok", nil, time.Millisecond, nil)
	if mutated2 == nil || *mutated2 == nil {
		t.Fatal("Complete 必须经 MutateTool 更新完成帧")
	}
	if (*mutated2).Kind != "" {
		t.Fatalf("未装配判据端口时 Kind 应回退空串，得到 %q", (*mutated2).Kind)
	}
}
