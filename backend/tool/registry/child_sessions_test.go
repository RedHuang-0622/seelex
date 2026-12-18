package registry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RedHuang-0622/Seele/tools/permission/defaultpolicy"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// fakeChildSessions 是 ChildSessions 端口的测试替身：记录每次调用与透传参数。
type fakeChildSessions struct {
	mu sync.Mutex

	spawnRequests []SpawnRequest
	spawnResult   ChildSession
	spawnErr      error

	sendHandles []string
	sendTexts   []string

	list      []ChildSession
	listErr   error
	listCalls int
	onList    func()

	outputWaits  []time.Duration
	outputResult ChildSessionOutput
	outputErr    error

	stopHandles  []string
	closeHandles []string
}

func (f *fakeChildSessions) Spawn(_ context.Context, req SpawnRequest) (ChildSession, error) {
	f.mu.Lock()
	f.spawnRequests = append(f.spawnRequests, req)
	f.mu.Unlock()
	if f.spawnErr != nil {
		return ChildSession{}, f.spawnErr
	}
	return f.spawnResult, nil
}

func (f *fakeChildSessions) Send(_ context.Context, sessionID, text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sendHandles = append(f.sendHandles, sessionID)
	f.sendTexts = append(f.sendTexts, text)
	return nil
}

func (f *fakeChildSessions) List(context.Context) ([]ChildSession, error) {
	f.mu.Lock()
	f.listCalls++
	list, err, hook := f.list, f.listErr, f.onList
	f.mu.Unlock()
	if hook != nil {
		hook()
	}
	return list, err
}

func (f *fakeChildSessions) Output(_ context.Context, sessionID string, wait time.Duration) (ChildSessionOutput, error) {
	f.mu.Lock()
	f.outputWaits = append(f.outputWaits, wait)
	f.mu.Unlock()
	out := f.outputResult
	if out.SessionID == "" {
		out.SessionID = sessionID
	}
	return out, f.outputErr
}

func (f *fakeChildSessions) Stop(_ context.Context, sessionID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stopHandles = append(f.stopHandles, sessionID)
	return nil
}

func (f *fakeChildSessions) Close(_ context.Context, sessionID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closeHandles = append(f.closeHandles, sessionID)
	return nil
}

func (f *fakeChildSessions) spawnCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.spawnRequests)
}

func (f *fakeChildSessions) lastOutputWait() time.Duration {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.outputWaits) == 0 {
		return -1
	}
	return f.outputWaits[len(f.outputWaits)-1]
}

// fakeMilestones 是 Milestones 窄端口的测试替身。
type fakeMilestones struct {
	mu    sync.Mutex
	calls []string
	ready map[string]Milestone
	no    map[string]Milestone

	upserts      []Milestone
	upsertResult Milestone
	upsertErr    error
}

func (f *fakeMilestones) Upsert(_ context.Context, milestone Milestone) (Milestone, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.upserts = append(f.upserts, milestone)
	if f.upsertErr != nil {
		return Milestone{}, f.upsertErr
	}
	if f.upsertResult.ID == "" && f.upsertResult.Title == "" {
		return milestone, nil
	}
	return f.upsertResult, nil
}

func (f *fakeMilestones) List(context.Context) ([]Milestone, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]Milestone, 0, len(f.ready))
	for _, milestone := range f.ready {
		out = append(out, milestone)
	}
	return out, nil
}

func (f *fakeMilestones) Ready(_ context.Context, idOrTitle string) (Milestone, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, idOrTitle)
	if milestone, ok := f.no[idOrTitle]; ok {
		return milestone, false, nil
	}
	if milestone, ok := f.ready[idOrTitle]; ok {
		return milestone, true, nil
	}
	return Milestone{Title: idOrTitle}, true, nil
}

func (f *fakeMilestones) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

// childTestRouter 装配一个打开作业面、注入假下级端口与会话键的 Router。
func childTestRouter(t *testing.T, children *fakeChildSessions, milestones Milestones) *Router {
	t.Helper()
	router := NewRouter(Deps{
		ToolCallTimeout:           time.Minute,
		DisableDockerAutoStart:    true,
		SessionKey:                asyncSessionFromCtx,
		AsyncExecEnabled:          true,
		RegisterChildSessionTools: true,
		AsyncBatchID:              func(string) string { return "req-test" },
		ChildSessions:             children,
		Milestones:                milestones,
	})
	t.Cleanup(router.CloseAsync)
	return router
}

func childTestContext(t *testing.T) context.Context {
	t.Helper()
	return asyncTestCtx(t.TempDir(), "sess-parent")
}

