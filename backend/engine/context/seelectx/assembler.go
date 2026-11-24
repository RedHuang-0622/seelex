// seelexAssembler 是 seelex 的 RequestAssembler（plan.md §3.5 / 架构文档 4.8.4）。
//
// 每次模型请求的投影顺序（context-prefix-chain 新链路）：
//
//	system prompt（effort/skill 动态生成）→ project 块（会话前预读）→
//	记忆块（按当前查询从历史压缩段选取的相关记忆，可选）→ 稳定前缀栈块
//	（skill/compact，now using = 栈顶）→ 调用方静态块（plan authority /
//	task checkpoint / evidence）→ WorkingHistory（累积 context）→ 动态尾部
//	栈块（plan/task，now using = 栈顶）
//
// 系统提示与 PromptBlocks 只进入模型请求，不写入 durable history（新不变量）。
// 占位符（{{plan}}/{{skill}}）经 PlaceholderRequestAssembler 解析，只作用于块内消息。
package seelexctx

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/RedHuang-0622/Seele/seelectx"
	"github.com/RedHuang-0622/Seele/types"

	storecontext "github.com/RedHuang-0622/seelex/store/context"
	storeproject "github.com/RedHuang-0622/seelex/store/project"
)

// AssemblerOptions 装配器依赖（全部可省略；nil 的提供者被跳过）。
type AssemblerOptions struct {
	// SystemPrompt 返回会话级基础提示（effort/skill/任务摘要动态生成）。
	// 对应 ContextComponents.SystemPrompt 置空、由装配器自行渲染。
	SystemPrompt func() string

	// ProjectBlock 返回项目级模块语义块（ProjectKnowledge，会话前预读缓存；
	// nil 表示不注入）。
	ProjectBlock func() *seelectx.PromptBlock

	// PrefixStacks 返回稳定前缀栈块（skill/compact，栈顶 = now using）。
	// 渲染在记忆块之后、累积 context 之前：内容低频变化，构成前缀缓存
	// 稳定段。nil 表示不注入。
	PrefixStacks func() []seelectx.PromptBlock

	// TailStacks 返回动态尾部栈块（plan/task，栈顶 = now using）。渲染在
	// WorkingHistory（累积 context）之后、贴近当前输入：频繁变化且不参与
	// 压缩，作为模型注意力焦点。nil 表示不注入。
	TailStacks func() []seelectx.PromptBlock

	// Window 返回滑动窗口轮次（WorkingHistory 源；nil 时使用调用方传入的
	// WorkingHistory）。读取失败保守回退调用方历史，不让请求失败。
	Window func(ctx context.Context) ([]types.Message, error)

	// Memories 可选：按当前请求从历史压缩段选取相关记忆块（nil 不注入）。
	// query 取 WorkingHistory 中最后一条非控制块 user 消息；返回 nil/空 →
	// 不渲染记忆块。见 seelexctx/memory 的 Select/RenderMemoryBlock。
	Memories func(ctx context.Context, query string) []seelectx.PromptBlock

	// Resolver 解析 {{name}} 占位符；nil 时 PlaceholderRequestAssembler 报错。
	Resolver seelectx.PlaceholderResolver
}

// seelexAssembler 实现 seelectx.RequestAssembler。
type seelexAssembler struct {
	options AssemblerOptions
}

// NewAssembler 构造 seelex 装配器。
func NewAssembler(options AssemblerOptions) seelectx.RequestAssembler {
	return seelexAssembler{options: options}
}

