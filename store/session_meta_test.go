package store

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
)

// TestSessionMetaStoreRoundTrip 验证项目级展示元数据 blob：读写、清除、项目隔离，
// 以及最关键的一条 —— 承载 blob 的伪会话键不得出现在会话目录里（不造幽灵会话）。
func TestSessionMetaStoreRoundTrip(t *testing.T) {
	for _, backend := range []string{storageLayoutName} {
		t.Run(backend, func(t *testing.T) {
			router := newSessionGranularRouter(t)
			store := NewSessionGranularStore(router)
			meta := NewSessionMetaStore(router)

			if err := store.SaveSession("project-meta", Record{ID: "sess-a", Kind: KindMain, Status: StatusIdle}); err != nil {
				t.Fatalf("save sess-a: %v", err)
			}
			if err := store.SaveSession("", Record{ID: "sess-b", Kind: KindMain, Status: StatusIdle}); err != nil {
				t.Fatalf("save sess-b: %v", err)
			}

			if _, err := meta.Set("project-meta", "sess-a", SessionDisplayMeta{Pinned: true, Alias: "线上排查", SortOrder: 3}); err != nil {
				t.Fatalf("set meta: %v", err)
			}
			// 默认项目（未关联会话）也要能存：键空间按项目分开。
			if _, err := meta.Set("", "sess-b", SessionDisplayMeta{Pinned: true}); err != nil {
				t.Fatalf("set unassociated meta: %v", err)
			}

			metas, err := meta.Meta("project-meta")
			if err != nil {
				t.Fatalf("meta read: %v", err)
			}
			if got := metas["sess-a"]; !got.Pinned || got.Alias != "线上排查" || got.SortOrder != 3 {
				t.Fatalf("sess-a meta = %+v, want pinned/alias/order persisted", got)
			}
			if _, ok := metas["sess-b"]; ok {
				t.Fatal("project blob leaked another project's session meta")
			}

			// 零值即清除条目，而不是留下一条空记录。
			if _, err := meta.Set("project-meta", "sess-a", SessionDisplayMeta{}); err != nil {
				t.Fatalf("clear meta: %v", err)
			}
			if metas, err = meta.Meta("project-meta"); err != nil || len(metas) != 0 {
				t.Fatalf("meta after clear = %+v err=%v, want empty", metas, err)
			}

			// 目录枚举只看有 manifest 的会话目录：伪键不得变成会话。
			listed, err := store.SessionsOf("project-meta")
			if err != nil {
				t.Fatalf("SessionsOf: %v", err)
			}
			for _, info := range listed {
				if info.ID != "sess-a" {
					t.Fatalf("project directory contains unexpected session %q", info.ID)
				}
			}
			// 删除真实会话不影响 blob（两者键空间不同）。
			if err := store.Delete("project-meta", "sess-a"); err != nil {
				t.Fatalf("delete session: %v", err)
			}
			if _, err := meta.Meta("project-meta"); err != nil {
				t.Fatalf("meta read after delete: %v", err)
			}
		})
	}
}

// TestSessionMetaStoreConcurrentSets 并发写同项目不同会话（-race）：读改写必须
// 串行化，否则后一个写会覆盖前一个的条目。
func TestSessionMetaStoreConcurrentSets(t *testing.T) {
	router := newSessionGranularRouter(t)
	meta := NewSessionMetaStore(router)
	const writers = 8
	var group sync.WaitGroup
	for index := 0; index < writers; index++ {
		group.Add(1)
		go func(index int) {
			defer group.Done()
			sessionID := fmt.Sprintf("sess-%d", index)
			if _, err := meta.Set("project-concurrent", sessionID, SessionDisplayMeta{SortOrder: index + 1}); err != nil {
				t.Errorf("set %s: %v", sessionID, err)
			}
		}(index)
	}
	group.Wait()

	metas, err := meta.Meta("project-concurrent")
	if err != nil {
		t.Fatalf("meta read: %v", err)
	}
	if len(metas) != writers {
		t.Fatalf("stored entries = %d, want %d（并发读改写丢失更新）", len(metas), writers)
	}
}

