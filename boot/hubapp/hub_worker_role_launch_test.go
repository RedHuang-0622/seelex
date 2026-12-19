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
		SessionID:   "worker-1",
		WorkspaceID: "ws-1",
		WorkerRole:  "backend-coding",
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
	if len(spec.TeamMember.Plugins) == 0 || spec.TeamMember.Plugins[0] != "software-engineering" {
		t.Fatalf("worker spec plugins 未按 profile 装配：%v", spec.TeamMember.Plugins)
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
