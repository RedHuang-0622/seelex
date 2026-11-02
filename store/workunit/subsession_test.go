package workunit

// subsession_test.go — 阶段 4 落盘形状的四条判据：
//   ① 带 Subsession 的记录写→读逐格相等；
//   ② 老记录（无该键）读回零值、不报错、SchemaVersion 仍是 1；
//   ③ Subsession 为 nil 时 JSON 里不出现该键，且能回读；
//   ④ 字段全空时 omitempty 生效（空身份落成 `{}`，不带六个空串/零值键）。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// TestSubsessionStampRoundTrip ①：写一份带 Subs stamp 的记录 → 读回来逐格相等。
func TestSubsessionStampRoundTrip(t *testing.T) {
	root := t.TempDir()
	store := New(root)
	want := &SubsessionStamp{
		PID:        4242,
		Role:       "arch",
		Kind:       "teammate",
		ParentUPID: "local:session:main-uuid",
		WorkItemID: "wi-m4-record",
		ExitCode:   3,
	}
	record := Record{
		NodeID: "node-m4", SessionID: "arch-wi-m4-record", MainSessionID: "main",
		Goal: "落盘形状", Status: "done", Subsession: want,
	}
	if err := store.Write(record); err != nil {
		t.Fatalf("write: %v", err)
	}

	// 形态判据：一子会话一文件，文件名就是既有 FileName 规则，且目录里只有这一份。
	path := filepath.Join(root, DirName, FileName("main", "arch-wi-m4-record"))
	payload, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("record must land at %s: %v", path, err)
	}
	entries, err := os.ReadDir(filepath.Join(root, DirName))
	if err != nil || len(entries) != 1 {
		t.Fatalf("single file per subsession: entries=%v err=%v", entries, err)
	}
	var probe map[string]any
	if err := json.Unmarshal(payload, &probe); err != nil {
		t.Fatalf("one record = one JSON object: %v", err)
	}

	loaded, err := store.Read("main", "arch-wi-m4-record")
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if loaded.Subsession == nil {
		t.Fatalf("subsession stamp lost on the way back: %s", payload)
	}
	if got := *loaded.Subsession; !reflect.DeepEqual(got, *want) {
		t.Fatalf("stamp mismatch\n got: %+v\nwant: %+v", got, *want)
	}
	// SchemaVersion 未被新字段推动。
	if loaded.SchemaVersion != SchemaVersion || SchemaVersion != 1 {
		t.Fatalf("schema version must stay 1, got record=%d const=%d", loaded.SchemaVersion, SchemaVersion)
	}
}

// TestLegacyRecordWithoutSubsessionStamp ②：读一份**老**记录（无 subs stamp）→ 零值不报错。
func TestLegacyRecordWithoutSubsessionStamp(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, DirName)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	// 加固之前写下的形状：没有 subsession 键（也没有 unit 键）。
	legacy := `{"schema_version":1,"node_id":"node-old","session_id":"sub-old",` +
		`"main_session_id":"main","goal":"旧记录","status":"done",` +
		`"summary":"ok","history":[],"updated_at":"2026-01-02T03:04:05Z"}`
	if err := os.WriteFile(filepath.Join(dir, FileName("main", "sub-old")), []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}

	store := New(root)
	loaded, err := store.Read("main", "sub-old")
	if err != nil {
		t.Fatalf("legacy record must stay readable: %v", err)
	}
	if loaded.Subsession != nil {
		t.Fatalf("legacy record must read back nil stamp, got %+v", loaded.Subsession)
	}
	if loaded.SchemaVersion != 1 {
		t.Fatalf("legacy schema version = %d, want 1", loaded.SchemaVersion)
	}
	if loaded.NodeID != "node-old" || loaded.Status != "done" || loaded.Summary != "ok" {
		t.Fatalf("legacy fields changed: %+v", loaded)
	}
	// 老记录也进得了主会话索引（List 不因新格缺席而跳过它）。
	records, err := store.List()
	if err != nil || len(records) != 1 || records[0].NodeID != "node-old" {
		t.Fatalf("legacy record lost from index: %#v, %v", records, err)
	}
}

// TestNilSubsessionAbsentFromJSON ③：Subsession 为 nil 时序列化后 JSON 里**不出现**该键且能回读。
func TestNilSubsessionAbsentFromJSON(t *testing.T) {
	record := Record{
		SchemaVersion: SchemaVersion, NodeID: "node-nil", SessionID: "sub-nil",
		MainSessionID: "main", Goal: "no stamp", Status: "running",
	}
	payload, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("nil stamp record JSON: %s", payload)
	if strings.Contains(string(payload), "subsession") {
		t.Fatalf("nil stamp must not emit the key: %s", payload)
	}

	var back Record
	if err := json.Unmarshal(payload, &back); err != nil {
		t.Fatal(err)
	}
	if back.Subsession != nil {
		t.Fatalf("read back of keyless record = %+v, want nil", back.Subsession)
	}

	// 走完整落盘回路也必须回读成 nil（原子写不改这条判据）。
	store := New(t.TempDir())
	if err := store.Write(record); err != nil {
		t.Fatal(err)
	}
	if loaded, err := store.Read("main", "sub-nil"); err != nil || loaded.Subsession != nil {
		t.Fatalf("store round trip of nil stamp = %+v, %v", loaded.Subsession, err)
	}
}

// TestSubsessionStampOmitempty ④：字段都空时 omitempty 生效（空身份落成 `{}`）。
func TestSubsessionStampOmitempty(t *testing.T) {
	stamp, err := json.Marshal(&SubsessionStamp{})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("empty stamp JSON: %s", stamp)
	if string(stamp) != "{}" {
		t.Fatalf("empty stamp must serialize to {}, got %s", stamp)
	}

	payload, err := json.Marshal(Record{
		SchemaVersion: SchemaVersion, NodeID: "node-empty", SessionID: "sub-empty",
		MainSessionID: "main", Goal: "empty stamp", Status: "running",
		Subsession: &SubsessionStamp{},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("empty stamp record JSON: %s", payload)
	if !strings.Contains(string(payload), `"subsession":{}`) {
		t.Fatalf("empty stamp must land as an empty object: %s", payload)
	}
	// 个别字段只写一半时，其余键也必须缺席。
	partial, err := json.Marshal(&SubsessionStamp{PID: 7, Kind: "subagent"})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("partial stamp JSON: %s", partial)
	if string(partial) != `{"pid":7,"kind":"subagent"}` {
		t.Fatalf("omitempty must drop the unset fields: %s", partial)
	}
}
