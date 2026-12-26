// Package memory 是**长期记忆工具面**的落点：项目记忆与全局记忆的读写形状
// （工具名 / 描述 / JSON schema / 参数校验 / 返回值形状）都在这里。
//
// 分工与 backend/tool 的其它包一致：
//
//   - **工具形状**（模型看得见的那一层）住本包。它只认两个动词：
//     `Port.Apply`（落一次改动）与 `Port.Load`（读一个作用域并折叠）；
//     检索、列表、单条读取都是在本包根据 Load 的结果算出来的——形状就一处；
//   - **落点**（`<项目根>/.seelex/memory/` 与 `<agent 数据根>/memory/` 这两条
//     路径怎么来的、scope 怎么映射成目录）由宿主实现 `Port` 注入（`boot` 里
//     的适配器：项目作用域取会话绑定的项目根，全局作用域取 agent 数据根）；
//   - **存储**（追加式账本 + 确定性渲染件）在 `store/memory`，本包不碰磁盘。
//
// 为什么这四把工具存在（而不是让人/模型直接 read_file 那些文件）：
// 记忆落在 `.seelex` 下，而工作区读面把 `.seelex` 整个列为忽略目录（默认数据根
// 恰好也叫 `.seelex`，整体放开会把锁文件、会话正文、媒体一起放给模型）。
// 所以读法另给：只读、有界、按作用域聚合的 `memory_read` / `memory_search`；
// 写法同理给 `memory_write` / `memory_delete`，让改动**只能**经过这条追加式账本。
package memory

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/RedHuang-0622/seelex/contract/dto"
	storememory "github.com/RedHuang-0622/seelex/store/memory"
)

// 工具名（模型面上的名字）。
const (
	ToolWrite  = "memory_write"
	ToolRead   = "memory_read"
	ToolSearch = "memory_search"
	ToolDelete = "memory_delete"
)

// 列表/检索的默认与硬上限。
const (
	// DefaultReadLimit 是 memory_read 不带 id 时默认返回的条目数。
	DefaultReadLimit = 50
	// MaxReadLimit 是列表返回的上限（= 账本条目上限，再多说明该整理了）。
	MaxReadLimit = storememory.MaxEntries
	// SnippetBytes 是检索命中里正文摘要的字节上限。
	SnippetBytes = 240
)

// Port 是记忆落点端口（宿主实现：boot 的适配器 → store/memory）。
//
// 只有两个动词：留在这里的判断（是否命中、要不要摘要、列表怎么截）都是**形状**，
// 一旦下沉到宿主，同一份语义就会在"工具输出"和"别的调用方"之间各写一遍。
type Port interface {
	// Apply 落一次改动（add / update / remove），返回改动后的回执。
	Apply(ctx context.Context, change storememory.Change) (storememory.Receipt, error)
	// Load 读一个作用域并折叠成条目表（账本不存在 → 空 State，不是错误）。
	Load(ctx context.Context, scope string) (storememory.State, error)
}

// ToolRegistrar 是注册动作需要的最小工具面（*assemble.Runtime 结构满足它）。
type ToolRegistrar interface {
	RegisterTool(
		name, description string,
		inputSchema map[string]interface{},
		handler func(context.Context, string) (string, error),
	)
}

// RegisterMemoryTools 把四把记忆工具登记进工具面。
//
// 顺序是对外行为（工具表的呈现顺序），保持 write → read → search → delete。
func RegisterMemoryTools(registrar ToolRegistrar, port Port) {
	registrar.RegisterTool(ToolWrite, writeDescription(), writeSchema(), WriteHandler(port))
	registrar.RegisterTool(ToolRead, readDescription(), readSchema(), ReadHandler(port))
	registrar.RegisterTool(ToolSearch, searchDescription(), searchSchema(), SearchHandler(port))
	registrar.RegisterTool(ToolDelete, deleteDescription(), deleteSchema(), DeleteHandler(port))
}

