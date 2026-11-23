package dto

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestConversationKindDecodesLegacyTeammate(t *testing.T) {
	raw := `{"kind":"teammate","session_id":"wi-sess-1","main_session_id":"main-1","team_id":"team-1","role":"impl","work_item_id":"wi-1"}`
	var ref ConversationSessionRef
	if err := json.Unmarshal([]byte(raw), &ref); err != nil {
		t.Fatalf("unmarshal legacy teammate ref: %v", err)
	}
	if ref.Kind != ConversationSubagent {
		t.Fatalf("got kind %q, want %q", ref.Kind, ConversationSubagent)
	}
	if !ref.Bound {
		t.Fatalf("expected legacy teammate ref to decode with Bound=true")
	}
	if ref.WorkItemID != "wi-1" || ref.SessionID != "wi-sess-1" {
		t.Fatalf("unexpected decoded fields: %+v", ref)
	}

	kind, bound, ok := DecodeConversationKind("teammate")
	if !ok || kind != ConversationSubagent || !bound {
		t.Fatalf("DecodeConversationKind(teammate) = (%q, %v, %v), want (subagent, true, true)", kind, bound, ok)
	}
}

func TestSubagentWireHasNoTeammateKind(t *testing.T) {
	ref := NormalizeConversationRef(ConversationSessionRef{
		Kind:       ConversationTeammate,
		SessionID:  "wi-sess-1",
		WorkItemID: "wi-1",
	})
	if ref.Kind != ConversationSubagent || !ref.Bound {
		t.Fatalf("NormalizeConversationRef did not normalize: %+v", ref)
	}
	encoded, err := json.Marshal(ref)
	if err != nil {
		t.Fatalf("marshal ref: %v", err)
	}
	text := string(encoded)
	if strings.Contains(text, `"teammate"`) {
		t.Fatalf("wire output must not contain teammate kind: %s", text)
	}
	if !strings.Contains(text, `"kind":"subagent"`) || !strings.Contains(text, `"bound":true`) {
		t.Fatalf("wire output missing subagent+bound: %s", text)
	}
}
