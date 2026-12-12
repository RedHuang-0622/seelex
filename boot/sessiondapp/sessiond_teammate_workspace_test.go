package sessiondapp

// sessiond_teammate_workspace_test.go — WP-6 的子侧传播与回读坐标回归。
//
// 这四个用例只钉跨进程断线后的契约：
//   - teammate 的现场必须从 spec 落到本进程工具根；
//   - 父项目的 workspace ID 必须从派工方穿过 spec，并在任何记录写入前成为
//     子进程 Router 的写作用域；
//   - 无记录补终态必须如实描述退出码，不把 exit=0 说成“写出结果前退出”。

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/backend/workunit"
	"github.com/RedHuang-0622/seelex/boot/shared"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/internal/pluginstest"
	storesession "github.com/RedHuang-0622/seelex/store/session"
)

func TestTeammateSpecCarriesParentWorkspaceID(t *testing.T) {
	parent := contracthub.UPID{
		SessionID: "sess-parent", Epoch: 2, PID: os.Getpid(), StartedAt: time.Now().UTC(),
	}.Normalize()
	const projectWorkspaceID = "ws-parent-project"

	spec, err := teammateSpecFor(workunit.SubsessionSpawnRequest{
		ParentSessionID: "sess-parent",
		SubSessionID:    "exec-wi-parent-scope",
		Kind:            workunit.KindTeammate,
		RoleName:        "exec",
		WorkItemID:      "wi-parent-scope",
		Member:          dto.TeamMember{RoleName: "exec", ToolsPolicy: ToolsPolicyReadOnly},
	}, parent, projectWorkspaceID)
	if err != nil {
		t.Fatalf("teammateSpecFor: %v", err)
	}
	if got := spec.Execution.ParentWorkspaceID; got != projectWorkspaceID {
		t.Fatalf("spec execution.parent_workspace_id = %q，want %q（父读回和子写入必须同一项目格）",
			got, projectWorkspaceID)
	}
}

func TestTeammateWiringBindsDelegatedProjectRoot(t *testing.T) {
	pluginstest.SkipIfMissing(t)
	t.Setenv("SEELEX_PLUGINS", filepath.Join("..", "..", "plugins"))
	sessionID := "exec-wi-project-root"
	storePath := filepath.Join(t.TempDir(), "sessions")
	if err := os.MkdirAll(filepath.Dir(storePath), 0o700); err != nil {
		t.Fatal(err)
	}
	assembly, err := RunSessionAssembly(storePath, sessionID, "")
	if err != nil {
		t.Fatalf("RunSessionAssembly: %v", err)
	}
	defer assembly.Close()

	worktree := t.TempDir()
	app := &SessiondApp{
		opts: SessiondOptions{SessionID: sessionID, Out: io.Discard},
		wiring: TeammateWiring{
			RoleName:    "exec",
			ToolsPolicy: ToolsPolicyReadOnly,
			Site:        TeammateSite{Worktree: worktree},
		},
	}
	if err := app.applyTeammateWiring(assembly); err != nil {
		t.Fatalf("applyTeammateWiring: %v", err)
	}
	if got := assembly.Runtime.ProjectRootForSession(sessionID); !sameCleanPath(got, worktree) {
		t.Fatalf("子进程工具根 = %q，want 委派现场 %q（空根会让 bash/glob 被 project scope 拒绝）",
			got, worktree)
	}
}

func TestParentWorkspaceIDReachesSpecWiringAndRouter(t *testing.T) {
	pluginstest.SkipIfMissing(t)
	t.Setenv("SEELEX_PLUGINS", filepath.Join("..", "..", "plugins"))
	const projectWorkspaceID = "ws-parent-project"
	spec := TeammateSpec{
		TeamMember: dto.TeamMember{
			RoleName: "exec", ToolsPolicy: ToolsPolicyReadOnly,
		},
		Execution: TeammateExecution{ParentWorkspaceID: projectWorkspaceID},
	}
	if got := wiringFromSpec(spec).Execution.ParentWorkspaceID; got != projectWorkspaceID {
		t.Fatalf("wiringFromSpec 丢掉 parent_workspace_id：got=%q want=%q", got, projectWorkspaceID)
	}

	sessionID := "exec-wi-router-scope"
	storePath := filepath.Join(t.TempDir(), "sessions")
	if err := os.MkdirAll(filepath.Dir(storePath), 0o700); err != nil {
		t.Fatal(err)
	}
	// B9：session 角色不再打开会话记录存储（AttachSubSessionStore=false），这条
	// 回读坐标的判据归仍写旧记录的 subsession 角色；用它的装配表跑同一条装配链。
	table, ok := shared.RoleAssemblyFor(shared.SessiondRoleSubsession)
	if !ok {
		t.Fatal("missing subsession role assembly")
	}
	assembly, err := runSessionAssemblyWithScope(
		storePath, sessionID, projectWorkspaceID,
		storesession.SessionScope(sessionID), table, nil, childSessionPorts{},
	)
	if err != nil {
		t.Fatalf("runSessionAssemblyWithScope(subsession): %v", err)
	}
	defer assembly.Close()
	if got := assembly.Store.Router.Workspace(); got != projectWorkspaceID {
		t.Fatalf("子 Router.Workspace() = %q，want %q", got, projectWorkspaceID)
	}
	if got := assembly.WorkUnits.ProjectID(); got != projectWorkspaceID {
		t.Fatalf("子 WorkUnits.ProjectID() = %q，want %q（回读坐标系必须同格）", got, projectWorkspaceID)
	}
}

func TestMissingSubsessionReadbackReportsActualExit(t *testing.T) {
	ledger := newReadbackLedger(t)
	got := ledger.plan().read(
		readbackChild,
		workunit.SubsessionExit{PID: 4325, ExitCode: 0},
		readbackNow,
	)
	if got.Scene != subsessionSceneMissing {
		t.Fatalf("无记录现场 = %v（%s），want 子未写记录；err=%v", got.Scene, got.Scene, got.Err)
	}
	if strings.Contains(got.Record.Error, "写出结果前退出") {
		t.Fatalf("exit=0 的补终态仍在猜“写出结果前退出”：%q", got.Record.Error)
	}
	if !strings.Contains(got.Record.Error, "子进程退出(exit=0)") {
		t.Fatalf("补终态必须如实带退出码：%q", got.Record.Error)
	}
}

func sameCleanPath(left, right string) bool {
	clean := func(value string) string {
		value = filepath.Clean(strings.TrimSpace(value))
		if resolved, err := filepath.EvalSymlinks(value); err == nil {
			return filepath.Clean(resolved)
		}
		return value
	}
	return strings.EqualFold(clean(left), clean(right))
}
