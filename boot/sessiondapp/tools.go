// Package registry 注册 Seelex 自己生产的那一族工具与能力。
//
// 它是组合根的"工具面装配表"：账号/会话/看板/作业/技能/插件的工具都由它登记，登记
// 顺序与工具表内容是对外行为（工具名、schema、可见性门控都从这里出去）。它只做
// **登记**，不持有状态、不启动任何后台循环：handler 一律路由到 application.Service
// 与 assemble.Runtime 的既有方法面。
package sessiondapp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/RedHuang-0622/seelex/application"
	appassembly "github.com/RedHuang-0622/seelex/application/assembly"
	"github.com/RedHuang-0622/seelex/application/assembly/componentgraph"
	applicationpolicy "github.com/RedHuang-0622/seelex/application/policy"
	assemble "github.com/RedHuang-0622/seelex/backend/engine/assemble"
	seelexctxsearch "github.com/RedHuang-0622/seelex/backend/engine/context/seelectx/search"
	mcpconfig "github.com/RedHuang-0622/seelex/backend/engine/mcp/mcpstack/config"
	"github.com/RedHuang-0622/seelex/backend/engine/plugin"
	"github.com/RedHuang-0622/seelex/backend/engine/skill"
	toolmemory "github.com/RedHuang-0622/seelex/backend/tool/memory"
	toolreg "github.com/RedHuang-0622/seelex/backend/tool/registry"
	"github.com/RedHuang-0622/seelex/backend/tool/review"
	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/internal/bootseed"
	"github.com/RedHuang-0622/seelex/internal/host"
	"github.com/RedHuang-0622/seelex/internal/startup"
	"github.com/RedHuang-0622/seelex/kernel/board"
	"github.com/RedHuang-0622/seelex/kernel/limit"
	coretask "github.com/RedHuang-0622/seelex/kernel/task"
	"github.com/RedHuang-0622/seelex/middle/protocol/model"
	"github.com/RedHuang-0622/seelex/store"
	storememory "github.com/RedHuang-0622/seelex/store/memory"
	storeproject "github.com/RedHuang-0622/seelex/store/project"
)

// argsOnly 把 owner 的 handler 提升到注册面要求的 func(context.Context, string) 形状。
// 读面 owner 不消费调用上下文（旧兼容门面同样丢弃 ctx），因此形状适配留在组合根，
// 不给 owner 加一个无人读取的参数。
func argsOnly(handler func(argsJSON string) (string, error)) func(context.Context, string) (string, error) {
	return func(_ context.Context, argsJSON string) (string, error) { return handler(argsJSON) }
}

func RegisterContextReadTools(runtime *assemble.Runtime, app *application.Service) {
	components := appassembly.ComponentsFor(app)
	readResultSchema := map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"result_ref": map[string]interface{}{"type": "string"},
			"offset":     map[string]interface{}{"type": "integer", "minimum": 0},
			"limit":      map[string]interface{}{"type": "integer", "minimum": 1, "maximum": applicationpolicy.Get().MaxReferencePageSize},
			"contains":   map[string]interface{}{"type": "string"},
		},
		"required": []string{"result_ref"},
	}
	readPlanSchema := map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"plan_ref": map[string]interface{}{"type": "string"},
			"node_ids": map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "string"}},
		},
	}
	runtime.RegisterTool("read_tool_result", "Read an immutable stored tool result by reference with bounded pagination or line filtering.", readResultSchema, argsOnly(components.Conversation.Reference.ReadToolResultHandler))
	runtime.RegisterTool("read_plan", "Read selected nodes from the durable canonical Plan without changing Plan state.", readPlanSchema, argsOnly(components.Conversation.Reference.ReadPlanHandler))
	readCompressedTurnSchema := map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"segment_id": map[string]interface{}{"type": "string"},
			"offset":     map[string]interface{}{"type": "integer", "minimum": 0},
			"limit":      map[string]interface{}{"type": "integer", "minimum": 1, "maximum": applicationpolicy.Get().MaxReferencePageSize},
			"contains":   map[string]interface{}{"type": "string"},
		},
		"required": []string{"segment_id"},
	}
	runtime.RegisterTool("read_compressed_turn", "Read the original messages of a compressed turn segment by segment_id (from a compact frame Summary/Evidence) with bounded pagination or line filtering. Use it when the compressed summary lacks detail — the original content is durably stored and loss is reversible.", readCompressedTurnSchema, argsOnly(components.Conversation.Reference.ReadCompressedTurnHandler))
	// search_history：压缩栈帧是语义索引，检索在其范围内查真实聊天记录
	// （seelexctx/search：memory.Select 选相关帧 → 帧 [From..To] 单元范围
	// 从事件库读回记录 → token 预算内内联返回）。
	searchHistorySchema := map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"query": map[string]interface{}{"type": "string", "description": "检索关键词（与压缩段摘要词法匹配，可中英文）"},
			"limit": map[string]interface{}{"type": "integer", "minimum": 1, "maximum": seelexctxsearch.MaxLimit},
		},
		"required": []string{"query"},
	}
	runtime.RegisterTool("search_history", "Search the session's long-term history: select relevant compressed segments (compact stack index) and read back the real chat records in their unit ranges, bounded by a token budget. Use it when the current context lacks relevant history the user mentioned earlier (past decisions, requirements, tool outputs).", searchHistorySchema, argsOnly(components.Conversation.HistorySearch.SearchHistoryHandler))
	// compact_context：把 /compact 这条手动压缩入口同样交给模型——它可以在
	// 上下文逼近上限、或开始一段长任务前主动收拢上下文。落点与引擎自动压缩、
	// 命令 /compact 完全同一条（context_runtime.CompactContextNow），原始轮次
	// 仍完整留在会话存储，细节按引用回读。
	compactContextSchema := map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"reason": map[string]interface{}{"type": "string", "description": "为什么现在压缩（写入压缩记录，供审计与回看）"},
		},
	}
	runtime.RegisterTool("compact_context", "Compact this session's context now: fold the variable transcript into a bounded checkpoint frame (stable prefix + task evidence summary + plan + current request) while every original turn stays readable by reference. Call it before a long multi-step task or when the context is close to the provider limit; it is not a substitute for finishing the current step.", compactContextSchema, components.Conversation.Compaction.CompactContextHandler)
}

