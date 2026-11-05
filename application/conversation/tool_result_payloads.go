package conversation

import protocol "github.com/RedHuang-0622/seelex/contract/protocol"

// ToolResultRecordsFromStored projects application commit payloads into the
// durable tool-result row shape used by stores and fork snapshots.
func ToolResultRecordsFromStored(results []protocol.StoredToolResult) []protocol.ToolResultRecord {
	records := make([]protocol.ToolResultRecord, len(results))
	for index, result := range results {
		records[index] = protocol.ToolResultRecord{
			Ref: result.Ref, Tool: result.Tool, Content: result.Content, Digest: result.Digest,
			Size: result.Size, TokenCount: result.TokenCount, CreatedAt: result.CreatedAt,
		}
	}
	return records
}
