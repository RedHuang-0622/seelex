# 被动压缩异步化 v2 兑换时延基线（p50/p90/p99）

> 测试：`context_compaction_async_baseline_test.go`（TestAsyncCompactionLatencyBaseline）
> 日期：2026-11-17

## 目的

沉淀被动压缩异步化 v2（回合收尾触发 → 后台 Phase A 制备 → 下一回合边界
兑换）自动路径的兑换时延基线：全链与分段耗时，输出 p50 / p90 / p99。
分段口径（D11）：

- `prepare`：触发 → Phase A 完成（判据估算 + 摘要）；
- `swap_wait`：Ready → Swapped（等兑换边界 + 兑换本身）；
- `total`：触发 → 兑换完成。

## 台架脚本（每轮）

1. 追加一段越线材料（判据量 ≈ 硬线与全量预算的中点，必过 95% 软线）；
2. 回合收尾评估 `MaybeScheduleAsyncCompaction` → 后台 Phase A；
3. 轮询 Phase A ready（fake readback 返回）；
4. 装配入口 `BeginAsyncSwapIfReady` 兑换（真实装配重演 + 锚定分支 + 推帧 +
   记录 + 落盘）；
5. 落一条样本（`latencyRecorder`，128 有界环）。

跑 10 轮，最后从 `CompactionLatencyStats()` 读面取分布；顺带钉住显式
/compact 不进环（D12）。

## 读数（2026-11-17，Windows 11 本地，fake 摘要）

```text
round 0..9 wall: 55ms ~ 75ms（全链，含轮间材料追加）
samples=10 p50=52ms p90=54ms p99=55ms
```

- 夹具摘要段是 fake readback（微秒级返回），因此本读数刻画的是**兑换链路
  本身的开销**（估算 + 装配重演 + 锚定 + 推帧 + 记录 + 落盘）：p99 ≈ 55ms。
- 生产形态下 `prepare` 段由摘要 LLM 主导（账号池租约上的一次 QuickChat
  补全，秒级~几十秒），`swap_wait` 与兑换本身保持毫秒级；用户的回合与
  流式全程不等待（无感并发的目标正是把这段慢活移出回合）。

## 真实 LLM 链路的采集方法（占位，待有 key 的环境补测）

1. GUI Dev 构建（`make rebuild-gui VERSION=<tag>`，`LOCAL_CONFIG` 显式复制
   配置）跑长会话至触发被动压缩；
2. 观察日志 `[compaction-async] session=... latency prepare=...ms
   swap_wait=...ms total=...ms`（每次兑换一行，D10-a）；
3. 上下文面板「压缩耗时」行（`runtime.context_compaction_stats`）读
   p50/p90/p99（进程级样本环，128 条滚动）；
4. 把三段读数补进本节，并注明账号池 provider 与摘要器配置
   （`limits.context_compaction_summary.enabled`）。

## 断言（测试钉住的面）

- 样本只落自动路径（异步兑换 + 装配内兜底），显式 /compact 不进分布；
- 每轮兑换恰好落一条样本（10 轮 → Samples=10）；
- p50 ≤ p90 ≤ p99 单调。

## 相关

- 红测族：`context_compaction_async_test.go`（§6.1-§6.5 五场景）；
- 状态机 owner：`kernel/context/compaction_state.go`；
- 指标环：`kernel/context/compaction_latency.go`；
- 快照读面：`runtime.context_compaction_stats`（owner 链见
  contract/protocol/state.go 的字段注释）。
