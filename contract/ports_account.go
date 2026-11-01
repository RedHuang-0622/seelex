// 账户相关端口：账户窗口、角色默认账户、账户增删改、余额查询。
//
// 为什么单独成文件：`contract/ports.go` 已到行数预算（contract/architecture_test.go 的
// oversizedFileBudget，「要长大先拆」）。这一组端口内聚（都是"改账户/查账户"），
// 与引擎/会话/工具端口无交叉，整块搬出只改位置、不改一行声明。

package contract

import (
	"context"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// AccountWindowStore 把"界面上按账号设的上下文窗口"落到宿主自己的存储里（实现方
// wiring/bootstrap 写数据根 runtime-limits.json 的 account_windows 表，与其他界面改动同层）。
//
// window <= 0 表示**清掉这个账号的覆盖**（回落到 seelex.yaml 的全局
// limits.context_window），不是"设成 0"。
type AccountWindowStore interface {
	SaveAccountWindow(name string, window int) error
}

// AccountWindowPort 是「每账号上下文窗口」的**窄可选**能力面：宿主（seelebridge
// Runtime）装了它，application 才能把界面设的值立刻推给运行时；没装的 fake/harness
// 不会因此长出一堆空方法——那种宿主上调这个能力会得到一句明确错误，而不是静默无效。
//
// 判定与取值都在运行时里（优先级：账号级 > seelex.yaml 全局 > 账号档），这里只透传。
type AccountWindowPort interface {
	// SetAccountWindow 改一个账号的窗口覆盖（window <= 0 = 清掉这一格）。
	SetAccountWindow(name string, window int)
	// AccountWindowFor 返回该账号生效的窗口（token）。
	AccountWindowFor(name string) int
}

// AccountRoleSelectionPort 是「角色默认账号」的运行时写面：角色配置保存成功后，
// 账号路由立即按角色固定到该账号，不需要重启。
type AccountRoleSelectionPort interface {
	SetRoleAccount(role, account string) error
}

// AccountAdminPort 是角色卡下账户增删改查的宿主能力面。
//
// 为什么是可选端口而不是 Dependencies 的必填字段：添加账号要同时做两件宿主侧的事
// ——**写账号档**（文件路径与 YAML 形状是宿主的方向）与**热注册进运行时**（新账号
// 不重启就能承流）。这两件的实现都在装配根，应用层只负责把界面输入原样递过去。
// 没装这个端口的 fake/harness 会得到一句明确错误（"宿主未提供账号管理能力"），
// 而不是看起来成功、实际什么都没发生。
type AccountAdminPort interface {
	// AddAccount 写入一条新账号并返回生效回执（含推导出来的账号名）。
	AddAccount(draft dto.AccountDraft) (dto.AccountAddResult, error)
	// AccountDetails 读取一个账号的非秘密配置（密钥只报告是否存在）。
	AccountDetails(name string) (dto.AccountDetails, error)
	// UpdateAccount 原位更新账号；APIKey 留空保留原密钥。
	UpdateAccount(update dto.AccountUpdate) (dto.AccountDetails, error)
	// DeleteAccount 删除账号并返回被删条目的非秘密回执。
	DeleteAccount(name string) (dto.AccountDetails, error)
}

// AccountBalancePort 是「查一个账号的余额」的**窄可选**能力面。
//
// 余额是账号凭据的属性：只有宿主（Runtime）手里有 AccountSpec 与 api_key，所以
// 探测在账号域完成（backend/engine/account），应用层只拿到读数或一条可展示错误。
// 未装配该能力的宿主上调它会得到明确错误（同 AccountWindowPort 的口径）。
type AccountBalancePort interface {
	// AccountBalance 查询指定账号此刻的余额。
	AccountBalance(ctx context.Context, name string) (dto.AccountBalance, error)
}
