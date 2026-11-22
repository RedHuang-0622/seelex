package dto

// role_settings.go 是「角色设置」的跨层词汇。
//
// 权限 v2 S3c（2026-11-22）删除了本文件里的**权限向量**契约：五级来源
// （user_allow / agent_dispatch / session_default / role_default / global_default）、
// 逐标签解析、写入侧规整与面板 DTO 全部退场。判定已唯一收敛到
// `defaultpolicy.Judge`（工具声明 + 两旋钮 + 被委派面 mandate），角色级权限向量
// 不再有判定消费者。
//
// 保留的是角色设置里**与权限向量无关**的字段（账号 / 默认 plugin）。它们仍属于
// 角色设置的跨层契约，前端与存储读写这一份 shape。

// RoleSettings 是一个角色的设置。
//
// 边界：它只描述"这个角色被配成什么样"，不承载运行期状态（激活的插件实例、
// 当前 token 用量都不在这里）。字段与 JSON 字段名是**跨层契约**。
type RoleSettings struct {
	// Account 是该角色使用的账号名（provider 账号；空 = 跟随会话/全局）。
	Account string `json:"account,omitempty"`
	// DefaultPlugin 是该角色默认装载的插件名（空 = 不预装，走会话默认）。
	DefaultPlugin string `json:"default_plugin,omitempty"`
}

// Empty 报告这份设置是否什么都没配（调用方据此跳过写入/覆盖）。
func (settings RoleSettings) Empty() bool {
	return settings.Account == "" && settings.DefaultPlugin == ""
}

// PermissionRoleInfo 是「按角色」的一行：角色名 + 名下账号 + 当前账号。
//
// 权限 v2 S3c 删除了这一行里的权限向量字段（Vector / DefaultVector / Explicit /
// InheritMainAgent）：角色级权限向量不再有判定消费者。保留的字段只服务账号设置
// （SetRoleAccount 的回执），Provider/Model 取第一个未禁用账号，只做展示，
// 不参与任何判定。
type PermissionRoleInfo struct {
	Role     string   `json:"role"`
	Accounts []string `json:"accounts,omitempty"`
	Account  string   `json:"account,omitempty"`
	Provider string   `json:"provider,omitempty"`
	Model    string   `json:"model,omitempty"`
}
