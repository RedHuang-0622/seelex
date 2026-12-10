package sessiondapp

// subagent_worktree_config_test.go —— config/seele.yaml 的 subagents.worktree 段解析。
//
// 钉住三件事：缺失 = 关闭（与"从未建过 worktree"的现状一致）、显式值被读入、
// 解析失败显式报错（不静默当关闭，否则用户会以为开了隔离）。

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadSubagentWorktree(t *testing.T) {
	dir := t.TempDir()

	missing := filepath.Join(dir, "absent.yaml")
	setting, err := LoadSubagentWorktree(missing)
	if err != nil {
		t.Fatalf("missing file: unexpected error %v", err)
	}
	if setting.Enabled || setting.RetainDays != 0 {
		t.Fatalf("missing file: want zero setting, got %+v", setting)
	}

	// 注意：本文件是测试临时目录下的合成配置，不是用户 config/seele.yaml。
	path := filepath.Join(dir, "seele.yaml")
	if err := os.WriteFile(path, []byte("subagents:\n  worktree:\n    enabled: true\n    retain_days: 3\n"), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	setting, err = LoadSubagentWorktree(path)
	if err != nil {
		t.Fatalf("parse config: %v", err)
	}
	if !setting.Enabled || setting.RetainDays != 3 {
		t.Fatalf("want enabled=true retain_days=3, got %+v", setting)
	}

	bad := filepath.Join(dir, "bad.yaml")
	if err := os.WriteFile(bad, []byte("subagents: [unterminated\n"), 0o600); err != nil {
		t.Fatalf("write bad config: %v", err)
	}
	if _, err := LoadSubagentWorktree(bad); err == nil {
		t.Fatal("malformed config must return an explicit error")
	}
}