// 下级会话终态投影只收已到终态的下级（未到终态缺席，幂等账随之清零），并且
// 派发/追问成功会向装配层发活动信号。
func TestChildSessionCompletionRunsSnapshotAndActivity(t *testing.T) {
	children := &fakeChildSessions{list: []ChildSession{
		{SessionID: "s-done", Title: "已完成", Status: "idle", LastTurnState: "completed"},
		{SessionID: "s-failed", Title: "失败", Status: "idle", LastTurnState: "failed"},
		{SessionID: "s-running", Title: "在跑", Status: "running", LastTurnState: "progressing"},
	}}
	router := childTestRouter(t, children, nil)
	ctx := childTestContext(t)

	if err := router.ReconcileChildSessions(ctx); err != nil {
		t.Fatalf("ReconcileChildSessions: %v", err)
	}
	if !router.ChildSessionsActive() {
		t.Fatal("名下有 progressing 下级时 ChildSessionsActive 应为 true")
	}
	runs := router.ChildSessionRunsSnapshot()
	byHandle := map[string]dto.AsyncRunRecord{}
	for _, record := range runs {
		byHandle[record.Handle] = record
		if record.SessionID != "sess-parent" || record.Kind != "child_session" {
			t.Fatalf("下级终态记录归属/类别错误：%+v", record)
		}
	}
	if _, ok := byHandle["s-running"]; ok {
		t.Fatalf("未到终态的下级不该出现在回填投影里：%+v", runs)
	}
	if got := byHandle["s-done"].State; got != dto.AsyncStateDone {
		t.Fatalf("completed 下级的终态 = %q, want done", got)
	}
	if got := byHandle["s-failed"].State; got != dto.AsyncStateFailed {
		t.Fatalf("failed 下级的终态 = %q, want failed", got)
	}

	// 追问成功会发活动信号（装配层的完成观察者据此立刻恢复对账）。
	select {
	case <-router.ChildSessionActivityEvents():
	default:
	}
	if _, err := router.scopedJobSend(ctx, `{"handle":"s-running","text":"继续"}`); err != nil {
		t.Fatalf("job_send: %v", err)
	}
	select {
	case <-router.ChildSessionActivityEvents():
	case <-time.After(time.Second):
		t.Fatal("job_send 成功后没有发出下级会话活动信号")
	}

	children.mu.Lock()
	children.list = []ChildSession{
		{SessionID: "s-done", Title: "已完成", Status: "idle", LastTurnState: "completed"},
	}
	children.mu.Unlock()
	if err := router.ReconcileChildSessions(ctx); err != nil {
		t.Fatalf("ReconcileChildSessions(全终态): %v", err)
	}
	if router.ChildSessionsActive() {
		t.Fatal("名下下级都已终态时 ChildSessionsActive 应为 false")
	}
}

// TestJobListAcceptsChildSessionHandle 覆盖 §4.8 红测 1：job_list 对下级会话句柄
// 不再报错（旧口径是 requireOwnedJobHandles 一律拒绝）。
func TestJobListAcceptsChildSessionHandle(t *testing.T) {
	children := &fakeChildSessions{list: []ChildSession{{
		SessionID: "child-1", Title: "调研模块 A", Status: "running", LastTurnState: "running", MilestoneID: "M1",
	}}}
	router := childTestRouter(t, children, nil)
	ctx := childTestContext(t)

	out, err := router.scopedJobList(ctx, `{"handle":"child-1"}`)
	if err != nil {
		t.Fatalf("job_list 对下级会话句柄必须不再报错: %v", err)
	}
	if !strings.Contains(out, "child-1") || !strings.Contains(out, "调研模块 A") {
		t.Fatalf("job_list 必须列出下级会话行: %q", out)
	}
}

// TestSessionSpawnWithoutMilestoneDispatches 覆盖红测 2 与 7：不带里程碑也能派发，
// 且不会去碰里程碑端口（不产生里程碑）。
func TestSessionSpawnWithoutMilestoneDispatches(t *testing.T) {
	children := &fakeChildSessions{spawnResult: ChildSession{SessionID: "child-42", Title: "调研模块 A"}}
	milestones := &fakeMilestones{}
	router := childTestRouter(t, children, milestones)
	ctx := childTestContext(t)

	out, err := router.scopedSessionSpawn(ctx, `{"title":"调研模块 A","input":"先读 README"}`)
	if err != nil {
		t.Fatalf("不带里程碑必须能派发: %v", err)
	}
	if children.spawnCount() != 1 {
		t.Fatalf("Spawn 调用次数 = %d，want 1", children.spawnCount())
	}
	if milestones.callCount() != 0 {
		t.Fatalf("不带里程碑不得查询里程碑端口，实际调用 %d 次", milestones.callCount())
	}
	if !strings.Contains(out, "child-42") {
		t.Fatalf("派发回执必须返回下级句柄: %q", out)
	}
	req := children.spawnRequests[0]
	if req.Title != "调研模块 A" || req.Input != "先读 README" {
		t.Fatalf("SpawnRequest 透传错误: %+v", req)
	}
}

