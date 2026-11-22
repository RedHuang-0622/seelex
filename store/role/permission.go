package role

// permission.go 是**角色默认设置**的持久化 + 进程内登记格。
//
// 权限 v2 S3c（2026-11-22）删除了这里的权限向量与继承字段：判定已经唯一收敛到
// `defaultpolicy.Judge`（工具声明 + 两旋钮 + 被委派面 mandate），角色级"权限向量"
// 不再有任何判定消费者。这里保留的是**角色默认账号**（`RoleAccount` /
// `SetRoleAccount`）——它由启动期 `RestoreRoleAccounts` 消费，不是权限向量。
//
// M9 从根权限适配器迁入；实现逐字保持，只把 `*Router` /
// `*jsonRepository` 耦合换成注入的窄端口 `ProjectLayoutPort`（根 store 实现）。
// 本包不 import 根 `store`：它只需要"项目目录在哪 + 这段代码在谁的互斥窗口里跑"，
// 不需要 Repository / storeEngine / 布局枚举。
//
// 生态位：一个角色（teammate / 群聊成员）默认使用哪个账号，必须跨重启、跨会话切换
// 都还在。它是"用户给这个角色定了什么"，不是执行事实，因此：
//   - 不进 SessionRecord（record 通道在建回合结束时整体重建，会把选择覆盖掉）；
//   - 不进会话 message/event 通道（设置不是对话内容，重放它等于把设置写进历史）；
//   - 独立成一份项目级 JSON（与 `session-meta.json` 同级同纪律：一个项目一份文件），
//     键是角色名。
//
// 文件仍然叫 `role-permissions.json`、布局版本仍是 1：改名/改版本就是数据迁移，
// 不在本批范围。旧文件里的 `sessions` / `permission_vector` /
// `inherit_main_agent` 字段在解码时被忽略，下一次写回时自然消失（破坏性变更，
// 见 docs/arch/permission-model-v2.md S3c）。
//
// 并发：落盘有一把**按项目分配**的文件锁（`fileMu`）；读-改-写都在锁内完成，
// 因此两个角色并发写不会互相覆盖整份文件。

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

const (
	rolePermissionFileName  = "role-permissions.json"
	rolePermissionLayoutVer = 1
	rolePermissionFileMode  = 0o600
	rolePermissionDirMode   = 0o700
)

