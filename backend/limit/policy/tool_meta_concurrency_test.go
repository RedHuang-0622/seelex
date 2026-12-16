package policy

import "testing"

func TestDeclaredToolMetaMarksOnlyReadViewToolsConcurrencySafe(t *testing.T) {
	for _, name := range []string{"read_file", "grep_search", "glob"} {
		meta := DeclaredToolMeta(name)
		if meta.IsConcurrencySafe == nil {
			t.Fatalf("%s must declare IsConcurrencySafe", name)
		}
		if !meta.ConcurrencySafe(`{"path":"x"}`) {
			t.Fatalf("%s classifier must return true", name)
		}
	}
	for _, name := range []string{"write_file", "edit_file", "bash", "web_search", "show_files", "skill_activate", "read_plan"} {
		meta := DeclaredToolMeta(name)
		if meta.IsConcurrencySafe != nil && meta.ConcurrencySafe(`{}`) {
			t.Fatalf("%s must not be declared concurrency-safe", name)
		}
	}
}