// TestSessionSpawnRefusesUnreadyMilestoneBeforeSpawn 覆盖红测 3：依赖未完成时在调用
// Spawn 端口之前拒绝。
func TestSessionSpawnRefusesUnreadyMilestoneBeforeSpawn(t *testing.T) {
	children := &fakeChildSessions{}
	milestones := &fakeMilestones{no: map[string]Milestone{
		"M1": {ID: "M1", Title: "接口收敛", DependsOn: []string{"M0"}},
	}}
	router := childTestRouter(t, children, milestones)
	ctx := childTestContext(t)

	_, err := router.scopedSessionSpawn(ctx, `{"title":"调研模块 A","input":"x","milestone":"M1"}`)
	if err == nil {
		t.Fatal("里程碑未就绪时必须拒绝派发")
	}
	if !strings.Contains(err.Error(), "里程碑未就绪") || !strings.Contains(err.Error(), "M0") {
		t.Fatalf("拒绝文案必须说清未就绪与依赖: %v", err)
	}
	if children.spawnCount() != 0 {
		t.Fatalf("里程碑拒绝必须发生在 Spawn 端口之前，实际调用 %d 次", children.spawnCount())
	}
}

// TestJobSendUsesChildSessionPort 覆盖红测 4：job_send 走 ChildSessions.Send，
// 且不接受后台工具作业句柄。
func TestJobSendUsesChildSessionPort(t *testing.T) {
	children := &fakeChildSessions{list: []ChildSession{{SessionID: "child-1", Title: "调研模块 A"}}}
	router := childTestRouter(t, children, nil)
	ctx := childTestContext(t)

	if _, err := router.scopedJobSend(ctx, `{"handle":"child-1","text":"继续"}`); err != nil {
		t.Fatalf("job_send 对下级句柄必须成功: %v", err)
	}
	if len(children.sendHandles) != 1 || children.sendHandles[0] != "child-1" || children.sendTexts[0] != "继续" {
		t.Fatalf("job_send 未按端口透传: handles=%v texts=%v", children.sendHandles, children.sendTexts)
	}

	bt := dispatchForTest(t, router, ctx, "echo bt").Handle
	if _, err := router.scopedJobSend(ctx, `{"handle":"`+bt+`","text":"x"}`); err == nil {
		t.Fatal("job_send 对 bt-* 后台作业句柄必须显式报错")
	}
	if len(children.sendHandles) != 1 {
		t.Fatalf("bt-* 句柄不得落到 Send 端口，实际调用 %d 次", len(children.sendHandles))
	}
}

// TestJobOutputWaitMsPassesThroughAndClamps 覆盖红测 5：wait_ms 透传到
// ChildSessions.Output，上限 30000，0 = 不等待。
func TestJobOutputWaitMsPassesThroughAndClamps(t *testing.T) {
	children := &fakeChildSessions{
		list:         []ChildSession{{SessionID: "child-1", Title: "调研模块 A"}},
		outputResult: ChildSessionOutput{SessionID: "child-1", State: "done", Reply: "结果"},
	}
	router := childTestRouter(t, children, nil)
	ctx := childTestContext(t)

	if _, err := router.scopedJobOutput(ctx, `{"handle":"child-1","wait_ms":45000}`); err != nil {
		t.Fatalf("job_output 等待下级失败: %v", err)
	}
	if got := children.lastOutputWait(); got != 30*time.Second {
		t.Fatalf("wait_ms 上限必须夹取到 30s，实际 %v", got)
	}

	if _, err := router.scopedJobOutput(ctx, `{"handle":"child-1","wait_ms":0}`); err != nil {
		t.Fatalf("job_output 不等待失败: %v", err)
	}
	if got := children.lastOutputWait(); got != 0 {
		t.Fatalf("wait_ms=0 必须不等待，实际 %v", got)
	}

	if _, err := router.scopedJobOutput(ctx, `{"handle":"child-1","wait_ms":-5}`); err != nil {
		t.Fatalf("负 wait_ms 必须按 0 处理: %v", err)
	}
	if got := children.lastOutputWait(); got != 0 {
		t.Fatalf("负 wait_ms 必须夹取到 0，实际 %v", got)
	}
}

// TestChildSessionReconcileDoesNotHoldLock 覆盖红测 6：端口在"回合进行中"回调进
// 作业工具不得死锁——对账期间不持有 Router 的锁。
func TestChildSessionReconcileDoesNotHoldLock(t *testing.T) {
	children := &fakeChildSessions{list: []ChildSession{{SessionID: "child-1", Title: "调研模块 A"}}}
	router := childTestRouter(t, children, nil)
	ctx := childTestContext(t)

	var reentered atomic.Bool
	children.onList = func() {
		if reentered.CompareAndSwap(false, true) {
			if _, err := router.scopedJobList(ctx, `{}`); err != nil {
				t.Errorf("对账回调内 job_list: %v", err)
			}
		}
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		if _, err := router.scopedJobList(ctx, `{}`); err != nil {
			t.Errorf("job_list: %v", err)
		}
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("回合进行中调用作业工具死锁：对账期间不得持有 Router 锁")
	}
}

