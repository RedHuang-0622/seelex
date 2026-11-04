package server

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// 本文件是 wi-m2-progress-hub 的板侧判据：hub 要能**收**子进程进度，且只收一次事实。
//
// 四条判据一一对应工作项的验收点：
//  1. 正常一帧真的落进索引投影（`SessionEntry.Subsessions` 那条摘要的 state/seq）；
//  2. 同 `(sub_id, seq)` 重投时投影与计数**逐字不变**，且一个字节都不写盘；
//  3. 畸形帧回本地 `BAD_FRAME`（不是 13 个协议码之一）、不写投影、不开 pending；
//  4. 首帧早到（progress 先于 spawned）按**丢弃 + 日志**那条路径固定住。

// putCounter 是"投影有没有被写"的读数：光是比对快照分不出"没写"与
// "写了同样的内容"，而幂等（重投不写盘）与拒绝路径（畸形帧不写盘）都要这一格。
type putCounter struct {
	apphub.SessionIndex
	mu   sync.Mutex
	puts int
}

func (c *putCounter) Put(ctx context.Context, entry contracthub.SessionEntry) error {
	c.mu.Lock()
	c.puts++
	c.mu.Unlock()
	return c.SessionIndex.Put(ctx, entry)
}

func (c *putCounter) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.puts
}

// newProgressHarness 装配一块"能读日志 + 能数写盘次数"的板子：
// 判据 ③/④ 要看的是"有没有留痕"，而留痕只有日志与写盘两处可查。
func newProgressHarness(t *testing.T) (*harness, *putCounter) {
	t.Helper()
	leases := apphub.NewMemoryLeases()
	leases.Now = func() time.Time { return fixedNow }
	index := &putCounter{SessionIndex: apphub.NewMemoryIndex()}
	logs := &syncBuffer{}
	h := newHarnessWithOptions(t, Options{
		Index:  index,
		Leases: leases,
		Now:    func() time.Time { return fixedNow },
		Out:    logs,
	})
	h.logs = logs
	return h, index
}

// progress 发一帧 host.subsession.progress。
func progress(c *client, params map[string]any) contracthub.Frame {
	c.t.Helper()
	return c.request(contracthub.MethodHostSubsessionProgress, params)
}

