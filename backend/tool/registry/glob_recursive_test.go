package registry

import (
	"encoding/json"
	"path/filepath"
	"sort"
	"testing"
)

func TestScopedGlobRecursiveDoubleStar(t *testing.T) {
	ctx, router, root := grepTestContext(t)
	for _, name := range []string{"pkg/a.go", "pkg/sub/b.go", "pkg/sub/c.txt", "other/d.go"} {
		writeGrepFixture(t, root, name, "package x\n")
	}

	out, err := router.scopedGlob(ctx, `{"pattern":"pkg/**/*.go"}`)
	if err != nil {
		t.Fatalf("glob error: %v", err)
	}
	var got []string
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("unmarshal glob results: %v (%s)", err, out)
	}
	for i := range got {
		got[i] = filepath.ToSlash(got[i])
	}
	sort.Strings(got)
	want := []string{"pkg/a.go", "pkg/sub/b.go"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("glob pkg/**/*.go = %v, want %v", got, want)
	}

	allGo, err := router.scopedGlob(ctx, `{"pattern":"**/*.go"}`)
	if err != nil {
		t.Fatalf("glob ** error: %v", err)
	}
	var all []string
	if err := json.Unmarshal([]byte(allGo), &all); err != nil {
		t.Fatalf("unmarshal glob results: %v", err)
	}
	if len(all) != 3 {
		t.Fatalf("glob **/*.go returned %d files, want 3: %v", len(all), all)
	}
}