// TestChildJobOutputMapsStatesAndRunningStatus 覆盖 P0-1（registry 侧）红测：
// TurnStatus / SessionStatus 不得直接喂给 dto.ParseAsyncState 落成 unknown，
// 且未终态时 status 必须为 "running" 而非硬写 "finished"。
func TestChildJobOutputMapsStatesAndRunningStatus(t *testing.T) {
	cases := []struct {
		rawState   string
		wantState  string
		wantStatus string
	}{
		{rawState: "completed", wantState: "done", wantStatus: "finished"},
		{rawState: "interrupted", wantState: "killed", wantStatus: "finished"},
		{rawState: "failed", wantState: "failed", wantStatus: "finished"},
		{rawState: "progressing", wantState: "running", wantStatus: "running"},
		{rawState: "running", wantState: "running", wantStatus: "running"},
		{rawState: "idle", wantState: "done", wantStatus: "finished"},
		{rawState: "queued", wantState: "running", wantStatus: "running"},
		{rawState: "pending", wantState: "running", wantStatus: "running"},
		{rawState: "archived", wantState: "done", wantStatus: "finished"},
		{rawState: "done", wantState: "done", wantStatus: "finished"},
		{rawState: "killed", wantState: "killed", wantStatus: "finished"},
		{rawState: "unknown", wantState: "unknown", wantStatus: "finished"},
	}
	for _, tc := range cases {
		t.Run(tc.rawState, func(t *testing.T) {
			children := &fakeChildSessions{
				list:         []ChildSession{{SessionID: "child-1", Title: "调研模块 A"}},
				outputResult: ChildSessionOutput{SessionID: "child-1", Title: "调研模块 A", State: tc.rawState, Reply: "正文"},
			}
			router := childTestRouter(t, children, nil)
			ctx := childTestContext(t)

			raw, err := router.scopedJobOutput(ctx, `{"handle":"child-1","wait_ms":0}`)
			if err != nil {
				t.Fatalf("scopedJobOutput(%q): %v", tc.rawState, err)
			}
			var payload struct {
				Status string `json:"status"`
				State  string `json:"state"`
				Output string `json:"output"`
			}
			if err := json.Unmarshal([]byte(raw), &payload); err != nil {
				t.Fatalf("unmarshal payload %q: %v", raw, err)
			}
			if payload.State != tc.wantState || payload.Status != tc.wantStatus {
				t.Fatalf("rawState=%q -> got status=%q state=%q, want status=%q state=%q",
					tc.rawState, payload.Status, payload.State, tc.wantStatus, tc.wantState)
			}
		})
	}
}

type fakeReconcilingChildSessions struct {
	*fakeChildSessions
	reconciled [][]ChildSession
}

func (f *fakeReconcilingChildSessions) Reconcile(_ context.Context, discovered []ChildSession) error {
	f.reconciled = append(f.reconciled, append([]ChildSession(nil), discovered...))
	return nil
}

// TestReconcileChildSessionsInvokesTopologyBackfill 覆盖 P1-5（registry 侧）红测：
// ReconcileChildSessions 在向 hub 发现下级后，若端口支持回写，必须触发对账回写。
// spawnWithRoleResolver 装配一个带角色校验端口的 Router：backend-coding 存在，
// 其余角色一律报"找不到"（与 Agent Profile 目录的 ErrProfileNotFound 同形）。
func spawnWithRoleResolver(t *testing.T, children *fakeChildSessions) *Router {
	t.Helper()
	router := NewRouter(Deps{
		ToolCallTimeout:           time.Minute,
		DisableDockerAutoStart:    true,
		SessionKey:                asyncSessionFromCtx,
		AsyncExecEnabled:          true,
		RegisterChildSessionTools: true,
		AsyncBatchID:              func(string) string { return "req-test" },
		ChildSessions:             children,
		ResolveSubagentProfile: func(profileID string) error {
			if profileID == "backend-coding" {
				return nil
			}
			return fmt.Errorf("agentprofile: profile not found: %q", profileID)
		},
	})
	t.Cleanup(router.CloseAsync)
	return router
}

