package task_context

import (
	"github.com/RedHuang-0622/seelex/backend/engine/context/seelectx"
	"github.com/RedHuang-0622/seelex/backend/engine/context/seelectx/tokens"
	"github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/kernel/limit"
	"math"
	"strings"
	"sync"
)

// ContextBudget 是 provider 上下文 token 预算（窗口/输出预留/安全预留/压缩
// 目标等）。
type ContextBudget struct {
	Window                int
	OutputReserve         int
	SafetyReserve         int
	Budget                int
	SoftThreshold         int
	HardThreshold         int
	TargetAfterCompaction int
	// SingleItemInputLimit 是**单条**输入（当前输入/单个事件）的超限外置阈值：
	// 超过它就把正文归档为 result_ref，只把引用告示交给模型（见
	// coordinator.protectOversizedCurrentInputLocked）。取值 = 预算 ×
	// context_single_item_percent（默认 50%）。0 = 未设置（手写字面量/老装配）：
	// 此时不外置，保持旧行为。
	SingleItemInputLimit int
}

// RequestTokenCounter 是上下文装配的 token 计数契约（可被模型 tokenizer
// 替换而不改装配）。
type RequestTokenCounter interface {
	Name() string
	CountText(string) int
	CountMessage(contract.EngineMessage) int
	CountRequest(string, []contract.EngineMessage, string, []model.Tool) int
	// CountFixed 只计**与对话无关的固定装配**：引擎级 system 前缀 + 工具
	// schema 信封开销。它随插件/工具面变化、不随会话内容变化，压缩根本动不了
	// 它——因此它不进压缩阀门（进阀门等于让不可压缩的部分去挤可压缩的部分，
	// 阀门会在 system 变长时变成不可满足的判据），只由物理窗口兜底约束。
	CountFixed(string, []model.Tool) int
	// CountStream 只计压缩阀门真正管辖的**对话流**：历史协议单元 + 当轮输入。
	// 这才是"压缩能改变的那部分"，阀门判据与保留窗口都只看它。
	CountStream([]contract.EngineMessage, string) int
}

type contextLimitProvider interface {
	ContextWindow() int
	MaxOutputTokens() int
}

// CalibratedTokenCounter 是生产默认计数器：
//   - 基础估算用 seelexctx/tokens 的脚本感知公式，并叠加 protocol/
//     tool-schema 开销；
//   - 每次 LLM 调用返回真实 usage 后，Observe 用 EMA 修正因子校正后续估算，
//     使事前估算向 provider 真实计数收敛（保守方向 clamp）。
type CalibratedTokenCounter struct {
	mu         sync.Mutex
	factor     float64 // 修正因子，初始 1.0，clamp [minCalibrationFactor, maxCalibrationFactor]
	observed   int
	generation uint64
}

const (
	minCalibrationFactor = 0.5
	maxCalibrationFactor = 2.5
	calibrationEMAAlpha  = 0.3
)

// NewCalibratedTokenCounter 构造生产默认计数器。
func NewCalibratedTokenCounter() *CalibratedTokenCounter {
	return &CalibratedTokenCounter{factor: 1}
}

// Name 返回计数器标识。
func (c *CalibratedTokenCounter) Name() string { return "calibrated-script-v1" }

// CountText 估算文本 token 数。
func (c *CalibratedTokenCounter) CountText(value string) int {
	if value == "" {
		return 0
	}
	return c.apply(tokens.Count(value))
}

// CountMessage 估算单条消息 token 数。
func (c *CalibratedTokenCounter) CountMessage(message contract.EngineMessage) int {
	count := 4 + c.CountText(message.Role) + c.CountText(message.Content) + c.CountText(message.ReasoningContent)
	if message.ToolCallID != "" {
		count += 2 + c.CountText(message.ToolCallID)
	}
	if message.Name != "" {
		count += 2 + c.CountText(message.Name)
	}
	for _, call := range message.ToolCalls {
		count += 8 + c.CountText(call.ID) + c.CountText(call.Name) + c.CountText(call.Arguments)
	}
	return count
}

// requestBaseTokens 是一条请求的协议底噪（role/分隔等固定结构）。拆分口径时
// 它只算一次：CountRequest = 底噪 + CountFixed + CountStream。
const requestBaseTokens = 3

