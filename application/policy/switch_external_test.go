package policy_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	policy "github.com/RedHuang-0622/seelex/application/policy"
	"github.com/RedHuang-0622/seelex/application/session/viewstate"
	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/contract/protocol"
)

func TestPolicyApplicationDelegatesPolicyOperations(t *testing.T) {
	var calls []string
	application := policy.NewSwitch(policy.SwitchDeps{
		ActivateSkill: func(name string) (model.SkillInfo, error) {
			calls = append(calls, "skill:"+name)
			return model.SkillInfo{Name: name}, nil
		},
		SetReasoningEffort: func(effort string) error {
			calls = append(calls, "reasoning:"+effort)
			return nil
		},
		SetLoopLimit: func(limit int) error {
			calls = append(calls, "loop")
			return nil
		},
		SetReleaseWindow: func(window int) (int, error) {
			calls = append(calls, "set-window")
			return 7, nil
		},
		ReleaseWindow: func() int {
			calls = append(calls, "get-window")
			return 7
		},
		CurrentViewSessionID: func() string { return "session-a" },
		PersistProfile: func(sessionID, profile string) error {
			calls = append(calls, "persist:"+profile)
			return nil
		},
		SetUnitProfile:    func(string, string) {},
		SetApprovalAuto:   func(string, bool) {},
		SetRuntimeProfile: func(string, string) error { return nil },
		EffectiveProfile: func(string) string {
			calls = append(calls, "effective")
			return string(dto.PermissionProfileFull)
		},
		ResolveApprovals: func(string) {},
		PublishProfile:   func(string, string, bool, bool) { calls = append(calls, "publish") },
	})

	skill, err := application.ActivateSkill("review")
	if err != nil || skill.Name != "review" {
		t.Fatalf("ActivateSkill = %+v, %v", skill, err)
	}
	if err := application.SetReasoningEffort("high"); err != nil {
		t.Fatal(err)
	}
	if err := application.SetLoopLimit(48); err != nil {
		t.Fatal(err)
	}
	if window, err := application.SetSessionReleaseWindow(7); err != nil || window != 7 {
		t.Fatalf("SetSessionReleaseWindow = %d, %v", window, err)
	}
	if window := application.SessionReleaseWindow(); window != 7 {
		t.Fatalf("SessionReleaseWindow = %d", window)
	}
	if enabled, err := application.SetFullAccess(true); !enabled || err != nil {
		t.Fatal("SetFullAccess(true) must report enabled")
	}
	want := "skill:review,reasoning:high,loop,set-window,get-window,persist:full,effective,publish"
	if strings.Join(calls, ",") != want {
		t.Fatalf("calls = %v, want %s", calls, want)
	}
}

func TestPolicyApplicationFullAccessWritesProfileOnly(t *testing.T) {
	// SetFullAccess 只表达模式：on→full / off→confirm；它**不**自动打开
	// 「允许操作电脑」（桌面开关是独立写面，这条用例钉住"不会被顺手打开"）。
	persistErr := errors.New("persist failed")
	var persisted []string
	desktopTouched := false
	application := policy.NewSwitch(policy.SwitchDeps{
		CurrentViewSessionID: func() string { return "session-a" },
		PersistProfile: func(sessionID, profile string) error {
			if sessionID != "session-a" {
				t.Fatalf("sessionID = %q", sessionID)
			}
			persisted = append(persisted, profile)
			return nil
		},
		PersistAllowDesktop: func(string, bool) error {
			desktopTouched = true
			return nil
		},
		SetUnitProfile:      func(string, string) {},
		SetUnitAllowDesktop: func(string, bool) {},
		SetApprovalAuto:     func(string, bool) {},
		SetRuntimeProfile:   func(string, string) error { return nil },
		SetRuntimeDesktop:   func(string, bool) error { return nil },
		EffectiveProfile:    func(string) string { return string(dto.PermissionProfileFull) },
		ResolveApprovals:    func(string) {},
		PublishProfile:      func(string, string, bool, bool) {},
	})
	if enabled, err := application.SetFullAccess(true); !enabled || err != nil {
		t.Fatalf("SetFullAccess(true) = %v, %v", enabled, err)
	}
	if desktopTouched {
		t.Fatal("SetFullAccess 不得写「允许操作电脑」开关")
	}
	if len(persisted) != 1 || persisted[0] != string(dto.PermissionProfileFull) {
		t.Fatalf("persisted = %v, want [full]", persisted)
	}

	// 写盘失败必须显式上抛，且不把"没生效"画成"关掉了"。
	application = policy.NewSwitch(policy.SwitchDeps{
		CurrentViewSessionID: func() string { return "session-a" },
		PersistProfile:       func(string, string) error { return persistErr },
	})
	if enabled, err := application.SetFullAccess(true); enabled || !errors.Is(err, persistErr) {
		t.Fatalf("SetFullAccess(true) on error = %v, %v", enabled, err)
	}
}

