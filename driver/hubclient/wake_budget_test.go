package hubclient

// wake_budget_test.go —— 可能触发"先唤醒 sessiond 再执行"的方法（conversation.chat
// / turn.on）必须用唤醒预算（LifecycleWakeBudget=35s），不能用缺省 CallTimeout：
// 板侧 waitBind 预算 20s（宿主进程启动 + 装配 + host.register），缺省 CallTimeout
// 15s 必然在唤醒完成前放弃——用户对休眠会话发消息会看到 15~20s 的 HOST_UNREACHABLE。
//
// 测试不真等 35s：把 CallTimeout 压到 100ms，板子把回执推迟 300ms——
// 走唤醒预算的调用应在推迟后拿到回执；走缺省预算的调用会在 100ms 超时。

import (
	"context"
	"encoding/json"
	"net"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/driver/port"
)

// delayedReplyHub 是一台内存双工板子：hello 即回；conversation.chat 与 turn.on
// 把回执推迟 replyDelay——模拟"板子正忙着唤醒 sessiond，还没到能回答的时候"。
type delayedReplyHub struct {
	reader     *contracthub.FrameReader
	writer     *contracthub.FrameWriter
	replyDelay time.Duration
}

func newWakeBudgetRig(t *testing.T, replyDelay time.Duration) *Client {
	t.Helper()
	hubConn, clientConn := net.Pipe()
	hub := &delayedReplyHub{
		reader:     contracthub.NewFrameReader(hubConn),
		writer:     contracthub.NewFrameWriter(hubConn),
		replyDelay: replyDelay,
	}
	go func() {
		for {
			frame, err := hub.reader.ReadFrame()
			if err != nil {
				return
			}
			switch frame.Method {
			case contracthub.MethodHello:
				hub.reply(frame.ID, map[string]any{
					"hub":           contracthub.HubUPID{},
					"proto_version": contracthub.ProtoVersion,
					"server_time":   time.Now().UTC().Format(time.RFC3339),
				})
			case contracthub.MethodConversationChat:
				// 推迟回执：模拟"板子正忙着唤醒 sessiond"（hello 仍即时回，握手不等）。
				time.Sleep(hub.replyDelay)
				hub.reply(frame.ID, dto.ChatReceipt{Accepted: true, SessionID: "sess-wake"})
			case contracthub.MethodTurnOn:
				time.Sleep(hub.replyDelay)
				hub.reply(frame.ID, contracthub.TurnOnResult{Accepted: true, TurnID: "turn-1", Seq: 1})
			default:
				return
			}
		}
	}()
	client, err := Dial(Options{
		Link:      Link{Read: clientConn, Write: clientConn, Close: func() error { return clientConn.Close() }},
		InstallID: "wake-budget-test", Kind: "gui",
		CallTimeout: 100 * time.Millisecond,
	})
	if err != nil {
		_ = hubConn.Close()
		_ = clientConn.Close()
		t.Fatalf("Dial: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

func (hub *delayedReplyHub) reply(frameID string, result any) {
	payload, err := json.Marshal(result)
	if err != nil {
		return
	}
	_ = hub.writer.WriteFrame(contracthub.Frame{ID: frameID, Result: payload})
}

// TestConversationChatUsesLifecycleWakeBudget —— conversation.chat 走 35s 唤醒预算：
// 回执晚于缺省 CallTimeout 到达时调用仍然成功（板子在唤醒预算内完成了唤醒）。
func TestConversationChatUsesLifecycleWakeBudget(t *testing.T) {
	client := newWakeBudgetRig(t, 300*time.Millisecond)

	receipt, err := client.Chat(context.Background(),
		dto.ConversationSessionRef{Kind: dto.ConversationMain, SessionID: "sess-wake"},
		dto.ConversationChatRequest{Message: "休眠会话的第一句话", ClientMsgID: "wake-1"})
	if err != nil {
		t.Fatalf("conversation.chat 应在唤醒预算（%s）内等到回执，而不是按缺省 CallTimeout 放弃: %v",
			LifecycleWakeBudget, err)
	}
	if !receipt.Accepted {
		t.Fatalf("回执 = %+v，期望 accepted", receipt)
	}
}

// TestTurnOnUsesLifecycleWakeBudget —— turn.on 同样走 35s 唤醒预算（宿主不在时
// 板侧先 Wake 再投递，waitBind 预算 20s > 缺省 CallTimeout）。
func TestTurnOnUsesLifecycleWakeBudget(t *testing.T) {
	client := newWakeBudgetRig(t, 300*time.Millisecond)

	receipt, err := client.StartTurn(context.Background(), port.TurnRequest{
		SessionID: "sess-wake", Text: "休眠会话的第一句话",
	})
	if err != nil {
		t.Fatalf("turn.on 应在唤醒预算（%s）内等到回执，而不是按缺省 CallTimeout 放弃: %v",
			LifecycleWakeBudget, err)
	}
	if !receipt.Accepted {
		t.Fatalf("回执 = %+v，期望 accepted", receipt)
	}
}
