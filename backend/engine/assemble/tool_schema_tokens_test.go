package assemble

import (
	"context"
	"encoding/json"
	"testing"

	seelectokens "github.com/RedHuang-0622/seelex/backend/engine/context/seelectx/tokens"
)

// M2/P2 红测：冻结工具目录（summarizeTools）此前把参数 schema 丢在
// types.Tool 里没带走，计量层只能用 64 token/工具常数。schema 原文必须在
// 目录折叠处**就地**折算成 token 估算随工具走（一次序列化，随目录缓存），
// 而不是让每个消费者再找引擎要一遍。want 取**引擎实际返回的 wire 形状**
// （注册表归一化后的 Parameters），不是注册入参的原始 map。
func TestSummarizeToolsCarriesSchemaTokens(t *testing.T) {
	runtime := newTestRuntime(t)
	defer runtime.Shutdown()
	runtime.RegisterBuiltins()
	schema := map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"path": map[string]interface{}{"type": "string", "description": "absolute file path"},
		},
		"required": []interface{}{"path"},
	}
	runtime.RegisterTool("read_file", "read a file", schema, func(context.Context, string) (string, error) {
		return "ok", nil
	})
	var want int
	for _, tool := range runtime.agt.VisibleTools(context.Background()) {
		if tool.Function.Name != "read_file" {
			continue
		}
		encoded, err := json.Marshal(tool.Function.Parameters)
		if err != nil {
			t.Fatalf("marshal wire parameters: %v", err)
		}
		want = seelectokens.Count(string(encoded))
	}
	if want == 0 {
		t.Fatal("引擎 wire 形状里拿不到 read_file 的参数 schema")
	}
	var found bool
	for _, tool := range runtime.VisibleTools(context.Background()) {
		if tool.Name != "read_file" {
			continue
		}
		found = true
		if tool.SchemaTokens != want {
			t.Fatalf("read_file SchemaTokens = %d，want wire 参数 schema 的估算 %d", tool.SchemaTokens, want)
		}
	}
	if !found {
		t.Fatal("read_file 不在可见工具目录里")
	}
}

func TestVisibleToolsReusesCachedToolSummaryAndInvalidatesOnChange(t *testing.T) {
	runtime := newTestRuntime(t)
	defer runtime.Shutdown()
	runtime.RegisterBuiltins()

	ctx := context.Background()
	first := runtime.VisibleTools(ctx)
	if len(first) == 0 {
		t.Fatal("expected visible tools after RegisterBuiltins")
	}
	if runs := runtime.toolSummarizeRuns.Load(); runs != 1 {
		t.Fatalf("after first VisibleTools, toolSummarizeRuns = %d, want 1", runs)
	}

	// Repeated VisibleTools and AllTools calls under the same catalog version must hit cache.
	second := runtime.VisibleTools(ctx)
	all := runtime.AllTools()
	if len(second) != len(first) || len(all) == 0 {
		t.Fatalf("unexpected tool counts: first=%d second=%d all=%d", len(first), len(second), len(all))
	}
	if runs := runtime.toolSummarizeRuns.Load(); runs != 1 {
		t.Fatalf("cached calls should not re-run summarizeTools: got %d runs, want 1", runs)
	}
	for i := range first {
		if first[i] != second[i] {
			t.Fatalf("cached VisibleTools[%d] mismatch: first=%+v second=%+v", i, first[i], second[i])
		}
	}

	// Registering a new tool bumps toolCatalogVersion and invalidates the cache.
	schema := map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"query": map[string]interface{}{"type": "string", "description": "search query string"},
		},
		"required": []interface{}{"query"},
	}
	runtime.RegisterTool("custom_cache_probe", "probe tool", schema, func(context.Context, string) (string, error) {
		return "ok", nil
	})
	third := runtime.VisibleTools(ctx)
	if runs := runtime.toolSummarizeRuns.Load(); runs != 2 {
		t.Fatalf("after RegisterTool, toolSummarizeRuns = %d, want 2", runs)
	}
	var found bool
	for _, item := range third {
		if item.Name == "custom_cache_probe" {
			found = true
			if item.SchemaTokens <= 0 {
				t.Fatalf("custom_cache_probe SchemaTokens = %d, want > 0", item.SchemaTokens)
			}
		}
	}
	if !found {
		t.Fatal("custom_cache_probe missing after cache invalidation")
	}

	// InvalidateToolEpochs must also bump catalog version and re-summarize on next read.
	runtime.InvalidateToolEpochs()
	_ = runtime.VisibleTools(ctx)
	if runs := runtime.toolSummarizeRuns.Load(); runs != 3 {
		t.Fatalf("after InvalidateToolEpochs, toolSummarizeRuns = %d, want 3", runs)
	}
}