func TestPolicyApplicationSetPermissionProfileFullPath(t *testing.T) {
	var calls []string
	application := policy.NewSwitch(policy.SwitchDeps{
		CurrentViewSessionID: func() string { return "session-a" },
		PersistProfile: func(sessionID, profile string) error {
			calls = append(calls, "persist:"+profile)
			return nil
		},
		SetUnitProfile: func(sessionID, profile string) {
			calls = append(calls, "unit:"+profile)
		},
		SetApprovalAuto: func(sessionID string, full bool) {
			calls = append(calls, "approval-full:"+boolWord(full))
		},
		SetRuntimeProfile: func(sessionID, profile string) error {
			calls = append(calls, "runtime:"+profile)
			return nil
		},
		EffectiveProfile: func(sessionID string) string {
			calls = append(calls, "effective")
			return string(dto.PermissionProfileFull)
		},
		EffectiveAllowDesktop: func(string) bool { return false },
		ResolveApprovals: func(sessionID string) {
			calls = append(calls, "resolve")
		},
		PublishProfile: func(sessionID, profile string, allowDesktop, allowNet bool) {
			calls = append(calls, "publish:"+profile+":"+boolWord(allowDesktop))
		},
	})

	effective, foldedFrom, err := application.SetPermissionProfile("full")

	if err != nil || effective != string(dto.PermissionProfileFull) || foldedFrom != "" {
		t.Fatalf("SetPermissionProfile = %q, %q, %v", effective, foldedFrom, err)
	}
	want := "persist:full,unit:full,approval-full:true,runtime:full,effective,resolve,publish:full:false"
	if strings.Join(calls, ",") != want {
		t.Fatalf("calls = %v, want %s", calls, want)
	}
}

func TestPolicyApplicationSetPermissionProfileFoldsLegacyValue(t *testing.T) {
	// 旧档位值走注入映射并回报折算（回执必须能说清"你给的 auto 按 auto_high 生效"）。
	var persisted []string
	application := policy.NewSwitch(policy.SwitchDeps{
		CurrentViewSessionID: func() string { return "session-a" },
		LegacyProfile: func(raw string) (string, bool) {
			if raw == dto.PermissionTierAuto {
				return string(dto.PermissionProfileAutoHigh), true
			}
			return "", false
		},
		PersistProfile: func(_ string, profile string) error {
			persisted = append(persisted, profile)
			return nil
		},
		SetUnitProfile:        func(string, string) {},
		SetApprovalAuto:       func(string, bool) {},
		SetRuntimeProfile:     func(string, string) error { return nil },
		EffectiveProfile:      func(string) string { return string(dto.PermissionProfileAutoHigh) },
		EffectiveAllowDesktop: func(string) bool { return false },
		ResolveApprovals:      func(string) {},
		PublishProfile:        func(string, string, bool, bool) {},
	})

	effective, foldedFrom, err := application.SetPermissionProfile(" AUTO ")
	if err != nil || effective != string(dto.PermissionProfileAutoHigh) {
		t.Fatalf("SetPermissionProfile(AUTO) = %q, %v", effective, err)
	}
	if foldedFrom != dto.PermissionTierAuto {
		t.Fatalf("foldedFrom = %q，want auto（回执必须报出折算）", foldedFrom)
	}
	if len(persisted) != 1 || persisted[0] != string(dto.PermissionProfileAutoHigh) {
		t.Fatalf("persisted = %v，写入只许写 profile", persisted)
	}
}

