package dto

import (
	"reflect"
	"testing"
)

func TestFilterSuggestionsIsolatesSigilDomains(t *testing.T) {
	catalog := []Suggestion{
		{Text: "clear", Description: "清空会话", Kind: SuggestionKindCommand},
		{Text: "compact", Description: "压缩上下文", Kind: SuggestionKindCommand},
		{Text: "review", Description: "代码审查", Kind: SuggestionKindSkill},
		{Text: "planner", Description: "任务规划", Kind: SuggestionKindSkill},
		{Text: "code", Description: "编程插件", Kind: SuggestionKindPlugin},
		{Text: "off", Description: "停用所有插件", Kind: SuggestionKindPlugin},
	}
	original := append([]Suggestion(nil), catalog...)

	t.Run("hash returns only plugins", func(t *testing.T) {
		got := FilterSuggestions("#", catalog)
		want := []Suggestion{
			{Text: "code", Description: "编程插件", Kind: SuggestionKindPlugin},
			{Text: "off", Description: "停用所有插件", Kind: SuggestionKindPlugin},
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("FilterSuggestions(#) = %#v, want %#v", got, want)
		}
	})

	t.Run("dollar returns only skills", func(t *testing.T) {
		got := FilterSuggestions("$", catalog)
		want := []Suggestion{
			{Text: "planner", Description: "任务规划", Kind: SuggestionKindSkill},
			{Text: "review", Description: "代码审查", Kind: SuggestionKindSkill},
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("FilterSuggestions($) = %#v, want %#v", got, want)
		}
	})

	t.Run("slash excludes plugins and orders commands before skills", func(t *testing.T) {
		got := FilterSuggestions("/", catalog)
		want := []Suggestion{
			{Text: "clear", Description: "清空会话", Kind: SuggestionKindCommand},
			{Text: "compact", Description: "压缩上下文", Kind: SuggestionKindCommand},
			{Text: "planner", Description: "任务规划", Kind: SuggestionKindSkill},
			{Text: "review", Description: "代码审查", Kind: SuggestionKindSkill},
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("FilterSuggestions(/) = %#v, want %#v", got, want)
		}
	})

	t.Run("prefix filtering respects sigil domain", func(t *testing.T) {
		gotHash := FilterSuggestions("#c", catalog)
		wantHash := []Suggestion{
			{Text: "code", Description: "编程插件", Kind: SuggestionKindPlugin},
		}
		if !reflect.DeepEqual(gotHash, wantHash) {
			t.Fatalf("FilterSuggestions(#c) = %#v, want %#v", gotHash, wantHash)
		}

		gotDollar := FilterSuggestions("$c", catalog)
		if len(gotDollar) != 0 {
			t.Fatalf("FilterSuggestions($c) = %#v, want empty (commands must not leak into $)", gotDollar)
		}

		gotSlash := FilterSuggestions("/c", catalog)
		wantSlash := []Suggestion{
			{Text: "clear", Description: "清空会话", Kind: SuggestionKindCommand},
			{Text: "compact", Description: "压缩上下文", Kind: SuggestionKindCommand},
		}
		if !reflect.DeepEqual(gotSlash, wantSlash) {
			t.Fatalf("FilterSuggestions(/c) = %#v, want %#v", gotSlash, wantSlash)
		}
	})

	t.Run("rejects arguments and non-sigil input", func(t *testing.T) {
		for _, raw := range []string{"", "clear", "%clear", "#code arg", "$review arg", "/clear now"} {
			if got := FilterSuggestions(raw, catalog); got != nil {
				t.Fatalf("FilterSuggestions(%q) = %#v, want nil", raw, got)
			}
		}
	})

	if !reflect.DeepEqual(catalog, original) {
		t.Fatalf("FilterSuggestions mutated caller catalog slice:\ngot:  %#v\nwant: %#v", catalog, original)
	}
}
