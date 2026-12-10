package server

import (
	"context"
	"sync"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// session.attach（v23，B3）判据：一次挂接带回"基线 + 水位 + 补读页 + 宿主期号"，
// 期号对不上时显式要求整份重装。Attach 是既有读面的编排，回执形状逐格断言。

func attachIndex(t *testing.T, epoch uint64) *apphub.MemoryIndex {
	t.Helper()
	index := apphub.NewMemoryIndex()
	mustPut(t, index, contracthub.SessionEntry{
		SessionID: "sess-attach", State: contracthub.SessionStateActive, Title: "挂接会话",
		UpdatedAt: fixedNow, LastActiveAt: fixedNow,
		UPID: contracthub.UPID{SessionID: "sess-attach", Epoch: epoch, PID: 1, StartedAt: fixedNow},
	})
	return index
}

// 无书签 = 整份基线：不补读、水位取视图 conversation_revision。
func TestSessionAttachFullBaselineWithoutBookmark(t *testing.T) {
	reads := newFakeReads(120)
	reads.view = []byte(`{"conversation_revision":118}`)
	h := newHarnessWithOptions(t, Options{Index: attachIndex(t, 7), Reads: reads,
		Now: func() time.Time { return fixedNow }})
	c := h.dialAndHello()

	result := decodeResult[contracthub.SessionAttachResult](t, c.mustRequest(
		contracthub.MethodSessionAttach, contracthub.SessionAttachParams{SessionID: "sess-attach"}))
	if result.HostEpoch != 7 {
		t.Fatalf("host_epoch = %d，期望 7（索引里的宿主期号）", result.HostEpoch)
	}
	if result.Watermark != 118 {
		t.Fatalf("watermark = %d，期望 118（视图 conversation_revision）", result.Watermark)
	}
	if len(result.Rows) != 120 || result.Title != "挂接会话" || result.State != contracthub.SessionStateActive {
		t.Fatalf("基线不完整：rows=%d title=%q state=%s", len(result.Rows), result.Title, result.State)
	}
	if result.Catchup != nil || result.Resync != "" {
		t.Fatalf("无书签不该有补读页或 resync：catchup=%v resync=%q", result.Catchup, result.Resync)
	}
}

// 有书签 + 期号匹配 = 增量：补读页恰好从书签之后开始。
func TestSessionAttachCatchupAfterBookmark(t *testing.T) {
	reads := newFakeReads(120)
	h := newHarnessWithOptions(t, Options{Index: attachIndex(t, 7), Reads: reads,
		Now: func() time.Time { return fixedNow }})
	c := h.dialAndHello()

	result := decodeResult[contracthub.SessionAttachResult](t, c.mustRequest(
		contracthub.MethodSessionAttach, contracthub.SessionAttachParams{
			SessionID: "sess-attach", AfterSourceSeq: 117, KnownHostEpoch: 7,
		}))
	if result.Resync != "" {
		t.Fatalf("期号匹配不该触发 resync：%q", result.Resync)
	}
	if result.Catchup == nil {
		t.Fatal("有书签却没带回补读页")
	}
	first := result.Catchup.Events[0]
	if first.SourceSeq != 118 {
		t.Fatalf("补读首行 source_seq = %d，期望 118（书签 117 之后第一条）", first.SourceSeq)
	}
	if result.Catchup.HasMore {
		t.Fatalf("盘上只有 120 行，补读到 120 应该 has_more=false：%+v", result.Catchup)
	}
}

// 期号对不上 = 宿主换代：显式 resync=full，不给补读页（旧缓存不可核验）。
func TestSessionAttachEpochMismatchForcesFullResync(t *testing.T) {
	reads := newFakeReads(120)
	h := newHarnessWithOptions(t, Options{Index: attachIndex(t, 8), Reads: reads,
		Now: func() time.Time { return fixedNow }})
	c := h.dialAndHello()

	result := decodeResult[contracthub.SessionAttachResult](t, c.mustRequest(
		contracthub.MethodSessionAttach, contracthub.SessionAttachParams{
			SessionID: "sess-attach", AfterSourceSeq: 117, KnownHostEpoch: 7,
		}))
	if result.Resync != contracthub.ResyncAttachFull {
		t.Fatalf("resync = %q，期望 full（宿主 7→8 换代）", result.Resync)
	}
	if result.Catchup != nil {
		t.Fatal("缓存已作废，不该再给补读页")
	}
	if result.HostEpoch != 8 {
		t.Fatalf("host_epoch = %d，期望 8（当前宿主期号）", result.HostEpoch)
	}
}

// 会话不存在：不折叠成空回执。
func TestSessionAttachUnknownSessionIsNotFound(t *testing.T) {
	h := newHarnessWithOptions(t, Options{Index: apphub.NewMemoryIndex(), Reads: newFakeReads(3),
		Now: func() time.Time { return fixedNow }})
	c := h.dialAndHello()
	expectCode(t, c.request(contracthub.MethodSessionAttach,
		contracthub.SessionAttachParams{SessionID: "no-such"}), contracthub.ErrCodeSessionNotFound)
}

// launchCounter 统计 Wake→Launch 次数（判据：NoWake 不得拉起进程）。
type launchCounter struct {
	mu       sync.Mutex
	launches int
}

func (c *launchCounter) launcher() apphub.HostLauncher {
	return activationLauncher(func(_ context.Context, _ apphub.LaunchRequest) error {
		c.mu.Lock()
		c.launches++
		c.mu.Unlock()
		return nil
	})
}

func (c *launchCounter) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.launches
}

