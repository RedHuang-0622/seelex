# 子代理生命周期修复方案（定稿 2026-11-25）

**状态**：待实施。决策已锁定，本文只写"怎么改"，不再讨论"改不改"。

**已锁定决策**（用户 2026-11-25）：

| # | 议题 | 选择 |
|---|---|---|
| ① | 正文落点 | **a** —— 给 fork 作业也分配 OutputStore 路径，与 teammate 同构 |
| ② | 读回入口 | 扩 **`bg_manage(op=fetch)`** 支持全文/分页，不新增工具 |
| ③ | 工具面事实源 | **A** —— member 显式声明优先，Agent Profile 只做兜底（= 今天的语义，抽成唯一实现） |
| ④ | 节点记录删除时机 | **accept 之后**才删（fork 面以作业销项为等价事件） |

---

## 1. 一句话

fork 面的正文今天**没有落点**（teammate 面有），所以超过 8KiB 就只剩一个 sha256；把落点补给 fork 面，让 `bg_manage` 能按 offset 读回，记录留到 accept 才删，并把"显式 > Profile 兜底"的装配规则从两处手写收成一处实现。

---

## 2. 现状：三条断点（每条都有落点）

### 断点 1：正文被削三层，且 fork 面零落点

| 层 | 落点 | 行为 |
|---|---|---|
| L1 汇总窗口 | `backend/tool/fork/summary.go:22-33` | `SummaryLineLimit=160` rune/行 × `SummaryMaxLines=30` 行 |
| L2 记录内联上限 | `boot/sessiondapp/sessiond_record.go:59`（`8 << 10`）<br>`:352-394` | 超 8KiB → `Summary` 只留「字节数+sha256」，`ResultJSON` 只留 `text_sha256`+`truncated:true` |
| L3 折回只搬 Summary | `backend/engine/assemble/runtime_subsession_spawner.go:120-124` | `writeWorkerOutput(path, result.Summary)` / `sink.Note(预览)` |

`sessiond_record.go:51-57` 的注释写着正文「归产品自有输出文件（`writeWorkerOutput` 那条路）」，但那条路**只在 `request.OutputPath` 非空时触发**，而 `OutputPath` 只由团队面分配：

- `backend/multiagent/teamwork/output_store.go:66-77`（`JobOutputPath(ctx, role)`）
- `backend/multiagent/teamwork/coordinator.go:209-233`、`items.go:379-450`（派发时分配并塞进 `Spec.OutputPath`）

**fork 面没有 OutputStore，所以正文没有任何落点。** 注释承诺的兜底在这条路上不存在。

连带两个实测吻合：`bg_manage` 回执里的 `output_ref` 指向 `.seelex/.../teamwork/jobs/<role>-<n>.log`（团队面路径），fork 作业没写，盘上不存在；`fork/summary.go` 注释让模型「`read_tool_result` 读回」，但那读的是**工具结果归档**（`application/assembly/snapshot_budget.go`），不是子代理作业正文。

### 断点 2：装配规则散在两处，fork 面只吃 Profile

- `backend/multiagent/team/plugin_assembly.go:31` `ResolvePluginAssembly(explicit, roleOwn)` —— 只管 `plugins` 一个字段；
- `backend/engine/assemble/runtime_subsession_spawner.go:402-427` —— 手写 `plugins` / `tools_policy` / `model_policy` 三格继承（`if member.X == "" { member.X = resolved.X }`）；
- fork 面不经过任何 member 判定，直接吃 Agent Profile。

即：**语义已经是对的**（显式 > Profile 兜底），但实现有两份，fork 面漏接。

### 断点 3：记录在 accept 之前就被删

`backend/multiagent/subagent/conclusion.go:52-70`：写完结论事件（`seelex.subagent.result`）后**删除节点自己的记录文件**，只留内存快照。于是「正文可读窗口」在收口那一刻就关了——比对 `backend/multiagent/teamwork/items.go` 的验收/合并流程还早一整个阶段。

---

## 3. 设计

### 3.1 正文落点（决策 ①a）

**数据形状**：`backend/workunit/ports.go:119 SubsessionSpawnRequest` 增一栏

