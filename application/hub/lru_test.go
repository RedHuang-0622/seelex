package hub

import (
	"testing"
	"time"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// 本文件钉的是**判定**（无副作用）：wi-p3-lru 的两条纪律。
//  1. busy 的会话永不出现在结果里（哪怕因此超出 MaxLiveHosts）；
//  2. 空闲时长本身不淘汰；LastActiveAt 只决定容量超额时谁先走。
//
// 执行面（drain/kill/唤醒）的真进程判据在 boot/hub_lru_test.go。

func lruNow() time.Time { return time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC) }

func TestSelectEvictionsDropsLeastRecentlyActiveWhenOverCapacity(t *testing.T) {
	now := lruNow()
	limits := LRULimits{MaxLiveHosts: 4, MaxIdleMinutes: 15}
	candidates := []LRUCandidate{
		{SessionID: "s1", LastActiveAt: now.Add(-10 * time.Second)},
		{SessionID: "s2", LastActiveAt: now.Add(-30 * time.Second)},
		{SessionID: "s3", LastActiveAt: now.Add(-20 * time.Second)},
		{SessionID: "s4", LastActiveAt: now.Add(-5 * time.Second)},
		{SessionID: "s5", LastActiveAt: now.Add(-1 * time.Second)},
	}
	decisions := SelectEvictions(candidates, now, limits)
	if len(decisions) != 1 {
		t.Fatalf("5 个活宿主、上限 4：应淘汰 1 个，实际 %d 个（%v）", len(decisions), decisions)
	}
	if decisions[0].SessionID != "s2" {
		t.Fatalf("应先淘汰最久未活动的 s2，实际 %q", decisions[0].SessionID)
	}
	if decisions[0].Cause != EvictionOverCapacity {
		t.Fatalf("原因应为 over_capacity，实际 %q", decisions[0].Cause)
	}
	if decisions[0].LiveAfter != 4 {
		t.Fatalf("淘汰后应剩 4 个活宿主，实际 %d", decisions[0].LiveAfter)
	}
}

// TestSelectEvictionsExcludesBusyHostsFromCapacity 钉住 busy 的宿主完全在 LRU
// 范围之外：既不淘汰，也不占空闲会话的容量名额。
func TestSelectEvictionsExcludesBusyHostsFromCapacity(t *testing.T) {
	now := lruNow()
	limits := LRULimits{MaxLiveHosts: 2, MaxIdleMinutes: 15}
	for _, reason := range contracthub.BusyReasons() {
		t.Run(string(reason), func(t *testing.T) {
			candidates := []LRUCandidate{
				{SessionID: "busy", LastActiveAt: now.Add(-time.Hour), Busy: []contracthub.BusyReason{reason}},
				{SessionID: "fresh", LastActiveAt: now.Add(-time.Second)},
				{SessionID: "middle", LastActiveAt: now.Add(-time.Minute)},
			}
			decisions := SelectEvictions(candidates, now, limits)
			for _, decision := range decisions {
				if decision.SessionID == "busy" {
					t.Fatalf("busy(%s) 被淘汰了：%+v", reason, decision)
				}
			}
			// 非 busy 宿主恰好两个，未超过上限：busy 不得触发空闲淘汰。
			if len(decisions) != 0 {
				t.Fatalf("busy(%s) 不应挤占容量或触发淘汰，实际 %+v", reason, decisions)
			}
		})
	}
}

// TestSelectEvictionsCountsOnlyNonBusyHostsAgainstCapacity 钉住 LRU 的淘汰范围：
// 正在运行的会话不参与容量计算，不能挤占空闲会话的常驻名额。
func TestSelectEvictionsCountsOnlyNonBusyHostsAgainstCapacity(t *testing.T) {
	now := lruNow()
	limits := LRULimits{MaxLiveHosts: 2, MaxIdleMinutes: 15}
	candidates := []LRUCandidate{
		{
			SessionID:    "running",
			LastActiveAt: now.Add(-time.Hour),
			Busy:         []contracthub.BusyReason{contracthub.BusyReasonTurnActive},
		},
		{SessionID: "idle-old", LastActiveAt: now.Add(-2 * time.Minute)},
		{SessionID: "idle-new", LastActiveAt: now.Add(-time.Minute)},
	}
	if decisions := SelectEvictions(candidates, now, limits); len(decisions) != 0 {
		t.Fatalf("两个空闲宿主未超过容量 2，运行中宿主不得触发空闲淘汰，实际 %+v", decisions)
	}

	candidates = append(candidates,
		LRUCandidate{SessionID: "idle-oldest", LastActiveAt: now.Add(-3 * time.Minute)},
	)
	decisions := SelectEvictions(candidates, now, limits)
	if len(decisions) != 1 || decisions[0].SessionID != "idle-oldest" {
		t.Fatalf("三个空闲宿主、上限 2 应只淘汰最旧的 idle-oldest，实际 %+v", decisions)
	}
	for _, decision := range decisions {
		if decision.SessionID == "running" {
			t.Fatalf("运行中宿主进入了 LRU 淘汰结果：%+v", decision)
		}
	}
}