// TestSessionAttachNoWakeDoesNotLaunchHost —— 后台书签轮询（no_wake=true）在宿主
// 未绑定时必须显式回 HOST_UNREACHABLE，**不得**拉起宿主进程：被 LRU 淘汰的会话
// 若被轮询唤醒复活，就会形成"唤醒↔淘汰"死循环（epoch 持续攀升、进程堆积）。
func TestSessionAttachNoWakeDoesNotLaunchHost(t *testing.T) {
	launches := &launchCounter{}
	h := newHarnessWithOptions(t, Options{Index: attachIndex(t, 7), Reads: newFakeReads(120),
		Launcher: launches.launcher(), WakeTimeout: 2 * time.Second,
		Now: func() time.Time { return fixedNow }})
	c := h.dialAndHello()

	expectCode(t, c.request(contracthub.MethodSessionAttach, contracthub.SessionAttachParams{
		SessionID: "sess-attach", NoWake: true,
	}), contracthub.ErrCodeHostUnreachable)
	if n := launches.count(); n != 0 {
		t.Fatalf("no_wake=true 拉起了宿主 %d 次，期望 0（后台轮询不唤醒）", n)
	}
}

// TestSessionAttachForegroundStillWakes —— 前台挂接（no_wake 缺省 false）保持既有
// 语义：宿主不在时照常 Wake 拉起。判据只看"确实拉起了"（launches==1）；不注入
// Reads 才走真实宿主隧道读面（注入内存桩会绕过激活门）。唤醒的完整结果
// （waitBind → 注册 → 读回）由激活门判据（host_activation_test.go）覆盖。
func TestSessionAttachForegroundStillWakes(t *testing.T) {
	launches := &launchCounter{}
	h := newHarnessWithOptions(t, Options{Index: attachIndex(t, 7),
		Launcher: launches.launcher(), WakeTimeout: 2 * time.Second,
		Now: func() time.Time { return fixedNow }})
	c := h.dialAndHello()

	expectCode(t, c.request(contracthub.MethodSessionAttach, contracthub.SessionAttachParams{
		SessionID: "sess-attach",
	}), contracthub.ErrCodeHostUnreachable)
	if n := launches.count(); n != 1 {
		t.Fatalf("前台挂接拉起宿主 %d 次，期望 1（用户回到会话必须照常唤醒）", n)
	}
}

