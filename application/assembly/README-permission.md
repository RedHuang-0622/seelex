# assembly/permission（根包分卷）

## 生态位

角色默认账号的装配集成用例（`role_permissions_test.go`）。

覆盖：`role_permissions*.go` + 显式名单（见生成器 `ROOT_GROUPS`）；未归属文件由覆盖自检拦下。

## 核心约束

- 权限 v2 S3c（2026-11-22）删除了本卷原来的权限向量 / 五层来源 / 继承用例：
  判定唯一收敛到 `defaultpolicy.Judge`（工具声明 + 两旋钮 + 被委派面 mandate）。
- 本卷只剩角色默认账号链：未设置显式返回 false、写入先推运行时再落盘、落盘失败
  回滚运行时、恢复只应用显式设置过的账号。
- 存储侧的并发与盘面形状由 `store/role` 的 `permission_test.go` 钉；本卷不重复。

## 文件与函数索引

> 由源码 doc 注释自动提取（首行摘要）；描述源码行为，与实现保持同步。
> 刷新方式：`python scripts/gen_core_readme_index.py`。

### role_permissions_test.go

- `func newRolePermissionFakeSessions() *rolePermissionFakeSessions`
- `func (fake *rolePermissionFakeSessions) RoleAccount(sessionID, role string) (string, bool, error)`
- `func (fake *rolePermissionFakeSessions) SetRoleAccount(sessionID, role, account string) error`
- `func TestRoleAccountRoundTrip(t *testing.T)`
- `func (spy *roleAccountRuntimeSpy) SetRoleAccount(role, account string) error`
- `func TestRoleAccountPushesToRuntimeAndRestores(t *testing.T)`
- `func TestRoleAccountApplicationSetAccountRollsBackRuntime(t *testing.T)`
- `func TestRoleAccountApplicationRestoreSkipsExplicitlyMissingAccount(t *testing.T)`
- `func (store *roleAccountApplicationFakeStore) RoleAccount(sessionID, role string) (string, bool, error)`
- `func (store *roleAccountApplicationFakeStore) SetRoleAccount(sessionID, role, account string) error`
- `func (runtime *roleAccountApplicationFakeRuntime) SetRoleAccount(role, account string) error`
