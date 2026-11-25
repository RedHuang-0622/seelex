package dot

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReadMissingRegistryIsEmpty(t *testing.T) {
	store := New()
	registry, err := store.Read(t.TempDir())
	if err != nil {
		t.Fatalf("空数据根读取失败：%v", err)
	}
	if registry.Configured {
		t.Fatal("不存在的注册表不得报 Configured=true")
	}
	if len(registry.Dots) != 0 {
		t.Fatalf("空注册表带了行：%+v", registry.Dots)
	}
}

func TestWriteReadRoundTrip(t *testing.T) {
	root := t.TempDir()
	store := New()
	now := time.Now().UTC().Truncate(time.Second)
	dots := []Dot{
		{ID: "dot-1", Name: "atlas", PluginName: "atlas", ProjectID: "p-1",
			ChannelRef:      &Ref{Platform: "telegram", ChatID: "42", Title: "值班群"},
			MasterSessionID: "s-master", Status: StatusBound,
			CreatedAt: now, UpdatedAt: now},
		{ID: "dot-2", Name: "scout", Status: StatusUnbound, CreatedAt: now},
	}
	for _, d := range dots {
		if err := store.WriteDotRecord(root, DotRecord{SchemaVersion: SchemaVersion, Dot: d, UpdatedAt: now}); err != nil {
			t.Fatalf("写 dot.json 失败：%v", err)
		}
	}
	if _, err := os.Stat(RegistryPath(root)); !os.IsNotExist(err) {
		t.Fatalf("写侧不得再创建旧 dot/dots.json（err=%v）", err)
	}
	back, err := store.Read(root)
	if err != nil {
		t.Fatalf("读注册表失败：%v", err)
	}
	if !back.Configured {
		t.Fatal("写过之后 Configured 应为 true")
	}
	if len(back.Dots) != 2 {
		t.Fatalf("行数不符：%+v", back.Dots)
	}
	// 按 Name 排序：atlas 在前。
	if back.Dots[0].Name != "atlas" || back.Dots[0].MasterSessionID != "s-master" {
		t.Fatalf("第一行不符：%+v", back.Dots[0])
	}
	if back.Dots[0].ChannelRef == nil || back.Dots[0].ChannelRef.Platform != "telegram" {
		t.Fatalf("渠道绑定丢失：%+v", back.Dots[0])
	}
	if err := store.DeleteDotRecord(root, "dot-2"); err != nil {
		t.Fatalf("DeleteDotRecord 失败：%v", err)
	}
	afterDel, err := store.Read(root)
	if err != nil || len(afterDel.Dots) != 1 || afterDel.Dots[0].ID != "dot-1" {
		t.Fatalf("删除后结果不符：%+v err=%v", afterDel.Dots, err)
	}
}

func TestNormalizeRejectsInvariantViolations(t *testing.T) {
	cases := []struct {
		name string
		dot  Dot
		want string
	}{
		{"bound 无 master", Dot{ID: "dot-1", Name: "atlas", Status: StatusBound}, "master"},
		{"unbound 残留 master", Dot{ID: "dot-1", Name: "atlas", MasterSessionID: "s-1", Status: StatusUnbound}, "残留"},
		{"状态词表外", Dot{ID: "dot-1", Name: "atlas", Status: "paused"}, "词表"},
		{"名字词表外", Dot{ID: "dot-1", Name: "Atlas!", Status: StatusUnbound}, "非法"},
		{"缺 id", Dot{Name: "atlas", Status: StatusUnbound}, "id"},
		{"渠道缺 chat_id", Dot{ID: "dot-1", Name: "atlas", Status: StatusUnbound,
			ChannelRef: &Ref{Platform: "telegram"}}, "chat_id"},
	}
	for _, item := range cases {
		_, err := Normalize(Registry{Dots: []Dot{item.dot}})
		if err == nil {
			t.Fatalf("%s：应被拒绝", item.name)
		}
		if !strings.Contains(err.Error(), item.want) {
			t.Fatalf("%s：错误文案缺 %q：%v", item.name, item.want, err)
		}
	}
}

