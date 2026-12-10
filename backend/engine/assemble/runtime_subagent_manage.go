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

// subagentsToolFamily 是子代理管理动词的内部标签，只用于错误/回执前缀。
// 对外工具名是 runtime_subagents_tools.go 里的 subagents_* 七个动词。
const subagentsToolFamily = "subagents"

// subagentAsyncJobPort 是 subagents_* 动词消费 router 子代理作业面（bs-*）的窄端口。
type subagentAsyncJobPort interface {
	SubagentJobSnapshot(ctx context.Context) []toolreg.AsyncRunInfo
	ObserveSubagentJob(ctx context.Context, handle string) (toolreg.AsyncRunInfo, bool, error)
	PeekSubagentJob(ctx context.Context, handle string, maxBytes int) (string, toolreg.AsyncRunInfo, error)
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

// subagentManageHooks 是 manage 面在销项（close）时需要的生命周期动作。
//
// 分开成端口是为了让 free function 不直接持有 *Runtime：句柄→id 的取用与记录归档
// 都只走这一对闭包，测试可以注入替身。
type subagentManageHooks struct {
	// takeID 取走并返回句柄对应的子代理 id（取自内存登记表；取走后句柄不再可用）。
	takeID func(handle string) string
	// archive 把一条子代理记录归档成只读（不删除正文）。
	archive func(id string) error
	// releaseWorktree 在销项时释放在册现场（无现场 → 无操作；未合并改动保留并回报）。
	releaseWorktree func(id string)
}

func (r *Runtime) subagentManageHooks() subagentManageHooks {
	if r == nil {
		return subagentManageHooks{}
	}
	return subagentManageHooks{
		takeID:          r.forgetSubagentJob,
		archive:         r.archiveSubagentRecord,
		releaseWorktree: r.releaseNodeWorktree,
	}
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

func executeSubagentManage(ctx context.Context, manager jobs.Manager, asyncJobs subagentAsyncJobPort, hooks subagentManageHooks, argsJSON string) (string, error) {
	var input subagentManageInput
	if err := json.Unmarshal([]byte(argsJSON), &input); err != nil {
		return "", fmt.Errorf("%s: invalid args: %w", subagentsToolFamily, err)
	}
	handleStr := strings.TrimSpace(input.Handle)
	ns, knownNS := dto.JobNamespaceOf(handleStr)
	if handleStr != "" && knownNS && ns == dto.JobNamespaceToolJob {
		return "", fmt.Errorf("%s: handle %q does not belong to subagent table (%s-* handles belong to job_*; %s manages %s-* and %s-* subagent jobs)",
			subagentsToolFamily, handleStr, dto.JobNamespaceToolJob, subagentsToolFamily, dto.JobNamespaceTeamwork, dto.JobNamespaceSubagent)
	}
	op := strings.ToLower(strings.TrimSpace(input.Op))
	if op == "" {
		return "", fmt.Errorf("%s: op is required (observe | peek | fetch | kill | done | close)", subagentsToolFamily)
	}
	switch op {
	case "observe", "peek", "fetch", "kill", "done", "close":
	default:
		return "", fmt.Errorf("%s: unknown op %q (observe | peek | fetch | kill | done | close)", subagentsToolFamily, input.Op)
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
			Hint: "以上是本会话在册子代理作业（含 bteam-* 与 bs-*）的只读状态（非阻塞、不消费游标）。审查产出请用 subagent_context 或 subagents_output(handle)。",
		})
	}

	// bs-* 句柄路由到 router 子代理作业面。
	if handleStr != "" && knownNS && ns == dto.JobNamespaceSubagent {
		return executeForkSubagentManage(ctx, asyncJobs, hooks, op, handleStr, input.MaxBytes)
	}

	if manager == nil {
		return "", fmt.Errorf("%s: teamwork subagent job table is unavailable for handle %q", subagentsToolFamily, handleStr)
	}
	handle := jobs.Handle(handleStr)
	switch op {
	case "observe":
		record, ok := manager.Observe(handle)
		if !ok {
			return "", fmt.Errorf("%s: 未知句柄 %q（可能已验收 GC 或驱逐）", subagentsToolFamily, handle)
		}
		return encodeSubagentManageResponse(subagentResponseForRecord("observe", record))
	case "peek":
		if handle == "" {
			return "", fmt.Errorf("%s: op=peek requires handle", subagentsToolFamily)
		}
		// 非消费读：不动游标、不销项，连读两次内容一致（供"再看一眼"与两阶段读）。
		chunk, record, err := manager.Peek(ctx, handle, jobs.FetchBudget{WaitMS: -1, MaxBytes: input.MaxBytes})
		if err != nil {
			return "", fmt.Errorf("%s: %w", subagentsToolFamily, err)
		}
		resp := subagentResponseForRecord("peek", record)
		resp.Output = chunk
		resp.Count = len(chunk)
		resp.Hint = "非消费读（游标未推进，重复读同一句柄内容一致）；确认要提交这次增量时用 op=fetch 或 subagents_output(consume=true)。"
		return encodeSubagentManageResponse(resp)
	case "fetch":
		if handle == "" {
			return "", fmt.Errorf("%s: op=fetch requires handle", subagentsToolFamily)
		}
		// 严格非阻塞：WaitMS 恒为 -1，绝不阻塞等待。
		chunk, record, err := manager.Fetch(ctx, handle, jobs.FetchBudget{WaitMS: -1, MaxBytes: input.MaxBytes})
		if err != nil {
			return "", fmt.Errorf("%s: %w", subagentsToolFamily, err)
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
			return "", fmt.Errorf("%s: op=kill requires handle", subagentsToolFamily)
		}
		if err := manager.Kill(ctx, handle); err != nil {
			return "", fmt.Errorf("%s: %w", subagentsToolFamily, err)
		}
		resp := subagentManageResponse{Op: "kill", Handle: string(handle), Hint: "已终止子代理执行；已产出内容保留供审查。"}
		if record, ok := manager.Observe(handle); ok {
			resp = subagentResponseForRecord("kill", record)
			resp.Hint = "已终止子代理执行；已产出内容保留供审查。"
		}
		return encodeSubagentManageResponse(resp)
	case "done":
		if handle == "" {
			return "", fmt.Errorf("%s: op=done requires handle", subagentsToolFamily)
		}
		if err := manager.Done(ctx, handle); err != nil {
			return "", fmt.Errorf("%s: %w", subagentsToolFamily, err)
		}
		return encodeSubagentManageResponse(subagentManageResponse{
			Op: "done", Handle: string(handle),
			Hint: "子代理作业已结清（settle）；记录保留可查，销项归档请用 op=close。",
		})
	case "close":
		if handle == "" {
			return "", fmt.Errorf("%s: op=close requires handle", subagentsToolFamily)
		}
		if record, ok := manager.Observe(handle); ok && record.Running() {
			if err := manager.Kill(ctx, handle); err != nil {
				return "", fmt.Errorf("%s: %w", subagentsToolFamily, err)
			}
		}
		if err := manager.Done(ctx, handle); err != nil {
			return "", fmt.Errorf("%s: %w", subagentsToolFamily, err)
		}
		return encodeSubagentManageResponse(subagentManageResponse{
			Op: "close", Handle: string(handle), State: "closed",
			Hint: "子代理作业已销项：记录归档（只读保留），不删除正文。",
		})
	default:
		return "", fmt.Errorf("%s: unknown op %q (observe | peek | fetch | kill | done | close)", subagentsToolFamily, input.Op)
	}
}