// TestSessionSpawnCarriesParentCap 是父子封顶在**派发面**的验收：父会话的档在派发
// 那一刻取（父档只有派发方拿得到），随 SpawnRequest.ParentCap 搬给实现；本包不解读
// 它，只在判定面（knobsFor）应用。
//
// 两支必须分得开（用户裁决：父是 dot 就全权受理，父是 worker agent 才封顶）：
//
//	父不是被委派面（主会话 / Dot master，root 主体）→ 上限取父的权限模式
//	                                      （PermissionGate.modeFor 那一份），
//	                                      全权时上限是恒等（常规路径不动）；
//	父是被委派面（worker agent 再派一层）→ 上限取父自己手上那份 mandate，
//	                                      不读模式（worker 没有"模式"）。
//
// 读面未装配 / 模式解析不出来 → 空（不设上限）：没有事实时不猜一个上限。
func TestSessionSpawnCarriesParentCap(t *testing.T) {
	spawnWithParent := func(t *testing.T, children *fakeChildSessions, mode defaultpolicy.Mode, wiring bool) *Router {
		t.Helper()
		deps := Deps{
			ToolCallTimeout:           time.Minute,
			DisableDockerAutoStart:    true,
			SessionKey:                asyncSessionFromCtx,
			AsyncExecEnabled:          true,
			RegisterChildSessionTools: true,
			ChildSessions:             children,
		}
		if wiring {
			deps.ParentPermissionMode = func(context.Context) defaultpolicy.Mode { return mode }
		}
		router := NewRouter(deps)
		t.Cleanup(router.CloseAsync)
		return router
	}

	cases := []struct {
		name string
		mode defaultpolicy.Mode
		// readerOn = 装配了模式读面（Deps.ParentPermissionMode）。
		readerOn bool
		// wantCap 是父会话的权限档（四模式 id）；"" = 不设上限。
		wantCap string
		// workerCtx = 派发方自己是**被委派面**（worker agent 在派下一层）：
		// 上限走继承（父自己收到的那一条档），不读模式读面。
		workerCtx       bool
		workerPolicy    string
		workerParentCap string
	}{
		{
			name: "父是主会话（confirm）→ 上限 = confirm（父档原样搬）",
			mode: defaultpolicy.ModeConfirm, readerOn: true, wantCap: string(defaultpolicy.ModeConfirm),
		},
		{
			name: "父是主会话（full，Dot 按口径全权）→ 上限 = full（恒等）",
			mode: defaultpolicy.ModeFull, readerOn: true, wantCap: string(defaultpolicy.ModeFull),
		},
		{
			name: "父是主会话（plan）→ 上限 = plan",
			mode: defaultpolicy.ModePlan, readerOn: true, wantCap: string(defaultpolicy.ModePlan),
		},
		{
			name: "模式读面未装配 → 不设上限（不猜）",
			mode: "", readerOn: false, wantCap: "",
		},
		{
			name: "模式解析不出来（!Valid）→ 不设上限",
			mode: "", readerOn: true, wantCap: "",
		},
		{
			// worker agent 在派下一层：被委派面没有独立的权限档，它手上唯一的档事实
			// 就是自己收到的那条上限 → 原样再往下传（"孙 ≤ 子 ≤ 父"靠继承自洽）。
			name: "父是被委派面且带上限（plan）→ 上限继承 plan",
			// 模式读面给的是 full，但这一支**不读**它（worker 没有模式）。
			mode: defaultpolicy.ModeFull, readerOn: true,
			wantCap:   string(defaultpolicy.ModePlan),
			workerCtx: true, workerPolicy: dto.ToolPolicyReadonly,
			workerParentCap: string(defaultpolicy.ModePlan),
		},
		{
			name: "父是被委派面且不设上限 → 继续不设上限",
			mode: defaultpolicy.ModeFull, readerOn: true,
			wantCap:   "",
			workerCtx: true, workerPolicy: dto.ToolPolicyReadonly,
		},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			children := &fakeChildSessions{spawnResult: ChildSession{SessionID: "child-cap", Title: "子代理"}}
			router := spawnWithParent(t, children, tc.mode, tc.readerOn)
			ctx := childTestContext(t)
			if tc.workerCtx {
				ctx = WithDelegatedExecution(ctx, "worker", tc.workerPolicy, tc.workerParentCap)
			}
			if _, err := router.scopedSessionSpawn(ctx, `{"title":"子代理","input":"x"}`); err != nil {
				t.Fatalf("派发失败: %v", err)
			}
			if children.spawnCount() != 1 {
				t.Fatalf("Spawn 调用次数 = %d，want 1", children.spawnCount())
			}
			if got := children.spawnRequests[0].ParentCap; got != tc.wantCap {
				t.Fatalf("SpawnRequest.ParentCap = %q，want %q（父子封顶必须随派发搬到子进程）", got, tc.wantCap)
			}
			// 上限与派工单是两格：父上限不得改写请求的 ToolsPolicy。
			if got := children.spawnRequests[0].ToolsPolicy; got != dto.ToolPolicyInherit {
				t.Fatalf("SpawnRequest.ToolsPolicy = %q，want 未收窄（上限只走 ParentCap，不改写请求档）", got)
			}
		})
	}
}

