package goal

// continuation_control_test.go —— 填空的这三块都钉在这里：
//   1. 策略合并（无覆盖走全局 / 显式 false 盖住全局 true / 显式 max_attempts）；
//   2. 每帧按钮判据（enabled × paused 四种组合 + 关闭档/未装配/已收口三种 nil）；
//   3. ⏸/⟳ 写入口（只走 pull 通道；没目标 / 没能力 / 策略关掉时都报错，不静默成功）。
//
// 判据本身（"这一轮要不要续"）在 application/execution 与本文件无关——这里只验证
// "合并出来的生效值"和"按钮该不该可点"，不重算 continuable / DeriveGoalRunState。

import (
	"context"
	"errors"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
	goaldomain "github.com/RedHuang-0622/seelex/kernel/goal"
	"github.com/RedHuang-0622/seelex/kernel/limit"
)

type continuationStackCoordinator struct {
	coordinatorFake
	stack []*dto.GoalRecord
}

func (coordinator *continuationStackCoordinator) StatusFor(string) goaldomain.StatusView {
	view := goaldomain.StatusView{Stack: coordinator.stack}
	if len(coordinator.stack) > 0 {
		view.Active = coordinator.stack[len(coordinator.stack)-1]
	}
	return view
}

func (coordinator *continuationStackCoordinator) GoalGovernanceViewFor(string) *dto.GoalGovernanceView {
	frames := make([]dto.GoalFrameView, 0, len(coordinator.stack))
	for _, record := range coordinator.stack {
		if record == nil {
			continue
		}
		frames = append(frames, dto.GoalFrameView{
			ID: record.ID, Title: record.Title, Status: record.Status.String(),
		})
	}
	view := &dto.GoalGovernanceView{Active: len(frames) > 0, Stack: frames}
	if len(coordinator.stack) > 0 && coordinator.stack[len(coordinator.stack)-1] != nil {
		view.GoalID = coordinator.stack[len(coordinator.stack)-1].ID
	}
	return view
}

func boolPointer(value bool) *bool { return &value }
func intPointer(value int) *int    { return &value }

// TestContinuationPolicyMergeFollowsContract 走一遍合并三步（per-goal → 全局 → 兜底）。
func TestContinuationPolicyMergeFollowsContract(t *testing.T) {
	global := ContinuationLimits{Enabled: true, MaxAttempts: 5}
	application := New(Deps{
		Coordinator: func() CoordinatorPort {
			return &continuationStackCoordinator{stack: []*dto.GoalRecord{
				{ID: "g-1", Title: "无覆盖", Status: dto.GoalActive},
				{ID: "g-2", Title: "显式关掉", Status: dto.GoalActive,
					Continuation: &dto.GoalContinuationPolicy{Enabled: boolPointer(false)}},
				{ID: "g-3", Title: "显式上限", Status: dto.GoalActive,
					Continuation: &dto.GoalContinuationPolicy{MaxAttempts: intPointer(9)}},
				{ID: "g-4", Title: "显式 0", Status: dto.GoalActive,
					Continuation: &dto.GoalContinuationPolicy{MaxAttempts: intPointer(0)}},
			}}
		},
		ContinuationLimits: func() ContinuationLimits { return global },
	})

	// 1）没有 per-goal 覆盖：全取全局，第二个返回值为 false。
	inherited, overridden := application.ContinuationPolicyFor("session-a", "g-1")
	if overridden {
		t.Fatal("没有 per-goal 策略却报成有覆盖")
	}
	if inherited.Enabled == nil || !*inherited.Enabled {
		t.Fatalf("全局 true 没继承到：%+v", inherited.Enabled)
	}
	if inherited.MaxAttempts == nil || *inherited.MaxAttempts != 5 {
		t.Fatalf("全局 max_attempts 没继承到：%+v", inherited.MaxAttempts)
	}

	// 2）显式 false 必须盖住全局 true（指针与 bool 的区别：这是"关掉键"，不是"继承"）。
	off, overridden := application.ContinuationPolicyFor("session-a", "g-2")
	if !overridden {
		t.Fatal("显式 false 也是覆盖，第二个返回值必须为 true")
	}
	if off.Enabled == nil || *off.Enabled {
		t.Fatalf("显式 false 没盖住全局 true：%+v", off.Enabled)
	}
	if off.MaxAttempts == nil || *off.MaxAttempts != 5 {
		t.Fatalf("没写 max_attempts 时应继承全局：%+v", off.MaxAttempts)
	}

	// 3）显式 max_attempts：用它；enabled 没写就继承全局。
	tightened, _ := application.ContinuationPolicyFor("session-a", "g-3")
	if tightened.MaxAttempts == nil || *tightened.MaxAttempts != 9 {
		t.Fatalf("显式 max_attempts 没生效：%+v", tightened.MaxAttempts)
	}
	if tightened.Enabled == nil || !*tightened.Enabled {
		t.Fatalf("enabled 没写时应继承全局：%+v", tightened.Enabled)
	}

	// 4）显式 0 不解释成"不限次数"：落回兜底常量（上限是硬不变量）。
	zero, _ := application.ContinuationPolicyFor("session-a", "g-4")
	if zero.MaxAttempts == nil || *zero.MaxAttempts != limit.DefaultContinuationMaxAttempts {
		t.Fatalf("显式 0 应落回兜底 %d：%+v", limit.DefaultContinuationMaxAttempts, zero.MaxAttempts)
	}

	// 5）读不到这张 goal / 空 id：零值 + false，不猜、不兜底成全局。
	if policy, overridden := application.ContinuationPolicyFor("session-a", "g-404"); overridden ||
		policy.Enabled != nil || policy.MaxAttempts != nil {
		t.Fatalf("不存在的 goal 应返回零值：%+v (overridden=%v)", policy, overridden)
	}
	if policy, overridden := application.ContinuationPolicyFor("session-a", " "); overridden ||
		policy.Enabled != nil {
		t.Fatalf("空 goalID 应返回零值：%+v", policy)
	}
	if policy, overridden := application.ContinuationPolicyFor(" ", "g-1"); overridden ||
		policy.Enabled != nil {
		t.Fatalf("空会话应返回零值：%+v", policy)
	}
}

