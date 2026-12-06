# M3-2 外部依赖影响清单（sessiond teamwork 子批）

日期：2026-12-06
基线：`48d4fd59`（M3-1 后）
分支：`codex/store-ddd-sessiond-split`（专用 worktree：`_tmp/wt-sessiond-split`）
脚本：`scripts/store-ddd/sessiond-teamwork-external-migrate.py`

## 本批做什么

把 `store/teamwork` 域从根 `store` 的聚合打开面下沉：

| 旧面 | 新面 | 说明 |
|---|---|---|
| `Stores.Teamwork *storeteamwork.Store` | `Stores.Layout *storelayout.Layout` | 根 `store` 只暴露布局机制句柄，不再 import `store/teamwork` |
| `storeEngine.teamwork *storeteamwork.Store` | （删除） | 根引擎不再持有领域存储实例 |
| `store/module_heads.go` 里的 `storeteamwork.ModuleID` | `storelayout.ModuleTeamwork` | 模块 ID 事实源沉入 `store/internal/layout`，根包与 `store/teamwork` 共用同一常量 |
| 组合根读 `st.Teamwork` | 组合根按需 `storeteamwork.New(st.Layout)` | `boot/sessiondapp` 仅在 `table.AssembleTeamwork` 为真时打开；`boot/hubapp` 在 reclaim 处显式打开 |

依赖方向：**根 `store` 生产代码不再 import `store/teamwork`**（`go list -f '{{range .Imports}}{{println .}}{{end}}' ./store` 不再出现该包）；领域包仍不反向 import 根 `store`。

## 文件清单（12 个：生产 6 / 测试 6）

### 生产文件（6）
- `store/internal/layout/layout.go`：定义 `ModuleTeamwork ModuleID = "teamwork"`
- `store/teamwork/store.go`：`ModuleID` 改为引用 `storelayout.ModuleTeamwork`
- `store/module_heads.go`：删 `storeteamwork` import、`teamwork` 字段与初始化；`moduleTeamwork` 改引 `storelayout.ModuleTeamwork`
- `store/stores.go`：删 `storeteamwork` import 与 `Teamwork` 字段；暴露 `Layout *storelayout.Layout`
- `boot/sessiondapp/sessiond_assembly.go`：`table.AssembleTeamwork` 分支内改用 `storeteamwork.New(st.Layout)`
- `boot/hubapp/hub.go`：`reclaimTeams` 改用 `storeteamwork.New(eventHistoryStores.Layout)`

### 测试文件（6）
- `store/test_compat_forwarding_test.go`：`repository.layout.teamwork.*` → `storeteamwork.New(repository.layout.layout).*`
- `store/absent_state_reads_test.go`：同上
- `store/teamwork_test.go`：同上
- `boot/hubapp/hub_reclaim_test.go`：`stores.Teamwork` → `storeteamwork.New(stores.Layout)`
- `backend/engine/assemble/runtime_teamwork_board_archive_test.go`：`stores.Teamwork` → `storeteamwork.New(stores.Layout)`
- `test/teamwork_headless_smoke_test.go`：`st.Teamwork` → `storeteamwork.New(st.Layout)`

## 不变量
- 物理路径（`metadata/teamwork.json`、`teamwork/events.jsonl`、`teamwork/worktrees.jsonl`）、锁身份（`layout.Lock(scope, ModuleTeamwork)`）与失败语义零变化。
- 不新增 Go 包，不新增 `*For` 能力发现口。
