package assemble

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/RedHuang-0622/Seele/jobs"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

// SubagentManageToolName 是团队/子代理作业表（bteam-*）的唯一管理工具名。
// 由旧名 jobs_manage 升级而来：移除阻塞 wait_ms 语义，明确后台 board 注册、
// 终态自动回填，以及「审查期保留上下文 → 验收通过后再 GC 内存与磁盘资源」的二阶段状态。
const SubagentManageToolName = "subagent_manage"

type subagentManageInput struct {
	Op       string `json:"op"`
	Handle   string `json:"handle,omitempty"`
	MaxBytes int    `json:"max_bytes,omitempty"`
}

type subagentManageResponse struct {
	Op          string        `json:"op"`
	Handle      string        `json:"handle,omitempty"`
	Kind        string        `json:"kind,omitempty"`
	State       string        `json:"state,omitempty"`
	ExitCode    int           `json:"exit_code,omitempty"`
	Session     string        `json:"session,omitempty"`
	Subject     string        `json:"subject,omitempty"`
	Node        string        `json:"node,omitempty"`
	Batch       string        `json:"batch,omitempty"`
	Description string        `json:"description,omitempty"`
	Bytes       int64         `json:"bytes,omitempty"`
	Lines       int           `json:"lines,omitempty"`
	Cursor      int64         `json:"cursor,omitempty"`
	Truncated   bool          `json:"truncated,omitempty"`
	Degraded    bool          `json:"degraded,omitempty"`
	Repeated    bool          `json:"repeated,omitempty"`
	Summary     string        `json:"summary,omitempty"`
	Output      string        `json:"output,omitempty"`
	Count       int           `json:"count,omitempty"`
	Jobs        []jobs.Record `json:"jobs,omitempty"`
	Hint        string        `json:"hint,omitempty"`
}

func subagentManageSchema() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"op": map[string]interface{}{
				"type":        "string",
				"description": "observe | fetch | kill | done (all strictly non-blocking)",
			},
			"handle": map[string]interface{}{
				"type":        "string",
				"description": "Subagent/teamwork job handle (bteam-*). Omit only for op=observe to list all subagent jobs in this session.",
			},
			"max_bytes": map[string]interface{}{
				"type":        "integer",
				"description": "Optional max bytes to read for op=fetch.",
			},
		},
		"required": []string{"op"},
	}
}

func subagentManageDescription() string {
	return "Manage background subagent/teamwork jobs (bteam-* handles dispatched via subagent_dispatch) registered on the board. " +
		"All operations are strictly non-blocking and never wait: end your turn after dispatching and the board will automatically backfill terminal results. " +
		"Two-stage subagent lifecycle: after a subagent finishes, it enters the review stage where its context (session, evidence, worktree) is preserved for inspection via subagent_context or subagent_manage(op=fetch); " +
		"once approved via subagent_accept (or retired via goal_close / op=done), its context memory and disk resources are garbage-collected. " +
		"Use bg_job_manage (not subagent_manage) for shell/read/fork background handles (bt-* / bs-*)."
}

func (r *Runtime) registerSubagentManageTool(manager jobs.Manager) {
	if r == nil || manager == nil {
		return
	}
	r.RegisterTool(
		SubagentManageToolName,
		subagentManageDescription(),
		subagentManageSchema(),
		func(ctx context.Context, argsJSON string) (string, error) {
			return executeSubagentManage(ctx, manager, argsJSON)
		},
	)
}

