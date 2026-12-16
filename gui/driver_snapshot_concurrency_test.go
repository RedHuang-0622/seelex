package gui

// driver_snapshot_concurrency_test.go —— P0-1/P0-3/P1-5 的驱动侧判据。
//
// 三组判据：
//  1. 快照读面不把 DriverView.mu 持在 attach 跨进程 RPC 上（并发 Snapshot /
//     Select / 会话切换期间的响应不得写错会话；书签与 epoch 冲突按最新书签重试）。
//  2. 未物化空草稿的快照不得调用会经 sessiond 唤醒宿主的附加读面
//     （account.list / workspace.read(catalog) 经 hub invokeOwner→Wake）；
//     首条消息提交/换回既有会话后恢复正常读取。
//  3. 附加只读读面并行加载、结果缓存（TTL + 失效）且单读面失败不拖垮整份快照。

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/driver/port"
)

// concurrentAttachReads 是可注入阻塞/按会话回执的 Attach 读面替身。
type concurrentAttachReads struct {
	mu    sync.Mutex
	calls []attachCall
	on    func(ctx context.Context, call attachCall) (port.Attachment, error)
}

func (r *concurrentAttachReads) Snapshot(context.Context, string, int) (port.Snapshot, error) {
	return port.Snapshot{}, errors.New("unexpected session.snapshot (attach should be used)")
}

func (r *concurrentAttachReads) History(_ context.Context, _ string, beforeSeq uint64, _ int) (port.HistoryPage, error) {
	return port.HistoryPage{Window: port.Window{NextBeforeSeq: beforeSeq}}, nil
}

func (r *concurrentAttachReads) Attach(ctx context.Context, sessionID string, afterSourceSeq, knownHostEpoch uint64, _ int, noWake bool) (port.Attachment, error) {
	call := attachCall{sessionID: sessionID, afterSeq: afterSourceSeq, epoch: knownHostEpoch, noWake: noWake}
	r.mu.Lock()
	r.calls = append(r.calls, call)
	on := r.on
	r.mu.Unlock()
	if on != nil {
		return on(ctx, call)
	}
	return sessionAttachment(sessionID, 7, 10, 1, "row"), nil
}

func (r *concurrentAttachReads) recorded() []attachCall {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]attachCall(nil), r.calls...)
}

func sessionAttachment(sessionID string, epoch, watermark, seq uint64, content string) port.Attachment {
	return port.Attachment{
		Snapshot: port.Snapshot{
			SessionID: sessionID,
			Rows: []port.Row{{
				Seq: seq, ID: "m-" + sessionID, Role: "assistant", Content: content,
			}},
			Window: port.Window{Limit: 50, WindowSize: 50},
		},
		HostEpoch: epoch,
		Watermark: watermark,
	}
}

func waitCh(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(3 * time.Second):
		t.Fatalf("等待 %s 超时", what)
	}
}

