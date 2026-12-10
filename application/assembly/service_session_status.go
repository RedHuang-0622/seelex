package assembly

import (
	"log"

	"github.com/RedHuang-0622/seelex/contract/protocol"
)

// SessionStatusPorts 是**逐会话展示状态事实**（未读 / 模型原因失败）的注入面。
//
// 为什么是"函数组"而不是接口：账本的实现（`store/sessionstatus`）有自己的读形状
// （`Get → Record`），应用层不得 import store（边界），也不该为了对上形状在生产侧
// 再包一层适配器（AGENTS §8：能结构满足就不写适配器）。这里由**组合根**把实现
// 折成五个动作注入——注入点即判据的装配点，装配后本层不再出现任何"哪种实现"的分支。
//
// 字段缺省即能力缺省（不报错）：`NoteChat`/`MarkViewed`/`Forget` 为 nil 时目录行
// 不带 unread/failure_kind，状态点退化为只按 `status` 上色；`Flush` 为 nil 时不落盘。
type SessionStatusPorts struct {
	// NoteChat 报告一次会话聊天态观察，返回账本是否因此改变。
	NoteChat func(sessionID string, running, active bool, failureKind string) bool
	// MarkViewed 清未读（打开会话）；**不清** failureKind。
	MarkViewed func(sessionID string) bool
	// Forget 删除一格（会话被删）。
	Forget func(sessionID string) bool
	// Flush 串行落表（单写者，一次一格）。
	Flush func() error
	// Facts 读一格：未读、失败分类、是否存在。
	Facts func(sessionID string) (unread bool, failureKind string, ok bool)
	// ModelFailureKind 把一次回合终态错误归到"模型原因"分类（空 = 不是模型原因）。
	// 判据只此一份、由组合根合并注入（provider 词表在 contract，账号资格词表在
	// backend/engine/account；应用层不 import backend）。nil = 不判定（永不打红点）。
	ModelFailureKind func(error) string
}

func (service *Service) sessionStatusPorts() SessionStatusPorts {
	if service == nil {
		return SessionStatusPorts{}
	}
	return service.components.sessionStatus
}

// sessionStatusFacts 读一条账本记录（未装配则 ok=false）。
func (service *Service) sessionStatusFacts(sessionID string) (bool, string, bool) {
	read := service.sessionStatusPorts().Facts
	if read == nil || sessionID == "" {
		return false, "", false
	}
	return read(sessionID)
}

// enrichSessionStatusFacts 把未读 / 模型原因失败投影到目录行上。
//
// 位置：目录行富化的**最后一层装饰**（`EnrichDirectoryRowsLocked` 之后），两个
// `EnrichRows` 闭包共用这一份实现——不在 viewstate 里再写一次投影，也不在两个
// 闭包里各写一遍。
func (service *Service) enrichSessionStatusFacts(rows []model.SessionInfo) []model.SessionInfo {
	if len(rows) == 0 {
		return rows
	}
	ports := service.sessionStatusPorts()
	if ports.Facts == nil {
		return rows
	}
	for index := range rows {
		unread, failureKind, ok := ports.Facts(rows[index].ID)
		if !ok {
			continue
		}
		rows[index].Unread = unread
		rows[index].FailureKind = failureKind
	}
	return rows
}

// syncSessionStatus 把一次权威 ChatState 观察对齐到账本（或上报给 hub 托管的账本）。
//
// 调用点：`publishChatStateFor`（每一次 chat 状态变化之后、**锁外**）——回合开始
// （用户重试/又发一条 → 红点立刻消失）与回合终态（后台会话跑完 → 未读；模型原因
// 失败 → 红点）都从这里进入状态事实通道，不新增第二个观察点。
//
// 落盘归属装配注入：F4 起生产 sessiond 的端口是"上报观察"（hub 是唯一写者），
// `Flush` 只在账本就在本进程的装配（单进程测试/旧嵌入）里非 nil。
//
// 分类只认 `chat.Error` 的文本：它就是本次回合终态错误 `turnErr.Error()` 的原样
// 投影，而 `ClassifyProviderFailure` 本身就是文本判据——在这里再拿一次原始 error
// 需要把 `turnErr` 穿过三层收尾对象，收益为零、耦合更大。
func (service *Service) syncSessionStatus(sessionID string, chat model.ChatState) {
	ports := service.sessionStatusPorts()
	if ports.NoteChat == nil || sessionID == "" {
		return
	}
	failureKind := ""
	if !chat.Running && chat.Error != "" && ports.ModelFailureKind != nil {
		failureKind = ports.ModelFailureKind(visibleError(chat.Error))
	}
	changed := ports.NoteChat(sessionID, chat.Running, service.isViewSession(sessionID), failureKind)
	if !changed {
		return
	}
	if ports.Flush != nil {
		if err := ports.Flush(); err != nil {
			log.Printf("[session-status] flush failed session=%s: %v", sessionID, err)
		}
	}
	// 目录刷新不在这里发：`publishChatStateFor` 收尾已经对后台会话发过 sessions.changed，
	// 同一次观察只该有一条唤醒（本函数在它之前返回，正好由它兜住）。
}

// markSessionStatusViewed 清该会话的未读标记（用户打开会话）。
func (service *Service) markSessionStatusViewed(sessionID string) {
	ports := service.sessionStatusPorts()
	if ports.MarkViewed == nil || sessionID == "" {
		return
	}
	if !ports.MarkViewed(sessionID) {
		return
	}
	if ports.Flush != nil {
		if err := ports.Flush(); err != nil {
			log.Printf("[session-status] flush viewed failed session=%s: %v", sessionID, err)
		}
	}
	service.publishSessionStateChanged(sessionID)
}

// forgetSessionStatus 在会话被删除时清掉它那一格（用户裁决：删除即清红点/绿点）。
func (service *Service) forgetSessionStatus(sessionID string) {
	ports := service.sessionStatusPorts()
	if ports.Forget == nil || sessionID == "" {
		return
	}
	if !ports.Forget(sessionID) {
		return
	}
	if ports.Flush != nil {
		if err := ports.Flush(); err != nil {
			log.Printf("[session-status] flush forget failed session=%s: %v", sessionID, err)
		}
	}
}

// isViewSession 报告某会话是不是当前视图会话（读锁自持，调用点必须在锁外）。
func (service *Service) isViewSession(sessionID string) bool {
	if service == nil {
		return false
	}
	service.ViewMu.RLock()
	defer service.ViewMu.RUnlock()
	return sessionID != "" && sessionID == service.Core.Snapshot.Session.ID
}

// visibleError 是 string → error 的最小适配（只承载分类器需要的文本）。
type visibleError string

func (err visibleError) Error() string { return string(err) }
