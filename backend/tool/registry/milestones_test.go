package registry

import (
	"context"
	"strings"
	"testing"
	"time"
)

// milestones_test.go —— `goal_milestone` 搬家后的工具面判据（B6 遗留）。
//
// 判据：
//   - 只在角色开关打开且里程碑端口装配时注册；端口为 nil 或角色关闭都不注册
//     （不摆出一族永远报错的工具）；
//   - 不需要先有计划：只有 title 就能登记，id 单独也能更新，两者都缺显式报错；
//   - 入参 shape 收窄为 title / id / depends_on / status，全部经端口 Upsert 落盘。

func milestoneTestRouter(t *testing.T, milestones Milestones, enabled bool) (*Router, map[string]func(context.Context, string) (string, error)) {
	t.Helper()
	registered := map[string]func(context.Context, string) (string, error){}
	router := NewRouter(Deps{
		ToolCallTimeout:           time.Minute,
		DisableDockerAutoStart:    true,
		SessionKey:                asyncSessionFromCtx,
		AsyncExecEnabled:          true,
		RegisterChildSessionTools: enabled,
		AsyncBatchID:              func(string) string { return "req-test" },
		Milestones:                milestones,
		RegisterTool: func(name, _ string, _ map[string]interface{}, handler func(context.Context, string) (string, error)) {
			registered[name] = handler
		},
	})
	t.Cleanup(router.CloseAsync)
	return router, registered
}

func TestGoalMilestoneRegisteredOnlyWithMilestonePort(t *testing.T) {
	router, tools := milestoneTestRouter(t, &fakeMilestones{}, true)
	router.Register()
	if tools["goal_milestone"] == nil {
		t.Fatal("角色打开且里程碑端口装配时，goal_milestone 必须注册")
	}

	routerNoPort, toolsNoPort := milestoneTestRouter(t, nil, true)
	routerNoPort.Register()
	if _, ok := toolsNoPort["goal_milestone"]; ok {
		t.Fatal("里程碑端口为 nil 时不得注册 goal_milestone")
	}

	routerNoRole, toolsNoRole := milestoneTestRouter(t, &fakeMilestones{}, false)
	routerNoRole.Register()
	if _, ok := toolsNoRole["goal_milestone"]; ok {
		t.Fatal("角色开关关闭时不得注册 goal_milestone")
	}
}

func TestGoalMilestoneUpsertsWithoutPlan(t *testing.T) {
	milestones := &fakeMilestones{upsertResult: Milestone{
		ID: "M1", Title: "接口收敛", DependsOn: []string{"M0"}, Status: "pending",
	}}
	router, tools := milestoneTestRouter(t, milestones, true)
	router.Register()
	handler := tools["goal_milestone"]
	if handler == nil {
		t.Fatal("goal_milestone 未注册")
	}
	ctx := childTestContext(t)

	out, err := handler(ctx, `{"title":"接口收敛","depends_on":["M0"],"status":"pending"}`)
	if err != nil {
		t.Fatalf("只有 title 的登记必须成功（不要求先有计划）: %v", err)
	}
	if !strings.Contains(out, "M1") || !strings.Contains(out, "接口收敛") {
		t.Fatalf("回执必须带上落盘后的里程碑：%q", out)
	}
	if len(milestones.upserts) != 1 {
		t.Fatalf("Upsert 调用次数 = %d，want 1", len(milestones.upserts))
	}
	passed := milestones.upserts[0]
	if passed.Title != "接口收敛" || !strings.EqualFold(passed.Status, "pending") ||
		len(passed.DependsOn) != 1 || passed.DependsOn[0] != "M0" {
		t.Fatalf("Upsert 透传错误：%+v", passed)
	}

	if _, err := handler(ctx, `{"id":"M1","status":"done"}`); err != nil {
		t.Fatalf("只有 id 的更新必须成功: %v", err)
	}

	if _, err := handler(ctx, `{}`); err == nil {
		t.Fatal("title 与 id 都缺时必须显式报错")
	} else if !strings.Contains(err.Error(), "title") && !strings.Contains(err.Error(), "id") {
		t.Fatalf("报错应点名 title/id：%v", err)
	}
	if len(milestones.upserts) != 2 {
		t.Fatalf("错误入参不得落到端口，Upsert 次数 = %d", len(milestones.upserts))
	}
}
