package hub

import (
	"fmt"
	"strings"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// memory.go —— 记忆系统 v2（方案 E+）的 Hub ↔ memoryd / sessiond / 前端线协议载荷。
//
// 实施依据：docs/arch/memory-system-v2.md §1.3.3 / §1.7 / §2.3。
// 方法名常量统一登记在 methods.go（协议方法表唯一事实源）。

// MemoryWorkerDelivery 表示受 Dot 管辖的 Worker 产出的已收敛 L1 增量与交付摘要。
// 由 hub 依据 store/dot 管辖权表签发投递至目标 dot:<dot_id> 队列，绝不含 Worker 原始对话。
type MemoryWorkerDelivery struct {
	ProjectID string   `json:"project_id"`
	SessionID string   `json:"session_id"`
	LineFrom  uint64   `json:"line_from,omitempty"`
	LineTo    uint64   `json:"line_to,omitempty"`
	Summary   string   `json:"summary"`
	EntryIDs  []string `json:"entry_ids,omitempty"`
}

// MemoryEnqueueRequest 是 memory.enqueue 的请求载荷：将一次异步记忆收敛任务投递至
// project:<pid> / dot:<dot_id> / global 分区队列。
type MemoryEnqueueRequest struct {
	ProjectID        string                 `json:"project_id,omitempty"`
	BaseDir          string                 `json:"base_dir,omitempty"`
	Scope            string                 `json:"scope"`
	DotID            string                 `json:"dot_id,omitempty"`
	SessionID        string                 `json:"session_id,omitempty"`
	RightLine        uint64                 `json:"right_line,omitempty"`
	TokenEstimate    int                    `json:"token_estimate,omitempty"`
	ExpireAt         time.Time              `json:"expire_at,omitempty"`
	DeltaText        string                 `json:"delta_text,omitempty"`
	ReplaySnapshot   []byte                 `json:"replay_snapshot,omitempty"`
	SourceKind       dto.MemorySourceKind   `json:"source_kind"`
	WorkerDeliveries []MemoryWorkerDelivery `json:"worker_deliveries,omitempty"`
}

// Validate 校验 memory.enqueue 请求的基本字段与封闭词表。
func (r MemoryEnqueueRequest) Validate() error {
	if strings.TrimSpace(r.Scope) == "" {
		return fmt.Errorf("hub: memory.enqueue requires scope")
	}
	if r.SourceKind != "" && !dto.IsKnownMemorySourceKind(string(r.SourceKind)) {
		return fmt.Errorf("hub: memory.enqueue unknown source_kind %q", r.SourceKind)
	}
	if r.TokenEstimate < 0 {
		return fmt.Errorf("hub: memory.enqueue token_estimate must be >= 0, got %d", r.TokenEstimate)
	}
	return nil
}

// MemoryEnqueueResponse 是 memory.enqueue 的回执载荷。
type MemoryEnqueueResponse struct {
	Accepted   bool   `json:"accepted"`
	Coalesced  bool   `json:"coalesced,omitempty"`
	QueueKey   string `json:"queue_key,omitempty"`
	QueueDepth int    `json:"queue_depth,omitempty"`
	Reason     string `json:"reason,omitempty"`
}

// MemoryStatusRequest 是 memory.status 的请求载荷（所有过滤字段可选，全空表示查询全局状态）。
type MemoryStatusRequest struct {
	Scope     string `json:"scope,omitempty"`
	ProjectID string `json:"project_id,omitempty"`
	DotID     string `json:"dot_id,omitempty"`
}

// MemoryStatusResponse 是 memory.status 的回执载荷。
type MemoryStatusResponse struct {
	Status dto.MemoryConsolidationStatus `json:"status"`
}

// MemoryRollbackRequest 是 memory.rollback 的请求载荷：按 consolidation_id 整批回滚账本。
type MemoryRollbackRequest struct {
	Scope           string `json:"scope"`
	ProjectID       string `json:"project_id,omitempty"`
	DotID           string `json:"dot_id,omitempty"`
	BaseDir         string `json:"base_dir,omitempty"`
	ConsolidationID string `json:"consolidation_id"`
}

// Validate 校验 memory.rollback 必填字段。
func (r MemoryRollbackRequest) Validate() error {
	if strings.TrimSpace(r.Scope) == "" {
		return fmt.Errorf("hub: memory.rollback requires scope")
	}
	if strings.TrimSpace(r.ConsolidationID) == "" {
		return fmt.Errorf("hub: memory.rollback requires consolidation_id")
	}
	return nil
}

// MemoryRollbackResponse 是 memory.rollback 的回执载荷。
type MemoryRollbackResponse struct {
	ConsolidationID string `json:"consolidation_id"`
	Scope           string `json:"scope"`
	Restored        int    `json:"restored"`
	Removed         int    `json:"removed"`
	MarkdownBytes   int    `json:"markdown_bytes"`
}

// MemoryPauseRequest 是 memory.pause 与 memory.resume 的请求载荷。
type MemoryPauseRequest struct {
	Scope     string `json:"scope"`
	ProjectID string `json:"project_id,omitempty"`
	DotID     string `json:"dot_id,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

// Validate 校验 memory.pause / memory.resume 必填字段。
func (r MemoryPauseRequest) Validate() error {
	if strings.TrimSpace(r.Scope) == "" {
		return fmt.Errorf("hub: memory.pause/resume requires scope")
	}
	return nil
}

// MemoryPauseResponse 是 memory.pause 与 memory.resume 的回执载荷。
type MemoryPauseResponse struct {
	ScopeKey string `json:"scope_key"`
	Paused   bool   `json:"paused"`
}

// ComposerActivityRequest 是 session.composer_activity 的请求载荷：
// 前端以 15 秒节流上报输入框交互心跳，用于重置 3 分钟空闲收敛倒计时。
type ComposerActivityRequest struct {
	SessionID string    `json:"session_id"`
	ProjectID string    `json:"project_id,omitempty"`
	DotID     string    `json:"dot_id,omitempty"`
	Timestamp time.Time `json:"timestamp,omitempty"`
}

// Validate 校验 session.composer_activity 必填字段。
func (r ComposerActivityRequest) Validate() error {
	if strings.TrimSpace(r.SessionID) == "" {
		return fmt.Errorf("hub: session.composer_activity requires session_id")
	}
	return nil
}

// ComposerActivityResponse 是 session.composer_activity 的回执载荷。
type ComposerActivityResponse struct {
	Accepted            bool       `json:"accepted"`
	NextConsolidationAt *time.Time `json:"next_consolidation_at,omitempty"`
}
