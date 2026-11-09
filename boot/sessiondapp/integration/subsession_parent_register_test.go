package integration

// subsession_parent_register_test.go — wi-m2-parent-block 的判据 1/2 + 反向自查。
//
// 背景（本件要修的那个洞）：子进程的 `host.register` 此前只发 `upid`，不带 `parent`
// 块。hub 的 `hostOrigin`（application/hub/server/hostlink.go）于是把这条连接当**独立
// 父会话**，`applySubsessionProgress` 在"本会话名下"找不到摘要，逐帧丢弃——生产者发了
// seq=1..6，板上 0 帧、回执 `applied=false duplicate=false`。
//
// 本件让子进程 register 带上 parent 块（`contracthub.SubsessionIdentity`，与父宿主
// `host.subsession.spawned` 上报的 `sub` 段**同一份契约类型**），并在这里用**真板子 +
// 真管道 + 真宿主**量三件事：
//
//	判据 1 TestSubsessionRegisterCarriesParentBlockOnTheWire
//	        子进程 register 之后，板上**父会话**那一行出现该子进程的摘要，逐格身份对得上；
//	        子会话自己那一行没有任何投影（归属落在父会话，不是自己）。
//	判据 2 TestSubsessionProgressLandsOnParentSession
//	        从子进程连接发出的 `host.subsession.progress` 落到**父会话**的摘要上，
//	        帧级回执 `applied=true`（不再是 applied=false duplicate=false）；同一 (sub_id,seq)
//	        重投是 `applied=false duplicate=true`（幂等，证明 applied 那一格真的在说投影改没改）。
//	反向自查 TestChildConnectionOwnsItsOwnTurnAndNotTheParents
//	        `turn.on → 子会话自己` 仍可达（wi-m2-deliver-self 放行自键）；而
//	        `turn.on → 父会话` 只到父宿主那条连接——带 parent 块的子连接没有冒充父会话主宿主。
//
// 替身的边界：回合执行器是记录型替身（本件不判回合内容），但两处载荷都走真 encode →
// 真管道 → 真板子 decode，帧与回执都是线上原文。

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	. "github.com/RedHuang-0622/seelex/boot/sessiondapp"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// parentBlockParentSession / parentBlockChildSession 是本组判据的两个会话。
//
// 子进程的 `--session-id`（= 它的 SubsessionIdentity.SubID）就是父宿主 `spawned`
// 时报的那个 sub_id（`boot/subsession_spawn.go` 的 argv：`--session-id=<subID>`），
// 所以这里两者同一个常量——判据正是"子进程自己说的 sub_id 与父会话摘要里的那条对得上"。
const (
	parentBlockParentSession = "s-parent-block"
	parentBlockChildSession  = "impl-wi-m2-parent-block"
	parentBlockSubID         = parentBlockChildSession
)

// recordedTurn 是一次 `host.deliver` 的读数（投递到没到就看它）。
type recordedTurn struct {
	SessionID string
	TurnID    string
	Input     string
	// ClientMsgIDs 是宿主 runTurn 注进 ctx 的提交身份（WP-1 宿主腿判据读数）。
	ClientMsgIDs []string
}

// recordingTurnRunner 是宿主侧回合执行器的记录型替身：只记下"我收到了这一轮"，不产事件。
//
// 为什么替身够用：本件量的是**投递到没到**（连接路由）与**帧落没落地**（索引投影），
// 回合内容不是判据；两个宿主都是真 RunHost、真管道、真板子，替身只顶"跑回合"这一格。
type recordingTurnRunner struct {
	mu      sync.Mutex
	calls   []recordedTurn
	arrived chan recordedTurn
}

func newRecordingTurnRunner() *recordingTurnRunner {
	return &recordingTurnRunner{arrived: make(chan recordedTurn, 8)}
}

