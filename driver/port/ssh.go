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

// —— 线上现状（wi-m4-rest-faces 记账，台账 = `driver/hubclient/rest_faces.go` 的 `SessionSSH` 一格）——
//
// 三处对照：端口在此（3 方法）；板侧 `methodHandlers` 里没有 `ssh.*`、契约里也没有
// → **mono 专有、待 W4**（受限搬：凭据永不出主机，`test/driver_ports_grade_test.go` 记
// `portNextBatch`）。plan §3 留的线上形状是 `ssh.{user_spaces,set}`——3 格 → 2 条：
// `State` 归 user_spaces 读，`SetAllowed` / `SetEnv` 归 set 写。
//
// 一处必须说清的数字：plan §1 #35 的"方法"列记 **6**，本端口实际是 **3**——以代码为准
// （那张表自己已承认四处"方法"列与代码不符，逐方法台账在 `w1-contract-census.md`）。
// 判据见 `test/driver_rest_faces_test.go`（同一套五件事）。