func TestPolicyApplicationSetPermissionProfileRejectsUnknown(t *testing.T) {
	application := policy.NewSwitch(policy.SwitchDeps{
		CurrentViewSessionID: func() string { return "session-a" },
		PersistProfile:       func(string, string) error { t.Fatal("未知值不得写盘"); return nil },
	})
	if _, _, err := application.SetPermissionProfile("superuser"); err == nil {
		t.Fatal("未知值必须显式失败")
	}
	if _, _, err := application.SetPermissionProfile(""); err == nil {
		t.Fatal("空值在写侧必须显式失败（读取才回退 confirm）")
	}
}

func TestPolicyApplicationEffectivePermissionProfileUsesSessionFallback(t *testing.T) {
	application := policy.NewSwitch(policy.SwitchDeps{
		EffectiveProfile: func(sessionID string) string {
			if sessionID != "session-a" {
				t.Fatalf("sessionID = %q", sessionID)
			}
			return string(dto.PermissionProfileConfirm)
		},
	})

	if got := application.EffectivePermissionProfile(" session-a "); got != string(dto.PermissionProfileConfirm) {
		t.Fatalf("EffectivePermissionProfile = %q, want confirm", got)
	}
}

func TestPolicyApplicationSetPermissionProfileForExplicitSession(t *testing.T) {
	var calls []string
	application := policy.NewSwitch(policy.SwitchDeps{
		PersistProfile: func(sessionID, profile string) error {
			calls = append(calls, "persist:"+sessionID+":"+profile)
			return nil
		},
		SetUnitProfile: func(sessionID, profile string) {
			calls = append(calls, "unit:"+sessionID+":"+profile)
		},
		SetApprovalAuto: func(sessionID string, full bool) {
			calls = append(calls, "approval:"+sessionID+":"+boolWord(full))
		},
		SetRuntimeProfile: func(sessionID, profile string) error {
			calls = append(calls, "runtime:"+sessionID+":"+profile)
			return nil
		},
		EffectiveProfile: func(sessionID string) string {
			calls = append(calls, "effective:"+sessionID)
			return string(dto.PermissionProfileAutoHigh)
		},
		EffectiveAllowDesktop: func(string) bool { return false },
		ResolveApprovals:      func(string) {},
		PublishProfile: func(sessionID, profile string, allowDesktop, allowNet bool) {
			calls = append(calls, "publish:"+sessionID+":"+profile+":"+boolWord(allowDesktop))
		},
	})

	effective, foldedFrom, err := application.SetPermissionProfileFor(" session-route ", "auto_high")
	if err != nil || effective != string(dto.PermissionProfileAutoHigh) || foldedFrom != "" {
		t.Fatalf("SetPermissionProfileFor = %q, %q, %v", effective, foldedFrom, err)
	}
	want := "persist:session-route:auto_high,unit:session-route:auto_high,approval:session-route:false,runtime:session-route:auto_high,effective:session-route,publish:session-route:auto_high:false"
	if strings.Join(calls, ",") != want {
		t.Fatalf("calls = %v, want %s", calls, want)
	}
}

