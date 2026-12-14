package dto

// BrowserAgentState 表示受控浏览器内 Agent 的当前瞬态动作。
type BrowserAgentState string

const (
	BrowserIdle         BrowserAgentState = "idle"
	BrowserNavigating   BrowserAgentState = "navigating"
	BrowserReading      BrowserAgentState = "reading"
	BrowserClicking     BrowserAgentState = "clicking"
	BrowserTyping       BrowserAgentState = "typing"
	BrowserScrolling    BrowserAgentState = "scrolling"
	BrowserWaiting      BrowserAgentState = "waiting"
	BrowserWaitingHuman BrowserAgentState = "waiting_human"
)

// BrowserCursor 描述投影在右栏浏览器画布上的 Agent 虚拟光标。
type BrowserCursor struct {
	X          float64 `json:"x"`
	Y          float64 `json:"y"`
	ViewportW  int     `json:"viewport_w"`
	ViewportH  int     `json:"viewport_h"`
	Visible    bool    `json:"visible"`
	ClickPulse bool    `json:"click_pulse,omitempty"`
}

// BrowserHandoffPrompt 描述需要人工接管的上下文（如登录、扫码、人机验证）。
type BrowserHandoffPrompt struct {
	RequestID string `json:"request_id"`
	Reason    string `json:"reason"`
	URL       string `json:"url"`
}

// BrowserTabSummary 描述受控浏览器中的一个标签页摘要。
type BrowserTabSummary struct {
	TabID  string `json:"tab_id"`
	URL    string `json:"url"`
	Title  string `json:"title"`
	Active bool   `json:"active"`
}

// BrowserProjectionFrame 是流式推送给 GUI 右栏的浏览器瞬态投影帧。
type BrowserProjectionFrame struct {
	SessionID    string                `json:"session_id"`
	TabID        string                `json:"tab_id"`
	URL          string                `json:"url"`
	Title        string                `json:"title"`
	State        BrowserAgentState     `json:"state"`
	ActionLabel  string                `json:"action_label,omitempty"`
	Cursor       BrowserCursor         `json:"cursor"`
	FrameDataURL string                `json:"frame_data_url,omitempty"`
	Handoff      *BrowserHandoffPrompt `json:"handoff,omitempty"`
	Seq          uint64                `json:"seq"`
	UpdatedAt    int64                 `json:"updated_at"`
}

// BrowserUserInput 表示用户在右栏「后台浏览器」投影画布上直接发起的交互动作。
type BrowserUserInput struct {
	SessionID string  `json:"session_id,omitempty"`
	TabID     string  `json:"tab_id,omitempty"`
	Kind      string  `json:"kind"` // click | wheel | key | type | navigate
	X         float64 `json:"x,omitempty"`
	Y         float64 `json:"y,omitempty"`
	DeltaX    float64 `json:"delta_x,omitempty"`
	DeltaY    float64 `json:"delta_y,omitempty"`
	Key       string  `json:"key,omitempty"`
	Text      string  `json:"text,omitempty"`
	URL       string  `json:"url,omitempty"`
}
