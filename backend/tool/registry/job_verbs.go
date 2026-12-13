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
//   - 本域同时认 `bt-*`（后台工具作业）与下级会话句柄（session_spawn 返回的会话 ID）：
//     两者是同一张作业表里的不同执行体，job_* 按句柄把动作路由到对应端口
//     （plan §4.8：删除跨表拒绝与跳过）。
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
	"time"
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
	// WaitMS 只对下级会话句柄有效：有界等待最近一轮，上限 30 秒，0/缺省 = 不等待。
	WaitMS *int `json:"wait_ms,omitempty"`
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
			"handle":  map[string]interface{}{"type": "string", "description": "可选：只看这一条（bt-* 或下级会话 ID）"},
			"handles": map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "string"}, "description": "可选：只看这几条"},
		},
	}
}

func jobOutputSchema() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"handle":    map[string]interface{}{"type": "string", "description": "作业句柄（bt-* 后台命令，或 session_spawn 返回的下级会话 ID 如 s-*）"},
			"consume":   map[string]interface{}{"type": "boolean", "description": "false/缺省 = 非消费读（游标不动，重复读一致）；true = 推进增量游标（不销项、不 GC 输出；记录与输出保留至显式调用 job_close）"},
			"wait_ms":   map[string]interface{}{"type": "integer", "description": "仅下级会话（s-*）有效：有界等待毫秒数（上限 30000，0/缺省 = 不等待）。bt-* 后台作业不支持 wait_ms 且严格非阻塞；切勿对运行中的 bt-* 轮询，应直接结束本轮等待 job.finished 自动回填"},
			"offset":    map[string]interface{}{"type": "integer", "description": "可选：按偏移读一段（不动游标，仅 bt-*）"},
			"max_bytes": map[string]interface{}{"type": "integer", "description": "可选：这一段的上限（仅 bt-*）"},
			"full":      map[string]interface{}{"type": "boolean", "description": "可选：等价 offset=0 且不限（仍受单次上限约束，仅 bt-*）"},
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
	return "List this session's managed jobs as one read-only table: bt-* background tool jobs " +
		"(bash_bg / read_batch) and child sessions returned by session_spawn. " +
		"Never waits and never consumes output. Use state to filter (running to find live work), or handle/handles to narrow to specific rows."
}

func jobOutputDescription() string {
	return "Read a managed job's detailed output or delta (bt-*), or a child session's latest turn " +
		"(session ID, e.g. s-*). wait_ms ONLY applies to child sessions (max 30000, 0 = do not wait), " +
		"NOT bt-* background shell jobs — bt-* is strictly non-blocking and ignores wait_ms. " +
		"For a running bt-* job, do NOT poll job_output in a loop; if no other independent work remains, " +
		"end the current turn and let job.finished auto-backfill wake the next turn with the terminal result. " +
		"Default (consume=false) is a non-consuming read (cursor does not move); consume=true advances the delta cursor. " +
		"Reading via job_output never retires or GCs the job record or stored output — detailed output stays readable " +
		"(including offset/max_bytes/full for bt-*) until you explicitly call job_close(handle)."
}

func jobKillDescription() string {
	return "Terminate a managed job: a bt-* background tool job's process tree, or a child session " +
		"(session ID) through the child-session port. Idempotent; output already produced stays readable. " +
		"Kill is stop-not-delete: the row stays until job_close."
}

func jobCloseDescription() string {
	return "Close a managed job: kill it if still running, retire the row from the projection, " +
		"and GC its stored output file (bt-*). " +
		"For a child session handle this archives the session (archive-not-delete: its content stays readable)."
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
	state := strings.ToLower(strings.TrimSpace(input.State))
	// 每回合一次只读对账：下级名册从端口发现，不写拓扑表（plan §4.8 改动 5）。
	children, err := r.reconcileChildSessions(ctx)
	if err != nil {
		return "", err
	}
	byID := make(map[string]ChildSession, len(children))
	for _, child := range children {
		byID[child.SessionID] = child
	}

	// 显式句柄：按请求顺序逐条渲染（下级行与 bt-* 行共用同一张表）。
	if len(handles) > 0 {
		lines := make([]string, 0, len(handles))
		for _, handle := range handles {
			if child, ok := byID[handle]; ok {
				if state != "" && !strings.EqualFold(child.Status, state) {
					continue
				}
				lines = append(lines, childSessionLine(child))
				continue
			}
			payload, err := (&jobManager{router: r}).Status(ctx, JobHandle{Handle: handle})
			if err != nil {
				return "", err
			}
			lines = append(lines, observedPayloadLines(payload)...)
		}
		return string(mustRenderObserved(lines)), nil
	}

	// 无过滤：本会话全部后台作业 + 全部下级会话。
	if state == "" {
		payload, err := r.observeToolJobs(r.sessionKey(ctx))
		if err != nil {
			return "", err
		}
		lines := observedPayloadLines(payload)
		lines = append(lines, childSessionLines(children)...)
		return string(mustRenderObserved(lines)), nil
	}

	// 状态过滤：后台作业用同一份登记表枚举，下级会话按 Status 过滤。
	lines := make([]string, 0, 8)
	if btHandles := r.jobHandlesByState(ctx, state); len(btHandles) > 0 {
		payload, err := (&jobManager{router: r}).StatusMany(ctx, handleRequests(btHandles))
		if err != nil {
			return "", err
		}
		lines = append(lines, observedPayloadLines(payload)...)
	}
	for _, child := range children {
		if strings.EqualFold(child.Status, state) {
			lines = append(lines, childSessionLine(child))
		}
	}
	if len(lines) == 0 {
		lines = append(lines, fmt.Sprintf("- 本会话没有 state=%s 的作业", state))
	}
	return string(mustRenderObserved(lines)), nil
}

