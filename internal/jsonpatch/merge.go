package jsonpatch

import (
	"encoding/json"
	"fmt"
)

// MergeObject applies an RFC-7396-style merge patch to one JSON object and
// returns the merged object. Settings patches are scoped state patches, so a
// later account/policy operation must not erase fields written by an earlier
// operation in the same scope.
func MergeObject(existing, patch json.RawMessage) (json.RawMessage, error) {
	current := map[string]any{}
	if len(existing) > 0 {
		if err := json.Unmarshal(existing, &current); err != nil {
			return nil, fmt.Errorf("jsonpatch: existing object: %w", err)
		}
		if current == nil {
			current = map[string]any{}
		}
	}
	if len(patch) == 0 || !json.Valid(patch) {
		return nil, fmt.Errorf("jsonpatch: patch is not valid JSON")
	}
	var incoming any
	if err := json.Unmarshal(patch, &incoming); err != nil {
		return nil, fmt.Errorf("jsonpatch: patch: %w", err)
	}
	merged, ok := mergeValue(current, incoming).(map[string]any)
	if !ok {
		return nil, fmt.Errorf("jsonpatch: patch must merge into an object")
	}
	raw, err := json.Marshal(merged)
	if err != nil {
		return nil, fmt.Errorf("jsonpatch: encode merged object: %w", err)
	}
	return raw, nil
}

func mergeValue(existing, patch any) any {
	patchObject, ok := patch.(map[string]any)
	if !ok {
		return patch
	}
	existingObject, ok := existing.(map[string]any)
	if !ok {
		existingObject = map[string]any{}
	}
	for key, value := range patchObject {
		if value == nil {
			delete(existingObject, key)
			continue
		}
		existingObject[key] = mergeValue(existingObject[key], value)
	}
	return existingObject
}
