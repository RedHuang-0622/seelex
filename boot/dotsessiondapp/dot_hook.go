package dotsessiondapp

import (
	appassembly "github.com/RedHuang-0622/seelex/application/assembly"
	"github.com/RedHuang-0622/seelex/boot/sessiondapp"
	storedot "github.com/RedHuang-0622/seelex/store/dot"
)

// dotMasterHook 是本包（Dot 单二进制组合根）注入到共享内核的 Dot 专属能力面（M6）：
// 注册 14 把 Dot 管家工具，并包上同室多 Dot 人设切换层与群聊静默期归并层。
func dotMasterHook(ctx sessiondapp.DotMasterContext) sessiondapp.TurnRunner {
	registerDotTools(ctx)
	turn := ctx.Turn
	if ctx.DataRoot != "" && ctx.Assembly != nil && ctx.Assembly.Store != nil && ctx.Assembly.Store.Router != nil {
		turn = &dotPersonaTurnRunner{
			Inner:     turn,
			Runtime:   ctx.Assembly.Runtime,
			Prompts:   appassembly.ComponentsFor(ctx.Assembly.Application).Conversation.Prompts,
			Events:    ctx.Assembly.Store.Router,
			Dots:      storedot.New(),
			DataRoot:  ctx.DataRoot,
			Owner:     ctx.Dot,
			OwnerBase: ctx.OwnerBase,
		}
	}
	if ctx.DataRoot != "" {
		turn = &pendingMergeTurnRunner{Inner: turn, DataRoot: ctx.DataRoot}
	}
	return turn
}
