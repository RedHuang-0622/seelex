package approval

import (
	"context"
	"sync"
	"testing"
	"time"

	model "github.com/RedHuang-0622/seelex/contract/protocol"
)

// 本文件是 wi-p5-approval-truth 判据 ② 的用例：**可叠加观察面**。
//
// 现场：主槽位（SetObserver）早被 GUI 记账占着——它负责把待批项画成本进程内的
// 卡片镜像；而审批事实还有第二个读者：宿主上报口，要把同一笔待批送进 hub
// （`host.approval.open/closed` → awaiting_approval + 落盘 + 推送流）。
//
// 判据：两个观察面**同时**收到同一次通知，各自都能独立断言；谁后注册都不会
// 把前面那个顶掉。

// approvalNotice 是一条被记录下来的通知（测试侧的唯一形状）。
type approvalNotice struct {
	sessionID   string
	requestID   string
	interaction *Interaction
}

// noticeRecorder 是"一个观察面"的录制器（线程安全，因为 broker 的通知可能来自
// 多个 goroutine：开单在请求侧、结案在裁决侧）。
type noticeRecorder struct {
	mu      sync.Mutex
	notices []approvalNotice
	opened  chan approvalNotice
}

func newNoticeRecorder() *noticeRecorder {
	return &noticeRecorder{opened: make(chan approvalNotice, 8)}
}

func (r *noticeRecorder) observe(sessionID, requestID string, interaction *Interaction) {
	notice := approvalNotice{sessionID: sessionID, requestID: requestID, interaction: interaction}
	r.mu.Lock()
	r.notices = append(r.notices, notice)
	r.mu.Unlock()
	if interaction != nil {
		select {
		case r.opened <- notice:
		default:
		}
	}
}

func (r *noticeRecorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.notices)
}

func (r *noticeRecorder) last() approvalNotice {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.notices) == 0 {
		return approvalNotice{}
	}
	return r.notices[len(r.notices)-1]
}

// TestObserversLayerOnTopOfSingleSlot 是判据 ② 的主用例：
// 主槽位（GUI 记账）+ 叠加面（hub 上报口）在 open 与 close 上都各自收到一次。
func TestObserversLayerOnTopOfSingleSlot(t *testing.T) {
	broker := NewApprovalBroker(nil)
	guiSlot := newNoticeRecorder()     // 主槽位：GUI 记账（既有接线，语义不变）
	hubReporter := newNoticeRecorder() // 叠加面：hub 上报口（本轮新增）
	broker.SetObserver(guiSlot.observe)
	broker.AddObserver(hubReporter.observe)

	decided := make(chan ApprovalDecision, 1)
	go func() {
		decision, err := broker.Request(context.Background(), ApprovalRequest{
			ID: "dec-layer-1", SessionID: "sess-layer",
			Question: "允许写主工作区吗？",
			Options:  []model.InteractionOption{{ID: "approve", Label: "同意"}, {ID: "deny", Label: "拒绝"}},
			Risk:     "high",
		})
		if err == nil {
			decided <- decision
		}
	}()

	// —— 开单：两个面都必须拿到（贴各自读数）——
	for name, recorder := range map[string]*noticeRecorder{"GUI 记账": guiSlot, "hub 记账": hubReporter} {
		select {
		case notice := <-recorder.opened:
			if notice.requestID != "dec-layer-1" || notice.sessionID != "sess-layer" {
				t.Fatalf("%s 的 open 通知 = %+v，期望 dec-layer-1 / sess-layer", name, notice)
			}
			if notice.interaction == nil || notice.interaction.Question != "允许写主工作区吗？" {
				t.Fatalf("%s 的 open 通知没带投影：%+v", name, notice.interaction)
			}
			// 投影必须是 broker 手里那份待批项（选项表逐字一致）。
			if len(notice.interaction.Options) != 2 || notice.interaction.Options[1].ID != "deny" {
				t.Fatalf("%s 拿到的选项表 = %+v", name, notice.interaction.Options)
			}
			t.Logf("%s（%s）收到 open：decision=%s question=%q options=%d",
				name, "observer", notice.requestID, notice.interaction.Question, len(notice.interaction.Options))
		case <-time.After(2 * time.Second):
			t.Fatalf("%s 没有收到 open 通知（单槽位没被叠加，或多槽位只喂了第一个）", name)
		}
	}

	// —— 结案：两个面同样各收到一次（interaction=nil 是结案口径）——
	if err := broker.Resolve("dec-layer-1", ApprovalDecision{OptionID: "approve"}); err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	select {
	case decision := <-decided:
		if decision.OptionID != "approve" {
			t.Fatalf("Request 收到裁决 = %+v", decision)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Request 2s 内没有拿到裁决")
	}
	for name, recorder := range map[string]*noticeRecorder{"GUI 记账": guiSlot, "hub 记账": hubReporter} {
		if got := recorder.count(); got != 2 {
			t.Fatalf("%s 收到 %d 次通知，期望 2 次（open + close）", name, got)
		}
		closed := recorder.last()
		if closed.requestID != "dec-layer-1" || closed.interaction != nil {
			t.Fatalf("%s 的 close 通知 = %+v，期望 dec-layer-1/nil", name, closed)
		}
		t.Logf("%s 收到 close：decision=%s interaction=nil，累计 %d 次", name, closed.requestID, recorder.count())
	}
}

// TestSetObserverKeepsSingleSlotWhileStackedObserversPersist 钉住槽位语义：
// SetObserver 仍然只设置主槽位（清空主槽位不影响叠加面，新主槽位立刻生效）。
//
// 为什么值得一条独立用例：把"可叠加"实现成"再也不能换主槽位"是不行的——
// GUI 记账会在会话切换时重设观察面；那一动作不能顺手抹掉 hub 上报口。
func TestSetObserverKeepsSingleSlotWhileStackedObserversPersist(t *testing.T) {
	broker := NewApprovalBroker(nil)
	first := newNoticeRecorder()
	second := newNoticeRecorder()
	stacked := newNoticeRecorder()
	broker.SetObserver(first.observe)
	broker.AddObserver(stacked.observe)
	broker.SetObserver(second.observe) // 换主槽位（GUI 会话切换）

	go func() {
		_, _ = broker.Request(context.Background(), ApprovalRequest{
			ID: "dec-slot-2", SessionID: "sess-slot", Question: "继续？",
			Options: []model.InteractionOption{{ID: "allow", Label: "允许"}},
		})
	}()
	select {
	case <-stacked.opened:
	case <-time.After(2 * time.Second):
		t.Fatal("叠加面没有收到 open（换主槽位时把它一起摘掉了）")
	}
	if first.count() != 0 {
		t.Fatalf("旧主槽位仍收到 %d 次通知：SetObserver 的槽位语义被改成了追加", first.count())
	}
	if second.count() != 1 {
		t.Fatalf("新主槽位收到 %d 次通知，期望 1 次", second.count())
	}
	_ = broker.ResolveAll(ApprovalDecision{OptionID: "allow"})
	t.Logf("换主槽位后：旧槽位=%d 次、新槽位=%d 次、叠加面=%d 次", first.count(), second.count(), stacked.count())
}
