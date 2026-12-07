package server

import (
	"context"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// TestSessionListEmptyDraftDedupWhenProjectDraftHasLiveHost 复现并回归：
// 启动产生的未关联空草稿（dormant）与项目下新建并已被只读 RPC 唤醒的空草稿（active + 活宿主，
// LastSeq=0、Title=""）并存时，session.list 只允许返回 1 条空草稿，不得同时返回两个「新会话」。
func TestSessionListEmptyDraftDedupWhenProjectDraftHasLiveHost(t *testing.T) {
	h := newHarness(t)
	t1 := fixedNow.Add(-2 * time.Minute)
	t2 := fixedNow.Add(-1 * time.Minute)

	mustPut(t, h.index, contracthub.SessionEntry{
		SessionID:    "s-unbound-draft",
		State:        contracthub.SessionStateDormant,
		UpdatedAt:    t1,
		LastActiveAt: t1,
	})
	mustPut(t, h.index, contracthub.SessionEntry{
		SessionID:    "s-seelex-draft",
		State:        contracthub.SessionStateDormant,
		UpdatedAt:    t2,
		LastActiveAt: t2,
	})

	// 模拟项目草稿被唤醒并注册活宿主（LastSeq 仍为 0，Title 仍为空）。
	host := h.dialAndHello()
	host.mustRequest(contracthub.MethodHostRegister, map[string]any{
		"upid": contracthub.UPID{SessionID: "s-seelex-draft", PID: 4101, StartedAt: fixedNow},
	})

	client := h.dialAndHello()
	result := decodeResult[sessionListResult](t, client.mustRequest(contracthub.MethodSessionList, map[string]any{}))
	if result.Count != 1 || len(result.Sessions) != 1 || result.Sessions[0].SessionID != "s-seelex-draft" {
		t.Fatalf("session.list returned duplicate empty drafts: count=%d sessions=%+v, want only [s-seelex-draft]",
			result.Count, result.Sessions)
	}
}

// TestSessionListEmptyDraftDedupWhenUnboundDraftHasLiveHost 复现并回归反向场景：
// 启动未关联空草稿先被唤醒（活宿主，LastSeq=0、Title=""），随后在项目下新建 dormant 空草稿时，
// session.list 只返回较新的项目草稿，不得同时挂着两个「新会话」。
func TestSessionListEmptyDraftDedupWhenUnboundDraftHasLiveHost(t *testing.T) {
	now := fixedNow
	leases := apphub.NewMemoryLeases()
	leases.Now = func() time.Time { return now }
	h := newHarnessWithPush(t, apphub.NewMemoryIndex(), leases, func() time.Time { return now }, apphub.NewFanout(apphub.FanoutOptions{}))

	mustPut(t, h.index, contracthub.SessionEntry{
		SessionID:    "s-unbound-live",
		State:        contracthub.SessionStateDormant,
		UpdatedAt:    now,
		LastActiveAt: now,
	})
	host := h.dialAndHello()
	host.mustRequest(contracthub.MethodHostRegister, map[string]any{
		"upid": contracthub.UPID{SessionID: "s-unbound-live", PID: 4102, StartedAt: now},
	})

	// 推进时钟后创建新的项目草稿（dormant）。
	now = now.Add(time.Minute)
	client := h.dialAndHello()
	client.mustRequest(contracthub.MethodSessionCreate, map[string]any{
		"session_id": "s-seelex-new",
		"state":      "dormant",
	})

	result := decodeResult[sessionListResult](t, client.mustRequest(contracthub.MethodSessionList, map[string]any{}))
	if result.Count != 1 || len(result.Sessions) != 1 || result.Sessions[0].SessionID != "s-seelex-new" {
		t.Fatalf("session.list returned duplicate empty drafts: count=%d sessions=%+v, want only [s-seelex-new]",
			result.Count, result.Sessions)
	}
}

// TestSessionListEmptyDraftPrefersAttachedDraftOverNewerUnattachedLiveDraft 验证竞态保护：
// 前端已 attach 到项目空草稿 s-seelex，而旧的未关联空草稿 s-unbound 延迟完成 host.register
// 导致 LastActiveAt 更新更晚时，session.list 仍优先保留被前端 attach 的 s-seelex，
// 避免前端因当前会话不在列表中而补行，造成双「新会话」。
func TestSessionListEmptyDraftPrefersAttachedDraftOverNewerUnattachedLiveDraft(t *testing.T) {
	now := fixedNow
	leases := apphub.NewMemoryLeases()
	leases.Now = func() time.Time { return now }
	h := newHarnessWithPush(t, apphub.NewMemoryIndex(), leases, func() time.Time { return now }, apphub.NewFanout(apphub.FanoutOptions{}))

	mustPut(t, h.index, contracthub.SessionEntry{
		SessionID:    "s-seelex-attached",
		State:        contracthub.SessionStateDormant,
		UpdatedAt:    now,
		LastActiveAt: now,
	})
	mustPut(t, h.index, contracthub.SessionEntry{
		SessionID:    "s-unbound-late-host",
		State:        contracthub.SessionStateDormant,
		UpdatedAt:    now.Add(-time.Minute),
		LastActiveAt: now.Add(-time.Minute),
	})

	// 前端显式 attach 到 s-seelex-attached。
	frontend := h.dialAndHello()
	frontend.mustRequest(contracthub.MethodObserverRegister, map[string]any{
		"observer_id": "gui-front-1",
		"driver_id":   "gui",
		"kind":        "gui",
		"queue_cap":   8,
		"filter": map[string]any{
			"session_ids": []string{"s-seelex-attached"},
		},
	})

	// 旧未关联草稿稍后完成宿主注册，LastActiveAt 反超 s-seelex-attached。
	now = now.Add(2 * time.Minute)
	host := h.dialAndHello()
	host.mustRequest(contracthub.MethodHostRegister, map[string]any{
		"upid": contracthub.UPID{SessionID: "s-unbound-late-host", PID: 4103, StartedAt: now},
	})

	client := h.dialAndHello()
	result := decodeResult[sessionListResult](t, client.mustRequest(contracthub.MethodSessionList, map[string]any{}))
	if result.Count != 1 || len(result.Sessions) != 1 || result.Sessions[0].SessionID != "s-seelex-attached" {
		t.Fatalf("session.list = %+v, want only attached empty draft [s-seelex-attached]", result.Sessions)
	}
}

// TestSessionListEmptyDraftPreservesMaterializedAndBusyAndPinnedSessions 确保去重不误伤：
// 1. 有历史消息（LastSeq > 0，即使无标题）
// 2. 有标题（Title != ""，如 Dot 私聊）
// 3. 被置顶（PinReasons 非空）
// 4. 正在运行首回合（LastSeq=0 且无标题，但 residency 记有 turn_active）
func TestSessionListEmptyDraftPreservesMaterializedAndBusyAndPinnedSessions(t *testing.T) {
	h := newHarness(t)
	t1 := fixedNow.Add(-4 * time.Minute)
	t2 := fixedNow.Add(-3 * time.Minute)
	t3 := fixedNow.Add(-2 * time.Minute)
	t4 := fixedNow.Add(-1 * time.Minute)

	mustPut(t, h.index, contracthub.SessionEntry{
		SessionID:    "s-has-history",
		State:        contracthub.SessionStateDormant,
		LastSeq:      3,
		UpdatedAt:    t1,
		LastActiveAt: t1,
	})
	mustPut(t, h.index, contracthub.SessionEntry{
		SessionID:    "s-titled",
		State:        contracthub.SessionStateDormant,
		Title:        "已有标题",
		UpdatedAt:    t2,
		LastActiveAt: t2,
	})
	mustPut(t, h.index, contracthub.SessionEntry{
		SessionID:    "s-pinned",
		State:        contracthub.SessionStateDormant,
		PinReasons:   []contracthub.PinReason{contracthub.PinReasonUserPinned},
		UpdatedAt:    t2,
		LastActiveAt: t2,
	})
	mustPut(t, h.index, contracthub.SessionEntry{
		SessionID:    "s-running-first-turn",
		State:        contracthub.SessionStateActive,
		UpdatedAt:    t3,
		LastActiveAt: t3,
	})
	h.server.residency.NoteTurnEvent("s-running-first-turn", contracthub.HostEventTurnStarted, []byte(`{"turn_id":"turn-1"}`))

	mustPut(t, h.index, contracthub.SessionEntry{
		SessionID:    "s-draft-old",
		State:        contracthub.SessionStateActive,
		UpdatedAt:    t3,
		LastActiveAt: t3,
	})
	mustPut(t, h.index, contracthub.SessionEntry{
		SessionID:    "s-draft-new",
		State:        contracthub.SessionStateDormant,
		UpdatedAt:    t4,
		LastActiveAt: t4,
	})

	client := h.dialAndHello()
	result := decodeResult[sessionListResult](t, client.mustRequest(contracthub.MethodSessionList, map[string]any{}))
	got := make(map[string]bool, len(result.Sessions))
	for _, entry := range result.Sessions {
		got[entry.SessionID] = true
	}
	want := []string{"s-has-history", "s-titled", "s-pinned", "s-running-first-turn", "s-draft-new"}
	if len(result.Sessions) != len(want) {
		t.Fatalf("session.list count=%d (%v), want %d (%v)", len(result.Sessions), got, len(want), want)
	}
	for _, id := range want {
		if !got[id] {
			t.Errorf("session.list missing expected session %q (got=%v)", id, got)
		}
	}
	if got["s-draft-old"] {
		t.Errorf("session.list unexpectedly kept older empty draft s-draft-old")
	}
}

// TestPruneEmptyDraftsDoesNotRemoveLiveHostDraft 确保后台回收只清理无活宿主的 dormant 空草稿，
// 不删除仍持有租约的活宿主索引行。
func TestPruneEmptyDraftsDoesNotRemoveLiveHostDraft(t *testing.T) {
	now := fixedNow
	leases := apphub.NewMemoryLeases()
	leases.Now = func() time.Time { return now }
	h := newHarnessWithPush(t, apphub.NewMemoryIndex(), leases, func() time.Time { return now }, apphub.NewFanout(apphub.FanoutOptions{}))

	expired := now.Add(-emptyDraftMaxAge - time.Hour)
	mustPut(t, h.index, contracthub.SessionEntry{
		SessionID:    "s-expired-dormant",
		State:        contracthub.SessionStateDormant,
		UpdatedAt:    expired,
		LastActiveAt: expired,
	})
	mustPut(t, h.index, contracthub.SessionEntry{
		SessionID:    "s-expired-live",
		State:        contracthub.SessionStateDormant,
		UpdatedAt:    expired,
		LastActiveAt: expired,
	})
	host := h.dialAndHello()
	host.mustRequest(contracthub.MethodHostRegister, map[string]any{
		"upid": contracthub.UPID{SessionID: "s-expired-live", PID: 4104, StartedAt: expired},
	})
	// 人为回拨 LastActiveAt 以模拟超龄活宿主草稿。
	entry, err := h.index.Get(context.Background(), "s-expired-live")
	if err != nil {
		t.Fatalf("index.Get(s-expired-live): %v", err)
	}
	entry.LastActiveAt = expired
	entry.UpdatedAt = expired
	mustPut(t, h.index, entry)

	h.server.pruneEmptyDrafts(context.Background(), now)

	if _, err := h.index.Get(context.Background(), "s-expired-dormant"); err == nil {
		t.Fatalf("expected expired dormant draft to be pruned")
	}
	if _, err := h.index.Get(context.Background(), "s-expired-live"); err != nil {
		t.Fatalf("expected live host draft to remain in index, got err: %v", err)
	}
}
