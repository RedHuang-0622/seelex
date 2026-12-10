package hub

import (
	"strings"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// session_catalog.go —— 会话目录的空草稿判据与可见性投影（唯一实现）。
//
// 归属：板侧聚合根 `application/hub`。为什么不放在 `units/sessionunit`：
// 传输层 `application/hub/server` 只允许直接 import `contract/*` 与
// `application/hub` 根包（门禁 test/hub_server_transport_test.go）；
// `session.list` / `pruneEmptyDrafts` / `repairDraftWatermarks` 必须复用
// 同一份“什么是空草稿”判据，因此判据下沉到根包，传输层与 unit 都消费这一份。
// `units/sessionunit` 保留同名转发（draft_catalog.go），保证 unit 侧 API 与既有
// 测试不变——实现只有这里一处。

// IsCatalogEmptyDraft reports whether an enriched session entry is an
// unmaterialized empty draft ("新会话") for sidebar catalog visibility.
//
// Unlike IsUnmaterializedEmptyDraft (which governs lazy sessiond spawning and
// requires dormant + no live host), catalog deduplication intentionally ignores
// host liveness and state: an empty draft that was woken by a read-only panel
// RPC or session.resume still has zero persisted events (LastSeq == 0), no
// title, no pins, no active busy reasons, and no subsessions. Treating it as a
// non-draft would leave two blank "新会话" rows visible simultaneously (e.g.,
// one under a workspace and one under "未关联会话").
func IsCatalogEmptyDraft(entry contracthub.SessionEntry) bool {
	return entry.LastSeq == 0 &&
		strings.TrimSpace(entry.Title) == "" &&
		len(entry.PinReasons) == 0 &&
		len(entry.BusyReasons) == 0 &&
		entry.SubsessionCount == 0 &&
		len(entry.Subsessions) == 0
}

// IsPrunableEmptyDraft reports whether an empty draft is safe for background
// garbage collection: it must be an empty catalog draft, dormant, and without a
// live sessiond host holding a lease.
func IsPrunableEmptyDraft(entry contracthub.SessionEntry, hasLiveHost bool) bool {
	return !hasLiveHost &&
		entry.State == contracthub.SessionStateDormant &&
		IsCatalogEmptyDraft(entry)
}

// VisibleCatalogEntries projects the user-visible session catalog, keeping at
// most one empty draft visible while leaving older empty drafts silently in the
// index for direct-SID recovery or bounded GC.
//
// Selection priority among empty drafts:
//  1. An empty draft explicitly attached by a frontend observer (attached[sid])
//     beats unattached drafts, preventing a late-registering background draft
//     from hiding the user's currently selected draft (which would otherwise
//     cause the frontend to re-inject a second row).
//  2. Within the same attachment tier, the newest entry wins (EntryNewer).
func VisibleCatalogEntries(entries []contracthub.SessionEntry, attached map[string]bool) []contracthub.SessionEntry {
	chosenDraftIdx := -1
	chosenAttached := false
	for i, entry := range entries {
		if !IsCatalogEmptyDraft(entry) {
			continue
		}
		isAttached := attached[entry.SessionID]
		if chosenDraftIdx < 0 ||
			(isAttached && !chosenAttached) ||
			(isAttached == chosenAttached && EntryNewer(entry, entries[chosenDraftIdx])) {
			chosenDraftIdx = i
			chosenAttached = isAttached
		}
	}
	if chosenDraftIdx < 0 {
		return entries
	}
	kept := make([]contracthub.SessionEntry, 0, len(entries))
	for i, entry := range entries {
		if IsCatalogEmptyDraft(entry) && i != chosenDraftIdx {
			continue
		}
		kept = append(kept, entry)
	}
	return kept
}

// EntryNewer reports whether a is more recently active than b using
// LastActiveAt (falling back to UpdatedAt) and deterministic SessionID
// tie-breaking.
func EntryNewer(a, b contracthub.SessionEntry) bool {
	ta := a.LastActiveAt
	if ta.IsZero() {
		ta = a.UpdatedAt
	}
	tb := b.LastActiveAt
	if tb.IsZero() {
		tb = b.UpdatedAt
	}
	if !ta.Equal(tb) {
		return ta.After(tb)
	}
	return a.SessionID > b.SessionID
}
