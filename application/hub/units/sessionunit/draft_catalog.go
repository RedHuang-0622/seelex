package sessionunit

import (
	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// draft_catalog.go —— 会话目录空草稿判据在 sessionunit 侧的**兼容转发面**。
//
// 唯一实现已下沉到板侧聚合根 `application/hub`（session_catalog.go）：传输层
// `application/hub/server` 不允许直接 import unit 包，而读面必须与 unit 复用同一份
// “什么是空草稿”判据。这里保留同名函数只为不改变 sessionunit 的既有 API 与测试；
// 禁止在本文件里写任何判据——谁加第一个 `if`，谁就制造了第二份实现。

// IsCatalogEmptyDraft forwards to apphub.IsCatalogEmptyDraft (single owner).
func IsCatalogEmptyDraft(entry contracthub.SessionEntry) bool {
	return apphub.IsCatalogEmptyDraft(entry)
}

// IsPrunableEmptyDraft forwards to apphub.IsPrunableEmptyDraft (single owner).
func IsPrunableEmptyDraft(entry contracthub.SessionEntry, hasLiveHost bool) bool {
	return apphub.IsPrunableEmptyDraft(entry, hasLiveHost)
}

// VisibleCatalogEntries forwards to apphub.VisibleCatalogEntries (single owner).
func VisibleCatalogEntries(entries []contracthub.SessionEntry, attached map[string]bool) []contracthub.SessionEntry {
	return apphub.VisibleCatalogEntries(entries, attached)
}

// EntryNewer forwards to apphub.EntryNewer (single owner).
func EntryNewer(a, b contracthub.SessionEntry) bool {
	return apphub.EntryNewer(a, b)
}
