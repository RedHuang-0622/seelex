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
