package headless

// headless.go 承载桌面 GUI 的“headless 冒烟接口”（headlessUI 设计）：
// 真实 GUI 进程内打开一个仅绑定 127.0.0.1 的本地控制面，让外部驱动像
// 前端一样调用 Bridge 同源能力（Snapshot/Submit/ResumeSession/
// BeginNewSession/PerfStats…），并订阅全量会话事件流做时间线/热力分析。
//
// 定位与边界：
//   - 默认关闭：只有显式设置 SEELEX_HEADLESS_PORT 才启动（开发/冒烟用，
//     生产双击启动不受影响）；只监听回环地址，不对外网开放。
//   - 能力面 = 本包 `dependencies.go` 声明的按 owner 切分的窄端口，由
//     `wiring/bootstrap` 装配（不新增业务状态机）；真实工作仍全部经
//     owner 用例执行，控制面只做参数解码与分派。
//   - /events 订阅全局事件流（含所有会话），冒烟驱动据此记录事件到达
//     时刻/速率，与 /rpc 的调用耗时共同构成“热力时间消耗”数据面。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	goaldomain "github.com/RedHuang-0622/seelex/kernel/goal"
)

// headlessEnvPort 是启用 headless 冒烟接口的环境变量（回环端口号）。
const headlessEnvPort = "SEELEX_HEADLESS_PORT"

// headlessEventBuffer 是事件流订阅缓冲（全量会话事件可能较密；溢出时 hub
// 会以 resync.required 全局事件兜底，驱动应按快照重拉处理）。
const headlessEventBuffer = 4096

// Server 是 headless 冒烟接口的 HTTP 服务（单进程内绑定）。
type Server struct {
	deps Dependencies
	srv  *http.Server
}

// NewServer 构造一个尚未 Serve 的控制面（测试可直接在回环监听器上起它）。
func NewServer(deps Dependencies) *Server { return &Server{deps: deps} }

// Shutdown 关闭底层 HTTP 服务（未 Serve 时为空操作）。
func (server *Server) Shutdown(ctx context.Context) error {
	if server == nil || server.srv == nil {
		return nil
	}
	return server.srv.Shutdown(ctx)
}

// RunHeadless 是 headless 控制面的独立入口（调试/冒烟用，不启动桌面窗口）：
// 与 GUI 进程内装配一致地启动回环 RPC + 事件流，但不依赖 WebView2/Wails。
// 未设置 SEELEX_HEADLESS_PORT 时返回可读错误；启动后阻塞到进程收到中断或
// 终止信号（外部驱动结束后 kill 进程即可）。
func Run(deps Dependencies) error {
	port := strings.TrimSpace(os.Getenv(headlessEnvPort))
	if port == "" {
		return fmt.Errorf("headless 调试入口需要 %s=<端口>（例如 SEELEX_HEADLESS_PORT=39123）", headlessEnvPort)
	}
	stop, err := StartIfRequested(deps)
	if err != nil {
		return err
	}
	defer stop()
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	<-signals
	return nil
}

// StartIfRequested 在设置 SEELEX_HEADLESS_PORT 时启动回环控制面；
// 未设置时返回空操作（生产双击路径零成本）。
func StartIfRequested(deps Dependencies) (func(), error) {
	port := strings.TrimSpace(os.Getenv(headlessEnvPort))
	if port == "" {
		return func() {}, nil
	}
	if _, err := strconv.Atoi(port); err != nil {
		return nil, fmt.Errorf("headless %s 必须是端口号，得到 %q", headlessEnvPort, port)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:"+port)
	if err != nil {
		return nil, fmt.Errorf("headless 接口监听失败: %w", err)
	}
	server := NewServer(deps)
	go func() { _ = server.Serve(listener) }()
	stop := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = server.srv.Shutdown(ctx)
	}
	return stop, nil
}

// Serve 在给定监听器上提供 headless 冒烟接口（/healthz、/rpc、/events）。
func (server *Server) Serve(listener net.Listener) error {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", server.serveHealth)
	mux.HandleFunc("/rpc", server.serveRPC)
	mux.HandleFunc("/events", server.serveEvents)
	server.srv = &http.Server{Handler: mux}
	return server.srv.Serve(listener)
}

func (server *Server) serveHealth(writer http.ResponseWriter, _ *http.Request) {
	writer.Header().Set("Content-Type", "application/json")
	_, _ = writer.Write([]byte(`{"ok":true}`))
}

