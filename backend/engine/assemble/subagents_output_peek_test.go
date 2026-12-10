package assemble

// subagents_output_peek_test.go — 钉住 subagents_output 的 consume 语义（设计文档 §7）。
//
// 判据只有一条，但它是不可逆的：**非消费读不能吃数据、不能销项**。
//   - consume=false（缺省）→ op=peek：游标不动、终态不销项，连读两次内容一致；
//   - consume=true → op=fetch：提交这次增量（推进游标；终态作业取回后随即销项，行从
//     投影里消失、句柄此后只剩"已销项"一个答复）。
//
// 为什么值得单独钉：销项不可逆。若 peek 误走 fetch，"再看一眼"就会把结果吃掉并把行
// 抹掉——上下文还没读到，行已经没了。反过来若 fetch 误走 peek，模型会反复读到同一段
// 增量而以为没有新进展。两个方向的错都只有行为测试能抓住。

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	toolreg "github.com/RedHuang-0622/seelex/backend/tool/registry"
	"github.com/RedHuang-0622/seelex/contract/dto"
	seetelemetry "github.com/RedHuang-0622/seelex/internal/telemetry"
)

func TestSubagentsOutputPeekIsNonConsumingAndConsumeCommits(t *testing.T) {
	r := newTestRuntime(t)
	defer r.Shutdown()
	r.limits.AsyncExec.Enabled = true
	if err := r.SetTeamworkBackend(teamworkTestBackend(&memPlanStore{}, "s-peek")); err != nil {
		t.Fatalf("SetTeamworkBackend: %v", err)
	}
	r.RegisterBuiltins()

	ctx := seetelemetry.WithSessionID(context.Background(), "s-peek")
	handle, err := r.scopedTools.AddSubagentJob(toolreg.JobSpec{
		SessionID: "s-peek",
		Title:     "peek probe",
		Command:   "audit",
	}, func() {})
	if err != nil {
		t.Fatalf("AddSubagentJob: %v", err)
	}
	if err := r.scopedTools.NoteJob(handle, "peek findings\n"); err != nil {
		t.Fatalf("NoteJob: %v", err)
	}
	r.scopedTools.CompleteJob(handle, dto.AsyncStateDone)

	output := func(args string) subagentManageResponse {
		raw, err := r.Agent().DirectDispatch(ctx, SubagentsOutputToolName, args)
		if err != nil {
			t.Fatalf("subagents_output %s: %v", args, err)
		}
		var resp subagentManageResponse
		if err := json.Unmarshal([]byte(raw), &resp); err != nil {
			t.Fatalf("unmarshal %q: %v", raw, err)
		}
		return resp
	}

	first := output(`{"handle":"` + handle + `"}`)
	if !strings.Contains(first.Output, "peek findings") {
		t.Fatalf("首次非消费读必须给出增量，得 %q", first.Output)
	}

	// 关键判据一：非消费读连读两次内容一致（游标没动）。
	second := output(`{"handle":"` + handle + `"}`)
	if second.Output != first.Output {
		t.Fatalf("非消费读两次必须一致：first=%q second=%q", first.Output, second.Output)
	}

	// 关键判据二：非消费读不得销项——句柄必须仍可观察。
	if _, err := r.Agent().DirectDispatch(ctx, SubagentsOutputToolName, `{"handle":"`+handle+`"}`); err != nil {
		t.Fatalf("非消费读之后句柄必须仍可观察（peek 不得销项）: %v", err)
	}

	// consume=true 才提交：仍在同一位置取到同一段增量，但这次推进游标。
	committed := output(`{"handle":"` + handle + `","consume":true}`)
	if !strings.Contains(committed.Output, "peek findings") {
		t.Fatalf("consume=true 必须提交同一段增量，得 %q", committed.Output)
	}

	// 终态 + 已交付 ⇒ 销项：再读必须报"已销项"，而不是又给一遍。
	if _, err := r.Agent().DirectDispatch(ctx, SubagentsOutputToolName, `{"handle":"`+handle+`"}`); err == nil {
		t.Fatal("consume=true 取回终态作业后必须销项：再读应当报错，而不是重复交付")
	}
}

// TestSubagentsOutputSchemaStatesConsumeSemantics：schema/description 不能再说"预留"。
// 工具描述是模型唯一能读到的契约——写"预留"，模型就不会用它，语义落不落地没人知道。
func TestSubagentsOutputSchemaStatesConsumeSemantics(t *testing.T) {
	props, ok := subagentsOutputSchema()["properties"].(map[string]interface{})
	if !ok {
		t.Fatal("subagents_output schema missing properties")
	}
	consume, ok := props["consume"].(map[string]interface{})
	if !ok {
		t.Fatal("subagents_output schema missing consume")
	}
	desc, _ := consume["description"].(string)
	for _, needle := range []string{"非消费读", "游标", "true"} {
		if !strings.Contains(desc, needle) {
			t.Fatalf("consume 描述 %q 未说明语义（缺 %q）", desc, needle)
		}
	}
	if strings.Contains(desc, "预留") {
		t.Fatalf("consume 描述不得再是「预留」：%q", desc)
	}
	for _, needle := range []string{"consume=false", "consume=true"} {
		if toolDesc := subagentsOutputDescription(); !strings.Contains(toolDesc, needle) {
			t.Fatalf("subagents_output 描述 %q 未说明 %q 的行为", toolDesc, needle)
		}
	}
}
