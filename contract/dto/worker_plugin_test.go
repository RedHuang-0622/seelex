package dto

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestEffectiveWorkerPluginEmptyIsDefault 钉住 Worker 生效插件解析的唯一公式：
// 去空白后为空一律落到 default；显式值只做 trim，不做别名/大小写/模糊回退。
func TestEffectiveWorkerPluginEmptyIsDefault(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{"", "default"},
		{"   ", "default"},
		{"\t\n", "default"},
		{"software-engineering", "software-engineering"},
		{"  software-engineering  ", "software-engineering"},
		{"Default", "Default"},
	}
	for _, tc := range cases {
		if got := EffectiveWorkerPlugin(tc.raw); got != tc.want {
			t.Fatalf("EffectiveWorkerPlugin(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}

// TestWorkerAssignmentViewPluginJSON 钉住视图增量字段：Plugin 落 JSON 键 `plugin`，
// 空值省略（旧前端忽略新增字段）。
func TestWorkerAssignmentViewPluginJSON(t *testing.T) {
	raw, err := json.Marshal(WorkerAssignmentView{
		WorkerSessionID: "w-1", RoleID: "backend-coding",
		TargetWorkspaceID: "ws-a", Status: "running", Plugin: "software-engineering",
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(raw), `"plugin":"software-engineering"`) {
		t.Fatalf("WorkerAssignmentView 缺 plugin 投影：%s", raw)
	}
	empty, err := json.Marshal(WorkerAssignmentView{WorkerSessionID: "w-2", Status: "running"})
	if err != nil {
		t.Fatalf("marshal empty: %v", err)
	}
	if strings.Contains(string(empty), `"plugin"`) {
		t.Fatalf("空 plugin 应省略，不得写空键：%s", empty)
	}
}