// TestSessionAttachWatermarkClampedToPublishedRows 钉住 C 的上界：watermark 是
// "基线已覆盖到的 source_seq"，绝不能超过**已发布**的持久行。宿主视图的
// conversation_revision 是内存 transcript 的最大 seq，可能含尚未发布的草稿尾
// （store/pending_tail.go：seq > head.LastSeq = 未提交）；不 clamp 会让书签落在
// 读面永远看不到的 seq 上，151..200 这类真实行再也补不回来。
func TestSessionAttachWatermarkClampedToPublishedRows(t *testing.T) {
	reads := newFakeReads(150)
	reads.view = []byte(`{"conversation_revision":200}`) // 内存已到 200，盘上只发布到 150
	h := newHarnessWithOptions(t, Options{Index: attachIndex(t, 7), Reads: reads,
		Now: func() time.Time { return fixedNow }})
	c := h.dialAndHello()

	result := decodeResult[contracthub.SessionAttachResult](t, c.mustRequest(
		contracthub.MethodSessionAttach, contracthub.SessionAttachParams{
			SessionID: "sess-attach", AfterSourceSeq: 117, KnownHostEpoch: 7, Limit: 150,
		}))
	if result.Watermark != 150 {
		t.Fatalf("watermark = %d，期望 150（已发布的最后一行）；200 是未发布的草稿尾，书签落到那里会跳过 151..200", result.Watermark)
	}

	// 151..200 发布之后，从书签 150 续读必须能拿到它们。
	published := newFakeReads(200)
	reads.rows, reads.seqOf = published.rows, published.seqOf
	next := decodeResult[contracthub.SessionAttachResult](t, c.mustRequest(
		contracthub.MethodSessionAttach, contracthub.SessionAttachParams{
			SessionID: "sess-attach", AfterSourceSeq: result.Watermark, KnownHostEpoch: 7, Limit: 150,
		}))
	if next.Catchup == nil || len(next.Catchup.Events) == 0 {
		t.Fatalf("书签 150 之后没有补读页：watermark 越过已发布点后，151..200 永远读不到")
	}
	if first := next.Catchup.Events[0].SourceSeq; first != 151 {
		t.Fatalf("续读首行 source_seq = %d，期望 151", first)
	}
}

// TestSessionAttachDrainsCatchupPages 钉住 C 的另一半：补读页不只取一页——
// HasMore=true 时板子继续按 NextAfterSeq 取，直到补完或到达页数上界。回执的
// HasMore 因此是驱动可消费的事实（未补完 = 书签不能推进到 watermark）。
func TestSessionAttachDrainsCatchupPages(t *testing.T) {
	reads := newFakeReads(5) // 盘上 5 行，窗口 2 行
	h := newHarnessWithOptions(t, Options{Index: attachIndex(t, 7), Reads: reads,
		Now: func() time.Time { return fixedNow }})
	c := h.dialAndHello()

	result := decodeResult[contracthub.SessionAttachResult](t, c.mustRequest(
		contracthub.MethodSessionAttach, contracthub.SessionAttachParams{
			SessionID: "sess-attach", AfterSourceSeq: 1, KnownHostEpoch: 7, Limit: 2,
		}))
	if result.Catchup == nil {
		t.Fatal("有书签却没带回补读页")
	}
	var got []uint64
	for _, event := range result.Catchup.Events {
		got = append(got, event.SourceSeq)
	}
	want := []uint64{2, 3, 4, 5}
	if len(got) != len(want) {
		t.Fatalf("补读页行数 = %d (%v)，期望 %d (%v)：HasMore=true 时板子必须继续取下一页", len(got), got, len(want), want)
	}
	for index := range want {
		if got[index] != want[index] {
			t.Fatalf("补读行 = %v，期望 %v", got, want)
		}
	}
	if result.Catchup.HasMore {
		t.Fatal("补读到 5 行末尾后 has_more 仍为 true：驱动会永远不敢推进书签")
	}
	if result.Catchup.NextAfterSeq != 5 {
		t.Fatalf("next_after_seq = %d，期望 5", result.Catchup.NextAfterSeq)
	}
}
