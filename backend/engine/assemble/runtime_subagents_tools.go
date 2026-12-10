package assemble

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/RedHuang-0622/Seele/jobs"
	"github.com/RedHuang-0622/seelex/backend/tool/fork"
)

// 子代理域按动词拆分的规范工具名（一个工具一个动词，权限按工具名分档）。
//
// 取代更早的单工具形态：派发合并壳与按 op 切换的管理单工具
// （观察/取回/终止/done）、subagent_message、subagent_accept、subagent_fail。
// 旧名保留为兼容面（行为不变），新名是模型应改用的唯一入口。
const (
	SubagentsDispatchToolName = "subagents_dispatch"
	SubagentsListToolName     = "subagents_list"
	SubagentsOutputToolName   = "subagents_output"
	SubagentsSendToolName     = "subagents_send"
	SubagentsSettleToolName   = "subagents_settle"
	SubagentsKillToolName     = "subagents_kill"
	SubagentsCloseToolName    = "subagents_close"
)

type subagentsDispatchItem struct {
	Name     string          `json:"name,omitempty"`
	ID       string          `json:"id,omitempty"`
	Role     string          `json:"role,omitempty"`
	Profile  string          `json:"profile,omitempty"`
	Prompt   string          `json:"prompt,omitempty"`
	Goal     string          `json:"goal,omitempty"`
	Item     string          `json:"item,omitempty"`
	Worktree bool            `json:"worktree,omitempty"`
	MaxLoops int             `json:"max_loops,omitempty"`
	Context  json.RawMessage `json:"context,omitempty"`
}

type subagentsDispatchInput struct {
	Subagents      []subagentsDispatchItem `json:"subagents"`
	MaxConcurrency int                     `json:"max_concurrency,omitempty"`
	TimeoutSec     int                     `json:"timeout_sec,omitempty"`
}

type subagentsListInput struct {
	State string `json:"state,omitempty"`
}

type subagentsOutputInput struct {
	Handle   string `json:"handle"`
	MaxBytes int    `json:"max_bytes,omitempty"`
	Consume  bool   `json:"consume,omitempty"`
}

type subagentsSendInput struct {
	Role    string `json:"role"`
	Item    string `json:"item"`
	Message string `json:"message"`
	WaitMS  int    `json:"wait_ms,omitempty"`
}

type subagentsSettleInput struct {
	Handle  string `json:"handle,omitempty"`
	Item    string `json:"item,omitempty"`
	Outcome string `json:"outcome,omitempty"`
	Note    string `json:"note,omitempty"`
}

type subagentsHandleInput struct {
	Handle string `json:"handle"`
}

func (r *Runtime) registerSubagentsTools() {
	r.RegisterTool(SubagentsDispatchToolName, subagentsDispatchDescription(), subagentsDispatchSchema(), r.subagentsDispatchHandler)
	r.RegisterTool(SubagentsListToolName, subagentsListDescription(), subagentsListSchema(), r.subagentsListHandler)
	r.RegisterTool(SubagentsOutputToolName, subagentsOutputDescription(), subagentsOutputSchema(), r.subagentsOutputHandler)
	r.RegisterTool(SubagentsSendToolName, subagentsSendDescription(), subagentsSendSchema(), r.subagentsSendHandler)
	r.RegisterTool(SubagentsSettleToolName, subagentsSettleDescription(), subagentsSettleSchema(), r.subagentsSettleHandler)
	r.RegisterTool(SubagentsKillToolName, subagentsKillDescription(), subagentsKillSchema(), r.subagentsKillHandler)
	r.RegisterTool(SubagentsCloseToolName, subagentsCloseDescription(), subagentsCloseSchema(), r.subagentsCloseHandler)
}

// runSubagentManage 复用子代理管理的同一套执行体（bs-* 与 bteam-* 都走它），
// 让新动词只是旧能力的一层命名，不复制第二份状态机。
func (r *Runtime) runSubagentManage(ctx context.Context, input subagentManageInput) (string, error) {
	raw, err := json.Marshal(input)
	if err != nil {
		return "", err
	}
	r.teamworkMu.Lock()
	teamMgr := r.teamworkJobs
	r.teamworkMu.Unlock()
	var asyncJobs subagentAsyncJobPort
	if r.scopedTools != nil {
		asyncJobs = r.scopedTools
	}
	return executeSubagentManage(ctx, teamMgr, asyncJobs, r.subagentManageHooks(), string(raw))
}

