package hubapp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	hubsrv "github.com/RedHuang-0622/seelex/application/hub/server"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/driver/hubclient"
	"github.com/RedHuang-0622/seelex/internal/hubwire"
	"github.com/RedHuang-0622/seelex/store"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
	storeworkspace "github.com/RedHuang-0622/seelex/store/workspace"
)

// TestM0_T6_SessionCreateWithWorkspaceBindsImmediately 验证 I3/T6：
// session.create 携带 workspace_id 时，建档瞬间绑定表已有该行，不经过默认项目中间态。
func TestM0_T6_SessionCreateWithWorkspaceBindsImmediately(t *testing.T) {
	ctx := context.Background()
	dataRoot := t.TempDir()
	storePath := filepath.Join(dataRoot, "sessions")
	if err := os.MkdirAll(storePath, 0o700); err != nil {
		t.Fatal(err)
	}
	workspaces, err := storeworkspace.NewRepoWithStore(dataRoot)
	if err != nil {
		t.Fatal(err)
	}
	wsA, err := workspaces.Create("proj-a", t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}

	stateDir := t.TempDir()
	opts := testHubOptions(t, stateDir, nil)
	opts.StorePath = storePath
	startTestHub(t, opts)

	ep, err := ReadHubEndpoint(stateDir)
	if err != nil {
		t.Fatalf("ReadHubEndpoint: %v", err)
	}
	conn, err := hubwire.Dial(ctx, ep.Pipe, 5*time.Second)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	readSide, writeSide, writeExtra, splitErr := hubsrv.SplitDuplex(conn)
	if splitErr != nil {
		_ = conn.Close()
		t.Fatalf("SplitDuplex: %v", splitErr)
	}
	client, err := hubclient.Dial(hubclient.Options{
		Link: hubclient.Link{Read: readSide, Write: writeSide, Close: func() error {
			if writeExtra != nil {
				_ = writeExtra.Close()
			}
			return conn.Close()
		}},
		InstallID: DeriveInstallID(stateDir),
		DriverID:  "m0-test",
		Kind:      "tui",
	})
	if err != nil {
		t.Fatalf("hubclient.Dial: %v", err)
	}
	defer client.Close()

	const sid = "s-m0-t6"
	rawCreate, _ := json.Marshal(map[string]any{
		"session_id":   sid,
		"workspace_id": wsA.ID,
		"state":        "dormant",
	})
	if _, err := client.Call(ctx, contracthub.MethodSessionCreate, rawCreate); err != nil {
		t.Fatalf("session.create: %v", err)
	}

	if err := workspaces.Refresh(); err != nil {
		t.Fatalf("workspaces.Refresh: %v", err)
	}
	got, ok := workspaces.SessionWorkspace(sid)
	if !ok || got.ID != wsA.ID {
		t.Fatalf("T6 FAIL: session %q workspace binding = (%q, %v), want %q (I3 one-step binding)", sid, got.ID, ok, wsA.ID)
	}
}