func executeForkSubagentManage(ctx context.Context, asyncJobs subagentAsyncJobPort, hooks subagentManageHooks, op, handle string, maxBytes int) (string, error) {
	if asyncJobs == nil {
		return "", fmt.Errorf("%s: fork subagent job table is unavailable for handle %q", subagentsToolFamily, handle)
	}
	switch op {
	case "observe":
		info, ok, err := asyncJobs.ObserveSubagentJob(ctx, handle)
		if err != nil {
			return "", fmt.Errorf("%s: %w", subagentsToolFamily, err)
		}
		if !ok {
			return "", fmt.Errorf("%s: 未知句柄 %q（可能已销项或驱逐）", subagentsToolFamily, handle)
		}
		return encodeSubagentManageResponse(subagentResponseForRecord("observe", asyncInfoToJobRecord(info)))
	case "peek":
		output, info, err := asyncJobs.PeekSubagentJob(ctx, handle, maxBytes)
		if err != nil {
			return "", fmt.Errorf("%s: %w", subagentsToolFamily, err)
		}
		resp := subagentResponseForRecord("peek", asyncInfoToJobRecord(info))
		resp.Output = output
		resp.Count = len(output)
		resp.Hint = "非消费读（游标未推进、终态不销项，重复读同一句柄内容一致）；确认要提交这次增量时用 op=fetch 或 subagents_output(consume=true)。"
		return encodeSubagentManageResponse(resp)
	case "fetch":
		output, info, err := asyncJobs.FetchSubagentJob(ctx, handle, maxBytes)
		if err != nil {
			return "", fmt.Errorf("%s: %w", subagentsToolFamily, err)
		}
		resp := subagentResponseForRecord("fetch", asyncInfoToJobRecord(info))
		resp.Output = output
		resp.Count = len(output)
		if info.State == dto.AsyncStateRunning {
			resp.Hint = "子代理仍在后台 board 运行：以上为当前增量（非阻塞）。切勿 sleep 轮询；可结束本轮等待自动回填。"
		} else {
			resp.Hint = "子代理已到达终态并取回产出；记录仍可查（done 不删档），销项归档请用 subagents_close(handle)。"
		}
		return encodeSubagentManageResponse(resp)
	case "kill":
		info, err := asyncJobs.KillSubagentJob(ctx, handle)
		if err != nil {
			return "", fmt.Errorf("%s: %w", subagentsToolFamily, err)
		}
		resp := subagentResponseForRecord("kill", asyncInfoToJobRecord(info))
		resp.Hint = "已终止子代理执行；已产出内容保留供审查。"
		return encodeSubagentManageResponse(resp)
	case "done":
		if err := asyncJobs.DoneSubagentJob(ctx, handle); err != nil {
			return "", fmt.Errorf("%s: %w", subagentsToolFamily, err)
		}
		return encodeSubagentManageResponse(subagentManageResponse{
			Op: "done", Handle: handle,
			Hint: "子代理作业已结清（settle）；记录保留可查，销项归档请用 op=close。",
		})
	case "close":
		// 先取 id（取走后句柄登记失效），再按需要杀在途、结清、归档记录。
		id := ""
		if hooks.takeID != nil {
			id = hooks.takeID(handle)
		}
		if info, ok, err := asyncJobs.ObserveSubagentJob(ctx, handle); err == nil && ok && info.State == dto.AsyncStateRunning {
			if _, killErr := asyncJobs.KillSubagentJob(ctx, handle); killErr != nil {
				return "", fmt.Errorf("%s: %w", subagentsToolFamily, killErr)
			}
		}
		doneErr := asyncJobs.DoneSubagentJob(ctx, handle)
		var archiveErr error
		if id != "" && hooks.archive != nil {
			archiveErr = hooks.archive(id)
		}
		if doneErr != nil {
			return "", fmt.Errorf("%s: %w", subagentsToolFamily, doneErr)
		}
		if archiveErr != nil {
			return "", fmt.Errorf("%s: archive record: %w", subagentsToolFamily, archiveErr)
		}
		// 销项释放现场：成功路径已清；失败路径保留现场并回报（Release 只解除注册）。
		if id != "" && hooks.releaseWorktree != nil {
			hooks.releaseWorktree(id)
		}
		return encodeSubagentManageResponse(subagentManageResponse{
			Op: "close", Handle: handle, Node: id, State: "closed",
			Hint: "子代理已销项：记录归档（只读保留），不删除正文；在途执行已先终止；现场已释放（未合并改动保留）。",
		})
	default:
		return "", fmt.Errorf("%s: unknown op %q (observe | peek | fetch | kill | done | close)", subagentsToolFamily, op)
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
		return "", fmt.Errorf("%s: marshal response: %w", subagentsToolFamily, err)
	}
	return string(encoded), nil
}
