package assemble

import (
	"sync"

	"github.com/RedHuang-0622/Seele/seelectx"
	"github.com/RedHuang-0622/Seele/types"
	"github.com/RedHuang-0622/seelex/backend/engine/context/seelectx"
	storeboard "github.com/RedHuang-0622/seelex/store/board"
	storeproject "github.com/RedHuang-0622/seelex/store/project"
)

// 主会话与子代理 merge-back 的会话侧内部方法。公开会话端口见 ports.go。

// sessionBindings 归组一个会话（sessionBundle）的绑定状态：上下文存储、
// DurableHistory 与当前主会话 ID。跨会话共享装配（历史路由、轮次归档器、
// 项目知识提供者）已上移到 Runtime 全局（决策契约 §5 保留共享），本结构
// 只随 bundle 持有会话态；锁粒度随会话（决策契约 §1）。
type sessionBindings struct {
	mu          sync.RWMutex
	ctxStore    sessionContextStorePort
	boards      *storeboard.BoundStore
	mainHistory mainHistoryPort

	mainSessionMu sync.RWMutex
	mainSessionID string
}

type mainHistoryPort interface {
	SessionID() string
	PrepareNextLoad([]types.Message)
}

func (b *sessionBindings) sessionID() string {
	b.mainSessionMu.RLock()
	defer b.mainSessionMu.RUnlock()
	return b.mainSessionID
}

func (b *sessionBindings) setSessionID(id string) {
	b.mainSessionMu.Lock()
	b.mainSessionID = id
	b.mainSessionMu.Unlock()
}

func (b *sessionBindings) setMainHistory(history mainHistoryPort) {
	b.mu.Lock()
	b.mainHistory = history
	b.mu.Unlock()
}

func (b *sessionBindings) prepareMainSessionHistory(sessionID string, messages []types.Message) bool {
	b.mu.RLock()
	history := b.mainHistory
	b.mu.RUnlock()
	if history == nil || history.SessionID() != sessionID {
		return false
	}
	history.PrepareNextLoad(messages)
	return true
}

func (b *sessionBindings) attachContextStore(st sessionContextStorePort, boards *storeboard.BoundStore) {
	b.mu.Lock()
	b.ctxStore = st
	b.boards = boards
	b.mu.Unlock()
}

func (b *sessionBindings) contextStore() sessionContextStorePort {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.ctxStore
}

func (b *sessionBindings) boardStore() *storeboard.BoundStore {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.boards
}

// SessionContextStoreFor 返回指定会话的 SessionContextStore（goal 第五栈
// 装配旁路；未实例化/未绑定 → nil）。
func (r *Runtime) SessionContextStoreFor(sessionID string) sessionContextStorePort {
	if r == nil || sessionID == "" {
		return nil
	}
	r.bundlesMu.RLock()
	bundle := r.bundles[sessionID]
	r.bundlesMu.RUnlock()
	if bundle == nil {
		return nil
	}
	return bundle.binding.contextStore()
}

// SessionBoardsFor returns the session-bound board archive injected by the
// composition root.
func (r *Runtime) SessionBoardsFor(sessionID string) *storeboard.BoundStore {
	if r == nil || sessionID == "" {
		return nil
	}
	r.bundlesMu.RLock()
	bundle := r.bundles[sessionID]
	r.bundlesMu.RUnlock()
	if bundle == nil {
		return nil
	}
	return bundle.binding.boardStore()
}

// getTurnArchiver 返回全局轮次归档器（跨会话共享；nil = 未注入）。
func (r *Runtime) getTurnArchiver() seelexctx.TurnArchiver {
	r.turnArchiverMu.RLock()
	defer r.turnArchiverMu.RUnlock()
	return r.turnArchiver
}

// setProjectKnowledge 设置全局项目级模块语义提供者（ProjectKnowledge
// 会话前预读；nil 关闭 project 块）。
func (r *Runtime) setProjectKnowledge(provider func() *storeproject.ProjectRecord) {
	r.projectMu.Lock()
	r.project = provider
	r.projectMu.Unlock()
}

// projectBlock 渲染项目级模块语义块（ProjectKnowledge，会话前预读缓存；
// 提供者未注入 → 无块）。
func (r *Runtime) projectBlock() *seelectx.PromptBlock {
	r.projectMu.RLock()
	provider := r.project
	r.projectMu.RUnlock()
	if provider == nil {
		return nil
	}
	record := provider()
	if record == nil {
		return nil
	}
	return seelexctx.RenderProjectBlock(*record)
}
