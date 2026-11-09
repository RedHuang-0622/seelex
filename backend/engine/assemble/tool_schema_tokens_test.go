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
