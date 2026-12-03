package residency

import (
	"context"
	"testing"

	applicationsession "github.com/RedHuang-0622/seelex/application/session"
	sessionstate "github.com/RedHuang-0622/seelex/application/session/state"
	viewstate "github.com/RedHuang-0622/seelex/application/session/viewstate"
	"github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/contract/dto"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/kernel/state"
	middleresidency "github.com/RedHuang-0622/seelex/middle/residency"
)

type snapshotEngine map[string]bool

func (engine snapshotEngine) HasSession(sessionID string) bool { return engine[sessionID] }
func (snapshotEngine) UnloadSession(string) error              { return nil }
func (snapshotEngine) SessionID() string                       { return "" }
func (snapshotEngine) StartSession() string                    { return "" }
func (snapshotEngine) SetSystemPrompt(string)                  {}
func (snapshotEngine) SetMaxLoops(int)                         {}
func (snapshotEngine) ChatStream(context.Context, string, func(string)) (string, error) {
	return "", nil
}
func (snapshotEngine) ClearHistory() {}
func (snapshotEngine) History() []contract.EngineMessage {
	return nil
}
func (snapshotEngine) ReplaceHistory(string, []contract.EngineMessage) error {
	return nil
}
func (snapshotEngine) TraceText() string                    { return "" }
func (snapshotEngine) TokenCount() string                   { return "" }
func (snapshotEngine) AppendHistory(contract.EngineMessage) {}
func (snapshotEngine) NodeSessionConversation(string) ([]contract.EngineMessage, bool) {
	return nil, false
}
func (snapshotEngine) NodeContextSnapshot(string) (*dto.ContextSnapshot, bool) {
	return nil, false
}
func (snapshotEngine) NodeToolResult(string, string) (string, bool) {
	return "", false
}
func (snapshotEngine) NodeWorktreeInfoFor(string) (dto.NodeWorktreeInfo, bool) {
	return dto.NodeWorktreeInfo{}, false
}
func (snapshotEngine) SubscribeSubagentLive(string) ([]dto.SubagentLiveEvent, <-chan dto.SubagentLiveEvent, func(), error) {
	return nil, nil, func() {}, nil
}
func (snapshotEngine) SubagentLiveHistoryPage(string, int, int) dto.SubagentLiveHistoryPage {
	return dto.SubagentLiveHistoryPage{}
}
func (snapshotEngine) SubAgentTree() []dto.SubAgentTreeNode { return nil }

type snapshotPort struct{}

func (snapshotPort) Preview(content string, limit int) (string, bool) {
	return middleresidency.Preview(content, limit)
}
func (snapshotPort) Touch(order []string, sessionID string) []string {
	return middleresidency.Order(order).Touch(sessionID)
}
func (snapshotPort) Forget(order []string, sessionID string) []string {
	return middleresidency.Order(order).Forget(sessionID)
}
func (snapshotPort) Prune(order []string, loaded func(string) bool, unitIDs []string) []string {
	return middleresidency.PruneOrder(middleresidency.Order(order), loaded, unitIDs)
}
func (snapshotPort) Budget(legacyLimit, protectedCount, window int) int {
	return middleresidency.Budget(legacyLimit, protectedCount, window)
}
func (snapshotPort) InputIndexSummaryLimit() int { return 0 }
func (snapshotPort) BuildInputIndex([]protocol.Message, []string, int, func(protocol.Message) string) []protocol.SessionInputIndexRow {
	return nil
}
func (snapshotPort) WaitCatalogRefresh(context.Context, applicationsession.CatalogRefresher) error {
	return nil
}
func (snapshotPort) Evict(applicationsession.EvictionDeps) {}
func (snapshotPort) Archive(applicationsession.ArchiveUseCaseDeps, string) error {
	return nil
}

type reconcileSnapshotPort struct{ snapshotPort }

func (reconcileSnapshotPort) Evict(deps applicationsession.EvictionDeps) {
	middleresidency.EvictUntilWithinLimit(middleresidency.EvictionDeps{
		Snapshot: func() middleresidency.EvictionSnapshot {
			snapshot := deps.Snapshot()
			return middleresidency.EvictionSnapshot{
				Order:       snapshot.Order,
				Protect:     snapshot.Protect,
				Occupied:    snapshot.Occupied,
				Protected:   snapshot.Protected,
				LegacyLimit: snapshot.LegacyLimit,
				Window:      snapshot.Window,
			}
		},
		Evict:        deps.Evict,
		OnEvictError: deps.OnEvictError,
	})
}