// TestContinuationPolicyGlobalZeroMeansOff 锁住"零值块 = 关"（不是"默认开"）。
func TestContinuationPolicyGlobalZeroMeansOff(t *testing.T) {
	application := New(Deps{
		Coordinator: func() CoordinatorPort {
			return &continuationStackCoordinator{stack: []*dto.GoalRecord{
				{ID: "g-1", Status: dto.GoalActive},
			}}
		},
	})
	policy, overridden := application.ContinuationPolicyFor("session-a", "g-1")
	if overridden {
		t.Fatal("没有 per-goal 策略却报成有覆盖")
	}
	if policy.Enabled == nil || *policy.Enabled {
		t.Fatalf("零值 limits 应读成关：%+v", policy.Enabled)
	}
	if policy.MaxAttempts == nil || *policy.MaxAttempts != limit.DefaultContinuationMaxAttempts {
		t.Fatalf("没写上限时应落回兜底：%+v", policy.MaxAttempts)
	}
}

// TestContinuationControlButtonCriteria 是按钮判据的四种组合（enabled × paused）。
func TestContinuationControlButtonCriteria(t *testing.T) {
	open := limit.ContinuationLimits{Enabled: true, MaxAttemptsPerGoal: 3}
	on := &dto.GoalContinuationPolicy{Enabled: boolPointer(true)}
	off := &dto.GoalContinuationPolicy{Enabled: boolPointer(false)}
	frame := dto.GoalFrameView{ID: "g-1", Status: dto.GoalActive.String()}

	cases := []struct {
		name        string
		override    *dto.GoalContinuationPolicy
		paused      bool
		canPause    bool
		canContinue bool
		enabled     bool
	}{
		{name: "enabled+continue → 只能暂停", override: on, paused: false, canPause: true, canContinue: false, enabled: true},
		{name: "enabled+paused → 只能继续", override: on, paused: true, canPause: false, canContinue: true, enabled: true},
		{name: "disabled+continue → 都不能按", override: off, paused: false, canPause: false, canContinue: false, enabled: false},
		{name: "disabled+paused → 都不能按", override: off, paused: true, canPause: false, canContinue: false, enabled: false},
	}
	for _, item := range cases {
		status := &dto.GoalContinuationView{GoalID: "g-1", Paused: item.paused, Attempts: 2}
		control := continuationControl(frame, item.override, status, open, true)
		if control == nil {
			t.Fatalf("%s：能力开着时应给出视图（Enabled=false 也不该退化成 nil）", item.name)
		}
		if control.Enabled != item.enabled || control.CanPause != item.canPause || control.CanContinue != item.canContinue {
			t.Fatalf("%s：control = %+v，期望 enabled=%v canPause=%v canContinue=%v",
				item.name, control, item.enabled, item.canPause, item.canContinue)
		}
		if control.Attempts != 2 || control.MaxAttempts != 3 {
			t.Fatalf("%s：次数读数 = %d/%d，期望 2/3", item.name, control.Attempts, control.MaxAttempts)
		}
	}

	// 未装配 / 关闭档 / 已收口：三种都返回 nil（前端据此不渲染按钮，而不是渲染成禁用）。
	if control := continuationControl(frame, on, nil, open, false); control != nil {
		t.Fatalf("未装配应返回 nil：%+v", control)
	}
	if control := continuationControl(frame, on, nil, limit.ContinuationLimits{}, true); control != nil {
		t.Fatalf("关闭档应返回 nil：%+v", control)
	}
	closed := dto.GoalFrameView{ID: "g-1", Status: dto.GoalCompleted.String()}
	if control := continuationControl(closed, on, nil, open, true); control != nil {
		t.Fatalf("已收口的帧应返回 nil：%+v", control)
	}
	// I2：暂停位绑的是别的 goal 就不算（换 goal 不残留）。
	other := &dto.GoalContinuationView{GoalID: "g-2", Paused: true, Attempts: 4}
	if control := continuationControl(frame, on, other, open, true); control == nil || control.Paused || !control.CanPause {
		t.Fatalf("别的 goal 的暂停位不该算到这一帧上：%+v", control)
	}
	if control := continuationControl(frame, on, other, open, true); control.Attempts != 0 {
		t.Fatalf("别的 goal 的续跑次数不该算到这一帧上：%+v", control)
	}
}