```go
OutputPath string `json:"output_path,omitempty"` // 本轮正文的产品自有落点；空 = 沿用今天（无落点）
```

**链路**：

1. **分配**：fork 派发处用 `teamwork.OutputStore.JobOutputPath(ctx, key)` 分配，`key` 取 `<subagent-id>`。该函数本身按 key 生成 `<key>-<n>.log`（`output_store.go:66-77`），无需改语义，只是调用方从"role"扩到"subagent id"。
2. **透传**：`boot/sessiondapp/subsession_spawn.go` 把 `output_path` 写进子进程 spec。
3. **落盘（唯一有全文的地方）**：子进程收口 `sessiond_record.finish()`（`:254-292`）里，`OutputPath` 非空则把 `lastText` **全文**写入该文件。boot 侧自带写函数（沿用 `subsession_spawn.go` 现有的文件写路径），**不反向 import assemble**。
4. **记录不变**：`Summary` / `ResultJSON` 仍守 8KiB 口径（记录是"跑到哪"的证据，不是正文第二副本——这条既有判据不破）。
5. **折回**：`runDelegatedWorker`（`runtime_subsession_spawner.go:110-124`）改为「`OutputPath` 非空 → 读该文件全文交给 sink；空 → today 行为」。`result.Summary` 仍用于终态文字。

**失败语义**：写文件失败不吞——记录里留 `output_write_error`，父侧按"无落点"降级到今天的行为，并显式说明降级原因。

**兼容**：老记录/老作业没有 `output_path` → 逐字节走今天的路径。

### 3.2 分页读回（决策 ②）

**关键事实**：`jobs.Record.OutputRef` 就是输出文件路径（Seele `jobs/job.go` 注释：「product renders its receipt's log path from here」）。所以**不需要改 Seele**（`jobs.readRange` 虽未导出，但路径已经给我们了）。

**设计**：

- `bg_manage(op=fetch)` 增三个可选参数：`offset`（缺省 = 该 handle 上次的 `Cursor`）、`max_bytes`、`full`（= 从 0 读到尾，受单次硬上限约束）。
- 实现：**按 `Record.OutputRef` 自己 `os.Open + Seek` 读区间**，不走 `manager.Fetch` 的消费游标（那条路只给增量）。
- 回执字段：`offset` / `next_offset` / `total_bytes` / `has_more` / `output_ref`。
- **兼容**：不带 offset 的老调用行为完全不变（仍是消费式增量）。

**不做**：不新增 `read_subagent_output` 工具——入口只有一个，避免第二套读面。

### 3.3 记录保留到 accept（决策 ④）

**改动**：`conclusion.go` 写完结论事件后**不再删**节点记录；删除动作下沉到收口方。

| 面 | 删除触发点 |
|---|---|
| teammate | `teamwork/items.go` accept 成功（`releaseBinding`）之后 |
| fork | 作业销项 `bg_manage(op=done)` 之后 |
| 兜底 | `goal_close` 第 3 步清会话内容时一并删（`teamwork/coordinator.go:447-452`） |

**不加字段**：不新增 `Retained` 之类的标记——删的动作换个触发点即可，`Record` schema 保持 v1。

**副作用（正向）**：崩溃残留从"已删、无从恢复"变成"记录还在"，S9 恢复链（`runtime_unit_recovery.go`）能直接接管。

### 3.4 装配规则归一（决策 ③A）

新增 `backend/multiagent/team` 里的唯一实现：

```go
// ResolveMemberAssembly：显式声明非空则用显式，否则用 Profile 兜底。
// plugins 走 ResolvePluginAssembly（保序去重）；tools_policy / model_policy 同理。
func ResolveMemberAssembly(declared dto.TeamMember, profile agentprofile.Profile) (dto.TeamMember, error)
```

三个调用点收口：
1. `runtime_subsession_spawner.go:402-427`（删掉手写的那 12 行 if）
2. 团队面派发（`teamwork/coordinator.go` / `items.go` 构造 member 处）
3. fork 面（今天完全没有 member 判定，接入后与上面同源）

