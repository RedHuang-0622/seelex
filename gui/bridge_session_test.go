package gui

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/RedHuang-0622/seelex/driver/port"
	"sync"
	"testing"

	"github.com/RedHuang-0622/seelex/application"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

// sessionAwareFakeApplication 是带会话级 owner 桩的测试替身。
type sessionAwareFakeApplication struct {
	*fakeApplication
	submitToSessionErr   error
	submittedDocuments   []dto.ComposerDocument
	submittedClientMsgID string
	snapshotOfID         string
	subscribeErr         error
	subscribeMu          sync.Mutex
	subscribeIDs         []string
}

func (fake *sessionAwareFakeApplication) SubmitToSession(_ context.Context, sessionID, text string) error {
	fake.submitted = sessionID + ":" + text
	return fake.submitToSessionErr
}

// SubmitToSessionWithImages 记录随行图片，供"桥面把输入框 ref 解析后交给 owner"
// 这条链的断言用。
func (fake *sessionAwareFakeApplication) SubmitToSessionWithImages(_ context.Context, sessionID, text string, images []dto.ComposerImage) error {
	fake.submitted = sessionID + ":" + text
	fake.submittedImages = images
	return fake.submitToSessionErr
}

// SubmitToSessionWithAttachmentsReceipt 记录随行图片与文档，供"桥面把输入框
// ref 解析后交给 owner"这条链的断言用。
func (fake *sessionAwareFakeApplication) SubmitToSessionWithAttachmentsReceipt(
	_ context.Context, sessionID, text string,
	images []dto.ComposerImage,
	documents []dto.ComposerDocument,
	clientMsgID string,
) (dto.ChatReceipt, error) {
	fake.submitted = sessionID + ":" + text
	fake.submittedImages = images
	fake.submittedDocuments = documents
	fake.submittedClientMsgID = clientMsgID
	if fake.submitToSessionErr != nil {
		return dto.ChatReceipt{}, fake.submitToSessionErr
	}
	return dto.ChatReceipt{
		Accepted: true, SessionID: sessionID, ClientMsgID: clientMsgID,
		State: dto.RecoveryLive,
	}, nil
}

func (fake *sessionAwareFakeApplication) Resume(_ context.Context, sessionID string) error {
	fake.resumedSession = sessionID
	fake.snapshotMu.Lock()
	fake.snapshot.Session = application.SessionState{ID: sessionID}
	fake.snapshotMu.Unlock()
	return nil
}

func (fake *sessionAwareFakeApplication) ForkLatest(_ context.Context, sessionID string) (string, error) {
	fake.forkedSession = sessionID
	child := "child-" + sessionID
	fake.snapshotMu.Lock()
	fake.snapshot.Session = application.SessionState{ID: child}
	fake.snapshotMu.Unlock()
	return child, nil
}

func (fake *sessionAwareFakeApplication) Begin(_ context.Context) error {
	fake.beganNewSession = true
	// G4 先行：草稿从新建即持有早分配的真实 SID。
	fake.snapshotMu.Lock()
	fake.snapshot.Session = application.SessionState{ID: "draft-session", Draft: true}
	fake.snapshotMu.Unlock()
	return nil
}

func (fake *sessionAwareFakeApplication) SnapshotOf(_ context.Context, sessionID string) (application.SessionSnapshot, error) {
	fake.snapshotOfID = sessionID
	return application.SessionSnapshot{
		ProtocolVersion: application.ProtocolVersion,
		Session:         application.SessionState{ID: sessionID},
		Capabilities:    application.Capabilities{SessionResume: true, SessionSnapshot: true},
	}, nil
}

// deps 装配帧通道：注册参数与失败注入都走这条（W2 片 3 删掉了 ViewEvents 端口）。
func (fake *sessionAwareFakeApplication) deps() Dependencies {
	deps := fake.fakeApplication.deps()
	deps.SessionCatalog = fake
	deps.Draft = fake
	deps.Resume = fake
	deps.Fork = fake
	deps.SessionSubmit = fake
	observations := newHubObservations(fake.hub)
	observations.subscribeErr = fake.subscribeErr
	observations.onRegister = func(options port.ObservationOptions) {
		sessionID := ""
		for _, candidate := range options.SessionIDs {
			if candidate != boardStreamID {
				sessionID = candidate
				break
			}
		}
		fake.subscribeMu.Lock()
		fake.subscribeIDs = append(fake.subscribeIDs, sessionID)
		fake.subscribeMu.Unlock()
	}
	deps.Observations = observations
	return deps
}

