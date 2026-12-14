package assemble

import (
	"encoding/json"
	"sort"

	"github.com/RedHuang-0622/Seele/types"

	seelectxtokens "github.com/RedHuang-0622/seelex/backend/engine/context/seelectx/tokens"
)

// runtime_tool_decl.go —— 权限 v2（S1）工具声明门禁与工具目录折叠摘要的装配面。
//
// 事实源：docs/arch/permission-model-v2.md §1.4 / docs/arch/permission-v2-program.md §2.3。
// 判据与错误文案在 backend/limit/policy（声明表）与 backend/tool/registry
// （已注册快照 + 动态叠加层）；本文件只把门禁挂到 Runtime 读面上，供装配方调用。

// ValidateToolDeclarations 是权限 v2（S1）的**启动门禁**：每个已注册工具都必须
// 有 defaultpolicy.Decl（Effect / Risk / AlwaysAsk / PathArgs）；缺失即返回错误，
// 由装配方（boot/sessiondapp 的 RunSessionAssembly）中止启动并点名工具。
//
// 判定在注册表（它知道实际注册了什么），声明事实在 policy（静态表 + 动态叠加层）。
// 这是"未声明工具启动期报错"的唯一调用点，不做运行期降级。
func (r *Runtime) ValidateToolDeclarations() error {
	if r == nil || r.registry == nil {
		return nil
	}
	return r.registry.ValidateToolDeclarations()
}

// Tool 是**折叠后的可见工具条目**（目录/冻结目录/计量层共用的形状）。
type Tool struct {
	Name        string
	Description string
	// SchemaTokens 是 wire 参数 schema 的 token 估算（M2/P2）：summarizeTools
	// 在目录折叠处就地序列化 Parameters 计数，随冻结目录缓存——计量层不再用
	// 常数近似 schema，也不必回头找引擎要 schema 原文。
	SchemaTokens int
}

// summarizeVisibleTools 复用按 toolCatalogVersion 缓存的全量工具摘要（含 SchemaTokens），
// 避免高频 VisibleTools 路径对同一工具目录重复 json.Marshal + tokens.Count；未命中缓存
// （如动态注入或描述变化）时回退单条目现算。
func (r *Runtime) summarizeVisibleTools(tools []types.Tool) []Tool {
	if len(tools) == 0 {
		return []Tool{}
	}
	_, byName := r.allToolsSnapshotReadOnly()
	result := make([]Tool, 0, len(tools))
	for _, tool := range tools {
		if cached, ok := byName[tool.Function.Name]; ok && cached.Description == tool.Function.Description {
			result = append(result, cached)
			continue
		}
		result = append(result, summarizeSingleTool(tool))
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Name < result[j].Name })
	return result
}

func summarizeSingleTool(tool types.Tool) Tool {
	encoded, err := json.Marshal(tool.Function.Parameters)
	if err != nil {
		encoded = nil
	}
	return Tool{
		Name:         tool.Function.Name,
		Description:  tool.Function.Description,
		SchemaTokens: seelectxtokens.Count(string(encoded)),
	}
}

// summarizeTools 把引擎可见工具折成目录条目：参数 schema 在折叠处一次序列化
// （M2/P2）——wire 上的 schema 字节就是这份 Parameters 的 JSON，token 估算随
// 目录缓存，不再被丢弃。
func summarizeTools(tools []types.Tool) []Tool {
	result := make([]Tool, 0, len(tools))
	for _, tool := range tools {
		result = append(result, summarizeSingleTool(tool))
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Name < result[j].Name })
	return result
}
