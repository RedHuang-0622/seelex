package sessiondapp

import (
	"context"
	"io"
	"sync"
	"testing"
	"time"

	limitapproval "github.com/RedHuang-0622/seelex/backend/limit/approval"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	model "github.com/RedHuang-0622/seelex/contract/protocol"
)

// 本文件是 wi-p5-approval-truth 缺口 ② 的**接线判据**：
// `host.approval.open/closed` 此前只有契约与板侧实现，**没有生产调用者**
// （只有测试手搓帧）。这条用例钉的是"接线真的存在且形状正确"：
//
//	broker.Request（宿主进程内开单）
//	  → wireApprovalReporter 注册的叠加观察面
//	  → host.ReportApprovalOpenWithPrompt（真上报口的方法名与参数）
//
// 判据用**假上报口**而不是真 hub：这一层要证明的是"事实有没有被送出去、
// 送的是什么"，真管道的那一段由 test/ 里的端到端用例（推送帧）覆盖。

// approvalReport 是一次被假上报口记下来的上报。
type approvalReport struct {
	decisionID string
	optionID   string
	prompt     *contracthub.InteractionView
	open       bool
}

// fakeApprovalReporter 是 approvalReporter 的录制实现。
type fakeApprovalReporter struct {
	mu      sync.Mutex
	reports []approvalReport
	opened  chan approvalReport
}

func newFakeApprovalReporter() *fakeApprovalReporter {
	return &fakeApprovalReporter{opened: make(chan approvalReport, 8)}
}

func (f *fakeApprovalReporter) ReportApprovalOpenWithPrompt(decisionID string, prompt *contracthub.InteractionView) error {
	report := approvalReport{decisionID: decisionID, prompt: prompt, open: true}
	f.mu.Lock()
	f.reports = append(f.reports, report)
	f.mu.Unlock()
	select {
	case f.opened <- report:
	default:
	}
	return nil
}

func (f *fakeApprovalReporter) ReportApprovalClosed(decisionID, optionID string) error {
	f.mu.Lock()
	f.reports = append(f.reports, approvalReport{decisionID: decisionID, optionID: optionID})
	f.mu.Unlock()
	return nil
}

func (f *fakeApprovalReporter) all() []approvalReport {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]approvalReport(nil), f.reports...)
}

// TestWireApprovalReporterReportsOpenedAndClosed 钉三件事：
//  1. 接线注册的是**叠加面**，主槽位（GUI 记账）仍然收到；
//  2. 上报口收到的是 broker 手里那份待批项的投影（question/options 逐字一致）；
//  3. 结案也会上报（否则板上那笔待批永远挂着，会话被 pinned 住）。
func TestWireApprovalReporterReportsOpenedAndClosed(t *testing.T) {
	broker := limitapproval.NewApprovalBroker(nil)
	assembly := &SessionAssembly{Approval: broker}
	reporter := newFakeApprovalReporter()

	app := &SessiondApp{opts: SessiondOptions{
		SessionID: "sess-wire", Out: io.Discard, ErrOut: io.Discard,
	}}
	// 主槽位：模拟 GUI 记账（既有接线，单槽位）。
	var guiMu sync.Mutex
	guiNotices := 0
	broker.SetObserver(func(sessionID, requestID string, interaction *model.Interaction) {
		guiMu.Lock()
		guiNotices++
		guiMu.Unlock()
	})
	if err := app.wireApprovalReporter(reporter, assembly); err != nil {
		t.Fatalf("wireApprovalReporter: %v", err)
	}

	decided := make(chan limitapproval.ApprovalDecision, 1)
	go func() {
		decision, err := broker.Request(context.Background(), limitapproval.ApprovalRequest{
			ID: "dec-wire-1", SessionID: "sess-wire",
			Question: "允许写主工作区吗？",
			Options: []limitapproval.InteractionOption{
				{ID: "approve", Label: "同意"}, {ID: "deny", Label: "拒绝"},
			},
			Risk: "high", ToolName: "bash", Preview: "git commit -m x",
		})
		if err == nil {
			decided <- decision
		}
	}()

	var opened approvalReport
	select {
	case opened = <-reporter.opened:
	case <-time.After(2 * time.Second):
		t.Fatal("宿主上报口 2s 内没有收到 open（host.approval.open 仍然没有生产接线）")
	}
	if opened.decisionID != "dec-wire-1" || opened.prompt == nil {
		t.Fatalf("open 上报 = %+v，期望带投影的 dec-wire-1", opened)
	}
	if opened.prompt.Question != "允许写主工作区吗？" || opened.prompt.Risk != "high" {
		t.Fatalf("上报的投影 = %+v（应与 broker 手里的待批项一致）", opened.prompt)
	}
	if len(opened.prompt.Options) != 2 || opened.prompt.Options[0].ID != "approve" {
		t.Fatalf("上报的选项表 = %+v", opened.prompt.Options)
	}
	t.Logf("host.approval.open ← decision=%s question=%q risk=%s options=%d tool=%s",
		opened.decisionID, opened.prompt.Question, opened.prompt.Risk,
		len(opened.prompt.Options), opened.prompt.ToolName)

	guiMu.Lock()
	guiBefore := guiNotices
	guiMu.Unlock()
	if guiBefore != 1 {
		t.Fatalf("GUI 记账（主槽位）收到 %d 次 open 通知，期望 1 次（上报口把它顶掉了）", guiBefore)
	}

	if err := broker.Resolve("dec-wire-1", limitapproval.ApprovalDecision{OptionID: "approve"}); err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	select {
	case <-decided:
	case <-time.After(2 * time.Second):
		t.Fatal("Request 2s 内没有拿到裁决")
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		reports := reporter.all()
		if len(reports) >= 2 {
			closed := reports[len(reports)-1]
			if closed.open || closed.decisionID != "dec-wire-1" {
				t.Fatalf("close 上报 = %+v，期望 dec-wire-1 的结案", closed)
			}
			t.Logf("host.approval.closed ← decision=%s（累计上报 %d 条：GUI 记账 %d 次）",
				closed.decisionID, len(reports), guiBefore+1)
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("结案没有上报（盘上那笔待批会永远挂着）：%+v", reports)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestWireApprovalReporterIgnoresOtherSessions 钉会话归属过滤：
// 别的会话的待批不许走本宿主的管道（否则 A 会话的卡会画到 B 会话上）。
func TestWireApprovalReporterIgnoresOtherSessions(t *testing.T) {
	broker := limitapproval.NewApprovalBroker(nil)
	assembly := &SessionAssembly{Approval: broker}
	reporter := newFakeApprovalReporter()
	app := &SessiondApp{opts: SessiondOptions{
		SessionID: "sess-mine", Out: io.Discard, ErrOut: io.Discard,
	}}
	if err := app.wireApprovalReporter(reporter, assembly); err != nil {
		t.Fatalf("wireApprovalReporter: %v", err)
	}
	go func() {
		_, _ = broker.Request(context.Background(), limitapproval.ApprovalRequest{
			ID: "dec-other", SessionID: "sess-other", Question: "继续？",
			Options: []limitapproval.InteractionOption{{ID: "allow", Label: "允许"}},
		})
	}()
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if reports := reporter.all(); len(reports) > 0 {
			t.Fatalf("别的会话的待批被上报了：%+v", reports)
		}
		time.Sleep(5 * time.Millisecond)
	}
	_ = broker.ResolveAll(limitapproval.ApprovalDecision{OptionID: "allow"})
	t.Logf("sess-other 的待批 500ms 内零上报（归属过滤生效）")
}
