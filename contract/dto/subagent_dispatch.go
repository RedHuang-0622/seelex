package dto

// SubagentPersistence describes the lifecycle mode of a subagent execution unit.
type SubagentPersistence string

const (
	SubagentPersistenceEphemeral SubagentPersistence = "ephemeral"
	SubagentPersistenceBound     SubagentPersistence = "bound"
)

// AgentProfile describes a reusable agent role configuration assembled at
// dispatch time (prompt + plugins + skills + sandbox + execution budget).
type AgentProfile struct {
	ID           string   `json:"id"`
	Name         string   `json:"name,omitempty"`
	Domain       string   `json:"domain,omitempty"`
	Description  string   `json:"description,omitempty"`
	Kind         string   `json:"kind,omitempty"` // "main" | "subagent"
	SystemPrompt string   `json:"system_prompt,omitempty"`
	Plugins      []string `json:"plugins,omitempty"`
	Skills       []string `json:"skills,omitempty"`
	// Requires 是角色声明的能力需求（`bash` / `write` / `net` / `mcp:<server>` /
	// `skill:<name>`），由目录门禁与插件面求交；它是**目录元数据**，不是人设身份，
	// 因此不参与 PromptHash。
	Requires      []string `json:"requires,omitempty"`
	ToolsPolicy   string   `json:"tools_policy,omitempty"`
	ModelPolicy   string   `json:"model_policy,omitempty"`
	MaxTurns      int      `json:"max_turns,omitempty"`
	MaxLoops      int      `json:"max_loops,omitempty"`
	WorkspaceMode string   `json:"workspace_mode,omitempty"` // "ephemeral" | "bound" | "inherit"
	Origin        string   `json:"origin,omitempty"`         // "builtin" | "user" | "imported"
	Version       string   `json:"version,omitempty"`
	PromptHash    string   `json:"prompt_hash,omitempty"`
}

// SubagentDispatchItem is one unit in a single or batch subagent dispatch.
type SubagentDispatchItem struct {
	ID          string              `json:"id"`
	Profile     string              `json:"profile,omitempty"`
	ProfileHash string              `json:"profile_hash,omitempty"`
	Goal        string              `json:"goal"`
	ItemID      string              `json:"item_id,omitempty"`
	Persistence SubagentPersistence `json:"persistence,omitempty"`
	MaxLoops    int                 `json:"max_loops,omitempty"`
	ToolsPolicy string              `json:"tools_policy,omitempty"`
	Plugins     []string            `json:"plugins,omitempty"`
	// Worktree 请求为该子代理真建一份 git worktree 并把 cwd 绑进去。
	// 只有当 operators 在 config/seele.yaml 设 subagents.worktree.enabled=true 时才允许出现，
	// 否则入口整批拒绝（E_WORKTREE_NOT_PERMITTED）。
	Worktree bool `json:"worktree,omitempty"`
}

// SubagentDispatchRequest is the unified dispatch payload for both ad-hoc
// batches and Goal/Plan-bound WorkItem dispatches.
type SubagentDispatchRequest struct {
	ParentSessionID string                 `json:"parent_session_id,omitempty"`
	GoalID          string                 `json:"goal_id,omitempty"`
	PlanID          string                 `json:"plan_id,omitempty"`
	BatchID         string                 `json:"batch_id,omitempty"`
	Mode            string                 `json:"mode,omitempty"` // "bound" | "ad-hoc"
	MaxConcurrency  int                    `json:"max_concurrency,omitempty"`
	TimeoutSeconds  int                    `json:"timeout_seconds,omitempty"`
	Items           []SubagentDispatchItem `json:"items"`
}

// SubagentDispatchEntry records one launched child handle in a dispatch batch.
type SubagentDispatchEntry struct {
	ID           string              `json:"id"`
	Handle       string              `json:"handle"`
	SubSessionID string              `json:"sub_session_id,omitempty"`
	ProfileID    string              `json:"profile_id,omitempty"`
	ProfileHash  string              `json:"profile_hash,omitempty"`
	Persistence  SubagentPersistence `json:"persistence,omitempty"`
	Status       string              `json:"status"`
	Error        string              `json:"error,omitempty"`
}

// SubagentDispatchReceipt is the immediate receipt returned to the caller.
type SubagentDispatchReceipt struct {
	BatchID string                  `json:"batch_id,omitempty"`
	Entries []SubagentDispatchEntry `json:"entries"`
}