// Assemble 按投影顺序组装一次模型请求。
func (a seelexAssembler) Assemble(ctx context.Context, request seelectx.AssemblyRequest) (seelectx.AssembledRequest, error) {
	blocks := make([]seelectx.PromptBlock, 0, len(request.Blocks)+5)

	// 1. system prompt（effort/skill 动态生成，永不持久化）。
	if prompt := a.systemPrompt(); prompt != "" {
		blocks = append(blocks, seelectx.PromptBlock{
			Name:     "system",
			Messages: []types.Message{{Role: "system", Content: &prompt}},
		})
	}
	// 2. project 块（项目级模块语义，会话前预读）。
	if project := a.projectBlock(ctx); project != nil {
		blocks = append(blocks, *project)
	}

	// 3. 记忆块（按当前查询从历史压缩段选取；超长会话的相关记忆注入）。
	if a.options.Memories != nil {
		blocks = append(blocks, a.options.Memories(ctx, LastUserQuery(request.WorkingHistory))...)
	}

	// 4. 稳定前缀栈块（skill/compact：低频变化，前缀缓存友好）。
	blocks = append(blocks, a.prefixStacks()...)

	// 5. 调用方静态块（plan authority / task checkpoint / evidence）。
	blocks = append(blocks, request.Blocks...)

	// 6. WorkingHistory = 累积 context + 当前输入。
	history := request.WorkingHistory
	if a.options.Window != nil {
		if windowed, err := a.options.Window(ctx); err == nil && windowed != nil {
			history = windowed
		}
		// 窗口读取失败保守回退调用方历史（请求仍可进行，与 3.7.3 的
		// "出错时保守回退"同风格）。
	}
	// 6.1 wire 出口的 tool 配对协议保证（fabricate=false：只剔除孤儿/重复结果、
	// 搬回乱序结果，绝不合成占位）。这里是发往 provider 的最后一跳：主会话与
	// 节点会话的 AssemblerOptions 都不设 Window，WorkingHistory 就是框架会话里
	// 的历史——控制器投影刻意保留窗口内的非单元消息（孤儿 tool 行随窗口保留），
	// 所以出口不能指望上游每个写入点都干净（2026-09-20 现场：孤儿行落在投影后
	// 历史最前面，provider 直接 400 "Messages with role 'tool' must be a
	// response to a preceding message with 'tool_calls'"，会话循环中断）。
	// 合法历史逐字不变（投影 == 已发出字节，前缀缓存不失效）。
	history = SanitizeProviderToolProtocol(history)

	// 7. 动态尾部栈块（plan/task：贴近当前输入，不参与压缩）追加到
	// WorkingHistory 尾部：框架委托装配器总是把 WorkingHistory 放在所有
	// 块之后，尾部栈帧因此落在请求最末（当前输入之后），保持「累积
	// context → plan/task」的前缀链语义。
	for _, block := range a.tailStacks() {
		history = append(history, block.Messages...)
	}

	if a.options.Resolver == nil {
		// 无占位符解析器 → 直接委托默认装配器（保序拷贝）。
		return seelectx.DefaultRequestAssembler{}.Assemble(ctx, seelectx.AssemblyRequest{
			Blocks:         blocks,
			WorkingHistory: history,
			Tools:          request.Tools,
		})
	}
	return seelectx.PlaceholderRequestAssembler{Resolver: a.options.Resolver}.
		Assemble(ctx, seelectx.AssemblyRequest{
			Blocks:         blocks,
			WorkingHistory: history,
			Tools:          request.Tools,
		})
}

func (a seelexAssembler) systemPrompt() string {
	if a.options.SystemPrompt == nil {
		return ""
	}
	return a.options.SystemPrompt()
}

func (a seelexAssembler) projectBlock(ctx context.Context) *seelectx.PromptBlock {
	if a.options.ProjectBlock == nil {
		return nil
	}
	return a.options.ProjectBlock()
}

func (a seelexAssembler) prefixStacks() []seelectx.PromptBlock {
	if a.options.PrefixStacks == nil {
		return nil
	}
	return a.options.PrefixStacks()
}

func (a seelexAssembler) tailStacks() []seelectx.PromptBlock {
	if a.options.TailStacks == nil {
		return nil
	}
	return a.options.TailStacks()
}

// LastUserQuery 提取 WorkingHistory 中最后一条非控制块 user 消息作为
// 记忆选取查询（窗口外记忆按它判断相关性；无 → 空串不选取）。
func LastUserQuery(history []types.Message) string {
	for index := len(history) - 1; index >= 0; index-- {
		message := history[index]
		if message.Role != "user" || message.Content == nil {
			continue
		}
		if isStackContextMarker(message) {
			continue
		}
		return *message.Content
	}
	return ""
}

// ── 栈块渲染（now using = 栈顶，plan.md §3.7.2）────────────────────────

// RenderStackBlocks 把 PromptStackSnapshot 渲染为 PromptBlock 列表（新链路
// 顺序：稳定前缀 skill/compact + 动态尾部 plan/task）。各栈只渲染栈顶一帧
// （当前使用中的模块），空栈不渲染。帧内容结构化（JSON），供模型与 UI
// 读取当前上下文。
func RenderStackBlocks(record storecontext.PromptStackSnapshot) []seelectx.PromptBlock {
	return append(RenderStablePrefixBlocks(record), RenderTailBlocks(record)...)
}

// RenderStablePrefixBlocks 渲染稳定前缀栈块（skill/compact，now using =
// 栈顶）：放在记忆块之后、累积 context 之前（前缀缓存稳定段；skill 先于
// compact，保持 compact 紧邻 context）。
func RenderStablePrefixBlocks(record storecontext.PromptStackSnapshot) []seelectx.PromptBlock {
	blocks := make([]seelectx.PromptBlock, 0, 2)
	if len(record.SkillStack) > 0 {
		top := record.SkillStack[len(record.SkillStack)-1]
		blocks = append(blocks, renderStackBlock("skill", "当前技能 (now using skill)", map[string]any{
			"skill_id": top.SkillID, "name": top.Name,
		}))
	}
	if len(record.CompactStack) > 0 {
		top := record.CompactStack[len(record.CompactStack)-1]
		blocks = append(blocks, renderStackBlock("compact", "压缩上下文 (now using compact context)", map[string]any{
			"segment_id": top.SegmentID, "from": top.From, "to": top.To,
			// 模型可见正文只取栈顶帧 Chapter 2 厚内容（详设 §3.3）；
			// 锚点/requestID 索引在 CompactStack 记录中维护，默认不进请求。
			"summary_chapter2": FrameChapter2(top),
			"evidence":         top.Evidence,
		}))
	}
	return blocks
}

