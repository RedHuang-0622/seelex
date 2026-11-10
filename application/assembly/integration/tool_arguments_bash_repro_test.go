package integration

// bash 入参「入参未记录」复现（WP-H1 缺陷 2，2026-11-10）。
//
// 现象：前端摘要行 toolInvocationSummary 只在 tool.input 为空时显示
// 「入参未记录」——bash 调用总是如此。链路：Seele OnToolStart/OnToolComplete
// 的 info.Arguments → bridge → projection.Start/Complete → AppendToolLocked
// → 快照/事件 wire → 前端 buildConversationItems（input = start 帧 arguments）。
//
// 本用例在生产钩子桥上驱动一轮带参 bash 工具调用，分段断言 Arguments 在
// start 帧、complete 帧、冷加载快照里都非空；任何一段为空即定位出断点层。

import (
	"context"
	"testing"

	"github.com/RedHuang-0622/Seele/session"

	assembly "github.com/RedHuang-0622/seelex/application/assembly"
	sessionruntime "github.com/RedHuang-0622/seelex/application/session/runtime"
	model "github.com/RedHuang-0622/seelex/contract/protocol"
)

const bashArgsRepro = `{"command":"echo repro"}`

func TestBashToolArgumentsSurviveStartCompleteAndColdLoad(t *testing.T) {
	defer withHistoryWindow(6)()

	const sessionID = "long-session"
	store := &coldNarrationStore{pagedSessionStore: newPagedSessionStore(sessionID, 20)}
	service := newLegacyTestService(t, &fakeEngine{}, withTestSessions(store))
	if err := service.components.sessionResume.Resume(sessionID); err != nil {
		t.Fatalf("resume session: %v", err)
	}
	service.components.tasks.SeedTranscriptSeqFor(sessionID, 20)

	bridge := assembly.NewToolHookBridge()
	bridge.Bind(service.Service)
	ctx := withSessionID(context.Background(), sessionID)

	bashToolOf := func(snapshot model.Snapshot) *model.ToolCall {
		for index := range snapshot.Conversation {
			tool := snapshot.Conversation[index].Tool
			if tool != nil && tool.Name == "bash" && tool.ID != "" {
				return tool
			}
		}
		return nil
	}

	// 1. start 帧：快照里 bash tool 行的 arguments 必须非空。
	bridge.Hooks().OnToolStart(ctx, session.ToolCallInfo{
		Turn: 1, Name: "bash", Arguments: bashArgsRepro,
	})
	startTool := bashToolOf(viewSnapshot(t, service.components.frontendSnapshot))
	if startTool == nil {
		t.Fatal("start 帧后快照无 bash tool 行")
	}
	if startTool.Arguments != bashArgsRepro {
		t.Fatalf("start 帧后 arguments = %q, want %q", startTool.Arguments, bashArgsRepro)
	}

	// 2. complete 帧：MutateTool/AppendToolResultLocked 不得丢 arguments。
	bridge.Hooks().OnToolComplete(ctx, session.ToolCallInfo{
		Turn: 1, Name: "bash", Arguments: bashArgsRepro, Result: "repro",
	})
	completedTool := bashToolOf(viewSnapshot(t, service.components.frontendSnapshot))
	if completedTool == nil {
		t.Fatal("complete 帧后快照无 bash tool 行")
	}
	if completedTool.Arguments != bashArgsRepro {
		t.Fatalf("complete 帧后 arguments = %q, want %q", completedTool.Arguments, bashArgsRepro)
	}

	// 3. 冷加载：落盘 → 新 Service 冷恢复，arguments 不得丢。
	if err := service.components.sessions.PersistCurrentSession(
		sessionruntime.Location{Meta: model.SessionInfo{ID: sessionID}}, sessionID,
	); err != nil {
		t.Fatalf("persist session: %v", err)
	}
	restored := newLegacyTestService(t, &fakeEngine{}, withTestSessions(store))
	if err := restored.components.sessionResume.Resume(sessionID); err != nil {
		t.Fatalf("cold resume: %v", err)
	}
	restoredTool := bashToolOf(viewSnapshot(t, restored.components.frontendSnapshot))
	if restoredTool == nil {
		t.Fatal("冷加载后快照无 bash tool 行")
	}
	if restoredTool.Arguments != bashArgsRepro {
		t.Fatalf("冷加载后 arguments = %q, want %q", restoredTool.Arguments, bashArgsRepro)
	}
}