// TestDriverViewSnapshotReleasesLockDuringAttach 钉住 P0-1 的第一条：Attach 在途时
// DriverView.mu 必须已释放，否则并发的 Select/SessionID/后台书签同步都排队。
func TestDriverViewSnapshotReleasesLockDuringAttach(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	reads := &concurrentAttachReads{on: func(_ context.Context, call attachCall) (port.Attachment, error) {
		once.Do(func() { close(entered) })
		<-release
		return sessionAttachment(call.sessionID, 7, 10, 1, "row"), nil
	}}
	view := &DriverView{reads: reads}
	view.Select("s-a")

	done := make(chan error, 1)
	go func() {
		_, err := view.snapshot(context.Background())
		done <- err
	}()
	waitCh(t, entered, "Attach 进入")

	selected := make(chan struct{})
	go func() {
		view.Select("s-b")
		close(selected)
	}()
	select {
	case <-selected:
	case <-time.After(2 * time.Second):
		close(release)
		<-done
		t.Fatal("Attach RPC 期间 Select 被 v.mu 挡住（锁跨 RPC）")
	}
	close(release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("首次快照失败：%v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("释放 Attach 后快照没有返回")
	}
}

// TestDriverViewConcurrentSnapshotsSemantics 钉住并发 Snapshot：允许单飞共享或
// 独立在途，但不能死锁；结果/书签/epoch/watermark 语义正确。
func TestDriverViewConcurrentSnapshotsSemantics(t *testing.T) {
	entered := make(chan struct{}, 4)
	release := make(chan struct{})
	reads := &concurrentAttachReads{on: func(_ context.Context, call attachCall) (port.Attachment, error) {
		entered <- struct{}{}
		<-release
		return sessionAttachment(call.sessionID, 7, 10, 1, "row"), nil
	}}
	view := &DriverView{reads: reads}
	view.Select("s-a")

	type result struct {
		snapshot protocol.Snapshot
		err      error
	}
	results := make(chan result, 2)
	for i := 0; i < 2; i++ {
		go func() {
			snap, err := view.snapshot(context.Background())
			results <- result{snapshot: snap, err: err}
		}()
	}
	waitCh(t, entered, "首个 Attach 进入")
	time.Sleep(50 * time.Millisecond)
	close(release)
	for i := 0; i < 2; i++ {
		select {
		case got := <-results:
			if got.err != nil {
				t.Fatalf("并发快照失败：%v", got.err)
			}
			if got.snapshot.Session.ID != "s-a" || len(got.snapshot.Conversation) != 1 {
				t.Fatalf("并发快照结果不完整：%+v", got.snapshot)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("并发快照没有返回")
		}
	}
	calls := reads.recorded()
	if len(calls) < 1 || len(calls) > 2 {
		t.Fatalf("并发快照 Attach 次数 = %d，期望 1（合并）或 2（独立在途）：%+v", len(calls), calls)
	}
	view.mu.Lock()
	defer view.mu.Unlock()
	bookmark := view.bookmarks["s-a"]
	if bookmark == nil || bookmark.hostEpoch != 7 || bookmark.watermark != 10 {
		t.Fatalf("并发快照后书签 = %+v，期望 (epoch=7,watermark=10)", bookmark)
	}
	if rows := view.view.Window(); len(rows) != 1 || rows[0].Content != "row" {
		t.Fatalf("并发快照后窗口 = %+v，期望单行 row", rows)
	}
}

// TestDriverViewSnapshotDiscardsStaleResponseAfterSessionSwitch 钉住：Attach 返回
// 期间视图切到 B，A 的回执不得写进 B 的缓存/书签；快照按当前视图会话重试。
func TestDriverViewSnapshotDiscardsStaleResponseAfterSessionSwitch(t *testing.T) {
	enteredA := make(chan struct{})
	releaseA := make(chan struct{})
	var once sync.Once
	reads := &concurrentAttachReads{on: func(_ context.Context, call attachCall) (port.Attachment, error) {
		if call.sessionID == "s-a" {
			once.Do(func() { close(enteredA) })
			<-releaseA
			return sessionAttachment("s-a", 7, 1, 1, "A-side"), nil
		}
		return sessionAttachment(call.sessionID, 7, 1, 1, "B-side"), nil
	}}
	view := &DriverView{reads: reads}
	view.Select("s-a")

	done := make(chan protocol.Snapshot, 1)
	errs := make(chan error, 1)
	go func() {
		snap, err := view.snapshot(context.Background())
		if err != nil {
			errs <- err
			return
		}
		done <- snap
	}()
	waitCh(t, enteredA, "A 的 Attach 进入")
	switched := make(chan struct{})
	go func() {
		view.Select("s-b")
		close(switched)
	}()
	select {
	case <-switched:
	case <-time.After(2 * time.Second):
		close(releaseA)
		t.Fatal("Attach RPC 期间切换会话被 v.mu 挡住")
	}
	close(releaseA)

	select {
	case err := <-errs:
		t.Fatalf("切换到 B 后快照失败：%v", err)
	case snap := <-done:
		if snap.Session.ID != "s-b" {
			t.Fatalf("切换会话后快照仍返回旧会话 %q（把旧响应写给新会话）", snap.Session.ID)
		}
		if len(snap.Conversation) != 1 || snap.Conversation[0].Content != "B-side" {
			t.Fatalf("切换会话后对话内容 = %+v，期望 B-side", snap.Conversation)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("切换会话后快照没有返回")
	}
	view.mu.Lock()
	defer view.mu.Unlock()
	if view.view.SessionID() != "s-b" {
		t.Fatalf("视图会话 = %q，期望 s-b", view.view.SessionID())
	}
	for _, row := range view.view.Window() {
		if strings.Contains(row.Content, "A-side") {
			t.Fatalf("A 的旧响应被写进 B 的窗口：%+v", row)
		}
	}
	if bookmark := view.bookmarks["s-b"]; bookmark == nil || bookmark.hostEpoch != 7 || bookmark.watermark != 1 {
		t.Fatalf("B 的书签 = %+v，期望 (7,1)", bookmark)
	}
}

// TestDriverViewSnapshotRetriesWhenBookmarkMovedDuringAttach 钉住版本冲突：Attach
// 在途时书签被推进（例如另一条同步路径），旧响应不得把书签/窗口倒退；按最新
// 书签重试并把结果写给当前会话。
func TestDriverViewSnapshotRetriesWhenBookmarkMovedDuringAttach(t *testing.T) {
	enteredFirst := make(chan struct{})
	releaseFirst := make(chan struct{})
	var once sync.Once
	reads := &concurrentAttachReads{on: func(_ context.Context, call attachCall) (port.Attachment, error) {
		if call.afterSeq == 5 && call.epoch == 7 {
			once.Do(func() { close(enteredFirst) })
			<-releaseFirst
			return sessionAttachment(call.sessionID, 7, 10, 1, "old"), nil
		}
		return sessionAttachment(call.sessionID, 8, 25, 2, "new"), nil
	}}
	view := &DriverView{reads: reads, bookmarks: map[string]*sessionBookmark{
		"s-a": {hostEpoch: 7, watermark: 5},
	}}
	view.Select("s-a")

	done := make(chan protocol.Snapshot, 1)
	errs := make(chan error, 1)
	go func() {
		snap, err := view.snapshot(context.Background())
		if err != nil {
			errs <- err
			return
		}
		done <- snap
	}()
	waitCh(t, enteredFirst, "首轮 Attach 进入")

	// 模拟另一条同步路径在 RPC 返回前推进书签（宿主换代 + 水位上涨）。
	updated := make(chan struct{})
	go func() {
		view.mu.Lock()
		view.bookmarks["s-a"] = &sessionBookmark{hostEpoch: 8, watermark: 20, lastAttempt: time.Now()}
		view.mu.Unlock()
		close(updated)
	}()
	select {
	case <-updated:
	case <-time.After(2 * time.Second):
		close(releaseFirst)
		<-done
		t.Fatal("Attach RPC 期间无法更新书签（v.mu 仍被快照持有）")
	}
	close(releaseFirst)

	select {
	case err := <-errs:
		t.Fatalf("书签冲突重试后快照失败：%v", err)
	case snap := <-done:
		if len(snap.Conversation) != 1 || snap.Conversation[0].Content != "new" {
			t.Fatalf("书签冲突后快照内容 = %+v，期望按最新书签读到 new", snap.Conversation)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("书签冲突重试后快照没有返回")
	}
	calls := reads.recorded()
	if len(calls) != 2 {
		t.Fatalf("Attach 调用 = %+v，期望 2 次（旧书签一次 + 冲突后按新书签重试一次）", calls)
	}
	if calls[1].afterSeq != 20 || calls[1].epoch != 8 {
		t.Fatalf("重试书签 = (%d,%d)，期望 (20,8)", calls[1].afterSeq, calls[1].epoch)
	}
	view.mu.Lock()
	defer view.mu.Unlock()
	bookmark := view.bookmarks["s-a"]
	if bookmark.hostEpoch != 8 || bookmark.watermark != 25 {
		t.Fatalf("最终书签 = %+v，期望 (8,25)（不得被旧响应倒退到 7,10）", bookmark)
	}
	for _, row := range view.view.Window() {
		if row.Content == "old" {
			t.Fatalf("旧响应被写进窗口：%+v", row)
		}
	}
}

// draftReadActions 同时满足 AccountViewActions 与 WorkspaceReadActions，并统计
// 调用次数（空草稿快照不得触发这两条会唤醒宿主的 RPC）。
type draftReadActions struct {
	p1bActionsFake
	mu             sync.Mutex
	accountCalls   int
	workspaceCalls int
}

func (d *draftReadActions) ListAccountsFor(_ context.Context, sessionID string) ([]protocol.AccountInfo, error) {
	d.mu.Lock()
	d.accountCalls++
	d.accountSession = sessionID
	d.mu.Unlock()
	return []protocol.AccountInfo{{Name: "agent-1"}}, nil
}

func (d *draftReadActions) WorkspaceCatalogFor(_ context.Context, sessionID string) (port.WorkspaceCatalogSnapshot, error) {
	d.mu.Lock()
	d.workspaceCalls++
	d.workspaceSession = sessionID
	d.mu.Unlock()
	return port.WorkspaceCatalogSnapshot{}, nil
}

func (d *draftReadActions) counts() (int, int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.accountCalls, d.workspaceCalls
}

// TestDriverSnapshotSkipsHostRoutedReadsForEmptyDraft 钉住 P0-3：未物化空草稿的
// 快照不得调用**会唤醒宿主**的附加读面（account.list：走 hub invokeOwner→Wake，会
// 拉起空闲 sessiond）；提交首条消息或切到既有会话后恢复读取。
//
// workspace.read(catalog) 是这条纪律的**例外**，而且是故意留的例外：它是板侧持久
// 事实（项目清单 + 会话→工作区绑定表），hub 自己答得出、不触达 Wake（见
// application/hub/server 的 workspaceCatalogSource 与
// TestWorkspaceCatalogReadIsAnsweredByBoardWithoutWaking）。首帧跳过它会让前端整屏
// 会话落进「未关联会话」（QA 首屏现场），所以它每个会话照读一次；下面的期望值里
// workspace 计数恒比 account 多"当前会话那一次"。
func TestDriverSnapshotSkipsHostRoutedReadsForEmptyDraft(t *testing.T) {
	reads := &syncReads{}
	lifecycle := &stubLifecycle{}
	turns := &stubTurns{accepted: true}
	actions := &draftReadActions{}
	deps, view := DriverDependencies(DriverPortSet{
		Catalog:              &stubCatalog{},
		Reads:                reads,
		Lifecycle:            lifecycle,
		Turns:                turns,
		Answers:              &stubAnswers{},
		AccountViewActions:   actions,
		WorkspaceReadActions: actions,
	}, DriverOptions{DriverID: "seelex-gui"})

	snapshot, err := deps.ViewSnapshot.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("首帧快照失败：%v", err)
	}
	if len(lifecycle.created) != 1 || view.SessionID() == "" {
		t.Fatalf("未进入新草稿：created=%d view=%q", len(lifecycle.created), view.SessionID())
	}
	if snapshot.Session.ID == "" {
		t.Fatal("空草稿快照丢了会话身份")
	}
	if accounts, workspaces := actions.counts(); accounts != 0 || workspaces != 1 {
		t.Fatalf("空草稿快照触发了会唤醒宿主的读面：account=%d workspace=%d，期望 0/1（catalog 板侧作答照读，account.list 仍须跳过）", accounts, workspaces)
	}

	// 普通（无工作区绑定）的新草稿仍是 deferred：快照跳过唤醒读面（catalog 照读）。
	if err := deps.Draft.Begin(context.Background()); err != nil {
		t.Fatalf("Begin: %v", err)
	}
	if _, err := deps.ViewSnapshot.Snapshot(context.Background()); err != nil {
		t.Fatalf("第二份普通草稿快照失败：%v", err)
	}
	if accounts, workspaces := actions.counts(); accounts != 0 || workspaces != 2 {
		t.Fatalf("普通空草稿触发了唤醒读面：account=%d workspace=%d，期望 0/2", accounts, workspaces)
	}

	// 显式在工作区新建的草稿要显示项目 chip：必须在首次提交前读取工作区目录。
	wsDraft, ok := deps.Draft.(interface {
		BeginInWorkspace(context.Context, string) error
	})
	if !ok {
		t.Fatal("Draft 端口未实现 BeginInWorkspace")
	}
	if err := wsDraft.BeginInWorkspace(context.Background(), "ws-1"); err != nil {
		t.Fatalf("BeginInWorkspace: %v", err)
	}
	if _, err := deps.ViewSnapshot.Snapshot(context.Background()); err != nil {
		t.Fatalf("工作区草稿快照失败：%v", err)
	}
	if accounts, workspaces := actions.counts(); accounts != 1 || workspaces != 3 {
		t.Fatalf("工作区草稿快照读面调用 = account %d workspace %d，期望 1/3（account 首次提交前必须有项目目录/账户，catalog 每会话一次）", accounts, workspaces)
	}

	// 首条消息提交后草稿已物化：后续快照恢复正常读取（缓存已失效）。
	if err := deps.Submission.Submit(context.Background(), "第一句"); err != nil {
		t.Fatalf("提交首条消息失败：%v", err)
	}
	if _, err := deps.ViewSnapshot.Snapshot(context.Background()); err != nil {
		t.Fatalf("提交后快照失败：%v", err)
	}
	if accounts, workspaces := actions.counts(); accounts != 2 || workspaces != 4 {
		t.Fatalf("提交后快照读面调用 = account %d workspace %d，期望 2/4", accounts, workspaces)
	}

	// 切回既有会话（草稿恢复语义）不受影响，仍正常读取。
	view.Select("s-existing")
	if _, err := deps.ViewSnapshot.Snapshot(context.Background()); err != nil {
		t.Fatalf("切回既有会话快照失败：%v", err)
	}
	if accounts, workspaces := actions.counts(); accounts != 3 || workspaces != 5 {
		t.Fatalf("切回既有会话后读面调用 = account %d workspace %d，期望 3/5（既有会话必须照常读）", accounts, workspaces)
	}
}

// recordingLifecycle 记录创建与淘汰，用来断言旧空草稿宿主被安全回收。
type recordingLifecycle struct {
	mu      sync.Mutex
	created []port.CreateSessionRequest
	evicted []string
}

func (l *recordingLifecycle) CreateSession(_ context.Context, request port.CreateSessionRequest) (port.CreateSessionReceipt, error) {
	l.mu.Lock()
	l.created = append(l.created, request)
	l.mu.Unlock()
	return port.CreateSessionReceipt{Created: true}, nil
}

func (l *recordingLifecycle) ResumeSession(_ context.Context, sessionID string) (port.ResumeSessionReceipt, error) {
	return port.ResumeSessionReceipt{SessionID: sessionID, State: "active"}, nil
}

func (l *recordingLifecycle) EvictSession(_ context.Context, sessionID string) (port.EvictSessionReceipt, error) {
	l.mu.Lock()
	l.evicted = append(l.evicted, sessionID)
	l.mu.Unlock()
	return port.EvictSessionReceipt{Evicted: true, State: "dormant"}, nil
}

func (l *recordingLifecycle) SetSessionPinned(_ context.Context, sessionID string, pinned bool) (port.PinReceipt, error) {
	return port.PinReceipt{Pinned: pinned}, nil
}

func (l *recordingLifecycle) createdSessions() []port.CreateSessionRequest {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]port.CreateSessionRequest(nil), l.created...)
}

func (l *recordingLifecycle) evictedSessions() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.evicted...)
}