// TestGovernanceViewFillsFrameContinuation 走一遍投影填充：两帧各说各话。
func TestGovernanceViewFillsFrameContinuation(t *testing.T) {
	coordinator := &continuationStackCoordinator{stack: []*dto.GoalRecord{
		{ID: "g-1", Title: "底层", Status: dto.GoalPaused,
			Continuation: &dto.GoalContinuationPolicy{Enabled: boolPointer(false)}},
		{ID: "g-2", Title: "栈顶", Status: dto.GoalActive},
	}}
	status := &dto.GoalContinuationView{
		GoalID: "g-2", Status: dto.GoalRunDoing, Substate: dto.GoalSubstatePaused,
		Paused: true, Attempts: 1, MaxAttempts: 3,
	}
	application := New(Deps{
		Coordinator:        func() CoordinatorPort { return coordinator },
		Continuation:       func(string) *dto.GoalContinuationView { return status },
		ContinuationLimits: func() ContinuationLimits { return ContinuationLimits{Enabled: true} },
	})
	view := application.GovernanceViewFor("session-a")
	if view == nil || len(view.Stack) != 2 {
		t.Fatalf("治理视图 = %+v", view)
	}
	top := view.Stack[1].Continuation
	if top == nil || !top.Enabled || !top.Paused || top.CanPause || !top.CanContinue || top.Attempts != 1 {
		t.Fatalf("栈顶帧判据 = %+v", top)
	}
	if top.MaxAttempts != limit.DefaultContinuationMaxAttempts {
		t.Fatalf("栈顶帧生效上限 = %d", top.MaxAttempts)
	}
	// 底层帧被 per-goal 显式关掉：**仍给视图**（Enabled=false），只是两个按钮都不可点。
	bottom := view.Stack[0].Continuation
	if bottom == nil || bottom.Enabled || bottom.CanPause || bottom.CanContinue {
		t.Fatalf("底层帧判据 = %+v", bottom)
	}
	if bottom.Paused || bottom.Attempts != 0 {
		t.Fatalf("底层帧不该借到栈顶的暂停位/次数：%+v", bottom)
	}
}

