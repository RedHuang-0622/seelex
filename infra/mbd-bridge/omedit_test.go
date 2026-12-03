package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 空文件：追加完整节。
func TestEnsureMCPSectionCreatesSection(t *testing.T) {
	got, changed := ensureMCPSection("", 3000)
	if !changed {
		t.Fatal("empty ini must report changed")
	}
	for _, want := range []string{"[modelContextProtocol]", "enabled=true", "enableAdminTools=true",
		"hostAddress=localhost", "port=3000"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in:\n%s", want, got)
		}
	}
}

// 幂等：同一份内容再跑一次必须完全不变、且 changed=false。
func TestEnsureMCPSectionIdempotent(t *testing.T) {
	first, _ := ensureMCPSection("[General]\nfoo=1\n", 3000)
	second, changed := ensureMCPSection(first, 3000)
	if changed {
		t.Fatal("second pass must not report change")
	}
	if first != second {
		t.Fatalf("content drifted:\n%q\n%q", first, second)
	}
}

// 已有节：只补缺失/改错值，不动其他键与其它节。
func TestEnsureMCPSectionPatchesInPlace(t *testing.T) {
	input := "[General]\ntheme=dark\n\n[modelContextProtocol]\nenabled=true\nport=9999\n\n[Later]\nkeep=me\n"
	got, changed := ensureMCPSection(input, 3000)
	if !changed {
		t.Fatal("wrong port must be corrected")
	}
	if !strings.Contains(got, "port=3000") || strings.Contains(got, "port=9999") {
		t.Fatalf("port not updated:\n%s", got)
	}
	if !strings.Contains(got, "theme=dark") || !strings.Contains(got, "[Later]") || !strings.Contains(got, "keep=me") {
		t.Fatalf("unrelated content lost:\n%s", got)
	}
	if strings.Count(got, "[modelContextProtocol]") != 1 {
		t.Fatalf("section duplicated:\n%s", got)
	}
}

func TestEnsureMCPSectionFileTargetsExistingIni(t *testing.T) {
	dir := t.TempDir()
	ini := filepath.Join(dir, "openmodelica", "omedit.ini")
	if err := os.MkdirAll(filepath.Dir(ini), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ini, []byte("[General]\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 缺失的第一候选 + 存在的第二候选 → 必须写第二候选，不新建第一个。
	missing := filepath.Join(dir, "absent", "omedit.ini")
	path, changed, err := ensureMCPSectionFileIn([]string{missing, ini}, 3210)
	if err != nil {
		t.Fatalf("ensure: %v", err)
	}
	if !strings.EqualFold(path, ini) {
		t.Fatalf("wrote %q, want %q", path, ini)
	}
	if !changed {
		t.Fatal("expected change")
	}
	raw, _ := os.ReadFile(ini)
	if !strings.Contains(string(raw), "port=3210") {
		t.Fatalf("port not applied:\n%s", raw)
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatal("must not create an ini at the absent candidate when another exists")
	}

	// 再跑一次必须不变。
	if _, changed, err := ensureMCPSectionFileIn([]string{missing, ini}, 3210); err != nil || changed {
		t.Fatalf("second ensure: changed=%v err=%v", changed, err)
	}
}
