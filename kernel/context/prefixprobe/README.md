## 生态位

`prefixprobe` 是上下文前缀稳定性的**计量器**：比较相邻两次 provider 请求的字节，回答「这一轮有没有白付前缀缓存的钱，断在哪个段」。它是纯函数库（无 I/O、无全局状态），被上下文装配与它的集成用例使用：`kernel/context/prefix_key.go`（`BuildPrefixKey` 生成六格键）与 `application/assembly/integration/context_prefix_*_test.go`（分段归因、`plan` 帧、worktable、env 表）。设计口径见 [`docs/arch/context-prefix-stability-l1.md`](../../../docs/arch/context-prefix-stability-l1.md) §7。

## 职责

- 计量：`LCPBytes` 求最长公共前缀字节数，`BackoffToRuneBoundary` 把落点回退到合法 rune 边界，`CountChars` 按 rune 计字符。
- 判定：**判据是前缀关系**（`cur.Wire` 是否以 `prev.Wire` 为前缀），不是比率。append-only 的健康轮次里 LCP 小于总长（尾部有新增），ratio < 1 是正常的；失效只由前缀断裂定义。
- 归因：给出首个分叉点的 `byte/char` 偏移、所在段名、消息下标与 role（`Divergence`）。
- 与 `prefix_key` 对撞：键变了 → 失效是预期的（`Expected`）；键没变却断了 → 缺陷（`Unexpected`）。
- 计数：`Counters` 记录请求数、总字符、命中字符、按段未命中字符、expected/unexpected 次数，并按轮与累计两套口径给出。

## 非职责

- 不构造请求、不序列化：采样面必须是**真正要发出去的字节**（`Sample.Wire`），重新序列化测到的只是「我以为的请求」（I1 字节冻结要防的正是这种自欺）。
- 不决定键的内容：键的六格素材由调用方提供（`KeyInput`），本包只做摘要与比较。
- 不判定「该不该压缩/截断」，不写日志、不做统计上报。
- 不并发安全：一次会话的请求是串行的，跨会话各自持有一个 `Probe`。

## 文件

| 文件 | 职责 |
|---|---|
| `probe.go` | `Segment` / `Key` / `MessageRef` / `Sample` / `Counters` / `Divergence` / `Result` / `Probe`（`Observe`、`Last`、`Cumulative`、`Turn`、`Reset`）+ 字节/rune 工具与 `DiffKeys` / `Summary` |
| `key.go` | `KeyInput` → `BuildKey`：六格键的唯一构造点；`Digest`（sha256 前 16 hex，空串返回空串）、`ToolSignature` |
| `probe_test.go` / `key_test.go` | 前缀/回退/累计/重置/键稳定性用例 |

## 核心实现

- `Probe.Observe(turn, cur)`：首次观测恒为 `First`（无参照不判定）；之后 `hitBytes = BackoffToRuneBoundary(cur.Wire, LCPBytes(prev.Wire, cur.Wire))`，若 `hitBytes < len(prev.Wire)` 就是断裂。
- **回退到 rune 边界不是防御性代码**：合法 UTF-8 下字节 LCP 也会停在 rune 中间（U+1F642 🙂 / U+1F643 🙃 共享 3 字节；U+4E2D 中 / U+4E2E 丮 同理）。不回退会把残字节数成 `RuneError`，字符数虚高。
- `BuildKey` 把工具签名**内部排序**后取摘要：发布顺序不确定（map 迭代）时键仍稳定，顺手把「工具定义顺序抖动」从键语义里去掉。
- 键的每一格必须是**世界状态**的函数，不能掺本轮的 query / 时间 / cwd / 打开的文件，否则键随轮变化、前缀永远失效（Aider repo-map 缓存曾因把「本轮提到的文件名」放进 cache key 而每次全量重扫，PR #5556）。
- `Digest("")` 返回空串而不是固定 hash：让「未提供」与「提供了空内容」在键上可区分。
- `assignMiss` 把 `[hitBytes, len(Wire))` 按段名累加；未分段或无段命中时记 `unsegmented`。

## 数据流

```text
装配侧：真实 wire 字节 + 段表（Segment）+ 消息起点（MessageRef）+ 六格键 ─> Sample
Probe.Observe(turn, Sample) ─> Result{HitChars, NewChars, Ratio, Divergence, Expected/Unexpected}
                            └─> Counters：last（本次）/ cum（会话累计）/ turns[turn]（按轮）
```

段名建议与装配顺序一致：`tools / system / project / memory / compact / truth / sentinel / plan / env / worktable / draft / input`。

## 并发与错误语义

- `Probe` 非并发安全，且**零值不可用**（`turns` map 未初始化），必须经 `New()` 构造。
- `Clone()` 深拷 `MissCharsBySeg`，避免调用方改到内部 map。
- `Reset()` 丢弃参照样本与全部计数（切会话或压缩后重置参照）；`Observe` 自身也不 panic 于 `turns == nil`。
- 无锁、无堆外资源；非法字节按 `RuneError` 各计一个字符。

## 扩展方式

新增段名只需在调用方的 `Segments` 里命名（本包不维护白名单）。新增键的一格：改 `Key` / `KeyInput` / `BuildKey` / `DiffKeys` / `Terse` 五处并同步 `docs/arch/context-prefix-stability-l1.md` §4 的六格表——漏掉 `DiffKeys` 会让归因看不到这一格的变化。新增统计口径时优先复用 `Counters`，不要另造第二份计数器。

## Review 指南

- 把 `ratio < 1` 当失效是最常见的误读：正常 append-only 轮次必然 < 1，唯一判据是前缀断裂。
- 采样字节必须是「要发出去的」，出现重新 marshal 后测量即为自欺。
- 键里出现 query/time/cwd/文件名 → 前缀永远失效。
- 段区间用字节偏移（左闭右开），与 rune 计数混用会让归因整体偏移。

## 测试与验证

```text
go test ./kernel/context/prefixprobe/ -count=1
go test ./application/assembly/integration/ -run 'Prefix' -count=1
```

本包关键用例：`TestProbe_AppendOnlyKeepsPrefix`、`TestProbe_UnexpectedMissWhenKeyUnchanged`、`TestProbe_ExpectedMissWhenKeyChanged`、`TestProbe_ThreeRatiosAccumulate`、`TestLCPBytes_MidRuneIsReachable`、`TestBuildKey_ToolOrderIsIrrelevant`、`TestBuildKey_QueryIndependent`。
