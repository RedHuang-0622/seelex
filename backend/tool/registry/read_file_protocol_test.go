package registry

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/internal/model"
)

func TestReadFileDescriptionAndSchemaDeclareOffsetLimit(t *testing.T) {
	var gotDesc string
	var gotSchema map[string]interface{}
	router := NewRouter(Deps{
		RegisterTool: func(name, description string, schema map[string]interface{}, _ func(context.Context, string) (string, error)) {
			if name == ReadFileToolName {
				gotDesc = description
				gotSchema = schema
			}
		},
	})
	router.Register()

	for _, needle := range []string{"offset", "limit", "reads", "line numbers", "source-labeled", "read_tool_result"} {
		if !strings.Contains(gotDesc, needle) {
			t.Fatalf("read_file description %q missing %q", gotDesc, needle)
		}
	}
	props, ok := gotSchema["properties"].(map[string]interface{})
	if !ok {
		t.Fatalf("read_file schema missing properties: %#v", gotSchema)
	}
	if len(props) != 4 {
		t.Fatalf("read_file schema should expose exactly path/offset/limit/reads, got %v", props)
	}
	for _, field := range []string{"path", "offset", "limit", "reads"} {
		prop, ok := props[field].(map[string]interface{})
		if !ok {
			t.Fatalf("read_file schema missing property %q", field)
		}
		desc, _ := prop["description"].(string)
		if strings.TrimSpace(desc) == "" {
			t.Fatalf("read_file schema property %q must have non-empty description", field)
		}
	}
}

func TestScopedReadFileSizeLimitGate(t *testing.T) {
	root := t.TempDir()
	largeContent := strings.Repeat("abcdefghij\n", 40) // 440 bytes
	if err := os.WriteFile(filepath.Join(root, "big.txt"), []byte(largeContent), 0o644); err != nil {
		t.Fatal(err)
	}
	smallContent := "line1\nline2\n"
	if err := os.WriteFile(filepath.Join(root, "small.txt"), []byte(smallContent), 0o644); err != nil {
		t.Fatal(err)
	}

	router := NewRouter(Deps{ReadFileMaxBytes: 128})
	ctx := dto.WithSceneScope(context.Background(), dto.SceneScope{
		SceneID: "rf-size", Role: model.RoleSubAgent, BranchID: "rf-size", WorkspaceID: root,
	})

	if _, err := router.scopedReadFile(ctx, `{"path":"big.txt"}`); err == nil {
		t.Fatal("expected size limit error for file exceeding ReadFileMaxBytes")
	} else if !strings.Contains(err.Error(), "read_tool_result") {
		t.Fatalf("size limit error %q must guide caller to read_tool_result", err.Error())
	}

	got, err := router.scopedReadFile(ctx, `{"path":"small.txt"}`)
	if err != nil {
		t.Fatalf("small file within limit failed: %v", err)
	}
	want := "=== small.txt:1-2 ===\n1\tline1\n2\tline2"
	if got != want {
		t.Fatalf("small file = %q, want %q", got, want)
	}
}

func TestScopedReadFileNumberedWindowAndLongLine(t *testing.T) {
	root := t.TempDir()
	longLine := strings.Repeat("x", 128*1024)
	content := "alpha\n" + longLine + "\ngamma\ndelta"
	if err := os.WriteFile(filepath.Join(root, "matrix.txt"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	trailingNL := "one\ntwo\nthree\n"
	if err := os.WriteFile(filepath.Join(root, "trailing.txt"), []byte(trailingNL), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "empty.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}

	router := NewRouter(Deps{ReadFileMaxBytes: 1 << 20})
	ctx := dto.WithSceneScope(context.Background(), dto.SceneScope{
		SceneID: "rf-matrix", Role: model.RoleSubAgent, BranchID: "rf-matrix", WorkspaceID: root,
	})

	cases := []struct {
		name string
		args string
		want string
	}{
		{name: "full file omitted", args: `{"path":"matrix.txt"}`, want: "=== matrix.txt:1-4 ===\n1\talpha\n2\t" + longLine + "\n3\tgamma\n4\tdelta"},
		{name: "offset to eof", args: `{"path":"matrix.txt","offset":3}`, want: "=== matrix.txt:3-4 ===\n3\tgamma\n4\tdelta"},
		{name: "offset and limit", args: `{"path":"matrix.txt","offset":2,"limit":2}`, want: "=== matrix.txt:2-3 ===\n2\t" + longLine + "\n3\tgamma\n[read_file: truncated; next offset=4]"},
		{name: "trailing nl full", args: `{"path":"trailing.txt"}`, want: "=== trailing.txt:1-3 ===\n1\tone\n2\ttwo\n3\tthree"},
		{name: "trailing nl offset", args: `{"path":"trailing.txt","offset":2}`, want: "=== trailing.txt:2-3 ===\n2\ttwo\n3\tthree"},
		{name: "truncation notice", args: `{"path":"trailing.txt","limit":2}`, want: "=== trailing.txt:1-2 ===\n1\tone\n2\ttwo\n[read_file: truncated; next offset=3]"},
		{name: "empty file", args: `{"path":"empty.txt"}`, want: "=== empty.txt:0-0 ==="},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := router.scopedReadFile(ctx, tc.args)
			if err != nil {
				t.Fatalf("scopedReadFile(%s) error: %v", tc.args, err)
			}
			if got != tc.want {
				t.Fatalf("scopedReadFile(%s) len=%d, want len=%d", tc.args, len(got), len(tc.want))
			}
		})
	}

	if _, err := router.scopedReadFile(ctx, `{"path":"matrix.txt","offset":99}`); err == nil {
		t.Fatal("expected error when offset exceeds file length")
	} else if !strings.Contains(err.Error(), "offset 99 exceeds file length 4") {
		t.Fatalf("offset overflow error = %q", err.Error())
	}
}

func TestScopedReadFileBatchPreservesOrderAndSource(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("a1\na2\na3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "b.txt"), []byte("b1\nb2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	router := NewRouter(Deps{ReadFileMaxBytes: 1 << 20})
	ctx := dto.WithSceneScope(context.Background(), dto.SceneScope{
		SceneID: "rf-batch", Role: model.RoleSubAgent, BranchID: "rf-batch", WorkspaceID: root,
	})

	got, err := router.scopedReadFile(ctx, `{"reads":[{"path":"a.txt","offset":1,"limit":2},{"path":"b.txt","offset":2}]}`)
	if err != nil {
		t.Fatalf("batch read error: %v", err)
	}
	want := "=== a.txt:1-2 ===\n1\ta1\n2\ta2\n[read_file: truncated; next offset=3]\n=== b.txt:2-2 ===\n2\tb2"
	if got != want {
		t.Fatalf("batch output = %q, want %q", got, want)
	}
	if _, err := router.scopedReadFile(ctx, `{"path":"a.txt","reads":[{"path":"b.txt"}]}`); err == nil {
		t.Fatal("path+reads must fail")
	}
	if _, err := router.scopedReadFile(ctx, `{"reads":[]}`); err == nil {
		t.Fatal("empty reads must fail")
	}
	if _, err := router.scopedReadFile(ctx, `{"reads":[{"path":"a.txt"},{"path":"missing.txt"}]}`); err == nil {
		t.Fatal("missing batch item must return error")
	}
}
