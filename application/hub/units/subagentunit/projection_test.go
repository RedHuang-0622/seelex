package subagentunit_test

// projection_test.go —— 子代理两条协议面上"投影判据"下沉的**回归判据**
// （M3 `wi-m3-server-narrow`；判据对应的原实现是
// `application/hub/server/subagent_rpc.go` 与 `server/subsession_progress.go`）。
//
// 为什么这些用例必须在这里：两条判据原来都埋在 `*Server` 的方法与索引读写的闭包里，
// 只能靠端到端帧流间接看见。搬出来之后它们变成纯函数，边界可以逐条钉死：
//  1. 列表回执的空集合必须是 `[]` 而不是 `null`，且不与索引行共享底层数组；
//  2. 进度的去重键是 `(sub_id, seq)`：`seq <= 已有` 一律不动投影（重投与乱序旧帧
//     同一个方向），并且必须报成 duplicate 而不是"改了"；
//  3. 空 `state` 不覆盖已有阶段，但 `Seq` 照旧前进（"我收到了第 N 帧"是事实）。

import (
	"testing"

	"github.com/RedHuang-0622/seelex/application/hub/units/subagentunit"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// TestListProjectionNeverReturnsNilAndDoesNotAlias 钉住列表回执的两条形状判据。
func TestListProjectionNeverReturnsNilAndDoesNotAlias(t *testing.T) {
	t.Parallel()

	if got := subagentunit.ListProjection(nil); got == nil || len(got) != 0 {
		t.Fatalf("空索引行投影成 %#v：必须是空切片而不是 nil（nil 在 JSON 里是 null，驱动要多写一个分支）", got)
	}

	source := []contracthub.SubsessionSummary{
		{SubsessionIdentity: contracthub.SubsessionIdentity{SubID: "arch-1"}, State: "running", Seq: 3},
	}
	projected := subagentunit.ListProjection(source)
	if len(projected) != 1 || projected[0].SubID != "arch-1" {
		t.Fatalf("投影丢了内容：%#v", projected)
	}
	// 改投影不许改到索引行（反之亦然）。
	projected[0].State = "done"
	projected[0].SubID = "arch-9"
	if source[0].State != "running" || source[0].SubID != "arch-1" {
		t.Fatalf("投影与索引行共享了底层数组：source=%#v", source[0])
	}
}

// TestMergeProgressDropsDuplicatesAndStaleFrames 钉住幂等方向。
//
// `seq == 已有` 是重投，`seq < 已有` 是乱序旧帧：进度只有"最新一格"这一个语义，
// 两件事都必须不动投影，并且都报 duplicate=true（否则 `applied`/`duplicate`
// 两个读数就分不清"丢了"与"落了"）。
func TestMergeProgressDropsDuplicatesAndStaleFrames(t *testing.T) {
	t.Parallel()

	existing := contracthub.SubsessionSummary{
		SubsessionIdentity: contracthub.SubsessionIdentity{SubID: "arch-1"},
		State:              contracthub.HostPhaseBusy,
		Seq:                7,
	}
	for _, progress := range []contracthub.SubsessionProgress{
		{SubID: "arch-1", Seq: 7, State: "done"},   // 重投
		{SubID: "arch-1", Seq: 6, State: "failed"}, // 乱序旧帧
	} {
		merged, changed, duplicate := subagentunit.MergeProgress(existing, progress)
		if changed {
			t.Fatalf("seq=%d 被当成落地：merged=%#v", progress.Seq, merged)
		}
		if !duplicate {
			t.Fatalf("seq=%d 没被报成 duplicate", progress.Seq)
		}
		if merged.State != contracthub.HostPhaseBusy || merged.Seq != 7 {
			t.Fatalf("seq=%d 改动了投影：%#v want state=busy seq=7", progress.Seq, merged)
		}
	}
}

// TestMergeProgressAppliesNewerFrameAndKeepsPhaseOnEmptyState 钉住两条正向口径。
func TestMergeProgressAppliesNewerFrameAndKeepsPhaseOnEmptyState(t *testing.T) {
	t.Parallel()

	existing := contracthub.SubsessionSummary{
		SubsessionIdentity: contracthub.SubsessionIdentity{SubID: "arch-1"},
		State:              "running",
		Seq:                3,
	}

	merged, changed, duplicate := subagentunit.MergeProgress(existing,
		contracthub.SubsessionProgress{SubID: "arch-1", Seq: 4, State: "done"})
	if !changed || duplicate {
		t.Fatalf("更大的 seq 没落地：changed=%v duplicate=%v", changed, duplicate)
	}
	if merged.State != "done" || merged.Seq != 4 {
		t.Fatalf("落地结果=%#v want state=done seq=4", merged)
	}

	// 空 state（只报"我到第 5 帧了"）不许把阶段抹成空。
	merged, changed, duplicate = subagentunit.MergeProgress(existing,
		contracthub.SubsessionProgress{SubID: "arch-1", Seq: 5})
	if !changed || duplicate {
		t.Fatalf("更大的 seq（空 state）没落地：changed=%v duplicate=%v", changed, duplicate)
	}
	if merged.State != "running" || merged.Seq != 5 {
		t.Fatalf("空 state 的结果=%#v want state=running seq=5（空值不覆盖已有阶段）", merged)
	}

	// 原摘要不被就地改写：判据是"返回新值"，不是"改入参"。
	if existing.Seq != 3 || existing.State != "running" {
		t.Fatalf("MergeProgress 就地改写了入参：%#v", existing)
	}
}
