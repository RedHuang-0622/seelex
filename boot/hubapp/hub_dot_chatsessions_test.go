package hubapp

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/store"
	chatstore "github.com/RedHuang-0622/seelex/store/chatsession"
	storedot "github.com/RedHuang-0622/seelex/store/dot"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

// hub_dot_chatsessions_test.go —— M1 的三条红测（docs/arch/dots-v2-session-centric-im.md
// §3.2 D3/D9/D10 + D14 身份上限部分 + S24/S25 的 M1 切片；D14 的级联刹停与
// consent 续跑切片随 M3 于同名用例补齐）：
//
//   D3  —— 一个 Dot 持有多个独立聊天窗口：每窗一条 ChatSession、各自物理根、
//          所有权行按窗登记（按需载入的结构前提）；
//   D9  —— dot.edit create 持久化多项目派工路由说明 + 自定义提示词；
//   D10 —— dot.edit update 干净编辑（不动渠道绑定与 master 绑定）；
//   D14 —— 废除 DefaultMaxBoundDots=8 身份上限（S24：12 个管家全部可建可绑）。

func newTestDotRegistry(t *testing.T, dataRoot string) *hubDotRegistry {
	t.Helper()
	registry := newHubDotRegistry(dataRoot, 0)
	hub, ok := registry.(*hubDotRegistry)
	if !ok {
		t.Fatalf("registry 类型不符：%T", registry)
	}
	return hub
}

// D9：多项目路由说明 + 自定义提示词在 dot.edit create 时原子持久化。
func TestDotCreatePersistsMultiProjectRoutingSummary(t *testing.T) {
	dataRoot := t.TempDir()
	ctx := context.Background()
	r := newTestDotRegistry(t, dataRoot)

	view, err := r.Create(ctx, dto.DotSpec{
		Name:         "atlas",
		Plugin:       "atlas",
		CustomPrompt: "回复保持简短，先给结论",
		ProjectMap: dto.ProjectRoutingBundle{
			MergedRoutingSummary: "结算域与平台域的活都归我统筹：结算走项目A，平台走项目B",
			Projects: []dto.ProjectRouteEntry{
				{WorkspaceID: "ws-a", ProjectName: "项目A", ResponsibilityNote: "结算/订单后端改动"},
				{WorkspaceID: "ws-b", ProjectName: "项目B", ResponsibilityNote: "平台网关与鉴权"},
			},
		},
	}, "")
	if err != nil {
		t.Fatalf("dot.edit create: %v", err)
	}
	if view.CustomPrompt != "回复保持简短，先给结论" || len(view.ProjectMap) != 2 {
		t.Fatalf("create 回执未携带路由说明与提示词：%+v", view)
	}

	// 落盘事实源：dots/<id>/dot.json 原子持久化（store/dot 字面量形状）。
	rec, exists, err := r.store.ReadDotRecord(dataRoot, view.ID)
	if err != nil || !exists {
		t.Fatalf("读 dot.json: %v exists=%v", err, exists)
	}
	if rec.Dot.CustomPrompt == "" || len(rec.Dot.ProjectMap) != 2 ||
		rec.Dot.ProjectMap[0].WorkspaceID != "ws-a" {
		t.Fatalf("dot.json 未持久化多项目路由：%+v", rec.Dot)
	}
}

