package hubclient

// input_index_test.go —— 驱动侧 session.input_index（v32）的客户判据。
//
// 现场是一台内存双工的"板子"，只应答 hello / session.input_index。判据证明：
//  1. 请求参数逐字是 {session_id}（板子收到什么，驱动就该发什么）；
//  2. 回执按 protocol.SessionInputIndex 解回，loaded/window/reply_summary 不丢；
//  3. 空 session_id 本地就拒，不发给板子（发出去只会换来 BAD_FRAME）。

import (
	"context"
	"encoding/json"
	"net"
	"testing"
	"time"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

type inputIndexHub struct {
	reader *contracthub.FrameReader
	writer *contracthub.FrameWriter
	params chan contracthub.SessionInputIndexParams
	index  protocol.SessionInputIndex
}

func newInputIndexRig(t *testing.T) (*Client, *inputIndexHub) {
	t.Helper()
	hubConn, clientConn := net.Pipe()
	hub := &inputIndexHub{
		reader: contracthub.NewFrameReader(hubConn),
		writer: contracthub.NewFrameWriter(hubConn),
		params: make(chan contracthub.SessionInputIndexParams, 4),
		index: protocol.SessionInputIndex{
			SessionID:  "sess-index",
			Total:      738,
			InputCount: 2,
			Window: protocol.SessionInputWindow{
				Offset: 538, Count: 200, Total: 738, HasMore: true, WindowSize: 200,
			},
			Items: []protocol.SessionInputIndexRow{
				{Round: 1, MessageID: "m-1", Seq: 3, Summary: "first", Chars: 5, ReplySummary: "r1", ReplyChars: 2},
				{Round: 2, MessageID: "m-2", Seq: 300, Summary: "second", Chars: 6, Loaded: true},
			},
		},
	}
	go func() {
		for {
			frame, err := hub.reader.ReadFrame()
			if err != nil {
				return
			}
			switch frame.Method {
			case contracthub.MethodHello:
				hub.reply(t, frame.ID, map[string]any{
					"hub":           contracthub.HubUPID{},
					"proto_version": contracthub.ProtoVersion,
					"server_time":   time.Now().UTC().Format(time.RFC3339),
				})
			case contracthub.MethodSessionInputIndex:
				var params contracthub.SessionInputIndexParams
				if err := frame.DecodeParams(&params); err != nil {
					t.Errorf("板子解析 session.input_index 参数: %v", err)
					return
				}
				hub.params <- params
				hub.reply(t, frame.ID, hub.index)
			default:
				t.Errorf("板子收到未备好的方法 %q", frame.Method)
				return
			}
		}
	}()
	client, err := Dial(Options{
		Link:        Link{Read: clientConn, Write: clientConn, Close: func() error { return clientConn.Close() }},
		InstallID:   "input-index-test-install",
		DriverID:    "seelex-input-index-test",
		Kind:        "gui",
		CallTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client, hub
}

func (hub *inputIndexHub) reply(t *testing.T, frameID string, result any) {
	t.Helper()
	payload, err := json.Marshal(result)
	if err != nil {
		t.Errorf("编回执: %v", err)
		return
	}
	_ = hub.writer.WriteFrame(contracthub.Frame{ID: frameID, Result: payload})
}

func TestSessionInputIndexRoundTrip(t *testing.T) {
	client, hub := newInputIndexRig(t)
	index, err := client.SessionInputIndex(context.Background(), "sess-index")
	if err != nil {
		t.Fatalf("SessionInputIndex: %v", err)
	}
	select {
	case params := <-hub.params:
		if params.SessionID != "sess-index" {
			t.Fatalf("板子收到的 session_id = %q", params.SessionID)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("板子没收到 session.input_index")
	}
	if index.SessionID != "sess-index" || index.Total != 738 || index.InputCount != 2 {
		t.Fatalf("index 头字段 = %+v", index)
	}
	if index.Window != hub.index.Window {
		t.Fatalf("window = %+v，期望 %+v", index.Window, hub.index.Window)
	}
	if len(index.Items) != 2 || index.Items[0] != hub.index.Items[0] || index.Items[1] != hub.index.Items[1] {
		t.Fatalf("items = %+v，期望 %+v", index.Items, hub.index.Items)
	}
}

func TestSessionInputIndexRejectsEmptySessionIDLocally(t *testing.T) {
	client, hub := newInputIndexRig(t)
	if _, err := client.SessionInputIndex(context.Background(), "  "); err == nil {
		t.Fatal("空 session_id 必须显式失败")
	}
	select {
	case params := <-hub.params:
		t.Fatalf("空 session_id 不该上线，板子却收到 %+v", params)
	default:
	}
}
