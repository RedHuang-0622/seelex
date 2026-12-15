package registry

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	security "github.com/RedHuang-0622/seelex/backend/limit/gate"
)

func TestGrepSchemaDeclaresRegexAndFieldDescriptions(t *testing.T) {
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

	for _, needle := range []string{"literal", "regex:true", "a|b"} {
		if !strings.Contains(gotDesc, needle) {
			t.Fatalf("grep_search description %q missing %q", gotDesc, needle)
		}
	}
	props, ok := gotSchema["properties"].(map[string]interface{})
	if !ok {
		t.Fatalf("grep_search schema missing properties: %#v", gotSchema)
	}
	for _, field := range []string{"pattern", "path", "glob", "max_results", "regex"} {
		prop, ok := props[field].(map[string]interface{})
		if !ok {
			t.Fatalf("grep_search schema missing property %q", field)
		}
		desc, _ := prop["description"].(string)
		if strings.TrimSpace(desc) == "" {
			t.Fatalf("grep_search schema property %q must have non-empty description", field)
		}
	}
	regexProp := props["regex"].(map[string]interface{})
	if regexProp["type"] != "boolean" {
		t.Fatalf("grep_search regex property type = %v, want boolean", regexProp["type"])
	}
}

func TestReadFileDescriptionSteersAwayFromShellOnWindows(t *testing.T) {
	desc := readFileDescription()
	for _, needle := range []string{"read_file(path,start_line,end_line)", "sed -n", "Get-Content", "Windows"} {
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
		ProjectScope:   scope,
		SessionKey:     func(context.Context) string { return "sess-grep" },
		GrepMaxResults: 20,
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

func TestScopedGrepLiteralDefaultVsRegex(t *testing.T) {
	ctx, router, root := grepTestContext(t)
	writeGrepFixture(t, root, "sample.txt", "alpha\nbeta\ngamma\n")

	// 默认字面匹配：`a|b` 不含竖线字面量，不命中任何行。
	literal, err := router.scopedGrep(ctx, `{"pattern":"alpha|beta"}`)
	if err != nil {
		t.Fatalf("literal grep error: %v", err)
	}
	if strings.TrimSpace(literal) != "[]" {
		t.Fatalf("literal grep with alternation should be empty, got %s", literal)
	}

	// regex:true 按行正则匹配，同一 pattern 同时命中 alpha 与 beta。
	regexOut, err := router.scopedGrep(ctx, `{"pattern":"alpha|beta","regex":true}`)
	if err != nil {
		t.Fatalf("regex grep error: %v", err)
	}
	var results []scopedGrepResult
	if err := json.Unmarshal([]byte(regexOut), &results); err != nil {
		t.Fatalf("unmarshal regex results: %v (%s)", err, regexOut)
	}
	if len(results) != 2 {
		t.Fatalf("regex grep got %d results, want 2: %s", len(results), regexOut)
	}
	if results[0].LineNum != 1 || results[0].Content != "alpha" ||
		results[1].LineNum != 2 || results[1].Content != "beta" {
		t.Fatalf("unexpected regex results: %+v", results)
	}
	if results[0].Path != "sample.txt" {
		t.Fatalf("display path = %q, want sample.txt", results[0].Path)
	}
}

func TestScopedGrepInvalidRegexReturnsExplicitError(t *testing.T) {
	ctx, router, root := grepTestContext(t)
	writeGrepFixture(t, root, "sample.txt", "alpha\nbeta\n")

	out, err := router.scopedGrep(ctx, `{"pattern":"(","regex":true}`)
	if err == nil {
		t.Fatalf("invalid regex must return error, got output %q", out)
	}
	if !strings.Contains(err.Error(), "grep_search: invalid args: invalid regex:") {
		t.Fatalf("invalid regex error = %q, want prefix grep_search: invalid args: invalid regex:", err.Error())
	}
}

func TestScopedGrepGlobAndMaxResultsCompatibility(t *testing.T) {
	ctx, router, root := grepTestContext(t)
	writeGrepFixture(t, root, "a.go", "needle one\nneedle two\n")
	writeGrepFixture(t, root, "b.txt", "needle three\n")
	writeGrepFixture(t, root, ".hidden", "needle hidden\n")

	// glob 只保留 *.go，隐藏目录/文件保持跳过。
	goOnly, err := router.scopedGrep(ctx, `{"pattern":"needle","glob":"*.go"}`)
	if err != nil {
		t.Fatalf("glob grep error: %v", err)
	}
	var results []scopedGrepResult
	if err := json.Unmarshal([]byte(goOnly), &results); err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 {
		t.Fatalf("glob *.go got %d results, want 2: %s", len(results), goOnly)
	}
	for _, r := range results {
		if r.Path != "a.go" {
			t.Fatalf("glob *.go returned unexpected path %q", r.Path)
		}
	}

	// max_results 截断。
	limited, err := router.scopedGrep(ctx, `{"pattern":"needle","max_results":1}`)
	if err != nil {
		t.Fatalf("limited grep error: %v", err)
	}
	results = nil
	if err := json.Unmarshal([]byte(limited), &results); err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 {
		t.Fatalf("max_results=1 got %d results, want 1: %s", len(results), limited)
	}

	// regex + glob + max_results 组合。
	combined, err := router.scopedGrep(ctx, `{"pattern":"needle (one|three)","regex":true,"glob":"*.txt"}`)
	if err != nil {
		t.Fatalf("combined grep error: %v", err)
	}
	results = nil
	if err := json.Unmarshal([]byte(combined), &results); err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].Path != "b.txt" || results[0].LineNum != 1 {
		t.Fatalf("combined regex+glob results = %+v (%s)", results, combined)
	}
}
