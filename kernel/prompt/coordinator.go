// Package prompt_layer owns system prompt composition and engine
// synchronization. It holds only references to the prompt stack / effort
// manager instances (owned by the composition root until a later sink) and a
// narrow task-context view; it never reaches into other domain packages.
package prompt_layer

import (
	"strings"
	"sync"

	"github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/kernel/prompt/assets"
	"github.com/RedHuang-0622/seelex/kernel/state"
	"github.com/RedHuang-0622/seelex/kernel/task"
)

// TaskContextView 是 prompt 域对 task 域的窄只读面。
type TaskContextView interface {
	CurrentTaskExecution() *task_context.TaskExecutionState
	// CurrentTaskExecutionFor 返回指定会话当前任务（多会话并行；未激活
	// 会话也返回其独立状态）。
	CurrentTaskExecutionFor(sessionID string) *task_context.TaskExecutionState
	ActivePlanID() string
	ActivePlanIDFor(sessionID string) string
	PlanSequence() uint64
	PlanSequenceFor(sessionID string) uint64
}

// PromptStackPort 是 prompt 域需要的 system prompt 栈只读/写入面。
// Application 的 *prompt.PromptStack 结构满足该端口，装配层无需适配器。
type PromptStackPort interface {
	ClearKind(kind string)
	Push(kind, name, text string)
	Render() string
}

// EffortManagerPort 是 prompt 域需要的档位应用面。Application 的
// *prompt.EffortManager 结构满足该端口；backend 不反向依赖 application。
type EffortManagerPort interface {
	Apply(level string) error
	Current() string
}

// Deps 是 prompt_layer 的装配输入。
type Deps struct {
	Core          *state.Core
	PromptStack   PromptStackPort
	EffortManager EffortManagerPort
	Tasks         TaskContextView
	// SkillSigil 是应用侧的 Skill 输入前缀（core.SigilSkill）：技能目录的
	// 激活纪律句里要引用它，而前缀契约归 core 的 sigil 表——由装配根注入，
	// 本层不写字面量（否则前缀一改，模型拿着错前缀教用户，2026-09-17 就这么错过一次）。
	SkillSigil string
	// Environment 是系统提示词的**环境段**（装配期定值，可空）：组合根按执行面的实际
	// 事实注入（如"这台机器上 bash 工具落到哪个壳"）。空 = 不推这一段。
	//
	// 与 identity / instructions 分开成独立 kind：环境段是**这台机器**的事实，
	// 重装 agent 插件或换 effort 档位都不该动它（它也必须是稳定前缀）。
	Environment string
}

// Coordinator 拥有 prompt 层组装与 provider 同步。
type Coordinator struct {
	*state.Core
	promptStack   PromptStackPort
	effortManager EffortManagerPort
	tasks         TaskContextView
	skillSigil    string
	environment   string

	// cacheMu 保护 lastSystemPrompt（prompt 域自有状态锁；G5 锁拆分：本层
	// 只串行化自己的"前缀缓存 + 引擎同步"临界区，不借用 Core.ViewMu 护它）。
	cacheMu          sync.Mutex
	interactiveMode  bool              // 交互模式：开启后在 system prompt 中鼓励 Agent 输出融入对话的 seelex-html 可视化内容
	lastSystemPrompt string            // 缓存进程默认合成前缀：内容不变时不重复 SetSystemPrompt
	lastBySession    map[string]string // 会话级最近一次下发给引擎的提示词（按会话缓存）
	// pinnedMu 保护会话钉住提示词：角色 wiring / Dot 人设按会话钉一次，默认合成
	// 永不覆盖它。用独立锁，因为 SystemPromptForActiveTaskLockedFor 在持有
	// Core.ViewMu 时也会读它。
	pinnedMu    sync.RWMutex
	pinnedBySID map[string]string
}

// NewCoordinator 构造 prompt 域协调器。
func NewCoordinator(deps Deps) *Coordinator {
	return &Coordinator{
		Core:          deps.Core,
		promptStack:   deps.PromptStack,
		effortManager: deps.EffortManager,
		tasks:         deps.Tasks,
		skillSigil:    deps.SkillSigil,
		environment:   deps.Environment,
		pinnedBySID:   make(map[string]string),
		lastBySession: make(map[string]string),
	}
}

