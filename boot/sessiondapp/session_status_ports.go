package sessiondapp

// session_status_ports.go 装配**逐会话展示状态事实**（未读 / 模型原因失败）的
// **上报面**（F4）。
//
// 所有权（2026-12-10 用户裁决 + F4）：事实的判据与账本只允许一份，owner 是 hub；
// sessiond 只是**观察者**——它知道权威 ChatState（running / error）与"此刻是不是
// 视图会话"，于是把观察上报给板。板消费后更新唯一账本、串行落盘、广播目录变化。
//
// 为什么不再在 sessiond 落盘：每个 sessiond 进程各开一份账本写同一个 JSONL，
// 等于"同一件事有 N 份写者"（AGENTS §8）。F4 起 `store/sessionstatus` 只由
// `boot/hubapp` 装配；本文件只剩"观察到什么就说什么"。
//
// 为什么"模型原因失败"的分类仍在这里：这是唯一同时允许 import `contract`（provider
// 失败词表）与 `backend/engine/account`（账号资格词表）的组合根。应用层不 import
// backend，所以两份词表的**合并**只能在这里发生——判据本身仍各只有一份实现。

import (
	"errors"
	"log"

	"github.com/RedHuang-0622/seelex/application/assembly"
	"github.com/RedHuang-0622/seelex/backend/engine/account"
	"github.com/RedHuang-0622/seelex/contract"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// sessionFactPublisher 是把观察送到板的窄面（`*LiveBridge` 实现）。
//
// 单独成接口而不是直接收 `*LiveBridge`：装配期 `InitialSessionOptions.LiveEvents`
// 是 `contract.LiveEventPublisher`，这里按能力窄化；测试也能用假实现验证"报了
// 哪些 kind、载荷里有什么"。
type sessionFactPublisher interface {
	PublishSessionFact(kind, sessionID string, payload any) error
}

// NewSessionStatusPorts 装配状态事实的上报面。
//
// publisher 为空 = 没有宿主通道（纯测试/旧装配）：所有写面是 nil，应用层退回
// "没有状态事实"的缺省行为（不落盘、不伪造）。
func NewSessionStatusPorts(publisher sessionFactPublisher) assembly.SessionStatusPorts {
	ports := assembly.SessionStatusPorts{ModelFailureKind: ModelFailureKind}
	if publisher == nil {
		return ports
	}
	publish := func(kind, sessionID string, payload any) bool {
		if err := publisher.PublishSessionFact(kind, sessionID, payload); err != nil {
			// 装配早期（host.register 之前）桥还没绑定：这是正常时序，不是故障。
			// 那几次观察没有板可收，下一次 ChatState 发布会带上完整事实；不打日志。
			if errors.Is(err, ErrLiveBridgeUnbound) {
				return true
			}
			// 其余上报失败是可选事实的降级：出声即可，下一次观察会重新带上完整事实。
			log.Printf("[session-status] 上报 %s session=%s 失败: %v", kind, sessionID, err)
			return false
		}
		return true
	}
	ports.NoteChat = func(sessionID string, running, active bool, failureKind string) bool {
		return publish(contracthub.HostEventSessionStatus, sessionID, contracthub.SessionStatusObservation{
			Running: running, Active: active, FailureKind: failureKind,
		})
	}
	ports.MarkViewed = func(sessionID string) bool {
		return publish(contracthub.HostEventSessionViewed, sessionID, struct{}{})
	}
	ports.Forget = func(sessionID string) bool {
		return publish(contracthub.HostEventSessionForget, sessionID, struct{}{})
	}
	return ports
}

// ModelFailureKind 把一次回合终态错误归到"模型原因"分类（空 = 不是模型原因）。
//
// 判据 = 两份既有词表的并集，**不新增第三份**：
//   - 账号资格（`quota_exhausted` / `auth_rejected`）：额度耗尽（402/欠费/余额不足）、
//     凭据被拒（401/invalid api key）——换账号才有意义，属于"模型侧挂了"；
//   - provider 传输（`server_unavailable` / `timeout` / `context_exhausted` /
//     `invalid_history`）：上游宕机、超时、窗口溢出、记录不合法。
//
// `context_exhausted` 也算（2026-12-10 用户裁决）：窗口满了会自动压缩，走到这里说明
// 压缩也没兜住——极端情况的兜底，红点比"静默失败"诚实。
func ModelFailureKind(err error) string {
	if err == nil {
		return ""
	}
	if kind := account.ClassifyFailure(err); kind != account.FailureNone {
		return string(kind)
	}
	return string(contract.ClassifyProviderFailure(err))
}