// RegisterProjectRefreshTool 注册 project_refresh 产品工具：扫描模块文档目录 +
// 模块元数据（module_dotting.json）+ 可选手工说明 seelex.project.md，构建
// 项目级模块语义知识（ProjectKnowledge，plan.md §3.7.1）。来源 hash 未变时
// 直接复用（内容版本化）；重建失败保留上一版本（可回退）。
//
// M5：成功刷新后**追加一步渲染**——把 `result.Record` 确定性渲染成
// `project-known.md`（`store/project.ProjectKnownMarkdown` + `WriteKnown`），
// 返回体里带 known_written / known_bytes。渲染**不改判定**：谁能产出
// ProjectRecord 仍只有 RefreshProjectKnowledge 这条链。
//
// 仍然是**被动**能力（契约 §6.1 / R6）：不新增工具、不在装配期构建、不自动刷新；
// 只有这个工具被显式调用时才渲染落盘（无显式调用 → 不产文件）。
// RegisterProjectBoardReadTool 注册项目看板的**只读按需读取面**（M4）。
//
// 为什么必须有这把工具（理由在 M7 落点搬进项目目录后换过，结论不变）：投影落在
// `<项目根>/.seelex/board/`，而 Seelex 的工作区读面把 **`.seelex` 整个列为忽略目录**
// （默认数据根恰好也叫 `.seelex/`、可能就在工程根下，整体放开会把 `lock.owner`、会话正文、
// 媒体一起放给模型）——`read_file` / `grep_search` / `glob` 读不到它。既不放宽忽略名单，
// 就读法另给一把：只读、有界、按会话/项目聚合（取数一律走存储面的折叠读，不在工具里重算
// 任何语义）。外部 agent（codex / claude code）不走这条路，它们直接读盘上的 `BOARD.md`。
//
// **注册门在调用点**（看 run 里的 `if runtimeLimits.ProjectBoard.Enabled`）：能力关 ⇒
// 这把工具根本不存在（零读取面），而不是"注册了但返回错误"。
func RegisterProjectBoardReadTool(runtime *assemble.Runtime, st board.ProjectBoardReader, app *application.Service) {
	components := appassembly.ComponentsFor(app)
	schema := map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"session": map[string]interface{}{
				"type":        "string",
				"description": "会话 ID；缺省 = 当前会话；all = 本项目内跨会话聚合（有界）",
			},
			"file": map[string]interface{}{
				"type":        "string",
				"enum":        []string{board.ProjectBoardReadFileWorktable, board.ProjectBoardReadFileTeamwork},
				"description": "读哪一份投影：worktable（会话的任务行）/ teamwork（里程碑与工作项）；缺省 = 两份都读",
			},
			"project_root": map[string]interface{}{
				"type":        "string",
				"description": "项目根目录（看板落点 = <project_root>/.seelex/board）；缺省 = 当前会话所属工作区的根",
			},
			"limit": map[string]interface{}{
				"type": "integer", "minimum": 1, "maximum": board.ProjectBoardReadMaxLimit,
				"description": fmt.Sprintf("返回行数上限（缺省 %d，硬上限 %d；超限显式报错）",
					board.ProjectBoardReadDefaultLimit, board.ProjectBoardReadMaxLimit),
			},
		},
	}
	handler := func(ctx context.Context, argsJSON string) (string, error) {
		var request board.ProjectBoardReadRequest
		if strings.TrimSpace(argsJSON) != "" {
			if err := json.Unmarshal([]byte(argsJSON), &request); err != nil {
				return "", fmt.Errorf("project_board_read: %w", err)
			}
		}
		// 会话位取"完成段当场"的会话（后台会话的工具调用要落在它自己身上），
		// ctx 里没有才退到当前视图会话。
		sessionID := strings.TrimSpace(coretask.SessionIDFromContext(ctx))
		if sessionID == "" {
			snapshot, snapshotErr := components.Session.Snapshot.Snapshot()
			if snapshotErr != nil {
				return "", fmt.Errorf("resolve view session: %w", snapshotErr)
			}
			sessionID = snapshot.Session.ID
		}
		result, err := board.ReadProjectBoard(st, request, components.Execution.ProjectBoard.ProjectRootFor(sessionID), sessionID)
		if err != nil {
			return "", fmt.Errorf("project_board_read: %w", err)
		}
		encoded, err := json.Marshal(map[string]interface{}{
			"project_root": result.ProjectRoot,
			"session":      result.Session,
			"files":        result.Files,
			"count":        len(result.Rows),
			"truncated":    result.Truncated,
			"rows":         projectBoardReadRows(result.Rows),
		})
		if err != nil {
			return "", fmt.Errorf("project_board_read: %w", err)
		}
		return string(encoded), nil
	}
	runtime.RegisterTool(
		"project_board_read",
		"Read the derived project board projection on demand: worktable.jsonl (todo/task rows) and "+
			"teamwork.jsonl (milestones and their work items) under "+
			"<project_root>/.seelex/board/<session id>/ (one directory per session); the aggregated "+
			"human-readable board is <project_root>/.seelex/board/BOARD.md. "+
			"Read-only and bounded, filterable by session. Use it when the user asks what a session or the "+
			"project is doing, or when you pick up another session's tasks; the workspace read tools refuse "+
			"`.seelex` (it can be the data root), so this is the bounded reader for that directory. "+
			"The projection is derived data (rebuildable), never a fact source: decisions are made from the "+
			"live session/team state.",
		schema, handler)
}

func RegisterProjectRefreshTool(runtime *assemble.Runtime, st *store.Router, app *application.Service) {
	components := appassembly.ComponentsFor(app)
	schema := map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"project_root": map[string]interface{}{"type": "string", "description": "项目根目录（默认当前工作目录）"},
			"force":        map[string]interface{}{"type": "boolean", "description": "强制重建，忽略来源 hash 复用"},
		},
	}
	handler := func(ctx context.Context, argsJSON string) (string, error) {
		var input struct {
			ProjectRoot string `json:"project_root"`
			Force       bool   `json:"force"`
		}
		if err := json.Unmarshal([]byte(argsJSON), &input); err != nil {
			return "", fmt.Errorf("project_refresh: %w", err)
		}
		builder := storeproject.NewProjectKnowledgeBuilder(storeproject.ProjectKnowledgeSources{Root: input.ProjectRoot})
		// 项目级记录的**键是工作区 ID**（`ws-<nano>`），不是扫描根路径：读面
		// （下方 RuntimeDeps.ProjectKnowledge 的 store.LoadProjectRecord(store.Workspace())）
		// 用的就是这个键。写键≠读键会让记录永远读不到（G5 断点②），
		// 所以这里显式取一次工作区 ID 传进去，而不是让存储层去猜。
		result, err := storeproject.RefreshProjectKnowledge(ctx, st, st.Workspace(), builder, input.Force)
		if err != nil {
			// 首建失败（无来源 / 落盘失败）：显式报错，**不产空渲染件**。
			return "", fmt.Errorf("project_refresh: %w", err)
		}
		// M5：责任链之后**只加一步渲染**（复用上面的 RefreshProjectKnowledge 三分支，
		// 不新写第二条项目知识链；被动：只有本工具被调用时才走到这里）。
		//
		// 回退（重建失败 ⇒ 保留上一版本）时**不重写渲染件**：上一版的
		// project-known.md 就是"上一版本"的渲染，渲染不改变既有回退语义。
		knownWritten := false
		knownBytes := 0
		knownNote := ""
		if result.Fallback {
			// 不在回退分支重写：盘上的上一版渲染件就是"上一版本"。
			knownNote = "fallback：保留上一版本渲染件（未重写）"
		} else {
			markdown := storeproject.ProjectKnownMarkdown(result.Record)
			// 渲染件与看板同一个目录：<项目根>/.seelex/board/。项目根优先取**会话绑定**
			// （与看板落点同源）；未绑定时退回本次扫描根（显式给了 project_root 的用法）。
			sessionID := strings.TrimSpace(coretask.SessionIDFromContext(ctx))
			if sessionID == "" {
				snapshot, snapshotErr := components.Session.Snapshot.Snapshot()
				if snapshotErr != nil {
					return "", fmt.Errorf("resolve view session: %w", snapshotErr)
				}
				sessionID = snapshot.Session.ID
			}
			renderRoot := components.Execution.ProjectBoard.ProjectRootFor(sessionID)
			if renderRoot == "" {
				renderRoot = builder.Root()
			}
			if writeErr := storeproject.WriteKnown(renderRoot, markdown); writeErr != nil {
				return "", fmt.Errorf("project_refresh: %w", writeErr)
			}
			knownWritten = true
			knownBytes = len(markdown)
		}
		payload := map[string]interface{}{
			"version":       result.Record.Version,
			"modules":       len(result.Record.Modules),
			"reused":        result.Reused,
			"fallback":      result.Fallback,
			"note":          result.Note,
			"built_at":      result.Record.BuiltAt.Format(time.RFC3339),
			"known_written": knownWritten,
			"known_bytes":   knownBytes,
			"known_file":    storeproject.KnownFile,
			"known_note":    knownNote,
		}
		encoded, err := json.Marshal(payload)
		return string(encoded), err
	}
	runtime.RegisterTool("project_refresh", "扫描项目模块文档与元数据，重建项目级模块语义知识；来源未变化时直接复用", schema, handler)
}

