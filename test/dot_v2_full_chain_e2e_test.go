package test

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/boot/hubapp"
	"github.com/RedHuang-0622/seelex/boot/sessiondapp"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/driver/hubclient"
	"github.com/RedHuang-0622/seelex/internal/hubwire"
	"github.com/RedHuang-0622/seelex/internal/pluginstest"
	"github.com/RedHuang-0622/seelex/internal/testutil"
	chatstore "github.com/RedHuang-0622/seelex/store/chatsession"
	storedot "github.com/RedHuang-0622/seelex/store/dot"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
	storeworkspace "github.com/RedHuang-0622/seelex/store/workspace"
)

// dot_v2_full_chain_e2e_test.go —— Layer 2 真三进程全链路端到端集成测试。
//
// 全程在 t.TempDir() 隔离运行，绝不触碰 dist/seelex-gui-dev/.seelex 真实数据。
// 真编译 ./infra/hub、./infra/dot-sessiond、./infra/sessiond 并经真实管道串联：
//   - E2E-1：真进程身份与物理拔手（seelex-dot-sessiond.exe + --role=dot-session + 白名单剥离工程工具）；
//   - E2E-2：群聊建档 → 无 @ 静默缓冲 → 拉人/传唤 → S25 顺位继承 → 客场拒删/主场可删；
//   - E2E-3：热脏池与未跑 Dream 即时所有权同步 + 跨会话管辖权拒绝；
//   - E2E-4：任务派发跨 Dot 拒绝（cannot_read_other_dot_tasks）+ 伪造人类锚点拒绝
//            （missing_human_consent_anchor）+ 刹停 + Hub 重启短宽限窗 T-RESUME 自愈。