func (r *recordingTurnRunner) RunTurn(ctx context.Context, sessionID, turnID, input string,
	_ func(contracthub.HostEvent)) error {
	turn := recordedTurn{
		SessionID: sessionID, TurnID: turnID, Input: input,
		ClientMsgIDs: TurnClientMsgIDsFromContext(ctx),
	}
	r.mu.Lock()
	r.calls = append(r.calls, turn)
	r.mu.Unlock()
	select {
	case r.arrived <- turn:
	default:
	}
	return nil
}

func (r *recordingTurnRunner) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.calls)
}

func (r *recordingTurnRunner) waitTurn(t *testing.T, point string) recordedTurn {
	t.Helper()
	select {
	case turn := <-r.arrived:
		return turn
	case <-time.After(5 * time.Second):
		t.Fatalf("%s：宿主 5 秒内没收到 host.deliver（投递没到 = 这条路断了）", point)
		return recordedTurn{}
	}
}

// subsessionProgressReceipt 是 `host.subsession.progress` 的**帧级回执**
// （application/hub/server/subsession_progress.go 的 subsessionProgressResult）。
//
// 三格各答一件事：收到了（accepted）、真的改了投影（applied）、这是重投（duplicate）。
// 本件的核心判据就落在 applied 上——修之前它是 false。
type subsessionProgressReceipt struct {
	Accepted  bool `json:"accepted"`
	Applied   bool `json:"applied"`
	Duplicate bool `json:"duplicate"`
}

// startParentBlockHost 起一台真宿主（真管道 + 真板子）；subsession 非 nil 即"本进程是子进程"。
func startParentBlockHost(t *testing.T, rig *identityRig, sessionID string,
	turn TurnRunner, subsession *contracthub.SubsessionIdentity) (*SessiondHost, *syncBuffer) {
	t.Helper()
	log := &syncBuffer{}
	host, err := RunHost(HostOptions{
		PipePath: rig.pipePath, StateDir: rig.stateDir, SessionID: sessionID,
		Turn: turn, Out: log, ErrOut: log,
		// 这就是本件加的那一格：子进程的 register 会带上它（`parent` 块）。
		Subsession: subsession,
	})
	if err != nil {
		t.Fatalf("RunHost(%s): %v\n%s", sessionID, err, log.String())
	}
	// RunHost 只完成注册；收 `host.deliver` 是靠 Serve 的收件循环（判据 3 要量投递，
	// 少了这一条就成了"板子写了帧、没人读"的假失败）。
	served := make(chan error, 1)
	go func() { served <- host.Serve() }()
	t.Cleanup(func() {
		if err := host.Shutdown("用例收尾"); err != nil {
			t.Errorf("host(%s).Shutdown: %v", sessionID, err)
		}
		// Shutdown 关掉连接就是 Serve 的正常退出路径（它回的就是"hub 连接已关"）：
		// 只在失败时把原因打出来，不让收尾噪声淹没判据。
		if serveErr := <-served; serveErr != nil && !errors.Is(serveErr, ErrHostStopped) {
			t.Logf("host(%s).Serve 收尾：%v", sessionID, serveErr)
		}
		if t.Failed() {
			t.Logf("---- 宿主 %s 回显 ----\n%s", sessionID, log.String())
		}
	})
	return host, log
}

// parentBlockRig 是"父宿主 + 子进程宿主 + 一台真板子"的装置。
type parentBlockRig struct {
	rig        *identityRig
	parent     *SessiondHost
	child      *SessiondHost
	parentTurn *recordingTurnRunner
	childTurn  *recordingTurnRunner
	childLog   *syncBuffer
	identity   contracthub.SubsessionIdentity
}