**行为不变**（今天语义就是 A），只有两处形态变化：实现从两份变一份；fork 面第一次和 team 面用同一判据。回执（`plugin_face` / `assemblies`）读数因此天然同源。

---

## 4. 改动清单

| # | 文件 | 改动 | 测试 |
|---|---|---|---|
| 1 | `backend/workunit/ports.go` | `SubsessionSpawnRequest` 增 `OutputPath` | 序列化往返 |
| 2 | `backend/engine/assemble/runtime_fork_state.go`（fork 派发处） | 分配 OutputStore 路径并透传 | 派发回执带 `output_ref` |
| 3 | `boot/sessiondapp/subsession_spawn.go` | spec 透传 `output_path` | 单测：带/不带两路 |
| 4 | `boot/sessiondapp/sessiond_record.go` | `finish()` 落全文 + 失败留痕 | 超 8KiB 正文落盘可读回 |
| 5 | `backend/engine/assemble/runtime_subsession_spawner.go` | 优先读落点文件 | 三出口各有用例 |
| 6 | `backend/tool/registry/job_tools.go`（`bg_manage`） | `offset`/`max_bytes`/`full` + 回执字段 | 分页取回全文、边界（0 字节/超尾/正好整段） |
| 7 | `backend/multiagent/subagent/conclusion.go` | 收口不删记录 | 收口后记录仍在 |
| 8 | `backend/multiagent/teamwork/items.go` | accept 后删 | accept 前存在、后消失 |
| 9 | `backend/tool/registry/job_tools.go` / jobs 销项处 | `op=done` 后删 fork 记录 | 销项后记录消失 |
| 10 | `backend/multiagent/team/plugin_assembly.go` | 新增 `ResolveMemberAssembly` | 逐字段优先级表驱动用例 |
| 11 | 三处调用点 | 改调统一实现 | 装配读数不变（回归） |

**规模估计**：新增/改动 ~11 个文件、核心逻辑 ~400 行、测试 ~600 行。跨仓改动 0（Seele 不动）。

---

## 5. 验收判据（可执行）

- **A1**：fork 一个正文 ≥20KB 的子代理 → `bg_manage(op=fetch, offset=0, max_bytes=…)` 分页取回**全文**，本地 `sha256` 与记录里的 `text_sha256` 一致。
- **A2**：`Summary` / `ResultJSON` 仍是 8KiB 口径（修复不得让记录膨胀）。
- **A3**：节点记录在 accept 前存在、accept 后消失；fork 面在 `op=done` 后消失。
- **A4**：`go build ./...` + `go test ./backend/... ./boot/... -count=1` 全绿。
- **A5**：老记录（无 `output_path`）跑一遍 fork，行为与今天逐字一致（回归）。
- **A6**：同一 role 在 fork 面与 team 面拿到的 `plugin_face` 读数一致（本次修复的第一条"统一"证据）。

---

## 6. 分期与顺序

1. **P1 落点**（改动 1-5）——没有它后面都无意义。
2. **P2 保留**（改动 7-9）——让正文在可读窗口内不被提前删。
3. **P3 分页**（改动 6）——读回入口，依赖 P1 的落点。
4. **P4 归一**（改动 10-11）——与前三期正交，可独立合入。

每期独立可发布、独立可回滚。

---

## 7. 风险与回滚

| 风险 | 处置 |
|---|---|
| 磁盘占用：每个子代理作业多一份全文 | 保留窗口到 accept 即删；沿用 `OutputStore` 的 limit 策略；不在记录里双写 |
| 子进程写、父进程读的时序 | 父只在 `Wait()` 之后读（既有唯一读点，不新增第二读点） |
| 删记录改触发点后出现孤儿 | 崩溃残留由 S9 恢复链接管；`goal_close` 兜底删 |
| `bg_manage` 分页与 `Fetch` 语义混淆 | 两套互斥：给 `offset` = 区间读（不动游标）；不给 = 消费式增量（today 行为） |

**回滚**：每期都是"新增可选路径 + 保留旧路径"，回滚 = 不传 `output_path` / 不传 `offset`。

---

## 9. 实施记录（2026-11-25，P1–P4 已落地）