// PinSessionSystemPrompt 为指定会话钉住一份 system prompt（角色 wiring / Dot master /
// Dot 人设棒经由此入口进入提示词域，不再绕过协调器直写引擎槽）。
//
// 语义：钉住的提示词是**这个会话此刻该有的 system prompt** 的最终答案——
// SystemPromptForActiveTaskLockedFor 对它原样返回，默认合成（identity + 插件 base +
// instructions + 技能目录）不会覆盖它；pin 会立即同步到该会话的引擎槽（未物化引擎时
// 只记在协调器里，等引擎创建时由 port 的 per-session 槽补写）。传空串 = 取消钉住，
// 回到默认合成。
func (c *Coordinator) PinSessionSystemPrompt(sessionID, prompt string) {
	if c == nil {
		return
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return
	}
	c.pinnedMu.Lock()
	if strings.TrimSpace(prompt) == "" {
		delete(c.pinnedBySID, sessionID)
	} else {
		if c.pinnedBySID == nil {
			c.pinnedBySID = make(map[string]string)
		}
		c.pinnedBySID[sessionID] = prompt
	}
	c.pinnedMu.Unlock()
	c.cacheMu.Lock()
	if c.lastBySession != nil {
		delete(c.lastBySession, sessionID)
	}
	c.cacheMu.Unlock()
	if strings.TrimSpace(prompt) != "" {
		c.applySessionSystemPrompt(sessionID, prompt)
	}
}

// pinnedSystemPromptFor 返回该会话钉住的提示词（未钉住 = ""）。
func (c *Coordinator) pinnedSystemPromptFor(sessionID string) string {
	if c == nil {
		return ""
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return ""
	}
	c.pinnedMu.RLock()
	prompt := c.pinnedBySID[sessionID]
	c.pinnedMu.RUnlock()
	return prompt
}

// InteractiveModePrompt 返回交互模式下注入 system prompt 的指导段。
// 单一事实源：仅在用户开启设置中的「交互模式」时追加到稳定层之后，不污染用户消息气泡。
func InteractiveModePrompt() string {
	return strings.TrimSpace(`
Interactive visual mode is enabled.
When explaining concepts, data, comparisons, flows, timelines, architecture, or stateful logic, proactively include a compact, self-contained ` + "`seelex-html`" + ` fenced block (with ` + "`title=\"...\"`" + ` and an appropriate ` + "`height`" + `) alongside concise prose.
Design each block so it blends directly into the conversation like an inline visual rather than a heavy card:
- Keep the outer background transparent and avoid full-width dark/boxed wrappers or redundant borders.
- Use the sandbox ` + "`--sx-*`" + ` theme variables so colors adapt seamlessly to both light and dark themes.
- Prefer crisp inline SVG diagrams, clean charts, visual comparisons, and lightweight interactive controls (` + "`interactive=1`" + ` only when clicking should ask the agent a follow-up).
- Never use remote URLs or external scripts; keep everything self-contained and readable at compact heights (120–640px).
`)
}

// InteractiveMode 返回当前是否开启交互模式。
func (c *Coordinator) InteractiveMode() bool {
	if c == nil {
		return false
	}
	c.cacheMu.Lock()
	defer c.cacheMu.Unlock()
	return c.interactiveMode
}

// SetInteractiveMode 切换交互模式并立即重建 system prompt 层，
// 同时保持已钉住会话提示词（角色 wiring / Dot 人设）不被覆盖。
func (c *Coordinator) SetInteractiveMode(enabled bool) {
	if c == nil {
		return
	}
	c.cacheMu.Lock()
	if c.interactiveMode == enabled {
		c.cacheMu.Unlock()
		return
	}
	c.interactiveMode = enabled
	c.buildSystemPromptLocked()
	c.cacheMu.Unlock()
}

// BuildSystemPrompt 只组装稳定 system 层（激活技能正文由 context_runtime 作为
// provider-only 前缀消息装配，不持久化、不进 system）。
//
// 1 参 SetSystemPrompt 同时更新进程默认值与当前会话槽；若当前会话钉住过提示词
// （角色 / Dot 人设），这里把钉住的提示词补回去，默认合成不覆盖它。
func (c *Coordinator) BuildSystemPrompt() {
	c.cacheMu.Lock()
	defer c.cacheMu.Unlock()
	c.buildSystemPromptLocked()
}