// newParentBlockRig 按**生产顺序**装配：父会话先有索引行 → 父宿主注册 → 子进程用父宿主
// 注册之后的完整 UPID（`UPID.Key()`）作 `--parent-upid` 注册。
func newParentBlockRig(t *testing.T) *parentBlockRig {
	t.Helper()
	rig := newIdentityRig(t)
	// 索引行要先在（hub 的 upsertSubsessionWith 要求父会话那一行存在，否则投影无处可落）。
	rig.createSession(parentBlockParentSession)
	rig.createSession(parentBlockChildSession)

	parentTurn := newRecordingTurnRunner()
	parent, _ := startParentBlockHost(t, rig, parentBlockParentSession, parentTurn, nil)

	// 子进程的身份走**生产构造函数**（argv/spec → subsessionIdentity → register 的 parent 块），
	// 不是测试现场拼一份形状：那样判据会绕过真正要审的那段代码。
	childApp := NewBareSessiondApp(SessiondOptions{
		Role: SessiondRoleSubsession, Kind: SessiondKindTeammate,
		SessionID: parentBlockChildSession, RoleName: "impl",
		ParentUPID: parent.Upid().Key(),
		ErrOut:     &syncBuffer{},
	})
	identity := childApp.SubsessionIdentity()
	if identity == nil {
		t.Fatalf("subsessionIdentity() 对本进程（role=subsession，sub_id 与 parent_upid 都在）返回 nil：" +
			"那就是本件的洞本身——register 不带 parent 块")
	}

	childTurn := newRecordingTurnRunner()
	child, childLog := startParentBlockHost(t, rig, parentBlockChildSession, childTurn, identity)
	return &parentBlockRig{
		rig: rig, parent: parent, child: child,
		parentTurn: parentTurn, childTurn: childTurn, childLog: childLog,
		identity: *identity,
	}
}

// TestSubsessionRegisterCarriesParentBlockOnTheWire —— 判据 1。
func TestSubsessionRegisterCarriesParentBlockOnTheWire(t *testing.T) {
	ctxRig := newParentBlockRig(t)

	// —— 父会话那一行：hub 认下了这条子连接（bindSubsessionHost 的产物） ——
	parentEntry, subsessions := ctxRig.rig.subsessionsOf(parentBlockParentSession)
	if len(subsessions) != 1 {
		t.Fatalf("子进程 register 之后，父会话 %s 名下应有 1 条子进程摘要，实际 %d 条（count=%d）：%+v\n%s",
			parentBlockParentSession, len(subsessions), parentEntry.SubsessionCount,
			subsessions, ctxRig.childLog.String())
	}
	summary := subsessions[0]
	got := summary.SubsessionIdentity
	childUPID := ctxRig.child.Upid()
	t.Logf("判据 1 实测：父会话 %s 的 subsessions[0] = %+v（state=%q seq=%d count=%d）",
		parentBlockParentSession, got, summary.State, summary.Seq, parentEntry.SubsessionCount)

	problems := make([]string, 0, 8)
	check := func(field, gotValue, wantValue string) {
		if gotValue != wantValue {
			problems = append(problems, field+"="+strconv.Quote(gotValue)+" want "+strconv.Quote(wantValue))
		}
	}
	// 比对的是**子进程 register 时实际发出去的那份身份**（ctxRig.identity），不是再抄一遍
	// 字面量：判的是"板子上落下的 == 线上发出去的"。
	check("sub_id", got.SubID, ctxRig.identity.SubID)
	check("parent_upid", got.ParentUPID, ctxRig.identity.ParentUPID)
	check("role", got.Role, ctxRig.identity.Role)
	check("kind", got.Kind, ctxRig.identity.Kind)
	if ctxRig.identity.ParentUPID != ctxRig.parent.Upid().Key() {
		t.Fatalf("子进程的 parent_upid 必须逐字等于父宿主注册后的 UPID.Key()：%q vs %q",
			ctxRig.identity.ParentUPID, ctxRig.parent.Upid().Key())
	}
	// work_item_id 是**父宿主派活时**的事实，子进程手上没有：这里必须留空（编一个就是第二份事实）。
	check("work_item_id（子进程没有这一格，父宿主 spawned 之后才有）", got.WorkItemID, "")
	// pid / epoch 以子进程自己的租约为准（hub 侧 childSubsessionIdentity 的口径）。
	if got.PID != childUPID.PID || got.PID != os.Getpid() {
		problems = append(problems, "pid="+strconv.Itoa(got.PID)+" want 子进程自己的 "+strconv.Itoa(childUPID.PID)+
			"（本测试进程 "+strconv.Itoa(os.Getpid())+"）")
	}
	if got.Epoch != childUPID.Epoch || got.Epoch == 0 {
		problems = append(problems, "epoch="+strconv.Itoa(int(got.Epoch))+" want 子进程租约 epoch="+strconv.Itoa(int(childUPID.Epoch)))
	}
	if len(problems) > 0 {
		t.Fatalf("父会话摘要里的身份段逐格不对：\n- %s", strings.Join(problems, "\n- "))
	}
	if parentEntry.SubsessionCount != 1 {
		t.Fatalf("父会话子进程计数=%d want 1（register 建的那一条按口径 +1）", parentEntry.SubsessionCount)
	}

	// —— 子会话自己那一行：没有任何投影（归属落在**父会话**，不是自己） ——
	childEntry, childSubs := ctxRig.rig.subsessionsOf(parentBlockChildSession)
	if len(childSubs) != 0 || childEntry.SubsessionCount != 0 {
		t.Fatalf("子会话自己那一行不该有子进程投影（归属应落在父会话），实际 %d 条 / count=%d：%+v",
			len(childSubs), childEntry.SubsessionCount, childSubs)
	}
}

