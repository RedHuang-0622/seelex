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
//
//   - v1：P1/P2/P3 的四张方法表（36 个方法名）+ 帧 v1。
//
//   - v2：**新增两个只读方法** `session.snapshot` / `session.history`
//     （P4 `wi-p4-driver-read`，形状见 `read.go`）。升版理由只有"新增方法名"
//     一条：旧板子认不出这两个名字，必须让它显式回错（VERSION_UNSUPPORTED /
//     UNKNOWN_METHOD），而不是让驱动把空回执当成"看到了内容"。
//     已上线的 36 个方法名、帧字段与 13 个错误码**零改动**（只加不删，D25）；
//     `interaction.answer` 早就在 v1 的方法表里，本轮只是把它从"声明未实现"
//     接到真的裁决，**不构成**升版理由。
//
//   - v3：**审批事实成为单一真相面**（P5 `wi-p5-approval-truth`）。
//     `ApprovalEventPayload`（`hostevents.go`）新增**可选**字段 `interaction`
//     （`InteractionView` 的可读投影：question/options/risk/tool/preview/timeout），
//     `approval.opened/closed` 也由此进入推送流。升版理由：这个字段是**跨进程
//     事实的一部分**——板子重启后要靠它把待批卡重建出来（只带 decision_id 时
//     `session.snapshot` 的 `interaction` 只能为空，人拍不了板）；旧板子读不懂
//     它就会静默丢投影，变成"卡在但没选项"，所以必须显式拒绝而不是降级。
//     依旧是**只加不删**：方法名一张未动，帧头、身份、13 个错误码零改动，
//     `interaction` 缺席的老宿主照旧能被接受（重建不出选项表，但事实在）。
//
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
//
//   - v5：**孤儿审批的人工处置口**（P5 `wi-p5-orphan`）。新增两个驱动→板方法
//     `orphan.list` / `orphan.dispose`（形状见 `orphan.go`），并对
//     `ApprovalEventPayload` 追加**可选**字段 `host_upid`（开这张卡的那一任宿主
//     身份：孤儿判定要能指名"谁的卡"，老数据没有它就按 epoch 判）。
//     升版理由与方法名同源：旧板子认不出这两个名字，只能回 UNKNOWN_METHOD——
//     让它显式回错，而不是让驱动把"没人管"误当成"没有孤儿"。
//     同时新增两条宿主动作事实 `approval.voided` / `approval.reattached`
//     （处置结果必须落盘，否则重启后作废过的卡会复活）。**只加不删**。
//
//   - v6：**子会话隔离上线**（阶段 5 版本面，`wi-m5-version` 收口）。
//     这一版把阶段 1–4 已经在方法表里登记、也已经在实现里跑通的那一面**变成线上
//     可观察的形状**：`execution.subagent_list`（驱动读子代理列表，纯读、幂等、
//     只按会话过滤）、`host.subsession.progress`（宿主 → 板的增量进度帧，幂等键
//     是 (sub_id, seq)，不建 pending、不进事件库）、`host.subsession.spawn`
//     （板 → 宿主的派生命令；与既有的 `host.subsession.spawned` 事实**只差一个
//     字母、方向相反**，`subsession.go` 开头点名过这一格最容易写错）；
//     `SessionEntry` 新增可选投影 `subsessions[]`（每行 `SubsessionSummary`，身份段
//     `SubsessionIdentity` 平铺，与 `spawned` 上报同一份形状）；驱动侧的四个会话
//     控制口（enter / input / cancel / evict）走的是**既有**名字
//     （`session.resume` / `turn.on` / `turn.off` / `session.evict`），不新增方法名。
//     升版理由因此**不再是"新增方法名"**——方法总数仍是 43（`hub_test.go` 逐张表
//     钉着，一张未增），而是**字段与投影的语义**：v5 的板子认得出这些帧、版本校验
//     也过得去，但它没有 `subsessions` 这一格，会把"这个会话有 3 个在跑的子代理"
//     静默渲染成"没有子代理"；读不到 `SubsessionIdentity` 的老宿主则让归属栏整段
//     空着。半懂状态比直接拒绝更难查（与 v3/v4 同一把尺），所以宁可让它显式回
//     VERSION_UNSUPPORTED，也不要让它"看起来对"。
//     同一版顺手修掉一个已知 API 瑕疵（阶段 3 实测）：`SubsessionSummary.UpdatedAt`
//     从 `time.Time` 改成 `*time.Time`——零值过去会被序列化成
//     `"0001-01-01T00:00:00Z"`（`omitempty` 对 `time.Time` 不生效），读面只能把
//     "从没更新过"渲染成一个具体时刻。改指针后 nil **不落键**，缺失就是缺失。
//     依旧**只加不删**：帧头 `v`、`HubUPID` 四段、13 个错误码零改动；老宿主不发
//     `subsessions` / 身份段的，照旧被接受（投影为空，`SubsessionCount` 照旧）。
//
//   - v7：**整台机器收工**（P2 `residency-cascade`）。新增一个驱动 → 板方法
//     `board.shutdown`（请求 `{mode: drain|force, timeout_ms}`，回执
//     `{accepted, hosts[], mode}`，形状见 `shutdown.go`）。
//     升版理由与 v2/v5 同源：旧板子认不出这个名字，只能回 UNKNOWN_METHOD ——
//     让它**显式回错**，而不是让托盘"退出"看起来点过了、实际上一台机器都没收。
//     为什么必须是新方法而不是复用 `host.drain`：后者是**逐宿主**且由板发给宿主的
//     命令，驱动手里没有"板上有哪些宿主"的全集（也不该自己算一个）；板级自退需要
//     驱动能表达"这次是整台机器收工"，并把收尾顺序交给板（它才是宿主集合的 owner）。
//     同一版把 P0 的两块承载可观测（`hosts[]` / `frontends[]`）与 `host.heartbeat`
//     的 `phase` 格写进线上形状：v6 的板子认得出这些帧、版本校验也过得去，但它没有
//     这两块，会把"3 个会话在跑、2 个前端连着"静默渲染成"什么都没有"。
//     **只加不删**：既有 43 个方法名、帧头 `v`、`HubUPID` 四段、13 个错误码零改动；
//     `board.shutdown` 的失败复用 `CAPABILITY_MISSING` + remedy，不新增错误码
//     （`errors.go` 仍是 13 个）。
//
//   - v8：**板 → 宿主的单元调用隧道**（W4 的前置，决策 D22）。新增一个板 → 宿主方法
//     `host.invoke`（请求 `{method, params}`，回执 `{result}`，形状见 `invoke.go`）。
//
//     为什么是一条隧道而不是 26 条方法（这一点**推翻了 plan §8.3 的估算**）：
//     105 个前端方法里有 89 个要落到 owner，而 owner 住在 sessiond 进程里；缺口不是
//     "协议方法太少"，而是**没有任何一条能把调用送进 sessiond 并取回结果的通路**
//     （实测见 docs/.../w1-contract-census.md §11：板侧读面只有 Snapshot/History 两个
//     方法，且今天还是板自己链 store 查库）。逐条新增方法名会把"板与宿主之间"的调用
//     变成跨版本契约的一部分——可它们同机、同产物、同一个 install_id，本来不需要
//     逐方法兼容；逐条新增只会让方法表与兼容矩阵一起膨胀，而仍然解决不了"取回结果"。
//
//     隧道的边界写死在两处：宿主只答**注册过**的方法（未注册 → METHOD_NOT_IMPLEMENTED），
//     板只转**自己方法表里**有的方法。所以它不是任意透传。参数与结果各自是一段原始
//     JSON，形状属于 unit，协议不为它们背书（与 v3/v4/v5 同一把尺：协议只钉它必须
//     钉住的东西）。
//
//     升版理由：旧板子/旧宿主认不出这个名字。**只加不删**：既有方法名、帧头 `v`、
//     `HubUPID` 四段、13 个错误码零改动。
//
//   - v9：新增驱动 → 板方法 `goal.pause` / `goal.continue`。两者只写 pull 通道
//     的续跑位，不中断当前回合，也不立即发行；执行体仍在 sessiond 的
//     `application/goal`，板只负责路由到已注册宿主。
//
//     **只加不删**：既有方法、帧头、身份与 13 个错误码不变。旧板子认不出名字时
//     只能显式回 UNKNOWN_METHOD，不能静默成功。
//
//   - v10：P1 纯读面批量上线：`tool_record.board`、`reference.tool_result`、
//     `role_session.read`。三者都通过 `host.invoke` 落到 sessiond owner；
//     板只做归属路由，不复制账号、工具台账或角色会话状态。
//
//   - v11：P1 续接账户读面与工作区只读面：
//     `account.list` / `account.select` / `account.balance` 以及聚合方法
//     `workspace.read{op}`。账户只下发非秘密投影，API key 只以
//     `api_key_set` 布尔出现；工作区写面仍未上线，继续等待 P4 的权限档与审计。
//     **只加不删**：既有方法、帧头、身份与 13 个错误码不变。
//
//   - v12：P2 conversationunit 搬迁：`queue.reorder` / `queue.recall`、
//     `session.edit_and_fork`、`history.search` 与
//     `conversation.{view,chat,recover}`。这些方法只把既有 application owner
//     接成第二个调用点；队列顺序、编辑分叉原子性、检索预算与恢复状态分类
//     仍在 sessiond。**只加不删**。
//
//   - v13：P3 policyunit 搬迁：`policy.read` / `policy.write` 按 op 映射既有
//     `SwitchApplication` 与 `RoleApplication` 方法。板只转发，权限判定仍在宿主。
//     **只加不删**。
//
//   - v14：P4 工作区写/媒体/工作项/定时任务搬迁：
//     `workspace.write`、`media.{attach,resolve,read}`、
//     `work_item.{board,write}`、`schedule.{list,edit}`。方法映射既有 owner；
//     会话提交继续复用 `turn.on` 与媒体引用。**只加不删**。
//
//   - v15：P5 受限搬：账户详情/增改删/窗口与
//     `ssh.user_spaces` / `ssh.set`。账户与 SSH 回执只含非秘密字段。
//     **只加不删**。
//
//   - v16：P6 会话生命周期补齐：`session.fork/delete/archive/meta`，
//     delete 与 evict 保持不同语义。**只加不删**。
//
//   - v17：`policy.changed` 板 → 驱动通知上线。写成功后推送同一会话与 op；
//     策略真相仍在宿主，通知不携带第二份策略状态。**只加不删**。
//
//   - v18：`media.attach` 改为有界分块上传：`upload_id/offset/finish`，
//     单帧 512 KiB、总图 5 MiB；sessiond 拼接后只在 finished 帧调用媒体 owner。
//     旧的一帧整图形状不再兼容，两侧必须同版本。**只加不删**。
//
//   - v19：会话事件所有权迁移。新增 `host.event.publish`（宿主实时事件只进
//     会话 lane，不写 hub 事件库）与 `session.events`（从 sessiond 的持久
//     message 事件源按 source_seq 有界补读）；新增 board live payload 与双水位
//     source_seq/persisted_seq。
//
//   - v20：workspace 审计下移到 sessiond，并给 `host.invoke` 增加由 hub 注入的
//     actor 元数据。`workspace.write` 回执新增权威 workspace ID 与显式的
//     audit/settings 降级字段；旧端不得把这些缺失静默当成成功。`host.append`
//     从本版起只返回迁移错误，会话事实与 host facts 的唯一写者是 sessiond。
//
//   - v21：新增 `host.subsession.reclaim`。team owner 停止 teammate/WorkItem
//     作业后，只能把待回收 session 交给 hub；hub 按持久团队计划与绑定账本校验
//     归属，再在无写权域中幂等回收。旧端认不出该名字时必须显式失败。**只加不删**。
//
//   - v22：新增 `frontend.close`。hub 按 hello 在线身份吊销调用方 frontend
//     连接，并在回执出线后终止其 PID；`board.shutdown` 同样按 sessiond →
//     frontend → hub 的全局顺序收尾。**只加不删**。
//
//   - v23：新增 `session.attach`（B3，形状见 attach.go）。驱动回会话改为一次
//     原子挂接：回执同时带基线一屏 + 宿主视图现场 + 水位（source_seq 坐标）+
//     书签之后的持久补读页 + 当前宿主期号；缓存期号不匹配时回执显式要求整份
//     重装（resync=full）。升版理由与 v2 同一把尺：旧板子认不出这个方法名，
//     必须让它显式回 UNKNOWN_METHOD，而不是让驱动退回三段式切换还自以为成功。
//     **只加不删**：既有方法、帧字段、错误码零改动。
//
//   - v24：`session.attach` 参数新增可选 `no_wake`（bool，缺省 false）。true =
//     后台书签轮询：宿主未绑定时板子直接回 HOST_UNREACHABLE，**不得**拉起宿主
//     进程——被 LRU 淘汰的会话若被轮询唤醒复活，会出现"唤醒↔淘汰"死循环。
//     可选字段新增、向后兼容；旧驱动不带该字段时语义与 v23 完全一致（前台，
//     照常唤醒）。**只加不删**。
//
//   - v25：新增 `execution.subagent_detail`（形状见 subsession.go 的
//     SubagentDetailParams）。split 形态下工作台「后台任务」（`async:<句柄>`）与
//     子代理节点行的详情弹窗此前没有数据来源：详情数据（会话记录/上下文/打点/
//     async 输出尾）只存在于归属 sessiond 进程里，板上没有对应读面。本方法按
//     session.snapshot 的 W4 隧道先例把读面过界：板按 session_id 转发归属宿主，
//     回执 = protocol.SubagentDetail JSON 原样。升版理由与 v23 同一把尺：旧板认
//     不出方法名，必须让它显式回 UNKNOWN_METHOD，而不是让驱动把"详情读不到"
//     误当成"节点没有详情"。**只加不删**。
//
//   - v26：Dot-IM 面（docs/2026-11-20-seelex-dot-im/plan.md C-1/C-2/C-3）。三件事：
//     ① 新增 `dot.list` / `dot.edit`（形状见 dot.go）——Dot 管理面的读/写（op 词表
//     create/delete/bind/unbind），旧板认不出方法名时必须显式回 UNKNOWN_METHOD；
//     ② `HostInput` 新增可选 `dot` 段（DotTurnContext：渠道上下文 + 媒体引用，
//     C-1/N3——媒体走 media.attach 上传后的 ref 引用，不内联内容）；旧驱动不带
//     该字段时 turn.on/host.deliver 语义与 v25 逐字一致；
//     ③ `host.register` 参数新增可选 `pinned`（bool，缺省 false）——Dot master
//     宿主的自我钉住，判据复用既有 user_pinned 记账；旧宿主不带该字段时行为
//     不变。**只加不删**。
//
//   - v27：删除 SSH 原生能力面（2026-11-22 用户裁决）。`ssh.set` /
//     `ssh.user_spaces` 两个方法与 `workspace.read{op:envs}`、
//     `workspace.write{op:set_env|delete_env|default_env}` 一并退场：远端执行、
//     项目环境表与会话固定环境不再是 Seelex 的原生能力，SSH 改为
//     `plugins/default/ssh` 技能脚本（直接调用宿主机 `ssh` 客户端）。这是本协议
//     首次**删方法**：新旧两端不同版本时必须显式失败（未知方法 /
//     UNKNOWN_METHOD），不得静默退回本地执行。
//
//   - v28：权限 v2 S4a——档位（tier）整体替换为上游四模式（profile）。policy 单元
//     删除 `switch.permission_tier` / `session.effective_permission_tier`，新增
//     `switch.permission_profile` / `switch.allow_desktop` /
//     `session.effective_permission_profile`；快照运行态字段
//     `permission_tier` / `permission_tiers` 改为 `permission_profile` /
//     `permission_profiles`，并新增 `allow_desktop`。这是 v27 之后又一次**删方法
//     语义**的破坏性变更：旧驱动发旧 op 必须显式失败（UNKNOWN_METHOD / unknown
//     policy op），不得静默按 confirm 放行或忽略桌面开关。
//
//   - v29：Dots 存储域与管辖权（docs/arch/dots-storage-jurisdiction.md）。新增
//     `dot.session.list` / `dot.session.continue` / `dot.session.end` /
//     `dot.session.delete` / `dot.share` / `dot.revoke` 六个方法，以及
//     `DotPointerView` / `DotConversationRef` 投影；旧方法不删（只加不删）。
//
//   - v30：Dots v2 会话中心（docs/arch/dots-v2-session-centric-im.md，M0 落契约
//     形状，M1-M4 按里程碑接实现）。① 新增 `dot.chat.{list,create,invite,summon,
//     leave,delete}`（会话中心聊天面：私聊/群聊/传唤的六格写读，形状见 dot.go 的
//     DotChat* 段）与 `dot.dispatch.list`（任务 KV 看板读面，裁决 8"知己直读、
//     知人必问"的直读格）与 `prompt.optimize`（三处提示词优化服务，D11）共八个
//     方法；② `dot.edit` 词表新增 `update`（D10：自定义提示词与多项目路由说明的
//     编辑格）；③ `DotSpec` 新增 `custom_prompt` / `project_map`（D9/D10）；
//     ④ `DotSendEvent` 新增 `chat_session_id` / `quote` / `mentions`（D5：引用
//     回复与显式 @ 成为一等公民，同步冻结外部 IM 适配器消费契约）。旧板认不出
//     新方法名时必须显式回 UNKNOWN_METHOD；M0 只落契约形状，方法 handler 随
//     各自里程碑进入 hello.implemented（未实现方法按既有口径回
//     METHOD_NOT_IMPLEMENTED）。**只加不删**。
//
//     M2 尾巴补充（同属 v30 演进面）：`DotTurnContext` 新增可选 `wake_dots`
//     （仲裁结论的有序 wake 列表随输入走，hub.ResolveChatTurn 产出、宿主按序
//     串行切人设；S05/S06）。旧宿主不带该字段时投递语义与 v30 前批逐字一致
//     ——additive + omitempty，无需升版。
//
//   - v31：**输入框文档上传/读取**（docs/2026-12-03-document-io/，S0 契约冻结）。
//     新增三个驱动 → 板方法 `media.attach_document` / `media.resolve_document` /
//     `media.read_document`（形状见 document.go）。文档复用图片分片的
//     `upload_id` / `offset` / `finish` 机制（单帧仍是 512 KiB），但 DTO、落盘种类
//     与上限独立：文档 100 MiB，表格/纯文本 32 MiB；既有 `media.attach` /
//     `media.resolve` / `media.read` 的形状与图片上限**一格未动**。
//     升版理由与 v2/v5 同源：旧板子认不出这三个名字，只能回 UNKNOWN_METHOD——
//     让它显式回错，而不是把文档当成图片收下或静默丢弃。**只加不删**：既有方法、
//     帧字段、13 个错误码零改动。
//
//   - v32：**会话内全量用户输入索引读面**（split GUI 右侧导航刻度）。
//     新增一个驱动 → 板方法 `session.input_index`（参数 `{session_id}`，回执
//     直接复用 `contract/protocol.SessionInputIndex`，形状见 read.go）。
//     升版理由与 v2/v31 同源：旧板子认不出这个名字，只能回 UNKNOWN_METHOD——
//     让它显式回错，而不是回空索引冒充"这个会话没有用户输入"。宿主侧由
//     `session.input_index` 隧道方法落到归属 sessiond 的
//     `application/session/query.InputIndexApplication`（唯一实现）。
//     **只加不删**：既有方法、帧字段、13 个错误码零改动。
//
//   - v33：**会话从属关系**（docs/2026-12-11-a2a-agent-actions/plan.md）。
//     不新增方法名：复用 `session.create` 与 `turn.on` 表达「开子会话」与「给子会话
//     发消息」。只加四个可选字段：
//     ① `SessionEntry.parent_session_id`（索引行的所属对象）；
//     ② `SessionCreateParams.parent_session_id`（建档时写父；父不存在或每父配额
//     超限显式拒绝）；
//     ③ `TurnOnParams.requester_session_id`（非空时校验调用方是目标会话的祖先；
//     为空保持旧驱动路径）；
//     ④ `DotDispatchCreateParams.owner_session_id`（Dot 派工把 master 会话写成
//     Worker 的父）。
//     升版理由与 v6 同一把尺：旧板子读不懂这些字段，会把「有父/有子」静默渲染成
//     「没有从属关系」，越权校验也无从谈起；半懂状态比显式拒绝更难查。
//     **只加不删**：方法表、帧头、身份与 13 个错误码零改动。
//
//   - v34：**下级会话建档段**（docs/2026-12-12-child-session-management/plan.md §4.3）。
//     方法名零新增。**删** v33 的四个自报从属字段，**加**建档段与 board 读数：
//     ① 删 `SessionEntry.parent_session_id` / `SessionCreateParams.parent_session_id` /
//     `TurnOnParams.requester_session_id` / `DotDispatchCreateParams.owner_session_id`
//     （从未落盘；旧键解码时忽略，不报错）——上级是谁不再由调用方自报，板子从连接
//     身份取；
//     ② `SessionCreateParams.child`（`ChildLaunchParams`，出现即「作为调用方的下级建档」）；
//     ③ `SubsessionSummary` 补 board 读数：`session_id` / `title` / `status` /
//     `last_turn_status` / `milestone_id`；
//     ④ 会话可见状态词表加 `pending`（等待下级的上级；词表在 `contract/dto`）。
//     升版理由与 v6 同一把尺：旧板子读不懂 `child`，会把「建一条下级会话」当成建一条
//     普通会话；旧驱动自报的父会话则被新板静默丢掉——半懂状态比显式拒绝更难查。
//     方法表、帧头、身份与 13 个错误码零改动。
//
//   - v35：**退役旧子会话派发与详情协议方法**（docs/2026-12-12-child-session-management/plan.md §4.11 B10c）。
//     **删** 5 个旧协议方法：`host.subsession.spawn`、`host.subsession.spawned`、
//     `host.subsession.progress`、`host.subsession.reclaim`、`execution.subagent_detail`。
//     子会话改由 hub 统一建档、拉起与投递，旧进程内派生/上报/详情隧道整体退场。
//     删方法是破坏性变更，必须升版让旧客户端/宿主显式被拒。帧头、身份与 13 个错误码零改动。
const ProtoVersion = 35
