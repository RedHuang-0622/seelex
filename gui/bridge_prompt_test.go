package gui

import (
	"context"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// bridge_prompt_test.go —— 提示词优化桥的 D11 判据（三段之一；服务侧在
// application/promptopt，前端卡在 prompt-optimizer-card.test.mjs）：
// 桥只做参数归一 + deps 转发：三目标词表原样带到端口，端口回执原样带回。

// stubPromptOptimizer 捕获 (sessionID, request) 并按脚本回话。
type stubPromptOptimizer struct {
	calls []struct {
		SessionID string
		Request   dto.PromptOptimizeRequest
	}
	Result dto.PromptOptimizeResult
	Err    error
}

func (s *stubPromptOptimizer) OptimizePrompt(_ context.Context, sessionID string, request dto.PromptOptimizeRequest) (dto.PromptOptimizeResult, error) {
	s.calls = append(s.calls, struct {
		SessionID string
		Request   dto.PromptOptimizeRequest
	}{sessionID, request})
	return s.Result, s.Err
}

// TestPromptOptimizerPreviewCardEditsAndSyncsAllThreeTargets 是 D11 名测在 GUI 桥段的
// 断言：三处目标（Dot 提示词 / Role 运维页 / 输入框草稿）走同一条桥，参数不被改写。
func TestPromptOptimizerPreviewCardEditsAndSyncsAllThreeTargets(t *testing.T) {
	optimizer := &stubPromptOptimizer{Result: dto.PromptOptimizeResult{
		Original: "原稿", Optimized: "优化稿", Rationale: "删冗余",
	}}
	deps := newFakeApplication().deps()
	deps.PromptOptimizer = optimizer
	bridge, err := NewBridge(deps, Options{ProjectRoot: t.TempDir()})
	if err != nil {
		t.Fatalf("NewBridge: %v", err)
	}

	cases := []struct {
		sessionID  string
		targetKind string
		draft      string
		meta       map[string]string
	}{
		{"s-master-dot", "dot_system", "你是 atlas 管家", map[string]string{"route": "结算域"}},
		{"s-role", "subagent_role", "你是 backend worker", nil},
		{"s-composer", "user_composer", "把导出搞快一点", map[string]string{"topic": "导出"}},
	}
	for _, item := range cases {
		result, err := bridge.OptimizePrompt(item.sessionID, item.targetKind, item.draft, item.meta)
		if err != nil {
			t.Fatalf("%s: %v", item.targetKind, err)
		}
		if result.Optimized != "优化稿" || result.Original != "原稿" || result.Rationale != "删冗余" {
			t.Fatalf("%s: 回执未原样带回: %+v", item.targetKind, result)
		}
		last := optimizer.calls[len(optimizer.calls)-1]
		if last.SessionID != item.sessionID {
			t.Fatalf("%s: sessionID 未透传: %q", item.targetKind, last.SessionID)
		}
		if string(last.Request.TargetKind) != item.targetKind || last.Request.Draft != item.draft {
			t.Fatalf("%s: 参数被改写: %+v", item.targetKind, last.Request)
		}
		if len(item.meta) != len(last.Request.ContextMeta) {
			t.Fatalf("%s: 上下文未透传: %+v", item.targetKind, last.Request.ContextMeta)
		}
	}
	if len(optimizer.calls) != 3 {
		t.Fatalf("三处目标都必须走桥: %d", len(optimizer.calls))
	}
}

// TestOptimizePromptPropagatesRefusal —— 端口拒绝原样上抛（前端据错误文案提示，
// 不静默给一张空卡）。
func TestOptimizePromptPropagatesRefusal(t *testing.T) {
	optimizer := &stubPromptOptimizer{Err: &testRefusal{msg: "promptopt: 未装配 LLM 补全面"}}
	deps := newFakeApplication().deps()
	deps.PromptOptimizer = optimizer
	bridge, err := NewBridge(deps, Options{ProjectRoot: t.TempDir()})
	if err != nil {
		t.Fatalf("NewBridge: %v", err)
	}
	_, bridgeErr := bridge.OptimizePrompt("s-1", "user_composer", "草稿", nil)
	if bridgeErr == nil || !strings.Contains(bridgeErr.Error(), "未装配") {
		t.Fatalf("端口拒绝必须原样上抛: %v", bridgeErr)
	}
}

type testRefusal struct{ msg string }

func (r *testRefusal) Error() string { return r.msg }
