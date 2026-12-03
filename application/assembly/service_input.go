package assembly

import (
	"context"
	"strings"

	"github.com/RedHuang-0622/seelex/contract"
)

// discardPendingSubagentContexts 排空 Runtime 持有的有界邮箱（活跃会话兼容
// 包装）。
func (service *Service) discardPendingSubagentContexts() {
	// 会话 ID 在 Core.ViewMu 读锁下取值：本方法是锁外入口（测试/活跃会话兼容
	// 包装），裸读会与热切换写 Snapshot.Session 竞争。
	service.ViewMu.RLock()
	sessionID := service.Core.Snapshot.Session.ID
	service.ViewMu.RUnlock()
	service.discardPendingSubagentContextsFor(sessionID)
}

// discardPendingSubagentContextsFor 排空 Runtime 持有的有界邮箱（单一来源 =
// Runtime mailbox）并**丢弃全部内容**：子代理结论经工具结果（tool_result /
// summary / NodeSemanticResult）回传父代理，mailbox 不再作为“注入引擎历史
// + 写入可见会话/transcript”的通道。保留排空是为了让 Runtime 的 mailbox
// 保持有界；任何残余载荷都不进入前端、上下文或持久化存储。
func (service *Service) discardPendingSubagentContextsFor(_ string) {
	_ = service.Deps.Runtime.DrainSubagentContexts()
}

// chatStream 向指定会话引擎提交流式对话（会话路由引擎用 ChatStreamFor，
// 否则回退活跃引擎）。
func (service *Service) chatStream(ctx context.Context, sessionID, input string, onChunk func(string)) (string, error) {
	if routed, ok := contract.RoutedSessionEngine(service.Deps.Engine); ok {
		return routed.ChatStreamFor(sessionID, ctx, input, onChunk)
	}
	return service.Deps.Engine.ChatStream(ctx, input, onChunk)
}

// replaceEngineHistory 会话内替换指定会话引擎历史（会话路由引擎用
// ReplaceHistoryFor，不切活跃；否则回退契约 ReplaceHistory）。
func (service *Service) replaceEngineHistory(sessionID string, history []contract.EngineMessage) error {
	if routed, ok := contract.RoutedSessionEngine(service.Deps.Engine); ok {
		return routed.ReplaceHistoryFor(sessionID, history)
	}
	return service.Deps.Engine.ReplaceHistory(sessionID, history)
}

// engineHistoryFor 返回指定会话引擎历史（只读拷贝）。
func (service *Service) engineHistoryFor(sessionID string) []contract.EngineMessage {
	if routed, ok := contract.RoutedSessionEngine(service.Deps.Engine); ok {
		return routed.HistoryFor(sessionID)
	}
	return service.Deps.Engine.History()
}

// clearEngineHistoryFor 清空指定会话引擎历史（会话路由引擎用 ClearHistoryFor，
// 不切换活跃别名）。不要用 Engine.ClearHistory() 代替：进程级别名指向哪个会话
// 不可预期，可能是另一个正在运行的会话，其 framework Session 锁被 ChatStream
// 全程持有——清空会排在它后面，并在它释放后清掉它的运行历史。
func (service *Service) clearEngineHistoryFor(sessionID string) {
	if routed, ok := contract.RoutedSessionEngine(service.Deps.Engine); ok {
		routed.ClearHistoryFor(sessionID)
		return
	}
	service.Deps.Engine.ClearHistory()
}

// submitConversationFor 在指定（后台）会话提交对话：目标会话运行中则投递
// 到该会话自己的队列，否则在其上下文中后台启动（不切换活跃会话）。
// BeginGracefulShutdown 停止接收新输入，同时允许活跃 chat 及其已排队输入
// 自然完成。

// CancelAllChats 取消全部会话的运行中回合（G0c 关闭超时路径：后台会话同样
// 占用引擎与持久化通道，不能只取消视图会话）。取消后每个 runChat 走正常
// 收尾（逐会话 persist），随后 WaitForIdle 自然收敛。

// 停止面（CancelChat / 急停）的语义与顺序见 application/conversation/stop.go 的
// StopApplication：队列两阶段（第一次 hold、第二次丢弃）与暂停位先落定，再取消
// 本轮；子代理只暂停、不杀；后台作业（bash_bg）不动。以前台工具树为主体的
// 进程树终止仍在 backend/tool/registry。

// StopTurnFor 是急停的唯一入口（GUI/TUI 停止键与 sessiond 宿主 host.interrupt 共用），
// 返回"这次停止是否真的动了什么"。
//
// sessionID 为空 = **当前视图会话**（停止键面对的就是它）；非空 = 指名会话
// （宿主知道自己承载的是哪个会话）。判据与顺序都在 StopApplication；
// 这一层只做会话解析、投影发布与一行读数。
func (service *Service) StopTurnFor(sessionID, requestID string, clearQueue bool) bool {
	if service == nil {
		return false
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		service.ViewMu.RLock()
		sessionID = strings.TrimSpace(service.Core.Snapshot.Session.ID)
		service.ViewMu.RUnlock()
	}
	if sessionID == "" {
		return false
	}
	result, revision := service.components.conversationStop.Stop(sessionID, requestID, clearQueue)
	service.components.conversationQueue.AfterStop(sessionID, revision, result.Outcome)
	if !result.Acted() {
		return false
	}
	runChatDebug("stop session=%s cancelled=%v phase(held=%v dropped=%v pending=%d) children=%d",
		sessionID, result.Cancelled, result.Outcome.Held, result.Outcome.Dropped,
		result.Outcome.Pending, result.Children)
	return true
}
