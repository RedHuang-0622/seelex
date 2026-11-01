package decision

import (
	"sort"
	"strings"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// Live 是账本某一行的「当前视图」：内容可能被后来的更正覆盖，状态可能被后来的
// 裁决结案。**事实流里的原行永远不动**——这里只是把它折出来给人看。
type Live struct {
	Entry dto.DecisionEntry
	// Closed 表示这个决策点已被某条结案/处置条目处理过。
	Closed   bool
	ClosedBy string
	// Claimed 表示有人对这条提案做过"重新挂上"的处置：它**仍然待拍板**，
	// 但已经不是无主的了（孤儿处置口不该再把它列出来）。
	//
	// 为什么不复用 Closed：把人已认领读成已结案，看板会凭空少一张待拍板的卡，
	// 而那正是最需要人看见的一张。
	Claimed   bool
	ClaimedBy string
	// CorrectedBy 是被哪条更正覆盖（空 = 从未更正）。
	CorrectedBy string
}

// foldState 是"边追加边折叠"的单一实现：Append 的入账前校验与 ReadLive 的
// 视图都走它，避免出现第二套折叠规则（两套规则 = 两种"算数"）。
type foldState struct {
	live  []Live
	index map[string]int
}

func newFoldState() *foldState {
	return &foldState{index: make(map[string]int)}
}

// apply 折进一行。折叠规则（改之前先想清楚"谁算数"）：
//
//   - 重复 ID：先到先算（Append 侧已拒绝重复，这里只兜住被外力改过的文件）；
//   - decision：把 Ref 指向的 proposal 标结案，并把结论抄到提案上
//     （看板/审计读一处就够）；
//   - orphan_dispose：**两条路后果相反**，不能混着折：
//     `void` 才标结案（这张卡不再算数）；`reattach` 只记"人已认领"
//     （它仍然在等人拍板，把它标成 Closed 会让看板「待你拍板」列凭空少一张卡）；
//   - correction：把非空字段覆盖到 Ref 指向的条目上，并记 CorrectedBy。
func (state *foldState) apply(row dto.DecisionEntry) {
	id := strings.TrimSpace(row.ID)
	if id == "" {
		return
	}
	if _, exists := state.index[id]; exists {
		return
	}
	state.index[id] = len(state.live)
	state.live = append(state.live, Live{Entry: row})
	position := len(state.live) - 1
	switch row.Kind {
	case dto.DecisionKindDecision, dto.DecisionKindOrphanDispose:
		target, ok := state.index[strings.TrimSpace(row.Ref)]
		if !ok || target == position {
			return
		}
		if state.live[target].Entry.Kind != dto.DecisionKindProposal {
			return
		}
		if row.Kind == dto.DecisionKindOrphanDispose && row.Chosen == dto.DecisionDisposeReattach {
			state.live[target].Claimed = true
			state.live[target].ClaimedBy = id
			return
		}
		state.live[target].Closed = true
		state.live[target].ClosedBy = id
		state.live[target].Entry.Chosen = row.Chosen
	case dto.DecisionKindCorrection:
		target, ok := state.index[strings.TrimSpace(row.Ref)]
		if !ok || target == position {
			return
		}
		applyCorrection(&state.live[target], row)
	}
}

// applyCorrection 把更正条目的非空字段覆盖到被更正条目上。
//
// 只覆盖非空字段是刻意的：更正条目通常只带"改什么 + 为什么"，没写的字段表示
// "这一版不动"，不是"清空"（清空在新证据下应该有自己的一条事实，而不是靠留空
// 隐式表达）。
//
// **不覆盖 Actor / Reason**：谁拍的板、当时为什么拍，是原件的一部分；更正由谁
// 发起、为什么改，记在更正条目自己身上（审计的"更正"段）。把两者混成一个字段，
// 账本就再也答不出"谁拍的板"了。
func applyCorrection(target *Live, correction dto.DecisionEntry) {
	entry := &target.Entry
	if correction.Question != "" {
		entry.Question = correction.Question
	}
	if correction.Effect != "" {
		entry.Effect = correction.Effect
	}
	if correction.Reversibility != "" {
		entry.Reversibility = correction.Reversibility
	}
	if correction.Worst.Level != "" {
		entry.Worst = correction.Worst
	}
	if len(correction.Options) > 0 {
		entry.Options = correction.Options
	}
	if len(correction.Evidence) > 0 {
		entry.Evidence = correction.Evidence
	}
	if correction.Chosen != "" {
		entry.Chosen = correction.Chosen
	}
	target.CorrectedBy = correction.ID
}

func (state *foldState) lookup(id string) (Live, bool) {
	position, ok := state.index[strings.TrimSpace(id)]
	if !ok {
		return Live{}, false
	}
	return state.live[position], true
}

func (state *foldState) view() []Live {
	folded := make([]Live, len(state.live))
	copy(folded, state.live)
	return folded
}

// Fold 把事实流折成当前视图（文件序）。
func Fold(rows []dto.DecisionEntry) []Live {
	state := newFoldState()
	for _, row := range rows {
		state.apply(row)
	}
	return state.view()
}

// ReadLive 读事实流并折成当前视图。
func ReadLive(projectRoot string) ([]Live, error) {
	rows, err := ReadAll(projectRoot)
	if err != nil {
		return nil, err
	}
	return Fold(rows), nil
}

// Pending 返回「待你拍板」：已开点、未结案、未被处置的提案，按
// 最坏影响 × 不可逆 降序（同分按开启时间早者，再同分按 ID）。
//
// 时间**不是**主序（§5 H3）：先做最坏最不可逆的那件，而不是最早进来的那件。
func Pending(live []Live) []dto.DecisionEntry {
	pending := make([]dto.DecisionEntry, 0, len(live))
	for _, item := range live {
		if item.Entry.Kind != dto.DecisionKindProposal || item.Closed {
			continue
		}
		pending = append(pending, item.Entry)
	}
	return SortPending(pending)
}

// SortPending 按排序键稳定排序（纯函数，看板/驱动侧/TUI 共用一份口径）。
func SortPending(entries []dto.DecisionEntry) []dto.DecisionEntry {
	sorted := make([]dto.DecisionEntry, len(entries))
	copy(sorted, entries)
	sort.SliceStable(sorted, func(i, j int) bool {
		left, right := dto.DecisionScore(sorted[i]), dto.DecisionScore(sorted[j])
		if left != right {
			return left > right
		}
		if sorted[i].At != sorted[j].At {
			return sorted[i].At < sorted[j].At
		}
		return sorted[i].ID < sorted[j].ID
	})
	return sorted
}

// PendingOf 读事实流并直出「待你拍板」列。
func PendingOf(projectRoot string) ([]dto.DecisionEntry, error) {
	live, err := ReadLive(projectRoot)
	if err != nil {
		return nil, err
	}
	return Pending(live), nil
}