// wakingWorkspaceWrites 模拟 split 形态下 workspace.write 经 hub caller 路由到
// 当前会话宿主：任何写请求都会把该会话的 sessiond 唤醒。
type wakingWorkspaceWrites struct {
	mu      sync.Mutex
	woken   map[string]bool
	calls   []string
	created []dto.WorkspaceCreateRequest
}

func (w *wakingWorkspaceWrites) wake(sessionID string) {
	w.mu.Lock()
	if w.woken == nil {
		w.woken = map[string]bool{}
	}
	w.woken[sessionID] = true
	w.calls = append(w.calls, sessionID)
	w.mu.Unlock()
}

func (w *wakingWorkspaceWrites) CreateWorkspaceFor(_ context.Context, sessionID, _, _, _ string) error {
	w.wake(sessionID)
	return nil
}

func (w *wakingWorkspaceWrites) BindWorkspaceFor(_ context.Context, sessionID, _ string) error {
	w.wake(sessionID)
	return nil
}

func (w *wakingWorkspaceWrites) UnbindWorkspaceFor(_ context.Context, sessionID string) error {
	w.wake(sessionID)
	return nil
}

func (w *wakingWorkspaceWrites) WorkspaceTreeFor(context.Context, string, string, int) (dto.TreeListing, error) {
	return dto.TreeListing{}, nil
}

