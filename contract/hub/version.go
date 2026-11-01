// Package hub 是控制板（hub）与驱动（driver）、会话宿主（session host）之间的
// 线协议契约：身份（UPID / HubUPID）、写权（Lease）、观察者（Observation）、
// 会话索引项（SessionEntry）、错误码、方法名，以及 JSONL 帧编解码。
//
// 依赖方向：本包只依赖 Go 标准库。它是 contract 层的纯形状定义，
// 不得 import backend/ 或 application/ 下的任何实现包（契约不得反向依赖实现）。
//
// 实施依据：docs/arch/session-split-implementation-spec.md §1（D9/D10/D15/D16/D25）
// 与 §3「终态契约冻结项」；背景见 docs/arch/control-board-and-driver-api.md。
package hub

// ProtoVersion 是控制板 / 驱动 / 宿主之间唯一的协议版本常量（决策 D25）。
//
// 四产物共享 internal/buildinfo.Version，但**协议版本只此一处**：帧头 v、
// HubUPID.ProtoVersion、endpoint 文件的 proto_version 全用这个值。
// 不匹配时的唯一处置是显式拒绝（VERSION_UNSUPPORTED），不猜、不降级。
//
// 版本史（每次只记"为什么升"，不记流水）：
//   - v1：P1/P2/P3 的四张方法表（36 个方法名）+ 帧 v1。
//   - v2：**新增两个只读方法** `session.snapshot` / `session.history`
//     （P4 `wi-p4-driver-read`，形状见 `read.go`）。升版理由只有"新增方法名"
//     一条：旧板子认不出这两个名字，必须让它显式回错（VERSION_UNSUPPORTED /
//     UNKNOWN_METHOD），而不是让驱动把空回执当成"看到了内容"。
//     已上线的 36 个方法名、帧字段与 13 个错误码**零改动**（只加不删，D25）；
//     `interaction.answer` 早就在 v1 的方法表里，本轮只是把它从"声明未实现"
//     接到真的裁决，**不构成**升版理由。
//   - v3：**审批事实成为单一真相面**（P5 `wi-p5-approval-truth`）。
//     `ApprovalEventPayload`（`hostevents.go`）新增**可选**字段 `interaction`
//     （`InteractionView` 的可读投影：question/options/risk/tool/preview/timeout），
//     `approval.opened/closed` 也由此进入推送流。升版理由：这个字段是**跨进程
//     事实的一部分**——板子重启后要靠它把待批卡重建出来（只带 decision_id 时
//     `session.snapshot` 的 `interaction` 只能为空，人拍不了板）；旧板子读不懂
//     它就会静默丢投影，变成"卡在但没选项"，所以必须显式拒绝而不是降级。
//     依旧是**只加不删**：方法名一张未动，帧头、身份、13 个错误码零改动，
//     `interaction` 缺席的老宿主照旧能被接受（重建不出选项表，但事实在）。
//   - v4：**审批卡片带十字段提案**（P5 `wi-p5-proposal`）。
//     `InteractionView`（`read.go`）新增**可选**字段 `proposal`：HITL 十字段
//     （intent/lineage/touches/blast_radius/reversibility/rollback_plan/
//     evidence_refs/cost/idempotency_key/expires_at）的原样 JSON，事实源是
//     `contract/protocol.Proposal`。升版理由与 v3 同一把尺：这个字段是
//     "这张卡凭什么让人拍板"的一部分——旧板子读不懂它就只会渲染出
//     question/options 一堆按钮而没有证据面，人会照着语气点头（rubber-stamp），
//     这正是 HITL §3.1 I2 要禁止的半懂状态，所以显式拒绝而不是降级。
//     依旧**只加不删**：方法名一张未动，帧头、身份、13 个错误码零改动；
//     `proposal` 缺席（老宿主 / 老数据）照旧能被接受，读面如实显示"提案没带上来"。
//   - v4：**孤儿审批的人工处置口**（P5 `wi-p5-orphan`）。新增两个驱动→板方法
//     `orphan.list` / `orphan.dispose`（形状见 `orphan.go`），并对
//     `ApprovalEventPayload` 追加**可选**字段 `host_upid`（开这张卡的那一任宿主
//     身份：孤儿判定要能指名"谁的卡"，老数据没有它就按 epoch 判）。
//     升版理由与方法名同源：旧板子认不出这两个名字，只能回 UNKNOWN_METHOD——
//     让它显式回错，而不是让驱动把"没人管"误当成"没有孤儿"。
//     同时新增两条宿主动作事实 `approval.voided` / `approval.reattached`
//     （处置结果必须落盘，否则重启后作废过的卡会复活）。**只加不删**。
const ProtoVersion = 4