// TestSubsessionProgressLandsOnParentSession —— 判据 2（本件的主判据）。
func TestSubsessionProgressLandsOnParentSession(t *testing.T) {
	ctxRig := newParentBlockRig(t)

	frames := []contracthub.SubsessionProgress{
		{SubID: parentBlockSubID, Seq: 1, State: contracthub.SubsessionStateRunning,
			Step: "read_file", At: time.Now().UTC()},
		{SubID: parentBlockSubID, Seq: 2, State: contracthub.SubsessionStateRunning,
			Step: "bash", At: time.Now().UTC()},
		{SubID: parentBlockSubID, Seq: 3, State: contracthub.SubsessionStateDone,
			Step: "回合结束", At: time.Now().UTC()},
	}
	for _, frame := range frames {
		var receipt subsessionProgressReceipt
		// 这一句与 `ReportSubsessionProgress` 内部是**同一条语句**（同一个方法名、同一个
		// 契约类型 `SubsessionProgress`、同一个 encode），区别只是把帧级回执接下来——
		// 判据要的就是 `applied` 那一格，生产入口（下面的 ReportSubsessionProgress）不回传它。
		if err := ctxRig.child.HostConnection().Call(contracthub.MethodHostSubsessionProgress, frame, &receipt); err != nil {
			t.Fatalf("host.subsession.progress(seq=%d): %v\n%s", frame.Seq, err, ctxRig.childLog.String())
		}
		t.Logf("判据 2 帧原文 seq=%d state=%s step=%q → 回执 %+v", frame.Seq, frame.State, frame.Step, receipt)
		if !receipt.Accepted {
			t.Fatalf("seq=%d 没被受理（accepted=false）：%+v", frame.Seq, receipt)
		}
		if !receipt.Applied || receipt.Duplicate {
			t.Fatalf("seq=%d 没有落到投影上（applied=%v duplicate=%v）——修之前这里的形状就是 "+
				"applied=false duplicate=false（hub 把这条连接当独立父会话，找不到摘要）",
				frame.Seq, receipt.Applied, receipt.Duplicate)
		}
	}

	// —— 生产入口（不带回执）也照样落地 ——
	if err := ctxRig.child.ReportSubsessionProgress(contracthub.SubsessionProgress{
		SubID: parentBlockSubID, Seq: 4, State: contracthub.SubsessionStateDone, Step: "收尾",
	}); err != nil {
		t.Fatalf("ReportSubsessionProgress(seq=4): %v\n%s", err, ctxRig.childLog.String())
	}

	entry, subsessions := ctxRig.rig.subsessionsOf(parentBlockParentSession)
	if len(subsessions) != 1 {
		t.Fatalf("父会话名下应始终只有 1 条摘要（进度不许建行、不许加计数），实际 %d 条 count=%d：%+v",
			len(subsessions), entry.SubsessionCount, subsessions)
	}
	summary := subsessions[0]
	// `UpdatedAt` 是 `*time.Time`（nil = 键不落）：日志分两种说法，别把"没上报"
	// 打印成一个具体时刻，也别在 nil 上调用 Format 直接炸。
	updatedAtText := "(未上报)"
	if summary.UpdatedAt != nil {
		updatedAtText = summary.UpdatedAt.Format(time.RFC3339Nano)
	}
	t.Logf("判据 2 摘要原文：session=%s sub=%s state=%q seq=%d count=%d updated_at=%s",
		parentBlockParentSession, summary.SubID, summary.State, summary.Seq,
		entry.SubsessionCount, updatedAtText)
	if summary.Seq != 4 || summary.State != contracthub.SubsessionStateDone {
		t.Fatalf("父会话摘要没跟上最新一帧：seq=%d state=%q want seq=4 state=done",
			summary.Seq, summary.State)
	}
	if entry.SubsessionCount != 1 {
		t.Fatalf("进度改动了子进程计数（count=%d want 1）：进度不参与计数", entry.SubsessionCount)
	}

	// —— 幂等：同一 (sub_id, seq) 重投 = 没改投影 ——
	var duplicate subsessionProgressReceipt
	if err := ctxRig.child.HostConnection().Call(contracthub.MethodHostSubsessionProgress,
		contracthub.SubsessionProgress{SubID: parentBlockSubID, Seq: 4,
			State: contracthub.SubsessionStateFailed}, &duplicate); err != nil {
		t.Fatalf("重投 seq=4: %v", err)
	}
	t.Logf("判据 2 重投回执：%+v", duplicate)
	if duplicate.Applied || !duplicate.Duplicate {
		t.Fatalf("同一 (sub_id,seq) 重投应 applied=false duplicate=true，实际 %+v"+
			"（applied 那一格就是在说\"投影改没改\"）", duplicate)
	}
	_, again := ctxRig.rig.subsessionsOf(parentBlockParentSession)
	if again[0].State != contracthub.SubsessionStateDone {
		t.Fatalf("重投把摘要改掉了：state=%q want done（幂等命中一个字节都不该写）", again[0].State)
	}

	// —— 归属不是自己：子会话自己那一行没有任何摘要 ——
	if _, childSubs := ctxRig.rig.subsessionsOf(parentBlockChildSession); len(childSubs) != 0 {
		t.Fatalf("进度不该落到子会话自己名下，实际 %+v", childSubs)
	}
}

