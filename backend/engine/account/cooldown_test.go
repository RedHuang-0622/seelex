package account

import (
	"context"
	"testing"
	"time"

	"github.com/RedHuang-0622/Seele/accountpool"
	"github.com/RedHuang-0622/Seele/agent"
	"github.com/RedHuang-0622/seelex/internal/model"
)

func TestCooldownTrackerLifecycle(t *testing.T) {
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	tracker := NewCooldownTracker()
	tracker.now = func() time.Time { return now }

	// FailureNone 不触发冷却
	tracker.RecordFailure("agent-1", FailureNone)
	if tracker.IsCoolingDown("agent-1") {
		t.Fatal("FailureNone must not trigger cooldown")
	}

	// FailureQuota 触发冷却
	tracker.RecordFailure("agent-1", FailureQuota)
	if !tracker.IsCoolingDown("agent-1") {
		t.Fatal("agent-1 should be cooling down after FailureQuota")
	}
	ids := tracker.CoolingDownIDs()
	if !ids["agent-1"] || len(ids) != 1 {
		t.Fatalf("CoolingDownIDs = %v, want {agent-1:true}", ids)
	}

	// 过期前仍在冷却，过期后自动解除
	now = now.Add(DefaultQuotaCooldown - time.Second)
	if !tracker.IsCoolingDown("agent-1") {
		t.Fatal("agent-1 should still be cooling down before expiry")
	}
	now = now.Add(time.Second)
	if tracker.IsCoolingDown("agent-1") {
		t.Fatal("agent-1 cooldown should expire after DefaultQuotaCooldown")
	}

	// Clear 立即解除冷却
	tracker.RecordFailure("agent-2", FailureAuth)
	if !tracker.IsCoolingDown("agent-2") {
		t.Fatal("agent-2 should be cooling down after FailureAuth")
	}
	tracker.Clear("agent-2")
	if tracker.IsCoolingDown("agent-2") {
		t.Fatal("agent-2 cooldown should be cleared")
	}
}

func TestManagerSelectorSkipsCoolingDownAndAllowsCrossProviderFailover(t *testing.T) {
	pool := accountpool.New[agent.Completer]()
	registerCompleterAccount(t, pool, "agent-1", "deepseek", "deepseek-chat")
	registerCompleterAccount(t, pool, "agent-2", "openai", "gpt-4o")
	registerCompleterAccount(t, pool, "subagent-1", "openai", "r1")

	manager := NewManager(
		[]model.AccountSpec{
			{Name: "agent-1", Provider: "deepseek", Model: "deepseek-chat", Role: model.RoleAgent},
			{Name: "agent-2", Provider: "openai", Model: "gpt-4o", Role: model.RoleAgent},
			{Name: "subagent-1", Provider: "openai", Model: "r1", Role: model.RoleSubAgent},
		},
		nil,
		"agent-1",
		pool,
	)

	// 选中 agent-1（deepseek）：正常请求先固定 agent-1，且 Predicate 允许其他 agent 角色账号
	// （含不同 provider 的 agent-2），以便 402 时能跨 provider 回退。
	if !manager.Select("agent-1") {
		t.Fatal("Select(agent-1) failed")
	}
	req := manager.Selector()(context.Background(), nil, nil)
	if req.AccountID != "agent-1" {
		t.Fatalf("req.AccountID = %q, want agent-1", req.AccountID)
	}
	if req.Predicate == nil || !req.Predicate(accountpool.AccountSnapshot{ID: "agent-2"}) {
		t.Fatal("predicate must allow healthy agent-2 across providers for failover")
	}
	if req.Predicate(accountpool.AccountSnapshot{ID: "subagent-1"}) {
		t.Fatal("predicate must still exclude non-agent role subagent-1")
	}

	// agent-1 进入冷却后，Selector 应自动取消固定并排除 agent-1，直接路由到 agent-2
	manager.Cooldown().RecordFailure("agent-1", FailureQuota)
	reqAfter := manager.Selector()(context.Background(), nil, nil)
	if reqAfter.AccountID != "" {
		t.Fatalf("reqAfter.AccountID = %q, want empty (unpinned from cooled-down agent-1)", reqAfter.AccountID)
	}
	if reqAfter.Predicate(accountpool.AccountSnapshot{ID: "agent-1"}) {
		t.Fatal("cooled-down agent-1 must be excluded while agent-2 is healthy")
	}
	if !reqAfter.Predicate(accountpool.AccountSnapshot{ID: "agent-2"}) {
		t.Fatal("healthy agent-2 must remain eligible")
	}

	// 若所有 agent 账号都进入冷却，不全部排除（保留请求以便上层尝试并输出明确耗尽错误）
	manager.Cooldown().RecordFailure("agent-2", FailureQuota)
	reqAllCooled := manager.Selector()(context.Background(), nil, nil)
	if !reqAllCooled.Predicate(accountpool.AccountSnapshot{ID: "agent-1"}) {
		t.Fatal("when all eligible accounts are cooled down, predicate must not exclude all of them")
	}
}