func (r *Runtime) subagentsDispatchHandler(ctx context.Context, argsJSON string) (string, error) {
	var input subagentsDispatchInput
	if err := json.Unmarshal([]byte(argsJSON), &input); err != nil {
		return "", fmt.Errorf("%s: invalid args: %w", SubagentsDispatchToolName, err)
	}
	if len(input.Subagents) == 0 {
		return "", fmt.Errorf("E_EMPTY_BATCH: %s: at least one subagent is required", SubagentsDispatchToolName)
	}
	seen := make(map[string]struct{}, len(input.Subagents))
	hasItem := false
	for index := range input.Subagents {
		spec := &input.Subagents[index]
		// 兼容两种入参写法：name（新面）与 id（fork 契约里的稳定标识）。
		// 先取显式标识，再退到按 prompt 哈希生成；两者都空才是真正的空派发。
		if strings.TrimSpace(spec.Name) == "" {
			spec.Name = strings.TrimSpace(spec.ID)
		}
		if strings.TrimSpace(spec.Name) == "" {
			spec.Name = derivedSubagentName(spec.Prompt)
		}
		if strings.TrimSpace(spec.Name) == "" {
			return "", fmt.Errorf("E_EMPTY_BATCH: %s: subagent #%d has neither name nor prompt", SubagentsDispatchToolName, index)
		}
		if _, dup := seen[spec.Name]; dup {
			return "", fmt.Errorf("E_DUP_NAME: %s: duplicate subagent name %q", SubagentsDispatchToolName, spec.Name)
		}
		seen[spec.Name] = struct{}{}
		if strings.TrimSpace(spec.Item) != "" {
			hasItem = true
		}
	}
	if hasItem {
		if len(input.Subagents) != 1 {
			return "", fmt.Errorf("%s: item-bound dispatch accepts exactly one subagent per call", SubagentsDispatchToolName)
		}
		spec := input.Subagents[0]
		payload, err := json.Marshal(map[string]any{
			"role": spec.Role,
			"item": spec.Item,
			"goal": firstNonEmpty(spec.Prompt, spec.Goal),
		})
		if err != nil {
			return "", err
		}
		return r.teamDispatchHandler(ctx, string(payload))
	}
	payload, err := translateSubagentsDispatch(input)
	if err != nil {
		return "", err
	}
	return r.forkSubagentsHandler(ctx, payload)
}

// translateSubagentsDispatch 把按动词拆分的入参映射成 fork 域的同一形状：
// name→id、role→profile、prompt→goal；context 非空时并入 goal，避免静默丢信息。
func translateSubagentsDispatch(input subagentsDispatchInput) (string, error) {
	out := fork.Input{MaxConcurrency: input.MaxConcurrency, TimeoutSec: input.TimeoutSec}
	out.Subagents = make([]fork.SubagentSpec, 0, len(input.Subagents))
	for _, spec := range input.Subagents {
		goal := firstNonEmpty(spec.Prompt, spec.Goal)
		if len(spec.Context) > 0 && string(spec.Context) != "null" && string(spec.Context) != "{}" {
			goal = goal + "\n\nContext:\n" + string(spec.Context)
		}
		out.Subagents = append(out.Subagents, fork.SubagentSpec{
			ID:       firstNonEmpty(spec.Name, spec.ID),
			Profile:  firstNonEmpty(spec.Role, spec.Profile),
			Goal:     goal,
			MaxLoops: spec.MaxLoops,
			Worktree: spec.Worktree,
		})
	}
	encoded, err := json.Marshal(out)
	if err != nil {
		return "", err
	}
	return string(encoded), nil
}

func derivedSubagentName(prompt string) string {
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(prompt))
	return "subagent-" + hex.EncodeToString(sum[:])[:8]
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func (r *Runtime) subagentsListHandler(ctx context.Context, argsJSON string) (string, error) {
	var input subagentsListInput
	if strings.TrimSpace(argsJSON) != "" {
		if err := json.Unmarshal([]byte(argsJSON), &input); err != nil {
			return "", fmt.Errorf("%s: invalid args: %w", SubagentsListToolName, err)
		}
	}
	encoded, err := r.runSubagentManage(ctx, subagentManageInput{Op: "observe"})
	if err != nil {
		return "", err
	}
	state := strings.ToLower(strings.TrimSpace(input.State))
	if state == "" {
		return encoded, nil
	}
	var resp subagentManageResponse
	if err := json.Unmarshal([]byte(encoded), &resp); err != nil {
		return "", err
	}
	filtered := make([]jobs.Record, 0, len(resp.Jobs))
	for _, record := range resp.Jobs {
		if strings.EqualFold(string(record.State), state) {
			filtered = append(filtered, record)
		}
	}
	resp.Jobs = filtered
	resp.Count = len(filtered)
	again, err := json.Marshal(resp)
	if err != nil {
		return "", err
	}
	return string(again), nil
}

