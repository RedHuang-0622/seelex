package context_runtime

import (
	"strings"
	"testing"
)

func TestComposeRequestTailPlacesReminderBeforeInput(t *testing.T) {
	got := composeRequestTail("用户输入", "<!-- work -->\nwork", "<!-- env -->\nenv")
	if !strings.HasPrefix(got, "<system-reminder>") {
		t.Fatalf("工作块与环境块应包裹在 <system-reminder> 中并置于输入前: %q", got)
	}
	if !strings.HasSuffix(got, "用户输入") {
		t.Fatalf("用户输入必须位于字符串最末尾: %q", got)
	}
	reminderEnd := strings.Index(got, "</system-reminder>")
	inputAt := strings.Index(got, "用户输入")
	if reminderEnd < 0 || inputAt <= reminderEnd {
		t.Fatalf("</system-reminder> 必须在用户输入之前闭合: %q", got)
	}
	want := "<system-reminder>\n<!-- work -->\nwork\n\n<!-- env -->\nenv\n</system-reminder>\n\n用户输入"
	if got != want {
		t.Fatalf("tail = %q, want %q", got, want)
	}
}

func TestComposeRequestTailOmitsEmptyBlocks(t *testing.T) {
	if got := composeRequestTail("用户输入", "", ""); got != "用户输入" {
		t.Fatalf("got %q", got)
	}
	if got := composeRequestTail("", "", "<!-- env -->\nenv"); got != "<system-reminder>\n<!-- env -->\nenv\n</system-reminder>" {
		t.Fatalf("got %q", got)
	}
}

func TestDiffTailBlocksSkipsUnchangedReminder(t *testing.T) {
	c := &Coordinator{}
	w1, e1 := c.diffTailBlocks("s1", "work-v1", "env-v1")
	if w1 != "work-v1" || e1 != "env-v1" {
		t.Fatalf("turn 1 got (%q, %q), want (work-v1, env-v1)", w1, e1)
	}
	w2, e2 := c.diffTailBlocks("s1", "work-v1", "env-v1")
	if w2 != "" || e2 != "" {
		t.Fatalf("turn 2 unchanged must be omitted, got (%q, %q)", w2, e2)
	}
	w3, e3 := c.diffTailBlocks("s1", "work-v2", "env-v1")
	if w3 != "work-v2" || e3 != "" {
		t.Fatalf("turn 3 only changed workTable should emit, got (%q, %q)", w3, e3)
	}
	wOther, eOther := c.diffTailBlocks("s2", "work-v1", "env-v1")
	if wOther != "work-v1" || eOther != "env-v1" {
		t.Fatalf("other session must be independent, got (%q, %q)", wOther, eOther)
	}
}