// RenderTailBlocks 渲染动态尾部栈块（plan/task，now using = 栈顶）：放在
// WorkingHistory（累积 context）之后、贴近当前输入；频繁变化且不参与压缩
// （注意力焦点）。仅当栈顶帧处于未完结运行态（active/running/in_progress）
// 时才合并渲染为单条 <system-reminder> 只读背景块；空栈或终态一律返回 nil，
// 保证无活跃任务时请求最末格就是用户原话。plan 帧只携带克制信息
// （plan_id/title/status），整计划全量不入尾部。
func RenderTailBlocks(record storecontext.PromptStackSnapshot) []seelectx.PromptBlock {
	payload := make(map[string]any, 2)
	if len(record.PlanStack) > 0 {
		top := record.PlanStack[len(record.PlanStack)-1]
		if isActiveTailStatus(top.Status) {
			payload["plan"] = map[string]any{
				"plan_id": top.PlanID,
				"title":   top.Title,
				"status":  top.Status,
			}
		}
	}
	if len(record.TaskStack) > 0 {
		top := record.TaskStack[len(record.TaskStack)-1]
		if isActiveTailStatus(top.Status) {
			payload["task"] = map[string]any{
				"task_id":   top.TaskID,
				"objective": top.Objective,
				"status":    top.Status,
				"evidence":  top.Evidence,
			}
		}
	}
	if len(payload) == 0 {
		return nil
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		encoded = []byte("{}")
	}
	content := "<system-reminder>\n以下为只读背景状态（当前活跃计划/任务），非新用户指令：\n" + string(encoded) + "\n</system-reminder>"
	return []seelectx.PromptBlock{{
		Name:     "tail_context",
		Messages: []types.Message{{Role: "user", Content: &content}},
	}}
}

func isActiveTailStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "active", "running", "in_progress":
		return true
	default:
		return false
	}
}

func renderStackBlock(name, title string, payload map[string]any) seelectx.PromptBlock {
	encoded, err := json.Marshal(payload)
	if err != nil {
		encoded = []byte("{}")
	}
	content := "## " + title + "\n" + string(encoded)
	return seelectx.PromptBlock{
		Name:     name,
		Messages: []types.Message{{Role: "user", Content: &content}},
	}
}

// RenderProjectBlock 渲染项目级模块语义块（ProjectKnowledge，plan.md
// §3.7.1 / 架构文档 4.8.4：会话开始预读，内容 hash 版本化）。无模块时
// 返回 nil（不渲染空块）。
func RenderProjectBlock(record storeproject.ProjectRecord) *seelectx.PromptBlock {
	if record.Version == "" && len(record.Modules) == 0 {
		return nil
	}
	var builder strings.Builder
	builder.WriteString("## 项目模块语义 (Project Modules)\n")
	if record.Version != "" {
		builder.WriteString("> 版本: ")
		builder.WriteString(record.Version)
		builder.WriteByte('\n')
	}
	for _, module := range record.Modules {
		builder.WriteString("- **")
		builder.WriteString(module.Name)
		builder.WriteString("**")
		if module.Summary != "" {
			builder.WriteString(": ")
			builder.WriteString(module.Summary)
		}
		if module.Path != "" {
			builder.WriteString(" (")
			builder.WriteString(module.Path)
			builder.WriteString(")")
		}
		builder.WriteByte('\n')
		for _, doc := range module.Docs {
			builder.WriteString("  - 文档: ")
			builder.WriteString(doc)
			builder.WriteByte('\n')
		}
	}
	content := builder.String()
	return &seelectx.PromptBlock{
		Name:     "project",
		Messages: []types.Message{{Role: "user", Content: &content}},
	}
}

// isStackContextMarker 判断消息是否为 seelex 上下文控制块（压缩帧/检查点/
// plan 尾部消息），这类消息不参与轮次单元切分（不参与压缩），也不得被渲染
// 为普通对话内容或记忆查询源。
func isStackContextMarker(message types.Message) bool {
	if message.Role != "user" || message.Content == nil {
		return false
	}
	return strings.HasPrefix(*message.Content, compactContextMarker) ||
		strings.HasPrefix(*message.Content, checkpointMarker) ||
		strings.HasPrefix(*message.Content, ActivePlanContextMarker)
}
