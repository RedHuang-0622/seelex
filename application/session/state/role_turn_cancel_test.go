package sessionstate

// role_turn_cancel_test.go — 进程内 role/teammate 回合的活登记表
// （急停 C5；docs/arch/goal-auto-continue.md §2.8.8）。
//
// 钉四件事：
//  1. 登记 → 枚举 → 取消整链（`LiveRoleTurnIDs` 与 `CancelRunningTurns` 同源）；
//  2. 枚举按主会话分格，且**不**把角色会话变成 SessionUnit（UnitIDs/Live 不受影响）；
//  3. token 世代：旧回合的 release 不误伤新登记；
//  4. 取走即注销：同一在飞回合只被报告一次；release 幂等、domain 关闭后仍安全。

import (
	"context"
	"testing"

	model "github.com/RedHuang-0622/seelex/contract/protocol"
)

func TestRoleTurnRegistryCancelChain(t *testing.T) {
	domain := NewDomain()
	defer domain.Close()

	ctx, cancel := context.WithCancel(context.Background())
	release := domain.RegisterRoleTurn("main-a", "role-a", cancel)

	if got := domain.LiveRoleTurnIDs("main-a"); len(got) != 1 || got[0] != "role-a" {
		t.Fatalf("在飞 role 回合没被枚举：%v", got)
	}
	interrupted := CancelRunningTurns(domain, domain.LiveRoleTurnIDs("main-a"))
	if len(interrupted) != 1 || interrupted[0] != "role-a" {
		t.Fatalf("CancelRunningTurns = %v，want [role-a]", interrupted)
	}
	select {
	case <-ctx.Done():
	default:
		t.Fatal("在飞 role 回合的 ctx 没有被取消")
	}
	release() // 取走之后 release 是 no-op，不得 panic
}

func TestRoleTurnRegistrationIsNotASessionUnit(t *testing.T) {
	domain := NewDomain()
	defer domain.Close()

	_, cancelA := context.WithCancel(context.Background())
	defer cancelA()
	_, cancelB := context.WithCancel(context.Background())
	defer cancelB()
	domain.RegisterRoleTurn("main-a", "role-a", cancelA)
	domain.RegisterRoleTurn("main-b", "role-b", cancelB)

	// 枚举按主会话分格：A 的登记不出现在 B 的枚举里。
	if got := domain.LiveRoleTurnIDs(" main-a "); len(got) != 1 || got[0] != "role-a" {
		t.Fatalf("main-a 的活登记 = %v，want [role-a]", got)
	}
	if got := domain.LiveRoleTurnIDs("main-b"); len(got) != 1 || got[0] != "role-b" {
		t.Fatalf("main-b 的活登记 = %v，want [role-b]", got)
	}
	if got := domain.LiveRoleTurnIDs("main-missing"); len(got) != 0 {
		t.Fatalf("没有在飞回合的主会话却枚举到 %v", got)
	}

	// 角色回合不是会话单元：UnitIDs/Live/Unit 都不该看见它。
	if got := domain.UnitIDs(); len(got) != 0 {
		t.Fatalf("role 回合登记进了会话单元表：%v", got)
	}
	if domain.Live() != 0 {
		t.Fatalf("Live() = %d，want 0（role 回合不是聊天会话）", domain.Live())
	}
	if unit := domain.Unit("role-a"); unit != nil {
		t.Fatal("role 回合被登记成了 SessionUnit")
	}
}

func TestRoleTurnReleaseOnlyClearsItsOwnGeneration(t *testing.T) {
	domain := NewDomain()
	defer domain.Close()

	firstCtx, cancelFirst := context.WithCancel(context.Background())
	secondCtx, cancelSecond := context.WithCancel(context.Background())
	releaseFirst := domain.RegisterRoleTurn("main-a", "role-a", cancelFirst)
	releaseSecond := domain.RegisterRoleTurn("main-a", "role-a", cancelSecond)

	// 旧世代的 release 不得抹掉新登记。
	releaseFirst()
	if got := domain.LiveRoleTurnIDs("main-a"); len(got) != 1 || got[0] != "role-a" {
		t.Fatalf("旧 release 清掉了新登记：%v", got)
	}

	interrupted := CancelRunningTurns(domain, []string{"role-a"})
	if len(interrupted) != 1 || interrupted[0] != "role-a" {
		t.Fatalf("新登记没有被取消：%v", interrupted)
	}
	select {
	case <-secondCtx.Done():
	default:
		t.Fatal("新登记的 ctx 未被取消")
	}
	if firstCtx.Err() != nil {
		t.Fatal("旧登记的 ctx 被误杀（token 未隔离）")
	}
	releaseSecond()
}

func TestRoleTurnCancelIsReportedOnce(t *testing.T) {
	domain := NewDomain()
	defer domain.Close()

	ctx, cancel := context.WithCancel(context.Background())
	domain.RegisterRoleTurn("main-a", "role-a", cancel)

	if got := CancelRunningTurns(domain, []string{"role-a"}); len(got) != 1 || got[0] != "role-a" {
		t.Fatalf("第一次取消 = %v，want [role-a]", got)
	}
	if got := CancelRunningTurns(domain, []string{"role-a"}); len(got) != 0 {
		t.Fatalf("同一个在飞回合被报告了两次：%v", got)
	}
	<-ctx.Done()
}

func TestRoleTurnReleaseIsSafeAfterDomainClose(t *testing.T) {
	domain := NewDomain()
	_, cancel := context.WithCancel(context.Background())
	release := domain.RegisterRoleTurn("main-a", "role-a", cancel)
	domain.Close()

	release()
	release() // 幂等
}

// 同一个会话 ID 上同时有聊天回合（单元）与 role 回合（活登记）时，急停必须都停掉，
// 回执只记一次。
func TestCancelRunningTurnsCoversUnitAndRoleTurnTogether(t *testing.T) {
	domain := NewDomain()
	defer domain.Close()

	unitCtx, cancelUnit := context.WithCancel(context.Background())
	unit, err := NewSessionUnit("shared-id")
	if err != nil {
		t.Fatal(err)
	}
	unit.SetChatState(model.ChatState{Running: true, RequestID: "req"}, nil)
	unit.SetCancel(cancelUnit)
	domain.Register(unit)

	roleCtx, cancelRole := context.WithCancel(context.Background())
	domain.RegisterRoleTurn("main-a", "shared-id", cancelRole)

	interrupted := CancelRunningTurns(domain, []string{"shared-id"})
	if len(interrupted) != 1 || interrupted[0] != "shared-id" {
		t.Fatalf("CancelRunningTurns = %v，want [shared-id]", interrupted)
	}
	select {
	case <-unitCtx.Done():
	default:
		t.Fatal("会话单元上的聊天回合没有被取消")
	}
	select {
	case <-roleCtx.Done():
	default:
		t.Fatal("同一 ID 上的 role 回合没有被取消")
	}
}
