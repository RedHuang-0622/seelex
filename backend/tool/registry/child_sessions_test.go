package registry

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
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