func (r *Runtime) subagentsOutputHandler(ctx context.Context, argsJSON string) (string, error) {
	var input subagentsOutputInput
	if err := json.Unmarshal([]byte(argsJSON), &input); err != nil {
		return "", fmt.Errorf("%s: invalid args: %w", SubagentsOutputToolName, err)
	}
	if strings.TrimSpace(input.Handle) == "" {
		return "", fmt.Errorf("%s: handle is required", SubagentsOutputToolName)
	}
	// consume 是两个 op 的开关，不是一个装饰参数：false（缺省）= 非消费读（不动游标、
	// 终态不销项，连读两次内容一致）；true = 提交这次增量（推进游标，终态随即销项）。
	op := "peek"
	if input.Consume {
		op = "fetch"
	}
	return r.runSubagentManage(ctx, subagentManageInput{
		Op:       op,
		Handle:   input.Handle,
		MaxBytes: input.MaxBytes,
	})
}

func (r *Runtime) subagentsSendHandler(ctx context.Context, argsJSON string) (string, error) {
	var input subagentsSendInput
	if err := json.Unmarshal([]byte(argsJSON), &input); err != nil {
		return "", fmt.Errorf("%s: invalid args: %w", SubagentsSendToolName, err)
	}
	if strings.TrimSpace(input.Role) == "" || strings.TrimSpace(input.Item) == "" {
		return "", fmt.Errorf("%s: role and item are required", SubagentsSendToolName)
	}
	payload, err := json.Marshal(map[string]any{
		"role":    input.Role,
		"item":    input.Item,
		"message": input.Message,
		"wait_ms": input.WaitMS,
	})
	if err != nil {
		return "", err
	}
	return r.teamMessageHandler(ctx, string(payload))
}

func (r *Runtime) subagentsSettleHandler(ctx context.Context, argsJSON string) (string, error) {
	var input subagentsSettleInput
	if err := json.Unmarshal([]byte(argsJSON), &input); err != nil {
		return "", fmt.Errorf("%s: invalid args: %w", SubagentsSettleToolName, err)
	}
	outcome := strings.ToLower(strings.TrimSpace(input.Outcome))
	if outcome == "" {
		outcome = "accept"
	}
	if item := strings.TrimSpace(input.Item); item != "" {
		payload, err := json.Marshal(map[string]any{"item": item, "note": input.Note})
		if err != nil {
			return "", err
		}
		switch outcome {
		case "accept":
			return r.teamAcceptHandler(ctx, string(payload))
		case "fail":
			return r.teamFailHandler(ctx, string(payload))
		default:
			return "", fmt.Errorf("%s: unknown outcome %q (accept | fail)", SubagentsSettleToolName, input.Outcome)
		}
	}
	handle := strings.TrimSpace(input.Handle)
	if handle == "" {
		return "", fmt.Errorf("%s: handle or item is required", SubagentsSettleToolName)
	}
	return r.runSubagentManage(ctx, subagentManageInput{Op: "done", Handle: handle})
}

func (r *Runtime) subagentsKillHandler(ctx context.Context, argsJSON string) (string, error) {
	var input subagentsHandleInput
	if err := json.Unmarshal([]byte(argsJSON), &input); err != nil {
		return "", fmt.Errorf("%s: invalid args: %w", SubagentsKillToolName, err)
	}
	if strings.TrimSpace(input.Handle) == "" {
		return "", fmt.Errorf("%s: handle is required", SubagentsKillToolName)
	}
	return r.runSubagentManage(ctx, subagentManageInput{Op: "kill", Handle: input.Handle})
}

func (r *Runtime) subagentsCloseHandler(ctx context.Context, argsJSON string) (string, error) {
	var input subagentsHandleInput
	if err := json.Unmarshal([]byte(argsJSON), &input); err != nil {
		return "", fmt.Errorf("%s: invalid args: %w", SubagentsCloseToolName, err)
	}
	if strings.TrimSpace(input.Handle) == "" {
		return "", fmt.Errorf("%s: handle is required", SubagentsCloseToolName)
	}
	return r.runSubagentManage(ctx, subagentManageInput{Op: "close", Handle: input.Handle})
}