// subscriptionKeys 返回订阅键的快照：中继 goroutine 会并发追加
// subscribeIDs，测试读取必须走这里（-race 下裸读会报数据竞争）。
func (fake *sessionAwareFakeApplication) subscriptionKeys() []string {
	fake.subscribeMu.Lock()
	defer fake.subscribeMu.Unlock()
	return append([]string(nil), fake.subscribeIDs...)
}

func TestBridgeSessionAwareAPIsRouteToApplication(t *testing.T) {
	app := &sessionAwareFakeApplication{fakeApplication: newFakeApplication()}
	bridge, err := NewBridge(app.deps(), Options{})
	if err != nil {
		t.Fatalf("NewBridge: %v", err)
	}

	if err := bridge.SubmitToSession("s1", "hi", nil); err != nil {
		t.Fatalf("SubmitToSession: %v", err)
	}
	if app.submitted != "s1:hi" {
		t.Fatalf("SubmitToSession routed text = %q, want %q", app.submitted, "s1:hi")
	}
	if err := bridge.ResumeSession("s2"); err != nil {
		t.Fatalf("ResumeSession: %v", err)
	}
	if app.resumedSession != "s2" {
		t.Fatalf("ResumeSession routed id = %q, want s2", app.resumedSession)
	}
	if _, err := bridge.SnapshotOf("s3"); err != nil {
		t.Fatalf("SnapshotOf: %v", err)
	}
	if app.snapshotOfID != "s3" {
		t.Fatalf("SnapshotOf routed id = %q, want s3", app.snapshotOfID)
	}
}

// TestBridgeRelaySubscribesToViewOnce 验证订阅键含显式当前视图 sid（G2）：
// Bridge 只以 Snapshot().Session.ID 订阅一次；会话切换（Resume/Activate/
// Fork/New）成功且视图变化后重建订阅（切换即重订阅）。中继只做透传，
// 投递序号由 Hub 赋值。路由正确性见
// application/assembly/subscribe_session_test.go。
func TestBridgeRelaySubscribesToViewOnce(t *testing.T) {
	app := &sessionAwareFakeApplication{fakeApplication: newFakeApplication()}
	app.snapshotMu.Lock()
	app.snapshot.Session = application.SessionState{ID: "session-b"}
	app.snapshotMu.Unlock()
	bridge, err := NewBridge(app.deps(), Options{})
	if err != nil {
		t.Fatalf("NewBridge: %v", err)
	}
	emitted := make(chan emittedEvent, 16)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() {
		cancel()
		bridge.Stop()
	})
	bridge.Start(ctx, func(_ context.Context, name string, payload any) {
		emitted <- emittedEvent{name: name, payload: payload}
	})

	if ready := waitEmitted(t, emitted); ready.name != "seelex:ready" {
		t.Fatalf("first event = %q, want seelex:ready", ready.name)
	}
	if keys := app.subscriptionKeys(); len(keys) != 1 || keys[0] != "session-b" {
		t.Fatalf("subscription keys = %v, want one explicit session-b subscription", keys)
	}

	// 视图会话之外的事件在投递端就不属于本订阅，因此根本不到达渲染层。
	app.hub.PublishSession(application.EventMessageDelta, 2, "", "session-background", application.MessageDelta{MessageID: "m-bg"})
	// 视图会话自身的 snapshot.changed 可达，且携带订阅内投递序号。
	app.hub.PublishSession(application.EventSnapshotChanged, 3, "", "session-b", nil)
	relayed := waitEmitted(t, emitted)
	if relayed.name != eventName {
		t.Fatalf("relayed event name = %q, want %q", relayed.name, eventName)
	}
	event, ok := relayed.payload.(application.Event)
	if !ok {
		t.Fatalf("relayed payload type = %T, want application.Event", relayed.payload)
	}
	if event.SessionID != "session-b" || event.DeliverySeq == 0 {
		t.Fatalf("relayed event = %+v, want session-b event with hub-assigned delivery seq", event)
	}
	select {
	case extra := <-emitted:
		t.Fatalf("background-session event reached the renderer: %+v", extra)
	default:
	}

	// 切换/新建/分支成功且视图变化时重建订阅（订阅键含 sid）。
	if err := bridge.ResumeSession("session-b"); err != nil {
		t.Fatalf("ResumeSession: %v", err)
	}
	if keys := app.subscriptionKeys(); len(keys) != 1 {
		t.Fatalf("resume to the same view must not rebuild the subscription: keys=%v", keys)
	}
	if err := bridge.ResumeSession("session-c"); err != nil {
		t.Fatalf("ResumeSession: %v", err)
	}
	if keys := app.subscriptionKeys(); len(keys) != 2 || keys[1] != "session-c" {
		t.Fatalf("subscription keys after ResumeSession = %v, want rebuilt for session-c", keys)
	}
	child, err := bridge.ForkSessionLatest("session-c")
	if err != nil {
		t.Fatalf("ForkSessionLatest: %v", err)
	}
	if keys := app.subscriptionKeys(); child != "child-session-c" || len(keys) != 3 || keys[2] != child {
		t.Fatalf("subscription keys after ForkSessionLatest = %v (child=%s), want rebuilt for %s", keys, child, child)
	}
	if err := bridge.BeginNewSession(); err != nil {
		t.Fatalf("BeginNewSession: %v", err)
	}
	if keys := app.subscriptionKeys(); len(keys) != 4 || keys[3] != "draft-session" {
		t.Fatalf("subscription keys after BeginNewSession = %v, want rebuilt for draft-session", keys)
	}
}

