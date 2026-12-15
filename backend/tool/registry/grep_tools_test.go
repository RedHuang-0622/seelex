package registry

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	security "github.com/RedHuang-0622/seelex/backend/limit/gate"
)

func TestGrepSchemaDeclaresMinimalFields(t *testing.T) {
	var gotDesc string
	var gotSchema map[string]interface{}
	router := NewRouter(Deps{
		RegisterTool: func(name, description string, schema map[string]interface{}, _ func(context.Context, string) (string, error)) {
			if name == GrepSearchToolName {
				gotDesc = description
				gotSchema = schema
			}
		},
	})
	router.Register()

	for _, needle := range []string{"regular expression", "path:line:content", "250", "include"} {
		if !strings.Contains(gotDesc, needle) {
			t.Fatalf("grep_search description %q missing %q", gotDesc, needle)
		}
	}
	props, ok := gotSchema["properties"].(map[string]interface{})
	if !ok {
		t.Fatalf("grep_search schema missing properties: %#v", gotSchema)
	}
	if len(props) != 3 {
		t.Fatalf("grep_search schema should expose exactly pattern/path/include, got %v", props)
	}
	for _, field := range []string{"pattern", "path", "include"} {
		prop, ok := props[field].(map[string]interface{})
		if !ok {
			t.Fatalf("grep_search schema missing property %q", field)
		}
		desc, _ := prop["description"].(string)
		if strings.TrimSpace(desc) == "" {
			t.Fatalf("grep_search schema property %q must have non-empty description", field)
		}
	}
}

func TestReadFileDescriptionSteersAwayFromShellOnWindows(t *testing.T) {
	desc := readFileDescription()
	for _, needle := range []string{"offset", "limit", "sed -n", "Get-Content", "Windows"} {
		if !strings.Contains(desc, needle) {
			t.Fatalf("read_file description %q missing %q", desc, needle)
		}
	}
}

// grepTestContext 绑定一个临时项目根并返回执行 ctx。
func grepTestContext(t *testing.T) (context.Context, *Router, string) {
	t.Helper()
	root := t.TempDir()
	scope := security.NewProjectScope()
	if err := scope.BindFor("sess-grep", root); err != nil {
		t.Fatalf("bind: %v", err)
	}
	router := NewRouter(Deps{
		ProjectScope: scope,
		SessionKey:   func(context.Context) string { return "sess-grep" },
	})
	return context.Background(), router, root
}

func writeGrepFixture(t *testing.T, root, name, content string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestScopedGrepRegexAndCompactOutput(t *testing.T) {
	ctx, router, root := grepTestContext(t)
	writeGrepFixture(t, root, "sample.txt", "alpha\n\tbeta\ngamma\n")

	out, err := router.scopedGrep(ctx, `{"pattern":"alpha|beta"}`)
	if err != nil {
		t.Fatalf("grep error: %v", err)
	}
	want := "sample.txt:1:alpha\nsample.txt:2:\tbeta"
	if out != want {
		t.Fatalf("grep output = %q, want %q", out, want)
	}

	none, err := router.scopedGrep(ctx, `{"pattern":"does-not-exist"}`)
	if err != nil {
		t.Fatalf("no-match grep error: %v", err)
	}
	if none != "No matches found." {
		t.Fatalf("no-match output = %q", none)
	}
}

func TestScopedGrepInvalidRegexReturnsExplicitError(t *testing.T) {
	ctx, router, root := grepTestContext(t)
	writeGrepFixture(t, root, "sample.txt", "alpha\n")

	out, err := router.scopedGrep(ctx, `{"pattern":"("}`)
	if err == nil {
		t.Fatalf("invalid regex must return error, got output %q", out)
	}
	if !strings.Contains(err.Error(), "grep_search: invalid args: invalid regex:") {
		t.Fatalf("invalid regex error = %q", err.Error())
	}
	if _, err := router.scopedGrep(ctx, `{"pattern":""}`); err == nil {
		t.Fatal("empty pattern must return an explicit error")
	}
}

func TestScopedGrepIncludeAndCap(t *testing.T) {
	ctx, router, root := grepTestContext(t)
	writeGrepFixture(t, root, "a.go", "needle one\nneedle two\n")
	writeGrepFixture(t, root, "b.txt", "needle three\n")
	writeGrepFixture(t, root, "pkg/sub/c.go", "  needle four\n")

	goOnly, err := router.scopedGrep(ctx, `{"pattern":"needle","include":"*.go"}`)
	if err != nil {
		t.Fatalf("include *.go error: %v", err)
	}
	if !strings.Contains(goOnly, "a.go:1:needle one") || !strings.Contains(goOnly, "c.go:1:  needle four") {
		t.Fatalf("include *.go output missing go matches: %s", goOnly)
	}
	if strings.Contains(goOnly, "b.txt") {
		t.Fatalf("include *.go leaked txt match: %s", goOnly)
	}

	recursive, err := router.scopedGrep(ctx, `{"pattern":"needle","include":"pkg/**/*.go"}`)
	if err != nil {
		t.Fatalf("include pkg/**/*.go error: %v", err)
	}
	if !strings.Contains(recursive, "pkg/sub/c.go:1:  needle four") || strings.Contains(recursive, "a.go") {
		t.Fatalf("include pkg/**/*.go output = %s", recursive)
	}

	var many strings.Builder
	for i := 0; i < grepInlineLimit+1; i++ {
		many.WriteString("hit\n")
	}
	writeGrepFixture(t, root, "many.txt", many.String())
	capped, err := router.scopedGrep(ctx, `{"pattern":"hit","include":"many.txt"}`)
	if err != nil {
		t.Fatalf("cap grep error: %v", err)
	}
	gotLines := strings.Split(capped, "\n")
	if len(gotLines) != grepInlineLimit+1 {
		t.Fatalf("capped output lines = %d, want %d", len(gotLines), grepInlineLimit+1)
	}
	if !strings.Contains(gotLines[len(gotLines)-1], "truncated at 250 matches") {
		t.Fatalf("missing truncation notice: %q", gotLines[len(gotLines)-1])
	}
}
