package memory

import (
	"fmt"
	"math"
	"sort"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// actrProtectionBonus 是 decision / gotcha 条目的 ACT-R 冷归档保护加权（+1.5）。
const actrProtectionBonus = 1.5

// RangeSearchStats 记录 2-adic 位图范围检索的剪枝与扫描统计。
type RangeSearchStats struct {
	BlocksTotal    int `json:"blocks_total"`
	BlocksPruned   int `json:"blocks_pruned"`
	EntriesTotal   int `json:"entries_total"`
	EntriesScanned int `json:"entries_scanned"`
}

// PruningRatio 返回二进块剪枝比例（0..1）。
func (s RangeSearchStats) PruningRatio() float64 {
	if s.BlocksTotal <= 0 {
		return 0
	}
	return float64(s.BlocksPruned) / float64(s.BlocksTotal)
}

// RangeSearchResult 是范围检索的返回结果与剪枝统计。
type RangeSearchResult struct {
	Entries []Entry          `json:"entries"`
	Stats   RangeSearchStats `json:"stats"`
}

// ReadLineRange 按逻辑行号闭区间 [lineFrom, lineTo] 读回作用域内相交的所有记忆条目。
func ReadLineRange(baseDir, scope string, lineFrom, lineTo uint64) ([]Entry, error) {
	if lineTo > 0 && lineFrom > lineTo {
		return nil, fmt.Errorf("memory: line_from (%d) > line_to (%d)", lineFrom, lineTo)
	}
	state, err := Load(baseDir, scope)
	if err != nil {
		return nil, err
	}
	return ReadLineRangeFromState(state, lineFrom, lineTo)
}

// ReadLineRangeFromState 从已加载的 State 按闭区间 [lineFrom, lineTo] 过滤条目。
func ReadLineRangeFromState(state State, lineFrom, lineTo uint64) ([]Entry, error) {
	if lineTo > 0 && lineFrom > lineTo {
		return nil, fmt.Errorf("memory: line_from (%d) > line_to (%d)", lineFrom, lineTo)
	}
	out := make([]Entry, 0, len(state.Entries))
	for _, e := range state.Entries {
		if entryOverlapsRange(e, lineFrom, lineTo) {
			out = append(out, e)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].LineFrom != out[j].LineFrom {
			return out[i].LineFrom < out[j].LineFrom
		}
		if out[i].LineTo != out[j].LineTo {
			return out[i].LineTo < out[j].LineTo
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// SearchInRange 从磁盘加载作用域索引并执行 2-adic 范围检索。
func SearchInRange(baseDir, scope string, q dto.MemoryRangeQuery) (RangeSearchResult, error) {
	if err := q.Validate(); err != nil {
		return RangeSearchResult{}, err
	}
	_, idx, err := LoadWithIndex(baseDir, scope)
	if err != nil {
		return RangeSearchResult{}, err
	}
	return idx.searchInRangeValidated(q), nil
}

// SearchInRangeState 在已加载的 State 上构建 2-adic 索引并执行范围检索（供 tool 层零磁盘重复读复用）。
func SearchInRangeState(state State, q dto.MemoryRangeQuery) (RangeSearchResult, error) {
	if err := q.Validate(); err != nil {
		return RangeSearchResult{}, err
	}
	idx := BuildDyadicIndex(state.Entries)
	return idx.searchInRangeValidated(q), nil
}

// ComputeActivation 按 ACT-R 幂律公式计算单条记忆的激活热度分：
//
//	B_i(t) = ln(h_i / (1 - d)) - d * ln(t - t_last + 1) + w_kind
//
// 其中 decision / gotcha 享有 +1.5 保护加权，decay 缺省为 0.5。
func ComputeActivation(act dto.MemoryActivation, kind string, nowTS int64, decay float64) float64 {
	if decay <= 0 || decay >= 1 {
		decay = 0.5
	}
	hits := float64(act.Hits)
	if hits < 1 {
		hits = 1
	}
	elapsed := int64(0)
	if act.LastUsedTS > 0 && nowTS > act.LastUsedTS {
		elapsed = nowTS - act.LastUsedTS
	}
	bonus := 0.0
	if kind == KindDecision || kind == KindGotcha {
		bonus = actrProtectionBonus
	}
	return math.Log(hits/(1-decay)) - decay*math.Log(float64(elapsed)+1) + bonus
}

// SortColdArchiveCandidates 返回按 ACT-R 激活分升序（最冷优先）排列的条目副本，
// 同分按 ID 升序确定性决胜。
func SortColdArchiveCandidates(entries []Entry, nowTS int64, decay float64) []Entry {
	out := make([]Entry, len(entries))
	copy(out, entries)
	sort.Slice(out, func(i, j int) bool {
		si := ComputeActivation(out[i].Activation, out[i].Kind, nowTS, decay)
		sj := ComputeActivation(out[j].Activation, out[j].Kind, nowTS, decay)
		if si != sj {
			return si < sj
		}
		return out[i].ID < out[j].ID
	})
	return out
}
