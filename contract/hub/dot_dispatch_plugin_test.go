package hub

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestDotDispatchWorkerSpecCarriesPlugin 钉住协议增量字段：worker 规格可选携带
// plugin（JSON 键 `plugin`），旧请求不带该字段仍解码为空且 Validate 通过。
func TestDotDispatchWorkerSpecCarriesPlugin(t *testing.T) {
	spec := DotDispatchWorkerSpec{
		RoleID: "backend-coding", TargetWorkspaceID: "ws-a", TaskPrompt: "改结算域",
		Plugin: "software-engineering",
	}
	if err := spec.Validate(); err != nil {
		t.Fatalf("带 plugin 的规格应合法：%v", err)
	}
	raw, err := json.Marshal(spec)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(raw), `"plugin":"software-engineering"`) {
		t.Fatalf("worker 规格未编码 plugin：%s", raw)
	}

	var legacy DotDispatchWorkerSpec
	if err := json.Unmarshal([]byte(`{"role_id":"backend","target_workspace_id":"ws-a","task_prompt":"活"}`), &legacy); err != nil {
		t.Fatalf("旧规格解码失败：%v", err)
	}
	if legacy.Plugin != "" {
		t.Fatalf("旧规格缺 plugin 应解码为空：%q", legacy.Plugin)
	}
	if err := legacy.Validate(); err != nil {
		t.Fatalf("旧规格（plugin 空）必须合法：%v", err)
	}
}