// D10：dot.edit update 干净更新身份包（提示词/路由/名字），不动渠道与 master。
func TestDotCustomPromptPersistsAndUpdatesCleanly(t *testing.T) {
	dataRoot := t.TempDir()
	ctx := context.Background()
	r := newTestDotRegistry(t, dataRoot)

	view, err := r.Create(ctx, dto.DotSpec{Name: "atlas", CustomPrompt: "旧提示词"}, "")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := r.BindChannel(ctx, view.ID, dto.DotChannel{Platform: "telegram", ChatID: "100"}); err != nil {
		t.Fatalf("bind channel: %v", err)
	}
	if _, err := r.BindMaster(ctx, view.ID, dto.DotConversationSessionID(view.ID)); err != nil {
		t.Fatalf("bind master: %v", err)
	}

	updated, err := r.Update(ctx, view.ID, dto.DotSpec{
		Name:         "atlas-2",
		CustomPrompt: "新提示词：先结论后细节",
		ProjectMap: dto.ProjectRoutingBundle{
			Projects: []dto.ProjectRouteEntry{{WorkspaceID: "ws-a", ProjectName: "项目A"}},
		},
	})
	if err != nil {
		t.Fatalf("dot.edit update: %v", err)
	}
	if updated.CustomPrompt != "新提示词：先结论后细节" || len(updated.ProjectMap) != 1 {
		t.Fatalf("update 回执不符：%+v", updated)
	}
	if updated.Name != "atlas-2" {
		t.Fatalf("update 应可改名（名字仍是身份词表内）：%q", updated.Name)
	}
	// 渠道与 master 绑定保持：update 是身份包编辑，不是生命周期操作。
	if updated.Channel == nil || updated.Channel.ChatID != "100" || updated.MasterSessionRef == nil {
		t.Fatalf("update 破坏了渠道/master 绑定：%+v", updated)
	}
}

// D3：一个 Dot 持有多个独立聊天窗口——每窗一条 ChatSession、各自物理根、
// 所有权按窗登记（会话按需载入的结构前提）。
func TestSingleDotMaintainsIsolatedSessionsPerChatTarget(t *testing.T) {
	dataRoot := t.TempDir()
	ctx := context.Background()
	r := newTestDotRegistry(t, dataRoot)
	dot, err := r.Create(ctx, dto.DotSpec{Name: "atlas"}, "")
	if err != nil {
		t.Fatalf("create dot: %v", err)
	}

	chat := chatstore.New()
	windowA, err := chat.Create(dataRoot, chatstore.CreateInput{
		Kind: chatstore.KindDirect, OwnerDotID: dot.ID, Title: "与 Alice 的私聊",
	})
	if err != nil {
		t.Fatalf("create window A: %v", err)
	}
	windowB, err := chat.Create(dataRoot, chatstore.CreateInput{
		Kind: chatstore.KindDirect, OwnerDotID: dot.ID, Title: "与 Bob 的私聊",
	})
	if err != nil {
		t.Fatalf("create window B: %v", err)
	}
	if windowA.SessionID == windowB.SessionID {
		t.Fatal("两个聊天对象必须各得一条独立 ChatSession")
	}

	// 各窗各自物理根：chat:<id> 保留项目的推导面（sessions-json 根 → 数据根下
	// chat_sessions/<id>/；seam 本体的映射由 store/internal/layout 的包内测试钉）。
	rootA := storeroot.ChatSessionRoot(filepath.Join(dataRoot, "sessions-json"), windowA.SessionID)
	rootB := storeroot.ChatSessionRoot(filepath.Join(dataRoot, "sessions-json"), windowB.SessionID)
	if rootA == rootB {
		t.Fatal("物理根必须逐窗隔离（单份分片归属唯一窗口）")
	}
	for _, root := range []string{rootA, rootB} {
		if !strings.Contains(filepath.ToSlash(root), "/chat_sessions/") {
			t.Fatalf("聊天会话根必须落在 chat_sessions/ 下：%s", root)
		}
	}

	// 同一 Dot 的所有权行按窗登记（role=owner；OwnershipHash 确权唯一键）。
	for _, window := range []chatstore.Session{windowA, windowB} {
		if err := dotOwn(r.store, dataRoot, dot.ID, window.SessionID); err != nil {
			t.Fatalf("登记所有权: %v", err)
		}
	}
	rows, err := r.store.ListOwnership(dataRoot, dot.ID)
	if err != nil {
		t.Fatalf("ListOwnership: %v", err)
	}
	owned := map[string]bool{}
	for _, row := range rows {
		if row.Role == storedot.RoleOwner {
			owned[row.SessionID] = true
		}
	}
	if !owned[windowA.SessionID] || !owned[windowB.SessionID] {
		t.Fatalf("两个窗口的所有权行缺失：%v", rows)
	}
}

