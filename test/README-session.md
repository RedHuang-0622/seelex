# test/session（集成用例分卷）

## 生态位

会话生命周期与切换成本：链路基准与切换剖面。

覆盖：`session_*.go`；未归属文件由覆盖自检拦下。

## 文件与函数索引

> 由源码 doc 注释自动提取（首行摘要）；描述源码行为，与实现保持同步。
> 刷新方式：`python scripts/gen_core_readme_index.py`。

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