// TestSessionSpawnUnknownRoleIsRejectedWithoutDispatch 覆盖 2026-12-18 用户裁决：
// 调用方**显式点名**了一个目录里查不到的角色时，正确行为是**当场报错、不派发**
// ——不是"回退到 general-purpose 照常派发、再把错误塞进回执"（那会开出一个调用方
// 没点名的工种，还把错误藏起来）。证据是假端口的 Spawn 调用次数 = 0：没有子代理、
// 没有落一条"失败但仍派发"的记录。
func TestSessionSpawnUnknownRoleIsRejectedWithoutDispatch(t *testing.T) {
	children := &fakeChildSessions{spawnResult: ChildSession{SessionID: "child-77", Title: "调研模块 B"}}
	router := spawnWithRoleResolver(t, children)
	ctx := childTestContext(t)

	_, err := router.scopedSessionSpawn(ctx,
		`{"title":"调研模块 B","input":"先读 README","profile":"no-such-role"}`)
	if err == nil {
		t.Fatal("不存在的角色必须返回异常")
	}
	for _, want := range []string{"no-such-role", "未派发"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("异常必须点名角色并说明未派发（缺 %q）: %v", want, err)
		}
	}
	if children.spawnCount() != 0 {
		t.Fatalf("角色不存在时不得派发子代理，Spawn 调用次数 = %d，want 0", children.spawnCount())
	}
}

// TestSessionSpawnRoleRejectionDoesNotBlockOtherChildren 覆盖"批量派发"的判据：
// 一个子代理的角色不存在**只影响它自己**（这一次直接拒绝、不派发），同批其它有
// 对应角色的子代理照常用请求的角色派发。
func TestSessionSpawnRoleRejectionDoesNotBlockOtherChildren(t *testing.T) {
	children := &fakeChildSessions{spawnResult: ChildSession{SessionID: "child-88", Title: "子代理"}}
	router := spawnWithRoleResolver(t, children)
	ctx := childTestContext(t)

	if _, err := router.scopedSessionSpawn(ctx,
		`{"title":"缺角色子代理","input":"x","profile":"no-such-role"}`); err == nil {
		t.Fatal("不存在的角色必须返回异常")
	}
	if children.spawnCount() != 0 {
		t.Fatalf("角色不存在的子代理不得派发，Spawn 调用次数 = %d，want 0", children.spawnCount())
	}
	if _, err := router.scopedSessionSpawn(ctx,
		`{"title":"后端子代理","input":"y","profile":"backend-coding"}`); err != nil {
		t.Fatalf("有对应角色的子代理必须正常派发: %v", err)
	}
	if children.spawnCount() != 1 {
		t.Fatalf("只有合法角色的子代理被派发，Spawn 调用次数 = %d，want 1", children.spawnCount())
	}
	if got := children.spawnRequests[0].Profile; got != "backend-coding" {
		t.Fatalf("有效角色必须原样透传，实得 %q", got)
	}
}

// TestSessionSpawnMalformedRoleIsRejectedWithoutDispatch：角色名语法检查在目录查询
// 之前就拒掉空白与路径分隔符（这类值进不了 Agent Profile 目录，不该被当成角色名
// 去查目录或者塞给子会话宿主）。**拒绝即不派发**（2026-12-18 用户裁决）：语法非法的
// 角色回退成 general-purpose 只会开出一个调用方没点名的工种。
func TestSessionSpawnMalformedRoleIsRejectedWithoutDispatch(t *testing.T) {
	children := &fakeChildSessions{spawnResult: ChildSession{SessionID: "child-99"}}
	router := spawnWithRoleResolver(t, children)
	ctx := childTestContext(t)

	for _, role := range []string{"../evil", "a b", "角色", ".", "-x"} {
		children.spawnRequests = nil
		_, err := router.scopedSessionSpawn(ctx,
			fmt.Sprintf(`{"title":"坏角色子代理","input":"x","profile":%q}`, role))
		if err == nil {
			t.Fatalf("语法非法的角色 %q 必须返回异常", role)
		}
		if !strings.Contains(err.Error(), "语法非法") {
			t.Fatalf("角色 %q 的异常必须是语法检查拒绝: %v", role, err)
		}
		if !strings.Contains(err.Error(), role) {
			t.Fatalf("角色 %q 的异常必须点名该角色: %v", role, err)
		}
		if children.spawnCount() != 0 {
			t.Fatalf("语法非法的角色 %q 不得派发子代理，Spawn 调用次数 = %d，want 0", role, children.spawnCount())
		}
	}
}