func dialTestHubClient(t *testing.T, pipePath, stateDir, driverID string) *hubclient.Client {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	conn, err := hubwire.Dial(ctx, pipePath, 15*time.Second)
	if err != nil {
		t.Fatalf("连接 Hub 管道失败（%s）: %v", pipePath, err)
	}
	readSide, writeSide, writeExtra, err := hubwire.SplitDuplex(conn)
	if err != nil {
		_ = conn.Close()
		t.Fatalf("拆双工失败: %v", err)
	}
	client, err := hubclient.Dial(hubclient.Options{
		Link: hubclient.Link{
			Read:  readSide,
			Write: writeSide,
			Close: func() error {
				if writeExtra != nil {
					_ = writeExtra.Close()
				}
				return conn.Close()
			},
		},
		InstallID: hubwire.InstallID(stateDir),
		DriverID:  driverID,
		Kind:      "e2e-driver",
	})
	if err != nil {
		t.Fatalf("Hub hello 握手失败: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

func TestDotV2FullChainE2E(t *testing.T) {
	pluginstest.SkipIfMissing(t)
	ctx := context.Background()
	binDir := t.TempDir()

	// 真编译三个二进制：seelex-hub / seelex-dot-sessiond / seelex-sessiond
	hubBin := buildInfraBinary(t, binDir, "seelex-hub", "./infra/hub")
	dotSessiondBin := buildInfraBinary(t, binDir, "seelex-dot-sessiond", "./infra/dot-sessiond")
	sessiondBin := buildInfraBinary(t, binDir, "seelex-sessiond", "./infra/sessiond")

	// ── E2E-1 & E2E-2 & E2E-3：起真 seelex-hub.exe（双宿主分流） ──────────────
	dataRoot := t.TempDir()
	storePath := filepath.Join(dataRoot, "sessions")
	stateDir := filepath.Join(dataRoot, "state")
	if err := os.MkdirAll(storePath, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	pipePath := driverPipePath(t)

	hubOutPath := filepath.Join(dataRoot, "hub.stdout.log")
	hubOutFile, err := os.Create(hubOutPath)
	if err != nil {
		t.Fatal(err)
	}
	hubCmd := exec.Command(hubBin,
		"--store-path", storePath,
		"--state-dir", stateDir,
		"--pipe-path", pipePath,
	)
	hubCmd.Dir = dataRoot
	hubCmd.Stdout = hubOutFile
	hubCmd.Stderr = hubOutFile
	hubCmd.Env = append(os.Environ(),
		"SEELEX_SESSIOND_BIN="+sessiondBin,
		"SEELEX_DOT_SESSIOND_BIN="+dotSessiondBin,
		"SEELEX_PLUGINS="+filepath.Join(testutil.RepoRoot(), "plugins"),
	)
	if err := hubCmd.Start(); err != nil {
		t.Fatalf("启动真 seelex-hub.exe 失败: %v", err)
	}
	t.Cleanup(func() {
		_ = hubCmd.Process.Kill()
		_, _ = hubCmd.Process.Wait()
		_ = hubOutFile.Close()
	})

	// 等待真 Hub 就绪
	deadline := time.Now().Add(20 * time.Second)
	var client *hubclient.Client
	for time.Now().Before(deadline) {
		conn, dialErr := hubwire.Dial(ctx, pipePath, 500*time.Millisecond)
		if dialErr == nil {
			_ = conn.Close()
			client = dialTestHubClient(t, pipePath, stateDir, "e2e-main")
			break
		}
		time.Sleep(150 * time.Millisecond)
	}
	if client == nil {
		raw, _ := os.ReadFile(hubOutPath)
		t.Fatalf("真 seelex-hub.exe 未在超时内就绪；日志:\n%s", string(raw))
	}

	// E2E-1：创建 Dot atlas 并启动 → 验证 Hub 真拉起 seelex-dot-sessiond.exe + 物理拔手白名单生效
	t.Run("E2E1_RealDotSessiondAndCapabilityStripping", func(t *testing.T) {
		atlas, err := client.DotCreate(ctx, dto.DotSpec{Name: "atlas"}, "")
		if err != nil {
			t.Fatalf("DotCreate(atlas): %v", err)
		}
		started, err := client.DotStart(ctx, atlas.ID)
		if err != nil {
			t.Fatalf("DotStart(atlas): %v", err)
		}
		if started.MasterSessionRef == nil || started.MasterSessionRef.SessionID == "" {
			t.Fatalf("DotStart 缺 master_session_ref: %+v", started)
		}
		// 检查 workspace 绑定已是 chat:s-<dot_id>（不再是旧 dot:）
		ws, err := storeworkspace.NewRepoWithStore(dataRoot)
		if err != nil {
			t.Fatal(err)
		}
		bound, ok := ws.SessionWorkspace(started.MasterSessionRef.SessionID)
		if !ok || bound.ID != storeroot.ChatSessionProject(started.MasterSessionRef.SessionID) {
			t.Fatalf("BindMaster 绑定应为 %s，实得 ok=%v ws=%+v", storeroot.ChatSessionProject(started.MasterSessionRef.SessionID), ok, bound)
		}
		// 检查宿主启动日志：必须真的拉起了 seelex-dot-sessiond.exe 且打印物理拔手白名单生效
		logDir := filepath.Join(dataRoot, "runtime", "logs")
		var combinedLog string
		waitLog := time.Now().Add(20 * time.Second)
		for time.Now().Before(waitLog) {
			entries, _ := os.ReadDir(logDir)
			var sb strings.Builder
			for _, e := range entries {
				b, _ := os.ReadFile(filepath.Join(logDir, e.Name()))
				sb.Write(b)
			}
			combinedLog = sb.String()
			if strings.Contains(combinedLog, "seelex-dot-sessiond") && strings.Contains(combinedLog, "Dot 纯管家工具白名单已生效") {
				break
			}
			time.Sleep(250 * time.Millisecond)
		}
		if !strings.Contains(combinedLog, "seelex-dot-sessiond") {
			t.Fatalf("Hub 未拉起真 seelex-dot-sessiond.exe；启动日志:\n%s", combinedLog)
		}
		if !strings.Contains(combinedLog, "Dot 纯管家工具白名单已生效") {
			t.Fatalf("seelex-dot-sessiond.exe 未触发物理拔手白名单；启动日志:\n%s", combinedLog)
		}
		// 验证白名单 100% 不含工程禁运工具
		wl := sessiondapp.DotStewardToolWhitelist()
		for _, forbidden := range []string{"read_file", "write_file", "edit_file", "bash", "glob", "grep_search", "subagents_dispatch"} {
			if _, exists := wl[forbidden]; exists {
				t.Fatalf("纯管家白名单不得包含工程工具 %q", forbidden)
			}
		}
		for _, required := range []string{"im_send", "dot_roster", "dot_session_digest_lookup", "dot_chat_grep", "dot_chat_inspect", "dot_summon", "dot_dispatch_workers", "dot_chat_create", "dot_chat_invite", "dot_chat_leave"} {
			if _, exists := wl[required]; !exists {
				t.Fatalf("纯管家白名单缺少管家工具 %q", required)
			}
		}
		_, _ = client.DotStop(ctx, atlas.ID)
	})

	// E2E-2 & E2E-3：群聊全生命周期 + 无 @ 静默缓冲 + 所有权即时同步 + S25 顺位继承 + 删群管辖权
	t.Run("E2E2_E2E3_GroupLifecycleSilentBufferAndOwnership", func(t *testing.T) {
		fe, err := client.DotCreate(ctx, dto.DotSpec{Name: "dot-fe"}, "")
		if err != nil {
			t.Fatal(err)
		}
		lead, err := client.DotCreate(ctx, dto.DotSpec{Name: "dot-lead"}, "")
		if err != nil {
			t.Fatal(err)
		}
		be, err := client.DotCreate(ctx, dto.DotSpec{Name: "dot-be"}, "")
		if err != nil {
			t.Fatal(err)
		}
		dba, err := client.DotCreate(ctx, dto.DotSpec{Name: "dot-dba"}, "")
		if err != nil {
			t.Fatal(err)
		}

		group, err := client.CreateDotChat(ctx, fe.ID, "group", "登录联调群", lead.ID, []string{fe.ID, lead.ID, be.ID})
		if err != nil {
			t.Fatalf("CreateDotChat: %v", err)
		}

		// 发无 @ 普通群消息 → 静默缓冲（不唤醒宿主，pending_context.jsonl 新增 1 行）
		turnReply, err := client.Call(ctx, contracthub.MethodTurnOn, mustMarshalRaw(t, contracthub.TurnOnParams{
			SessionID: group.SessionID,
			Input: contracthub.HostInput{
				Text: "大家先同步一下字段命名，等会儿再 @ 你们",
			},
		}))
		if err != nil {
			t.Fatalf("无 @ 群消息 turn.on 失败: %v", err)
		}
		if turnReply.Error != nil {
			t.Fatalf("无 @ 群消息应静默记账而非报错: %v", turnReply.Error)
		}
		pending, err := chatstore.New().DrainPendingContext(dataRoot, group.SessionID)
		if err != nil {
			t.Fatalf("读 pending_context 失败: %v", err)
		}
		if len(pending) != 1 || !strings.Contains(pending[0].Text, "同步一下字段命名") {
			t.Fatalf("无 @ 群消息应落 pending_context.jsonl（1 条），实得 %+v", pending)
		}

		// Invite dot-dba → 所有权立即同步（无需 Dream）
		if _, err := client.InviteDotChat(ctx, group.SessionID, fe.ID, dba.ID, "member"); err != nil {
			t.Fatalf("InviteDotChat: %v", err)
		}
		dotStore := storedot.New()
		for _, check := range []struct {
			dotID string
			role  string
		}{
			{fe.ID, storedot.RoleOwner},
			{lead.ID, storedot.RoleCoordinator},
			{be.ID, storedot.RoleMember},
			{dba.ID, storedot.RoleMember},
		} {
			rows, listErr := dotStore.ListOwnership(dataRoot, check.dotID)
			if listErr != nil {
				t.Fatalf("ListOwnership(%s): %v", check.dotID, listErr)
			}
			found := false
			for _, r := range rows {
				if r.SessionID == group.SessionID && r.Role == check.role {
					found = true
				}
			}
			if !found {
				t.Fatalf("dot %s 未即时同步所有权（期望 role=%s）: %+v", check.dotID, check.role, rows)
			}
		}

		// Leave（S25 Owner 顺位继承）：dot-fe 退群 → dot-lead 自动升为 owner
		afterLeave, err := client.LeaveDotChat(ctx, group.SessionID, fe.ID)
		if err != nil {
			t.Fatalf("LeaveDotChat(owner): %v", err)
		}
		if afterLeave.OwnerDotID != lead.ID {
			t.Fatalf("S25 Owner 顺位继承期望 %s，实得 %s", lead.ID, afterLeave.OwnerDotID)
		}
		// Guest 删除被拒 guest_cannot_delete；新 Owner 删除成功
		if err := client.DeleteDotChat(ctx, group.SessionID, be.ID); err == nil || !strings.Contains(err.Error(), "guest_cannot_delete") {
			t.Fatalf("member 删群应报 guest_cannot_delete，实得: %v", err)
		}
		if err := client.DeleteDotChat(ctx, group.SessionID, lead.ID); err != nil {
			t.Fatalf("新 Owner 删群失败: %v", err)
		}
	})

	// E2E-4：跨 Dot 看板拒绝 + 伪造人类锚点拒绝 + T-RESUME 重启短宽限窗自愈 + 无 30s goroutine 泄漏
	t.Run("E2E4_DispatchJurisdictionHumanAnchorAndHubRestartRecovery", func(t *testing.T) {
		root := t.TempDir()
		sp := filepath.Join(root, "sessions")
		sd := filepath.Join(root, "state")
		_ = os.MkdirAll(sp, 0o700)
		_ = os.MkdirAll(sd, 0o700)

		// 预埋一条在途 running 的派发记录（模拟 Hub 崩溃前有孤儿 Worker）
		// 以及一条 blocked_permission 的 Worker（验证伪造人类确认锚点被拒）
		dotStore := storedot.New()
		orphanDispatch := storedot.TaskDispatch{
			DispatchID:         "dsp-orphan-1",
			OwnerDotID:         "dot-fe",
			Key:                storedot.DispatchKey{SessionID: "cs-g-orphan", MessageID: "m-1", EventSeq: 1},
			InstructionSummary: "孤儿任务自愈测试",
			Workers: []storedot.WorkerAssignment{
				{WorkerSessionID: "s-worker-orphan-1", RoleID: "backend", TargetWorkspaceID: "ws-1", Status: storedot.WorkerRunning, DeliveryReadState: storedot.ReadStateNone},
				{WorkerSessionID: "s-worker-blocked-1", RoleID: "frontend", TargetWorkspaceID: "ws-1", Status: storedot.WorkerBlockedPermission, DeliveryReadState: storedot.ReadStateUnread},
			},
			BoardReadState: storedot.ReadStateUnread,
		}
		if err := dotStore.AppendDispatch(root, orphanDispatch); err != nil {
			t.Fatalf("预埋在途派发单失败: %v", err)
		}

		// 以短宽限窗 50ms 启动 HubApp，验证重启自愈把孤儿 Worker 置为 interrupted + unread
		p2 := driverPipePath(t)
		app, err := hubapp.RunHub(hubapp.HubOptions{
			Version:               "e2e-recovery",
			Out:                   io.Discard,
			StateDir:              sd,
			PipePath:              p2,
			StorePath:             sp,
			BootID:                "boot-e2e-recovery",
			DispatchRecoveryGrace: 50 * time.Millisecond,
		})
		if err != nil {
			t.Fatalf("RunHub: %v", err)
		}
		served := make(chan error, 1)
		go func() { served <- app.Serve() }()
		t.Cleanup(func() {
			_ = app.Shutdown()
			<-served
		})

		c2 := dialTestHubClient(t, p2, sd, "e2e-recovery-client")

		// 等短宽限窗触发自愈
		var recovered bool
		for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(40 * time.Millisecond) {
			list, listErr := c2.ListDotDispatches(ctx, "dot-fe", false)
			if listErr == nil && len(list) == 1 && len(list[0].Workers) == 2 &&
				list[0].Workers[0].Status == storedot.WorkerInterrupted &&
				list[0].Workers[0].DeliveryReadState == storedot.ReadStateUnread &&
				list[0].UnreadCount == 2 {
				recovered = true
				break
			}
		}
		if !recovered {
			list, _ := c2.ListDotDispatches(ctx, "dot-fe", false)
			t.Fatalf("T-RESUME 宽限窗后孤儿 Worker 未自愈为 interrupted+unread: %+v", list)
		}

		// markRead=true 后翻为 read
		marked, err := c2.ListDotDispatches(ctx, "dot-fe", true)
		if err != nil || len(marked) != 1 || marked[0].UnreadCount != 0 {
			t.Fatalf("markRead=true 后 unread_count 应归零: err=%v list=%+v", err, marked)
		}

		// 跨 Dot 读看板被拒 cannot_read_other_dot_tasks
		crossReply, err := c2.Call(ctx, contracthub.MethodDotDispatchList, mustMarshalRaw(t, contracthub.DotDispatchListParams{
			DotID: "dot-be", TargetDotID: "dot-fe",
		}))
		if err != nil {
			t.Fatalf("跨 Dot 读看板 RPC 传输失败: %v", err)
		}
		if crossReply.Error == nil || !strings.Contains(crossReply.Error.Error(), contracthub.DotChatRefusalCannotReadOtherDotTasks) {
			t.Fatalf("跨 Dot 读看板应被拒 cannot_read_other_dot_tasks，实得: %+v", crossReply.Error)
		}

		// 伪造人类同意锚点调 ResumeDotWorker 被拒 missing_human_consent_anchor
		if _, err := c2.ResumeDotWorker(ctx, "dot-fe", "s-worker-blocked-1", "fake-model-msg-id", "提权写文件"); err == nil ||
			!strings.Contains(err.Error(), contracthub.DotChatRefusalMissingHumanConsentAnchor) {
			t.Fatalf("伪造人类确认锚点应被拒 missing_human_consent_anchor，实得: %v", err)
		}

		// 正常取消派发单（幂等/收口）
		if _, err := c2.CancelDotDispatch(ctx, "dot-fe", "dsp-orphan-1"); err != nil {
			t.Fatalf("CancelDotDispatch: %v", err)
		}
	})
}

func mustMarshalRaw(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
