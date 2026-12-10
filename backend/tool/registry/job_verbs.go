package registry

// job_verbs.go — job（运维）域的四个动词工具：`job_list` / `job_output` / `job_kill` /
// `job_close`（设计文档 §7「工具面按动词拆分」，取代 `job_*(op=…)` 单工具方案）。
//
// 为什么拆：
//   - 单工具 + op 让"可选参数"堆到 8 格（op/handle/handles/offset/max_bytes/full/…），
//     模型要么漏传要么传错组合，而 op 的枚举错误只能靠运行时兜；
//   - 一个动词一个工具后，"能不能对多条做"这类约束落在**工具签名**上，而不是运行期判据
//     （job_kill 的入参里根本没有数组，就不可能被误用成批量 kill）。
//
// 零重叠的落点：
//   - 本域只认 `bt-*`（后台工具作业）；子代理句柄走 `subagents_*`，跨表一律显式报错
//     （requireOwnedJobHandles，判据只此一处）。
//   - `*_output` 缺省**非消费**（§7）：游标不动、终态不销项，`consume:true` 才推进。
//   - `*_kill` 只"停"不"删"（已产出内容保留可读）；`*_close` 才是销项归档（不删正文）。
//
// 旧名 `job_*` 保留为**别名壳**：行为零差异，但回执带 `warnings:[deprecated …]`。
// 一版之后再删壳（§6.2 迁移三步的 ① 与 ③）。

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

const (
	jobListToolName   = "job_list"
	jobOutputToolName = "job_output"
	jobKillToolName   = "job_kill"
	jobCloseToolName  = "job_close"
)

type jobListInput struct {
	// State 可选：running | done | failed | killed（也可给 retired 之外的任何状态字面量）。
	State string `json:"state,omitempty"`
	// Handle / Handles 可选：给了就只看这几条（句柄必须属于本会话的 bt-*）。
	Handle  string   `json:"handle,omitempty"`
	Handles []string `json:"handles,omitempty"`
}

type jobOutputInput struct {
	Handle string `json:"handle"`
	// Consume 缺省 false = 非消费读（§7）；true 才推进游标。
	Consume bool `json:"consume,omitempty"`
	// 区间读（非消费）：offset 起点、max_bytes 上限、full 全文。
	Offset   *int64 `json:"offset,omitempty"`
	MaxBytes int64  `json:"max_bytes,omitempty"`
	Full     bool   `json:"full,omitempty"`
}

type jobHandleInput struct {
	Handle string `json:"handle"`
}

func jobListSchema() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"state":   map[string]interface{}{"type": "string", "description": "可选状态过滤（running/done/failed/killed）"},
			"handle":  map[string]interface{}{"type": "string", "description": "可选：只看这一条（bt-*）"},
			"handles": map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "string"}, "description": "可选：只看这几条"},
		},
	}
}

func jobOutputSchema() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"handle":    map[string]interface{}{"type": "string", "description": "作业句柄（bt-*）"},
			"consume":   map[string]interface{}{"type": "boolean", "description": "false/缺省 = 非消费读（游标不动、终态不销项，重复读一致）；true = 提交这次增量"},
			"offset":    map[string]interface{}{"type": "integer", "description": "可选：按偏移读一段（不动游标）"},
			"max_bytes": map[string]interface{}{"type": "integer", "description": "可选：这一段的上限"},
			"full":      map[string]interface{}{"type": "boolean", "description": "可选：等价 offset=0 且不限（仍受单次上限约束）"},
		},
		"required": []string{"handle"},
	}
}

func jobHandleSchema(what string) map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"handle": map[string]interface{}{"type": "string", "description": what},
		},
		"required": []string{"handle"},
	}
}

func jobListDescription() string {
	return "List this session's background tool jobs (bt-*: bash_bg / read_batch) as one read-only table. " +
		"Never waits and never consumes output. Use state to filter (running to find live work), or handle/handles to narrow to specific rows. " +
		"Subagent handles belong to subagents_list."
}

func jobOutputDescription() string {
	return "Read a background tool job's not-yet-delivered output delta (bt-*). Non-blocking; never waits. " +
		"Default (consume=false) is a non-consuming read: the cursor does not move and a terminal job is not retired, so reading twice returns the same bytes. " +
		"Pass consume=true to commit the delta (advance the cursor; a terminal job is then retired). " +
		"offset/max_bytes/full re-read a byte range without touching the cursor."
}

func jobKillDescription() string {
	return "Terminate a background tool job's process tree (bt-*). Idempotent; output already produced stays readable. " +
		"Kill is stop-not-delete: the row stays until job_close."
}

func jobCloseDescription() string {
	return "Close a background tool job (bt-*): kill it if still running, then retire the row from the projection. " +
		"Archive-not-delete: the record and its log stay readable, they are never erased."
}

// RegisterJobVerbTools 注册 job 域四个动词工具（作业面关闭时不注册：它们必然无句柄可取）。
func (r *Router) RegisterJobVerbTools() {
	r.deps.RegisterTool(jobListToolName, jobListDescription(), jobListSchema(), r.scopedJobList)
	r.deps.RegisterTool(jobOutputToolName, jobOutputDescription(), jobOutputSchema(), r.scopedJobOutput)
	r.deps.RegisterTool(jobKillToolName, jobKillDescription(), jobHandleSchema("作业句柄（bt-*）"), r.scopedJobKill)
	r.deps.RegisterTool(jobCloseToolName, jobCloseDescription(), jobHandleSchema("作业句柄（bt-*）"), r.scopedJobClose)
}

