package task_context

import (
	"testing"

	"github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/kernel/limit"
)

// M2/P2 红测（docs/2026-11-07-context-usage-panel/plan.md §7）：工具信封从
// 「64 token/工具常数」换成「信封预留常数 + wire schema 实测估算」。

// TestCountFixedCountsWireSchemaTokens：生产者填了 SchemaTokens（wire 参数
// schema 的估算）时必须完整计入。初始修正因子 1.0，估算 = 信封预留 +
// name + description + schema 估算——大 schema 的工具此前被 64 常数严重
// 低估（红测口径：偏差必须消失）。
func TestCountFixedCountsWireSchemaTokens(t *testing.T) {
	counter := NewCalibratedTokenCounter()
	tools := []model.Tool{{
		Name: "read_file", Description: "read a file",
		SchemaTokens: 512,
	}}
	got := counter.CountFixed("system prompt", tools)
	legacy := limit.Get().ToolTokenOverhead +
		counter.CountText("read_file") + counter.CountText("read a file") +
		counter.CountMessage(contract.EngineMessage{Role: "system", Content: "system prompt", ContentSet: true})
	if got != legacy+512 {
		t.Fatalf("CountFixed = %d，want %d（信封+name+desc+wire schema；schema 未计入即红）", got, legacy+512)
	}
}

// TestCountFixedFallsBackWithoutSchema：SchemaTokens == 0（fake/stub 或旧
// 生产者未填）→ 保持旧常数口径，行为逐字兼容（回退不是第二份判据，是
// 「未知 schema」的保守缺省）。
func TestCountFixedFallsBackWithoutSchema(t *testing.T) {
	counter := NewCalibratedTokenCounter()
	tools := []model.Tool{{Name: "read_file", Description: "read a file"}}
	got := counter.CountFixed("", tools)
	want := limit.Get().ToolTokenOverhead + counter.CountText("read_file") + counter.CountText("read a file")
	if got != want {
		t.Fatalf("零值回退口径漂移：got=%d want=%d", got, want)
	}
}
