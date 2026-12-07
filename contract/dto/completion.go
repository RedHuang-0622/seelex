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

// FilterSuggestions applies the authoritative parser, isolates candidates by
// sigil domain (`/` → command+skill, `#` → plugin, `$` → skill), filters by
// prefix, and sorts in stable command → skill → plugin order.
//
// 输入带权威信号前缀（Parse）时按前缀与 sigil 域过滤候选，并按
// command → skill → plugin 的稳定顺序返回；无前缀 / 前缀含空格 / 空目录返回 nil。
// 本函数不修改调用方传入的 all 切片。
func FilterSuggestions(value string, all []Suggestion) []Suggestion {
	trigger, prefix, ok := Parse(value)
	if !ok || strings.Contains(prefix, " ") || len(all) == 0 {
		return nil
	}
	return filterSuggestions(trigger, prefix, all)
}

func suggestionMatchesTrigger(trigger, kind string) bool {
	switch trigger {
	case SigilCommand:
		return kind == SuggestionKindCommand || kind == SuggestionKindSkill
	case SigilPlugin:
		return kind == SuggestionKindPlugin
	case SigilSkill:
		return kind == SuggestionKindSkill
	default:
		return false
	}
}

func filterSuggestions(trigger, prefix string, all []Suggestion) []Suggestion {
	lower := strings.ToLower(prefix)
	filtered := make([]Suggestion, 0, len(all))
	for _, suggestion := range all {
		if !suggestionMatchesTrigger(trigger, suggestion.Kind) {
			continue
		}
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
	return filtered
}
