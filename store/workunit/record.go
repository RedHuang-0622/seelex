package workunit

// record.go — worktree 现场恢复所需的最小记录形状（供 `backend/tool/worktree` 共用）。
//
// 原先本包持有的旧执行面 subagents/ 单元记录存储已随 B10e 下线；本包仅保留
// 被 `backend/tool/worktree` 复用的工作树现场快照结构。

// SchemaVersion 是 Record 的当前 schema 版本。
const SchemaVersion = 1

// WorktreeRecord 是节点 worktree 现场的持久化摘要（恢复数据面）。
//
// 四栏缺一不可：记录投影（`WorktreeManager.Restore`）需完整携带
// `Path`、`Branch`、`MainBranch`、`BaseCommit`。
type WorktreeRecord struct {
	Path       string `json:"path,omitempty"`
	Branch     string `json:"branch,omitempty"`
	MainBranch string `json:"main_branch,omitempty"`
	BaseCommit string `json:"base_commit,omitempty"`
}

// Record 是 worktree 现场恢复读取的最小记录投影。
type Record struct {
	SchemaVersion int            `json:"schema_version"`
	NodeID        string         `json:"node_id"`
	Worktree      WorktreeRecord `json:"worktree,omitempty"`
}