func (r *Router) scopedJobList(ctx context.Context, argsJSON string) (string, error) {
	var input jobListInput
	if trimmed := strings.TrimSpace(argsJSON); trimmed != "" {
		if err := json.Unmarshal([]byte(trimmed), &input); err != nil {
			return "", fmt.Errorf("%s: invalid args: %w", jobListToolName, err)
		}
	}
	handles := make([]string, 0, 1+len(input.Handles))
	if h := strings.TrimSpace(input.Handle); h != "" {
		handles = append(handles, h)
	}
	for _, h := range input.Handles {
		if h = strings.TrimSpace(h); h != "" {
			handles = append(handles, h)
		}
	}
	// 状态过滤用**同一份登记表**枚举出句柄，再交给 observe 路径渲染——不写第二份渲染器，
	// 否则"表长什么样"会有两处定义。
	if state := strings.ToLower(strings.TrimSpace(input.State)); state != "" && len(handles) == 0 {
		handles = r.jobHandlesByState(ctx, state)
		if len(handles) == 0 {
			// 与 observe 同一条渲染实现（不写第二份"表长什么样"）。
			rendered, err := renderObserved([]string{fmt.Sprintf("- 本会话没有 state=%s 的 bt-* 作业", state)})
			return string(rendered), err
		}
	}
	manage := jobManageInput{Op: JobOpObserve}
	if len(handles) > 0 {
		manage.Handle = handles[0]
		if len(handles) > 1 {
			manage.Handles = handles[1:]
		}
	}
	raw, err := r.scopedJobManage(ctx, mustMarshalJobArgs(manage))
	if err != nil {
		return "", err
	}
	return raw, nil
}

// jobHandlesByState 按状态过滤本会话的 bt-* 作业句柄（只读，不消费游标）。
func (r *Router) jobHandlesByState(ctx context.Context, state string) []string {
	if r == nil || r.async == nil || !r.asyncEnabled() {
		return nil
	}
	sessionID := r.sessionKey(ctx)
	handles := make([]string, 0, 8)
	for _, info := range r.async.infos() {
		if info.Kind == asyncKindSubagent {
			continue // 子代理句柄归 subagents_list
		}
		if sessionID != "" && info.SessionID != sessionID {
			continue
		}
		if strings.ToLower(strings.TrimSpace(info.State.String())) != state {
			continue
		}
		handles = append(handles, info.Handle)
	}
	return handles
}

func (r *Router) scopedJobOutput(ctx context.Context, argsJSON string) (string, error) {
	var input jobOutputInput
	if err := json.Unmarshal([]byte(argsJSON), &input); err != nil {
		return "", fmt.Errorf("%s: invalid args: %w", jobOutputToolName, err)
	}
	handle := strings.TrimSpace(input.Handle)
	if handle == "" {
		return "", fmt.Errorf("%s: handle is required", jobOutputToolName)
	}
	wantsRange := input.Offset != nil || input.MaxBytes > 0 || input.Full
	if input.Consume && wantsRange {
		return "", fmt.Errorf("%s: consume 与 offset/max_bytes/full 互斥（前者提交增量、后者只读一段不动游标）", jobOutputToolName)
	}
	// 区间读是**非消费**的（不动游标），所以它走 fetch 的 offset 分支，而不是 peek：
	// peek 的语义是"看未交付增量"，区间读的语义是"重读某一段"，两者参数不相容。
	op := JobOpPeek
	if wantsRange || input.Consume {
		op = JobOpFetch
	}
	return r.scopedJobManage(ctx, mustMarshalJobArgs(jobManageInput{
		Op:       op,
		Handle:   handle,
		Offset:   input.Offset,
		MaxBytes: input.MaxBytes,
		Full:     input.Full,
	}))
}

func (r *Router) scopedJobKill(ctx context.Context, argsJSON string) (string, error) {
	handle, err := decodeJobHandleArgs(jobKillToolName, argsJSON)
	if err != nil {
		return "", err
	}
	return r.scopedJobManage(ctx, mustMarshalJobArgs(jobManageInput{Op: JobOpKill, Handle: handle}))
}

func (r *Router) scopedJobClose(ctx context.Context, argsJSON string) (string, error) {
	handle, err := decodeJobHandleArgs(jobCloseToolName, argsJSON)
	if err != nil {
		return "", err
	}
	return r.scopedJobManage(ctx, mustMarshalJobArgs(jobManageInput{Op: JobOpDone, Handle: handle}))
}

func decodeJobHandleArgs(toolName, argsJSON string) (string, error) {
	var input jobHandleInput
	if err := json.Unmarshal([]byte(argsJSON), &input); err != nil {
		return "", fmt.Errorf("%s: invalid args: %w", toolName, err)
	}
	handle := strings.TrimSpace(input.Handle)
	if handle == "" {
		return "", fmt.Errorf("%s: handle is required", toolName)
	}
	return handle, nil
}

func mustMarshalJobArgs(value any) string {
	encoded, err := json.Marshal(value)
	if err != nil {
		// 入参是本地结构体，编码失败只可能是类型写错（编译期已排除），不该走到这里。
		return "{}"
	}
	return string(encoded)
}