func scopeSchema() map[string]interface{} {
	return map[string]interface{}{
		"type": "string",
		"enum": []string{storememory.ScopeProject, storememory.ScopeGlobal, storememory.ScopeDot},
		"description": "记忆作用域：project = <项目根>/.seelex/memory/（跟着项目走）；" +
			"global = <agent 数据根>/memory/（跨项目、跟着这个 agent 走）；" +
			"dot = <agent 数据根>/dots/<dot_id>/dots_memory/（仅 Dot 对话可见，与 project/global 隔离）",
	}
}

func writeSchema() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"scope": scopeSchema(),
			"id": map[string]interface{}{
				"type":        "string",
				"description": "稳定锚点（小写字母/数字/-/_/.，首字符字母或数字，≤64 字节）；同一个 id = 同一条记忆",
			},
			"title":  map[string]interface{}{"type": "string", "description": fmt.Sprintf("一句话标题（≤%d 字节）", storememory.MaxTitleBytes)},
			"body":   map[string]interface{}{"type": "string", "description": fmt.Sprintf("正文（≤%d 字节）；写清结论、理由与影响面，超限显式报错而不是截断", storememory.MaxBodyBytes)},
			"tags":   map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "string"}, "description": fmt.Sprintf("检索用标签（最多 %d 个，每个 ≤%d 字节）", storememory.MaxTags, storememory.MaxTagBytes)},
			"source": map[string]interface{}{"type": "string", "description": fmt.Sprintf("为什么记、从哪来（≤%d 字节，可省）", storememory.MaxSourceBytes)},
			"action": map[string]interface{}{
				"type": "string",
				"enum": []string{storememory.ActionAdd, storememory.ActionUpdate},
				"description": fmt.Sprintf("缺省 %s（id 已存在时会报错，要求显式改成 update）；%s 覆盖同 id 的内容，旧行保留",
					storememory.ActionAdd, storememory.ActionUpdate),
			},
		},
		"required": []string{"scope", "id", "title", "body"},
	}
}

func readSchema() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"scope": scopeSchema(),
			"id":    map[string]interface{}{"type": "string", "description": "给了就读这一条的全文；不给就回一份有界索引（id/标题/标签/字节数）"},
			"line_from": map[string]interface{}{
				"type": "integer", "minimum": 1,
				"description": "可选：按逻辑行号闭区间 [line_from, line_to] 读回相交条目的起始行号（含端点）",
			},
			"line_to": map[string]interface{}{
				"type": "integer", "minimum": 1,
				"description": "可选：按逻辑行号闭区间 [line_from, line_to] 读回相交条目的结束行号（含端点）",
			},
			"limit": map[string]interface{}{
				"type": "integer", "minimum": 1, "maximum": MaxReadLimit,
				"description": fmt.Sprintf("索引或区间读取条数上限（缺省 %d，硬上限 %d）", DefaultReadLimit, MaxReadLimit),
			},
		},
		"required": []string{"scope"},
	}
}

func searchSchema() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"scope": scopeSchema(),
			"query": map[string]interface{}{"type": "string", "description": "检索词（ASCII 词 + 中文 2-gram，与上下文里的相关记忆同一套词法口径）"},
			"line_from": map[string]interface{}{
				"type": "integer", "minimum": 1,
				"description": "可选：逻辑行号闭区间起始行（含端点），启用 2-adic 位图范围检索",
			},
			"line_to": map[string]interface{}{
				"type": "integer", "minimum": 1,
				"description": "可选：逻辑行号闭区间结束行（含端点），启用 2-adic 位图范围检索",
			},
			"contains": map[string]interface{}{
				"type":        "string",
				"description": "可选：范围检索的包含关键词（缺省回退使用 query）",
			},
			"kind": map[string]interface{}{
				"type":        "string",
				"enum":        []string{storememory.KindFact, storememory.KindDecision, storememory.KindPreference, storememory.KindGotcha, storememory.KindPointer},
				"description": "可选：按记忆分类过滤",
			},
			"source_kind": map[string]interface{}{
				"type":        "string",
				"enum":        []string{string(dto.MemorySourceSession), string(dto.MemorySourceL1Promotion), string(dto.MemorySourceDotChat), string(dto.MemorySourceManagedWorker)},
				"description": "可选：按记忆收敛来源类型过滤",
			},
			"limit": map[string]interface{}{
				"type": "integer", "minimum": 1, "maximum": storememory.MaxSearchHits,
				"description": fmt.Sprintf("返回条数上限（缺省 %d，硬上限 %d）", storememory.DefaultSearchHits, storememory.MaxSearchHits),
			},
		},
		"required": []string{"scope"},
	}
}

