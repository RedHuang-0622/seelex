package sessiondapp

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/backend/limit/approval"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/internal/pluginstest"
	"github.com/RedHuang-0622/seelex/middle/protocol/model"
	storedot "github.com/RedHuang-0622/seelex/store/dot"
)

// TestDotMasteragentRealAPIE2E 是 Dot masteragent（--role=dot-session）的真实 API 端到端验收：
//
// 运行方式（显式传入真实账号配置文件路径，测试中只做不透明复制、绝不打印配置内容）：
//
//	$env:SEELEX_DOT_LIVE_ACCOUNTS='G:\Program\go\seelex\config\accounts.yaml'
//	go test ./boot/sessiondapp -run TestDotMasteragentRealAPIE2E -count=1 -v -timeout=3m
//
// 验证五件事：
//  1. 绑定 software-engineering 身份包后，Dot 仍能看到并真实调用 dot_roster / dot_task_board / dot_dispatch_workers；
//  2. 无 "not visible for this request" 与 "执行 ctx 缺少 Dot 对话标记" 错误；
//  3. Dot 明确知道自己管辖的工作区（seelex_feed / ws-feed）；
//  4. Dot 成功调用 dot_dispatch_workers 唤醒目标工作区的 workeragent；
//  5. Dot 再次调用 dot_task_board 读取到该 workeragent 状态并在最终回复中回报。
func TestDotMasteragentRealAPIE2E(t *testing.T) {
	pluginstest.SkipIfMissing(t)
	accountsSrc := strings.TrimSpace(os.Getenv("SEELEX_DOT_LIVE_ACCOUNTS"))
	if accountsSrc == "" {
		t.Skip("skip real API live test: set SEELEX_DOT_LIVE_ACCOUNTS to run")
	}
	rawAccounts, err := os.ReadFile(accountsSrc)
	if err != nil {
		t.Fatalf("读取账号配置失败: %v", err)
	}

	dataRoot := t.TempDir()
	cfgDir := filepath.Join(dataRoot, "config")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	accountsDst := filepath.Join(cfgDir, "accounts.yaml")
	if err := os.WriteFile(accountsDst, rawAccounts, 0o600); err != nil {
		t.Fatal(err)
	}
	storePath := filepath.Join(dataRoot, "sessions")
	if err := os.MkdirAll(storePath, 0o755); err != nil {
		t.Fatal(err)
	}

	pluginsAbs, err := filepath.Abs(filepath.Join("..", "..", "plugins"))
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(dataRoot)
	t.Setenv("SEELEX_PLUGINS", pluginsAbs)

	const dotID = "dot-live-e2e"
	const sessionID = "s-dot-live-e2e"
	const workspaceID = "ws-seelex-feed"
	const projectName = "seelex_feed"

	// 写入真实 dot.json 注册表，确保 dot_roster 与系统提示词同源。
	dots := storedot.New()
	now := time.Now().UTC()
	if err := dots.WriteDotRecord(dataRoot, storedot.DotRecord{
		SchemaVersion: 1,
		Dot: storedot.Dot{
			ID:              dotID,
			Name:            "test",
			PluginName:      "software-engineering",
			Status:          "bound",
			MasterSessionID: sessionID,
			RoutingSummary:  "消息流服务与派发路由测试管家",
			ProjectMap: []storedot.DotProjectRoute{{
				WorkspaceID:        workspaceID,
				ProjectName:        projectName,
				ResponsibilityNote: "消息流与订阅后端服务",
			}},
			CreatedAt: now,
			UpdatedAt: now,
		},
		UpdatedAt: now,
	}); err != nil {
		t.Fatalf("WriteDotRecord: %v", err)
	}

	assembly, err := RunSessionAssembly(storePath, sessionID, "")
	if err != nil {
		t.Fatalf("RunSessionAssembly: %v", err)
	}
	defer assembly.Close()

	// 模拟宿主默认激活工程插件的场景，验证 dot-session 不会因此丢失管家工具。
	if assembly.Plugins != nil {
		_ = assembly.Plugins.Activate(context.Background(), "software-engineering")
	}
	// 模拟用户在 GUI 点击批准 AlwaysAsk 工具（dot_dispatch_workers）。
	if assembly.Approval != nil {
		assembly.Approval.SetPermissionAutoApproval(true)
		assembly.Approval.AddObserver(func(_, _ string, interaction *model.Interaction) {
			if interaction != nil && interaction.ID != "" {
				go func(id string) {
					_ = assembly.Approval.Resolve(id, approval.ApprovalDecision{OptionID: "allow"})
				}(interaction.ID)
			}
		})
	}

	// 记录真实模型触发的派发与看板读回。
	var mu sync.Mutex
	var calledMethods []string
	var dispatchedWorkspaces []string
	var boardRecords []map[string]any

	link := &stewardBoardLink{
		callOverride: func(method string, params any) (string, error) {
			mu.Lock()
			defer mu.Unlock()
			calledMethods = append(calledMethods, method)
			switch method {
			case contracthub.MethodDotDispatchCreate:
				raw, _ := json.Marshal(params)
				var req contracthub.DotDispatchCreateParams
				_ = json.Unmarshal(raw, &req)
				workers := make([]map[string]any, 0, len(req.Workers))
				for i, w := range req.Workers {
					dispatchedWorkspaces = append(dispatchedWorkspaces, w.TargetWorkspaceID)
					workers = append(workers, map[string]any{
						"worker_session_id":   "s-worker-live-" + string(rune('1'+i)),
						"role_id":             w.RoleID,
						"target_workspace_id": w.TargetWorkspaceID,
						"task_prompt":         w.TaskPrompt,
						"status":              "running",
					})
				}
				rec := map[string]any{
					"dispatch_id":         "dsp-live-1",
					"owner_dot_id":        req.OwnerDotID,
					"key_session_id":      req.KeySessionID,
					"key_message_id":      req.KeyMessageID,
					"instruction_summary": req.InstructionSummary,
					"aggregate_state":     "running",
					"workers":             workers,
				}
				boardRecords = append(boardRecords, rec)
				out, _ := json.Marshal(rec)
				return string(out), nil
			case contracthub.MethodDotDispatchList:
				out, _ := json.Marshal(boardRecords)
				return string(out), nil
			default:
				return `{"ok":true}`, nil
			}
		},
	}

	app := &SessiondApp{
		opts: SessiondOptions{
			Role:      SessiondRoleDotSession,
			StorePath: storePath,
			SessionID: sessionID,
			Out:       &bytes.Buffer{},
		},
		wiring: TeammateWiring{
			RoleName: "test",
			Plugins:  []string{"software-engineering"},
			Dot: DotIdentity{
				ID:           dotID,
				Name:         "test",
				CustomPrompt: "你是测试管家 Dot，按用户指令如实调用管家工具并简洁汇报。",
				RoutingSummary: dto.FormatDotRoutingSummary("消息流服务与派发路由测试管家", []dto.ProjectRouteEntry{{
					WorkspaceID:        workspaceID,
					ProjectName:        projectName,
					ResponsibilityNote: "消息流与订阅后端服务",
				}}),
			},
		},
	}
	if err := app.applyTeammateWiring(assembly); err != nil {
		t.Fatalf("applyTeammateWiring: %v", err)
	}
	registerDotRosterTool(assembly.Runtime, dots, dataRoot)
	registerDotDispatchTools(assembly.Runtime, link)
	app.applyDotStewardToolWhitelist(assembly)

	runner := &MasterTurnRunner{
		Inner:   &EngineTurnRunner{Engine: assembly.Engine},
		Plugins: nil, // dot-session 不再以工程插件相交剪裁管家工具面
		Runtime: assembly.Runtime,
		DotID:   dotID,
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	ctx = WithTurnClientMsgIDs(ctx, "cmsg-live-e2e-1")

	var replyBuf strings.Builder
	prompt := "请按顺序完成三步验收：1) 调用 dot_roster 确认你能读到自己的档案与工作区；2) 调用 dot_dispatch_workers 向你管辖的工作区派发一个 worker 任务（role_id=backend，task_prompt='检查仓库状态'）；3) 调用 dot_task_board 读取刚才派发的 worker 状态，最后用一句话汇报你的工作区名称、workspace_id 和 worker 状态。"
	if err := runner.RunTurn(ctx, sessionID, "turn-live-1", prompt, func(ev contracthub.HostEvent) {
		var env contracthub.ApplicationEventPayload
		if len(ev.Payload) > 0 && json.Unmarshal(ev.Payload, &env) == nil && len(env.Payload) > 0 {
			var inner struct {
				Delta string `json:"delta"`
			}
			if json.Unmarshal(env.Payload, &inner) == nil && inner.Delta != "" {
				replyBuf.WriteString(inner.Delta)
			}
		}
	}); err != nil {
		t.Fatalf("真实 API 回合失败: %v", err)
	}
	reply := strings.TrimSpace(replyBuf.String())
	if reply == "" && assembly.Application != nil {
		snap := assembly.Application.Snapshot
		for i := len(snap.Conversation) - 1; i >= 0; i-- {
			msg := snap.Conversation[i]
			if strings.EqualFold(msg.Role, "assistant") && strings.TrimSpace(msg.Content) != "" {
				reply = strings.TrimSpace(msg.Content)
				break
			}
		}
	}
	t.Logf("真实 API 最终回复:\n%s", reply)
	t.Logf("真实 API 调用的 Hub RPC: %v, 派发工作区: %v", calledMethods, dispatchedWorkspaces)

	if strings.Contains(reply, "not visible for this request") || strings.Contains(reply, "缺少 Dot 对话标记") {
		t.Fatalf("回复中仍出现工具不可见或缺少上下文标记错误: %s", reply)
	}
	hasCreate, hasList := false, false
	for _, m := range calledMethods {
		if m == contracthub.MethodDotDispatchCreate {
			hasCreate = true
		}
		if m == contracthub.MethodDotDispatchList {
			hasList = true
		}
	}
	if !hasCreate {
		t.Fatalf("真实模型未调用 dot_dispatch_workers（called=%v）", calledMethods)
	}
	if !hasList {
		t.Fatalf("真实模型未调用 dot_task_board 读取 worker 状态（called=%v）", calledMethods)
	}
	matchedWS := false
	for _, ws := range dispatchedWorkspaces {
		if ws == workspaceID {
			matchedWS = true
		}
	}
	if !matchedWS {
		t.Fatalf("派发目标工作区未命中 %q：got %v", workspaceID, dispatchedWorkspaces)
	}
	if !strings.Contains(reply, projectName) && !strings.Contains(reply, workspaceID) {
		t.Fatalf("最终回复未包含管辖工作区名称或 ID（%s / %s）: %s", projectName, workspaceID, reply)
	}
}