// TestBridgeRelaysCompactionProgressToRenderer 钉住 GUI 这一段中继不吞门禁进度。
//
// 压缩进度走会话路由 + revision=0（载荷不进快照，同 team.changed 口径），因此它
// 只可能从这条订阅流到前端；而"界面看不到压缩在走"在浏览器里是排查不出来的——
// 前端只能看到中继给它的东西。这条测试因此卡在架桥上：发布一条起手帧，渲染层必须
// 收到同一条（含 phase/gate/index 事实，不能被压成空载荷）。
func TestBridgeRelaysCompactionProgressToRenderer(t *testing.T) {
	app := &sessionAwareFakeApplication{fakeApplication: newFakeApplication()}
	app.snapshotMu.Lock()
	app.snapshot.Session = application.SessionState{ID: "session-progress"}
	app.snapshotMu.Unlock()
	bridge, err := NewBridge(app.deps(), Options{})
	if err != nil {
		t.Fatalf("NewBridge: %v", err)
	}
	emitted := make(chan emittedEvent, 16)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() {
		cancel()
		bridge.Stop()
	})
	bridge.Start(ctx, func(_ context.Context, name string, payload any) {
		emitted <- emittedEvent{name: name, payload: payload}
	})
	if ready := waitEmitted(t, emitted); ready.name != "seelex:ready" {
		t.Fatalf("first event = %q, want seelex:ready", ready.name)
	}

	app.hub.PublishSession(application.EventCompactionProgress, 0, "req-1", "session-progress", application.CompactionProgress{
		State: application.CompactionProgressRunning, Phase: application.CompactionPhaseBegin,
		Gate: "judge", Total: 6, Origin: "explicit",
	})

	relayed := waitEmitted(t, emitted)
	if relayed.name != eventName {
		t.Fatalf("relayed event name = %q, want %q", relayed.name, eventName)
	}
	event, ok := relayed.payload.(application.Event)
	if !ok {
		t.Fatalf("relayed payload type = %T, want application.Event", relayed.payload)
	}
	// 帧通道只保证 kind/session/seq/payload 过界：`Revision`/`RequestID` 是进程内信封
	// 的字段，板侧的 `event` 帧（`port.HostEventView`）不带它们，前端 app.js 也不读。
	if event.Kind != application.EventCompactionProgress || event.SessionID != "session-progress" {
		t.Fatalf("relayed event = %+v, want compaction.progress of session-progress/req-1", event)
	}
	var progress application.CompactionProgress
	if err := json.Unmarshal(event.Payload, &progress); err != nil {
		t.Fatalf("unmarshal compaction.progress payload: %v", err)
	}
	if progress.Phase != application.CompactionPhaseBegin || progress.Gate != "judge" || progress.Index != 0 || progress.Total != 6 {
		t.Fatalf("relayed progress = %+v，want 起手帧（judge/0/6）", progress)
	}
}