func executeSubagentManage(ctx context.Context, manager jobs.Manager, argsJSON string) (string, error) {
	var input subagentManageInput
	if err := json.Unmarshal([]byte(argsJSON), &input); err != nil {
		return "", fmt.Errorf("%s: invalid args: %w", SubagentManageToolName, err)
	}
	handleStr := strings.TrimSpace(input.Handle)
	if handleStr != "" {
		if ns, known := dto.JobNamespaceOf(handleStr); known && ns != dto.JobNamespaceTeamwork {
			return "", fmt.Errorf("%s: handle %q does not belong to subagent table (%s-*/%s-* handles belong to bg_job_manage; %s only manages %s-* subagent jobs)",
				SubagentManageToolName, handleStr, dto.JobNamespaceToolJob, dto.JobNamespaceSubagent, SubagentManageToolName, dto.JobNamespaceTeamwork)
		}
	}
	handle := jobs.Handle(handleStr)
	op := strings.ToLower(strings.TrimSpace(input.Op))
	switch op {
	case "observe":
		if handle == "" {
			records := manager.Snapshot(manager.ScopeOf(ctx))
			return encodeSubagentManageResponse(subagentManageResponse{
				Op: "observe", Jobs: records, Count: len(records),
				Hint: "以上是本会话在册子代理作业的只读状态（非阻塞、不消费游标）。审查产出请用 subagent_context 或 subagent_manage(op=fetch, handle)。",
			})
		}
		record, ok := manager.Observe(handle)
		if !ok {
			return "", fmt.Errorf("%s: 未知句柄 %q（可能已验收 GC 或驱逐）", SubagentManageToolName, handle)
		}
		return encodeSubagentManageResponse(subagentResponseForRecord("observe", record))
	case "fetch":
		if handle == "" {
			return "", fmt.Errorf("%s: op=fetch requires handle", SubagentManageToolName)
		}
		// 严格非阻塞：WaitMS 恒为 -1，绝不阻塞等待。
		chunk, record, err := manager.Fetch(ctx, handle, jobs.FetchBudget{WaitMS: -1, MaxBytes: input.MaxBytes})
		if err != nil {
			return "", fmt.Errorf("%s: %w", SubagentManageToolName, err)
		}
		resp := subagentResponseForRecord("fetch", record)
		resp.Output = chunk
		resp.Count = len(chunk)
		if record.State == "running" {
			resp.Hint = "子代理仍在后台 board 运行：以上为当前增量（非阻塞）。切勿 sleep 轮询；可结束本轮等待自动回填。"
		} else {
			resp.Hint = "子代理已到达终态并进入审查阶段（上下文仍保留供审查）；确认通过后请调用 subagent_accept 验收并触发上下文资源 GC。"
		}
		return encodeSubagentManageResponse(resp)
	case "kill":
		if handle == "" {
			return "", fmt.Errorf("%s: op=kill requires handle", SubagentManageToolName)
		}
		if err := manager.Kill(ctx, handle); err != nil {
			return "", fmt.Errorf("%s: %w", SubagentManageToolName, err)
		}
		resp := subagentManageResponse{Op: "kill", Handle: string(handle), Hint: "已终止子代理执行；已产出内容保留供审查。"}
		if record, ok := manager.Observe(handle); ok {
			resp = subagentResponseForRecord("kill", record)
			resp.Hint = "已终止子代理执行；已产出内容保留供审查。"
		}
		return encodeSubagentManageResponse(resp)
	case "done":
		if handle == "" {
			return "", fmt.Errorf("%s: op=done requires handle", SubagentManageToolName)
		}
		if err := manager.Done(ctx, handle); err != nil {
			return "", fmt.Errorf("%s: %w", SubagentManageToolName, err)
		}
		return encodeSubagentManageResponse(subagentManageResponse{
			Op: "done", Handle: string(handle),
			Hint: "子代理作业已结清销项。",
		})
	case "":
		return "", fmt.Errorf("%s: op is required (observe | fetch | kill | done)", SubagentManageToolName)
	default:
		return "", fmt.Errorf("%s: unknown op %q (observe | fetch | kill | done)", SubagentManageToolName, input.Op)
	}
}

func subagentResponseForRecord(op string, record jobs.Record) subagentManageResponse {
	return subagentManageResponse{
		Op:          op,
		Handle:      string(record.Handle),
		Kind:        string(record.Kind),
		State:       string(record.State),
		ExitCode:    record.ExitCode,
		Session:     record.Scope.Session,
		Subject:     record.Scope.Subject,
		Node:        record.Node,
		Batch:       record.Batch,
		Description: record.Description,
		Bytes:       record.Bytes,
		Lines:       record.Lines,
		Cursor:      record.Cursor,
		Truncated:   record.Truncated,
		Degraded:    record.Degraded,
		Repeated:    record.Repeated,
		Summary:     record.Summary,
	}
}

func encodeSubagentManageResponse(resp subagentManageResponse) (string, error) {
	encoded, err := json.Marshal(resp)
	if err != nil {
		return "", fmt.Errorf("%s: marshal response: %w", SubagentManageToolName, err)
	}
	return string(encoded), nil
}
