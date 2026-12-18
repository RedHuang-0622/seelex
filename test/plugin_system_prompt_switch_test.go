package test

// system_prompt_switch_test.go —— 模型侧 switch_plugin 的提示词合成（缺陷 D5，里程碑 M4）。
//
// 缺陷形状（修前）：switch_plugin 工具 handler 把 plugin.md 原文用 1 参
// SetSystemPrompt 直写引擎（写穿进程默认槽），system 里没有 identity / instructions /
// 技能目录；promptStack 的 base 段只在初始化时组装，下一回合仍是旧插件人设。
// 契约（修后）：同回合与下一回合的 system 都是**完整合成**（identity + 新插件 base +
// instructions + 新插件技能目录）。

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	applicationassembly "github.com/RedHuang-0622/seelex/application/assembly"
	sessiondapp "github.com/RedHuang-0622/seelex/boot/sessiondapp"
	host "github.com/RedHuang-0622/seelex/internal/host"
)

type switchPromptRequest struct {
	Roles  []string
	System []string
}

type switchPromptProvider struct {
	mu       sync.Mutex
	requests []switchPromptRequest
	server   *httptest.Server
}

func newSwitchPromptProvider(t *testing.T) *switchPromptProvider {
	t.Helper()
	p := &switchPromptProvider{}
	p.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.serve(w, r)
	}))
	t.Cleanup(p.server.Close)
	return p
}

