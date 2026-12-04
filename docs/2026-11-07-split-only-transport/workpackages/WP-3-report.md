# WP-3 执行报告（mono 前端形态退役）

执行者：调度层亲自（2026-11-08 上午；opencode 额度未重置，按用户兜底裁决切换）。

## 1. 删除清单（文件:行 → 唯一位置）

| # | 对象 | 处置 | 唯一位置（split 等价物） |
|---|---|---|---|
| 1 | `boot/monoapp/frontend_gui.go`（全文件） | 删 | `boot/frontendapp/entry/split_frontend_gui.go`（SplitAttachGUI→gui.Run） |
| 2 | `boot/monoapp/frontend_dependencies.go`（GUIDependencies，35 格装配表） | 删 | `gui.DriverDependencies`（driver_deps.go:224） |
| 3 | `boot/monoapp/mono_observations.go` + `mono_observations_test.go` | 删 | `driver/hubclient`（帧通道唯一实现） |
| 4 | `boot/monoapp/dial.go` | 删 | `entry/split_frontend_gui.go:151`（split 拨号） |
| 5 | `frontend_ports.go` 的 `headlessDependencies` | 删 | `entry/split_headless.go`（split headless 装配） |
| 6 | 8 个 `mono_*_adapter.go`（board/conversation/local/policy/schedule/session/turn/workspace） | 删 | 无需替代：split 侧 `gui.DriverDependencies` 结构满足端口 |
| 7 | `test/mono_adapter_shape_test.go`（适配器形状门禁） | 删 | 门禁对象已不存在（编译期消失） |
| 8 | `boot/monoapp/frontend_tui.go`（TUIDriverModel/StartTUI 纯转发） | 删（非迁移：boot 根 `frontendapp_compat_nogui.go:10` 已有同体实现，转发是第二份） | `boot.TUIDriverModel`（3 个 split 判据用的就是它，零改动） |

连带：`boot/monoapp/app.go` 删 `guiAvailable()` 早退块（gui 在 mono 下已无装配表，拒绝判据统一收口 `monoFrontendRejection`）。

## 2. 判据翻转（拒绝面）

- `frontend.go`：`StartFrontend` 只放行 backend（console）；`monoFrontendRejection` 拒绝 tui/gui/headless，文案含形态名 + "已迁到 split 驱动面" + `-topology=split -frontend=<x>` 下一步命令（D7）。
- `frontend_test.go`：`TestMonoStillOwnsTheOtherFrontends` 翻转为 `TestMonoStillOwnsBackend` + `TestMonoRejectsFrontendsWithoutAnAssemblyTable`（三形态 × 文案判据）+ 装配前拒绝顺序判据保留。
- `test/tui_mono_legacy_gate_test.go`：必检清单 `frontend_tui.go` → `boot/frontendapp_compat_nogui.go`（门禁自己的口径：清单跟着代码走）。

## 3. live 冒烟改直连 owner（清单 #11 的"降级"选项）

- `test/tool_full_chain_live_test.go`：`TestManualSmokeRealAccountGUIBridgeBashFullChain` 删除——它经 `monoapp.GUIDependencies` 驱动 GUI 桥，与同文件既有直连变体 `TestManualSmokeRealAccountBashFullChain` 断言完全重复；GUI 桥边界真机覆盖由 WP-4 十阶段冒烟接棒（文件内留档注释）。
- `test/scheduled_task_live_smoke_test.go`：GUI 桥 → 直连 owner 面（`components.Runtime.Scheduler.ScheduleTask/Update/Cancel`、`Session.Snapshot.Snapshot()`、`Session.Query.SnapshotOf`），六条判据逐字保留。

## 4. 宽接口裁决：红线命中，停标上报（未删）

WP-3 §5 前提"四个宽接口唯一实现者是 mono owner"**已过时**：

- `gui/driver_deps.go:282-292`：split GUI **组合式实现**四个宽接口（`driverSwitches{view, SwitchActions}` / `driverWorkspaceCatalog` / `driverRoleSettings` / `driverWorkspaceActions`——视图 + 窄动作子集）；
- `driver/hubclient/policy.go:13`：编译期断言 `Client` 满足 `port.RoleSettings`；`boot/frontendapp/driver_ports.go:306` split TUI 直接喂 `RoleSettings: client`。

按 §5 红线（"发现仍有 split 侧调用方即停止"）：**`driver/hubclient/mono_only.go` 与 `test/driver_policy_workspace_mono_only_test.go` 暂留**，四个宽接口保留。需用户裁决：宽接口已是 split 的活事实（组合式实现 + 线上窄动作），台账要么改写为"split 组合实现台账"、要么随 policy.*/workspace.* 线上化一并处理。

## 5. 注释与文档同步

- `gui/dependencies.go`（Observations nil 回退说法、Residency "mono 形态"措辞）、`gui/run_wails.go:79`、`main.go:60-70`（mono 逃生口口径 → backend-only）。
- `boot/README.md`（monoapp 两行）、`boot/monoapp/README.md`（全面改写为 backend-only 组合根，含 Review 指南）、`boot/sessiondapp/README.md`（mono → backend mono）、`boot/frontendapp/README.md` + `entry/README.md`（"不装配 mono owner" → "不装配进程内引擎 owner"）。

## 6. 验证结果

| 检查 | 结果 |
|---|---|
| `gofmt -l .`（排除既有 `_scratch`/`tmp` 杂物） | ✅ 干净 |
| `go build ./...` | ✅ |
| `go build -tags "gui,desktop,production" ./...` | ✅ |
| `go vet ./...` | ✅ |
| `go vet -tags manualsmoke ./test/` | ✅ |
| `go test ./boot/... ./driver/... ./gui/` | ✅ 全绿 |
| `go test ./application/... ./contract/... ./kernel/... ./internal/... ./store/` | ⚠️ 2 失败，均与本包无关（见下） |
| `go test ./test/` | ✅ 56.7s 全绿（含翻转后的门禁） |

无关失败 2 条（均会话前既有）：
1. `TestAdaptEngineMessageMapsToolOutputIdentity`（application/session/history）——记忆登记过的干净 HEAD 既有失败（context-usage 面板未提交工作）；
2. `TestApplicationArchitectureBudget`——装配层 6820 行 vs 预算 6813，超 7 行：**4 行是会话前未提交的 context-usage 工作**（`context_usage_view_port.go` 等），**3 行是 WP-1 身份参数**（`RunHostTurn` 增 `clientMsgIDs` + 2 行注释，契约必需）。需用户裁决：收紧预算上调至 6820+，或削减 context-usage 端口文件。

## 7. 保留不动清单核对

`boot/monoapp/app.go`（仅删 guiAvailable 块 + 注释措辞，装配序/BackendProject 未动）、`console/`、`shared/topology.go`、`internal/startup/flags.go`、`monoapp_compat.go`、`topology_compat.go`、`main.go` mono 分支（仅注释）、`split_*_test.go`、`sessiondapp/`、`hubapp/`、`supervisorapp/`——`git status` 逐项核对通过。