func TestPolicyApplicationSetPermissionProfileStopsOnPersistAndRuntimeErrors(t *testing.T) {
	persistErr := errors.New("persist")
	runtimeErr := errors.New("runtime")
	tests := []struct {
		name       string
		persistErr error
		runtimeErr error
		want       error
		unitCalled bool
	}{
		{name: "persist", persistErr: persistErr, want: persistErr},
		{name: "runtime", runtimeErr: runtimeErr, want: runtimeErr, unitCalled: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			unitCalled := false
			application := policy.NewSwitch(policy.SwitchDeps{
				CurrentViewSessionID: func() string { return "session-a" },
				PersistProfile:       func(string, string) error { return test.persistErr },
				SetUnitProfile:       func(string, string) { unitCalled = true },
				SetApprovalAuto:      func(string, bool) {},
				SetRuntimeProfile:    func(string, string) error { return test.runtimeErr },
				EffectiveProfile:     func(string) string { return string(dto.PermissionProfileConfirm) },
				ResolveApprovals:     func(string) {},
				PublishProfile:       func(string, string, bool, bool) {},
			})

			_, _, err := application.SetPermissionProfile("auto_high")

			if !errors.Is(err, test.want) {
				t.Fatalf("error = %v, want %v", err, test.want)
			}
			if unitCalled != test.unitCalled {
				t.Fatalf("unitCalled = %v, want %v", unitCalled, test.unitCalled)
			}
		})
	}
}

func TestPolicyApplicationSetPermissionProfileDoesNotResolveNonFull(t *testing.T) {
	application := policy.NewSwitch(policy.SwitchDeps{
		CurrentViewSessionID: func() string { return "session-a" },
		PersistProfile:       func(string, string) error { return nil },
		SetUnitProfile:       func(string, string) {},
		SetApprovalAuto:      func(string, bool) {},
		SetRuntimeProfile:    func(string, string) error { return nil },
		EffectiveProfile:     func(string) string { return string(dto.PermissionProfileAutoHigh) },
		ResolveApprovals: func(string) {
			t.Fatal("非 full 模式不得自动放行审批")
		},
		PublishProfile: func(string, string, bool, bool) {},
	})

	if _, _, err := application.SetPermissionProfile("auto_high"); err != nil {
		t.Fatal(err)
	}
}

func TestPolicyApplicationSetAllowDesktopWritesIndependentSwitch(t *testing.T) {
	var calls []string
	application := policy.NewSwitch(policy.SwitchDeps{
		CurrentViewSessionID: func() string { return "session-a" },
		PersistAllowDesktop: func(sessionID string, allow bool) error {
			calls = append(calls, "persist:"+boolWord(allow))
			return nil
		},
		SetUnitAllowDesktop: func(sessionID string, allow bool) {
			calls = append(calls, "unit:"+boolWord(allow))
		},
		SetRuntimeDesktop: func(sessionID string, allow bool) error {
			calls = append(calls, "runtime:"+boolWord(allow))
			return nil
		},
		EffectiveProfile: func(string) string { return string(dto.PermissionProfileFull) },
		PublishProfile: func(sessionID, profile string, allowDesktop, allowNet bool) {
			calls = append(calls, "publish:"+profile+":"+boolWord(allowDesktop))
		},
	})
	got, err := application.SetAllowDesktop(true)
	if err != nil || !got {
		t.Fatalf("SetAllowDesktop(true) = %v, %v", got, err)
	}
	want := "persist:true,unit:true,runtime:true,publish:full:true"
	if strings.Join(calls, ",") != want {
		t.Fatalf("calls = %v, want %s", calls, want)
	}
}

// TestPolicyApplicationSetAllowNetWritesIndependentSwitch：「允许联网」是与
// 「允许操作电脑」**并列**的独立会话级开关：它自己落盘、落槽、落运行时，并发布快照；
// 它**不**改变权限模式，也不顺手动桌面开关。
//
// 事实源：docs/2026-12-18-allow-net-switch/plan.md §1.3（语义表）。
func TestPolicyApplicationSetAllowNetWritesIndependentSwitch(t *testing.T) {
	var calls []string
	application := policy.NewSwitch(policy.SwitchDeps{
		CurrentViewSessionID: func() string { return "session-a" },
		PersistAllowNet: func(sessionID string, allow bool) error {
			calls = append(calls, "persist:"+boolWord(allow))
			return nil
		},
		SetUnitAllowNet: func(sessionID string, allow bool) {
			calls = append(calls, "unit:"+boolWord(allow))
		},
		SetRuntimeAllowNet: func(sessionID string, allow bool) error {
			calls = append(calls, "runtime:"+boolWord(allow))
			return nil
		},
		EffectiveProfile:      func(string) string { return string(dto.PermissionProfileFull) },
		EffectiveAllowDesktop: func(string) bool { return false },
		PublishProfile: func(sessionID, profile string, allowDesktop, allowNet bool) {
			calls = append(calls, "publish:"+profile+":"+boolWord(allowDesktop)+":"+boolWord(allowNet))
		},
	})
	got, err := application.SetAllowNet(true)
	if err != nil || !got {
		t.Fatalf("SetAllowNet(true) = %v, %v", got, err)
	}
	want := "persist:true,unit:true,runtime:true,publish:full:false:true"
	if strings.Join(calls, ",") != want {
		t.Fatalf("calls = %v, want %s", calls, want)
	}
}

