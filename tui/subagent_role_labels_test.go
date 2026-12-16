package tui

// subagent_role_labels_test.go —— 「role 一律写 id，名字由前端翻译」在终端侧的判据。
//
// 两件事：
//  1. 内建展示名表与出厂目录 `../agents/<id>/agent.md` 的 name **逐个对齐**（后端改真名
//     而终端没跟上必须在这里红——本机跑不了真 TUI，至少让表漂移可见）；
//  2. 认不出的 role 串原样显示：老记录 / 用户自建 profile 不许显示成空白。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func repoBuiltinProfiles(t *testing.T) map[string]string {
	t.Helper()
	root := filepath.Join("..", "agents")
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatalf("读不到出厂 agents 目录（%s）: %v", root, err)
	}
	out := map[string]string{}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		raw, readErr := os.ReadFile(filepath.Join(root, entry.Name(), "agent.md"))
		if readErr != nil {
			continue
		}
		id, name := "", ""
		for _, line := range strings.Split(string(raw), "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "id:") && id == "" {
				id = strings.TrimSpace(strings.TrimPrefix(line, "id:"))
			}
			if strings.HasPrefix(line, "name:") && name == "" {
				name = strings.TrimSpace(strings.TrimPrefix(line, "name:"))
			}
		}
		if id != "" {
			out[id] = name
		}
	}
	if len(out) < 20 {
		t.Fatalf("出厂目录读到的 profile 太少（%d 个）：路径或解析坏了", len(out))
	}
	return out
}

func TestSubagentRoleNamesMatchBuiltinCatalog(t *testing.T) {
	builtin := repoBuiltinProfiles(t)

	for id, want := range builtin {
		got, ok := subagentRoleNames[id]
		if !ok {
			t.Errorf("出厂 profile %q 没进终端展示名表", id)
			continue
		}
		if got != want {
			t.Errorf("展示名漂移：%s 终端=%q 后端=%q", id, got, want)
		}
	}
	for id := range subagentRoleNames {
		if _, ok := builtin[id]; !ok {
			t.Errorf("终端展示名表里有出厂目录已经没有的 id：%q", id)
		}
	}
}

func TestSubagentRoleLabelTranslatesIDAndKeepsUnknownRaw(t *testing.T) {
	cases := []struct {
		role string
		want string
	}{
		{"backend-coding", "Backend Coding"},
		{"  backend-coding  ", "Backend Coding"},
		{"general-purpose", "General Purpose Subagent"},
		// 认不出的串原样显示（老记录里的显示名 / 用户自建 profile）。
		{"Backend Coding", "Backend Coding"},
		{"impl", "impl"},
		{"自建角色", "自建角色"},
		// 只有空串才回落占位符。
		{"", "—"},
		{"   ", "—"},
	}
	for _, tc := range cases {
		if got := subagentRoleLabel(tc.role, "—"); got != tc.want {
			t.Errorf("subagentRoleLabel(%q) = %q，want %q", tc.role, got, tc.want)
		}
	}
}

// TestSubagentListLineShowsDisplayName 钉住"列表行不把 id 直接打给用户"：
// role=backend-coding 的行里必须出现 Backend Coding，且不再出现裸 id。
func TestSubagentListLineShowsDisplayName(t *testing.T) {
	at := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	line := subagentListLine(subsession("sub-1", "backend-coding", "subagent", 42, "wi-1", "running", 3, at), true)
	if !strings.Contains(line, "Backend Coding") {
		t.Fatalf("列表行没翻展示名：%q", line)
	}
	if strings.Contains(line, "backend-coding") {
		t.Fatalf("列表行把 Agent Profile id 直接打出来了：%q", line)
	}
	// 认不出的 role 原样显示，不退化成占位符。
	unknown := subagentListLine(subsession("sub-2", "自建角色", "subagent", 42, "wi-1", "running", 3, at), false)
	if !strings.Contains(unknown, "自建角色") {
		t.Fatalf("认不出的 role 必须原样显示：%q", unknown)
	}
}