// TestChildConnectionOwnsItsOwnTurnAndNotTheParents —— 反向自查（判据 3）。
func TestChildConnectionOwnsItsOwnTurnAndNotTheParents(t *testing.T) {
	ctxRig := newParentBlockRig(t)

	// —— 前半：turn.on → 子会话**自己**仍可达（依赖 wi-m2-deliver-self 的放行） ——
	var childResult contracthub.TurnOnResult
	ctxRig.rig.client.ok(contracthub.MethodTurnOn, map[string]any{
		"session_id": parentBlockChildSession, "client_msg_id": "to-child",
		"input": map[string]any{"text": "跑一步"},
	}, &childResult)
	if !childResult.Accepted || childResult.TurnID == "" {
		t.Fatalf("turn.on → 子会话的回执不对：%+v", childResult)
	}
	delivered := ctxRig.childTurn.waitTurn(t, "turn.on → 子会话")
	if delivered.SessionID != parentBlockChildSession || delivered.TurnID != childResult.TurnID {
		t.Fatalf("子宿主收到的回合标识不对：%+v（回执 turn_id=%s）", delivered, childResult.TurnID)
	}
	t.Logf("判据 3 实测：turn.on → %s 回执 %+v；子宿主收到 host.deliver turn_id=%s input=%q",
		parentBlockChildSession, childResult, delivered.TurnID, delivered.Input)
	if got := ctxRig.parentTurn.count(); got != 0 {
		t.Fatalf("父宿主收到了发给**子会话**的回合（%d 条）：连接路由串了", got)
	}

	// —— 后半：turn.on → 父会话只到父宿主，带 parent 块的子连接一口都不吃 ——
	var parentResult contracthub.TurnOnResult
	ctxRig.rig.client.ok(contracthub.MethodTurnOn, map[string]any{
		"session_id": parentBlockParentSession, "client_msg_id": "to-parent",
		"input": map[string]any{"text": "父自己的回合"},
	}, &parentResult)
	parentDelivered := ctxRig.parentTurn.waitTurn(t, "turn.on → 父会话")
	if parentDelivered.SessionID != parentBlockParentSession || parentDelivered.TurnID != parentResult.TurnID {
		t.Fatalf("父宿主收到的回合标识不对：%+v（回执 turn_id=%s）", parentDelivered, parentResult.TurnID)
	}
	// 若子连接被当成"父会话的主宿主"（本件带上 parent 块之后的风险），这一轮就会落到子宿主上；
	// 它没有，所以给一小段时间让"万一"发生：发生就是冒充，直接判失败。
	select {
	case extra := <-ctxRig.childTurn.arrived:
		t.Fatalf("带 parent 块的子连接吃到了父会话的回合 %+v：子连接冒充了父会话的主宿主", extra)
	case <-time.After(300 * time.Millisecond):
	}
	if got := ctxRig.childTurn.count(); got != 1 {
		t.Fatalf("子宿主一共收到 %d 条回合，应只有投给它自己的那 1 条", got)
	}
	t.Logf("判据 3 实测：turn.on → %s 回执 %+v；父宿主收到 turn_id=%s，子宿主只收到自己那 1 条（%d）",
		parentBlockParentSession, parentResult, parentDelivered.TurnID, ctxRig.childTurn.count())
}

