package boardunit_test

// presence_test.go —— 承载可观测（`board.state` 的 hosts[]/frontends[]）这一刀下沉的
// **回归判据**（M3 `wi-m3-server-narrow`；判据对应的原实现是
// `application/hub/server/presence.go`）。
//
// 为什么这些用例必须在这里：搬走的四件事全是"读面口径"，只在 `board.state` 的
// 端到端用例里间接看一眼（`server/presence_test.go`）时，任何一条被搬错都表现为
// "某个字段看起来偶尔不对"，而不是一条明确的红。这里逐条钉死：
//  1. 重注册只换宿主，不换阶段（上一次观测到的阶段必须活下来）；
//  2. 未知阶段一律不写（心跳里的垃圾值不许把读数变成谎话）；
//  3. 首次登记缺省 idle；`host.drained` 能把阶段钉成 drained；
//  4. 快照按 ID 升序（可逐字比对），注销即消失；
//  5. 前端快照是**副本**：游标表与 session_ids 都不与登记表共享底层存储。

import (
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/application/hub/units/boardunit"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

func leaseOf(sessionID string, pid int, epoch uint64) contracthub.Lease {
	upid := contracthub.UPID{
		SessionID: sessionID,
		Epoch:     epoch,
		PID:       pid,
		StartedAt: time.Date(2026, 11, 3, 10, 0, 0, 0, time.UTC),
	}
	return contracthub.Lease{SessionID: sessionID, Epoch: epoch, UPID: upid}
}

func entryOf(t *testing.T, presence *boardunit.Presence, sessionID string) contracthub.HostEntry {
	t.Helper()
	for _, entry := range presence.HostEntries() {
		if entry.SessionID == sessionID {
			return entry
		}
	}
	t.Fatalf("hosts[] 里没有 %q", sessionID)
	return contracthub.HostEntry{}
}

// TestHostPresenceKeepsObservedPhaseAcrossRebind 钉住"重注册不换阶段"。
//
// 重注册只说明"换了一任宿主"（新 pid / 新 epoch / 新 started_at），不说明它此刻
// 忙不忙：阶段仍以宿主自己的心跳为准。搬丢这一条会让每次重新注册把 busy 抹成 idle，
// `board.state` 就会在"正在跑任务"的会话上报 idle。
func TestHostPresenceKeepsObservedPhaseAcrossRebind(t *testing.T) {
	t.Parallel()
	var presence boardunit.Presence

	presence.NoteHostBound(leaseOf("s-1", 100, 1), time.Now())
	if phase := entryOf(t, &presence, "s-1").Phase; phase != contracthub.HostPhaseIdle {
		t.Fatalf("首次登记缺省阶段=%q want idle", phase)
	}
	presence.NoteHostPhase("s-1", contracthub.HostPhaseBusy, 100)

	presence.NoteHostBound(leaseOf("s-1", 200, 2), time.Now())
	entry := entryOf(t, &presence, "s-1")
	if entry.Phase != contracthub.HostPhaseBusy {
		t.Fatalf("重注册后阶段=%q want busy（阶段只由心跳改写）", entry.Phase)
	}
	if entry.PID != 200 || entry.LeaseEpoch != 2 {
		t.Fatalf("重注册后 pid=%d epoch=%d want 200/2", entry.PID, entry.LeaseEpoch)
	}
}

// TestUnknownHostPhaseNeverOverwritesTheReading 钉住"未知阶段不写"。
//
// 心跳里出现词表外的值（老宿主、拼错、未来版本）时，读面必须保持上一次的真实观测，
// 而不是变成"看起来有阶段"的谎话。
func TestUnknownHostPhaseNeverOverwritesTheReading(t *testing.T) {
	t.Parallel()
	var presence boardunit.Presence

	presence.NoteHostBound(leaseOf("s-1", 100, 1), time.Now())
	presence.NoteHostPhase("s-1", contracthub.HostPhaseBusy, 100)

	presence.NoteHostPhase("s-1", "flying", 999)                  // 词表外
	presence.NoteHostPhase("s-1", "", 999)                        // 空串也不合法（= 没报这一格）
	presence.NoteHostPhase("   ", contracthub.HostPhaseIdle, 999) // 空会话 ID

	entry := entryOf(t, &presence, "s-1")
	if entry.Phase != contracthub.HostPhaseBusy || entry.PID != 100 {
		t.Fatalf("未知阶段改动了读数：phase=%q pid=%d want busy/100", entry.Phase, entry.PID)
	}
	if len(presence.HostEntries()) != 1 {
		t.Fatalf("空会话 ID 造出了登记行：%d 行 want 1 行", len(presence.HostEntries()))
	}
}

// TestHostDrainedPinsThePhase 钉住"host.drained 自己交代收完"。
//
// drain 一开始宿主就停心跳了，所以"已收完"不可能来自心跳；它只能由这条事实帧把
// 阶段钉成 drained（并且 pid 缺省时不该把已有的 pid 抹掉）。
func TestHostDrainedPinsThePhase(t *testing.T) {
	t.Parallel()
	var presence boardunit.Presence

	presence.NoteHostBound(leaseOf("s-1", 100, 1), time.Now())
	presence.NoteHostDrained(contracthub.UPID{SessionID: "s-1", Epoch: 1})
	if phase := entryOf(t, &presence, "s-1").Phase; phase != contracthub.HostPhaseDrained {
		t.Fatalf("host.drained 之后阶段=%q want drained", phase)
	}
	if pid := entryOf(t, &presence, "s-1").PID; pid != 100 {
		t.Fatalf("drained 帧缺 pid 时把已有 pid 抹成了 %d want 100", pid)
	}

	// 空 UPID 不许造行（Normalize 之后 SessionID 为空的帧是垃圾）。
	presence.NoteHostDrained(contracthub.UPID{})
	if len(presence.HostEntries()) != 1 {
		t.Fatalf("空 UPID 造出了登记行：%d 行 want 1 行", len(presence.HostEntries()))
	}
}

// TestHostEntriesAreSortedAndForgetRemovesTheRow 钉住"快照稳定、注销即消失"。
func TestHostEntriesAreSortedAndForgetRemovesTheRow(t *testing.T) {
	t.Parallel()
	var presence boardunit.Presence

	for _, sessionID := range []string{"s-3", "s-1", "s-2"} {
		presence.NoteHostBound(leaseOf(sessionID, 10, 1), time.Now())
	}
	entries := presence.HostEntries()
	if len(entries) != 3 {
		t.Fatalf("hosts 行数=%d want 3", len(entries))
	}
	want := []string{"s-1", "s-2", "s-3"}
	for index, sessionID := range want {
		if entries[index].SessionID != sessionID {
			t.Fatalf("hosts[%d]=%q want %q（快照必须按 session_id 升序，读面才能逐字比对）",
				index, entries[index].SessionID, sessionID)
		}
	}

	presence.ForgetHost("s-2")
	presence.ForgetHost("") // 空 ID 是垃圾：不许把别的行删掉
	entries = presence.HostEntries()
	if len(entries) != 2 || entries[0].SessionID != "s-1" || entries[1].SessionID != "s-3" {
		t.Fatalf("注销后 hosts=%v want [s-1 s-3]", entries)
	}
}

// TestFrontendSnapshotIsACloneOfTheRegistry 钉住"读面拿到的是副本"。
//
// 游标表与会话集是可变引用：快照一旦共享底层存储，调用方改一下就把"谁 ack 到几"
// 也改了——那是第二份真相。这条用例分别改快照的 map 与切片，再读一遍登记表。
func TestFrontendSnapshotIsACloneOfTheRegistry(t *testing.T) {
	t.Parallel()
	var presence boardunit.Presence

	observation := contracthub.Observation{
		ObserverID: "ob-1",
		DriverID:   "gui",
		Kind:       "gui",
		Filter:     contracthub.ObservationFilter{SessionIDs: []string{"s-1"}},
	}
	presence.AttachFrontend(observation, 4242, "build-9",
		time.Date(2026, 11, 3, 10, 0, 0, 0, time.UTC))
	presence.AckFrontend("ob-1", map[string]uint64{"s-1": 3})

	first := presence.FrontendEntries()
	if len(first) != 1 {
		t.Fatalf("frontends 行数=%d want 1", len(first))
	}
	if got := first[0].Cursors["s-1"]; got != 3 {
		t.Fatalf("cursors[s-1]=%d want 3", got)
	}
	// 改快照：登记表必须不受影响。
	first[0].Cursors["s-1"] = 99
	first[0].SessionIDs[0] = "s-9"

	second := presence.FrontendEntries()
	if got := second[0].Cursors["s-1"]; got != 3 {
		t.Fatalf("改快照的游标表污染了登记表：cursors[s-1]=%d want 3", got)
	}
	if got := second[0].SessionIDs[0]; got != "s-1" {
		t.Fatalf("改快照的 session_ids 污染了登记表：%q want s-1", got)
	}
}

// TestFrontendEntriesAreSortedAndIgnoreGarbage 钉住前端表的排序与两条"不登记"的口径。
//
//   - 空 observer_id 的注册是垃圾（读面会出现一行没有身份的前端）；
//   - 没注册过的 observer 的 ack 是垃圾（不许凭 ack 凭空造出一行）。
func TestFrontendEntriesAreSortedAndIgnoreGarbage(t *testing.T) {
	t.Parallel()
	var presence boardunit.Presence

	presence.AckFrontend("ob-ghost", map[string]uint64{"s-1": 7})
	presence.AttachFrontend(contracthub.Observation{ObserverID: "  "}, 1, "", time.Now())
	if entries := presence.FrontendEntries(); len(entries) != 0 {
		t.Fatalf("垃圾注册造出了 frontends 行：%v", entries)
	}

	for _, observerID := range []string{"ob-2", "ob-1"} {
		presence.AttachFrontend(contracthub.Observation{ObserverID: observerID}, 0, "", time.Now())
	}
	entries := presence.FrontendEntries()
	if len(entries) != 2 || entries[0].ObserverID != "ob-1" || entries[1].ObserverID != "ob-2" {
		t.Fatalf("frontends 顺序=%v want [ob-1 ob-2]（快照按 observer_id 升序）", entries)
	}

	presence.ForgetFrontend("ob-1")
	if entries := presence.FrontendEntries(); len(entries) != 1 || entries[0].ObserverID != "ob-2" {
		t.Fatalf("注销后 frontends=%v want [ob-2]", entries)
	}
}