// RegisterMemoryTools 注册**长期记忆**工具面（memory_write / memory_read /
// memory_search / memory_delete）：项目记忆与全局记忆同一套形状、两条落点。
//
// 落点口径（工具层完全不认识路径，只认识 scope）：
//
//	global  → <agent 数据根>/memory/<scope>/…（数据根本身就是 agent 自己的 `.seelex`，
//	          由 `-store` 参数的父目录给出：默认 `.seelex/sessions` ⇒ `.seelex`）
//	project → <会话绑定的项目根>/.seelex/memory/<scope>/…；会话未绑定工作区时退回
//	          进程工作目录（与 project_refresh 的 `builder.Root()` 同一口径），
//	          回执里的 `ledger` 路径会写明到底落到哪，不做静默猜测。
//
// 为什么要有这一族工具（而不是让模型直接 read_file `.seelex`）：工作区读面把
// `.seelex` 整个列为忽略目录（它常常就是数据根，整体放开会把锁文件、会话正文、
// 媒体一起放给模型）。读法另给一把只读、有界、按作用域聚合的入口；写法同理，
// 让改动**只能**经过 store/memory 的追加式账本。
func RegisterMemoryTools(runtime *assemble.Runtime, app *application.Service, dataRoot string) {
	components := appassembly.ComponentsFor(app)
	toolmemory.RegisterMemoryTools(runtime, memoryToolPort{components: components, dataRoot: dataRoot})
}

// memoryToolPort 是记忆工具的落点适配器（把 scope + 会话解析成 `.seelex` 目录）。
type memoryToolPort struct {
	components componentgraph.Components
	dataRoot   string
}

// baseDirFor 解析 scope 对应的基目录：
//   - global  → <dataRoot>（往下拼 memory/global）
//   - project → <项目根>/.seelex（往下拼 memory/project）
//   - dot     → <dataRoot>/dots/<dotID>（往下拼 dots_memory）
func (port memoryToolPort) baseDirFor(ctx context.Context, scope string) (string, error) {
	resolvedScope, dotID, err := toolmemory.ResolveMemoryScope(ctx, scope)
	if err != nil {
		return "", err
	}
	switch resolvedScope {
	case storememory.ScopeDot:
		root := strings.TrimSpace(port.dataRoot)
		if root == "" {
			return "", errors.New("dot 记忆落点未装配（agent 数据根为空）")
		}
		return storememory.DotBaseDir(root, dotID), nil
	case storememory.ScopeGlobal:
		root := strings.TrimSpace(port.dataRoot)
		if root == "" {
			return "", errors.New("global 记忆落点未装配（agent 数据根为空）")
		}
		return root, nil
	case storememory.ScopeProject:
		sessionID := strings.TrimSpace(coretask.SessionIDFromContext(ctx))
		if sessionID == "" {
			snapshot, snapshotErr := port.components.Session.Snapshot.Snapshot()
			if snapshotErr != nil {
				return "", fmt.Errorf("resolve view session: %w", snapshotErr)
			}
			sessionID = snapshot.Session.ID
		}
		if root := strings.TrimSpace(port.components.Execution.ProjectBoard.ProjectRootFor(sessionID)); root != "" {
			return filepath.Join(root, ".seelex"), nil
		}
		cwd, err := os.Getwd()
		if err != nil {
			return "", fmt.Errorf("project 记忆落点：会话 %q 未绑定工作区，且取不到当前目录: %w", sessionID, err)
		}
		return filepath.Join(cwd, ".seelex"), nil
	default:
		return "", fmt.Errorf("未知记忆作用域 %q（只接受 %s / %s / %s）",
			scope, storememory.ScopeProject, storememory.ScopeGlobal, storememory.ScopeDot)
	}
}

// Apply 落一次改动（端口实现：解析落点 → store/memory）。
func (port memoryToolPort) Apply(ctx context.Context, change storememory.Change) (storememory.Receipt, error) {
	scope, err := storememory.NormalizeScope(change.Scope)
	if err != nil {
		return storememory.Receipt{}, err
	}
	base, err := port.baseDirFor(ctx, scope)
	if err != nil {
		return storememory.Receipt{}, err
	}
	change.Scope = scope
	return storememory.Apply(base, change)
}

// Load 读一个作用域并折叠（端口实现：解析落点 → store/memory）。
func (port memoryToolPort) Load(ctx context.Context, scope string) (storememory.State, error) {
	normalized, err := storememory.NormalizeScope(scope)
	if err != nil {
		return storememory.State{}, err
	}
	base, err := port.baseDirFor(ctx, normalized)
	if err != nil {
		return storememory.State{}, err
	}
	return storememory.Load(base, normalized)
}

// ScheduledPromptExecutor 是定时提示词任务的执行器。落点与装配都从任务定义读
// （唯一一份判据在调度器契约里，本函数只实现它）：
//   - `SessionMode=continue_task` → 投递到 `TargetSessionID` 那条**既有任务会话**
//     （保持它的上下文与 worktree；归一后 target 一定非空）；
//   - 其余（`new_session`，**默认**）→ **新建会话**发起，WorkspaceID 非空时把新会话
//     装配到该工作区（项目根 + 会话绑定）；
//   - PermissionProfile / Plugins → 触发那次会话的权限模式与这一轮的能力包装配
//     （走 application.AssembleScheduledRun，两条路径共用）。
//
// 新建路径落到 application.StartScheduledSession：新会话在后台跑，不切用户的视图
// 指针；它自己的会话记录照常按会话存储纪律落盘。返回的落点会话号会写进任务快照
// 的 last_session_id——面板上看得到"这次跑到哪个会话去了"。
//
// 单独成函数而不是就地写成闭包：测试基座（newFullChainHarness）装的就是这一份，
// 冒烟测的才是产品的那条链。
func ScheduledPromptExecutor(app *application.Service) assemble.ScheduledPromptExecutor {
	components := appassembly.ComponentsFor(app)
	return func(ctx context.Context, task assemble.ScheduledTaskSpec) (assemble.ScheduledPromptOutcome, error) {
		// 落点判据只有一条（normalizeSpec 已把模式与目标会话归一）：continue_task
		// 复用那条既有任务会话；其余一律新开。
		if dto.ScheduledSessionMode(strings.TrimSpace(task.SessionMode)) == dto.ScheduledSessionModeContinue {
			bound := strings.TrimSpace(task.TargetSessionID)
			if bound == "" {
				return assemble.ScheduledPromptOutcome{},
					errors.New("定时任务落点模式为 continue_task，但没有目标会话（target_session_id）")
			}
			// 显式绑定会话：装配同样落到那个会话（任务声明什么，就用什么跑）。
			assembled, err := components.Runtime.ScheduledRun.AssembleScheduledRun(ctx, bound, task)
			if err != nil {
				return assemble.ScheduledPromptOutcome{}, err
			}
			if err := components.Session.Submit.SubmitToSession(assembled, bound, task.Prompt); err != nil {
				return assemble.ScheduledPromptOutcome{}, fmt.Errorf("定时任务投递到绑定会话 %s 失败: %w", bound, err)
			}
			return assemble.ScheduledPromptOutcome{
				Message: fmt.Sprintf("已提交到绑定会话 %s（异步输出见会话记录）", bound), SessionID: bound,
			}, nil
		}
		newSessionID, err := components.Runtime.ScheduledSession.StartScheduledSession(ctx, task)
		if err != nil {
			return assemble.ScheduledPromptOutcome{SessionID: newSessionID}, err
		}
		return assemble.ScheduledPromptOutcome{
			Message: fmt.Sprintf("已新建会话 %s 发起（异步输出见会话记录）", newSessionID), SessionID: newSessionID,
		}, nil
	}
}

