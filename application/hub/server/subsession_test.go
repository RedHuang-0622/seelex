package server

import (
	"context"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// 本文件是 wi-m1-registry 的板侧判据：hub 要能回答"某会话下有哪些子进程、各自是谁"。
//
// 五条判据一一对应工作项的验收点：
//  1. 老宿主（sub 整段缺席）不报错、计数照旧；
//  2. 新宿主（带全身份）的身份真的落进索引投影；
//  3. 同一 (session_id, sub_id) 重复 spawned 不再 +1；
//  4. exited 不带身份也合法（按 sub_id 移除 / 老口径 -1）；
//  5. 子进程自己 register 后出现在父会话的子进程连接表里，且父会话的命令
//     仍然投给**父宿主**（归属与写权不互相冒充）。

// subsessionEntry 读索引行（判据断言投影，不读 hub 内存）。
func subsessionEntry(t *testing.T, index apphub.SessionIndex, sessionID string) contracthub.SessionEntry {
	t.Helper()
	entry, err := index.Get(context.Background(), sessionID)
	if err != nil {
		t.Fatalf("读索引 %s: %v", sessionID, err)
	}
	return entry
}

// exitSubsession 让某个宿主上报一次 host.subsession.exited。
func exitSubsession(t *testing.T, c *client, upid contracthub.UPID, sub any) contracthub.Frame {
	t.Helper()
	params := map[string]any{"upid": upid}
	if sub != nil {
		params["sub"] = sub
	}
	return c.request(contracthub.MethodHostSubsessionExit, params)
}

// TestSubsessionExitedWithoutIdentityStillLegal —— 判据 2 的另一半（§3.4 末行）：
// exited 不带身份也合法：老口径 -1；带 sub_id 时按它移除那条投影。
func TestSubsessionExitedWithoutIdentityStillLegal(t *testing.T) {
	h := newHarness(t)
	const sessionID = "session-exited"
	mustPut(t, h.index, contracthub.SessionEntry{
		SessionID: sessionID, State: contracthub.SessionStateActive,
		SubsessionCount: 1,
		UpdatedAt:       fixedNow, LastActiveAt: fixedNow,
	})
	c := h.dialAndHello()
	parent := hostRun(sessionID, 1, fixedNow.Add(-time.Minute))

	// 老宿主：exited 不带身份 -> 计数减回到 0。
	exitSubsession(t, c, parent, nil)
	if entry := subsessionEntry(t, h.index, sessionID); entry.SubsessionCount != 0 {
		t.Fatalf("老口径 exited 应把计数减回 0，实得 %d", entry.SubsessionCount)
	}

	// 新宿主：带 sub_id 摘要 -> exited 带着同一个 sub_id 时投影与计数一起消失。
	mustPut(t, h.index, contracthub.SessionEntry{
		SessionID:       sessionID,
		State:           contracthub.SessionStateActive,
		SubsessionCount: 1,
		Subsessions: []contracthub.SubsessionSummary{{
			SubsessionIdentity: contracthub.SubsessionIdentity{
				SubID: "arch-1", PID: 4242, Role: "arch",
			},
		}},
		UpdatedAt: fixedNow, LastActiveAt: fixedNow,
	})
	exitSubsession(t, c, parent, map[string]any{"sub_id": "arch-1"})
	entry := subsessionEntry(t, h.index, sessionID)
	if entry.SubsessionCount != 0 {
		t.Fatalf("按 sub_id 移除后计数应为 0，实得 %d", entry.SubsessionCount)
	}
	if len(entry.Subsessions) != 0 {
		t.Fatalf("按 sub_id 移除后投影应为空，实得 %+v", entry.Subsessions)
	}
	// 重投的 exited（同 sub_id 再来一次）不许把计数减成负数（夹在 0）。
	exitSubsession(t, c, parent, map[string]any{"sub_id": "arch-1"})
	if entry := subsessionEntry(t, h.index, sessionID); entry.SubsessionCount != 0 {
		t.Fatalf("重投的 exited 让计数变成 %d（应夹在 0）", entry.SubsessionCount)
	}
	t.Logf("exited 三种形状 -> count=%d subsessions=%+v", entry.SubsessionCount, entry.Subsessions)
}

// TestSubsessionChildRegisterJoinsParentRoutingChain —— 判据 5：
// 子进程自己 host.register（带 Parent 块）后：拿自己的租约、出现在父会话的
// 子进程连接表里、索引投影带上 pid/epoch，而父会话的命令**仍投给父宿主**。
func TestSubsessionChildRegisterJoinsParentRoutingChain(t *testing.T) {
	// 这条判据要打在**真实持久 epoch** 上：内存仲裁器不分配期号（epoch 会一直是 0），
	// 那就测不出"子进程的写权按它自己那一版 epoch 判"这一格。
	h, clock := newLeaseHarness(t)
	now := clock.Now()
	const parentSession = "session-parent-chain"
	const childSession = "session-parent-chain-arch"
	mustPut(t, h.index, contracthub.SessionEntry{
		SessionID: parentSession, State: contracthub.SessionStateActive,
		UpdatedAt: now, LastActiveAt: now,
	})

	parentClient := h.dialAndHello()
	parentUPID := mustRegister(t, parentClient,
		hostRun(parentSession, 0, now.Add(-3*time.Minute))).Lease.UPID

	childClient := h.dialAndHello()
	childRun := hostRun(childSession, 0, now.Add(-time.Minute))
	granted := decodeResult[contracthub.HostRegisterResult](t, childClient.mustRequest(contracthub.MethodHostRegister,
		map[string]any{
			"upid": childRun,
			"parent": map[string]any{
				"sub_id":       "arch-1",
				"role":         "arch",
				"kind":         contracthub.SubsessionKindTeammate,
				"parent_upid":  parentUPID.Key(),
				"work_item_id": "wi-m1-registry",
			},
		}))

	// 1) 子进程走的是**现有** register 路径：拿到的是它自己会话的租约。
	if granted.Lease.SessionID != childSession || granted.Lease.Epoch != 1 || !granted.Registered {
		t.Fatalf("子进程应拿到自己会话的租约，实得 %+v", granted.Lease)
	}
	if granted.Lease.UPID.SessionID != childSession || granted.Lease.UPID.PID != childRun.PID ||
		!granted.Lease.UPID.StartedAt.Equal(childRun.StartedAt) {
		t.Fatalf("租约 UPID 应是子进程自己报的那一段运行（epoch 由 store 分配）：%+v", granted.Lease.UPID)
	}

	// 2) 归属链：父会话下能按 sub_id 找到这条连接（同一张路由表）。
	bindings := h.server.subsessionBindingsOf(parentSession)
	if len(bindings) != 1 || bindings[0].SubID != "arch-1" || bindings[0].ParentUPID != parentUPID.Key() {
		t.Fatalf("父会话的子进程连接表不符：%+v", bindings)
	}
	conn, childBound, ok := h.server.hostConnFor(parentSession, "arch-1")
	if !ok || conn == nil {
		t.Fatal("按 (父会话, sub_id) 找不到子进程连接")
	}
	if !childBound.Equal(granted.Lease.UPID) {
		t.Fatalf("命中的连接 UPID 不符：%+v", childBound)
	}
	if _, _, found := h.server.hostConnFor(parentSession, "sub-unknown"); found {
		t.Fatal("未登记的 sub_id 不该被路由到任何连接")
	}

	// 3) 父会话的主宿主仍然是父宿主（子进程不许冒充父会话的写者：那会把命令投错会话）。
	parentConn, parentBound, ok := h.server.hostConn(parentSession)
	if !ok || parentConn == nil || !parentBound.Equal(parentUPID) {
		t.Fatalf("父会话的主宿主被顶掉了：upid=%+v", parentBound)
	}
	if parentConn == conn {
		t.Fatal("父会话的 hostConn 不该返回子进程那条连接")
	}

	// 4) 索引投影：pid/epoch 取自子进程自己的租约（权威），其余来自 Parent 块。
	entry := subsessionEntry(t, h.index, parentSession)
	if entry.SubsessionCount != 1 || len(entry.Subsessions) != 1 {
		t.Fatalf("父会话投影不符：count=%d subs=%+v", entry.SubsessionCount, entry.Subsessions)
	}
	projected := entry.Subsessions[0]
	if projected.SubID != "arch-1" || projected.PID != granted.Lease.UPID.PID ||
		projected.Epoch != granted.Lease.Epoch || projected.Role != "arch" ||
		projected.Kind != contracthub.SubsessionKindTeammate ||
		projected.WorkItemID != "wi-m1-registry" || projected.ParentUPID != parentUPID.Key() {
		t.Fatalf("子进程身份投影不符：%+v", projected)
	}

	// 5) 子进程的心跳不许把归属指针抹掉（心跳本来不带 Parent 块）。
	childClient.mustRequest(contracthub.MethodHostHeartbeat, map[string]any{"upid": granted.Lease.UPID})
	if _, _, stillThere := h.server.hostConnFor(parentSession, "arch-1"); !stillThere {
		t.Fatal("子进程心跳之后归属被抹掉了（touchHost 丢了 parent 指针）")
	}

	// 6) 子进程的写权仍按它自己那一版 epoch 判：旧的 epoch 一律 EPOCH_STALE。
	stale := hostRun(childSession, 0, now.Add(-30*time.Second))
	expectCode(t, childClient.request(contracthub.MethodHostAppend, map[string]any{
		"upid":   stale,
		"events": []map[string]any{{"kind": contracthub.HostEventTurnStarted}},
	}), contracthub.ErrCodeEpochStale)

	t.Logf("子进程 register -> lease=%s(%s) parent_bindings=%+v projection=%+v",
		granted.Lease.SessionID, granted.Lease.UPID.Key(), bindings, projected)
}

// TestSubsessionChildRegisterRejectsBrokenParentBlock —— 归属块是"这条连接属于哪个
// 会话"的唯一来源：解析不出来就显式拒绝，绝不猜一个父会话。
func TestSubsessionChildRegisterRejectsBrokenParentBlock(t *testing.T) {
	h := newHarness(t)
	child := h.dialAndHello()
	childRun := hostRun("session-child-broken", 0, fixedNow.Add(-time.Minute))
	goodParent := hostRun("s-parent", 1, fixedNow).Key()

	broken := []struct {
		name   string
		parent map[string]any
	}{
		{"缺 sub_id", map[string]any{"role": "arch", "parent_upid": goodParent}},
		{"parent_upid 非 Key 形态", map[string]any{"sub_id": "arch-1", "parent_upid": "s-parent"}},
		{"parent_upid 缺段", map[string]any{"sub_id": "arch-1", "parent_upid": "s-parent|e1|p42"}},
	}
	for _, brokenCase := range broken {
		reply := child.request(contracthub.MethodHostRegister, map[string]any{
			"upid": childRun, "parent": brokenCase.parent,
		})
		if reply.Error == nil || reply.Error.Code != LocalCodeBadFrame {
			t.Fatalf("%s：应回 BAD_FRAME，实得 %s", brokenCase.name, mustJSON(reply))
		}
		if reply.Error.Remedy == "" {
			t.Errorf("%s：显式拒绝必须带 remedy（告诉子进程该怎么写）", brokenCase.name)
		}
		t.Logf("%s -> %s / %s", brokenCase.name, reply.Error.Code, reply.Error.Message)
	}
}

// TestTurnOffCascadesInterruptToSubsessionHosts 钉住急停的级联判据（2026-12-03）：
//
//   - 驱动对父会话 `turn.off` 时，板先把 `host.interrupt` 发给名下在飞的**子会话
//     宿主**，再发给父宿主——子代理只暂停（cancel 本轮），**不是** KillAll；
//   - 这条级联落在板侧：父→子的连接表只有板有（子进程 register 时登记），
//     宿主进程看不到兄弟连接。
func TestTurnOffCascadesInterruptToSubsessionHosts(t *testing.T) {
	h, clock := newLeaseHarness(t)
	now := clock.Now()
	const parentSession = "session-parent-stop"
	const childSession = "session-parent-stop-arch"
	mustPut(t, h.index, contracthub.SessionEntry{
		SessionID: parentSession, State: contracthub.SessionStateActive,
		UpdatedAt: now, LastActiveAt: now,
	})

	parentClient := h.dialAndHello()
	parentUPID := mustRegister(t, parentClient,
		hostRun(parentSession, 0, now.Add(-3*time.Minute))).Lease.UPID

	childClient := h.dialAndHello()
	granted := decodeResult[contracthub.HostRegisterResult](t, childClient.mustRequest(
		contracthub.MethodHostRegister, map[string]any{
			"upid": hostRun(childSession, 0, now.Add(-time.Minute)),
			"parent": map[string]any{
				"sub_id":      "arch-1",
				"role":        "arch",
				"kind":        contracthub.SubsessionKindTeammate,
				"parent_upid": parentUPID.Key(),
			},
		}))

	driver := h.dialAndHello()
	driver.mustRequest(contracthub.MethodTurnOff, map[string]any{
		"session_id": parentSession,
		"mode":       "interrupt",
	})

	childFrame, err := childClient.next(2 * time.Second)
	if err != nil {
		t.Fatalf("子宿主没有收到 host.interrupt: %v", err)
	}
	if childFrame.Method != contracthub.MethodHostInterrupt {
		t.Fatalf("子宿主收到 %q，want host.interrupt", childFrame.Method)
	}
	var childParams contracthub.HostInterruptParams
	if decodeErr := childFrame.DecodeParams(&childParams); decodeErr != nil {
		t.Fatalf("子宿主的 host.interrupt 参数无法解析: %v", decodeErr)
	}
	if childParams.ClearQueue {
		t.Fatal("turn.off(interrupt) 不得替用户做“丢弃队列”的决定")
	}

	parentFrame, err := parentClient.next(2 * time.Second)
	if err != nil {
		t.Fatalf("父宿主没有收到 host.interrupt: %v", err)
	}
	if parentFrame.Method != contracthub.MethodHostInterrupt {
		t.Fatalf("父宿主收到 %q，want host.interrupt", parentFrame.Method)
	}

	// 级联只 interrupt、不 Kill：两条宿主连接都必须还活着（能应答心跳）。
	heartbeat(t, childClient, granted.Lease.UPID)
	heartbeat(t, parentClient, parentUPID)
}
