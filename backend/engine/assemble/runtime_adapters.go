// 运行时适配器：把 Runtime 适配成上下文预算/压缩栈等内部接口所要求的小形状。
//
// 为什么单独成文件：`runtime.go` 已到行数预算（contract/architecture_test.go 的
// oversizedFileBudget，「要长大先拆」）。这一组是纯粹的适配方法（只读 Runtime 字段
// 或转发一次调用），与装配主流程无交叉，整块搬出只改位置、不改一行逻辑。

package assemble

import (
	"github.com/RedHuang-0622/Seele/session"
	"github.com/RedHuang-0622/seelex/backend/engine/context/seelectx"
	"github.com/RedHuang-0622/seelex/backend/tool/worktree"
	"github.com/RedHuang-0622/seelex/internal/docker"
	storecontext "github.com/RedHuang-0622/seelex/store/context"
)

func (p runtimeBudgetProvider) ContextTokens() int   { return p.runtime.ContextWindow() }
func (p runtimeBudgetProvider) MaxOutputTokens() int { return p.runtime.MaxOutputTokens() }

type runtimeCompactStacks struct {
	runtime *Runtime
	memory  seelexctx.CompactStackStore
}

func (s runtimeCompactStacks) CompactStackSnapshot() []storecontext.CompactFrame {
	if st := s.runtime.sessionContextStore(); st != nil {
		return st.CompactStackSnapshot()
	}
	return s.memory.CompactStackSnapshot()
}
func (s runtimeCompactStacks) PushCompact(frame storecontext.CompactFrame) error {
	if st := s.runtime.sessionContextStore(); st != nil {
		return st.PushCompact(frame)
	}
	return s.memory.PushCompact(frame)
}

var (
	_ seelexctx.BudgetProvider  = runtimeBudgetProvider{}
	_ session.ContextComponents = session.ContextComponents{}
)

type dockerProbe = docker.Prober
type ()
type NodeWorktree = worktree.NodeWorktree
