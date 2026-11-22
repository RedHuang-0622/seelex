package sessionadapter

// role_permission_port.go 是「角色设置」在装配侧的落地：把**会话端口**补上
// application/assembly 用类型断言发现的两个可选能力——
//
//	rolePermissionPort      —— 会话级角色权限登记（键 (sessionID, role)，落盘在 store）
//	rolePermissionLayerPort —— 五层向量来源（user_allow > agent_dispatch >
//	                           session_default > role_default > global_default）
//
// 生态位（为什么是适配层、为什么带一份按 Router 的实例表）：
//   - 登记的**事实源**只有一处：store/role.PermissionStore（每 (项目, 会话, 角色) 一格、
//     各自持锁、按项目一把文件锁）。本文件只做"会话 → 项目 → 登记格"的转发，
//     不缓存第二份向量（应用层也不缓存，判据在 contract/dto）。
//   - store 的登记格**在进程内缓存已加载的条目**，因此同一个数据根必须共用**同一个**
//     RolePermissionStore 实例：装配期由本文件按 Router 建一次并复用。若每次调用新建
//     一个实例，两个实例各持一份缓存，A 写入后 B 读到的还是它加载时的旧副本——
//     判定链前后不一致（正是 store 注释里点名的失败形态）。
//   - 五层来源的**判据**不在这里（在 dto.ResolvePermissionVector / ResolveRoleSettings）；
//     这里只负责"每一层今天从哪读、没有就留空层"。空层 = 这一层没表态，不是"允许"。
//
// 与权限门的边界：这里产出的是**组级**向量标签（ro / rw / rw_session / rw_desktop /
// ctl / adm），只用于角色设置面板的展示与登记。权限 v2 S3a 起执行门不再消费这些
// 标签（判定 = 声明 + 两旋钮，见 backend/tool/registry/permission_judge.go），
// 逐位（r/w/x）与资源限定也不再参与判定。S3b 会把整个面板与本文件一起退场。

import (
	"errors"
	"strings"

	"github.com/RedHuang-0622/seelex/contract/dto"
	storerole "github.com/RedHuang-0622/seelex/store/role"
)

// rolePermissionStore 返回本端口的登记存储（存储未装配时 nil）。
func (port SessionPort) rolePermissionStore() *storerole.PermissionStore {
	return port.RolePermissions
}

// rolePermissionProject 解析会话归属的项目（登记的键是 (项目, 会话, 角色)）。
//
// 与 SetSessionMeta / SetSessionPermissionTier 同一条解析（granular 的
// ResolveProjectForSession）：归属按"数据实际所在"定位，不按当前活跃写作用域猜。
func (port SessionPort) rolePermissionProject(sessionID string) string {
	if port.Manager == nil {
		return ""
	}
	return port.granular().ResolveProjectForSession(sessionID)
}

// RoleDefaultVectors 实现 application/assembly 的 roleDefaultPort：该数据根下所有显式
// 定过的角色默认向量（权限面板一次读回全部角色）。
//
// 归属项目的解析与会话级登记同一条（ResolveProjectForSession）：默认按项目存一份，
// 换项目就是另一份——不把 A 项目的默认套到 B 项目上。
func (port SessionPort) RoleDefaultVectors(sessionID string) (map[string][]string, error) {
	storage := port.rolePermissionStore()
	if storage == nil {
		return nil, errors.New("role default: session storage is not assembled")
	}
	return storage.Defaults(port.rolePermissionProject(sessionID))
}

// RoleDefault 实现 roleDefaultPort：读单个角色的默认；第二个返回值报告"是否定过"。
func (port SessionPort) RoleDefault(sessionID, role string) ([]string, bool, error) {
	storage := port.rolePermissionStore()
	if storage == nil {
		return nil, false, errors.New("role default: session storage is not assembled")
	}
	return storage.Default(port.rolePermissionProject(sessionID), strings.TrimSpace(role))
}

// SetRoleDefault 实现 roleDefaultPort：写一个角色的默认向量。
func (port SessionPort) SetRoleDefault(sessionID, role string, vector []string) error {
	storage := port.rolePermissionStore()
	if storage == nil {
		return errors.New("role default: session storage is not assembled")
	}
	_, err := storage.PutDefault(port.rolePermissionProject(sessionID), strings.TrimSpace(role), vector)
	return err
}

func (port SessionPort) RoleAccount(sessionID, role string) (string, bool, error) {
	storage := port.rolePermissionStore()
	if storage == nil {
		return "", false, errors.New("role account: session storage is not assembled")
	}
	return storage.RoleAccount(port.rolePermissionProject(sessionID), strings.TrimSpace(role))
}

func (port SessionPort) SetRoleAccount(sessionID, role, account string) error {
	storage := port.rolePermissionStore()
	if storage == nil {
		return errors.New("role account: session storage is not assembled")
	}
	return storage.SetRoleAccount(port.rolePermissionProject(sessionID), strings.TrimSpace(role), strings.TrimSpace(account))
}