// TestProgressWithoutParentBlockIsDropped —— 对照（证明修法是**承重**的，不是装饰）。
//
// 同一台板子、同一条管道、只差"register 带不带 parent 块"：不带的时候回执就是
// `applied=false duplicate=false`（hub 把这条连接当独立父会话，在"本会话名下"找不到
// 摘要，被丢弃的正是子进程真的跑完的那些工具步）。这条用例钉的是**洞的形状**，不是
// 对 hub 的期望：哪天 hub 改成接受无归属的 progress，它会失败并提醒重审归属口径。
func TestProgressWithoutParentBlockIsDropped(t *testing.T) {
	rig := newIdentityRig(t)
	const (
		parentID = "s-parent-block-control"
		childID  = "impl-wi-m2-parent-block-control"
	)
	rig.createSession(parentID)
	rig.createSession(childID)
	// 父宿主照旧（它只是那条摘要的落点）。
	parentTurn := newRecordingTurnRunner()
	_, _ = startParentBlockHost(t, rig, parentID, parentTurn, nil)
	// 子进程**不带** parent 块（这就是修之前的形状）。
	childTurn := newRecordingTurnRunner()
	child, childLog := startParentBlockHost(t, rig, childID, childTurn, nil)

	frame := contracthub.SubsessionProgress{
		SubID: childID, Seq: 1, State: contracthub.SubsessionStateRunning, Step: "read_file",
	}
	var receipt subsessionProgressReceipt
	if err := child.HostConnection().Call(contracthub.MethodHostSubsessionProgress, frame, &receipt); err != nil {
		t.Fatalf("host.subsession.progress（不带 parent 块）: %v\n%s", err, childLog.String())
	}
	t.Logf("对照实测：不带 parent 块时 seq=1 的回执 %+v", receipt)
	if receipt.Applied || receipt.Duplicate {
		t.Fatalf("不带 parent 块本应 applied=false duplicate=false（洞的形状），实际 %+v", receipt)
	}
	if _, subs := rig.subsessionsOf(parentID); len(subs) != 0 {
		t.Fatalf("不带 parent 块时父会话名下不该有摘要，实际 %+v", subs)
	}
	if _, own := rig.subsessionsOf(childID); len(own) != 0 {
		t.Fatalf("不带 parent 块时子会话自己名下更不该有摘要，实际 %+v", own)
	}
}