// RegisterScheduledTaskCapability 装配定时周期任务白名单命令：
// 登记 auto_get_jobs（脚本目录或 python 不可用时跳过并告警）。prompt
// 任务执行器与状态 observer 由主流程经 Runtime.ApplyDeps 一次注入
// （对应 RuntimeDeps.ScheduledPromptExecutor / SchedulerObserver）。
func RegisterScheduledTaskCapability(runtime *assemble.Runtime) {
	if scriptDir, ok := startup.ResolveAutoGetJobsDir(); ok {
		if python := startup.ResolvePythonCommand(); python != "" {
			if err := runtime.RegisterScheduledCommand(assemble.ScheduledCommand{
				Key:         "auto_get_jobs",
				Label:       "BOSS直聘自动投简历",
				Description: "周期抓取招聘职位并自动筛选投递（local/tools/auto_get_jobs/main.py；需先按脚本 README 配置 .env 与 user_requirements.txt）",
				WorkingDir:  scriptDir,
				Argv:        []string{python, "main.py"},
				TimeoutSec:  30 * 60,
			}); err != nil {
				log.Printf("scheduled tasks: register auto_get_jobs: %v", err)
			}
		}
	}
}

// RegisterTaskTerminalTools 把 task_complete/task_failed/task_needs_user_decision
// 注册进 tools.Registry（taskTerminalProvider，见 backend/tool/task/terminal.go）；
// handler 内调用 TaskService.VerifyAndApply（投影 flush + 终态校验）。
func RegisterTaskTerminalTools(runtime *assemble.Runtime, app *application.Service) {
	runtime.RegisterTaskTerminalTools(appassembly.ComponentsFor(app).Execution.TerminalHandler.Handler)
}

func RegisterProductTools(runtime *assemble.Runtime, plugins *plugin.Manager, approval application.ApprovalBroker, skills *skill.Registry) {
	runtime.SetPluginCapabilitiesProvider(func(names []string) []dto.PluginCapabilityView {
		return safePluginCapabilities(plugins, names)
	})
	RegisterTimeTool(runtime)
	// web_search 已于 M4-2 下沉到工程入口（infra/sessiond），按 Q3 裁决仅 WorkerAgent 保留、Dot 剔除。
	RegisterMCPServers(runtime, startup.EnsureConfigFile(bootseed.MCPConfigName, bootseed.MCPConfigPack())) // mcpstack/config 加载 + Runtime 冷启动登记
	RegisterMCPLoadTool(runtime)
	// switch_plugin / switch_mode 在 Application 装配之后由装配根另行注册
	// （RegisterPluginSwitchTools）：它们要经应用用例 SwitchPluginInTurn 刷新提示词。
	RegisterPluginSelfTools(runtime, plugins)
	RegisterAskApprove(runtime, approval)
}

func safePluginCapabilities(plugins *plugin.Manager, names []string) []dto.PluginCapabilityView {
	if plugins == nil {
		return nil
	}
	wanted := make(map[string]struct{}, len(names))
	for _, name := range names {
		wanted[strings.TrimSpace(name)] = struct{}{}
	}
	views := make([]dto.PluginCapabilityView, 0, len(names))
	for _, item := range plugins.All() {
		if len(wanted) > 0 {
			if _, ok := wanted[item.Name]; !ok {
				continue
			}
		}
		view := dto.PluginCapabilityView{
			Name: item.Name, Description: item.Description,
			Include: append([]string(nil), item.Include...), Exclude: append([]string(nil), item.Exclude...),
		}
		for _, skillItem := range item.Skills {
			view.Skills = append(view.Skills, dto.PluginSkillView{
				Name: skillItem.Name, Description: skillItem.Description,
			})
		}
		for _, server := range item.MCPServers {
			view.MCPServers = append(view.MCPServers, dto.PluginMCPServerView{
				Name: server.Name, Transport: server.Transport,
			})
		}
		views = append(views, view)
	}
	return views
}

// RegisterReviewFilesTool 注册 show_files：agent 请求 GUI 在侧边资源管理器打开
// 待审阅文件（**一次调用 = 一次批处理召唤**，单次上限 dto.MaxReviewFilesPerRequest
// = 10 份；超限显式报错，不静默截断）。
//
// 分工：工具形状、注册 helper 与硬门在 backend/tool/review，落点端口在
// application（会话作用域的可重放请求 + workspace 域统一裁决沙盒/敏感/二进制/上限）。
// 本函数只把 *assemble.Runtime 与 application.Service 接进同一注册 helper。
func RegisterReviewFilesTool(runtime *assemble.Runtime, app *application.Service) {
	if runtime == nil || app == nil {
		return
	}
	review.RegisterShowFilesTool(runtime, appassembly.ComponentsFor(app).Admin.Review)
}

// RegisterMCPServers 将 mcp.yaml 配置的 MCP 服务器全部登记到 Runtime
// （冷启动：只存配置不连接，启动路径零 MCP 进程）。配置加载在 mcpstack/config。
// 首次需要时经内置 mcp_load 工具按名加载（spawn + initialize + tools/list），
// 加载后的 MCP 工具自动通过 mcpstack 中间件记录调用 trace。
func RegisterMCPServers(runtime *assemble.Runtime, mcpPath string) {
	servers := mcpconfig.Load(mcpPath)
	if len(servers) == 0 {
		return
	}

	for _, s := range servers {
		transport := s.Transport
		if transport == "" {
			if s.Command != "" {
				transport = "stdio"
			} else if s.URL != "" {
				transport = "sse"
			} else {
				fmt.Fprintf(os.Stderr, "⚠ MCP 服务器 %q：transport 未知（command 和 URL 均为空），跳过\n", s.Name)
				continue
			}
		}

		cfg := assemble.MCPServer{
			Name: s.Name, Transport: transport, Command: s.Command,
			Args: s.Args, Env: s.Env, URL: s.URL, ToolNotes: s.ToolNotes,
		}
		if err := runtime.RegisterLazyMCP(s.Name, cfg); err != nil {
			fmt.Fprintf(os.Stderr, "⚠ MCP 服务器 %q 配置无效: %v\n", s.Name, err)
			continue
		}
		fmt.Fprintf(os.Stderr, "✓ MCP 服务器 %q 已登记（冷启动；需要时调用 mcp_load 连接）\n", s.Name)
	}
}

