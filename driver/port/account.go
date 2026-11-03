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
