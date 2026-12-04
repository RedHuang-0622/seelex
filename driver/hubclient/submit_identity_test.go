package hubclient

// submit_identity_test.go — 提交链身份（WP-1）的 p4 腿判据：
//
//  1. 带回执提交（`SubmitToSessionWithImagesReceipt`）把调用方（前端/提交面）生成的
//     client_msg_id **逐字**带到 `turn.on` 的 wire 参数上：同一会话两条同文提交 = 线上
//     两个不同 id，板上幂等表按 id 去重就不会把第二封装订成第一封的重放。
//  2. 没有调用方 id 的遗留提交（`SubmitToSessionWithImages`）才回退静态键
//     `sessionID+":submit"`，并**打点**——回退是显式的、可观测的，不是悄悄沿用。
//
// 现场是一台内存双工的"板子"（net.Pipe + FrameReader/FrameWriter），只应 hello 与
// turn.on；收到的 client_msg_id 全部记档，判据读档。

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// 提交链身份契约钉：`gui.SessionReceiptSubmitter` 的形状（形状必须逐格一致，
// split GUI 桥的类型断言才放行 id 透传；这里不 import gui —— 依赖方向是 gui → 本包）。
var _ interface {
	SubmitToSessionWithImagesReceipt(
		context.Context, string, string, []dto.ComposerImage, string,
	) (dto.ChatReceipt, error)
} = (*Client)(nil)

// turnOnRecord 是一条 turn.on 的线上读数（判据看 session_id / client_msg_id 两格）。
type turnOnRecord struct {
	SessionID   string
	ClientMsgID string
	Text        string
	Attachments []string
}

// fakeHub 是内存双工的调试板子：hello 全受理，turn.on 收档并回 accepted。
type fakeHub struct {
	reader *contracthub.FrameReader
	writer *contracthub.FrameWriter
	turn   chan turnOnRecord
}

// p4Rig 是"调试板子 + 驱动连接"的一套装置；diag 收驱动侧的打点（回退告警落在那里）。
type p4Rig struct {
	t      *testing.T
	hub    *fakeHub
	client *Client
	diag   *strings.Builder
}

// newP4Rig 起装置：net.Pipe 的两个方向各自半双工，serve 循环在一侧 goroutine 里应答。
func newP4Rig(t *testing.T) *p4Rig {
	t.Helper()
	hubConn, clientConn := net.Pipe()
	diag := &strings.Builder{}
	turn := make(chan turnOnRecord, 8)
	hub := &fakeHub{
		reader: contracthub.NewFrameReader(hubConn),
		writer: contracthub.NewFrameWriter(hubConn),
		turn:   turn,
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
			case contracthub.MethodTurnOn:
				var params struct {
					SessionID   string `json:"session_id"`
					ClientMsgID string `json:"client_msg_id"`
					Input       struct {
						Text        string   `json:"text"`
						Attachments []string `json:"attachments"`
					} `json:"input"`
				}
				if err := frame.DecodeParams(&params); err != nil {
					t.Errorf("板子收到的 turn.on 参数解析失败: %v", err)
					return
				}
				select {
				case turn <- turnOnRecord{
					SessionID: params.SessionID, ClientMsgID: params.ClientMsgID,
					Text: params.Input.Text, Attachments: append([]string(nil), params.Input.Attachments...),
				}:
				case <-time.After(5 * time.Second):
					t.Error("turn.on 读档队列塞满（测试发起了超过容量的提交）")
					return
				}
				hub.reply(t, frame.ID, contracthub.TurnOnResult{
					Accepted: true, TurnID: "turn-" + params.ClientMsgID, Seq: 1,
				})
			default:
				t.Errorf("测试板子收到未备好的方法 %q（显式失败，不猜语义）", frame.Method)
				return
			}
		}
	}()
	client, err := Dial(Options{
		Link:      Link{Read: clientConn, Write: clientConn, Close: func() error { return clientConn.Close() }},
		InstallID: "wp1-test-install", DriverID: "seelex-wp1-test", Kind: "gui",
		CallTimeout: 5 * time.Second, Out: diag,
	})
	if err != nil {
		_ = hubConn.Close()
		_ = clientConn.Close()
		t.Fatalf("Dial: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return &p4Rig{t: t, hub: hub, client: client, diag: diag}
}

func (hub *fakeHub) reply(t *testing.T, frameID string, result any) {
	t.Helper()
	payload, err := json.Marshal(result)
	if err != nil {
		t.Errorf("编回执: %v", err)
		return
	}
	_ = hub.writer.WriteFrame(contracthub.Frame{ID: frameID, Result: payload})
}

func (rig *p4Rig) waitTurn(point string) turnOnRecord {
	rig.t.Helper()
	select {
	case record := <-rig.hub.turn:
		return record
	case <-time.After(5 * time.Second):
		rig.t.Fatalf("%s：5 秒内没等到 turn.on（提交没上线）", point)
		return turnOnRecord{}
	}
}

// TestP4ReceiptCarriesCallerClientMsgID —— 判据 1：同文两条提交，线上两个不同 id，
// 且与调用方传入的逐字相同（中间层零改写）。
func TestP4ReceiptCarriesCallerClientMsgID(t *testing.T) {
	rig := newP4Rig(t)

	ids := []string{"submit-fakehub-a", "submit-fakehub-b"}
	images := []dto.ComposerImage{
		{Ref: "media:first", Name: "first.png"},
		{Ref: "media:second", Name: "second.jpg"},
	}
	for want, id := range ids {
		receipt, err := rig.client.SubmitToSessionWithImagesReceipt(
			context.Background(), "sess-p4", "一模一样的两句话", images, id)
		if err != nil {
			t.Fatalf("第 %d 条提交: %v", want+1, err)
		}
		if !receipt.Accepted || receipt.ClientMsgID != id {
			t.Fatalf("第 %d 条回执 = %+v，want Accepted=true ClientMsgID=%q", want+1, receipt, id)
		}
	}

	for want, id := range ids {
		got := rig.waitTurn(fmt.Sprintf("第 %d 条 turn.on", want+1))
		if got.SessionID != "sess-p4" || got.ClientMsgID != id {
			t.Fatalf("第 %d 条线上读数 = %+v，want client_msg_id=%q（被本包改写/重造）",
				want+1, got, id)
		}
		if len(got.Attachments) != 2 ||
			got.Attachments[0] != "media:first" || got.Attachments[1] != "media:second" {
			t.Fatalf("第 %d 条 turn.on 附件 = %v，图片 ref 被丢掉或改序", want+1, got.Attachments)
		}
	}
}

// TestP4LegacySubmitFallsBackWithAlarm —— 判据 2：没有调用方 id 的遗留提交回退静态键，
// 且打点落进 Options.Out（回退是显式的、可观测的）。
func TestP4LegacySubmitFallsBackWithAlarm(t *testing.T) {
	rig := newP4Rig(t)

	if err := rig.client.SubmitToSessionWithImages(
		context.Background(), "sess-legacy", "没有身份的老调用方", nil); err != nil {
		t.Fatalf("SubmitToSessionWithImages: %v", err)
	}

	got := rig.waitTurn("遗留提交 turn.on")
	if got.ClientMsgID != "sess-legacy:submit" {
		t.Fatalf("缺 id 提交的线上 client_msg_id = %q，want 静态回退 %q",
			got.ClientMsgID, "sess-legacy:submit")
	}
	if !strings.Contains(rig.diag.String(), "sess-legacy:submit") {
		t.Fatalf("回退没有打点（Options.Out 里找不到 %q）：\n%s",
			"sess-legacy:submit", rig.diag.String())
	}
}