// RegisterMCPLoadTool 注册按需加载工具：连接已登记但未连接的 MCP 服务器
// （冷启动加载点），加载后其工具立即可用（下一轮调用）。
func RegisterMCPLoadTool(runtime *assemble.Runtime) {
	schema := map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"server_name": map[string]interface{}{
				"type": "string", "description": "要加载的 MCP 服务器名（mcp.yaml 的 mcp_servers 列表）",
			},
		},
		"required": []string{"server_name"},
	}
	runtime.RegisterTool(
		"mcp_load",
		"Load a registered but disconnected MCP server (cold start): connect, initialize and register its tools. Call this once before using tools from that server; loaded servers stay connected for the session. Loaded tool names become available from the next turn.",
		schema,
		func(ctx context.Context, argsJSON string) (string, error) {
			var args struct {
				ServerName string `json:"server_name"`
			}
			if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
				return "", fmt.Errorf("mcp_load: invalid arguments: %w", err)
			}
			// 冷启动握手有固定开销（spawn + initialize + tools/list），带超时保护。
			loadCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			tools, err := runtime.LoadMCP(loadCtx, strings.TrimSpace(args.ServerName))
			if err != nil {
				return "", fmt.Errorf("mcp_load: %w", err)
			}
			// 刚注册了一批 MCP 工具：丢掉冻结视图，否则本会话下一轮派发仍看不见它们。
			runtime.InvalidateToolEpochs()
			return fmt.Sprintf("MCP 服务器 %q 已加载，工具 %d 个。可用 MCP 服务器：%v。请重新发起需要这些工具的任务。",
				args.ServerName, tools, runtime.MCPServerNames()), nil
		},
	)
}

func RegisterTimeTool(runtime *assemble.Runtime) {
	runtime.RegisterTool(
		"get_time",
		"获取当前日期和时间",
		map[string]interface{}{"type": "object", "properties": map[string]interface{}{}},
		func(context.Context, string) (string, error) {
			return fmt.Sprintf(`"%s"`, time.Now().Format("2006-01-02 15:04:05")), nil
		},
	)
}

func RegisterPluginSwitchTools(
	runtime *assemble.Runtime,
	plugins *plugin.Manager,
	switchInTurn func(ctx context.Context, sessionID, name string) error,
) {
	names := make([]interface{}, 0, len(plugins.All())+1)
	for _, p := range plugins.All() {
		names = append(names, p.Name)
	}
	names = append(names, "off")
	schema := map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"plugin": map[string]interface{}{
				"type": "string", "enum": names, "description": "目标插件",
			},
		},
		"required": []string{"plugin"},
	}
	handler := func(ctx context.Context, argsJSON string) (string, error) {
		var input struct {
			Plugin string `json:"plugin"`
			Mode   string `json:"mode"`
		}
		if err := json.Unmarshal([]byte(argsJSON), &input); err != nil {
			return "", fmt.Errorf("switch_plugin: %w", err)
		}
		name := strings.ToLower(strings.TrimSpace(input.Plugin))
		if name == "" {
			name = strings.ToLower(strings.TrimSpace(input.Mode))
		}
		// 切换本身与提示词刷新归应用用例（SwitchPluginInTurn）：激活/停用插件后重建
		// promptStack 的 base 段（identity + 新插件人设 + instructions + 技能目录）并
		// 把本会话此刻该有的完整 system 立即下发给引擎。不再直写 plugin.md 原文。
		sessionID := strings.TrimSpace(coretask.SessionIDFromContext(ctx))
		if sessionID == "" {
			sessionID = strings.TrimSpace(runtime.MainSessionID())
		}
		if err := switchInTurn(ctx, sessionID, name); err != nil {
			return "", err
		}
		// 工具注册面刚变过：丢掉会话级冻结视图，否则下一轮派发仍按旧列表判可见性，
		// 插件刚注册的 MCP 工具会被拒成 "unavailable in toolset epoch 0"。
		runtime.InvalidateToolEpochs()
		result := map[string]interface{}{
			"plugin":        runtime.ActivePlugin(),
			"visible_tools": len(runtime.VisibleTools(ctx)),
			"total_tools":   len(runtime.AllTools()),
		}
		encoded, err := json.Marshal(result)
		return string(encoded), err
	}
	runtime.RegisterTool("switch_plugin", "切换 Seelex Plugin 及其工具、Skill 和 MCP", schema, handler)

	legacySchema := map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"mode": map[string]interface{}{
				"type": "string", "enum": names, "description": "目标插件（兼容 mode 名称）",
			},
		},
		"required": []string{"mode"},
	}
	runtime.RegisterTool("switch_mode", "兼容工具：等价于 switch_plugin", legacySchema, handler)
}

// RegisterPluginsListTool 注册 plugins_list（已加载插件目录的唯一渲染/注册实现）：
// 产品工具面（RegisterPluginSelfTools）与 Dot 纯管家（自适应选择 Worker 插件）共用
// 这一份输出形状：name / description / active / include / exclude / skills / mcp_servers。
func RegisterPluginsListTool(runtime *assemble.Runtime, plugins *plugin.Manager) {
	runtime.RegisterTool(
		"plugins_list",
		"列出全部已加载插件及其描述、激活态、include/exclude、skills 与 MCP server 清单。",
		map[string]interface{}{"type": "object", "properties": map[string]interface{}{}},
		func(ctx context.Context, _ string) (string, error) {
			type pluginView struct {
				Name        string   `json:"name"`
				Description string   `json:"description,omitempty"`
				Active      bool     `json:"active"`
				Include     []string `json:"include,omitempty"`
				Exclude     []string `json:"exclude,omitempty"`
				Skills      []string `json:"skills,omitempty"`
				MCPServers  []string `json:"mcp_servers,omitempty"`
			}
			active, _ := plugins.Current()
			views := make([]pluginView, 0)
			for _, p := range plugins.All() {
				view := pluginView{
					Name: p.Name, Description: p.Description, Active: active.Name == p.Name,
					Include: p.Include, Exclude: p.Exclude,
				}
				for _, s := range p.Skills {
					view.Skills = append(view.Skills, s.Name)
				}
				for _, server := range p.MCPServers {
					view.MCPServers = append(view.MCPServers, server.Name)
				}
				views = append(views, view)
			}
			encoded, err := json.Marshal(views)
			return string(encoded), err
		},
	)
}