// TestBridgeSubmitToSessionWithAttachmentsResolvesBothKinds 钉住带附件提交的
// 桥面职责：图片走 resolveComposerImages、文档走 media.ResolveUserDocuments，
// 解析结果原样交给 owner；合法 ref 全部透传。
func TestBridgeSubmitToSessionWithAttachmentsResolvesBothKinds(t *testing.T) {
	app := &sessionAwareFakeApplication{fakeApplication: newFakeApplication()}
	deps := app.deps()
	composer := &fakeComposerMedia{}
	deps.Composer = composer
	bridge, err := NewBridge(deps, Options{})
	if err != nil {
		t.Fatal(err)
	}

	receipt, err := bridge.SubmitToSessionWithAttachments(
		"sess-a", "看附件", []string{"media:aa"}, []string{"doc:aa"}, "client-1",
	)
	if err != nil {
		t.Fatalf("SubmitToSessionWithAttachments: %v", err)
	}
	if !receipt.Accepted || receipt.ClientMsgID != "client-1" {
		t.Fatalf("回执 = %+v", receipt)
	}
	if len(composer.resolveCalls) != 1 || composer.resolveCalls[0] != "sess-a|media:aa" {
		t.Fatalf("图片解析调用 = %v", composer.resolveCalls)
	}
	if len(composer.documentCalls) != 1 || composer.documentCalls[0] != "sess-a|resolve|doc:aa" {
		t.Fatalf("文档解析调用 = %v", composer.documentCalls)
	}
	if app.submitted != "sess-a:看附件" {
		t.Fatalf("提交路由 = %q", app.submitted)
	}
	if len(app.submittedImages) != 1 || app.submittedImages[0].Ref != "media:aa" {
		t.Fatalf("交给 owner 的图片 = %+v", app.submittedImages)
	}
	if len(app.submittedDocuments) != 1 || app.submittedDocuments[0].Ref != "doc:aa" {
		t.Fatalf("交给 owner 的文档 = %+v", app.submittedDocuments)
	}
	if app.submittedClientMsgID != "client-1" {
		t.Fatalf("提交身份 = %q", app.submittedClientMsgID)
	}
}

// TestBridgeSubmitToSessionWithAttachmentsRejectsUnresolvableDocument 钉住失败面：
// 文档 ref 不在本会话媒体分区时整条提交失败，不静默丢文档、也不把输入交出去。
func TestBridgeSubmitToSessionWithAttachmentsRejectsUnresolvableDocument(t *testing.T) {
	app := &sessionAwareFakeApplication{fakeApplication: newFakeApplication()}
	deps := app.deps()
	composer := &fakeComposerMedia{documentErr: errors.New("composer: 文档不在本会话媒体分区里")}
	deps.Composer = composer
	bridge, err := NewBridge(deps, Options{})
	if err != nil {
		t.Fatal(err)
	}
	app.submitted = ""
	if _, err := bridge.SubmitToSessionWithAttachments(
		"sess-a", "看文档", nil, []string{"doc:gone"}, "",
	); err == nil {
		t.Fatal("文档解析失败必须让提交失败")
	}
	if app.submitted != "" {
		t.Fatalf("解析失败不该把输入交出去: %q", app.submitted)
	}
	if len(app.submittedDocuments) != 0 {
		t.Fatalf("解析失败不该带文档: %+v", app.submittedDocuments)
	}

	// 宿主没装配媒体面：同样显式失败，不是"悄悄当纯文本发出去"。
	undeployed := app.deps()
	undeployed.Composer = nil
	bare, err := NewBridge(undeployed, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bare.SubmitToSessionWithAttachments(
		"sess-a", "看文档", nil, []string{"doc:aa"}, "",
	); err == nil {
		t.Fatal("未装配 Composer 时必须报错")
	}
}
