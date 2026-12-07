package fs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFileSystemActorEditPreservesCRLFAndMatchesLFAnchors(t *testing.T) {
	dir := t.TempDir()
	actor := NewFileSystemActor()

	crlfPath := filepath.Join(dir, "win.go")
	origCRLF := "package demo\r\n\r\nfunc hello() string {\r\n\treturn \"old\"\r\n}\r\n"
	if err := os.WriteFile(crlfPath, []byte(origCRLF), 0o644); err != nil {
		t.Fatal(err)
	}

	// Pass LF old_string and LF new_string against a CRLF file.
	count, err := actor.Edit(crlfPath, "func hello() string {\n\treturn \"old\"\n}", "func hello() string {\n\treturn \"new\"\n}")
	if err != nil {
		t.Fatalf("Edit CRLF file with LF anchor failed: %v", err)
	}
	if count != 1 {
		t.Fatalf("replacements = %d, want 1", count)
	}
	after, err := os.ReadFile(crlfPath)
	if err != nil {
		t.Fatal(err)
	}
	wantCRLF := "package demo\r\n\r\nfunc hello() string {\r\n\treturn \"new\"\r\n}\r\n"
	if string(after) != wantCRLF {
		t.Fatalf("after CRLF edit = %q, want %q", string(after), wantCRLF)
	}

	// LF file stays LF.
	lfPath := filepath.Join(dir, "unix.go")
	origLF := "package demo\n\nfunc hi() string {\n\treturn \"a\"\n}\n"
	if err := os.WriteFile(lfPath, []byte(origLF), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := actor.Edit(lfPath, "return \"a\"", "return \"b\"\n// ok"); err != nil {
		t.Fatalf("Edit LF file failed: %v", err)
	}
	afterLF, err := os.ReadFile(lfPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(afterLF), "\r\n") {
		t.Fatalf("LF file must not gain CRLF: %q", string(afterLF))
	}
}