// TestSessionSpawnWithoutProfileFallsBackToGeneralPurpose：没给 profile = 不指定角色，
// 回退到通用子代理 general-purpose（"空 = 不做任何装配"这条裸跑路径已被删除：空装配的
// 子会话没有 system prompt、没有 plugins，而调用方看到的却是"派发成功"）。省略 profile
// 是合法用法，所以回执**不带** fault（不返回异常）。
func TestSessionSpawnWithoutProfileFallsBackToGeneralPurpose(t *testing.T) {
	children := &fakeChildSessions{spawnResult: ChildSession{SessionID: "child-100"}}
	router := spawnWithRoleResolver(t, children)
	ctx := childTestContext(t)

	payload, err := router.scopedSessionSpawn(ctx, `{"title":"无角色子代理","input":"x"}`)
	if err != nil {
		t.Fatalf("不指定角色必须能正常派发（不该报错）: %v", err)
	}
	if got := children.spawnRequests[0].Profile; got != DefaultSubagentProfileID {
		t.Fatalf("未指定角色时必须回退到 %q，实得 %q", DefaultSubagentProfileID, got)
	}
	if !strings.Contains(payload, `"status":"accepted"`) || !strings.Contains(payload, "child-100") {
		t.Fatalf("省略 profile 的回执应是正常受理回执（无异常），实得 %s", payload)
	}
	// 显式空串与省略必须同判（同一格的两个写法不能给出两种装配）。
	children.spawnRequests = nil
	if _, err := router.scopedSessionSpawn(ctx,
		`{"title":"空串角色子代理","input":"x","profile":""}`); err != nil {
		t.Fatalf("profile 为空串也必须能正常派发: %v", err)
	}
	if got := children.spawnRequests[0].Profile; got != DefaultSubagentProfileID {
		t.Fatalf("空串 profile 必须回退到 %q，实得 %q", DefaultSubagentProfileID, got)
	}
}

// TestSessionSpawnWithoutProfileDirectoryKeepsValidRole：没有角色目录端口（Dot 纯
// 管家不装配 Agent Profile）时，语法合法的角色原样透传、不判存在性；语法非法仍被拒
// 绝，且**不派发**（2026-12-18 用户裁决：显式点名了不成立的角色就不该开出子代理）。
func TestSessionSpawnWithoutProfileDirectoryKeepsValidRole(t *testing.T) {
	children := &fakeChildSessions{spawnResult: ChildSession{SessionID: "child-101"}}
	router := childTestRouter(t, children, nil)
	ctx := childTestContext(t)

	if _, err := router.scopedSessionSpawn(ctx,
		`{"title":"无目录子代理","input":"x","profile":"backend-coding"}`); err != nil {
		t.Fatalf("没有角色目录时合法角色必须原样透传: %v", err)
	}
	if got := children.spawnRequests[0].Profile; got != "backend-coding" {
		t.Fatalf("角色必须原样透传，实得 %q", got)
	}
	children.spawnRequests = nil
	if _, err := router.scopedSessionSpawn(ctx,
		`{"title":"无目录坏角色子代理","input":"x","profile":"a/b"}`); err == nil {
		t.Fatal("语法非法的角色即使没有目录可查也必须返回异常")
	} else if !strings.Contains(err.Error(), "语法非法") {
		t.Fatalf("异常必须是语法检查拒绝: %v", err)
	}
	if children.spawnCount() != 0 {
		t.Fatalf("语法非法的角色不得派发子代理，Spawn 调用次数 = %d，want 0", children.spawnCount())
	}
}

// TestSessionSpawnRoleRejectionKeepsDirectoryReason 钉住"理由词表只有一份"：
// "不存在 / 不可派发"这两个理由由 Agent Profile 目录端口给出
// （agentprofile.ErrProfileNotFound / ErrProfileNotDispatchable），registry **原样透传**，
// 不自建第二份词表、也不把两种理由抹平成同一句。
//
// 为什么不在 registry 里 import agentprofile 分类：backend 内部依赖边是**冻结台账**
// （contract/architecture_test.go 的 backendEdgeBudget），tool 层不得依赖 engine 层，
// 而 contract/** 不在本工作包可改范围——因此"角色是否存在"的判据与它的理由词表都留在
// 目录端口一侧，registry 只做转发。
func TestSessionSpawnRoleRejectionKeepsDirectoryReason(t *testing.T) {
	cases := []struct {
		name   string
		reason string
		want   string
	}{
		{"不存在", `agentprofile: profile not found: "no-such-role"`, "profile not found"},
		{"不可派发", `agentprofile: main profile cannot be dispatched as subagent: "main-agent"`, "cannot be dispatched"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			children := &fakeChildSessions{spawnResult: ChildSession{SessionID: "child-120"}}
			router := NewRouter(Deps{
				ToolCallTimeout:           time.Minute,
				DisableDockerAutoStart:    true,
				SessionKey:                asyncSessionFromCtx,
				AsyncExecEnabled:          true,
				RegisterChildSessionTools: true,
				AsyncBatchID:              func(string) string { return "req-test" },
				ChildSessions:             children,
				ResolveSubagentProfile:    func(string) error { return errors.New(tc.reason) },
			})
			t.Cleanup(router.CloseAsync)
			ctx := childTestContext(t)

			_, err := router.scopedSessionSpawn(ctx,
				`{"title":"坏角色子代理","input":"x","profile":"no-such-role"}`)
			if err == nil {
				t.Fatal("角色不成立必须返回异常")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("目录端口给出的理由必须原样透传（缺 %q）: %v", tc.want, err)
			}
			if children.spawnCount() != 0 {
				t.Fatalf("角色不成立时不得派发，Spawn 调用次数 = %d，want 0", children.spawnCount())
			}
		})
	}
}

