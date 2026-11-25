package hub

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// 本文件是索引重建的应用层判据（wi-p3-reindex）：
//   - 盘上事实 → 索引行（title/updated_at/last_seq）与推送 seq 起点；
//   - 单条失败（目录坏 / 索引写不进）不拖垮整体，且 seq 起点照样灌进去
//     （seq 安全优先于派生数据）；
//   - 数据根整体读不出来 → 报告里有一条失败，但重建本身不报错。

type fakeScanner struct {
	scan StoreScan
	err  error
}

func (f fakeScanner) ScanSessions(context.Context) (StoreScan, error) { return f.scan, f.err }

type seededCall struct {
	sessionID string
	lastSeq   uint64
}

type fakeSeeder struct{ calls []seededCall }

func (f *fakeSeeder) SeedSeq(sessionID string, lastSeq uint64) {
	f.calls = append(f.calls, seededCall{sessionID: sessionID, lastSeq: lastSeq})
}

// failingIndex 让指定会话的 Put 失败（其余照常）。
type failingIndex struct {
	*MemoryIndex
	failFor map[string]bool
}

func (f failingIndex) Put(ctx context.Context, entry contracthub.SessionEntry) error {
	if f.failFor[entry.SessionID] {
		return errors.New("注入的写索引失败")
	}
	return f.MemoryIndex.Put(ctx, entry)
}

func TestReindexRebuildsIndexAndSeedsSeq(t *testing.T) {
	index := NewMemoryIndex()
	seeder := &fakeSeeder{}
	updatedAt := time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)
	report, err := Reindex(context.Background(), ReindexOptions{
		Scanner: fakeScanner{scan: StoreScan{
			Sessions: []StoreSession{
				{SessionID: "sess-a", Title: "会话甲", UpdatedAt: updatedAt, LastSeq: 3},
				{SessionID: "sess-b", Title: "会话乙", UpdatedAt: updatedAt, LastSeq: 7},
				{SessionID: "sess-c", Title: "会话丙", UpdatedAt: updatedAt, LastSeq: 0},
			},
			Failures: []StoreScanFailure{{Path: "project-x/session-y", Reason: "guide.json 损坏"}},
		}},
		Index:  index,
		Seeder: seeder,
	})
	if err != nil {
		t.Fatalf("Reindex: %v", err)
	}
	if report.Scanned != 4 || report.Indexed != 3 || report.Seeded != 3 {
		t.Fatalf("报告不符: %+v", report)
	}
	if len(report.Failures) != 1 || report.Failures[0].Path != "project-x/session-y" {
		t.Fatalf("扫描失败没有进报告: %+v", report.Failures)
	}

	entries, err := index.List(context.Background())
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(entries) != 3 {
		t.Fatalf("索引 %d 行 want 3: %+v", len(entries), entries)
	}
	byID := make(map[string]contracthub.SessionEntry, len(entries))
	for _, entry := range entries {
		byID[entry.SessionID] = entry
	}
	for sessionID, wantSeq := range map[string]uint64{"sess-a": 3, "sess-b": 7, "sess-c": 0} {
		entry, ok := byID[sessionID]
		if !ok {
			t.Fatalf("索引里缺少 %q", sessionID)
		}
		if entry.LastSeq != wantSeq {
			t.Errorf("%s last_seq=%d want %d", sessionID, entry.LastSeq, wantSeq)
		}
		if entry.State != contracthub.SessionStateDormant {
			t.Errorf("%s state=%q want dormant（冷启动时没有宿主在跑）", sessionID, entry.State)
		}
		if entry.Busy() {
			t.Errorf("%s 被标成 busy：busy 理由只能由运行期事实写入，不许从盘上猜", sessionID)
		}
	}
	if byID["sess-a"].Title != "会话甲" || !byID["sess-a"].UpdatedAt.Equal(updatedAt) {
		t.Errorf("sess-a 元数据不符: %+v", byID["sess-a"])
	}
	if len(seeder.calls) != 3 {
		t.Fatalf("seq 起点灌了 %d 次 want 3: %+v", len(seeder.calls), seeder.calls)
	}
	seeded := make(map[string]uint64, len(seeder.calls))
	for _, call := range seeder.calls {
		seeded[call.sessionID] = call.lastSeq
	}
	for sessionID, wantSeq := range map[string]uint64{"sess-a": 3, "sess-b": 7, "sess-c": 0} {
		if seeded[sessionID] != wantSeq {
			t.Errorf("%s 灌入的 seq 起点=%d want %d", sessionID, seeded[sessionID], wantSeq)
		}
	}
	t.Logf("重建报告: %+v", report)
}

func TestReindexSeedsSeqEvenWhenIndexWriteFails(t *testing.T) {
	index := failingIndex{MemoryIndex: NewMemoryIndex(), failFor: map[string]bool{"sess-b": true}}
	seeder := &fakeSeeder{}
	report, err := Reindex(context.Background(), ReindexOptions{
		Scanner: fakeScanner{scan: StoreScan{Sessions: []StoreSession{
			{SessionID: "sess-a", LastSeq: 2},
			{SessionID: "sess-b", LastSeq: 9},
		}}},
		Index:  index,
		Seeder: seeder,
	})
	if err != nil {
		t.Fatalf("Reindex: %v", err)
	}
	if report.Indexed != 1 || len(report.Failures) != 1 || report.Failures[0].SessionID != "sess-b" {
		t.Fatalf("写索引失败没有被逐条记录: %+v", report)
	}
	// 索引写不进是派生数据的损失；seq 起点必须照样灌（否则重启后照样重复编号）。
	if len(seeder.calls) != 2 {
		t.Fatalf("seq 起点灌了 %d 次 want 2: %+v", len(seeder.calls), seeder.calls)
	}
	t.Logf("失败一条但 seq 起点已灌: %+v", seeder.calls)
}