// CountRequest 估算一次完整请求的 token 数（system + history + input +
// tool schema 开销）。这是**真发出去多少**的观测口径；阀门不用它——阀门只判
// CountStream（见 RequestTokenCounter 的注释）。
func (c *CalibratedTokenCounter) CountRequest(systemPrompt string, history []contract.EngineMessage, currentInput string, tools []model.Tool) int {
	return requestBaseTokens + c.CountFixed(systemPrompt, tools) + c.CountStream(history, currentInput)
}

// CountFixed 估算固定装配：引擎级 system 前缀 + 工具 schema 信封开销。
func (c *CalibratedTokenCounter) CountFixed(systemPrompt string, tools []model.Tool) int {
	count := 0
	if strings.TrimSpace(systemPrompt) != "" {
		count += c.CountMessage(contract.EngineMessage{Role: "system", Content: systemPrompt, ContentSet: true})
	}
	for _, tool := range tools {
		// Runtime exposes the stable name and description, while provider
		// adapters add a function-schema envelope. The envelope reserve stays
		// a constant (protocol framing, limits.tool_token_overhead 默认 64)；
		// schema 本体按 wire 估算计入（M2/P2，生产者在目录折叠处序列化），
		// 生产者未填（fake/stub/旧路径）时保持旧常数口径——未知 schema 的
		// 保守缺省，不是第二份判据。
		count += limit.Get().ToolTokenOverhead + c.CountText(tool.Name) + c.CountText(tool.Description)
		if tool.SchemaTokens > 0 {
			count += c.apply(tool.SchemaTokens)
		}
	}
	return count
}

// CountStream 估算对话流：历史协议单元 + 当轮输入。
func (c *CalibratedTokenCounter) CountStream(history []contract.EngineMessage, currentInput string) int {
	count := 0
	for _, message := range history {
		count += c.CountMessage(message)
	}
	if strings.TrimSpace(currentInput) != "" {
		count += c.CountMessage(contract.EngineMessage{Role: "user", Content: currentInput, ContentSet: true})
	}
	return count
}

// apply 对基础估算施加修正因子（向上取整；0 保持 0）。
func (c *CalibratedTokenCounter) apply(base int) int {
	if base <= 0 {
		return 0
	}
	c.mu.Lock()
	factor := c.factor
	c.mu.Unlock()
	return int(math.Ceil(float64(base) * factor))
}

// Observe 用一次 LLM 调用的真实 usage 校准因子（EMA；clamp 保守区间）。
func (c *CalibratedTokenCounter) Observe(estimated, actual int) {
	if estimated <= 0 || actual <= 0 {
		return
	}
	ratio := float64(actual) / float64(estimated)
	c.mu.Lock()
	c.factor = c.factor*(1-calibrationEMAAlpha) + ratio*calibrationEMAAlpha
	if c.factor < minCalibrationFactor {
		c.factor = minCalibrationFactor
	}
	if c.factor > maxCalibrationFactor {
		c.factor = maxCalibrationFactor
	}
	c.observed++
	c.generation++
	c.mu.Unlock()
}

// Generation 返回校准代数：每次真实 usage 更新都递增。L1 用它判断缓存的
// token 基数是否仍与当前估算因子同源。
func (c *CalibratedTokenCounter) Generation() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.generation
}

// DefaultContextBudget 返回基于 seelexctx 默认窗口的预算。
func DefaultContextBudget() ContextBudget {
	window := seelexctx.DefaultContextConfig().MaxTokens
	outputReserve := window / 8
	if outputReserve < limit.Get().OutputReserveTokens { // limits.output_reserve_tokens（默认 512）
		outputReserve = limit.Get().OutputReserveTokens
	}
	return newContextBudget(window, outputReserve)
}

// ContextBudgetFor 返回给定 Runtime 的上下文预算（未实现 contextLimitProvider
// 或配置非法时回退默认）。
func ContextBudgetFor(runtime any) ContextBudget {
	provider, ok := runtime.(contextLimitProvider)
	if !ok {
		return DefaultContextBudget()
	}
	window := provider.ContextWindow()
	outputReserve := provider.MaxOutputTokens()
	if window <= 0 || outputReserve <= 0 || outputReserve+window/8 >= window {
		return DefaultContextBudget()
	}
	return newContextBudget(window, outputReserve)
}

