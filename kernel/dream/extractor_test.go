package dream

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestExtractSessionDigestSkipsToolOutputAndReasoning(t *testing.T) {
	transcript := SessionTranscript{
		Meta: SessionMeta{SessionID: "s-trim", HeadSeq: 4},
		Events: []SessionEvent{
			{Seq: 1, Role: "user", Text: "check the build"},
			{
				Seq:       2,
				Role:      "assistant",
				Reasoning: "SECRET_REASONING_SHOULD_NOT_APPEAR",
				Text:      "Intermediate thought.\n\nFinal conclusion: use -tags gui.",
				ToolCalls: []ToolCallSummary{{Name: "bash", OK: true}},
			},
			{Seq: 3, Role: "tool", Text: "HUGE_TOOL_OUTPUT_PAYLOAD_SHOULD_NOT_APPEAR"},
		},
	}

	digest, err := ExtractSessionDigest(transcript, 8000)
	if err != nil {
		t.Fatalf("ExtractSessionDigest failed: %v", err)
	}
	if strings.Contains(digest.DigestText, "SECRET_REASONING_SHOULD_NOT_APPEAR") {
		t.Fatalf("reasoning should be stripped")
	}
	if strings.Contains(digest.DigestText, "HUGE_TOOL_OUTPUT_PAYLOAD_SHOULD_NOT_APPEAR") {
		t.Fatalf("tool output should be stripped")
	}
	if !strings.Contains(digest.DigestText, "bash(ok)") {
		t.Fatalf("expected tool call summary bash(ok) in digest: %s", digest.DigestText)
	}
	if !strings.Contains(digest.DigestText, "Final conclusion: use -tags gui.") {
		t.Fatalf("expected assistant conclusion in digest: %s", digest.DigestText)
	}
	if digest.UserTurns != 1 {
		t.Fatalf("expected UserTurns=1, got %d", digest.UserTurns)
	}
}

func TestExtractSessionDigestUsesCompactFramesAndTailWindow(t *testing.T) {
	transcript := SessionTranscript{
		Meta: SessionMeta{SessionID: "s-compact", HeadSeq: 5},
		CompactFrames: []CompactFrame{
			{Chapter2: "Chapter 2 summary of turns 1..3", ToSeq: 3},
		},
		Events: []SessionEvent{
			{Seq: 1, Role: "user", Text: "old compacted user turn"},
			{Seq: 4, Role: "user", Text: "tail window user turn"},
			{Seq: 5, Role: "assistant", Text: "tail window conclusion"},
		},
	}

	digest, err := ExtractSessionDigest(transcript, 8000)
	if err != nil {
		t.Fatalf("ExtractSessionDigest failed: %v", err)
	}
	if strings.Contains(digest.DigestText, "old compacted user turn") {
		t.Fatalf("compacted events <= ToSeq should be omitted")
	}
	if !strings.Contains(digest.DigestText, "Chapter 2 summary of turns 1..3") {
		t.Fatalf("expected Chapter2 summary in digest")
	}
	if !strings.Contains(digest.DigestText, "tail window user turn") {
		t.Fatalf("expected tail window event in digest")
	}
}

func TestExtractSessionDigestEnforcesMaxTokensAndValidUTF8(t *testing.T) {
	longText := strings.Repeat("中文测试内容", 2000)
	transcript := SessionTranscript{
		Meta:   SessionMeta{SessionID: "s-long", HeadSeq: 1},
		Events: []SessionEvent{{Seq: 1, Role: "user", Text: longText}},
	}

	digest, err := ExtractSessionDigest(transcript, 100)
	if err != nil {
		t.Fatalf("ExtractSessionDigest failed: %v", err)
	}
	if digest.EstimatedTokens > 100 {
		t.Fatalf("expected EstimatedTokens <= 100, got %d", digest.EstimatedTokens)
	}
	if !utf8.ValidString(digest.DigestText) {
		t.Fatalf("truncated digest must remain valid UTF-8")
	}
}

func TestComputeWindowHashOrderIndependent(t *testing.T) {
	d1 := SessionDigest{SessionID: "a", HeadSeq: 10, ContentHash: "h1"}
	d2 := SessionDigest{SessionID: "b", HeadSeq: 20, ContentHash: "h2"}
	if ComputeWindowHash([]SessionDigest{d1, d2}) != ComputeWindowHash([]SessionDigest{d2, d1}) {
		t.Fatalf("ComputeWindowHash must be order-independent")
	}
}
