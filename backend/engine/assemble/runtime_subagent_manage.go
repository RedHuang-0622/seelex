package assemble

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/RedHuang-0622/Seele/jobs"
	toolreg "github.com/RedHuang-0622/seelex/backend/tool/registry"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

// SubagentManageToolName 是全部子代理作业（bteam-* 与 bs-*）的唯一管理工具名。
// 由旧名 jobs_manage 升级而来：移除阻塞 wait_ms 语义，明确后台 board 注册、
// 终态自动回填，以及「审查期保留上下文 → 验收通过后再 GC 内存与磁盘资源」的二阶段状态。
const SubagentManageToolName = "subagent_manage"

// subagentAsyncJobPort 是 subagent_manage 消费 router 子代理作业面（bs-*）的窄端口。
type subagentAsyncJobPort interface {
	SubagentJobSnapshot(ctx context.Context) []toolreg.AsyncRunInfo
	ObserveSubagentJob(ctx context.Context, handle string) (toolreg.AsyncRunInfo, bool, error)
	FetchSubagentJob(ctx context.Context, handle string, maxBytes int) (string, toolreg.AsyncRunInfo, error)
	KillSubagentJob(ctx context.Context, handle string) (toolreg.AsyncRunInfo, error)
	DoneSubagentJob(ctx context.Context, handle string) error
}

var _ subagentAsyncJobPort = (*toolreg.Router)(nil)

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
				"description": "Subagent job handle (bteam-* or bs-*). Omit only for op=observe to list all subagent jobs in this session.",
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
	return "Manage all background subagent jobs (bteam-* handles dispatched via subagent_dispatch and bs-* handles dispatched via fork_subagents) registered on the board. " +
		"All operations are strictly non-blocking and never wait: end your turn after dispatching and the board will automatically backfill terminal results. " +
		"Two-stage subagent lifecycle: after a subagent finishes, it enters the review stage where its context (session, evidence, worktree) is preserved for inspection via subagent_context or subagent_manage(op=fetch); " +
		"once approved via subagent_accept (or retired via goal_close / op=done), its context memory and disk resources are garbage-collected. " +
		"Use bg_job_manage (not subagent_manage) for shell/read background tool handles (bt-*)."
}

func (r *Runtime) registerSubagentManageTool(manager jobs.Manager) {
	if r == nil || (manager == nil && r.scopedTools == nil) {
		return
	}
	r.RegisterTool(
		SubagentManageToolName,
		subagentManageDescription(),
		subagentManageSchema(),
		func(ctx context.Context, argsJSON string) (string, error) {
			teamMgr := manager
			if teamMgr == nil {
				r.teamworkMu.Lock()
				teamMgr = r.teamworkJobs
				r.teamworkMu.Unlock()
			}
			var asyncJobs subagentAsyncJobPort
			if r.scopedTools != nil {
				asyncJobs = r.scopedTools
			}
			return executeSubagentManage(ctx, teamMgr, asyncJobs, argsJSON)
		},
	)
}

func executeSubagentManage(ctx context.Context, manager jobs.Manager, asyncJobs subagentAsyncJobPort, argsJSON string) (string, error) {
	var input subagentManageInput
	if err := json.Unmarshal([]byte(argsJSON), &input); err != nil {
		return "", fmt.Errorf("%s: invalid args: %w", SubagentManageToolName, err)
	}
	handleStr := strings.TrimSpace(input.Handle)
	ns, knownNS := dto.JobNamespaceOf(handleStr)
	if handleStr != "" && knownNS && ns == dto.JobNamespaceToolJob {
		return "", fmt.Errorf("%s: handle %q does not belong to subagent table (%s-* handles belong to bg_job_manage; %s manages %s-* and %s-* subagent jobs)",
			SubagentManageToolName, handleStr, dto.JobNamespaceToolJob, SubagentManageToolName, dto.JobNamespaceTeamwork, dto.JobNamespaceSubagent)
	}
	op := strings.ToLower(strings.TrimSpace(input.Op))
	if op == "" {
		return "", fmt.Errorf("%s: op is required (observe | fetch | kill | done)", SubagentManageToolName)
	}
	switch op {
	case "observe", "fetch", "kill", "done":
	default:
		return "", fmt.Errorf("%s: unknown op %q (observe | fetch | kill | done)", SubagentManageToolName, input.Op)
	}

	// op=observe 无句柄：合并列出本会话全部 bteam-* 与 bs-* 子代理。
	if op == "observe" && handleStr == "" {
		var records []jobs.Record
		if manager != nil {
			records = append(records, manager.Snapshot(manager.ScopeOf(ctx))...)
		}
		if asyncJobs != nil {
			for _, info := range asyncJobs.SubagentJobSnapshot(ctx) {
				records = append(records, asyncInfoToJobRecord(info))
			}
		}
		return encodeSubagentManageResponse(subagentManageResponse{
			Op: "observe", Jobs: records, Count: len(records),
			Hint: "以上是本会话在册子代理作业（含 bteam-* 与 bs-*）的只读状态（非阻塞、不消费游标）。审查产出请用 subagent_context 或 subagent_manage(op=fetch, handle)。",
		})
	}

	// bs-* 句柄路由到 router 子代理作业面。
	if handleStr != "" && knownNS && ns == dto.JobNamespaceSubagent {
		return executeForkSubagentManage(ctx, asyncJobs, op, handleStr, input.MaxBytes)
	}

	if manager == nil {
		return "", fmt.Errorf("%s: teamwork subagent job table is unavailable for handle %q", SubagentManageToolName, handleStr)
	}
	handle := jobs.Handle(handleStr)
	switch op {
	case "observe":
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
	default:
		return "", fmt.Errorf("%s: unknown op %q (observe | fetch | kill | done)", SubagentManageToolName, input.Op)
	}
}

