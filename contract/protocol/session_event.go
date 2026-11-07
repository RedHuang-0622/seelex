package model

// SessionEventPage is one bounded page from the durable session event source.
// TranscriptEvent carries the source seq, kind and raw payload used for
// recovery; volatile item.delta notifications are intentionally absent.
type SessionEventPage struct {
	SessionID    string            `json:"session_id"`
	Events       []TranscriptEvent `json:"events"`
	NextAfterSeq uint64            `json:"next_after_seq"`
	HasMore      bool              `json:"has_more"`
}
