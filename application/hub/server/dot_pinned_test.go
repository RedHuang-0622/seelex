package server

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// dot_pinned_test.go —— v26 C-3 的判据（R-D8）：pinned 宿主不被 LRU 驱逐。
//
// 判据打在**线上 host.register 帧**（宿主自我钉住）+ **真实 sweep 执行**上：
// 容量超额时，普通宿主照旧被淘汰，自称 pinned 的宿主必须存活——这扇门兜住的是
// "master 刚注册、还没人来得及补一针 session.pin"的窗口。

func TestHostRegisterPinnedSurvivesCapacitySweep(t *testing.T) {
	clock := newFakeClock(time.Date(2026, 11, 21, 9, 0, 0, 0, time.UTC))
	h := newHarnessWithOptions(t, Options{
		Index:  apphub.NewMemoryIndex(),
		Leases: apphub.NewMemoryLeases(),
		Now:    clock.Now,
		Limits: apphub.LRULimits{MaxLiveHosts: 1},
		// 淘汰执行会走 drain→等→kill 兜底：把兜底预算压到测试可等。
		DrainTimeout: 200 * time.Millisecond,
	})

	// 场景：pinned master（最旧）+ 两个普通宿主。容量判据是
	// `evictable ≤ MaxLiveHosts`（pinned 既不淘汰也不占名额）——所以要两个
	// 普通宿主才会触发驱逐；断言是"最旧的普通宿主被收、pinned master 存活"。
	const pinnedSession = "s-dot-master"
	const oldPlainSession = "s-plain-old"
	const newPlainSession = "s-plain-new"
	for _, id := range []string{pinnedSession, oldPlainSession, newPlainSession} {
		mustPut(t, h.index, contracthub.SessionEntry{SessionID: id, State: contracthub.SessionStateDormant})
	}

	pinnedHost := h.dialAndHello()
	oldPlain := h.dialAndHello()
	newPlain := h.dialAndHello()

	// master 先注册（LastActiveAt 更早 = 淘汰序最前），并自称 pinned。
	pinnedResult := decodeResult[contracthub.HostRegisterResult](t, pinnedHost.mustRequest(
		contracthub.MethodHostRegister, map[string]any{
			"upid":   hostRun(pinnedSession, 0, clock.Now()),
			"pinned": true,
		}))
	if !pinnedResult.Registered {
		t.Fatalf("pinned 宿主注册失败：%+v", pinnedResult)
	}
	clock.Advance(time.Second)
	oldPlainReg := decodeResult[contracthub.HostRegisterResult](t, oldPlain.mustRequest(
		contracthub.MethodHostRegister, map[string]any{
			"upid": hostRun(oldPlainSession, 0, clock.Now()),
		}))
	oldPlainUPID := oldPlainReg.Lease.UPID.Normalize()

	// 模拟真实宿主响应 host.drain：在 newPlain 注册触发 requestSweep 之前就绪，
	// 收到 host.drain 后回执 host.drained → host.deregister → 断开连接，
	// 避免 evictLocked 等满 DrainTimeout + 2s + KillHost + 2s 的兜底超时。
	oldPlainDone := make(chan struct{})
	go func() {
		defer close(oldPlainDone)
		for {
			frame, err := oldPlain.nextBlocking()
			if err != nil {
				return
			}
			if frame.Method == contracthub.MethodHostDrain {
				_ = oldPlain.request(contracthub.MethodHostDrained, contracthub.HostDrainedParams{
					UPID:   oldPlainUPID,
					Reason: "test drain",
				})
				_ = oldPlain.request(contracthub.MethodHostDeregister, map[string]any{
					"upid": oldPlainUPID,
				})
				oldPlain.close()
				return
			}
		}
	}()
	t.Cleanup(func() {
		oldPlain.close()
		<-oldPlainDone
	})

	clock.Advance(time.Second)
	decodeResult[contracthub.HostRegisterResult](t, newPlain.mustRequest(
		contracthub.MethodHostRegister, map[string]any{
			"upid": hostRun(newPlainSession, 0, clock.Now()),
		}))

	// 容量 1、可淘汰宿主 2 → sweep 必然收最旧的普通宿主。
	// 若 pinned 判据没接线，master 更早、会被收掉（这正是本测试要挡住的事故）。
	h.server.sweep(context.Background())
	<-oldPlainDone

	// 判据打在索引态上（路由表要等连接真正断开才消失，不是淘汰的权威出口）：
	// pinned master 保持 active；最旧的普通宿主被置 dormant 且留下淘汰记录；
	// 最新的普通宿主不受影响。
	stateOf := func(t *testing.T, sessionID string) contracthub.SessionState {
		t.Helper()
		entry, err := h.index.Get(context.Background(), sessionID)
		if err != nil {
			t.Fatalf("读索引失败（%s）：%v", sessionID, err)
		}
		return entry.State
	}
	if state := stateOf(t, pinnedSession); state == contracthub.SessionStateDormant {
		t.Fatal("pinned master 被 LRU 驱逐了（C-3 判据未接线）：自称 pinned 的宿主必须存活")
	}
	if state := stateOf(t, newPlainSession); state == contracthub.SessionStateDormant {
		t.Fatal("最新的普通宿主被驱逐了：容量判据应只收最旧的那个")
	}
	if state := stateOf(t, oldPlainSession); state != contracthub.SessionStateDormant {
		t.Fatalf("最旧的普通宿主没有被驱逐（容量判据被破坏，state=%s）：pinned 不豁免别人", state)
	}
	evictions := h.server.Evictions()
	if len(evictions) == 0 {
		t.Fatal("没有淘汰记录：sweep 没有执行任何驱逐")
	}

	// 记账面：索引行必须真的带上 user_pinned（判据来源可见，不是黑盒跳过）。
	entry, err := h.index.Get(context.Background(), pinnedSession)
	if err != nil {
		t.Fatalf("读索引失败：%v", err)
	}
	pinned := false
	for _, reason := range entry.PinReasons {
		if reason == contracthub.PinReasonUserPinned {
			pinned = true
		}
	}
	if !pinned {
		t.Fatalf("host.register(pinned=true) 没有写进索引 PinReasons：%v", entry.PinReasons)
	}
}

