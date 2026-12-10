package registry

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// ── read_batch：批量读作业（inline，Add 的工具面）──────────────────────

type readBatchInput struct {
	Paths []string `json:"paths"`
	// StartLine / EndLine 是整批共用的窗口（单文件精确窗口用 read_file）。
	StartLine int `json:"start_line,omitempty"`
	EndLine   int `json:"end_line,omitempty"`
}

// inlineReadTool 是批量读作业（Kind=inline）的 Add 实现：一次调用派发 N 个作业，
// 回执含 N 个 handle，**调用本身不等结果**（派发即返回）。
type inlineReadTool struct{ router *Router }

// Add 派发一批读作业。
//
// 为什么要作业化（打点 L-3 / 设计文档 D-1）：读/搜是 IO 密集，N 个文件的串行读
// 把墙钟叠起来，而它们之间没有任何共享状态。走作业派发可以先拿到并行收益，且
// **零框架改动**——代价是结果晚一轮（P2 的 S-2 才由 seele 原生 loop 并发接管）。
func (t *inlineReadTool) Add(ctx context.Context, spec JobSpec) ([]byte, error) {
	// 单条 Add 只负责起一个读作业（批量派发在 scopedReadBatch 里循环）；
	// 这样"一批 N 个 handle"与"每条作业一个句柄"是同一件事的两种视角。
	if t == nil || t.router == nil {
		return nil, fmt.Errorf("read_batch: 执行域未装配")
	}
	spec.Kind = JobKindInline
	run, started, err := t.router.async.beginJob(spec)
	if err != nil {
		return nil, err
	}
	if started {
		if err := t.router.startInlineJob(ctx, run, spec); err != nil {
			t.router.async.finish(run.handle, 1)
			return nil, err
		}
	}
	return renderJobAccepted(handleForRun(run, !started))
}

// Status / Fetch / Kill / Done 委派给 jobManager（与 bash_bg 同一份实现）。
func (t *inlineReadTool) Status(ctx context.Context, handle JobHandle) ([]byte, error) {
	return (&jobManager{router: t.router}).Status(ctx, handle)
}
func (t *inlineReadTool) Fetch(ctx context.Context, handle JobHandle) ([]byte, error) {
	return (&jobManager{router: t.router}).Fetch(ctx, handle)
}
func (t *inlineReadTool) Kill(ctx context.Context, handle JobHandle) ([]byte, error) {
	return (&jobManager{router: t.router}).Kill(ctx, handle)
}
func (t *inlineReadTool) Done(ctx context.Context, handle JobHandle) ([]byte, error) {
	return (&jobManager{router: t.router}).Done(ctx, handle)
}

var _ JobTool = (*inlineReadTool)(nil)

// scopedReadBatch 派发一批读作业，返回含 N 个 handle 的受理回执。
func (r *Router) scopedReadBatch(ctx context.Context, argsJSON string) (string, error) {
	if !r.asyncEnabled() {
		return "", fmt.Errorf("read_batch: %s", asyncDisabledText)
	}
	var input readBatchInput
	if err := json.Unmarshal([]byte(argsJSON), &input); err != nil {
		return "", fmt.Errorf("read_batch: invalid args: %w", err)
	}
	paths := make([]string, 0, len(input.Paths))
	for _, path := range input.Paths {
		if trimmed := strings.TrimSpace(path); trimmed != "" {
			paths = append(paths, trimmed)
		}
	}
	if len(paths) == 0 {
		return "", fmt.Errorf("read_batch: paths is required（一次调用里给出要读的文件；单个文件用 read_file）")
	}
	if len(paths) > asyncMaxRunning {
		return "", fmt.Errorf("read_batch: %d 个路径超过单批上限 %d", len(paths), asyncMaxRunning)
	}
	sessionID := r.sessionKey(ctx)
	batchID := r.currentBatch(sessionID)
	tool := &inlineReadTool{router: r}

	receipts := make([]map[string]string, 0, len(paths))
	for index, path := range paths {
		// 路径解析在派发侧完成：作业跑在后台，执行体不该再去解析会话根
		// （那一轮的 ctx 已经失效）。
		resolved, err := r.resolveNodePath(ctx, path, false)
		if err != nil {
			return "", err
		}
		payload, err := tool.Add(ctx, JobSpec{
			SessionID: sessionID,
			Command:   path,
			Title:     "读文件: " + path,
			BatchID:   batchID,
			Index:     index,
			Workdir:   resolved,
			StartLine: input.StartLine,
			EndLine:   input.EndLine,
		})
		if err != nil {
			return "", err
		}
		handle := decodeJobReceipt(payload)
		receipts = append(receipts, map[string]string{
			"handle": handle.Handle, "path": path, "state": asyncStateRunning.String(),
		})
	}
	payload := map[string]interface{}{
		"status":  "accepted",
		"count":   len(receipts),
		"jobs":    receipts,
		"hint":    "这批读作业已派发（调用本身不等结果）。用 job_output(handle, consume=true) 逐个取回，或 job_list() 列出全部在册作业。",
		"op_hint": "job_*",
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("read_batch: 渲染受理回执失败: %w", err)
	}
	return string(encoded), nil
}

// readBatchSchema 是 read_batch 的入参 schema。
func readBatchSchema() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"paths":      map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "string"}},
			"start_line": map[string]interface{}{"type": "integer"},
			"end_line":   map[string]interface{}{"type": "integer"},
		},
		"required": []string{"paths"},
	}
}

// readBatchDescription 说明"派发即返回"与"结果走取回"，并把它与 read_file 的
// 适用边界写清（否则模型会拿它替代单文件读，白花一轮往返）。
func readBatchDescription() string {
	return "Read several files in one call as background jobs: the call returns one handle per " +
		"path immediately and never waits for the contents. Use it when you already know the " +
		"paths and want the reads to overlap; for a single file use read_file (its result comes " +
		"back in the same turn). Fetch each job with job_output(handle, consume=true)."
}

// decodeJobReceipt 从受理回执字节里取回句柄与落点。
//
// 为什么这里是"解自己刚渲染的载荷"而不是改 Add 的出参：契约的出参就是那份 JSON
// 回执（JobTool 的口径），批量路径要把 N 条回执汇总成一张表，读回自己写下的那份
// 字节是唯一不需要第二份句柄来源的做法——两份来源必然漂移。
func decodeJobReceipt(payload []byte) JobHandle {
	var accepted struct {
		Handle  string         `json:"handle"`
		LogPath string         `json:"log_path"`
		State   dto.AsyncState `json:"state"`
	}
	_ = json.Unmarshal(payload, &accepted)
	return JobHandle{Handle: accepted.Handle, LogPath: accepted.LogPath}
}
