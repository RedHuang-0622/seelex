# test/session（集成用例分卷）

## 生态位

会话生命周期与切换成本：链路基准与切换剖面。

覆盖：`session_*.go` 与 `conversation_load_bench_test.go`（会话加载链路基准，
2026-12-10 从 `store/` 迁入：store 的 I6 测试边界禁止测试文件向上 import，而这条
基准要跑投影与输入索引）；未归属文件由覆盖自检拦下。

## 文件与函数索引

> 由源码 doc 注释自动提取（首行摘要）；描述源码行为，与实现保持同步。
> 刷新方式：`python scripts/gen_core_readme_index.py`。

### conversation_load_bench_test.go

- `func BenchmarkConversationLoad(b *testing.B)` — 会话加载链路的可复现基准：800 行事件的真实 JSONL 写/读 + 会话投影 + 全量用户输入索引（用法与基线见 `docs/test/conversation-load-pprof`）。

### session_chain_bench_test.go

- `func TestSessionChainSmokeAndMetricsNew(t *testing.T)` — TestSessionChainSmokeAndMetricsNew 新链路会话冒烟 + 指标采集。
- `func chainStoreMetrics(t *testing.T, root string) (int, int64, map[string]int64, int, int)`

### session_switch_profile_test.go

- `func TestSessionSwitchHotColdProfile(t *testing.T)` — TestSessionSwitchHotColdProfile 应用层多会话冷热切换 + 重启恢复探查。
- `func TestStorageConcurrentSessionLockProfile(t *testing.T)` — TestStorageConcurrentSessionLockProfile 存储层多会话并发读写（锁竞争/热点）。
- `func newEchoProvider(t *testing.T) *httptest.Server`

### session_switch_wallclock_bench_test.go

- `func TestColdSessionSwitchWallClockAB(t *testing.T)` — TestColdSessionSwitchWallClockAB 量三组墙钟并输出排序。
- `func measureColdSwitch(t *testing.T, root, sessionID string, nodeIDs []string, syncWorktree bool) wallclockSample` — measureColdSwitch 用一份新装配（空 worktree 注册表）冷切目标会话。
- `func wallclockMedians(samples []wallclockSample, pick func(wallclockSample) time.Duration) time.Duration` — wallclockMedians 取样本中位数（3 次里取中间值；偶数取平均）。
- `func waitSceneNodeIDs(t *testing.T, repo string, want int, timeout time.Duration) []string` — waitSceneNodeIDs 轮询 git worktree 清单，直到 dispatch 建出 want 个真实现场。
- `func sceneNodeIDsFromRepo(t *testing.T, repo string) []string` — sceneNodeIDsFromRepo 从 `git worktree list --porcelain` 里取本管理器命名的现场后缀
