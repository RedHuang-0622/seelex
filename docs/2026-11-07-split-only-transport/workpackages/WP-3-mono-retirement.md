# WP-3：mono 前端形态退役 + 宽接口裁决（G2+G3）

> 工作包契约：一波流完成；遇到"未决语义/文件冲突"立即停止并报告。Token 预算：~200k。**禁止 commit/push**。
> 用户裁决（2026-11-07）：**全仓只留 split**——gui/tui/headless 的 mono 装配全删，`-topology=mono` 只保留给 backend。

## 1. 目标（一句话）

仓库里前端传输实现只剩 split 帧通路一条；mono 只剩 backend 装配根；`boot/monoapp` 不能整包删（backend 引擎装配 `app.go` 活在里面）。

## 2. 寓言（当前 vs 目标）

当前：一家客栈同时养着**两个厨房**——店里的老厨房（mono 装配）和城外的中央厨房（split：hub + sessiond）。客人点的同一道菜，两边都能做，菜谱（传输/装配判据）因此永远存在两份；某天菜出了问题，厨师们总要辩"是哪个厨房做的"，修菜的功夫被摊薄。

目标：拆掉老厨房的前堂——**客人与伙计（gui/tui/headless）一律只吃中央厨房**；老厨房只留一间自己的小灶房（backend mono 装配根），门口挂牌"非 backend 莫入"，菜单上写清楚谁会被拒、为什么被拒、下一步怎么办（拒绝文案点名 `-topology=split`）。

## 3. 领域模型

- 归属：**装配根（composition root）**——拓扑形态与前端进程的装配表。
- 不变式：
  1. `-topology=mono` 对 backend 的语义逐字不变（词表、显式性 `TopologyExplicit`、main.go 分流全保留）；
  2. mono 下只有 backend 有装配表；gui/tui/headless 在 mono 下被点名拒绝（拒绝文案含：形态名 + 原因 + `-topology=split` 下一步）；
  3. 每一处删除都登记"删除清单（文件:行 → 唯一位置）"（§8.6 交付证据）；
  4. 宽接口裁决（§5）必须同批落地——不许出现"台账说没有、声明还在"的中间态。
- 刻意不属于：split 装配面（`boot/frontendapp*`、`entry/`）、hub/sessiond/supervisor、store。

## 4. 文件面（独占车道）

### 删除（清单 #1-8，来自 front-review.md §二）

| # | 对象 | 位置 |
|---|---|---|
| 1 | mono GUI 启动链 | `boot/monoapp/frontend_gui.go`（全文件） |
| 2 | mono GUI 装配表 | `boot/monoapp/frontend_dependencies.go:11-49`（GUIDependencies） |
| 3 | mono 观察者帧通道 + 判据 | `boot/monoapp/mono_observations.go` + `mono_observations_test.go` |
| 4 | mono 拨号边界 | `boot/monoapp/dial.go` |
| 5 | mono headless 装配表 | `frontend_dependencies.go:19-39` + `frontend.go:53-59` 分支 |
| 6 | 8 个 mono 形状适配器 | `boot/monoapp/mono_{board,conversation,local,policy,schedule,session,turn,workspace}_adapter.go` |
| 7 | 适配器形状门禁 | `test/mono_adapter_shape_test.go` |
| 8 | mono-only 宽面台账 + 判据 | `driver/hubclient/mono_only.go` + `test/driver_policy_workspace_mono_only_test.go` |

### 修改

| # | 对象 | 位置 | 效果 |
|---|---|---|---|
| 9 | mono 分发判据 | `boot/monoapp/frontend.go:79-85`、`frontend_test.go:38-46` | 拒绝面扩为 tui/gui/headless，只放行 backend；文案含"缺什么 + `-topology=split`" |
| 10 | TUI 驱动入口迁移 | `boot/monoapp/frontend_tui.go:50-65`（TUIDriverModel/StartTUI）→ `boot/frontendapp/entry` | **迁移不是删除**（3 个 split 判据在用：`test/split_frontend_process_test.go:107` 等）；`boot/frontendapp_compat_nogui.go:14` 改指向 |
| 11 | live 冒烟改走 split 端口 | `test/scheduled_task_live_smoke_test.go:54`、`test/tool_full_chain_live_test.go:84` | `monoapp.GUIDependencies` → `gui.DriverDependencies`（真环境变量自查后 skip 的族保持 skip 语义） |
| 12 | 过时注释 | `gui/dependencies.go:183,241`、`gui/run_wails.go:80`、`main.go:60-65` | mono 措辞更新为 backend-only 口径 |
| 13 | 文档 | `boot/README.md:31,34`、`boot/monoapp/README.md`（改写为 backend-only 装配根）、`boot/sessiondapp/README.md:16-17,34`、`boot/frontendapp/README.md:5,11`、`boot/frontendapp/entry/README.md:10` | 与实现同步 |

### 保留不动（backend mono 生存面，动了就是事故）

`boot/monoapp/app.go`、`frontend.go` backend 分支、`frontend_dependencies.go:41-47`（consoleDependencies）、`console/`、`boot/shared/topology.go`、`internal/startup/flags.go:64-70`、`boot/monoapp_compat.go`、`boot/topology_compat.go`、`main.go:74-79`、`boot/{frontendapp*,hubapp*,sessiondapp*,supervisorapp*}`、`split_*_test.go` 四件、`test/tui_mono_legacy_gate_test.go`、`test/split_frontend_gate_test.go`。

## 5. 宽接口裁决（mono_only.go 的删除前提，用户已授权执行）

`driver/port` 四个宽接口（`Switches`/`RoleSettings`/`WorkspaceCatalog`/`WorkspaceActions`）的唯一实现者是 mono 进程内 owner；mono 前端退役后零实现者。处置：**同批删除四个宽接口声明**；其已上线的窄动作子集（`SwitchActions`/`WorkspaceRead`/`WriteActions`）**保留**（split 在线）。连锁：`test/driver_ports_grade_test.go:104-150` 的 portNextBatch 四格定级同步删除。若删除中发现某个"宽接口"仍有 split 侧调用方——**停止并报告**，那说明裁决前提错了。

## 6. 验证命令（全绿才能交付）

```text
gofmt -l .
go build ./...
go build -tags "gui,desktop,production" ./...
go vet ./...
go test ./boot/... ./test/ ./driver/... ./gui/ -count=1
go test ./test/ -run TestFrontendHasNoOwnerOrEngineDependencies -count=1
```

## 7. 交付格式（写入本目录 `WP-3-report.md`）

1. 删除清单（文件:行 → 内容 → 为什么可以删）；
2. 迁移证据（TUI 入口新旧位置 + 3 个 split 判据仍绿）；
3. 宽接口删除的编译器证据（删声明后 build 全绿 = 结构性证明无残留调用方）；
4. 拒绝文案新旧对照；
5. 文档 diff 摘要；
6. 阻塞与未触碰文件。

## 8. 红线

- `boot/monoapp/app.go` 及 §4 保留清单一个字都不动；
- 不碰 `gui/frontend/dist/*`、`driver/hubclient/workspace.go`、`gui/driver_deps.go`（WP-1/WP-2 车道；若 WP-1 尚未合入，本包与其文件不相交即可并行）；
- 拒绝文案不得只写"不支持"（D7：说清缺什么 + 下一步）；
- `-topology=mono` 对 backend 的现有测试（`boot/shared/topology_test.go` 等）必须原样绿。