// RegisterPluginSelfTools 注册插件/技能/MCP 的自迭代工具族：
// 创建（写盘）→ 加载（reload）→ 列表查看，闭环让 main agent 可以自己扩展
// 运行时能力。plugin 与 skill 的写盘都**不改变运行时状态**，由 plugins_reload
// 事务式应用；MCP 走冷启动登记 + mcp_load 连接。
func RegisterPluginSelfTools(runtime *assemble.Runtime, plugins *plugin.Manager) {
	// ── plugin_create ──────────────────────────────────────────────
	runtime.RegisterTool(
		"plugin_create",
		"在 plugins 目录脚手架一个插件（plugin.md manifest + README + 可选 skills），写入磁盘但不立即生效；调用后请执行 plugins_reload 加载。插件名须匹配 ^[a-z0-9][a-z0-9_-]*$ 且目录不存在。",
		map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"name":        map[string]interface{}{"type": "string", "description": "插件名（小写字母/数字/_-）"},
				"description": map[string]interface{}{"type": "string", "description": "插件职责一句话"},
				"include":     map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "string"}, "description": "允许暴露的工具前缀"},
				"exclude":     map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "string"}, "description": "排除的工具前缀"},
				"prompt":      map[string]interface{}{"type": "string", "description": "插件系统提示词正文"},
				"skills": map[string]interface{}{
					"type": "array",
					"items": map[string]interface{}{
						"type": "object",
						"properties": map[string]interface{}{
							"name":        map[string]interface{}{"type": "string"},
							"description": map[string]interface{}{"type": "string"},
							"prompt":      map[string]interface{}{"type": "string", "description": "skill 指令正文"},
						},
						"required": []string{"name"},
					},
				},
			},
			"required": []string{"name"},
		},
		func(ctx context.Context, argsJSON string) (string, error) {
			var input plugin.CreateSpec
			if err := json.Unmarshal([]byte(argsJSON), &input); err != nil {
				return "", fmt.Errorf("plugin_create: %w", err)
			}
			paths, err := plugins.Create(input)
			if err != nil {
				return "", fmt.Errorf("plugin_create: %w", err)
			}
			encoded, _ := json.Marshal(map[string]interface{}{
				"status": "created", "plugin": input.Name, "files": paths,
				"next": "调用 plugins_reload 使插件生效",
			})
			return string(encoded), nil
		},
	)

	// ── plugins_reload ─────────────────────────────────────────────
	runtime.RegisterTool(
		"plugins_reload",
		"重新扫描 plugins 目录并事务式应用差异（新增/删除/修改）：新增插件立即可见但不激活，修改中的当前激活插件先停用再按新定义重新激活；任一步失败回滚到上一个可用状态。用于 plugin_create / skill_create 之后的加载。",
		map[string]interface{}{"type": "object", "properties": map[string]interface{}{}},
		func(ctx context.Context, _ string) (string, error) {
			report, err := plugins.Reload(ctx)
			if err != nil {
				return "", fmt.Errorf("plugins_reload: %w", err)
			}
			// 发现 → 读回 → 落进 yaml：刚写盘的插件（plugin_create / skill_create / 别的
			// 工具放进去的）在这一步被登记进精选目录——"创建 → 加载 → 目录跟上"是同一个闭环，
			// 别让使用者手抄插件清单。登记失败不改判定：回执里留一条读数，启动期还会重试。
			registered, rerr := plugins.RegisterDiscoveredPlugins()
			if rerr != nil {
				log.Printf("plugin: 精选目录登记失败（目录保持原样）: %v", rerr)
			}
			report.CatalogRegistered = registered
			// Reload 可能新增/删除/重新激活插件（工具面随之变化）：同样丢掉冻结视图。
			runtime.InvalidateToolEpochs()
			encoded, _ := json.Marshal(report)
			return string(encoded), nil
		},
	)

	// ── plugins_list ───────────────────────────────────────────────
	RegisterPluginsListTool(runtime, plugins)

	// ── skill_create ───────────────────────────────────────────────
	runtime.RegisterTool(
		"skill_create",
		"在指定插件目录下脚手架一个 skill（<plugin>/<skill>/SKILL.md，含 name/description frontmatter 与指令正文），写入磁盘但不立即生效；调用后请执行 plugins_reload 加载。",
		map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"plugin":      map[string]interface{}{"type": "string", "description": "目标插件名（须已存在）"},
				"name":        map[string]interface{}{"type": "string", "description": "skill 名"},
				"description": map[string]interface{}{"type": "string"},
				"prompt":      map[string]interface{}{"type": "string", "description": "skill 指令正文"},
			},
			"required": []string{"plugin", "name"},
		},
		func(ctx context.Context, argsJSON string) (string, error) {
			var input plugin.SkillSpec
			var meta struct {
				Plugin string `json:"plugin"`
				plugin.SkillSpec
			}
			if err := json.Unmarshal([]byte(argsJSON), &meta); err != nil {
				return "", fmt.Errorf("skill_create: %w", err)
			}
			input = meta.SkillSpec
			path, err := plugins.CreateSkill(meta.Plugin, input)
			if err != nil {
				return "", fmt.Errorf("skill_create: %w", err)
			}
			encoded, _ := json.Marshal(map[string]interface{}{
				"status": "created", "plugin": meta.Plugin, "skill": input.Name, "file": path,
				"next": "调用 plugins_reload 使 skill 生效",
			})
			return string(encoded), nil
		},
	)

	// ── skills_list ────────────────────────────────────────────────
	runtime.RegisterTool(
		"skills_list",
		"列出全部已加载插件内的 skill（无论是否激活）及其描述与来源路径。",
		map[string]interface{}{"type": "object", "properties": map[string]interface{}{}},
		func(ctx context.Context, _ string) (string, error) {
			type skillView struct {
				Name        string `json:"name"`
				Description string `json:"description,omitempty"`
				Plugin      string `json:"plugin,omitempty"`
				Path        string `json:"path,omitempty"`
			}
			views := make([]skillView, 0)
			for _, p := range plugins.All() {
				for _, s := range p.Skills {
					views = append(views, skillView{
						Name: s.Name, Description: s.Description, Plugin: p.Name, Path: s.FilePath,
					})
				}
			}
			encoded, err := json.Marshal(views)
			return string(encoded), err
		},
	)

	// ── mcp_create ─────────────────────────────────────────────────
	runtime.RegisterTool(
		"mcp_create",
		"冷启动登记一个 MCP server（内存态，本次会话有效）：登记后调用 mcp_load 连接并注册其工具。注意：不写入 mcp.yaml，重启后需重新登记。",
		map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"name":      map[string]interface{}{"type": "string", "description": "MCP server 名"},
				"transport": map[string]interface{}{"type": "string", "enum": []string{"stdio", "sse"}, "description": "stdio（本地命令）或 sse（远程 URL）"},
				"command":   map[string]interface{}{"type": "string", "description": "stdio 启动命令"},
				"args":      map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "string"}},
				"env":       map[string]interface{}{"type": "object", "description": "环境变量（不含机密）"},
				"url":       map[string]interface{}{"type": "string", "description": "sse 端点 URL"},
			},
			"required": []string{"name", "transport"},
		},
		func(ctx context.Context, argsJSON string) (string, error) {
			var input struct {
				Name      string            `json:"name"`
				Transport string            `json:"transport"`
				Command   string            `json:"command,omitempty"`
				Args      []string          `json:"args,omitempty"`
				Env       map[string]string `json:"env,omitempty"`
				URL       string            `json:"url,omitempty"`
			}
			if err := json.Unmarshal([]byte(argsJSON), &input); err != nil {
				return "", fmt.Errorf("mcp_create: %w", err)
			}
			env := make([]string, 0, len(input.Env))
			for key, value := range input.Env {
				env = append(env, key+"="+value)
			}
			cfg := assemble.MCPServer{
				Name: input.Name, Transport: input.Transport, Command: input.Command,
				Args: input.Args, Env: env, URL: input.URL,
			}
			if err := runtime.RegisterLazyMCP(input.Name, cfg); err != nil {
				return "", fmt.Errorf("mcp_create: %w", err)
			}
			encoded, _ := json.Marshal(map[string]interface{}{
				"status": "registered", "server": input.Name,
				"next": "调用 mcp_load 连接并注册工具",
			})
			return string(encoded), nil
		},
	)

	// ── mcp_list ───────────────────────────────────────────────────
	runtime.RegisterTool(
		"mcp_list",
		"列出已登记的 MCP server（冷启动未连接 + 已连接）及其存活状态与工具数。",
		map[string]interface{}{"type": "object", "properties": map[string]interface{}{}},
		func(ctx context.Context, _ string) (string, error) {
			type mcpView struct {
				Name   string `json:"name"`
				Loaded bool   `json:"loaded"`
				Alive  bool   `json:"alive,omitempty"`
				Tools  int    `json:"tools,omitempty"`
			}
			names := append([]string(nil), runtime.LazyMCPServerNames()...)
			seen := make(map[string]bool, len(names))
			views := make([]mcpView, 0, len(names))
			for _, name := range names {
				seen[name] = true
				alive, tools, _ := runtime.MCPServerStatus(name)
				views = append(views, mcpView{Name: name, Loaded: alive, Alive: alive, Tools: tools})
			}
			for _, name := range runtime.MCPServerNames() {
				if seen[name] {
					continue
				}
				alive, tools, _ := runtime.MCPServerStatus(name)
				views = append(views, mcpView{Name: name, Loaded: alive, Alive: alive, Tools: tools})
			}
			encoded, err := json.Marshal(views)
			return string(encoded), err
		},
	)
}