// TestSessionMetaStorePermissionProfileIsolation：会话级权限模式与展示元数据共用
// 一份项目 blob，但两个写面必须互不覆盖：置顶写入/清除都不得动模式；模式写入/清除
// 也不得动置顶与排序位。模式是"跨重启记住用户这一 session 的权限设置"的存储面。
func TestSessionMetaStorePermissionProfileIsolation(t *testing.T) {
	router := newSessionGranularRouter(t)
	meta := NewSessionMetaStore(router)

	if _, err := meta.SetPermissionProfile("project-profile", "sess-a", "full"); err != nil {
		t.Fatalf("set profile: %v", err)
	}
	if profile, err := meta.PermissionProfile("project-profile", "sess-a"); err != nil || profile != "full" {
		t.Fatalf("profile = %q err=%v, want full", profile, err)
	}

	// 展示写入保留模式。
	if _, err := meta.Set("project-profile", "sess-a", SessionDisplayMeta{Pinned: true, SortOrder: 2}); err != nil {
		t.Fatalf("set display meta: %v", err)
	}
	metas, err := meta.Meta("project-profile")
	if err != nil {
		t.Fatalf("meta read: %v", err)
	}
	if got := metas["sess-a"]; got.PermissionProfile != "full" || !got.Pinned || got.SortOrder != 2 {
		t.Fatalf("meta after display write = %+v, want profile kept + display written", got)
	}

	// 清展示字段（零值）不得删除带模式的条目。
	if _, err := meta.Set("project-profile", "sess-a", SessionDisplayMeta{}); err != nil {
		t.Fatalf("clear display meta: %v", err)
	}
	metas, err = meta.Meta("project-profile")
	if err != nil {
		t.Fatalf("meta read: %v", err)
	}
	if got := metas["sess-a"]; got.PermissionProfile != "full" || got.Pinned || got.Alias != "" || got.SortOrder != 0 {
		t.Fatalf("meta after display clear = %+v, want profile kept + display zeroed", got)
	}

	// 模式写入保留展示字段。
	if _, err := meta.Set("project-profile", "sess-a", SessionDisplayMeta{Alias: "排查"}); err != nil {
		t.Fatalf("set alias: %v", err)
	}
	if _, err := meta.SetPermissionProfile("project-profile", "sess-a", "auto_high"); err != nil {
		t.Fatalf("set profile again: %v", err)
	}
	metas, err = meta.Meta("project-profile")
	if err != nil {
		t.Fatalf("meta read: %v", err)
	}
	if got := metas["sess-a"]; got.PermissionProfile != "auto_high" || got.Alias != "排查" {
		t.Fatalf("meta after profile rewrite = %+v, want alias kept + profile updated", got)
	}

	// 清模式：条目仍有别名 → 留下；别名也清掉 → 条目消失（不留空记录）。
	if _, err := meta.SetPermissionProfile("project-profile", "sess-a", ""); err != nil {
		t.Fatalf("clear profile: %v", err)
	}
	if metas, err = meta.Meta("project-profile"); err != nil || metas["sess-a"].Alias != "排查" || metas["sess-a"].PermissionProfile != "" {
		t.Fatalf("meta after profile clear = %+v err=%v, want alias kept", metas, err)
	}
	if _, err := meta.Set("project-profile", "sess-a", SessionDisplayMeta{}); err != nil {
		t.Fatalf("clear everything: %v", err)
	}
	if metas, err = meta.Meta("project-profile"); err != nil || len(metas) != 0 {
		t.Fatalf("meta after full clear = %+v err=%v, want empty", metas, err)
	}
}