// Request 是 /rpc 的入参形状：method + 位置参数数组（与 Bridge 方法签名
// 一一对应，减少驱动层的参数名转换）。
type Request struct {
	Method string            `json:"method"`
	Args   []json.RawMessage `json:"args"`
}

type Response struct {
	OK     bool   `json:"ok"`
	Result any    `json:"result,omitempty"`
	Error  string `json:"error,omitempty"`
}

func (server *Server) serveRPC(writer http.ResponseWriter, request *http.Request) {
	writer.Header().Set("Content-Type", "application/json")
	var payload Request
	if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
		writeRPCError(writer, fmt.Sprintf("decode rpc: %v", err))
		return
	}
	result, err := server.dispatch(payload.Method, payload.Args)
	if err != nil {
		writeRPCError(writer, err.Error())
		return
	}
	_ = json.NewEncoder(writer).Encode(Response{OK: true, Result: result})
}

func writeRPCError(writer http.ResponseWriter, message string) {
	_ = json.NewEncoder(writer).Encode(Response{OK: false, Error: message})
}

// dispatch 把冒烟驱动的方法调用映射到装配表交出的 owner 端口。
// RPC 方法名是对外契约（保持不变）；右值一律使用 owner 的方法名。
// 新增 GUI 命令时在这里补一行即可；命令本身仍走 owner 用例。
func (server *Server) dispatch(method string, args []json.RawMessage) (any, error) {
	if strings.HasPrefix(method, "goal.") {
		return server.dispatchGoal(method, args)
	}
	if strings.HasPrefix(method, "role.") {
		return server.dispatchRole(method, args)
	}
	if strings.HasPrefix(method, "schedule.") {
		return server.dispatchSchedule(method, args)
	}
	if strings.HasPrefix(method, "subagent.") {
		return server.dispatchSubagent(method, args)
	}
	stringArg := func(index int, name string) (string, error) {
		if index >= len(args) {
			return "", fmt.Errorf("%s 缺少参数 %s", method, name)
		}
		var value string
		if err := json.Unmarshal(args[index], &value); err != nil {
			return "", fmt.Errorf("%s 参数 %s 必须是字符串: %v", method, name, err)
		}
		return value, nil
	}
	intArg := func(index int, name string) (int, error) {
		if index >= len(args) {
			return 0, nil
		}
		var value int
		if err := json.Unmarshal(args[index], &value); err != nil {
			return 0, fmt.Errorf("%s 参数 %s 必须是整数: %v", method, name, err)
		}
		return value, nil
	}
	boolArg := func(index int, name string) (bool, error) {
		if index >= len(args) {
			return false, fmt.Errorf("%s 缺少参数 %s", method, name)
		}
		var value bool
		if err := json.Unmarshal(args[index], &value); err != nil {
			return false, fmt.Errorf("%s 参数 %s 必须是布尔: %v", method, name, err)
		}
		return value, nil
	}

	switch method {
	case "Snapshot":
		return server.deps.Snapshot.Snapshot()
	case "PerfStats":
		return server.deps.Perf.PerfStats()
	case "ToolRecordBoard":
		return server.deps.ToolRecords.Board(), nil
	case "SetToolRecordEnabled":
		enabled, err := boolArg(0, "enabled")
		if err != nil {
			return nil, err
		}
		applied, err := server.deps.ToolRecords.SetEnabled(enabled)
		if err != nil {
			return nil, err
		}
		return map[string]any{"enabled": applied}, nil
	case "BeginNewSession":
		return nil, server.deps.Draft.Begin()
	case "Submit":
		text, err := stringArg(0, "text")
		if err != nil {
			return nil, err
		}
		return nil, server.deps.Submission.Submit(context.Background(), text)
	case "ResumeSession":
		sessionID, err := stringArg(0, "sessionID")
		if err != nil {
			return nil, err
		}
		return nil, server.deps.Resume.Resume(sessionID)
	case "ForkSessionLatest":
		parentID, err := stringArg(0, "parentID")
		if err != nil {
			return nil, err
		}
		return server.deps.Fork.ForkLatest(parentID)
	case "CancelChat":
		requestID, err := stringArg(0, "requestID")
		if err != nil {
			return nil, err
		}
		return server.deps.Turn.CancelChat(requestID)
	case "LoadMoreHistory":
		limit, err := intArg(0, "limit")
		if err != nil {
			return nil, err
		}
		return nil, server.deps.History.LoadMoreHistory(limit)
	case "LoadLatestHistory":
		return nil, server.deps.History.LoadLatestHistory()
	case "CreateWorkspace":
		name, err := stringArg(0, "name")
		if err != nil {
			return nil, err
		}
		rootPath, err := stringArg(1, "rootPath")
		if err != nil {
			return nil, err
		}
		gitRemote, err := stringArg(2, "gitRemote")
		if err != nil {
			return nil, err
		}
		return nil, server.deps.Workspace.CreateWorkspace(name, rootPath, gitRemote)
	case "BindWorkspace":
		workspaceID, err := stringArg(0, "workspaceID")
		if err != nil {
			return nil, err
		}
		return nil, server.deps.Workspace.BindWorkspace(workspaceID)
	case "UnbindWorkspace":
		if err := server.deps.Workspace.UnbindWorkspace(); err != nil {
			return nil, err
		}
		return map[string]any{"ok": true}, nil
	case "WorkspaceGitRepos":
		if server.deps.WorkspaceRead == nil {
			return nil, errors.New("headless: workspace.read 未接线")
		}
		return server.deps.WorkspaceRead.WorkspaceGitRepos(context.Background())
	case "WorkspaceGitLog":
		repo, err := stringArg(0, "repo")
		if err != nil {
			return nil, err
		}
		limit, err := intArg(1, "limit")
		if err != nil {
			return nil, err
		}
		if server.deps.WorkspaceRead == nil {
			return nil, errors.New("headless: workspace.read 未接线")
		}
		return server.deps.WorkspaceRead.GitLog(context.Background(), repo, limit)
	case "WorkspaceChanges":
		repo, err := stringArg(0, "repo")
		if err != nil {
			return nil, err
		}
		limit, err := intArg(1, "limit")
		if err != nil {
			return nil, err
		}
		if server.deps.WorkspaceRead == nil {
			return nil, errors.New("headless: workspace.read 未接线")
		}
		return server.deps.WorkspaceRead.WorkspaceChanges(context.Background(), repo, limit)
	case "WorkspaceCommitDetail":
		repo, err := stringArg(0, "repo")
		if err != nil {
			return nil, err
		}
		hash, err := stringArg(1, "hash")
		if err != nil {
			return nil, err
		}
		limit, err := intArg(2, "limit")
		if err != nil {
			return nil, err
		}
		if server.deps.WorkspaceRead == nil {
			return nil, errors.New("headless: workspace.read 未接线")
		}
		return server.deps.WorkspaceRead.WorkspaceCommitDetail(context.Background(), repo, hash, limit)
	case "WorkspaceCommitFileContent":
		repo, err := stringArg(0, "repo")
		if err != nil {
			return nil, err
		}
		hash, err := stringArg(1, "hash")
		if err != nil {
			return nil, err
		}
		relPath, err := stringArg(2, "relPath")
		if err != nil {
			return nil, err
		}
		limit, err := intArg(3, "limit")
		if err != nil {
			return nil, err
		}
		if server.deps.WorkspaceRead == nil {
			return nil, errors.New("headless: workspace.read 未接线")
		}
		return server.deps.WorkspaceRead.WorkspaceCommitFileContent(context.Background(), repo, hash, relPath, int64(limit))
	case "WorkspaceTree":
		relPath, err := stringArg(0, "relPath")
		if err != nil {
			return nil, err
		}
		depth, err := intArg(1, "depth")
		if err != nil {
			return nil, err
		}
		if server.deps.WorkspaceRead == nil {
			return nil, errors.New("headless: workspace.read 未接线")
		}
		return server.deps.WorkspaceRead.WorkspaceTree(context.Background(), relPath, depth)
	case "WorkspaceFileContent":
		relPath, err := stringArg(0, "relPath")
		if err != nil {
			return nil, err
		}
		limit, err := intArg(1, "limit")
		if err != nil {
			return nil, err
		}
		if server.deps.WorkspaceRead == nil {
			return nil, errors.New("headless: workspace.read 未接线")
		}
		return server.deps.WorkspaceRead.WorkspaceFileContent(context.Background(), relPath, int64(limit))
	case "ListScheduledTasks":
		if server.deps.Scheduled == nil {
			return nil, errors.New("headless: scheduled task 面未接线")
		}
		return server.deps.Scheduled.ListScheduledTasks(context.Background())
	case "ScheduleTask":
		if len(args) < 1 {
			return nil, errors.New("ScheduleTask 缺少 spec")
		}
		var spec dto.ScheduledTaskSpec
		if err := json.Unmarshal(args[0], &spec); err != nil {
			return nil, fmt.Errorf("ScheduleTask spec 无效: %w", err)
		}
		if server.deps.Scheduled == nil {
			return nil, errors.New("headless: scheduled task 面未接线")
		}
		return server.deps.Scheduled.ScheduleTask(context.Background(), spec)
	case "UpdateScheduledTask":
		id, err := stringArg(0, "id")
		if err != nil {
			return nil, err
		}
		if len(args) < 2 {
			return nil, errors.New("UpdateScheduledTask 缺少 spec")
		}
		var spec dto.ScheduledTaskSpec
		if err := json.Unmarshal(args[1], &spec); err != nil {
			return nil, fmt.Errorf("UpdateScheduledTask spec 无效: %w", err)
		}
		if server.deps.Scheduled == nil {
			return nil, errors.New("headless: scheduled task 面未接线")
		}
		return server.deps.Scheduled.UpdateScheduledTask(context.Background(), id, spec)
	case "CancelScheduledTask":
		id, err := stringArg(0, "id")
		if err != nil {
			return nil, err
		}
		if server.deps.Scheduled == nil {
			return nil, errors.New("headless: scheduled task 面未接线")
		}
		return nil, server.deps.Scheduled.CancelScheduledTask(context.Background(), id)
	case "WaitIdle":
		// 异步冒烟驱动在 Submit 后等待全部已接受 chat 收敛（0/缺参回退
		// 5 分钟默认护栏，避免控制面调用永久悬挂）。
		timeoutSeconds, err := intArg(0, "timeoutSeconds")
		if err != nil {
			return nil, err
		}
		ctx, cancel := waitContext(timeoutSeconds, 5*time.Minute)
		defer cancel()
		if err := server.deps.Turn.WaitForIdle(ctx); err != nil {
			return nil, fmt.Errorf("%s 等待空闲失败: %w", method, err)
		}
		return map[string]any{"ok": true}, nil
	case "WaitCatalogRefresh":
		// 命令（BeginNewSession/ResumeSession/ForkSessionLatest）后等待会话
		// 目录 worker 覆盖本次变更再读 ListSessions，避免读到旧目录。
		timeoutSeconds, err := intArg(0, "timeoutSeconds")
		if err != nil {
			return nil, err
		}
		ctx, cancel := waitContext(timeoutSeconds, 15*time.Second)
		defer cancel()
		if err := server.deps.Catalog.WaitCatalogRefresh(ctx); err != nil {
			return nil, fmt.Errorf("%s 等待目录收敛失败: %w", method, err)
		}
		return map[string]any{"ok": true}, nil
	case "ResolveInteraction":
		id, err := stringArg(0, "id")
		if err != nil {
			return nil, err
		}
		optionID, err := stringArg(1, "optionID")
		if err != nil {
			return nil, err
		}
		return nil, server.deps.Interaction.Resolve(context.Background(), id, optionID)
	case "SetPermissionProfile":
		profile, err := stringArg(0, "profile")
		if err != nil {
			return nil, err
		}
		return server.deps.Policy.SetPermissionProfile(profile)
	case "SetAllowDesktop":
		allow, err := boolArg(0, "on")
		if err != nil {
			return nil, err
		}
		return server.deps.Policy.SetAllowDesktop(allow)
	case "SwitchPlugin":
		name, err := stringArg(0, "name")
		if err != nil {
			return nil, err
		}
		if err := server.deps.Policy.SwitchPlugin(context.Background(), name); err != nil {
			return nil, err
		}
		return map[string]any{"ok": true}, nil
	case "ListSessions":
		return server.deps.Catalog.ListSessions(), nil
	case "SnapshotOf":
		sessionID, err := stringArg(0, "sessionID")
		if err != nil {
			return nil, err
		}
		return server.deps.Catalog.SnapshotOf(sessionID)
	}
	return nil, fmt.Errorf("未知 headless 方法: %s", method)
}

