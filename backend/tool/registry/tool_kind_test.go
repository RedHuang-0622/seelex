package registry

// tool_kind_test.go — 钉住「工具能力类别（kind）的判据只有 KindOf 一处」。
//
// 词表契约（见 contract/dto 与 contract/protocol 的 Kind 字段注释）：
// "read" | "write" | "bash" | "computer" | "async" | "web" | "plugin" | ""（空 = 未知）。
// 本组用例钉住：
//  1. 七个类别各至少一条正例（判据表漏登记 = 这里红）；
//  2. computer 是**前缀族**（computer_* 全部落 computer，不逐个登记）；
//  3. MCP 动态工具（`server__tool` 形态）落 plugin；
//  4. 精确表优先于前缀规则（task_add 是写类，不吃 task_ → async 的前缀兜底）；
//  5. 未知名返回空串（"没有值"不是"猜一个类"）。

import "testing"

func TestKindOfSevenFamilies(t *testing.T) {
	cases := []struct {
		tool string
		want string
	}{
		// read：只读文件/搜索/系统信息/派生投影。
		{"read_file", KindRead},
		{"grep_search", KindRead},
		{"glob", KindRead},
		{"read_batch", KindRead},
		{"get_time", KindRead},
		{"memory_read", KindRead},
		{"todo_status", KindRead},
		// write：写文件/记忆账本/待办写面。
		{"write_file", KindWrite},
		{"edit_file", KindWrite},
		{"memory_write", KindWrite},
		{"todo_init", KindWrite},
		{"taskadd", KindWrite},
		// bash：命令执行族（含后台 shell）。
		{"bash", KindBash},
		{"bash_bg", KindBash},
		{"bg_manage", KindBash},
		// computer：外设操作（前缀族）。
		{"computer_screenshot", KindComputer},
		{"computer_click", KindComputer},
		{"computer_scroll_targets", KindComputer},
		// async：任务/派生/作业等编排控制流。
		{"fork_subagents", KindAsync},
		{"jobs_manage", KindAsync},
		{"task_complete", KindAsync},
		{"team_dispatch", KindAsync},
		// web：互联网检索。
		{"web_search", KindWeb},
		// plugin：MCP/插件/技能网关域。
		{"plugins_list", KindPlugin},
		{"mcp_load", KindPlugin},
		{"skill_activate", KindPlugin},
		// MCP 动态工具：`server__tool` 形态（见 Seele mcp provider 的 entryName）。
		{"some_server__its_tool", KindPlugin},
		// 精确表优先于前缀兜底：task_add 是项目写，不吃 task_ → async。
		{"task_add", KindWrite},
	}
	for _, c := range cases {
		if got := KindOf(c.tool); got != c.want {
			t.Errorf("KindOf(%q) = %q, want %q", c.tool, got, c.want)
		}
	}
}

func TestKindOfComputerPrefixFamily(t *testing.T) {
	// computer 是前缀族：未逐个登记的新 computer_* 工具也要落 computer。
	for _, name := range []string{
		"computer_screenshot", "computer_windows", "computer_scroll_targets",
		"computer_wait", "computer_click", "computer_move", "computer_drag",
		"computer_scroll", "computer_type", "computer_keys", "computer_focus",
		"computer_future_tool",
	} {
		if got := KindOf(name); got != KindComputer {
			t.Errorf("KindOf(%q) = %q, want %q", name, got, KindComputer)
		}
	}
}

func TestKindOfUnknownToolIsEmpty(t *testing.T) {
	for _, name := range []string{"", "definitely_not_a_tool", "READ_FILE", "bash2"} {
		if got := KindOf(name); got != "" {
			t.Errorf("KindOf(%q) = %q, want 空串（未知名不猜类别）", name, got)
		}
	}
}

func TestKindOfKindWordsAreTheContractVocabulary(t *testing.T) {
	// 词表钉死：kind 常量就是对外 wire 词，不许别名漂移。
	want := map[string]string{
		KindRead:     "read",
		KindWrite:    "write",
		KindBash:     "bash",
		KindComputer: "computer",
		KindAsync:    "async",
		KindWeb:      "web",
		KindPlugin:   "plugin",
	}
	for got, expected := range want {
		if got != expected {
			t.Errorf("kind 词表漂移：%q 应为 %q", got, expected)
		}
	}
}
