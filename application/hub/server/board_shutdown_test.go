package server

// board_shutdown_test.go —— P2 的板级收工判据（R4 与"收尾有界"）。
//
// 逐条对应主文档 §1.3 与 §8.6：
//  1. 全 drained：逐宿主 `host.drain` → 宿主回 `host.drained` → 在册清零 →
//     `Drained()` 关闭（`--exit-when-drained` 等它）；
//  2. 一个超时：宿主**故意不响应** → 8s（这里用短的预算）后 `host.kill`，
//     记录里写明"被兜底杀掉"（R4：有界 + 留痕）；
//  3. 无宿主：立刻 accepted，不报错、不假装收过；
//  4. 幂等：连发两次只下发一套 drain；
//  5. 收尾中收到 `turn.on`：显式 `CAPABILITY_MISSING`（§6 K5），不静默受理。

import (
	"errors"
	"strings"
	"testing"
	"time"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// boardShutdown 发一次 board.shutdown 并解回执。
func boardShutdown(t *testing.T, c *client, params map[string]any) contracthub.BoardShutdownResult {
	t.Helper()
	reply := c.mustRequest(contracthub.MethodBoardShutdown, params)
	var result contracthub.BoardShutdownResult
	if err := reply.DecodeResult(&result); err != nil {
		t.Fatalf("解 board.shutdown 回执: %v", err)
	}
	return result
}

// TestBoardShutdownDrainsEveryHostThenClosesDrainedAll —— 判据 1（正常路径）。
func TestBoardShutdownDrainsEveryHostThenClosesDrainedAll(t *testing.T) {
	h, clock := newLeaseHarness(t)
	driver := h.dialAndHello()
	hostA := h.dialAndHello()
	hostB := h.dialAndHello()

	grantedA := mustRegister(t, hostA, hostRun("s-a", 0, clock.Now()))
	grantedB := mustRegister(t, hostB, hostRun("s-b", 0, clock.Now()))
	upidA := grantedA.Lease.UPID.Normalize()
	upidB := grantedB.Lease.UPID.Normalize()

	receipt := boardShutdown(t, driver, map[string]any{"mode": "drain", "timeout_ms": 2000})
	if !receipt.Accepted || receipt.Mode != "drain" {
		t.Fatalf("回执 = %+v，want accepted/drain", receipt)
	}
	if len(receipt.Hosts) != 2 {
		t.Fatalf("回执里在册宿主 = %v，want 2 个（这是「我认领了哪几笔收尾」）", receipt.Hosts)
	}

	// 每个宿主都该收到 host.drain（板 → 宿主），且**不等**回执就已下发。
	for name, host := range map[string]*client{"s-a": hostA, "s-b": hostB} {
		frame := host.read()
		if frame.Method != contracthub.MethodHostDrain {
			t.Fatalf("%s 收到 %q，want %q", name, frame.Method, contracthub.MethodHostDrain)
		}
	}

	// 宿主收尾：先 drained 再 deregister（顺序是行为面）。
	for _, pair := range []struct {
		host *client
		upid contracthub.UPID
	}{{hostA, upidA}, {hostB, upidB}} {
		if frame := pair.host.request(contracthub.MethodHostDrained, contracthub.HostDrainedParams{
			UPID: pair.upid, AckedSeq: 3, Reason: "测试：收尾完成",
		}); frame.Error != nil {
			t.Fatalf("host.drained 被拒: %v", frame.Error)
		}
		if frame := pair.host.request(contracthub.MethodHostDeregister, map[string]any{
			"upid": pair.upid,
		}); frame.Error != nil {
			t.Fatalf("host.deregister 被拒: %v", frame.Error)
		}
	}
	driver.close()

	select {
	case <-h.server.Drained():
	case <-time.After(3 * time.Second):
		t.Fatal("在册清零后 Drained() 没有关闭：--exit-when-drained 就永远等不到")
	}
	if kills := h.server.ShutdownKills(); len(kills) != 0 {
		t.Fatalf("宿主都按时收尾了，不该有兜底强杀记录：%+v", kills)
	}
}

// TestBoardShutdownKillsUnresponsiveHostAndLeavesTrace —— 判据 2 / R4：
// 宿主故意不响应 → 到点强杀，且记录里写明"被兜底杀掉"。
func TestBoardShutdownKillsUnresponsiveHostAndLeavesTrace(t *testing.T) {
	h, clock := newLeaseHarness(t)
	driver := h.dialAndHello()
	stubborn := h.dialAndHello()
	mustRegister(t, stubborn, hostRun("s-stubborn", 0, clock.Now()))

	receipt := boardShutdown(t, driver, map[string]any{"mode": "drain", "timeout_ms": 120})
	if !receipt.Accepted || len(receipt.Hosts) != 1 {
		t.Fatalf("回执 = %+v", receipt)
	}
	// 第一次读到的是 host.drain。
	if frame := stubborn.read(); frame.Method != contracthub.MethodHostDrain {
		t.Fatalf("宿主收到 %q，want %q", frame.Method, contracthub.MethodHostDrain)
	}
	// 不响应 → 到点兜底 host.kill。
	kill := stubborn.read()
	if kill.Method != contracthub.MethodHostKill {
		t.Fatalf("超时后宿主收到 %q，want %q（级联必须有界）", kill.Method, contracthub.MethodHostKill)
	}
	// 留痕：记录里必须有这一条，且写明原因（"被兜底杀掉"可查）。
	deadline := time.Now().Add(2 * time.Second)
	for {
		kills := h.server.ShutdownKills()
		if len(kills) == 1 {
			if kills[0].SessionID != "s-stubborn" {
				t.Fatalf("兜底记录指向 %q，want s-stubborn", kills[0].SessionID)
			}
			if !strings.Contains(kills[0].Reason, "兜底") {
				t.Fatalf("兜底记录没写明原因：%q", kills[0].Reason)
			}
			if kills[0].Waited <= 0 {
				t.Fatalf("兜底记录没有等待时长：%+v", kills[0])
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("超时兜底没有留下记录（R4 要求可查）：%+v", kills)
		}
		time.Sleep(10 * time.Millisecond)
	}
	driver.close()
	select {
	case <-h.server.Drained():
	case <-time.After(2 * time.Second):
		t.Fatal("超时兜底强杀后 Drained() 未关闭：全局退出会永远卡在 hub 不退出")
	}
}

// TestBoardShutdownWithoutHostsIsAcceptedAndDrained —— 判据 3：空板子也要能收工。
func TestBoardShutdownWithoutHostsIsAcceptedAndDrained(t *testing.T) {
	h := newHarness(t)
	driver := h.dialAndHello()

	receipt := boardShutdown(t, driver, map[string]any{})
	if !receipt.Accepted || receipt.Mode != contracthub.ShutdownModeDrain {
		t.Fatalf("缺省口径回执 = %+v，want accepted/drain", receipt)
	}
	if len(receipt.Hosts) != 0 {
		t.Fatalf("没有宿主时回执的 hosts 应为空：%v", receipt.Hosts)
	}
	driver.close()
	select {
	case <-h.server.Drained():
	case <-time.After(2 * time.Second):
		t.Fatal("没有宿主时空板子也该立刻宣布收尾完成")
	}
}

func TestBoardShutdownWaitReturnsAfterHostsDrain(t *testing.T) {
	h, clock := newLeaseHarness(t)
	driver := h.dialAndHello()
	host := h.dialAndHello()
	upid := mustRegister(t, host, hostRun("s-wait", 0, clock.Now())).Lease.UPID.Normalize()

	result := make(chan contracthub.Frame, 1)
	go func() {
		result <- driver.request(contracthub.MethodBoardShutdown, map[string]any{
			"mode": "drain", "timeout_ms": 2000, "wait": true,
		})
	}()
	if frame := host.read(); frame.Method != contracthub.MethodHostDrain {
		t.Fatalf("host got %q, want %q", frame.Method, contracthub.MethodHostDrain)
	}
	select {
	case frame := <-result:
		t.Fatalf("wait=true returned before host exited: %+v", frame)
	case <-time.After(120 * time.Millisecond):
	}
	host.request(contracthub.MethodHostDrained, contracthub.HostDrainedParams{
		UPID: upid, AckedSeq: 1, Reason: "wait test",
	})
	host.request(contracthub.MethodHostDeregister, map[string]any{"upid": upid})
	select {
	case frame := <-result:
		if frame.Error != nil {
			t.Fatalf("board.shutdown(wait=true): %v", frame.Error)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("board.shutdown(wait=true) did not return after host drain")
	}
}

// TestBoardShutdownIsIdempotent —— 判据 4：连发两次只下发一套 drain。
func TestBoardShutdownIsIdempotent(t *testing.T) {
	h, clock := newLeaseHarness(t)
	driver := h.dialAndHello()
	host := h.dialAndHello()
	mustRegister(t, host, hostRun("s-once", 0, clock.Now()))

	first := boardShutdown(t, driver, map[string]any{"mode": "drain", "timeout_ms": 2000})
	second := boardShutdown(t, driver, map[string]any{"mode": "drain", "timeout_ms": 2000})
	if !first.Accepted || !second.Accepted {
		t.Fatalf("两次都应 accepted：%+v / %+v", first, second)
	}
	if len(second.Hosts) != 1 {
		t.Fatalf("第二次回执的在册宿主 = %v（幂等要如实报当前在册）", second.Hosts)
	}
	// 宿主只收到一条 drain：第二条命令会让同一批宿主收两遍。
	if frame := host.read(); frame.Method != contracthub.MethodHostDrain {
		t.Fatalf("宿主收到 %q，want %q", frame.Method, contracthub.MethodHostDrain)
	}
	assertNoFrameWithin(t, host, 150*time.Millisecond)
}

// TestTurnOnDuringDrainingIsRefused —— 判据 5（§6 K5）：收尾中不接新活。
func TestTurnOnDuringDrainingIsRefused(t *testing.T) {
	h, clock := newLeaseHarness(t)
	driver := h.dialAndHello()
	host := h.dialAndHello()
	mustRegister(t, host, hostRun("s-busy", 0, clock.Now()))

	boardShutdown(t, driver, map[string]any{"mode": "drain", "timeout_ms": 2000})
	reply := driver.request(contracthub.MethodTurnOn, map[string]any{
		"session_id": "s-busy", "client_msg_id": "m-1",
		"input": map[string]any{"text": "收尾中还想跑一轮"},
	})
	expectCode(t, reply, contracthub.ErrCodeCapabilityMissing)
	if reply.Error.Remedy == "" {
		t.Fatal("拒绝必须带 remedy（要告诉人「正在退出」而不是让他重试）")
	}
}

// TestBoardShutdownRejectsUnknownMode —— 词表外的 mode 显式拒绝（不静默按 drain）。
func TestBoardShutdownRejectsUnknownMode(t *testing.T) {
	h := newHarness(t)
	driver := h.dialAndHello()
	reply := driver.request(contracthub.MethodBoardShutdown, map[string]any{"mode": "现在立刻马上"})
	expectCode(t, reply, contracthub.ErrCodeCapabilityMissing)
}

// assertNoFrameWithin 断言这段时间内没有新帧（用于"没有第二条命令"）。
//
// 现在这条路走 client 的唯一读协程（c.next）：超时只是"这一轮不等了"，读协程仍在
// 原地等，不会再有第二个 goroutine 去读同一个 FrameReader（那是 verifier `-race`
// 抓到的双读），也不会把下一帧偷走。连接在预算内断掉仍是"另一回事"，不算失败。
func assertNoFrameWithin(t *testing.T, c *client, budget time.Duration) {
	t.Helper()
	frame, err := c.next(budget)
	switch {
	case errors.Is(err, errReadBudget):
		// 正是期望：预算内没有帧。
	case err != nil:
		// 连接在预算内就断了：那是另一回事（不算"多了第二条命令"）。
		return
	default:
		t.Fatalf("不该再收到帧，实得 method=%q", frame.Method)
	}
}