func deleteSchema() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"scope":  scopeSchema(),
			"id":     map[string]interface{}{"type": "string", "description": "要失效的记忆 id"},
			"source": map[string]interface{}{"type": "string", "description": "为什么下线（≤200 字节，可省；写进账本供审计）"},
		},
		"required": []string{"scope", "id"},
	}
}

func writeDescription() string {
	return "Write one long-term memory entry into the project scope (<project_root>/.seelex/memory/), the " +
		"global scope (the agent's own data root), or the dot scope (<agent_data_root>/dots/<dot_id>/dots_memory/, " +
		"isolated to Dot conversations and never flowing back to project/global). Entries are an append-only ledger: " +
		"add refuses a duplicate id, update supersedes the same id while keeping the old row, and MEMORY.md is " +
		"re-rendered deterministically (no timestamps, sorted by id) so the bytes stay stable.\n\n" +
		"WRITE WHEN the fact would cost a future session real work to re-derive, and it is not already readable " +
		"from the code: (1) a decision plus its reason (\"we keep X separate because Y\"), (2) a non-obvious " +
		"constraint or invariant, (3) a fact established by experiment (command that works, port, quota, " +
		"toolchain quirk, path that must not be touched), (4) an approach already rejected and why (stops the " +
		"next session from re-trying it).\n\n" +
		"CHOOSE THE SCOPE BY SUBJECT, NOT BY CONVENIENCE: project = the fact is about this repository (build/test " +
		"commands, layering rule, module ownership, known trap); global = the fact belongs to this agent/machine " +
		"across projects (how this toolchain behaves here, where a credential file lives — never the secret); " +
		"dot = facts scoped to the active Dot steward conversation (only available in Dot sessions, isolated from " +
		"project/global). When in doubt in a normal session, use project: a wrong-scoped global entry follows " +
		"every unrelated project.\n\n" +
		"DO NOT WRITE what the code or a doc already states, current task state / TODO lists (that is the board, " +
		"not memory), transient command output, or anything secret (tokens, passwords, private keys).\n\n" +
		"EXAMPLES: {\"scope\":\"project\",\"id\":\"layer-rule-kernel-no-app\",\"title\":\"kernel 不得 import application\", " +
		"\"body\":\"kernel/* 只依赖 contract 与自身；需要应用层能力时在装配层注入端口。越界会被 test/architecture_test.go 拦住。\", " +
		"\"tags\":[\"layering\",\"kernel\"],\"source\":\"架构审计 2026-10 时确认\"} — " +
		"{\"scope\":\"global\",\"id\":\"windows-shell-powershell5\",\"title\":\"本机 bash 工具跑的是 Windows PowerShell 5.x\", " +
		"\"body\":\"没有 ls/head/grep；用 Get-ChildItem/Get-Content/Select-String，并优先 rg 做搜索。\", " +
		"\"tags\":[\"shell\",\"windows\"]}. " +
		"Reuse the same id with action=update when a recorded fact evolves; use memory_delete when it becomes wrong."
}

func readDescription() string {
	return "Read long-term memory across project, global, or dot scope (dot is isolated to Dot sessions). " +
		"With an id: returns the full entry. With line_from/line_to: returns all entries intersecting the " +
		"closed logical line range [line_from, line_to] (inclusive) with full body and metadata. Without id or " +
		"line_from/line_to: returns a bounded index of every entry (id, title, tags, byte size, line range) for " +
		"that scope. Call the no-id form at the START of work on a project (one bounded call, cheap) and after " +
		"memory_search to open one hit; skip it only when the task is a single self-contained question. " +
		"Read-only; `.seelex` is excluded from the workspace read tools, so this is the bounded reader for it."
}

