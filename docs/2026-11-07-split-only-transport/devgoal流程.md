# Workflow: split-only 传输路径退役 + 会话运行中用户输入重复修复

## 元信息

- 日期: 2026-11-07
- 规模: 深度
- 需求（用户原话归纳）:
  1. split 形态下"政令不出 gui"依旧：会话运行中，用户自己输出的消息在 GUI 会话流里**重复出现**（截图证据：同一条用户输入先以回显出现、后再次以正式行出现，悬停显示"这一轮还没有 LLM 回执"）；
  2. 干掉 mono 传输路径——用户判断 mono 虽然没问题，但双份传输实现会持续分走 split 的修复注意力；
  3. 用 headless / TUI + 探针 + 实机真 API 验证 split 流式事件通路（gap / 重拉 / 重复投递），据实测结果改进。
- 用户裁决（启动声明，2026-11-07）:
  - 规模 = 深度；
  - mono 边界 = **全仓只留 split**：删掉全仓 mono 前端形态（含 tui/headless 的 mono 装配），`-topology=mono` 只保留给 backend。
- 硬约束（来自仓库 MEMORY.md / AGENTS.md）:
  - Bugfix 铁律：先复现（红）→ 修复 → 重跑复现（绿）→ 沉淀回归测试；禁止未复现先改；
  - §8 复用与单一实现纪律：交付必须列删除清单（文件:行 → 唯一位置）；
  - §9 契约优先：先契约与下游影响矩阵，再迁移实现；
  - GUI 前端 JS 尽量零改动不是本次目标，但渲染层 dedup 语义变更必须同步 `docs/gui/` 协议文档。

## 子 Skill 清单

- G: front-review → [front-review.md](./front-review.md)
- O: devplan → [plan.md](./plan.md)（待做）
- A0: soft_eng_plan → soft-eng-plan.md（待评估）
- A1: code-impl → code-changes.md（待做）
- A2: test-suite → test-report.md（待做）
- L: finish-review → finish-review.md（待做）

## G: Goal ───────────────────────────────────

> 委托: front-review | 输出: [front-review.md](./front-review.md)

### 目标拆解

**主目标**：split 成为唯一前端传输形态，且运行中用户输入不再在 GUI 重复出现；实测数据背书改进。

| # | 子目标 | 验收标准（可测量） | 优先级 |
|---|-------|------------------|-------|
| G1 | 运行中用户输入重复修复（根因 1/2/3，见 front-review §一） | 5 条红测全绿：running 中事件丢失仅 1 行、liveTurn 卡死不阻塞回收、重灌后 client_msg_ids 保留、重放不重置认领、判据统一；既有 9 个回归用例同绿 | P0 |
| G2 | mono 前端形态退役（15 项清单，backend mono 保留） | 删除清单逐项落地（删 6 文件组 + 1 迁移 + 判据翻转 + 注释/文档）；`go build ./...`、`go vet ./...`、`go test ./boot/... ./test/ -count=1` 全绿；交付带 文件:行 → 唯一位置 删除清单 | P0 |
| G3 | driver/port 宽接口四组去留裁决落地（mono_only.go 删除前提） | 裁决写入 plan.md 并执行；不出现"台账说没有、声明还在"的中间态 | P1 |
| G4 | 实机真 API 探针验证 split 流式通路 | headless/TUI + 真 API 跑流式回合；采集 gap/Dropped/重拉/重复投递读数；结论写入 test-report.md，改进项回填 | P1 |

### 成功标准

- [ ] 功能：运行中提交的输入在会话流只出现一次（红测钉住）；GUI/tui/headless 无 mono 形态可走
- [ ] 质量：`gofmt -l .` 空、`go vet ./...` 零告警、`go test ./... -count=1` 全绿、前端 `node --test gui/frontend/dist/*.test.mjs` 全绿
- [ ] 结构：交付列出删除清单（文件:行 → 唯一位置）；同一判据（文本匹配）只出现在一处
- [ ] 兼容：`-topology=mono` 对 backend 语义逐字不变；test/ 既有 live 冒烟改走 split 端口后仍可跑

### 非目标（明确不做）

