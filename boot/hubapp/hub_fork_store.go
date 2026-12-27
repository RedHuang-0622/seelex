package hubapp

import (
	session_runtime "github.com/RedHuang-0622/seelex/application/session/runtime"
	"github.com/RedHuang-0622/seelex/contract"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

// hubForkStore is the narrow board-side persistence port used by fork
// preparation. The closure implementation lives beside the existing hub store
// composition so this file does not add a second root-store dependency.
type hubForkStore struct {
	loadEvents        func(projectID, sessionID string, fromSeq, toSeq uint64) ([]protocol.TranscriptEvent, error)
	loadToolResults   func(projectID, sessionID string) ([]protocol.ToolResultRecord, error)
	saveSnapshot      func(projectID, sessionID string, history []contract.EngineMessage, record protocol.SessionRecord, events []protocol.TranscriptEvent, results []protocol.StoredToolResult) error
	loadContext       func(projectID, sessionID string) ([]byte, error)
	saveContext       func(projectID, sessionID string, payload []byte) error
	currentGeneration func(projectID, sessionID string) (string, error)
	deleteSession     func(sessionID string) error
}

var _ session_runtime.SessionForkPort = hubForkStore{}

func (store hubForkStore) LoadEventRangeWorkspace(projectID, sessionID string, fromSeq, toSeq uint64) ([]protocol.TranscriptEvent, error) {
	if store.loadEvents == nil {
		return []protocol.TranscriptEvent{}, nil
	}
	return store.loadEvents(projectID, sessionID, fromSeq, toSeq)
}

func (store hubForkStore) LoadToolResultsWorkspace(projectID, sessionID string) ([]protocol.ToolResultRecord, error) {
	if store.loadToolResults == nil {
		return []protocol.ToolResultRecord{}, nil
	}
	return store.loadToolResults(projectID, sessionID)
}

func (store hubForkStore) SaveSessionSnapshotWorkspace(projectID, sessionID string, history []contract.EngineMessage, record protocol.SessionRecord, events []protocol.TranscriptEvent, results []protocol.StoredToolResult) error {
	if store.saveSnapshot == nil {
		return nil
	}
	return store.saveSnapshot(projectID, sessionID, history, record, events, results)
}

func (store hubForkStore) LoadContextStateWorkspace(projectID, sessionID string) ([]byte, error) {
	if store.loadContext == nil {
		return []byte{}, nil
	}
	return store.loadContext(projectID, sessionID)
}

func (store hubForkStore) SaveContextStateWorkspace(projectID, sessionID string, payload []byte) error {
	if store.saveContext == nil {
		return nil
	}
	return store.saveContext(projectID, sessionID, payload)
}

func (store hubForkStore) CurrentGenerationWorkspace(projectID, sessionID string) (string, error) {
	if store.currentGeneration == nil {
		return "", nil
	}
	return store.currentGeneration(projectID, sessionID)
}

func (store hubForkStore) ready() bool {
	return store.loadEvents != nil && store.saveSnapshot != nil
}