// TestM0_T5_EmptyDraftReadsReturnEmptyPageWithBindingAndAuditDir 验证 T5/I5：
// 绑定表已有归属且归属项目下仅有审计目录（framework-events.json，无 guide.json）时，
// session.snapshot / session.events 返回空页而非 ErrSessionReadProjectMismatch。
func TestM0_T5_EmptyDraftReadsReturnEmptyPageWithBindingAndAuditDir(t *testing.T) {
	ctx := context.Background()
	dataRoot := t.TempDir()
	allowMulti := true
	stores, err := store.OpenStores(dataRoot, storeroot.Settings{AllowMultiProcess: &allowMulti})
	if err != nil {
		t.Fatal(err)
	}
	defer stores.Close()

	workspaces, err := storeworkspace.NewRepoWithStore(dataRoot)
	if err != nil {
		t.Fatal(err)
	}
	wsA, err := workspaces.Create("proj-a", t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	const sid = "s-m0-t5-audit"
	workspaces.BindSession(sid, wsA.ID)

	if err := stores.Router.AppendFrameworkEventWorkspace(ctx, wsA.ID, sid, store.EventLogEntry{
		Seq:     1,
		Payload: []byte(`{"kind":"session_wiring"}`),
	}); err != nil {
		t.Fatalf("AppendFrameworkEventWorkspace: %v", err)
	}

	reads := store.NewSessionReads(stores.Router, func(sessionID string) (string, bool) {
		if ws, ok := workspaces.SessionWorkspace(sessionID); ok {
			return ws.ID, true
		}
		return "", false
	})

	snap, err := reads.Snapshot(ctx, sid, 200)
	if err != nil {
		t.Fatalf("T5 Snapshot failed: %v", err)
	}
	if len(snap.Rows) != 0 {
		t.Fatalf("T5 Snapshot rows = %d, want 0", len(snap.Rows))
	}
	evPage, err := reads.Events(ctx, sid, 0, 50, nil)
	if err != nil {
		t.Fatalf("T5 Events failed: %v", err)
	}
	if len(evPage.Events) != 0 {
		t.Fatalf("T5 Events = %d, want 0", len(evPage.Events))
	}
}

// TestM0_T3_EmptyDraftPersistsAcrossRestartAndKeepsOnlyLatestVisible 验证 T3 + M4：
// 在项目 A 下连续新建多个空草稿并重启（prepareIndex）后：
// 1. 绑定表仍保留各自归属 A；
// 2. 侧栏可见空草稿至多保留最近 1 个（其余静默存在，不进可见目录）。
func TestM0_T3_EmptyDraftPersistsAcrossRestartAndKeepsOnlyLatestVisible(t *testing.T) {
	ctx := context.Background()
	dataRoot := t.TempDir()
	storePath := filepath.Join(dataRoot, "sessions")
	if err := os.MkdirAll(storePath, 0o700); err != nil {
		t.Fatal(err)
	}
	workspaces, err := storeworkspace.NewRepoWithStore(dataRoot)
	if err != nil {
		t.Fatal(err)
	}
	wsA, err := workspaces.Create("proj-a", t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}

	// 模拟两个已绑定到 wsA 的空草稿（s1 较旧，s2 较新）
	const s1, s2 = "s-m0-t3-old", "s-m0-t3-new"
	workspaces.BindSession(s1, wsA.ID)
	workspaces.BindSession(s2, wsA.ID)

	index := apphub.NewMemoryIndex()
	now := time.Now().UTC()
	_ = index.Put(ctx, contracthub.SessionEntry{
		SessionID: s1, State: contracthub.SessionStateDormant,
		UpdatedAt: now.Add(-time.Minute), LastActiveAt: now.Add(-time.Minute),
	})
	_ = index.Put(ctx, contracthub.SessionEntry{
		SessionID: s2, State: contracthub.SessionStateDormant,
		UpdatedAt: now, LastActiveAt: now,
	})

	stateDir := t.TempDir()
	opts := testHubOptions(t, stateDir, index)
	opts.StorePath = storePath
	startTestHub(t, opts)

	ep, err := ReadHubEndpoint(stateDir)
	if err != nil {
		t.Fatalf("ReadHubEndpoint: %v", err)
	}
	conn, err := hubwire.Dial(ctx, ep.Pipe, 5*time.Second)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	readSide, writeSide, writeExtra, splitErr := hubsrv.SplitDuplex(conn)
	if splitErr != nil {
		_ = conn.Close()
		t.Fatalf("SplitDuplex: %v", splitErr)
	}
	client, err := hubclient.Dial(hubclient.Options{
		Link: hubclient.Link{Read: readSide, Write: writeSide, Close: func() error {
			if writeExtra != nil {
				_ = writeExtra.Close()
			}
			return conn.Close()
		}},
		InstallID: DeriveInstallID(stateDir),
		DriverID:  "m4-test",
		Kind:      "tui",
	})
	if err != nil {
		t.Fatalf("hubclient.Dial: %v", err)
	}
	defer client.Close()

	entries, err := client.ListSessions(ctx)
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	if len(entries) != 1 || entries[0].SessionID != s2 {
		t.Fatalf("T3/M4 FAIL: visible empty drafts = %+v, want only [%s]", entries, s2)
	}
	for _, sid := range []string{s1, s2} {
		got, ok := workspaces.SessionWorkspace(sid)
		if !ok || got.ID != wsA.ID {
			t.Fatalf("T3/M4 FAIL: session %q binding = (%q, %v), want %q", sid, got.ID, ok, wsA.ID)
		}
	}
}

// TestM0_T8_LauncherPassesWorkspaceToSessiond 验证 T8/I4：
// SessiondLauncher.Launch 拉起绑定到 wsA 的会话时，必须把 wsA 写进启动参数，
// 使宿主启动即对齐写作用域，不依赖视图态。
func TestM0_T8_LauncherPassesWorkspaceToSessiond(t *testing.T) {
	dataRoot := t.TempDir()
	storePath := filepath.Join(dataRoot, "sessions")
	if err := os.MkdirAll(storePath, 0o700); err != nil {
		t.Fatal(err)
	}
	workspaces, err := storeworkspace.NewRepoWithStore(dataRoot)
	if err != nil {
		t.Fatal(err)
	}
	wsA, err := workspaces.Create("proj-a", t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	const sid = "s-m0-t8"
	workspaces.BindSession(sid, wsA.ID)

	binder, err := newHubWorkspaceBinder(storePath)
	if err != nil {
		t.Fatalf("newHubWorkspaceBinder: %v", err)
	}
	launcher := &SessiondLauncher{
		opts: SessiondLauncherOptions{
			StorePath:       storePath,
			WorkspaceBinder: binder,
		},
	}
	args, err := launcher.buildLaunchArgs(context.Background(), apphub.LaunchRequest{
		SessionID: sid,
		Reason:    "turn_on",
	})
	if err != nil {
		t.Fatalf("buildLaunchArgs: %v", err)
	}
	wantArg := "--workspace=" + wsA.ID
	found := false
	for _, arg := range args {
		if arg == wantArg {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("T8 FAIL: launch args %v missing %q", args, wantArg)
	}
}