// TestSubsessionProgressLandsInProjection —— 判据 1：正常一帧落到
// `SessionEntry.Subsessions` 的那条摘要上，身份一格不被动，计数不参与。
func TestSubsessionProgressLandsInProjection(t *testing.T) {
	h, index := newProgressHarness(t)
	const sessionID = "session-progress"
	mustPut(t, h.index, contracthub.SessionEntry{
		SessionID: sessionID, State: contracthub.SessionStateActive,
		UpdatedAt: fixedNow, LastActiveAt: fixedNow,
	})
	c := h.dialAndHello()
	// 归属按发送连接的身份定（载荷里没有 session_id）：主宿主连接 = 它自己那条会话。
	upid := mustRegister(t, c, hostRun(sessionID, 0, fixedNow.Add(-time.Minute))).Lease.UPID
	spawnSubsession(t, c, upid, map[string]any{
		"sub_id": "arch-1", "pid": 4242, "epoch": 1, "role": "arch",
		"kind": contracthub.SubsessionKindTeammate, "work_item_id": "wi-m2-progress-hub",
	})
	putsBefore := index.count()

	reply := decodeResult[subsessionProgressResult](t, c.mustRequest(
		contracthub.MethodHostSubsessionProgress, map[string]any{
			"sub_id": "arch-1", "seq": 7,
			"state": contracthub.SubsessionStateRunning, "step": "read_file",
			"at": fixedNow.Add(-time.Second),
		}))
	if !reply.Accepted || !reply.Applied || reply.Duplicate {
		t.Fatalf("一帧新进度应 accepted+applied 且非重投，实得 %+v", reply)
	}

	entry := subsessionEntry(t, h.index, sessionID)
	if len(entry.Subsessions) != 1 {
		t.Fatalf("进度不该造出第二条摘要：%+v", entry.Subsessions)
	}
	summary := entry.Subsessions[0]
	if summary.State != contracthub.SubsessionStateRunning || summary.Seq != 7 {
		t.Fatalf("进度没落到摘要上：state=%q seq=%d", summary.State, summary.Seq)
	}
	if summary.UpdatedAt == nil {
		t.Fatalf("投影必须带 UpdatedAt（nil = 不落键，读面只能显示「没上报」）")
	}
	if !summary.UpdatedAt.Equal(fixedNow) {
		t.Fatalf("摘要 UpdatedAt 应是板子收到时刻（%v），实得 %v", fixedNow, *summary.UpdatedAt)
	}
	// 身份来自 spawned，进度不许动它一格（载荷里本来也没有身份）。
	if summary.SubID != "arch-1" || summary.PID != 4242 || summary.Role != "arch" ||
		summary.Kind != contracthub.SubsessionKindTeammate {
		t.Fatalf("进度改花了身份段：%+v", summary.SubsessionIdentity)
	}
	if entry.SubsessionCount != 1 {
		t.Fatalf("进度不许参与计数：count=%d（应为 1，只由 spawned 的 +1 维护）", entry.SubsessionCount)
	}
	// 进度不摸 LastActiveAt：它是高频小事件，摸新活动时间会让空闲会话永远躲过 LRU
	// （与 session.list 轮询同一条纪律，D13/§4.5）。
	if !entry.LastActiveAt.Equal(fixedNow) {
		t.Fatalf("进度改动了 LastActiveAt：%v（应为 %v）", entry.LastActiveAt, fixedNow)
	}
	if got := index.count(); got != putsBefore+1 {
		t.Fatalf("一帧新进度应写盘恰好 1 次，实得 %d（前 %d）", got, putsBefore)
	}
	if err := entry.Validate(); err != nil {
		t.Fatalf("带进度的索引行不合法：%v", err)
	}
	t.Logf("投影摘要 -> %s", mustJSON(summary))
}

// TestSubsessionProgressReplayKeepsProjectionByteIdentical —— 判据 2：
// 同 `(sub_id, seq)` 重投两次，投影与计数**逐字不变**，且不写盘。
func TestSubsessionProgressReplayKeepsProjectionByteIdentical(t *testing.T) {
	h, index := newProgressHarness(t)
	const sessionID = "session-progress-replay"
	mustPut(t, h.index, contracthub.SessionEntry{
		SessionID: sessionID, State: contracthub.SessionStateActive,
		UpdatedAt: fixedNow, LastActiveAt: fixedNow,
	})
	c := h.dialAndHello()
	upid := mustRegister(t, c, hostRun(sessionID, 0, fixedNow.Add(-time.Minute))).Lease.UPID
	spawnSubsession(t, c, upid, map[string]any{"sub_id": "arch-1", "pid": 4242, "role": "arch"})

	first := map[string]any{"sub_id": "arch-1", "seq": 3, "state": contracthub.SubsessionStateRunning}
	c.mustRequest(contracthub.MethodHostSubsessionProgress, first)
	before := mustJSON(subsessionEntry(t, h.index, sessionID))
	putsBefore := index.count()

	for attempt := 0; attempt < 2; attempt++ {
		replay := decodeResult[subsessionProgressResult](t, c.mustRequest(
			contracthub.MethodHostSubsessionProgress, first))
		if !replay.Accepted || replay.Applied || !replay.Duplicate {
			t.Fatalf("第 %d 次重投应 accepted+duplicate 且未写投影，实得 %+v", attempt+1, replay)
		}
	}
	after := mustJSON(subsessionEntry(t, h.index, sessionID))
	if before != after {
		t.Fatalf("重投改动了投影\n before=%s\n after =%s", before, after)
	}
	if got := index.count(); got != putsBefore {
		t.Fatalf("重投不许写盘：puts=%d（重投前 %d）", got, putsBefore)
	}
	if entry := subsessionEntry(t, h.index, sessionID); entry.SubsessionCount != 1 {
		t.Fatalf("重投放大了计数：count=%d（应为 1）", entry.SubsessionCount)
	}
	// 低 seq 的旧帧按同一条去重口径丢弃（进度只有"最新一格"这一个语义）。
	stale := decodeResult[subsessionProgressResult](t, c.mustRequest(
		contracthub.MethodHostSubsessionProgress,
		map[string]any{"sub_id": "arch-1", "seq": 2, "state": contracthub.SubsessionStateDone}))
	if stale.Applied || !stale.Duplicate {
		t.Fatalf("seq 倒退的旧帧应按重复处理，实得 %+v", stale)
	}
	if got := mustJSON(subsessionEntry(t, h.index, sessionID)); got != before {
		t.Fatalf("旧帧改动了投影：%s（应保持 %s）", got, before)
	}
	// busy 判定与计数一样按 sub_id 去重：进度一次都不该动它。
	entry := subsessionEntry(t, h.index, sessionID)
	if reasons := h.server.busyReasonsOf(sessionID, entry); len(reasons) != 1 ||
		reasons[0] != contracthub.BusyReasonSubsessionAlive {
		t.Fatalf("busy 理由应为 [subsession_alive]，实得 %v", reasons)
	}
	t.Logf("重投两次 + 旧帧一次后 -> count=%d 投影=%s", entry.SubsessionCount, after)
}

