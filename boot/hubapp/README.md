# boot/hubapp

## 生态位

`boot/hubapp` 是 `seelex-hub` 的进程组合根，由 `infra/hub` 直接调用。

## 职责与非职责

职责：单实例锁、endpoint、监听端、lease、只读 legacy 事件历史、持久 settings
owner、观察者、debug 面、hub-owned tray 和关闭顺序。托盘只管理生命周期：
打开/关闭 GUI 窗口、收掉 sessiond、完全关闭；窗口内不运行第二套队列或会话状态。
非职责：不装配 Runtime、Application、Backend、sessiond 或任何前端。

## 文件结构与核心实现

- `hub.go`：HubApp 生命周期。
- `session_status_ledger.go`（F4）：展示状态事实账本的**唯一装配点**——
  数据根下的 `session-status.jsonl`（`store/sessionstatus.FileName`），启动时 `Load`
  读回未读/失败事实，注入 `hubsrv.Options.SessionStatus`。hub 是唯一写者与 owner；
  sessiond 只上报 `session.status*` 观察（结构门禁：
  `e2e/session_status_single_writer_test.go`）。
- `hub_dots.go`：Dot 注册表装配（v26/M2）：`apphub.DotRegistry` 端口的真实现，
  落 `<数据根>/dots/<dot_id>/dot.json` 与 `dots/_audit/dot-events.jsonl`（store/dot）；
  业务判据（渠道防串线 / master 唯一 / N4 上限）在端口实现里，hub 处理器只翻译协议与会话活性。
- `hub_dot_dispatch.go` / `hub_dot_dispatch_boot.go`（v30 M3，裁决 8/11/13/14）：
  任务派发 KV 账本的板侧端口（`apphub.DispatchBoardManager` + `DispatchSettlementSink`
  双口一实现）：派发即订阅（store/dot 账本）、S14 看板管辖权（cannot_read_other_dot_tasks）、
  S13 Worker 终态结算（磁盘反向索引定位订阅看板 + 权限墙回执分类）、裁决 14 人类锚点
  实证（ProviderRoleForEvent 唯一判据）、S22 刹停账本落点、T-RESUME 冷启动自愈
  （`dispatchRecoveryGrace` 宽限窗 + `Server.HasLiveHost` 探针）。spawn/中断/续跑回合
  的 hub 机械在 server 层（板是唯一派发咽喉）。`WorkerBindingOf` 单次账本反查同时
  返回生效 `role_id` 与 `plugin`（空/旧账本按 `default`），Wake 两格一并带进
  `LaunchRequest`；看板投影 `WorkerAssignmentView.Plugin` 同步可见。
- `hub_roles.go`：派发期校验面的两个轻量实现——`ResolveSubagentRole`（Agent Profile）
  与 `newHubWorkerPluginCatalog`（`apphub.WorkerPluginCatalog`，复用
  `lookupInstalledPlugin` 这份唯一插件解析实现列出已装插件名，供未知插件派发前拒绝）。
- `hub_legacy_project_migrate.go`：M1 空项目（`project-e3b0c44298fc1c14`）存量
  `framework-events.json`（按 seq 去重合并 + `.migrated` 标记）与 `session-meta.json`
  （`.bak` 备份 + 迁入绑定项目）的幂等启动归并器；另含 M3 `MigrateLegacyRuntimeDirs`
  无损复制旧 `logs/`、`sessiond/inflight/` 到 `runtime/{logs,inflight}/`。
- `hub_launch.go`（v26 增量）：`SessiondLauncher` 按 master 会话反查 Dot 注册表
  生成 master spec（`<数据根>/dot/specs/<sessionID>.json`，0600，宿主读完即删）——
  身份包缺失时 Launch 显式失败（不静默起一个没有人格的 master）。
- `hub_endpoint.go` / `hub_lock_*` / `hub_probe_*`：发现与单实例。
- `hub_index.go` / `hub_legacy_events.go` / `hub_decision.go`：hub 侧只读兼容与
  设置版本装配。`hub_index.go` 的冷启动重建（wi-p3-reindex）在扫描之后对
  "会话头没有标题"的行从转录首条用户输入重建索引行标题
  （`transcriptTitleRebuilder`：读 = `SessionGranularStore.FirstUserInputs`
  有界读首个消息分片、注入行过滤在 store 侧；项目作用域 =
  `ResolveProjectForSession`（绑定 → 数据实际所在 → 未关联）；截断 =
  `session_runtime.SessionTitle` 首行 48 rune——判据全部复用运行期实现，
  不写第二份）。只读：标题留在索引行（派生数据），不回写会话头——写穿
  仍是 sessiond 的职责。回合失败的会话（有转录、无标题，QA 2026-11-13 发现 3）
  由此在重启后不再回退"未命名会话"。
- `hub_legacy_events.go` 只读历史 `framework-events.json`，用于迁移、旧 busy 与
  孤儿审批兼容；不提供 Append，也不在 register 时补写 `turn.interrupted`。
