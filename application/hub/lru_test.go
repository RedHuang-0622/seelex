package hub

import (
	"testing"
	"time"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// 本文件钉的是**判定**（无副作用）：wi-p3-lru 的两条纪律。
//  1. busy 的会话永不出现在结果里（哪怕因此超出 MaxLiveHosts）；
//  2. 空闲只看 LastActiveAt（谁来写它由 server 侧的判据管）。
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

func TestSelectEvictionsNeverDropsBusyEvenOverCapacity(t *testing.T) {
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
			// 超出上限 1 个，且只有两个可淘汰者：最旧的那个走。
			if len(decisions) != 1 || decisions[0].SessionID != "middle" {
				t.Fatalf("应只淘汰 middle，实际 %+v", decisions)
			}
		})
	}
}

func TestSelectEvictionsDropsIdleHostUnderCapacity(t *testing.T) {
	now := lruNow()
	limits := LRULimits{MaxLiveHosts: 4, MaxIdleMinutes: 15}
	candidates := []LRUCandidate{
		{SessionID: "cold", LastActiveAt: now.Add(-16 * time.Minute)},
		{SessionID: "warm", LastActiveAt: now.Add(-14 * time.Minute)},
	}
	decisions := SelectEvictions(candidates, now, limits)
	if len(decisions) != 1 || decisions[0].SessionID != "cold" {
		t.Fatalf("没超容量时也应淘汰空闲超时的 cold，实际 %+v", decisions)
	}
	if decisions[0].Cause != EvictionIdleTimeout {
		t.Fatalf("原因应为 idle_timeout，实际 %q", decisions[0].Cause)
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
