package hub

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// HostPublishFailureKind identifies the failed stage of live publication.
type HostPublishFailureKind string

const (
	HostPublishEmpty        HostPublishFailureKind = "empty"
	HostPublishMissing      HostPublishFailureKind = "push_missing"
	HostPublishInvalidEvent HostPublishFailureKind = "invalid_event"
	HostPublishEncodeFailed HostPublishFailureKind = "encode_failed"
	HostPublishFailed       HostPublishFailureKind = "publish_failed"
)

// HostPublishFailure is a structured live-publication failure.
type HostPublishFailure struct {
	Kind      HostPublishFailureKind
	Index     int
	Delivered []uint64
	Err       error
}

func (failure *HostPublishFailure) Error() string {
	if failure == nil || failure.Err == nil {
		return "host live publish failed"
	}
	return failure.Err.Error()
}

func (failure *HostPublishFailure) Unwrap() error {
	if failure == nil {
		return nil
	}
	return failure.Err
}

// PublishHostLiveEvents publishes volatile host events into the session lane.
// It never opens or writes a hub event journal.
func PublishHostLiveEvents(
	ctx context.Context,
	push *Fanout,
	upid contracthub.UPID,
	events []contracthub.HostLiveEvent,
	now time.Time,
) (contracthub.HostEventPublishResult, error) {
	if len(events) == 0 {
		return contracthub.HostEventPublishResult{}, &HostPublishFailure{
			Kind: HostPublishEmpty, Err: errors.New("events is empty"),
		}
	}
	if push == nil {
		return contracthub.HostEventPublishResult{}, &HostPublishFailure{
			Kind: HostPublishMissing, Err: errors.New("push is nil"),
		}
	}
	prepared := make([]Event, 0, len(events))
	for index, event := range events {
		if err := event.Validate(); err != nil {
			return contracthub.HostEventPublishResult{}, &HostPublishFailure{
				Kind: HostPublishInvalidEvent, Index: index, Err: err,
			}
		}
		at := event.At
		if at.IsZero() {
			at = now.UTC()
		}
		payload, err := json.Marshal(contracthub.HostEvent{
			Kind: event.Kind, At: at.UTC(), Payload: event.Payload,
		})
		if err != nil {
			return contracthub.HostEventPublishResult{}, &HostPublishFailure{
				Kind: HostPublishEncodeFailed, Index: index, Err: err,
			}
		}
		prepared = append(prepared, Event{
			SessionID: upid.SessionID,
			SourceSeq: event.SourceSeq,
			Kind:      PushKindEvent,
			At:        at.UTC(),
			Payload:   payload,
		})
	}
	result := contracthub.HostEventPublishResult{
		Accepted: len(prepared), DeliverySeq: make([]uint64, 0, len(prepared)),
	}
	for index, event := range prepared {
		published, err := push.Publish(ctx, event)
		if err != nil {
			return result, &HostPublishFailure{
				Kind: HostPublishFailed, Index: index,
				Delivered: append([]uint64(nil), result.DeliverySeq...), Err: err,
			}
		}
		result.DeliverySeq = append(result.DeliverySeq, published.Seq)
	}
	return result, nil
}

// Ensure the failure stays a normal wrapped error for callers that only need
// errors.Is through the underlying context/push error.
var _ error = (*HostPublishFailure)(nil)