func TestEvictionSnapshotsDoNotAliasOrderBackingArray(t *testing.T) {
	engine := snapshotEngine{"session-a": true, "session-b": true}
	kernel := state.New(contract.Dependencies{Engine: engine})
	units := sessionstate.NewDomain()
	for _, sessionID := range []string{"session-a", "session-b"} {
		unit, err := sessionstate.NewSessionUnit(sessionID)
		if err != nil {
			t.Fatal(err)
		}
		unit.SetResident(true)
		unit.View.Mutate(func(view *sessionstate.View) {
			view.Conversation = []protocol.Message{{Role: "user", Content: sessionID}}
		})
		units.Register(unit)
	}
	view := viewstate.NewCoordinator(viewstate.Deps{
		Core:            kernel,
		Units:           units,
		Limits:          func() dto.ViewLimits { return dto.ViewLimits{} },
		TitleForSession: func(string) string { return "" },
		DraftView:       func() (string, string) { return "", "" },
	})
	runtime := NewRuntime(RuntimeDeps{
		Core: kernel, Units: units, View: view, Port: snapshotPort{},
		ResidentSessionLimit: func() int { return 0 },
		LoadedContentLimit:   func() int { return 0 },
		ReleaseWindow:        func() int { return 1 },
	})
	runtime.residentOrder = []string{"session-a", "session-b"}
	runtime.loadedContentOrder = []string{"session-a", "session-b"}

	kernel.ViewMu.Lock()
	content := runtime.ContentSnapshotLocked("session-a")
	resident := runtime.ResidentSnapshotLocked()
	kernel.ViewMu.Unlock()
	if &content.Order[0] == &runtime.loadedContentOrder[0] {
		t.Fatal("content snapshot aliases the owned order")
	}
	if &resident.Order[0] == &runtime.residentOrder[0] {
		t.Fatal("resident snapshot aliases the owned order")
	}
	runtime.ForgetContentLocked("session-a")
	runtime.ForgetResidentLocked("session-a")
	if content.Order[0] != "session-a" || resident.Order[0] != "session-a" {
		t.Fatalf("snapshot mutated after order write: content=%v resident=%v", content.Order, resident.Order)
	}
}

func TestResidentSnapshotAdoptsPreviouslyLoadedIdleSessions(t *testing.T) {
	engine := snapshotEngine{"session-a": true, "session-b": true}
	kernel := state.New(contract.Dependencies{Engine: engine})
	units := sessionstate.NewDomain()
	for _, sessionID := range []string{"session-a", "session-b"} {
		unit, err := sessionstate.NewSessionUnit(sessionID)
		if err != nil {
			t.Fatal(err)
		}
		unit.SetResident(true)
		units.Register(unit)
	}
	view := viewstate.NewCoordinator(viewstate.Deps{
		Core:            kernel,
		Units:           units,
		Limits:          func() dto.ViewLimits { return dto.ViewLimits{} },
		TitleForSession: func(string) string { return "" },
		DraftView:       func() (string, string) { return "", "" },
	})
	runtime := NewRuntime(RuntimeDeps{
		Core: kernel, Units: units, View: view, Port: snapshotPort{},
		ResidentSessionLimit: func() int { return 0 },
		LoadedContentLimit:   func() int { return 0 },
		ReleaseWindow:        func() int { return 1 },
	})
	// session-a was loaded before the resident order existed: the engine and
	// unit still own memory, but only session-b appears in the LRU order.
	runtime.residentOrder = []string{"session-b"}

	kernel.ViewMu.Lock()
	snapshot := runtime.ResidentSnapshotLocked()
	kernel.ViewMu.Unlock()

	if !snapshot.Occupied["session-a"] || !snapshot.Occupied["session-b"] {
		t.Fatalf("resident occupants = %v, want previously loaded session-a adopted", snapshot.Occupied)
	}
	if len(snapshot.Order) != 2 || snapshot.Order[0] != "session-b" || snapshot.Order[1] != "session-a" {
		t.Fatalf("resident order = %v, want session-b then adopted session-a as oldest", snapshot.Order)
	}
}

