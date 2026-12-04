# 实现方案：split-only 传输退役 + 运行中用户输入重复修复 + 实机探针验证

日期：2026-11-07 ｜ 规模：深度 ｜ 前置：[front-review.md](./front-review.md) ｜ O0 经验：[devgoal流程.md](./devgoal流程.md)

## 设计目标

1. 会话运行中用户输入在 GUI 只出现一次（身份收敛，非正文猜测）；
2. 全仓前端形态只留 split（backend mono 保留），mono 双份传输实现退役；
3. guidev 实机真 API 探针给出 split 流式通路读数，改进有证据。

硬约束（O0 检索所得，全方案服从）：不新增"靠正文猜身份"的补丁；client_msg_id 幂等键只贯通不重构；不破坏 Attach B1-B4 书签语义；每批一个可解释能力（§9.6）。

## 设计模式选择

| 模式 | 语言实现 | 应用位置 | 理由 |
|------|---------|---------|------|
| 契约先行（§9） | DTO 字段 + omitempty | `contract/dto.QueueItem` | 身份跨进程，只能放零依赖契约层 |
| 端口不变（结构满足） | 既有 `port.*` | hubclient/gui | 修身份贯通不加新万能接口 |
| 判据唯一化（§8.3） | 函数合并 | 前端 `textUserMatch` → `normalizeText` | 同一文本匹配判据不得两处 |
| 死亡登记（§10.2.7） | 兼容台账 | mono 退役每一处转发/门禁 | 删除面必须有归零命令 |

## 方案对比（3 种）

| 维度 | 方案 A：身份贯通优先、四段分批 | 方案 B：先退役后修 bug | 方案 C：一次性大交换 |
|------|------------------------------|----------------------|---------------------|
| 核心思路 | G1 按根因 2→1→3 顺序修（契约→后端→前端），再 G2/G3 退役，最后 G4 实机 | 先删 mono 消掉双份实现，再修 split bug | bug+退役+宽接口裁决合并一个大迁移批 |
| 耦合度 | 低——每批只动一个域（dto→conversation→前端→boot） | 中——退役与 bug 红测交叉（退役改动 `test/` live 冒烟装配，恰是 bug 实机验证要用的面） | 高——一次动 contract/boot/gui/test 四域 |
| 内聚性 | 高——身份贯通是单一语义贯穿 | 退役批内聚，但 bug 修复被推迟两个批次 | 差 |
| 可测试性 | 好——每批有独立红测；9f7dcb8a 的 9 个回归用例全程守护 | 好——退役后红测只需钉 split | 差——一次验证面太大 |
| 实现成本 | 中（约 5 批） | 中（也是 5 批，但用户最痛的 bug 靠后） | 低（批数少）但单批巨大 |
| 改动面 | contract 2 文件 + application 3 + hubclient/gui 3 + 前端 2 + boot 删 6 组 | 同 A 但顺序倒置 | 全部一次 |
| 可回滚性 | **好**——每批独立 commit 可单独 revert | 好 | 差——无法单独回滚身份贯通 |
| 风险 | dto 持久化旧数据无新字段（退化路径见下） | bug 在退役期间继续复现 | 违反 §9.6"每批只移动一个可解释能力"，review 面爆炸 |

**推荐：方案 A**。理由：用户最痛的 bug 最早修；身份贯通是用户已定案的方向（O0：勿再靠正文猜身份）；每批可独立红→绿、独立回滚；退役放在 bug 修复后，`test/` live 冒烟改造（清单 #11）恰好和 G4 实机验证共用同一套 split 装配，不做两次。

**最大风险**：`dto.QueueItem` 补字段后，**旧崩溃队列数据没有身份**——重灌仍会产出无 client_msg_ids 的用户行。处置：前端保留既有"一对一正文认领"作为无身份行的退化路径（既有用例 `conversation-pending-submission-regression.test.mjs` 已钉），不新建判据；身份缺失退化为现状而非更糟。

## 核心接口/契约草图

```go
// contract/dto/queue_item.go —— 唯一新增契约字段（wire 兼容：omitempty，旧读端忽略）
type QueueItem struct {
    // ... 既有字段不动 ...
    ClientMsgIDs []string `json:"client_msg_ids,omitempty"` // 持久化队列行的提交身份
}
```

