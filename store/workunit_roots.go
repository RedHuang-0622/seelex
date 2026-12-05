package store

import (
	"errors"
)

// WorkUnitSessionRoots 是 Session 存储布局到 WorkUnit 记录存储的唯一适配器。
// 它只解析显式作用域对应的主会话根；记录编码、原子写与缺失语义都在
// store/workunit。
//
// M3-1：根包**不再 import 领域包**（依赖方向单向）。本类型只实现领域包定义的
// 端口（store/workunit.SessionRootResolver），记录存储本体由组合根按角色需要
// 自行打开：workunit.NewSessionStore(store.NewWorkUnitSessionRoots(router))。
type WorkUnitSessionRoots struct {
	router *Router
}

// CurrentProjectID 返回解析器当前的稳定项目键（未装配时为空）。
func (roots WorkUnitSessionRoots) CurrentProjectID() string {
	if roots.router == nil {
		return ""
	}
	return roots.router.Workspace()
}

// WithSessionRoot 在显式项目/主会话作用域下解析主会话存储根并交给调用方。
func (roots WorkUnitSessionRoots) WithSessionRoot(projectID, sessionID string, fn func(root string) error) error {
	if roots.router == nil {
		return errors.New("session storage: workunit roots are not assembled")
	}
	return roots.router.withRepositoryAt(projectID, func(repository Repository, resolvedProjectID string) error {
		layout, ok := repository.(*jsonRepository)
		if !ok {
			return errors.New("session storage: workunit records require session layout")
		}
		key := Key{ProjectID: resolvedProjectID, SessionID: sessionID}
		if err := key.Validate(); err != nil {
			return err
		}
		return fn(layout.sessionDir(key))
	})
}

// NewWorkUnitSessionRoots 构造绑定 Router 的 WorkUnit 会话根适配器。
//
// 根包只提供**路径适配**：记录存储本体在 store/workunit，由组合根按角色需要
// 自行打开（生产装配见 boot/sessiondapp 的 openWorkUnitSessionStore）。
func NewWorkUnitSessionRoots(router *Router) WorkUnitSessionRoots {
	return WorkUnitSessionRoots{router: router}
}
