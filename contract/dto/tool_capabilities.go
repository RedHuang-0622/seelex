package dto

// ToolCapabilityID 标识一个可整体开关的工具族（如 computer_use、browser_use）。
type ToolCapabilityID string

const (
	ToolCapabilityComputerUse ToolCapabilityID = "computer_use"
	ToolCapabilityBrowserUse  ToolCapabilityID = "browser_use"
)

// ToolCapabilityStatus 描述单个工具族的当前配置、实际生效态与运行时摘要。
type ToolCapabilityStatus struct {
	ID          ToolCapabilityID `json:"id"`
	Enabled     bool             `json:"enabled"`
	Effective   bool             `json:"effective"`
	LockedByEnv bool             `json:"locked_by_env,omitempty"`
	LockReason  string           `json:"lock_reason,omitempty"`
	RunningInfo string           `json:"running_info,omitempty"`
	ToolNames   []string         `json:"tool_names,omitempty"`
}

// ToolCapabilitiesSnapshot 是工具族开关的完整读面快照。
type ToolCapabilitiesSnapshot struct {
	Capabilities []ToolCapabilityStatus `json:"capabilities"`
}
