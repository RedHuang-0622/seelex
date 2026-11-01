package decision

import (
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// ── 用例：待拍板按「最坏影响 × 不可逆」排序，不是按时间 ────────────────────────

// TestPendingIsOrderedByBlastRadiusNotByTime 是判据 3 的机械版：入账顺序（= 时间序）
// 与「待你拍板」列顺序**必须不同**，且列顺序逐项等于分数降序。
func TestPendingIsOrderedByBlastRadiusNotByTime(t *testing.T) {
	// 刻意让"最坏的"最后入账：按时间排它会沉到底，按影响×不可逆排它必须冒头。
	appended := []dto.DecisionEntry{
		proposal("dec-a", baseAt, dto.DecisionImpactLow, dto.DecisionReversible, "改个注释"),                         // 1×1=1
		proposal("dec-b", baseAt+1000, dto.DecisionImpactHigh, dto.DecisionReversible, "改三个包的工具面"),               // 3×1=3
		proposal("dec-c", baseAt+2000, dto.DecisionImpactMedium, dto.DecisionReversibilityUnknown, "重启会话宿主"),     // 2×2=4
		proposal("dec-d", baseAt+3000, dto.DecisionImpactLow, dto.DecisionIrreversible, "往仓库外发一条消息"),             // 1×3=3
		proposal("dec-e", baseAt+4000, dto.DecisionImpactCritical, dto.DecisionIrreversible, "在主工作区 git rebase"), // 4×3=12
	}
	pending := SortPending(appended)
	got := make([]string, 0, len(pending))
	for _, entry := range pending {
		got = append(got, entry.ID)
	}
	want := []string{"dec-e", "dec-c", "dec-b", "dec-d", "dec-a"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("待拍板顺序 = %v，want %v（时间序应为 dec-a..dec-e）", got, want)
	}
	if pending[0].At <= pending[len(pending)-1].At {
		t.Fatal("这条用例失去意义了：最优先的那件恰好也是最早的")
	}
	scores := []int{12, 4, 3, 3, 1}
	for index, entry := range pending {
		if dto.DecisionScore(entry) != scores[index] {
			t.Fatalf("第 %d 位 %s 的分数 = %d，want %d", index+1, entry.ID, dto.DecisionScore(entry), scores[index])
		}
	}
}

// TestPendingTieBreaksByAge 钉住同分次序：分数一样时等得久的先处理。
func TestPendingTieBreaksByAge(t *testing.T) {
	newer := proposal("dec-new", baseAt+9000, dto.DecisionImpactHigh, dto.DecisionReversible, "新的")
	older := proposal("dec-old", baseAt+1000, dto.DecisionImpactHigh, dto.DecisionReversible, "老的")
	pending := SortPending([]dto.DecisionEntry{newer, older})
	if len(pending) != 2 || pending[0].ID != "dec-old" {
		t.Fatalf("同分应按开启时间早者优先，实际 %+v", pending)
	}
}

// ── 用例：结案/处置从待拍板里消失，但事实仍在 ─────────────────────────────────

func TestPendingDropsClosedButFactsRemain(t *testing.T) {
	live := Fold([]dto.DecisionEntry{
		proposal("dec-1", baseAt, dto.DecisionImpactHigh, dto.DecisionReversible, "允许写主工作区？"),
		proposal("dec-2", baseAt+1000, dto.DecisionImpactHigh, dto.DecisionReversible, "允许改 GUI？"),
		proposal("dec-3", baseAt+2000, dto.DecisionImpactHigh, dto.DecisionReversible, "允许删缓存？"),
		decisionRow("dec-1-done", baseAt+3000, "dec-1", "stop",
			dto.DecisionProposalDigest(proposal("dec-1", baseAt, dto.DecisionImpactHigh, dto.DecisionReversible, "允许写主工作区？"))),
		{
			Schema: dto.DecisionSchema,
			ID:     "od-1",
			At:     baseAt + 4000,
			Kind:   dto.DecisionKindOrphanDispose,
			Ref:    "dec-3",
			Actor:  dto.DecisionActor{Kind: dto.DecisionActorUser},
			Chosen: dto.DecisionDisposeVoid,
			Effect: "孤儿作废",
		},
	})
	pending := Pending(live)
	if len(pending) != 1 || pending[0].ID != "dec-2" {
		t.Fatalf("待拍板应只剩 dec-2，实际 %+v", pending)
	}
	if len(live) != 5 {
		t.Fatalf("折后的视图应保留全部 5 条事实（含结案与处置），实际 %d", len(live))
	}
	for _, item := range live {
		switch item.Entry.ID {
		case "dec-1":
			if !item.Closed || item.ClosedBy != "dec-1-done" || item.Entry.Chosen != "stop" {
				t.Fatalf("dec-1 的结案态不对：%+v", item)
			}
		case "dec-3":
			if !item.Closed || item.ClosedBy != "od-1" {
				t.Fatalf("dec-3 的处置态不对：%+v", item)
			}
		}
	}
}

// TestFoldKeepsFirstRowForDuplicateID：文件被外力改过出现重复 ID 时，先到先算，
// 且不复制成两条（折叠不许把一行事实变成两行视图）。
func TestFoldKeepsFirstRowForDuplicateID(t *testing.T) {
	first := proposal("dec-1", baseAt, dto.DecisionImpactLow, dto.DecisionReversible, "原问题")
	second := proposal("dec-1", baseAt+1, dto.DecisionImpactCritical, dto.DecisionIrreversible, "被塞进来的第二行")
	live := Fold([]dto.DecisionEntry{first, second})
	if len(live) != 1 || live[0].Entry.Question != "原问题" {
		t.Fatalf("重复 ID 应保留先到的行，实际 %+v", live)
	}
}

// ── 用例：孤儿处置的两条路后果相反 ────────────────────────────────────────────

// TestFoldOrphanReattachDoesNotClose —— "重新挂上"不算结案：卡片仍在「待你拍板」列。
//
// 为什么单独钉这条：`void` 与 `reattach` 都是 orphan_dispose 条目，折叠时若一律
// 标结案，人刚说"它仍有效"那张卡就从看板上消失了——最该被看见的一张卡被自己的
// 处置动作藏起来，这比不处置更糟。
func TestFoldOrphanReattachDoesNotClose(t *testing.T) {
	live := Fold([]dto.DecisionEntry{
		proposal("dec-1", baseAt, dto.DecisionImpactHigh, dto.DecisionReversible, "允许删缓存？"),
		{
			Schema: dto.DecisionSchema,
			ID:     "dec-1-orphan-reattach",
			At:     baseAt + 1000,
			Kind:   dto.DecisionKindOrphanDispose,
			Ref:    "dec-1",
			Actor:  dto.DecisionActor{Kind: dto.DecisionActorUser, Surface: "tui"},
			Chosen: dto.DecisionDisposeReattach,
			Reason: "仍然有效",
			Effect: "重新挂上：继续等人拍板",
		},
	})
	if len(live) != 2 {
		t.Fatalf("折后应保留两条事实，实际 %d", len(live))
	}
	if live[0].Closed {
		t.Fatalf("重新挂上把提案标成了结案：%+v", live[0])
	}
	if !live[0].Claimed || live[0].ClaimedBy != "dec-1-orphan-reattach" {
		t.Fatalf("重新挂上应留下“人已认领”的痕迹：%+v", live[0])
	}
	pending := Pending(live)
	if len(pending) != 1 || pending[0].ID != "dec-1" {
		t.Fatalf("重新挂上之后提案仍应出现在「待你拍板」列，实际 %+v", pending)
	}

	// 认领之后仍可作废（人要能改主意）：作废才是结案。
	live = Fold([]dto.DecisionEntry{
		proposal("dec-1", baseAt, dto.DecisionImpactHigh, dto.DecisionReversible, "允许删缓存？"),
		{
			Schema: dto.DecisionSchema,
			ID:     "dec-1-orphan-reattach",
			At:     baseAt + 1000,
			Kind:   dto.DecisionKindOrphanDispose,
			Ref:    "dec-1",
			Actor:  dto.DecisionActor{Kind: dto.DecisionActorUser, Surface: "tui"},
			Chosen: dto.DecisionDisposeReattach,
			Effect: "重新挂上：继续等人拍板",
		},
		{
			Schema: dto.DecisionSchema,
			ID:     "dec-1-orphan-void",
			At:     baseAt + 2000,
			Kind:   dto.DecisionKindOrphanDispose,
			Ref:    "dec-1",
			Actor:  dto.DecisionActor{Kind: dto.DecisionActorUser},
			Chosen: dto.DecisionDisposeVoid,
			Effect: "作废：这张卡不再算数",
		},
	})
	if !live[0].Closed || live[0].ClosedBy != "dec-1-orphan-void" {
		t.Fatalf("作废之后提案应结案（由 void 那行）：%+v", live[0])
	}
	if got := Pending(live); len(got) != 0 {
		t.Fatalf("作废之后「待你拍板」应变空，实际 %+v", got)
	}
}

// TestAppendRejectsUnknownDisposition —— 处置结论词表封闭：外来词当场拒绝。
func TestAppendRejectsUnknownDisposition(t *testing.T) {
	root := t.TempDir()
	mustAppend(t, root, proposal("dec-1", baseAt, dto.DecisionImpactHigh, dto.DecisionReversible, "允许删缓存？"))
	_, err := Append(root, []dto.DecisionEntry{{
		Schema: dto.DecisionSchema,
		ID:     "dec-1-orphan-invalidate",
		At:     baseAt + 1000,
		Kind:   dto.DecisionKindOrphanDispose,
		Ref:    "dec-1",
		Actor:  dto.DecisionActor{Kind: dto.DecisionActorUser},
		Chosen: "invalidate",
		Effect: "随手写的结论",
	}})
	if err == nil {
		t.Fatal("词表外的处置结论被收进账本了：append-only 写错就改不回来，必须当场拒绝")
	}
}
