package dotchat

import (
	"strings"
	"testing"
)

// projection_test.go —— S02 事件级投影判定核：引擎请求体装配读的是**完整事件流**
//（含 tool 回执行与 assistant 的 tool_calls 声明），ProjectForDot 的输入形状是
// 已裁剪工具行的读面行——两者对工具行的语义必然不同（别人的折叠、自己的必须
// 保留否则 provider 配对破损）。判据（谁是自己、发言标注、fail-closed）仍只有
// 一份：isOwnRow / withSpeakerLabel。

func TestProjectEventsForDotKeepsOwnToolChainIntact(t *testing.T) {
	events := []EventRow{
		{Role: "user", Sender: "Alice", Text: "都把导出改快一点"},
		{Role: "assistant", Sender: "dot-atlas", Text: "我先查一下现状",
			ToolCalls: []ToolCallRow{{ID: "c1", Name: "dot_chat_grep", Arguments: "{}"}}},
		{Role: "tool", Sender: "dot-atlas", Text: `{"hits":[]}`, ToolCallID: "c1", ToolName: "dot_chat_grep"},
		{Role: "assistant", Sender: "dot-atlas", Text: "已派给项目B的 Worker"},
	}
	out := ProjectEventsForDot(events, "dot-atlas")
	if len(out) != 4 {
		t.Fatalf("自己的工具链必须完整保留（声明+回执+正文），得 %d 行：%+v", len(out), out)
	}
	if out[1].Role != "assistant" || len(out[1].ToolCalls) != 1 {
		t.Fatalf("自己的 tool_calls 声明不得折叠: %+v", out[1])
	}
	if out[2].Role != "tool" || out[2].ToolCallID != "c1" {
		t.Fatalf("自己的工具回执行不得折叠: %+v", out[2])
	}
}

func TestProjectEventsForDotFoldsOthersSpeechAndTools(t *testing.T) {
	events := []EventRow{
		{Role: "user", Sender: "Alice", Text: "都把导出改快一点"},
		{Role: "assistant", Sender: "dot-vesper", Text: "收到，我负责网关侧"},
		{Role: "assistant", Sender: "dot-vesper", Text: "",
			ToolCalls: []ToolCallRow{{ID: "c9", Name: "dot_chat_grep", Arguments: "{\"q\":\"慢\"}"}}},
		{Role: "tool", Sender: "dot-vesper", Text: `{"hits":["内部细节"]}`, ToolCallID: "c9", ToolName: "dot_chat_grep"},
		{Role: "assistant", Sender: "dot-vesper", Text: "网关已优化"},
		{Role: "assistant", Sender: "dot-vesper", Text: "", ToolCalls: []ToolCallRow{{ID: "c10", Name: "x", Arguments: "{}"}}},
	}
	out := ProjectEventsForDot(events, "dot-atlas")
	var texts []string
	for _, row := range out {
		if row.Role != "user" && row.Role != "system" {
			t.Fatalf("别人的行必须全部折叠为 user（无 tool 正文）：role=%s text=%q", row.Role, row.Text)
		}
		if row.Role == "tool" {
			t.Fatal("别人的工具回执行不得进入视角")
		}
		if len(row.ToolCalls) != 0 {
			t.Fatalf("别人的 tool_calls 声明不得进入视角: %+v", row)
		}
		texts = append(texts, row.Text)
	}
	joined := strings.Join(texts, "\n")
	if !strings.Contains(joined, "[发言人: dot-vesper] 收到，我负责网关侧") {
		t.Fatalf("别人的发言必须带 [发言人: X] 标注：%s", joined)
	}
	if strings.Contains(joined, "内部细节") {
		t.Fatal("别人的工具结果正文泄漏进视角（S02 红线）")
	}
	if strings.Contains(joined, "收到，我负责网关侧") && strings.Count(joined, "网关已优化") != 1 {
		t.Fatalf("纯工具调用行（无正文）应整体丢弃，不得产生空壳行：%s", joined)
	}
	if len(out) != 3 { // 人类行 + 两条有正文的发言；两条纯调用声明行与回执行已折叠
		t.Fatalf("空正文声明行与纯回执行应被折叠掉，得 %d 行：%+v", len(out), out)
	}
}

func TestProjectEventsForDotFailsClosedOnUnattributedRows(t *testing.T) {
	events := []EventRow{
		{Role: "assistant", Sender: "", Text: "没有任何归属标注的助手行"},
		{Role: "tool", Sender: "", Text: `{"secret":1}`, ToolCallID: "cx", ToolName: "t"},
	}
	out := ProjectEventsForDot(events, "dot-atlas")
	for _, row := range out {
		if row.Role == "assistant" {
			t.Fatal("空 Sender 的 assistant 行必须 fail-closed（绝不冒充当前视角自己的话）")
		}
		if row.Role == "tool" {
			t.Fatal("归属不明的工具回执行不得进入视角（fail-closed）")
		}
	}
	if !strings.Contains(out[0].Text, "[发言人:") {
		t.Fatalf("未标注行必须带发言人标注（fail-closed 宁可多标）：%+v", out[0])
	}
}

func TestProjectEventsForDotPassesSystemMaterialThrough(t *testing.T) {
	events := []EventRow{
		{Role: "system", Text: "任务状态材料（非发言）"},
	}
	out := ProjectEventsForDot(events, "dot-atlas")
	if len(out) != 1 || out[0].Role != "system" || !strings.Contains(out[0].Text, "任务状态材料") {
		t.Fatalf("非发言的内部材料必须原样透传（不改角色不标注）：%+v", out)
	}
}

func TestProjectEventsForDotIsIdempotent(t *testing.T) {
	events := []EventRow{
		{Role: "user", Sender: "Alice", Text: "[发言人: Alice] 已有标注的原话"},
		{Role: "assistant", Sender: "dot-atlas", Text: "我的行"},
		{Role: "assistant", Sender: "dot-vesper", Text: "别人的行"},
	}
	once := ProjectEventsForDot(events, "dot-atlas")
	twice := ProjectEventsForDot(once, "dot-atlas")
	if len(once) != len(twice) {
		t.Fatalf("投影必须幂等（行数漂移 %d → %d）", len(once), len(twice))
	}
	for i := range once {
		if once[i].Role != twice[i].Role || once[i].Text != twice[i].Text {
			t.Fatalf("投影必须幂等（第 %d 行漂移：%+v → %+v）", i, once[i], twice[i])
		}
	}
}