type roleCreateRequest struct {
	MainSessionID string `json:"main_session_id"`
	RoleName      string `json:"role_name"`
	RoleSessionID string `json:"role_session_id"`
	JoinSeqID     uint64 `json:"join_seq_id,omitempty"`
}

type roleDraftRequest struct {
	MainSessionID string             `json:"main_session_id"`
	RoleName      string             `json:"role_name"`
	RoleSessionID string             `json:"role_session_id"`
	Rows          []dto.RoleDraftRow `json:"rows,omitempty"`
	Order         []string           `json:"order,omitempty"`
	Budget        int                `json:"budget,omitempty"`
	K             int                `json:"k,omitempty"`
}

type roleBackupRequest struct {
	MainSessionID string        `json:"main_session_id"`
	RoleName      string        `json:"role_name"`
	RoleSessionID string        `json:"role_session_id"`
	Rows          []dto.RoleRow `json:"rows,omitempty"`
}

type roleOrderRequest struct {
	SessionID   string   `json:"session_id"`
	OrderPolicy string   `json:"order_policy"`
	OrderRoles  []string `json:"order_roles,omitempty"`
}

type roleLifecycleRequest struct {
	MainSessionID string               `json:"main_session_id"`
	RoleName      string               `json:"role_name"`
	RoleSessionID string               `json:"role_session_id"`
	JoinSeqID     uint64               `json:"join_seq_id,omitempty"`
	CompactRef    *dto.CompactFrameRef `json:"compact_ref,omitempty"`
}

