package gui

import (
	"errors"
	"fmt"
	"strings"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

func (bridge *Bridge) SelectAccount(name string) error {
	return bridge.deps.Accounts.SelectAccount(bridge.requestContext(), name)
}

// SetAccountWindow 改一个账号的上下文窗口（设置 → 账号）。window <= 0 = 清掉该账号
// 的覆盖（回落到 config/seelex.yaml 的 limits.context_window）。
//
// 返回值是**真正生效**的窗口：前端采纳它，不假定请求值生效（与 SetSessionReleaseWindow
// 同一条口径——后端可能归一化/拒绝，界面显示的必须是生效的那个）。
func (bridge *Bridge) SetAccountWindow(name string, window int) (int, error) {
	return bridge.deps.Accounts.SetAccountWindow(bridge.requestContext(), name, window)
}

// AccountWindowPresets 返回界面挡位（token，升序）——**后端下发**，前端不自己写死
// 一份（与权限档位、effort 档位同一条口径：档位表只有一处，改它不用改两处）。
func (bridge *Bridge) AccountWindowPresets() []int {
	return dto.AccountWindowPresets()
}

// AccountRoles 返回角色卡下账户新增/编辑的角色词表。
//
// 与 AccountWindowPresets 同一姿势：**后端下发**，前端不写死一份。
func (bridge *Bridge) AccountRoles() []string {
	return dto.AccountRoleVocabulary()
}

// AddAccount 在角色卡下新增账号：写账号档 + 热注册进运行时。
//
// 返回**生效的账号名**（`agent-2` 这种由账号档位置推导的名字）——界面必须采纳它，
// 因为下一步"选中它/改窗口/查余额"都按名字打；自己猜下一个序号会在并发添加或
// 账号档被人手改过时错位。
//
// 错误语义：校验或落盘失败 ⇒ 什么都没变；已落盘但热注册失败 ⇒ 错误里会写明
// "重启后生效"，此时账号档确实改了（界面不要报成"添加失败"让用户重复加）。
func (bridge *Bridge) AddAccount(draft dto.AccountDraft) (dto.AccountAddResult, error) {
	return bridge.deps.Accounts.AddAccount(bridge.requestContext(), draft)
}

// AccountDetails 读取编辑账户窗口需要的非秘密字段（密钥永不回传）。
func (bridge *Bridge) AccountDetails(name string) (dto.AccountDetails, error) {
	return bridge.deps.Accounts.AccountDetails(bridge.requestContext(), strings.TrimSpace(name))
}

// UpdateAccount 原位更新账户；api_key 留空保留原密钥。
func (bridge *Bridge) UpdateAccount(update dto.AccountUpdate) (dto.AccountDetails, error) {
	return bridge.deps.Accounts.UpdateAccount(bridge.requestContext(), update)
}

// DeleteAccount 删除账户并返回被删条目的非秘密回执。
func (bridge *Bridge) DeleteAccount(name string) (dto.AccountDetails, error) {
	return bridge.deps.Accounts.DeleteAccount(bridge.requestContext(), strings.TrimSpace(name))
}

// AccountBalance 查一个账号此刻的余额（角色卡账户行）。
//
// 余额是**快照**：不进快照、不缓存，点一次查一次（供应商侧一次账单请求，读的是
// 当下真实值）。供应商没有余额接口时返回一句可展示的原话（ErrBalanceUnsupported
// 的措辞），而不是猜一个 URL。
func (bridge *Bridge) AccountBalance(name string) (dto.AccountBalance, error) {
	return bridge.deps.Accounts.AccountBalance(bridge.requestContext(), name)
}

func (bridge *Bridge) SwitchPlugin(name string) error {
	return bridge.deps.Switches.SwitchPlugin(bridge.requestContext(), name)
}

// SetFullAccess 切换全权模式并返回**真正生效的值**：前端据此渲染开关，
// 不再取反本地旧状态（旧状态滞后时取反会把"开启"点成"关闭"）。
//
// D21：档位要写盘，失败时这里返回 error，前端不再把"没生效"画成"关掉了"。
func (bridge *Bridge) SetFullAccess(on bool) (bool, error) {
	return bridge.deps.Switches.SetFullAccess(bridge.requestContext(), on)
}

// SetPermissionTier 切换视图会话的权限档位（manual/edit/auto/full）并返回**真正
// 生效的档位**：前端据此渲染当前档，不再猜方向。未识别的档位 id 报错（前端展示
// 后端错误，不静默改档）。会话级归属（G4）：只影响当前视图会话。
func (bridge *Bridge) SetPermissionTier(tier string) (string, error) {
	return bridge.deps.Switches.SetPermissionTier(bridge.requestContext(), tier)
}

// PermissionVector 读当前视图会话自持角色的**生效**权限向量：登记优先，缺失按五级
// 链路解析（user_allow > agent_dispatch > session_default > global_default）。
//
// 返回的是解析结果（允许的标签，规范组序），不含 `!` 否定项——否定项是层内表达，
// 不是"当前能力"。错误如实返回（未装配登记能力 = 显式错误，前端因此标"未生效"而
// 不是把空向量画成"什么都没开"）。
func (bridge *Bridge) PermissionVector() ([]string, error) {
	sessionID := bridge.viewSnapshot().Session.ID
	return bridge.deps.RoleSettings.RolePermissionVector(bridge.requestContext(), sessionID, sessionSelfRole)
}

// PermissionRoles 列出权限面板的「按角色」行：角色名 + 名下账号 + 该角色的默认向量。
//
// 角色名取自**账号名前缀**（agent-1 → agent），判据与 internal/dto.AccountRoleFromName
// 同一条：界面上的角色就是 accounts.yaml 里 roles.* 的那几个词，不另造一套名字，
// 否则"面板上的角色"与"配置里的角色"会成为两份对不上的事实。
//
// 一次调用读回全部角色（面板打开时只要一次往返），每行的向量都带 explicit：
// explicit=false 表示这个角色没定过默认，此时 Vector 是链路解析结果（只读预览）。
func (bridge *Bridge) PermissionRoles() ([]dto.PermissionRoleInfo, error) {
	snapshot := bridge.viewSnapshot()
	order, groups := permissionRoleGroups(snapshot.Runtime.Accounts)
	out := make([]dto.PermissionRoleInfo, 0, len(order))
	for _, role := range order {
		info, err := permissionRoleInfoFor(bridge.requestContext(), bridge.deps.RoleSettings, snapshot.Session.ID, role, groups[role])
		if err != nil {
			return nil, err
		}
		out = append(out, info)
	}
	return out, nil
}

// RoleDefaultVector 读一个角色的默认向量（explicit=false 时 Vector 是链路解析结果）。
func (bridge *Bridge) RoleDefaultVector(role string) (dto.PermissionRoleInfo, error) {
	role = strings.TrimSpace(role)
	if role == "" {
		return dto.PermissionRoleInfo{}, errors.New("permission roles: role must not be empty")
	}
	snapshot := bridge.viewSnapshot()
	_, groups := permissionRoleGroups(snapshot.Runtime.Accounts)
	return permissionRoleInfoFor(bridge.requestContext(), bridge.deps.RoleSettings, snapshot.Session.ID, role, groups[role])
}

// SetRoleDefaultVector 写一个角色的默认向量，并返回**落盘后读回**的那一行。
//
// 与 SetPermissionVector 同一条口径：前端采纳返回值，不假定请求值生效——写进去的
// 是"默认"，而生效值还要和三态规整（`!tag`、重复项）对一遍。
func (bridge *Bridge) SetRoleDefaultVector(role string, tags []string) (dto.PermissionRoleInfo, error) {
	role = strings.TrimSpace(role)
	if role == "" {
		return dto.PermissionRoleInfo{}, errors.New("permission roles: role must not be empty")
	}
	sessionID := bridge.viewSnapshot().Session.ID
	if err := bridge.deps.RoleSettings.SetRoleDefaultVector(bridge.requestContext(), sessionID, role, tags); err != nil {
		return dto.PermissionRoleInfo{}, err
	}
	snapshot := bridge.viewSnapshot()
	_, groups := permissionRoleGroups(snapshot.Runtime.Accounts)
	return permissionRoleInfoFor(bridge.requestContext(), bridge.deps.RoleSettings, sessionID, role, groups[role])
}

// SetRoleAccount 设置某个角色优先使用的账号，并返回落盘后读回的整行。
// 账号必须来自同名角色组；跨角色账号会让下一次回合使用错误凭据。
func (bridge *Bridge) SetRoleAccount(role, account string) (dto.PermissionRoleInfo, error) {
	role, account = strings.TrimSpace(role), strings.TrimSpace(account)
	if role == "" || account == "" {
		return dto.PermissionRoleInfo{}, errors.New("permission roles: role and account are required")
	}
	snapshot := bridge.viewSnapshot()
	_, groups := permissionRoleGroups(snapshot.Runtime.Accounts)
	valid := false
	for _, candidate := range groups[role] {
		if candidate.Name == account {
			valid = true
			break
		}
	}
	if !valid {
		return dto.PermissionRoleInfo{}, fmt.Errorf("permission roles: account %q does not belong to role %q", account, role)
	}
	if err := bridge.deps.RoleSettings.SetRoleAccount(bridge.requestContext(), snapshot.Session.ID, role, account); err != nil {
		return dto.PermissionRoleInfo{}, err
	}
	return permissionRoleInfoFor(bridge.requestContext(), bridge.deps.RoleSettings, snapshot.Session.ID, role, groups[role])
}

// SetRoleInheritance 切换 subagent / teammate 是否继承 mainagent 的默认权限。
func (bridge *Bridge) SetRoleInheritance(role string, inherit bool) (dto.PermissionRoleInfo, error) {
	role = strings.TrimSpace(role)
	snapshot := bridge.viewSnapshot()
	if err := bridge.deps.RoleSettings.SetRoleInheritMainAgent(bridge.requestContext(), snapshot.Session.ID, role, inherit); err != nil {
		return dto.PermissionRoleInfo{}, err
	}
	_, groups := permissionRoleGroups(snapshot.Runtime.Accounts)
	return permissionRoleInfoFor(bridge.requestContext(), bridge.deps.RoleSettings, snapshot.Session.ID, role, groups[role])
}

// SetRoleSSHUserSpaces 写角色在远端项目根之外的路径允许范围。
func (bridge *Bridge) SetRoleSSHUserSpaces(role string, paths []string) (dto.PermissionRoleInfo, error) {
	role = strings.TrimSpace(role)
	snapshot := bridge.viewSnapshot()
	if err := bridge.deps.RoleSettings.SetRoleSSHUserSpaces(bridge.requestContext(), snapshot.Session.ID, role, paths); err != nil {
		return dto.PermissionRoleInfo{}, err
	}
	_, groups := permissionRoleGroups(snapshot.Runtime.Accounts)
	return permissionRoleInfoFor(bridge.requestContext(), bridge.deps.RoleSettings, snapshot.Session.ID, role, groups[role])
}

// SetRoleSessionSSHUserSpaces 写当前会话中单个 agent role 的 SSH 路径覆盖。
func (bridge *Bridge) SetRoleSessionSSHUserSpaces(role string, paths []string) (dto.PermissionRoleInfo, error) {
	role = strings.TrimSpace(role)
	snapshot := bridge.viewSnapshot()
	if err := bridge.deps.RoleSettings.SetRoleSessionSSHUserSpaces(bridge.requestContext(), snapshot.Session.ID, role, paths); err != nil {
		return dto.PermissionRoleInfo{}, err
	}
	_, groups := permissionRoleGroups(snapshot.Runtime.Accounts)
	return permissionRoleInfoFor(bridge.requestContext(), bridge.deps.RoleSettings, snapshot.Session.ID, role, groups[role])
}

// SetRoleSessionPermission 写本会话里某个 agent role 的显式权限覆盖。
// 它只影响当前会话，不改变角色的跨会话默认。
func (bridge *Bridge) SetRoleSessionPermission(role string, tags []string) (dto.PermissionRoleInfo, error) {
	role = strings.TrimSpace(role)
	snapshot := bridge.viewSnapshot()
	if err := bridge.deps.RoleSettings.SetRolePermissionVector(bridge.requestContext(), snapshot.Session.ID, role, tags); err != nil {
		return dto.PermissionRoleInfo{}, err
	}
	_, groups := permissionRoleGroups(snapshot.Runtime.Accounts)
	return permissionRoleInfoFor(bridge.requestContext(), bridge.deps.RoleSettings, snapshot.Session.ID, role, groups[role])
}

// SetPermissionVector 提交当前视图会话自持角色的**整组**权限标签（不是增删单格：
// 一次写入 = 一次完整状态，后端不用猜这次是加还是减），并返回落盘后的生效向量。
//
// 返回值是**真正生效**的那个（规整后的），前端采纳它而不是假定请求值生效——与
// SetPermissionTier / SetSessionReleaseWindow 同一条口径。
func (bridge *Bridge) SetPermissionVector(tags []string) ([]string, error) {
	sessionID := bridge.viewSnapshot().Session.ID
	if err := bridge.deps.RoleSettings.SetRolePermissionVector(bridge.requestContext(), sessionID, sessionSelfRole, tags); err != nil {
		return nil, err
	}
	return bridge.deps.RoleSettings.RolePermissionVector(bridge.requestContext(), sessionID, sessionSelfRole)
}

// SetDefaultPlugin 设"这个会话默认装载的 plugin"。
//
// 诚实边界（不假装写成）：默认 plugin 的**持久化落点今天还不存在**——角色设置存储
// 只承载权限向量；进程启动恒激活 "default"（wiring/bootstrap.ActivateDefaultPlugin）。
// 因此这里显式报出缺落点，而不是把它实现成"现在就切一次 plugin"：SwitchPlugin 会
// 重建提示栈并清空当前对话（且运行中会话直接拒绝），那是另一件事，共用入口等于让
// 用户在设置弹窗里意外丢历史。落点补齐后本方法改为写配置即可，语义不变。
func (bridge *Bridge) SetDefaultPlugin(name string) error {
	if strings.TrimSpace(name) == "" {
		return errors.New("默认 plugin 名不能为空")
	}
	return errors.New("默认 plugin 还没有持久化落点：角色设置存储今天只承载权限向量；" +
		"要立刻切换请用 SwitchPlugin（会重建提示栈并清空当前对话）")
}