func (c *Coordinator) buildSystemPromptLocked() {
	c.promptStack.ClearKind("identity")
	c.promptStack.ClearKind("instructions")
	c.promptStack.Push("identity", "identity", promptassets.SystemIdentity())
	c.promptStack.ClearKind("environment")
	if environment := strings.TrimSpace(c.environment); environment != "" {
		c.promptStack.Push("environment", "environment", environment)
	}
	c.promptStack.ClearKind("base")
	if current, ok := c.Deps.Plugins.Current(); ok {
		if promptText := strings.TrimSpace(current.Prompt); promptText != "" {
			c.promptStack.Push("base", "plugin-"+current.Name, promptText)
		}
	}
	_ = c.effortManager.Apply(c.effortManager.Current())
	c.promptStack.Push("instructions", "instructions", promptassets.SystemInstructions())
	c.promptStack.ClearKind("interactive")
	if c.interactiveMode {
		c.promptStack.Push("interactive", "interactive", InteractiveModePrompt())
	}
	promptText := c.promptStack.Render()
	if promptText == c.lastSystemPrompt {
		return
	}
	c.lastSystemPrompt = promptText
	c.Deps.Engine.SetSystemPrompt(promptText)
	if sessionID := strings.TrimSpace(c.activeSessionID()); sessionID != "" {
		if pinned := c.pinnedSystemPromptFor(sessionID); pinned != "" {
			c.setEngineSystemPrompt(sessionID, pinned)
			if c.lastBySession != nil {
				c.lastBySession[sessionID] = pinned
			}
		}
	}
}

// ApplyActiveTaskSystemPrompt 按活跃任务刷新 system prompt（锁内读取任务
// 状态，锁外同步引擎）。
func (c *Coordinator) ApplyActiveTaskSystemPrompt(requestID string) {
	c.ApplyActiveTaskSystemPromptFor(c.activeSessionID(), requestID)
}

// ApplyActiveTaskSystemPromptFor 按指定会话活跃任务刷新 system prompt（锁内
// 读取任务状态，锁外同步引擎；多会话并行执行路径）。
func (c *Coordinator) ApplyActiveTaskSystemPromptFor(sessionID, requestID string) {
	c.ViewMu.RLock()
	if task := c.tasks.CurrentTaskExecutionFor(sessionID); task == nil || task.RequestID != requestID {
		c.ViewMu.RUnlock()
		return
	}
	promptText := c.SystemPromptForActiveTaskLockedFor(sessionID)
	c.ViewMu.RUnlock()
	c.applySessionSystemPrompt(sessionID, promptText)
}

// applySessionSystemPrompt 把该会话的提示词推给引擎；按会话缓存上一次下发的值，
// 没变就不重复写。钉住提示词走同一入口（PinSessionSystemPrompt → 这里）。
func (c *Coordinator) applySessionSystemPrompt(sessionID, promptText string) {
	c.cacheMu.Lock()
	if c.lastBySession == nil {
		c.lastBySession = make(map[string]string)
	}
	if previous, ok := c.lastBySession[sessionID]; ok && previous == promptText {
		c.cacheMu.Unlock()
		return
	}
	c.lastBySession[sessionID] = promptText
	c.cacheMu.Unlock()
	c.setEngineSystemPrompt(sessionID, promptText)
}

// ReapplySessionSystemPrompt 重新解析指定会话此刻该有的 system prompt 并立即下发给
// 引擎，返回下发的文本。用于模型侧在回合内切换插件（switch_plugin）：promptStack 的
// base 段刷新后，本会话下一份请求的 system 立刻是新插件的完整合成（identity + 新插件
// base + instructions + 新插件技能目录）。
//
// 与 applySessionSystemPrompt 的区别：不复用按会话缓存（即使文本恰好没变也强制下发
// 一次，保证"切换完成后引擎里就是新合成"）。
func (c *Coordinator) ReapplySessionSystemPrompt(sessionID string) string {
	if c == nil {
		return ""
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return ""
	}
	c.ViewMu.RLock()
	promptText := c.SystemPromptForActiveTaskLockedFor(sessionID)
	c.ViewMu.RUnlock()
	c.cacheMu.Lock()
	if c.lastBySession == nil {
		c.lastBySession = make(map[string]string)
	}
	c.lastBySession[sessionID] = promptText
	c.cacheMu.Unlock()
	c.setEngineSystemPrompt(sessionID, promptText)
	return promptText
}