- `hub_edit_fork.go`：`session.edit_and_fork` 的板侧写臂。父 sessiond 返回
  resolve/validate 后的 fork plan；这里用板的全权 store scope 写 child 与 context，
  绑定父工作区，避免 sessiond 越过 D11 写另一个会话。
- `hub_session_delete.go`：休眠会话的持久数据删除端。绑定存在时走显式项目作用域；
  未绑定时按 session 哈希定位并核验目录身份——身份一律**从内容读**
  （guide.json → system.json → message.json → framework-events.json 事件载荷；
  事件库只认"恰好一个不同 session_id"的目录，多个 = 无共识 = 拒绝），2026-11-12
  定时任务孤儿目录（只有执行事实、没有 message 提交、无身份栏）据此可删，别家
  旅程（内容身份不符）绝不触碰。无持久数据返回
  `application/hub.ErrSessionDataNotFound`，由 RPC 层作为 index-only 的合法通过态，
  与真实读盘、身份或删除错误分开。
- `hub_debug*.go`：debug 监听与单次线协议调用。
- `hub_launch.go`：拉起 sessiond 的启动器；`HubHostLauncher` 装配点把子进程
  stdout/stderr 接进 `hub_launch_log.go` 的启动日志（数据根取 `--store-path` 的父目录）。
  `-store` 在这里按启动根绝对化一次并回显 `session storage root=<abs>`（真实 hub
  进程的首行），`--store` 传给 sessiond 的也是该绝对值；相对路径与"目录不存在将新建"
  会打告警。B3 起同一个启动器按档案拉起下级会话：`--role=subsession` + 父 UPID +
  `--parents`，并写一份 `hostspec.Spec`（kind / profile / tools_policy，Task 留空）；
  Agent Profile 走 `agentprofile.ResolveForDispatch`，档案里的 profile 不存在时显式失败。
  2026-12-20 起第四个分支是 Dot 派工 Worker：`LaunchRequest.WorkerRole` 非空时以
  `--role=worker` + `<数据根>/worker/specs/<sessionID>.json`（TeamMember 来自账本
  role_id 的 Agent Profile；顶层 surface=hub、无 parent）拉起，Worker 不写父子拓扑。
  Worker spec 以 `LaunchRequest.WorkerPlugin` 为插件权威（空→default），把
  `TeamMember.Plugins` 覆写成单元素 `[plugin]` 并写入 `worker_plugin`（Agent Profile
  仍提供 role_name/system_prompt/tools_policy/model_policy，不覆盖 Worker 插件选择）。
  该文件的启动命令分流因此有四个分支：普通会话 / Dot 会话 / 下级会话 / Worker。
- `hub.go` 的 `RunHub` 把权威数据根写入 `<stateDir>/session-root.json`（hub 是首写方），
  已有记录与本次解析不一致时显式拒绝并点名两个根；直接调用 `RunHub`（无 launcher）
  的装配由 `RunHub` 补首行日志。
- `hub_launch_log.go`：sessiond 启动观测的落盘面——`<数据根>/runtime/logs/sessiond-launch-<YYYYMMDD>.log`
  按天滚动的追加日志。**hub 是唯一写者**（子进程输出经 exec 管道由 hub 的拷贝
  goroutine 写入，不存在 Windows 多进程交叉写坏），日志里能看到每次 launch 标记、
  sessiondapp 的分段探针行（`[probe] stage=<name> ms=<n>`，见 `boot/sessiondapp`
  README）与宿主"冷启动：进程启动 → host.register 完成"读数。logs/ 属用户数据区：
  本文件只有追加动作，**没有任何清理/轮转删除逻辑**；拿不到数据根（hub 未带
  `--store-path`）或日志建不了时显式降级为旧行为（输出丢弃），观测面故障不堵唤醒路。
- `tray.go`：split 常驻形态的 hub 托盘；打开 GUI 时注入 hub state、hub/sessiond
  binary 与 `SEELEX_HUB_OWNS_TRAY=1`，使 GUI 只作为可关闭窗口前端。

## 数据流

`infra/hub` → `RunHub` → 锁/endpoint/listener/server → `NewHubTray`（可选）
→ `Serve` → `Shutdown`。

## 依赖方向

允许 `application/hub` 与其 server、contract、store、`boot/shared`、`internal/*`。
禁止 Runtime/Backend engine、GUI/TUI/headless、driver/hubclient 或 driver/boardview。

## 并发与错误语义

先锁再发布 endpoint；关闭顺序固定为停推送、关监听、断连接、清 endpoint、放锁。

## 扩展方式与 Review 指南

新能力先判断是否是板侧领域或纯路由；transport 门禁和 hub 闭包门禁必须同时保持绿。

## 测试与验证

```text
go test ./boot/hubapp -count=1 -timeout=180s
go test ./boot/hubapp -run TestSessiondLaunchLog -count=1 -v
go test ./test -run TestHubHasNoFrontendOrEngineDependencies -count=1
```

## 文件与函数索引

核心入口：`RunHub`、`HubSelfCheck`、`HubHostLauncher`、`ReadHubEndpoint`、
`WriteHubEndpoint`、`HubDebugRPC`。详细函数索引由源码 doc 注释维护。
