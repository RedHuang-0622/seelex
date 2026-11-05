// Package input owns input-facing application policies that do not dispatch or
// execute commands, skills, plugins or conversations.
package input

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// sigil 词表与候选形状的唯一事实源是 contract/dto：驱动（TUI/GUI 输入框）要渲染
// 补全列表，但它们不允许依赖 application/* 实现包。这里只做别名与转发，不另存一份。
const (
	SigilCommand = dto.SigilCommand
	SigilPlugin  = dto.SigilPlugin
	SigilSkill   = dto.SigilSkill
)

const (
	SuggestionKindCommand = dto.SuggestionKindCommand
	SuggestionKindSkill   = dto.SuggestionKindSkill
	SuggestionKindPlugin  = dto.SuggestionKindPlugin
)

// Suggestion is a directly executable input candidate.
type Suggestion = dto.Suggestion

// Deps supplies the authoritative command, Skill and Plugin directories.
type Deps struct {
	CommandSuggestions func() []Suggestion
	SkillSuggestions   func() []Suggestion
	PluginSuggestions  func() []Suggestion
	HasPlugin          func(string) bool
	HasSkill           func(string) bool
	HasVisibleTool     func(string) bool
}

// Application shapes prefix suggestions without owning any directory state.
type Application struct {
	deps Deps
}

// New constructs the input suggestion application.
func New(deps Deps) *Application {
	return &Application{deps: deps}
}

// Sigils returns a copy of the authoritative sigil order.
func Sigils() []string {
	return dto.Sigils()
}

// Parse splits an input sigil from its candidate prefix.
func Parse(value string) (trigger, prefix string, ok bool) {
	return dto.Parse(value)
}

// HasSigilPrefix reports whether input starts with an authoritative sigil.
func HasSigilPrefix(value string) bool {
	return dto.HasSigilPrefix(value)
}

// SigilOf returns the leading sigil, or an empty string for ordinary input.
func SigilOf(value string) string {
	return dto.SigilOf(value)
}

// Suggestions combines candidates from the domain directories, filters by the
// typed prefix and applies the stable command → skill → plugin order.
//
// 返回 error（D21）：补全目录（命令 / Skill / 插件）是装配交进来的函数值，缺一个
// 今天就是**调用即 panic**；信号量前缀打下去就把输入框打崩，是最坏的失败形态。
// 现在缺目录 = 一条可上报的失败，前端只需说"补全不可用"，输入框照常能打字。
func (application *Application) Suggestions(value string) ([]Suggestion, error) {
	if application == nil {
		return nil, errors.New("input: suggestion application is not wired")
	}
	trigger, prefix, ok := Parse(value)
	if !ok || strings.Contains(prefix, " ") {
		return nil, nil
	}
	all := make([]Suggestion, 0)
	switch trigger {
	case SigilCommand:
		if application.deps.CommandSuggestions == nil || application.deps.SkillSuggestions == nil {
			return nil, errors.New("input: command/skill suggestion directory is not wired")
		}
		all = append(all, application.deps.CommandSuggestions()...)
		all = append(all, application.deps.SkillSuggestions()...)
	case SigilPlugin:
		if application.deps.PluginSuggestions == nil {
			return nil, errors.New("input: plugin suggestion directory is not wired")
		}
		all = append(all, application.deps.PluginSuggestions()...)
	case SigilSkill:
		if application.deps.SkillSuggestions == nil {
			return nil, errors.New("input: skill suggestion directory is not wired")
		}
		all = append(all, application.deps.SkillSuggestions()...)
	}
	return filterSuggestions(prefix, all), nil
}

