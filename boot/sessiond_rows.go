package boot

// sessiond_rows.go — 宿主直跑回合的会话行落盘口（wi-m5-session-rows）。
//
// 为什么这里要单列一处装配：宿主（sessiond）跑回合走的是**引擎直路**
// （`EngineTurnRunner` → `EnginePort.ChatStreamFor`），与应用层那条回合并不同源；
// 而会话行（`metadata/message.json` 指向的 message 事件行）此前**只**由应用层回合
// 提交写（`TurnStoreCommitApplication` → `CommitWriter.WriteMessages`）。于是宿主跑完
// 的回合在盘上一条行都没有——W7 现场：`total_rows` 恒 0、`session.snapshot` 回 `rows:[]`，
// 对话区看不见东西（该文件 `updated_at` 恰等于 turn.completed，因为引擎回合收尾的
// `DurableHistory.Save` 在 v8 布局上只发布了空 head、行一行没写）。
//
// 这一格就是那条直路的行投影接线点：真进程与用例**共用同一个构造函数**，
// 免得出现"用例里接上了、生产里没接"这种只看代码看不出来的洞。

// hostTurnRunner 产出宿主跑回合用的执行体（真进程与会话行用例共用这一处装配）。
func hostTurnRunner(assembly *SessionAssembly) *EngineTurnRunner {
	return &EngineTurnRunner{Engine: assembly.Engine}
}