func (w *wakingWorkspaceWrites) WorkspaceFileCountFor(context.Context, string) (dto.TreeCount, error) {
	return dto.TreeCount{}, nil
}

func (w *wakingWorkspaceWrites) WorkspaceFileContentFor(context.Context, string, string, int64) (dto.FileContent, error) {
	return dto.FileContent{}, nil
}

func (w *wakingWorkspaceWrites) WriteWorkspaceFileFor(context.Context, string, string, string) (dto.FileWriteResult, error) {
	return dto.FileWriteResult{}, nil
}

func (w *wakingWorkspaceWrites) CreateWorkspacesFor(_ context.Context, sessionID string, requests []dto.WorkspaceCreateRequest) (dto.WorkspaceCreateBatchResult, error) {
	w.wake(sessionID)
	w.mu.Lock()
	w.created = append(w.created, requests...)
	w.mu.Unlock()
	created := make([]dto.WorkspaceCreateResult, 0, len(requests))
	for _, request := range requests {
		created = append(created, dto.WorkspaceCreateResult{ID: "ws-" + request.Name, Name: request.Name, RootPath: request.RootPath})
	}
	return dto.WorkspaceCreateBatchResult{Workspaces: created}, nil
}

func (w *wakingWorkspaceWrites) activeHosts(evicted []string) []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	dead := make(map[string]bool, len(evicted))
	for _, id := range evicted {
		dead[id] = true
	}
	var active []string
	for id := range w.woken {
		if !dead[id] {
			active = append(active, id)
		}
	}
	return active
}