func (port SessionPort) RoleInheritance(sessionID, role string) (bool, bool, error) {
	storage := port.rolePermissionStore()
	if storage == nil {
		return false, false, errors.New("role inheritance: session storage is not assembled")
	}
	return storage.RoleInheritance(port.rolePermissionProject(sessionID), strings.TrimSpace(role))
}

func (port SessionPort) SetRoleInheritance(sessionID, role string, inherit bool) error {
	storage := port.rolePermissionStore()
	if storage == nil {
		return errors.New("role inheritance: session storage is not assembled")
	}
	return storage.SetRoleInheritance(port.rolePermissionProject(sessionID), strings.TrimSpace(role), inherit)
}

// RolePermissionVectors 实现 application/assembly 的 rolePermissionPort：返回该会话下
// **所有显式登记过**的角色 → 权限向量（会话加载点一次读回全部角色）。
func (port SessionPort) RolePermissionVectors(sessionID string) (map[string][]string, error) {
	storage := port.rolePermissionStore()
	if storage == nil {
		return nil, errors.New("role permission: session storage is not assembled")
	}
	return storage.Vectors(port.rolePermissionProject(sessionID), strings.TrimSpace(sessionID))
}

// RolePermissionVector 实现 rolePermissionPort：读单个角色；第二个返回值报告
// "是否登记过"（"显式空集"与"从未定过"必须分得开）。
func (port SessionPort) RolePermissionVector(sessionID, role string) ([]string, bool, error) {
	storage := port.rolePermissionStore()
	if storage == nil {
		return nil, false, errors.New("role permission: session storage is not assembled")
	}
	return storage.Vector(port.rolePermissionProject(sessionID), strings.TrimSpace(sessionID), strings.TrimSpace(role))
}

// SetRolePermissionVector 实现 rolePermissionPort：写入一个角色的权限向量
// （空集合法 = 显式不给任何能力；"删除登记"是另一件事，由 store 的 Drop 负责）。
//
// 规整（大小写/`!` 前缀/非法项报错）在调用方（application/assembly 走 dto.NormalizePermissionVector）
// 做完才下来；本端口不再做第二遍判据。
func (port SessionPort) SetRolePermissionVector(sessionID, role string, vector []string) error {
	storage := port.rolePermissionStore()
	if storage == nil {
		return errors.New("role permission: session storage is not assembled")
	}
	_, err := storage.Put(port.rolePermissionProject(sessionID), strings.TrimSpace(sessionID), strings.TrimSpace(role), vector)
	return err
}

// RolePermissionLayers 实现 application/assembly 的 rolePermissionLayerPort：给出该角色
// 在五层来源上的取值（层序由 dto.RoleSettingsLayers.Ordered 定死，本文件不重排）。
//
// 权限 v2 S3a 之后只有 role_default 还有来源（其余四层随"主体 × 组 × 位"删除，留空
// = 这一层没表态，不是"允许"）：
//
//	user_allow      会话内"用户点过头"的台账今天不存在（审批是即时决定，不落会话台账）
//	agent_dispatch  随员工主体层删除：派活时的逐格权限不再被装配成主体条目
//	session_default 随员工档位派生删除（原判据是 EmployeeGroupsForPolicy）
//	global_default  随默认主体授权表删除（原判据是 DefaultPermissionSubjects）
//	role_default    仍在：权限面板里给这个角色定的"默认拿什么"（store 登记）
//
// 已知边界（写在这里，免得下一个人以为漏了）：S3b 会把整个角色权限面板退场，
// 届时本方法随 rolePermissionLayerPort 一起删除。
func (port SessionPort) RolePermissionLayers(sessionID, role string) dto.RoleSettingsLayers {
	_ = sessionID // 五层来源今天都是进程级读数；签名保留会话维度给后续按会话的台账
	role = strings.TrimSpace(role)
	layers := dto.RoleSettingsLayers{
		// 空层 = "这一层没表态"，不是"允许"（判据在 dto，不在本文件）。
		UserAllow: dto.RoleSettings{},
	}
	if storage := port.rolePermissionStore(); storage != nil {
		projectID := port.rolePermissionProject(sessionID)
		inheritMain := role == string(dto.RoleSubAgent) || role == string(dto.RoleTeammate)
		if value, explicit, err := storage.RoleInheritance(projectID, role); err == nil && explicit {
			inheritMain = value
		}
		defaultRole := role
		if inheritMain && role != string(dto.RoleAgent) {
			defaultRole = string(dto.RoleAgent)
		}
		if vector, ok, err := storage.Default(projectID, defaultRole); err == nil && ok {
			layers.RoleDefault = dto.RoleSettings{PermissionVector: vector}
		}
	}
	return layers
}