// SuggestionsFromCatalog applies the same filter and ordering to a catalog
// carried by a frontend snapshot.
func SuggestionsFromCatalog(value string, all []Suggestion) []Suggestion {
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

// Catalog returns a stable copy of the complete command/skill/plugin directory.
// Snapshot producers use it to carry completion candidates to split drivers;
// filtering remains in Suggestions.
func (application *Application) Catalog() []Suggestion {
	if application == nil {
		return nil
	}
	all := make([]Suggestion, 0)
	if application.deps.CommandSuggestions != nil {
		all = append(all, application.deps.CommandSuggestions()...)
	}
	if application.deps.SkillSuggestions != nil {
		all = append(all, application.deps.SkillSuggestions()...)
	}
	if application.deps.PluginSuggestions != nil {
		all = append(all, application.deps.PluginSuggestions()...)
	}
	return append([]Suggestion(nil), all...)
}

// SigilMigrationHint explains the correct sigil when a name exists in another
// input domain. It performs no I/O and returns an empty string when no
// migration target exists.
func (application *Application) SigilMigrationHint(used, name string) string {
	name = strings.TrimSpace(name)
	if application == nil || name == "" {
		return ""
	}
	hints := make([]string, 0, 2)
	if used != SigilPlugin && application.deps.HasPlugin != nil && application.deps.HasPlugin(name) {
		hints = append(hints, fmt.Sprintf("切换插件用 %s%s", SigilPlugin, name))
	}
	if used != SigilSkill && application.deps.HasSkill != nil && application.deps.HasSkill(name) {
		hints = append(hints, fmt.Sprintf("召回 Skill 用 %s%s", SigilSkill, name))
	}
	if len(hints) == 0 {
		return ""
	}
	return "（" + strings.Join(hints, "；") + "）"
}

// UnknownCommandNotice reports an unknown command and adds only applicable,
// catalog-backed recovery hints.
func (application *Application) UnknownCommandNotice(name string) string {
	trimmed := strings.TrimSpace(name)
	notice := fmt.Sprintf("未知命令: %s。输入 %shelp 查看可用命令。", trimmed, SigilCommand)
	hints := make([]string, 0, 2)
	if application != nil && application.deps.HasVisibleTool != nil && application.deps.HasVisibleTool(trimmed) {
		hints = append(hints, fmt.Sprintf("「%s」是当前会话可见工具；可直接输入 %s%s <JSON参数> 执行（仍经权限门）", trimmed, SigilCommand, trimmed))
	}
	if counterpart := application.commandCounterpart(trimmed); counterpart != "" {
		hints = append(hints, fmt.Sprintf("你是想用 %s%s 吗？", SigilCommand, counterpart))
	}
	if len(hints) == 0 {
		return notice
	}
	return notice + "（" + strings.Join(hints, "；") + "）"
}

// commandCounterpart finds the closest registered command. Prefix and
// containment matches win; bounded edit distance handles ordinary typos.
func (application *Application) commandCounterpart(name string) string {
	if application == nil || application.deps.CommandSuggestions == nil {
		return ""
	}
	lower := strings.ToLower(strings.TrimSpace(name))
	if lower == "" {
		return ""
	}
	best, bestScore := "", 0
	for _, suggestion := range application.deps.CommandSuggestions() {
		if suggestion.Kind != "" && suggestion.Kind != SuggestionKindCommand {
			continue
		}
		candidate := strings.ToLower(suggestion.Text)
		if candidate == "" || candidate == lower {
			continue
		}
		matched := strings.HasPrefix(lower, candidate) || strings.Contains(lower, candidate)
		if !matched && len(candidate) <= 16 && len(lower) <= 16 {
			matched = editDistanceAtMost(lower, candidate, 2)
		}
		if matched && len(candidate) > bestScore {
			best, bestScore = candidate, len(candidate)
		}
	}
	return best
}

// editDistanceAtMost is the bounded Levenshtein check used only for command
// recovery. It keeps two rows and exits as soon as every current cell exceeds
// the limit.
func editDistanceAtMost(a, b string, limit int) bool {
	ar, br := []rune(a), []rune(b)
	if diff := len(ar) - len(br); diff > limit || diff < -limit {
		return false
	}
	previous := make([]int, len(br)+1)
	current := make([]int, len(br)+1)
	for index := range previous {
		previous[index] = index
	}
	for row := 1; row <= len(ar); row++ {
		current[0] = row
		rowMin := current[0]
		for column := 1; column <= len(br); column++ {
			cost := 1
			if ar[row-1] == br[column-1] {
				cost = 0
			}
			current[column] = min(
				previous[column]+1,
				min(current[column-1]+1, previous[column-1]+cost),
			)
			if current[column] < rowMin {
				rowMin = current[column]
			}
		}
		if rowMin > limit {
			return false
		}
		copy(previous, current)
	}
	return previous[len(br)] <= limit
}
