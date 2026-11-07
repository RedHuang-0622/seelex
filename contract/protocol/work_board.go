package model

import (
	"encoding/json"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// BoardKind identifies one domain-owned work board projection.
type BoardKind string

const (
	BoardTodo     BoardKind = "todo"
	BoardTask     BoardKind = "task"
	BoardSubagent BoardKind = "subagent"
	BoardTeamwork BoardKind = "teamwork"
)

// BoardKinds returns every board kind in stable display order.
func BoardKinds() []BoardKind {
	return []BoardKind{BoardTodo, BoardTask, BoardSubagent, BoardTeamwork}
}

// IsKnown reports whether the board kind belongs to the closed vocabulary.
func (kind BoardKind) IsKnown() bool {
	for _, known := range BoardKinds() {
		if kind == known {
			return true
		}
	}
	return false
}

// BoardMutation describes one incremental board change.
type BoardMutation string

const (
	BoardMutationUpsert BoardMutation = "upsert"
	BoardMutationRemove BoardMutation = "remove"
	BoardMutationReset  BoardMutation = "reset"
)

// IsKnown reports whether the mutation belongs to the closed vocabulary.
func (mutation BoardMutation) IsKnown() bool {
	switch mutation {
	case BoardMutationUpsert, BoardMutationRemove, BoardMutationReset:
		return true
	default:
		return false
	}
}

// BoardChanged is the volatile board.changed payload. Revision is local to one
// domain board; the enclosing session event must carry the view revision used
// by the frontend staleness filter. ActiveSeq is the board's applied transcript
// watermark; PersistedSeq is the durable message/draft watermark and may
// legitimately trail ActiveSeq or remain zero.
type BoardChanged struct {
	SessionID       string          `json:"session_id"`
	Board           BoardKind       `json:"board"`
	BatchID         string          `json:"batch_id,omitempty"`
	Revision        uint64          `json:"revision"`
	ActiveSeq       uint64          `json:"active_seq"`
	CauseSeq        uint64          `json:"cause_seq,omitempty"`
	PersistedSeq    uint64          `json:"persisted_seq,omitempty"`
	CauseToolCallID string          `json:"cause_tool_call_id,omitempty"`
	Mutation        BoardMutation   `json:"mutation"`
	Rows            []WorkItem      `json:"rows,omitempty"`
	Payload         json.RawMessage `json:"payload,omitempty"`
}

// BoardDelta is the in-process mutation returned by a board actor.
type BoardDelta struct {
	Mutation     BoardMutation
	Rows         []WorkItem
	Revision     uint64
	ActiveSeq    uint64
	PersistedSeq uint64
	CauseSeq     uint64
	Payload      json.RawMessage
}

// BoardSnapshot is one recoverable display projection. It is derived state, not
// an authoritative business aggregate.
type BoardSnapshot struct {
	SessionID    string          `json:"session_id"`
	Board        BoardKind       `json:"board"`
	BatchID      string          `json:"batch_id,omitempty"`
	Revision     uint64          `json:"revision"`
	ActiveSeq    uint64          `json:"active_seq"`
	PersistedSeq uint64          `json:"persisted_seq,omitempty"`
	Rows         []WorkItem      `json:"rows,omitempty"`
	Payload      json.RawMessage `json:"payload,omitempty"`
}

// WorkTableView is the frontend-owned composition of domain board snapshots.
// It is not a backend aggregate and must never become a write source.
type WorkTableView struct {
	Revision     uint64                 `json:"revision"`
	Items        []WorkItem             `json:"items"`
	Batches      []WorkTableBatch       `json:"batches,omitempty"`
	SubAgentTree []dto.SubAgentTreeNode `json:"subagent_tree,omitempty"`
	Boards       []BoardSnapshot        `json:"boards,omitempty"`
}

// CloneBoardChanged returns a deep copy safe for publication to concurrent
// readers.
func CloneBoardChanged(changed BoardChanged) BoardChanged {
	changed.Rows = CloneWorkItems(changed.Rows)
	changed.Payload = append(json.RawMessage(nil), changed.Payload...)
	return changed
}

// CloneBoardSnapshot returns a deep copy safe for concurrent readers.
func CloneBoardSnapshot(snapshot BoardSnapshot) BoardSnapshot {
	snapshot.Rows = CloneWorkItems(snapshot.Rows)
	snapshot.Payload = append(json.RawMessage(nil), snapshot.Payload...)
	return snapshot
}

// CloneBoardSnapshots clones a board snapshot list.
func CloneBoardSnapshots(snapshots []BoardSnapshot) []BoardSnapshot {
	if len(snapshots) == 0 {
		return nil
	}
	cloned := make([]BoardSnapshot, len(snapshots))
	for index := range snapshots {
		cloned[index] = CloneBoardSnapshot(snapshots[index])
	}
	return cloned
}

// ApplyBoardChanged folds one incremental board change into a snapshot.
func ApplyBoardChanged(previous BoardSnapshot, changed BoardChanged) BoardSnapshot {
	rows := CloneWorkItems(previous.Rows)
	switch changed.Mutation {
	case BoardMutationReset:
		rows = CloneWorkItems(changed.Rows)
	case BoardMutationRemove:
		remove := make(map[string]struct{}, len(changed.Rows))
		for _, row := range changed.Rows {
			remove[row.ID] = struct{}{}
		}
		kept := rows[:0]
		for _, row := range rows {
			if _, drop := remove[row.ID]; !drop {
				kept = append(kept, row)
			}
		}
		rows = kept
	default:
		for _, incoming := range changed.Rows {
			replaced := false
			for index := range rows {
				if rows[index].ID == incoming.ID {
					rows[index] = CloneWorkItems([]WorkItem{incoming})[0]
					replaced = true
					break
				}
			}
			if !replaced {
				rows = append(rows, CloneWorkItems([]WorkItem{incoming})[0])
			}
		}
	}
	payload := changed.Payload
	if len(payload) == 0 {
		payload = previous.Payload
	}
	return BoardSnapshot{
		SessionID: changed.SessionID, Board: changed.Board, BatchID: changed.BatchID,
		Revision: changed.Revision, ActiveSeq: changed.ActiveSeq,
		PersistedSeq: changed.PersistedSeq, Rows: rows,
		Payload: append(json.RawMessage(nil), payload...),
	}
}

// ComposeWorkItems flattens domain boards for GUI/TUI display. Teamwork is
// intentionally excluded because it has its own rich panel payload.
func ComposeWorkItems(boards []BoardSnapshot) []WorkItem {
	order := []BoardKind{BoardTodo, BoardTask, BoardSubagent}
	byKind := make(map[BoardKind]BoardSnapshot, len(boards))
	for _, board := range boards {
		byKind[board.Board] = board
	}
	rows := make([]WorkItem, 0)
	seen := make(map[string]struct{})
	for _, kind := range order {
		for _, row := range byKind[kind].Rows {
			if _, exists := seen[row.ID]; exists {
				continue
			}
			seen[row.ID] = struct{}{}
			rows = append(rows, CloneWorkItems([]WorkItem{row})[0])
		}
	}
	return rows
}