type scheduleRPCRequest struct {
	SessionID string                   `json:"session_id"`
	Payload   dto.ScheduleEventPayload `json:"payload"`
}

func decodeHeadlessObject(method string, args []json.RawMessage, destination any) error {
	if len(args) == 0 {
		return fmt.Errorf("%s 缺少参数对象", method)
	}
	if err := json.Unmarshal(args[0], destination); err != nil {
		return fmt.Errorf("%s 参数解码失败: %w", method, err)
	}
	return nil
}

func (server *Server) dispatchRole(method string, args []json.RawMessage) (any, error) {
	roles := server.deps.Roles
	switch method {
	case "role.create":
		var request roleCreateRequest
		if err := decodeHeadlessObject(method, args, &request); err != nil {
			return nil, err
		}
		return roles.CreateRoleSession(request.MainSessionID, request.RoleName, request.RoleSessionID, request.JoinSeqID)
	case "role.append_draft":
		var request roleDraftRequest
		if err := decodeHeadlessObject(method, args, &request); err != nil {
			return nil, err
		}
		return nil, roles.AppendRoleDraft(request.MainSessionID, request.RoleName, request.RoleSessionID, request.Rows)
	case "role.read_draft":
		var request roleDraftRequest
		if err := decodeHeadlessObject(method, args, &request); err != nil {
			return nil, err
		}
		return roles.ReadRoleDraft(request.MainSessionID, request.RoleName, request.RoleSessionID)
	case "role.sync_draft":
		var request roleDraftRequest
		if err := decodeHeadlessObject(method, args, &request); err != nil {
			return nil, err
		}
		return roles.SyncRoleDraft(request.MainSessionID, request.RoleName, request.RoleSessionID, request.Order)
	case "role.append_backup":
		var request roleBackupRequest
		if err := decodeHeadlessObject(method, args, &request); err != nil {
			return nil, err
		}
		return nil, roles.AppendRoleSessionRows(request.MainSessionID, request.RoleName, request.RoleSessionID, request.Rows)
	case "role.read_backup":
		var request roleBackupRequest
		if err := decodeHeadlessObject(method, args, &request); err != nil {
			return nil, err
		}
		return roles.ReadRoleSessionRows(request.MainSessionID, request.RoleName, request.RoleSessionID)
	case "role.snapshot":
		var request roleDraftRequest
		if err := decodeHeadlessObject(method, args, &request); err != nil {
			return nil, err
		}
		return roles.RoleSnapshot(request.MainSessionID, request.RoleName, request.RoleSessionID)
	case "role.wire":
		var request roleDraftRequest
		if err := decodeHeadlessObject(method, args, &request); err != nil {
			return nil, err
		}
		return roles.AssembleRoleWire(request.MainSessionID, request.RoleName, request.RoleSessionID, request.Budget, request.K)
	case "role.list":
		var request roleCreateRequest
		if err := decodeHeadlessObject(method, args, &request); err != nil {
			return nil, err
		}
		return roles.ListRoleSessions(request.MainSessionID)
	case "role.set_order":
		var request roleOrderRequest
		if err := decodeHeadlessObject(method, args, &request); err != nil {
			return nil, err
		}
		return nil, roles.SetLifecycleOrder(request.SessionID, request.OrderPolicy, request.OrderRoles)
	case "role.set_lifecycle":
		var request roleLifecycleRequest
		if err := decodeHeadlessObject(method, args, &request); err != nil {
			return nil, err
		}
		return nil, roles.SetRoleLifecycle(request.MainSessionID, request.RoleName, request.RoleSessionID, request.JoinSeqID, request.CompactRef)
	default:
		return nil, fmt.Errorf("未知 role headless 方法: %s", method)
	}
}