// TestSubsessionProgressMalformedFrameIsBadFrameAndWritesNothing —— 判据 3：
// 畸形帧回**本地** BAD_FRAME（不是 13 个协议码之一、不是第 14 个码），
// 一个字节都不写投影，也不为它开任何待办（板侧没有 pending 表，§6.2）。
func TestSubsessionProgressMalformedFrameIsBadFrameAndWritesNothing(t *testing.T) {
	h, index := newProgressHarness(t)
	const sessionID = "session-progress-bad"
	mustPut(t, h.index, contracthub.SessionEntry{
		SessionID: sessionID, State: contracthub.SessionStateActive,
		UpdatedAt: fixedNow, LastActiveAt: fixedNow,
	})
	c := h.dialAndHello()
	upid := mustRegister(t, c, hostRun(sessionID, 0, fixedNow.Add(-time.Minute))).Lease.UPID
	spawnSubsession(t, c, upid, map[string]any{"sub_id": "arch-1", "pid": 4242, "role": "arch"})
	before := mustJSON(subsessionEntry(t, h.index, sessionID))
	putsBefore := index.count()

	malformed := []struct {
		name   string
		params any
	}{
		{"seq 不是数字", map[string]any{"sub_id": "arch-1", "seq": "seven"}},
		{"sub_id 空", map[string]any{"sub_id": "   ", "seq": 1}},
		{"seq 为 0", map[string]any{"sub_id": "arch-1", "seq": 0}},
		{"state 不在词表", map[string]any{"sub_id": "arch-1", "seq": 1, "state": "working"}},
	}
	for _, broken := range malformed {
		reply := progress(c, broken.params.(map[string]any))
		if reply.Error == nil || reply.Error.Code != LocalCodeBadFrame {
			t.Fatalf("%s：应回本地 BAD_FRAME，实得 %s", broken.name, mustJSON(reply))
		}
		// 13 个协议码一个都不许加：这里回的必须是**本地**码。
		if contracthub.IsKnownErrorCode(reply.Error.Code) {
			t.Fatalf("%s：BAD_FRAME 落进了协议码集合（%s）——那是第 14 个码", broken.name, reply.Error.Code)
		}
		if reply.Error.Remedy == "" {
			t.Errorf("%s：显式拒绝必须带 remedy（告诉发送方该怎么写）", broken.name)
		}
		t.Logf("%s -> %s / %s", broken.name, reply.Error.Code, reply.Error.Message)
	}

	if got := index.count(); got != putsBefore {
		t.Fatalf("畸形帧写盘了：puts=%d（应为 %d）", got, putsBefore)
	}
	if after := mustJSON(subsessionEntry(t, h.index, sessionID)); after != before {
		t.Fatalf("畸形帧改动了投影：%s（应保持 %s）", after, before)
	}
	// 拒绝只回一帧 error：紧随其后没有任何 host.query_result / 业务回执
	// （progress 不进 pending 表，也就没有"以后补一个结果"这回事）。
	if reply := progress(c, map[string]any{"sub_id": "arch-1", "seq": 0}); reply.Error == nil {
		t.Fatal("重复的畸形帧应继续回错（说明连接还能用，不是被静默丢弃）")
	}
}

