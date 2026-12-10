package fork

// receipt_context_test.go —— **回传面**判据（2026-11-22 用户裁决 + Super-agent
// 架构对照）：委派回执进父 agent 上下文时只允许"引用 + 一行结论"。
//
// 结构事实（本文件钉住）：
//   - `subagents_dispatch` 的返回值只有 status / jobs[].handle / hint（受理回执），
//     **不含**子代理的详细过程；
//   - 详细产出写进作业正文，由父 agent 按需 `job_output(handle, consume=true)` 取回
//     （Inline/Spill 的 spill 一侧）；
//   - 审批卡文案（⏸ / 需要你拍板 / 选项编号 / 风险行）不在回执里——审批只发生在
//     委派点的人类通道，且不随执行结果回传。

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/backend/tool/task"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

// fakeSubagentJobs 是 SubagentJobs 的桩：只记正文与终态。
type fakeSubagentJobs struct {
	mu     sync.Mutex
	next   int
	notes  []string
	done   chan struct{}
	closed bool
}

func newFakeSubagentJobs() *fakeSubagentJobs {
	return &fakeSubagentJobs{done: make(chan struct{})}
}

func (jobs *fakeSubagentJobs) Add(SubagentJobSpec, context.CancelFunc) (string, error) {
	jobs.mu.Lock()
	defer jobs.mu.Unlock()
	jobs.next++
	return "job-" + string(rune('0'+jobs.next)), nil
}

func (jobs *fakeSubagentJobs) Note(handle, text string) {
	jobs.mu.Lock()
	defer jobs.mu.Unlock()
	jobs.notes = append(jobs.notes, handle+": "+text)
}

func (jobs *fakeSubagentJobs) Complete(string, dto.AsyncState) {
	jobs.mu.Lock()
	defer jobs.mu.Unlock()
	if !jobs.closed {
		jobs.closed = true
		close(jobs.done)
	}
}

// TestDelegationReceiptReturnsReferencesOnly 钉住父侧上下文只有引用 + 一行结论。
func TestDelegationReceiptReturnsReferencesOnly(t *testing.T) {
	const detail = "worker 的详细过程：改了 12 个文件、逐条推理、内部日志……"
	jobs := newFakeSubagentJobs()
	tool := NewTool(Deps{
		CurrentSubagentPolicy: func(context.Context) dto.SubagentPolicy { return dto.SubagentPolicy{} },
		RunSubagent: func(context.Context, string, string, string, int, bool) (string, error) {
			return detail, nil
		},
		TaskResolveByKeyFor: func(string, string) (task.TaskRecord, bool, error) {
			return task.TaskRecord{}, false, nil
		},
		TaskAddFor: func(_ string, spec task.TaskSpec) (task.TaskRecord, bool, error) {
			return task.TaskRecord{ID: spec.ID}, true, nil
		},
		TaskSetStatusFor: func(string, string, task.TaskStatus, string) (task.TaskRecord, error) {
			return task.TaskRecord{}, nil
		},
		SubagentTreeRegisterFork: func(string, string, []SubagentSpec) {},
		SubagentTreeSummaryFor:   func(string) string { return "" },
		Jobs:                     jobs,
		PlanNodeMaxLoops:         1,
	})

	receipt, err := tool.Handle(context.Background(),
		`{"subagents":[{"id":"a","goal":"实现一件事"}]}`)
	if err != nil {
		t.Fatalf("subagents_dispatch: %v", err)
	}
	if strings.Contains(receipt, detail) {
		t.Fatalf("父侧回执夹带了被委派者的详细过程：%s", receipt)
	}
	for _, marker := range []string{"⏸", "需要你拍板", "回复编号拍板", "风险："} {
		if strings.Contains(receipt, marker) {
			t.Fatalf("父侧回执里出现了审批卡文案 %q：%s", marker, receipt)
		}
	}
	var decoded struct {
		Status string              `json:"status"`
		Jobs   []map[string]string `json:"jobs"`
		Hint   string              `json:"hint"`
	}
	if err := json.Unmarshal([]byte(receipt), &decoded); err != nil {
		t.Fatalf("回执不是结构化 JSON：%v (%s)", err, receipt)
	}
	if decoded.Status != "accepted" || len(decoded.Jobs) != 1 || decoded.Jobs[0]["handle"] == "" {
		t.Fatalf("回执应只带引用（status/handle），得到 %s", receipt)
	}
	if decoded.Hint == "" {
		t.Fatalf("回执应带一行结论/用法提示，得到 %s", receipt)
	}

	// 详细过程留在作业正文里（父侧按需 fetch），不随派发回执进上下文。
	select {
	case <-jobs.done:
	case <-time.After(2 * time.Second):
		t.Fatal("子代理作业没有在预期时间内收尾")
	}
	jobs.mu.Lock()
	notes := strings.Join(jobs.notes, "\n")
	jobs.mu.Unlock()
	if !strings.Contains(notes, detail) {
		t.Fatalf("详细过程应写进作业正文（引用可取回），得到 %q", notes)
	}
}