func onlySessionID(ids []string, want string) bool {
	return len(ids) == 1 && ids[0] == want
}

// TestStartupWorkspaceFlowRetiresInitialDraftAndKeepsOnlyTaskHost 复现启动专项
// 回归：初始草稿登记项目时被唤醒；新建 workspace 会话后旧初始草稿必须被回收，
// 任务会话（含首次提交前）成为唯一存活宿主，且项目 chip/workspace catalog 可见。
func TestStartupWorkspaceFlowRetiresInitialDraftAndKeepsOnlyTaskHost(t *testing.T) {
	ctx := context.Background()
	lifecycle := &recordingLifecycle{}
	writes := &wakingWorkspaceWrites{}
	actions := &scriptedReadActions{}
	workspace := protocol.WorkspaceInfo{ID: "ws-feature", Name: "feature-smoke", RootPath: `C:\ws-feature`}
	catalog := port.WorkspaceCatalogSnapshot{
		Workspaces:        []protocol.WorkspaceInfo{workspace},
		SessionWorkspaces: map[string]string{},
		CurrentWorkspace:  &workspace,
	}
	wakeRead := func(sessionID string) {
		writes.mu.Lock()
		if writes.woken == nil {
			writes.woken = map[string]bool{}
		}
		writes.woken[sessionID] = true
		writes.mu.Unlock()
	}
	actions.onAccounts = func(_ context.Context, sessionID string) ([]protocol.AccountInfo, error) {
		wakeRead(sessionID)
		return []protocol.AccountInfo{{Name: "agent-1"}}, nil
	}
	// 只有**宿主路由**的读面才算唤醒：account.list 走 hub invokeOwner→Wake，而
	// workspace.read(catalog) 由板自己答（板侧持久事实，见
	// application/hub/server 的 workspaceCatalogSource），不碰宿主驻留态——所以它即使
	// 在启动首帧被读（首帧必须有分组依据），也不该在这张"谁被唤醒"的账上记一笔。
	actions.onWorkspace = func(_ context.Context, _ string) (port.WorkspaceCatalogSnapshot, error) {
		return catalog, nil
	}
	deps, view := DriverDependencies(DriverPortSet{
		Catalog:               &stubCatalog{},
		Reads:                 &syncReads{},
		Lifecycle:             lifecycle,
		Turns:                 &stubTurns{accepted: true},
		Answers:               &stubAnswers{},
		AccountViewActions:    actions,
		WorkspaceReadActions:  actions,
		WorkspaceWriteActions: writes,
	}, DriverOptions{DriverID: "seelex-gui"})

	// 启动：进入初始空草稿，不唤醒任何读面/宿主。
	if _, err := deps.ViewSnapshot.Snapshot(ctx); err != nil {
		t.Fatalf("启动快照失败：%v", err)
	}
	initialDraft := view.SessionID()
	if initialDraft == "" {
		t.Fatal("启动没有进入初始草稿")
	}
	if hosts := writes.activeHosts(lifecycle.evictedSessions()); len(hosts) != 0 {
		t.Fatalf("启动阶段不应有宿主：%v", hosts)
	}

	// 项目创建：批量建项目经当前草稿 session_id 走 workspace.write → hub Wake。
	if _, err := deps.WorkspaceCatalog.CreateWorkspaces(ctx, []dto.WorkspaceCreateRequest{{
		Name: "feature-smoke", RootPath: `C:\ws-feature`,
	}}); err != nil {
		t.Fatalf("CreateWorkspaces: %v", err)
	}
	if hosts := writes.activeHosts(lifecycle.evictedSessions()); !onlySessionID(hosts, initialDraft) {
		t.Fatalf("CreateWorkspaces 后应只有被唤醒的初始草稿 host=%v", hosts)
	}
	if _, err := deps.ViewSnapshot.Snapshot(ctx); err != nil {
		t.Fatalf("登记项目后的快照失败：%v", err)
	}
	if accountCalls, workspaceCalls := actions.calls(); accountCalls != 1 || workspaceCalls != 2 {
		t.Fatalf("登记项目后当前草稿应刷新账户/项目目录：account=%d workspace=%d，期望 1/2（catalog 另有启动首帧那一次）", accountCalls, workspaceCalls)
	}

	// 选择工作区新建会话：旧初始草稿必须被回收，任务会话在首次提交前就能读出项目目录。
	wsDraft, ok := deps.Draft.(interface {
		BeginInWorkspace(context.Context, string) error
	})
	if !ok {
		t.Fatal("Draft 端口未实现 BeginInWorkspace")
	}
	if err := wsDraft.BeginInWorkspace(ctx, workspace.ID); err != nil {
		t.Fatalf("BeginInWorkspace: %v", err)
	}
	taskID := view.SessionID()
	if taskID == "" || taskID == initialDraft {
		t.Fatalf("新建 workspace 会话未切换视图：initial=%q task=%q", initialDraft, taskID)
	}
	created := lifecycle.createdSessions()
	if len(created) != 2 || created[1].WorkspaceID != workspace.ID {
		t.Fatalf("新建会话未携带 workspace 绑定：%+v", created)
	}
	if evicted := lifecycle.evictedSessions(); !onlySessionID(evicted, initialDraft) {
		t.Fatalf("新建会话后应回收旧初始草稿：evicted=%v，期望仅 %q", evicted, initialDraft)
	}

	snapshot, err := deps.ViewSnapshot.Snapshot(ctx)
	if err != nil {
		t.Fatalf("任务会话首次提交前快照失败：%v", err)
	}
	if snapshot.Session.ID != taskID {
		t.Fatalf("快照会话 = %q，期望任务会话 %q", snapshot.Session.ID, taskID)
	}
	if snapshot.CurrentWorkspace == nil || snapshot.CurrentWorkspace.Name != "feature-smoke" ||
		len(snapshot.Workspaces) == 0 {
		t.Fatalf("首次提交前项目 chip 缺失：current=%+v workspaces=%+v",
			snapshot.CurrentWorkspace, snapshot.Workspaces)
	}
	if hosts := writes.activeHosts(lifecycle.evictedSessions()); !onlySessionID(hosts, taskID) {
		t.Fatalf("首次提交前应只有任务会话 host：active=%v evicted=%v", hosts, lifecycle.evictedSessions())
	}

	// 首次提交后：任务会话继续存活，旧初始草稿不再出现。
	if err := deps.Submission.Submit(ctx, "hello"); err != nil {
		t.Fatalf("首次提交失败：%v", err)
	}
	if _, err := deps.ViewSnapshot.Snapshot(ctx); err != nil {
		t.Fatalf("提交后快照失败：%v", err)
	}
	if hosts := writes.activeHosts(lifecycle.evictedSessions()); !onlySessionID(hosts, taskID) {
		t.Fatalf("首次提交后仍应只有任务会话 host：active=%v evicted=%v", hosts, lifecycle.evictedSessions())
	}
	if evicted := lifecycle.evictedSessions(); !onlySessionID(evicted, initialDraft) {
		t.Fatalf("提交后旧初始草稿不得复活/重复回收：evicted=%v", evicted)
	}
}