// RolePermissionRecord 是一条角色默认设置：键 = 角色名。
//
// 类型名沿用历史（文件与磁盘字段都不改），但字段只剩账号：权限向量与继承在
// 权限 v2 S3c 已删除。
type RolePermissionRecord struct {
	Role      string    `json:"role"`
	Account   string    `json:"account,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
}

// permissionFile 是磁盘形态：RoleDefaults[role] = 记录。
type permissionFile struct {
	Version      int                             `json:"version"`
	RoleDefaults map[string]RolePermissionRecord `json:"role_defaults,omitempty"`
}

// ProjectLayoutPort 提供项目级文件的目录解析与互斥窗口（由根 store 实现）。
// 回调返回前窗口必须保持，读-改-写都在窗口内完成。
//
// 为什么只要"目录 + 窗口"：本包的文件名、JSON 形状、协议都是自己的判据，唯一
// 需要外部提供的是"这个 projectID 的项目目录在哪"以及"切换项目时不要与旧的
// 读写并发"。把 Repository 整个塞进来会让领域包拿到它用不到的落盘能力。
type ProjectLayoutPort interface {
	WithProjectDir(projectID string, fn func(dir string) error) error
}

// PermissionStore 读写角色默认设置。
//
// layout 为 nil 时读退化为"空登记"、写显式失败（没装配存储就不假装写成功）。
type PermissionStore struct {
	layout ProjectLayoutPort

	// fileMu 按项目分配落盘互斥（sync.Map: projectID -> *sync.Mutex）。
	fileMu sync.Map
}

// NewPermissionStore 构造角色默认设置存储。
func NewPermissionStore(layout ProjectLayoutPort) *PermissionStore {
	return &PermissionStore{layout: layout}
}

// RoleAccount 读取角色默认使用的账号名；第二个返回值报告是否显式设置过。
func (store *PermissionStore) RoleAccount(projectID, role string) (string, bool, error) {
	role = strings.TrimSpace(role)
	if role == "" {
		return "", false, fmt.Errorf("session storage: role account requires a role")
	}
	file, err := store.snapshot(projectID)
	if err != nil {
		return "", false, err
	}
	record, ok := file.RoleDefaults[role]
	if !ok || strings.TrimSpace(record.Account) == "" {
		return "", false, nil
	}
	return strings.TrimSpace(record.Account), true, nil
}

// SetRoleAccount 设置角色默认账号。
func (store *PermissionStore) SetRoleAccount(projectID, role, account string) error {
	role, account = strings.TrimSpace(role), strings.TrimSpace(account)
	if role == "" || account == "" {
		return fmt.Errorf("session storage: role account requires role and account")
	}
	return store.mutate(projectID, func(file *permissionFile) {
		if file.RoleDefaults == nil {
			file.RoleDefaults = map[string]RolePermissionRecord{}
		}
		record := file.RoleDefaults[role]
		record.Role = role
		record.Account = account
		record.UpdatedAt = time.Now().UTC()
		file.RoleDefaults[role] = record
	})
}

// snapshot 读一份项目文件的副本（文件锁内读，读完即放锁）。
func (store *PermissionStore) snapshot(projectID string) (permissionFile, error) {
	if store == nil || store.layout == nil {
		return permissionFile{Version: rolePermissionLayoutVer, RoleDefaults: map[string]RolePermissionRecord{}}, nil
	}
	lock := store.fileLock(projectID)
	lock.Lock()
	defer lock.Unlock()
	var file permissionFile
	err := store.layout.WithProjectDir(projectID, func(dir string) error {
		loaded, err := readPermissionFile(dir)
		if err != nil {
			return err
		}
		file = loaded
		return nil
	})
	if err != nil {
		return permissionFile{}, err
	}
	return file, nil
}

// mutate 在项目文件锁内做一次"读-改-写"（一个项目一份文件，跨角色共用一把文件锁
// 是必须的：否则两个角色并发写会互相覆盖整份文件）。
func (store *PermissionStore) mutate(projectID string, apply func(*permissionFile)) error {
	if store == nil || store.layout == nil {
		return errors.New("session storage: role permissions are not assembled")
	}
	lock := store.fileLock(projectID)
	lock.Lock()
	defer lock.Unlock()
	return store.layout.WithProjectDir(projectID, func(dir string) error {
		file, err := readPermissionFile(dir)
		if err != nil {
			return err
		}
		apply(&file)
		if file.RoleDefaults == nil {
			file.RoleDefaults = map[string]RolePermissionRecord{}
		}
		return writePermissionFile(dir, file)
	})
}

// fileLock 按项目取落盘锁（不同项目可并发）。
func (store *PermissionStore) fileLock(projectID string) *sync.Mutex {
	if lock, ok := store.fileMu.Load(projectID); ok {
		return lock.(*sync.Mutex)
	}
	lock, _ := store.fileMu.LoadOrStore(projectID, &sync.Mutex{})
	return lock.(*sync.Mutex)
}

// readPermissionFile 读项目级角色设置文件；缺文件 = 空登记（不是错误）。
func readPermissionFile(directory string) (permissionFile, error) {
	empty := permissionFile{Version: rolePermissionLayoutVer, RoleDefaults: map[string]RolePermissionRecord{}}
	payload, err := os.ReadFile(filepath.Join(directory, rolePermissionFileName))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return empty, nil
		}
		return permissionFile{}, err
	}
	if len(payload) == 0 {
		return empty, nil
	}
	decoded := permissionFile{}
	if err := json.Unmarshal(payload, &decoded); err != nil {
		// 坏文件按"空登记"处理：读不出来时让角色回落到默认账号选择，比让整个会话
		// 加载失败更安全；坏文件不在这里自动覆盖，留给下一次写回。
		return empty, nil
	}
	if decoded.RoleDefaults == nil {
		decoded.RoleDefaults = map[string]RolePermissionRecord{}
	}
	decoded.Version = rolePermissionLayoutVer
	return decoded, nil
}

// writePermissionFile 原子写项目级角色设置文件（文件 0600，目录 0700）。
func writePermissionFile(directory string, file permissionFile) error {
	file.Version = rolePermissionLayoutVer
	payload, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(directory, rolePermissionDirMode); err != nil {
		return err
	}
	return storeroot.WriteAtomic(filepath.Join(directory, rolePermissionFileName), payload, rolePermissionFileMode)
}