func TestReindexDuplicateSessionKeepsLargerSeq(t *testing.T) {
	index := NewMemoryIndex()
	seeder := &fakeSeeder{}
	report, err := Reindex(context.Background(), ReindexOptions{
		Scanner: fakeScanner{scan: StoreScan{Sessions: []StoreSession{
			{SessionID: "sess-dup", Title: "旧", LastSeq: 5},
			{SessionID: "sess-dup", Title: "新", UpdatedAt: time.Now().UTC(), LastSeq: 9},
		}}},
		Index:  index,
		Seeder: seeder,
	})
	if err != nil {
		t.Fatalf("Reindex: %v", err)
	}
	if report.Indexed != 1 || len(report.Failures) != 1 {
		t.Fatalf("重复会话没有如实上报: %+v", report)
	}
	entry, err := index.Get(context.Background(), "sess-dup")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if entry.LastSeq != 9 {
		t.Fatalf("重复会话取了 last_seq=%d want 9（只许往大取，否则新事件号与旧号相撞）", entry.LastSeq)
	}
	if len(seeder.calls) != 1 || seeder.calls[0].lastSeq != 9 {
		t.Fatalf("seq 起点=%+v want [{sess-dup 9}]", seeder.calls)
	}
}

func TestReindexScannerErrorIsReportedNotFatal(t *testing.T) {
	index := NewMemoryIndex()
	report, err := Reindex(context.Background(), ReindexOptions{
		Scanner: fakeScanner{err: errors.New("数据根不可读")},
		Index:   index,
	})
	if err != nil {
		t.Fatalf("数据根读不出来不得让 hub 启动失败: %v", err)
	}
	if len(report.Failures) != 1 || report.Indexed != 0 {
		t.Fatalf("扫描整体失败没有进报告: %+v", report)
	}
	if entries, _ := index.List(context.Background()); len(entries) != 0 {
		t.Fatalf("扫描失败时索引必须为空（不许假装没有会话）: %+v", entries)
	}
}

func TestReindexRequiresScannerAndIndex(t *testing.T) {
	if _, err := Reindex(context.Background(), ReindexOptions{Index: NewMemoryIndex()}); err == nil {
		t.Fatalf("缺少 Scanner 必须显式失败")
	}
	if _, err := Reindex(context.Background(), ReindexOptions{Scanner: fakeScanner{}}); err == nil {
		t.Fatalf("缺少 Index 必须显式失败")
	}
}

// TestSessionEntryCarriesLastSeqOnWire —— last_seq 必须真的出现在线上形状里
// （session.list 的判据读的就是这个字段名）。
func TestSessionEntryCarriesLastSeqOnWire(t *testing.T) {
	entry := contracthub.SessionEntry{
		SessionID: "sess-wire", State: contracthub.SessionStateDormant, LastSeq: 7,
	}
	data, err := json.Marshal(entry)
	if err != nil {
		t.Fatalf("编码 SessionEntry: %v", err)
	}
	if !strings.Contains(string(data), `"last_seq":7`) {
		t.Fatalf("线上形状缺少 last_seq: %s", data)
	}
	var decoded contracthub.SessionEntry
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("解 SessionEntry: %v", err)
	}
	if decoded.LastSeq != 7 {
		t.Fatalf("last_seq 往返丢了: %+v", decoded)
	}
}

func TestReportedIndexExposesReport(t *testing.T) {
	reported := NewReportedIndex(NewMemoryIndex())
	if _, ran := reported.ReindexReport(); ran {
		t.Fatalf("没跑过重建不该声称跑过")
	}
	report := ReindexReport{Scanned: 2, Indexed: 2, Root: "/tmp/sessions-json",
		Failures: []ReindexFailure{{Path: "project-x/session-y", Reason: "坏"}}}
	reported.RecordReindex(report)
	got, ran := reported.ReindexReport()
	if !ran || got.Indexed != 2 || len(got.Failures) != 1 {
		t.Fatalf("报告没被记下: %+v ran=%v", got, ran)
	}
	// 报告是只读副本：改它不许影响内部状态（board.state 会被并发读）。
	got.Failures[0].Reason = "被调用方改了"
	if again, _ := reported.ReindexReport(); again.Failures[0].Reason == "被调用方改了" {
		t.Fatalf("ReindexReport 交出了内部切片")
	}
}

func TestReindexSkipsEphemeralAndMarksBoundSubsession(t *testing.T) {
	index := NewMemoryIndex()
	scanner := fakeScanner{
		scan: StoreScan{
			Sessions: []StoreSession{
				{SessionID: "s-root", Title: "main", LastSeq: 3},
				{SessionID: "sub-ephemeral", Title: "只读任务", IsSubsession: true, Ephemeral: true, LastSeq: 2},
				{SessionID: "sub-bound", Title: "bound worker", IsSubsession: true, Ephemeral: false, LastSeq: 4},
			},
		},
	}
	report, err := Reindex(context.Background(), ReindexOptions{Scanner: scanner, Index: index})
	if err != nil {
		t.Fatalf("Reindex: %v", err)
	}
	if report.Indexed != 2 {
		t.Fatalf("Indexed = %d, want 2", report.Indexed)
	}
	if _, err := index.Get(context.Background(), "sub-ephemeral"); err == nil {
		t.Fatal("ephemeral subsession should not be indexed")
	}
	bound, err := index.Get(context.Background(), "sub-bound")
	if err != nil {
		t.Fatalf("bound subsession missing: %v", err)
	}
	if !bound.IsSubsession {
		t.Fatal("bound subsession entry should have IsSubsession=true")
	}
}