### P1 正文落点

| 文件 | 改动 |
|---|---|
| `backend/workunit/ports.go` | `SubsessionSpawnRequest` 增 `OutputPath` |
| `boot/hostspec/spec.go` | `Execution` 增 `output_path`（随 `--spec` 落盘） |
| `boot/sessiondapp/subsession_spawn.go` | `teammateSpecFor` 搬运请求那一格 |
| `boot/sessiondapp/sessiond_record.go` | 新增 `outputPath` + `persistOutput()`，在 `finish()` 里**先落正文再写终态**；`.partial` 写完改名 |
| `backend/engine/assemble/runtime_subsession_spawner.go` | fork 按 subagent id 分配落点；父侧优先读文件；teammate 面**不再用 Summary 覆盖全文** |

外加两个实现细节（定稿时没写、落地时判定的）：

- **写失败的处理**：不回写 `Record`（那是 schema 变更），改为 stderr 留痕 + 父侧按"无落点"降级到旧行为。降级链本身已把事实说清。
- **先落正文、再写终态**：父侧一拿到 `done` 就去读文件；反过来会出现"记录说完了，正文还没写完"的窗口。

### P2 记录保留

- `subagent_sessions.finalizeLocked`：收口**不再删**节点记录。
- `registry.SetJobRetireHook` / `notifyJobRetired`：与 `SetJobObserver` 平行的窄口，在 `bg_manage(op=done)` retire 成功后触发一次。
- `assemble`：句柄→子代理 id 映射（标题解析太脆）+ `releaseSubagentRecord`；挂钩在 `registerProjectScopedTools` 装配期做一次。
- teammate 面**没有新增**回收点——它本来就有 `clearTeamUnitRecord`（reclaim）与 `clearTeamUnitRecords`（team close）两处。

### P3 分页读回

- `bg_manage(op=fetch)` 增 `offset`（指针型：`0` 与"没给"必须分开）/ `max_bytes` / `full`。
- 实现 `backend/tool/registry/job_range.go`：自己 `os.Open + Seek` 读区间，**不推进消费游标**，Seele 一行未改。
- 回执新增 `output_ref / offset / next_offset / total_bytes / has_more`。
- **顺手修掉一个真 bug**：按字节切页会切在 UTF-8 字符中间，半个汉字经 JSON 变成 U+FFFD（每页多 4 字节、`total_bytes` 与拼回长度不自洽、正文在接缝处变乱码）。现在读侧回退到 rune 边界，代价是每页最多少 3 字节。

### P4 装配归一

- `team.ResolveMemberAssembly` 成为唯一裁决：**显式声明非空则用显式，否则 Profile 兜底**；`SystemPrompt` 例外，永远归 Profile（提示词是身份，计划片段盖不掉）。
- `DispatchSubagentUnit` 里手写的 12 行 `if` 换成一次调用。

### 验收状态

| 判据 | 状态 |
|---|---|
| A1 ≥20KB 正文全文取回 | 单元级已覆盖（72KiB 落盘 + 分页拼回 + 父侧读回）；**端到端待宿主重启后实测** |
| A2 记录不膨胀 | ✅ `Summary`/`ResultJSON` 口径未动，旧用例照旧校验 8KiB |
| A4 build + 全量单测 | ✅ `go build ./...` 与 `go test ./backend/... ./boot/... -count=1` 全绿 |
| 跨仓改动 0 | ✅ Seele 未改（`OutputRef` 已给路径，无需导出 `readRange`） |

**行为变更（旧用例已按新契约改写）**：收口不再删节点记录。受影响的是
`runtime_subagent_recovery_test.go`（1 条）与 `subagent_persist_test.go`（2 条），
判据从"收口后记录必须消失"改为"收口后记录必须还在，删在销项/会话清理"。

## 8. 明确不做

- 不提高 8KiB 记录内联上限（记录不是正文副本，这条判据不动）
- 不新增 `read_subagent_output` 工具（统一走 `bg_manage`）
- 不改 fork 面的 plan-less / 无 worktree 设计
- 不动 `fork_subagents` 的"受理即返回、用 bg_manage 取回"契约