// dotOwn 是测试助手：为 (dot, session) 落一条 owner 所有权行。
func dotOwn(store *storedot.Store, dataRoot, dotID, sessionID string) error {
	return store.AppendOwnership(dataRoot, storedot.Ownership{
		DotID: dotID, SessionID: sessionID, Role: storedot.RoleOwner, Recorded: true,
	})
}

// D14/S24：废除 8 个 bound Dot 的身份硬上限——12 个管家全部可建可绑。
func TestDotLifecycleNoIdentityCapOwnerTransferCancelAndConsentResume(t *testing.T) {
	dataRoot := t.TempDir()
	ctx := context.Background()
	r := newTestDotRegistry(t, dataRoot)

	// ① 身份上限废除：12 个 Dot 全部创建 + 绑定成功（旧 DefaultMaxBoundDots=8 会在
	//    第 9 个报“bound Dot 数已达上限”）。
	ids := make([]string, 0, 12)
	for i := 0; i < 12; i++ {
		view, err := r.Create(ctx, dto.DotSpec{Name: "steward-" + string(rune('a'+i))}, "")
		if err != nil {
			t.Fatalf("创建第 %d 个 Dot 不应被身份上限拒绝: %v", i+1, err)
		}
		if _, err := r.BindMaster(ctx, view.ID, dto.DotConversationSessionID(view.ID)); err != nil {
			t.Fatalf("绑定第 %d 个 Dot 的 master 会话不应被拒: %v", i+1, err)
		}
		ids = append(ids, view.ID)
	}

	// ② S25（M1 切片）：群聊删 OwnerDot 时所有权顺位继承——coordinator 优先，
	//    否则最早加入的 member；全员退群才会转 orphan 只读归档。
	chat := chatstore.New()
	group, err := chat.Create(dataRoot, chatstore.CreateInput{
		Kind:             chatstore.KindGroup,
		OwnerDotID:       ids[0],
		CoordinatorDotID: ids[1],
		Members:          []string{ids[0], ids[1], ids[2]},
		Title:            "全链路群",
	})
	if err != nil {
		t.Fatalf("create group: %v", err)
	}
	afterOwnerLeft, err := chat.Leave(dataRoot, group.SessionID, ids[0])
	if err != nil {
		t.Fatalf("owner 退群: %v", err)
	}
	if afterOwnerLeft.OwnerDotID != ids[1] {
		t.Fatalf("coordinator 应顺位继承 OwnerDotID：got %q want %q", afterOwnerLeft.OwnerDotID, ids[1])
	}
	if afterOwnerLeft.State != chatstore.StateActive {
		t.Fatalf("仍有存活 Dot 时群不得转 orphan：%q", afterOwnerLeft.State)
	}
	afterCoordLeft, err := chat.Leave(dataRoot, group.SessionID, ids[1])
	if err != nil {
		t.Fatalf("coordinator 退群: %v", err)
	}
	if afterCoordLeft.OwnerDotID != ids[2] {
		t.Fatalf("最早加入 member 应次位继承：got %q want %q", afterCoordLeft.OwnerDotID, ids[2])
	}
	final, err := chat.Leave(dataRoot, group.SessionID, ids[2])
	if err != nil {
		t.Fatalf("最后一个成员退群: %v", err)
	}
	if final.State != chatstore.StateOrphan {
		t.Fatalf("全员退群后应转 orphan 只读归档：%q", final.State)
	}
	if _, err := chat.Create(dataRoot, chatstore.CreateInput{Kind: chatstore.KindGroup, OwnerDotID: ids[3]}); err == nil {
		// orphan 会话不删行；再开新群无碍。这里只确认 orphan 不可再被写：
		if _, err := chat.Leave(dataRoot, group.SessionID, ids[3]); err == nil {
			t.Fatal("orphan 会话应为只读归档（不可再操作）")
		}
	}

	// ③④⑤（v30 M3 切片）：任务派发账本上的级联刹停 / 人类锚点提权续跑 /
	// T-RESUME 看板自愈。
	port := newHubDispatchPort(dataRoot, &stubConsentEvents{events: []store.Event{
		{Role: "user", MessageID: "m-human-consent", Content: "同意，放开网关域的写权限继续跑"},
		{Role: "assistant", RoleName: ids[0], Content: "已收到同意"},
	}})
	created, err := port.Create(ctx, apphub.DispatchCreateInput{
		OwnerDotID: ids[0], KeySessionID: group.SessionID, KeyMessageID: "m-instruction",
		InstructionSummary: "把全链路导出提速",
		WorkerSessionIDs:   []string{"w-cancel-a", "w-cancel-b", "w-blocked"},
		Workers: []apphub.DispatchWorkerSpec{
			{TargetWorkspaceID: "proj-a", TaskPrompt: "改结算域"},
			{TargetWorkspaceID: "proj-b", TaskPrompt: "改网关域"},
			{TargetWorkspaceID: "proj-c", TaskPrompt: "改平台域"},
		},
	})
	if err != nil {
		t.Fatalf("派发: %v", err)
	}

	// ④ 提权续跑（S23/裁决 14）：无真实人类锚点 = missing_human_consent_anchor
	//    （assistant 行不算人类同意——防模型自批）；他 Dot 续跑被拒。
	if err := port.getStore().SetWorkerTerminal(dataRoot, ids[0], created.DispatchID, "w-blocked",
		storedot.WorkerBlockedPermission, "需要网关域写权限（strict:unknown-deny）", ""); err != nil {
		t.Fatalf("置 blocked: %v", err)
	}
	if _, err := port.Resume(ctx, ids[0], "w-blocked", "m-model-self-approved", ""); err == nil ||
		!strings.Contains(err.Error(), contracthub.DotChatRefusalMissingHumanConsentAnchor) {
		t.Fatalf("锚点校验（assistant 行不算人类同意）: %v", err)
	}
	if _, err := port.Resume(ctx, ids[1], "w-blocked", "m-human-consent", ""); err == nil {
		t.Fatal("他 Dot 续跑必须被拒（不是他的单）")
	}

	// ③ 级联刹停（S22）：账本先落 cancelled + read，返回在途快照给 hub 逐个
	//    turn.off（blocked 也在作废面内——不能被续跑复活）；刹停后结算回执被
	//    账本拦住（不误发通知）。
	active, finished, err := port.BeginCancel(ctx, ids[0], created.DispatchID)
	if err != nil || finished {
		t.Fatalf("BeginCancel: err=%v finished=%v", err, finished)
	}
	if len(active) != 3 {
		t.Fatalf("刹停前在途应 3 个（2 running + 1 blocked）: %+v", active)
	}
	cancelled, _, _ := port.getStore().Dispatch(dataRoot, ids[0], created.DispatchID)
	if !cancelled.Cancelled || cancelled.BoardReadState != storedot.ReadStateRead {
		t.Fatalf("刹停必须 cancelled + read: %+v", cancelled)
	}
	if _, _, err := port.BeginCancel(ctx, ids[1], created.DispatchID); err == nil {
		t.Fatal("他 Dot 刹停我的单必须被拒（not_in_jurisdiction 形状）")
	}
	if _, err := port.Resume(ctx, ids[0], "w-blocked", "m-human-consent", ""); err == nil {
		t.Fatal("刹停单上的 Worker 不能续跑（整单已 cancelled）")
	}

	//    未刹停的派发单走完整续跑链：blocked → 带真实人类锚点 → running。
	resumed, err := port.Create(ctx, apphub.DispatchCreateInput{
		OwnerDotID: ids[0], KeySessionID: group.SessionID, KeyMessageID: "m-instruction-2",
		InstructionSummary: "平台域改版",
		WorkerSessionIDs:   []string{"w-resume"}, Workers: []apphub.DispatchWorkerSpec{{TargetWorkspaceID: "proj-a", TaskPrompt: "改平台域"}},
	})
	if err != nil {
		t.Fatalf("派发(resume): %v", err)
	}
	if err := port.getStore().SetWorkerTerminal(dataRoot, ids[0], resumed.DispatchID, "w-resume",
		storedot.WorkerBlockedPermission, "需要写盘权限", ""); err != nil {
		t.Fatalf("置 blocked(resume): %v", err)
	}
	if _, err := port.Resume(ctx, ids[1], "w-resume", "m-human-consent", ""); err == nil {
		t.Fatal("他 Dot 续跑必须被拒（不是他的单）")
	}
	if _, err := port.Resume(ctx, ids[0], "w-resume", "m-human-consent", "放开平台域写盘"); err != nil {
		t.Fatalf("带真实人类锚点续跑: %v", err)
	}
	if fresh, ok, _ := port.getStore().Dispatch(dataRoot, ids[0], resumed.DispatchID); !ok || fresh.Workers[0].Status != storedot.WorkerRunning {
		t.Fatalf("续跑后必须回 running: %+v", fresh)
	}

	// ⑤ T-RESUME 自愈（S21/裁决 12）：hub 冷启动宽限窗后，仍 running 且宿主
	//    已死的 Worker 置 interrupted + unread；存活的保持 running。
	recover, err := port.Create(ctx, apphub.DispatchCreateInput{
		OwnerDotID: ids[0], KeySessionID: group.SessionID, KeyMessageID: "m-instruction-3",
		InstructionSummary: "断电恢复演练",
		WorkerSessionIDs:   []string{"w-tresume-alive", "w-tresume-dead"},
		Workers: []apphub.DispatchWorkerSpec{
			{TargetWorkspaceID: "proj-a", TaskPrompt: "长任务 A"},
			{TargetWorkspaceID: "proj-b", TaskPrompt: "长任务 B"},
		},
	})
	if err != nil {
		t.Fatalf("派发(tresume): %v", err)
	}
	marked, err := port.RecoverInflightDispatches(func(workerSessionID string) bool {
		// 存活面 = 演练的两个目标之一 + ④ 里续跑后仍在跑的 w-resume。
		return workerSessionID == "w-tresume-alive" || workerSessionID == "w-resume"
	})
	if err != nil {
		t.Fatalf("T-RESUME: %v", err)
	}
	if len(marked) != 1 || marked[0] != "w-tresume-dead" {
		t.Fatalf("只有宿主已死的 Worker 应被标记: %v", marked)
	}
	after, _, _ := port.getStore().Dispatch(dataRoot, ids[0], recover.DispatchID)
	if after.Workers[0].Status != storedot.WorkerRunning {
		t.Fatalf("存活 Worker 保持 running: %+v", after.Workers[0])
	}
	if after.Workers[1].Status != storedot.WorkerInterrupted || after.Workers[1].DeliveryReadState != storedot.ReadStateUnread {
		t.Fatalf("宿主已死的 Worker 必须 interrupted + unread: %+v", after.Workers[1])
	}
	if after.BoardReadState != storedot.ReadStateUnread {
		t.Fatalf("自愈必须点亮看板未读: %+v", after)
	}
}

// stubConsentEvents 是人类锚点校验的 K 会话事件流桩（生产 = 根 store Router
// 结构满足同一窄口；这里只喂两行定谳用事件）。
type stubConsentEvents struct{ events []store.Event }

func (s *stubConsentEvents) LoadEventTailWorkspace(string, string, int, int) ([]store.Event, error) {
	return s.events, nil
}

func (s *stubConsentEvents) LoadEventTail(string, int, int) ([]store.Event, error) {
	return s.events, nil
}
