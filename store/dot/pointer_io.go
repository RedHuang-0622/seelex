package dot

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/RedHuang-0622/seelex/store/pointer"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

func decodePointerRows(path string, data []byte) ([]pointer.Pointer, error) {
	if len(data) == 0 {
		return []pointer.Pointer{}, nil
	}
	lines := strings.Split(string(data), "\n")
	rows := make([]pointer.Pointer, 0, len(lines))
	for index, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		var row pointer.Pointer
		if err := json.Unmarshal([]byte(trimmed), &row); err != nil {
			if index == len(lines)-1 {
				break // 崩溃残尾容忍
			}
			return nil, fmt.Errorf("store/dot: %s line %d corrupt: %w", path, index+1, err)
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func buildOwnerTable(folded map[string]pointer.Pointer) PointerOwnerTable {
	table := PointerOwnerTable{
		SchemaVersion: PointerOwnerSchemaVersion,
		Pointers:      make(map[string]PointerOwnerRecord, len(folded)),
		UpdatedAt:     time.Now().UTC(),
	}
	for id, ptr := range folded {
		copied := ptr.Clone()
		table.Pointers[id] = PointerOwnerRecord{
			SessionID:   copied.SessionID,
			WorkspaceID: copied.WorkspaceID,
			Owner:       copied.Owner,
			Grants:      copied.Grants,
			State:       copied.State,
			UpdatedAt:   copied.UpdatedAt,
		}
	}
	return table
}

func writeOwnerTable(path string, table PointerOwnerTable) error {
	payload, err := json.MarshalIndent(table, "", "  ")
	if err != nil {
		return fmt.Errorf("store/dot: encode owner kv: %w", err)
	}
	payload = append(payload, '\n')
	return storeroot.WriteAtomic(path, payload, 0o600)
}

func sortPointers(list []pointer.Pointer) {
	sort.SliceStable(list, func(i, j int) bool {
		if !list[i].CreatedAt.Equal(list[j].CreatedAt) {
			return list[i].CreatedAt.Before(list[j].CreatedAt)
		}
		return list[i].ID < list[j].ID
	})
}