// TestSubsessionProgressBeforeSpawnedIsDroppedWithLog —— 判据 4：
// 首帧早到走**丢弃 + 可解释日志**那条路径（选它而不是占位摘要的理由见
// subsession_progress.go 的注释：占位会让 SubsessionCount 与投影打架，
// 而 spawned 到了之后还会因为"摘要已存在"漏掉那次 +1）。
//
// 钉住的行为：丢弃不改投影、不造占位、不计数、日志指名幂等键；spawned 之后再推
// 同一 seq 的帧就能落地（代价有界，因为进度是流）。
func TestSubsessionProgressBeforeSpawnedIsDroppedWithLog(t *testing.T) {
	h, index := newProgressHarness(t)
	const sessionID = "session-progress-early"
	mustPut(t, h.index, contracthub.SessionEntry{
		SessionID: sessionID, State: contracthub.SessionStateActive,
		UpdatedAt: fixedNow, LastActiveAt: fixedNow,
	})
	c := h.dialAndHello()
	upid := mustRegister(t, c, hostRun(sessionID, 0, fixedNow.Add(-time.Minute))).Lease.UPID
	putsBefore := index.count()

	early := map[string]any{"sub_id": "arch-early", "seq": 1, "state": contracthub.SubsessionStateRunning}
	reply := decodeResult[subsessionProgressResult](t, c.mustRequest(
		contracthub.MethodHostSubsessionProgress, early))
	if !reply.Accepted || reply.Applied || reply.Duplicate {
		t.Fatalf("首帧早到应 accepted 但未落地，实得 %+v", reply)
	}
	if got := index.count(); got != putsBefore {
		t.Fatalf("丢弃路径不许写盘：puts=%d（应为 %d）", got, putsBefore)
	}
	entry := subsessionEntry(t, h.index, sessionID)
	if len(entry.Subsessions) != 0 || entry.SubsessionCount != 0 {
		t.Fatalf("丢弃路径不许造占位摘要：count=%d subs=%+v", entry.SubsessionCount, entry.Subsessions)
	}
	if !h.logs.contains("subsession.progress", "arch-early|s1", "找不到对应摘要") {
		t.Fatalf("丢弃必须留一条可解释日志（带幂等键 %q），实得日志：\n%s",
			"arch-early|s1", h.logs.String())
	}

	// spawned 到达：摘要建好、计数 +1（仍只由 spawned 维护）。
	spawnSubsession(t, c, upid, map[string]any{"sub_id": "arch-early", "pid": 4242, "role": "arch"})
	if entry := subsessionEntry(t, h.index, sessionID); entry.SubsessionCount != 1 ||
		len(entry.Subsessions) != 1 {
		t.Fatalf("spawned 之后应有一条摘要：count=%d subs=%+v", entry.SubsessionCount, entry.Subsessions)
	}
	// 同一个 seq 重推就能落地（丢弃不消耗幂等键：键只在投影里生效）。
	landed := decodeResult[subsessionProgressResult](t, c.mustRequest(
		contracthub.MethodHostSubsessionProgress, early))
	if !landed.Applied || landed.Duplicate {
		t.Fatalf("spawned 之后同一帧应落地，实得 %+v", landed)
	}
	entry = subsessionEntry(t, h.index, sessionID)
	if entry.Subsessions[0].State != contracthub.SubsessionStateRunning ||
		entry.Subsessions[0].Seq != 1 || entry.SubsessionCount != 1 {
		t.Fatalf("落地后的摘要不符：count=%d subs=%+v", entry.SubsessionCount, entry.Subsessions)
	}
	t.Logf("首帧早到 -> 丢弃留日志 -> spawned 后落地：%s", mustJSON(entry.Subsessions[0]))
}

