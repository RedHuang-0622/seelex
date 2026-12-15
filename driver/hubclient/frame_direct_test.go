package hubclient

// frame_direct_test.go —— 驱动侧直接编码路径（P0-2）的端到端判据：
// 命令帧/回执帧走 WriteRequestFrame / WriteResultFrame 后，线上字节仍能被
// 对端 FrameReader 正常解码，且本地编码失败（未知方法）不写帧、不杀连接。

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

func TestCallAndRespondUseDirectFrameEncoding(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	serverDone := make(chan error, 1)
	respondPayload := map[string]any{"ok": true, "text": strings.Repeat("big", 512)}

	go func() {
		defer serverConn.Close()
		reader := contracthub.NewFrameReader(serverConn)
		writer := contracthub.NewFrameWriter(serverConn)
		hello, err := reader.ReadFrame()
		if err != nil {
			serverDone <- err
			return
		}
		if hello.Method != contracthub.MethodHello {
			serverDone <- errors.New("first frame is not hello")
			return
		}
		if err := writer.WriteResultFrame(hello.ID, map[string]any{
			"hub":           contracthub.HubUPID{InstallID: "frame-direct-test"},
			"proto_version": contracthub.ProtoVersion,
			"server_time":   time.Now().UTC().Format(time.RFC3339),
		}); err != nil {
			serverDone <- err
			return
		}
		req, err := reader.ReadFrame()
		if err != nil {
			serverDone <- err
			return
		}
		if req.Method != contracthub.MethodBoardState {
			serverDone <- errors.New("unexpected method: " + req.Method)
			return
		}
		if err := writer.WriteResultFrame(req.ID, map[string]any{
			"ok": true, "text": strings.Repeat("state", 64),
		}); err != nil {
			serverDone <- err
			return
		}
		// 未知方法在客户端本地编码阶段就被拒绝，不应有帧写到线上：
		// 下一帧必须是 Respond 的回执帧。
		resp, err := reader.ReadFrame()
		if err != nil {
			serverDone <- err
			return
		}
		if !resp.IsResponse() || resp.Method != "" || resp.Failed() {
			serverDone <- errors.New("expected response frame from Respond")
			return
		}
		var decoded map[string]any
		if err := resp.DecodeResult(&decoded); err != nil {
			serverDone <- err
			return
		}
		if decoded["ok"] != true || decoded["text"] != respondPayload["text"] {
			serverDone <- errors.New("respond result mismatch")
			return
		}
		serverDone <- nil
	}()

	client, err := Dial(Options{
		Link:        Link{Read: clientConn, Write: clientConn, Close: clientConn.Close},
		InstallID:   "frame-direct-test",
		Kind:        "tui",
		CallTimeout: 3 * time.Second,
	})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })

	reply, err := client.Call(context.Background(), contracthub.MethodBoardState, nil)
	if err != nil {
		t.Fatalf("Call(board.state): %v", err)
	}
	var state struct {
		OK   bool   `json:"ok"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(reply.Result, &state); err != nil || !state.OK || state.Text != strings.Repeat("state", 64) {
		t.Fatalf("board.state reply = %+v, err=%v", state, err)
	}

	if _, err := client.Call(context.Background(), "turn.explode", nil); !contracthub.IsUnknownMethod(err) {
		t.Fatalf("unknown method err = %v, want IsUnknownMethod", err)
	}

	if err := client.Respond("inv-1", respondPayload); err != nil {
		t.Fatalf("Respond: %v", err)
	}
	select {
	case err := <-serverDone:
		if err != nil {
			t.Fatalf("server: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("server did not receive response frame")
	}
}
