package hubapp

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/boot/hostspec"
	"github.com/RedHuang-0622/seelex/boot/shared"
)

// TestWorkerLaunchUsesProfileSpecAndRole 钉住 Worker 顶层启动分支：必须选
// --role=worker，带 --spec，且 spec 里是账本 role_id 对应的 Agent Profile 全量装配；
// Worker 是顶层会话，不得带 parents/parent-upid/persistence。
func TestWorkerLaunchUsesProfileSpecAndRole(t *testing.T) {
	launcher := newChildLauncher(t)
	_, args, err := launcher.buildLaunchCommand(context.Background(), apphub.LaunchRequest{
		SessionID:    "worker-1",
		WorkspaceID:  "ws-1",
		WorkerRole:   "backend-coding",
		WorkerPlugin: "software-engineering",
	})
	if err != nil {
		t.Fatalf("buildLaunchCommand(worker): %v", err)
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{"--role=worker", "--session-id=worker-1", "--workspace=ws-1", "--spec="} {
		if !strings.Contains(joined, want) {
			t.Fatalf("worker 启动参数缺 %q：%v", want, args)
		}
	}
	for _, banned := range []string{"--parents=", "--parent-upid=", "--persistence="} {
		if strings.Contains(joined, banned) {
			t.Fatalf("顶层 worker 不该带 %q：%v", banned, args)
		}
	}
	specPath := ""
	for _, arg := range args {
		if strings.HasPrefix(arg, "--spec=") {
			specPath = strings.TrimPrefix(arg, "--spec=")
		}
	}
	if specPath == "" {
		t.Fatalf("worker 启动缺少 --spec 路径：%v", args)
	}
	raw, err := os.ReadFile(specPath)
	if err != nil {
		t.Fatalf("读 worker spec（%s）: %v", specPath, err)
	}
	var spec hostspec.Spec
	if err := json.Unmarshal(raw, &spec); err != nil {
		t.Fatalf("解析 worker spec: %v", err)
	}
	if spec.TeamMember.RoleName != "backend-coding" {
		t.Fatalf("worker spec role_name = %q，want backend-coding", spec.TeamMember.RoleName)
	}
	if spec.WorkerPlugin != "software-engineering" {
		t.Fatalf("worker spec worker_plugin = %q，want software-engineering", spec.WorkerPlugin)
	}
	if len(spec.TeamMember.Plugins) != 1 || spec.TeamMember.Plugins[0] != "software-engineering" {
		t.Fatalf("worker spec plugins 应以所选插件为准：%v", spec.TeamMember.Plugins)
	}
	if spec.TeamMember.SystemPrompt == "" || spec.TeamMember.ToolsPolicy != "readwrite" {
		t.Fatalf("worker spec 提示词/工具策略未按 profile 装配：prompt=%d tools=%q",
			len(spec.TeamMember.SystemPrompt), spec.TeamMember.ToolsPolicy)
	}
	if spec.Dot.ID != "" || strings.TrimSpace(spec.Execution.ParentUPID) != "" ||
		spec.Execution.Surface != "hub" || spec.Execution.SessionID != "worker-1" ||
		spec.Execution.ParentWorkspaceID != "ws-1" {
		t.Fatalf("worker spec 执行面不符（应为顶层、无父、无 dot）：%+v", spec.Execution)
	}
	if shared.SessiondRoleWorker != "worker" {
		t.Fatalf("worker 角色常量漂移：%q", shared.SessiondRoleWorker)
	}
}

// TestWorkerSpecCarriesPluginAndSinglePluginFace 钉住 launcher 的 Worker 插件权威：
//   - request.WorkerPlugin 为空 → 生效 default（旧请求/旧账本兼容）；
//   - Agent Profile 的 plugins（backend-coding 带 software-engineering）不得覆盖
//     Worker 选择；role_name/system_prompt/tools_policy 仍来自 Agent Profile；
//   - TeamMember.Plugins 恒为单元素 [生效插件]。
func TestWorkerSpecCarriesPluginAndSinglePluginFace(t *testing.T) {
	launcher := newChildLauncher(t)
	for _, tc := range []struct {
		name   string
		req    string
		plugin string
	}{
		{name: "empty→default", req: "", plugin: "default"},
		{name: "explicit default beats profile plugins", req: "default", plugin: "default"},
		{name: "explicit software-engineering", req: "software-engineering", plugin: "software-engineering"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, args, err := launcher.buildLaunchCommand(context.Background(), apphub.LaunchRequest{
				SessionID: "worker-plugin-1", WorkspaceID: "ws-1",
				WorkerRole: "backend-coding", WorkerPlugin: tc.req,
			})
			if err != nil {
				t.Fatalf("buildLaunchCommand: %v", err)
			}
			specPath := ""
			for _, arg := range args {
				if strings.HasPrefix(arg, "--spec=") {
					specPath = strings.TrimPrefix(arg, "--spec=")
				}
			}
			if specPath == "" {
				t.Fatalf("worker 启动缺少 --spec：%v", args)
			}
			raw, err := os.ReadFile(specPath)
			if err != nil {
				t.Fatalf("读 spec: %v", err)
			}
			var spec hostspec.Spec
			if err := json.Unmarshal(raw, &spec); err != nil {
				t.Fatalf("解析 spec: %v", err)
			}
			if spec.WorkerPlugin != tc.plugin {
				t.Fatalf("worker_plugin = %q，want %q", spec.WorkerPlugin, tc.plugin)
			}
			if len(spec.TeamMember.Plugins) != 1 || spec.TeamMember.Plugins[0] != tc.plugin {
				t.Fatalf("TeamMember.Plugins 必须是单元素 [%q]，实得 %v", tc.plugin, spec.TeamMember.Plugins)
			}
			if spec.TeamMember.RoleName != "backend-coding" || spec.TeamMember.SystemPrompt == "" ||
				spec.TeamMember.ToolsPolicy != "readwrite" {
				t.Fatalf("Agent Profile 的 role_name/system_prompt/tools_policy 不得被插件选择覆盖：%+v",
					spec.TeamMember)
			}
		})
	}
}

// TestWorkerLaunchUnknownProfileFails 钉住 worker 的 Agent Profile 查不到/不可派发
// 时必须在拉起前显式失败，不能退回默认装配静默启动。
func TestWorkerLaunchUnknownProfileFails(t *testing.T) {
	launcher := newChildLauncher(t)
	if _, _, err := launcher.buildLaunchCommand(context.Background(), apphub.LaunchRequest{
		SessionID:  "worker-bad",
		WorkerRole: "no-such-profile",
	}); err == nil {
		t.Fatal("未知 Worker role 必须在拉起前显式失败")
	}
}
