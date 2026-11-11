# 2026-11-12 新建会话性能测量与热点分析（一次性工作包记录）

状态：测量完成、pprof 观测面已入库（27852ad5）。本文件是过程与验收记录；测量数字对应当日代码（main bbc2e044 之后 + 27852ad5），环境为用户本机 Windows + 真实 accounts 默认模型。

## 测量设施

- 阶段门禁探针（既有，常开）：`[probe] stage=<name> ms=<n>` 13 段 + 冷启动总读数，落 `<数据根>/logs/sessiond-launch-<日>.log`（`boot/sessiondapp/sessiond_assembly.go:190-371`）。
- pprof 观测面（本次新增）：`internal/pprofhook`（tag `pprof` 门禁），接入 hub/sessiond/tui/gui 四入口；`SEELEX_PPROF_ADDR=127.0.0.1:0` 多进程随机端口互不冲突，实际地址回写日志按 pid 发现（mono 刻意不接，用户裁决）。
- 事件探针：`SEELEX_LIVE_EVENT_PROBE=1`，hub stdout 逐事件一行（at/host_kind/app_kind/delta_chars/delivery_seq）。
- harness：scratch 数据根 + `--debug-endpoint 127.0.0.1:0` + debug rpc 驱动；CWD=仓库根让 sessiond 按 CWD 发现 `config/accounts.yaml`（不拷贝不读内容）。
- 测量坑（记入勿再踩）：① `--pipe-path` 经 Git Bash 传 `\\.\pipe\...` 会被 MSYS 吃掉一个前导反斜杠（实测收到 `\.\pipe\...`，ERROR_INVALID_NAME）——多实例隔离宁可改数据根也不传该 flag，或从 PowerShell 启动；② 事件分桶要用 `request_id`，delta 行的 `turn_id=-`；③ debug rpc 每次调用含客户端进程启动 ~150-250ms，测服务端耗时必须读回执的"耗时"字段。

## 分段耗时（新建会话 infra 链，split，服务端口径）

| 步骤 | 耗时 | 备注 |
|---|---|---|
| session.create | 2-3ms | 纯索引写 |
| session.resume → Wake | **152ms**（首冷 423ms → 稳态 100-150ms） | spawn+装配+register 全含 |
| └ exec spawn（推算） | ~50-60ms | resume RTT − 冷启动 − hub 开销 |
| └ sessiond 装配 total | **41ms 稳态 / 80-86ms 首冷** | runtime 段 18-50ms（首冷含 prompt 初始化）；skills/plugins/store/engine 各 1-5ms |
| └ 冷启动（进程启动→register） | 50-86ms，register RTT 3-6ms | probe 总读数 |
| session.attach（快照路径） | 首次 35ms / 热 **9ms** | B3 attach 路径 |
| settleCatalog（GUI） | 事件到即返回，上限 2s（best-effort） | gui/bridge.go:687 |
| 常驻 RSS | 25.4MB/sessiond | 探针自报 |

## TTFT / TPS（真 API，首个回合）

- **TTFT（turn.on 受理 → 首 delta）：1236ms**——provider API 网络+推理延迟主导。
- **流式 TPS ≈ 370 chars/s**（27 delta / 983ms 窗口；单 delta ~13 chars；间隔恒定 **40ms ±1** → `application/conversation/stream_runtime.go:53` StreamBatcher `Interval: 40ms` 合批，25 delta/s 事件率上限，字符不丢）。
- 300 字请求回合墙钟 ≈ 1.2s TTFT + 1.0s 流式 ≈ **2.2s**。
- 新建会话 → 首字全链 ≈ 1.9s（CLI 测法含 ~0.5s rpc 客户端开销；GUI 常驻连接实际 ≈ **1.4-1.6s**）。

## RPS（请求/事件计数）

- 新建会话：内部 RPC 3-4 个（create + resume + attach），provider 0 个。
- 一个文本回合：provider HTTP **1 个**（turn.started ×1）；hub 发布事件 13-85 行；`snapshot.changed` **1-5 次/回合**（发射点 `application/assembly/service_assembler.go:442` 等，按 revision 变更）→ 前端最坏对应次数整份快照重拉（attach 后 reducer 有 B12 规则兜着，GUI 侧实际重拉次数未量化）。

## pprof 热点（CPU/heap/mutex）

- sessiond CPU（10s 窗口含流式回合）：99.65% = `hostlink.Conn.readLoop → WaitForSingleObject`（命名管道阻塞读）→ **无计算热点**。
- hub CPU（8s 窗口含回合）：100% = `serveConn → FrameReader.ReadFrame → WaitForSingleObject` → **无计算热点**。
- hub 常驻堆 1.16MB；sessiond 堆低于采样阈值（RSS 大头是 Go 运行时）。
- 结论：**Go 层（hub/sessiond）不存在 CPU/内存热点，时间全部花在"等"**——等 provider、等管道 I/O。

## 结论：新建会话时间花在哪

1. **TTFT ~1.2s（≈85% 感知耗时）= provider API 延迟**，本机进程无法优化；可选项在模型/通道选择。
2. infra 链路仅 ~0.2-0.4s（最大单项 resume 152ms）——已经不是瓶颈。
3. 历史体感慢的主因（5×sessiond 常驻、后台轮询唤醒风暴、宿主死亡 30s 不可达）已于同日 `c2a88308` 修复，稳态进程数收敛 ≤ MaxLiveHosts。
4. `snapshot.changed` 每回合 1-5 次整份重拉信号是 RPS 虚高源；长回合/工具密集回合若按 revision 频发，是 UI 卡顿的潜在源（历史"长回合冻结 刷179"同根）——建议后续立项"流式期间 snapshot.changed 降频/合并"。
5. 40ms StreamBatcher 合批是刻意取舍（25 delta/s 上限），非瓶颈。

## 遗留

- GUI 侧真实重拉次数未量化（需前端埋点或 reducer 日志）。
- hub 冷启动（EnsureSplitBoard 全链）未在本轮测量范围。
- pprof 构建（`-tags pprof`）只用于诊断，dist 产物不带该 tag。
- 测量 scratch：`%TEMP%/seelex-perf-1`（含 pprof 证据文件），可随手清理。
