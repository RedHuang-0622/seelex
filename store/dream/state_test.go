package dream

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDreamStateAbsentReadAndAtomicRoundTrip(t *testing.T) {
	baseDir := t.TempDir()

	// 1. 缺席读：文件不存在时返回零值 State 且不报错、不建目录。
	got, err := LoadState(baseDir, ScopeProject)
	if err != nil {
		t.Fatalf("LoadState on absent file returned error: %v", err)
	}
	if got.Scope != "" || !got.LastSuccessAt.IsZero() || got.LastWindowHash != "" || len(got.ProcessedSessions) != 0 {
		t.Fatalf("LoadState on absent file returned non-zero state: %+v", got)
	}
	if _, statErr := os.Stat(Dir(baseDir, ScopeProject)); !os.IsNotExist(statErr) {
		t.Fatalf("LoadState on absent file must not create directory, stat err=%v", statErr)
	}

	// 2. 损坏文件：读不出来必须是错误，不能吞成零值。
	projectDir := Dir(baseDir, ScopeProject)
	if err := os.MkdirAll(projectDir, 0o755); err != nil {
		t.Fatalf("MkdirAll failed: %v", err)
	}
	if err := os.WriteFile(StatePath(baseDir, ScopeProject), []byte("{corrupted"), 0o600); err != nil {
		t.Fatalf("WriteFile corrupted failed: %v", err)
	}
	if _, err := LoadState(baseDir, ScopeProject); err == nil {
		t.Fatal("LoadState on corrupted JSON must return error")
	}

	// 3. 原子写入并回读。
	now := time.Date(2026, 11, 24, 15, 30, 0, 0, time.UTC)
	want := State{
		Scope:          ScopeProject,
		LastSuccessAt:  now,
		LastWindowHash: "win-hash-123",
		WatermarkTS:    now.Add(-time.Minute),
		ProcessedSessions: map[string]SessionMark{
			"sess-1": {
				SessionID:   "sess-1",
				HeadSeq:     42,
				ContentHash: "sha256-abc",
				ProcessedAt: now,
				DreamID:     "dream-001",
			},
		},
	}
	if err := SaveStateAtomic(baseDir, ScopeProject, want); err != nil {
		t.Fatalf("SaveStateAtomic failed: %v", err)
	}

	reloaded, err := LoadState(baseDir, ScopeProject)
	if err != nil {
		t.Fatalf("LoadState after save failed: %v", err)
	}
	if reloaded.Scope != want.Scope || reloaded.LastWindowHash != want.LastWindowHash || !reloaded.LastSuccessAt.Equal(want.LastSuccessAt) {
		t.Fatalf("reloaded state mismatch: got=%+v want=%+v", reloaded, want)
	}
	if mark, ok := reloaded.ProcessedSessions["sess-1"]; !ok || mark.HeadSeq != 42 || mark.DreamID != "dream-001" {
		t.Fatalf("reloaded ProcessedSessions mismatch: %+v", reloaded.ProcessedSessions)
	}
}

func TestDreamScopesDoNotCollide(t *testing.T) {
	sharedBase := t.TempDir()
	dotBase := DotBaseDir(sharedBase, "dot-alpha")

	projectDir := Dir(sharedBase, ScopeProject)
	globalDir := Dir(sharedBase, ScopeGlobal)
	dotDir := Dir(dotBase, ScopeDot)

	wantProject := filepath.Join(sharedBase, "dream", "project")
	wantGlobal := filepath.Join(sharedBase, "dream", "global")
	wantDot := filepath.Join(sharedBase, "dots", "dot-alpha", "dream")

	if projectDir != wantProject {
		t.Fatalf("project dir = %q, want %q", projectDir, wantProject)
	}
	if globalDir != wantGlobal {
		t.Fatalf("global dir = %q, want %q", globalDir, wantGlobal)
	}
	if dotDir != wantDot {
		t.Fatalf("dot dir = %q, want %q", dotDir, wantDot)
	}
	if projectDir == globalDir || projectDir == dotDir || globalDir == dotDir {
		t.Fatalf("scope directories collide: project=%q global=%q dot=%q", projectDir, globalDir, dotDir)
	}

	// 同一 sharedBase 下分别写入三个作用域，互不覆盖。
	if err := SaveStateAtomic(sharedBase, ScopeProject, State{LastWindowHash: "hash-project"}); err != nil {
		t.Fatalf("save project failed: %v", err)
	}
	if err := SaveStateAtomic(sharedBase, ScopeGlobal, State{LastWindowHash: "hash-global"}); err != nil {
		t.Fatalf("save global failed: %v", err)
	}
	if err := SaveStateAtomic(dotBase, ScopeDot, State{LastWindowHash: "hash-dot"}); err != nil {
		t.Fatalf("save dot failed: %v", err)
	}

	p, err := LoadState(sharedBase, ScopeProject)
	if err != nil || p.LastWindowHash != "hash-project" {
		t.Fatalf("project state = %+v, err=%v", p, err)
	}
	g, err := LoadState(sharedBase, ScopeGlobal)
	if err != nil || g.LastWindowHash != "hash-global" {
		t.Fatalf("global state = %+v, err=%v", g, err)
	}
	d, err := LoadState(dotBase, ScopeDot)
	if err != nil || d.LastWindowHash != "hash-dot" {
		t.Fatalf("dot state = %+v, err=%v", d, err)
	}
}

func TestDreamReportAtomicRoundTrip(t *testing.T) {
	baseDir := t.TempDir()
	report := RunReport{
		DreamID:    "dream-20261124-001",
		Scope:      ScopeProject,
		Trigger:    "manual",
		WindowHash: "win-xyz",
		Sessions:   []string{"s1", "s2"},
		Added:      []string{"gotcha-win-lock"},
		Inbox:      []string{"pref-concise"},
		Skipped: []SkipItem{
			{ID: "secret-1", Title: "api key", Reason: "secret_detected"},
		},
		UsedCalls:  2,
		UsedTokens: 4500,
		DurationMS: 320,
	}

	jsonPath, mdPath, err := SaveRunReportAtomic(baseDir, ScopeProject, report)
	if err != nil {
		t.Fatalf("SaveRunReportAtomic failed: %v", err)
	}
	if _, err := os.Stat(jsonPath); err != nil {
		t.Fatalf("run.json not found: %v", err)
	}
	if _, err := os.Stat(mdPath); err != nil {
		t.Fatalf("report.md not found: %v", err)
	}

	loaded, err := LoadRunReport(baseDir, ScopeProject, report.DreamID)
	if err != nil {
		t.Fatalf("LoadRunReport failed: %v", err)
	}
	if loaded.DreamID != report.DreamID || loaded.UsedCalls != 2 || len(loaded.Added) != 1 || len(loaded.Skipped) != 1 {
		t.Fatalf("loaded report mismatch: %+v", loaded)
	}
}
