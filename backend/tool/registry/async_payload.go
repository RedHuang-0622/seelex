package registry

// 后台命令的**载荷与渲染**（wi-p4-busy-durable 之后的架构拆分之一）：
// 从 async_exec.go 拆出——那个文件刚好卡在 1069 行的冻结预算上，
// 作业生命周期观察者（job.started / job.finished）加进去就撑破了红线。
// 架构纪律是"要长大先拆"，所以这里只搬不改：类型与函数逐个原样搬过来。

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// asyncPayload 是派发回执、观察/取回结果与终止回执的共同载荷。字段刻意不含时间戳与耗时：
// 它会随所在轮次永久留在可缓存前缀里，任何"每次都不一样"的字节都在白烧 token。
type asyncPayload struct {
	Status    string         `json:"status"`
	Handle    string         `json:"handle"`
	Kind      string         `json:"kind,omitempty"`
	State     dto.AsyncState `json:"state"`
	ExitCode  int            `json:"exit_code"`
	LogPath   string         `json:"log_path,omitempty"`
	Output    string         `json:"output,omitempty"`
	Summary   string         `json:"summary,omitempty"`
	Repeated  bool           `json:"repeated,omitempty"`
	Truncated bool           `json:"truncated,omitempty"`
	Hint      string         `json:"hint"`
	// Execution 是这条作业**实际实施**的沙箱能力摘要（2026-11-20 沙箱改造 M4）：
	// 与同步 bash 回执的 execution 同一份形状。空值不占字节（omitempty 指针）。
	Execution *dto.ExecutionSummary `json:"execution,omitempty"`
	// ── 区间读四格（P3：bg_manage 带 offset/max_bytes/full 时才有值）──────────
	//
	// 它们只描述"这一次读的是文件的哪一段"，不描述作业本身；缺省全空，于是老的
	// 消费式 fetch 回执逐字节不变。
	OutputRef  string `json:"output_ref,omitempty"`  // 产出文件路径（= LogPath，产品自有落点时就是它）
	Offset     int64  `json:"offset,omitempty"`      // 本次读的起点
	NextOffset int64  `json:"next_offset,omitempty"` // 下次该从哪读（= offset + len(output)）
	TotalBytes int64  `json:"total_bytes,omitempty"` // 产出文件总字节数
	HasMore    bool   `json:"has_more,omitempty"`    // 后面还有没读到的字节
}

// encodeAsync 把载荷渲染成**字节**（JSON）。契约层的出参一律 []byte：那份字节
// 就是要交给模型/前端的结构化输出，先一步转成 string 只会让每个调用点多做一次
// 编解码往返（框架的 ToolHandler 只吃 string，转换点因此只留在工具边界）。
func encodeAsync(payload asyncPayload) ([]byte, error) {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("job: 渲染作业载荷失败: %w", err)
	}
	return encoded, nil
}

// renderAccepted 渲染派发回执（= 该 tool_call 的 tool 结果，配对在此完成）。
//
// **字段与字节保持不变**：后台 bash 从 `bash(background=true)` 换到 `bash_bg`
// 之后，模型侧的观感必须连续（打点 L-1 的判据：回执逐字段等价）。实现只有一个
// ——合同面（renderJobAccepted）——避免"两条路径各写一份回执"而慢慢漂移。
func renderAccepted(run asyncRun, repeated bool) ([]byte, error) {
	return renderJobAccepted(handleForRun(run, repeated))
}

// renderPolled 渲染一次取回：running 带增量，终态带 exit_code、有界摘要与末尾增量。
func renderPolled(run asyncRun, delta string, truncated bool) ([]byte, error) {
	return encodeAsync(polledPayload(run, delta, truncated))
}

// polledPayload 是"一次取回"的载荷（与 renderPolled 同一份内容）：单条取回与
// 批量取回（bg_manage 的 handles）共用它，免得两条路径各写一份字段。
func polledPayload(run asyncRun, delta string, truncated bool) asyncPayload {
	status, hint := "progress", "仍在运行。需要结果就再调一次 bg_manage(op=fetch, handle)。"
	switch run.state {
	case asyncStateRunning:
	case asyncStateKilled:
		status, hint = "finished", "作业已被终止（bg_manage(op=kill) 或会话销毁）；以上为其输出增量。"+
			"确认收到后可调 bg_manage(op=done, handle) 销项。"
	default:
		status, hint = "finished", "作业已结束；以上为其输出增量。确认收到后可调 "+
			"bg_manage(op=done, handle) 销项，让它从工作打点表上消失。"
	}
	if truncated {
		hint += " 输出已按上限截断，完整内容读 log_path。"
	}
	execution := (*dto.ExecutionSummary)(nil)
	if run.execSummary.Provider != "" {
		cloned := run.execSummary
		execution = &cloned
	}
	return asyncPayload{
		Status: status, Handle: run.handle, Kind: run.kind, State: run.state, ExitCode: run.exit,
		LogPath: run.logPath, Output: delta, Summary: run.summary, Truncated: truncated, Hint: hint,
		Execution: execution,
	}
}