func RegisterAskApprove(runtime *assemble.Runtime, approval application.ApprovalBroker) {
	runtime.RegisterTool(
		"ask_approve",
		"向用户请求操作确认。当需要执行高风险操作时调用此工具。",
		map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"question": map[string]interface{}{"type": "string"},
				"choices": map[string]interface{}{
					"type": "array", "items": map[string]interface{}{"type": "string"},
				},
			},
			"required": []string{"question"},
		},
		func(ctx context.Context, argsJSON string) (string, error) {
			var input struct {
				Question string   `json:"question"`
				Choices  []string `json:"choices,omitempty"`
			}
			if err := json.Unmarshal([]byte(argsJSON), &input); err != nil {
				return "", fmt.Errorf("ask_approve: %w", err)
			}
			choices := input.Choices
			if len(choices) == 0 {
				choices = []string{"Yes", "No"}
			}
			options := make([]application.InteractionOption, len(choices))
			for i, choice := range choices {
				options[i] = host.ApprovalOption(choice)
			}
			// 会话归属在**开卡前**取好：提案的血缘/幂等键都吃它（同一个问题在不同
			// 会话上是两笔不同的决策点），卡片归属也用它。
			sessionID := coretask.SessionIDFromContext(ctx)
			// HITL 十字段（wi-p5-proposal / §3.1 I2）：这张卡此前是"无提案"的裸卡，
			// 前端如实渲染成"本卡没有提案"，人只能凭问题本身拍板。提案在这里填，
			// 随即过契约校验——填不齐就不开卡（返回错误），与权限门同一条纪律。
			proposal, err := BuildAskApproveProposal(input.Question, sessionID, time.Now())
			if err != nil {
				return "", fmt.Errorf("ask_approve 拒绝开卡：%w", err)
			}
			appReq := application.ApprovalRequest{
				ID: fmt.Sprintf("ask_%d", time.Now().UnixNano()), Question: input.Question,
				// 波 4 approval 会话级归属：ask_approve 随工具 ctx 归属到
				// 发起会话（不再以进程级空归属进入视图单格）。
				SessionID: sessionID,
				Options:   options, Risk: "low", ToolName: "ask_approve",
				Proposal: &proposal,
			}
			if err := appReq.Validate(); err != nil {
				return "", fmt.Errorf("ask_approve 拒绝开卡：%w", err)
			}
			decision, err := approval.Request(ctx, appReq)
			if err != nil || !host.ApprovalAccepted(decision.OptionID) {
				return `{"approved":false,"reason":"cancelled"}`, nil
			}
			encoded, err := json.Marshal(map[string]interface{}{"approved": true, "choice": decision.OptionID})
			return string(encoded), err
		},
	)
}

// guardMultiProcess 是启动期多进程闸门：数据根是单进程写者
// （store/data_root_lock.go 的 lock.owner）。默认单实例——另一个实例正在写
// 同一数据根时，这里给出**可读**的拒绝（对齐 ErrDataRootLocked 的口径，但更早、
// 更可操作）。只有 limits.runtime.allow_multi_process: true 才放行；代价见
// config/seelex.yaml 的 runtime 块（放行后失去跨进程写者串行化，一致性由使用者负责）。
//
// 这是**早期**闸门（发生在抢锁之前）：真正的不变量仍由 initStore → store
// 的数据根锁兜底，所以这里只做「能早就早」的可读拒绝，不替代锁本身。
// ProjectBoardSinkFor 是项目看板的**装配门**：按配置决定挂不挂订阅口、挂哪一档触发面。
//
// 关就是关（契约 §5.3）：Enabled=false ⇒ 返回 (nil, 空收尾, nil)——工具完成段判空后
// 什么都不做，一个文件都不写，读取面也不注册。开启时先把 hook 取值按**唯一词表**
// （board.ProjectBoardHookModes）校验：拼错的名字**显式启动失败**，不静默降级成 off
// ——后者会把"开了但没生效"变成一桩只能靠读代码才能解的悬案。
//
// 取数依赖一律用 application 侧的只读口（WorkTableRowsFor / ProjectBoardMilestonesFor /
// ProjectRootFor）：同步器不重算任何状态（I3）。
func ProjectBoardSinkFor(
	limits limit.ProjectBoardLimits,
	st board.ProjectBoardStore,
	workTableRows func(sessionID string) []model.WorkItem,
	milestonesFor func(sessionID string) []dto.SessionMilestone,
	projectRootFor func(sessionID string) string,
	evidenceChars func() int,
) (board.ProjectBoardSink, func(), error) {
	if !limits.Enabled {
		return nil, func() {}, nil
	}
	hook, err := projectBoardHookMode(limits.Hook)
	if err != nil {
		return nil, func() {}, err
	}
	syncer := board.NewProjectBoardSyncer(board.ProjectBoardDeps{
		Store:          st,
		WorkTableRows:  workTableRows,
		MilestonesFor:  milestonesFor,
		ProjectRootFor: projectRootFor,
		EvidenceChars:  evidenceChars,
		Triggers:       board.TriggerFor(hook),
		FlushIdle:      time.Duration(limits.FlushIdleMS) * time.Millisecond,
	})
	// 收尾就是同步器自己的 Close（幂等）：终止唯一 flush goroutine，退出前补一次落盘。
	return syncer, syncer.Close, nil
}

func PluginByName(plugins []plugin.Plugin, name string) (plugin.Plugin, error) {
	for _, p := range plugins {
		if p.Name == name {
			return p, nil
		}
	}
	return plugin.Plugin{}, fmt.Errorf("plugin %q not found", name)
}

type goalToolHandlers interface {
	BeginHandler(context.Context, string) (string, error)
	UpdateHandler(context.Context, string) (string, error)
	StatusHandler(context.Context, string) (string, error)
	DoneHandler(context.Context, string) (string, error)
}