// TestSessionPinStillWorksAfterExtract —— 回归护栏：applyUserPinned 提取后，
// 驱动侧 session.pin/unpin 的原语义（不改 LastActiveAt、幂等去重）必须逐字保留。
func TestSessionPinStillWorksAfterExtract(t *testing.T) {
	h := newHarness(t)
	const sessionID = "s-pin-extract"
	mustPut(t, h.index, contracthub.SessionEntry{SessionID: sessionID, State: contracthub.SessionStateDormant})
	driver := h.dialAndHello()

	result := decodeResult[contracthub.SessionPinResult](t, driver.mustRequest(
		contracthub.MethodSessionPin, map[string]any{"session_id": sessionID, "reason": "看板钉住"}))
	if !result.Pinned {
		t.Fatal("session.pin 未生效")
	}
	// 重复 pin：只记一次 user_pinned（幂等去重）。
	_ = decodeResult[contracthub.SessionPinResult](t, driver.mustRequest(
		contracthub.MethodSessionPin, map[string]any{"session_id": sessionID}))
	entry, err := h.index.Get(context.Background(), sessionID)
	if err != nil {
		t.Fatalf("读索引失败：%v", err)
	}
	count := 0
	for _, reason := range entry.PinReasons {
		if reason == contracthub.PinReasonUserPinned {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("重复 pin 记了 %d 次 user_pinned（应去重为 1）", count)
	}
	// unpin：移除 user_pinned，其它来源不动。
	entry.PinReasons = []contracthub.PinReason{contracthub.PinReasonUserPinned, contracthub.PinReasonAwaitingApproval}
	if err := h.index.Put(context.Background(), entry); err != nil {
		t.Fatalf("预置 PinReasons 失败：%v", err)
	}
	_ = decodeResult[contracthub.SessionPinResult](t, driver.mustRequest(
		contracthub.MethodSessionUnpin, map[string]any{"session_id": sessionID}))
	entry, _ = h.index.Get(context.Background(), sessionID)
	if len(entry.PinReasons) != 1 || entry.PinReasons[0] != contracthub.PinReasonAwaitingApproval {
		t.Fatalf("unpin 后 PinReasons = %v（应只剩 awaiting_approval）", entry.PinReasons)
	}
}

type stubBoundDotRegistry struct {
	view dto.DotView
}

func (r *stubBoundDotRegistry) List(context.Context) ([]dto.DotView, error) {
	return []dto.DotView{r.view}, nil
}
func (r *stubBoundDotRegistry) Limit() int { return 0 }
func (r *stubBoundDotRegistry) Create(context.Context, dto.DotSpec, string) (dto.DotView, error) {
	return dto.DotView{}, nil
}
func (r *stubBoundDotRegistry) Update(context.Context, string, dto.DotSpec) (dto.DotView, error) {
	return dto.DotView{}, nil
}
func (r *stubBoundDotRegistry) Delete(context.Context, string) error { return nil }
func (r *stubBoundDotRegistry) BindChannel(context.Context, string, dto.DotChannel) (dto.DotView, error) {
	return dto.DotView{}, nil
}
func (r *stubBoundDotRegistry) UnbindChannel(context.Context, string) (dto.DotView, error) {
	return dto.DotView{}, nil
}
func (r *stubBoundDotRegistry) BindMaster(_ context.Context, _, sessionID string) (dto.DotView, error) {
	r.view.Status = "bound"
	r.view.MasterSessionRef = &dto.ConversationSessionRef{SessionID: sessionID}
	return r.view, nil
}
func (r *stubBoundDotRegistry) UnbindMaster(context.Context, string) (dto.DotView, error) {
	r.view.Status = "unbound"
	r.view.MasterSessionRef = nil
	return r.view, nil
}
func (r *stubBoundDotRegistry) BySession(_ context.Context, sessionID string) (dto.DotView, bool, error) {
	if r.view.MasterSessionRef != nil && r.view.MasterSessionRef.SessionID == sessionID {
		return r.view, true, nil
	}
	return dto.DotView{}, false, nil
}
func (r *stubBoundDotRegistry) ByChannel(context.Context, string, string) (dto.DotView, bool, error) {
	return dto.DotView{}, false, nil
}

// TestDotStartRepairsMissingIndexForAlreadyBoundDot —— 复现线上死锁：
// Dot 已处于 bound（MasterSessionRef 非空），但 Hub SessionIndex 里缺失该会话行
// （master_state.missing=true）。此时调用 dot.edit(start) 不得回 SESSION_BUSY，
// 而应幂等补建索引行并唤醒；补建完成后再次 start 才按唯一性拒绝 SESSION_BUSY。
func TestDotStartRepairsMissingIndexForAlreadyBoundDot(t *testing.T) {
	const dotID = "dot-e0c63ba0b2d1cf22"
	const sessionID = "s-" + dotID
	reg := &stubBoundDotRegistry{
		view: dto.DotView{
			ID:               dotID,
			Name:             "test",
			Status:           "bound",
			MasterSessionRef: &dto.ConversationSessionRef{SessionID: sessionID},
		},
	}
	h := newHarnessWithOptions(t, Options{
		Index:  apphub.NewMemoryIndex(),
		Leases: apphub.NewMemoryLeases(),
		Dots:   reg,
	})
	// 确认前置条件：索引里确实没有 sessionID（模拟 master_state.missing=true）。
	if _, err := h.index.Get(context.Background(), sessionID); err == nil {
		t.Fatal("前置条件错误：索引里不应已有该会话")
	}

	// 启动一个假宿主随时准备承接 Wake：先调 dotStart，观察是否仍返回 SESSION_BUSY。
	// （即使无 launcher 导致 Wake 返回 HOST_UNREACHABLE，也绝不能是 SESSION_BUSY，且索引行必须已补建！）
	c := h.dialAndHello()
	resp := c.request(contracthub.MethodDotEdit, map[string]any{
		"op": contracthub.DotOpStart,
		"id": dotID,
	})
	if resp.Error != nil && resp.Error.Code == contracthub.ErrCodeSessionBusy {
		t.Fatalf("已绑定但索引缺失的 Dot 调 start 被 SESSION_BUSY 死锁：%s", resp.Error.Message)
	}
	if _, err := h.index.Get(context.Background(), sessionID); err != nil {
		t.Fatalf("dot.start 应已补建缺失的索引行 %s，实际 err=%v", sessionID, err)
	}
	// 索引行已存在后，再次调 start 才应维持「同一时刻至多一个活跃 master」返回 SESSION_BUSY。
	expectCode(t, c.request(contracthub.MethodDotEdit, map[string]any{
		"op": contracthub.DotOpStart,
		"id": dotID,
	}), contracthub.ErrCodeSessionBusy)
}

type stubFailingLauncher struct {
	err error
}

func (f stubFailingLauncher) Launch(context.Context, apphub.LaunchRequest) error {
	return f.err
}

// TestWakeLaunchErrorDoesNotReportNoLauncher —— 复现真实误报缺陷：
// 当 HostLauncher 已装配但 Launch 返回业务错误（例如身份包未定义）时，不得包装进
// ErrNoLauncher 对外谎称「未装配宿主启动器（HostLauncher 为空）」。
func TestWakeLaunchErrorDoesNotReportNoLauncher(t *testing.T) {
	const sessionID = "s-dot-broken"
	h := newHarnessWithOptions(t, Options{
		Index:    apphub.NewMemoryIndex(),
		Leases:   apphub.NewMemoryLeases(),
		Launcher: stubFailingLauncher{err: errors.New(`boot: master spec 生成失败: 身份包 "solf_engineering" 未定义`)},
	})
	mustPut(t, h.index, contracthub.SessionEntry{SessionID: sessionID, State: contracthub.SessionStateDormant})
	c := h.dialAndHello()
	resp := c.request(contracthub.MethodSessionResume, map[string]any{"session_id": sessionID})
	if resp.Error == nil {
		t.Fatal("Launch 失败时 session.resume 必须返回错误")
	}
	if strings.Contains(resp.Error.Message, "未装配宿主启动器") || strings.Contains(resp.Error.Message, "HostLauncher 为空") {
		t.Fatalf("Launch 已执行却误报 HostLauncher 为空：%s", resp.Error.Message)
	}
	if !strings.Contains(resp.Error.Message, "solf_engineering") {
		t.Fatalf("错误信息丢失真实原因：%s", resp.Error.Message)
	}
}

type stubCreatePrewarmDotRegistry struct {
	stubBoundDotRegistry
}

func (r *stubCreatePrewarmDotRegistry) Create(_ context.Context, spec dto.DotSpec, projectID string) (dto.DotView, error) {
	id := "dot-created-prewarm"
	r.view = dto.DotView{
		ID:      id,
		Name:    spec.Name,
		Plugin:  spec.Plugin,
		Project: projectID,
		Status:  dto.DotStatusUnbound,
		ConversationRef: &dto.DotConversationRef{
			DotID:     id,
			SessionID: dto.DotConversationSessionID(id),
		},
	}
	return r.view, nil
}

// TestDotCreateSeedsDormantDirectSessionWithoutSpawningHost —— 验证 1:1 私聊生命周期拍板：
// 注册 Dot（dot.edit create）的那一刻立即在 Hub 索引预热 s-<dot_id> 的 dormant 行，但绝不拉起
// sessiond 进程；当用户第一次点击进入私聊（session.resume）或冷重启缺行时，才惰性拉起宿主。
func TestDotCreateSeedsDormantDirectSessionWithoutSpawningHost(t *testing.T) {
	reg := &stubCreatePrewarmDotRegistry{}
	launchCalls := 0
	launcher := launchFunc(func(context.Context, apphub.LaunchRequest) error {
		launchCalls++
		return errors.New("test sentinel: host launch attempted")
	})
	h := newHarnessWithOptions(t, Options{
		Index:    apphub.NewMemoryIndex(),
		Leases:   apphub.NewMemoryLeases(),
		Dots:     reg,
		Launcher: launcher,
	})
	c := h.dialAndHello()
	created := decodeResult[contracthub.DotEditResult](t, c.mustRequest(contracthub.MethodDotEdit, map[string]any{
		"op":   contracthub.DotOpCreate,
		"spec": map[string]any{"name": "hermes"},
	}))
	directID := dto.DotConversationSessionID(created.Dot.ID)
	if launchCalls != 0 {
		t.Fatalf("dot.create 只应预热元数据，不得提前拉起 sessiond 进程（launchCalls=%d）", launchCalls)
	}
	entry, err := h.index.Get(context.Background(), directID)
	if err != nil {
		t.Fatalf("dot.create 后索引应已预热 1:1 私聊 %s，实际 err=%v", directID, err)
	}
	if entry.State != contracthub.SessionStateDormant {
		t.Fatalf("预热私聊初始态应为 dormant，实得 %s", entry.State)
	}

	// 模拟冷重启后索引缺行（尚未产生聊天记录），第一次点击恢复（session.resume）应补行并惰性拉起宿主。
	coldHarness := newHarnessWithOptions(t, Options{
		Index:    apphub.NewMemoryIndex(),
		Leases:   apphub.NewMemoryLeases(),
		Dots:     reg,
		Launcher: launcher,
	})
	coldClient := coldHarness.dialAndHello()
	resp := coldClient.request(contracthub.MethodSessionResume, map[string]any{"session_id": directID})
	if resp.Error != nil && resp.Error.Code == contracthub.ErrCodeSessionNotFound {
		t.Fatalf("首次点击未绑 master 的 Dot 1:1 私聊 %s 不应报 SESSION_NOT_FOUND：%s", directID, resp.Error.Message)
	}
	if launchCalls != 1 {
		t.Fatalf("首次点击私聊时才应惰性拉起 sessiond 进程（want 1, got %d）", launchCalls)
	}
}

type launchFunc func(context.Context, apphub.LaunchRequest) error

func (f launchFunc) Launch(ctx context.Context, req apphub.LaunchRequest) error { return f(ctx, req) }
