package test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/boot"
	"github.com/RedHuang-0622/seelex/boot/hubapp"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/driver/hubclient"
	"github.com/RedHuang-0622/seelex/driver/port"
	"github.com/RedHuang-0622/seelex/internal/hubwire"
	"github.com/RedHuang-0622/seelex/internal/pluginstest"
	"github.com/RedHuang-0622/seelex/internal/startup"
	"github.com/RedHuang-0622/seelex/internal/testutil"
	"github.com/RedHuang-0622/seelex/kernel/limit"
	"github.com/RedHuang-0622/seelex/store"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
	"github.com/RedHuang-0622/seelex/store/sessiontopology"
	storeworkspace "github.com/RedHuang-0622/seelex/store/workspace"
)

// TestFrontendHubSessiondE2E runs end-to-end tests from the frontend hubclient
// perspective against a real hub (boot/hubapp + application/hub/server) and
// real seelex-sessiond processes backed by a scripted local OpenAI SSE server.
func TestFrontendHubSessiondE2E(t *testing.T) {
	pluginstest.SkipIfMissing(t)
	binDir := t.TempDir()
	sessiondBin := buildInfraBinary(t, binDir, "seelex-sessiond", "./infra/sessiond")
	t.Setenv("SEELEX_PLUGINS", filepath.Join(testutil.RepoRoot(), "plugins"))

	// Scenarios 1 & 2 share one parent-child lifecycle so Scenario 2 exercises
	// job_send and dormant DFS wake on the exact child spawned in Scenario 1.
	t.Run("Scenario1_And_2_SpawnOutputListSendAndDormantDFSStart", func(t *testing.T) {
		var mu sync.Mutex
		var child1ID string
		var s1OutputJSON string
		var s2OutputJSON string

		fix := newFrontendE2EFixture(t, binDir, sessiondBin, 4, func(ctx context.Context, req scriptedLLMRequest) scriptedLLMResponse {
			switch {
			case strings.Contains(req.LastUserText, "[S1_PARENT]"):
				switch len(req.ToolsAfterLastUser) {
				case 0:
					return scriptedToolCall("call_s1_spawn", "session_spawn", map[string]any{
						"title": "子任务一",
						"input": "[S1_CHILD] 请汇报进度",
					})
				case 1:
					handle := extractToolJSONField(req.ToolsAfterLastUser[0].Content, "handle")
					mu.Lock()
					child1ID = handle
					mu.Unlock()
					return scriptedToolCall("call_s1_output", "job_output", map[string]any{
						"handle":  handle,
						"wait_ms": 20000,
					})
				default:
					mu.Lock()
					s1OutputJSON = req.ToolsAfterLastUser[1].Content
					mu.Unlock()
					return scriptedText("S1完成:" + req.ToolsAfterLastUser[1].Content)
				}
			case strings.Contains(req.LastUserText, "[S1_CHILD]"):
				return scriptedText("子会话第一轮回复：完成任务一")
			case strings.Contains(req.LastUserText, "[S2_PARENT_SEND]"):
				mu.Lock()
				handle := child1ID
				mu.Unlock()
				switch len(req.ToolsAfterLastUser) {
				case 0:
					return scriptedToolCall("call_s2_send", "job_send", map[string]any{
						"handle": handle,
						"text":   "[S2_CHILD_FOLLOWUP] 请补充第二轮",
					})
				case 1:
					return scriptedToolCall("call_s2_output", "job_output", map[string]any{
						"handle":  handle,
						"wait_ms": 20000,
					})
				default:
					mu.Lock()
					s2OutputJSON = req.ToolsAfterLastUser[1].Content
					mu.Unlock()
					return scriptedText("S2追问完成:" + req.ToolsAfterLastUser[1].Content)
				}
			case strings.Contains(req.LastUserText, "[S2_CHILD_FOLLOWUP]"):
				return scriptedText("子会话第二轮回复：已补充细节")
			case strings.Contains(req.LastUserText, "[S2_CHILD_WAKE]"):
				return scriptedText("子会话第三轮回复：DFS唤醒成功")
			default:
				return scriptedText("默认回复")
			}
		})

		ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
		defer cancel()

		parentID := "s-e2e-s1-parent"
		created, err := fix.driver.CreateSession(ctx, port.CreateSessionRequest{
			SessionID:   parentID,
			Title:       "E2E父会话",
			WorkspaceID: fix.workspaceID,
		})
		if err != nil {
			t.Fatalf("CreateSession(%s): %v", parentID, err)
		}
		if !created.Created || created.Session.IsSubsession {
			t.Fatalf("unexpected created parent summary: %+v", created)
		}

		// ---- Scenario 1 ----
		t.Run("Scenario1_SpawnOutputListAndLineage", func(t *testing.T) {
			receipt, err := fix.driver.StartTurn(ctx, port.TurnRequest{
				SessionID:   parentID,
				ClientMsgID: "msg-s1-1",
				Text:        "[S1_PARENT] 派发无里程碑下级",
			})
			if err != nil || !receipt.Accepted {
				t.Fatalf("StartTurn S1 failed: receipt=%+v err=%v", receipt, err)
			}
			fix.waitTurnIDTerminal(t, parentID, receipt.TurnID, 45*time.Second)

			mu.Lock()
			gotChildID := child1ID
			gotOut1 := s1OutputJSON
			mu.Unlock()
			if gotChildID == "" {
				t.Fatalf("session_spawn did not return child handle; sessiondLogs=\n%s", fix.sessiondLogs.String())
			}
			if !strings.Contains(gotOut1, "子会话第一轮回复：完成任务一") {
				t.Fatalf("job_output{wait_ms} missing child reply, got: %s", gotOut1)
			}

			// Wait briefly for child process provenance & parent topology to be visible on disk.
			fix.assertSessionTopologyAndProvenanceOnDisk(t, parentID, gotChildID, "")

			// Frontend session.list keeps both parent (is_subsession=false) and child (is_subsession=true).
			sessions, err := fix.driver.ListSessions(ctx)
			if err != nil {
				t.Fatalf("ListSessions: %v", err)
			}
			parentRow := findSessionSummary(t, sessions, parentID)
			childRow := findSessionSummary(t, sessions, gotChildID)
			if parentRow.IsSubsession {
				t.Fatalf("parent row must have is_subsession=false: %+v", parentRow)
			}
			if !childRow.IsSubsession {
				t.Fatalf("child row must have is_subsession=true: %+v", childRow)
			}

			// Verify child inherited parent's workspace binding.
			if boundWS, ok := fix.hubWorkspaceOf(gotChildID); !ok || boundWS != fix.workspaceID {
				t.Fatalf("child workspace=%q ok=%v, want %q", boundWS, ok, fix.workspaceID)
			}

			// Frontend execution.subagent_list verifies status, title, LastTurnStatus, and empty MilestoneID.
			subList, err := fix.driver.SubagentList(ctx, parentID)
			if err != nil {
				t.Fatalf("SubagentList(%s): %v", parentID, err)
			}
			subRow, ok := subagentBySubID(subList.Subsessions, gotChildID)
			if !ok {
				t.Fatalf("SubagentList missing child %s: %+v", gotChildID, subList)
			}
			if subRow.Title != "子任务一" || subRow.MilestoneID != "" || subRow.LastTurnStatus != dto.TurnCompleted {
				t.Fatalf("unexpected S1 SubagentSummary: %+v", subRow)
			}
			if len(subList.Milestones) != 0 {
				t.Fatalf("S1 without milestone should have empty Milestones, got %+v", subList.Milestones)
			}
			if !strings.Contains(fix.sessiondLogs.String(), "role=subsession") {
				t.Fatalf("hub did not launch child with role=subsession:\n%s", fix.sessiondLogs.String())
			}
		})

		// ---- Scenario 2 ----
		t.Run("Scenario2_JobSendAndDormantDFSStart", func(t *testing.T) {
			mu.Lock()
			gotChildID := child1ID
			mu.Unlock()
			if gotChildID == "" {
				t.Fatal("missing child1ID from Scenario 1")
			}

			// 1) job_send continues on resident child session.
			receipt, err := fix.driver.StartTurn(ctx, port.TurnRequest{
				SessionID:   parentID,
				ClientMsgID: "msg-s2-1",
				Text:        "[S2_PARENT_SEND] 追问同一子会话",
			})
			if err != nil || !receipt.Accepted {
				t.Fatalf("StartTurn S2 failed: receipt=%+v err=%v", receipt, err)
			}
			fix.waitTurnIDTerminal(t, parentID, receipt.TurnID, 45*time.Second)

			mu.Lock()
			gotOut2 := s2OutputJSON
			mu.Unlock()
			if !strings.Contains(gotOut2, "子会话第二轮回复：已补充细节") {
				t.Fatalf("job_send + job_output missing round-2 child reply, got: %s", gotOut2)
			}

			// 2) Evict child and parent so both become dormant, then send turn.on to child.
			// Hub must wake parent first, then wake child (DFS Start), and deliver turn to child.
			if _, err := fix.driver.EvictSession(ctx, gotChildID); err != nil {
				t.Fatalf("EvictSession(child %s): %v", gotChildID, err)
			}
			if _, err := fix.driver.EvictSession(ctx, parentID); err != nil {
				t.Fatalf("EvictSession(parent %s): %v", parentID, err)
			}
			wakeBefore := len(fix.hubApp.Server().WakeRecords())

			turn3, err := fix.driver.StartTurn(ctx, port.TurnRequest{
				SessionID:   gotChildID,
				ClientMsgID: "msg-s2-wake",
				Text:        "[S2_CHILD_WAKE] 休眠后继续",
			})
			if err != nil || !turn3.Accepted {
				t.Fatalf("StartTurn on dormant child failed: receipt=%+v err=%v", turn3, err)
			}
			fix.waitTurnIDTerminal(t, gotChildID, turn3.TurnID, 45*time.Second)

			wakes := fix.hubApp.Server().WakeRecords()[wakeBefore:]
			wokenIDs := make([]string, 0, len(wakes))
			for _, w := range wakes {
				wokenIDs = append(wokenIDs, w.SessionID)
			}
			parentIdx := slices.Index(wokenIDs, parentID)
			childIdx := slices.Index(wokenIDs, gotChildID)
			if parentIdx < 0 || childIdx < 0 || parentIdx >= childIdx {
				t.Fatalf("DFS Start must wake parent before child, got wake order=%v", wokenIDs)
			}

			snap, err := fix.driver.Snapshot(ctx, gotChildID, 20)
			if err != nil {
				t.Fatalf("Snapshot(child %s): %v", gotChildID, err)
			}
			if !snapshotHasAssistantText(snap, "子会话第三轮回复：DFS唤醒成功") {
				t.Fatalf("child snapshot missing round-3 reply: %+v", snap.Rows)
			}
		})
	})

	// ---- Scenario 3 ----
	t.Run("Scenario3_PendingSubsessionAliveEvictGuardAndHubReindex", func(t *testing.T) {
		var mu sync.Mutex
		var childID string
		childStarted := make(chan struct{})
		releaseChild := make(chan struct{})
		var startedOnce sync.Once

		// Second phase block gate after hub restart.
		restartChildStarted := make(chan struct{})
		releaseRestartChild := make(chan struct{})
		var restartOnce sync.Once

		fix := newFrontendE2EFixture(t, binDir, sessiondBin, 4, func(ctx context.Context, req scriptedLLMRequest) scriptedLLMResponse {
			switch {
			case strings.Contains(req.LastUserText, "[S3_PARENT]"):
				switch len(req.ToolsAfterLastUser) {
				case 0:
					return scriptedToolCall("call_s3_ms", "domain_swarm", map[string]any{
						"id":     "ms-s3",
						"kind":   "milestone",
						"name":   "恢复验证里程碑",
						"status": "active",
					})
				case 1:
					return scriptedToolCall("call_s3_spawn", "session_spawn", map[string]any{
						"title":        "长跑子任务",
						"input":        "[S3_CHILD_BLOCK] 请等待放行",
						"domain_swarm": "ms-s3",
					})
				default:
					handle := extractToolJSONField(req.ToolsAfterLastUser[1].Content, "handle")
					mu.Lock()
					childID = handle
					mu.Unlock()
					// Parent returns immediately while child keeps running.
					return scriptedText("父回合结束，等待子任务后台运行")
				}
			case strings.Contains(req.LastUserText, "[S3_CHILD_BLOCK]"):
				startedOnce.Do(func() { close(childStarted) })
				select {
				case <-releaseChild:
				case <-ctx.Done():
					return scriptedText("被取消")
				}
				return scriptedText("长跑子任务完成")
			case strings.Contains(req.LastUserText, "[S3_CHILD_AFTER_RESTART]"):
				restartOnce.Do(func() { close(restartChildStarted) })
				select {
				case <-releaseRestartChild:
				case <-ctx.Done():
					return scriptedText("重启后被取消")
				}
				return scriptedText("重启后继续运行完成")
			default:
				return scriptedText("ok")
			}
		})

		ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
		defer cancel()

		parentID := "s-e2e-s3-parent"
		if _, err := fix.driver.CreateSession(ctx, port.CreateSessionRequest{
			SessionID: parentID, Title: "S3父会话", WorkspaceID: fix.workspaceID,
		}); err != nil {
			t.Fatalf("CreateSession: %v", err)
		}
		if _, err := fix.driver.StartTurn(ctx, port.TurnRequest{
			SessionID: parentID, ClientMsgID: "msg-s3-1", Text: "[S3_PARENT]",
		}); err != nil {
			t.Fatalf("StartTurn: %v", err)
		}

		// Wait for parent turn to complete AND child turn to be actively blocked in flight.
		fix.waitTurnTerminal(t, parentID, 45*time.Second)
		select {
		case <-childStarted:
		case <-time.After(30 * time.Second):
			t.Fatalf("child turn did not start in time; logs=\n%s", fix.sessiondLogs.String())
		}

		mu.Lock()
		gotChildID := childID
		mu.Unlock()
		if gotChildID == "" {
			t.Fatal("childID empty after parent finished")
		}

		// Frontend observes parent as pending with subsession_alive, and EvictSession refuses.
		waitFor(t, 10*time.Second, "parent pending + subsession_alive", func() bool {
			list, listErr := fix.driver.ListSessions(ctx)
			if listErr != nil {
				return false
			}
			for _, row := range list {
				if row.SessionID == parentID {
					return row.Status == dto.SessionStatusPending &&
						slices.Contains(row.BusyReasons, string(contracthub.BusyReasonSubsessionAlive))
				}
			}
			return false
		})

		if _, evictErr := fix.driver.EvictSession(ctx, parentID); evictErr == nil {
			t.Fatal("EvictSession on pending parent must fail with SESSION_BUSY")
		} else if code := hubclient.CodeOf(evictErr); code != contracthub.ErrCodeSessionBusy {
			t.Fatalf("EvictSession error code=%q, want %q (%v)", code, contracthub.ErrCodeSessionBusy, evictErr)
		}

		// Unblock child, wait for completion, then verify disk topology/milestones and restart hub.
		close(releaseChild)
		fix.waitTurnTerminal(t, gotChildID, 30*time.Second)
		fix.assertSessionTopologyAndProvenanceOnDisk(t, parentID, gotChildID, "ms-s3")

		// Gracefully stop hosts and restart hub on the exact same dataRoot / storePath / stateDir.
		if _, err := fix.hubApp.StopSessiondHosts(false, 10000); err != nil {
			t.Fatalf("StopSessiondHosts before restart: %v", err)
		}
		fix.restartHub(t)

		// Verify Reindex restored graph index, topology table, milestones, and execution.subagent_list.
		subList, err := fix.driver.SubagentList(ctx, parentID)
		if err != nil {
			t.Fatalf("SubagentList after hub restart: %v", err)
		}
		subRow, ok := subagentBySubID(subList.Subsessions, gotChildID)
		if !ok {
			t.Fatalf("SubagentList after restart missing child %s: %+v", gotChildID, subList)
		}
		if subRow.MilestoneID != "ms-s3" {
			t.Fatalf("child MilestoneID after restart=%q, want ms-s3", subRow.MilestoneID)
		}
		if len(subList.Milestones) != 1 || subList.Milestones[0].ID != "ms-s3" || subList.Milestones[0].Title != "恢复验证里程碑" {
			t.Fatalf("Milestones after restart not restored: %+v", subList.Milestones)
		}

		// Start a running turn on the child after restart: parent must again become pending + non-evictable!
		restartTurn, err := fix.driver.StartTurn(ctx, port.TurnRequest{
			SessionID: gotChildID, ClientMsgID: "msg-s3-after-restart", Text: "[S3_CHILD_AFTER_RESTART]",
		})
		if err != nil {
			t.Fatalf("StartTurn child after restart: %v", err)
		}
		select {
		case <-restartChildStarted:
		case <-time.After(30 * time.Second):
			t.Fatalf("child turn after restart did not start in time")
		}
		waitFor(t, 10*time.Second, "parent pending + subsession_alive after restart", func() bool {
			list, listErr := fix.driver.ListSessions(ctx)
			if listErr != nil {
				return false
			}
			for _, row := range list {
				if row.SessionID == parentID {
					return row.Status == dto.SessionStatusPending &&
						slices.Contains(row.BusyReasons, string(contracthub.BusyReasonSubsessionAlive))
				}
			}
			return false
		})
		if _, evictErr := fix.driver.EvictSession(ctx, parentID); hubclient.CodeOf(evictErr) != contracthub.ErrCodeSessionBusy {
			t.Fatalf("EvictSession after restart must refuse pending parent with SESSION_BUSY, got %v", evictErr)
		}
		close(releaseRestartChild)
		fix.waitTurnIDTerminal(t, gotChildID, restartTurn.TurnID, 30*time.Second)
	})

	// ---- Scenario 4 ----
	t.Run("Scenario4_MilestonesGateAndSubagentList", func(t *testing.T) {
		var mu sync.Mutex
		var blockedM2ToolResult string
		var spawnedM1ChildID string

		fix := newFrontendE2EFixture(t, binDir, sessiondBin, 4, func(ctx context.Context, req scriptedLLMRequest) scriptedLLMResponse {
			switch {
			case strings.Contains(req.LastUserText, "[S4_PARENT]"):
				switch len(req.ToolsAfterLastUser) {
				case 0:
					return scriptedToolCall("call_s4_m1", "domain_swarm", map[string]any{
						"id":     "m1",
						"kind":   "milestone",
						"name":   "里程碑M1",
						"status": "active",
					})
				case 1:
					return scriptedToolCall("call_s4_m2", "domain_swarm", map[string]any{
						"id":         "m2",
						"kind":       "milestone",
						"name":       "里程碑M2",
						"depends_on": []map[string]any{{"target_id": "m1", "edge_kind": "blocks"}},
						"status":     "active",
					})
				case 2:
					return scriptedToolCall("call_s4_spawn_m2_blocked", "session_spawn", map[string]any{
						"title":        "应被拦截的M2任务",
						"input":        "[S4_CHILD_M2] never run",
						"domain_swarm": "m2",
					})
				case 3:
					mu.Lock()
					blockedM2ToolResult = req.ToolsAfterLastUser[2].Content
					mu.Unlock()
					return scriptedToolCall("call_s4_spawn_m1", "session_spawn", map[string]any{
						"title":     "M1下级任务",
						"input":     "[S4_CHILD_M1] 执行M1",
						"milestone": "m1",
					})
				case 4:
					handle := extractToolJSONField(req.ToolsAfterLastUser[3].Content, "handle")
					mu.Lock()
					spawnedM1ChildID = handle
					mu.Unlock()
					return scriptedToolCall("call_s4_output", "job_output", map[string]any{
						"handle":  handle,
						"wait_ms": 20000,
					})
				default:
					return scriptedText("S4完成")
				}
			case strings.Contains(req.LastUserText, "[S4_CHILD_M1]"):
				return scriptedText("M1子任务已完成")
			default:
				return scriptedText("ok")
			}
		})

		ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
		defer cancel()

		parentID := "s-e2e-s4-parent"
		if _, err := fix.driver.CreateSession(ctx, port.CreateSessionRequest{
			SessionID: parentID, Title: "S4父会话", WorkspaceID: fix.workspaceID,
		}); err != nil {
			t.Fatalf("CreateSession: %v", err)
		}
		if _, err := fix.driver.StartTurn(ctx, port.TurnRequest{
			SessionID: parentID, ClientMsgID: "msg-s4-1", Text: "[S4_PARENT]",
		}); err != nil {
			t.Fatalf("StartTurn: %v", err)
		}
		fix.waitTurnTerminal(t, parentID, 45*time.Second)

		mu.Lock()
		gotBlocked := blockedM2ToolResult
		gotChildM1 := spawnedM1ChildID
		mu.Unlock()

		if !strings.Contains(gotBlocked, "里程碑未就绪") || !strings.Contains(gotBlocked, "m1") {
			t.Fatalf("session_spawn{milestone:m2} should be blocked by m1 dependency gate, got tool result: %q", gotBlocked)
		}
		if gotChildM1 == "" {
			t.Fatal("session_spawn{milestone:m1} did not succeed")
		}

		subList, err := fix.driver.SubagentList(ctx, parentID)
		if err != nil {
			t.Fatalf("SubagentList: %v", err)
		}
		if len(subList.Subsessions) != 1 || subList.Subsessions[0].SessionID != gotChildM1 || subList.Subsessions[0].MilestoneID != "m1" {
			t.Fatalf("SubagentList should contain only M1 child %s under milestone m1, got: %+v", gotChildM1, subList.Subsessions)
		}
		var hasM1, hasM2 bool
		for _, ms := range subList.Milestones {
			if ms.ID == "m1" && ms.Title == "里程碑M1" {
				hasM1 = true
			}
			if ms.ID == "m2" && ms.Title == "里程碑M2" && slices.Contains(ms.DependsOn, "m1") {
				hasM2 = true
			}
		}
		if !hasM1 || !hasM2 {
			t.Fatalf("SubagentList.Milestones missing expected m1/m2: %+v", subList.Milestones)
		}
	})

	// ---- Scenario 5 ----
	t.Run("Scenario5_HostAuthQuotaCloseAndCascadeDelete", func(t *testing.T) {
		var mu sync.Mutex
		var childA, childB, childC string
		var thirdQuotaErr string

		fix := newFrontendE2EFixture(t, binDir, sessiondBin, 2, func(ctx context.Context, req scriptedLLMRequest) scriptedLLMResponse {
			switch {
			case strings.Contains(req.LastUserText, "[S5_SPAWN_TWO]"):
				switch len(req.ToolsAfterLastUser) {
				case 0:
					return scriptedToolCall("call_s5_a", "session_spawn", map[string]any{
						"title": "配额子A",
						"input": "[S5_CHILD_A] run",
					})
				case 1:
					handleA := extractToolJSONField(req.ToolsAfterLastUser[0].Content, "handle")
					mu.Lock()
					childA = handleA
					mu.Unlock()
					return scriptedToolCall("call_s5_b", "session_spawn", map[string]any{
						"title": "配额子B",
						"input": "[S5_CHILD_B] run",
					})
				case 2:
					handleB := extractToolJSONField(req.ToolsAfterLastUser[1].Content, "handle")
					mu.Lock()
					childB = handleB
					mu.Unlock()
					return scriptedToolCall("call_s5_out_a", "job_output", map[string]any{
						"handle":  handleAOrEmpty(childA, req.ToolsAfterLastUser[0].Content),
						"wait_ms": 20000,
					})
				case 3:
					mu.Lock()
					b := childB
					mu.Unlock()
					return scriptedToolCall("call_s5_out_b", "job_output", map[string]any{
						"handle":  b,
						"wait_ms": 20000,
					})
				case 4:
					// Quota is 2; 3rd spawn must be rejected.
					return scriptedToolCall("call_s5_c_denied", "session_spawn", map[string]any{
						"title": "超配额子C",
						"input": "[S5_CHILD_C] should fail",
					})
				default:
					mu.Lock()
					thirdQuotaErr = req.ToolsAfterLastUser[4].Content
					mu.Unlock()
					return scriptedText("已建两个下级且第三个被配额拦截")
				}
			case strings.Contains(req.LastUserText, "[S5_CLOSE_A_AND_SPAWN_C]"):
				mu.Lock()
				handleA := childA
				mu.Unlock()
				switch len(req.ToolsAfterLastUser) {
				case 0:
					return scriptedToolCall("call_s5_close_a", "job_close", map[string]any{
						"handle": handleA,
					})
				case 1:
					return scriptedToolCall("call_s5_c_ok", "session_spawn", map[string]any{
						"title": "释放配额后子C",
						"input": "[S5_CHILD_C] run after close",
					})
				case 2:
					handleC := extractToolJSONField(req.ToolsAfterLastUser[1].Content, "handle")
					mu.Lock()
					childC = handleC
					mu.Unlock()
					return scriptedToolCall("call_s5_out_c", "job_output", map[string]any{
						"handle":  handleC,
						"wait_ms": 20000,
					})
				default:
					return scriptedText("job_close释放配额后子C运行完成")
				}
			case strings.Contains(req.LastUserText, "[S5_CHILD_A]"),
				strings.Contains(req.LastUserText, "[S5_CHILD_B]"),
				strings.Contains(req.LastUserText, "[S5_CHILD_C]"),
				strings.Contains(req.LastUserText, "[S5_FRONTEND_TURN]"):
				return scriptedText("S5子回合完成")
			default:
				return scriptedText("ok")
			}
		})

		ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
		defer cancel()

		parentID := "s-e2e-s5-parent"
		strangerID := "s-e2e-s5-stranger"
		for _, id := range []string{parentID, strangerID} {
			if _, err := fix.driver.CreateSession(ctx, port.CreateSessionRequest{
				SessionID: id, Title: id, WorkspaceID: fix.workspaceID,
			}); err != nil {
				t.Fatalf("CreateSession(%s): %v", id, err)
			}
		}

		// 1) Parent spawns 2 children (hitting ChildSpawnMaxPerParent=2); 3rd is rejected.
		if _, err := fix.driver.StartTurn(ctx, port.TurnRequest{
			SessionID: parentID, ClientMsgID: "msg-s5-1", Text: "[S5_SPAWN_TWO]",
		}); err != nil {
			t.Fatalf("StartTurn S5_SPAWN_TWO: %v", err)
		}
		fix.waitTurnTerminal(t, parentID, 45*time.Second)

		mu.Lock()
		gotA, gotB, gotQuotaErr := childA, childB, thirdQuotaErr
		mu.Unlock()
		if gotA == "" || gotB == "" {
			t.Fatalf("missing childA=%q or childB=%q", gotA, gotB)
		}
		if !strings.Contains(gotQuotaErr, "上限") && !strings.Contains(gotQuotaErr, "SESSION_BUSY") {
			t.Fatalf("3rd session_spawn should fail due to ChildSpawnMaxPerParent=2, got: %q", gotQuotaErr)
		}

		// 2) Host connection authorization:
		//    - Stranger host calling turn.on / turn.off / session.archive on childA -> SESSION_NOT_FOUND
		//    - Child host (subsession) calling turn.on on childB -> SESSION_NOT_FOUND
		//    - Frontend driver calling turn.on on childA -> allowed
		if _, err := fix.driver.StartTurn(ctx, port.TurnRequest{
			SessionID: strangerID, ClientMsgID: "msg-s5-stranger-boot", Text: "boot stranger",
		}); err != nil {
			t.Fatalf("StartTurn stranger: %v", err)
		}
		fix.waitTurnTerminal(t, strangerID, 30*time.Second)

		strangerHost := dialRegisteredHostForAuthProbe(t, fix.pipePath, fix.stateDir, strangerID, fix.hubApp)
		for _, method := range []string{contracthub.MethodTurnOn, contracthub.MethodTurnOff, contracthub.MethodSessionArchive} {
			params := map[string]any{"session_id": gotA}
			if method == contracthub.MethodTurnOn {
				params["input"] = map[string]any{"text": "越界"}
			}
			reply := strangerHost.requestAllowError(method, params)
			if reply.Error == nil || reply.Error.Code != contracthub.ErrCodeSessionNotFound {
				t.Fatalf("stranger host %s(%s) expected SESSION_NOT_FOUND, got %+v", method, gotA, reply.Error)
			}
		}

		// Register a child host connection (with parent block) and verify it cannot drive sibling childB.
		subAuthHost := dialRegisteredChildHostForAuthProbe(t, fix.pipePath, fix.stateDir, gotA, parentID, fix.hubApp)
		subDenied := subAuthHost.requestAllowError(contracthub.MethodTurnOn, map[string]any{
			"session_id": gotB,
			"input":      map[string]any{"text": "子越界"},
		})
		if subDenied.Error == nil || subDenied.Error.Code != contracthub.ErrCodeSessionNotFound {
			t.Fatalf("child host turn.on(%s) expected SESSION_NOT_FOUND, got %+v", gotB, subDenied.Error)
		}
		// Close probe connections cleanly so they don't hold extra leases during close/delete.
		strangerHost.closeNow()
		subAuthHost.closeNow()

		// Frontend driver turn.on on childA must succeed.
		feTurn, err := fix.driver.StartTurn(ctx, port.TurnRequest{
			SessionID: gotA, ClientMsgID: "msg-s5-fe", Text: "[S5_FRONTEND_TURN] 前端直发",
		})
		if err != nil || !feTurn.Accepted {
			t.Fatalf("frontend turn.on on childA failed: receipt=%+v err=%v", feTurn, err)
		}
		fix.waitTurnIDTerminal(t, gotA, feTurn.TurnID, 30*time.Second)

		// 3) job_close(childA) detaches edge and frees quota so childC can be spawned.
		s5CloseTurn, err := fix.driver.StartTurn(ctx, port.TurnRequest{
			SessionID: parentID, ClientMsgID: "msg-s5-2", Text: "[S5_CLOSE_A_AND_SPAWN_C]",
		})
		if err != nil {
			t.Fatalf("StartTurn S5_CLOSE_A_AND_SPAWN_C: %v", err)
		}
		fix.waitTurnIDTerminal(t, parentID, s5CloseTurn.TurnID, 45*time.Second)

		mu.Lock()
		gotC := childC
		mu.Unlock()
		if gotC == "" {
			t.Fatal("childC was not spawned after job_close freed quota")
		}
		subList, err := fix.driver.SubagentList(ctx, parentID)
		if err != nil {
			t.Fatalf("SubagentList after job_close: %v", err)
		}
		if _, hasA := subagentBySubID(subList.Subsessions, gotA); hasA {
			t.Fatalf("childA should be detached from parent SubagentList after job_close: %+v", subList.Subsessions)
		}
		if _, hasB := subagentBySubID(subList.Subsessions, gotB); !hasB {
			t.Fatalf("childB should still be active in SubagentList: %+v", subList.Subsessions)
		}
		if _, hasC := subagentBySubID(subList.Subsessions, gotC); !hasC {
			t.Fatalf("childC should be active in SubagentList: %+v", subList.Subsessions)
		}

		// 4) Frontend session.delete(parentID) cascades DFS close to remaining children (childB, childC)
		//    and cleans both sides' edges & index entries.
		if err := fix.driver.Delete(ctx, parentID); err != nil {
			t.Fatalf("frontend Delete(%s): %v", parentID, err)
		}
		afterList, err := fix.driver.ListSessions(ctx)
		if err != nil {
			t.Fatalf("ListSessions after Delete: %v", err)
		}
		for _, gone := range []string{parentID, gotB, gotC} {
			for _, row := range afterList {
				if row.SessionID == gone {
					t.Fatalf("session %s still present in session.list after cascade delete", gone)
				}
			}
		}
		// Wait briefly for killed/drained child processes to exit so t.TempDir cleanup succeeds on Windows.
		waitFor(t, 10*time.Second, "remaining hosts cleared", func() bool {
			return !slices.Contains(fix.hubApp.LiveSessionIDs(), parentID) &&
				!slices.Contains(fix.hubApp.LiveSessionIDs(), gotB) &&
				!slices.Contains(fix.hubApp.LiveSessionIDs(), gotC)
		})
	})
}

