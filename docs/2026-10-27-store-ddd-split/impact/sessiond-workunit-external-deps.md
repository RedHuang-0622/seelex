# M3-1 外部依赖影响清单（sessiond workunit 子批）

日期：2026-12-06
基线：`dbdfcb9e44b30f46b4ba9a6a9e57d5fb78f2515e`（main）
分支：`codex/store-ddd-sessiond-workunit`（专用 worktree：`G:/Program/go/seelex-m3-workunit`）
脚本：`scripts/store-ddd/sessiond-workunit-external-migrate.py`

## 本批做什么

把 `store/workunit` 域从根 `store` 的**聚合打开面**下沉：

| 旧面 | 新面 | 说明 |
|---|---|---|
| `store.NewWorkUnitSessionStore(router) *storeworkunit.SessionStore` | `store.NewWorkUnitSessionRoots(router) store.WorkUnitSessionRoots` | 根包只导出会话根**适配器**，不再认识领域类型 |
| `Stores.WorkUnits *storeworkunit.SessionStore` | （删除） | 根包不再持有 workunit 存储 |
| `Router.workUnits` | （删除） | 同上，根包内部也不留第二份 |
| `boot/sessiondapp` 无 workunit 入口 | `SessionAssembly.WorkUnits *storeworkunit.SessionStore` | 组合根按 `RoleAssembly.AttachSubSessionStore` 打开 |

依赖方向：**根 `store` 不再 import `store/workunit`**（`go list -deps ./store` 不再出现该包）；
领域包仍不得反向 import 根 `store`（方向单向，未放宽）。

## 文件清单（34 个：生产 7 / 测试 22 / 文档 5）

### 生产文件

| 文件 | 变化 | 验证 |
|---|---|---|
| `store/workunit_roots.go` | 构造器改名 + 适配器类型导出；删除领域 import | `go test ./store` |
| `store/stores.go` | 删除 `Stores.WorkUnits` 字段与 `router.workUnits` 赋值 | `go test ./store` |
| `store/sessionstore.go` | 删除 `Router.workUnits` 字段与领域 import | `go test ./store` |
| `boot/sessiondapp/sessiond_assembly.go` | 新增 `SessionAssembly.WorkUnits`；按角色打开 | `go test ./boot/sessiondapp` |
| `boot/sessiondapp/runtime.go` | 新增 `openWorkUnitSessionStore`；`sessionProjectID` 改读 `Router.Workspace()` | `go test ./boot/sessiondapp` |
| `boot/sessiondapp/sessiond.go` | `subsessionLedgerOf` 改读 `assembly.WorkUnits` | `go test ./boot/sessiondapp` |
| `boot/sessiondapp/sessiond_record.go` | 改读 `assembly.WorkUnits`；未装配时显式报错 | `go test ./boot/sessiondapp` |

### 测试文件（机械迁移 + 两处重复实现删除）

| 文件 | 变化 |
|---|---|
| `store/node_session_store_test.go` | **删除**（根包测试不得 import 领域包）→ 组合用例移到 `store/workunit_roots_test.go` |
| `store/unit_record_writer_test.go` | **删除**（与 `store/workunit` 的 `TestWriterChainOnlyFillsOwnFacts` 重复） |
| `store/workunit_roots_test.go` | **新增**（外部测试包 `store_test`：适配器 + 记录存储的组合面） |
| `store/workunit/store_test.go` | 新增 `TestWriterWithoutRecorderFailsLoud`（吸收被删的重复用例） |
| `boot/sessiondapp/sessiond_teammate_workspace_test.go` / `sessiond_record_test.go` / `integration/sessiond_task_test.go` | 改用新构造器 |
| `test/subsession_result_acceptance_test.go` / `tool_full_chain_test.go` / `teamwork_worktree_lifecycle_test.go` / `session_switch_wallclock_bench_test.go` | 改用新构造器 |
| `backend/multiagent/subagent/subagent_persist_test.go` | 改用新构造器 |
| `backend/engine/assemble/`（9 个用例文件） | 改用新构造器（4 个文件需补领域包 import） |
| `e2e/store_ddd_role_workunit_ownership_gate_test.go` | 构造器改名同步（**判据不放宽**，其余断言逐字不变） |

### 文档文件

| 文件 | 变化 |
|---|---|
| `store/README.md` / `store/README-storage.md` / `store/README-misc.md` | 索引与 prose 同步（旧面 → 新面） |
| `store/workunit/README.md` | 主要调用方改为「组合根按角色打开」 |
| `docs/2026-10-27-store-ddd-split/compat-ledger.md` | 登记旧面 / 新面 / 首调用方 / 删除里程碑 / 归零命令 |

## 不变量（必须逐字保持）

- 存储读写与失败语义零变化：目录仍是 `<sessionRoot>/subagents/<main>-<sub>.json`，
  缺失仍是 `ErrNotFound`，原子写与排序不变。
- 端口不变：`store/workunit.SessionRootResolver` 仍是消费方定义的窄端口
  （`CurrentProjectID()` + `WithSessionRoot(projectID, sessionID, fn)`）。
- 一会话一进程 / spawn / lease / idle / parentwatch 语义不变：装配表三张表本批**不改**。
- 不新增 Go 包（`sessiondClosureMax=180` 不变）、不新增万能接口或 `*For` 能力发现口。

## 执行与回滚

- checkpoint：`a8ac087145fe80d7bb65dc15dad4eb334d0b5960`
  （`chore(store-ddd): checkpoint before M3-1 external batch`，含清单 + 脚本）。
- 迁移脚本支持 `--dry-run / --apply / --rollback <journal>`；apply 前全量算完再统一写入
  （临时文件 + rename），失败自动按备份恢复并把 journal 写到系统临时目录。
- 本批实际执行：`--dry-run` 通过（35 个文件，未写盘）→ `--apply` 通过 →
  journal `%TEMP%\seelex-store-ddd-M3-1-32480.json`。
- **回滚演练（真跑过三次）**：首轮 apply 后 `go vet` 发现被删用例里的共享夹具
  `routerConfigPath` 还有第二个调用方 ⇒ 用 journal `--rollback` 恢复现场（工作树归零），
  把夹具归位写进脚本后重跑 dry-run → apply；第二轮因 `types.Message.Content` 是
  `*string` 同样回滚重跑；第三轮因手工搭的 `SessionAssembly` 少了新字段
  （`attachSubsessionRecord` 如实报「未装配」）再次回滚重跑，最终 apply 通过。
  三次回滚都把工作树恢复到逐字一致（`git status` 只剩清单与脚本两处预期改动）。
- 回退方式：`git revert <batch-commit>`（checkpoint 保留在历史里）。

## 已知基线红（不因本批放宽，只记录前后状态）

- `TestStoreDDDM10FacadeGate`：allowlist 路径失效（`m10_root_store_import_allowlist.json`
  已改名）+ 生产 import 根 store 文件数 15 > 上限 14。
- `TestFacadeDependencyClosureRatchet`：`kernel/limit/profile` 未登记。
- `TestStoreDDDM9RoleWorkUnitOwnershipGate`：`store/role/permission.go` 缺
  `func normalizedRoleVector(` 标记（与本批无关的另一域）。
