package server

import (
	"errors"
	"fmt"
	"sort"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// 本文件是 wi-m2-deliver-self（hub 侧）的判据：**一条过宽的规则被收窄到它本意**。
//
// 规则本意：子进程连接不得冒充**父会话**的主宿主（否则板上发给父会话的命令被孩子
// 吃掉）。此前 `hostConn` 一刀切排除所有带 parent 的连接，连"子进程当**自己**那个
// session 键的宿主"也一并禁了 —— 后果是子会话永远收不到投给自己那一轮
// （`turn.on` → HOST_UNREACHABLE「会话 … 没有活宿主」）。
//
// 三条判据分则钉住收窄后的语义：
//  1. 自己的键：带 parent 的连接**可投**（DeliverTurn 成功，帧真的落到它那条连接上）；
//  2. 父会话键：带 parent 的连接**仍不得占用**（有父活宿主 → 投父；父宿主退场后
//     仍不回落给子连接，而是 HOST_UNREACHABLE）；
//  3. 主宿主路径（不带 parent）逐字不变（回归）。
//
// 另外把"子进程连接到底落在 s.hosts 的哪几个 key 下"这一格**按事贴出来**
// （hostTableSnapshot 的读数进日志）：它是本项最关键的事实，靠猜会改错方向。

// hostTableSnapshot 把 s.hosts 的路由表折成可读快照（测试/诊断用）。
//
// 每行口径：`upid.session=<该连接的租约会话> parent=<nil 或 父会话ID/sub_id>`。
// 它读的是**真表**，不是任何派生读数——"子进程连接落在哪个 key 下"只能从这里看。
func hostTableSnapshot(s *Server) map[string][]string {
	s.hostMu.Lock()
	defer s.hostMu.Unlock()
	out := make(map[string][]string, len(s.hosts))
	for key, entries := range s.hosts {
		rows := make([]string, 0, len(entries))
		for _, binding := range entries {
			if binding.parent == nil {
				rows = append(rows, fmt.Sprintf("upid.session=%s parent=<nil>", binding.upid.SessionID))
				continue
			}
			rows = append(rows, fmt.Sprintf("upid.session=%s parent=%s/%s",
				binding.upid.SessionID, binding.parent.sessionID, binding.parent.subID))
		}
		sort.Strings(rows)
		out[key] = rows
	}
	return out
}

// logHostTable 把路由表快照打进测试日志（交付说明要能引用这段事实）。
func logHostTable(t *testing.T, s *Server, label string) {
	t.Helper()
	table := hostTableSnapshot(s)
	keys := make([]string, 0, len(table))
	for key := range table {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		t.Logf("[%s] hosts[%q] = %v", label, key, table[key])
	}
}

// expectNoFrame 断言这条连接**在预算内没有收到任何帧**。
//
// 它是"没投给这条连接"的正面证据（不是"我没读"）：有帧就失败；读超时才算通过。
//
// 实现要点（这里是 verifier `-race` 抓到的第二处竞态）：**不能在超时后把读协程
// 丢在原地**。早先的写法每次调用都另起一个 goroutine 读同一个 FrameReader，预算
// 到点后它仍阻塞着，下一次调用再起一个 —— 两条协程同时读同一份 bufio.Reader，
// 既报数据竞争，又会把本该由后一条判据读到的那一帧**偷**走。现在统一走
// client 的唯一读协程：超时只是"这一轮不等了"，读协程还在原地等，帧不会丢。
func expectNoFrame(t *testing.T, c *client, budget time.Duration) {
	t.Helper()
	frame, err := c.next(budget)
	switch {
	case errors.Is(err, errReadBudget):
		// 正是期望：预算内没有帧。
	case err != nil:
		t.Fatalf("等待期间这条连接出错了（它应保持安静）: %v", err)
	default:
		t.Fatalf("这条连接不该收到任何帧，实得 %q（params=%s）", frame.Method, string(frame.Params))
	}
}

// childSessionFixture 起一对"父宿主 + 子进程"连接（子进程带 Parent 块注册）。
type childSessionFixture struct {
	h           *harness
	parentCl    *client
	childCl     *client
	parentID    string
	childID     string
	parentUPID  contracthub.UPID
	childUPID   contracthub.UPID
	childEpoch  uint64
	parentEpoch uint64
}

func newChildSessionFixture(t *testing.T, parentSession, childSession, subID string) *childSessionFixture {
	t.Helper()
	h, clock := newLeaseHarness(t)
	now := clock.Now()
	mustPut(t, h.index, contracthub.SessionEntry{
		SessionID: parentSession, State: contracthub.SessionStateActive,
		UpdatedAt: now, LastActiveAt: now,
	})
	parentCl := h.dialAndHello()
	parentUPID := mustRegister(t, parentCl,
		hostRun(parentSession, 0, now.Add(-3*time.Minute))).Lease.UPID
	childCl := h.dialAndHello()
	granted := decodeResult[contracthub.HostRegisterResult](t, childCl.mustRequest(contracthub.MethodHostRegister,
		map[string]any{
			"upid": hostRun(childSession, 0, now.Add(-time.Minute)),
			"parent": map[string]any{
				"sub_id":      subID,
				"role":        "impl",
				"kind":        contracthub.SubsessionKindTeammate,
				"parent_upid": parentUPID.Key(),
			},
		}))
	if granted.Lease.SessionID != childSession {
		t.Fatalf("子进程应拿到自己会话的租约，实得 %+v", granted.Lease)
	}
	return &childSessionFixture{
		h: h, parentCl: parentCl, childCl: childCl,
		parentID: parentSession, childID: childSession,
		parentUPID: parentUPID, childUPID: granted.Lease.UPID,
		childEpoch: granted.Lease.Epoch, parentEpoch: parentUPID.Epoch,
	}
}

// mustDeliverFrame 读一条 `host.deliver` 帧并返回它的参数（帧真的到了才算投递）。
func mustDeliverFrame(t *testing.T, c *client) contracthub.HostDeliverParams {
	t.Helper()
	frame := c.read()
	if frame.Method != contracthub.MethodHostDeliver {
		t.Fatalf("期望收到 %q，实得 %q（error=%+v）",
			contracthub.MethodHostDeliver, frame.Method, frame.Error)
	}
	var params contracthub.HostDeliverParams
	if err := frame.DecodeParams(&params); err != nil {
		t.Fatalf("解析 host.deliver 参数: %v", err)
	}
	return params
}

// TestChildConnectionHostsItsOwnSessionKey —— 判据 ①（要放行的那一条）：
// 带 Parent 块的连接可以当**自己**那个 session 键的宿主：`turn.on` 受理，
// `host.deliver` 真的写到它那条连接上（回执 + 帧都贴进日志）。
//
// 同时钉住本项最关键的事实：子进程连接**只**落在它自己那个 key 下
// （`hosts[childSession]`，binding.parent 非 nil），**不**落进 `hosts[parentSession]`。
func TestChildConnectionHostsItsOwnSessionKey(t *testing.T) {
	const parentSession = "session-deliver-self-parent"
	const childSession = "session-deliver-self-child"
	f := newChildSessionFixture(t, parentSession, childSession, "impl-1")
	h := f.h

	logHostTable(t, h.server, "注册后")

	// 事实一（按事，不按猜）：子进程连接落在自己那个 key 下，且带 parent 指针。
	table := hostTableSnapshot(h.server)
	childRows, ok := table[childSession]
	if !ok || len(childRows) != 1 {
		t.Fatalf("子进程连接应落在 hosts[%q] 下且只有一条，实得 %v", childSession, table)
	}
	if want := fmt.Sprintf("upid.session=%s parent=%s/impl-1", childSession, parentSession); childRows[0] != want {
		t.Fatalf("子进程连接的路由项不符\n got=%q\nwant=%q", childRows[0], want)
	}
	// 事实二：父会话的 key 下**只有**父宿主这一条（子进程不落父键——那会让
	// bindHost 把孩子当成"同会话的另一条连接"摘掉并推 lease_revoked）。
	if parentRows := table[parentSession]; len(parentRows) != 1 ||
		parentRows[0] != fmt.Sprintf("upid.session=%s parent=<nil>", parentSession) {
		t.Fatalf("父会话 key 下应只有父宿主一条，实得 %v", parentRows)
	}

	// 归属解析入口是同一个 hostConn：它现在必须命中子连接（收窄后的行为）。
	conn, boundUPID, ok := h.server.hostConn(childSession)
	if !ok || conn == nil || !boundUPID.Equal(f.childUPID) {
		t.Fatalf("子会话的 hostConn 应命中子进程连接：ok=%v upid=%+v want=%+v", ok, boundUPID, f.childUPID)
	}

	// 线上判据：驱动对**子会话**发起一轮 → 受理 + 帧真的落到子连接上。
	driver := h.dialAndHello()
	reply := driver.mustRequest(contracthub.MethodTurnOn, map[string]any{
		"session_id":    childSession,
		"client_msg_id": "msg-deliver-self",
		"input":         map[string]any{"text": "继续"},
	})
	result := decodeResult[contracthub.TurnOnResult](t, reply)
	if !result.Accepted || result.TurnID == "" {
		t.Fatalf("子会话的 turn.on 应被受理，实得 %+v", result)
	}
	delivered := mustDeliverFrame(t, f.childCl)
	if delivered.TurnID != result.TurnID || delivered.ClientMsgID != "msg-deliver-self" {
		t.Fatalf("投给子连接的帧不符：%+v（回执 %+v）", delivered, result)
	}
	if !delivered.UPID.Equal(f.childUPID) {
		t.Fatalf("投递应带子进程自己的租约 UPID：%+v want=%+v", delivered.UPID, f.childUPID)
	}

	// 子会话那一轮不许顺带溜到父宿主上（那是"投错会话"的另一种形态）。
	expectNoFrame(t, f.parentCl, 150*time.Millisecond)

	t.Logf("判据①：turn.on(%s) -> accepted turn_id=%s seq=%d；host.deliver(upid=%s turn=%s client_msg=%s)",
		childSession, result.TurnID, result.Seq, delivered.UPID.Key(), delivered.TurnID, delivered.ClientMsgID)
}

// TestChildConnectionNeverHostsParentSessionKey —— 判据 ②（被保留的那条不变量）：
// 带 Parent 块的连接**不得**当父会话键的宿主。
//
// 两半都要，缺一半就等于"放行到把父会话也交出去了"：
//   - 有父活宿主：投给**父**（子连接保持安静）；
//   - 父宿主退场（deregister）之后：仍然不许回落到子连接，逐字拒绝
//     HOST_UNREACHABLE / ErrHostNotBound。
func TestChildConnectionNeverHostsParentSessionKey(t *testing.T) {
	const parentSession = "session-deliver-guard-parent"
	const childSession = "session-deliver-guard-child"
	f := newChildSessionFixture(t, parentSession, childSession, "impl-1")
	h := f.h
	driver := h.dialAndHello()

	// 前半：父宿主活着 —— hostConn(父键) 必须是父宿主，帧投给父宿主。
	parentConn, parentBound, ok := h.server.hostConn(parentSession)
	if !ok || parentConn == nil || !parentBound.Equal(f.parentUPID) {
		t.Fatalf("父会话键应命中父宿主：ok=%v upid=%+v want=%+v", ok, parentBound, f.parentUPID)
	}
	childConn, _, childOK := h.server.hostConn(childSession)
	if !childOK || childConn == nil {
		t.Fatal("子会话键应命中子进程连接（否则下面「父键不命中子连接」的对照失去意义）")
	}
	if parentConn == childConn {
		t.Fatal("父会话键不许命中子进程连接")
	}
	parentResult := decodeResult[contracthub.TurnOnResult](t, driver.mustRequest(contracthub.MethodTurnOn,
		map[string]any{
			"session_id":    parentSession,
			"client_msg_id": "msg-parent-turn",
			"input":         map[string]any{"text": "父会话的一轮"},
		}))
	if !parentResult.Accepted {
		t.Fatalf("父会话的 turn.on 应被受理，实得 %+v", parentResult)
	}
	parentDelivered := mustDeliverFrame(t, f.parentCl)
	if !parentDelivered.UPID.Equal(f.parentUPID) || parentDelivered.TurnID != parentResult.TurnID {
		t.Fatalf("父会话的一轮应投给父宿主：%+v（回执 %+v）", parentDelivered, parentResult)
	}
	expectNoFrame(t, f.childCl, 150*time.Millisecond)

	// 后半：父宿主交还写权退场，子进程连接还在（hostConnFor 仍能命中它）。
	f.parentCl.mustRequest(contracthub.MethodHostDeregister, map[string]any{"upid": f.parentUPID})
	if _, _, stillBound := h.server.hostConn(parentSession); stillBound {
		t.Fatal("父宿主已 deregister，父会话键不该还有宿主")
	}
	if _, _, childStillThere := h.server.hostConnFor(parentSession, "impl-1"); !childStillThere {
		t.Fatal("子进程连接应该还在路由表里（否则这条判据测的不是「不回落」）")
	}
	// 直接打在归属解析 + 投递口上：父键没有宿主，且**不**回落到子连接。
	if err := h.server.DeliverTurn(parentSession, "turn-forbidden", "msg-forbidden",
		contracthub.HostInput{Text: "不该被孩子吃掉的命令"}); !errors.Is(err, apphub.ErrHostNotBound) {
		t.Fatalf("父会话键没有活宿主时 DeliverTurn 必须回 ErrHostNotBound，实得 %v", err)
	}
	// 线上原文：仍报 HOST_UNREACHABLE（本板未装配 Launcher → 唤醒即被拒）。
	refusal := driver.request(contracthub.MethodTurnOn, map[string]any{
		"session_id":    parentSession,
		"client_msg_id": "msg-parent-after-deregister",
		"input":         map[string]any{"text": "父宿主已经退场了"},
	})
	expectCode(t, refusal, contracthub.ErrCodeHostUnreachable)
	expectNoFrame(t, f.childCl, 150*time.Millisecond)

	t.Logf("判据②：父活宿主 -> host.deliver(turn=%s upid=%s)；父宿主 deregister 后 -> %s / %s",
		parentDelivered.TurnID, parentDelivered.UPID.Key(),
		refusal.Error.Code, refusal.Error.Message)
}

// TestPrimaryHostPathUnchanged —— 判据 ③（回归）：不带 Parent 块的主宿主路径逐字不变
// （注册 → hostConn → turn.on → host.deliver → heartbeat 之后仍命中同一条连接）。
func TestPrimaryHostPathUnchanged(t *testing.T) {
	h, clock := newLeaseHarness(t)
	now := clock.Now()
	const sessionID = "session-primary-unchanged"
	mustPut(t, h.index, contracthub.SessionEntry{
		SessionID: sessionID, State: contracthub.SessionStateActive,
		UpdatedAt: now, LastActiveAt: now,
	})
	hostCl := h.dialAndHello()
	upid := mustRegister(t, hostCl, hostRun(sessionID, 0, now.Add(-time.Minute))).Lease.UPID

	conn, bound, ok := h.server.hostConn(sessionID)
	if !ok || conn == nil || !bound.Equal(upid) {
		t.Fatalf("主宿主注册后 hostConn 应命中它：ok=%v upid=%+v want=%+v", ok, bound, upid)
	}
	driver := h.dialAndHello()
	result := decodeResult[contracthub.TurnOnResult](t, driver.mustRequest(contracthub.MethodTurnOn,
		map[string]any{
			"session_id":    sessionID,
			"client_msg_id": "msg-primary",
			"input":         map[string]any{"text": "主宿主的一轮"},
		}))
	if !result.Accepted {
		t.Fatalf("主宿主路径的 turn.on 应被受理，实得 %+v", result)
	}
	delivered := mustDeliverFrame(t, hostCl)
	if !delivered.UPID.Equal(upid) || delivered.TurnID != result.TurnID {
		t.Fatalf("主宿主路径投递不符：%+v（回执 %+v）", delivered, result)
	}

	// 心跳（不带 Parent 块）之后解析结论不变 —— 收窄没有动主宿主这条链。
	hostCl.mustRequest(contracthub.MethodHostHeartbeat, map[string]any{"upid": upid})
	conn, bound, ok = h.server.hostConn(sessionID)
	if !ok || conn == nil || !bound.Equal(upid) {
		t.Fatalf("心跳之后 hostConn 应仍命中主宿主：ok=%v upid=%+v", ok, bound)
	}
	logHostTable(t, h.server, "主宿主回归")
	t.Logf("判据③：主宿主 turn.on -> accepted turn_id=%s；host.deliver(upid=%s)",
		result.TurnID, delivered.UPID.Key())
}
