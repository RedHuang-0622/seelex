package integration

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"
)

// stopQueueEngine 模拟"被停止按钮命中的那一轮"：第一轮阻塞到 ctx 取消（= 用户点
// 停止），之后每一轮立即返回；它记录每次收到的模型输入，供"队列没有被提升"断言。
type stopQueueEngine struct {
	*fakeEngine
	mu      sync.Mutex
	inputs  []string
	calls   int
	started chan struct{}
	once    sync.Once
}

func (engine *stopQueueEngine) ChatStream(ctx context.Context, input string, onChunk func(string)) (string, error) {
	engine.mu.Lock()
	engine.calls++
	call := engine.calls
	engine.inputs = append(engine.inputs, input)
	engine.mu.Unlock()
	if call == 1 {
		engine.once.Do(func() { close(engine.started) })
		<-ctx.Done()
		return "", ctx.Err()
	}
	onChunk("done")
	return "done", nil
}

// ChatStreamFor 显式转发到自身 ChatStream（覆盖内嵌 fakeEngine 的提升方法，
// 保证会话路由面下停止/续跑语义仍生效）。
func (engine *stopQueueEngine) ChatStreamFor(sessionID string, ctx context.Context, input string, onChunk func(string)) (string, error) {
	return engine.ChatStream(ctx, input, onChunk)
}

func (engine *stopQueueEngine) recordedInputs() []string {
	engine.mu.Lock()
	defer engine.mu.Unlock()
	return append([]string(nil), engine.inputs...)
}

// TestStopHoldsQueueThenSecondStopDropsIt 钉住 2026-12-03 急停的**队列两阶段**语义：
//
//   - 第一次停止：在飞回合停下，队列 hold——pending 原样保留，回合收尾
//     **不**把它提升成下一轮（旧行为"停止后整批发送"已被用户裁决废止）；
//   - 第二次停止：丢弃 pending，会话保持暂停。
//
// 暂停后不自动恢复：只有用户显式再发一条消息（新的提交）才会清位并让队列
// 重新可提升。
func TestStopHoldsQueueThenSecondStopDropsIt(t *testing.T) {
	engine := &stopQueueEngine{fakeEngine: &fakeEngine{}, started: make(chan struct{})}
	service := newLegacyTestService(t, engine)

	if err := service.components.submission.Submit(context.Background(), "first"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-engine.started:
	case <-time.After(time.Second):
		t.Fatal("首轮没有起步")
	}
	enqueueQueuedInputs(t, service, "queued-a", "queued-b")
	if got := viewSnapshot(t, service.components.frontendSnapshot).Chat.QueuedCount; got != 2 {
		t.Fatalf("排队计数 = %d, want 2", got)
	}

	// 第一次停止：停回合 + 队列 hold。
	cancelled, cancelErr := service.components.lifecycleApplication.CancelChat("")
	if cancelErr != nil || !cancelled {
		t.Fatalf("第一次停止 = (%v, %v)，want (true, nil)", cancelled, cancelErr)
	}
	waitContext, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := service.components.lifecycleApplication.WaitForIdle(waitContext); err != nil {
		t.Fatal(err)
	}

	if got := len(engine.recordedInputs()); got != 1 {
		t.Fatalf("回合数 = %d, want 1（暂停后队列不得被提升成下一轮）: %#v", got, engine.recordedInputs())
	}
	chat := viewSnapshot(t, service.components.frontendSnapshot).Chat
	if chat.Running {
		t.Fatal("停止后会话必须空闲")
	}
	if chat.QueuedCount != 2 {
		t.Fatalf("第一次停止后排队计数 = %d, want 2（pending 原样保留）", chat.QueuedCount)
	}

	// 第二次停止：丢弃队列。
	cancelled, cancelErr = service.components.lifecycleApplication.CancelChat("")
	if cancelErr != nil || !cancelled {
		t.Fatalf("第二次停止 = (%v, %v)，want (true, nil)", cancelled, cancelErr)
	}
	chat = viewSnapshot(t, service.components.frontendSnapshot).Chat
	if chat.QueuedCount != 0 || len(chat.InputQueue) != 0 {
		t.Fatalf("第二次停止后队列必须清空: %#v", chat)
	}
	if got := len(engine.recordedInputs()); got != 1 {
		t.Fatalf("丢弃队列不得起回合，回合数 = %d, want 1", got)
	}

	// 第三次按停止：没有可停/可丢的东西，如实报 false。
	cancelled, _ = service.components.lifecycleApplication.CancelChat("")
	if cancelled {
		t.Fatal("没有回合也没有队列时 CancelChat 不得报成功")
	}
}

// TestPausedSessionDoesNotPromoteQueuedInputs 钉住暂停位对后续轮边界的作用：
// 用户消息真正跑起来（清位）之前，队列不会自己变成下一轮。
func TestPausedSessionDoesNotPromoteQueuedInputs(t *testing.T) {
	engine := &stopQueueEngine{fakeEngine: &fakeEngine{}, started: make(chan struct{})}
	service := newLegacyTestService(t, engine)

	if err := service.components.submission.Submit(context.Background(), "first"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-engine.started:
	case <-time.After(time.Second):
		t.Fatal("首轮没有起步")
	}
	enqueueQueuedInputs(t, service, "held")
	if _, err := service.components.lifecycleApplication.CancelChat(""); err != nil {
		t.Fatal(err)
	}
	waitContext, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := service.components.lifecycleApplication.WaitForIdle(waitContext); err != nil {
		t.Fatal(err)
	}
	// 再等一小段时间：轮边界之后没有人应该"自己"起下一轮。
	time.Sleep(100 * time.Millisecond)
	if got := len(engine.recordedInputs()); got != 1 {
		t.Fatalf("暂停后自动起了 %d 个回合，want 1", got)
	}
}

// TestNewSubmissionResumesPausedSession 钉住"恢复只由用户动作触发"：
// 第一次停止后会话处于暂停（队列 hold），此时用户再发一条消息——
// 它清掉暂停位、把被 hold 的排队消息一并合并进这一轮跑出去（显式提交 = 恢复）。
// 没有这条用例，"暂停"就有被实现成"永远卡住"的风险。
func TestNewSubmissionResumesPausedSession(t *testing.T) {
	engine := &stopQueueEngine{fakeEngine: &fakeEngine{}, started: make(chan struct{})}
	service := newLegacyTestService(t, engine)

	if err := service.components.submission.Submit(context.Background(), "first"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-engine.started:
	case <-time.After(time.Second):
		t.Fatal("首轮没有起步")
	}
	enqueueQueuedInputs(t, service, "held-message")
	if _, err := service.components.lifecycleApplication.CancelChat(""); err != nil {
		t.Fatal(err)
	}
	waitContext, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := service.components.lifecycleApplication.WaitForIdle(waitContext); err != nil {
		t.Fatal(err)
	}
	if got := len(engine.recordedInputs()); got != 1 {
		t.Fatalf("暂停后回合数 = %d, want 1", got)
	}

	// 用户显式提交 = 恢复：被 hold 的排队消息随这一轮一起送出。
	if err := service.components.submission.Submit(context.Background(), "resume-now"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if len(engine.recordedInputs()) >= 2 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	inputs := engine.recordedInputs()
	if len(inputs) != 2 {
		t.Fatalf("恢复提交后回合数 = %d, want 2: %#v", len(inputs), inputs)
	}
	if !strings.Contains(inputs[1], "resume-now") || !strings.Contains(inputs[1], "held-message") {
		t.Fatalf("恢复轮输入应含新消息与被 hold 的消息: %q", inputs[1])
	}
}
