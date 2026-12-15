package prompt_layer_test

import (
	"strings"
	"testing"

	promptassets "github.com/RedHuang-0622/seelex/kernel/prompt/assets"
)

// TestSystemPromptReadToolDiscipline pins D8 of docs/arch/read-tool-convergence.md:
// system instructions must steer viewing work to grep_search/read_file/glob
// instead of shelling out to bash for simple reading and searching.
func TestSystemPromptReadToolDiscipline(t *testing.T) {
	instructions := promptassets.SystemInstructions()
	lower := strings.ToLower(instructions)

	required := []string{
		"grep_search",
		"read_file",
		"glob",
		"offset",
		"limit",
		"reads",
		"include",
		"source-labeled",
		"**",
		"Get-Content",
		"bash",
	}
	for _, token := range required {
		if !strings.Contains(lower, strings.ToLower(token)) {
			t.Errorf("system instructions missing read-tool discipline token %q", token)
		}
	}

	examples := []string{
		"grep_search(pattern=",
		"read_file(path=",
		"glob(pattern=",
	}
	for _, example := range examples {
		if !strings.Contains(instructions, example) {
			t.Errorf("system instructions missing parameter example %q", example)
		}
	}

	forbidden := []string{
		"use bash grep",
		"use bash for simple searches",
		"line_numbers:true",
		"regex:false",
	}
	for _, phrase := range forbidden {
		if strings.Contains(lower, phrase) {
			t.Errorf("system instructions contradict read-tool discipline: %q", phrase)
		}
	}
}