```go
// application/assembly/host_turn.go —— host.deliver 路径补身份（不再只带 DisplayInput）
type Request struct {
    DisplayInput string
    ModelInput   string
    ClientMsgIDs []string // 新增：贯通到 raw turn.started 的身份来源
}
```

```js
// gui/frontend/dist/client-state.js —— 身份认领函数（唯一新增前端判据）
// pending 认领改为两级：client_msg_ids 命中（身份，权威）→ 无身份时退化一对一正文（既有）
claimPendingByIdentity(authorityIDs, messageID) // 不新增任何内容比对函数
// liveTurn 卡死解除：durableTurnAcked 增加身份命中分支；textUserMatch 并入 normalizeText
// 空闲回收条件 !running && !liveTurn 的 liveTurn 改为"回合终态即清"（turn.completed / 权威行落地）
```

### 下游影响矩阵（§9.4）

| 变更 | 生产者 | 消费者 | 存储/wire | 前端 | 兼容 |
|---|---|---|---|---|---|
| QueueItem.ClientMsgIDs | conversation/queue.go 持久化与 RecoverInputs | sessiond 恢复、视图投影 | 队列 jsonl 加字段 | 用户行 client_msg_ids 恢复 | omitempty；旧数据无字段=现状退化 |
| host_turn Request.ClientMsgIDs | hubclient p4 提交侧 | sessiond host.deliver、raw turn.started | hub 帧 payload 加字段 | liveTurn 身份自举 | 老驱动不带=现状（request_id 对齐修复受益但不强依赖） |
| p4.go 静态 id 治理 | gui startTurn 透传 | hub 幂等表 | ClientMsgID 值变化 | — | hub 幂等表按 id 去重，id 变唯一即修复"同文第二次被当重放" |

## 实现步骤（方案 A，五批）

| # | 批次 | 文件 | 红测先行 |
|---|------|------|---------|
| 1 | G1a 契约+后端身份贯通 | `contract/dto/queue_item.go`、`application/conversation/queue.go`、`application/assembly/host_turn.go` | Go：重灌后 client_msg_ids 仍在；同 sessiond 两条同文提交权威行 === 2 |
| 2 | G1b hubclient/gui 透传 | `driver/hubclient/workspace.go:333`、`gui/driver_deps.go:1103-1120` | Go：提交链 ClientMsgID 端到端非静态 |
| 3 | G1c 前端收敛（身份认领+卡死解除+判据统一） | `gui/frontend/dist/client-state.js`（textUserMatch 并入 normalizeText） | node:test 5 条（front-review §一红测方向），既有 9 回归同绿 |
| 4 | G2+G3 mono 退役（front-review §二清单 1-13，3 个 commit：删装配/迁 TUI 入口+判据翻转/文档注释）+ 宽接口裁决后删 `mono_only.go` | boot/monoapp、driver/hubclient、driver/port、test/ | `go build ./...` + `go vet` + `go test ./boot/... ./test/`；逐项归零命令 |
| 5 | G4 实机探针验证 | guidev（复用 `启动 GUI.bat` + `--debug-endpoint` + `SEELEX_LIVE_EVENT_PROBE=1`） | 读数表（见测试策略），结论回填改进 |

## 测试策略

- 单元/集成：上述每批红测；`go test ./... -count=1`；`node --test gui/frontend/dist/*.test.mjs`（1157 用例基线）。
- 实机（G4，guidev 底座）：headless/TUI 驱动 + 真 API 跑 ≥10 个流式回合（长短混合、含队列提交与一次 sessiond 重启），采集：
  - `hubclient.Dropped()` 计数、`local.gap`/`gap` 帧数、`acceptSnapshot` 触发次数、`resync.required` 次数；
  - 每回合用户行数 === 1（DOM + 账本双面）；占位行 `turn:X:assistant` 改名疑点一并取证；
  - 判定线：0 重复、0 gap 风暴、重拉次数 ≤ 回合切换数；超标则按读数回改（只允许改参数/身份面，不扩内容网）。

## 回滚方案

- 每批独立 commit，按批次 revert；
- QueueItem 新字段 omitempty：回滚读端无感；写入端回滚后旧读端忽略多余字段；
- mono 退役若需回退：`-topology=mono` 逃生口本就保留给 backend，前端回退 = revert 退役 commit（删除清单即回退清单）。