// TestFirstSubmitRetiresTrackedEmptyDrafts 钉住提交路径的收尾兜底：即使某个旧
// 空草稿未被切换路径提前回收，首次提交成功也会把它安全休眠，且不回收当前会话。
func TestFirstSubmitRetiresTrackedEmptyDrafts(t *testing.T) {
	ctx := context.Background()
	lifecycle := &recordingLifecycle{}
	deps, view := DriverDependencies(DriverPortSet{
		Catalog:   &stubCatalog{},
		Reads:     &syncReads{},
		Lifecycle: lifecycle,
		Turns:     &stubTurns{accepted: true},
		Answers:   &stubAnswers{},
	}, DriverOptions{DriverID: "seelex-gui", InitialSessionID: "s-task"})

	view.markEmptyDraft("s-old-empty")
	if err := deps.Submission.Submit(ctx, "hello"); err != nil {
		t.Fatalf("提交失败：%v", err)
	}
	if evicted := lifecycle.evictedSessions(); !onlySessionID(evicted, "s-old-empty") {
		t.Fatalf("首次提交后应收起遗留空草稿：evicted=%v，期望仅 s-old-empty", evicted)
	}
	if view.SessionID() != "s-task" {
		t.Fatalf("提交不应切换当前会话：%q", view.SessionID())
	}
}

// scriptedReadActions 支持按需阻塞/报错的附加读面替身。
type scriptedReadActions struct {
	p1bActionsFake
	mu             sync.Mutex
	accountCalls   int
	workspaceCalls int
	onAccounts     func(ctx context.Context, sessionID string) ([]protocol.AccountInfo, error)
	onWorkspace    func(ctx context.Context, sessionID string) (port.WorkspaceCatalogSnapshot, error)
}

func (s *scriptedReadActions) ListAccountsFor(ctx context.Context, sessionID string) ([]protocol.AccountInfo, error) {
	s.mu.Lock()
	s.accountCalls++
	s.accountSession = sessionID
	handler := s.onAccounts
	s.mu.Unlock()
	if handler != nil {
		return handler(ctx, sessionID)
	}
	return []protocol.AccountInfo{{Name: "agent-1"}}, nil
}

func (s *scriptedReadActions) WorkspaceCatalogFor(ctx context.Context, sessionID string) (port.WorkspaceCatalogSnapshot, error) {
	s.mu.Lock()
	s.workspaceCalls++
	s.workspaceSession = sessionID
	handler := s.onWorkspace
	s.mu.Unlock()
	if handler != nil {
		return handler(ctx, sessionID)
	}
	return port.WorkspaceCatalogSnapshot{}, nil
}

