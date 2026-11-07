package hub

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// HostLiveEvent is one volatile event published through the session lane. It is
// never persisted by the hub. SourceSeq, when non-zero, points at the durable
// transcript row from the same sessiond store.
type HostLiveEvent struct {
	Kind      string          `json:"kind"`
	At        time.Time       `json:"at,omitempty"`
	SourceSeq uint64          `json:"source_seq,omitempty"`
	Payload   json.RawMessage `json:"payload,omitempty"`
}

// Validate checks the transport-level shape. The event kind vocabulary remains
// owned by the application producer; the hub only rejects an empty kind or
// invalid JSON payload.
func (event HostLiveEvent) Validate() error {
	if strings.TrimSpace(event.Kind) == "" {
		return fmt.Errorf("hub: live event kind is empty")
	}
	if len(bytes.TrimSpace(event.Payload)) > 0 && !json.Valid(event.Payload) {
		return fmt.Errorf("hub: live event kind=%q payload is not valid JSON", event.Kind)
	}
	return nil
}

// HostEventPublishParams is the host.event.publish request. The write lease is
// still validated before the event enters a session lane.
type HostEventPublishParams struct {
	UPID   UPID            `json:"upid"`
	Events []HostLiveEvent `json:"events"`
}

// HostEventPublishResult acknowledges lane admission. DeliverySeq is assigned
// by the hub lane and is not a durable message seq.
type HostEventPublishResult struct {
	Accepted    int      `json:"accepted"`
	DeliverySeq []uint64 `json:"delivery_seq"`
}

// SessionEventsParams requests a bounded page from the durable session event
// source after a source seq.
type SessionEventsParams struct {
	SessionID string   `json:"session_id"`
	AfterSeq  uint64   `json:"after_seq,omitempty"`
	Limit     int      `json:"limit,omitempty"`
	Kinds     []string `json:"kinds,omitempty"`
}

// Validate checks the minimum request shape.
func (params SessionEventsParams) Validate() error {
	if strings.TrimSpace(params.SessionID) == "" {
		return ErrMissingSessionID
	}
	if params.Limit < 0 {
		return fmt.Errorf("hub: session.events: %w", ErrInvalidReadLimit)
	}
	return nil
}

// SessionEventRow is one durable transcript row. Payload remains opaque at the
// hub boundary and is decoded by the frontend contract.
type SessionEventRow struct {
	SourceSeq uint64          `json:"source_seq"`
	Kind      string          `json:"kind,omitempty"`
	At        time.Time       `json:"at,omitempty"`
	Payload   json.RawMessage `json:"payload,omitempty"`
}

// SessionEventsResult is one bounded durable event page.
type SessionEventsResult struct {
	SessionID    string            `json:"session_id"`
	Events       []SessionEventRow `json:"events"`
	NextAfterSeq uint64            `json:"next_after_seq"`
	HasMore      bool              `json:"has_more"`
}