func (p *switchPromptProvider) serve(w http.ResponseWriter, r *http.Request) {
	defer r.Body.Close()
	raw, _ := io.ReadAll(r.Body)
	var body struct {
		Stream   bool `json:"stream"`
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	_ = json.Unmarshal(raw, &body)
	if !body.Stream {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"choices":[{"index":0,"message":{"role":"assistant","content":""},"finish_reason":"stop"}]}`)
		return
	}
	req := switchPromptRequest{}
	for _, m := range body.Messages {
		req.Roles = append(req.Roles, m.Role)
		if m.Role == "system" {
			req.System = append(req.System, switchPromptText(m.Content))
		}
	}
	p.mu.Lock()
	p.requests = append(p.requests, req)
	index := len(p.requests)
	p.mu.Unlock()

	w.Header().Set("Content-Type", "text/event-stream")
	if index == 1 {
		// 第一次请求：模型调 switch_plugin 切到 academic-writing。
		frame, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{
			"index": 0,
			"delta": map[string]any{"tool_calls": []any{map[string]any{
				"index": 0, "id": "call-switch-1", "type": "function",
				"function": map[string]any{"name": "switch_plugin", "arguments": `{"plugin":"academic-writing"}`},
			}}},
			"finish_reason": nil,
		}}})
		_, _ = fmt.Fprintf(w, "data: %s\n\n", frame)
	} else {
		frame, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{
			"index": 0, "delta": map[string]any{"content": "done"}, "finish_reason": "stop",
		}}})
		_, _ = fmt.Fprintf(w, "data: %s\n\n", frame)
	}
	_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
}

func switchPromptText(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var parts []struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &parts) == nil {
		var b strings.Builder
		for _, part := range parts {
			b.WriteString(part.Text)
		}
		return b.String()
	}
	return string(raw)
}

func (p *switchPromptProvider) snapshot() []switchPromptRequest {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]switchPromptRequest(nil), p.requests...)
}

func switchSystemText(request switchPromptRequest) string {
	return strings.Join(request.System, "\n")
}

// registerSwitchTestTools 按生产的两段注册（与 boot/sessiondapp 装配根同序）把产品工具族
// 登记到台架上：基础产品工具 + switch_plugin（经应用用例切插件并刷新提示词）。
func registerSwitchTestTools(t *testing.T, h *fullChainHarness) *host.EnginePort {
	t.Helper()
	enginePort, ok := h.app.Deps.Engine.(*host.EnginePort)
	if !ok {
		t.Fatalf("engine port type %T", h.app.Deps.Engine)
	}
	pluginPort, ok := h.app.Deps.Plugins.(host.PluginPort)
	if !ok {
		t.Fatalf("plugin port type %T", h.app.Deps.Plugins)
	}
	skillPort, ok := h.app.Deps.Skills.(host.SkillPort)
	if !ok {
		t.Fatalf("skill port type %T", h.app.Deps.Skills)
	}
	sessiondapp.RegisterProductTools(h.runtime, pluginPort.Manager, h.approval, skillPort.Registry)
	sessiondapp.RegisterPluginSwitchTools(h.runtime, pluginPort.Manager, func(ctx context.Context, sessionID, name string) error {
		return applicationassembly.ComponentsFor(h.app).Policy.Switch.SwitchPluginInTurn(ctx, sessionID, name)
	})
	return enginePort
}

func newSwitchPromptHarness(t *testing.T, provider *switchPromptProvider) fullChainHarness {
	t.Helper()
	root := t.TempDir()
	accounts := "roles:\n  agent:\n" +
		fmt.Sprintf("    - model: test-model\n      base_url: %s\n      api_key: test-key\n", provider.server.URL)
	path := filepath.Join(root, "accounts.yaml")
	if err := os.WriteFile(path, []byte(accounts), 0o600); err != nil {
		t.Fatal(err)
	}
	return newFullChainHarness(t, path, root, 20*time.Second)
}

// TestModelSideSwitchRebuildsComposedPrompt 钉住 D5：模型侧 switch_plugin 之后，
// 同回合的下一次请求与下一回合的请求，system 都是完整合成的新插件提示词。
func TestModelSideSwitchRebuildsComposedPrompt(t *testing.T) {
	provider := newSwitchPromptProvider(t)
	h := newSwitchPromptHarness(t, provider)
	registerSwitchTestTools(t, &h)
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	submitAndWait(t, &h, ctx, "用 academic-writing 画论文图")
	afterTurn1 := provider.snapshot()
	if len(afterTurn1) < 2 {
		t.Fatalf("回合 1 应有至少 2 次模型请求（切插件前、后）：got %d", len(afterTurn1))
	}
	baseline := switchSystemText(afterTurn1[0])
	if !strings.Contains(baseline, `<base name="plugin-default">`) {
		t.Fatalf("切插件前 system 应带默认插件 base：\n%s", baseline)
	}
	assertAcademicComposedPrompt(t, "同回合切换后", afterTurn1[1])

	before := len(afterTurn1)
	submitAndWait(t, &h, ctx, "继续")
	all := provider.snapshot()
	if len(all) <= before {
		t.Fatal("回合 2 模型一个请求都没收到")
	}
	next := switchSystemText(all[before])
	assertAcademicComposedPrompt(t, "下一回合", switchPromptRequest{System: []string{next}})
	if strings.Contains(next, `<base name="plugin-default">`) {
		t.Fatalf("下一回合的 base 段仍是旧插件人设：\n%s", next)
	}
}

// assertAcademicComposedPrompt 断言 system 是完整合成：identity + 新插件 base +
// instructions + 新插件技能目录（不是 plugin.md 原文）。
func assertAcademicComposedPrompt(t *testing.T, label string, request switchPromptRequest) {
	t.Helper()
	system := switchSystemText(request)
	for _, marker := range []string{
		"<identity>",
		"<instructions>",
		`<base name="plugin-academic-writing">`,
		"Available Skills",
		"vivid-illustration",
	} {
		if !strings.Contains(system, marker) {
			t.Fatalf("%s：system 不是完整合成，缺少 %q\nsystem=%q", label, marker, system)
		}
	}
	if strings.Contains(system, `<base name="plugin-default">`) {
		t.Fatalf("%s：system 还夹带旧插件 base\nsystem=%q", label, system)
	}
}
