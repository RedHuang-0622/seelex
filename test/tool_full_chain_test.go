package test

import (
	"context"
	"encoding/json"
	"fmt"
	toolspermission "github.com/RedHuang-0622/Seele/tools/permission"
	"github.com/RedHuang-0622/Seele/types"
	"github.com/RedHuang-0622/seelex/application"
	applicationassembly "github.com/RedHuang-0622/seelex/application/assembly"
	assembly "github.com/RedHuang-0622/seelex/application/assembly"
	"github.com/RedHuang-0622/seelex/application/assembly/componentgraph"
	event "github.com/RedHuang-0622/seelex/application/event"
	"github.com/RedHuang-0622/seelex/backend/engine/assemble"
	limitapproval "github.com/RedHuang-0622/seelex/backend/limit/approval"
	"github.com/RedHuang-0622/seelex/backend/limit/gate"
	boot "github.com/RedHuang-0622/seelex/boot"
	sessiondapp "github.com/RedHuang-0622/seelex/boot/sessiondapp"
	"github.com/RedHuang-0622/seelex/contract/dto"
	host "github.com/RedHuang-0622/seelex/internal/host"
	"github.com/RedHuang-0622/seelex/internal/pluginstest"
	"github.com/RedHuang-0622/seelex/kernel/limit"
	"github.com/RedHuang-0622/seelex/store"
	workspacerepo "github.com/RedHuang-0622/seelex/store/workspace"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// requireGitBash 断言环境提供真实 bash（git-bash 或非 WSL 的 PATH bash）。
// WSL bash 是子系统启动器（冷启动数秒、弹控制台、localhost 代理警告），
// 已从 bash 工具 shell 探测中排除；缺失时跳过 bash 全链路用例。
func requireGitBash(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "windows" {
		return
	}
	for _, path := range []string{
		`C:\Program Files\Git\bin\bash.exe`,
		`C:\Program Files\Git\usr\bin\bash.exe`,
		`C:\Program Files (x86)\Git\bin\bash.exe`,
	} {
		if _, err := os.Stat(path); err == nil {
			return
		}
	}
	if bash, err := exec.LookPath("bash"); err == nil && !security.IsWSLBash(bash) {
		return
	}
	t.Skip("bash 全链路测试需要真实 bash（git-bash）；本机仅 WSL bash，已排除")
}

// TestFullAccessBashToolCompletionReachesApplication exercises the production
// Runtime -> Session -> ToolHookBridge -> Application event path without a
// real provider. The second provider request is held open so tool completion
// must be observable independently of the final assistant response.
func TestFullAccessBashToolCompletionReachesApplication(t *testing.T) {
	requireGitBash(t)
	server := newBashToolChainServer(t)
	defer server.Close()

	tempDir := t.TempDir()
	AccountsPath := filepath.Join(tempDir, "accounts.yaml")
	accounts := fmt.Sprintf("roles:\n  agent:\n    - model: test-model\n      base_url: %s\n      api_key: test-key\n", server.URL)
	if err := os.WriteFile(AccountsPath, []byte(accounts), 0o600); err != nil {
		t.Fatal(err)
	}
	harness := newFullChainHarness(t, AccountsPath, tempDir, 5*time.Second)
	components, events := harness.components, harness.events

	subscription := events.Subscribe(256)
	defer subscription.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := components.Conversation.Submission.Submit(ctx, "Call the bash tool exactly once with command pwd and then report the result."); err != nil {
		t.Fatal(err)
	}

	select {
	case <-server.secondRequestStarted:
	case <-ctx.Done():
		t.Fatalf("second provider request did not start: %v\n%s", ctx.Err(), allGoroutineStacks())
	}

	completed := waitForToolCompleted(t, ctx, subscription.Events, "bash")
	var completedMessage application.Message
	if err := json.Unmarshal(completed.Payload, &completedMessage); err != nil {
		t.Fatalf("decode tool.completed payload: %v", err)
	}
	if completedMessage.Tool == nil || completedMessage.Tool.Result == "" {
		t.Fatalf("tool.completed payload = %#v, want bounded bash result", completedMessage)
	}
	var bashResult struct {
		Stdout   string `json:"stdout"`
		Stderr   string `json:"stderr"`
		ExitCode int    `json:"exit_code"`
	}
	if err := json.Unmarshal([]byte(completedMessage.Tool.Result), &bashResult); err != nil {
		t.Fatalf("decode bash result: %v", err)
	}
	projectDir := filepath.Base(tempDir)
	if bashResult.ExitCode != 0 || !strings.Contains(strings.ToLower(bashResult.Stdout), strings.ToLower(projectDir)) {
		t.Fatalf("bash completion = %+v, want project directory %q", bashResult, projectDir)
	}

	var toolResult string
	for _, message := range viewSnapshot(t, components.Session.Snapshot).Conversation {
		if message.Tool != nil && message.Tool.Name == "bash" && message.Tool.Status == dto.ToolEventSuccess {
			toolResult = message.Tool.Result
			break
		}
	}
	if toolResult == "" {
		t.Fatal("application snapshot did not retain the completed bash result")
	}

	close(server.releaseSecondRequest)
	if err := components.Runtime.Lifecycle.WaitForIdle(ctx); err != nil {
		t.Fatalf("chat did not become idle: %v\n%s", err, allGoroutineStacks())
	}
	if snapshot := viewSnapshot(t, components.Session.Snapshot); snapshot.Chat.Error != "" || snapshot.Chat.Running {
		t.Fatalf("final chat state = %+v", snapshot.Chat)
	} else if !conversationContainsAssistant(snapshot.Conversation, "BASH_CHAIN_OK") {
		t.Fatalf("final assistant response missing from conversation: %#v", snapshot.Conversation)
	}
}

// TestFullAccessUnboundBashFailureReachesApplication keeps project scope
// fail-closed while guaranteeing the user sees a terminal tool event instead
// of an indefinitely running tool card.
func TestFullAccessUnboundBashFailureReachesApplication(t *testing.T) {
	requireGitBash(t)
	server := newBashToolChainServer(t)
	defer server.Close()
	server.expectedToolResult = "project scope"

	tempDir := t.TempDir()
	AccountsPath := filepath.Join(tempDir, "accounts.yaml")
	accounts := fmt.Sprintf("roles:\n  agent:\n    - model: test-model\n      base_url: %s\n      api_key: test-key\n", server.URL)
	if err := os.WriteFile(AccountsPath, []byte(accounts), 0o600); err != nil {
		t.Fatal(err)
	}
	harness := newUnboundFullChainHarness(t, AccountsPath, tempDir, 5*time.Second)
	subscription := harness.events.Subscribe(256)
	defer subscription.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := harness.components.Conversation.Submission.Submit(ctx, "Call the bash tool exactly once with command pwd and then report the result."); err != nil {
		t.Fatal(err)
	}

	select {
	case <-server.secondRequestStarted:
	case <-ctx.Done():
		t.Fatalf("second provider request did not start: %v\n%s", ctx.Err(), allGoroutineStacks())
	}

	completed := waitForToolStatus(t, ctx, subscription.Events, "bash", "error")
	var completedMessage application.Message
	if err := json.Unmarshal(completed.Payload, &completedMessage); err != nil {
		t.Fatalf("decode tool.completed payload: %v", err)
	}
	if completedMessage.Tool == nil || completedMessage.Tool.Status != dto.ToolEventError || completedMessage.Content == "" {
		t.Fatalf("unbound bash completion = %#v, want visible terminal error", completedMessage)
	}

	close(server.releaseSecondRequest)
	if err := harness.components.Runtime.Lifecycle.WaitForIdle(ctx); err != nil {
		t.Fatalf("chat did not become idle: %v\n%s", err, allGoroutineStacks())
	}
}

type fullChainHarness struct {
	app        *application.Service
	components componentgraph.Components
	events     *application.EventHub
	// store / workspaces 是组合根的存储面与工作区仓库：**teamwork 编排面**的装配
	// （SetTeamworkBackend 的 PlanStore + KeyFor）要用它们。只读交出，不改 harness 的
	// 既有装配（在 harness 里默认装 teamwork 会改变所有全链路用例的工具面）。
	st         *store.Router
	workspaces *workspacerepo.Repo
	// runtime 是组合根的 seelebridge 实例：让用例能在装配后重新安装权限配置
	// （harness 缺省装 full_access，权限用例要换成 manual 权责配置 + 审批桩）。
	runtime *assemble.Runtime
	// approval 是**生产审批 broker**（与 GUI/TUI 同一个实例）：权限用例可以
	// 通过它对"执行选择页面"做端到端断言（页面是否打开、打开了几次、工具名），
	// 而不是只在工具侧看一个桩被调了几次。
	approval application.ApprovalBroker
}

// productionEnginePortDeps 是台架端口的宿主面依赖，与生产装配根
// （boot/sessiondapp 的 runSessionAssemblyWithScope）同构：历史交接不接，全链路请求
// 就不带 system prompt（事件尾窗里没有 system 行），台架测到的就不是生产的行为。
func productionEnginePortDeps(runtime *assemble.Runtime) host.EnginePortDeps {
	return host.EnginePortDeps{
		PrepareHistory: func(sessionID string, messages []types.Message) {
			runtime.PrepareMainSessionHistory(sessionID, messages)
		},
		ReleaseSessionBundle: runtime.ReleaseSessionBundle,
	}
}

func newFullChainHarness(t *testing.T, AccountsPath, projectRoot string, toolTimeout time.Duration) fullChainHarness {
	return newFullChainHarnessWithProjectBinding(t, AccountsPath, projectRoot, toolTimeout, true)
}

func newUnboundFullChainHarness(t *testing.T, AccountsPath, projectRoot string, toolTimeout time.Duration) fullChainHarness {
	return newFullChainHarnessWithProjectBinding(t, AccountsPath, projectRoot, toolTimeout, false)
}

func newFullChainHarnessWithProjectBinding(t *testing.T, AccountsPath, projectRoot string, toolTimeout time.Duration, bindProject bool) fullChainHarness {
	return newFullChainHarnessWithLimits(t, AccountsPath, projectRoot, toolTimeout, bindProject, limit.Limits{})
}

// fullChainBackendInstaller 是"在 application 之前"注入编排面的钩子。
//
// 为什么顺序本身是契约的一部分：应用的四个**生命周期消费者**在 `wiring.New` 里就把
// 信号口读走了（`consumeAsyncRuns` 读 `AsyncRunEvents()` 与 teammate 作业信号口）。若团队
// 编排面在 `wiring.New` **之后**才注入，消费者读到的是 nil 通道——nil 在 select 里
// 永不触发，"做完自动返回"那条链于是**静默不存在**。组合根的顺序是
// store → SetTeamworkBackend → wiring.New（wiring/bootstrap），测试基座必须同序装配，
// 否则冒烟会把"装配顺序错了"误报成"链子是坏的"。
type fullChainBackendInstaller func(st *boot.Store, workspaces *workspacerepo.Repo, runtime *assemble.Runtime) error

// newFullChainHarnessWithLimits 是同一套装配，只多交出 limits 段：A/B 两臂要求
// 除 limits.async_exec.enabled 外逐字段相同，开关是唯一变量。
//
// installers 按组合根的位置在 store/workspaces 就绪之后、wiring.New 之前逐个执行。
// allowAllToolCalls 把测试基座的权限面设为"整套权限系统关闭 + 一律批准"。
//
// 权限 v2（S2）起判定恒发生在注册表中间件上（声明 + 两旋钮）：基座若只装
// `Mode=full_access` 而没有审批处理器，结构性 AlwaysAsk（`im_send` / `dot_*` 等
// 对外不可逆动作）会落成拒绝——那是产品不变量，不是基座想要的"无权限摩擦"。
// 这些用例验证的是链路/事件/顺序，不是权限；权限行为由 backend/tool/registry 的
// 矩阵用例覆盖。仓储层的真实判定另有 test/real_api_permission_smoke_test.go。
func allowAllToolCalls(runtime *assemble.Runtime) {
	runtime.SetPermissionConfig(toolspermission.PermissionConfig{Mode: toolspermission.ModeFullAccess},
		func(*toolspermission.ApprovalContext) (*toolspermission.ApprovalResponse, error) {
			return &toolspermission.ApprovalResponse{Choice: "allow"}, nil
		})
}

func newFullChainHarnessWithLimits(t *testing.T, AccountsPath, projectRoot string, toolTimeout time.Duration, bindProject bool, limits limit.Limits, installers ...fullChainBackendInstaller) fullChainHarness {
	t.Helper()
	// 装配走生产的 boot.InitPluginSystem（RequirePlugins：零插件显式报错），
	// 所以本基座需要真实 plugins/；克隆缺件是合法状态，走唯一判据显式跳过。
	pluginstest.SkipIfMissing(t)
	runtimeBridge, err := assemble.NewRuntime(assemble.RuntimeConfig{
		AccountsPath:    AccountsPath,
		StorePath:       filepath.Join(projectRoot, "runtime"),
		ToolCallTimeout: toolTimeout,
		Limits:          limits,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(runtimeBridge.Shutdown)
	runtimeBridge.RegisterBuiltins()
	allowAllToolCalls(runtimeBridge)
	if bindProject {
		if err := runtimeBridge.BindProjectRoot(projectRoot); err != nil {
			t.Fatal(err)
		}
	}

	originalStorePath := launchFlags.StorePath
	launchFlags.StorePath = filepath.Join(projectRoot, "sessions")
	t.Cleanup(func() { launchFlags.StorePath = originalStorePath })
	st, err := boot.InitStore(launchFlags.StorePath)
	if err != nil {
		t.Fatal(err)
	}
	// 收尾顺序是契约，但**不在这里注册**：`t.Cleanup` 是 LIFO，而"先停应用 → 有界等静默
	// → 停运行时 → 关仓库"必须整段有序，所以它合成一处、注册在应用建好之后（见本函数
	// 末尾那条 cleanup）。这里只做装配。
	runtimeBridge.AttachHistoryRouter(st.Router)
	// 子代理 / teammate 的**单元记录**持久化：组合根在同一个位置装了它
	// （wiring/bootstrap，紧跟 AttachHistoryRouter）。测试基座缺这一句时
	// `Runtime.teamUnitLedger()` 是 nil，`saveTeamUnitRecord` 直接 return——
	// **记录一律不落盘，恢复链在基座上读的是一个空集**，而所有走 harness 的用例
	// 都跑在这个装配上（2026-10-06 实测：teammate 端到端用例的"单元记录在册"
	// 断言在补上这一句之前恒为空集，冒烟因为读的是**计划**而不是记录，一直没发现）。
	runtimeBridge.SetEventPersister(store.NewEventStore(st.Router).Append)

	skills := boot.InitSkillSystem()
	plugins, _, err := boot.InitPluginSystem(runtimeBridge, skills, launchFlags.PluginsPaths)
	if err != nil {
		t.Fatal(err)
	}
	hooks := assembly.NewToolHookBridge()
	frameworkEngine, err := boot.InitEngine(runtimeBridge, hooks, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := boot.ActivateDefaultPlugin(plugins, frameworkEngine); err != nil {
		t.Fatal(err)
	}
	// 与生产入口同形：先保持冷草稿，首次提交时由工厂按早分配 SID 创建引擎。
	// 预装一个 session 引擎会绕过 materializeDraftSession 的 context-store 挂接，
	// 让 live 测试在“压缩栈未绑定”的测试专用状态里运行。
	appEngine := host.NewEnginePort(nil, func(sessionID string) host.ReactorEngine {
		fresh, createErr := boot.InitEngine(runtimeBridge, hooks, sessionID)
		if createErr != nil {
			return nil
		}
		return fresh
	}, runtimeBridge.Tracer(), productionEnginePortDeps(runtimeBridge))
	workspaces, err := boot.InitWorkspaceRepo(launchFlags.StorePath)
	if err != nil {
		t.Fatal(err)
	}
	// 编排面按组合根的位置注入：**在 wiring.New 之前**（见 fullChainBackendInstaller）。
	for _, install := range installers {
		if install == nil {
			continue
		}
		if err := install(st, workspaces, runtimeBridge); err != nil {
			t.Fatalf("在 application 之前注入编排面失败: %v", err)
		}
	}
	events := event.NewEventHub()
	approval := limitapproval.NewApprovalBroker(events)
	app, err := boot.InitApplication(
		appEngine,
		runtimeBridge,
		plugins,
		boot.InitSessionManager(st.Router, appEngine),
		skills,
		workspaces,
		events,
		approval,
		st.Boards,
		st.RolePermissions,
		st.RoleSessions,
		sessiondapp.NewSessionTaskStateStore(st.TaskStates, workspaces),
		nil,
		launchFlags.StorePath,
	)
	if err != nil {
		t.Fatal(err)
	}
	components := applicationassembly.ComponentsFor(app)
	// Goal 工具族（goal_begin/update/status/done）：与生产组合根同序，在 Application
	// 装配后登记。缺这一句时 goal_* 计划面的可见性门禁（GoalActive）永远打不开，
	// 冒烟里会表现为"teamwork 已装配但 team_plan 不可见"。
	boot.RegisterGoalTools(runtimeBridge, components.Admin.Goal)
	// 回读类工具（read_tool_result / read_compressed_turn / search_history /
	// compact_context）在生产里由 main.run() 经 boot.RegisterContextReadTools 登记。
	// 测试装配必须同等登记：否则模型收到「超限输入已外置，请用 read_tool_result
	// 回读」的告示却根本没有这个工具，只能退回 bash/computer_screenshot 去找
	// 内容——用例测到的行为与产品不一致（冒烟里模型把截图当回读入口就是这么来的）。
	boot.RegisterContextReadTools(runtimeBridge, app)
	// 周期提示词任务的执行器：与组合根同一份（boot.ScheduledPromptExecutor）。
	// 缺这一句时 scheduler 的 executor 是 nil，prompt 任务**根本创建不出来**
	// （"提示词任务执行器未装配"），冒烟会把装配缺口误报成链子坏了。
	runtimeBridge.SetScheduledPromptExecutor(boot.ScheduledPromptExecutor(app))
	// 与生产组合根同序：执行器之后接状态 observer，再恢复已落盘任务。缺 observer 时
	// ticker 即使跑了，面板 Snapshot 也停在 pending；这正是 scheduled live 冒烟的首个断点。
	runtimeBridge.SetSchedulerObserver(components.Runtime.Runtime.Refresh)
	if _, _, restoreErr := runtimeBridge.RestoreScheduledTasks(); restoreErr != nil {
		t.Fatalf("定时任务恢复失败: %v", restoreErr)
	}
	// 收尾顺序是契约（`t.Cleanup` LIFO ⇒ 后注册的先跑），这里合成一处，不靠注册先后：
	//
	//  1. lifecycle.Shutdown()：取消/收口在飞的回合与派发（它也停掉"驱逐"派发）；
	//  2. 有界等静默：驱逐/释放是**异步**的，`Shutdown` 返回不等于它已经落完；这几秒
	//     之内落下来的会话快照还找得到仓库；
	//  3. `runtimeBridge.Shutdown()`：停引擎与写手；
	//  4. `st.Close()`：最后关仓库。
	//
	// 不这么排的结果（真实故障）：快照 flush 撞上已关闭仓库（`session storage:
	// repository is closed`），异步写手随后又在 `t.TempDir()` 清理时落文件——Linux CI
	// 上表现成 `TempDir RemoveAll cleanup: unlinkat …: directory not empty`
	// （`TestSwitchToIdleThirdBlocksWhileAliasEngineSessionRuns`，`-race` 下稳定复现）。
	t.Cleanup(func() {
		components.Runtime.Lifecycle.Shutdown()
		if ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second); cancel != nil {
			_ = components.Runtime.Lifecycle.WaitForIdle(ctx)
			cancel()
		}
		runtimeBridge.Shutdown()
		_ = st.Close()
	})
	hooks.Bind(app)
	return fullChainHarness{
		app: app, components: components,
		events: events, runtime: runtimeBridge, approval: approval,
		st: st.Router, workspaces: workspaces,
	}
}

type bashToolChainServer struct {
	*httptest.Server
	mu                   sync.Mutex
	requests             int
	secondRequestStarted chan struct{}
	releaseSecondRequest chan struct{}
	expectedToolResult   string
}

func newBashToolChainServer(t *testing.T) *bashToolChainServer {
	t.Helper()
	server := &bashToolChainServer{
		secondRequestStarted: make(chan struct{}),
		releaseSecondRequest: make(chan struct{}),
		expectedToolResult:   "exit_code",
	}
	server.Server = httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		server.serve(t, writer, request)
	}))
	return server
}

