package sessiondapp

// session_status_ports.go 装配**逐会话展示状态事实**（未读 / 模型原因失败）：
// 持久账本（store/sessionstatus）+ 唯一的"模型原因失败"合并判据。
//
// 为什么放在组合根：这是唯一同时允许 import `contract`（provider 失败词表）与
// `backend/engine/account`（账号资格词表）的地方。应用层不 import backend，所以
// 两份词表的**合并**只能在这里发生——判据本身仍各只有一份实现，这里只做连接。

import (
	"log"
	"path/filepath"

	"github.com/RedHuang-0622/seelex/application/assembly"
	"github.com/RedHuang-0622/seelex/backend/engine/account"
	"github.com/RedHuang-0622/seelex/contract"
	sessionstatus "github.com/RedHuang-0622/seelex/store/sessionstatus"
)

// sessionStatusFileName 是全局账本的文件名（与 scheduled-tasks.jsonl 同级：
// 跨项目的观察面事实，不按项目分区）。
const sessionStatusFileName = "session-status.jsonl"

// NewSessionStatusPorts 装配展示状态事实的注入面。
//
// storePath 为空 = 纯内存模式（不落盘）：未读/失败事实只在本次进程内有效，
// 目录行照常带上它们——不因为没有存储目录就假装没有这些事实。
func NewSessionStatusPorts(storePath string) assembly.SessionStatusPorts {
	path := ""
	if storePath != "" {
		path = filepath.Join(storePath, sessionStatusFileName)
	}
	table := sessionstatus.NewTable(path)
	if err := table.Load(); err != nil {
		// 读不回来不是致命错误：账本从空开始（未读/失败事实退化），会话本体不受影响。
		log.Printf("[session-status] load %s failed: %v", path, err)
	}
	return assembly.SessionStatusPorts{
		NoteChat:   table.NoteChat,
		MarkViewed: table.MarkViewed,
		Forget:     table.Forget,
		Flush:      table.Flush,
		Facts: func(sessionID string) (bool, string, bool) {
			record, ok := table.Get(sessionID)
			if !ok {
				return false, "", false
			}
			return record.Unread, record.FailureKind, true
		},
		ModelFailureKind: ModelFailureKind,
	}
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