// ── Test Harness & Scripted OpenAI Provider ─────────────────────────────────

type scriptedToolResult struct {
	CallID  string
	Content string
}

type scriptedLLMRequest struct {
	Model              string
	LastUserText       string
	ToolsAfterLastUser []scriptedToolResult
}

type scriptedLLMResponse struct {
	Text      string
	ToolCalls []scriptedToolCallSpec
}

type scriptedToolCallSpec struct {
	ID   string
	Name string
	Args map[string]any
}

func scriptedText(text string) scriptedLLMResponse {
	return scriptedLLMResponse{Text: text}
}

func scriptedToolCall(id, name string, args map[string]any) scriptedLLMResponse {
	return scriptedLLMResponse{
		ToolCalls: []scriptedToolCallSpec{{ID: id, Name: name, Args: args}},
	}
}

func handleAOrEmpty(cached, raw string) string {
	if cached != "" {
		return cached
	}
	return extractToolJSONField(raw, "handle")
}

func extractToolJSONField(raw, field string) string {
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return ""
	}
	val, _ := m[field].(string)
	return strings.TrimSpace(val)
}

func extractMessageText(raw any) string {
	switch v := raw.(type) {
	case string:
		return v
	case []any:
		var sb strings.Builder
		for _, part := range v {
			if obj, ok := part.(map[string]any); ok {
				if txt, ok := obj["text"].(string); ok {
					sb.WriteString(txt)
				}
			}
		}
		return sb.String()
	default:
		return ""
	}
}