// TestSessionMetaStoreAllowDesktopIsolation：「允许操作电脑」是独立开关——写它不动
// 模式，写模式也不动它；缺省为 false。
func TestSessionMetaStoreAllowDesktopIsolation(t *testing.T) {
	router := newSessionGranularRouter(t)
	meta := NewSessionMetaStore(router)

	if allow, err := meta.PermissionAllowDesktop("project-desktop", "sess-a"); err != nil || allow {
		t.Fatalf("default allowDesktop = %v err=%v, want false", allow, err)
	}
	if _, err := meta.SetPermissionAllowDesktop("project-desktop", "sess-a", true); err != nil {
		t.Fatalf("set allow desktop: %v", err)
	}
	if _, err := meta.SetPermissionProfile("project-desktop", "sess-a", "plan"); err != nil {
		t.Fatalf("set profile: %v", err)
	}
	metas, err := meta.Meta("project-desktop")
	if err != nil {
		t.Fatalf("meta read: %v", err)
	}
	if got := metas["sess-a"]; !got.PermissionAllowDesktop || got.PermissionProfile != "plan" {
		t.Fatalf("meta = %+v, want desktop on + profile plan", got)
	}
	if _, err := meta.SetPermissionProfile("project-desktop", "sess-a", "full"); err != nil {
		t.Fatalf("set profile again: %v", err)
	}
	metas, err = meta.Meta("project-desktop")
	if err != nil {
		t.Fatalf("meta read: %v", err)
	}
	if got := metas["sess-a"]; !got.PermissionAllowDesktop || got.PermissionProfile != "full" {
		t.Fatalf("profile write touched desktop: %+v", got)
	}
	if _, err := meta.SetPermissionAllowDesktop("project-desktop", "sess-a", false); err != nil {
		t.Fatalf("clear allow desktop: %v", err)
	}
	metas, err = meta.Meta("project-desktop")
	if err != nil {
		t.Fatalf("meta read: %v", err)
	}
	if got := metas["sess-a"]; got.PermissionAllowDesktop || got.PermissionProfile != "full" {
		t.Fatalf("desktop clear touched profile: %+v", got)
	}
}

// TestSessionMetaStoreAllowNetIsolation：「允许联网」是独立开关——写它不动模式、不动
// 「允许操作电脑」，写模式也不动它；缺省为 false；关掉后条目在无其它信息时清空。
func TestSessionMetaStoreAllowNetIsolation(t *testing.T) {
	router := newSessionGranularRouter(t)
	meta := NewSessionMetaStore(router)

	if allow, err := meta.PermissionAllowNet("project-net", "sess-a"); err != nil || allow {
		t.Fatalf("default allowNet = %v err=%v, want false", allow, err)
	}
	if _, err := meta.SetPermissionAllowNet("project-net", "sess-a", true); err != nil {
		t.Fatalf("set allow net: %v", err)
	}
	if _, err := meta.SetPermissionProfile("project-net", "sess-a", "plan"); err != nil {
		t.Fatalf("set profile: %v", err)
	}
	if _, err := meta.SetPermissionAllowDesktop("project-net", "sess-a", true); err != nil {
		t.Fatalf("set allow desktop: %v", err)
	}
	metas, err := meta.Meta("project-net")
	if err != nil {
		t.Fatalf("meta read: %v", err)
	}
	if got := metas["sess-a"]; !got.PermissionAllowNet || !got.PermissionAllowDesktop || got.PermissionProfile != "plan" {
		t.Fatalf("meta = %+v, want net+desktop on and profile plan", got)
	}
	if _, err := meta.SetPermissionAllowNet("project-net", "sess-a", false); err != nil {
		t.Fatalf("clear allow net: %v", err)
	}
	if _, err := meta.SetPermissionAllowDesktop("project-net", "sess-a", false); err != nil {
		t.Fatalf("clear allow desktop: %v", err)
	}
	if _, err := meta.SetPermissionProfile("project-net", "sess-a", ""); err != nil {
		t.Fatalf("clear profile: %v", err)
	}
	if metas, err = meta.Meta("project-net"); err != nil || len(metas) != 0 {
		t.Fatalf("meta after clearing all switches = %+v err=%v, want empty (Empty() must include PermissionAllowNet)", metas, err)
	}
}

