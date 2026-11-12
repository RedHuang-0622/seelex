package sessiondapp

// sessiond_rows.go — 宿主直跑回合的会话行落盘口（wi-m5-session-rows）。
//
// 为什么这里要单列一处装配：宿主（sessiond）跑回合走的是**引擎直路**
// （`EngineTurnRunner` → `EnginePort.ChatStreamFor`），与应用层那条回合不同源；
// 而会话行（`metadata/message.json` 指向的 message 事件行）此前**只**由应用层回合
// 提交写（`TurnStoreCommitApplication` → `CommitWriter.WriteMessages`）。于是宿主跑完的
// 回合在盘上一条行都没有——W7 现场：`total_rows` 恒 0、`session.snapshot` 回 `rows:[]`，
// 对话区什么都看不见；那个 `message.json` 之所以存在且 `updated_at` 恰等于 turn.completed，
// 是因为引擎回合收尾的 `DurableHistory.Save` 在 v8 布局上只发布了空 head、行一行没写。
//
// 这一格就是那条直路的行投影接线点：真进程与用例**共用同一个构造函数**，
// 免得出现"用例里接上了、生产里没接"这种只看代码看不出来的洞。
//
// 实现分派：行语义在 `store/session`，seq 续号与发布在 `store` 的 message 写路径，
// 项目归属解析在 `internal/host`（本包因此不新增根 store 依赖——M10 import ratchet）。

import (
	"time"

	appassembly "github.com/RedHuang-0622/seelex/application/assembly"
	"github.com/RedHuang-0622/seelex/internal/host"
)

// TurnRowWriter 是宿主回合的会话行写口（`internal/host.TurnRowWriter` 实现它）。
// clientMsgIDs 是宿主 ctx 透传的前端提交身份：只随用户行落盘（M1）。
// nil = 不落行，那正是 W7 的缺陷形状。
type TurnRowWriter interface {
	AppendTurn(sessionID, turnID, input, reply string, clientMsgIDs []string, replyKnown bool, startedAt, finishedAt time.Time) error
}

// hostTurnRunner 产出宿主跑回合用的执行体（真进程与会话行用例共用这一处装配）。
func hostTurnRunner(assembly *SessionAssembly) *EngineTurnRunner {
	runner := &EngineTurnRunner{Engine: assembly.Engine}
	if assembly.Application != nil {
		components := appassembly.ComponentsFor(assembly.Application)
		runner.HostTurn = assembly.Application
		if components.Session.DraftSubmission != nil {
			runner.Prepare = components.Session.DraftSubmission.Materialize
		}
	}
	if assembly.Store != nil && assembly.Store.Stores != nil && assembly.Store.Router != nil {
		runner.Rows = host.NewTurnRowWriter(assembly.Store.Router)
	}
	return runner
}