func TestNormalizeRejectsDuplicateIDAndName(t *testing.T) {
	base := Dot{ID: "dot-1", Name: "atlas", Status: StatusUnbound}
	if _, err := Normalize(Registry{Dots: []Dot{base, {ID: "dot-1", Name: "scout", Status: StatusUnbound}}}); err == nil {
		t.Fatal("重复 ID 应被拒绝")
	}
	if _, err := Normalize(Registry{Dots: []Dot{base, {ID: "dot-2", Name: "atlas", Status: StatusUnbound}}}); err == nil {
		t.Fatal("重复名字应被拒绝")
	}
}

func TestEventsAppendReadAndCrashTail(t *testing.T) {
	root := t.TempDir()
	store := New()
	for _, event := range []Event{
		{Kind: EventCreated, DotID: "dot-1", Name: "atlas"},
		{Kind: EventBound, DotID: "dot-1", Detail: "telegram:42"},
		{Kind: EventUnbound, DotID: "dot-1", Detail: "master 删除"},
	} {
		if err := store.AppendEvent(root, event); err != nil {
			t.Fatalf("追加事件失败：%v", err)
		}
	}
	events, err := store.ReadEvents(root)
	if err != nil {
		t.Fatalf("读事件失败：%v", err)
	}
	if len(events) != 3 || events[0].Kind != EventCreated || events[2].Kind != EventUnbound {
		t.Fatalf("事件账本不符：%+v", events)
	}
	if events[0].At == "" {
		t.Fatal("写侧应补 At 时间戳")
	}
	// 崩溃残尾：末尾半行必须被跳过（账本语义：残尾行从未提交）。
	path := EventsPath(root)
	file, _ := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0o600)
	_, _ = file.WriteString(`{"at":"2026-11-21T00:00:00Z","kind":"crash`)
	_ = file.Close()
	events, err = store.ReadEvents(root)
	if err != nil {
		t.Fatalf("残尾读取失败（应跳过）：%v", err)
	}
	if len(events) != 3 {
		t.Fatalf("残尾被当成事件：%+v", events)
	}
}

func TestAppendEventRejectsUnknownKind(t *testing.T) {
	store := New()
	if err := store.AppendEvent(t.TempDir(), Event{Kind: "rebound", DotID: "dot-1"}); err == nil {
		t.Fatal("未知事件 kind 应被拒绝")
	}
}

func TestRegistryPathLayout(t *testing.T) {
	root := t.TempDir()
	if got, want := RegistryPath(root), filepath.Join(root, "dot", "dots.json"); got != want {
		t.Fatalf("RegistryPath = %s，期望 %s", got, want)
	}
	if got, want := LegacyEventsPath(root), filepath.Join(root, "dot", "dot-events.jsonl"); got != want {
		t.Fatalf("LegacyEventsPath = %s，期望 %s", got, want)
	}
	if got, want := EventsPath(root), filepath.Join(root, "dots", "_audit", "dot-events.jsonl"); got != want {
		t.Fatalf("EventsPath = %s，期望 %s", got, want)
	}
}

// TestNoWritePathToLegacyDotDir 退场门禁：锁定 store/dot 生产代码没有任何写路径指向旧 dot/ 目录。
func TestNoWritePathToLegacyDotDir(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		raw, err := os.ReadFile(name)
		if err != nil {
			t.Fatalf("ReadFile(%s): %v", name, err)
		}
		text := string(raw)
		if strings.Contains(text, "func (s *Store) Write(") {
			t.Fatalf("%s 仍保留已退役的 Store.Write 方法", name)
		}
		if strings.Contains(text, "WriteAtomic(RegistryPath") || strings.Contains(text, "WriteAtomic(LegacyEventsPath") {
			t.Fatalf("%s 仍存在向旧 dot/ 目录的写路径", name)
		}
	}
}

func TestCountBound(t *testing.T) {
	registry := Registry{Dots: []Dot{
		{ID: "1", Name: "a", Status: StatusBound, MasterSessionID: "s"},
		{ID: "2", Name: "b", Status: StatusBound, MasterSessionID: "s2"},
		{ID: "3", Name: "c", Status: StatusUnbound},
	}}
	if got := CountBound(registry); got != 2 {
		t.Fatalf("CountBound = %d，期望 2", got)
	}
}