// newContextBudget 由上下文窗口与输出预留推导压缩预算。所有比例都是**配置项**
// （config/seelex.yaml limits 段：context_safety_reserve_divisor /
// context_soft_percent / context_hard_percent / context_target_percent /
// context_single_item_percent），不在这里硬编码：调参不该改代码，而魔法数字一旦
// 散在代码里，报表口径与判据口径就会各说各话（读者看到"超了硬线"却什么都没发生）。
// 默认值只有一处来源：limit.DefaultLimits()（配置默认档）。本函数只做
// "调用方手写字面量/老装配"的防御性兜底，不另立一套数字。
func newContextBudget(window, outputReserve int) ContextBudget {
	if window <= 0 {
		return ContextBudget{}
	}
	// 固定装配未知时 fixedTokens 按 0：算式与 ForFixed 完全同一套，预算口径只此一处。
	return ContextBudget{Window: window, OutputReserve: outputReserve}.ForFixed(0)
}

// ForFixed 按「(上下文预算 − 非上下文 token) × 占比」重算各条阈值（用户口径
// 2026-10-31）：
//
//	base   = Window − fixedTokens                    // 总上下文 − 不参与窗口判定的上下文
//	预算   = base × (1 − 1/context_safety_reserve_divisor)   // ×（1 − 窗口保留比率）
//	各阈值 = 预算 × 占比（hard/target/single_item）
//
// fixedTokens 是压缩动不了的**非上下文**部分（引擎级 system 前缀 + 工具 schema），
// 必须先把它从窗口里扣掉，占比才对"对话真正可用的那段空间"生效。旧口径把占比取在
// "窗口 − 输出预留 − 安全预留"这个**含固定装配**的常数上：system 一变厚，判据线就被
// 顶穿（实测 system+工具约 6031、判据线 6021，等于还没开口就贴线），压缩怎么折都回
// 不到线下。安全余量由占比本身（<100%）承担，不再叠一层 SafetyReserve——两层预留叠
// 在一起会让可用空间被扣两遍。
//
// 比例全部来自配置（limits.context_hard_percent / context_target_percent /
// context_single_item_percent），改配置即改行为，不改代码。
// fixedTokens <= 0（未装配固定层/手写字面量/默认兜底）时按 0 处理：算式不变，只是基数
// 等于整窗。输出预留不再单独扣——1/10 的窗口保留比率在真实窗口下（786k）是 78k 量级，
// 已覆盖账号档 max_tokens（16k），再扣一次等于扣两遍；OutputReserve 字段保留用于报表。
//
// 注意：这里只重定标尺，不改"更狠的那个策略胜出"的防呆口径——保留窗口与目标线之间
// 仍由 retainWindowDecision 的 min(token1, token2) 取更严格的一侧。
func (b ContextBudget) ForFixed(fixedTokens int) ContextBudget {
	if b.Window <= 0 {
		return b
	}
	if fixedTokens < 0 {
		fixedTokens = 0
	}
	// 总上下文减去"不参与窗口判定"的那部分，得到对话真正可用的基数。
	base := b.Window - fixedTokens
	if base < 0 {
		base = 0
	}
	settings := limit.Get()
	defaults := limit.DefaultLimits()
	divisor := settings.ContextSafetyReserveDivisor
	if divisor <= 0 {
		divisor = defaults.ContextSafetyReserveDivisor
	}
	// ×（1 − 窗口保留比率）：保留比率乘在**扣完 fixed 之后**的基数上。
	b.SafetyReserve = base / divisor
	budget := base - b.SafetyReserve
	if budget < 0 {
		budget = 0
	}
	b.Budget = budget
	// 2026-09-30 起自动压缩只剩一条线：Soft 与 Hard 同源，报告面与判据面同源。
	b.SoftThreshold = percentOf(budget, settings.ContextHardPercent, defaults.ContextHardPercent)
	b.HardThreshold = percentOf(budget, settings.ContextHardPercent, defaults.ContextHardPercent)
	b.TargetAfterCompaction = percentOf(budget, settings.ContextTargetPercent, defaults.ContextTargetPercent)
	b.SingleItemInputLimit = percentOf(budget, settings.ContextSingleItemPercent, defaults.ContextSingleItemPercent)
	return b
}

// percentOf 取预算的百分比；配置缺失/非法（<=0 或 >100）时回退默认比例，
// 保证写错配置也不会把预算算成 0（那会让每一轮都触发压缩）。
func percentOf(value, percent, fallback int) int {
	if percent <= 0 || percent > 100 {
		percent = fallback
	}
	return value * percent / 100
}
