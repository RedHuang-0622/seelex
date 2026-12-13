package hubapp

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/boot/shared"
	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/internal/startup"
)

// hub_child_launch_test.go —— B3 红测：
// 下级会话按档案拉起，角色必须是 subsession 且带父 UPID 与溯源；
// 顶层会话与 Dot 会话的启动命令逐字不变；档案里的 profile 不可派发时显式失败。

func newChildLauncher(t *testing.T) *SessiondLauncher {
	t.Helper()
	root := t.TempDir()
	engBin := filepath.Join(root, "seelex-sessiond"+startup.ExeSuffix())
	if err := os.WriteFile(engBin, []byte("eng"), 0o600); err != nil {
		t.Fatal(err)
	}
	launcher, err := NewSessiondLauncher(SessiondLauncherOptions{
		Binary:    engBin,
		StorePath: filepath.Join(root, "sessions"),
	})
	if err != nil {
		t.Fatalf("NewSessiondLauncher: %v", err)
	}
	return launcher
}

func TestWakeLaunchesChildWithChildRole(t *testing.T) {
	launcher := newChildLauncher(t)
	bin, args, err := launcher.buildLaunchCommand(context.Background(), apphub.LaunchRequest{
		SessionID:    "child-1",
		IsSubsession: true,
		Parents:      []string{"parent-1"},
		ParentUPID:   "parent-1|e2|p42|2026-12-12T00:00:00Z",
		ChildLaunch:  &dto.SessionLaunch{Kind: shared.SessiondKindSubagent, ToolsPolicy: "readonly"},
	})
	if err != nil {
		t.Fatalf("buildLaunchCommand: %v", err)
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{
		"--role=" + shared.SessiondRoleSubsession,
		"--parent-upid=parent-1|e2|p42|2026-12-12T00:00:00Z",
		"--parents=parent-1",
		"--kind=" + shared.SessiondKindSubagent,
		"--spec=",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("下级启动参数缺 %q：%v", want, args)
		}
	}
	if strings.Contains(joined, "--role="+shared.SessiondRoleSession+" ") {
		t.Fatalf("下级会话不得以顶层 session 角色起：%v", args)
	}
	if bin == "" {
		t.Fatal("下级会话必须给出二进制")
	}
}

func TestTopLevelSessionLaunchUnchanged(t *testing.T) {
	launcher := newChildLauncher(t)
	_, args, err := launcher.buildLaunchCommand(context.Background(), apphub.LaunchRequest{SessionID: "top-1"})
	if err != nil {
		t.Fatalf("buildLaunchCommand: %v", err)
	}
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "--role="+shared.SessiondRoleSession) {
		t.Fatalf("顶层会话必须仍是 session 角色：%v", args)
	}
	for _, banned := range []string{"--parents=", "--parent-upid=", "--spec="} {
		if strings.Contains(joined, banned) {
			t.Fatalf("顶层会话不该带 %q：%v", banned, args)
		}
	}
}

func TestChildLaunchWithoutParentUPIDFails(t *testing.T) {
	launcher := newChildLauncher(t)
	if _, _, err := launcher.buildLaunchCommand(context.Background(), apphub.LaunchRequest{
		SessionID:    "child-1",
		IsSubsession: true,
		Parents:      []string{"parent-1"},
	}); err == nil {
		t.Fatal("缺少父 UPID 的下级会话必须显式失败")
	}
}

func TestChildLaunchWithUnknownProfileFails(t *testing.T) {
	launcher := newChildLauncher(t)
	if _, _, err := launcher.buildLaunchCommand(context.Background(), apphub.LaunchRequest{
		SessionID:    "child-1",
		IsSubsession: true,
		Parents:      []string{"parent-1"},
		ParentUPID:   "parent-1|e2|p42|2026-12-12T00:00:00Z",
		ChildLaunch:  &dto.SessionLaunch{Profile: "no-such-profile"},
	}); err == nil {
		t.Fatal("档案里的 profile 不存在时必须显式失败")
	}
}

func TestChildLaunchDefaultsPersistenceToBound(t *testing.T) {
	launcher := newChildLauncher(t)
	_, args, err := launcher.buildLaunchCommand(context.Background(), apphub.LaunchRequest{
		SessionID:    "child-1",
		IsSubsession: true,
		Parents:      []string{"parent-1"},
		ParentUPID:   "parent-1|e2|p42|2026-12-12T00:00:00Z",
		ChildLaunch:  &dto.SessionLaunch{Kind: shared.SessiondKindSubagent},
	})
	if err != nil {
		t.Fatalf("buildLaunchCommand: %v", err)
	}
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "--persistence=bound") {
		t.Fatalf("hub 下级会话必须默认以 --persistence=bound 拉起以便重启与恢复，实得 %v", args)
	}
	_, explicitArgs, err := launcher.buildLaunchCommand(context.Background(), apphub.LaunchRequest{
		SessionID:    "child-2",
		IsSubsession: true,
		Parents:      []string{"parent-1"},
		ParentUPID:   "parent-1|e2|p42|2026-12-12T00:00:00Z",
		ChildLaunch:  &dto.SessionLaunch{Kind: shared.SessiondKindSubagent, Persistence: dto.SubagentPersistenceEphemeral},
	})
	if err != nil {
		t.Fatalf("buildLaunchCommand(explicit): %v", err)
	}
	if !strings.Contains(strings.Join(explicitArgs, " "), "--persistence=ephemeral") {
		t.Fatalf("显式指定 persistence 时必须透传，实得 %v", explicitArgs)
	}
}
