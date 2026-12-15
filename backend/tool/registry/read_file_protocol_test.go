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

	for _, needle := range []string{"offset", "limit", "line numbers", "read_tool_result"} {
		if !strings.Contains(gotDesc, needle) {
			t.Fatalf("read_file description %q missing %q", gotDesc, needle)
		}
	}
	props, ok := gotSchema["properties"].(map[string]interface{})
	if !ok {
		t.Fatalf("read_file schema missing properties: %#v", gotSchema)
	}
	if len(props) != 3 {
		t.Fatalf("read_file schema should expose exactly path/offset/limit, got %v", props)
	}
	for _, field := range []string{"path", "offset", "limit"} {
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
	want := "1\tline1\n2\tline2"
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
		{name: "full file omitted", args: `{"path":"matrix.txt"}`, want: "1\talpha\n2\t" + longLine + "\n3\tgamma\n4\tdelta"},
		{name: "offset to eof", args: `{"path":"matrix.txt","offset":3}`, want: "3\tgamma\n4\tdelta"},
		{name: "offset and limit", args: `{"path":"matrix.txt","offset":2,"limit":2}`, want: "2\t" + longLine + "\n3\tgamma\n[read_file: truncated; next offset=4]"},
		{name: "trailing nl full", args: `{"path":"trailing.txt"}`, want: "1\tone\n2\ttwo\n3\tthree"},
		{name: "trailing nl offset", args: `{"path":"trailing.txt","offset":2}`, want: "2\ttwo\n3\tthree"},
		{name: "truncation notice", args: `{"path":"trailing.txt","limit":2}`, want: "1\tone\n2\ttwo\n[read_file: truncated; next offset=3]"},
		{name: "empty file", args: `{"path":"empty.txt"}`, want: ""},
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
