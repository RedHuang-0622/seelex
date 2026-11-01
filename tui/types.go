package tui

import "github.com/RedHuang-0622/seelex/contract/dto"

func currentSuggestions(model Model) []dto.Suggestion {
	return model.deps.Completion.Suggestions(model.textarea.Value())
}