// TestSessionMetaStorePermissionProfileReadsLegacyTier：旧会话只有 permission_tier
// 时，读面把它原样返回（由消费方经唯一映射函数折算成模式）；写入模式后旧键消失，
// 不会再产生第二份状态。
func TestSessionMetaStorePermissionProfileReadsLegacyTier(t *testing.T) {
	router := newSessionGranularRouter(t)
	meta := NewSessionMetaStore(router)

	// 直接落一份"旧格式"blob（模拟历史会话）：只有 permission_tier。
	legacy := map[string]SessionDisplayMeta{
		"sess-legacy": {PermissionTier: "auto"},
	}
	payload, err := json.Marshal(legacy)
	if err != nil {
		t.Fatalf("marshal legacy: %v", err)
	}
	if err := router.SaveSessionDisplayMetaWorkspace("project-legacy", payload); err != nil {
		t.Fatalf("save legacy blob: %v", err)
	}

	if profile, err := meta.PermissionProfile("project-legacy", "sess-legacy"); err != nil || profile != "auto" {
		t.Fatalf("legacy read = %q err=%v, want raw legacy tier auto（映射由消费方注入）", profile, err)
	}

	// 写入模式：只写 permission_profile，旧 permission_tier 被清空。
	if _, err := meta.SetPermissionProfile("project-legacy", "sess-legacy", "auto_high"); err != nil {
		t.Fatalf("set profile: %v", err)
	}
	metas, err := meta.Meta("project-legacy")
	if err != nil {
		t.Fatalf("meta read: %v", err)
	}
	entry := metas["sess-legacy"]
	if entry.PermissionProfile != "auto_high" || entry.PermissionTier != "" {
		t.Fatalf("meta after write = %+v, want profile written and legacy tier cleared", entry)
	}
	raw, err := router.LoadSessionDisplayMetaWorkspace("project-legacy")
	if err != nil {
		t.Fatalf("load raw blob: %v", err)
	}
	if strings.Contains(string(raw), `"permission_tier"`) {
		t.Fatalf("写入仍产生 legacy permission_tier：%s", string(raw))
	}
}

func TestSessionMetaStoreMigrateSession(t *testing.T) {
	router := newTestRouter(t)
	meta := NewSessionMetaStore(router)

	if _, err := meta.Set("", "sess-m1", SessionDisplayMeta{Pinned: true, Alias: "draft-name", SortOrder: 3}); err != nil {
		t.Fatalf("set source display: %v", err)
	}
	if _, err := meta.SetPermissionProfile("", "sess-m1", "plan"); err != nil {
		t.Fatalf("set source profile: %v", err)
	}
	if _, err := meta.SetPermissionAllowDesktop("project-bound", "sess-m1", true); err != nil {
		t.Fatalf("set target desktop: %v", err)
	}
	if _, err := meta.Set("project-bound", "sess-m1", SessionDisplayMeta{Alias: "bound-name"}); err != nil {
		t.Fatalf("set target alias: %v", err)
	}

	migrated, err := meta.MigrateSession("", "project-bound", "sess-m1")
	if err != nil || !migrated {
		t.Fatalf("MigrateSession = (%v, %v), want (true, nil)", migrated, err)
	}

	bound, err := meta.Meta("project-bound")
	if err != nil {
		t.Fatalf("Meta(project-bound): %v", err)
	}
	got := bound["sess-m1"]
	if !got.Pinned || got.Alias != "bound-name" || got.SortOrder != 3 || got.PermissionProfile != "plan" || !got.PermissionAllowDesktop {
		t.Fatalf("merged target meta = %+v", got)
	}

	unbound, err := meta.Meta("")
	if err != nil {
		t.Fatalf("Meta(\"\"): %v", err)
	}
	if _, exists := unbound["sess-m1"]; exists {
		t.Fatalf("source entry should be removed after migration, got %+v", unbound["sess-m1"])
	}

	migrated2, err := meta.MigrateSession("", "project-bound", "sess-m1")
	if err != nil || migrated2 {
		t.Fatalf("2nd MigrateSession = (%v, %v), want (false, nil)", migrated2, err)
	}
}
