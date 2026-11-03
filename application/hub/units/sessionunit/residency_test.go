package sessionunit_test

// residency_test.go —— sessionunit 自己的判据（W3 第三条纪律：每个新 unit 包至少
// 一条只 import 本领域类型的单测）。
//
// 本文件只 import 本包与 `contract/hub`（领域形状）：不 import server、不 import
// store/backend 的实现层、也不 import 任何"装配层"。这不是洁癖——unit 一旦不得不
// 牵进上层，就说明它还在替别人做判断，那它就没搬干净。

import (
	"encoding/json"
	"testing"

	"github.com/RedHuang-0622/seelex/application/hub/units/sessionunit"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

func newResidency() *sessionunit.Residency {
	return sessionunit.New(sessionunit.Options{})
}

func hasReason(reasons []contracthub.BusyReason, want contracthub.BusyReason) bool {
	for _, reason := range reasons {
		if reason == want {
			return true
		}
	}
	return false
}

// TestReasonsFollowTurnEvents 回合的起止只认事件（不认受理回执）。
func TestReasonsFollowTurnEvents(t *testing.T) {
	t.Parallel()
	r := newResidency()
	const sessionID = "s-1"
	entry := contracthub.SessionEntry{SessionID: sessionID}

	if got := r.Reasons(sessionID, entry); len(got) != 0 {
		t.Fatalf("空板上不该有 busy 理由，得到 %v", got)
	}
	r.NoteTurnEvent(sessionID, contracthub.HostEventTurnStarted, json.RawMessage(`{"turn_id":"t-1"}`))
	if got := r.Reasons(sessionID, entry); !hasReason(got, contracthub.BusyReasonTurnActive) {
		t.Fatalf("turn.started 之后应 busy(turn_active)，得到 %v", got)
	}
	r.NoteTurnEvent(sessionID, contracthub.HostEventTurnCompleted, json.RawMessage(`{"turn_id":"t-1"}`))
	if got := r.Reasons(sessionID, entry); len(got) != 0 {
		t.Fatalf("turn.completed 之后不该再 busy，得到 %v", got)
	}
	// 三类结局都算收口：中断与失败同样把这一格摘掉（否则死回合永远钉住会话）。
	for _, kind := range []string{contracthub.HostEventTurnInterrupted, contracthub.HostEventTurnFailed} {
		r.NoteTurnEvent(sessionID, contracthub.HostEventTurnStarted, json.RawMessage(`{"turn_id":"t-2"}`))
		r.NoteTurnEvent(sessionID, kind, json.RawMessage(`{"turn_id":"t-2"}`))
		if got := r.Reasons(sessionID, entry); len(got) != 0 {
			t.Fatalf("%s 之后不该再 busy，得到 %v", kind, got)
		}
	}
}

// TestDeclaredBusyIgnoresUnknownReason 未知理由不猜语义：丢弃它，但不把"忙"读成"闲"的反面也不成立。
func TestDeclaredBusyIgnoresUnknownReason(t *testing.T) {
	t.Parallel()
	r := newResidency()
	const sessionID = "s-2"
	entry := contracthub.SessionEntry{SessionID: sessionID}

	r.SetDeclared(sessionID, []string{"not-a-reason"})
	if got := r.Reasons(sessionID, entry); len(got) != 0 {
		t.Fatalf("未知理由不该变成 busy 理由，得到 %v", got)
	}
	// 心跳是快照语义：第二次上报替换第一次，而不是累加。
	r.SetDeclared(sessionID, []string{string(contracthub.BusyReasonAwaitingApproval)})
	r.SetDeclared(sessionID, nil)
	if got := r.Reasons(sessionID, entry); len(got) != 0 {
		t.Fatalf("心跳替换后应回到空闲，得到 %v", got)
	}
}

// TestApprovalOpenCloseIsVolatileOnly 审批的开/关只动易失记账；durable 身份来自盘面重建。
func TestApprovalOpenCloseIsVolatileOnly(t *testing.T) {
	t.Parallel()
	r := newResidency()
	const sessionID = "s-3"
	entry := contracthub.SessionEntry{SessionID: sessionID}

	r.NoteApproval(sessionID, "dec-1", true)
	if got := r.Reasons(sessionID, entry); !hasReason(got, contracthub.BusyReasonAwaitingApproval) {
		t.Fatalf("开着的审批应 busy(awaiting_approval)，得到 %v", got)
	}
	// 注意（与作业那一格不对称，是既存语义）：开审批**不**写 durable 身份——
	// 盘上那条 approval.opened 由 EmitApprovalFact 落，冷启动时由 Restore 折回来
	// 才变成 durable。这里只验"关掉时两条腿一起收干净"。
	r.NoteApproval(sessionID, "dec-1", false)
	if got := r.Reasons(sessionID, entry); len(got) != 0 {
		t.Fatalf("关掉的审批不该再 busy，得到 %v", got)
	}
	if keys := r.DurableKeys(sessionID, contracthub.BusyReasonAwaitingApproval); len(keys) != 0 {
		t.Fatalf("关掉的审批不该留下 durable 身份，得到 %v", keys)
	}
}

// TestJobEventsAreVisibleWithoutHeartbeat 作业起止只认事件（心跳 10s 一次，短作业等不到）。
func TestJobEventsAreVisibleWithoutHeartbeat(t *testing.T) {
	t.Parallel()
	r := newResidency()
	const sessionID = "s-4"
	entry := contracthub.SessionEntry{SessionID: sessionID}

	r.NoteJobEvent(sessionID, contracthub.HostEventJobStarted, json.RawMessage(`{"handle":"job-1"}`))
	if got := r.Reasons(sessionID, entry); !hasReason(got, contracthub.BusyReasonBackgroundJobs) {
		t.Fatalf("job.started 之后应 busy(background_jobs)，得到 %v", got)
	}
	if keys := r.DurableKeys(sessionID, contracthub.BusyReasonBackgroundJobs); len(keys) != 1 || keys[0] != "job-1" {
		t.Fatalf("durable 身份应是作业句柄，得到 %v", keys)
	}
	// 与作业无关的事件不许动这一格。
	r.NoteJobEvent(sessionID, contracthub.HostEventTurnStarted, json.RawMessage(`{"handle":"job-1"}`))
	if got := r.Reasons(sessionID, entry); !hasReason(got, contracthub.BusyReasonBackgroundJobs) {
		t.Fatalf("无关事件不该清掉作业那一格，得到 %v", got)
	}
	r.NoteJobEvent(sessionID, contracthub.HostEventJobFinished, json.RawMessage(`{"handle":"job-1"}`))
	if got := r.Reasons(sessionID, entry); len(got) != 0 {
		t.Fatalf("job.finished 之后不该再 busy，得到 %v", got)
	}
}

// TestSubsessionCountsAreNotInflatedByRedelivery 重投不许放大子会话计数（两种宿主口径分开记）。
func TestSubsessionCountsAreNotInflatedByRedelivery(t *testing.T) {
	t.Parallel()
	r := newResidency()
	const sessionID = "s-5"
	entry := contracthub.SessionEntry{SessionID: sessionID}

	// 新宿主口径：带 sub_id，重复 spawned 只算一条。
	r.NoteSubsessionIdentified(sessionID, "sub-1", true)
	r.NoteSubsessionIdentified(sessionID, "sub-1", true)
	if got := r.Reasons(sessionID, entry); !hasReason(got, contracthub.BusyReasonSubsessionAlive) {
		t.Fatalf("有子会话应 busy(subsession_alive)，得到 %v", got)
	}
	r.NoteSubsessionIdentified(sessionID, "sub-1", false)
	if got := r.Reasons(sessionID, entry); len(got) != 0 {
		t.Fatalf("子会话退出后不该再 busy，得到 %v", got)
	}
	// 老宿主口径：没有 sub_id，只能按次数记；减到 0 才不 busy。
	r.NoteSubsession(sessionID, true)
	if got := r.Reasons(sessionID, entry); !hasReason(got, contracthub.BusyReasonSubsessionAlive) {
		t.Fatalf("老口径 spawned 也应 busy，得到 %v", got)
	}
	r.NoteSubsession(sessionID, false)
	r.NoteSubsession(sessionID, false) // 多减一次不许变成负数并继续 busy
	if got := r.Reasons(sessionID, entry); len(got) != 0 {
		t.Fatalf("计数减到 0 后不该再 busy，得到 %v", got)
	}
}

// TestPendingPromptIsDeterministic 多张待批卡时取哪个必须可复现（不是 map 迭代顺序）。
func TestPendingPromptIsDeterministic(t *testing.T) {
	t.Parallel()
	r := newResidency()
	const sessionID = "s-6"

	if prompt := r.PendingPrompt(sessionID); prompt != nil {
		t.Fatalf("没有待决项时应回 nil，得到 %+v", prompt)
	}
	second := contracthub.InteractionView{ID: "dec-b", Question: "第二张"}
	first := contracthub.InteractionView{ID: "dec-a", Question: "第一张"}
	// 故意先放字典序大的：答案不能取决于插入顺序。
	r.NotePrompt(sessionID, "dec-b", &second)
	r.NotePrompt(sessionID, "dec-a", &first)
	for i := 0; i < 5; i++ {
		prompt := r.PendingPrompt(sessionID)
		if prompt == nil || prompt.ID != "dec-a" {
			t.Fatalf("待决项应按 ID 字典序取第一个，得到 %+v", prompt)
		}
	}
	if prompt := r.Prompt(sessionID, "dec-b"); prompt == nil || prompt.Question != "第二张" {
		t.Fatalf("按 ID 取待决项应拿到第二张，得到 %+v", prompt)
	}
	r.ClearPrompt(sessionID, "dec-a")
	if prompt := r.PendingPrompt(sessionID); prompt == nil || prompt.ID != "dec-b" {
		t.Fatalf("摘掉 dec-a 后应轮到 dec-b，得到 %+v", prompt)
	}
	// 缺 ID 的投影用 decision_id 兜底（老宿主只报 decision_id 的形状）。
	r.NotePrompt(sessionID, "dec-c", &contracthub.InteractionView{Question: "没有 ID"})
	if prompt := r.Prompt(sessionID, "dec-c"); prompt == nil {
		t.Fatalf("缺 ID 的投影应以 decision_id 兜底")
	}
}

// TestReasonsOrderAndEntryFolding 理由按契约词表顺序去重，并把索引行上的理由并进来。
func TestReasonsOrderAndEntryFolding(t *testing.T) {
	t.Parallel()
	r := newResidency()
	const sessionID = "s-7"

	r.NoteApproval(sessionID, "dec-1", true)
	r.NoteJob(sessionID, "job-1", true)
	entry := contracthub.SessionEntry{
		SessionID:   sessionID,
		BusyReasons: []contracthub.BusyReason{contracthub.BusyReasonAwaitingApproval}, // 与进程内事实重复
		PinReasons:  []contracthub.BusyReason{contracthub.BusyReasonUserPinned},
	}
	got := r.Reasons(sessionID, entry)
	// 词表顺序：同一批输入必须得到逐字相同的序列。
	order := map[contracthub.BusyReason]int{}
	for index, reason := range contracthub.BusyReasons() {
		order[reason] = index
	}
	for i := 1; i < len(got); i++ {
		if order[got[i-1]] >= order[got[i]] {
			t.Fatalf("理由必须按契约词表顺序且不重复，得到 %v", got)
		}
	}
	for _, want := range []contracthub.BusyReason{
		contracthub.BusyReasonAwaitingApproval,
		contracthub.BusyReasonBackgroundJobs,
		contracthub.BusyReasonUserPinned,
	} {
		if !hasReason(got, want) {
			t.Fatalf("缺少理由 %s，得到 %v", want, got)
		}
	}
	if len(got) != 3 {
		t.Fatalf("重复的理由必须去重（期望 3 条），得到 %v", got)
	}
}

// TestClearDropsVolatileKeepsDurable 宿主退场清易失记账，但盘上未结案的事实仍然成立。
func TestClearDropsVolatileKeepsDurable(t *testing.T) {
	t.Parallel()
	r := newResidency()
	const sessionID = "s-8"
	entry := contracthub.SessionEntry{SessionID: sessionID}

	r.SetDeclared(sessionID, []string{string(contracthub.BusyReasonTurnActive)})
	r.NoteApproval(sessionID, "dec-1", true)
	r.NoteJob(sessionID, "job-1", true)

	r.Clear(sessionID)
	got := r.Reasons(sessionID, entry)
	if hasReason(got, contracthub.BusyReasonTurnActive) {
		t.Fatalf("宿主退场后回合那一格必须清掉，得到 %v", got)
	}
	if hasReason(got, contracthub.BusyReasonAwaitingApproval) {
		t.Fatalf("宿主退场后审批那一格属于那一任宿主，必须清掉，得到 %v", got)
	}
	// 作业那一格与审批不对称（既存语义）：NoteJob 在起跑时就把身份记进 durable，
	// 所以 Clear 之后它仍然在——这不是泄漏，是"盘上那条 job.started 还没有结局"。
	if !hasReason(got, contracthub.BusyReasonBackgroundJobs) {
		t.Fatalf("盘上未收口的作业不该被 Clear 清掉，得到 %v", got)
	}
	if keys := r.DurableKeys(sessionID, contracthub.BusyReasonBackgroundJobs); len(keys) != 1 {
		t.Fatalf("durable 身份不该被 Clear 清掉，得到 %v", keys)
	}
}

// TestRestoreWithoutJournalIsHonest 没有事件库 = 没有真相来源，读数必须如实说"没盘面"。
func TestRestoreWithoutJournalIsHonest(t *testing.T) {
	t.Parallel()
	r := newResidency()
	r.Restore(t.Context())

	report := r.Report()
	if !report.Ran {
		t.Fatalf("Restore 之后 Ran 必须为 true（跑过一次就要留读数）")
	}
	if report.Journal {
		t.Fatalf("没有事件库时 Journal 必须是 false——那是「这块板只能靠内存记账」的唯一读面")
	}
	if report.Approvals != 0 || report.Jobs != 0 {
		t.Fatalf("没有盘面就不该报出重建回来的事实，得到 %+v", report)
	}
	// 读面必须是副本：调用方改它不许影响下一次读。
	report.Failures = append(report.Failures, "外部改写")
	if len(r.Report().Failures) != 0 {
		t.Fatalf("Report 必须回副本，外部改写不许污染读数")
	}
}

// TestAppendFactWithoutJournalIsNotDurable 落盘端口缺席时必须如实回 false（不许把"记了一下"说成"记住了"）。
func TestAppendFactWithoutJournalIsNotDurable(t *testing.T) {
	t.Parallel()
	r := newResidency()
	if r.AppendFact(t.Context(), "s-9", contracthub.HostEventApprovalOpened, map[string]string{"decision_id": "dec-1"}) {
		t.Fatalf("没有事件库时 AppendFact 必须返回 false（回执里的 durable 说的是盘面）")
	}
	if r.EmitApprovalFact(t.Context(), "s-9", contracthub.HostEventApprovalOpened, map[string]string{"decision_id": "dec-1"}) {
		t.Fatalf("落盘失败时 EmitApprovalFact 必须返回 false，不许只推不落")
	}
}