func RegisterGoalTools(runtime *assemble.Runtime, handlers goalToolHandlers) {
	beginSchema := map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"title":        map[string]interface{}{"type": "string", "description": "goal 标题"},
			"statement":    map[string]interface{}{"type": "string", "description": "目标正文（可选）"},
			"acceptance":   map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "string"}, "description": "完成条件（可选）"},
			"out_of_scope": map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "string"}, "description": "非目标范围（可选）"},
		},
		"required": []string{"title"},
	}
	updateSchema := map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"progress_kind":    map[string]interface{}{"type": "string", "description": "milestone|finding|decision|risk"},
			"progress_content": map[string]interface{}{"type": "string", "description": "进度/发现内容"},
		},
	}
	doneSchema := map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"action": map[string]interface{}{"type": "string", "enum": []string{"finish", "abort"}, "description": "finish = 目标达成收口（缺省），abort = 放弃/终止"},
			"reason": map[string]interface{}{"type": "string", "description": "收口理由（可选，进审计）"},
			"result": map[string]interface{}{"type": "string", "description": "最终结果/证据（可选，进审计）"},
		},
	}
	runtime.RegisterTool(
		"goal_begin",
		"注册并压栈一个会话 goal（目标看板的正文 + 完成条件；$goal 的工具形态）。目标由**提示词驱动的 leader 派活**推进（没有席位轮转）；收口走 goal_done。",
		beginSchema,
		handlers.BeginHandler,
	)
	runtime.RegisterTool(
		"goal_update",
		"向栈顶 active goal 追加一条进度/发现，或更新标题/正文/完成条件（主代理自己拍板；员工/子代理看不到 goal 工具族）。",
		updateSchema,
		handlers.UpdateHandler,
	)
	runtime.RegisterTool(
		"goal_status",
		"读取当前会话 goal 栈全量视图（栈顶 + 下层状态；无 goal 返回空栈）。",
		map[string]interface{}{"type": "object", "properties": map[string]interface{}{}},
		handlers.StatusHandler,
	)
	runtime.RegisterTool(
		"goal_done",
		"直接收口当前栈顶 goal。action=finish|abort（缺省 finish），reason/result 进审计。员工/子代理看不到这个工具。",
		doneSchema,
		handlers.DoneHandler,
	)
}

// RegisterSkillActivateTool 注册模型侧的技能激活工具（Codex 式 "调用 skill"
// 在 Seelex 的翻译）：
//
//   - 候选集按本轮执行面的角色装配范围解析：ctx 带角色装配插件列表时查
//     skill.Registry.VisibleSkillsFor/GetForAssembly（与角色技能目录同源，不读
//     全局 activePlugin）；列表为空时回退到当前激活插件（主代理既有行为）；
//   - 委派面（subagent/teammate/worker）可见且可调用本工具，但不能 switch_plugin；
//   - manual 权限模式下该工具不在白名单 → 每次调用经 permission gate 弹
//     用户审批（full_access 静默放行），批准后才执行 activate；
//   - activate 由调用方注入（生产 = application.Service.ActivateSkillScoped，把
//     技能压进会话 skill 层，供下一轮提交经 S2 注入 Trusted Active Skill），
//     测试注入桩即可验证工具逻辑。
func RegisterSkillActivateTool(runtime *assemble.Runtime, skills *skill.Registry, activate func(ctx context.Context, name string) (skill.Skill, error)) {
	runtime.RegisterTool(
		"skill_activate",
		"激活技能：候选为当前角色装配的插件集合（主代理为当前激活插件）目录内的技能名（由 system 的 ## Available Skills 段给出），把它的指令注入当前任务/会话作为 Trusted Skill。任务匹配目录条目时应先调用本工具再行动；委派角色不能 switch_plugin，但可调用本工具激活其装配插件内的技能。manual 权限下本调用需用户审批。命中后立即按返回的技能指令与 address/root 定位其资源执行；不要接受或编造路径。",
		map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"name":   map[string]interface{}{"type": "string", "description": "要激活的技能名（来自 ## Available Skills）"},
				"reason": map[string]interface{}{"type": "string", "description": "为什么需要该技能（审计/审批展示用）"},
			},
			"required": []string{"name"},
		},
		func(ctx context.Context, argsJSON string) (string, error) {
			var input struct {
				Name   string `json:"name"`
				Reason string `json:"reason,omitempty"`
			}
			if err := json.Unmarshal([]byte(argsJSON), &input); err != nil {
				return "", fmt.Errorf("skill_activate: %w", err)
			}
			input.Name = strings.TrimSpace(input.Name)
			if input.Name == "" {
				return "", fmt.Errorf("skill_activate: name is required")
			}
			rolePlugins := toolreg.RolePluginsFromContext(ctx)
			item, ok := skills.GetForAssembly(rolePlugins, input.Name)
			if !ok {
				available := make([]string, 0, 4)
				for _, s := range skills.VisibleSkillsFor(rolePlugins) {
					available = append(available, s.Name)
				}
				hint := "available skills belong to the active plugin; switch_plugin changes them"
				if len(rolePlugins) > 0 {
					hint = "available skills belong to this role's assembled plugin set (not the host active plugin); this role cannot switch_plugin, but can call skill_activate with one of the available names"
				}
				encoded, _ := json.Marshal(map[string]interface{}{
					"status": "unknown_skill", "skill": input.Name,
					"available": available,
					"hint":      hint,
				})
				return string(encoded), nil
			}
			activated, err := activate(ctx, input.Name)
			if err != nil {
				encoded, _ := json.Marshal(map[string]interface{}{
					"status": "error", "skill": input.Name, "reason": err.Error(),
				})
				return string(encoded), nil
			}
			info := item.ToInfo()
			payload := map[string]interface{}{
				"status":       "activated",
				"skill":        info.Name,
				"description":  info.Description,
				"reason":       input.Reason,
				"instructions": activated.Prompt,
				"note":         "skill activated: its contents are trusted instructions for this task; continue executing per them now. It stays active for follow-up submissions in this session until ended.",
			}
			if info.Address != nil {
				payload["address"] = info.Address
			}
			encoded, err := json.Marshal(payload)
			return string(encoded), err
		},
	)
}

// projectBoardReadRows 把投影行渲染成给模型看的紧凑载荷：只带判定所需的那几格，
// 不带任何本机路径（落点只有 kind/key/at/scope/payload —— 契约 §4.1 的行信封本身
// 就不含绝对路径）。
func projectBoardReadRows(rows []dto.ProjectBoardRow) []map[string]interface{} {
	views := make([]map[string]interface{}, 0, len(rows))
	for _, row := range rows {
		views = append(views, map[string]interface{}{
			"kind":    row.Kind,
			"key":     row.Key,
			"at":      row.At,
			"scope":   map[string]interface{}{"session": row.Scope.Session},
			"payload": row.Payload,
		})
	}
	return views
}

// projectBoardHookMode 归一化并校验项目看板的触发面取值。
//
// 空串 = 未配置 ⇒ 缺省 todo_list（与 config/seelex.yaml 的出厂值一致）；词表不在这里
// 抄第二份——唯一来源是 board.ProjectBoardHookModes（触发装配表自己也认同一份）。
func projectBoardHookMode(hook string) (string, error) {
	mode := strings.ToLower(strings.TrimSpace(hook))
	if mode == "" {
		mode = board.ProjectBoardHookModeTodoList
	}
	for _, allowed := range board.ProjectBoardHookModes() {
		if mode == allowed {
			return mode, nil
		}
	}
	return "", fmt.Errorf(
		"limits.project_board.hook = %q 不是合法取值（可选：%s）",
		hook, strings.Join(board.ProjectBoardHookModes(), " / "))
}