// asyncBatchPayload 是**一次取回多条作业**的载荷（bg_manage 的 handles）：每条带
// 自己那份增量与终态，外层给一个总数与一句提示。
type asyncBatchPayload struct {
	Status string         `json:"status"`
	Count  int            `json:"count"`
	Jobs   []asyncPayload `json:"jobs"`
	Hint   string         `json:"hint"`
}

// encodeAsyncBatch 渲染批量取回：任一条还在跑就报 progress（并说清还有几条），
// 全部终态才报 finished——与单条取回的 status 口径一致。
func encodeAsyncBatch(jobs []asyncPayload) ([]byte, error) {
	running := 0
	for _, job := range jobs {
		if job.State == asyncStateRunning {
			running++
		}
	}
	status := "finished"
	hint := fmt.Sprintf("%d 条件业已各自取回增量（消费式：取过的字节不会再给第二次）。"+
		"终态的作业已销项（行从工作打点表消失）。", len(jobs))
	if running > 0 {
		status = "progress"
		hint = fmt.Sprintf("%d 条件业里仍有 %d 条在跑：以上是本轮各自的增量，游标已推进。"+
			"切勿 sleep 或循环轮询；若无其它独立工作，可直接结束本轮等待后台 board 自动回填，或用 bg_job_manage(op=kill, handle) 终止。", len(jobs), running)
	}
	encoded, err := json.Marshal(asyncBatchPayload{Status: status, Count: len(jobs), Jobs: jobs, Hint: hint})
	if err != nil {
		return nil, fmt.Errorf("job: 渲染批量取回载荷失败: %w", err)
	}
	return encoded, nil
}

// renderObserved 渲染一次观察（只读旁路：**不推进游标**、不进上下文正文）。
// 有句柄 = 一条作业的一眼读数；无句柄 = 本会话在册作业的清单。
func renderObserved(lines []string) ([]byte, error) {
	return encodeAsync(asyncPayload{
		Status: "observed", Output: strings.Join(lines, "\n"), ExitCode: -1,
		Hint: "观察是只读的：不推进取回游标，看多少次都不会吃掉输出。取结果用 " +
			"bg_manage(op=fetch, handle)，终止用 bg_manage(op=kill, handle)。",
	})
}

// renderKilled 渲染终止回执。杀完不带输出正文——正文一律走取回，
// 否则同一次调用的两种返回形状会让模型分不清"杀掉了"和"拿到了结果"。
func renderKilled(run asyncRun) ([]byte, error) {
	return encodeAsync(asyncPayload{
		Status: "killed", Handle: run.handle, Kind: run.kind, State: asyncStateRunning,
		ExitCode: -1, LogPath: run.logPath,
		Hint: "终止请求已发出；**已产出的内容不会丢**。用 bg_manage(op=fetch, handle) 取末尾增量与终态" +
			"（state=killed, exit_code=137）。",
	})
}

// renderAlreadyFinished 渲染"不用杀"：句柄已经终态不是错误，但也不能谎报杀了谁。
func renderAlreadyFinished(run asyncRun) ([]byte, error) {
	return encodeAsync(asyncPayload{
		Status: "already_finished", Handle: run.handle, Kind: run.kind, State: run.state,
		ExitCode: run.exit, LogPath: run.logPath, Summary: run.summary,
		Hint: "作业早已结束，未做任何终止。用 bg_manage(op=fetch, handle) 取结果，或 op=done 销项。",
	})
}

// renderRetired 渲染一次销项（done）：行从工作打点表上消失，history 里那次取回的
// 结果成为唯一事实。
func renderRetired(run asyncRun) ([]byte, error) {
	return encodeAsync(asyncPayload{
		Status: "retired", Handle: run.handle, Kind: run.kind, State: run.state,
		ExitCode: run.exit, Summary: run.summary,
		Hint: "作业已销项（终态 + 已回填过一次），不再出现在工作打点表里。要再看输出读它已经" +
			"取回过的那一轮 tool 结果，或 log_path。",
	})
}