func TestPolicyApplicationSwitchEffortRunsFullPath(t *testing.T) {
	var calls []string
	application := policy.NewSwitch(policy.SwitchDeps{
		EnsureViewIdle: func(label string) (string, error) {
			calls = append(calls, "idle")
			return "session-a", nil
		},
		CycleEffort: func() (string, error) {
			calls = append(calls, "cycle")
			return "high", nil
		},
		ApplyEffort: func(level string) error {
			calls = append(calls, "apply:"+level)
			return nil
		},
		SyncReasoningEffort: func(level string) int {
			calls = append(calls, "reasoning:"+level)
			return 1
		},
		CurrentEffort: func() string {
			calls = append(calls, "current")
			return "high"
		},
		RenderPrompt: func() string {
			calls = append(calls, "prompt")
			return "system prompt"
		},
		SetSystemPrompt: func(sessionID, prompt string) {
			calls = append(calls, "set-prompt:"+sessionID)
		},
		CommitEffort: func(sessionID, effort, reasoning string, loop int) {
			calls = append(calls, "commit:"+effort)
		},
	})

	if err := application.SwitchEffort("cycle"); err != nil {
		t.Fatalf("SwitchEffort: %v", err)
	}

	want := "idle,cycle,apply:high,current,reasoning:high,prompt,set-prompt:session-a,commit:high"
	if strings.Join(calls, ",") != want {
		t.Fatalf("calls = %v, want %s", calls, want)
	}
}

func TestPolicyApplicationSwitchEffortStopsOnIdleCycleAndApplyErrors(t *testing.T) {
	idleErr := errors.New("idle")
	cycleErr := errors.New("cycle")
	applyErr := errors.New("apply")
	tests := []struct {
		name     string
		idleErr  error
		cycleErr error
		applyErr error
		want     error
	}{
		{name: "idle", idleErr: idleErr, want: idleErr},
		{name: "cycle", cycleErr: cycleErr, want: cycleErr},
		{name: "apply", applyErr: applyErr, want: applyErr},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			application := policy.NewSwitch(policy.SwitchDeps{
				EnsureViewIdle: func(string) (string, error) {
					if test.idleErr != nil {
						return "", test.idleErr
					}
					return "session-a", nil
				},
				CycleEffort: func() (string, error) {
					if test.cycleErr != nil {
						return "", test.cycleErr
					}
					return "high", nil
				},
				ApplyEffort:         func(string) error { return test.applyErr },
				SyncReasoningEffort: func(string) int { return 0 },
				CurrentEffort:       func() string { return "high" },
				RenderPrompt:        func() string { return "" },
				SetSystemPrompt:     func(string, string) {},
				CommitEffort:        func(string, string, string, int) {},
			})

			err := application.SwitchEffort("cycle")

			if !errors.Is(err, test.want) {
				t.Fatalf("SwitchEffort error = %v, want %v", err, test.want)
			}
		})
	}
}

