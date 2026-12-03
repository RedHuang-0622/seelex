package dto

import "time"

// document_ingest.go —— 文档异步解析（M3）的跨层状态词表与只读投影。
//
// 一份文档落盘后进入解析任务：pending → parsing → ready/failed。状态变化的
// 唯一事实源是事件 kind DocumentIngestEventKind（会话事件流），前端按 Ref
// 把视图叠回对话区的文档卡；这里只定义**投影形状**，不定义任务调度、取消
// 或存储（那些在 document 域与会话宿主里）。
//
// 取消走急停的唯一入口 CancelSessionTasks（见
// docs/2026-12-03-emergency-stop/plan.md），本文件不新增取消方法。

// DocumentIngestPhase 是文档解析任务的状态词表。字面量是前端 reducer 的
// 筛选键，改名等于破坏协议。
type DocumentIngestPhase string

const (
	DocumentIngestPending DocumentIngestPhase = "pending"
	DocumentIngestParsing DocumentIngestPhase = "parsing"
	DocumentIngestReady   DocumentIngestPhase = "ready"
	DocumentIngestFailed  DocumentIngestPhase = "failed"
)

// DocumentIngestEventKind 是解析状态事件在会话事件流里的 kind。
const DocumentIngestEventKind = "document.ingest"

// DocumentIngestView 是一次解析任务的只读投影，也是事件载荷。
//
// 字段约束：
//   - Ref 是文档身份（会话媒体分区的 document:<hash>），不是路径；
//   - Phase 取 DocumentIngestPhase 的四个字面量；
//   - Bytes 是原始文件字节数；TextBytes 是本次注入上下文的有效文本字节数
//     （被预算裁剪后可能远小于原文）；
//   - Error 只在 failed 时有值（无引擎 / 加密 / 损坏 / 超限的人话原因）；
//   - Truncated 表示文本按解析预算被裁剪过，前端必须显式提示；
//   - UpdatedAt 是这次状态变化发生的时刻（零值不是合法业务值）。
type DocumentIngestView struct {
	Ref       string `json:"ref"`
	SessionID string `json:"session_id"`
	// Phase 取 DocumentIngestPhase 的四个字面量（pending/parsing/ready/failed）。
	// 字段保持 string，wire 上就是纯字符串；词表由常量钉住，改名等于破坏协议。
	Phase     string    `json:"phase"`
	Format    string    `json:"format"`
	Bytes     int64     `json:"bytes"`
	Error     string    `json:"error,omitempty"`
	Truncated bool      `json:"truncated,omitempty"`
	TextBytes int       `json:"text_bytes"`
	UpdatedAt time.Time `json:"updated_at"`
}