func (server *bashToolChainServer) serve(t *testing.T, writer http.ResponseWriter, request *http.Request) {
	t.Helper()
	defer request.Body.Close()
	var payload struct {
		Stream   bool `json:"stream"`
		Messages []struct {
			Role       string `json:"role"`
			Content    any    `json:"content"`
			ToolCallID string `json:"tool_call_id"`
		} `json:"messages"`
	}
	if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
		http.Error(writer, err.Error(), http.StatusBadRequest)
		return
	}
	if !payload.Stream {
		http.Error(writer, "expected streaming request", http.StatusBadRequest)
		return
	}

	server.mu.Lock()
	server.requests++
	requestNumber := server.requests
	server.mu.Unlock()
	writer.Header().Set("Content-Type", "text/event-stream")
	flusher, ok := writer.(http.Flusher)
	if !ok {
		http.Error(writer, "streaming unsupported", http.StatusInternalServerError)
		return
	}

	if requestNumber == 1 {
		writeSSE(t, writer, flusher, map[string]any{
			"choices": []any{map[string]any{
				"index":         0,
				"delta":         map[string]any{"reasoning_content": "checking project cwd"},
				"finish_reason": nil,
			}},
		})
		writeSSE(t, writer, flusher, map[string]any{
			"choices": []any{map[string]any{
				"index": 0,
				"delta": map[string]any{
					"tool_calls": []any{map[string]any{
						"index": 0,
						"id":    "call-bash-1",
						"type":  "function",
						"function": map[string]any{
							"name":      "bash",
							"arguments": `{"command":"pwd"}`,
						},
					}},
				},
				"finish_reason": nil,
			}},
		})
		fmt.Fprint(writer, "data: [DONE]\n\n")
		flusher.Flush()
		return
	}

	if requestNumber == 2 {
		if !providerMessagesContainToolResult(payload.Messages, "call-bash-1", server.expectedToolResult) {
			http.Error(writer, "second provider request did not contain the bash tool result", http.StatusBadRequest)
			return
		}
		close(server.secondRequestStarted)
		select {
		case <-server.releaseSecondRequest:
		case <-request.Context().Done():
			return
		}
		writeSSE(t, writer, flusher, map[string]any{
			"choices": []any{map[string]any{
				"index":         0,
				"delta":         map[string]any{"content": "BASH_CHAIN_OK"},
				"finish_reason": "stop",
			}},
		})
		fmt.Fprint(writer, "data: [DONE]\n\n")
		flusher.Flush()
		return
	}

	http.Error(writer, fmt.Sprintf("unexpected provider request %d", requestNumber), http.StatusBadRequest)
}

