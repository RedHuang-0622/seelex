package promptopt

import (
	"context"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// service_test.go —— 提示词优化服务判据（v30 D11/S17 的 Go 侧；前端卡片交互面
// 另有 gui/frontend/dist/prompt-optimizer-card.test.mjs 与 gui 桥的同名用例）：
//   - 三目标各自取景（system prompt 按目标分化，准则一份）；
//   - Original 原样回传（卡片左栏事实源）+ Optimized/Rationale 透传；
//   - JSON 围栏容错与全文降级；
//   - 词表封闭与空稿拒绝。

// stubCompleter 捕获 (system, user) 并按脚本回话。
type stubCompleter struct {
	calls    [][2]string
	script   func(system, user string) string
	response string
}

func (s *stubCompleter) Complete(_ context.Context, system, user string) (string, error) {
	s.calls = append(s.calls, [2]string{system, user})
	if s.script != nil {
		return s.script(system, user), nil
	}
	return s.response, nil
}

// TestPromptOptimizerPreviewCardEditsAndSyncsAllThreeTargets 是 D11 的服务侧判据：
// 三处目标（dot_system / subagent_role / user_composer）各得一份取景框化的改写，
// 原文原样回传——前端对比预览卡据此渲染双栏并双向同步回填。
func TestPromptOptimizerPreviewCardEditsAndSyncsAllThreeTargets(t *testing.T) {
	stub := &stubCompleter{response: "```json\n{\"optimized\":\"改写稿\",\"rationale\":\"删了三处冗余\"}\n```"}
	service := Service{Completer: stub}
	ctx := context.Background()

	targets := map[dto.PromptOptimizeTargetKind]string{
		dto.PromptOptimizeTargetDotSystem:    "你是 atlas 管家……",
		dto.PromptOptimizeTargetSubagentRole: "你是 backend worker……",
		dto.PromptOptimizeTargetUserComposer: "把导出搞快一点 谢谢",
	}
	seen := map[string]bool{}
	for target, draft := range targets {
		result, err := service.Optimize(ctx, dto.PromptOptimizeRequest{
			TargetKind: target, Draft: draft,
			ContextMeta: map[string]string{"route": "结算域", "topic": "导出提速"},
		})
		if err != nil {
			t.Fatalf("%s: %v", target, err)
		}
		if result.Original != draft {
			t.Fatalf("%s: 原文必须原样回传（卡片左栏）: %q", target, result.Original)
		}
		if result.Optimized != "改写稿" || result.Rationale != "删了三处冗余" {
			t.Fatalf("%s: 优化稿与理由透传失败: %+v", target, result)
		}
		if len(stub.calls) == 0 {
			t.Fatalf("%s: 未发生 LLM 调用", target)
		}
		system := stub.calls[len(stub.calls)-1][0]
		user := stub.calls[len(stub.calls)-1][1]
		if !strings.Contains(system, optimizerGuideline) {
			t.Fatalf("%s: system prompt 必须携带准则正文（单一事实源）: %s", target, system)
		}
		if seen[system] {
			t.Fatalf("%s: 三目标的取景框必须分化（同一 system prompt 出现两次）", target)
		}
		seen[system] = true
		if !strings.Contains(user, draft) || !strings.Contains(user, "route: 结算域") {
			t.Fatalf("%s: user prompt 必须带草稿与上下文: %s", target, user)
		}
	}
	if len(seen) != 3 {
		t.Fatalf("三目标必须三份取景框: %d", len(seen))
	}
}

func TestPromptOptimizeRejectsUnknownTargetAndEmptyDraft(t *testing.T) {
	service := Service{Completer: &stubCompleter{response: "{}"}}
	if _, err := service.Optimize(context.Background(), dto.PromptOptimizeRequest{
		TargetKind: "role_prompt", Draft: "x",
	}); err == nil || !strings.Contains(err.Error(), "不在词表内") {
		t.Fatalf("未知目标必须拒绝: %v", err)
	}
	if _, err := service.Optimize(context.Background(), dto.PromptOptimizeRequest{
		TargetKind: dto.PromptOptimizeTargetUserComposer, Draft: "  ",
	}); err == nil || !strings.Contains(err.Error(), "draft") {
		t.Fatalf("空稿必须拒绝: %v", err)
	}
}

func TestPromptOptimizeDegradesHonestWithoutJSON(t *testing.T) {
	stub := &stubCompleter{response: "直接给了一段没有 JSON 的改写全文"}
	service := Service{Completer: stub}
	result, err := service.Optimize(context.Background(), dto.PromptOptimizeRequest{
		TargetKind: dto.PromptOptimizeTargetUserComposer, Draft: "原文",
	})
	if err != nil {
		t.Fatalf("降级不该报错: %v", err)
	}
	if result.Optimized != stub.response || result.Rationale != "" || result.Original != "原文" {
		t.Fatalf("全文降级: %+v", result)
	}
	// 空回执显式失败（不给卡片一张空右栏）。
	empty := Service{Completer: &stubCompleter{response: "   "}}
	if _, err := empty.Optimize(context.Background(),
		dto.PromptOptimizeRequest{TargetKind: dto.PromptOptimizeTargetUserComposer, Draft: "原文"}); err == nil {
		t.Fatal("空优化稿必须显式失败")
	}
	if _, err := (Service{}).Optimize(context.Background(), dto.PromptOptimizeRequest{
		TargetKind: dto.PromptOptimizeTargetUserComposer, Draft: "原文"}); err == nil ||
		!strings.Contains(err.Error(), "未装配") {
		t.Fatalf("无补全面必须显式失败: %v", err)
	}
}

type stubStreamCompleter struct {
	chunks []string
	users  []string
}

func (s *stubStreamCompleter) Complete(_ context.Context, _, user string) (string, error) {
	s.users = append(s.users, user)
	return strings.Join(s.chunks, ""), nil
}

func (s *stubStreamCompleter) CompleteStream(_ context.Context, _, user string, onDelta func(string)) (string, error) {
	s.users = append(s.users, user)
	var b strings.Builder
	for _, chunk := range s.chunks {
		b.WriteString(chunk)
		if onDelta != nil {
			onDelta(chunk)
		}
	}
	return b.String(), nil
}

func TestPromptOptimizeStreamDecodesIncrementalJSONAndStripsInternalMeta(t *testing.T) {
	stub := &stubStreamCompleter{
		chunks: []string{
			"```json\n{\"opt",
			"imized\":\"你是",
			"测试管家\\n只做派工与聊天\",",
			"\"rationale\":\"边界清晰\"}\n```",
		},
	}
	var previews []string
	result, err := (Service{Completer: stub}).OptimizeStream(context.Background(), dto.PromptOptimizeRequest{
		TargetKind:  dto.PromptOptimizeTargetDotSystem,
		Draft:       "测试用 dot",
		ContextMeta: map[string]string{"_stream_id": "opt-1", "name": "test"},
	}, func(partial string) {
		previews = append(previews, partial)
	})
	if err != nil {
		t.Fatalf("OptimizeStream: %v", err)
	}
	if len(previews) < 2 {
		t.Fatalf("应收到多段可读流式预览，实得 %v", previews)
	}
	if previews[0] != "你是" {
		t.Fatalf("首段预览应已剥离 JSON 壳，实得 %q", previews[0])
	}
	if previews[len(previews)-1] != "你是测试管家\n只做派工与聊天" {
		t.Fatalf("末段预览应反转义换行符，实得 %q", previews[len(previews)-1])
	}
	if result.Optimized != "你是测试管家\n只做派工与聊天" || result.Rationale != "边界清晰" {
		t.Fatalf("最终结果不符: %+v", result)
	}
	if len(stub.users) == 0 || strings.Contains(stub.users[0], "_stream_id") {
		t.Fatalf("内部 _stream_id 不应透传进 LLM prompt: %v", stub.users)
	}
}