func TestPolicyApplicationSwitchPluginActivatesAndRebuilds(t *testing.T) {
	var calls []string
	application := policy.NewSwitch(policy.SwitchDeps{
		AnyChatRunning: func() bool {
			calls = append(calls, "running")
			return false
		},
		ActivatePlugin: func(ctx context.Context, name string) error {
			calls = append(calls, "activate:"+name)
			return nil
		},
		DeactivatePlugin: func(context.Context) error {
			t.Fatal("非 off 不得 deactivate")
			return nil
		},
		ClearHistory: func() { calls = append(calls, "clear") },
		ResetPrompt:  func(text string) { calls = append(calls, "prompt:"+text) },
		CurrentPlugin: func() (model.PluginInfo, bool) {
			calls = append(calls, "current")
			return model.PluginInfo{Name: "review", Prompt: " plugin prompt "}, true
		},
		ReapplyEffort:         func() { calls = append(calls, "effort") },
		SetPluginSystemPrompt: func(text string) { calls = append(calls, "system:"+text) },
		RenderPrompt:          func() string { calls = append(calls, "render"); return "rendered" },
		ResetConversation:     func(message string) { calls = append(calls, "reset:"+message) },
		CollectProjection: func(context.Context) view_state.RuntimeStateProjection {
			calls = append(calls, "collect")
			return view_state.RuntimeStateProjection{}
		},
		CommitProjection: func(context.Context, view_state.RuntimeStateProjection) {
			calls = append(calls, "commit")
		},
	})

	if err := application.SwitchPlugin(context.Background(), "review"); err != nil {
		t.Fatalf("SwitchPlugin: %v", err)
	}
	want := "running,activate:review,clear,current,prompt:plugin prompt,effort,render,system:rendered,reset:已切换到 review 插件,collect,commit"
	if strings.Join(calls, ",") != want {
		t.Fatalf("calls = %v, want %s", calls, want)
	}
}

func TestPolicyApplicationSwitchPluginOffAndErrors(t *testing.T) {
	t.Run("off", func(t *testing.T) {
		var calls []string
		application := policy.NewSwitch(policy.SwitchDeps{
			AnyChatRunning: func() bool { return false },
			DeactivatePlugin: func(context.Context) error {
				calls = append(calls, "deactivate")
				return nil
			},
			ClearHistory:          func() { calls = append(calls, "clear") },
			ResetPrompt:           func(text string) { calls = append(calls, "prompt") },
			ReapplyEffort:         func() { calls = append(calls, "effort") },
			SetPluginSystemPrompt: func(string) { calls = append(calls, "system") },
			RenderPrompt:          func() string { return "rendered" },
			ResetConversation:     func(message string) { calls = append(calls, "reset:"+message) },
			CollectProjection:     func(context.Context) view_state.RuntimeStateProjection { return view_state.RuntimeStateProjection{} },
			CommitProjection:      func(context.Context, view_state.RuntimeStateProjection) { calls = append(calls, "commit") },
		})
		if err := application.SwitchPlugin(context.Background(), "off"); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(strings.Join(calls, ","), "reset:已停用插件") {
			t.Fatalf("calls = %v", calls)
		}
	})

	t.Run("running", func(t *testing.T) {
		application := policy.NewSwitch(policy.SwitchDeps{
			AnyChatRunning: func() bool { return true },
			ActivatePlugin: func(context.Context, string) error {
				t.Fatal("running 不得 activate")
				return nil
			},
		})
		err := application.SwitchPlugin(context.Background(), "review")
		if err == nil || !strings.Contains(err.Error(), "有会话正在运行") {
			t.Fatalf("error = %v", err)
		}
	})

	t.Run("activate-error", func(t *testing.T) {
		activateErr := errors.New("activate failed")
		application := policy.NewSwitch(policy.SwitchDeps{
			AnyChatRunning: func() bool { return false },
			ActivatePlugin: func(context.Context, string) error { return activateErr },
			ClearHistory:   func() { t.Fatal("activate 失败后不得清历史") },
		})
		err := application.SwitchPlugin(context.Background(), "review")
		if !errors.Is(err, activateErr) || !strings.Contains(err.Error(), "activate plugin") {
			t.Fatalf("error = %v", err)
		}
	})
}

func boolWord(value bool) string {
	if value {
		return "true"
	}
	return "false"
}
