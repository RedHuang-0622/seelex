package jsonpatch

import (
	"encoding/json"
	"testing"
)

func TestMergeObjectPreservesEarlierScopeFields(t *testing.T) {
	first, err := MergeObject(nil, json.RawMessage(`{"provider":"openai","api_key_set":true}`))
	if err != nil {
		t.Fatal(err)
	}
	merged, err := MergeObject(first, json.RawMessage(`{"window":5,"api_key_set":false}`))
	if err != nil {
		t.Fatal(err)
	}
	var values map[string]any
	if err := json.Unmarshal(merged, &values); err != nil {
		t.Fatal(err)
	}
	if values["provider"] != "openai" || values["api_key_set"] != false || values["window"] != float64(5) {
		t.Fatalf("merged = %+v", values)
	}
}

func TestMergeObjectRecursesAndDeletesNull(t *testing.T) {
	first := json.RawMessage(`{"nested":{"keep":1,"drop":2},"list":[1],"value":"old"}`)
	merged, err := MergeObject(first, json.RawMessage(`{"nested":{"drop":null,"new":3},"list":[2],"value":null}`))
	if err != nil {
		t.Fatal(err)
	}
	var values map[string]any
	if err := json.Unmarshal(merged, &values); err != nil {
		t.Fatal(err)
	}
	nested := values["nested"].(map[string]any)
	if nested["keep"] != float64(1) || nested["new"] != float64(3) {
		t.Fatalf("nested = %+v", nested)
	}
	if _, exists := nested["drop"]; exists {
		t.Fatalf("null key was not deleted: %+v", nested)
	}
	if _, exists := values["value"]; exists {
		t.Fatalf("null top-level key was not deleted: %+v", values)
	}
	if len(values["list"].([]any)) != 1 || values["list"].([]any)[0] != float64(2) {
		t.Fatalf("list = %+v", values["list"])
	}
}