func writeSSE(t *testing.T, writer http.ResponseWriter, flusher http.Flusher, payload any) {
	t.Helper()
	data, err := json.Marshal(payload)
	if err != nil {
		t.Error(err)
		return
	}
	fmt.Fprintf(writer, "data: %s\n\n", data)
	flusher.Flush()
}

func waitForToolCompleted(t *testing.T, ctx context.Context, events <-chan application.Event, name string) application.Event {
	return waitForToolStatus(t, ctx, events, name, "success")
}

func waitForToolStatus(t *testing.T, ctx context.Context, events <-chan application.Event, name, status string) application.Event {
	t.Helper()
	for {
		select {
		case event, ok := <-events:
			if !ok {
				t.Fatal("application event subscription closed before tool completion")
			}
			if event.Kind != application.EventToolCompleted {
				continue
			}
			var message application.Message
			if err := json.Unmarshal(event.Payload, &message); err != nil {
				t.Fatalf("decode tool.completed message: %v", err)
			}
			if message.Tool != nil && message.Tool.Name == name && message.Tool.Status.String() == status {
				return event
			}
		case <-ctx.Done():
			t.Fatalf("tool.completed(%s) not observed: %v\n%s", name, ctx.Err(), allGoroutineStacks())
		}
	}
}

func allGoroutineStacks() string {
	buffer := make([]byte, 1<<20)
	return string(buffer[:runtime.Stack(buffer, true)])
}

func providerMessagesContainToolResult(messages []struct {
	Role       string `json:"role"`
	Content    any    `json:"content"`
	ToolCallID string `json:"tool_call_id"`
}, toolCallID, contentPart string) bool {
	for _, message := range messages {
		content, _ := message.Content.(string)
		if message.Role == "tool" && message.ToolCallID == toolCallID && strings.Contains(content, contentPart) {
			return true
		}
	}
	return false
}

func conversationContainsAssistant(messages []application.Message, content string) bool {
	for _, message := range messages {
		if message.Role == "assistant" && strings.Contains(message.Content, content) {
			return true
		}
	}
	return false
}