func searchDescription() string {
	return "Search long-term memory across project, global, or dot scope (dot is isolated to Dot sessions). " +
		"Supports both lexical search (query: ASCII words + CJK bigrams — the same tokenizer the related-memory " +
		"block uses) and 2-adic bitmap range/filtered search via line_from/line_to (closed logical line range), " +
		"contains (or query fallback), kind (fact|decision|preference|gotcha|pointer), and source_kind " +
		"(session|l1_promotion|dot_chat|managed_worker). Returns the top hits with a short snippet; call " +
		"memory_read with a hit's id or line_from/line_to for the full text."
}

func deleteDescription() string {
	return "Retire one long-term memory entry (in project, global, or dot scope) by appending a remove row " +
		"(the ledger keeps the history; nothing is physically deleted). Use it when a recorded fact became wrong " +
		"or obsolete — e.g. a path moved, a rule was lifted, a decision was reversed — instead of writing a " +
		"contradicting entry: two entries disagreeing with each other is how a memory store starts lying. " +
		"The retired row stays auditable."
}

// auditFields 把回执填成模型面 JSON 的公共部分。
func applyReceiptJSON(receipt storememory.Receipt) map[string]interface{} {
	return map[string]interface{}{
		"scope":    receipt.Scope,
		"id":       receipt.ID,
		"action":   receipt.Action,
		"seq":      receipt.Seq,
		"entries":  receipt.Entries,
		"bytes":    receipt.Bytes,
		"ledger":   receipt.Ledger,
		"markdown": receipt.Markdown,
	}
}

// WriteHandler 返回 memory_write 的 handler。
func WriteHandler(port Port) func(context.Context, string) (string, error) {
	return func(ctx context.Context, argsJSON string) (string, error) {
		var input struct {
			Scope  string   `json:"scope"`
			ID     string   `json:"id"`
			Title  string   `json:"title"`
			Body   string   `json:"body"`
			Tags   []string `json:"tags"`
			Source string   `json:"source"`
			Action string   `json:"action"`
		}
		if err := decodeArgs(ToolWrite, argsJSON, &input); err != nil {
			return "", err
		}
		resolvedScope, _, err := ResolveMemoryScope(ctx, input.Scope)
		if err != nil {
			return "", fmt.Errorf("%s: %w", ToolWrite, err)
		}
		action := strings.TrimSpace(input.Action)
		if action == "" {
			action = storememory.ActionAdd
		}
		receipt, err := port.Apply(ctx, storememory.Change{
			Scope: resolvedScope, ID: input.ID, Action: action,
			Title: input.Title, Body: input.Body, Tags: input.Tags, Source: input.Source,
		})
		if err != nil {
			return "", fmt.Errorf("%s: %w", ToolWrite, err)
		}
		return encodeResult(applyReceiptJSON(receipt))
	}
}

// DeleteHandler 返回 memory_delete 的 handler。
func DeleteHandler(port Port) func(context.Context, string) (string, error) {
	return func(ctx context.Context, argsJSON string) (string, error) {
		var input struct {
			Scope  string `json:"scope"`
			ID     string `json:"id"`
			Source string `json:"source"`
		}
		if err := decodeArgs(ToolDelete, argsJSON, &input); err != nil {
			return "", err
		}
		resolvedScope, _, err := ResolveMemoryScope(ctx, input.Scope)
		if err != nil {
			return "", fmt.Errorf("%s: %w", ToolDelete, err)
		}
		receipt, err := port.Apply(ctx, storememory.Change{
			Scope: resolvedScope, ID: input.ID, Action: storememory.ActionRemove, Source: input.Source,
		})
		if err != nil {
			return "", fmt.Errorf("%s: %w", ToolDelete, err)
		}
		return encodeResult(applyReceiptJSON(receipt))
	}
}

