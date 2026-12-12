package loop

import "testing"

// TestTierTableExactValues 钉住档位数字：这是**唯一**一份，改了就必须改这里的期望。
//
// 期望值取自迁移前的 `application/prompt/effortProfiles`（迁移是判据归一，不是调参）。
func TestTierTableExactValues(t *testing.T) {
	want := map[string]struct {
		loops  int
		rounds int
		calls  int
		stalls int
	}{
		"lite":   {loops: 15, rounds: 15, calls: 30, stalls: 6},
		"medium": {loops: 48, rounds: 48, calls: 96, stalls: 10},
		"high":   {loops: 384, rounds: 384, calls: 768, stalls: 24},
		"max":    {loops: 768, rounds: 768, calls: 1536, stalls: 48},
	}
	if len(want) != len(Levels()) {
		t.Fatalf("档位数量变了：Levels() = %v，期望 %d 档", Levels(), len(want))
	}
	for level, expected := range want {
		profile, ok := For(level)
		if !ok {
			t.Fatalf("档位 %q 不存在", level)
		}
		if profile.MaxLoops != expected.loops {
			t.Errorf("%s MaxLoops = %d, want %d", level, profile.MaxLoops, expected.loops)
		}
		if profile.Budget.MaxToolRounds != expected.rounds ||
			profile.Budget.MaxToolCalls != expected.calls ||
			profile.Budget.MaxNoProgressRounds != expected.stalls {
			t.Errorf("%s Budget = %+v, want rounds=%d calls=%d stalls=%d",
				level, profile.Budget, expected.rounds, expected.calls, expected.stalls)
		}
		if MaxLoops(level) != profile.MaxLoops || BudgetFor(level) != profile.Budget {
			t.Errorf("%s 的两个入口读数不一致：MaxLoops=%d BudgetFor=%+v", level, MaxLoops(level), BudgetFor(level))
		}
	}
}

// TestUnknownLevelDoesNotGuess：未识别档位的两个既有口径必须保住——
// `MaxLoops` 返回 0（不猜档位），`BudgetFor` 兜底 lite（迁移前的行为）。
func TestUnknownLevelDoesNotGuess(t *testing.T) {
	if got := MaxLoops("nope"); got != 0 {
		t.Errorf("MaxLoops(未识别) = %d, want 0", got)
	}
	if got, want := BudgetFor("nope"), profiles["lite"].Budget; got != want {
		t.Errorf("BudgetFor(未识别) = %+v, want lite 的 %+v", got, want)
	}
}

// TestLevelNameNormalization：档位名的解析口径（大小写与首尾空白不敏感）与 effort 侧一致。
func TestLevelNameNormalization(t *testing.T) {
	if got := MaxLoops(" HIGH "); got != 384 {
		t.Errorf("MaxLoops(\" HIGH \") = %d, want 384", got)
	}
}

// TestEffectiveResolution 钉住"这次用多少轮"的解析：会话钉住值优先，否则进程默认值；
// 钉住值 <= 0 表示"这一格没被钉住"（撤掉这一格），不是零轮。
func TestEffectiveResolution(t *testing.T) {
	cases := []struct {
		name     string
		pinned   int
		fallback int
		want     int
	}{
		{"钉住值生效", 20, 384, 20},
		{"钉住值为 0 回退默认", 0, 384, 384},
		{"钉住值为负回退默认", -1, 384, 384},
		{"两者都为 0（未配置）", 0, 0, 0},
		{"默认值为 0 时钉住值仍生效", 7, 0, 7},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if got := Effective(test.pinned, test.fallback); got != test.want {
				t.Fatalf("Effective(%d, %d) = %d, want %d", test.pinned, test.fallback, got, test.want)
			}
		})
	}
}