// SystemPromptForActiveTaskLocked 组装活跃任务 system prompt（调用方持有
// Core.ViewMu）。
func (c *Coordinator) SystemPromptForActiveTaskLocked() string {
	return c.SystemPromptForActiveTaskLockedFor(c.activeSessionID())
}

// SystemPromptForActiveTaskLockedFor 组装指定会话活跃任务 system prompt
// （调用方持有 Core.ViewMu）。
//
// 会话钉住提示词（角色 wiring / Dot master / Dot 人设棒）优先：钉住了就直接
// 返回那一份，不再拼默认合成——钉住的文本已含该会话的角色正文与装配技能目录，
// 默认的 identity / 默认插件 base / instructions 不属于这个会话。
//
// 未钉住时走默认合成。前缀缓存纪律：system 只放"与任务/会话无关"的稳定字节——base
// （identity→plugin→effort→instructions）+ 被动技能目录（仅随插件切换变化）。
// 两个此前毒害开头的动态段已移出：
//   - 激活技能正文（TrustedSkillLayers）→ 激活时作为 internal 事件 append 进
//     transcript（跟随对话 append-only，task_context 负责落事件），装配经
//     TranscriptTailHistory 携带，见 context_runtime 与 plan_transcript.go；
//   - plan 执行指令 → 并入请求尾部 plan 上下文消息（planContextMessage）。
//
// 效果：skill_activate/plan_load/节点推进/任务边界都不再改写 system 头部，
// system 变成跨会话、跨任务共享的常量前缀。
func (c *Coordinator) SystemPromptForActiveTaskLockedFor(sessionID string) string {
	if pinned := c.pinnedSystemPromptFor(sessionID); pinned != "" {
		return pinned
	}
	parts := []string{c.promptStack.Render()}
	// 被动技能目录（插件级稳定）：base 之后插入"可用技能"清单。数据源随当前
	// 激活插件装配，模型零调用即每轮可见 → 插件切换/技能表变化才改变本段字节。
	if catalog := c.skillCatalogPart(); catalog != "" {
		parts = append(parts, catalog)
	}
	filtered := parts[:0]
	for _, part := range parts {
		if part = strings.TrimSpace(part); part != "" {
			filtered = append(filtered, part)
		}
	}
	return strings.Join(filtered, "\n\n---\n\n")
}

// skillCatalogPart 返回当前激活插件的"可用技能"被动目录段（无技能/无插件
// 返回 ""）。数据源 = contract.Skills 端口：skill.Registry 已在插件
// Load/Activate 时把该插件技能写入 pluginSkills 并按 activePlugin 隔离，
// adapters.SkillPort.All() 因此天然只返回当前插件技能表——插件装配即生效，
// 不需要模型先调用 skills_list 或任何工具（被动技能，降低插件自主性要求）。
func (c *Coordinator) skillCatalogPart() string {
	if c == nil || c.Core == nil {
		return ""
	}
	skills := c.Deps.Skills
	if skills == nil {
		return ""
	}
	return RenderSkillCatalog(skills.All(), c.skillSigil)
}

// setEngineSystemPrompt 设置指定会话引擎的 system prompt（支持会话路由的
// 引擎用 For 方法，否则回退活跃引擎）。
func (c *Coordinator) setEngineSystemPrompt(sessionID, promptText string) {
	if routed, ok := c.Deps.Engine.(contract.SessionChatEngine); ok {
		routed.SetSystemPromptFor(sessionID, promptText)
		return
	}
	c.Deps.Engine.SetSystemPrompt(promptText)
}

// activeSessionID 返回当前活跃会话（快照归属会话）。
func (c *Coordinator) activeSessionID() string {
	return c.Snapshot.Session.ID
}
