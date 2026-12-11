package dto

import (
	"encoding/json"
	"reflect"
	"testing"
)

// session_topology_test.go —— 会话指针图跨层值的 wire 形状判据
// （docs/2026-12-12-child-session-management/plan.md §4.4 B2-2）。

// TestSessionLaunchAndMilestoneAreOmittable 钉住 guide 新键的可选性：
// 空的启动信息与里程碑不产生任何字节，旧版本读到会忽略；读回逐字相等。
func TestSessionLaunchAndMilestoneAreOmittable(t *testing.T) {
	empty, err := json.Marshal(SessionLaunch{})
	if err != nil {
		t.Fatalf("Marshal(SessionLaunch{}): %v", err)
	}
	if string(empty) != "{}" {
		t.Fatalf("空的 SessionLaunch 应序列化为 {}，实测 %s", empty)
	}
	raw, err := json.Marshal(SessionLaunch{
		Kind: "subagent", Profile: "p1", ToolsPolicy: "sandbox",
		Workspace: "ws-1", Persistence: SubagentPersistenceBound,
	})
	if err != nil {
		t.Fatalf("Marshal(SessionLaunch): %v", err)
	}
	var back SessionLaunch
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if back.Kind != "subagent" || back.Profile != "p1" || back.ToolsPolicy != "sandbox" ||
		back.Workspace != "ws-1" || back.Persistence != SubagentPersistenceBound {
		t.Fatalf("启动信息读回不一致：%+v", back)
	}

	milestone, err := json.Marshal(SessionMilestone{ID: "m-1", Title: "登录", DependsOn: []string{"m-0"}})
	if err != nil {
		t.Fatalf("Marshal(SessionMilestone): %v", err)
	}
	var milestoneBack SessionMilestone
	if err := json.Unmarshal(milestone, &milestoneBack); err != nil {
		t.Fatalf("Unmarshal(SessionMilestone): %v", err)
	}
	if !reflect.DeepEqual(milestoneBack, SessionMilestone{ID: "m-1", Title: "登录", DependsOn: []string{"m-0"}}) {
		t.Fatalf("里程碑读回不一致：%+v", milestoneBack)
	}
	if bare, _ := json.Marshal(SessionMilestone{ID: "m-1"}); string(bare) != `{"id":"m-1"}` {
		t.Fatalf("只有 ID 的里程碑应只带 id，实测 %s", bare)
	}
}

// TestNormalizeSessionParents 钉住溯源读数的唯一规整：去空白、去空、去重、升序。
func TestNormalizeSessionParents(t *testing.T) {
	cases := []struct {
		raw  []string
		want []string
	}{
		{nil, []string{}},
		{[]string{" ", ""}, []string{}},
		{[]string{" b ", "a", "b", " a "}, []string{"a", "b"}},
	}
	for _, testCase := range cases {
		if got := NormalizeSessionParents(testCase.raw); !reflect.DeepEqual(got, testCase.want) {
			t.Errorf("NormalizeSessionParents(%q) = %q，want %q", testCase.raw, got, testCase.want)
		}
	}
}