func TestSelectEvictionsTreatsAttachedSessionsAsDetachedOnly(t *testing.T) {
	now := lruNow()
	limits := LRULimits{MaxLiveHosts: 2}
	candidates := []LRUCandidate{
		{SessionID: "attached-old", LastActiveAt: now.Add(-time.Hour), Attached: true},
		{SessionID: "idle-old", LastActiveAt: now.Add(-2 * time.Minute)},
		{SessionID: "idle-new", LastActiveAt: now.Add(-time.Minute)},
	}
	if decisions := SelectEvictions(candidates, now, limits); len(decisions) != 0 {
		t.Fatalf("已 attach 的会话不占 LRU 容量，两个 detached 会话未超限：%+v", decisions)
	}
	candidates = append(candidates, LRUCandidate{
		SessionID: "idle-oldest", LastActiveAt: now.Add(-3 * time.Minute),
	})
	decisions := SelectEvictions(candidates, now, limits)
	if len(decisions) != 1 || decisions[0].SessionID != "idle-oldest" {
		t.Fatalf("应只淘汰最旧的 detached 会话 idle-oldest，实际 %+v", decisions)
	}
}

// TestSelectEvictionsKeepsIdleHostsUnderCapacity 钉住 2026-11-05 的产品口径：
// sessiond 只按 LRU 容量规律淘汰，不因空闲时长主动退场。旧的 MaxIdleMinutes
// 字段可以继续作为兼容配置存在，但不得参与淘汰判定。
func TestSelectEvictionsKeepsIdleHostsUnderCapacity(t *testing.T) {
	now := lruNow()
	limits := LRULimits{MaxLiveHosts: 4, MaxIdleMinutes: 15}
	candidates := []LRUCandidate{
		{SessionID: "cold", LastActiveAt: now.Add(-24 * time.Hour)},
		{SessionID: "warm", LastActiveAt: now.Add(-16 * time.Minute)},
	}
	if decisions := SelectEvictions(candidates, now, limits); len(decisions) != 0 {
		t.Fatalf("容量未超限时不得因空闲时长淘汰宿主，实际 %+v", decisions)
	}
}

func TestSelectEvictionsZeroLastActiveCountsAsOldest(t *testing.T) {
	now := lruNow()
	decisions := SelectEvictions([]LRUCandidate{
		{SessionID: "never", LastActiveAt: time.Time{}},
		{SessionID: "recent", LastActiveAt: now.Add(-time.Second)},
		{SessionID: "recent2", LastActiveAt: now.Add(-2 * time.Second)},
	}, now, LRULimits{MaxLiveHosts: 2, MaxIdleMinutes: 15})
	if len(decisions) != 1 || decisions[0].SessionID != "never" {
		t.Fatalf("从未有活动的会话应最先淘汰，实际 %+v", decisions)
	}
}

func TestLRULimitsNormalizedFallsBackToFactoryValues(t *testing.T) {
	normalized := LRULimits{}.Normalized()
	if normalized.MaxLiveHosts != DefaultMaxLiveHosts || normalized.MaxIdleMinutes != DefaultMaxIdleMinutes {
		t.Fatalf("零值应归一成出厂值 4/15，实际 %+v", normalized)
	}
	negative := LRULimits{MaxLiveHosts: -3, MaxIdleMinutes: -1}.Normalized()
	if negative != normalized {
		t.Fatalf("负值应按未配置处理（%+v != %+v）", negative, normalized)
	}
	if got := (LRULimits{MaxIdleMinutes: 2}).IdleWindow(); got != 2*time.Minute {
		t.Fatalf("IdleWindow=%s want 2m", got)
	}
}