func TestResidentReconcileEvictsAdoptedIdleSessionWhenOverWindow(t *testing.T) {
	engine := snapshotEngine{"session-a": true, "session-b": true}
	kernel := state.New(contract.Dependencies{Engine: engine})
	units := sessionstate.NewDomain()
	for _, sessionID := range []string{"session-a", "session-b"} {
		unit, err := sessionstate.NewSessionUnit(sessionID)
		if err != nil {
			t.Fatal(err)
		}
		unit.SetResident(true)
		units.Register(unit)
	}
	view := viewstate.NewCoordinator(viewstate.Deps{
		Core:            kernel,
		Units:           units,
		Limits:          func() dto.ViewLimits { return dto.ViewLimits{} },
		TitleForSession: func(string) string { return "" },
		DraftView:       func() (string, string) { return "", "" },
	})
	var evicted []string
	runtime := NewRuntime(RuntimeDeps{
		Core: kernel, Units: units, View: view, Port: reconcileSnapshotPort{},
		ResidentSessionLimit: func() int { return 0 },
		LoadedContentLimit:   func() int { return 0 },
		ReleaseWindow:        func() int { return 1 },
		ReleaseResident: func(sessionID string) error {
			delete(engine, sessionID)
			if unit := units.Unit(sessionID); unit != nil {
				unit.SetResident(false)
			}
			evicted = append(evicted, sessionID)
			return nil
		},
		RequestCatalogRefresh: func() {},
	})
	runtime.residentOrder = []string{"session-b"}

	runtime.ReconcileResident()

	if len(evicted) != 1 || evicted[0] != "session-a" {
		t.Fatalf("evicted = %v, want only the adopted oldest idle session-a", evicted)
	}
	if engine.HasSession("session-a") || !engine.HasSession("session-b") {
		t.Fatalf("engine after reconcile = %v, want b retained and a released", engine)
	}
}

// TestPausedSessionIsPinnedAgainstResidentEviction 钉住急停的 LRU 语义：
// 暂停（paused）是**显式事实**，不是"没在跑"的推断——暂停的会话必须留在
// 受保护集里，容量收尾扫描跳过它（保留上下文与进程，只有全局退出才终止）。
func TestPausedSessionIsPinnedAgainstResidentEviction(t *testing.T) {
	engine := snapshotEngine{"session-a": true, "session-b": true}
	kernel := state.New(contract.Dependencies{Engine: engine})
	units := sessionstate.NewDomain()
	for _, sessionID := range []string{"session-a", "session-b"} {
		unit, err := sessionstate.NewSessionUnit(sessionID)
		if err != nil {
			t.Fatal(err)
		}
		unit.SetResident(true)
		units.Register(unit)
	}
	// session-b 是暂停的会话（急停置位），session-a 是普通空闲会话。
	units.Unit("session-b").SetPaused(true)
	view := viewstate.NewCoordinator(viewstate.Deps{
		Core:            kernel,
		Units:           units,
		Limits:          func() dto.ViewLimits { return dto.ViewLimits{} },
		TitleForSession: func(string) string { return "" },
		DraftView:       func() (string, string) { return "", "" },
	})
	var evicted []string
	runtime := NewRuntime(RuntimeDeps{
		Core: kernel, Units: units, View: view, Port: reconcileSnapshotPort{},
		ResidentSessionLimit: func() int { return 0 },
		LoadedContentLimit:   func() int { return 0 },
		// window=0：普通空闲会话一条都不留，让收尾必须真的淘汰（否则用例是假绿）。
		ReleaseWindow: func() int { return 0 },
		ReleaseResident: func(sessionID string) error {
			delete(engine, sessionID)
			if unit := units.Unit(sessionID); unit != nil {
				unit.SetResident(false)
			}
			evicted = append(evicted, sessionID)
			return nil
		},
		RequestCatalogRefresh: func() {},
	})
	// 暂停的 session-b 是 LRU 里最旧的一条——若判据用"没在跑"推断，它会被先淘汰。
	runtime.residentOrder = []string{"session-b", "session-a"}

	kernel.ViewMu.Lock()
	snapshot := runtime.ResidentSnapshotLocked()
	kernel.ViewMu.Unlock()
	if !snapshot.Protected["session-b"] {
		t.Fatalf("暂停会话未进入受保护集: %#v", snapshot.Protected)
	}

	runtime.ReconcileResident()

	// 这不是"什么都没发生"的假绿：同一次扫描里普通空闲的 session-a 必须被淘汰，
	// 证明判据只跳过了暂停的那一条。
	if len(evicted) != 1 || evicted[0] != "session-a" {
		t.Fatalf("evicted = %v, want [session-a]（暂停的 session-b 必须被跳过）", evicted)
	}
	if !engine.HasSession("session-b") {
		t.Fatal("暂停的会话驻留引擎被回收：暂停必须保留上下文")
	}
}
