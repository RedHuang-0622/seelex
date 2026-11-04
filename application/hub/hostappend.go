package hub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// HostAppendFailureKind identifies the failed stage of the canonical
// persist-then-publish sequence.
type HostAppendFailureKind string

const (
	HostAppendEmpty          HostAppendFailureKind = "empty"
	HostAppendJournalMissing HostAppendFailureKind = "journal_missing"
	HostAppendPushMissing    HostAppendFailureKind = "push_missing"
	HostAppendInvalidEvent   HostAppendFailureKind = "invalid_event"
	HostAppendJournalFailed  HostAppendFailureKind = "journal_failed"
	HostAppendSeqCount       HostAppendFailureKind = "seq_count"
	HostAppendEncodeFailed   HostAppendFailureKind = "encode_failed"
	HostAppendPublishFailed  HostAppendFailureKind = "publish_failed"
)

// HostAppendFailure is a structured failure from AppendHostEvents.
type HostAppendFailure struct {
	Kind      HostAppendFailureKind
	Event     contracthub.HostEvent
	Index     int
	StoredSeq []uint64
	Err       error
}

func (e *HostAppendFailure) Error() string {
	if e == nil || e.Err == nil {
		return "host append failed"
	}
	return e.Err.Error()
}

func (e *HostAppendFailure) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// AppendHostEvents is the only persist-then-publish implementation.
func AppendHostEvents(
	ctx context.Context,
	journal EventJournal,
	push *Fanout,
	upid contracthub.UPID,
	events []contracthub.HostEvent,
	now time.Time,
) (contracthub.HostAppendResult, error) {
	if len(events) == 0 {
		return contracthub.HostAppendResult{}, &HostAppendFailure{
			Kind: HostAppendEmpty, Err: errors.New("events is empty"),
		}
	}
	if journal == nil {
		return contracthub.HostAppendResult{}, &HostAppendFailure{
			Kind: HostAppendJournalMissing, Err: errors.New("journal is nil"),
		}
	}
	if push == nil {
		return contracthub.HostAppendResult{}, &HostAppendFailure{
			Kind: HostAppendPushMissing, Err: errors.New("push is nil"),
		}
	}
	entries := make([]JournalEntry, 0, len(events))
	for index, event := range events {
		if err := event.Validate(); err != nil {
			return contracthub.HostAppendResult{}, &HostAppendFailure{
				Kind: HostAppendInvalidEvent, Index: index, Event: event, Err: err,
			}
		}
		at := event.At
		if at.IsZero() {
			at = now.UTC()
		}
		entries = append(entries, JournalEntry{
			SessionID: upid.SessionID,
			Kind:      event.Kind,
			At:        at.UTC(),
			Payload:   event.Payload,
		})
	}
	stored, err := journal.Append(ctx, entries)
	if err != nil {
		return contracthub.HostAppendResult{}, &HostAppendFailure{
			Kind: HostAppendJournalFailed, Err: err,
		}
	}
	if len(stored) != len(entries) {
		return contracthub.HostAppendResult{}, &HostAppendFailure{
			Kind: HostAppendSeqCount, Err: fmt.Errorf("stored seq count %d != %d", len(stored), len(entries)),
		}
	}
	for index, entry := range entries {
		payload, encodeErr := json.Marshal(contracthub.HostEvent{
			Kind: entry.Kind, At: entry.At, Payload: entry.Payload,
		})
		if encodeErr != nil {
			return contracthub.HostAppendResult{}, &HostAppendFailure{
				Kind: HostAppendEncodeFailed, Index: index, StoredSeq: stored, Err: encodeErr,
			}
		}
		if _, publishErr := push.Publish(ctx, Event{
			SessionID: entry.SessionID,
			Kind:      PushKindEvent,
			At:        entry.At,
			Payload:   payload,
		}); publishErr != nil {
			return contracthub.HostAppendResult{}, &HostAppendFailure{
				Kind: HostAppendPublishFailed, Index: index, StoredSeq: stored, Err: publishErr,
			}
		}
	}
	return contracthub.HostAppendResult{Accepted: len(entries), StoredSeq: stored}, nil
}