func subagentsDispatchSchema() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"subagents": map[string]interface{}{
				"type":        "array",
				"description": "Subagent specs; length 1 is a single dispatch. Batch names must be unique.",
				"items": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"name":      map[string]interface{}{"type": "string", "description": "稳定 id（批内唯一）；缺省按 prompt 哈希生成"},
						"role":      map[string]interface{}{"type": "string", "description": "执行角色/档案（受角色列表约束）"},
						"prompt":    map[string]interface{}{"type": "string", "description": "自然语言达成目标（非空）"},
						"context":   map[string]interface{}{"type": "object", "description": "可选上下文（files/notes/session）；并入 goal 交给子代理"},
						"item":      map[string]interface{}{"type": "string", "description": "可选 Work Item id；给了就按工作项派发（每次一条）"},
						"worktree":  map[string]interface{}{"type": "boolean", "description": "true = 为该子代理真建 git worktree（需 config/seele.yaml 的 subagents.worktree.enabled）"},
						"max_loops": map[string]interface{}{"type": "integer", "minimum": 1, "description": "该子代理自己的循环上限（可选）"},
					},
					"required": []string{"prompt"},
				},
			},
			"max_concurrency": map[string]interface{}{"type": "integer", "minimum": 1},
			"timeout_sec":     map[string]interface{}{"type": "integer", "minimum": 1},
		},
		"required": []string{"subagents"},
	}
}

func subagentsListSchema() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"state": map[string]interface{}{"type": "string", "description": "可选状态过滤（running/settled/closed/interrupted 等）"},
		},
	}
}

func subagentsOutputSchema() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"handle":    map[string]interface{}{"type": "string", "description": "子代理作业句柄（bs-* 或 bteam-*）"},
			"max_bytes": map[string]interface{}{"type": "integer", "description": "可选最大读取字节数"},
			"consume":   map[string]interface{}{"type": "boolean", "description": "false/缺省 = 非消费读（游标不动、终态不销项，重复读内容一致）；true = 提交这次增量（推进游标）"},
		},
		"required": []string{"handle"},
	}
}

func subagentsSendSchema() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"role":    map[string]interface{}{"type": "string"},
			"item":    map[string]interface{}{"type": "string", "description": "Work Item id（子代理 id 反查）"},
			"message": map[string]interface{}{"type": "string"},
			"wait_ms": map[string]interface{}{"type": "integer", "minimum": 1},
		},
		"required": []string{"role", "item", "message"},
	}
}

func subagentsSettleSchema() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"handle":  map[string]interface{}{"type": "string", "description": "子代理作业句柄（无 item 时用于结清作业，不删档）"},
			"item":    map[string]interface{}{"type": "string", "description": "Work Item id（给了就按 outcome 验收/判失败）"},
			"outcome": map[string]interface{}{"type": "string", "description": "accept | fail（缺省 accept）"},
			"note":    map[string]interface{}{"type": "string"},
		},
	}
}

func subagentsKillSchema() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"handle": map[string]interface{}{"type": "string"},
		},
		"required": []string{"handle"},
	}
}

func subagentsCloseSchema() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"handle": map[string]interface{}{"type": "string", "description": "唯一销项途径：running 先 kill，再结清并归档记录（不删除正文）"},
		},
		"required": []string{"handle"},
	}
}

func subagentsDispatchDescription() string {
	return "Dispatch N subagents in parallel as background jobs; length 1 is a single dispatch. " +
		"Returns an acceptance receipt per subagent and never waits. " +
		"Pass item to bind a Work Item (one per call) instead of ad-hoc dispatch. " +
		"worktree=true requires config/seele.yaml subagents.worktree.enabled, otherwise E_WORKTREE_NOT_PERMITTED."
}

func subagentsListDescription() string {
	return "List this session's subagent jobs (bs-* and bteam-*) as one read-only table; never waits and never consumes output. " +
		"Use state to filter (e.g. interrupted to find re-dispatchable work)."
}

func subagentsOutputDescription() string {
	return "Read a subagent job's not-yet-delivered output delta (bs-* or bteam-*). Non-blocking; never waits. " +
		"Default (consume=false) is a non-consuming read: the cursor does not move and a terminal job is not retired, so reading twice returns the same bytes. " +
		"Pass consume=true to commit the delta (advance the cursor; a terminal job is then retired)."
}

func subagentsSendDescription() string {
	return "Append one chat turn to a Work Item subagent (role + item). Bounded wait; does not settle or change status."
}

func subagentsSettleDescription() string {
	return "Settle a subagent: with item, outcome=accept|fail writes the Work Item verdict; with handle only, it settles the job (record stays readable)."
}

func subagentsKillDescription() string {
	return "Terminate a subagent execution; produced output stays readable. Idempotent."
}

func subagentsCloseDescription() string {
	return "Close a subagent lifecycle: kill if running, settle, archive the record read-only, and release its worktree. The only archival path."
}
