package registry

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/internal/model"
)

func benchReadFixture(b *testing.B) (context.Context, *Router, []string, string) {
	b.Helper()
	root := b.TempDir()
	var names []string
	for i := 0; i < 8; i++ {
		name := fmt.Sprintf("f%d.go", i)
		var sb strings.Builder
		for j := 0; j < 400; j++ {
			fmt.Fprintf(&sb, "line %d of file %d: some source code content\n", j+1, i)
		}
		if err := os.WriteFile(filepath.Join(root, name), []byte(sb.String()), 0o644); err != nil {
			b.Fatal(err)
		}
		names = append(names, name)
	}
	router := NewRouter(Deps{ReadFileMaxBytes: 1 << 20})
	ctx := dto.WithSceneScope(context.Background(), dto.SceneScope{
		SceneID: "bench", Role: model.RoleSubAgent, BranchID: "bench", WorkspaceID: root,
	})
	return ctx, router, names, root
}

func BenchmarkReadFileBatchGoroutines(b *testing.B) {
	ctx, router, names, _ := benchReadFixture(b)
	reads := make([]map[string]interface{}, 0, len(names))
	for i, name := range names {
		reads = append(reads, map[string]interface{}{"path": name, "offset": i*10 + 1, "limit": 60})
	}
	argsBytes, _ := json.Marshal(map[string]interface{}{"reads": reads})
	args := string(argsBytes)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := router.scopedReadFile(ctx, args); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkReadFileBatchSequential(b *testing.B) {
	ctx, router, names, _ := benchReadFixture(b)
	argsList := make([]string, 0, len(names))
	for i, name := range names {
		argsList = append(argsList, fmt.Sprintf(`{"path":%q,"offset":%d,"limit":60}`, name, i*10+1))
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for _, args := range argsList {
			if _, err := router.scopedReadFile(ctx, args); err != nil {
				b.Fatal(err)
			}
		}
	}
}

func BenchmarkReadFileShellAggregated(b *testing.B) {
	_, _, names, root := benchReadFixture(b)
	parts := make([]string, 0, len(names))
	for i, name := range names {
		parts = append(parts, fmt.Sprintf("sed -n '%d,%dp' %s", i*10+1, i*10+60, name))
	}
	script := strings.Join(parts, "; ")
	bashPath, err := exec.LookPath("bash")
	if err != nil {
		b.Skip("bash not available")
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		cmd := exec.Command(bashPath, "-c", script)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			b.Fatalf("shell failed: %v %s", err, out)
		}
	}
}
