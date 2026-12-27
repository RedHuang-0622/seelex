package test

// gui_contract_wire_test.go —— GUI 跨进程 wire 类型的 JSON golden（M0）。
//
// 钉住 GUI 消费面的字节级 JSON：Snapshot / SessionInfo / SessionMeta /
// ToolResultPage 来自 contract/protocol（权威归属），Event / ReplayResult /
// 事件 kind 常量来自 kernel/event。M4 按 docs/2026-11-10-gui-slimming/plan.md
// 把事件 wire 类型以同身份别名迁入 contract/protocol 时，golden 文件一个字节
// 都不许改：同一输入迁移前后必须序列化出完全一致的 JSON（类型别名不改 JSON）。
//
// 输入刻意覆盖：非 omitempty 键的零值形状（null / 空对象）、omitempty 键的
// 非零形状、map 键排序、time.Time 的 RFC3339 格式、json.RawMessage 原样嵌入。
//
// 再生 golden（仅在有意更新 wire 形状、并已同步评审前端消费面时使用）：
//	GUI_CONTRACT_WIRE_GOLDEN_UPDATE=1 go test ./test -run TestGUIContractWireGolden

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/kernel/event"
)

const wireGoldenUpdateEnv = "GUI_CONTRACT_WIRE_GOLDEN_UPDATE"

func TestGUIContractWireGolden(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		value any
	}{
		{"snapshot", goldenWireSnapshot()},
		{"session_info", goldenWireSessionInfo()},
		{"tool_result_page", goldenWireToolResultPage()},
		{"event", goldenWireEvent()},
		{"replay_result", goldenWireReplayResult()},
	}
	for _, one := range cases {
		one := one
		t.Run(one.name, func(t *testing.T) {
			t.Parallel()
			assertGoldenJSON(t, one.name, one.value)
		})
	}
}

func goldenWireSnapshot() protocol.Snapshot {
	updatedAt := goldenWireTime()
	return protocol.Snapshot{
		ProtocolVersion:      protocol.ProtocolVersion,
		Revision:             42,
		ConversationRevision: 7,
		// Session / Runtime 刻意保持零值：零值结构体依旧序列化全部非
		// omitempty 键，恰好把嵌套对象的键名形状一并钉进 golden。
		Session:      protocol.SessionState{},
		Sessions:     []protocol.SessionInfo{goldenWireSessionInfo()},
		Conversation: nil,
		Chat: protocol.ChatState{
			Running:     true,
			RequestID:   "req-golden",
			StartedAt:   updatedAt,
			QueuedCount: 1,
		},
		Task: &protocol.TaskState{
			RequestID: "req-golden",
			Status:    protocol.TurnStatus(2),
			Summary:   "golden task",
			UpdatedAt: updatedAt,
		},
		Runtime: protocol.RuntimeState{},
		Capabilities: protocol.Capabilities{
			SessionResume:       true,
			SessionResumeReason: "resident",
			SessionSnapshot:     true,
		},
		HistoryOffset:      10,
		TotalMessages:      120,
		HasMoreHistory:     true,
		ConversationWindow: 80,
		SessionWorkspaces:  map[string]string{"sess-golden": "ws-golden"},
	}
}

func goldenWireSessionInfo() protocol.SessionInfo {
	return protocol.SessionInfo{
		ID:            "sess-golden",
		Name:          "golden session",
		UpdatedAt:     goldenWireTime(),
		TokenCount:    2048,
		Status:        protocol.SessionStatus(1),
		ApprovalCount: 2,
		Resident:      true,
		Meta: protocol.SessionMeta{
			Pinned:    true,
			Alias:     "golden",
			SortOrder: 3,
		},
	}
}

func goldenWireToolResultPage() protocol.ToolResultPage {
	return protocol.ToolResultPage{
		ResultRef:  "result-golden",
		Tool:       "bash",
		Digest:     "sha256:golden",
		Offset:     0,
		NextOffset: 4096,
		TotalBytes: 8192,
		HasMore:    true,
		Content:    "golden output",
	}
}

func goldenWireEvent() event.Event {
	return event.Event{
		ProtocolVersion: protocol.ProtocolVersion,
		Seq:             7,
		DeliverySeq:     3,
		Revision:        42,
		RequestID:       "req-golden",
		SessionID:       "sess-golden",
		Kind:            event.EventMessageDelta,
		Payload:         json.RawMessage(`{"message_id":"m-golden","delta":"hi"}`),
	}
}

func goldenWireReplayResult() event.ReplayResult {
	return event.ReplayResult{
		Events:  []event.Event{goldenWireEvent()},
		Covered: true,
	}
}

func goldenWireTime() time.Time {
	return time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
}

// assertGoldenJSON 对比字节级 golden；golden 缺失即红，不静默生成。
func assertGoldenJSON(t *testing.T, name string, value any) {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("序列化 %s: %v", name, err)
	}
	got := append(raw, '\n')
	path := filepath.Join("testdata", "gui_contract_wire", name+".json")
	if os.Getenv(wireGoldenUpdateEnv) == "1" {
		if mkErr := os.MkdirAll(filepath.Dir(path), 0o755); mkErr != nil {
			t.Fatalf("创建 golden 目录: %v", mkErr)
		}
		if writeErr := os.WriteFile(path, got, 0o644); writeErr != nil {
			t.Fatalf("写入 golden %s: %v", path, writeErr)
		}
		t.Logf("已更新 golden：%s", path)
		return
	}
	want, readErr := os.ReadFile(path)
	if readErr != nil {
		t.Fatalf("读 golden %s: %v（再生：GUI_CONTRACT_WIRE_GOLDEN_UPDATE=1 go test ./test -run TestGUIContractWireGolden）",
			path, readErr)
	}
	want = bytes.ReplaceAll(want, []byte("\r\n"), []byte("\n"))
	if string(want) != string(got) {
		t.Fatalf("%s 的 wire JSON 与 golden 不一致（M4 迁移必须字节级保形，golden 不许随手再生）：\n--- golden ---\n%s--- 实际 ---\n%s",
			path, want, got)
	}
}
