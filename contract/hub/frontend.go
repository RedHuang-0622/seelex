package hub

// FrontendCloseParams identifies the caller implicitly: the hub closes the
// frontend connection that sent this request, by its hello identity and PID.
type FrontendCloseParams struct{}

// FrontendCloseResult is the accepted close receipt. The process is killed by
// the hub after this result is written, so the frontend gets a correlation
// identity before its connection disappears.
type FrontendCloseResult struct {
	Accepted   bool   `json:"accepted"`
	FrontendID string `json:"frontend_id,omitempty"`
	PID        int    `json:"pid,omitempty"`
}