func (server *Server) dispatchSchedule(method string, args []json.RawMessage) (any, error) {
	roles := server.deps.Roles
	var request scheduleRPCRequest
	if err := decodeHeadlessObject(method, args, &request); err != nil {
		return nil, err
	}
	switch method {
	case "schedule.register":
		return nil, roles.ScheduleRegister(request.SessionID, request.Payload)
	case "schedule.cancel":
		return nil, roles.ScheduleCancel(request.SessionID, request.Payload)
	case "schedule.fire":
		return nil, roles.ScheduleFire(request.SessionID, request.Payload)
	default:
		return nil, fmt.Errorf("未知 schedule headless 方法: %s", method)
	}
}

// dispatchGoal 把 goal.<method> 透传到 goal owner（当前视图会话）。
func (server *Server) dispatchGoal(method string, args []json.RawMessage) (any, error) {
	goal := server.deps.Goal
	snapshot, err := server.deps.Snapshot.Snapshot()
	if err != nil {
		return nil, fmt.Errorf("goal.%s 读取视图会话失败: %w", method, err)
	}
	sessionID := snapshot.Session.ID
	ctx := context.Background()
	decodeArg := func(destination any) error {
		if len(args) == 0 {
			return nil
		}
		return json.Unmarshal(args[0], destination)
	}
	switch method {
	case "goal.begin":
		var request goaldomain.BeginRequest
		if err := decodeArg(&request); err != nil {
			return nil, fmt.Errorf("%s 参数解码失败: %w", method, err)
		}
		return goal.BeginFor(ctx, sessionID, request)
	case "goal.update":
		var request goaldomain.UpdateRequest
		if err := decodeArg(&request); err != nil {
			return nil, fmt.Errorf("%s 参数解码失败: %w", method, err)
		}
		return goal.UpdateFor(ctx, sessionID, request)
	case "goal.done":
		var request goaldomain.FinishRequest
		if err := decodeArg(&request); err != nil {
			return nil, fmt.Errorf("%s 参数解码失败: %w", method, err)
		}
		return goal.DoneFor(ctx, sessionID, request, false)
	case "goal.pause":
		// pull 通道的 ⏸：只写暂停位（不打断在飞的回合），返回写位之后的生效判据视图。
		// 失败（无 active goal / 能力未装配 / 该目标自己关掉了续跑）一律上抛，
		// 不返回"看起来成功"的视图（contract.RPCGoalPause 的失败口径）。
		if err := goal.GoalPauseFor(ctx, sessionID); err != nil {
			return nil, err
		}
		return goalContinuationControl(goal.GovernanceViewFor(sessionID)), nil
	case "goal.continue":
		// pull 通道的清位：只把层二清回 continue（不立即起回合）。
		if err := goal.GoalContinueFor(ctx, sessionID); err != nil {
			return nil, err
		}
		return goalContinuationControl(goal.GovernanceViewFor(sessionID)), nil
	case "goal.status":
		return goal.StatusFor(sessionID)
	case "goal.gov_snapshot":
		// 只读观察面（A09，2026-10-15）：返回当前视图会话的 GoalGovernanceView 投影
		// （活动栈 / 状态 / 里程碑步骤），**不推进轮次、不改任何事实**——它是诊断与
		// GUI 观察面，不是席位控制面。
		//
		// 旧控制面 `goal.gov_next` / `goal.gov_break` 已随 2026-10-03 阶段三 W3 的
		// 席位轮转退场：两个方法名落到 default 分支，按"未知 goal headless 方法"
		// 拒绝。保留被拒断言（headless_goal_test.go）作无回归 guard，待 headless
		// API 版本治理时再统一处理。
		return goal.GovernanceViewFor(sessionID), nil
	default:
		return nil, fmt.Errorf("未知 goal headless 方法: %s", method)
	}
}