// ReadHandler 返回 memory_read 的 handler（有 id 读单条全文；带 line_from/line_to 读区间；否则回有界索引）。
func ReadHandler(port Port) func(context.Context, string) (string, error) {
	return func(ctx context.Context, argsJSON string) (string, error) {
		var input struct {
			Scope    string `json:"scope"`
			ID       string `json:"id"`
			LineFrom uint64 `json:"line_from"`
			LineTo   uint64 `json:"line_to"`
			Limit    int    `json:"limit"`
		}
		if err := decodeArgs(ToolRead, argsJSON, &input); err != nil {
			return "", err
		}
		resolvedScope, _, err := ResolveMemoryScope(ctx, input.Scope)
		if err != nil {
			return "", fmt.Errorf("%s: %w", ToolRead, err)
		}
		state, err := port.Load(ctx, resolvedScope)
		if err != nil {
			return "", fmt.Errorf("%s: %w", ToolRead, err)
		}
		if id := strings.TrimSpace(input.ID); id != "" {
			normalized, err := storememory.NormalizeID(id)
			if err != nil {
				return "", fmt.Errorf("%s: %w", ToolRead, err)
			}
			for _, entry := range state.Entries {
				if entry.ID != normalized {
					continue
				}
				payload := map[string]interface{}{
					"scope":  state.Scope,
					"id":     entry.ID,
					"title":  entry.Title,
					"tags":   entry.Tags,
					"body":   entry.Body,
					"source": entry.Source,
					"seq":    entry.Seq,
					"bytes":  len(entry.Body),
				}
				if entry.LineFrom > 0 || entry.LineTo > 0 {
					payload["line_from"] = entry.LineFrom
					payload["line_to"] = entry.LineTo
				}
				if entry.Kind != "" {
					payload["kind"] = entry.Kind
				}
				if entry.SourceKind != "" {
					payload["source_kind"] = entry.SourceKind
				}
				return encodeResult(payload)
			}
			return "", fmt.Errorf("%s: %w: %s（%s 作用域，共 %d 条）",
				ToolRead, storememory.ErrNotFound, id, state.Scope, len(state.Entries))
		}
		limit := input.Limit
		if limit <= 0 {
			limit = DefaultReadLimit
		}
		if limit > MaxReadLimit {
			limit = MaxReadLimit
		}
		if input.LineFrom > 0 || input.LineTo > 0 {
			matched, err := storememory.ReadLineRangeFromState(state, input.LineFrom, input.LineTo)
			if err != nil {
				return "", fmt.Errorf("%s: %w", ToolRead, err)
			}
			rows := make([]map[string]interface{}, 0, len(matched))
			for index, entry := range matched {
				if index >= limit {
					break
				}
				rows = append(rows, map[string]interface{}{
					"id":          entry.ID,
					"title":       entry.Title,
					"tags":        entry.Tags,
					"body":        entry.Body,
					"line_from":   entry.LineFrom,
					"line_to":     entry.LineTo,
					"kind":        entry.Kind,
					"source_kind": entry.SourceKind,
					"bytes":       len(entry.Body),
				})
			}
			return encodeResult(map[string]interface{}{
				"scope":     state.Scope,
				"line_from": input.LineFrom,
				"line_to":   input.LineTo,
				"count":     len(matched),
				"returned":  len(rows),
				"truncated": len(rows) < len(matched),
				"entries":   rows,
			})
		}
		rows := make([]map[string]interface{}, 0, len(state.Entries))
		for index, entry := range state.Entries {
			if index >= limit {
				break
			}
			item := map[string]interface{}{
				"id":    entry.ID,
				"title": entry.Title,
				"tags":  entry.Tags,
				"bytes": len(entry.Body),
			}
			if entry.LineFrom > 0 || entry.LineTo > 0 {
				item["line_from"] = entry.LineFrom
				item["line_to"] = entry.LineTo
			}
			rows = append(rows, item)
		}
		return encodeResult(map[string]interface{}{
			"scope":     state.Scope,
			"count":     len(state.Entries),
			"returned":  len(rows),
			"truncated": len(rows) < len(state.Entries),
			"entries":   rows,
		})
	}
}

