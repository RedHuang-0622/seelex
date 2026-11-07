package foundation

import (
	"encoding/json"
	"strings"

	model "github.com/RedHuang-0622/seelex/contract/protocol"
)

// Change is one board mutation produced by a domain projection.
type Change struct {
	Mutation        model.BoardMutation
	Rows            []model.WorkItem
	Payload         json.RawMessage
	BatchID         string
	ActiveSeq       uint64
	PersistedSeq    uint64
	CauseSeq        uint64
	CauseToolCallID string
}

// Watermark builds the metadata-only change used when a duplicate domain fact
// still carries a newer active or durable ordering coordinate.
func Watermark(activeSeq, persistedSeq, causeSeq uint64, causeToolCallID string) Change {
	return Change{
		ActiveSeq: activeSeq, PersistedSeq: persistedSeq,
		CauseSeq: causeSeq, CauseToolCallID: causeToolCallID,
	}
}

// State is the mutable projection owned by one board actor.
type State struct {
	SessionID    string
	Board        model.BoardKind
	BatchID      string
	Revision     uint64
	ActiveSeq    uint64
	PersistedSeq uint64
	Rows         []model.WorkItem
	Payload      json.RawMessage
}

// Apply merges one change and returns the publication payload.
func (state *State) Apply(change Change) model.BoardChanged {
	if state == nil {
		return model.BoardChanged{}
	}
	state.Revision++
	state.BatchID = firstNonEmpty(change.BatchID, state.BatchID)
	if change.ActiveSeq > state.ActiveSeq {
		state.ActiveSeq = change.ActiveSeq
	}
	if change.PersistedSeq > state.PersistedSeq {
		state.PersistedSeq = change.PersistedSeq
	}
	state.applyRows(change.Mutation, change.Rows)
	if len(change.Payload) > 0 {
		state.Payload = append(json.RawMessage(nil), change.Payload...)
	}
	return model.BoardChanged{
		SessionID:       state.SessionID,
		Board:           state.Board,
		BatchID:         state.BatchID,
		Revision:        state.Revision,
		ActiveSeq:       state.ActiveSeq,
		CauseSeq:        change.CauseSeq,
		PersistedSeq:    state.PersistedSeq,
		CauseToolCallID: change.CauseToolCallID,
		Mutation:        change.Mutation,
		Rows:            model.CloneWorkItems(change.Rows),
		Payload:         append(json.RawMessage(nil), change.Payload...),
	}
}

func (state *State) applyRows(mutation model.BoardMutation, rows []model.WorkItem) {
	switch mutation {
	case model.BoardMutationReset:
		state.Rows = model.CloneWorkItems(rows)
	case model.BoardMutationRemove:
		remove := make(map[string]struct{}, len(rows))
		for _, row := range rows {
			remove[row.ID] = struct{}{}
		}
		kept := state.Rows[:0]
		for _, row := range state.Rows {
			if _, drop := remove[row.ID]; !drop {
				kept = append(kept, row)
			}
		}
		state.Rows = kept
	default:
		for _, incoming := range rows {
			replaced := false
			for index := range state.Rows {
				if state.Rows[index].ID == incoming.ID {
					state.Rows[index] = cloneWorkItem(incoming)
					replaced = true
					break
				}
			}
			if !replaced {
				state.Rows = append(state.Rows, cloneWorkItem(incoming))
			}
		}
	}
}

// Snapshot returns an immutable copy of the board state.
func (state State) Snapshot() model.BoardSnapshot {
	return model.BoardSnapshot{
		SessionID:    state.SessionID,
		Board:        state.Board,
		BatchID:      state.BatchID,
		Revision:     state.Revision,
		ActiveSeq:    state.ActiveSeq,
		PersistedSeq: state.PersistedSeq,
		Rows:         model.CloneWorkItems(state.Rows),
		Payload:      append(json.RawMessage(nil), state.Payload...),
	}
}

func cloneWorkItem(item model.WorkItem) model.WorkItem {
	return model.CloneWorkItems([]model.WorkItem{item})[0]
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
