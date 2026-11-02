package port

// ssh.go —— SSH 用户空间面（owner：`application/session.SSHApplication`；
// 板侧 unit：sshunit）。
//
// 三条方法读写的都是"哪些用户空间被允许"与"这个会话选用了哪个环境"——**不是凭据**
// （C9：账号密钥、SSH 口令/私钥永不出主机、不进协议正文）。跨进程时要下发的是白名单
// 与选择结果，`protocol.SessionSSHInfo` 这个形状里装得下的事实只有这些。
//
// 板侧协议面（plan §1 第 35 行）：`ssh.user_spaces` / `ssh.set`。

import (
	"context"

	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

// SessionSSH 是会话固定环境与放权面。
type SessionSSH interface {
	State(ctx context.Context, sessionID string) (protocol.SessionSSHInfo, error)
	SetAllowed(ctx context.Context, sessionID string, envs []string) (protocol.SessionSSHInfo, error)
	SetEnv(ctx context.Context, sessionID, projectID, env string) (protocol.SessionSSHInfo, error)
}
