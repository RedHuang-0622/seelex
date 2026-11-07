package server

import (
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