- split 流控参数调优的全部工作（hub QueueCap 等）——只按 G4 实测数据做有证据的最小改进
- `boot/sessiondapp` 与 mono backend 共用的 Init* 装配重构——本次只改措辞
- store/ 领域拆分相关任何动作

### 前置审查摘要

> 详见 [front-review.md](./front-review.md)

核心结论：重复 bug 的根因 1 是**运行中乐观行未被认领 + liveTurn 卡死使空闲回收永不触发**（split conversation.chat 无 raw turn.started → `liveTurn.input=""` → 逐字节匹配恒 false）；根因 2 是 split 独有的 client_msg_id 四条丢失面（`dto.QueueItem` 无字段、`RecoverInputs` 无身份、`host_turn.go` 不带、`p4.go:333` 静态 id）。今天 `9f7dcb8a` 只修了空闲态，运行中正是留出的口子。mono 退役面 15 项已列全，关键边界：`boot/monoapp` 不能整包删（backend mono 活在 `app.go`）。

## O: Options ────────────────────────────────
> O0: dev-goal 历史经验检索 | O1-O3 委托: devplan | 输出: [plan.md](./plan.md)

### O0: 历史经验参考
> 🔍 搜索范围: memory/（auto-memory）+ docs/2026-11-05-session-event-authority-and-board-domains/plan.md + hot-session-attach 全链

| 来源 | 相关经验 | 对本次的启示 |
|------|---------|------------|
| memory/hot-session-attach-plan.md | 会话重复真根因已修过空闲态（9f7dcb8a：normalizeText 内容网 + baselineIDs 排除 + 空闲回收）；**用户定案"勿再新增靠正文猜身份的补丁"，稳定身份才是方向** | 运行中回收不得再扩内容网；主修方向应是 client_msg_id 贯通（front-review 根因 2） |
| memory/hot-session-attach-plan.md | Attach 协议 B1-B4 已全部 commit（至 925e8f29）；B3c 前端 JS 零改动（Go 驱动侧 boardview 接 attach）；书签 source_seq 与推送 seq 是两条坐标轴不许互比 | G1 修复不得破坏 attach 书签/游标语义；切会话空窗已由板侧重放环闭合 |
| memory/hot-session-attach-plan.md | 遗留疑点：sessiond 内存 view 占位行 `turn:X:assistant` commit 后是否改名 message-N 未确证——"若再次复现优先查这条" | 列入 G1 排查项（重复行可能含占位行改名链路） |
| docs/2026-11-05-.../plan.md:933 | `client_msg_id` 已在 turn.on / interaction.answer 承担幂等键，不在 conversation.chat 再造文本去重 | 根因 2 的修复是**贯通**既有幂等键，不是新判据 |
| memory/hot-session-attach-plan.md | guidev 真机机制已建成：`启动 GUI.bat`、hub `--debug-endpoint` + `debug rpc`、`SEELEX_LIVE_EVENT_PROBE=1`、绝对 --store-path 坑 | G4 探针验证直接复用 guidev 底座，不新建机制 |
| memory/teammate-glance-toolkind-batch.md 等 | 多个批次未 commit——工作树有大量未提交改动叠着 | A 阶段 commit 必须按主题分离，先核对 `git status` 文件面 |

### 方案摘要
> 详见 [plan.md](./plan.md)

| 方案 | 核心思路 | 主要风险 |
|------|---------|---------|
| A（推荐） | 身份贯通优先、五段分批：dto/host_turn 补 ClientMsgIDs → hubclient/gui 透传 → 前端身份认领+liveTurn 卡死解除 → mono 退役 3 commit → guidev 实机探针 | 旧崩溃队列数据无新字段（退化路径=既有正文一对一认领，不新建判据） |
| B | 先退役 mono 再修 bug | 用户最痛的 bug 推迟；退役与 live 冒烟改造交叉 |
| C | 一次性大交换 | 违反 §9.6 每批一个可解释能力；不可单独回滚 |

**推荐理由**：bug 最早修 + 身份贯通符合用户已定案方向 + 每批独立红→绿/回滚 + 退役后的 live 冒烟改造与 G4 实机验证共用同一套 split 装配。
**最大风险**：dto.QueueItem 持久化旧数据无身份——退化为现状而非更糟，前端保留既有退化认领路径。
