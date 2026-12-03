package continuation

// assembly_test.go — push 通道装配面的子会话来源（急停 C5）。
//
// 这里钉的是一条容易"看起来对、其实永远匹配不上"的接线：children 必须是**执行面
// 活登记表**（会话域 `LiveRoleTurnIDs`，键 = role session ID），不能是存储侧的
// `ListRoleSessions`（返回 `role_<hash>/goal_<hash>` 目录名，哈希不可逆）。

import (
	"context"
	"testing"

	applicationpolicy "github.com/RedHuang-0622/seelex/application/policy"
	sessionstate "github.com/RedHuang-0622/seelex/application/session/state"
	"github.com/RedHuang-0622/seelex/kernel/limit"
)

func enableContinuationForTest(t *testing.T) {
	t.Helper()
	previous := applicationpolicy.Get()
	next := previous
	next.Continuation = limit.ContinuationLimits{Enabled: true, MaxAttemptsPerGoal: 3}
	applicationpolicy.Apply(next)
	t.Cleanup(func() { applicationpolicy.Apply(previous) })
}

func TestPauseAndInterruptCancelsLiveRoleTurnFromDomain(t *testing.T) {
	enableContinuationForTest(t)

	domain := sessionstate.NewDomain()
	defer domain.Close()

	ctx, cancel := context.WithCancel(context.Background())
	release := domain.RegisterRoleTurn("main-c5", "role-c5", cancel)
	defer release()

	gate := New(Ports{Sessions: domain})
	status := gate.PauseAndInterrupt("main-c5")
	if len(status.Interrupted) != 1 || status.Interrupted[0] != "role-c5" {
		t.Fatalf("Interrupted = %v，want [role-c5]（children 必须来自活登记表）", status.Interrupted)
	}
	select {
	case <-ctx.Done():
	default:
		t.Fatal("在飞 role 回合没有被取消")
	}

	// 第二下：登记已被取走 ⇒ 不再报告停掉了谁（不谎报）。
	if again := gate.PauseAndInterrupt("main-c5"); len(again.Interrupted) != 0 {
		t.Fatalf("已取消的回合被重复报告：%v", again.Interrupted)
	}
}

func TestPauseAndInterruptWithoutLiveRoleTurnsReportsNothing(t *testing.T) {
	enableContinuationForTest(t)

	domain := sessionstate.NewDomain()
	defer domain.Close()

	gate := New(Ports{Sessions: domain})
	if status := gate.PauseAndInterrupt("main-idle"); len(status.Interrupted) != 0 {
		t.Fatalf("没有在飞 role 回合却报告停掉了 %v", status.Interrupted)
	}
}