// TestSubsessionProgressFromChildConnectionBindsToParentSession —— 归属解析的唯一入口族
// （§6.5）：子进程在**自己那条连接**上推自己的进度时，落点是**父会话**的投影，
// 而且它不许替别的 sub_id 推。
func TestSubsessionProgressFromChildConnectionBindsToParentSession(t *testing.T) {
	h, _ := newProgressHarness(t)
	const parentSession = "session-progress-parent"
	const childSession = "session-progress-parent-arch"
	mustPut(t, h.index, contracthub.SessionEntry{
		SessionID: parentSession, State: contracthub.SessionStateActive,
		UpdatedAt: fixedNow, LastActiveAt: fixedNow,
	})
	parentClient := h.dialAndHello()
	parentUPID := mustRegister(t, parentClient,
		hostRun(parentSession, 0, fixedNow.Add(-3*time.Minute))).Lease.UPID

	childClient := h.dialAndHello()
	granted := decodeResult[contracthub.HostRegisterResult](t, childClient.mustRequest(contracthub.MethodHostRegister,
		map[string]any{
			"upid": hostRun(childSession, 0, fixedNow.Add(-time.Minute)),
			"parent": map[string]any{
				"sub_id": "arch-1", "role": "arch",
				"kind": contracthub.SubsessionKindTeammate, "parent_upid": parentUPID.Key(),
			},
		}))

	// 子进程推自己的进度：载荷里没有 session_id，归属取连接上的 parent 块。
	reply := decodeResult[subsessionProgressResult](t, childClient.mustRequest(
		contracthub.MethodHostSubsessionProgress, map[string]any{
			"sub_id": "arch-1", "seq": 1, "state": contracthub.SubsessionStateRunning,
		}))
	if !reply.Applied {
		t.Fatalf("子进程的进度应落到父会话投影，实得 %+v", reply)
	}
	entry := subsessionEntry(t, h.index, parentSession)
	if len(entry.Subsessions) != 1 || entry.Subsessions[0].State != contracthub.SubsessionStateRunning ||
		entry.Subsessions[0].Seq != 1 {
		t.Fatalf("父会话投影不符：%+v", entry.Subsessions)
	}
	// pid/epoch 仍来自子进程自己的 register（权威），进度不改身份。
	if entry.Subsessions[0].PID != granted.Lease.UPID.PID ||
		entry.Subsessions[0].Role != "arch" {
		t.Fatalf("进度改花了身份段：%+v", entry.Subsessions[0].SubsessionIdentity)
	}
	if entry.SubsessionCount != 1 {
		t.Fatalf("计数应只由 register/spawned 维护：count=%d", entry.SubsessionCount)
	}

	// 子进程不许替别人的 sub_id 推（身份取自 parent 块，不取自载荷）。
	impostor := childClient.request(contracthub.MethodHostSubsessionProgress,
		map[string]any{"sub_id": "arch-2", "seq": 1, "state": contracthub.SubsessionStateRunning})
	if impostor.Error == nil || impostor.Error.Code != LocalCodeBadFrame {
		t.Fatalf("替别人推进度应回 BAD_FRAME，实得 %s", mustJSON(impostor))
	}
	if strings.Contains(mustJSON(subsessionEntry(t, h.index, parentSession)), "arch-2") {
		t.Fatal("替别人推进度竟然写进了投影")
	}
	t.Logf("子进程进度 -> 父会话投影 %s", mustJSON(entry.Subsessions[0]))
}