// TestSubsessionIdentityMappingIsContractShaped 把"身份从哪来"这一格单独钉住：
// 四格取自本进程自己的 argv/spec，形状就是契约里那一个类型，且不合法时**不报**。
func TestSubsessionIdentityMappingIsContractShaped(t *testing.T) {
	// 顶层会话没有父：nil（凭空造一个 parent 只会污染归属链）。
	topLevel := NewBareSessiondApp(SessiondOptions{
		Role: SessiondRoleSession, Kind: SessiondKindSubagent, SessionID: "s-top",
	})
	if identity := topLevel.SubsessionIdentity(); identity != nil {
		t.Fatalf("顶层会话不该有 parent 块，实际 %+v", identity)
	}

	// 子进程：四格逐格来自 SessiondOptions（= argv 的 --session-id / --parent-upid / --role-name / --kind）。
	parentUPID := contracthub.UPID{
		SessionID: "s-top", Epoch: 3, PID: 4242, StartedAt: time.Now().UTC(),
	}.Normalize()
	child := NewBareSessiondApp(SessiondOptions{
		Role: SessiondRoleSubsession, Kind: SessiondKindTeammate, SessionID: "impl-1",
		RoleName: "impl", ParentUPID: parentUPID.Key(), ErrOut: &syncBuffer{},
	})
	identity := child.SubsessionIdentity()
	if identity == nil {
		t.Fatalf("子进程必须带 parent 块（sub_id=%q parent_upid=%q 都在）", "impl-1", parentUPID.Key())
	}
	// 形状就是契约类型本身：与父宿主 `host.subsession.spawned` 的 `sub` 段同一份
	// （`contracthub.SubsessionIdentity`），这里不需要任何"转换"。
	want := contracthub.SubsessionIdentity{
		SubID: "impl-1", Role: "impl", Kind: contracthub.SubsessionKindTeammate,
		ParentUPID: parentUPID.Key(),
	}
	if *identity != want {
		t.Fatalf("身份四格不对：\n got %+v\nwant %+v", *identity, want)
	}
	if err := identity.Validate(); err != nil {
		t.Fatalf("本进程拼出来的 parent 块过不了契约校验（hub 会拒掉整条 register）：%v", err)
	}

	// parent_upid 不是 `UPID.Key()` 形态 → **不报**（hub 会 BAD_FRAME 拒掉整条 register，
	// 那是"起不来"），但要留一行日志。
	brokenLog := &syncBuffer{}
	broken := NewBareSessiondApp(SessiondOptions{
		Role: SessiondRoleSubsession, Kind: SessiondKindSubagent, SessionID: "impl-2",
		ParentUPID: "upid-parent", ErrOut: brokenLog,
	})
	if identity := broken.SubsessionIdentity(); identity != nil {
		t.Fatalf("parent_upid 不是 UPID.Key() 形态时不该带 parent 块，实际 %+v", identity)
	}
	if !strings.Contains(brokenLog.String(), "UPID.Key()") {
		t.Fatalf("形状不对时必须留一行可 grep 的日志，实际回显：%q", brokenLog.String())
	}

	// 缺 parent_upid（subsession 不许无父，normalizeSessiond 会先拒）→ 这一格也不报。
	noParent := NewBareSessiondApp(SessiondOptions{
		Role: SessiondRoleSubsession, Kind: SessiondKindSubagent, SessionID: "impl-3",
		ErrOut: &syncBuffer{},
	})
	if identity := noParent.SubsessionIdentity(); identity != nil {
		t.Fatalf("缺 parent_upid 时不该带 parent 块，实际 %+v", identity)
	}
}

