package conversation

import (
	"encoding/json"

	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

// CompactionRecordPayloads projects durable compaction records into the
// append-only store channel. It is shared by normal turn commits and board-side
// fork writes so both paths keep the same record shape.
func CompactionRecordPayloads(record protocol.SessionRecord) []json.RawMessage {
	if record.Execution.Task == nil || len(record.Execution.Task.ContextCompactions) == 0 {
		return nil
	}
	payloads := make([]json.RawMessage, 0, len(record.Execution.Task.ContextCompactions))
	for _, compaction := range record.Execution.Task.ContextCompactions {
		payload, err := json.Marshal(compaction)
		if err != nil {
			continue
		}
		payloads = append(payloads, payload)
	}
	return payloads
}
