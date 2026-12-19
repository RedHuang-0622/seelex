package sessiondapp

// sessiond_assembly_prompt_harness_test.go —— 生产装配入口上的提示词门禁台架。
//
// 为什么要有它：2026-11-24 重写装配根时把 `EnginePortDeps`（历史交接 + 会话本体释放）
// 整块丢了，而当时的用例都围着测试自建的端口写——"用例里接上了、生产里没接"这种洞只看
// 代码看不出来。这里的一切断言都经 `runSessionAssemblyWithScope`（真进程用的同一个装配
// 函数），模型侧用脚本化假模型录下**原始请求体**，判的是"模型真的收到了什么"。
//
// 设计文档：docs/2026-12-19-system-prompt-handoff-plugin-switch/plan.md。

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

	appassembly "github.com/RedHuang-0622/seelex/application/assembly"
	"github.com/RedHuang-0622/seelex/boot/shared"
	"github.com/RedHuang-0622/seelex/internal/pluginstest"
)

// promptRequest 是假模型收到的一次请求的读数。
type promptRequest struct {
	Roles  []string
	System []string
	Tools  []string
}

// promptReply 是脚本给一次请求安排的回复：要么回一段正文，要么回一次工具调用。
type promptReply struct {
	text     string
	toolName string
	toolArgs string
}

// promptRecorder 是脚本化假模型：录下每个流式请求的角色序列与 system 正文，按脚本回复。
type promptRecorder struct {
	mu       sync.Mutex
	requests []promptRequest
	script   func(n int, req promptRequest) promptReply
	server   *httptest.Server
}

// promptPluginsDir / promptAgentsDir 在包初始化时解析成绝对路径：用例会 t.Chdir 到临时
// 目录，相对路径随之后就失效了。
var (
	promptPluginsDir = func() string {
		abs, _ := filepath.Abs(filepath.Join("..", "..", "plugins"))
		return abs
	}()
	promptAgentsDir = func() string {
		abs, _ := filepath.Abs(filepath.Join("..", "..", "agents"))
		return abs
	}()
)

func newPromptRecorder(t *testing.T) *promptRecorder {
	t.Helper()
	recorder := &promptRecorder{}
	recorder.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		recorder.serve(w, r)
	}))
	t.Cleanup(recorder.server.Close)
	return recorder
}

func (p *promptRecorder) setScript(script func(n int, req promptRequest) promptReply) {
	p.mu.Lock()
	p.script = script
	p.mu.Unlock()
}

// snapshot 返回第 from 个之后的请求读数（下标从 0 起）。
func (p *promptRecorder) snapshot(from int) []promptRequest {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]promptRequest(nil), p.requests[from:]...)
}

func (p *promptRecorder) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.requests)
}

func promptContentText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var parts []struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &parts) == nil {
		var builder strings.Builder
		for _, part := range parts {
			builder.WriteString(part.Text)
		}
		return builder.String()
	}
	return string(raw)
}

func (p *promptRecorder) serve(w http.ResponseWriter, r *http.Request) {
	defer r.Body.Close()
	raw, _ := io.ReadAll(r.Body)
	var body struct {
		Stream   bool `json:"stream"`
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
		Tools []struct {
			Function struct {
				Name string `json:"name"`
			} `json:"function"`
		} `json:"tools"`
	}
	_ = json.Unmarshal(raw, &body)
	w.Header().Set("Content-Type", "application/json")
	if !body.Stream {
		_, _ = fmt.Fprint(w, `{"choices":[{"index":0,"message":{"role":"assistant","content":""},"finish_reason":"stop"}]}`)
		return
	}
	request := promptRequest{}
	for _, message := range body.Messages {
		request.Roles = append(request.Roles, message.Role)
		if message.Role == "system" {
			request.System = append(request.System, promptContentText(message.Content))
		}
	}
	for _, tool := range body.Tools {
		request.Tools = append(request.Tools, tool.Function.Name)
	}
	p.mu.Lock()
	p.requests = append(p.requests, request)
	index, script := len(p.requests), p.script
	p.mu.Unlock()
	reply := promptReply{text: "done"}
	if script != nil {
		reply = script(index, request)
	}

	w.Header().Set("Content-Type", "text/event-stream")
	var delta map[string]any
	if reply.toolName != "" {
		delta = map[string]any{
			"tool_calls": []any{map[string]any{
				"index": 0, "id": fmt.Sprintf("call-%d", index), "type": "function",
				"function": map[string]any{"name": reply.toolName, "arguments": reply.toolArgs},
			}},
		}
	} else {
		delta = map[string]any{"content": reply.text}
	}
	frame, _ := json.Marshal(map[string]any{
		"choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": nil}},
	})
	_, _ = fmt.Fprintf(w, "data: %s\n\n", frame)
	if reply.toolName == "" {
		frame, _ = json.Marshal(map[string]any{
			"choices": []any{map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": "stop"}},
		})
		_, _ = fmt.Fprintf(w, "data: %s\n\n", frame)
	}
	_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
}

// assembleWithRecorder 走生产装配函数起一套进程内 sessiond，账号指向假模型。
// 账号文件是临时目录里的假文件，与真实 config/accounts.yaml 无关。
func assembleWithRecorder(t *testing.T, sessionID string, table shared.RoleAssembly, recorder *promptRecorder) *SessionAssembly {
	t.Helper()
	t.Setenv("SEELEX_PLUGINS", promptPluginsDir)
	pluginstest.SkipIfMissing(t)
	cwd := t.TempDir()
	t.Chdir(cwd)
	if err := os.MkdirAll(filepath.Join(cwd, "config"), 0o755); err != nil {
		t.Fatal(err)
	}
	accounts := "roles:\n  agent:\n" +
		fmt.Sprintf("    - model: test-model\n      base_url: %s\n      api_key: test-key\n", recorder.server.URL)
	if err := os.WriteFile(filepath.Join(cwd, "config", "accounts.yaml"), []byte(accounts), 0o600); err != nil {
		t.Fatal(err)
	}
	dataRoot := t.TempDir()
	assembly, err := runSessionAssemblyWithScope(
		filepath.Join(dataRoot, "sessions"), sessionID, "", nil, table, nil, nil, childSessionPorts{})
	if err != nil {
		t.Fatalf("assembly: %v", err)
	}
	t.Cleanup(assembly.Close)
	return assembly
}

// submitRootTurn 以主代理身份提交一轮并等到空闲。
func submitRootTurn(t *testing.T, assembly *SessionAssembly, text string) {
	t.Helper()
	components := appassembly.ComponentsFor(assembly.Application)
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	if err := components.Conversation.Submission.Submit(ctx, text); err != nil {
		t.Fatalf("submit: %v", err)
	}
	if err := components.Runtime.Lifecycle.WaitForIdle(ctx); err != nil {
		t.Fatalf("wait idle: %v", err)
	}
}

// rolePromptBody 读 agents/<role>/agent.md 的正文（front matter 之后）——hub 派发时
// 写进 spec 的 system prompt 就是这一段。
func rolePromptBody(t *testing.T, role string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(promptAgentsDir, role, "agent.md"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if end := strings.Index(text[3:], "\n---"); end > 0 {
		return strings.TrimSpace(text[3+end+4:])
	}
	return strings.TrimSpace(text)
}

// systemText 把一次请求的 system 正文拼成一段（断言用）。
func systemText(request promptRequest) string {
	return strings.Join(request.System, "\n")
}
