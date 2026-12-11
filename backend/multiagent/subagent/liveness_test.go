package session

import (
	"testing"

	"github.com/RedHuang-0622/seelex/backend/workunit"
)

// liveness_test.go — 子代理活性三态判据（`liveness.go`）的行为钉子。
//
// 判据只有一份，就在本包（`ResolveLiveness`）；这份用例钉的是**语义**：
//
//	live       本进程会话注册表里有它（内容通道在）→ 正常展示实时内容
//	unobserved 记录说在跑，但本进程没有内容通道，且**没有任何"已停"证据**
//	dead       有确凿证据表明它已停（记录终态 / 树终态 / 任务终态 / 子进程不在了）
//
// 核心回归（D6/D7）：跨进程派发的子代理从不注册会话，父进程**永远看不到它的内容**。
// 旧口径把"看不到"折成"已中断"，于是正在跑的子代理被误报成中断。因此：
// 窄端口未装配（ProcessAlive=nil）+ 记录说在跑 + 无终态 ⇒ **unobserved**，绝不能是 dead。

// boolPtr 造一个"有值"的布尔指针（nil = 未装配该端口，语义不同，必须能分别造出）。
func boolPtr(value bool) *bool {
	return &value
}

func TestResolveLivenessStates(t *testing.T) {
	cases := []struct {
		name string
		ev   LivenessEvidence
		want LivenessState
	}{
		{
			name: "会话可见→live",
			ev:   LivenessEvidence{SessionVisible: true, RecordInFlight: true},
			want: LivenessLive,
		},
		{
			name: "记录已是终态→dead",
			ev:   LivenessEvidence{RecordInFlight: false},
			want: LivenessDead,
		},
		{
			name: "树节点已终态→dead",
			ev:   LivenessEvidence{RecordInFlight: true, TreeTerminal: true},
			want: LivenessDead,
		},
		{
			name: "任务表已终态→dead",
			ev:   LivenessEvidence{RecordInFlight: true, TaskTerminal: true},
			want: LivenessDead,
		},
		{
			name: "子进程已不在→dead",
			ev:   LivenessEvidence{RecordInFlight: true, ProcessAlive: boolPtr(false)},
			want: LivenessDead,
		},
		{
			name: "子进程仍在但本进程无内容通道→unobserved",
			ev:   LivenessEvidence{RecordInFlight: true, ProcessAlive: boolPtr(true)},
			want: LivenessUnobserved,
		},
		{
			name: "端口未装配→unobserved（看不到≠已停）",
			ev:   LivenessEvidence{RecordInFlight: true},
			want: LivenessUnobserved,
		},
	}
	for _, entry := range cases {
		t.Run(entry.name, func(t *testing.T) {
			if got := ResolveLiveness(entry.ev); got != entry.want {
				t.Fatalf("ResolveLiveness(%+v) = %q，期望 %q", entry.ev, got, entry.want)
			}
		})
	}
}

// 判定顺序也是判据的一部分：内容通道在本进程 ⇒ 先判 live。
// 其它证据看起来"已停"时也不许改判——本进程能读到实时内容，就是活的。
func TestResolveLivenessPrefersSessionVisibility(t *testing.T) {
	ev := LivenessEvidence{
		SessionVisible: true,
		RecordInFlight: false,
		TreeTerminal:   true,
		TaskTerminal:   true,
		ProcessAlive:   boolPtr(false),
	}
	if got := ResolveLiveness(ev); got != LivenessLive {
		t.Fatalf("会话可见时判据 = %q，期望 live（判定顺序不能随手换）", got)
	}
}

// 记录终态这一格先于"进程不在"判：两者都指向 dead，但顺序固定下来才不会漂移。
func TestResolveLivenessRecordTerminalBeatsProcessEvidence(t *testing.T) {
	ev := LivenessEvidence{RecordInFlight: false, ProcessAlive: boolPtr(true)}
	if got := ResolveLiveness(ev); got != LivenessDead {
		t.Fatalf("记录终态时判据 = %q，期望 dead", got)
	}
}

// 钉住"记录说不在跑"这一格只有一份判据：调用方用既有 `workunit.InFlight` 算好后传进来，
// 本包不自己再写一份状态词表（两处各写一份必然漂移）。
func TestResolveLivenessUsesCallerSideInFlightJudgment(t *testing.T) {
	cases := []struct {
		status string
		want   LivenessState
	}{
		{status: "running", want: LivenessUnobserved},
		{status: "queued", want: LivenessUnobserved},
		{status: "done", want: LivenessDead},
		{status: "failed", want: LivenessDead},
		{status: "interrupted", want: LivenessDead},
		{status: "unknown", want: LivenessDead},
		{status: "", want: LivenessDead},
	}
	for _, entry := range cases {
		ev := LivenessEvidence{RecordInFlight: workunit.InFlight(entry.status)}
		if got := ResolveLiveness(ev); got != entry.want {
			t.Fatalf("status=%q → %q，期望 %q", entry.status, got, entry.want)
		}
	}
}