// TestTurnOnClientMsgIDsReachTheHostTurnRunner —— WP-1 提交链身份的宿主腿判据：
// 板上幂等收下的 `turn.on` client_msg_id 必须随 `host.deliver` 一路进宿主回合入口
// （TurnRunner 收到的 ctx），同一会话两条**同文**提交 = TurnRunner 层读到两个不同 id；
// 中间任何一环不得丢、也不得由宿主侧重造。
func TestTurnOnClientMsgIDsReachTheHostTurnRunner(t *testing.T) {
	ctxRig := newParentBlockRig(t)

	acceptTurnOn := func(msgID string) contracthub.TurnOnResult {
		var result contracthub.TurnOnResult
		ctxRig.rig.client.ok(contracthub.MethodTurnOn, map[string]any{
			"session_id":    parentBlockParentSession,
			"client_msg_id": msgID,
			"input":         map[string]any{"text": "一模一样的两句话"},
		}, &result)
		return result
	}

	// 第一条：正常受理。
	first := acceptTurnOn("wp1-submit-a")
	if !first.Accepted || first.TurnID == "" {
		t.Fatalf("第一条 turn.on 没被受理：%+v", first)
	}
	gotFirst := ctxRig.parentTurn.waitTurn(t, "第一条 turn.on → host.deliver")
	if gotFirst.TurnID != first.TurnID || gotFirst.Input != "一模一样的两句话" {
		t.Fatalf("第一条送达读数 = %+v，回执 %+v", gotFirst, first)
	}

	// 第二条（同文）：宿主收尾前 deliver 会撞 busy（受理≠运行），重试交付见 deliverSecondTurn。
	gotSecond, secondMsgID := deliverSecondTurn(t, ctxRig)

	// 判据本体：TurnRunner 层拿到的 id 与线上 client_msg_id 逐字相同、两条不同。
	wantIDs := []string{"wp1-submit-a", secondMsgID}
	for index, got := range []recordedTurn{gotFirst, gotSecond} {
		want := wantIDs[index]
		if len(got.ClientMsgIDs) != 1 || got.ClientMsgIDs[0] != want {
			t.Fatalf("第 %d 条宿主回合收到的提交身份 = %+v，want [%q]（宿主腿丢了/改写了 id）",
				index+1, got.ClientMsgIDs, want)
		}
	}
	if first.TurnID == gotSecond.TurnID {
		t.Fatalf("两条提交是同一个 turn_id（=%s）：板侧幂等把第二封当重放烧了", first.TurnID)
	}
}

// deliverSecondTurn 送出同文的第二条提交（全新 client_msg_id）并等它到达 TurnRunner。
//
// 为什么是"重试 + 每个 id 只用一次"：D16 的受理≠运行——宿主上一轮收尾前 deliver 写到
// 了忙着的宿主，会被 `beginTurn` 显式拒掉（busy notice），而板侧幂等表已经把这次受理
// （连同这个 id）记档了。宿主真正空闲的那次投递才会被 TurnRunner 记下：所以每次重试
// 都带新 id，轮询直到 arrived 上出现新读数（上限 5 秒）。
func deliverSecondTurn(t *testing.T, ctxRig *parentBlockRig) (recordedTurn, string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for attempt := 1; ; attempt++ {
		msgID := fmt.Sprintf("wp1-submit-b-%d", attempt)
		var result contracthub.TurnOnResult
		ctxRig.rig.client.ok(contracthub.MethodTurnOn, map[string]any{
			"session_id":    parentBlockParentSession,
			"client_msg_id": msgID,
			"input":         map[string]any{"text": "一模一样的两句话"},
		}, &result)
		if !result.Accepted {
			t.Fatalf("同文第二条 turn.on 没被受理（attempt=%d）：%+v", attempt, result)
		}
		select {
		case got := <-ctxRig.parentTurn.arrived:
			return got, msgID
		case <-time.After(300 * time.Millisecond):
			if time.Now().After(deadline) {
				t.Fatalf("5 秒内没等到同文第二条进 TurnRunner（宿主一直没收下投递）")
			}
			// 上一发撞上了收尾中的宿主（受理≠运行）：换新 id 再试。
		}
	}
}