func (s *scriptedReadActions) calls() (int, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.accountCalls, s.workspaceCalls
}

type scriptedCatalog struct {
	mu    sync.Mutex
	calls int
	on    func(ctx context.Context) ([]port.SessionSummary, error)
}

func (s *scriptedCatalog) ListSessions(ctx context.Context) ([]port.SessionSummary, error) {
	s.mu.Lock()
	s.calls++
	handler := s.on
	s.mu.Unlock()
	if handler != nil {
		return handler(ctx)
	}
	return []port.SessionSummary{}, nil
}

func (s *scriptedCatalog) callCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

type scriptedSubagents struct {
	mu    sync.Mutex
	calls []string
	on    func(ctx context.Context, sessionID string) (contracthub.SubagentListResult, error)
}

func (s *scriptedSubagents) SubagentList(ctx context.Context, sessionID string) (contracthub.SubagentListResult, error) {
	s.mu.Lock()
	s.calls = append(s.calls, sessionID)
	handler := s.on
	s.mu.Unlock()
	if handler != nil {
		return handler(ctx, sessionID)
	}
	return contracthub.SubagentListResult{SessionID: sessionID}, nil
}

func (s *scriptedSubagents) callCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.calls)
}

// TestDriverSnapshotLoadsAdditionalReadSurfacesInParallel 钉住 P1-5：accounts /
// sessions / workspace / subagents 四个附加读面必须并行读取，而不是逐个等待。
// 每个读面都阻塞在同一个 release 通道上；串行实现只会让第一个进入并等待到超时。
func TestDriverSnapshotLoadsAdditionalReadSurfacesInParallel(t *testing.T) {
	release := make(chan struct{})
	started := make(chan string, 4)
	block := func(name string) {
		started <- name
		<-release
	}
	actions := &scriptedReadActions{
		onAccounts: func(context.Context, string) ([]protocol.AccountInfo, error) {
			block("accounts")
			return []protocol.AccountInfo{{Name: "agent-1"}}, nil
		},
		onWorkspace: func(context.Context, string) (port.WorkspaceCatalogSnapshot, error) {
			block("workspace")
			return port.WorkspaceCatalogSnapshot{}, nil
		},
	}
	catalog := &scriptedCatalog{on: func(context.Context) ([]port.SessionSummary, error) {
		block("sessions")
		return []port.SessionSummary{{SessionID: "s-par", Title: "par"}}, nil
	}}
	subagents := &scriptedSubagents{on: func(_ context.Context, sessionID string) (contracthub.SubagentListResult, error) {
		block("subagents")
		return contracthub.SubagentListResult{SessionID: sessionID}, nil
	}}
	deps, _ := DriverDependencies(DriverPortSet{
		Catalog:              catalog,
		Reads:                &syncReads{},
		Lifecycle:            &stubLifecycle{},
		Turns:                &stubTurns{},
		Answers:              &stubAnswers{},
		AccountViewActions:   actions,
		WorkspaceReadActions: actions,
		Subagents:            subagents,
	}, DriverOptions{DriverID: "seelex-gui", InitialSessionID: "s-par"})

	done := make(chan error, 1)
	go func() {
		_, err := deps.ViewSnapshot.Snapshot(context.Background())
		done <- err
	}()
	seen := map[string]bool{}
	timeout := time.After(2 * time.Second)
	for len(seen) < 4 {
		select {
		case name := <-started:
			seen[name] = true
		case <-timeout:
			close(release)
			<-done
			t.Fatalf("附加读面没有并行启动：已进入 %v，期望 accounts/sessions/workspace/subagents 同时进入", seen)
		}
	}
	close(release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("并行快照失败：%v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("并行快照没有返回")
	}
}

// TestDriverSnapshotAdditionalReadFailureKeepsSnapshot 钉住失败语义：某个附加
// 读面失败只经 report 发声、不拖垮整份快照，其余字段照常带出。
func TestDriverSnapshotAdditionalReadFailureKeepsSnapshot(t *testing.T) {
	accounts := &scriptedReadActions{
		onWorkspace: func(context.Context, string) (port.WorkspaceCatalogSnapshot, error) {
			return port.WorkspaceCatalogSnapshot{}, errors.New("workspace backend down")
		},
	}
	reports := &reportRecorder{}
	deps, _ := DriverDependencies(DriverPortSet{
		Catalog:              &scriptedCatalog{},
		Reads:                &syncReads{},
		Lifecycle:            &stubLifecycle{},
		Turns:                &stubTurns{},
		Answers:              &stubAnswers{},
		AccountViewActions:   accounts,
		WorkspaceReadActions: accounts,
	}, DriverOptions{DriverID: "seelex-gui", InitialSessionID: "s-fail", Report: reports.record})

	snapshot, err := deps.ViewSnapshot.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("workspace 读失败不应让整份快照失败：%v", err)
	}
	if len(snapshot.Runtime.Accounts) != 1 {
		t.Fatalf("account 读面结果被丢弃：%+v", snapshot.Runtime.Accounts)
	}
	if len(snapshot.Workspaces) != 0 {
		t.Fatalf("workspace 失败却产出了工作区：%+v", snapshot.Workspaces)
	}
	if len(reports.messages) == 0 || !strings.Contains(strings.Join(reports.messages, "\n"), "workspace.read(catalog)") {
		t.Fatalf("workspace 失败没有经 report 点名：%q", reports.messages)
	}
}

