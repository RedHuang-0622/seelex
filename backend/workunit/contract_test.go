package workunit

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

// TestClassifyFinishIsTheOneClassification：收尾分类的唯一判据表。
func TestClassifyFinishIsTheOneClassification(t *testing.T) {
	uncommitted := fmt.Errorf("worktree %q: subagent left uncommitted changes: %w", "exec-wi-1", ErrUncommittedChanges)
	blocked := fmt.Errorf("worktree %q: merge blocked: %w", "exec-wi-1", ErrMergeBlockedByMain)
	other := errors.New("git merge 撞了别的错")

	cases := []struct {
		name     string
		result   Result
		mergeErr error
		want     OutcomeKind
	}{
		{"跑完且合进去 → 落定", Result{Summary: "done"}, nil, OutcomeSettled},
		{"跑完但有未提交改动 → 未提交（不判死）", Result{Summary: "done"}, uncommitted, OutcomeUncommitted},
		{"跑完但主工作区挡路 → 挡路（不判死）", Result{Summary: "done"}, blocked, OutcomeMergeBlocked},
		{"跑完但合并撞别的错 → 判死", Result{Summary: "done"}, other, OutcomeFailed},
		{"这一轮就失败了 → 判死", Result{Err: errors.New("模型超时")}, nil, OutcomeFailed},
		{"这一轮失败 + 合并挡路 → 仍判死（runErr 主导）", Result{Err: errors.New("模型超时")}, blocked, OutcomeFailed},
		{"两种收尾失败同时具备 → 未提交优先（先判现场没交）", Result{}, errors.Join(ErrUncommittedChanges, ErrMergeBlockedByMain), OutcomeUncommitted},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got := ClassifyFinish(testCase.result, testCase.mergeErr)
			if got.Kind != testCase.want {
				t.Fatalf("ClassifyFinish 分类 = %s，想要 %s（notice: %s）", got.Kind, testCase.want, got.Notice)
			}
			if strings.TrimSpace(got.Notice) == "" {
				t.Fatal("每一次分类都要带一句给人看的说明（Notice 不得为空）")
			}
		})
	}
}

// TestClassifyFinishNoticeIsBounded：说明必须有界。
func TestClassifyFinishNoticeIsBounded(t *testing.T) {
	long := errors.New(strings.Repeat("很长的原因", 500))
	got := ClassifyFinish(Result{}, long)
	if runes := len([]rune(got.Notice)); runes > outcomeNoticeLimit+1 {
		t.Fatalf("Notice 长度 = %d rune，超过上限 %d（+1 省略号）", runes, outcomeNoticeLimit)
	}
	if !strings.HasSuffix(got.Notice, "…") {
		t.Fatalf("被裁的 Notice 应以省略号结尾：%q", got.Notice)
	}
	if !got.Settled() == (got.Kind == OutcomeSettled) {
		t.Fatal("Settled() 必须只在 OutcomeSettled 时为真")
	}
}