// observedPayloadLines 从 observe 载荷里取回表行（载荷是唯一渲染来源，不重写第二份）。
func observedPayloadLines(payload []byte) []string {
	var observed asyncPayload
	if err := json.Unmarshal(payload, &observed); err != nil || observed.Output == "" {
		return nil
	}
	return strings.Split(observed.Output, "\n")
}

func mustRenderObserved(lines []string) []byte {
	rendered, err := renderObserved(lines)
	if err != nil {
		return []byte(`{"status":"error"}`)
	}
	return rendered
}

// jobHandlesByState 按状态过滤本会话的 bt-* 作业句柄（只读，不消费游标）。
func (r *Router) jobHandlesByState(ctx context.Context, state string) []string {
	if r == nil || r.async == nil || !r.asyncEnabled() {
		return nil
	}
	sessionID := r.sessionKey(ctx)
	handles := make([]string, 0, 8)
	for _, info := range r.async.infos() {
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
	// 下级会话句柄走端口：最近一轮读数 + 可选有界等待（wait_ms 上限 30s）。
	if child, ok, err := r.childSessionForHandle(ctx, handle); err != nil {
		return "", err
	} else if ok {
		if wantsRange {
			return "", fmt.Errorf("%s: 下级会话不支持 offset/max_bytes/full（区间读只对 bt-* 输出文件有效）", jobOutputToolName)
		}
		wait := time.Duration(0)
		if input.WaitMS != nil {
			wait = clampChildWait(*input.WaitMS)
		}
		return r.childJobOutput(ctx, child, wait)
	}
	// 区间读是**非消费**的（不动游标、不销项不 GC）；
	// 增量读（consume=false 或 consume=true）同样**绝不销项、绝不 GC 产出文件**——
	// bt-* 走与下级会话一致的生命周期：job.finished 自动回填，job_output 随时查看详细内容，
	// 直到显式调用 job_close 才销项并 GC 磁盘输出。
	if wantsRange {
		raw, err := r.scopedJobManage(ctx, mustMarshalJobArgs(jobManageInput{
			Op:       JobOpFetch,
			Handle:   handle,
			Offset:   input.Offset,
			MaxBytes: input.MaxBytes,
			Full:     input.Full,
		}))
		if err != nil {
			return "", err
		}
		return rewriteRunningBTOutputHint(raw, input.WaitMS), nil
	}
	return r.readBTJobOutput(ctx, handle, input.Consume, input.WaitMS)
}

// readBTJobOutput 读取 bt-* 后台作业的增量输出：严格非阻塞、永不销项/GC，
// 记录与产出文件保留至显式 job_close。
func (r *Router) readBTJobOutput(ctx context.Context, handle string, consume bool, waitMS *int) (string, error) {
	if !r.asyncEnabled() || r.async == nil {
		return "", fmt.Errorf("%s: %s", jobOutputToolName, asyncDisabledText)
	}
	sessionID := r.sessionKey(ctx)
	run, ok := r.async.snapshot(handle)
	if !ok {
		if state, retired := r.async.retiredState(handle); retired {
			return "", fmt.Errorf("job_output: 句柄 %q 已关闭并 GC（终态 %s）", handle, state)
		}
		return "", fmt.Errorf("job_output: 未知句柄 %q（可能已被驱逐，或进程重启后登记表已清空）", handle)
	}
	if run.sessionID != sessionID {
		return "", fmt.Errorf("job_output: 句柄 %q 不属于本会话", handle)
	}
	next, delta, truncated, ok := r.async.advanceTail(handle, asyncPollTailBudget)
	if !ok {
		return "", fmt.Errorf("job_output: 句柄 %q 已不在登记表里", handle)
	}
	if consume {
		r.async.markCursor(handle, next, truncated)
	}
	fresh, ok := r.async.snapshot(handle)
	if !ok {
		return "", fmt.Errorf("job_output: 句柄 %q 已不在登记表里", handle)
	}
	payload := polledPayload(fresh, delta, truncated)
	payload.Hint = btJobOutputHint(fresh.state, truncated, waitMS)
	encoded, err := encodeAsync(payload)
	if err != nil {
		return "", err
	}
	return string(encoded), nil
}

// btJobOutputHint 生成 bt-* 作业的确定性提示（不含时间戳，保持 prompt cache 稳定）：
// 运行中明确禁止轮询并说明 wait_ms 仅对 s-* 下级会话有效；终态说明内容保留至 job_close 才 GC。
func btJobOutputHint(state interface{ String() string }, truncated bool, waitMS *int) string {
	var hint string
	switch state {
	case asyncStateRunning:
		if waitMS != nil && *waitMS > 0 {
			hint = "作业仍在运行。wait_ms 仅对下级会话（s-*）生效，bt-* 后台作业严格非阻塞并已忽略 wait_ms；" +
				"切勿循环轮询 job_output。若无其它独立工作，请直接结束本轮对话，待作业完成后由 job.finished 自动回填并唤醒下一轮（或调用 job_kill(handle) 终止）。"
		} else {
			hint = "作业仍在运行（bt-* 严格非阻塞）。切勿循环轮询 job_output；" +
				"若无其它独立工作，请直接结束本轮对话，待作业完成后由 job.finished 自动回填并唤醒下一轮（或调用 job_kill(handle) 终止）。"
		}
	case asyncStateKilled:
		hint = "作业已被终止；以上为输出内容。记录与详细输出保留至显式调用 job_close(handle) 才销项并 GC；期间可用 job_output(handle, full=true 或 offset/max_bytes) 查阅。"
	default:
		hint = "作业已结束；以上为输出内容。记录与详细输出保留至显式调用 job_close(handle) 才销项并 GC；期间可用 job_output(handle, full=true 或 offset/max_bytes) 查阅。"
	}
	if truncated {
		hint += " 输出已按上限截断，可用 offset/max_bytes 分段读或查看 log_path。"
	}
	return hint
}

// rewriteRunningBTOutputHint 改写区间读在 bt-* 仍处于 running 时的 hint，避免模型误轮询。
func rewriteRunningBTOutputHint(raw string, waitMS *int) string {
	var payload asyncPayload
	if err := json.Unmarshal([]byte(raw), &payload); err != nil || payload.State != asyncStateRunning {
		return raw
	}
	payload.Hint = btJobOutputHint(payload.State, payload.Truncated, waitMS)
	encoded, err := encodeAsync(payload)
	if err != nil {
		return raw
	}
	return string(encoded)
}

func (r *Router) scopedJobKill(ctx context.Context, argsJSON string) (string, error) {
	handle, err := decodeJobHandleArgs(jobKillToolName, argsJSON)
	if err != nil {
		return "", err
	}
	if child, ok, err := r.childSessionForHandle(ctx, handle); err != nil {
		return "", err
	} else if ok {
		return r.childJobKill(ctx, child)
	}
	return r.scopedJobManage(ctx, mustMarshalJobArgs(jobManageInput{Op: JobOpKill, Handle: handle}))
}

func (r *Router) scopedJobClose(ctx context.Context, argsJSON string) (string, error) {
	handle, err := decodeJobHandleArgs(jobCloseToolName, argsJSON)
	if err != nil {
		return "", err
	}
	if child, ok, err := r.childSessionForHandle(ctx, handle); err != nil {
		return "", err
	} else if ok {
		return r.childJobClose(ctx, child)
	}
	if !r.asyncEnabled() || r.async == nil {
		return "", fmt.Errorf("%s: %s", jobCloseToolName, asyncDisabledText)
	}
	sessionID := r.sessionKey(ctx)
	run, ok := r.async.snapshot(handle)
	if !ok {
		if state, retired := r.async.retiredState(handle); retired {
			rendered, err := renderObserved([]string{fmt.Sprintf("- %s %s 已关闭并 GC（重复 job_close 无副作用）", handle, state)})
			if err != nil {
				return "", err
			}
			return string(rendered), nil
		}
		return "", fmt.Errorf("job_close: 未知句柄 %q（可能已关闭，或进程重启后登记表已清空）", handle)
	}
	if run.sessionID != sessionID {
		return "", fmt.Errorf("job_close: 句柄 %q 不属于本会话", handle)
	}
	if run.state == asyncStateRunning {
		if _, err := (&jobManager{router: r}).Kill(ctx, JobHandle{Handle: handle}); err != nil {
			return "", err
		}
		select {
		case <-run.done:
		case <-ctx.Done():
		case <-time.After(2 * time.Second):
		}
		if latest, stillThere := r.async.snapshot(handle); stillThere && latest.state == asyncStateRunning {
			// 某些进程内取消句柄（如 inline stub）不异步回调 finish，这里兜底收敛终态以便安全 GC。
			r.async.finish(handle, asyncKilledExit)
		}
		if latest, stillThere := r.async.snapshot(handle); stillThere {
			run = latest
		}
	}
	if !r.async.retire(handle) {
		return "", fmt.Errorf("job_close: 句柄 %q 无法关闭（已被关闭或驱逐）", handle)
	}
	encoded, err := encodeAsync(asyncPayload{
		Status: "retired", Handle: run.handle, Kind: run.kind, State: run.state,
		ExitCode: run.exit, Summary: run.summary,
		Hint: "作业已关闭并 GC：行已从工作打点表移除，磁盘输出文件已回收。",
	})
	if err != nil {
		return "", err
	}
	return string(encoded), nil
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
