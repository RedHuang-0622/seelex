package sessionunit

import (
	"testing"
	"time"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

func TestVisibleCatalogEntriesDedupsLiveAndDormantEmptyDrafts(t *testing.T) {
	t1 := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Minute)

	entries := []contracthub.SessionEntry{
		{SessionID: "s-unbound-dormant", State: contracthub.SessionStateDormant, LastActiveAt: t1},
		{SessionID: "s-seelex-active", State: contracthub.SessionStateActive, LastActiveAt: t2},
	}

	got := VisibleCatalogEntries(entries, nil)
	if len(got) != 1 || got[0].SessionID != "s-seelex-active" {
		t.Fatalf("VisibleCatalogEntries = %+v, want only [s-seelex-active]", got)
	}
}

func TestVisibleCatalogEntriesPrefersAttachedEmptyDraft(t *testing.T) {
	t1 := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(2 * time.Minute)

	entries := []contracthub.SessionEntry{
		{SessionID: "s-seelex-attached", State: contracthub.SessionStateDormant, LastActiveAt: t1},
		{SessionID: "s-unbound-late-live", State: contracthub.SessionStateActive, LastActiveAt: t2},
	}

	got := VisibleCatalogEntries(entries, map[string]bool{"s-seelex-attached": true})
	if len(got) != 1 || got[0].SessionID != "s-seelex-attached" {
		t.Fatalf("VisibleCatalogEntries = %+v, want only attached [s-seelex-attached]", got)
	}
}

func TestVisibleCatalogEntriesPreservesRealBusyAndPinnedSessions(t *testing.T) {
	t1 := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Minute)

	entries := []contracthub.SessionEntry{
		{SessionID: "s-history", State: contracthub.SessionStateDormant, LastSeq: 2, LastActiveAt: t1},
		{SessionID: "s-titled", State: contracthub.SessionStateDormant, Title: "Dot 私聊", LastActiveAt: t1},
		{SessionID: "s-pinned", State: contracthub.SessionStateDormant, PinReasons: []contracthub.PinReason{contracthub.PinReasonUserPinned}, LastActiveAt: t1},
		{SessionID: "s-busy", State: contracthub.SessionStateActive, BusyReasons: []contracthub.BusyReason{contracthub.BusyReasonTurnActive}, LastActiveAt: t1},
		{SessionID: "s-sub", State: contracthub.SessionStateActive, SubsessionCount: 1, LastActiveAt: t1},
		{SessionID: "s-draft-old", State: contracthub.SessionStateActive, LastActiveAt: t1},
		{SessionID: "s-draft-new", State: contracthub.SessionStateDormant, LastActiveAt: t2},
	}

	got := VisibleCatalogEntries(entries, nil)
	if len(got) != 6 {
		t.Fatalf("VisibleCatalogEntries count=%d (%+v), want 6", len(got), got)
	}
	for _, entry := range got {
		if entry.SessionID == "s-draft-old" {
			t.Fatalf("older empty draft s-draft-old should have been hidden: %+v", got)
		}
	}
}

func TestIsPrunableEmptyDraftRequiresDormantAndNoLiveHost(t *testing.T) {
	dormant := contracthub.SessionEntry{SessionID: "s-1", State: contracthub.SessionStateDormant}
	active := contracthub.SessionEntry{SessionID: "s-2", State: contracthub.SessionStateActive}
	busy := contracthub.SessionEntry{
		SessionID:   "s-3",
		State:       contracthub.SessionStateDormant,
		BusyReasons: []contracthub.BusyReason{contracthub.BusyReasonAwaitingApproval},
	}

	if !IsPrunableEmptyDraft(dormant, false) {
		t.Fatal("dormant empty draft without live host should be prunable")
	}
	if IsPrunableEmptyDraft(dormant, true) {
		t.Fatal("draft with live host must not be prunable")
	}
	if IsPrunableEmptyDraft(active, false) {
		t.Fatal("non-dormant draft must not be prunable")
	}
	if IsPrunableEmptyDraft(busy, false) {
		t.Fatal("draft with durable busy reason must not be prunable")
	}
}
