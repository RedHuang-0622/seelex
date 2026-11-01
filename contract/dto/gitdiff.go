// Package dto 承载 contract 与域包共享的纯 DTO 类型。
//
// 本文件：工作区未提交改动的**只读 unified diff** 通道（H1 证据面）。
//
// 生态位与边界（与 gitchanges.go 的关系必须说清）：
//   - `WorkspaceChangesResult` 是**元数据面**（路径/状态/统计），一次列改动会
//     被反复调用，所以它只下行路径与状态字符，一个字节的补丁都不带；
//   - 本文件是**按需拉取的独立通道**：人（或前端）针对某几条路径要 diff 时才
//     走它。diff 永远不进元数据面，否则"列一次改动"就变成"拖一遍全文"。
//
// 过滤口径与元数据面**同一套**（不是另写一份）：敏感文件名、落在工作区根之外
// 的路径由 workspace 域的同一条可见性边界拦下，并计入 Filtered——不静默省略，
// 面板显式说"另有 N 条未展示"。截断同理（达到字节/行数上限即标 Truncated），
// 不悄悄截半截。
package dto

// diff 通道的预算（契约数字，前后端同数）：
//   - 默认值用于"不指定就按这个来"的调用方（审批卡、review chip 都不需要自己
//     算预算）；
//   - 硬上限由后端钳制（防御一次性把几十 MB 补丁拖进 renderer）。
const (
	// DiffDefaultBytes 是单条 diff 的默认字节上限（256 KiB）。
	DiffDefaultBytes int64 = 256 << 10
	// DiffHardBytes 是单条 diff 的硬字节上限（1 MiB；超限钳制并标 Truncated）。
	DiffHardBytes int64 = 1 << 20
	// DiffDefaultLines 是单条 diff 的默认行数上限。
	DiffDefaultLines = 2000
	// DiffHardLines 是单条 diff 的硬行数上限。
	DiffHardLines = 20000
	// DiffMaxTargets 是一次批量拉取的最大路径数（与 review 请求的批处理上限
	// 同量级；超出部分计入 Truncated，不静默丢）。
	DiffMaxTargets = 10
)

// diff 基准（WorkspaceDiffFile.Origin）：人必须知道"这条 diff 在跟什么比"。
const (
	// DiffOriginHead：与 HEAD 比（暂存 + 未暂存合并成一条"这个文件相对上次
	// 提交改了什么"）。这是审批卡最常需要的那一条。
	DiffOriginHead = "head"
	// DiffOriginIndex：仓库还没有提交（无 HEAD），基准退回"暂存区 vs 空树"。
	DiffOriginIndex = "index"
	// DiffOriginUntracked：未跟踪文件（基准是空文件）。
	DiffOriginUntracked = "untracked"
)

// WorkspaceDiffTarget 是一次拉取里的一条目标：路径（工作区相对）+ 可选原路径。
//
// OldPath 由调用方从元数据面（WorkspaceChangesResult.Entries）带过来：重命名
// 只有两侧都在 pathspec 里才配得上对，diff 通道自己不去猜。两条路径都要过同一
// 条可见性边界——任一命中过滤，这条就不展示并计入 Filtered。
type WorkspaceDiffTarget struct {
	Path    string `json:"path"`
	OldPath string `json:"old_path,omitempty"`
}

// WorkspaceDiffQuery 是一次只读 diff 拉取（按路径，不含内容请求）。
// LimitBytes/LimitLines <= 0 用默认预算；超过硬上限钳制。
type WorkspaceDiffQuery struct {
	Targets    []WorkspaceDiffTarget `json:"targets"`
	LimitBytes int64                 `json:"limit_bytes,omitempty"`
	LimitLines int                   `json:"limit_lines,omitempty"`
}

// WorkspaceDiffFile 是**一条**已展示的 diff（一个文件一段 unified diff 正文）。
//
// Text 是 git 原样输出的 unified diff（含 `diff --git` 头与 hunk 头），只读、
// 不重写：任何"美化"都会让"我看到的"与"git 说的"分叉。二进制文件没有文本
// 补丁（git 只给一行 `Binary files ... differ`），此时 Binary=true。
type WorkspaceDiffFile struct {
	Path    string `json:"path"`               // 工作区相对路径（/ 分隔）
	OldPath string `json:"old_path,omitempty"` // 重命名/复制的原路径
	// Origin 见 DiffOrigin*：这条 diff 的基准（head / index / untracked）。
	Origin    string `json:"origin"`
	Text      string `json:"text"` // unified diff 正文（已按上限截断）
	Lines     int    `json:"lines"`
	Bytes     int    `json:"bytes"`
	Truncated bool   `json:"truncated"` // 达到字节或行数上限（显式，不静默截半截）
	Binary    bool   `json:"binary"`    // 无文本补丁（git 只给一行 Binary files 说明）
}

// WorkspaceDiffResult 是一次批量拉取的结果。
//
// Diffs 只含**通过可见性边界**的条目（顺序与请求一致）；Filtered 是被拦下的
// 条数（敏感文件名 / 落在工作区根之外）——面板据此显式告知"另有 N 条未展示"。
// Truncated 表示本次请求本身被预算裁过（目标数超上限，或任一条 diff 被截断是
// 记在 WorkspaceDiffFile.Truncated 上，不混在这里）。
type WorkspaceDiffResult struct {
	Diffs      []WorkspaceDiffFile `json:"diffs"`
	Filtered   int                 `json:"filtered,omitempty"`
	Truncated  bool                `json:"truncated"`
	LimitBytes int64               `json:"limit_bytes"`
	LimitLines int                 `json:"limit_lines"`
	Root       string              `json:"root,omitempty"`
	// Error 是非致命失败（非 git 仓库 / git 不可用）的展示文案：调用方仍拿到
	// Result，面板显示错误态而不是把整个面板打挂。
	Error string `json:"error,omitempty"`
}