// TestWriteContinuationUsesPullChannelOnly 锁住写入口：只调 Pause / Continue（写位），
// 任何"不能按"的情形都报错而不是静默成功。
func TestWriteContinuationUsesPullChannelOnly(t *testing.T) {
	var paused, continued []string
	var refreshed []string
	coordinator := &continuationStackCoordinator{stack: []*dto.GoalRecord{
		{ID: "g-1", Status: dto.GoalActive},
	}}
	application := New(Deps{
		Coordinator:        func() CoordinatorPort { return coordinator },
		Refresh:            func(sessionID string) { refreshed = append(refreshed, sessionID) },
		ContinuationLimits: func() ContinuationLimits { return ContinuationLimits{Enabled: true} },
		PauseContinuation: func(sessionID string) error {
			paused = append(paused, sessionID)
			return nil
		},
		ContinueContinuation: func(sessionID string) error {
			continued = append(continued, sessionID)
			return nil
		},
		CurrentSessionID: func() string { return "session-a" },
	})
	if err := application.GoalPause(context.Background()); err != nil {
		t.Fatalf("GoalPause: %v", err)
	}
	if err := application.GoalContinue(context.Background()); err != nil {
		t.Fatalf("GoalContinue: %v", err)
	}
	if len(paused) != 1 || paused[0] != "session-a" || len(continued) != 1 || continued[0] != "session-a" {
		t.Fatalf("pull 通道写入口调用 = pause:%v continue:%v", paused, continued)
	}
	if len(refreshed) != 2 {
		t.Fatalf("写位之后应刷一次投影: %v", refreshed)
	}

	// 没有会话 / 能力未装配：报错，不假装成功。
	noSession := New(Deps{Coordinator: func() CoordinatorPort { return coordinator }})
	if err := noSession.GoalPause(context.Background()); !errors.Is(err, ErrContinuationUnavailable) {
		t.Fatalf("没有会话/未装配时应报错，得到 %v", err)
	}

	// 策略被关掉：gate 会静默跳过写位，所以这里必须显式失败。
	disabled := New(Deps{
		Coordinator: func() CoordinatorPort {
			return &continuationStackCoordinator{stack: []*dto.GoalRecord{{
				ID: "g-1", Status: dto.GoalActive,
				Continuation: &dto.GoalContinuationPolicy{Enabled: boolPointer(false)},
			}}}
		},
		ContinuationLimits:   func() ContinuationLimits { return ContinuationLimits{Enabled: true} },
		PauseContinuation:    func(string) error { t.Fatal("策略关掉时不该调写入口"); return nil },
		ContinueContinuation: func(string) error { t.Fatal("策略关掉时不该调写入口"); return nil },
		CurrentSessionID:     func() string { return "session-a" },
	})
	if err := disabled.GoalPause(context.Background()); !errors.Is(err, ErrContinuationDisabled) {
		t.Fatalf("策略关掉时应报 ErrContinuationDisabled，得到 %v", err)
	}

	// 没有 active goal（或已收口）：报 ErrStackEmpty 的包装，而不是"暂停了空气"。
	empty := New(Deps{
		Coordinator:        func() CoordinatorPort { return &continuationStackCoordinator{} },
		ContinuationLimits: func() ContinuationLimits { return ContinuationLimits{Enabled: true} },
		PauseContinuation:  func(string) error { t.Fatal("没有目标时不该调写入口"); return nil },
	})
	if err := empty.GoalPauseFor(context.Background(), "session-a"); !errors.Is(err, goaldomain.ErrStackEmpty) {
		t.Fatalf("没有 active goal 时应报 ErrStackEmpty，得到 %v", err)
	}
}

// TestGoalPauseForRoutesByExplicitSession headless 那条入口按请求里的会话路由。
func TestGoalPauseForRoutesByExplicitSession(t *testing.T) {
	var paused []string
	application := New(Deps{
		Coordinator: func() CoordinatorPort {
			return &continuationStackCoordinator{stack: []*dto.GoalRecord{{ID: "g-1", Status: dto.GoalActive}}}
		},
		ContinuationLimits:   func() ContinuationLimits { return ContinuationLimits{Enabled: true} },
		PauseContinuation:    func(sessionID string) error { paused = append(paused, sessionID); return nil },
		ContinueContinuation: func(string) error { return nil },
		CurrentSessionID:     func() string { return "session-view" },
	})
	if err := application.GoalPauseFor(context.Background(), "session-headless"); err != nil {
		t.Fatalf("GoalPauseFor: %v", err)
	}
	if len(paused) != 1 || paused[0] != "session-headless" {
		t.Fatalf("显式会话路由 = %v", paused)
	}
}