// TestDriverSnapshotCachesAdditionalReadsWithInvalidation 钉住 P1-5 缓存：同一
// 会话快速重复快照复用附加读面结果；会话切换与显式失效后重新读取（不能永久陈旧）。
func TestDriverSnapshotCachesAdditionalReadsWithInvalidation(t *testing.T) {
	actions := &scriptedReadActions{}
	catalog := &scriptedCatalog{}
	subagents := &scriptedSubagents{}
	deps, view := DriverDependencies(DriverPortSet{
		Catalog:              catalog,
		Reads:                &syncReads{},
		Lifecycle:            &stubLifecycle{},
		Turns:                &stubTurns{},
		Answers:              &stubAnswers{},
		AccountViewActions:   actions,
		WorkspaceReadActions: actions,
		Subagents:            subagents,
	}, DriverOptions{DriverID: "seelex-gui", InitialSessionID: "s-one"})

	ctx := context.Background()
	for i := 0; i < 2; i++ {
		if _, err := deps.ViewSnapshot.Snapshot(ctx); err != nil {
			t.Fatalf("第 %d 次快照失败：%v", i+1, err)
		}
	}
	accountCalls, workspaceCalls := actions.calls()
	if accountCalls != 1 || workspaceCalls != 1 || catalog.callCount() != 1 || subagents.callCount() != 1 {
		t.Fatalf("重复快照未命中缓存：account=%d workspace=%d sessions=%d subagents=%d，期望全为 1",
			accountCalls, workspaceCalls, catalog.callCount(), subagents.callCount())
	}

	// 会话切换：旧会话缓存不得复用，所有读面重新读取。
	view.Select("s-two")
	if _, err := deps.ViewSnapshot.Snapshot(ctx); err != nil {
		t.Fatalf("切换会话后快照失败：%v", err)
	}
	accountCalls, workspaceCalls = actions.calls()
	if accountCalls != 2 || workspaceCalls != 2 || catalog.callCount() != 2 || subagents.callCount() != 2 {
		t.Fatalf("切换会话后未刷新：account=%d workspace=%d sessions=%d subagents=%d，期望全为 2",
			accountCalls, workspaceCalls, catalog.callCount(), subagents.callCount())
	}

	// 显式失效（事件失效入口走同一份实现）：下一次快照必须重新读取。
	view.InvalidateReadCaches()
	if _, err := deps.ViewSnapshot.Snapshot(ctx); err != nil {
		t.Fatalf("失效后快照失败：%v", err)
	}
	accountCalls, workspaceCalls = actions.calls()
	if accountCalls != 3 || workspaceCalls != 3 || catalog.callCount() != 3 || subagents.callCount() != 3 {
		t.Fatalf("显式失效后未刷新：account=%d workspace=%d sessions=%d subagents=%d，期望全为 3",
			accountCalls, workspaceCalls, catalog.callCount(), subagents.callCount())
	}
}

// TestBridgeEventInvalidatesDriverReadCaches 钉住 P1-5 的事件失效入口：目录/
// 板级等关键事件作废附加读面缓存，普通流式增量事件不触发无效刷新。
func TestBridgeEventInvalidatesDriverReadCaches(t *testing.T) {
	actions := &scriptedReadActions{}
	catalog := &scriptedCatalog{}
	subagents := &scriptedSubagents{}
	deps, _ := DriverDependencies(DriverPortSet{
		Catalog:              catalog,
		Reads:                &syncReads{},
		Lifecycle:            &stubLifecycle{},
		Turns:                &stubTurns{},
		Answers:              &stubAnswers{},
		AccountViewActions:   actions,
		WorkspaceReadActions: actions,
		Subagents:            subagents,
	}, DriverOptions{DriverID: "seelex-gui", InitialSessionID: "s-ev"})
	bridge := &Bridge{deps: deps}
	ctx := context.Background()

	if _, err := deps.ViewSnapshot.Snapshot(ctx); err != nil {
		t.Fatalf("初始快照失败：%v", err)
	}
	bridge.invalidateReadCachesForEvent(protocol.Event{Kind: protocol.EventSessionsChanged})
	if _, err := deps.ViewSnapshot.Snapshot(ctx); err != nil {
		t.Fatalf("失效后快照失败：%v", err)
	}
	accountCalls, workspaceCalls := actions.calls()
	if accountCalls != 2 || workspaceCalls != 2 || catalog.callCount() != 2 || subagents.callCount() != 2 {
		t.Fatalf("关键事件未失效读面缓存：account=%d workspace=%d sessions=%d subagents=%d，期望全为 2",
			accountCalls, workspaceCalls, catalog.callCount(), subagents.callCount())
	}

	bridge.invalidateReadCachesForEvent(protocol.Event{Kind: protocol.EventMessageDelta})
	if _, err := deps.ViewSnapshot.Snapshot(ctx); err != nil {
		t.Fatalf("流式事件后快照失败：%v", err)
	}
	accountCalls, workspaceCalls = actions.calls()
	if accountCalls != 2 || workspaceCalls != 2 || catalog.callCount() != 2 || subagents.callCount() != 2 {
		t.Fatalf("普通流式事件不应作废附加读面缓存：account=%d workspace=%d sessions=%d subagents=%d，期望保持 2",
			accountCalls, workspaceCalls, catalog.callCount(), subagents.callCount())
	}
}
