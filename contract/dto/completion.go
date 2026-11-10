package dto

import (
	"sort"
	"strings"
)

// completion.go —— 输入补全过滤的权威实现（M4，docs/2026-11-10-gui-slimming/plan.md）。
//
// 原件在 application/input（suggestions.go）：语法解析（Parse/Sigils/词表）本来就
// 在本包，过滤逻辑的全部依赖（Suggestion、SuggestionKind、Parse）也都是本包类型，
// 所以整体下沉——GUI/TUI 前端直接消费，不再为此链接 application。
// 唯一实现：application/input.SuggestionsFromCatalog 是同身份别名。

// FilterSuggestions applies the authoritative parser and stable filtering
// order to a snapshot-carried completion catalog.
//
// 输入带权威信号前缀（Parse）时按前缀过滤候选，并按 command → skill → plugin
// 的稳定顺序返回；无前缀 / 前缀含空格 / 空目录返回 nil。
func FilterSuggestions(value string, all []Suggestion) []Suggestion {
	_, prefix, ok := Parse(value)
	if !ok || strings.Contains(prefix, " ") || len(all) == 0 {
		return nil
	}
	return filterSuggestions(prefix, all)
}

func filterSuggestions(prefix string, all []Suggestion) []Suggestion {
	lower := strings.ToLower(prefix)
	filtered := all[:0]
	for _, suggestion := range all {
		if lower == "" || strings.HasPrefix(strings.ToLower(suggestion.Text), lower) {
			filtered = append(filtered, suggestion)
		}
	}
	priority := map[string]int{
		SuggestionKindCommand: 0,
		SuggestionKindSkill:   1,
		SuggestionKindPlugin:  2,
	}
	sort.SliceStable(filtered, func(i, j int) bool {
		if priority[filtered[i].Kind] != priority[filtered[j].Kind] {
			return priority[filtered[i].Kind] < priority[filtered[j].Kind]
		}
		return filtered[i].Text < filtered[j].Text
	})
	return append([]Suggestion(nil), filtered...)
}
