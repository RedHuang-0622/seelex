package port

// account.go —— 号池面（owner：`application/admin` 的 AccountApplication；板侧 unit：accountunit）。
//
// 七个动作都是"用户对账号的显式决定"：选中、改上下文窗口、增改删、读非秘密字段、
// 查一次余额。校验、落盘与热注册判据都在 owner 里，端口只声明形状。
//
// **凭据永不出主机**（C9）：端口上的每个返回类型都是 `contract/dto` 的非秘密投影，
// 没有一格能装下密钥；要下发到别处时只给 `AccountInfo` 级别的字段。
//
// 形状来源：`gui/dependencies.go` 的同名接口（D2 lift & shift：契约从既有签名抄，
// 不重新设计）。改造只有一处——把 `application.*` 换回它在 `contract/dto` 的真身
// （两者本来就是同一个类型：`application.AccountDraft = dto.AccountDraft`）。

import (
	"context"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// Accounts 是账号管理面（唯一 owner：`application/admin` 的 AccountApplication）。
//
// 七个动作都是"用户对账号的显式决定"：选中、改上下文窗口、增改删、读非秘密字段、
// 查一次余额。校验、落盘与热注册判据都在 owner 内，端口只做参数归一与转发。
type Accounts interface {
	AddAccount(ctx context.Context, draft dto.AccountDraft) (dto.AccountAddResult, error)
	AccountDetails(ctx context.Context, name string) (dto.AccountDetails, error)
	UpdateAccount(ctx context.Context, update dto.AccountUpdate) (dto.AccountDetails, error)
	DeleteAccount(ctx context.Context, name string) (dto.AccountDetails, error)
	AccountBalance(ctx context.Context, name string) (dto.AccountBalance, error)
	SelectAccount(ctx context.Context, name string) error
	SetAccountWindow(ctx context.Context, name string, window int) (int, error)
}

// —— 线上现状（wi-m4-rest-faces 记账，台账 = `driver/hubclient/rest_faces.go` 的 `Accounts` 一格）——
//
// 三处对照：端口在此（7 方法）；板侧 `application/hub/server/methods.go` 的 `methodHandlers`
// 里没有任何 `account.*` 条目；契约里也没有（`contract/hub` 的方法表一字未动，ProtoVersion 仍是 8）
// → **mono 专有、待 W4**，`test/driver_ports_grade_test.go` 对本格的定性是 `portNextBatch`。
//
// 为什么记账而不是现在就接：本批口径是不新增协议方法（C3），且这一面是**受限搬**——
// 凭据永不出主机（C9），线上只能装 `dto` 的非秘密投影，形状要跟板侧的权限档与审计一起定。
// 判据：`test/driver_rest_faces_test.go` 逐格钉五件事（端口方法数与台账对账、契约无此方法、
// 客户端本地就拒、板子 `hello.implemented` 无、原始帧被 `UNKNOWN_METHOD` 拒且连接不死）。