// TestSessionSpawnRejectsNonAssignableToolsPolicy 钉住**派发期**工具策略闭集：
// session_spawn 的 tools_policy 只接受三值——readonly / readwrite / 空（= 交给子会话
// 默认）。闭集之外的值（含 full：它是"继承宿主"，不是可分配口径）必须在调 Spawn
// 端口**之前**显式拒绝：先 accepted 派发成功、再到子进程启动期才被拒，留下的是
// "派发成功但起不来"的破状态（假端口 Spawn 计数 = 0 就是"这次没有派发副作用"的证）。
func TestSessionSpawnRejectsNonAssignableToolsPolicy(t *testing.T) {
	children := &fakeChildSessions{spawnResult: ChildSession{SessionID: "child-150"}}
	router := childTestRouter(t, children, nil)
	ctx := childTestContext(t)

	// 闭集之外：full（继承档）、乱写的值、归一后仍不在闭集的脏值。
	for _, rejected := range []string{
		"full", " FULL ", "admin", " Admin ", "read_only", "read-only", "rw", "readwrite full",
	} {
		children.spawnRequests = nil
		_, err := router.scopedSessionSpawn(ctx, fmt.Sprintf(
			`{"title":"坏工具策略子代理","input":"x","tools_policy":%q}`, rejected))
		if err == nil {
			t.Fatalf("工具策略 %q 必须显式报错返回", rejected)
		}
		if !strings.Contains(err.Error(), rejected) {
			t.Fatalf("错误文案必须带上被拒的原值 %q：%v", rejected, err)
		}
		if children.spawnCount() != 0 {
			t.Fatalf("工具策略 %q 的拒绝必须发生在 Spawn 端口之前，实际调用 %d 次", rejected, children.spawnCount())
		}
	}

	// 闭集之内：缺省 / 空串 / readonly / readwrite 照常 accepted，归一后的值原样进
	// SpawnRequest（不被二次改写，也不被换成别的档）。
	cases := []struct {
		name      string
		argsJSON  string
		wantValue string
	}{
		{"缺省不写这一格", `{"title":"缺省策略子代理","input":"x"}`, ""},
		{"空串不指定", `{"title":"空策略子代理","input":"x","tools_policy":""}`, ""},
		{"readonly", `{"title":"只读子代理","input":"x","tools_policy":"readonly"}`, dto.ToolPolicyReadonly},
		{"readwrite", `{"title":"读写子代理","input":"x","tools_policy":"readwrite"}`, dto.ToolPolicyReadWrite},
		{"空白大小写归一", `{"title":"归一子代理","input":"x","tools_policy":"  ReadOnly "}`, dto.ToolPolicyReadonly},
	}
	for _, tc := range cases {
		children.spawnRequests = nil
		if _, err := router.scopedSessionSpawn(ctx, tc.argsJSON); err != nil {
			t.Fatalf("%s：闭集内的工具策略必须能派发：%v", tc.name, err)
		}
		if children.spawnCount() != 1 {
			t.Fatalf("%s：Spawn 调用次数 = %d，want 1", tc.name, children.spawnCount())
		}
		if got := children.spawnRequests[0].ToolsPolicy; got != tc.wantValue {
			t.Fatalf("%s：SpawnRequest.ToolsPolicy = %q，want %q", tc.name, got, tc.wantValue)
		}
	}
}

func TestReconcileChildSessionsInvokesTopologyBackfill(t *testing.T) {
	base := &fakeChildSessions{
		list: []ChildSession{{SessionID: "child-9", Title: "补账子会话", Status: "idle", MilestoneID: "m1"}},
	}
	children := &fakeReconcilingChildSessions{fakeChildSessions: base}
	router := NewRouter(Deps{
		ToolCallTimeout:           time.Minute,
		DisableDockerAutoStart:    true,
		SessionKey:                asyncSessionFromCtx,
		AsyncExecEnabled:          true,
		RegisterChildSessionTools: true,
		AsyncBatchID:              func(string) string { return "req-test" },
		ChildSessions:             children,
	})
	t.Cleanup(router.CloseAsync)

	if err := router.ReconcileChildSessions(childTestContext(t)); err != nil {
		t.Fatalf("ReconcileChildSessions: %v", err)
	}
	if len(children.reconciled) != 1 || len(children.reconciled[0]) != 1 || children.reconciled[0][0].SessionID != "child-9" {
		t.Fatalf("ReconcileChildSessions 必须触发端口回写，实得 %+v", children.reconciled)
	}
}
