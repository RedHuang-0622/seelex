package execution

import (
	"context"
	"fmt"
	"log"
	"strings"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/kernel/sessionpolicy"
	worktable "github.com/RedHuang-0622/seelex/kernel/worktable"
)

// CompletionDeps supplies the authoritative job table and the only
// allowed side effect: submitting an idle session's completion turn.
type CompletionDeps struct {
	AsyncRuns func() []dto.AsyncRunRecord
	// ChildRuns 是下级会话（session_spawn 派出的 s-* 会话）的终态投影。下级会话由
	// hub 拉起、活在独立进程里，不登记进本进程的后台作业表；没有这一来源，它们完成
	// 后父会话收不到任何自动回填。nil = 本角色不管理下级会话。
	ChildRuns          func() []dto.AsyncRunRecord
	SessionIdle        func(string) bool
	SubmitConversation func(context.Context, string, string) error
	EvidenceChars      func() int
}

// CompletionApplication scans terminal background jobs and wakes only idle
// sessions. Job registries remain the sole source of job facts.
type CompletionApplication struct {
	deps CompletionDeps
}

// NewCompletion constructs the background-completion application.
func NewCompletion(deps CompletionDeps) *CompletionApplication {
	return &CompletionApplication{deps: deps}
}

// TriggerAsyncCompletions scans asynchronous jobs once and returns the number
// of terminal jobs skipped because their session was busy.
func (application *CompletionApplication) TriggerAsyncCompletions(triggered map[string]struct{}) int {
	pending := 0
	records := application.deps.AsyncRuns()
	if application.deps.ChildRuns != nil {
		records = append(records, application.deps.ChildRuns()...)
	}
	present := make(map[string]struct{}, len(records))
	for _, record := range records {
		handle := strings.TrimSpace(record.Handle)
		if handle == "" {
			continue
		}
		present[handle] = struct{}{}
		if !switching.AsyncCompletionTriggers(record.State) {
			continue
		}
		sessionID := strings.TrimSpace(record.SessionID)
		if sessionID == "" {
			continue
		}
		if _, done := triggered[handle]; done {
			continue
		}
		if !application.deps.SessionIdle(sessionID) {
			pending++
			continue
		}
		triggered[handle] = struct{}{}
		if err := application.deps.SubmitConversation(
			context.Background(),
			sessionID,
			application.asyncCompletionPrompt(record),
		); err != nil {
			log.Printf("[async] 后台作业 %s 终态触发对话失败（session=%s）：%v", handle, sessionID, err)
		}
	}
	for handle := range triggered {
		if _, ok := present[handle]; !ok {
			delete(triggered, handle)
		}
	}
	return pending
}

// AsyncChildCompletionNoticePrefix / AsyncJobCompletionNoticePrefix 是自动回填
// 提示词的**首行**（子代理作业 / 后台作业）。文案与格式是两端共用的口径：
// 前端 gui/frontend/dist/async-notice.js 的 ASYNC_NOTICE_PREFIXES 逐字复制这两串，
// 用来把这条应用自己提交的「用户消息」在呈现层认出来并忽略（不画用户气泡、不当
// 会话标题、不当目标文本）——它不是人说的话，但**不能删**：agent 靠它知道作业终态。
// 同源门禁：application/execution/async_notice_contract_test.go（改任一端先红）。
const (
	AsyncChildCompletionNoticePrefix = "子代理作业已完成，请取回结果并收口："
	AsyncJobCompletionNoticePrefix   = "后台作业已完成，请取回结果并继续："
)

func (application *CompletionApplication) asyncCompletionPrompt(record dto.AsyncRunRecord) string {
	var body strings.Builder
	child := isChildSessionRecord(record)
	if child {
		body.WriteString(AsyncChildCompletionNoticePrefix + "\n")
	} else {
		body.WriteString(AsyncJobCompletionNoticePrefix + "\n")
	}
	fmt.Fprintf(&body, "- handle: %s（kind=%s）\n", record.Handle, asyncPromptKind(record.Kind))
	if child {
		fmt.Fprintf(&body, "- 状态: %s\n", record.State)
	} else {
		fmt.Fprintf(&body, "- 状态: %s · exit=%d\n", record.State, record.ExitCode)
	}
	if title := strings.TrimSpace(record.Description); title != "" {
		fmt.Fprintf(&body, "- 作业: %s\n", worktable.TruncateWorkEvidence(title, 200))
	}
	if summary := strings.TrimSpace(record.Summary); summary != "" {
		fmt.Fprintf(&body, "- 摘要: %s\n", worktable.TruncateWorkEvidence(summary, application.evidenceChars()))
	}
	fmt.Fprintf(&body, "取回全文用 job_output(handle=%q)（缺省非消费，consume:true 才推进游标）；确认不需要了用 job_close(handle=%q) 归档（归档不删正文）。",
		record.Handle, record.Handle)
	return body.String()
}

// isChildSessionRecord 判定这条完成记录来自下级会话而不是本进程后台作业。
func isChildSessionRecord(record dto.AsyncRunRecord) bool {
	if strings.EqualFold(strings.TrimSpace(record.Kind), "child_session") {
		return true
	}
	namespace, known := dto.JobNamespaceOf(strings.TrimSpace(record.Handle))
	return known && namespace == dto.JobNamespaceSubagent
}

func (application *CompletionApplication) evidenceChars() int {
	if application == nil || application.deps.EvidenceChars == nil {
		return 0
	}
	return application.deps.EvidenceChars()
}

func asyncPromptKind(kind string) string {
	if trimmed := strings.TrimSpace(kind); trimmed != "" {
		return trimmed
	}
	return "process"
}
