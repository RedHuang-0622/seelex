package hubapp

// session_status_ledger.go —— 展示状态事实账本的**唯一装配点**（F4）。
//
// 数据根 + 文件名只在装配处拼一次：`<store>/session-status.jsonl`（与
// scheduled-tasks.jsonl 同级，跨项目的观察面事实）。hub 是这个文件的**唯一写者**：
// - 启动时 `Load` 读回未读/失败事实（跨重启存活）；
// - 宿主上报 `session.status*` 时由 server 调账本方法，串行 `Flush`；
// - 关闭时 server 再 `Flush` 一次（待落表失败保留到下次）。
//
// sessiond 不再装配本账本（AGENTS §8：同一件事不许有第二份写者）。

import (
	"io"
	"path/filepath"
	"strings"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	sessionstatus "github.com/RedHuang-0622/seelex/store/sessionstatus"
)

// 编译期断言：账本实现满足板侧端口（端口与 store 方法签名漂移会在这里红）。
var _ apphub.SessionStatusLedger = (*sessionstatus.Table)(nil)

// newSessionStatusLedger 装配账本并读回磁盘事实。
//
// storePath 为空 = 还没有数据根（纯测试/诊断装配）：纯内存账本，事实只在本进程
// 有效——不因为没有存储目录就假装没有这些事实。
func newSessionStatusLedger(storePath string, out io.Writer) *sessionstatus.Table {
	path := ""
	if trimmed := strings.TrimSpace(storePath); trimmed != "" {
		path = filepath.Join(trimmed, sessionstatus.FileName)
	}
	table := sessionstatus.NewTable(path)
	if err := table.Load(); err != nil {
		// 读不回来不是致命错误：账本从空开始（未读/失败事实退化），会话本体不受影响。
		if out != nil {
			_, _ = io.WriteString(out, "hub: session status ledger load failed ("+path+"): "+err.Error()+"\n")
		}
	}
	return table
}