// goalContinuationControl 取治理视图里**栈顶那一帧**的按钮判据（写位之后的生效视图）。
//
// 为什么是栈顶帧：`goal.pause` / `goal.continue` 路由到当前会话的 active goal（入参
// 不接受 goal_id，见 contract.RPCGoalPause），栈顶帧就是它。取不到就返回 nil ——
// 与"这一帧没有可算的按钮"（frame.continuation 为 nil）同一口径，不编一个假视图。
func goalContinuationControl(view *dto.GoalGovernanceView) *dto.GoalContinuationControlView {
	if view == nil || len(view.Stack) == 0 {
		return nil
	}
	return view.Stack[len(view.Stack)-1].Continuation
}

// waitContext 为异步等待类 RPC 构造带护栏的 context：显式 timeoutSeconds
// 为正时按秒生效，否则回退 fallback（保证缺参/0 也不会无限悬挂）。
func waitContext(timeoutSeconds int, fallback time.Duration) (context.Context, context.CancelFunc) {
	if timeoutSeconds > 0 {
		return context.WithTimeout(context.Background(), time.Duration(timeoutSeconds)*time.Second)
	}
	return context.WithTimeout(context.Background(), fallback)
}

// serveEvents 以 SSE 方式推送全量会话事件（含 payload 体积与到达时刻由
// 驱动侧打点）。事件行只带公开元数据，不携带会话正文，避免把完整对话内容
// 重复流过冒烟通道。
func (server *Server) serveEvents(writer http.ResponseWriter, request *http.Request) {
	flusher, ok := writer.(http.Flusher)
	if !ok {
		http.Error(writer, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	// 先订阅、再冲刷响应头：客户端一旦看到 `: connected` 就会认为流已建立并
	// 立刻开始发事件；若订阅晚于首次 flush，这中间发布的事件会直接丢掉，
	// 订阅方要等到下一次事件（或 15s 心跳）才知道——驱动侧表现为"读事件超时"
	// （2026-09-11 偶发：TestHeadlessEventsStream 约 2% 概率卡满 5s 超时）。
	subscription, err := subscribeHeadlessEvents(request.Context(), server.deps.Events, headlessEventBuffer)
	if err != nil {
		http.Error(writer, err.Error(), http.StatusBadGateway)
		return
	}
	defer subscription.Close()
	writer.Header().Set("Content-Type", "text/event-stream")
	writer.Header().Set("Cache-Control", "no-cache")
	writer.Header().Set("Connection", "keep-alive")
	writer.WriteHeader(http.StatusOK)
	// 立即冲刷首包，让客户端拿到 SSE 响应头（否则无事件期间连接不建链）。
	_, _ = fmt.Fprint(writer, ": connected\n\n")
	flusher.Flush()

	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()
	for {
		select {
		case <-request.Context().Done():
			return
		case <-heartbeat.C:
			if _, writeErr := fmt.Fprint(writer, ": ping\n\n"); writeErr != nil {
				return
			}
			flusher.Flush()
		case item, open := <-subscription.Events:
			if !open {
				return
			}
			line, marshalErr := json.Marshal(map[string]any{
				"delivery_seq":  item.DeliverySeq,
				"kind":          string(item.Kind),
				"session_id":    item.SessionID,
				"request_id":    item.RequestID,
				"revision":      item.Revision,
				"payload_bytes": len(item.Payload),
			})
			if marshalErr != nil {
				continue
			}
			if _, writeErr := fmt.Fprintf(writer, "data: %s\n\n", line); writeErr != nil {
				return
			}
			flusher.Flush()
		}
	}
}

// subscribeHeadlessEvents 优先使用可返回注册错误的上下文订阅；mono owner 仍是
// 旧的 Subscribe(buffer) 形状，因此保留一层零判据兼容，且只在这里收口。
func subscribeHeadlessEvents(ctx context.Context, events ViewEvents, buffer int) (EventSubscription, error) {
	if contextual, ok := events.(contextualEvents); ok {
		return contextual.SubscribeContext(ctx, buffer)
	}
	legacy := events.Subscribe(buffer)
	return EventSubscription{Events: legacy.Events, close: legacy.Close}, nil
}