func parseScriptedLLMRequest(body []byte) (scriptedLLMRequest, error) {
	var payload struct {
		Model    string `json:"model"`
		Messages []struct {
			Role       string `json:"role"`
			Content    any    `json:"content"`
			ToolCallID string `json:"tool_call_id"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return scriptedLLMRequest{}, err
	}
	lastUserIdx := -1
	for i, msg := range payload.Messages {
		if msg.Role == "user" {
			lastUserIdx = i
		}
	}
	req := scriptedLLMRequest{Model: payload.Model}
	if lastUserIdx >= 0 {
		req.LastUserText = extractMessageText(payload.Messages[lastUserIdx].Content)
		for _, msg := range payload.Messages[lastUserIdx+1:] {
			if msg.Role == "tool" {
				req.ToolsAfterLastUser = append(req.ToolsAfterLastUser, scriptedToolResult{
					CallID:  msg.ToolCallID,
					Content: extractMessageText(msg.Content),
				})
			}
		}
	}
	return req, nil
}

func writeScriptedSSEResponse(t *testing.T, w http.ResponseWriter, resp scriptedLLMResponse) {
	t.Helper()
	w.Header().Set("Content-Type", "text/event-stream")
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	if len(resp.ToolCalls) > 0 {
		calls := make([]map[string]any, 0, len(resp.ToolCalls))
		for idx, tc := range resp.ToolCalls {
			argsJSON, _ := json.Marshal(tc.Args)
			calls = append(calls, map[string]any{
				"index": idx,
				"id":    tc.ID,
				"type":  "function",
				"function": map[string]any{
					"name":      tc.Name,
					"arguments": string(argsJSON),
				},
			})
		}
		writeSSELine(t, w, flusher, map[string]any{
			"choices": []any{map[string]any{
				"index":         0,
				"delta":         map[string]any{"tool_calls": calls},
				"finish_reason": "tool_calls",
			}},
		})
	} else {
		writeSSELine(t, w, flusher, map[string]any{
			"choices": []any{map[string]any{
				"index":         0,
				"delta":         map[string]any{"content": resp.Text},
				"finish_reason": nil,
			}},
		})
		writeSSELine(t, w, flusher, map[string]any{
			"choices": []any{map[string]any{
				"index":         0,
				"delta":         map[string]any{},
				"finish_reason": "stop",
			}},
		})
	}
	_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
	flusher.Flush()
}

func writeSSELine(t *testing.T, w http.ResponseWriter, flusher http.Flusher, payload map[string]any) {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal SSE chunk: %v", err)
	}
	_, _ = fmt.Fprintf(w, "data: %s\n\n", raw)
	flusher.Flush()
}

type turnTerminalEvent struct {
	kind    string
	turnID  string
	payload string
}

type frontendE2EFixture struct {
	t                      *testing.T
	binDir                 string
	sessiondBin            string
	dataRoot               string
	storePath              string
	stateDir               string
	pipePath               string
	workspaceID            string
	childSpawnMaxPerParent int
	hubLogs                *syncLog
	sessiondLogs           *syncLog
	hubApp                 *boot.HubApp
	served                 chan error
	driver                 *hubclient.Client
	pushes                 <-chan port.Push

	obsMu      sync.Mutex
	turnDoneCh map[string]chan turnTerminalEvent
	turnCounts map[string]int
	obsStop    chan struct{}
	obsWG      sync.WaitGroup
}

func newFrontendE2EFixture(
	t *testing.T,
	binDir, sessiondBin string,
	childSpawnMax int,
	handler func(context.Context, scriptedLLMRequest) scriptedLLMResponse,
) *frontendE2EFixture {
	t.Helper()
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer r.Body.Close()
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		req, err := parseScriptedLLMRequest(body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		resp := handler(r.Context(), req)
		writeScriptedSSEResponse(t, w, resp)
	}))
	t.Cleanup(provider.Close)

	writeTestAccountsYAML(t, binDir, provider.URL)

	dataRoot := t.TempDir()
	storePath := filepath.Join(dataRoot, "sessions")
	stateDir := filepath.Join(dataRoot, "state")
	wsDir := t.TempDir()
	for _, dir := range []string{storePath, stateDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
	}
	wsRepo, err := storeworkspace.NewRepoWithStore(dataRoot)
	if err != nil {
		t.Fatalf("NewRepoWithStore: %v", err)
	}
	wsInfo, err := wsRepo.Create("e2e-workspace", wsDir, "")
	if err != nil {
		t.Fatalf("wsRepo.Create: %v", err)
	}

	pipePath := driverPipePath(t)
	fix := &frontendE2EFixture{
		t:                      t,
		binDir:                 binDir,
		sessiondBin:            sessiondBin,
		dataRoot:               dataRoot,
		storePath:              storePath,
		stateDir:               stateDir,
		pipePath:               pipePath,
		workspaceID:            wsInfo.ID,
		childSpawnMaxPerParent: childSpawnMax,
		hubLogs:                &syncLog{},
		sessiondLogs:           &syncLog{},
		turnDoneCh:             map[string]chan turnTerminalEvent{},
		turnCounts:             map[string]int{},
	}
	fix.startHub(t, "boot-e2e-1")
	fix.dialDriverAndObserve(t, "driver-e2e-1")
	t.Cleanup(func() {
		fix.stopObserver()
		if fix.driver != nil {
			_ = fix.driver.Close()
		}
		if fix.hubApp != nil {
			_, _ = fix.hubApp.StopSessiondHosts(true, 3000)
			_ = fix.hubApp.Shutdown()
			if fix.served != nil {
				<-fix.served
			}
		}
	})
	return fix
}

func (f *frontendE2EFixture) startHub(t *testing.T, bootID string) {
	t.Helper()
	launcher, err := hubapp.NewSessiondLauncher(hubapp.SessiondLauncherOptions{
		Binary:    f.sessiondBin,
		StorePath: f.storePath,
		StateDir:  f.stateDir,
		PipePath:  f.pipePath,
		Out:       f.sessiondLogs,
		ErrOut:    f.sessiondLogs,
	})
	if err != nil {
		t.Fatalf("NewSessiondLauncher: %v", err)
	}
	app, err := boot.RunHub(boot.HubOptions{
		Version:                "frontend-hub-sessiond-e2e",
		Out:                    f.hubLogs,
		StateDir:               f.stateDir,
		PipePath:               f.pipePath,
		StorePath:              f.storePath,
		Launcher:               launcher,
		HistoryWindow:          limit.Get().HistoryWindow,
		Limits:                 apphub.LRULimits{MaxLiveHosts: 8, MaxIdleMinutes: 15},
		ChildSpawnMaxPerParent: f.childSpawnMaxPerParent,
		BootID:                 bootID,
		Now:                    time.Now,
	})
	if err != nil {
		t.Fatalf("RunHub(%s): %v\n%s", bootID, err, f.hubLogs.String())
	}
	served := make(chan error, 1)
	go func() { served <- app.Serve() }()
	f.hubApp = app
	f.served = served
}

func (f *frontendE2EFixture) restartHub(t *testing.T) {
	t.Helper()
	f.stopObserver()
	if f.driver != nil {
		_ = f.driver.Close()
		f.driver = nil
	}
	if f.hubApp != nil {
		if err := f.hubApp.Shutdown(); err != nil {
			t.Fatalf("hub Shutdown before restart: %v", err)
		}
		if err := <-f.served; err != nil {
			t.Fatalf("hub Serve before restart: %v", err)
		}
		f.hubApp = nil
	}
	f.startHub(t, fmt.Sprintf("boot-e2e-restart-%d", time.Now().UnixNano()))
	f.dialDriverAndObserve(t, fmt.Sprintf("driver-e2e-restart-%d", time.Now().UnixNano()))
}

func (f *frontendE2EFixture) dialDriverAndObserve(t *testing.T, driverID string) {
	t.Helper()
	client, err := boot.DialDriver(context.Background(), boot.DriverDialOptions{
		StateDir: f.stateDir,
		PipePath: f.pipePath,
		DriverID: driverID,
		Kind:     "gui",
		Out:      io.Discard,
	})
	if err != nil {
		t.Fatalf("DialDriver(%s): %v", driverID, err)
	}
	pushes, err := client.Observe(context.Background(), port.ObservationOptions{
		ObserverID: "obs-" + driverID,
		DriverID:   driverID,
		Kind:       "gui",
		QueueCap:   512,
	})
	if err != nil {
		_ = client.Close()
		t.Fatalf("Observe: %v", err)
	}
	syncedTimer := time.NewTimer(10 * time.Second)
	defer syncedTimer.Stop()
waitSync:
	for {
		select {
		case push, ok := <-pushes:
			if !ok {
				t.Fatal("observer closed before synced")
			}
			if push.Method == port.PushSynced {
				break waitSync
			}
		case <-syncedTimer.C:
			t.Fatal("observer did not receive synced")
		}
	}

	f.driver = client
	f.pushes = pushes
	f.obsStop = make(chan struct{})
	f.obsWG.Add(1)
	go f.runObserverLoop(client, pushes, f.obsStop)
}

func (f *frontendE2EFixture) stopObserver() {
	if f.obsStop != nil {
		close(f.obsStop)
		f.obsWG.Wait()
		f.obsStop = nil
	}
}

func (f *frontendE2EFixture) runObserverLoop(client *hubclient.Client, pushes <-chan port.Push, stop <-chan struct{}) {
	defer f.obsWG.Done()
	for {
		select {
		case <-stop:
			return
		case push, ok := <-pushes:
			if !ok {
				return
			}
			if !push.IsEvent() {
				continue
			}
			ev, ok := push.HostEvent()
			if !ok {
				continue
			}
			switch ev.Kind {
			case contracthub.HostEventApprovalOpened:
				var payload contracthub.ApprovalEventPayload
				if json.Unmarshal(ev.Payload, &payload) == nil && payload.DecisionID != "" {
					optionID := chooseAllowOption(payload.Interaction)
					if optionID != "" {
						go func(sessID, decID, optID string) {
							ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
							defer cancel()
							_, _ = client.AnswerInteraction(ctx, port.AnswerRequest{
								SessionID:     sessID,
								InteractionID: decID,
								OptionID:      optID,
								ClientMsgID:   "approve-" + decID,
							})
						}(push.SessionID, payload.DecisionID, optionID)
					}
				}
			case contracthub.HostEventTurnCompleted, contracthub.HostEventTurnFailed, contracthub.HostEventTurnInterrupted:
				var meta struct {
					TurnID string `json:"turn_id"`
				}
				_ = json.Unmarshal(ev.Payload, &meta)
				f.obsMu.Lock()
				f.turnCounts[push.SessionID]++
				ch := f.turnDoneCh[push.SessionID]
				if ch == nil {
					ch = make(chan turnTerminalEvent, 16)
					f.turnDoneCh[push.SessionID] = ch
				}
				select {
				case ch <- turnTerminalEvent{kind: ev.Kind, turnID: meta.TurnID, payload: string(ev.Payload)}:
				default:
				}
				f.obsMu.Unlock()
			}
		}
	}
}

func (f *frontendE2EFixture) waitTurnTerminal(t *testing.T, sessionID string, timeout time.Duration) string {
	t.Helper()
	return f.waitTurnIDTerminal(t, sessionID, "", timeout)
}

func (f *frontendE2EFixture) waitTurnIDTerminal(t *testing.T, sessionID, wantTurnID string, timeout time.Duration) string {
	t.Helper()
	f.obsMu.Lock()
	ch := f.turnDoneCh[sessionID]
	if ch == nil {
		ch = make(chan turnTerminalEvent, 16)
		f.turnDoneCh[sessionID] = ch
	}
	f.obsMu.Unlock()

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case ev := <-ch:
			if wantTurnID != "" && ev.turnID != "" && ev.turnID != wantTurnID {
				continue
			}
			if ev.kind != contracthub.HostEventTurnCompleted {
				t.Fatalf("session %s turn ended with %s (want turn.completed) payload=%s; sessiondLogs=\n%s",
					sessionID, ev.kind, ev.payload, tail(f.sessiondLogs.String(), 3000))
			}
			return ev.kind
		case <-timer.C:
			t.Fatalf("session %s turn %q did not finish within %s; hubLogs=\n%s\nsessiondLogs=\n%s",
				sessionID, wantTurnID, timeout, tail(f.hubLogs.String(), 2000), tail(f.sessiondLogs.String(), 3000))
			return ""
		}
	}
}

func (f *frontendE2EFixture) hubWorkspaceOf(sessionID string) (string, bool) {
	wsRepo, err := storeworkspace.NewRepoWithStore(f.dataRoot)
	if err != nil {
		return "", false
	}
	ws, ok := wsRepo.SessionWorkspace(sessionID)
	return ws.ID, ok
}

func (f *frontendE2EFixture) assertSessionTopologyAndProvenanceOnDisk(t *testing.T, parentID, childID, wantMilestone string) {
	t.Helper()
	allowMulti := true
	stores, err := store.OpenStores(f.dataRoot, storeroot.Settings{AllowMultiProcess: &allowMulti})
	if err != nil {
		t.Fatalf("OpenStores: %v", err)
	}
	defer func() { _ = stores.Close() }()

	topoStore := sessiontopology.New(stores.Layout, func(id string) (string, bool) {
		return f.workspaceID, true
	})

	waitFor(t, 5*time.Second, "disk topology & provenance", func() bool {
		prov, pErr := topoStore.ReadProvenance(context.Background(), childID)
		if pErr != nil || !slices.Contains(prov.Parents, parentID) || prov.Launch == nil {
			return false
		}
		edges, lErr := topoStore.ListTopo(context.Background(), parentID)
		if lErr != nil {
			return false
		}
		for _, e := range edges {
			if e.ChildID == childID && e.Active && e.MilestoneID == wantMilestone {
				return true
			}
		}
		return false
	})
}

func chooseAllowOption(view *contracthub.InteractionView) string {
	if view == nil || len(view.Options) == 0 {
		return "allow"
	}
	for _, opt := range view.Options {
		low := strings.ToLower(opt.ID + " " + opt.Label)
		if strings.Contains(low, "allow") || strings.Contains(low, "approve") || strings.Contains(opt.Label, "允许") {
			return opt.ID
		}
	}
	return view.Options[0].ID
}

func findSessionSummary(t *testing.T, rows []port.SessionSummary, id string) port.SessionSummary {
	t.Helper()
	for _, row := range rows {
		if row.SessionID == id {
			return row
		}
	}
	t.Fatalf("session.list missing %q in %+v", id, rows)
	return port.SessionSummary{}
}

func snapshotHasAssistantText(snap port.Snapshot, needle string) bool {
	for _, row := range snap.Rows {
		if row.Role == "assistant" && strings.Contains(row.Content, needle) {
			return true
		}
	}
	return false
}

func writeTestAccountsYAML(t *testing.T, binDir, baseURL string) {
	t.Helper()
	dir := filepath.Join(binDir, "config")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("mkdir config: %v", err)
	}
	entry := func(name string) string {
		return fmt.Sprintf("  %s:\n    - model: test-model\n      base_url: %s\n      api_key: test-key\n", name, baseURL)
	}
	body := "defaults:\n  provider: openai\n  max_tokens: 1024\nroles:\n" +
		entry("agent") + entry("subagent") + entry("teammate") + entry("goalplan")
	if err := os.WriteFile(filepath.Join(dir, "accounts.yaml"), []byte(body), 0o600); err != nil {
		t.Fatalf("write accounts.yaml: %v", err)
	}
}

// ── Host Connection Auth Probe Helpers (Scenario 5) ─────────────────────────

type authProbeHost struct {
	t      *testing.T
	conn   io.ReadWriteCloser
	extra  io.Closer
	reader *contracthub.FrameReader
	writer *contracthub.FrameWriter
	next   uint64
	upid   contracthub.UPID
}

func dialRegisteredHostForAuthProbe(t *testing.T, pipePath, stateDir, sessionID string, hubApp *boot.HubApp) *authProbeHost {
	t.Helper()
	_, _ = hubApp.StopSessiondHosts(false, 5000)
	// Wait until sessionID has no live host.
	waitFor(t, 5*time.Second, "stranger host unbound", func() bool {
		return !slices.Contains(hubApp.LiveSessionIDs(), sessionID)
	})

	h := dialAuthProbeConn(t, pipePath, stateDir, "auth-probe-"+sessionID)
	reply := h.mustRequest(contracthub.MethodHostRegister, map[string]any{
		"upid": contracthub.UPID{
			SessionID: sessionID,
			Epoch:     0,
			PID:       9001,
			StartedAt: time.Now().UTC().Add(-time.Minute),
		},
	})
	var res struct {
		Lease contracthub.Lease `json:"lease"`
	}
	if err := reply.DecodeResult(&res); err == nil {
		h.upid = res.Lease.UPID
	}
	return h
}

func dialRegisteredChildHostForAuthProbe(t *testing.T, pipePath, stateDir, childID, parentID string, hubApp *boot.HubApp) *authProbeHost {
	t.Helper()
	// Ensure childID is unbound before registering probe child host.
	_, _ = hubApp.StopSessiondHosts(false, 5000)
	waitFor(t, 5*time.Second, "child host unbound", func() bool {
		return !slices.Contains(hubApp.LiveSessionIDs(), childID)
	})

	h := dialAuthProbeConn(t, pipePath, stateDir, "auth-probe-child-"+childID)
	parentUPID := contracthub.UPID{
		SessionID: parentID,
		Epoch:     1,
		PID:       9002,
		StartedAt: time.Now().UTC().Add(-time.Minute),
	}.Key()
	reply := h.mustRequest(contracthub.MethodHostRegister, map[string]any{
		"upid": contracthub.UPID{
			SessionID: childID,
			Epoch:     0,
			PID:       9003,
			StartedAt: time.Now().UTC().Add(-time.Minute),
		},
		"parent": map[string]any{
			"sub_id":      childID,
			"parent_upid": parentUPID,
		},
	})
	var res struct {
		Lease contracthub.Lease `json:"lease"`
	}
	if err := reply.DecodeResult(&res); err == nil {
		h.upid = res.Lease.UPID
	}
	return h
}

func dialAuthProbeConn(t *testing.T, pipePath, stateDir, driverID string) *authProbeHost {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, err := hubwire.Dial(ctx, pipePath, 10*time.Second)
	if err != nil {
		t.Fatalf("Dial(%s): %v", pipePath, err)
	}
	readSide, writeSide, writeExtra, err := hubwire.SplitDuplex(conn)
	if err != nil {
		_ = conn.Close()
		t.Fatalf("SplitDuplex: %v", err)
	}
	h := &authProbeHost{
		t:      t,
		conn:   conn,
		extra:  writeExtra,
		reader: contracthub.NewFrameReader(readSide),
		writer: contracthub.NewFrameWriter(writeSide),
	}
	t.Cleanup(h.closeNow)
	h.mustRequest(contracthub.MethodHello, map[string]any{
		"install_id": boot.DeriveInstallID(stateDir),
		"driver_id":  driverID,
		"kind":       "host",
	})
	return h
}

func (h *authProbeHost) closeNow() {
	if h.conn != nil && h.upid.SessionID != "" && h.upid.Epoch > 0 {
		_ = h.requestAllowError(contracthub.MethodHostDeregister, map[string]any{
			"upid": h.upid,
		})
		h.upid = contracthub.UPID{}
	}
	if h.extra != nil {
		_ = h.extra.Close()
		h.extra = nil
	}
	if h.conn != nil {
		_ = h.conn.Close()
		h.conn = nil
	}
}

func (h *authProbeHost) requestAllowError(method string, params any) contracthub.Frame {
	h.t.Helper()
	h.next++
	id := fmt.Sprintf("auth-%d", h.next)
	frame, err := contracthub.NewRequestFrame(id, method, params)
	if err != nil {
		h.t.Fatalf("NewRequestFrame(%s): %v", method, err)
	}
	if err := h.writer.WriteFrame(frame); err != nil {
		h.t.Fatalf("WriteFrame(%s): %v", method, err)
	}
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		reply, err := h.reader.ReadFrame()
		if err != nil {
			if errors.Is(err, io.EOF) {
				h.t.Fatalf("%s EOF", method)
			}
			h.t.Fatalf("ReadFrame(%s): %v", method, err)
		}
		if reply.IsRequest() || reply.ID != id {
			continue
		}
		return reply
	}
	h.t.Fatalf("%s timed out", method)
	return contracthub.Frame{}
}

func (h *authProbeHost) mustRequest(method string, params any) contracthub.Frame {
	h.t.Helper()
	reply := h.requestAllowError(method, params)
	if reply.Error != nil {
		h.t.Fatalf("%s rejected: %s %s", method, reply.Error.Code, reply.Error.Message)
	}
	return reply
}

// Unused import guard for startup if needed; keep clean.
var _ = startup.ExeSuffix
