package server

// write_failure_class_test.go —— 板侧写失败必须**可判定**（W1 C）：
//
//	对端关闭 / 写超时 / 帧超限 / 编码失败 是四种不同的现场事实，运维与驱动
//	的恢复动作也不同（重拨 / 从 from_cursor 补 / 改回执形状 / 修本进程 bug）。
//	它们不许混成一句 `write reply <method>: <err>`——那句里既没有类别，也没有
//	这一帧有多大，看到的人只能猜。
//
// 本文件先钉住分类函数，再用一条"写固定错误"的假连接钉住 serveConn 的日志。

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// TestClassifyWriteFailureSeparatesFourCauses 是分类的唯一判据：
// 同一份写失败输入只能得到一个类别，且帧超限不许被当成连接错误。
func TestClassifyWriteFailureSeparatesFourCauses(t *testing.T) {
	cases := []struct {
		name  string
		frame contracthub.Frame
		cause error
		want  writeFailureClass
	}{
		{
			name:  "对端关掉写端（Win32 ERROR_NO_DATA 一类）",
			frame: contracthub.Frame{ID: "d1", Method: contracthub.MethodSessionAttach},
			cause: errors.New("The pipe is being closed."),
			want:  writeFailurePeerClosed,
		},
		{
			name:  "写超时（对端不读）",
			frame: contracthub.Frame{ID: "d2", Method: contracthub.MethodEvent},
			cause: os.ErrDeadlineExceeded,
			want:  writeFailureTimeout,
		},
		{
			name: "回执自己超过一帧上限",
			frame: contracthub.Frame{
				ID: "d3", Result: json.RawMessage(`{"rows":"` +
					strings.Repeat("x", contracthub.MaxFrameBytes) + `"}`),
			},
			cause: contracthub.ErrFrameTooLarge,
			want:  writeFailureFrameTooLarge,
		},
		{
			name: "编码失败（不是连接问题）",
			frame: contracthub.Frame{
				ID: "d4", Method: contracthub.MethodSessionList,
				// 非法 RawMessage：FrameWriter 在 EncodeFrame 处就会失败，
				// 根本没走到写——这一类不许记成对端断开。
				Result: json.RawMessage("{not-json"),
			},
			cause: errors.New("hub: encode frame: invalid character 'n'"),
			want:  writeFailureEncode,
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			got := classifyWriteFailure(test.frame, test.cause)
			if got.Class != test.want {
				t.Fatalf("classifyWriteFailure(%v) class=%q want %q（原因 %v）",
					test.cause, got.Class, test.want, got.Cause)
			}
			if test.want == writeFailureFrameTooLarge {
				if got.Limit != contracthub.MaxFrameBytes {
					t.Fatalf("帧超限必须带上限 %d，实得 %d", contracthub.MaxFrameBytes, got.Limit)
				}
				if got.Bytes <= contracthub.MaxFrameBytes {
					t.Fatalf("帧超限必须带实际字节数（> 上限 %d），实得 %d", contracthub.MaxFrameBytes, got.Bytes)
				}
			}
		})
	}
}

// failingWriteConn 是一条"读得动、写必失败"的假连接（C 的 fake Link）。
type failingWriteConn struct {
	read  *bytes.Reader
	cause error
}

func (conn *failingWriteConn) Read(p []byte) (int, error)  { return conn.read.Read(p) }
func (conn *failingWriteConn) Write(p []byte) (int, error) { return 0, conn.cause }
func (conn *failingWriteConn) Close() error                { return nil }

// TestServeConnLogsClassifiedReplyWriteFailure 是 serveConn 的判据：
// 回执写失败必须落一行含 class / method / bytes 的日志，而不是原来的
// `write reply <method>: <err>`。
func TestServeConnLogsClassifiedReplyWriteFailure(t *testing.T) {
	h := newPushHarnessWithWriteTimeout(t, 0)
	// 先握手成功，才会走到"写回执"这一步：hello 的 install_id 必须与板一致。
	hello := contracthub.Frame{
		V: contracthub.ProtoVersion, ID: "h1", Method: contracthub.MethodHello,
		Params: json.RawMessage(`{"install_id":"` + testInstallID + `"}`),
	}
	line, err := contracthub.EncodeFrame(hello)
	if err != nil {
		t.Fatalf("EncodeFrame(hello): %v", err)
	}
	conn := &failingWriteConn{
		read:  bytes.NewReader(append(line, '\n')),
		cause: errors.New("The pipe is being closed."),
	}
	h.server.serveConn(conn)

	logs := h.logs.String()
	if !strings.Contains(logs, "class=peer_closed") {
		t.Fatalf("回执写失败日志必须带 class=peer_closed，实得：\n%s", logs)
	}
	if !strings.Contains(logs, "method=hello") {
		t.Fatalf("回执写失败日志必须带方法名，实得：\n%s", logs)
	}
	if !strings.Contains(logs, "bytes=") {
		t.Fatalf("回执写失败日志必须带这一帧的字节数，实得：\n%s", logs)
	}
}

// TestLogWriteFailureDoesNotDisguiseFrameTooLargeAsLinkFailure 钉住：
// 帧超限是"回执形状/契约"问题，不许被记成对端断开（那会把设计裁决拖成排障）。
func TestLogWriteFailureDoesNotDisguiseFrameTooLargeAsLinkFailure(t *testing.T) {
	h := newPushHarnessWithWriteTimeout(t, 0)
	frame := contracthub.Frame{
		ID: "d-big", Method: contracthub.MethodSessionAttach,
		Result: json.RawMessage(`{"rows":"` + strings.Repeat("x", contracthub.MaxFrameBytes) + `"}`),
	}
	h.server.logWriteFailure("reply", contracthub.MethodSessionAttach, frame, contracthub.ErrFrameTooLarge)
	logs := h.logs.String()
	if !strings.Contains(logs, "class=frame_too_large") {
		t.Fatalf("帧超限必须记成 class=frame_too_large，实得：\n%s", logs)
	}
	if strings.Contains(logs, "class=peer_closed") {
		t.Fatalf("帧超限不许伪装成对端断开，实得：\n%s", logs)
	}
	if !strings.Contains(logs, "limit=") {
		t.Fatalf("帧超限日志必须带上限，实得：\n%s", logs)
	}
}