func executeForkSubagentManage(ctx context.Context, asyncJobs subagentAsyncJobPort, op, handle string, maxBytes int) (string, error) {
	if asyncJobs == nil {
		return "", fmt.Errorf("%s: fork subagent job table is unavailable for handle %q", SubagentManageToolName, handle)
	}
	switch op {
	case "observe":
		info, ok, err := asyncJobs.ObserveSubagentJob(ctx, handle)
		if err != nil {
			return "", fmt.Errorf("%s: %w", SubagentManageToolName, err)
		}
		if !ok {
			return "", fmt.Errorf("%s: 未知句柄 %q（可能已销项或驱逐）", SubagentManageToolName, handle)
		}
		return encodeSubagentManageResponse(subagentResponseForRecord("observe", asyncInfoToJobRecord(info)))
	case "fetch":
		output, info, err := asyncJobs.FetchSubagentJob(ctx, handle, maxBytes)
		if err != nil {
			return "", fmt.Errorf("%s: %w", SubagentManageToolName, err)
		}
		resp := subagentResponseForRecord("fetch", asyncInfoToJobRecord(info))
		resp.Output = output
		resp.Count = len(output)
		if info.State == dto.AsyncStateRunning {
			resp.Hint = "子代理仍在后台 board 运行：以上为当前增量（非阻塞）。切勿 sleep 轮询；可结束本轮等待自动回填。"
		} else {
			resp.Hint = "子代理已到达终态并取回产出；如尚未结清可调用 subagent_manage(op=done, handle) 销项。"
		}
		return encodeSubagentManageResponse(resp)
	case "kill":
		info, err := asyncJobs.KillSubagentJob(ctx, handle)
		if err != nil {
			return "", fmt.Errorf("%s: %w", SubagentManageToolName, err)
		}
		resp := subagentResponseForRecord("kill", asyncInfoToJobRecord(info))
		resp.Hint = "已终止子代理执行；已产出内容保留供审查。"
		return encodeSubagentManageResponse(resp)
	case "done":
		if err := asyncJobs.DoneSubagentJob(ctx, handle); err != nil {
			return "", fmt.Errorf("%s: %w", SubagentManageToolName, err)
		}
		return encodeSubagentManageResponse(subagentManageResponse{
			Op: "done", Handle: handle,
			Hint: "子代理作业已结清销项。",
		})
	default:
		return "", fmt.Errorf("%s: unknown op %q (observe | fetch | kill | done)", SubagentManageToolName, op)
	}
}

func asyncInfoToJobRecord(info toolreg.AsyncRunInfo) jobs.Record {
	seq, _ := dto.JobHandleSeq(info.Handle)
	return jobs.Record{
		Handle:      jobs.Handle(info.Handle),
		Seq:         seq,
		Kind:        jobs.Kind(info.Kind),
		State:       jobs.State(info.State.String()),
		ExitCode:    info.Exit,
		Scope:       jobs.Scope{Session: info.SessionID},
		Batch:       info.BatchID,
		Description: info.Description,
		OutputRef:   info.LogPath,
		Bytes:       info.LogBytes,
		Lines:       info.Lines,
		Truncated:   info.Truncated,
		Degraded:    info.Degraded,
		Summary:     info.Summary,
		StartedAt:   info.StartedAt,
		EndedAt:     info.EndedAt,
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
