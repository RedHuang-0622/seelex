package gui

// Deprecated: 判定已切到 defaultpolicy（权限 v2 S2；S3 删除本层的判定参与面）。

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

// ReloadPlugins 重扫插件根并事务式应用差异（「插件 Skill」页刷新键的落点）：
// 与 agent 的 plugins_reload 工具同一实现，不改当前激活插件；前端拿到 nil 后
// 再拉一次快照，插件清单与来源读数就是磁盘事实。
func (bridge *Bridge) ReloadPlugins() error {
	return bridge.deps.Switches.ReloadPlugins(bridge.requestContext())
}

// ReadPluginDocument 按需读取指定插件的 plugin.md、README.md 或随包 Skill 的 SKILL.md。
func (bridge *Bridge) ReadPluginDocument(pluginName, kind, skillName string) (dto.PluginDocument, error) {
	return bridge.deps.Switches.ReadPluginDocument(
		bridge.requestContext(),
		strings.TrimSpace(pluginName),
		strings.TrimSpace(kind),
		strings.TrimSpace(skillName),
	)
}

// SetFullAccess 切换全权模式并返回**真正生效的值**：前端据此渲染开关，
// 不再取反本地旧状态（旧状态滞后时取反会把"开启"点成"关闭"）。
//
// D21：档位要写盘，失败时这里返回 error，前端不再把"没生效"画成"关掉了"。
func (bridge *Bridge) SetFullAccess(on bool) (bool, error) {
	return bridge.deps.Switches.SetFullAccess(bridge.requestContext(), on)
}

// SetPermissionProfile 切换视图会话的权限模式（confirm / auto_high / plan / full，
// 旧档位值会被折算）并返回**真正生效的模式**：前端据此渲染当前模式，不再猜方向。
// 未识别的值报错（前端展示后端错误，不静默改模式）。会话级归属（G4）：只影响当前
// 视图会话。
func (bridge *Bridge) SetPermissionProfile(profile string) (string, error) {
	return bridge.deps.Switches.SetPermissionProfile(bridge.requestContext(), profile)
}

// SetAllowDesktop 切换视图会话的「允许操作电脑」收窄开关并返回**真正生效的值**。
//
// 它不是第五个模式：关掉时宿主在 Judge 之外把 Desktop 效果的调用直接拒绝
// （ModeFull + 关闭 = "除电脑操作外全通"）。
func (bridge *Bridge) SetAllowDesktop(on bool) (bool, error) {
	return bridge.deps.Switches.SetAllowDesktop(bridge.requestContext(), on)
}

// SetAllowNet 切换视图会话的「允许联网」开关并返回**真正生效的值**。
//
// 它不是第五个模式：开关只决定 workspace_write 档的沙箱效果表是否含 Net
// （上游 defaultpolicy 是唯一效果表）。plan 档永不可联网、full 档恒可联网——
// 这两档开关没有实际作用，界面如实说明即可。
func (bridge *Bridge) SetAllowNet(on bool) (bool, error) {
	return bridge.deps.Switches.SetAllowNet(bridge.requestContext(), on)
}

// RoleAccounts 返回所有账号角色（agent / subagent / goalplan / teammate / dot）
// 的账号分组与当前优先使用账号，供「设置 → 模型与账户」按角色展示与切换。
func (bridge *Bridge) RoleAccounts() ([]dto.PermissionRoleInfo, error) {
	snapshot := bridge.viewSnapshot()
	order, groups := permissionRoleGroups(snapshot.Runtime.Accounts)
	ctx := bridge.requestContext()
	out := make([]dto.PermissionRoleInfo, 0, len(order))
	for _, role := range order {
		current := ""
		if bridge.deps.RoleSettings != nil {
			if account, ok, err := bridge.deps.RoleSettings.RoleAccount(ctx, snapshot.Session.ID, role); err == nil && ok {
				current = strings.TrimSpace(account)
			}
		}
		if current == "" && role == string(dto.RoleAgent) {
			current = strings.TrimSpace(snapshot.Runtime.Account)
		}
		out = append(out, permissionRoleInfoFor(role, groups[role], current))
	}
	return out, nil
}

// SetRoleAccount 设置某个角色优先使用的账号，并返回落盘后读回的整行。
// 账号必须来自同名角色组；跨角色账号会让下一次回合使用错误凭据。
//
// 权限 v2 S3c 删除了角色权限面板的其余桥面（角色权限向量 / 角色默认向量 /
// 本会话覆盖 / 继承 mainagent）：角色级权限向量不再有判定消费者。账号选择本身
// 不是权限向量，保留这条写路径。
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
	return permissionRoleInfoFor(role, groups[role], account), nil
}

// SetDefaultPlugin 设"这个会话默认装载的 plugin"。
//
// 诚实边界（不假装写成）：默认 plugin 的**持久化落点今天还不存在**——角色设置存储
// 只承载角色默认账号；进程启动恒激活 "default"（wiring/bootstrap.ActivateDefaultPlugin）。
// 因此这里显式报出缺落点，而不是把它实现成"现在就切一次 plugin"：SwitchPlugin 会
// 重建提示栈并清空当前对话（且运行中会话直接拒绝），那是另一件事，共用入口等于让
// 用户在设置弹窗里意外丢历史。落点补齐后本方法改为写配置即可，语义不变。
func (bridge *Bridge) SetDefaultPlugin(name string) error {
	if strings.TrimSpace(name) == "" {
		return errors.New("默认 plugin 名不能为空")
	}
	return errors.New("默认 plugin 还没有持久化落点：角色设置存储今天只承载角色默认账号；" +
		"要立刻切换请用 SwitchPlugin（会重建提示栈并清空当前对话）")
}