// SearchHandler 返回 memory_search 的 handler（支持传统词法检索与 2-adic 行号区间/分类过滤检索）。
func SearchHandler(port Port) func(context.Context, string) (string, error) {
	return func(ctx context.Context, argsJSON string) (string, error) {
		var input struct {
			Scope      string `json:"scope"`
			Query      string `json:"query"`
			LineFrom   uint64 `json:"line_from"`
			LineTo     uint64 `json:"line_to"`
			Contains   string `json:"contains"`
			Kind       string `json:"kind"`
			SourceKind string `json:"source_kind"`
			Limit      int    `json:"limit"`
		}
		if err := decodeArgs(ToolSearch, argsJSON, &input); err != nil {
			return "", err
		}
		resolvedScope, _, err := ResolveMemoryScope(ctx, input.Scope)
		if err != nil {
			return "", fmt.Errorf("%s: %w", ToolSearch, err)
		}
		state, err := port.Load(ctx, resolvedScope)
		if err != nil {
			return "", fmt.Errorf("%s: %w", ToolSearch, err)
		}

		useRangeSearch := input.LineFrom > 0 || input.LineTo > 0 ||
			strings.TrimSpace(input.Contains) != "" ||
			strings.TrimSpace(input.Kind) != "" ||
			strings.TrimSpace(input.SourceKind) != ""

		if useRangeSearch {
			limit := input.Limit
			if limit <= 0 {
				limit = storememory.DefaultSearchHits
			}
			if limit > storememory.MaxSearchHits {
				limit = storememory.MaxSearchHits
			}
			contains := strings.TrimSpace(input.Contains)
			if contains == "" {
				contains = strings.TrimSpace(input.Query)
			}
			q := dto.MemoryRangeQuery{
				LineFrom:   input.LineFrom,
				LineTo:     input.LineTo,
				Contains:   contains,
				Kind:       strings.TrimSpace(input.Kind),
				SourceKind: dto.MemorySourceKind(strings.TrimSpace(input.SourceKind)),
				Limit:      limit,
			}
			res, err := storememory.SearchInRangeState(state, q)
			if err != nil {
				return "", fmt.Errorf("%s: %w", ToolSearch, err)
			}
			rows := make([]map[string]interface{}, 0, len(res.Entries))
			for _, entry := range res.Entries {
				rows = append(rows, map[string]interface{}{
					"id":          entry.ID,
					"title":       entry.Title,
					"tags":        entry.Tags,
					"line_from":   entry.LineFrom,
					"line_to":     entry.LineTo,
					"kind":        entry.Kind,
					"source_kind": entry.SourceKind,
					"snippet":     storememory.Snippet(entry.Body, SnippetBytes),
				})
			}
			return encodeResult(map[string]interface{}{
				"scope":   state.Scope,
				"query":   contains,
				"count":   len(rows),
				"entries": len(state.Entries),
				"hits":    rows,
				"stats": map[string]interface{}{
					"blocks_total":    res.Stats.BlocksTotal,
					"blocks_pruned":   res.Stats.BlocksPruned,
					"entries_scanned": res.Stats.EntriesScanned,
				},
			})
		}

		hits, err := storememory.Search(state, input.Query, input.Limit)
		if err != nil {
			return "", fmt.Errorf("%s: %w", ToolSearch, err)
		}
		rows := make([]map[string]interface{}, 0, len(hits))
		for _, hit := range hits {
			rows = append(rows, map[string]interface{}{
				"id":      hit.ID,
				"title":   hit.Title,
				"tags":    hit.Tags,
				"score":   hit.Score,
				"snippet": storememory.Snippet(hit.Body, SnippetBytes),
			})
		}
		return encodeResult(map[string]interface{}{
			"scope":   state.Scope,
			"query":   strings.TrimSpace(input.Query),
			"count":   len(rows),
			"entries": len(state.Entries),
			"hits":    rows,
		})
	}
}

// decodeArgs 解析工具入参（空串显式报错，不做"当空对象"的宽容——
// 记忆写入缺参数时静默当成空改动，比报错更糟）。
func decodeArgs(tool, argsJSON string, target any) error {
	if strings.TrimSpace(argsJSON) == "" {
		return fmt.Errorf("%s: 参数不能为空", tool)
	}
	if err := json.Unmarshal([]byte(argsJSON), target); err != nil {
		return fmt.Errorf("%s: 参数不是合法 JSON: %w", tool, err)
	}
	return nil
}

// encodeResult 把回执编成工具结果正文。
func encodeResult(payload map[string]interface{}) (string, error) {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	return string(encoded), nil
}
