# Changelog

All notable changes to Seelex are documented in this file.

The repository is in Developer Alpha. Source builds report <code>dev</code>;
release builds receive their version from the Git tag through ldflags.

The current release is <code>v0.2.0</code> — Memory System v2 (Scheme E++),
DDD <code>domain_swarm</code> orchestration, per-role account &amp; thinking-effort
configuration in GUI Settings, Antigravity-style Worker sidebar with pre-init
composer project picker, unified Dot right dock, and full architecture closure
gate compliance.

## [v0.2.0] — 2026-12-26

### Added

- **Memory System v2（方案 E++）**：正式下线旧版离线 Dream 模式，上线独立常驻进程
  `seelex-memoryd`、3 分钟输入空闲热缓存无状态重放（`ReplayHistory` 零 `prefix_key` 失效）、
  项目单写 `EDF×cμ + AoI` 优先队列、Little's Law 全局并发上限、并半格 `left_cursors` 水位、
  2-adic 梅森素数位图索引、Stern-Brocot 有理序键、32B `16×uint16` b-bit MinHash 去重、
  ACT-R 冷归档、自动压实（`MaxRefsPerEntry = 32`）与 stat 校验 64-scope LRU 读缓存，
  以及 Dot 双源管辖单向隔离、`/memory` 命令与 GUI 设置页开关。
- **设置 → 模型与账户按角色配置**：新增 `Bridge.RoleAccounts()`，设置页按 `agent` /
  `subagent` / `goalplan` / `teammate` / `dot` 角色分组管理 API Key、模型、供应商、
  接口地址、思考强度（`reasoning_effort`）及各角色优先账户切换。
- **Worker 左侧栏与初始化前选项目**：顶部通栏 `+ 新建会话`（零弹窗直建）、可折叠 `已固定`
  置顶区、`项目` 标题行右侧 `+` 添加项目、闭合/打开文件夹图标切换与相对时间，以及输入框底部
  未初始化/草稿态直接选择或添加项目。
- **Dot 右栏 `#dot-dock` 设计语言统一**：复用可关闭 `×` 页签、可搜索起始引导、收起键与
  现代无箭头细滚动条。

### Fixed

- 补齐 Hub 6 个记忆/心跳契约 RPC（`memory.{enqueue,status,rollback,pause,resume}`、
  `session.composer_activity`）、`/memory` 装配接线与 GUI 15s 输入心跳上报。
- 修复 `TestGUIClosureIsContractOnly` 与 `TestSplitEntryFilesStayOutOfOwnerLayers` 架构闭包门禁。
- 修复 `GoalRecord.Continuation` 在 `store/context.GoalFrame` 持久化丢失问题及多进程 E2E
  `Scenario2_JobSendAndDormantDFSStart` 后台回合竞态（`ErrHostTurnBusy`）。
- 修复 `Agent 工作台` 点击右上角设置齿轮无响应、窄栏按钮文字换行与项目弹窗阴影压盖问题。

## [v0.1.3] — 2026-12-20

### Fixed

- **异步被动压缩触发线**：`compactionSoftLine` 改用 `ForFixed` 后的有效预算 × `context_soft_percent`，
  修正旧公式按未扣固定装配的窗口重算导致软线高于硬线、异步压不到的问题。
- **Dot Worker 执行面**：hub Wake 从派工账本反查 `WorkerRole`，Worker 以 `--role=worker` +
  Agent Profile spec 顶层启动；Application 发起的续跑/对话回合在 `chatStream` 唯一入口补回
  角色装配上下文（零审批卡），修复 Worker 续跑开出审批卡并占住 LRU 名额的问题。
- **Dot 看板实时刷新**：Worker 完工/派发/刹停改为正确的 `board.event` 帧 + 载荷 `kind`，
  前端收到后同步当前 Dot 右侧四页看板；Dots 页 Worker chip / Worker 指针展示工作区名，
  不再主要展示裸 `ws-*`。
- **UI 排版**：设置导航紧凑对齐、表单字段控制高/焦点环/分组排版统一；Role 编辑器两列网格
  末行铺满；Dot 资料卡窄容器收成单列、头部徽标与路由表不再裁切；子代理详情改键值规格表；
  修复 `.app-shell button` 权重压过单类图标按钮宽度（刷新/加号/清空等）。

### Changed

- **发行包**：`seelex-flow` Release 的 Stage/Release 组合根切到 `./infra/gui` / `./infra/tui`；
  Windows GUI 与 CLI 跨平台发行包随附仓库 `plugins/` 与 `agents/`，发布审计拒绝非 example 配置
  与 `*.local.yaml` / `*.secret.yaml`；zip/tar.gz 归档改用系统 bsdtar / `tar --force-local`，
  修复含 1600+ 插件文件时 Compress-Archive 卡死与盘符被当作远程主机的问题。
- **调研与验收**：新增 `docs/research/2026-12-20-skill-discovery-and-auto-recall.md`（skill 发现
  缺口、市面对比、80 条 prompt 离线 A/B）；新增单 Dot 30 题 SWE pass@1 报告与侧边栏 Web
  展示面验收结果（静态 30/30 + 实时 5/5）；实拍截图归档 `docs/pictures/`。

## [Unreleased]

### Changed（Worker/子代理 skill_activate 与角色提示词引导，2026-12-20）

- **委派面开放 `skill_activate`（按角色装配插件范围）**：`backend/tool/registry/policy.go`
  的委派面隐藏集收窄为 `switch_plugin`/`switch_mode`（保留 2026-12-19「子代理不能切插件」），
  `skill_activate` 对 worker/teammate/subagent 可见且可调用。范围判据唯一落在
  `skill.Registry.VisibleSkillsFor/GetForAssembly`：ctx 带角色装配插件列表（
  `toolreg.RolePluginsFromContext`，与 `TeammateSkillCatalog/PluginSkillsFor` 同源）时只解析
  这些插件的技能并集（忽略全局 `activePlugin`，装配外技能返回 `unknown_skill` 与角色范围
  `available`/提示）；列表为空时回退 activePlugin 既有行为（主代理兼容）。激活仍经
  `SwitchApplication.ActivateSkillScoped` → `SkillActivationPort.ActivateScoped` → 既有
  `skill.Activator`/`applySkill` 路径（压 skill 层、Trusted Active Skill、通知），`goal` 仍不可
  激活；`e2e/skill_discovery_gate_test.go` 的 `delegated_surface` 负向断言更新为
  「隐藏 switch_*、保留 skill_activate」并新增 `TestSkillDiscoveryGateRoleScopedActivation`。
- **角色目录与提示词引导**：`assemble.TeammateSkillCatalog` 改用
  `prompt_layer.RenderRoleSkillCatalog`（与主代理目录同源但声明技能属于本角色装配插件集合、
  `switch_plugin` 不可用），`roleSkillAssemblyNote` 改为「不能切插件，但任务匹配时应调用
  `skill_activate` 激活并按正文执行，address/root 只用于定位资源」；所有 23 个
  `agents/*/agent.md` 正文补充同一条 skill 使用纪律与角色域推荐技能，默认系统提示词
  `kernel/prompt/assets/assets/system/instructions.md`（保持 `<=100` 行 gate）与
  `plugins/default/plugin.md` 增加「先看 `## Available Skills`、匹配即 `skill_activate`、
  不要用 bash 读 `SKILL.md` 绕过激活、`goal` 不可由模型激活」引导。相关模块 README 同步。

### Added（个人微信 IM 适配器：进程外 OneBot v11 WebSocket 网关，2026-12-20）

- **个人微信平台适配器（`im/wechat.go`）**：按 `docs/arch/dots-v2-session-centric-im.md`
  §2.1 仅走**进程外标准协议网关**（OneBot v11 正向 WebSocket；不做客户端破解/DLL Hook/
  逆向协议，不读写真实微信或账号凭据）。`platforms.wechat` 配置 `ws_url`（必填）、
  `access_token`（可选，`Authorization: Bearer` 请求头，仅内存、不进日志/错误文案/示例）、
  `allowed_users`（发送者 QQ 白名单，空 = 全部拒绝 fail-closed）、`allowed_groups`
  （可选，空 = 不额外限制群；非空只放行列出的群，发送者白名单始终必查）。
- **平台约定与帧映射**：`Platform()=="wechat"`；`ChatID` 用 `private:<user_id>` /
  `group:<group_id>`（Dot 渠道绑定同字面量）；`MessageID` 取平台 `message_id` 作 corr
  幂等键；入站只处理 `post_type=="message"` 的 private/group 非自身消息，解析段数组与
  CQ/字符串消息的 `text`/`at`/`reply`（at all → `MentionTargetAll`、数字 qq →
  `MentionTargetHuman`；QQ 无法反查 DotID 不臆造 dot mention；`reply` 只有平台 id，
  无法可靠映射内部 `QuoteRef` 故不构造非法引用锚）；群聊优先 `sender.card`、私聊优先
  `sender.nickname`，缺省标题用平台名+短后缀不暴露裸 id。出站调用
  `send_private_msg` / `send_group_msg`（段数组含 reply/at/text；dot mention 与非数字
  human target 跳过），按 `echo` 匹配 action 响应，`retcode != 0` / 超时 / ctx 取消 /
  断线 / Close 均返回明确错误（不含 token）；断线指数退避重连，`Close` 幂等，入站事件
  经无界队列泵进通道避免与 Send 互等死锁。
- **配置与装配**：`im.Config.Platforms.WeChat`；`BuildAdapter` 支持 telegram / wechat，
  同时配置时显式报错；`config/im.example.yaml` 增加 wechat 占位示例（保留 telegram）。
- **测试**：新增 `im/wechat_test.go`（httptest + gorilla Upgrader 假 OneBot v11 网关）
  覆盖配置校验、握手鉴权与 token 不泄漏、私聊/群聊/CQ/at/reply 解析、非消息与自身消息
  忽略、白名单 fail-closed、send_private_msg/send_group_msg 参数与 echo 响应、retcode 非 0
  /超时/ctx 取消/Close 唤醒、Close 幂等与断线重连，以及真实 adapter + Driver 的
  普通消息 → turn.on、审批编号回复 → interaction.answer、`/activity` 端到端闭环；
  同时把既有审批测试里对 fakeAnswers 的无锁读取改为带锁访问器以通过 `-race`。

### Added（Dot 派发 Worker 插件选择，2026-12-20）

- **`dot_dispatch_workers` 支持逐 Worker 插件选择**：`workers[]` 每项新增可选 `plugin`
  （空/全空白经 `contract/dto.EffectiveWorkerPlugin` 归一为 `default`，显式值严格按已安装
  插件名匹配、不回退别名）；未知插件在该 Worker **派发前**拒绝（不建会话、不落账、不拉起），
  同批合法 Worker 照常派发，错误点名 Worker 序号/工作区/plugin/可用插件列表与重派提示；
  整批全非法时不落账不建会话。账本 `WorkerAssignment.Plugin` 存生效值，看板投影
  `WorkerAssignmentView.Plugin` 同步；旧账本缺字段读成 `default`。
- **Worker 运行时插件权威**：hub Wake 单次账本反查 role+plugin → `LaunchRequest.WorkerPlugin`
  → launcher 写 `worker_plugin` 且 `TeamMember.Plugins` 固定单元素 `[plugin]`（Agent Profile
  的 `plugins` 不再覆盖 Worker 选择）。worker sessiond 在默认插件基线之后调用
  `plugin.Manager.Activate(plugin)`（visibility、skill.Registry.activePlugin、技能目录、
  `skill_activate` 候选与工具面 include/exclude 同源；插件不存在启动显式失败）；委派面
  继续隐藏 `switch_plugin`/`skill_activate`，Worker 运行期不能自行切插件。旧 spec 缺
  `worker_plugin` 同样按 `default` 生效（升级后旧 Worker resume 会按 `default` 激活）。
- **Dot 自适应插件目录**：`RegisterPluginsListTool` 抽为唯一共享注册实现，Dot 纯管家
  装配也注册 `plugins_list` 并加入 `dotStewardToolWhitelist`；`dot_dispatch_workers` 工具
  描述说明 `plugin` 可选/空=default/可先 `plugins_list` 查询/未知会派发前报错可重派。

### Changed（Skill 发现与激活：当前激活插件范围，2026-12-20）

- **主代理面 `skill_activate` 能力面豁免**：`skill_activate` 与 `switch_plugin`/`switch_mode`
  同属主代理能力面，`include` 不再隐藏它（11/11 内置插件主代理可见；修复 8/11 插件模型
  看到技能目录却调不到激活工具）；`exclude` 仍硬否决；委派执行面（子代理/teammate/worker）
  按 2026-12-20 后续裁决可见并可按角色装配插件范围调用 `skill_activate`
  （`switch_plugin`/`switch_mode` 仍由 `backend/tool/registry/policy.go` 结构性隐藏）；
  `goal` 仍不可由模型激活。
- **Skill 目录升级（当前插件范围不变）**：`SKILL.md` frontmatter 可选 `when_to_use` 进入
  `skill.Skill`；`SkillInfo` 增量字段 `when_to_use`、`address.skill_file/root_dir`（只增不删、
  旧 JSON 兼容，`Prompt` 仍 `json:"-"`）。目录渲染 `## Available Skills` 输出
  `name/description` + 可选 `when/address/root`（空字段省略、字段折叠单行、description ≤1024 /
  when_to_use ≤512 rune 截断、按 name 排序字节稳定、永不包含正文/资源），尾句明确“匹配先调
  `skill_activate` 再行动 / 仅当前插件 / 地址只读 / 常规工具执行脚本”。
- **激活返回与映射单一实现**：`skill_activate` 成功返回新增 `description` 与
  `address.skill_file/root_dir`（`name` 仍是唯一选择器、不接受地址入参；未知技能 `available`
  只含当前插件名）；`loader` 规范化地址并解析 `when_to_use`；`AdaptSkill` / `skillInfosOf`
  统一委托 `Skill.ToInfo()`；`contract/protocol` 克隆对 `SkillAddress` 深拷贝。
- **门禁与测试**：新增 `e2e/skill_discovery_gate_test.go`（`TestSkillDiscoveryGatePositive` +
  `TestSkillDiscoveryGateNegative`，含插件元数据/地址/可见性/正文泄露/跨插件/goal 反向用例）
  与 D1–D7 回归用例。设计说明：`docs/2026-12-20-skill-activate-button/plan.md`。

### Added（权限 / 会话级「允许联网」开关，2026-12-18）

- **新增会话级「允许联网」开关（allow-net switch）**：与「允许操作电脑」并列、同构的会话级
  能力开关，**默认关**、按会话持久化，不是第五个权限模式。
  - **旧行为 → 新行为**：此前宿主 `Env.AllowNet` 硬编码 `false`，`confirm` / `auto_high`
    档的 `web_search` 恒被沙箱轴拒绝（`effect_not_allowed`）；现在开关打开后
    `workspace_write` 的沙箱效果表含 `Net`，`web_search` **allow 且零审批卡**；开关关仍
    deny（`effect_not_allowed`、不开卡）。`plan`（`read_only`）开关开**仍 deny**；`full`
    恒含 `Net`，开关在 `full` 档**无实际作用**（界面如实说明）；被委派面（子代理 / worker /
    teammate）`AllowNet` 恒 `false`，开关开也仍 deny 且零卡。
  - **契约与存储**：hub policy op 新增 `switch.allow_net`（回执 `PolicyResult.AllowNet`）；
    协议投影新增 `RuntimeState.AllowNet` / `SessionRuntime.AllowNet`（json `allow_net`）；
    会话设置新增 `store.SessionDisplayMeta.PermissionAllowNet`（json `permission_allow_net`）。
  - **兼容降级**：旧持久化 blob 无 `permission_allow_net` 键 → 读成 `false`（默认关，不报错）；
    旧后端不下发 `allow_net` → 前端 `Boolean(undefined) === false`，开关显示为关；旧后端收到
    `switch.allow_net` → `PolicyParams.Validate()` 显式报 unknown policy op（不静默当关）；
    旧驱动不发新 op → 宿主行为不变。**不新增 AlwaysAsk、不改任何工具 `Risk` / `Effect`、
    不放开 `plan` 档。**
  - 回归：`backend/tool/registry` 的 `permission_net_switch_test.go`（6 条语义表用例）、
    `contract/hub` 的 `TestPolicyOpSetAllowNetIsAccepted`、`application/policy` 的
    `TestPolicyApplicationSetAllowNetWritesIndependentSwitch`、`application/assembly/integration`
    的 `TestRuntimeStateProjectsAllowNet`、`kernel/limit/profile` 的
    `TestAllowNetDefaultsOffAndPersists`、`store` 的 `TestSessionMetaStoreAllowNetIsolation`、
    前端 `permission-profile.test.mjs` 的 `TestNetToggleAppliesToProfiles` /
    `TestAllowNetToggleRendersNextToDesktopToggle`。设计说明：
    `docs/2026-12-18-allow-net-switch/plan.md`。

### Fixed（审批 / 权限面：委派 0 卡、提案贯通、卡片可结案，2026-12-17）

- **委派点跟着权限档走，不再结构性 AlwaysAsk**：`session_spawn` / `job_send` 的声明去掉
  `AlwaysAsk: true`（保留 `FSWrite|Proc + Dangerous`）。`full` 档下放行不开卡；
  `confirm` / `auto_high` 仍问人一次；`plan` 由只读沙箱拒绝；被委派面按父档封顶
  （父全权 → 放行零卡；父档 confirm/auto_high/plan → Judge ask 经 `delegatedDenyAsk` 折成
  `AccessRefusal`，零审批卡、不上报）。真正对外 / 不可逆动作（`im_send`、`memory_delete`、
  `dot_*`、`dot_dispatch_workers` 等）仍带 `AlwaysAsk`，`full` 下照常开卡。
  `policy.DelegationAskTools` 更名为 `policy.DelegationTools`（纯识别名单，判定只读声明表）。
  测试：`TestDelegationPointsFollowSessionProfile`、`TestAlwaysAskToolsStillAskUnderFullAccess`。
- **审批卡提案贯通**：`ask_approve` 开卡前经 `BuildAskApproveProposal`（与权限门共用
  `BuildPermissionProposal` 契约）填十字段并过 `Validate()`，填不齐不开卡；
  `driver/port`、`driver/hubclient`（快照与孤儿卡）、`gui.DriverView.driverInteractionCard`
  原样搬运 `proposal` / `execution`，缺席不补空提案；前端 `protocol.mergeInteractionCard`
  统一同 id 薄/厚投影互补（空值不覆盖已知事实、换 id/结案不继承），`client-state` 整份刷新复用。
  回归：`ask_approve_proposal_test.go`、`approval_proposal_projection_test.go`、
  `gui/driver_interaction_proposal_test.go`、`protocol.test.mjs`、`client-state.test.mjs`。
- **审批卡可结案**：`interaction.answer` 按卡片归属会话送（split 形态 `DriverView.interactionOwners`
  记板侧快照回执的 `session_id`，未知才回退视图会话、都没有则显式拒绝）；同会话多笔待批
  单格保持队列头（`MirrorLocked` 按待批 ID 确定性投影），当前卡结案镜像出下一张时补发
  `interaction.opened`（不再出现「隐藏但仍阻塞」的卡），隐藏卡结案只发自己 id 的
  `interaction.closed`；前端结案事件按信封 `request_id` 匹配当前卡才清空，提交受理后有兜底
  解锁时钟、失败/失效原因就地写卡面并进渲染签名、失效卡可关闭且不复弹、焦点只抢首次。
  回归：`application/session/interaction_observer_test.go`、`interaction-card-liveness.test.mjs`、
  `protocol.test.mjs`。

### Fixed（首屏「会话全落未关联会话」，2026-12-17）

- **冷启动首帧不再整屏误落「未关联会话」**：根因不在前端分组，在**两处**。
  其一，`gui/driver_deps.go` 把 `workspace.read(catalog)` 与 `account.list` 一起按
  `shouldDeferReads` 跳过（`&& !deferReads`），而冷启动第一个"普通未绑定空草稿"确定性
  命中 defer 态；`Workspaces`/`SessionWorkspaces` 都是 `omitempty`，两字段在首份快照里
  整体消失 → 前端 `workspaceNames.has()` 恒 false → 整屏归入未关联。
  其二，前端把"分组依据还没到"与"确实一个项目都没有"读成同一件事。
- **catalog 改由板侧作答，不再唤醒会话宿主**（`application/hub/server/account_read_rpc.go`
  的 `answerWorkspaceCatalogLocally` + `boot/hubapp/hub_workspace.go` 的
  `WorkspaceCatalog`）：目录（项目清单 + 会话→工作区绑定表）是 `workspace_index.json`
  的**持久事实**，不该经 `invokeOwner→Wake` 拉起一个空闲 sessiond 去读。投影复用
  `internal/host/workspaceadapter.Port.List()`（与宿主侧 `workspace.Projection()` 同一份
  store→protocol 转换，不写第二套），投影前先 `Refresh()`（绑定表是跨进程共享文件，
  会话进程刚写完绑定时不刷会读成未关联）。经可选接口断言实现：**不改 `Options`、不改
  `contract/hub`**；板未装配 `WorkspaceBinder` 时回落原宿主路由。`account.list` /
  子代理列表的 defer 控制**未动**（会唤醒宿主的读面照旧跳过，P0-3 仍成立）。
- 前端补第三态：`session-list-filter.js` 的 `hasWorkspaceGroupingFacts`（判据只有一处）
  + `app.js` 的 `WORKSPACE_GROUP_PENDING` 中性占位——依据未到时**平铺渲染、不画组头、
  不写 `__unbound__`、不喊「未关联会话」**，并沿用上一帧依据；绑定指向已消失工作区仍
  照旧归入未关联（口径不放宽）。`sessionsRenderSignature` 会随依据到位而变化，首帧→
  第二帧必定重绘。
- 文档：`gui/README.md` 的 P0-3 段落改为"仅跳过会唤醒宿主的读面"，并写明 catalog 是
  例外与它为什么在板侧。
- 回归：`gui/driver_deps_test.go` 的 `TestDriverFirstSnapshotKeepsWorkspaceGroupingFacts`、
  `application/hub/server/account_read_rpc_test.go` 的
  `TestWorkspaceCatalogReadIsAnsweredByBoardWithoutWaking`（断言 `launcher.launches==0`）、
  `boot/hubapp/hub_workspace_catalog_test.go`（板侧投影来自真实 store，且**跨进程写入后
  必须 Refresh 才看得见**）、前端 `gui/frontend/dist/session-group-first-frame.test.mjs`
  （5 条：中性占位 / 三态口径 / 签名变化 / 判据本体）。
  `gui/driver_snapshot_concurrency_test.go` 两条既有用例按新约定改期望（catalog 不再被
  跳过），其余断言未放宽。

### Changed（破坏性：web_search 不再结构性询问，2026-12-18）

- **出网搜索不再开审批卡**：用户裁决「web_search 本质不用 ask」。`backend/limit/policy/decls.go`
  的 `web_search` 声明删掉 `AlwaysAsk: true`（保留 `Effect: Net` + `Risk: Routine`）——
  只读检索不是对外投递、也不是不可逆动作；`AlwaysAsk` 从此只留给真正对外 / 不可逆 /
  本地控制面动作（`im_send`、`memory_delete`、`dot_*`、`dot_dispatch_workers` 等）。
- **旧行为 → 新行为**：`full` 档主代理面由 **ask（开卡等人点头）** 变为 **allow（直接放行、零卡）**；
  非 `full` 档（`confirm` / `auto_high` / `plan`）当时仍是 **deny（`effect_not_allowed`）**——那是
  **沙箱轴**的既有拒绝（`workspace_write` / `read_only` 不含 `Net`，当时宿主 `AllowNet` 恒 false），
  **不是开卡**；被委派面（子代理 / 员工）同样拒绝且零审批卡（mandate 沙箱上限 `workspace_write`）。
  随后新增的会话级「允许联网」开关（见上方 Added 条目，默认关）让 `confirm` / `auto_high`
  在开关打开时可放行；`plan` 仍 deny、被委派面仍恒 false。
  `im_send` / `memory_delete` / `dot_*` / `dot_dispatch_workers` 的 AlwaysAsk 语义**完全不变**。
- **配置面**：旧 `permission.rules`（含 `config/seele.yaml` 里那条 `web_search`）早已被忽略、
  不参与判定（权限 v2 S3b 删除规则层）；**不新增任何配置规则**，要恢复"每次必问"只能改声明表。
- 回归：`backend/tool/registry` 的 `TestWebSearchNeedsNoApprovalUnderFullAccess`（full → allow 零卡 /
  非 full → deny 非 ask / 被委派面 → deny 零卡）、改写后的 `TestAlwaysAskToolsStillAskUnderFullAccess`、
  `boot/sessiondapp` 的 `TestPermissionBridgeWebSearchAutoApprovedUnderFullAccess`。
  设计说明：`docs/2026-12-18-web-search-no-approval/plan.md`。

### Changed（插件面收敛 + product 补链路，2026-12-03）

- **插件从「12 装 + 3 本机自建」收敛为「11 装 + 1 本机自建」**：`backend`（9 个 `understand*` 代码理解
  Skill + `agents/`）并入 `software-engineering`；`teacher`（5 份论文/出版级图表 Skill）并入 `teaching`；
  `onlyoffice` 并入 `office` 后删除目录（x2t 配方早已在 `office/onlyoffice/SKILL.md`）。`curated.yaml`
  （entry + preset）、`plugins/README.md` 索引、`realPartitionNames` 门禁与 `dist/` 运行树同步更新；
  `artist` 是本机自建插件，保留。
- **`product` 从"只会写 PRD"补成完整链路**：新 vendor 四份 MIT 正文——`ecom-product-radar`（选品调研，
  靠 `web_search` 取数）、`zach-product-research`（选品数据分析：多维标注 + 交叉矩阵 + Go/No-Go）、
  `spec-driven-development` 与 `planning-and-task-breakdown`（需求模型与任务拆解）。相应把 `web_search` /
  `bash` 加进 `product` 的 include，把 `write*` / `edit*` / `bash` 加进 `teaching` 的 include——否则这些
  正文在装配态下没有工具面可用。
- 合并只动插件边界、不动正文：Skill 文件逐字节搬移，`PROVENANCE.md` 记的 sha256 是落盘后的值，
  `scripts/check_skill_provenance.py` 与 `TestEveryVendoredSkillHasProvenanceAndAllowedLicense` 均通过。

### Changed（破坏性）

- **权限体系整体替换：主体 × 路由组 × 位 + sudo → 四模式 + 工具声明 + mandate**（2026-11-22，P3 下游应用）
  - 主代理面只剩四个模式：`confirm`（变更前确认）/ `auto_high`（自主编辑，高危再问）/ `plan`（只读提案）/ `full`（完全访问），外加「允许操作电脑」收窄开关（默认关）。
  - 工具自带声明（`Effect/Risk/AlwaysAsk/PathArgs`）是唯一权限事实；未声明工具在**启动期**报错。被委派执行面（subagent / teammate / worker）按派工单 mandate 在沙箱内全权、**零审批卡**，越界返回结构化 `AccessRefusal`。
  - **删除**：主体类与主体授权表、位运算 `BitEnforcer`、权限向量与角色权限面板全链、`TierVector`/档位目录、规则表层（`PermissionRulesForShell` / 委派 ask 规则）、sudo/提权页、`Gate.Checker`。
  - **协议 v27 → v28**：删除 `switch.permission_tier`、`session.effective_permission_tier`；新增 `switch.permission_profile`、`switch.allow_desktop`、`session.effective_permission_profile`；快照 `permission_tier(s)` → `permission_profile` / `permission_profiles` / `allow_desktop`。旧驱动发旧 op 显式失败（UNKNOWN_METHOD），不得静默降级。
  - **迁移**：旧档位 `manual/edit/auto/full` 读时映射为 `confirm/auto_high/auto_high/full` 并一次性写回；旧配置键 `permission.rules/groups/subjects/missing_bit` 容忍解析、不参与判定，启动告警一条。
  - 设计见 [`docs/arch/permission-model-v2.md`](docs/arch/permission-model-v2.md) 与 [`docs/arch/permission-v2-program.md`](docs/arch/permission-v2-program.md)；旧模型文档 [`agent-permission-subjects.md`](docs/arch/agent-permission-subjects.md) 已退役为迁移映射。

### Added

- **长期记忆有了工具面：`memory_write` / `memory_read` / `memory_search` / `memory_delete`**
  （2026-10-30）。两块落点由 `scope` 决定，形状完全同构：`project` →
  `<项目根>/.seelex/memory/project/`，`global` → `<agent 数据根>/memory/global/`
  （数据根本身就是 agent 自己的 `.seelex`）。存储是**追加式账本** `memory.jsonl`
  （`add` / `update` / `remove` 都追加一行、旧行永远留着；`remove` 只让条目在折叠时消失，
  不物理删除），旁边一份**确定性渲染件** `MEMORY.md`——不含时间戳、不含绝对路径、条目按
  ID 升序，同一个折叠状态必得逐字节相同的输出。
  - **为什么再按作用域分一层目录**：dev 布局下项目根与 agent 数据根可能就是同一个
    `.seelex`（从仓库根直接跑 seelex 时就是这样），不分目录会让两个作用域写同一份账本、
    互相覆盖渲染件。`store/memory/store_test.go` 的
    `TestScopesDoNotCollideInSharedSeelexDir` 钉住这条。
  - **边界全部显式报错、不静默截断**：单条正文 8 KiB、最多 200 条、检索最多 20 条；
    同 ID 重复 `add` 报错并要求显式 `update`；`update`/`remove` 目标不存在返回「不存在」；
    账本**中间行**被改坏直接拒绝折叠，只有**最后一行**解析失败才按崩溃残尾丢弃
    （下一次写入先 `TruncateCrashTail`）。
  - **与上下文「相关记忆」的 `memory_update` 纪元表是两条独立的路**：纪元表管压缩帧选取
    结果的逐字节重放（设计 `docs/arch/context-prefix-stability-l1.md` §5，代码
    `kernel/task/context_epochs.go`），本次**未改它一行**；长期记忆不参与它的 fold，也
    **不注入 prompt**——读面就是工具按需读（工作区读面把 `.seelex` 整个列为忽略目录，
    所以读法与写法都另给一把有界入口）。
  - 落点：`store/memory`（账本 + 折叠 + 确定性渲染 + 词法检索）、
    `backend/tool/memory`（四把工具的形状与注册 helper）、
    `boot/tools.go` 的 `RegisterMemoryTools`（scope + 会话 → `.seelex` 的适配器）。
    权限面：`memory_read` / `memory_search` 归 `ro`，`memory_write` / `memory_delete`
    归 `rw`（项目簇）。
  - 回归：`store/memory`（折叠语义、崩溃残尾、渲染确定性、上限、作用域不串味）、
    `backend/tool/memory`（注册顺序、scope enum、参数校验先于落点、索引截断标注）、
    `test/memory_e2e_test.go`（真链路：两次工具调用分别落两个作用域；且第一个 provider
    请求里**没有**记忆正文——证明它是工具面而不是装配注入）。

### Fixed（队列提交登记 + 子代理完成被动回填，2026-12-15）

- **`queue.commit` 不再报「本宿主角色不提供 queue.commit（角色装配表未登记）」**：
  `boot/shared/role_assembly.go` 的 `allHostInvokeMethods` 与 `dotHostInvokeMethods`
  补登记 `queue.commit`（同时补齐读面 `session.input_index`），`e2e` 的手写协议清单与
  dot 期望集同步；新增 `e2e/host_invoke_method_coverage_gate_test.go` 直接解析
  `application/hub` 的 `UnitMethod*` 常量，漏登记任何一个方法即红。
- **子代理（`session_spawn` 下级会话）完成后的被动返回回填恢复**：B10a 删除旧的进程内
  subagent 作业登记后，下级会话活在独立进程里、不进入父进程的本地 `AsyncRuns`，而
  `CompletionApplication` 只扫描本地后台作业表——下级跑完父会话收不到任何自动回填。
  现在 `backend/tool/registry` 从对账缓存投影终态下级（`ChildSessionRunsSnapshot`，
  未到终态缺席以清理幂等账）并在派发/追问成功时发 `ChildSessionActivityEvents`；
  `boot/sessiondapp/child_completion_watch.go` 在活跃下级期间对账 hub 并触发既有作业
  变化信号，`CompletionDeps.ChildRuns` 把下级终态交给同一份回填判据（提示词为
  「子代理作业已完成，请取回结果并收口」并指向 `job_output` / `job_close`）。
- 回归：`TestChildSessionCompletionRunsSnapshotAndActivity`、
  `TestAsyncCompletionTriggersChildSessionCompletion`、
  `TestChildCompletionWatchPollsWhileActiveAndStopsWhenIdle`、
  `TestChildSessionCompletionAutoBackfillE2E`（真实 hub/sessiond 链路）。

### Fixed（对话工具域收敛 + 多会话前端更新，2026-12-15）

- **同一次 ReAct 的工具调用重新收敛进同一个工具域容器**：隐藏的「只有 reasoning_content、
  没有可见正文」的 assistant 思考步骤不再切断工具域（此前每个思考步都把同一轮工具拆成
  一串独立容器，对话区出现 `bash 了 2 次` / 单条工具交替的碎片）；可见 assistant 正文、
  user 行、压缩分界与不同 turn_id 仍正常切分。
- **板级事件不再污染会话事件游标（多会话运行一段时间后前端不更新）**：
  `gui/view_stream.go` 把 `@board` 保留流的 `seq` 混进了会话 `lastSeq/Watermark/Cursor`，
  板级广播（`sessions.changed` 等）一多就把会话游标/`sessionCursors` 抬到 `@board` 的
  高位；重订阅带着错误 `FromCursor` 回板、渲染层回执被当成重复吞掉，前端停止补投/更新。
  现在 `board.event` 只透传、不推进会话游标。
- **长会话切换/同 id 重订阅的持久补读水位从基线水位起步**：`client-state.js` 切会话与
  `seelex:ready` 基线不再把 `lastSourceSeq` 归零（归零会让 200+ 行会话的首次缺口恢复
  只取最早 200 行、追不上尾部）；`acceptBaseline` 把 `baseline` 标记传给 `onSnapshot`，
  `app.js` 在同 id 重订阅时同样复位待发回执水位。
- 回归：`components.test.mjs`（隐藏思考步不切域）、`client-state.test.mjs`（长会话
  补读水位与 baseline 标记）、`gui/view_stream_test.go`
  （`TestFrameViewStreamBoardEventDoesNotPolluteSessionCursor`）。

### Fixed（子代理派发期角色校验，2026-12-14）

- **`session_spawn` 的 `profile`（子代理角色 = Agent Profile id）在派发前先校验**：
  先过角色名语法检查（只允许字母、数字与 `-` `_` `.`，首字符须为字母或数字；空白与
  路径分隔符在这里就拒绝），再对 Agent Profile 目录落 `ResolveForDispatch` 判据（与
  hub 拉起下级时的唯一判据同源）。角色**不存在 / 不可派发（`main`）**不再拖到宿主
  拉起那一刻才失败：该子代理按通用子代理 `general-purpose` 兜底**照样派发**，派发回执
  以异常点名**是哪一个子代理**（标题）缺对应的角色，并带上实际句柄与回退角色；同批
  其它有对应角色的子代理照常按请求的角色派发，互不阻塞。
- 端口注入：`Runtime.SetSubagentProfileResolver`（工程宿主在 `registerAgentProfileTools`
  里把同一份 Agent Profile 目录接成校验面）；Dot 纯管家的单发 `session_spawn`（派工账本）
  不装配 Agent Profile（二进制闭包禁入 `backend/engine/agentprofile`），只做语法检查、
  `profile` 原样透传。
- **批量派发（`dot_dispatch_workers`）同一条角色判据**：每个 Worker 的 `role_id` 在板侧
  `dot.dispatch.create` 逐条过语法检查 + Agent Profile 目录存在性（注入面
  `hubsrv.Options.ResolveSubagentRole` → `boot/hubapp/hub_roles.go` 的 `hubRoleResolver`，
  与 hub 拉起下级读同一份目录）；不成立者回退 `general-purpose` 并照常落账派发（同单
  其它 Worker 照常开工）。工具层把回执里的 `role_id` 与请求值比对，命中回退即回异常，
  点名**第几个 Worker**（项目工作区 + 会话句柄）与请求的角色。
- 回归：`backend/tool/registry/child_sessions_test.go` 的
  `TestSessionSpawnUnknownRoleFallsBackToGeneralPurpose`、
  `TestSessionSpawnRoleFaultDoesNotBlockOtherChildren`、
  `TestSessionSpawnMalformedRoleIsRejectedBySyntaxCheck`、
  `TestSessionSpawnWithoutProfileFallsBackToGeneralPurpose`（当时叫
  `TestSessionSpawnWithoutProfileSkipsRoleCheck`，2026-12-17 裁决改为回退，见下）；
  `application/hub/server/dot_dispatch_role_test.go`；
  `boot/dotsessiondapp/sessiond_dot_dispatch_test.go` 的
  `TestDotDispatchWorkersRoleFallbackReportedWithWorkerName`、
  `TestDotDispatchWorkersAllRolesPresentReturnsReceipt`；`boot/hubapp/hub_roles_test.go`。

### Changed（子代理「不传 profile」= general-purpose，2026-12-17）

- **省略 `session_spawn` 的 `profile` 不再产出"裸跑"子代理：空 profile 回退
  `general-purpose`**（用户裁决）。原状态是"空串原样透传、由端口实现取缺省"，而端口
  实现（`boot/hubapp/hub_launch.go` 的 `writeChildSpec`）对空 profile 是**整段装配跳过**——
  子会话没有 system prompt、没有 plugins，而调用方看到的是"派发成功"。加上 `profile` 在
  schema 里是 optional、系统提示从不提它，"漏传"于是静默落到最坏的一格（现场症状：右栏
  子代理信息卡「角色」格恒空）。
  判据仍在唯一处：`registry.ResolveSubagentRole`——空串与"查不到的角色"归到同一个缺省
  （`DefaultSubagentProfileID`），**区别在回执**：省略 profile 是合法用法，回执是正常
  `accepted`（fault 为空，不返回异常）；写了查不到的角色仍以异常点名并照常派发（行为不变）。
  `tools_policy` 的空串语义**不动**（仍是"交给子会话默认 readonly"）。
- 回归：`backend/tool/registry/child_sessions_test.go` 的
  `TestSessionSpawnWithoutProfileFallsBackToGeneralPurpose`（钉住省略与显式空串同判、回执
  无异常）；原 `TestSessionSpawnWithoutProfileSkipsRoleCheck`（钉住"未指定角色不得被改写成
  别的角色"）是本次裁决推翻的旧口径，已改名为上面这条。

### Fixed

- **「未关联会话」里那批「别的会话下的子代理」不再出现：角色会话的落盘键在开会话那一刻就钉成主会话的项目**
  （2026-10-30 用户报告：左栏「未关联会话」里攒了一大批会话，名字一看就是别的会话派出来的员工）。
  两处同源根因：
  其一，角色（teammate）会话是「一个 Work Item 一个 Session」的独立会话号
  （`<main>-<team>-<role>-wi-<item>`），而它的历史适配器（`newPreparedHistory`）**没接**
  workspace 解析器，`DurableHistory.workspace()` 于是回退到 Router 的**活跃写作用域**——也就是
  用户此刻在看的那个项目；teammate 回合跑在别的视图/草稿下时活跃作用域是空项目，它的历史就被
  写进默认项目格（现场：`project-e3b0c44298fc1c14` = hash(无项目) 下十几条会话目录，每条只有
  一个空会话头），目录枚举随后把默认格里的它们当**顶层会话**列出来，左栏只好归进「未关联会话」。
  现在 `roleSessionFor` 打开角色会话时把键钉成主会话的项目，历史构造器换成 `newRoleHistory`
  （与主会话同一条"显式 workspace 键"口径，绝不回退活跃作用域）；释放角色会话时连带清键。
  其二，已经落在默认格的历史数据不会自己搬走（按既有决定不做跨项目搬迁）：目录投影对默认格的行
  补一层**派生归属**——`store/session.DerivedOwner` 沿会话号的连字符逐段收缩，第一个能解析到
  归属的前缀就是父会话，派生会话归它那一组（适配层只做绑定快查，目录刷新因此不增加目录读）。
  它**只改分组、不改读写键**：这些会话的数据就在默认格，让 `ResolveProjectForSession` 跟随父项目
  会让 Load/Save/Delete 打在一个没有这份数据的键上（R3 键漂移的同一族错误），这条边界由用例钉住。
  回归：`backend/engine/assemble/runtime_role_workspace_key_test.go`（键随主会话、主会话未绑定时保持空）、
  `store/session/derived_owner_test.go` + `store/session_granular_derived_test.go`（派生归属 / 不误伤 /
  读写键不跟随）、`kernel/session/catalog_derived_project_test.go`（目录投影归位、项目格内不受影响）、
  `internal/host/session_derived_project_test.go`（适配层绑定快查）。

- **后台作业行（工作表格 `async:<句柄>`）的详情不再是一句永远转圈的「加载会话记录…」**
  （2026-10-29 用户报告：后台测试跑起来后点开那一行的详情，面板只有空文）。两段根因：
  其一，节点详情数据面只认「会话 / 子代理树 / `kind=subagent` 工作行」，后台作业行三条
  都不命中，`subagentview.Coordinator.SubagentDetail` 直接返回
  `node %q has no conversation`；其二，前端把这个错误吞成占位注释，于是「加载中」变成了
  永久终态。现在：执行域新增只读读口 `RuntimePort.AsyncOutputTail`（日志末尾有界窗口，
  **不推进 fetch 游标、不消费输出、不进模型上下文**，UTF-8 边界对齐并清洗控制字符/ANSI），
  `SubagentDetail.Async`（`SubagentAsyncRun`）如实带出状态/字节/行数/退出码/命令行/日志
  路径与输出窗口；`async:` 行先于会话查找分支处理，句柄不在册时仍返回详情并标
  `found=false`（不编造读数）。前端把三块面抽成纯渲染件（`nodeConversationHTML` /
  `nodeContextHTML` / `renderAsyncJobDetail`），作业行画实时输出，「上下文」如实说明没有
  快照，取不到详情时画失败原因——占位不再是终态。
  回归：`application/execution/subagentview/async_job_detail_test.go`、
  `application/assembly/integration/async_job_detail_test.go`、
  `backend/tool/registry/async_output_tail_test.go`、`gui/frontend/dist/plan-dsl.test.mjs`。

### Changed
- **goal 自动续跑的检查点从「被硬中断」改为「走到轮边界」**（2026-11 用户裁决：
  "会话结束之后判断 goal 是否 active、且没被 pause，没被暂停就继承上下文发继续，开下一轮"）。
  旧判据要求上一回合终态是 `TurnInterrupted`，于是"goal 还在、模型只是把这一轮说完了"一次
  都不续——实测就是目标没做完却再没人推它。现在只要轮到边界（`completed` / `interrupted` /
  `failed`）、goal 还在 `doing`、没被 ⏸ 也没被用户停止，就合成一条"继续"输入在同一上下文里
  开下一轮；`needs_user_decision` / `blocked` 仍按"等人"排除。
  - **续跑分成两类**：`TurnCompleted` 之后的是**推进型**（不计数、不退避——退避套上去会把
    正常工作拖成十分钟一轮）；`TurnInterrupted` / `TurnFailed` 之后的是**重试型**（计入
    `max_attempts_per_goal` + 退避，触顶记 truncated 止步痕等 ⟳ 清零）。记录里新增
    `ContinuationAttempt.Retry` 作为这个区分的落盘事实（旧档缺位 = 推进型 = 不计入上限）。
  - 判据落点：`application/execution/continuation.go` 新增 `turnEnded` / `retryEnding`，
    `continuable` 改读它们；`ContinuationFacts.InterruptedAt` 改名 `EndedAt`（任何轮终态都
    记时刻，横条才有"等了多久"可算）。回归：`application/execution/continuation_test.go`
    的 `TestContinuationFiresOnEveryTurnEndButNotOnWaitingForUser` 与
    `TestProgressionContinuationDoesNotConsumeRetryBudgetOrBackoff`。
- **提示词与工具描述：装配、记忆、goal 循环、前端宪法四件事写进该在的位置**
  （2026-11）。`team_plan` 的 `members[].plugins` 从"可选覆盖"改成**鼓励显式装配**：
  留空 = 继承宿主 = 工具面按宿主当时那个插件收窄 + **技能目录不注入**，teammate 只剩裸角色
  框架；描述里点明"teammate 没有自由文本 system prompt 字段，写插件提示词/技能描述再点名
  插件，才是给它装常驻指令"。`memory_write` 描述补上**写什么 / 不写什么 / 作用域怎么选**与
  两条实样。系统提示词新增 `Assemble Every Teammate`、`Long-Term Memory`、
  `Frontend Work: Semantics Before Motion`、`An Open Goal Means Another Round` 四节；前端宪法
  的可执行正文同时落进 `plugins/impeccable/plugin.md`（动效语义、加载态、流式 cadence、
  时长/缓动/弹簧、作用域、无障碍、层叠表、间距圆角），**不再要求"去读那份文档"**。
- **一段连续工具调用不再把对话流顶走：整段收进固定高度的可滚动窗口**
  （2026-10-29 用户报告：屏幕上「本段 42 次工具调用」把整段条目摊成一堵墙）。
  工具域抽屉改为一个**有界高度的滚动窗口**（`.tool-domain-list`，约 7 行高 + 右侧细
  滚动条）：条目按执行顺序全都在里面，不折叠、不分页、一条不藏；窗口滚到边界不会带动
  整页（`overscroll-behavior: contain`）。滚动位置在增量重绘时由 `captureUIState` /
  `restoreUIState` 保回来——贴着底就继续跟到最新一条，用户往上翻看历史时不会被自己的
  新调用弹回底部。回归：`gui/frontend/dist/components.test.mjs`。
- **会话树：新建的「工作区会话」不再先落进「未关联会话」，首轮在跑的会话不再从列表里消失**
  （2026-07 用户报告：发起对话时会话不在工作区里而在「未关联对话」里；发出第一条消息后
  会话条目消失，直到这一轮跑完才重新出现；连带看不到定时任务的会话条目）。两处目录投影
  各自缺一格事实：其一，草稿的工作区绑定是**视图级**事实（`workspace.bindInfo` 的草稿
  分支刻意不写存储绑定，要等首次提交物化），但 `Snapshot` 只补了草稿行、没把绑定补进
  `session_workspaces`，左侧栏按绑定分组就只能把它归进「未关联会话」——现在由
  `projectDraftWorkspaceLocked` 补上（没有工作区的「任务会话」草稿仍然为空，旧口径不放宽；
  渲染层也不再自己给草稿补行）。其二，会话目录只枚举**已落盘**会话，而会话只在回合收尾
  落盘：首轮整段在跑的时间、以及定时任务新建的后台会话，在目录里根本没有行——现在
  `withLiveSessionRowsLocked` 把内存里 running / queued / awaiting_approval 的会话补成目录行
  （标题取会话自己的标题，不借当前视图会话名），`StartScheduledSession` 在创建后立刻重采
  工作区投影并发布一次 `snapshot.changed`（旧路径的目录刷新对未落盘会话是空转）。
  回归：`application/core/session_directory_visibility_test.go`。

### Changed
- **会话右侧索引改为波浪刻度轨，并显示每轮最终 LLM 开头**（2026-10-29）：原用户输入
  索引的短条和窄提示升级为贴内容基线的细刻度轨；指针靠近时，邻近刻度按距离通过
  `transform` 伸长/回缩成连续波浪，离开后平滑复位；刻线颜色取当前主题的前景反色，
  深色背景用亮线、浅色背景用深线。摘要卡以主文本色显示用户问题，
  以下一用户输入前最后一条非空 assistant 回复的短摘要作为低对比第二层。
  `SessionInputIndexRow` 增量新增 `reply_summary` / `reply_chars`；问题摘要、轮次、
  定位键、未加载回读和键盘导航语义不变。回归覆盖 Go 纯函数、Application 全量索引与
  前端 `conversation-wheel.test.mjs`。

- **用户消息气泡：无边框、极淡半透明底**（2026-07 用户口径定稿）：`.message.user
  .message-body` 不画 `border`（用户要求"两侧不要那两条竖线"）、不铺实色，改用
  `color-mix(in srgb, var(--surface) 45%, transparent)`；深色皮肤下比背景亮一档、
  浅色下比背景白一档，圆角 / 右对齐 / 内边距不变。闸：
  `gui/frontend/dist/user-message-bubble.test.mjs`（无 border + 非实色 + 透明度 ≤50%）。

## [v0.1.2] - 2026-10-21

本版把两个此前**从未发布**的批次并成一版：先记 2026-10-15 / 10-21 的缺陷审计与
GUI 重排批，再记 2026-10-07 的工作单元 / 团队现场收敛批。两个批次的分类小节各自成套，
不同批次的同名分类互不累加。

### 批次一 · 缺陷审计与 GUI 重排（2026-10-15 / 2026-10-21）

#### Added

- **GUI 顶部导航、批量项目草稿与内联工作台（2026-10-21）.** 界面改为
  `一级导航 | 任务列表 | 会话/定时编辑区 | 右栏` 四列：一级导航为
  聊天 / 定时任务 / 插件管理并可收缩，底色只由深浅轴决定（纯白 / 纯黑）；
  第二列随导航切换会话、单行定时计划或插件条目；定时编辑器与插件 Skill 管理
  在中栏展开，不再使用任务弹窗或表格弹窗。运行状态弹窗移除
  Plugin/Skill 重复展示。新建项目先维护
  前端 temp list，再经 `Bridge.CreateWorkspaces` 一次批量登记，批量创建不绑定
  当前会话。右侧工作台取消“按钮 + 表格弹窗”：Todo 以打点表展示，Task 与
  Subagent 分节但共用后台长任务语言，Todo 空态明确显示「暂时没有 todo 项」。
  四栏改为无预留沟槽的齐边布局，中栏取消外圆角；`glass` 材质按左 38% /
  中 66% / 右 88% 递增不透明度。

- **Seele 发布依赖升到 `v0.3.5`，移除本地 `replace`（2026-10-21）.** 本版
  提供产品注入作业 Namer（`jobs.Namer` / `jobs.WithNamer`）；Seelex 的
  `go.mod` / `go.sum` / 本地 vendor 已切到 tag `v0.3.5`，不再依赖
  `G:/Program/go/Seele`，`vendor/modules.txt` 无替换行。

- **工作项卡点：`team_items` 多出 `gate` / `next` 两格，`team_close` 的拒绝文案逐件说清**
  （2026-10-15；审计 D7/D8）. 缺陷：leader 只能靠状态/依赖/绑定自己反推"这件事卡在哪"（真实
  会话里同一批取回工具被轮询几十次），而收口闸门的拒绝文案把几种情形一起列出来、不说当前是
  哪一种。现在编排面有一处**唯一判据** `teamwork.ItemGateOf`（终态 > 在飞 > 待裁决（含合并
  残边）> 失败 > 依赖闸门 > 可派）与一张卡点词表（`gate:依赖未 done` / `job:running` /
  `job:句柄已作废（可重派）` / `merge:改动未合并待处置` / `review:等你裁决` /
  `failed:待人工处置` / `ready:可派发` / `done:已验收`），每个卡点带 `Next()`——**说得出卡在哪
  就必须说得出怎么做**。同一判据同时喂三处：`team_items` 的两格、看板投影的两格、
  `team_close` 的逐件账目（`wi-x【job:running】→ 等它的回执…`）。认领"没落定"的那一格也不再
  自己按状态推一遍条件（那正是文案与事实漂移的来源）。用例：`items_gate_test.go`（八种卡点逐个
  钉住 + 闸门边界 + 拒绝文案点名）。

- **teammate 的收尾纪律进系统提示；尾插失败给可直接照做的下一步**（2026-10-15；审计 D6）. 缺陷：
  真实会话里 leader 为 4 件以上工作项手工补提交、变基、解冲突、合并——"完成即提交"此前只写在
  leader 的 SKILL 里，执行面没有任何约束。现在 worker 回合的系统提示**必然**带
  `<work-item-discipline>`（收尾前必须 git add + git commit；只动自己这件事的 worktree；做不完
  如实说明），且盖得住已登记的员工提示词（系统事实，不是角色可选项）。尾插失败/执行失败/正常
  三条回执都给出"下一步（照做即可）"（合并动作 / 销项 / 重派），不再只丢一句 bug 原文。

- **"实际壳"的单一事实源 + 系统提示环境段 + 权限白名单按方言分派**（2026-10-15；审计 D4）. 缺陷：
  `bash` 工具实际落到哪个壳**每次调用现算**（Git Bash → PATH → PowerShell/cmd 兜底），而模型面
  与权限免打断表都按 POSIX 写死——白名单放行、执行层跑另一个壳、命令必失败，模型只拿到一条执行
  错误（实测 34.4% 的调用折在判定上）。现在 `seelebridge/tools/shell_fact.go` 在**装配期解析一次**
  （进程内缓存），执行层（`scopedBashCommand`）、模型面（`bash` / `bash_bg` 工具描述携带方言提示 +
  系统提示的 Environment 段）、权限表（`PermissionRulesForShell`：免打断读命令按方言分槽，其余层
  只有一份）读**同一份结论**。注入方式：`contract.Dependencies.EnvironmentSection`（应用层不反向
  依赖执行面；装配期定值 ⇒ 前缀逐轮稳定）。用例：`shell_fact_test.go`、`environment_section_test.go`。

- **"缺失即状态"的模块 head 读面口径（文档 + 门禁 + 两处实现修正）**（2026-10-15；审计 D3）.
  通则落进 `docs/arch/absent-state-reads.md`：**"还没有这份数据"是状态，"读不出来"才是错误**，
  并给出三档合法表达（①空值档 零值+nil；②哨兵档 明确哨兵 + 调用方在边界处翻；③退役档 恒
  `fs.ErrNotExist`）与不适用边界（按 ref 的查找、写面判空）。实现层：两块**看板存档**的读面从
  "缺失即 `fs.ErrNotExist`"改成零值 + nil（`readOptionalModuleHead` 是模块 head 的默认档），
  消费方 `board_archive.go` 两种表达都认（零值 = 首次写；`fs.ErrNotExist` = 同一状态的旧表达；
  其余错误照旧"不覆盖"）。门禁：`sessionstore/absent_state_reads_test.go` 把三档逐条登记，
  **新增 head 读面必须进这张表**。

- **作业身份层：句柄自带命名空间（`bt-` / `bs-` / `bteam-`）+ 管理工具改名 `job_*`**（2026-10-15；
  审计 `docs/2026-10-15-teamwork-defect-audit/README.md` D1，方案
  `docs/2026-10-15-teamwork-defect-audit/naming-identity-fix.md`）. 缺陷：本进程里**并存两张作业表**
  （`seelebridge/tools` 后台作业表、Seele `jobs.Manager` 团队作业表），两边各自维护派发序号却共用
  同一套句柄形状（都从 `a1` 起），且两个管理工具名只差一个字母（`job_manage` / `subagents_*`）——
  把 A 表的句柄交给 B 表的工具会**静默命中一条无关作业**（真实会话实测：leader 想停 teammate 的
  `a5`，`op=done` 销掉的是一条无关后台作业并返回"成功"）。现在：契约层唯一一份命名空间表
  （`application/contract/dto/job_namespace.go`：`JobHandle` 铸造、`JobNamespaceOf` 识别、`JobHandleSeq`
  解析，分隔符是文法的一部分——`bt` 是 `bteam` 的前缀）；后台表按 kind 铸 `bt-` / `bs-`；团队表由
  Seelex 注入的命名器（`seelebridge/teamwork_job_namer.go`，走 Seele 的 `jobs.WithNamer`）铸
  `bteam-<seq>`——Seele 侧**不再自命名**；跨表调用在 `job_*` 边界**显式报错并点名 `subagents_*`**
  （正向白名单，第三张表出现时默认拒绝）。行 ID 仍是 `async:<handle>`（`async:` 是行命名空间，与
  句柄命名空间正交）。

- **验收闸门改判作业状态，并在验收通过时自动销项**（2026-10-15；审计 D2）. 旧口径用"句柄还在册"
  当"还在飞"的代理，于是终态行留在表里时闸门继续拒——而拒绝文案给出的出路（`subagents_kill`）
  对一条已经跑完的作业毫无意义，验收被卡在一句办不到的指示上（实测 `team_accept` 22 次里 4 次被拒）。
  现在闸门问的是**作业状态**（`jobRunning`：尾插先于终态完成，故"终态"已蕴含"合并 + 回执 + 状态三步
  都落定"，终态即放行），并且 `team_accept` 通过后由编排面自动销掉那条作业行（幂等，不要求 leader
  记得调 `op=done`）。**刻意不放**在尾插那一刻：那时作业还在跑（销项必然失败），且终态行正是"做完自动
  返回"与看板事件投影读的证据。

- **项目看板（Project Board）：会话级任务/里程碑的派生投影 + 按需读取面**（2026-10-14；契约
  `docs/arch/seelex-project-board.md`）. 把**已经存在**的两份投影（工作表格 `buildWorkTable`、
  teamwork 计划/运行态）按会话落成数据根下的追加式 JSONL 派生件
  （`<json_root>/project-board/project-<hash>/session-<hash>/{worktable,teamwork}.jsonl`）：
  **新增事实源 0 个**——纯字段映射，不判定、不重算状态；落盘由**既有**工具完成段被动触发
  （`refreshWorkTableFromSources()` 之后标脏 + 唤醒唯一 flush goroutine），单写者、内容指纹去重、
  差集补 tombstone、文件被删自愈（I1）。**不进模型上下文**：system/project 前缀与请求尾部都不进，
  能力开/关的装配前缀逐字节相同。按需读取面 = 插件技能条目 `plugins/default/project-board/SKILL.md`
  （只有 name+description 进技能目录）+ 只读有界工具 `project_board_read`（**只在**
  `limits.project_board.enabled: true` 时注册；越界显式报错、截断显式标注）。落点随后搬进**项目目录**
  （见本批 Changed），出厂开关随后改为**显式打开**（见本批 Changed）。出厂默认语义＝**关就是关**：不注入订阅口、
  不触发、零文件、读取面不注册。证据：`go build ./...` / `go vet ./...` 清洁；`go test ./sessionstore/`
  （M1 存储面 + M5 摘要渲染）、`go test ./application/core/ -run ProjectBoard`（投影/同步器/完成段）、
  `go test ./seelebridge/ -run ProjectBoardRead`（读取面）、`go test . -run ProjectBoard`（装配门 + I7
  前缀字节 + 投影不进请求 + 端到端读回）全绿；`TestEveryRegisteredToolDeclaresGroups` 71 个工具全部分封。

- **`@文件` / `+` 加号 / 拖拽统一为「工作区相对路径引用」，同一枚 chip 两处渲染**（GUI · `J-1b`；用户口径：
  "让 seelex 自己 grep 内容，我们负责传个文件地址就行"）. 新模块 `gui/frontend/dist/file-reference.js`
  （纯逻辑，不碰 DOM / Bridge）是「路径引用」的**唯一载体**：`normalizeFilePath = normalizeDropPath`
  （**同一个函数引用**——不复制第二份路径判据）、候选来自**已加载的**工作区树索引
  （`fileReferenceIndex` / `fileReferenceCandidates`：纯函数、按键路径不读盘）、插入只写正文文本
  （`applyFileReference` → `@<路径> `）、识别 `@` 形态与「读取工作树文件：」的裸路径形态
  （`fileReferenceTokens`，判据刻意保守：`@someone` / `and/or` / 句末标点不认）、渲染是**同一枚 chip**
  （`fileReferenceChipHTML`）的两种宿主——composer 草稿条（带 × 可删）与对话正文（点击开右栏文件详情）。
  三个入口（`@文件` 内联面板 / 工具条的 `+` 选择器 / 右栏工作树拖拽）只产出同一形状的路径文本，正文里
  一个字都不改写 ⇒ **agent 看到的就是路径**，据此自己 `read_file` / `grep`。**不新增 `reader` 角色、
  不改 `roles`、不搬内容字节、不动 `imageattach` / `multimodal`**；`@` 仍**不登记为输入前缀**
  （`application/core/completion.go` 只加注释说明三条理由：引用必须留在正文里让 agent 看见 / 这里没有
  需要后端分派的行为 / 三入口同一载体由此成立）。提示词口径落
  `internal/promptassets/assets/system/instructions.md`（「User-Attached Files Arrive As Workspace Paths」：
  自己读、不得凭文件名编内容、不要期待附件通道）。证据：`node --test "gui/frontend/dist/*.test.mjs"`
  = **760 pass / 0 fail**；`go build ./...` / `go vet ./...` 清洁；`go test ./gui/... ./application/core/...` 全绿。

- **Agent 驱动 GUI 打开待审阅文件：`show_files` 工具 + 会话作用域的可重放请求**（后端 · `J-2` D1）.
  新工具 `show_files`（`seelebridge/review_files.go`，组合根 `main.go:registerReviewFilesTool` 注册）：
  `files: [{path, note?, start_line?, end_line?}]`，语义 = "请 GUI 在侧边资源管理器打开这些文件供人审阅"。
  **一次调用 = 一次批处理召唤**，单次上限 `dto.MaxReviewFilesPerRequest`（10 份，用户口径 2026-10-12）；
  超限**显式报错**（不静默截断）。返回值回契约：`{requested, opened, files[], skipped[{path, reason}],
  request_id}`，`reason ∈ {sandbox, sensitive, binary, missing, duplicate}`——工具结果进对话并被后续回合
  读到。落点是**会话作用域的可重放状态**（不是一次性事件）：`session.View.ReviewRequest` →
  `Snapshot.ReviewRequest` / `SessionSnapshot.ReviewRequest`（`dto.ReviewRequest`），GUI 未开/被重连时
  起来按快照补放。失效语义对齐既有口径：会话切换各持一份（结构上清帧态）、工作区切换/解绑随树清空、
  不落盘。沙盒边界仍由 workspace 域统一裁决——裁决与前端读回走**同一个 Port、同一处 root**
  （`workspaceFilePort()`），本入口没有读磁盘旁路，**不可能绕过 containment / 敏感过滤 / 上限 / 二进制探测**。
  权限定级：`ro` 组（`r--`，默认 allow），即"agent 控制 agentGUI / 只读浏览"档，**不高于会话读写档**
  （不改共享状态；返回值只带路径与计数，文件内容不进上下文）——见 `docs/arch/agent-permission-subjects.md`
  §2.2/§7.2 第 5 条。

- **Agent 驱动 GUI 打开待审阅文件：前端 apply 路径（`review_request` → 抽屉 chip）**（GUI · `J-2` D2）.
  新模块 `gui/frontend/dist/review-request.js`（纯逻辑，不碰 DOM/Bridge）：解析快照顶层键 `review_request`、
  判定"新的一次召唤 / 同一份快照的补放 / 用户正在编辑"（`decideReviewApply`）、把清单映射成抽屉条目
  （`reviewRequestEntries`：只带 path(+note)，内容仍走既有 `Bridge.WorkspaceFileContent`——**没有第二条读面**）。
  `app.js:applyReviewRequest` 在快照渲染路径（`render(snapshot)`）上幂等补放：展开内容详情抽屉 → 逐个开 chip，
  **只有第一枚成为当前显示的详情**、其余只出 chip；同路径文件只激活、不重复读盘（复用 `openPreviewTab` 去重）；
  抽屉为空自动收起（`onEmpty`）。**chip 条溢出**：`file-preview.PREVIEW_CHIP_VISIBLE_LIMIT`（=5）枚以外折叠成
  「还有 N 个」可展开入口（`renderPreviewTabsHTML` 新增 `options.expanded`），当前显示的详情落在折叠区时换进
  可见区；控制器新增 `openDeferred`（批量开 chip + 懒加载：只为当前显示的那一枚读盘）与 `editing()`。
  **不抢视线（§7.2 本轮保守默认）**：apply 路径不切子页（不调 `revealView("code")`）、抽屉里已有正在看的文件
  就保留它（不拽向请求第一份）、用户正在编辑（预览编辑器开着）时整轮不抢、等下一次快照补放（不推进已应用水位，
  所以不会漏）。`snapshot-shape.SESSION_TOP_KEYS` 增补 `review_request`（会话顶层键，进程制品不得携带）。

- **文件预览：HTML（`.html` / `.htm`）只读态渲染为沙箱页面，点编辑才是代码**（GUI · 前端一致性批 `F-7`）.
  `previewKindForPath` 新增预览类型 `html`（`.html`/`.htm` 从 `CODE_EXTENSIONS` 移出）；只读分派
  `renderReadOnlyContent` 的 `html` 分支复用 `html-embed.js` 的沙箱口径（`buildHtmlPreviewDocument` /
  `renderSandboxFrame`）——正文只进 `<iframe srcdoc>`，`sandbox="allow-scripts"` 且**不给**
  `allow-same-origin`，srcdoc 内嵌 CSP `default-src 'none'`（外链 css/js 不加载、connect/img 网络出口关闭），
  不给 `allow-forms/popups/top-navigation`（表单/弹窗/跳转全无效）。**不走** `renderMarkdown` 的
  `purify.sanitize` + `innerHTML`（其 `FORBID_TAGS` 含 `style`/`iframe`，会把页面样式与结构抹掉）。
  `html` 纳入 `EDITABLE_PREVIEW_KINDS`：编辑态仍是源码、Ctrl+S 才落盘。边界：srcdoc 取不到同目录
  css/js，预览是「结构 + 内联样式」级（UI 以 `.file-preview-html-note` 如实说明）。只读分派两处共用，
  **提交内文件内容视图（`git-log-view.js`）同走一条且无写入口**（历史版本不允许任何写入）。
  `styles.css` 的 HTML 预览样式就近加在 `.file-preview-code` 段之后、`.file-preview*` 段内。

#### Fixed

- **`project_refresh` 两处断点（G5）：默认来源差一级目录 + 项目记录写键≠读键**（`sessionstore` ·
  红灯先行）。① `ProjectKnowledgeSources.MetadataPath` 默认曾为 `<root>/gui/module_dotting.json`，
  而模块登记表的真实位置是 `docs/gui/module_dotting.json` ⇒ 三路默认来源在本仓库全落空、
  `project_refresh` 恒报 `no sources`；默认值改指 `docs/gui`（三字段仍可覆盖，无来源继续显式报错、
  不产出空记录）。② `RefreshProjectKnowledge` 用 `builder.Root()`（扫描根绝对路径）当项目键读写，
  而读面（`main.go` 装配根 `RuntimeDeps.ProjectKnowledge`）用 `store.Workspace()`（`ws-<nano>`）
  ⇒ 写进去的记录永远读不到（全仓 `**/project-record.json` 零命中）；改为
  `RefreshProjectKnowledge(ctx, store, projectID, builder, force)` 显式收键、写入键=读取键，
  `main.go:registerProjectRefreshTool` 传 `store.Workspace()`，空键显式报错。
  证据（红灯先行）：`go test ./sessionstore -run ProjectRefresh -v` 修复前 2 FAIL
  （`open .../project-7eb3ccab7dc60ec2/project-record.json: The system cannot find the path specified.`；
  `默认 MetadataPath = ".../gui/module_dotting.json"`）→ 修复后全 PASS；新增
  `TestProjectRefreshWriteReadSameKey` / `TestProjectRefreshSourcesConfigurable` /
  `TestProjectRefreshRealRepositorySources`（按本仓库真实布局钉默认值）。

#### Tests

- **J-2 后端**：`seelebridge/review_files_test.go`（批处理上限显式报错且不越过落点、恰好 10 份放行、
  空清单/缺参形状错误、收据回报 requested/opened/skipped、落点错误上抛）；`application/core/review_files_test.go`
  （走**真实** `workspace.Repo`：敏感/二进制/不存在/目录/越界/重复逐类归因；投影进快照且深拷贝；工作区切换
  清空；未绑定工作区显式失败；全部被跳过不改写既有请求）；`gui/review_request_bridge_test.go`（`Bridge.Snapshot()`
  携带该格 + wire 字段名 `request_id`/`files`/`skipped[].reason` 跨语言钉住）；`docs/gui/schemas`
  的 `session-snapshot.schema.json`（`$defs.reviewRequest` / `reviewFileRef`）由 `e2e.TestGUIDocumentContracts`
  验证。

- **J-2 前端**：`gui/frontend/dist/review-request.test.mjs`（契约形状解析与半份契约丢弃、会话×request_id 水位、
  `decideReviewApply` 三态：新召唤应用 / 补放不抢 / 编辑中延迟且不推进水位、条目映射只带 path(+note)、
  `app.js` 在 `render` 里消费且 `openReviewRequest` 不切子页）；`file-preview.test.mjs` 新增 chip 条溢出
  （可见 5 + 「还有 N 个」+ 展开/收起入口 + 激活项折叠时换进可见区 + note 进悬停提示）。

- `gui/frontend/dist/file-preview-render.test.mjs`（`.html` 只读态 `kind=html` 且渲染出沙箱 iframe；离线
  CSP / 无 `src` / 无跨帧桥）、`file-preview.test.mjs`（`previewKindForPath` 分派、`.html`/`.htm` 移出
  `CODE_EXTENSIONS`、`canEditPreview` 收 html）、`file-preview-controller.test.mjs`（只读=页面、编辑=源码、
  Ctrl+S 才落盘）、`git-log-view.test.mjs`（提交内文件内容同走共用分派且无写入口）。

#### Changed
- **`subagents_dispatch` 的 `id` / `goal`：约束落到模型读得到的位置**（2026-10-15；审计 D8）. `required`
  只保证键在，空串照样能过——实测因此白跑一轮（`subagent "" must have id and goal`）。schema 补
  `minLength: 1` 与两条字段说明（同一批内唯一、非空；写清交付与验收判据）。

- **测试文件改名：`seelebridge/tools/job_manage_batch_test.go` → `job_*_batch_test.go`**
  （2026-10-15）. 内容是 `job_*` 的批量取回用例，文件名与旧工具名一起退役。

- **旧名 `job_manage` → `job_*`（代码与 `config/*.yaml` 零残留）**（2026-10-15）. 与团队作业面的
  `subagents_*` 只差一个字母的名字退役；新名字与句柄 token（`bt-` / `bs-`）同源，且与 `subagents_*`
  不共享 `job[s]_manage` 这段骨架。门禁：`job_migration_residue_test.go` 的退役名单加入 `job_manage`
  （`subagents_*` 仍在服役，两者互不为子串，Contains 判定不互相误伤）。`docs/` 与历史 CHANGELOG 按
  仓库既有口径作历史记录保留。

- **项目看板落点改按会话分目录（`docs/arch/seelex-project-board.md` §3 / §9.1 D-7 / §9 实现状态 M9）**.
  `<项目根>/.seelex/board/<会话 ID>/{worktable,teamwork}.jsonl`——一个会话一份文件；人读件
  `BOARD.md` 与项目摘要 `project-known.md` 留在看板根（全项目汇总）。三条都是用户口径：
  **防串写**（同一个投影文件只有一个写者，两个会话不再交替追加同一份）、**幂等可判**（水位/批号
  以"一会话一文件"为单位，幂等键退化成文件内 `Seq`）、**会话自维护**（回收 = `os.RemoveAll` 掉
  它自己那个目录，不必再从共享文件里筛行）。会话 ID 当目录名要过 `sessionBoardSegment` 那道闸
  （拒绝 `..`/分隔符/Windows 非法字符/控制字符/点空格结尾/>128 字节；写、读、回收三条路径都经它，
  回收是 `RemoveAll` 所以尤其不能省）；行内 `scope.session` 与目录会话不一致时显式拒绝
  （`projectBoardStampSession`——那是往别人的目录里塞行）。API 随之带上会话：
  `AppendProjectBoardRows` / `ProjectBoardWatermark` 增 `sessionID`，`ReadProjectBoardRows` 的
  `sessionID` 从"可选过滤"变成必填路径段，`ReadProjectBoard` 逐会话目录读并新增
  `MaxSessions`（缺省 `ProjectBoardReadMaxSessions=32`，落在 I5 有界里）。判据：`TestProjectBoardSessionsOwnTheirFiles`
  （两会话交错追加 ⇒ 各自文件只有自己的行、水位各自推进、回收只摘自己目录）、
  `TestProjectBoardRejectsForeignSessionRows`、`TestProjectBoardSessionSegmentGuards`、
  聚合读的 `MaxSessions` 截断。

- **项目看板收口：出厂档打开 + 触顶先压实 + 写侧端到端用例（`docs/arch/seelex-project-board.md` §9.3 R-1/R-2/R-5）**.
  三条都在收同一个口子——"文档说实现了，盘上却没有"：
  - **出厂档 `limits.project_board.enabled` 改为 `true`**：M1–M7 全落地、出厂档却关着 ⇒ 盘上永远一个文件都
    没有（2026-10-15 用户现场）。回滚臂仍是这一行改回 `false`。内嵌默认档经
    `scripts/sync-bootseed-defaults.ps1` 同批同步；`seelexctx` 的 `TestShippedSeelexYamlProjectBoardOpen`
    钉三条（打开 / 配置里不出现 `max_rows` / 注释不许再写旧落点 `json_root>/project-board`）——注释里那版
    旧落点正是"照文档去找却找不到"的直接原因。
  - **投影文件触顶后先压实（R-1）**：累计行数越界不再直接报错，而是 `compactProjectBoardFile` 折成每个
    `(会话, Key)` 的最新一行（顺带丢 tombstone）再原子重写；压实后仍越界才显式报错。原来那条路的后果更坏：
    同步器每轮"整份重盖"，触顶后**投影永久停在旧版本**（文件与 `BOARD.md` 都在，读的人当真）。压实复用
    `FoldProjectBoardRows` / `encodeProjectBoardRows` / `writeAtomic`，不新增第二套写盘实现；水位因此定义成
    **只增不减**（压实可能丢掉最大 Seq 那一行）。红灯先行：`TestProjectBoardKeepsUpdatingAfterBoundReached`
    （修前第 256 轮即 `行数越界（现有 511 + 本批 2 > 上限 512）`；修后 258 轮仍是最新一版、被删的 Key 不复活）。
  - **写侧端到端用例补上（此前唯一缺口）**：`project_board_write_test.go`——按生产口径建会话（建工作区 →
    `BeginNewSession` 早分配 SID → 绑定工作区 → 首次提交物化）+ 模型真的调 `todo_add`
    ⇒ `<项目根>/.seelex/board/{worktable.jsonl,BOARD.md}` 真的出现、行归属该会话、全项目扫描只此一份。
    它同时把 R-2 那条前提钉成实测：**视图会话 = 运行时当前 task 会话**时 `WorkTableRowsFor` 才取得到行，
    不经该口径的会话取到空集 ⇒ I6 退场、什么都不落；结构性根因（`taskRecordsForSession` 把"视图会话"重写成
    `""`，等于复制了一份 runtime 本来就有的分区判据）留在契约 §9.3 R-2，单独立一轮修。

- **项目看板落点搬到项目目录（`docs/arch/seelex-project-board.md` §3/§9.1 D-5）**. 派生投影的物理落点
  从数据根的 hash 目录改为**项目根**：`<项目根>/.seelex/board/{worktable,teamwork}.jsonl`（去 hash、
  一个项目一份平铺文件、多会话共用，会话维度写在行内 `scope.session`）+ 人读件 `BOARD.md`
  （由折叠后的行确定性渲染：不落 `at`、不渲染 `scope.project`），
  `project-known.md` 同目录。理由：旧落点不可提交也不可归属（数据根在工程之外、目录名是 hash、
  行内带 `ws-<nano>`）；搬进项目目录后**落点即项目归属**，外部 agent（codex / claude code）直接读盘上的
  `BOARD.md` 就能接手，且 `.seelex/` 已在 `.gitignore` 的运行时数据段 ⇒ 派生件自动不入库。
  窄端口两处：装配侧 `core.Service.ProjectRootFor(sessionID)`（来自 `WorkspacePort.SessionWorkspace`，
  未绑定 ⇒ `""` ⇒ **不落盘**）；存储侧 `Router.SetProjectBoardRootFor(func(sessionID) string)`
  （存储面不认识工作区 ⇒ 会话删除回收从 `jsonRepository.Delete` 移到 `Router.DeleteWorkspace`）。
  并发口径：写盘锁改**按文件路径分片**，数据根的 `lock.owner` **不再覆盖**项目目录里的这份投影。
  签名随之收敛：`ProjectBoardDeps.ProjectIDFor` → `ProjectRootFor`，
  `AppendProjectBoardRows/ProjectBoardWatermark/ReadProjectBoardRows/ReadProjectBoard` 首参一律改 `projectRoot`、
  `project_board_read` 新增可选入参 `project_root`。判据：`sessionstore/project_board_landing_test.go`
  （红灯先行：搬迁前 FAIL「投影仍落在数据根的 hash 目录」；正面：两份 jsonl + `BOARD.md` 出现在
  `<项目根>/.seelex/board/`）；装配门用例同时断言**数据根零文件**。

- **前端一致性批（`docs/2026-10-12-frontend-consistency-and-fixes`）：视觉基线 B0 + 纯前端六条**（GUI ·
  `gui/frontend/dist/`，dist 即源、无 bundler。里程碑 M1 由 teamwork 分工落地，逐件带 `node --test` 证据）。
  - **B0 视觉基线**：`styles.css` 顶部新增「B0 · 视觉基线规则」块（半径只走 `--r-*` token；悬停/选中只用既有
    信号；行密度走 `--row-min-h`；横向贴边条必须与滚动容器同宽；颜色只取主题 token）。新增
    `style-baseline.test.mjs` 钉住「裸像素圆角只减不增（基线 49）」与「半径 token 仍由顶部 `:root` 单一供源」。
  - **F-1 对话轴可发现**：`.conversation-shell .conversation-wheel` 默认 `opacity: .92`（不再只靠悬停整个对话
    外壳点亮），刻度升级为可点/可悬停短条（`--r-md` / `--surface` / `--border`），当前刻度改用与左栏
    `.session-row.is-active` 同族的 `--tick-hot` / `--border-running`。刻度来源（仅用户输入）与几何算法不变。
  - **F-2 工作表格去底部灰挡板**：批次页签从表格下沿并入 `.work-table-head` 的批次筛选行（与表格同宽同源），
    `.excel-sheets` 去掉 `border-top` / `--surface-2` 灰底；`.excel-sheet` 的重复覆盖由 4 处收敛为 3 段
    （基础 / 动效 / reduced-motion）。筛选与计数仍只走 `batchesInScope`。
  - **F-3 资源管理器子页**：`.code-pane-tab` 收敛到 `--r-md` + `--hl-fill` / `--hl-ink` 同族选中态（不描边不投影）；
    工作树 / 提交记录 / 工作区更改三页的行壳走 `--row-min-h`；`.code-pane-body` 仍是唯一滚动源。
    行容器再补 `align-content: start` + `grid-auto-rows: max-content`：三页自己是 grid，`align-content`
    默认 `stretch` 会在行数不足时按拉伸线把行摊平分掉面板高度（规律：行距 = 面板高 ÷ 行数）。实测
    （真渲染件，改前取同资产 CSS 沙箱）：提交记录 3 条 行距 204.61px → 30px、泳道断开量 174.61px → 0；
    提交详情 3/12 文件 头部 295.55 / 160.55px → 67.25px、文件行距 106.09 / 37.77px → 30px；工作区更改
    4 项 `.changes-row` 124.56px → 30px；工作树 4 项 `.tree-node` 201.95 / 141.97px → 90 / 30px
    （`.tree-row` 自身恒 30px）。20 条的档位两个值都不改变几何。与左栏 `.stack-list` 同一类故障、
    同一处解法。
  - **F-4 压缩帧条目瘦身**：侧边条目收敛为一行元数据摘要（seq + 「栈顶」+ 原因，时间/来源/区间/估算进 hover
    `title`），下线行内 `compaction-stack-detail` 展开路径，点条目改开既有 `#compaction-frame-modal`；
    门禁以「逐关耗时清单」为唯一展现，删掉借用 Plan 面板的轨道。「打开的是哪一帧」仍按 (会话, frame_ref) 判定。
  - **F-5 内容详情高亮 + mermaid**：补齐 highlight.js token 配色（`--code-*` 映射并与 markdown 代码块共用）；
    新增 `mermaid-diagram.js` 与本地 `vendor/mermaid/`（离线，走既有 `vendor-loader.ensureVendorScript` 懒加载），
    markdown 里 `mermaid` 围栏渲染为图、失败或未就绪降级为代码块。
  - **F-6 消息块邻接圆角**：渲染期按上/下一条的 kind 与归属产出 `is-joined-above|below|both`（同时写
    `data-joined-above|below`）。不同类（LLM ↔ 工具过程）始终融合，同类仅在换轮次/换角色归属时分割。
- **测试**：前端 `node --test "gui/frontend/dist/*.test.mjs"` 762 用例全绿（B0 半径闸 3 例、
  F-1/F-2/F-3 的样式闸、F-5 的 mermaid / vendor 懒加载断言、F-6 邻接类断言；F-3 再补一条行容器
  `align-content` 闸——`style-baseline.test.mjs` 9 → 10 例，其余文件 752 例）。

#### Removed

- **Agent Team 用户面整条退场 + `@<团队>` 手动召唤删除**（后端 + 前端 · `J-1a`；用户 2026-10-12 拍板
  「`@<团队>` **直接删除**，`@` 这个字符让给文件指代」，即
  `docs/2026-10-12-frontend-consistency-and-fixes/README.md` §7.2 第 1 条选"删除"而不是"保留隐藏入口"）。
  **这是破坏性变更**，被删的能力面：
  - **`@` 手动召唤团队**：`application/core/input_team.go` 整份、`@` 的前缀登记（`SigilTeam` 常量与
    `sigils` / 路由接线）、`Suggestions` 的 `@` 分支与团队库进程内快照、`@` 空参与未知团队的提示文案。
    `@` 不再是输入前缀（字符改给 `@文件` 用，见 `J-1b`）。
  - **前端 Agent Team 面板**：`gui/frontend/dist/agent-team-view.js`、`#team-section` 折叠块、`app.js`
    的面板状态 / 刷新 / 动作 / 编辑器一族，以及空态与 composer placeholder 里的「`@` 手动召唤团队」文案。
    **团队看板（teamwork：`#team-board-section` / `runtime.teamwork_board`）原样保留**。
  - **Bridge 与 headless RPC 面**：`Bridge.AgentTeam*`（装配 / 角色 CRUD / 工作顺序 / 团队库 / 员工库 /
    全局母本 / 员工提示词 / 提示词优化）、`gui/headless_team.go` 的 `team.*` 及其 6 份真机探针。
  - **库与母本**：`sessionstore/team_global.go`（团队库 + 员工库 + 默认顺序母本）、
    `sessionstore/team_library.go`（旧项目级团队库）、`application/core/agentteam` 的
    `factory.go` / `registry.go` / `library.go` / `global.go`、`agentteam_service.go`、
    `agentteam_role_index.go`、`internal/adapters/agentteam_ports.go`、TUI 的 Alt+T 面板段。
    磁盘上的 `team/library.json` 等数据文件**未删**（只是代码不再读它）。
  - **保留（不是"退场"，是与 goal/teamwork 共用的基座）**：`agentteam.RoleSessionID`（角色会话号派生的
    唯一实现）、role draft / sync / floor、`dto.RoleDraftRow` / `dto.RoleSnapshot`、`AppendRoleDraft` /
    `SyncRoleDraft` / `RoleSnapshot`、`sessionstore/team_registry.go`、`seelebridge/teamwork/**` 与
    `sessionstore/teamwork.go`、`Bridge.AgentTeamRoleSnapshot`（**保留原名**——团队看板「员工会话」
    入口在用；去掉的只是它对已删 `AgentTeamView` 的回退）。
  - **如实登记的后果**：①「会话已装配团队」这一读面恒为"未装配" ⇒ goal 的角色环/逃生与 TL 角色行
    记录成为**不可达路径**（保留形状、不改 goal 行为，已写进模块 README）；② `main.go` 注入的
    `SetRoleSessionPolicyResolver` / `SetRoleSessionOwnerResolver` 随之摘除（它们的事实源就是被删的
    反向索引，对本工作流恒为"未命中"）——员工/评审者的权责收窄不受影响，角色回合执行体按构造写 ctx
    （`tools.WithEmployeeGrant`，`seelebridge/runtime_role_turn.go`）仍是权威通路。
  - **证据**：`go build ./...` 成功、`go vet ./...` 清洁；`go test ./gui/...` 与
    `go test ./application/... ./sessionstore/... ./session/... ./tui/... -count=1` 全绿；前端
    `node --test "gui/frontend/dist/*.test.mjs"` = **736 pass / 0 fail**（退场带走 55 条面板用例，其中
    12 条按"角色会话只读面"原样搬迁成 `role-session-view.test.mjs`，另新增
    `agent-team-retirement.test.mjs` 的 5 条退场守卫）。落地方式：里程碑 `m-integration-2` 的
    `wi-j1a-be` / `wi-j1a-fe` 两件并行（一 Work Item = 一 worktree），leader 独立复核后合并
    （82 + 19 文件，+1718 / −13348）。

- **退场面板的死样式清理**（GUI · `wi-j1a-css`）. Agent Team 面板退场后，它的 CSS 成了永远匹配不到的选择器：
  `styles.css` 摘掉 112 条规则（含 hover / `:focus-visible` / `[hidden]` / `@media` 内的同名规则），净
  −342 行 / −14542 字节；与活体共用的 6 条块只摘死项（`.team-member-role` / `.team-floor` /
  `.team-member-name` / `.team-panel` / `.team-block` / `.team-table` 保留——`role-session-view.js` 与
  `team-board-view.js` 仍在用）。新增 `gui/frontend/dist/agent-team-css-retirement.test.mjs` 钉住
  「已退场前缀在 `styles.css` 里 0 命中」（按**选择器类名 token 前缀**判，`team-board-*` / `scheduled-*`
  不受影响）并带负控（临时塞回死选择器 → 闸红）。

### 批次二 · 工作单元与团队现场收敛（2026-10-07）

这一版是**工作单元（workunit）与团队现场（worktree）的收束批**：把「一件事 = 一个 Unit = 一套
Session + worktree」从作业端口长成完整生命周期契约，subagent 与 teammate 两条链都留了真机 /
真 git 的验收读数。

#### Added

- **workunit 从「作业端口」长成完整生命周期契约.** 作业面四格（提交 / 读数 / 控制 / 信号）+ 合成，
  端口形状在编译期钉住；父子契约面拆成 `Lifecycle`（一份实现 + 两个注册点：`lifecycleHost` 收口
  生命周期，两个注册点只留读数与转发）+ `Unit` 读数 + `Ownership`；现场名读数显式化（父只在调用方
  没给时按命名约定派生）；subagent 侧与 teammate 侧各自接线（`ClassifyFinish` 分类、恢复说明前缀族、
  Unit 适配器、会话落盘与回灌）。
- **会话恢复（重启回灌）进契约.** `SessionLedger` 结构上复用 `NodeSessionStore`，配 `Resume` 与恢复
  说明容器；重启后认领团队现场、重派同一 `nodeID` 不丢未提交产出。
- **teammate 的插件装配（权限 × 能力两轴专业化）.** 计划成员条目可带插件装配（上限
  `limits.plugins.per_teammate`），精选目录写侧支持「发现 → 读回 → 落进 yaml」（agent 自建插件自动
  登记），装配读数进团队看板 / 员工档案 / 编辑面板 / 提交侧。
- **回放窗口分页.** subagent 按节点、teammate 按会话，实时读法从「只有尾巴」改成「有界窗口 + 分页」。
- **合并挡路有自己的分类**（`ErrMergeBlockedByMain`）+ 收尾合并串行化 + 节点 `merge_blocked`；
  后台作业在跑时提交走既有消息队列（fork 执行门控退役）。

#### Changed
- **装配面不再说假话：「自动回合」与「派活回合」拆成两件事.** 旧口径把 `RolesWithExecutor` 当成
  "谁有执行者"，于是对一支**正要派活**的团队说「暂无可执行者 …需要宿主为它接执行者」——而
  `team_dispatch` → 作业 → `Runtime.RunWorker` → `runRoleRound` 对任何在编角色都跑真回合。现在：符号
  `AutomaticTurnRoles` / `rolesWithoutAutomaticTurn` / `StopNoAutomaticTurn`，wire
  `TeamSchedule.Unexecuted` → `NoAutomaticTurn`（`json:"no_automatic_turn"`）、停止原因词
  `no_executor` → `no_automatic_turn`（dto / TUI / 前端标签与徽标），文案改成「没有自动回合（装配
  本身不产生回合）；要 leader 派活（team_dispatch）才会跑真回合」。真机读数：`design_notice_declared`
  恰一条、`design_notice=[]`、真回合 1 助理 / 1 用户行。
- **状态面统一成契约枚举（int + iota），编码口径唯一一份.** 回合 / 会话可见状态 / 计划 / 节点 / 目标 /
  评审者 / 定时任务上次结果 / 恢复单元 / 工具事件 / 异步作业 / 计划批次结果等格子都改用具名枚举，
  `String()/Parse/MarshalJSON/UnmarshalJSON` 一律转调 `application/contract/dto/state_codec.go`；落盘格
  保留 wire 字符串，但转换点只留一个具名函数（未知词不炸、也不静默当终态或成功）。两道门禁钉住：
  `e2e/state_enum_cast_gate_test.go`（`string(枚举值)` 全仓零白名单）、
  `e2e/subagent_status_vocabulary_gate_test.go`（按格声明写方 / 读方与取值面）。
- **阶段口径整条退场**：团队计划改里程碑（`Milestone` 屏障）+ Work Item（一 Work Item = 一 Session +
  一 worktree），`team_plan` 增 `name` / `depends_on`，看板去阶段分组。
- **对外形状变更（明说）**：headless / 面板读到的 `TeamSchedule.unexecuted` 字段与停止原因词
  `no_executor` 换成 `no_automatic_turn`；`model.ToolCall.Status` 的取值面并成 `dto.ToolEventStatus`
  （`running|success|error`）。老会话与老记录仍可读（宽松 `UnmarshalJSON`，落盘词不变）。
- **团队侧边栏瘦身 + 详情页下钻**（GUI）：看板只报最小可读集——一块里程碑（抬头行：名字 / 状态 /
  进度 / 屏障 / 跨度 / 内容摘要）+ 名下**每件工作项各占一行**（一行一件事、一行恒一格）+ teammate
  一行一位（名字 / 状态 / 负责几件事 / 工作区）。细节交给三种详情页（里程碑 / Work Item /
  teammate，同一套「抬头 + 切换行」的壳），**Work Item 页被另外两种页复用**，插件装配从看板行搬进
  teammate 详情页的「插件装配」页签。真甘特的边与箭头整条退场（`layoutTeamGanttEdges` /
  `scheduleTeamGanttLayout` / `renderTeamWorkItem` / `renderWorkItemSessionPanel` 与
  `.team-dag-edge*` / `.team-dag-frame*` 一族样式删除）：依赖改在详情页的「依赖」页签里逐条列全
  （每条带那头的状态 + 被谁依赖）。横轴仍是**依赖槽位**（不是时间，计划里没有工时事实）。
- **看板行的两处口径校正**（GUI，2026-10-08）：①**一行一件事**——工作项在工作项这一级是不可再分
  的单位，一件一行；上一版把同槽并行的几件横切成 n 小格（`--n` / `--k`），一件工作项只剩半格宽，
  "两件事"与"一件事被切开"分不出来（同槽并行现在是**不同行的同一列**，横切的理由随之消失）。
  ②**无名色带退场**——里程碑跨度原先画成一条没有标签的色带、框在格子外面，读的人第一句话就是
  "这个框是啥"；跨度改用抬头行里的文字「跨槽 s–e」说（`data-sum-start` / `data-sum-end` 仍机读
  得到），空里程碑也不画零宽菱形，只写「尚未排活」。看板行同时**可点**（左列编号 + 右列整行都是
  热区，走详情页同一条 `data-team-page-open` 下钻钩子）。
- **子页（详情页）上栏统一**（GUI，2026-10-08）：三种详情页共用**同一套上栏**——抬头两行（类种
  chip + `id · 名字`／状态与标记 chips，状态永远排第一）+ 切换行一行（返回 + 页签）。页签是同一个
  写法（标签包在 `.team-page-tab-label`、计数走 `.team-page-tab-count` 徽标，不再拼进标签文本），
  窄栏**横向滚动不换行**（上栏不会被顶成两三层），返回键长了截断且全文在 `title` 里。上栏整体
  `position: sticky`（滚到页中段、来回切子页时"这是哪一页、有哪几个页签"始终在眼前）。弹窗头只写
  「团队详情」——标题归页自己的抬头，之前两处都写标题，同一句话在屏幕上是两遍。

#### Fixed

- 缺陷 A：`team_accept` 释放幂等——worktree 已回收时不再报 exit 128。
- teammate 工具根绑到自己的 worktree（指派名去前缀后再查现场）；teammate 会话入口只认「这件事自己的
  会话」，不再看到主代理的会话。
- 收口端闸门：变基 / 合并没落定不许 `team_done`；验收是链尾，在跑的工作项拒收（不再与尾插抢现场）。
- 收尾合并目标取自现场记录的 `MainBranch`（对齐后再合，后一个单元不再把先前已合回来的那件踢成另一支）。
- **恢复侧记录记身份**（`NodeUnitRecord.Kind`）：teammate 单元记录不再以 `interrupted` 长成子代理树
  节点 / 工作表格假行（现网现象已复现并修掉）。
- 压缩记录另开持久通道 + 帧 Chapter 2 边界对齐（重启后记录不丢）；新会话必须绑定会话上下文存储。
- 计划头读-改-写原子化（按 Key 分片的计划锁 + 尾插两段式，慢合并移出临界区）。
- **CI 门禁「检查 return nil, nil」转绿**：10 处改成显式零值 `[]T(nil), nil` 并就地写明为什么——nil
  在这些格子里是「空结果 / 不覆盖 / 未登记」的事实，不是吞错。

#### Removed

- `team_retire`：结束 / 归档 / 删除只剩 `team_close`（回收唯一入口）。fork 执行门控退役。

## [v0.1.1] - 2026-10-03

### Added

- **会话内 HTML/SVG 渲染块开了一条受控的反向通道：画布里的动作可以驱动会话.** 渲染块一直是
  `sandbox="allow-scripts"`（无 `allow-same-origin`）的 iframe，块内脚本够不到应用；反方向过去
  **完全没有出口**，所以图只能看不能点。现在加了一条窄路与一套判据：块内可 `postMessage`，
  宿主按 **`event.source` 与既有渲染块 `contentWindow` 的身份比对**（沙箱 iframe 是 opaque
  origin，`event.origin` 恒为 `"null"`，按 origin 判等于不判）放行**白名单动作**——
  `ask-agent`（向本会话发一条请求）、`fill-composer`（只写输入框、绝不发送）、`copy-text`、
  `open-source`（展开该块源码）。声明式写法 `data-seelex-action` + `data-seelex-payload`
  由桥的文档级委托接住，模型不必为"点一下"写脚本；也可用 `seelex.emit(action, payload)`。
  三道闸门保证"有后果"的动作不被滥用：**块级自愿**（围栏写 `interactive=1`，说明牌同步显示
  「可驱动会话」，非自愿的块发来 `ask-agent` 一律拒）、**块内真实手势**（帧内脚本按
  `event.isTrusted` 记时，只有 1.5s 内的真实点击/按键才放行——`onload`/`timer` 自动重放一律
  丢弃）、**宿主侧滑动窗口限流 + 同正文去重**（连点、循环重放不给第二次）。协议与注入脚本在
  `gui/frontend/dist/html-embed.js`，宿主判据在新增的 `gui/frontend/dist/embed-bridge.js`
  （纯函数，含 `embed-bridge.test.mjs` 5 条用例），接线在 `app.js`。
  提示词层（`internal/promptassets`）同步给出配方与红线（形状而非标签承受点击、动画写
  `transform-box`、driving 动作不许接在 `onload`/timer 上），并新增一条 harness 用例。

- **工作台「目标」子页有了看板与详情（goal 看板的可见面）.** 面板主体换成一块**看板**：
  上面是大的 **active seq**（当前目标在本会话 goal 序列里的序号，取 `goal` 记录自己的
  `g-<n>`，不是打点条数、也不是它在栈里的位置），下面是「我发出的最近一次任务」（最近一条
  非空用户输入，小字一行）；**目标结束（栈上没有 active 帧）看板就没有了**。点开看板出
  一份**内容详情**（资源管理器「内容详情」口径的属性表）：序号 / 状态 / 标题 / 目标正文 /
  完成条件 / 非目标范围 / **完整打点流水** / 创建与更新时间，嵌套压栈时逐帧一节（栈顶标
  「当前目标」）。只读投影因此补齐了详情面缺的字段：`dto.GoalFrameView` 新增
  `OutOfScope` / `CreatedAt` / `ProgressAll`（后者是这一帧保留的**全部**打点；`Progress`
  仍是卡片用的最近 3 条）。看板与详情是两个纯渲染件（`gui/frontend/dist/goal-board-view.js`，
  含 10 条 node:test），DOM 接线与弹窗在 `app.js` / `index.html`。接线由
  `gui/goal_board_wiring_test.go` 钉住（模块没接 = 没有看板；点击落点没接 = 点了没反应；
  弹窗元素没进 DOM = 弹窗是空的），并反向钉住 `current_seat` / `round_error` /
  `break_reason` / `goal-gov-broken` / `goal-gov-error` 不许再从门外爬回来。

### Changed
- **SVG 渲染块的两条兜底默认（实测得来）.** `:where(svg text){pointer-events:none}`：`<text>`
  标签压在图形上时会**吃掉**指针事件（点在字上的 click 到不了图形），标签因此默认不当命中面
  ——要让标签自己可点，写 `style="pointer-events:auto"` 或任意一条自己的 `text` 规则即可
  （`:where()` 特异性为 0，不为难作者）。`:where(svg rect,…){transform-box:fill-box}`：CSS
  `transform` 作用在 SVG 元素上时默认参考框是 viewBox，`rotate()` 会绕画布中心转，`fill-box`
  才是作者通常要的"就地转"。两条都在 `EMBED_BASE_CSS`，作者写了自己的规则就听作者的。

- **旧 goal（席位轮换）的残余物清完：把「已退场的机制」当现存机制写的注释与文档全部改成事实.** W3
  删掉了座位循环的代码，但一整批**注释/文档仍在陈述它还在**（`newGovernor 据此决定 main/tl
  座位要不要长出来`、`真正驱动轮次的是 goal 治理的座位循环`、`座位存在性`、`goal.gov_break`、
  `contract.RoleTurnPort` / `RoleSeat` 那条适配层…）——这正是简报点名的"有误导性的陈旧代码"。本次逐条改正：
  `application/core/agentteam/{README.md,scheduler.go,runtime.go,testspecs_test.go,runtime_test.go}`、
  `application/core/{agentteam_runtime.go,agentteam_fixture_test.go,chat.go,goal_coordinator.go,
  goal_service.go,goal_team_wiring_test.go,input_team.go,input_team_test.go,input_team_work_test.go,
  service_components.go,service_state.go,README.md,README-input.md}`、
  `application/contract/dto/agentteam.go`、`application/README.md`、
  `seelebridge/{runtime_role_turn.go,runtime_goal_tl.go,teamwork/README.md}`、
  `gui/{README.md,headless_goal_test.go}`、`gui/frontend/{README.md,dist/agent-team-view.js,
  dist/agent-team-view.test.mjs,dist/app.js}`、根 `README.md`、
  `docs/arch/{README.md,agent-team-seat-vs-claim.md}`。用户可见文案也去掉座位口径
  （装配回执「N 个席位在编」→「N 名成员在编」）。前端**死样式**一并删除：
  `.goal-gov-broken` / `.goal-gov-error`（座位轮转断环/回合失败横幅，已无渲染点）。
  保留的是**显式退场注记**（"已随席位轮转退场删除"这类）——它们防误读，不是残余物。

- **The goal seat loop is retired end-to-end (stage-3 W3).** The per-turn governor
  ("exec yields → advisor reviews", one seat at a time — the serial drive the user
  called out) is gone: `AdvanceAfterChat` now only records the turn boundary (exec
  ledger watermark + work summary) and the team-ring escape bookkeeping. goal is
  driven by prompt-level leader dispatch (`plugins/default/goal/SKILL.md`), and
  terminal judgement happens only at explicit entries — the `goal_propose_finish`
  gate and the approval pre-screen. Removed: `application/core/govern` (whole
  package), `goal/adapter.go`, the seat job face (`jobs.KindSeat` / `SeatExecutor` /
  `SetSeatRoundRunner` / `RunSeat` / `DispatchSeat` / `JoinSeat` /
  `teamwork.SeatRequest|SeatRunner|SeatRoundRunner`), headless `goal_gov_next` /
  `goal_gov_break`, and the governance view's `Round` / `RoundLimit` / `CurrentSeat`
  / `Broken` / `BreakReason` / `RoundError` fields (GUI + TUI panels updated). Kept
  unchanged: `goal.Controller`, the `Supervisor`, the terminal gate, the approval
  pre-screen, and escape. See `docs/devlog/2026-10-03-seat-rotation-retired.md`.

### Fixed

- **会话切换与「提交 / 上下文恢复 / 角色活动」之间的数据竞争收口（race-and-coverage 作业偶发红的根因）.** `Snapshot.Session`
  由热切换在 `Core.ViewMu` 写锁内**整体改写**（`application/core/session_lifecycle.go` 的 `hotAttachSession`：
  `service.Core.Snapshot.Session = SessionState{...}`），而若干「回退读当前会话」的路径是**锁外裸读**——同地址读写并发即数据
  竞争，Go 的字符串头撕裂读会让会话 ID 变成一个不存在的值。CI 已在 `TestWorkspaceSwitchConcurrentWithBackgroundPersist`
  上复现（Write 在 `hotAttachSession`、无锁 Read 在 `startChat`），因此按同一口径收口全部读点：`Service.startChat`
  （`application/core/chat.go`，即 CI 命中的那一处）、`finalizeReActBudgetWithSink` 与 `recoverProviderFailureFor` 的回退
  分支、`removeProviderContextRecovery`、`discardPendingSubagentContexts`、`SubmitToSession` 里的 `sessionLoaded` 判定，
  以及 Runtime 回调 `HandleRoleToolActivity` 读 `Snapshot.Chat.RequestID`。每个点都是「读锁 → 取值 → 立刻解锁」，锁内不
  做任何会再取锁或走外部端口的调用；`sessionLoaded` 的既有调用方 `resumeSession` 本来就持读锁，所以收口落在**调用点**而不是
  函数内部（`sync.RWMutex` 不支持递归读锁）。
  验证：`-race` 下该用例 40/60 轮连跑、根包全量多轮与 `application/core` 全量均无 `DATA RACE`。
  另：同一作业还有第二个、与并发修复**无关**的偶发源，本次一并修掉——`TestBackgroundCompletionWhileSwitchingToC` 的阻塞
  provider 在阻塞前不落地响应头，而客户端传输层的 `ResponseHeaderTimeout` 是硬编码 60s（`seelebridge/account/transport.go`）：
  慢机器或 `-race` 下用例自身的编排超过 60s，那一轮就以 `net/http: timeout awaiting response headers` 提前结束，
  「该轮仍在阻塞」的断言随之失真（CI run 37118931912 的 race-and-coverage 就是这样红的：60s 处报该错误、90s 处
  `C second turn did not block`）。修法是让模拟更贴近真实 provider——阻塞前先 `Flush` 响应头（真实 provider 此刻早把
  200 + SSE 头发回来了），阻塞语义不变，体侧 idle 超时 300s 足够；对照实验（`git stash` 掉并发修复后复现结果逐字一致）
  证明它与并发修复无关。

### Notes

- **M0's last step — moving the background-job face onto Seele's `jobs.Manager` — is blocked on the frozen
  `jobs` contract, not on effort, and the blocker is now written down with reproducible evidence.** The
  async face (`bash_bg` / `read_batch` / `job_manage`) and the framework's `jobs.Manager` disagree on
  seven points that cannot be bridged while the existing `async_*_test.go` cases stay untouched:
  `Dispatch` demands a non-empty `Description` while the pinned cases call `begin` with an empty one;
  `Dispatch` starts the executor and opens/holds the per-job output file immediately, while the pinned
  cases treat `begin` as register-only and require the output directory to be removable while jobs are
  registered (Windows `RemoveAll` fails on the held handle — Go opens without `FILE_SHARE_DELETE`);
  `Fetch` advances the cursor and auto-retires in one step while the tool face is two-phase
  (`advanceTail` read, then `markCursor`); the manager exposes no external "synthesize terminal state"
  entry beyond the executor's `Sink`, while `registry.finish(handle, exit)` is a public method the cases
  call directly; the manager keeps no readable retired-state literal (only `ErrRetired`) and never
  deletes per-job output files; and an executor cannot learn its own handle from the `Spec`. Every one of
  these can be papered over from the Seelex side only by keeping a second copy of the state machine
  there — which is exactly what M0 set out to remove. `docs/arch/teamwork-leader-worker-architecture.md`
  §12 records the evidence (probe outputs + source anchors) and lists the six minimal `jobs` additions
  that would let the move land as a byte-for-byte-preserving facade. **No production code changed this
  batch; the async face's behaviour is unchanged.**

### Changed
- **The ring's channel-dispatch and order-editing interfaces are retired (the M4 dead-code list's item #3),
  and the earlier "no production consumer" reading is corrected in the same breath.** `TurnScheduler` kept
  a second dispatch path (`Requests` / `Request` / `Next`) whose producer — "each role's own agent loop" —
  never landed, three order-editing methods (`Move` / `Remove` / `Restore`) whose UI gesture was already
  retired, and a read-only getter (`Prefix`) that duplicated `Snapshot().Prefix`. All three groups had zero
  production consumers, so they are gone, together with what existed only to serve them: the `requests`
  channel, the `buffer` constructor argument, `RuntimeOptions.Buffer` (production never set it),
  `TurnRequest.RoundID`, and the two private helpers `orderLocked` / `indexOfRole`. What the ring *is*
  consumed for is unchanged and now stated in one place: `SetOrder` (whole-table replacement via
  `Runtime.SyncOrder`), `Order()` (seat existence), `SetPrefix` (the team-work prefix carrier) and
  `sessionsLocked()`. `Advance()` / `Runtime.Next()` are **kept**: they have no production caller either —
  the earlier note treating `Advance` as production-consumed via `Runtime.Next` was wrong (`Runtime.Next`
  is called only by tests) — but they are the only place the escape reasons `no_executor` / `empty_ring`
  are computed, so deleting them would delete behaviour, not dead code; that call belongs to the step where
  the team plan becomes the single order fact. The wiring guards moved with the facts: both falsifiable
  assertions survive, "没有生产消费者" now refers to `Advance()`, and a third assertion requires the
  retirement to be recorded (README and `scheduler.go` must both say "已退场"), so the next reader cannot
  mistake a retired interface table for a live one. See
  [`docs/devlog/2026-10-01-turn-rotation-retired.md`](docs/devlog/2026-10-01-turn-rotation-retired.md).

- **Subagent dispatch is now background-only: `subagents_dispatch` returns handles, never results.** The
  job face was always there for subagents, but behind an `async` switch that defaulted off — so the
  model's default was a call that blocked until the whole `start → N×agent → summary` DAG finished, and
  during that block it had no next call with which to observe or terminate anything. That switch is
  gone: the tool now registers one `Kind=subagent` job per subagent and returns an acceptance receipt
  with the handles (its only return shape), exactly like `bash_bg` / `read_batch`. Output comes back per
  handle through `job_manage(op=fetch)`; progress through `op=observe`; early termination through
  `op=kill` (already produced bytes are kept, and one kill cancels the whole batch because the batch
  shares a single plan run); `op=done` retires the row. The result-reuse shortcut (all subagents hit a
  completed task plus a retained tree summary) no longer short-circuits into a third return shape: the
  batch is still registered and each job is completed immediately with the stored output, so the token
  saving survives without breaking the dispatch contract. Each job's terminal state is decided by **its
  own node** (the `plan_run` result JSON's `nodes[].{node_id,status}`), so in a best-effort batch a
  failed sibling no longer shows up as `done`. The application-side fork gate that refuses further
  conversation in a session while a fork is in flight (`Runtime.ForkInFlight` → `ErrForkRunningChat`)
  now follows **the running subagent jobs** rather than the dispatch window: the dispatch returns
  immediately, so counting only the call would have silently opened that gate while subagents were
  still running in the same session. Consequence, stated rather than papered over: with
  `limits.async_exec.enabled=false` the tool now refuses outright instead of degrading to synchronous
  execution — the same "off is off" discipline the other dispatch tools follow. See
  [`docs/devlog/2026-10-01-fork-subagents-background-and-job-manage-batch.md`](docs/devlog/2026-10-01-fork-subagents-background-and-job-manage-batch.md).

- **The seat era's employee execution face is retired (the M4 dead-code list's items #1 and #6).** The
  governance ring now derives seats only for `main` (the EXEC yield seat) and `techlead` (the ADVISOR
  review seat) — employees do their work as leader-dispatched worker jobs — which made the whole
  "employee turn seat" chain dead: `roleTurnSeat`, `newRoleTurnSeat`, `roleTurnNote`,
  `withRoleTurnInput`, `RoleTurnRunner`, `goalCoordinatorDeps.RoleTurnFor`, `seatPlan.Runner`, the
  `dto.RoleKindAgent` seat branch, `RoleSeat`'s `RoleSessionID`/`ToolsPolicy`/`PermissionGroups`
  fields, `application/core/role_turn.go`, the cross-layer `contract.RoleTurnPort` + `Deps.RoleTurn`,
  the `dto.RoleTurnRequest`/`RoleTurnOutcome` DTOs and `Runtime.RunRoleTurn`. `runRoleRound` stays: the
  worker executor and the ADVISOR review still share it, and its acceptance suite now pins it directly
  (the production path itself, not a stand-in) instead of going through the retired port. See
  [`docs/devlog/2026-10-01-seat-employee-face-retired.md`](docs/devlog/2026-10-01-seat-employee-face-retired.md).

- **The employee side of the Agent Team panel now updates the way the panel itself does — by event,
  plus a manual refresh key, never by heartbeat.** ClaudeTeamwork judges liveness from file heartbeats
  (`.teamwork/heartbeats/`); this side's job table already *is* the liveness fact (`running` / `done` /
  `killed` are terminal states), so nothing here invents a "last seen" timer. Four gaps the six-case
  audit had left open are closed. (1) The role-session detail (the member row's "查看" popup) was a
  one-shot fetch: it now carries its own refresh key, and while it is open it refetches its current
  target on `team.changed` (`refreshRoleSessionDetail`; the target identity — `role_name` +
  `role_session_id` — travels on the key so a refresh replays it exactly). (2) The panel had no manual
  refresh at all; it now has a standing one (`data-team-refresh`, forcing `refreshAgentTeam({force:true})`
  instead of short-circuiting on a cache hit). (3) An employee's full key→value profile lived only
  inside the lazy edit panel, with a couple of chips echoed in the row; each employee library row can now
  expand a `k→v` table (`employeeFieldRows` / `.team-kv`) that lists every field — including the empty
  ones, whose emptiness is itself a fact. (4) The question "switch the conversation view to an employee"
  is answered where it can be: the detail view carries a "切员工" switcher (`renderRoleSessionSwitcher`,
  shown only when there is more than one member) that re-targets the **existing** session view to another
  employee's `role_session_id`. Boundary, stated rather than papered over: a role session is a *subtree*
  of the main session root (`role_<hash>/`, `goal_<hash>/`), while the GUI's view switch (`ResumeSession`)
  operates on top-level sessions — pointing the main conversation pane at a role session would need a new
  "view target = nested session" backend channel and is out of scope. On the backend side the master CRUD
  paths (employee library / team library / default order / publish-to-global) now publish the
  session-scoped `team.changed` the assembly paths already published: they are panel data too, and
  without the event only the caller refetched while any other observer stayed on the stale library.
  Pinned by `agent-team-view.test.mjs` / `agent-team-refresh.test.mjs` and, on the Go side,
  `TestMasterCRUDsPublishTeamChanged`.

- **The goal seat loop is now a `jobs.KindSeat` executor: one driver, one loop body, two ways in.** The
  governance seating loop used to be a second driver running beside the job face — `AdvanceAfterChat`
  walked it synchronously while jobs did their own thing — so "everything long-running is a job" stayed a
  claim the code did not make. The loop body is extracted into a single `runSeatRound`, and a round is
  either dispatched as a `seat` job (registered next to the worker executor, `Scope{Session}` and a
  readable governance row title) and joined with a bounded budget (five minutes; a caller cancellation or
  an expired budget best-effort kills the job), or — when the host never wired the seat job face — run in
  place, byte for byte as before. The verdict is still readable in the round that produced it: the join
  waits for the terminal state, so `AdvanceAfterChat` returns only after the ADVISOR round has actually
  run and `publishPendingGoalDirectivesFor` republishes it in the same turn. Session ownership and the
  round's work text travel in the payload, never in the job's context (the manager derives that from
  `Background`); the execution side is a goal-domain `RunSeatRound` that reuses the very same loop body,
  and an unrouted seat job is an explicit error rather than a silent success. A failure terminal
  (failed / killed / still running past the budget) lands on the existing round-error path, so
  `GoalGovernanceView.RoundError` keeps explaining why a round did not finish.

- **Folding now happens only where a model-written reading note can follow it: the assembly layer, at
  most once per turn, and only when the request is genuinely near the ceiling.** Folding is one step of
  context compaction (it produces the metadata), not a self-contained action, and the step after it —
  the model writing the chapter notes — needs the byte-exact prefix of the last real request, which only
  the assembly path holds. The in-loop framework controller (`seelexctx`) is handed the *pre-assembly*
  engine history, so the records it folded carried no notes at all: the model saw an index and had to
  `search_history` / `read_compressed_turn` to recover the content, and rewriting the request prefix
  invalidated the provider's cached prefix on every fold. That controller now performs exactly one
  action — archiving oversized tool results as `result_ref`, unchanged — and its fold orchestration
  (window derivation, frame building, `ReplaceHistory`, threshold checks) along with the nine
  `ControllerOptions` injection points are gone. The automatic path also drops the soft line: a single
  threshold (`context_hard_percent`) decides, so the prefix-cache miss is paid only when the request is
  really about to hit the ceiling. Explicit entry points (`/compact`, `compact_context`) and manual
  compression are unaffected. `limits.context_soft_percent` is no longer consumed (the key stays for
  config compatibility, and the reported soft value now equals the hard one so the report and the
  decision can no longer disagree).

### Added

- **`job_manage` can wait for and fetch a whole batch in one call.** A batch of dispatched jobs
  (`read_batch`'s N reads, `subagents_dispatch`' N subagents) is one unit of work, but fetching it used to
  be N separate calls — each of which re-waited for the slowest job. The tool now accepts `handles` (an
  array) alongside `handle` for `op=fetch` and `op=observe`: `op=fetch` waits out a single shared
  deadline (the largest `wait_ms`, clamped once — not multiplied per handle, so eight jobs cannot pin
  the turn for eight budgets) and then delivers each job's own increment under `jobs`; `op=observe`
  returns each handle's read-only reading. `kill` and `done` deliberately stay single-handle: one kill
  terminates a batch that shares its orchestration, and retirement is a per-row confirmation. Single
  and batch paths share one implementation (`fetchOne` / `polledPayload`) so the two shapes cannot
  drift. Pinned by `seelebridge/tools/job_manage_batch_test.go`.

- **The leader's team now has a real tool face, and a teammate cannot fork subagents — not by a
  switch, but because the tool is not in its face at all.** The leader/worker architecture left the
  orchestration semantics implemented but unreachable; this batch connects them. The five leader tools
  (`team_plan`, `team_dispatch`, `team_join`, `team_milestone`, `team_retire`) are registered on the
  runtime, routed in the permission group table (`team_*` in the control cluster, so a teammate or
  subagent cannot orchestrate the team), and backed by the framework's generic `subagents_*`; the plan
  and audit facts persist through `moduleTeamwork`, with the session scope key resolved from
  session → project exactly as the execution-event store resolves it. The execution body, the
  workspace and the session reset are ports the runtime implements: the worker runs one bounded round
  in its role session under the `emp_<role>` subject, `team_retire` releases the git worktree (a dirty
  tree is an explicit error, never a silent discard) and clears the role session's contents, and the
  list of tools a teammate simply does not have is enforced by a wrapper around the framework agent
  (`teammateToolFace`), so `subagents_dispatch` is absent from `VisibleTools` and refused at `Dispatch` —
  independent of whether subject resolution happens to identify the employee. The reason is not
  defense in depth for its own sake: a teammate that could fork would bypass the teammate ceiling and
  spawn grandchild worktrees whose lifetime nobody can account for, so the correct way to get
  parallelism is for the leader to dispatch more teammates. A new `$teamwork` skill carries the
  prompt side, so the whole flow is drivable from the prompt.

- **The asynchronous job face is now a framework capability, not a Seelex-only prototype.** Seelex's
  job contract (`bash_bg` / `read_batch` / `job_manage` sharing one table and one state machine) proved
  that "one long-running task" wants to be a first-class object; the *generic* half of it now lives in
  Seele as the `jobs` root capability: the contract (`Kind`, `State`, `Handle`, `Scope{Session,Subject}`,
  `Spec`, `Record`, `Manager`, `Executor`, `Sink`), the manager (table + state machine + the four
  actions + `Snapshot`/`Reclaim`/`Events`/`Close`), and the product-neutral management tool
  `subagents_*` (`jobs/builtin`). What stays here is the dispatch side — `bash_bg`, `read_batch`,
  `subagents_dispatch` — because a dispatch tool is bound to a concrete command and prompt vocabulary. The
  split is therefore *management is generic, dispatch is product-specific*. The invariants the prototype
  established are now enforced by the framework and pinned by tests: finalization happens exactly once
  on all four paths (normal exit / hard cap / kill / executor panic), a hard cap synthesises `exit=124`
  and a kill `exit=137` with the cause noted in the output file, handles are `a<seq>` and never
  persisted, output is bounded while still reporting success (an infrastructure budget must not be
  disguised as a command failure), and fetch/kill/done refuse a caller outside the job's scope.
  `Scope` is two parallel fields — never a concatenated string — so no escaping or collision rules are
  invented for characters that both session ids and role names may contain; `{Session}` selects a whole
  session and `{Session, Subject}` one teammate, for both listing and reclamation. Seelex consumes it
  through a temporary local `replace` in `go.mod` (the same discipline as the three earlier local
  replace integrations: it is removed once Seele tags the capability).

- **The jobs event stream is built here, not in the framework — and the reason is structural.** Seele's
  `jobs` originally shipped an `event.Sink` hook (`WithEventSink`) that published `running` / terminal
  lifecycle events from inside the manager. That shape cannot produce a *session* event log: the sink
  has to be fixed at `jobs.New` time, when nothing yet knows which session's stream a job belongs to,
  and the framework's `event.Recorder` is a single process-wide instance with a **global** sequence
  number, while this side's event store (`sessionstore.EventStore`) appends and sorts **per session**.
  Events built that way can therefore never be appended to the tail of a session's stream — the session
  attribution can only be **backfilled** afterwards (exactly what `correlateMainSessionID` does for
  workplan runner events), and a global sequence is meaningless under per-session ordering. The hook has
  been reverted out of `jobs` (the `Sink` contract is back to `Note` / `SignalBytes` / `Exit` /
  `Complete`), and the stream now lives on this side: `seelebridge/jobs_events.go` subscribes to
  `Events()` (the change-signal port), takes a `Snapshot` per wake, and projects each **new** state into
  the job's own session log with an `agent.runtime` location and a time-based sequence — observation
  only, never a push into a busy session.

- **A quota-exhausted account now hands the turn to the next one instead of killing the run.** The
  account pool deliberately does not retry (Seele `accountpool/README.md`: the module does not own
  retry — "those policies are composed by the caller"), so the gap was on this side, and it was fatal:
  the session loop classified provider failures into context / invalid-history / timeout / server
  only, a **402 payment-required** matched none of them, and the whole run died carrying the raw
  upstream text. The classification now lives where it can act: `seelebridge/account/failure.go`
  separates "this account is not eligible" (quota exhausted / credentials rejected) from "the network
  or the upstream wobbled", and the streaming completer (`seelebridge/internal/stream`) consumes it
  *after* releasing the lease — an eligible-account failure drops the pin (a pin means **prefer this
  one**, not **only this one**: a first choice with no quota must fall through to the second), excludes
  that account through a request-scoped predicate (never a pool-wide `Disable`, which is a global side
  effect nobody re-enables) and retries within a bounded number of attempts. A transport or upstream
  error is re-raised untouched, so one blip is never amplified into "hit every account with the same
  error". Pinned by two tests: `TestStreamingCompleterFailsOverOnQuotaRejection` and
  `TestStreamingCompleterDoesNotFailOverOnTransportError`.

- **Worktree residue finally has a collector, and two lifecycle bugs went with it.** A worktree is
  removed only on a clean finish, and a failed or interrupted scene is deliberately kept (`Release`
  unregisters without deleting) — but nothing else ever cleaned up, so every historical failure left
  a **full project checkout** plus a `seelex/<id>` branch on disk, growing without bound. Now
  `WorktreeManager.Prune` is that collector: it walks the repository's own worktree list and removes
  what is *unregistered* **and** *clean* (deleting the branch too), never touching a scene with
  uncommitted changes — the framework does not decide "drop or keep" for a human's work, the same
  rule `ErrUncommittedChanges` already states. It runs on session-anchor restore and strictly *after*
  the anchors are registered, because a restored scene is by definition not an orphan. The two bugs:
  `Restore` no longer re-registers a path whose directory is gone (a ghost scene made `Info` report a
  path that does not exist and made `team_retire` fail running `git status` inside it), and `Begin` is
  now idempotent per `nodeID` and never `worktree remove --force`s a path that is still registered —
  both the path and the branch are named from the node id alone, so a second `Begin` for the same id
  (another session, another batch) used to delete a scene that was still in use.

- **Three repo gates that had gone red were brought back to green.** The embedded config pack had
  drifted from `config/seelex.yaml` (the spec is the single source of truth, the pack is a byte copy
  produced by `scripts/sync-bootseed-defaults.ps1`), so a fresh install would have initialised without
  the team ceiling the spec file had grown. `seelebridge/teamwork` — the package this release turns
  into the coordination surface — had shipped without a `README.md`, and two repository-level walkers
  (`e2e` package-layout, `agentteam` scheduler wiring) were scanning local scratch directories
  (`_scratch/`, `_tmp/`) that `.gitignore` already excludes, so a stray draft file could trip a gate
  and drown the real red.

- **A summoned team is now session-scoped: two sessions that summon the same team get their own member
  instances.** The role-session identifier was derived from `(team_id, role_name)` alone, so two main
  sessions summoning the same team produced the *same* identifier. Storage happened to survive (role
  subtrees hang under each main session), but everything keyed by that identifier at runtime did not:
  the role engine slot (`roleTurnState.sessions`) handed the second session's turn to the first
  session's engine (histories bleeding into each other), the project-root binding
  (`ProjectScope.BindFor`) let the later session overwrite the earlier one's root, and the permission
  reverse-index — which had already documented this exact defect ("the role session id does not carry
  the main session identity … removing the ambiguity at the root would mean encoding it and migrating
  the storage format, out of scope here") — had to vote "most restrictive" to stay fail-closed. The
  identity now includes the main session
  (`agentteam.RoleSessionID(mainSessionID, teamID, roleName)`, with the same derivation propagated to
  the goal TL seat and to `teamwork.DefaultRoleSessionID`), so isolation is guaranteed by the
  identifier instead of by every downstream map remembering to re-compose it. Repeat assembly within
  one session stays idempotent. Pinned by
  `TestMaterializeSameTeamIntoTwoSessionsDispatchesOwnMembers` and
  `TestTeamMemberInstancesAreSessionScoped`. This is also a storage-format migration: the role subtree
  directory is `role_<hash(roleSessionID)>`, so pre-existing role subtrees are left orphaned — they
  are a derived in-process execution surface, not a source of truth.

- **Teamwork now has a plan, a place to keep it, and a real audit trail — with the two open questions
  answered.** The leader/worker architecture (`docs/arch/teamwork-leader-worker-architecture.md`) left
  two items pending; both are now decided and implemented. The teammate ceiling is
  `limits.team.max_teammates`, defaulting to **6** (`seelexctx.TeamLimits`, negative values rejected at
  load time), and the plan carries an **append-only audit surface**: the plan itself is the
  `moduleTeamwork` head (the equivalent of `plan.json` — atomically published, checksummed,
  self-healing), while `teamwork/events.jsonl` records `plan / dispatch / join / milestone / retire`
  facts and is never rewritten (a crash tail is skipped rather than making the earlier rows unreadable).
  `moduleTeamwork` gets its own module lock, so writing a plan cannot serialise behind a message commit.
  Validation is enforced at the point of persistence, not only at assembly time — the plan can be
  rewritten by the leader, so the second gate has to exist: one role per teammate, no built-in roles
  (`main` / `user`), the teammate ceiling, unique stage ids, an acyclic `depends_on` graph (Kahn), and
  milestone references that actually exist.

- **`seelebridge/teamwork` orchestrates teammates as jobs and keeps the leader's hands off the
  execution path.** The coordinator owns the plan, dispatch, a *bounded* join, milestones and
  retirement; the execution body and the workspace are ports, so ordering, the teammate ceiling, scope
  reclamation and the retirement sequence are all testable without an engine or a git checkout.
  `team_dispatch` refuses a role that is not enrolled and refuses to start a teammate beyond the
  ceiling (explicitly, never silently queued — queueing would disguise "the team is full" as "it is
  running"), and repeated dispatches of the same role collapse onto the job already running, because two
  jobs sharing one worktree make "who is editing this" unanswerable. `team_retire` runs four steps in a
  fixed order — reclaim that teammate's jobs (`Reclaim(Scope{Session, Subject})`, which leaves sibling
  teammates untouched), release its worktree, clear its session contents, keep it on the roster — and a
  missing port is an explicit error rather than a silent skip, since the worktree count stays bounded
  only if retirement really releases. The job kinds are `worker` (bounded turns in the role session
  under the `emp_<role>` subject) and `seat`, so the goal seat loop can become one executor of the same
  contract instead of a second driver beside it.

- **The ADVISOR's review is now visible as a process, not only as a verdict: which read-only tools it
  called, with what arguments, and what came back.** The evaluation round runs on an in-process role
  session that deliberately holds no durable history, so its tool calls lived and died with the round —
  the only ADVISOR facts reaching the UI were the two role-draft rows (`role_context` + `tl_directive`),
  and while the round was running the goal panel showed nothing but a bounded tail of the model's text.
  The role engine now carries ReAct hooks (`roleLoopHooks`) that read a per-round sink from the turn
  context (`goal.WithTLStepSink`) and report every tool call and result as a `TLStep`; `Supervisor` keeps
  the last `MaxRoundSteps` of them, exposes them as `TLState.RoundSteps`, and the coordinator projects
  them into `runtime.goal_governance.round_steps` (`dto.GoalStepView`). Unlike the in-flight text —
  cleared when the round commits, because the authoritative text is the verdict row — the step list is
  rotated at the **start** of the next round, so "what the reviewer just checked" is still on screen
  after the verdict lands. The panel renders it as a timeline (`renderGoalSteps`: `▸ tool args` /
  `↳ result`, failures highlighted). Employee rounds install no sink, so the hooks are a zero-cost no-op
  for them; the step list is an observation surface only and never feeds a verdict.

- **The commit log is now three levels deep: opening a commit shows the files it touched, and opening
  a file shows that file *as of that commit*.** The 提交记录 pane only ever listed commits (hash, author,
  time, subject, topology); "what did this commit actually change" and "what did that file look like
  then" both required leaving the app for a terminal. Clicking a commit now loads
  `WorkspaceGitCommitDetail(hash, limit)` — status letter, path, rename origin, `+/-` line counts,
  deleted entries not enterable — and clicking a row loads
  `WorkspaceGitCommitFileContent(hash, relPath, limit)`, which reads the blob out of the **object
  database**, so the working tree's current content cannot affect it and this channel cannot write back.
  Back keys step up one level; a refresh (chat finished / manual) swaps the list data without evicting
  a commit the user has open, and only a workspace switch clears the whole view. The two new methods sit
  on the ports that already own their kind of data (`WorkspaceTreePort` for the metadata list,
  `WorkspaceFilePort` for the bytes, so both read paths resolve the workspace root in exactly one place).
  `workspace.GitCommitDetail` runs three fixed-argv queries (header facts with the very same
  `%H\x01%h\x01%an\x01%ad\x01%P\x01%s` layout the commit list uses, plus
  `show --format= --name-status -z --find-renames --diff-merges=first-parent --end-of-options <hash> -- .`
  and the same line with `--numstat`). Shapes were pinned against real git 2.51 first: `--name-status`
  cannot be combined with `--no-patch` (hence the separate header query, and `--format=` to silence the
  header in the list query); a merge commit yields an **empty** file list unless
  `--diff-merges=first-parent` asks for the first-parent diff; `-z` emits a rename as `R<score>`, origin,
  target, and numstat as `add\tdel\t`, origin, target — hence a *positional* parser that consumes the
  origin record together with a half-written rename instead of guessing from record shape (a file named
  `M` is indistinguishable from the status `M`); and a `<hash>` argument is parsed as an option by git
  (`--output=` is a real error message), so the hash is shape-checked (4–64 hex) before it ever reaches
  argv, on top of `--end-of-options` and `-- .`. Content reads ask `cat-file -t` first (a directory tree
  or a submodule gitlink is not a file and must fail instead of rendering a listing as content), then
  `-s` for the true byte count, then `show`, closing the read end as soon as `limit` bytes arrive. Path
  containment, ignored directories and sensitive file names are shared with the working-tree read through
  `sanitizeWorkspaceRelPath` — one implementation of the visibility boundary, not two — and the returned
  `dto.FileContent` is the same shape the preview drawer consumes. The renderer is shared too: the
  read-only dispatch moved out of the drawer into `file-preview.renderReadOnlyContent`, which both
  `renderLoaded` and the commit view call, while historical content deliberately does **not** go into the
  file preview drawer (tabs are keyed by path, so a historical version would collide with the working-tree
  file in the same chip — and that drawer is editable, so one Ctrl+S could write an old version over the
  working tree). Pinned by 17 `workspace/gitcommit_test.go` cases (pure parsers plus a real repository
  fixture: modify/delete/add/rename/binary/sensitive in one commit, root commit all-added, merge by first
  parent, subdirectory workspace root prefix stripping, limit truncation, reads that prove the object
  database is the source, deleted-later files still readable at their commit, large-blob early stop,
  directory/sensitive/escaping path rejection), `TestEmbeddedGitCommitDrilldownWiring` in
  `gui/bridge_test.go` (the drill-down must be wired through the two Bridge methods and must reuse the
  shared renderer while carrying no write path of its own), 11 frontend cases in
  `git-log-view.test.mjs` (detail normalization and rendering, three-level navigation, stale-response
  discarding, no drill-down callback means no dead link) and 4 in the new
  `file-preview-render.test.mjs`. See `docs/devlog/2026-09-29-commit-detail-and-file-content.md`.

- **Missing config files and a missing tool directory now seed themselves from default data embedded in
  the binary.** The boot path had a chain of candidates but no write branch at the end of it: when every
  candidate was absent the app silently fell back to code defaults (limits, permission rules) or skipped
  a capability outright (the whitelisted `auto_get_jobs` command never registered — the scheduled-task
  dialog's command dropdown was simply empty, e.g. in `dist/seelex-gui-dev/`, which ships no `local/`).
  The new `internal/bootseed` package turns that fallback into initialization, with three rules: a
  **chain of responsibility** decides the location (`config/<name>` → `<name>` → `<exe>/config/<name>`),
  **an existing candidate is read as-is** (not one byte is written when something exists), and only when
  the whole chain is missing is the embedded default written — into the binary's own `<exe>/config/`,
  never into a CWD that may be the user's project. Default data is carried two ways, byte-exact either
  way: `EncodingRaw` (text, diffable) and `EncodingBase64` (non-UTF-8/GBK, binary — the decoder ignores
  folding whitespace). `Materialize` skips every target that already exists, so user edits are never
  overwritten on the next start. First packs: `config/seelex.yaml` + `config/seele.yaml` (byte-identical
  copies of the repository canonical files, kept in sync by `scripts/sync-bootseed-defaults.ps1` and
  pinned by `TestEmbeddedConfigDefaultsMatchRepository`), and the `local/tools/auto_get_jobs/` skeleton
  (`README.md` + `.env.example` with key names only) so "what goes here, and where" is visible on disk
  the moment it is missed. The command-registration safety rule is unchanged: no `main.py`, no
  registration — the skeleton only explains, it never makes an unrunnable command look publishable.
  Pinned by `internal/bootseed`'s 12 tests (hit writes nothing / seed is byte-exact / existing files are
  skipped / escaping `Rel` rejected / base64 round-trip with invalid UTF-8) and by `boot_seed_test.go`
  in the composition root. See `docs/devlog/2026-09-29-boot-default-seed.md`.

### Fixed

- **The commit log's subject column rendered as a solid black bar, and the settings dialog could not be
  scrolled to its own buttons.** Two front-end defects, both found on a real screenshot.
  `vendor/pico.min.css` paints every `button` with `background-color: var(--pico-primary-background)`,
  and `styles.css` bridges that token to `--accent`; so every text-like row button in the app
  (`.git-log-hash`, `.git-commit-path`, `.changes-path`, `button.team-library-name`) resets the vendor
  chrome itself (`padding: 0; border: 0; background: transparent`). `.git-log-subject` was the single
  omission — it is the only button in the front-end emitted with a bare class name and no skin class to
  borrow a background from, so it kept pico's background *and* pico's padding, while its own
  `color: var(--text-strong)` is the same `#1f2328` as the light theme's `--accent`: the whole subject
  column became an unreadable black block that still hovered and still opened the commit. The rule now
  carries the reset (plus hover/focus states). `text-button-chrome.test.mjs` generalises the guard by
  walking every `<button>` the front-end emits and failing on any bare class name that resolves to no
  `background` rule, so the next omission fails in the test run instead of in a screenshot.
  Separately, `.modal` is a `position: fixed` grid with `place-items: center` and no overflow of its own,
  so a card taller than the viewport had both ends cut off with nowhere for the wheel to land — the
  settings card (storage / appearance / terminal sections) could not reach "保存并切换".
  `.settings-card` now caps itself (`max-height: min(760px, calc(100vh - 48px))`) and scrolls, the same
  `max-height` + `overflow: auto` shape `.runtime-card` already used.
  Verified in a real Chromium against the shipped stylesheets: the subject button's computed background
  went from `rgb(31, 35, 40)` to `rgba(0, 0, 0, 0)` (padding `10.125px 13.5px` → `0`, height `38.75px` →
  `16.5px`), and at a 327px-tall viewport the settings card computes `max-height: 279px`,
  `overflow-y: auto`, `scrollHeight 780 > clientHeight 277`, and really scrolls. Regression: the guard was
  confirmed to fail on the pre-fix rule; 5 new cases in `text-button-chrome.test.mjs` and
  `settings-modal-scroll.test.mjs` (front-end suite 535 → 540, all green). See
  `docs/devlog/2026-09-29-gitlog-subject-skin-and-settings-modal-scroll.md`.

- **A long LLM stream could be killed for being *slow* rather than *stalled*, and one subagent's
  failure took its siblings down with it.** Two complaints, one incident. `seelebridge/account.ClientFor`
  built every account client with `api.NewChatClient(Timeout: 300)`, and that constructor turns the value
  into `http.Client.Timeout` — a *whole-request wall-clock deadline that covers the SSE body read*. The
  incident's fatal turn began at 22:02:33 and died at 22:07:33, exactly 300 s later, with
  `read SSE: context deadline exceeded (Client.Timeout or context cancellation while reading body)`:
  a wording that cannot tell "upstream is gone" from "upstream is still producing tokens, just slowly",
  so a long reasoning stream or a large tool-call argument payload trips it the same way. The account
  client now carries **no** whole-request deadline (`Client.Timeout = 0`, cleared *after* construction
  because `NewChatClient` falls back to 60 s for a non-positive value) and gets two progress-sensitive
  Transport watchdogs instead: a response-header timeout, and a body **idle** watchdog that fires only
  when no data arrives for 300 s and then reports `seelebridge: LLM stream stalled (no data received)
  after 5m0s`. Ceilings elsewhere are unchanged (`limits.fork_timeout`, `tool_call_timeout`).
  The second complaint — `session loop 100: seelebridge: acquire streaming client: accountpool: acquire:
  context canceled`, with no reason attached — was the fail-fast cascade: one batch node failed, the
  framework cancelled the batch context, and `accountpool.Acquire` wraps `ctx.Err()` (always
  `context.Canceled` under `WithCancelCause`) while the real reason lives only in `context.Cause`.
  `internal/stream` now attaches the cause (`… (canceled by: …)`), and plan/fork batches run
  **best-effort**, so a failed node no longer cancels its siblings and the survivors' output still comes
  back to the parent. The result contract keeps failures honest: a batch with a failed node reports
  `status: "failed"` plus an `error` naming it — REQ-006's "a failed branch must never be reported as a
  completed plan", the field `application/core`'s `planRunFailure` / `updatePlanFromRunResult` read —
  while a batch where *no* agent node survived keeps the hard tool error (an error would otherwise
  replace the tool result content and drop the surviving output). Pinned by
  `seelebridge/account/transport_test.go` + `transport_watchdog_test.go` (the incident wording is
  reproduced against a trickling SSE server, then the same stream survives the new watchdog),
  `internal/stream/stream_test.go` (cancel cause on acquire and mid-stream) and
  `seelebridge/fork_besteffort_test.go` (one failing subagent, one slow survivor).

- **A package that ships no `config/` read nothing but code defaults — including the permission rules.**
  The read path was `firstExisting("config/seelex.yaml", "seelex.yaml")`, i.e. relative to the current
  working directory only: run the CLI straight out of `dist/dev/` and neither `window`/`limits` nor
  `permission.rules` were read at all (recorded as a known gap in
  `docs/devlog/2026-09-29-dev-package-config-drift.md` §6). The chain now also carries the binary's own
  `config/` as its third candidate and seeds it when nothing exists anywhere, so the two configuration
  files are in force wherever the binary is started from; a CWD config still wins (first candidate).

- **The scheduled-task table's dialog repeats its own name twice and nests two scroll containers.**
  Two defects the work-table dialog had already been rid of (commit `e2dd0f0`, plus the
  single-scroll-container note in `gui/frontend/dist/styles.css`) were still live in the
  scheduled-task dialog, whose content is a sibling Excel grid. Measured against `HEAD` in a headless
  scene built from the *committed* `styles.css` / `scheduled-tasks-view.js` / modal markup: the dialog
  card (`.modal-card [data-resizable]` → `overflow: auto`) and the body container
  (`.scheduled-table-view` → `overflow: auto`) were both scroll containers, so the wheel handed off
  between layers as soon as the grid overflowed, and the dialog head stacked `span.eyebrow`「定时任务」
  over `h2`「定时任务表格」— two lines of the same name, the same "同一个词连着两行" the work-table head
  was emptied of. The dialog head now carries only its close button (the accessible name moved to
  `aria-label="定时任务表格"`), the card and body only pass the height down (`display: flex;
  overflow: hidden`), the grid area `.sched-table-scroll` is the *only* vertical scroll container,
  and the single name now lives on the table's own band (`.sched-table-band`, the `--surface-2`
  strip: `定时任务 N 项`) — outside the scroll container, and present in the empty state too (a
  zero-row table that had no title at all before). Pinned by
  `gui/bridge_test.go`'s `TestEmbeddedScheduledTableTitleOnce`,
  `TestEmbeddedScheduledTableSingleScrollContainer` and
  `TestEmbeddedScheduledToggleInline`, plus the new band/scroll assertions in
  `gui/frontend/dist/scheduled-tasks-view.test.mjs`. See
  `docs/devlog/2026-09-29-scheduled-table-single-title-single-scroll.md`.
- **The "create a scheduled task" dialog's enable switch and its label sat on two different lines.**
  The marker puts the checkbox and the text「创建后立即启用」in one `.settings-field`, which is
  `display: grid` (children flow onto their own rows); `.sched-toggle`'s `display: flex` lost to it
  because `.settings-field` is both later in `styles.css` and equally specific. The rule is now
  `.settings-field.sched-toggle` (0,2,0), so the switch and its label share a row regardless of file
  order. Measured in the same headless scene: `display: grid` / text rect left 460 == box left 460
  before, `display: flex` / text left 542 > box right 528 after.

- **Cold-loading one session no longer blocks (or hijacks) another.** The loader used to run its whole
  body — three disk reads, wire assembly, engine restore, queue refill — while holding the *view
  transition key*, and on the desktop host that key is process-wide (`seelebridge/runtime.go:718`
  `PerSessionExecution()==false` makes `transitionForSession` fall back to `transitionForKey("")`), so
  "A is cold-loading" meant "every other session's resume/submit queues behind A's disk I/O" — the
  user's "one session triggers a cold load and another one breaks". On top of that, a *background* load
  that no longer owned the view (`mayActivate=false`, the view having been switched back to a running
  session) still rewrote **process-level** execution state: `SwitchSessionTasks` repointed the live task
  registry at the cold session and `ClearSubagentTree` wiped the whole subagent tree (the GUI's "clear"
  entry point). `resumeSession` is now four stages — decide intent, activate the restoring shell, load,
  publish by epoch — and holds the key only for the first and the last: the shell is activated, the key
  is released, and the load finishes outside it (idle callers still block on the load, so
  "ResumeSession returned ⇒ target loaded, and a failure rolls the view back" survives; a running
  session returns immediately with the load in the background). The process-level swap
  (`SwitchSessionTasks`/`ClearSubagentTree`/`RestoreSubagentAnchors`) moved inside `if mayActivate`, so a
  load that does not end up owning the view only settles the target's own state (engine residency,
  visible projection, task slot). `rollbackSyncResumeFailure` disappeared with the sync-only branch (its
  rollback lives in `handleColdRestoreFailure`), and the pin that *measured* the old serialization,
  `TestSwitchDuringColdLoadSerializes`, flips with the contract: it now fails if switching to B waits for
  A's load, and still requires A to settle after its gate opens. Pinned by the new
  `application/core/session_cross_session_cold_load_repro_test.go`
  (`TestReproColdLoadBlocksAnotherSessionSubmit` — the goroutine stack showed
  `SubmitToSession → ActivateSession → resumeSession` queued in `transition_manager.go:53`;
  `TestReproColdLoadStealsSharedRuntimeScopeFromRunningSession` — the registry owner came out as
  `sess-cold` and `ClearSubagentTree` was called once, both wanted 0). See
  `docs/devlog/2026-09-29-cold-load-no-longer-blocks-other-sessions.md`.

- **Attaching to a resident session now brings every step's thinking, not just the last one's.** The
  visible window's reasoning had exactly one writer: `attachLatestReasoning` at the end of a turn, and it
  took the *last* reasoning in the engine history and attached it to the *last* assistant message. A turn
  whose process consists of several assistant steps (one per tool round) therefore showed empty thinking
  for every step but the final answer, and a hot attach swaps only the view pointer
  (`session_lifecycle.go:18-24`) — the in-memory window is the only source, so those steps stayed empty
  until the session was cold-loaded (where the per-step `BackfillAssistantReasoning` had already put each
  step's reasoning into the durable rows). `attachLatestReasoning` now pairs each reasoning-bearing
  assistant step in the engine history with its counterpart in the visible window using the very same
  identity the persistence backfill uses (tool-call ID set + normalized content, consumed in order),
  attaches each one to its own message and publishes one `message.delta` per message actually written;
  when nothing pairs it falls back to the old single-attach behaviour unchanged. Pinned by
  `application/core/chat_hot_attach_reasoning_repro_test.go` (`TestHotMountKeepsStepReasoningInVisibleWindow`:
  `["" "" "综合结果"]` before, `["先列目录" "再看文件" "综合结果"]` after) plus the untouched
  `reasoning_visible_test.go`.

- **A tool round's narration is no longer lost while the session is scrolled back — so a cold load can
  still show what the model said between tools.** A tool round's narration exists nowhere on the provider
  wire (Seele's `session/loop.go` sends `Content: nil` when a reply carries tool calls); the only place it
  is persisted is the tool-hook boundary's per-iteration attribution
  (`handleToolStart → task_context.AttributeToolNarrationLocked`), whose input,
  `streamedAssistantTextLocked`, read the *last non-tool assistant message of the visible window*. In
  browsing state (window not at the tail) `appendVisibleDelta` deliberately does not land deltas in the
  window, so that read returned **another round's** text (measured: the previous turn's `durable-15`
  written into this round's tool event) or nothing at all — the durable row therefore had no narration,
  and a cold load showed no mid-process text. It now prefers the request-scoped stream buffer
  (`chat.VisibleOutputStream` accumulates the think-stripped visible text and exposes `Text()`), falling
  back to the window when there is no stream buffer (unchanged semantics when streaming at the tail and
  for non-streaming providers), and still returns empty rather than attributing another round's text. The
  AB probe's harness had been reusing one stream across three turns — harmless while nothing read the
  stream — and is now corrected to production's per-request stream
  (`SetStream(NewVisibleOutputStream(requestID))` at every `beginTurn`, matching `chat.go:90/355/691/709`),
  with every assertion (no cross-turn drift) kept as-is. Pinned by
  `application/core/chat_cold_load_narration_repro_test.go` (`TestColdLoadKeepsToolWheelNarration`: the
  tool event's content read `durable-15` before and the round's own narration after, and that narration is
  present in a freshly resumed service's visible conversation) plus
  `TestStrategyAB_NarrationAttributionAcrossTurns` and `TestToolNarrationStaysWithOwningIteration`. See
  `docs/devlog/2026-09-29-visible-process-traces-hot-and-cold.md`.

- **A session stopped writing one compaction record per turn.** Folding trims only the transcript
  side, while assembly closes the **whole request** onto the retained-window landing point, so when
  that landing point still sits above the soft line the fold buys nothing: the next round crosses the
  same line with the same number and folds again. Observed live in `session-48c05322bb9e6f1a`: three
  records in 3.5 minutes (21:19:52 / 21:21:42 / 21:23:19), every frame's range restarting at
  `message-1` and its judge quantity hugging the soft line, because one round of that conversation can
  grow ~29k tokens while the old `soft − target` margin was 15% of the budget (~25k). Assembly now runs
  an **idempotency/effectiveness check**: the retained-window decision is computed *before* the judge
  and reused, `requestOverhead = rawTokens − allContextTokens` (system layer + plan + tools + current
  input — the part folding cannot touch) is measured, and when `retain.Retained + requestOverhead ≥
  SoftThreshold` the automatic soft-line fold is skipped (`skipped=ineffective_fold landing=… soft=…
  overhead=… retained=… all=…` in the terminal Detail, `overhead=`/`ineffective=` in the judge gate's
  Detail) so the quota is left to the hard line / autonomous fold, which folds the frame rather than
  the transcript and is not bounded by that landing point. Explicit requests (`/compact`,
  `compact_context`), the hard threshold and the **maintenance entry** (`CompactTaskContextFor`, whose
  whole purpose is to fold out a bounded checkpoint) are exempt — `prepareOptions.maintenanceFold`
  keeps `TestContextControllerCompactsAndCleansInternalCheckpoint` and
  `TestContextControllerRepeatedCompactionDoesNotAccumulateCheckpoints` green. Factory limits were
  widened in the same pass (`context_safety_reserve_divisor` 8→10, `context_target_percent` 80→65 so
  the margin is 30% of the budget, `context_frame_carry_tokens` 1024→4096 — the two live frames'
  Chapter 2 bodies were 4159 / 3087 tokens, so *every* frame was degrading to an anchor at the
  carry step). Pinned by the new `application/core/context_budget_margin_idempotency_test.go`
  (`TestContextBudgetSkipsFoldWithoutMargin`: 16 rounds × 32k chars, first assembly and the next two
  turns must land **no** record, `compactionRecords` stays 0 — red before the fix with a 132,779-token
  fold against a 100,084 soft line) plus the untouched `context_budget_frequency_test.go`. See
  `docs/devlog/2026-09-29-compaction-idempotency-margin.md`.

- **"Return to latest" no longer stops a few rows short of the tail, and a tail window made of internal rows
  is no longer an empty page.** The cold-read face derives conversation rows straight from `message` rows, so
  internal markers (context checkpoints) count as rows and the counts/indices it returns live in an
  **unfiltered** space, while the visible session (`Conversation` / `HistoryOffset` / `TotalMessages`) lives in
  a **visible** space that drops those markers. The install path mixed the two: it took `max(diskTotal,
  memoryTotal)` as the visible total (the disk side is the unfiltered one) and derived the window start from
  `pageStart + len(page.rows)` in the same mix, so every internal row inside the tail window moved the window's
  right edge one cell short. The frontend's `historyWindowed` (`offset + visible < total`) then stayed true
  forever - `protocol.js`'s reducer dropped `message.added` (the user "never sees the newest content") and
  `SessionViewBrowsingHistoryLocked` kept skipping streaming deltas, reasoning attach and tool-result
  write-back - and when the tail window was entirely internal rows the page came back empty and the window
  never moved at all. `conversationPage` now carries both spaces explicitly (`rows` filtered;
  `rawRows`/`diskTotal`/`start` raw) and the raw total only answers "did this page reach the publish point".
  The tail read over-reads leftwards until it has a full window of visible rows (or hits the start of the
  sequence), `LoadMoreHistory` over-reads until the seam (the window's first row) appears in the page, and the
  install aligns by **row identity** (message ID first, then role + content + reasoning - legacy provider rows
  have no stable ID) instead of by arithmetic: the replace path splices the memory window's post-publish-point
  hot tail back on and takes the window's right edge from the memory window (or from the visible total when
  there is no hot tail), the prepend path moves the window back to exactly the rows in front of the seam, and a
  seam that cannot be matched leaves the window where it is instead of faking continuity. Pinned by the new
  `application/core/session_history_coldload_latest_repro_test.go`
  (`TestReproColdLoadThenReturnToLatestReachesTail` and
  `TestReproColdLoadReturnToLatestWhenTailWindowIsInternalRows`: red before with `offset=15 visible=5 total=21`
  and `offset=8 visible=6 total=26`), with `session_history_pagination_test.go`,
  `session_history_hot_tail_test.go`, `session_history_browsing_submit_repro_test.go`, `content_lru_test.go`
  and `service_test.go` untouched. See `docs/devlog/2026-09-29-history-paging-visible-space.md`.

### Changed
- **The Seele dependency is back to a clean released version: `v0.3.1` → `v0.3.2`, temporary local
  `replace` removed.** v0.3.2 ships "plan B" (turn gate + short critical-section working state) and
  deletes the `session.InLoop` in-lock history handle, which the host had been getting through a local
  `replace => ../Seele` while the tag was unpublished. `require` now pins `v0.3.2`, the replace block
  and its comment are gone, `go mod tidy` moved only Seele's two `go.sum` lines, and
  `go mod vendor` regenerated `vendor/` from the released zip (`vendor/modules.txt` no longer carries a
  `=>` line). `go build ./...` plus `go test ./seelexctx/... ./sessionstore/... ./seelebridge/
  ./application/core/... -count=1` are green. Two operational notes for the next bump: `go mod vendor`
  refuses to run in workspace mode (`go.work` is present) and needs `GOWORK=off` (or `go work vendor`),
  and the module cache may hold `v0.3.2.mod` without the `.zip`, so `go mod download
  github.com/RedHuang-0622/Seele@v0.3.2` has to run first. See
  `docs/devlog/2026-09-29-seele-v032-clean-dependency.md`.

- **A subagent row now belongs to the session that forked it, not to whoever is looking.** The work
  table's rows are session-grained (the GUI's "this session only" and "actually sent" filters read
  `row.session_id`, and an unowned row counts as "mine" in *every* session), while the subagent tree
  is one process-wide tree in which a node carried only its *own* node session — never the main
  session that forked it. Three writers therefore answered "who owns this row?" with "who is looking
  or writing": the projection in `syncTasksFromSourcesFor` walked the whole tree into whichever
  session was being synced, `fork`'s task binding used the unscoped `TaskAdd`/`TaskSetStatus`/
  `TaskResolveByKey` (the live registry *is* the view session), and the `task_add` / `todo_*` handlers
  ignored the calling ctx entirely — so a subagent running for a background session wrote its rows,
  and even its `todo_init` replacement, into the session the user happened to be viewing. Nodes now
  carry `MainSessionID` (tagged at fork registration from the execution ctx, inherited by nested
  forks, stamped on restore), the projection only takes nodes that belong to the session being synced
  (an unowned node is *not* guessed into every session), and every write goes through the
  session-routed entry points (`TaskAddFor`/`TaskSetStatusFor`/`TaskResolveByKeyFor` plus the new
  `ReplaceTodoFor`/`AppendTodoFor`/`SetTodoStatusFor`/`TodoSnapshotFor`), with an empty session key
  keeping the old live-registry behaviour. Pinned by
  `application/core/work_table_subagent_session_scope_test.go` (both directions were red before the
  filter), `seelebridge/task_add_session_scope_test.go` (a stub that ignores the ctx turns both cases
  red), `seelebridge/fork/bind_subagent_task_test.go` and
  `TestRegisterForkTagsOwningMainSession`; `TestRefreshWorkTableSnapshotPublishesSubagentRows` now
  states the new contract in its fixture. See
  `docs/devlog/2026-09-29-subagent-rows-session-ownership.md`.
- **A fold that has no live request now still asks the model for its summary.** The prefix-replay
  material was only ever `existing` — the engine history read at the start of assembly — but the most
  common fold happens exactly when there is no request in flight (a `/compact` on a cold-loaded
  session, the session-level maintenance identity, or the autonomous fold triggered by the first
  message of a cold-loaded session), where the engine history has not been materialised yet. Every
  such frame therefore degraded to `summary_source=local` with `no-replay-material`: the model was
  never asked, and the frame could not tell a reader why. The material now falls back to
  `fullContext` — the transcript-projected history this very assembly is judging and about to send —
  when `existing` is empty; wire normalisation and protocol validation are unchanged. Pinned by the
  new assertion in `TestFoldPushesCompactionFrameIntoIndex` (red before, green after; the fixture
  runs with an empty engine history, which is the cold-load shape). See
  `docs/devlog/2026-09-29-cold-fold-replay-material.md`.
- **A fold that falls back to the local deterministic summary now says why.** All three ways into
  `summary_source=local` used to leave no trace — summary switch off, no replay material, and the
  paid replay call failing (twice, silently, in `chapter2Node`). A frame therefore could not answer
  the only question a reader has ("why was the model never asked?"), and a live fold showed how
  expensive that silence is: a fresh process that had loaded `enabled: true` still produced
  `summary_source=local`, its receipt recorded `index 458ms` while a real replay call measures
  3.5–14s (see `docs/devlog/2026-09-29-replay-fast-fail-local-fold.md`), and nothing in the artifacts
  could separate "never called" from "called and failed". The DAG now stamps the reason —
  `fold-local:no-summarizer` / `fold-local:no-replay-material` / `fold-local:chunk-replay-failed` /
  `fold-local:replay-failed` with the real error text — into the stack frame's evidence, the receipt
  carries it as `SummaryNote`, and the frame body writes it both as `summary_note` in the JSON
  metadata block and as the reason sentence in the folded-material paragraph. Replay success clears
  the record (a note only ever means "this fold really degraded"). `Runtime` gained
  `compactionSummarizerWithNote`, so the three nil exits report themselves instead of collapsing into
  one nil. Pinned by `TestCompactionSummarySwitchOpenReplayFailureWritesReason` (open arm + a failing
  completer: local source, the real error in the receipt note and in the frame evidence) and
  `TestCompactionFrameBodyWritesWhyNoModelSummary`; the closed arm now also asserts
  `fold-local:no-summarizer`.
- **The GUI's compaction-frame view state is session-scoped, so switching sessions cannot show
  another session's frame.** The right-panel expansion and the frame modal were module-level view
  state keyed by the *record array index*, and neither was cleared on session switch: session B's row
  #N rendered session A's already-read body (and "load more" could append A's next page to it), while
  the modal kept A's record and text. Expansion is now keyed by **(session, frame_ref)** — the ref is
  the content-store handle the pagination already uses, so "which row is expanded" and "which frame
  the pages come from" are one identity — and the renderer refuses a detail whose session does not
  match the current view session (`options.sessionID`). The session-change branch of `onSnapshot`
  (next to the existing ack-watermark and gate-progress resets) calls `resetCompactionViewState`,
  clearing the inline body, invalidating the new in-flight token and closing the modal, so expanding
  again re-reads the frame by ref from the current session. Pinned by
  `compaction-frame-session-scope.test.mjs` (source-level assertions, the repo's idiom for `app.js`)
  and two behaviour cases in `context-summary.test.mjs` (stale ref, stale session).
- **The fold's paid thick summary now ships switched on, and its two arms have teeth.** The shipped
  `config/seelex.yaml` sets `limits.context_compaction_summary.enabled: true`. What moved is the shipped
  file's choice, not the field's semantics: the zero value is still "closed", so a missing block or
  `enabled: false` folds locally and sends no extra model call. What opening buys is the entry below —
  one unattended paid call per assembly-layer fold, and a stack frame whose `summary_source` reads
  `replay`. The switch is now pinned by tests instead of by a line in a config file:
  `seelebridge/runtime_compaction_switch_test.go` walks both arms through the production entry
  (`Runtime.PushCompactionFrame` → `MainCompactionDAG`) against a real `Runtime`, a bound
  `SessionContextStore` and a deterministic completer — closed: summarizer `nil`, zero completer calls,
  `summary_source=local`; open: summarizer non-nil, exactly one replay request (session system prompt
  verbatim, history bytes verbatim, the visible tool face, the fixed instruction as the only new tail),
  and `summary_source=replay` on both the receipt and the stack top. A third test,
  `TestShippedCompactionSummarySwitchShipsOpen`, fails if the shipped file is quietly re-closed. Forcing
  the switch ignored in either direction turns exactly the corresponding arm red.
- **The ADVISOR evaluation round no longer holds `Supervisor.mu` across the model call, and only the
  TechLead can change or cancel a goal.** `RunEval` used to keep `s.mu` for a whole round (admission +
  `evaluator.Evaluate` + commit + recorder), so the mutex spanned a streamed model call that can run for
  minutes: any in-round callback that walked back into the Supervisor (stream deltas, iteration hooks,
  tools) re-entered a non-reentrant mutex on the same goroutine — a guaranteed self-deadlock — and
  `s.mu → roundGate` against `roundGate → s.mu` is the ABBA the lock audit had parked as "the other half".
  The round is three-phased now: admission (diff frames + b input rendering) and commit (verdict
  validation + corr envelope + bookkeeping) under `s.mu`, **evaluation outside it**, and the recorder after
  commit, outside the lock (it is host I/O and may take host-side locks). Round mutual exclusion became an
  explicit non-queuing lease (`ErrRoundInFlight`): `Notify` still registers the event and only skips this
  evaluation, the finish/approval gates fall back to the B4 absence matrix (goal stays active, escalate to
  human, and the in-flight peer is deliberately *not* reaped), the governance seat skips its turn benignly
  instead of reporting a fake round error, and `RunEval` / headless fail visibly. Two knock-on effects:
  `Snapshot()` is live while `peer=evaluating`, so the in-progress verdict text added earlier is now
  actually observable in the panel, and the commit phase re-checks the top goal — a goal closed or swapped
  mid-round makes that round discard its verdict (`ErrRoundGoalGone`: no envelope, no round segment, no
  counters), while a goal *modified* mid-round still lands its verdict and appends a `goal.update` frame so
  b's next round is re-anchored (fingerprint-compared, because the domain clock is second-granular and
  "changed within the same second" must not be missed). On the permission side, goal definition edits
  (title/statement/acceptance/out-of-scope) and cancellation are TechLead-only on the agent plane:
  `goal_update` is progress-only for agents (schema narrowed, handler rejects definition edits with a
  dedicated error), while explicit-session APIs and headless RPC keep them for humans/ops, and
  `goal_propose_finish` still only proposes until the TechLead's verdict (or the B4 no-TL fallback) closes
  the goal. See `docs/devlog/2026-09-29-goal-round-three-phase-and-goal-permission.md`.
- **The execution-fact event log is a true append-only line log now, not a whole-file JSON array.**
  `framework-events.json` holds one fact per line (`seq` + `payload`) and an append is a single
  `O_APPEND` write, so the critical section no longer scales with the size of the log. The old
  `AppendFrameworkEvent` read the whole array under `store.mu` (the process-wide sink lock) *and*
  `repository.mu`, merged, re-marshalled and republished the file atomically: measured with 10,000
  existing entries that cost 38.8 ms and 1.65 MB written per appended fact, against 0.30 ms and
  ~159 B now (128×; flat in log size). Reads accept both shapes, the first append migrates a
  pre-upgrade array — and v1 `generation-N/events.json` residue, as before — into line form in one
  atomic publish, a torn tail record from a crash is dropped on read and truncated by the next
  append, and a duplicated `Seq` keeps the last writer, which is the idempotence the old
  read-merge-rewrite provided. `EventStore.mu` still serialises every session's facts on purpose:
  the append is O(1) now, so split it only after measuring queueing. See `sessionstore/README.md`
  and `docs/devlog/2026-09-29-event-log-append-only.md`.
- **The compaction budget's configuration notes now say who consumes what, how to approximate
  turning compaction off, and where the keys actually live.** Three drifts, all in the direction of
  "the file looks more capable than it is": (1) the block claimed "the same value is consumed by two
  trigger layers", which holds for `context_safety_reserve_divisor` / `context_soft_percent` /
  `context_hard_percent` and `context_target_percent` but *not* for `context_single_item_percent`
  (assembly layer only) — the consumers are now listed key by key; (2) there is deliberately no
  master "auto compaction" switch, and the notes now spell out the closest thing — raise
  soft/hard toward 98/99 or 99/100, keep `window.force_compact_tokens` at 0, and accept that a
  request that no longer fits is **refused** (`estimated > budget` →
  `ErrProviderContextBudgetExceeded`) rather than sent with the original text forced in;
  (3) `window` and `limits` (including `limits.session_storage`) are read from `config/seelex.yaml`
  alone — the permission file `config/seele.yaml` holds no limits section — while several comments
  and `config/README.md`'s diagram said `seele.yaml` (`seelexctx/limits.go`,
  `seelexctx/window.go`, `application/core/context_control/window_policy.go`). Also recorded: the
  soft < hard constraint is enforced by `LoadLimits` since this batch, not just written as a comment.
- **The host side of context folding no longer has an "in-loop" path — Seele replaced the
  whole-round session lock with a turn gate plus a short critical section.** `session/inloop.go` is
  gone upstream (with `Session.InLoopFrom`, `HistoryIfAvailable` and `WithHistoryPublisher`): a turn
  takes a capacity-1 gate instead of holding `Session.mu` from function entry to exit, the working
  history lives behind a short critical section (`session/state.go`), `History()` never blocks, and
  a `ReplaceHistory()` submitted while a turn runs is queued and applied at the turn's next
  checkpoint (before the model call, after the assistant row, before/after each tool result).
  Consequences here: `contract.InLoopEngine`, `EnginePort.HistoryInLoop`/`ReplaceHistoryInLoop`/
  `SetSystemPromptInLoop`, `context_runtime.loopHistoryChannel` + `InLoopChannelFrom`, the
  `prepareOptions.inLoop` field and every `inLoop` parameter are deleted — folding reads and writes
  through the ordinary session-routed methods (`foldHistory`/`replaceFoldHistory`). An in-turn fold
  still takes effect for *that same turn's* next request; it now lands at a checkpoint
  (`state.drain()` runs right before the tool result is appended) instead of being written under the
  lock. The same simplification applies out of turn: a fold aimed at a session whose turn is in
  flight is handed to the engine to queue (`EnginePort.queueSessionHistory`) instead of being parked
  until the turn exits and a fresh engine is installed — `pendingHistory` now only covers engines
  without that capability, and `withInFlightTail` applies to every path (the engine refuses a
  replacement that drops the in-flight `tool_call` unit). Subagent node records read `History()`
  directly. Until Seele tags this, `go.mod` carries a temporary local `replace` (same precedent as
  the 2026-09-15 permission model and the 2026-09-26 InLoop round); drop it and re-vendor when the
  tag lands. Reversal alarm for the model change: `TestEngineHistoryFromToolHandlerReturnsPromptly`
  (in-turn history reads used to self-block; they must return promptly).
- **The message queue and the composer are one card language, and "activated" no longer means a
  glow.** Queue entries are now a card stack peeking over the composer's top edge (`--queue-peek`
  overlap; each card reserves that much bottom padding so the overlap eats whitespace, not text), the
  composer is the card at the bottom of the deck, and the click/focus shadow changed from an accent
  glow (`--focus-glow`) to a lifted card shadow (`--shadow-lift`, added to both themes): a glow reads
  as "selected / error", not "I am typing here". Drop targets (dragging a file out of the explorer)
  highlight with the accent border. Teeth: `TestEmbeddedChatQueueCardStack` (`gui/bridge_test.go`).

### Added

- **A time boundary between the serial and the background command entries.** `bash` and
  `bash_read` are serial: while one runs, the turn cannot do anything else, so a command measured
  in minutes should not hold it. A serial call that declares a `timeout` above `serialBashBudget`
  (5 minutes) is now refused, and the error names the entry that takes it — `bash_bg` (results via
  `job_manage(op=fetch)`, stop with `op=kill`). The check only runs while the job surface is on:
  with `limits.async_exec.enabled: false` there is no `bash_bg` to dispatch to, so the old rule (an
  explicit `timeout` wins) stands; a call that declares no `timeout` is unaffected — there is no
  declared time to audit (its bound is the description plus the prompt rule). The number is stated
  in all three tool descriptions and in a new `Long-Running Commands` system-prompt section, all of
  them derived from the one constant: `TestSerialBashBudgetAgreesWithPrompt`
  (`seelebridge/tools/serial_bash_budget_test.go`) renders the prompt asset and fails when prose and
  code drift apart.
- **The subprocess contract is now one interface: `Add` + the four named management actions
  `Status` / `Fetch` / `Kill` / `Done`, all returning `[]byte`.** `seelebridge/tools/job_contract.go`
  declares `JobTool`; three kinds of job share one registry and one state machine (`process` =
  `bash_bg`, `inline` = `read_batch`, `subagent` = `subagents_dispatch{async:true}`). `Done` is part of
  the interface — it is the contract's terminal action, not an internal hook: the execution body
  migrates the terminal state (`finish` / `CompleteJob`, passive) and the model retires the settled
  row (`job_manage(op=done)`, active), both idempotent (a job migrates exactly once). `op=done` on a
  running job is refused — the terminal state is only ever decided by the execution body; use `kill`.
  Payloads are `[]byte` (JSON): the tool boundary converts to `string` once, where the framework's
  `ToolHandler` requires it.
- **`bash` splits into a family, and the read-only face carries a server-side guard.** `bash`
  (serial, write-class, no more `background`) / `bash_read` (read-only, no approval — but every
  command goes through `security.ClassifyCommand`, which fails closed: unknown first word, compound
  commands, redirects, variable expansion and write subcommands are refused, never silently
  executed) / `bash_bg` (managed background: `Add` returns an acceptance receipt) / `read_batch`
  (N read jobs in one call, dispatch-and-return) / `job_manage` (`op=observe|fetch|kill|done`). The
  old `async_output` / `async_kill` names are gone with **zero residue** in code and config,
  enforced by `TestRetiredJobToolNamesLeaveNoResidue`.
- **Completed jobs are backfilled into the work-table trace block with a bounded summary.** The
  row stays visible after the job ends carrying `state + exit + lines + bytes + bounded tail`
  (≤512 bytes, cut on a UTF-8 boundary), instead of the row silently disappearing; the block
  (markers + title + hint included) stays within `workTableTraceMaxLines`, and dropped completed
  rows are summarised in one line rather than vanishing. The model's `fetch`/`done` retires the row
  and the fetched result becomes the single source of truth. `Notified` is the idempotence key.
- **Files can be dragged out of the explorer and queued for sending.** A work-tree file row is
  `draggable` and carries its workspace-relative path (`data-file-drag`); the composer and the message
  queue are drop targets. A drop onto an empty composer is submitted through the ordinary composer
  path (a running session queues it server-side — that is where the stacked queue cards come from); a
  drop onto a non-empty draft only appends the reference, so the user's sentence is never cut short
  and never sent on their behalf. The mapping is pure and DOM-free
  (`gui/frontend/dist/file-drop.js`: `normalizeDropPath` / `dropPaths` / `fileQueueText` / `dropPlan`),
  pinned by `gui/frontend/dist/file-drop.test.mjs`: only workspace-relative paths are accepted —
  absolute paths and `..` are dropped, and a bare OS file *name* is refused rather than turned into an
  instruction to read a file that does not exist.
- **A file detail panel can be edited and saved with Ctrl+S.** The panel grew the write half of the read
  face it already had: `Bridge.WorkspaceWriteFile` → `Service.WorkspaceWriteFile` → the *optional*
  `WorkspaceFileWritePort` (declared apart from the read-only port, so a read-only host must fail loudly
  instead of silently growing a write ability), and the write itself is an atomic publish in `workspace`
  (`temp file + rename`, the same visibility boundary as the read face). Saving is a user action, so it
  does not pass the main agent's tier or approval — and it is not taken on its own report: the file is
  read back through the same path and the editor baseline becomes what came back, so an outside change is
  named rather than hidden. Only Ctrl+S (or the toolbar's save) writes; the buffer and the on-disk baseline
  are two separate facts, the chip carries a dirty mark, and exiting the edit, closing a chip or collapsing
  the drawer asks 保存 / 不保存 / 取消 first — cancel and a failed save both leave the buffer exactly as it
  was. The file's encoding facts survive the save (EOL style and BOM are recorded on load and restored on
  write), and a file that is not UTF-8 (GBK, UTF-16), whose read was truncated, or that is not text-like
  gets no edit entry point at all: saving one would silently rewrite the file's encoding. Teeth:
  `workspace/writefile_test.go`, `application/core/workspace_file_usecase_test.go`
  (`TestWorkspaceWriteFile*`), `gui/bridge_test.go:TestEmbeddedFilePreviewEditWiring`,
  `gui/frontend/dist/file-preview.test.mjs` (edit eligibility, EOL/BOM round-trip, dirty judgement),
  `gui/frontend/dist/file-preview-controller.test.mjs` (Ctrl+S is the only write, read-back baseline,
  dirty close guard).
- **The fold can now pay for a real Chapter 2 — behind a switch that now ships open (its zero value stays
  closed).**
  `limits.context_compaction_summary` (`enabled` / `input_tokens` / `chapter2_tokens`, negative values
  fail loudly in `LoadLimits`) gates a prefix-replay thick summary for the fold that runs right before
  a request: `MainCompactionDAG` (`seelebridge/runtime_context.go`) is the same compaction DAG the
  controller path uses, except that it *does* inject a `seelexctx.PrefixReplaySummarizer` (QuickChat,
  the compressor's own construction path), and `replayInputTokens` honours the configured shard budget
  while its zero value keeps the derived "account window × 3/4" — a knob whose zero must mean "behave
  as before", not "stop sharding". Closed is closed: with the block missing or `enabled: false` the fold
  is the local deterministic one (frame `summary_source=local`) and not a single extra model call is
  sent, because opening it buys an *unattended paid call* — once per fold, once per shard once the
  overflow exceeds the shard budget — and its payoff is that Chapter 2 stops being a metadata
  projection: "Errors and fixes / Pending / Next step" are no longer a constant `(none)`, which is what
  gives `search_history`'s deterministic lexical first pass something to match. The in-turn controller
  path still injects no summarizer: its `ev.History` is not yet proven byte-identical to the wire
  request, and a replay that misses the prefix cache pays full price for nothing. **Live since the
  assembly-fold frame push landed** (see the entry under **Fixed**): the fold path now reaches
  `MainCompactionDAG` through `PushCompactionFrame`, so `enabled: true` changes behavior — the stack
  frame's `summary_source` reads `replay`, and the frame body embeds that summary verbatim.

### Fixed

- **A prefix-replay request can no longer carry a tool call without its receipt — the cause of every
  fold that silently fell back to the local summary.** The frame evidence added earlier the same day
  paid for itself immediately: the fold at 19:18:52 came back with the provider's own text, `HTTP 400
  An assistant message with 'tool_calls' must be followed by tool messages responding to each
  'tool_call_id'. (insufficient tool messages following tool_calls message)`. The replay material was
  the *pre-repair* snapshot of the engine history: `coordinator.go` reads `existing :=
  c.foldHistory(sessionID)` at the top of assembly, but the wire-side chain repair
  (`PrepareProviderHistoryFor` → `RepairInterruptedToolChains`) runs **after** the fold replacement,
  and `pushCompactionFrame` hands that older `existing` to the compaction DAG as `ReplayHistory`. A
  turn interrupted mid-tool leaves exactly one assistant declaration whose results never landed —
  the repair that fills it is deliberately deferred to the request seam — so the real request went out
  legal while the replay request went out with an unanswered declaration and was rejected outright.
  `seelexctx/replay_material.go` now normalizes the material to the provider's pairing protocol before
  it can reach the wire, under two rules that invent nothing: an **unsettled tail unit** (the trailing
  declaration still has calls without receipts and only its own result rows follow) is dropped whole —
  it belongs to no bytes ever sent upstream, and fabricating a "result lost" placeholder for a call
  that may still be executing would be a lie; a **mid-history dead chain** (messages follow it, so it
  cannot be running) gets the same recovery placeholder the assembly layer already writes for the real
  request, byte for byte. The rules are applied once in `chapter2Node` (before chunking, so chunk
  token accounting sees legal material) and again idempotently at the summarizer's wire exit (which
  also covers every chunk of the chunked chain); the fact that material was touched lands in the frame
  as `replay-material:normalized`, and material that is *still* illegal is never sent —
  `replay-material-invalid` names the offending position, while material trimmed to nothing reports
  `no-replay-material` with the unanswered call id. Verified against the live account
  (`seelebridge/replay_live_broken_chain_probe_test.go`, `-tags replayprobe`): the unnormalized shapes
  reproduce the exact 400 in 77ms and 52ms — which also explains the earlier "458ms did two replay
  calls" puzzle, since a doomed call returns in ~50–80ms — while the same material normalized
  succeeds (1.4–1.9s), as does the production entry point for both shapes. Pinned by
  `seelexctx/replay_material_test.go` and `seelexctx/replay_material_dag_test.go`; see
  `docs/devlog/2026-09-29-replay-material-not-wire-legal.md`.

- **The dev GUI package's `config/` no longer freezes at whatever day `build-gui.ps1` last ran — a config
  change in the repo now actually reaches the running GUI.** `dist/seelex-gui-dev/` carries its own copy of
  `config/`, and the binary resolves it by **CWD-relative** path (`main.go`:
  `firstExisting("config/seelex.yaml", "seelex.yaml")`), but the post-commit dev build only replaced the two
  executables and never the packaged config. The switch entry above is what made it visible: the shipped file
  was flipped to `enabled: true` at 17:23 and committed at 17:25, the hook rebuilt `seelex-gui.exe` at 17:25:36,
  the GUI was restarted at 17:59:50 — and the fold it produced at 18:00:08 was *still* the local scaffold
  (`summary_source=local`; every fingerprint matches: `### 错误与修复 (Errors and Fixes)`, `### 待办 (Pending)`
  and `### 下一步 (Next Step)` are hardcoded `(none)`, `### 文件与代码` is a `- 工具: <name>` list, and
  `### 当前工作` is a `溢出轮次: N 个完整协议单元` tally). The cause was one directory away: the packaged copy
  was the 2026-09-26 file (7067 bytes), which predates the generator that introduced the block — it does not
  contain the key at all, so the running process read `Enabled=false` no matter what the repo said.
  `scripts/build-dev.sh` now syncs `config/seelex.yaml` and `config/seele.yaml` into the dev package
  (idempotent: identical files are left alone) and deliberately never touches `accounts.yaml`, which is local
  credentials supplied at build time. The config is read once at startup, so a flip still needs a GUI restart
  to take effect.

- **Three more lock-surface audit items (§2.14 / §2.8 / §2.13) are fixed: pure reads stopped taking
  the write lock, the compact bridge left the session-context lock, and the JSON-layout runtime
  entries register in-flight operations.** (1) `sessionBundle.mu` became a `sync.RWMutex` and
  `Runtime.Session()` / `CurrentSession()` take it read-only, so assembly and session switches no
  longer serialise every reader. (2) `SessionContextStore.PushCompact` ran `bridgeCompactFrame`
  (compact channel + disk) inside `s.mu`, which parked every `Snapshot` / `SystemPrompt` read of
  that session on the write; `s.mu` now only mutates memory while a `bridgeMu` that covers no pure
  read keeps push → bridge → persist in order. (3) The 14 runtime entries in `runtime_api.go` took
  a repository pointer under a read lock and then ran unlocked, so `Configure` / `Close` could tear
  the old backend down underneath them; they now go through `withJSONRepositoryAt`, which registers
  an in-flight operation and preserves the existing `(false, nil)` "capability unavailable" contract
  callers fall back on. See `docs/devlog/2026-09-29-store-lock-and-runtime-entry-batch.md`.
- **The engine port no longer calls the host's history handoff while holding the port lock.**
  `EnginePort` installed and resumed history in one `port.mu` critical section that ended by calling
  `port.prepareHistory` — a host-injected implementation (production assembly is
  `Runtime.PrepareMainSessionHistory` → `sessionBindings.mu` → `binding.mu` →
  `DurableHistory.PrepareNextLoad`). Two consequences, both already seen in this repository:
  every fold/resume ran the host chain *inside* the process-wide port lock (all sessions' lookups,
  turn openings and history reads queued behind one host round-trip), and any host implementation that
  read back into the port re-entered a non-reentrant mutex held by the same goroutine — the shape of
  the 2026-09-23 and 2026-09-29 hangs. The three install paths (`ReplaceRawHistory`,
  `replaceRawHistoryFor`, `ResumeRawSession`) and the turn-exit `installPendingLocked` now run in two
  stages: the `*Locked` helper only touches the registry and *arms* a handoff (`armHandoffLocked`),
  and `runHandoff` makes the host call after the unlock. The window between "decide under the lock"
  and "call outside it" is covered by a per-session handoff sequence, so a decision already superseded
  by a later one is dropped rather than handing a stale history to the host (which would pull durable's
  next-load slot back to an older state); the reverse guard pins that the handoff was not simply lost —
  all three paths must still reach the host exactly once. Teeth:
  `internal/adapters/engine_port_handoff_test.go` —
  `TestPrepareHistoryIsCalledOutsidePortLock` (a host handoff that reads back into the port, 2s budget;
  red before the fix, the replace never returns), `TestSupersededHandoffIsDropped`,
  `TestHandoffReachesHostOnEveryInstallPath` (3 sub-cases) and
  `TestPendingInstallHandsOffOutsidePortLock`. `internal/adapters/README.md`'s invariant list is now
  four entries, with the "host implementations are only called outside `port.mu`" rule written down.
- **An unlocked read path no longer publishes a storage module head: the retention advisory used the
  "caller holds the lock" entry from outside any lock, so a corrupt head could be rebuilt and
  republished while another writer was mid-commit.** `jsonRepository.retentionAdvisoryWorkspace` holds
  only the router's `mu` (unrelated to per-session module locks) and read the message head through
  `readMessageHeadLocked`, whose precondition is "caller holds `messageMu`". On a corrupt head that
  fell into `repairModuleHeadLocked` → `publishModuleHead`, i.e. an atomic replace of
  `metadata/message.json` with **no** module lock — exactly the case `module_heads.go` spells out as
  forbidden ("a rebuild publish must hold the module lock, otherwise it overwrites a concurrent
  writer's head, or promotes rows whose append finished but whose head was never published"). The
  cost of the interleaving is physical: a head regressed to an earlier `LastSeq` makes the next
  commit's `reapUnpublishedLocked` truncate the tail shard, deleting committed rows. The read now goes
  through the lock-free entry (`readMessageHead`, whose heal path is `TryLock` + bounded failure and
  never publishes), matching the two head reads next to it and `currentGenerationLayout`, which
  already used the lock-free entry. Teeth: `sessionstore/retention_advisory_lock_test.go` — with a
  writer holding `messageMu`, the advisory must leave `metadata/message.json` byte-identical and fail
  bounded (red before the fix: the file was rewritten), and with the lock free it must still heal in
  place (the reverse guard, so the fix cannot drift into "a corrupt head is never repaired").
- **The role-round gate is now a leaf admission gate with a re-entrancy guard, and the TL in-flight
  sink no longer depends on a cross-package "same goroutine" contract.** `Runtime.runRoleRound` held
  `roleSessionHandle.mu` from `Lock()` to `Unlock()` around the whole round
  (`ClearHistory` + `engine.ChatStream`, i.e. a model call plus tool execution plus approval waits),
  and the same mutex was presented as the handle's field lock. Two hazards: a same-goroutine
  re-entrant drive of the same role session (a tool or callback synchronously starting the next round)
  blocked forever on a non-reentrant mutex — the same shape that hung the process on 2026-09-23
  (framework `ChatStream` holding `Session.mu` for the whole round while an iteration-hook callback
  re-entered it) — and `Supervisor.mu → handle.mu` is a live edge (the TL evaluator *is* a role round:
  `runRoundLocked` → `evaluator.Evaluate` → `goalLLMEvaluator.round` = `runRoleRound`), so any callback
  from inside a round into governance would close an ABBA cycle. The mutex is now named and documented
  as a round gate that protects no fields, the engine read sits outside it, and a ctx in-flight marker
  turns same-session re-entry into an explicit `ErrRoleRoundReentrant` **before any side effect**
  (opening a role session, assigning permissions) instead of an unbounded wait. Separately,
  `Supervisor.noteInFlight`/`clearInFlight` own a short leaf mutex (`inFlightMu`, taken inside `s.mu`
  and never the other way): the old code wrote `s.inFlight` unlocked and relied on "the streaming
  callback is on the goroutine holding `s.mu`", a contract seelebridge could not enforce because it
  hands `spec.OnDelta` straight to the engine. Teeth:
  `seelebridge/runtime_role_turn_test.go` (`TestRoleRoundRejectsReentrantDriveOnSameSession` — a stub
  engine that drives the same session from inside its own round: red before the guard, the outer round
  never returns, 5s guard; `TestRoleRoundAllowsSequentialRoundsOnSameSession` is the reverse guard that
  the marker must not leak past the round). Known boundary, unchanged: the ABBA half stays open — the
  governance path still holds `Supervisor.mu` across the evaluation round, so decoupling the b-round
  admission from `s.mu` is its own batch.
- **Host ports are no longer called while holding the application-wide view lock** (three plan-event
  paths, the resident session snapshot, and the work-table refresh). `Engine.SubAgentTree()` inside
  `ViewMu.Lock()` is the exact edge that was reproduced as a deadlock on 2026-09-08
  (`ViewMu.RLock → SubAgentTree → node Session.mu` against `Session.mu → ViewMu.Lock` from the node's
  execution goroutine — the fix back then moved the lookup outside the lock in `subagent_view`, and
  `work_table.go`'s `RefreshWorkTableSnapshot` already reads the tree outside the lock with the reason
  written down); `plan_tools.go` had kept three in-lock call sites. `snapshotOfResident` also called
  `Approval.PendingBySession`, `Deps.Runtime.TaskSnapshot()` and the async-run projection (per-record
  `stat` + log-tail reads) under `ViewMu.RLock`, which is both "slow work counted into a global lock"
  and "if any implementation ever reads back into `Core.ViewMu`, the reader waits on itself".
  `refreshWorkTableLocked` now takes the async-run snapshot **by value** (the port signature and
  `view_state.RuntimeStateProjection` carry it, sampled in the already lock-free projection
  collection); the three tree reads are hoisted above the lock and the critical section only assigns.
  Teeth: the existing plan/subagent/work-table suites and `go test -race ./application/core/...`.
- **Plan slot reads copy the value inside the lock.** `PolicyFor`, `BindingFor` and `CurrentRunIDFor`
  all did `RLock(); slot := readSlot(sid); RUnlock(); return slot.field` — `readSlot` returns a
  pointer into the map, so the dereference raced with `SetPolicyFor`/`SetBindingFor`/`beginRunFor`
  writing the same field under the write lock. Teeth: `seelebridge/plan/slot_race_test.go` under
  `-race` (before the fix the detector reports `WARNING: DATA RACE` between `SetPolicyFor`
  (executor.go:167) and `PolicyFor` (executor.go:179)).
- **The async job registry no longer does file I/O inside its table lock.** `beginJob` created the
  output directory (`os.MkdirTemp`) and reaped evicted logs (`os.Remove`) under `g.mu`, and `close`
  plus the shutdown reap point ran `os.RemoveAll` there too — the same file's own discipline (written
  next to `killTarget`: "termination always happens outside the lock, `finish` needs this lock too")
  says otherwise. Directory creation is now a double-checked `MkdirTemp` outside the lock, eviction
  returns the log paths to delete and they are removed after the unlock, and both `close` and the
  shutdown reap point delete the directory outside the lock (still only forgetting it on success, so a
  failed delete is retried at the next reap point). Not a deadlock fix: it removes a slow-disk stall of
  dispatch, probe and completion behind one lock.
- **Folding a session's context no longer holds the application-wide view lock while pushing the
  compaction frame — that lock was both a permanent self-deadlock and a whole-process freeze.**
  `context_runtime.prepareExecutionContextFor` used to do three things inside a single `Core.ViewMu`
  critical section: commit the session's task state (microseconds of memory work), push the frame
  through `CompactionIndexPort` (a replay-summary DAG — a *model call* once
  `limits.context_compaction_summary.enabled` is on — plus the turn archiver writing the original
  turns to disk and `PushCompact` writing the stack), and render + store the frame body. Both
  consequences reproduce deterministically with the production wiring: (1) **self-deadlock** — the
  archiver injected in `main.go` falls back to `app.Snapshot()` when the context carries no session,
  and `Snapshot` takes `ViewMu.RLock`; the same goroutine already holds the write lock, `RWMutex` is
  not reentrant, so the process stopped for good at `replace` (3/7): `/compact` never returned,
  `Snapshot` never returned (session switching, session list and side panel stopped refreshing) and
  `Submit` could not even reach the message queue; (2) the lock stayed held for the whole push, so one
  session's fold stalled every other session's snapshot/submit/switch on a global lock — the same
  lesson as the 2026-09-23 message read path. The critical section is now three: state commit under
  the lock (A), **push and frame rendering outside it** (B), frame body into the content store + the
  compaction record + the view-revision bump under a second short lock (C). Only value copies (record,
  folded range, frame input) cross the boundary; C re-resolves the session by `requestID` through the
  task domain, so a turn that ended mid-push degrades to `recorded=false` instead of writing an
  unowned record. The push itself is serialized per session by a narrow keyed lock
  (`Coordinator.compactionPushLock`): the compaction stack is a chain whose `PushCompact` validates
  `PrevSegmentID`/`PrevRequestFrom`/`PrevRequestTo` against the stack top, and that serialization used
  to come for free from `ViewMu` — dropping it would have been a regression we introduced ourselves.
  Teeth: `application/core/context_compact_viewmu_hold_repro_test.go` (during a deliberately blocked
  push the write lock, `Snapshot`, `Submit` and session switch must all return, while `/compact` must
  still wait for *its own* push), `application/core/context_compact_selfdeadlock_repro_test.go` (the
  production archiver wiring: submit returns, snapshot stays live, the archived commit lands) — both
  red with the push moved back inside the lock — and
  `application/core/context_runtime/compaction_push_lock_test.go` (per-session serialization plus
  cross-session non-blocking; red without the keyed lock). Known boundary, unchanged: the push still
  runs on `context.Background()` (`context_runtime/compaction_index.go`), so pressing stop does not
  abort an in-flight replay-summary call — it no longer freezes the interaction surface, which is what
  this fix is about.

- **Switching projects left the previous project's activity in the new project's turn context.** The
  project-switch path (`bindWorkspaceInfo`) starts a fresh session when the target workspace differs
  and the current session already has history — and it did so without going through the session-switch
  protocol that `/new`, hot-attach, cold-resume and cold-load all follow. Two pointers stayed behind:
  the session domain's active session (so `SessionIDForRequest` fell back to the *old* session and the
  new project's turn was registered against it — task epoch, plan and transcript included) and the
  runtime's task registry (so the request-tail work-table block, which reads the live registry for the
  view session, injected the old project's active rows into the new session's `currentInput` — the
  block is spliced in *before* the fold judgement, so the pollution also entered the compaction
  criterion and survived it round after round). Fixed by finishing the protocol in that branch:
  `sessions.SetActive` inside the view lock, then `SwitchSessionTasks` + `clear subagent tree` +
  `refreshWorkTableFromSources` outside it, in the same order as `/new`. The old project's rows are not
  lost — they move into that session's own scope partition and the work table (a project/global ledger)
  still lists them with their original owning session. Teeth: `application/core/work_table_project_scope_test.go`
  (five cases: uncompressed first turn, fold round and post-fold round, registry/routing data face, plus
  two guards against over-fixing).
- **A controller policy whose output reserve ate the whole window folded on every tool result.**
  `policy()` normalized `Window <= 0` and `OutputReserve <= 0` but never looked at the budget those
  give, so `output_reserve + window/divisor >= window` left `Budget()` — and with it
  `SoftThreshold()` — at or below zero, and "tokens ≥ soft threshold" is then unconditionally true:
  one fold per tool result, one per closing round, with nothing in the configuration to explain it.
  Reproduced directly (the review carried this as an unverified hypothesis):
  `NewContextWindowPolicy(1_000, 1_000, DefaultLimits())` yields `budget=-125`, `soft=-118`. The
  assembly layer already had the counterpart guard (`task_context.ContextBudgetFor` falls back to the
  default budget for an illegal pair); the controller now does the same thing — keep the window,
  converge output reserve and safety reserve to `window / safety divisor` (the factory relation) so
  the budget stays positive. The safety-reserve divisor is normalized first: the same function
  divides by it three times, and a host-built `ContextWindowPolicy` literal may leave it at 0 (that
  path used to panic on integer division by zero). Teeth:
  `TestControllerPolicyKeepsBudgetPositiveWhenOutputReserveEatsWindow`
  (`seelexctx/controller_limits_test.go`).
- **`context_soft_percent` ≥ `context_hard_percent` is now a load-time error instead of a silent
  foot-gun.** The constraint existed only as a comment in `config/seelex.yaml`; `LoadLimits` checked
  each ratio against `[0,100]` and nothing else. Crossing them is not cosmetic: the soft line is the
  "fold as soon as we reach it" criterion and the hard line is the "we still crossed it after
  assembly, fold now" pre-emption path, so soft ≥ hard makes the pre-emption true on every round —
  "one conversation, one compaction record" — with nothing in the configuration to explain it. The
  check runs on the **effective** values (after `WithDefaults`), so `context_soft_percent: 100`
  alone (hard defaults to 98) and `context_hard_percent: 90` alone (soft defaults to 95) are both
  rejected: reading the raw parse would let exactly those two spellings through, and "100 alone" is
  the way people try to turn compaction off. Teeth: `TestLoadLimitsRejectsSoftAtOrAboveHard`
  (`seelexctx/limits_test.go`).
- **An assembly-layer fold never pushed its frame onto the session's compaction stack, so the three
  paths that read that stack were dead for every session whose folds happen only there.** `190049e`
  added the capability face (`context_runtime.CompactionIndexPort`), the landing site
  (`seelebridge.Runtime.PushCompactionFrame`) and the adapter — but no caller: `Deps` had no
  injection point and the coordinator never probed for one (`git grep PushCompactionFrame` hit only
  those three). The compaction stack therefore stayed empty for the fold path that actually runs
  most often (soft line / `/compact` / `compact_context`), which silently disabled every reader: the
  memory-block first pass returns nil, `search_history` degrades to a tail scan, and gap coverage
  skips itself. The assembler now probes the runtime for that narrow optional interface
  (`application/core/service_assembler.go`) — a failed probe means "no index", which is the correct
  behavior and must not force every fake/harness to grow an empty method. The fold landing site
  calls `pushCompactionFrame` once (`context_runtime/compaction_index.go`), taking every input from
  the fold itself instead of recomputing it: the overflow is `transcript[retainedFrom:compressedTo]`
  (anything before `retainedFrom` is already covered by earlier frames, and re-feeding it would make
  search hit the same content twice), the replay material is `existing` (the previous real request's
  history bytes — rebuilding it from the event stream would lose byte identity, and with it the
  prefix cache the replay was buying) and the range is the recorded `TranscriptPrefixRange` value
  (`EventSeq` is the authoritative fact on this side; unit indices are reverse-looked-up by the
  receiver — the two are not subtraction). A seventh gate (`index`) joins the authoritative order
  `judge → assemble → replace → index → frame → store → record`, with the frontend label table
  pinned to that order by a test; the frame body carries `segment_id` / `summary_source` and embeds
  the stack frame's summary verbatim. Degradations are booked separately, because "never tried"
  (index face not assembled → `index=unavailable`), "tried and failed" (`index=error err=…`) and
  "nothing to push" (`index=skipped reason=no_overflow`) are three different facts — and a failed
  push never interrupts the fold or the request. Teeth: `TestFoldPushesCompactionFrameIntoIndex`,
  `TestFoldWithoutIndexFaceReportsDegradedGate`, `TestFoldPushFailureIsReportedNotFatal`,
  `TestFoldWithoutOverflowReportsSkippedNotUnavailable`
  (`application/core/context_compact_index_test.go`) and `TestFrontendGateLabelsMatchBackendOrder`.
  Side effect: `limits.context_compaction_summary` is no longer a switch that does nothing when
  opened (see the entry under **Changed**).
- **A fold's record vanished on the very next round, and a message sent while browsing history was
  swallowed.** Both are state-ownership bugs behind one field report ("after a fold the next round's
  compaction is nowhere to be found; my input is gone and nothing on screen moves until the round
  ends, while 'return to latest' does nothing"):
  - `continuationTaskExecutionState` used the *turn* continuation predicate (`IsContinuableStatus`)
    as the gate for *session* context facts. A turn that ends normally (`completed`) and a
    cold-loaded session whose maintenance identity has been withdrawn (`idle`) are both
    non-continuable, so the next round started from a blank state: `ContextCompactions` — the single
    source behind the status panel's "context compaction" entry, the trajectory compaction mark and
    the conversation's fold divider — plus `ContextVersion` and `ContextRetainedFrom` were dropped.
    The retained window start is the expensive one: the next assembly counts the already-folded
    prefix again, so a long session crosses the soft threshold every round ("one message, one
    compaction record"). Session context facts are now inherited unconditionally; only turn facts
    stay behind the continuable gate. Regression tests:
    `TestReproCompactionRecordSurvivesNextRoundAfterColdMaintenance`,
    `TestReproContextFactsSurviveCompletedTurnBoundary`
    (`application/core/context_compact_across_rounds_repro_test.go`).
  - A `user` row appended while the visible window was not tail-aligned only advanced
    `TotalMessages` and never entered the window — correct on its own, since writing it would punch
    a hole between the window and the tail — but the renderer's reducer refuses out-of-window
    `message.added` for exactly the same reason, so the round the user had just started existed in
    neither place. The input looked swallowed and the whole round stayed invisible until it was
    persisted at round end or the user pressed "return to latest" (which cannot reach unpublished
    in-flight rows either). A user row is now the boundary case: appending it ends browsing first
    (`endBrowsingForNewTurn` resets the window in place to "this message is the tail"), so the
    window is tail-aligned again and the round streams where the user is looking; assistant/tool
    rows keep the old rule. Regression tests: `TestReproSubmitWhileBrowsingKeepsUserRowInWindow`,
    `TestReproSubmitWhileBrowsingEndsBrowsingState`
    (`application/core/session_history_browsing_submit_repro_test.go`). Known boundary (unchanged):
    rows already in flight when the user pages *away* mid-round are only recoverable once that round
    is persisted — documented in `application/core/README-session.md` §9.
- **The stop button could not stop a running foreground tool call.** Cancelling a turn aborted the
  engine loop but left the tool's descendants alive: `executeScopedBash` relied on
  `exec.CommandContext`'s default cancel, which kills only the shell it started, while the
  grandchildren that shell forked kept running *and* kept holding the output pipe — so `cmd.Wait`
  could not return until they exited and "stop" meant "stop, then wait another thirty seconds". A
  build-like command that spawns a grandchild reproduced it deterministically: the marker the
  grandchild writes 2s later still appeared, and the tool call only returned after the assertion
  window. The synchronous path (`bash` / `bash_read`, including the docker-recovery retry) now uses
  the same termination primitive the background execution domain already had — `newScopedCommand` =
  `security.ProcessTree` + `ConfigureProcessTree` + `cmd.Cancel` + `WaitDelay` — so stopping (and the
  tool `timeout`) terminates the **whole tree**. Background jobs are deliberately untouched: they
  drop the turn context via `context.WithoutCancel`, so the stop button never kills a `bash_bg` /
  `read_batch` / `subagent` job. The queued inputs of a stopped turn are still all sent — the queue
  is promoted into the next turn as before. Regression tests:
  `TestStopTerminatesForegroundToolRun`, `TestStopLeavesBackgroundSubprocessRunning`
  (`seelebridge/tools/stop_foreground_run_test.go`) and
  `TestStopFlushesQueuedInputsIntoTheNextTurn` (`application/core/service_stop_flush_test.go`).
- **Three frontend stalls behind "the session looks frozen and the newest messages are not
  visible"** — found while auditing the compaction path end to end, each with a regression test:
  - The conversation's top sentinel auto-loaded an older page whenever its `IntersectionObserver`
    fired, including while the user was parked at the tail (160px `rootMargin`, container shown
    again after `display:none`, layout shifts). Loading an older page slides the visible window
    back, so the newest rows silently left the DOM. Auto-loading is now gated by
    `shouldAutoLoadOlder()` in `conversation-view.js`: never while the view follows the tail; the
    explicit "load earlier" button still goes through the host command.
  - `resync.required` was handled *after* the `delivery_seq` dedup test, so a host instruction whose
    watermark was equal to or below the renderer's applied watermark was swallowed as a duplicate:
    the full reload never happened, the view stayed on stale content, and the acknowledgment told
    the host there was nothing left to re-deliver. Authority-alignment events are now handled before
    dedup and set the watermark to the value the host supplied.
  - The ready baseline only reset the applied watermark when the session id changed. A *same-id*
    re-subscription (Bridge rebuilds the subscription, the view session stays) restarts
    `delivery_seq` at 1, so the stale watermark swallowed the new subscription's first events and
    reported that high watermark to the host, which then stopped re-delivering: permanent silence
    with no error to look at. `seelex:ready` now goes through `client.acceptBaseline()`, which
    resets the applied watermark — and only that entry point does: an ordinary mid-subscription
    refresh must keep it, or events re-delivered from the replay window would be applied twice
    (streaming deltas would double).
- **`EnginePort.History()`/`RawHistory()` no longer call into the engine while holding `port.mu`.**
  The two alias readers still held the process-wide read lock across `engine.History()`; the same
  S3b shape as `RawHistoryFor`, but reachable by user commands (`/history`, workspace switch) rather
  than by folding. The engine call now happens outside the lock, matching the rest of the package.

- **Two load-sensitive test flakes that made the full suite red intermittently** (both reproduced,
  neither caused by the contract work above — the first lives in the framework's telemetry
  projection, the second in a pre-existing repro test):
  - `seelebridge.TestSessionLifecycleEventsLLMAndToolIntentEffect` paired "the last `llm.before`"
    with "the last `llm.after`" from `Tracer().Query`. That view is **not order-stable**:
    `MemoryTracer.Query` walks `trace.spans` (a map, randomised iteration) and only *stable*-sorts
    by timestamp, while the Windows clock is coarse — a fast round's before/after land in the same
    tick and inherit map order. Measured: 40 sessions × 200 queries → 40/40 sessions showed multiple
    view orders, and the old criterion mismatched **111** times while reading the framework's
    `trace.Operations` (grouped by `CorrelationID`, order-independent) mismatched **0** times. The
    test now asserts intent-effect pairing through `Operations` and dumps the event list on failure.
  - `TestWorkspaceSwitchConcurrentWithBackgroundPersist` fired 8 concurrent `Submit` calls in its
    final phase and then returned: `Submit` returning is not the turn finishing, so `t.TempDir()`
    cleanup raced the still-running background writes (`RemoveAll …: The directory is not empty.`).
    It now settles with `WaitForIdle` (all sessions, bounded) before asserting; reproduced 1/1
    before, green 10/10 after.

- **Background commands land as a polling slice: `bash background=true` returns an acceptance
  receipt, and the model fetches the output with `async_output(handle)`.** A long command no longer
  holds its tool call (and with it the whole turn) open — the dispatch call's `tool_result` is
  `{status:"accepted", handle, log_path, state:"running"}` and never the command output, so the
  `tool_call`/`tool_result` pair still completes inside its own unit: history stays append-only,
  nothing is rewritten later, and there is no "wake an idle session when the result lands" link
  (that link would re-enter the session lock `ChatStream` holds for the whole round).
  `async_output(handle, wait_ms)` returns **only the bytes produced since the previous call for that
  handle** (a cursor over the log file, 4000 chars per call — repeated polls never replay the log),
  `wait_ms` defaults to 5s and is clamped at 60s (negative returns immediately), the terminal poll
  carries `exit_code`, and an unknown handle is an error rather than an empty success (an empty
  success would read as "the command produced no output"). Isolation and budget: handles are valid
  only in the session that dispatched them; the same command in the same session is not re-run while
  it is still running (`repeated=true`), a dedup key that applies only to `state=running` so one
  failure never permanently blocks that command; the registry caps in-flight runs at 32 and records
  at 256, evicting the oldest finished record **and deleting its log file** (record slots are capped,
  files are not — otherwise a long session grows the temp dir without bound), and the runtime removes
  the whole output directory on shutdown because the directory is process-scoped and nothing else
  would ever reclaim it (before that hook, a dev box had accumulated 44 orphaned `seelex-async-*`
  directories): the removal is attempted immediately and, when a still-running command holds the log
  file open, retried by the last execution to finish — the one point where the handle is certainly
  closed — while dispatching after shutdown is refused rather than creating a directory nobody will
  collect; each run gets its own 30-minute hard cap that synthesizes `exit_code 124` and writes a
  note into the output, because the synchronous path's tool timeout cannot apply once the receipt has
  been returned; and output is truncated at 1 MiB with the writer still reporting every byte as
  consumed — reporting a short write would make the command itself fail, dressing an infrastructure
  limit up as a command failure. `async_output` is routed to the read-only permission group:
  retrieval inherits the
  authorization of the dispatch that was already approved, so it is not re-prompted. The slice is
  gated by `limits.async_exec.enabled` (**default false**) and off is off, not "quietly
  synchronous": the `background` property is absent from the bash schema, `async_output` is not
  registered, and `background=true` is refused outright. Teeth: `seelebridge/tools/async_exec_test.go`
  (the receipt carries no command output; deltas of repeated polls concatenate to the command output
  exactly once; cross-session retrieval refused; unknown handle errors; dedup only while running;
  in-flight cap; eviction deletes the log; incremental cursor; truncation without short writes;
  `wait_ms` clamping; the switch gates schema, registration and handler together; permission group)
  and `seelexctx/limits_test.go:TestLimitsAsyncExecDefaultsOff`. See
  [`docs/2026-09-24-async-tool-deferred-ack/README.md`](docs/2026-09-24-async-tool-deferred-ack/README.md) §8.
- **The fold boundary swallowed the round's own question, so the model lost the goal.** A follow-up to
  the "boundary must land on a round start" fix: the boundary was still judged on a *unit whose first
  row is a user-role row*, and a round's injected internal material (`role=user`, provider role
  `system`, `wire_material=true`) is exactly that. Material rows sit *after* the question, so the
  walk-back stopped on them and the question just before them fell into the folded prefix — the kept
  window began with the round's continuation and the model could no longer see what it had been asked.
  "What counts as a real user question" now has one definition — `isUserQuestionEvent`
  (`application/core/task_context/plan_transcript.go`: role, `WireMaterial`, active-skill marker,
  logical role name, kind) — shared by the fold boundary (`opensRound`) and by the maintenance
  objective's "last real user input" lookup, which already used that criterion; the drift between the
  two was the bug. Teeth: `TestTranscriptTailWindowKeepsRoundStartAcrossMaterialInjection`,
  `TestIsUserQuestionEventMatchesMaintenanceObjective`
  (`application/core/task_context/plan_transcript_window_test.go` — with the old predicate the window
  start is 3, the material row, instead of 2, the question).
- **`insufficient tool messages following tool_calls message`: the provider's second tool-pairing
  wording is now repaired, not just classified.** `859c360` taught the classifier that wording, but
  the history was still sent in a shape the provider rejects. The repair paired results to
  declarations by *first result per `call_id`*, which breaks the moment a `call_id` is declared twice
  (a retry/interrupted call reusing its ID — the field shape: "session loop 0" dying on the first
  request): the second same-name result was discarded as a duplicate, leaving the second declaration
  with nothing adjacent to it. A declaration carrying an empty or within-row-duplicated `call_id` was
  waved through as "cannot pair, leave the chain as is" — but the provider counts receipts by
  `tool_calls` entries, so such a call can never be satisfied. Pairing is now per occurrence (k-th
  declaration ↔ k-th result), unpairable calls are dropped from the declaration, and a synthetic
  placeholder is emitted only when the call is provably not in flight (the ReplaceHistory path, or a
  repeated declaration). A placeholder also no longer shadows the real result that arrives later —
  that ordering used to make the model believe a tool had not run. Both sides of the twin
  implementation are fixed together (`application/core/context_runtime/history.go`,
  `seelexctx/history_safety.go`), and the wire assertion now covers the whole rule (per-declaration
  receipt, not only orphan/adjacency/duplicate). Teeth: `history_pairing_gap_test.go`,
  `wire_pairing_gap_test.go` — all four cases fail before the fix with the exact reported wording.
- **The work-table modal had three nested vertical scroll containers, so one wheel notch jumped three
  blocks.** `.modal-card[data-resizable]` brings `overflow: auto`, the modal body added a second one,
  and the table area capped its own height — the same shape as the session list. The card and the body
  now only pass height down (flex column, `overflow: hidden`) and the table area is the single
  scroller. Teeth: `TestEmbeddedWorkTableSingleScrollContainer` (`gui/bridge_test.go`).
- **A new session wore the previous session's permission tier.** The chip and the runtime panel read one
  field — the view snapshot's `Runtime.PermissionTier`/`FullAccess` — so every path that moves the view
  pointer to another session has to recompute it inside the same critical section. Switching sessions did
  (2026-09-17, `TestPermissionTierSwitchMirrorsViewSnapshot`); *entering* one did not. `BeginNewSession`
  reset the plan, the session row and the chat state and left the tier field untouched, so the new session
  displayed the tier of the session the user had just left while the gate itself ran with the new session's
  own tier — and the quiet direction is the dangerous one ("looks manual, is actually full access"). The
  recomputation now has a single definition, `syncViewPermissionTierLocked` (session slot first, process
  default when the session never chose), and the three entry paths — new session, unload-to-draft, failed
  restore fallback — call it; `BeginNewSession` reads the (reusable) draft slot's persisted tier outside the
  lock, exactly as cold start, hot mount and cold restore already do. Teeth:
  `TestBeginNewSessionMirrorsDraftPermissionTier`, `TestBeginNewSessionRestoresPersistedDraftTier`
  (`application/core/session_permission_tier_persist_test.go`).

### Changed
- **Seele moves from the local in-loop `replace` to the released `v0.3.1`.** `go.mod` now requires
  `github.com/RedHuang-0622/Seele v0.3.1` (6a04a7c, `feat(session): 环内历史把手 InLoop`) and the
  2026-09-26 temporary `replace => G:/Program/go/Seele` is gone; `go mod vendor` regenerated the ignored
  vendor tree, so `vendor/modules.txt` pins v0.3.1 with no replace. The handle Seelex already uses
  (`session.InLoopFrom` → `EnginePort.HistoryInLoop/ReplaceHistoryInLoop/SetSystemPromptInLoop`) is the
  released API, so the version bump required no Seelex source change; `AGENTS.md`, the root `README.md`,
  `seelebridge/`, `sessionstore/` and `seelebridge/multimodal/` now cite v0.3.1. Verified with
  `go build ./...`, `go build -tags "gui,desktop,production" ./...` and `go test ./...` (only the
  pre-existing local `e2e` vendor-README gate stays red, and that gate walks gitignored `vendor/`).
- **Compaction thresholds now ship at 95% soft / 98% hard / 80% target instead of 75/90/60.** The code
  default and the checked-in `config/seelex.yaml` carry the same numbers (`seelexctx.DefaultLimits` is the
  single source; `task_context.newContextBudget` no longer keeps a second copy of the fallbacks), and
  `context_target_percent` is a live cap rather than documentation: post-fold retention is capped at
  `target`, so `soft − target` is the headroom the next turn has to consume before folding again. The
  75/90/60 figures survive only where a test pins the *mechanism* it exercises (`controllerTestLimits`,
  `pinMechanismCompactionRatios`) or in point-in-time research notes.
- **Compaction is now readable in three places, each with one job.** ① The status sub-page's
  Overview section holds **only** the compaction stack, as a table: one row per folded frame, newest at
  the top, frontier row flagged 栈顶, older folds stepping down in the stale gray, and the frame body
  read back by `ref` when a row is opened. The English scope sentence that used to sit there is gone —
  the project name, root path and the status table already say both things it claimed, and the card list
  it shared the section with misaligned in a 300px rail. Rows keep carrying the *original* array index in
  `data-compact-open`, so reordering the stack cannot make row 1 open row 2's body. ② The context axis
  marks each compaction frame with a **dashed** vertical tick instead of a solid bar, and the gray step
  encodes recency: the current frontier frame in `--compaction-frame-latest`, every superseded frame in
  `--compaction-frame-stale`. Both tokens alias the neutral ramp (`--text-strong` / `--faint`), so the
  requested inversion in dark mode comes from the two mode bases themselves and no second palette was
  written; the axis cut line and its label use the same latest-frame color. ③ The conversation area
  separates the frontier with two fading dashed rules around a chip, and the chip now states in visible
  text — not only in a tooltip — that everything above the line is still readable by scrolling, and that
  it is simply no longer sent to the model. Browser-checked against the real renderers and `styles.css`
  at rail width in both modes (`_logs/s3c_visual.html`); the first table draft broke Chinese text
  mid-token at 280px, which is why the row is three columns with a two-line body.
- **GUI highlights are a tint of the skin, and the conversation column is a rounded panel.**
  A selected tab or highlighted button is no longer a black block or a black frame: the fill is
  a thin tint of the current skin's primary signal (`--hl-fill: color-mix(in srgb, var(--accent)
  14%, var(--surface))`, ink `--accent-strong`), with no border, no `inset 0 -Npx 0` bottom bar,
  no shadow and no offset. The "rounded corner + black bottom edge" skeleton is gone from the
  whole tab family (conversation sub-tabs, right-column sub-tabs, sheet tabs, terminal tabs,
  schedule pill), and the right-column "paper bookmark" skeuomorph is retired. The conversation
  column itself is now a *rounded panel*: `.workspace` carries an 8px radius (`--r-md`) and the
  shell gradient shows through the four corner arcs while the edges stay flush with the window —
  the same 7–8px paper corner measured on Qoder. In the right column, the context-compaction
  block moved back **inside** the 状态 fold right after 概要, and `repaintCompactions` opens that
  fold while a round is in flight (historical records alone never force it open, so a manual
  collapse is not fought back). The Agent Team panel now states one fact per block: the employee
  library is the only editor for an employee's profile (prompt / permissions / kind), the staff
  rail only edits the current session's roster and speaking order, and its per-row 编辑 button
  (which wrote a second, session-scoped copy of the same profile) is gone.
- **The GUI skin and the light/dark mode are two independent axes now.** The skin used to *be*
  the mode: six whole-palette themes (`qoder-light`, `qoder-dark`, `graphite`, `verdigris`,
  `paper`, `silver`), each pinned to one `data-theme`, so choosing depth meant choosing a
  different skin and no skin could offer both. Now the neutral base (surfaces, text, borders,
  status colours, translucent fills, shadows, ticks) lives in `styles.css` under `:root`
  (light) and `:root[data-theme="dark"]` (dark), while `themes/<skin>.css` carries only brand
  tokens — the primary signal and the ambient gradient — in both depth variants (8 `--skin-*`
  tokens, one `:root` rule). `theme.js` grows two orthogonal actions (`applySkin` → `<link>`,
  `applyMode` → `data-theme`) persisted separately (`localStorage["seelex.skin"]` /
  `"seelex.mode"`); the settings “Appearance” section shows two card rows
  (`#theme-picker` / `#mode-picker`). Five skins × two depths = ten looks, and “add a skin” is
  still one CSS file plus one manifest entry (manifest schema 2: `skins[]` + `modes[]`).
- **Each skin ships its own ambient gradient.** `--shell-gradient` — the equal-luminance,
  purely vertical colour-temperature sweep that makes the shell read as one continuous field
  (Qoder's `#EBEBC6 → #D1DAE2`) — is now a skin token with a light and a dark variant, bridged
  by `styles.css` (`:root` / `:root[data-theme="dark"]`) so each skin's sweep follows the depth.
  The five skins get five distinct sweeps (Qoder yellow→cyan, graphite ivory→steel, verdigris
  green→teal, paper warm→cool paper, silver silver→cool grey). Section 27 applies it: the shell
  (`.app-shell`) carries the gradient, the top bar and side panels go transparent, and the
  centre column stays a pure-white “paper” on top, joined by neutral `--border-hairline` seams.
  The Wails window background moves to `#EBEBC6` (the default light shell's gradient start) so
  the first frame no longer flashes the old fill. Render evidence:
  `docs/design/qoder-skin/tools/verify-skins.py` (headless-Chrome pixel sampling over all ten
  combinations) shows the five light shell-top
  colours are all distinct, while every skin's content-paper colour depends only on depth
  (`#FBFAF6` light / `#1F1F1F` dark) — the two axes really are decoupled.
- **Border temperature decided (P2-1, option A).** `--border` moves from warm `#e6e3da` to
  neutral `#e7e7e4` so warm hairlines stop muddying the cold bottom of the gradient; the new
  `--border-warm: #e6e3da` keeps warmth for the few places that genuinely want it.

### Fixed

- **Long sessions no longer compact once per turn: the turn-boundary judge re-accumulated the whole
  transcript instead of looking past the last fold.** The soft/hard decision compared
  `min(whole transcript, budget) + system + tools + input` against `budget × percent`, while the retained
  window was chosen by summing each event's *recorded* `TokenCount` — two different rulers. Once a session
  was long enough to fill the budget, the compared number sat at or above the whole budget (measured
  frames: `compared 224159` against `budget 158616`), so raising the soft percent from 75 to 95 changed
  nothing and every user turn recorded another fold (13:20:20.96 user message → 13:20:21 frame). The fix
  keeps `TaskExecutionState.ContextRetainedFrom` — the transcript event index already covered by the last
  fold — and makes the judge, the retention window and the assembly all read only `events[retainedFrom:]`;
  `TranscriptTailWindowBy` lets the window be selected with the same counter the judge and the final
  estimate use, so a window trimmed to `target` no longer measures larger than `target` on re-estimate.
  Teeth: `TestContextBudgetDoesNotRecompactWithoutNewContent` (red before the fix: two records with no
  new transcript content), `TestTranscriptTailWindowByUsesInjectedEstimator`, and the existing prefix/
  range/restore suites in `application/core` + `seelexctx`. The running dev GUI still loads its own
  `dist/seelex-gui-dev/config/seelex.yaml`, which has no `limits.context_*` keys — the repo-root
  95/98/80 edit only takes effect once that file (or the rebuilt product) carries it. The fold target is
  no longer dead configuration either: `RetainDecision` now applies `limits.context_target_percent` as a
  hard cap (`TargetTokens`/`TargetApplied`) on top of the `min(token1, ratio × all)` retention rule, so
  "keep more, but leave soft − target of headroom" is one config line rather than a code constant.
- **A fold issued between turns could still freeze every session: `EnginePort.mu` is no longer held
  across a wait on a session lock.** The in-turn self-deadlock was closed by the in-loop handle, but the
  out-of-loop path kept three fuses, all the same shape — take the process-wide `port.mu`, then call into
  a session engine whose `Session.mu` is held for a whole round by someone else:
  `replaceRawHistoryFor`'s non-active branch (`ClearHistory` + per-message `AppendHistory` with no
  in-flight check at all), `ReplaceRawHistory` and the active branch (`replaceActiveHistoryLocked` ran
  even when `engineCalls > 0`, so the "defer the install" guard only deferred half of it — and touching
  that view mid-round is pointless anyway, because the loop overwrites it with its own `rl.history` at
  exit), and `RawHistoryFor` (`engine.History()` inside `port.mu.RLock()`, which also parks every later
  reader once a writer queues). The consequence was never "this call is slow" but "no other session can
  start a turn", since `ChatStreamFor` needs that same lock to increment its own counter.
  The rule is now stated once and enforced everywhere: **no `port.mu` hold may span a possibly-blocking
  `Session.mu` wait**. Under the lock the port only reads and writes its tables and engines nobody else
  can reach yet; a session with a turn in flight gets its fold **registered** in a per-session pending
  registry (previously one slice plus one target id, which also let the legacy `ChatStream` exit install
  another session's fold onto itself) and installed at that session's own turn exit, where the count has
  reached zero while `port.mu` still keeps new turns out. Reads resolve the engine under `RLock` and call
  `History()` outside it, so the authoritative semantics survive and only the caller waits. Two defects
  fell out of the same sweep: the background replace path re-appended the system row after
  `ClearHistory` had deliberately kept one — duplicating the prompt on every background fold — so both
  paths now share `installHistoryInPlace`, and `installSessionEngineLocked` flipped the active alias for
  whichever engine it built, letting a background session's fold switch the active session away.
  Teeth: `engine_port_lockfuse_test.go` drives a real hanging tool round on one session and asserts both
  halves per fuse — the fold returns immediately **and** an unrelated session still runs a turn; with the
  pre-fix shapes restored, those assertions fail at 2s and 10s respectively
  (`_logs/s3b_prefix_write.log`, `_logs/s3b_prefix_read.log`). `internal/adapters/README.md` gained the
  lock-discipline section, and the existing lazy-resume test caught an intermediate version that built two
  engines per replace.
- **`compact_context` called from inside a running turn folded nothing and froze the whole process: it
  now compacts on the spot.** `Session.ChatStream` holds `Session.mu` from entry to exit and dispatches
  tools on that same goroutine, so the tool's landing point started with `engineHistory →
  EnginePort.HistoryFor → engine.History()` — a second acquire of a non-reentrant mutex already held by
  the caller, i.e. a permanent self-deadlock (`TestEngineHistoryFromToolHandlerSelfBlocks` measured it:
  the probe never returned, and cancelling the context did not end the round). Worse, that read held
  `EnginePort.mu` in read mode *while* blocked, and Go's `RWMutex` stops admitting new readers once a
  writer queues — so every other session's `ChatStreamFor`, which needs that same lock to start a turn,
  queued behind it. One model tool call therefore froze history reads, replacements, session start and
  resume across the entire process, and the compaction round taken from the previous slice was never
  released either.
  The fold's history input and output now move to the only legitimate place they can be touched without
  re-locking: the handle the engine injects into the turn's own context once it holds the lock (Seele
  `session.InLoop`, reached through `contract.InLoopEngine` and `context_runtime.loopHistoryChannel`, a
  value that exists for one call only — no counter, no timestamp, nothing that has to *guess* whether
  the engine is running). `Session.mu` is acquired exactly once per turn instead of twice,
  `EnginePort.mu` is not involved at all, so the blast radius shrinks from process to that one session.
  Crucially the fold no longer hands its result to the next load: the out-of-loop path arms
  `PrepareMainSessionHistory` because the engine may be rebuilt before the next turn, but the in-loop
  path is rewriting the history this very turn is reading, and the loop persists it at its own exit
  (`saveToCache → DurableHistory.Save`). The compacted frame is therefore the first message of the next
  provider request **in the same round**, and the receipt carries the real numbers instead of a promise.
  In-flight lower bound: at that point the assistant `tool_calls` is already in history while its result
  is not, so `withInFlightTail` keeps the current round's own tail in the replacement (the engine refuses
  a replacement that would drop it, `ErrInLoopInFlightDropped`, rather than let the soon-appended tool
  message become an orphan). **The compaction strategy did not change**: thresholds, soft/hard lines,
  window size, frame construction, record gates and the six-gate order are untouched, and
  `TestCompactContextInLoopAndOutOfLoopAgree` pins that claim by asserting judgement counts, folded
  ranges (event and message ends), `reason`/`origin` and the written-back provider history are
  field-for-field identical between the two paths on the same history — while requiring the channel
  counters to be non-zero on one side and exactly zero on the other, so "identical" cannot just mean both
  runs silently took the same route. Lock-free paths (idle-session `/compact`, between-turn assembly)
  behave exactly as before, since `inLoop == nil` falls back to the previous accessors.
  Teeth: `internal/adapters/engine_port_inloop_test.go` (immediate effect in the same turn; dropping the
  in-flight tail refused and history untouched; unavailable outside a turn), the new Seele
  `session/inloop_test.go` (handle visibility, generation guard rejecting a handle from a finished turn,
  refusal never mutating history) and `_logs/s3_*.log` for the build/vet/test run.

- **An explicit compaction round and a newly opened turn no longer read and write the same engine
  history concurrently.** Pressing `/compact` in a session with no in-flight turn folds the loaded
  context immediately (see the 2026-09-24 entry), and that fold deliberately writes nothing into
  `ChatState.Running` — faking a running turn would leak "someone is executing this session" into the
  snapshot, the task registry and the stop button. The three honest constraints left one hole: the
  submit path's only busy test is `runtime.ChatState().Running`, so a message typed while the fold was
  in flight opened a turn whose assembly read the engine history, replaced it, and won the race against
  the fold's own `ReplaceHistoryFor` — the user got a compaction record that immediately disappeared
  plus an answer built on the pre-compaction context. `Service` now keeps a per-session
  `compacting` set (same lock, same shape as `restoring`) that `CompactContextNow` claims before
  folding and releases once the receipt is built; `submitConversation` and `submitConversationFor`
  check it after the `Running` test and hand the input to `deferSubmitUntilCompacted`, which waits for
  the settle point and replays the submit **on the same target session**. The run-time input queue is
  deliberately not reused: its promotion point is *turn end*, and an explicit compaction has no turn,
  so a queued message would sit there until the user sent something else.
  `TestSubmitParksWhileCompactionRoundOpen` / `TestCompactionRoundIsAcquiredExclusively` /
  `TestCompactionGateIsScopedToItsSession` pin the three behaviours (parked, serially acquired, scoped
  to one session), and `internal/adapters` grew a real-`Session` probe documenting the neighbouring
  engine-lock fact that in-turn compaction still has to respect (`Session.ChatStream` holds `Session.mu`
  from entry to exit, so history writes issued from a running round's own goroutine never return).

- **Both compaction layers now read one configured source: `limits.context_soft_percent` (and its
  siblings) used to steer only the assembly layer.** `seelexctx.ContextWindowPolicy` computed
  `safety = window/8` and soft/hard/target as 75/90/60 % of budget **in code**, while
  `task_context.newContextBudget` read `context_safety_reserve_divisor` / `context_soft_percent` /
  `context_hard_percent` / `context_target_percent` from `config/seelex.yaml`. Lowering the soft
  line moved the per-turn assembly gate while the per-tool-result controller kept folding at 75 % —
  one name, two sources, which is the "criteria and report disagree" failure this repo has now been
  bitten by twice. `NewContextWindowPolicy` takes the loaded `Limits` (normalised through
  `WithDefaults`, so a zero value falls back to the shipped ratios instead of yielding a 0 threshold
  that would fold every single round), and `policy()` now overrides only the account window and
  output when a `Budget` provider supplies them: rebuilding the policy there was silently dropping
  the configured ratios back to factory defaults. Tool output had the same gap from the other side —
  `seelebridge` built both the `ToolResultProcessor` and the controllers without `MaxToolResultChars`,
  so `limits.max_tool_result_chars` never reached the "is this result oversized" verdict (factory
  60000 always won). `seelexctx/controller_limits_test.go` pins all three facts: changing a ratio
  changes the numbers, a `Budget` override keeps them, an injected limit changes the verdict. Shipped
  defaults are bit-identical to the old constants, so an untouched config behaves exactly as before.
  `config/seelex.yaml` now states what each knob does and which way to turn it, and
  `seelexctx/README.md` gains a “阈值与上限的来源” section naming the injection points; two stale
  comments claiming the tool-result default was 20000 (it is 60000) are corrected.

- **`/compact` on a freshly cold-loaded session folds right away instead of telling you to
  send another message first.** Pressing `/compact` in a session that had just been
  cold-loaded (or just cleared) returned only
  *「已登记：下一条消息组装上下文前立即压缩」*; the user's next question — “I need your
  summary content” — ran after the command had already ended, so the promised fold looked
  like nothing happened. The gate read “no in-flight turn” as “nothing to fold”: the
  transcript and the engine history were both loaded, only the request epoch (a `RequestID`)
  was missing. The 2026-09-23 refusal to *fake* an epoch still holds (a real epoch would leak
  “someone is running this session” into `ChatState.Running` / the task registry / the snapshot
  `RequestID`), so `task_context` now lends the session a **session-level maintenance identity**
  (`session-maintenance:<sessionID>`, `StatusIdle`): `compactSessionContextWithoutEpoch` folds
  the loaded context through the same explicit path (criteria, record, frame body,
  engine-history replacement, per-session persistence), then revokes the identity — it never
  writes `ChatState.Running`, never sets the snapshot `Chat.RequestID` and never creates a
  task-registry entry. A session with genuinely nothing to fold (a new / just-cleared **empty**
  session) keeps the registered semantics, since folding an empty context would only produce an
  empty-range record — booking “did nothing” as “did something”. `ContextCompactionResult`
  gains `NoEpoch` (`no_epoch`, omitempty) so the shared `compactionRecordNote` — used by both
  the command and the tool — says why the fold landed immediately and still carries the frame
  `frame_ref`. Teeth: `TestCompactContextWithoutTaskExecutionCompactsImmediately`,
  `TestCompactWithoutEpochKeepsExecutionFacesClean` (no execution face is left behind and the
  identity is revoked) and `TestCompactCommandWithoutEpochFoldsImmediately`;
  `TestCompactEmptySessionRegistersAndRedeemsOnNextMessage` pins the unchanged empty-session
  register-and-redeem path. See
  [`docs/devlog/2026-09-24-cold-load-compact-immediate.md`](docs/devlog/2026-09-24-cold-load-compact-immediate.md).

- **The governance panel now reports *why* a round did not advance, instead of guessing from a
  wall clock.** `active · Round 0 · peer advisory_pending · governance stalled` was never a
  backend state: `goalCoordinator` stamped `heartbeat_at` on every advance and
  `app.js startGoalStallMonitor` printed `governance stalled` once `floor(now) > heartbeat_at + 10`
  — so an idle goal waiting for the user's next message lit up exactly like an aborted seat
  rotation. The guess existed because the fact had nowhere to go: the ADVISOR round is driven
  synchronously at the end of a turn, `Service.goalAdvanceAfterChat` discarded
  `AdvanceAfterChat`'s error, and `techleader.go`'s already-classified reason
  ("b 已作答但裁决不可用" vs "429/超时 → B4 缺席矩阵") never reached any projection.
  `GoalGovernanceView` therefore drops `heartbeat_at`/`heartbeat_seq` (their only readers were
  the stall heuristic and the `心跳 #N` decoration; no backend consumer ever existed) and gains
  `round_error`, which `AdvanceAfterChat`/`Next` write on failure and clear on the next
  successful advance or a new `Begin`. GUI and TUI render it as 「本轮治理未完成: …」 beside the
  existing 「断环」 banner, and the 1s timer keeps only its in-flight-snapshot duty
  (`startGoalInFlightPoller`), gated on `peer_state`/`in_flight`. Idle now shows nothing — idle
  is not an anomaly. Teeth: `TestGoalCoordinatorRoundErrorVisible` (failure visible, goal still
  active, cleared by a new goal) plus the `RoundError == ""` assertion on the happy path and a
  TUI panel assertion on the new line. See
  [`docs/devlog/2026-09-24-governance-round-error-replaces-heartbeat.md`](docs/devlog/2026-09-24-governance-round-error-replaces-heartbeat.md).

- **A `/compact` between turns now leaves a compaction record, so the receipt no longer
  says "no record this time".** The fold always happened; what was missing was the evidence.
  `task_context._RecordContextCompactionLocked` accepted a compaction only while the task
  execution was `Running` — and pressing `/compact` *after* a turn finished is the most
  natural way to use it. Every such request replaced the engine history with a bounded
  checkpoint frame, persisted it per session, and then produced no record: the receipt read
  `…故本次不留记录`, the status page's 「上下文压缩」 block stayed empty and the trajectory's
  compaction axis rendered nothing, which is exactly what "nothing is wired up" looks like
  from outside. The gate now keys on the record's **origin** (`ContextCompaction.Origin`:
  `auto` / `explicit` / the new `explicit_after_turn`) instead of only on `Running`: "the
  user or the model asked for this compaction right now" is auditable in its own right,
  while the automatic path keeps the old rule (never back-fill a record onto a finished
  turn — that would mislabel the turn as having compacted). The same function had a second
  hole: with no task face in the snapshot at all (cold-restore, then an explicit compact) the
  record lived only in memory, so widening the gate alone would still have shown nothing —
  the face is now rebuilt from the owning session. `CompactFoldedUnrecorded` survives as the
  honest mapping for a refused write (that request's execution face already replaced by a
  newer turn), but the explicit path cannot reach it in normal flow anymore. Teeth:
  `TestCompactManualAfterTurnRecordsExplicitOrigin` (origin + record + snapshot row +
  record-shaped receipt + `frame_ref` in the note),
  `TestCompactAfterTurnSurfacesRecordWithoutTaskFace` (no task face in the snapshot),
  `TestCompactCommandNeverReportsFoldWithoutRecord` (the sentence itself is banned: the
  notice must carry `已压缩上下文：`, `explicit_after_turn` and `帧正文 ref `, and must not
  carry `不留记录`), and `TestAutoCompactionAfterTurnKeepsRecordGate` (the automatic path
  must **still** not record after the turn — the only thing keeping the widened gate from
  being a blanket change).
- **A forked session can read back the compaction frames it inherited.** A session fork
  (`ForkSessionLatest` / `/fork`) prunes the child's tool-result registry to the refs
  reachable before the cut point, and compaction frame bodies
  (`ContextCompactions[].FrameRef`) were not in that set — so every inherited “context
  compaction” entry in the child session failed to open, even though the bytes were still
  in the content store (the read path rejects any ref absent from the child's refs index:
  `jsonRepository.ReadToolResult` returns not-exist). The reachability set now carries
  those frame refs, so it follows the records the fork actually inherits — the code says
  so explicitly, including what it does *not* claim: the rule is “follow the inherited
  records”, not “filter by time”, because compaction records are inherited wholesale
  (a conclusion later than the cut is dropped, the compaction history is kept).
  **Scope is declared in the code**: this is **session fork** only. **Subagent fork**
  (`subagents_dispatch`) lands in `subagent_<hash>/` with no blob directory of its own and
  large tool output refers to the main session's `big_tool_result` (storage design §8.2 /
  T-FK-05/06); that dispatch chain never calls `PrepareFork`, so it never runs
  `truncateForkRecord` and has no per-ref pruning step at all — changing subagent
  inheritance means changing the storage side (`sessionstore/fork_store.go`), not
  `application/core/session_runtime/fork.go`. Teeth:
  `TestForkSessionKeepsCompactionFrameRefReachable` (the inherited frame ref is present
  **and** the post-cut `result:later` is still pruned), plus the registry assertion in
  `TestPrepareForkTruncatesToRequestBoundary`.
- **The cold-start session row no longer disappears from the session tree after you
  switch away.** The assembly root allocated an early draft session ID at cold start
  (`service_assembler.go`) but never stored it in the process-singleton draft slot
  (`service.draft`), so the `Snapshot()` draft-row injection — gated on
  `service.draft != nil` — never fired for the “startup is a draft” session. That row
  was therefore shown only by the frontend's “current session fallback row”
  (`app.js renderSessions` unshifts the active session when it is absent from the
  catalog); as soon as the view switched to another session the fallback moved with it
  and the initial session had no source left. The cold-start path now records the same
  `draftSlot` that `BeginNewSession`/`resetViewToDraftAfterRestoreFailure` do, which also
  restores the other slot-keyed invariants for that session (idempotent `BeginNewSession`
  reuses the same ID instead of minting a new one, and the explicit-submit materialize
  path recognises it). Teeth: `TestColdStartDraftSlotIsRetainedAcrossSwitch` (red before
  the fix); `TestResidentLimitEvictsLeastRecentlyUsedIdle` now excludes the draft slot
  row, which is a separate data layer from the resident catalog.
- **`task.changed` increments carry the owning session key, so “this session only” no
  longer drops the row that just changed.** Increments come only from the live task
  registry, whose records carry no `SessionID`; the full-table path
  (`seelebridge taskSnapshotAll`) stamps `currentTaskSessionID`, but the single-row
  increment left it empty. The frontend replaces the whole row by `task_id`
  (`protocol.js`), so a row that had its key was overwritten by a keyless copy and then
  vanished under the session filter — exactly the reported “running subagent rows can't
  be found with the current-session filter”, since every subagent status transition emits
  an increment. `publishTaskChanged` now fills the key from the same attribution source as
  the full projection when the record has none. The frontend filter also treats an empty
  owner as the current view session in one shared predicate
  (`work-table.js rowBelongsToViewSession`, used by the filter, its counts and the “sent”
  axis) so a keyless legacy payload can never make a row disappear. Teeth:
  `TestTaskChangedIncrementCarriesOwningSession`, plus the frontend
  `session filter treats rows without an owning key as the view session` (both red
  before the fix).
- **Work-table refreshes are trailing-coalesced instead of re-rendering once per
  event.** `runtime.changed` / `worktable.changed` / `task.changed` each rebuilt the whole
  work table synchronously (batch tabs re-sorted, changed rows `replaceWith`-ed, new rows
  inserted with a scroll jump), so a task burst looked like the panel “kept jumping”.
  `app.js` now merges those three kinds over a ~120 ms trailing window and re-renders once
  with the latest snapshot (latest-wins; the render is a pure function of the snapshot, so
  dropped intermediate frames lose no information). Message/tool/interaction/team events
  stay immediate, and the applied-sequence watermark is untouched. Teeth: covered by the
  existing frontend suite (`node --test dist/*.test.mjs`, 433 pass), which pins the
  per-kind dispatch strings the buffering wraps.
- **`/compact` (and the `compact_context` tool) no longer refuse to compact, and the
  refusal notice no longer contradicts itself.** The explicit path still required
  `rawTokens ≥ soft threshold` even though it is the *user's* explicit request; worse,
  when the fold *did* happen but the compaction record was refused (the gate only let
  records through while the task execution was `Running` — the after-turn case is dealt
  with in the `explicit_after_turn` entry above), the
  caller saw `below_threshold` and the notice printed `state.TokenAudit.EstimatedPromptTokens`
  — the **assembled** request size, not the quantity the gate compared — producing
  sentences like “当前上下文估算 129409 tokens，未达压缩阈值 118962”. Now: the explicit path
  folds unconditionally (`forceCompact` is a third fold criterion next to soft/hard
  threshold — a cold-loaded session with loaded material now folds immediately through a
  session-level maintenance identity, see the entry above), the decision facts
  (`ComparedTokens` / `AssembledTokens` / both thresholds) travel back in
  `CompactResult`, and the notice says what actually happened: compacted+recorded,
  folded-but-refused-a-record or scheduled. A session that is genuinely **empty**
  (just cold-loaded with no messages / just cleared) is registered and honoured on the
  next context assembly (`ScheduleForceCompact`), so the compaction lands in the very
  next message. Teeth: `TestCompactManualFoldsBelowThreshold` turns red when the explicit
  path is put back behind the soft threshold;
  `TestCompactCommandNeverReportsFoldWithoutRecord` keeps the after-turn behaviour pinned.
- **The `/compact` notice no longer prints a record-shaped sentence when no record
  exists.** `CompactFoldedUnrecorded` sets `Compacted` (the fold really happened) but
  deliberately leaves `Reason` and `MessagesBefore` unset, and the command only checked
  `Compacted` — so a fold whose record was suppressed printed
  `已压缩上下文：v3（），压缩前 0 条消息 / 估算 32295 tokens`: an empty reason and
  "0 messages before" for a compaction that had just folded the transcript, with the
  outcome's own `Note` (which says the fold happened and why no record was written)
  thrown away. The command now emits the record line only when `Recorded` is true and
  otherwise returns the outcome's `Note` — the same wording the `compact_context` tool
  already used. Teeth: `TestCompactCommandNeverReportsFoldWithoutRecord` — in the final
  shape of this batch the explicit path always gets its record, so the test pins both halves
  (the notice is record-shaped **and** the `不留记录` wording can never come back); the
  `Note` fallback still carries the automatic path's refused-record case.
- **The `/compact` record line now reports the folded range, not an engine-history
  count.** `MessagesBefore` is `len(engineHistory(sessionID))` at assembly time — engine
  messages (system rows included), legitimately **0** for a cold-loaded/routed session —
  so the same sentence could print `压缩前 0 条消息` for a compaction that had just folded
  `message-1..message-103`, and `压缩前 2 条消息` when the only engine rows were system
  prompts. The record already carries the exact boundaries (`message_from/to`,
  `event_from/to`), so `compactionRangeLabel` renders them —
  `已压缩上下文：v3（context_budget），被压区间 消息 message-1..message-103 / 事件 1..6，估算 4863 tokens`;
  an empty range is skipped rather than back-filled with a count. `messages_before` stays
  in the record/JSON as diagnostic metadata and is now documented as such in
  `application/model/state.go`. Teeth: `TestCompactCommandNoticeReportsFoldedRange`
  (reprinting the old `压缩前 %d 条消息` shape turns it red) plus the table-driven
  `TestCompactionRangeLabel`.
- **The agent-facing skill catalog told the model to use the wrong input prefix.** The
  passive `## Available Skills` hint read “ask the user to send `#<name>`”, but `#` has
  been the *plugin* sigil since the 2026-09-17 one-sigil-one-meaning change (`$` recalls a
  skill) — the hint was never updated, so the model kept teaching users a prefix that
  switches plugins. The hint now takes the sigil from the core sigil table
  (`prompt_layer.Deps.SkillSigil` ← `core.SigilSkill`), the shipped
  `plugins/default/plugin.md` / `README.md` say `$plan` instead of `#plan`, the
  `manual_smoke_test.go` smoke submits `$goal`/`$plan`, and two guards keep it that way:
  `TestRenderSkillCatalogHintUsesInjectedSigil` (unit) plus
  `TestPluginDocsDoNotUsePluginSigilForSkills` (plugin docs must not use `#<skill>`; it
  fails on the historical `#plan` text).
- **`/help` and the unknown-command path no longer dead-end.** The `/` palette is the
  “full entry” and lists **tools** next to commands and skills, but the submit path only
  executes commands and skills — picking `/compact_context` produced a bare “未知命令”.
  `unknownCommandNotice` now names the tool case (“it is a model-side tool, it cannot be
  executed from the input box”) and points at the matching command (`/compact`), and
  performs a near-miss search (prefix/contains/edit-distance ≤ 2) for typos like
  `/comapct`; `/help` documents the same contract.
- `durable_queue_wire_test.go` was never assigned to a core README volume, so
  `scripts/gen_core_readme_index.py` had been failing (and the per-volume index silently
  stale) since it was added. It is mapped to the `input` volume and the index is refreshed.

### Added

- **A compression round now reports its gates while it runs.** New session-routed event kind
  `compaction.progress` (`application/core/context_runtime/compaction_progress.go`): a
  **begin frame** (`phase=begin`, `index=0`, `gate=judge`) followed by one frame per gate in
  the authoritative order `judge → assemble → replace → frame → store → record`, then exactly
  one terminal (`done` / `failed`, `reached=n/6`). Each frame carries `elapsed_ms` = the
  wall clock of **the segment that just ended** (begin carries none), so the frontend can sum
  the frames for a total and still see which gate was slow. The GUI right column draws it as
  a bar on the existing plan-board track (`.plan-board-progress`, `role="progressbar"`) plus a
  per-gate duration checklist; the round is transient — `revision=0`, never enters the
  snapshot, is deliberately **not** in the 120 ms buffered-incremental set (coalescing would
  drop gates), and the bar's whole lifetime is one round (kept 2.5 s after `done`, 6 s after
  `failed`). Why the begin frame exists: the explicit path's first gate is the round's long
  wait (two whole-request token estimates), so without it the panel is blank for the entire
  expensive phase and then shows a finished record. The automatic path gets **no** begin
  frame on purpose — whether to fold *is* the outcome of that estimate, so announcing intent
  early would lie in the rounds that do not fold; "no fold, no progress" stays true.
  Measured today on this machine over 30 rounds of `TestExplicitCompactGateTimeline`
  (4×160 KB fixture): judge **31–64 ms** (median 40), assemble 6–18 ms (median 11), replace
  ≤1 ms, frame 0 ms in 29 of 30 (one 54 ms scheduling outlier), store and record 0 ms in all
  30; the whole `CompactContextNow` window is 40–121 ms. Those ranges are *not* a property of
  the code: the same fixture on the same machine read judge 26 ms under `-count=1` and
  31–64 ms under `-count=30` minutes apart, and an earlier sample read 46–90 ms. The numbers
  are load; the contract is the **shape** — one begin frame, six gates in order, per-segment
  durations that together fit inside the round. Teeth:
  `TestExplicitCompactEmitsOrderedProgressGates` (six gates in order, one terminal),
  `TestExplicitCompactGateTimeline` (the summed per-segment timings must fit inside the round
  window; re-run PROBE today: not advancing the timing base — i.e. reporting cumulatives — is
  red in 3 of 3 rounds at 913–2049 ms against a 138–299 ms window, and the same test goes red
  if a second emitter mixes into the round, which breaks the gate sequence),
  `assertBeginFrame` (begin is first, `index=0`, version 0 = "not yet determined", never
  invents a duration), `TestAutoCompactionEmitsProgressGates` (automatic path has no begin
  frame), `TestNoProgressEventsWithoutFold`, `TestCompactProgressTerminatesOnAssemblyError`
  (a mid-round error must still close the bar — half a progress bar is worse than none),
  `TestFrontendGateLabelsMatchBackendOrder` (the JS label table is pinned to the Go gate
  list, across languages), `TestBridgeRelaysCompactionProgressToRenderer` (the GUI relay does
  not swallow it) and the frontend suite (`a begin frame opens a round with nothing counted
  and nothing timed`, `a new round never inherits the previous round's checklist`,
  `the begin frame never becomes a checklist row of its own`,
  `durations below a millisecond say so instead of claiming zero`,
  `dispatches compaction.progress with its payload to the view`). Not done here: the TUI does
  not consume this event yet.
- **A compaction record now carries a readable frame body.** `ContextCompaction` gained
  `frame_ref` / `frame_bytes` / `frame_tokens`: the bounded checkpoint frame written at the
  moment of the fold goes into the session content store through the same tool-result
  channel, and the record keeps only the reference — the snapshot never grows a copy of the
  body. The status page's 「上下文压缩」 entries and the trajectory axis detail both gained a
  查看帧正文 / 收起帧正文 toggle that pages the body back through
  `Bridge.ToolResultContent` (`app.js` reads 12 000 bytes at a time, reusing the trajectory
  detail container and its pagination component instead of a second one). Records written
  before this change have no ref, so their entry simply renders no toggle. Teeth:
  `TestCompactionFrameBodyIsReadableByRef` (the ref in the record reads back the frame,
  including the `origin:` line and a matching `TotalBytes`),
  `TestCompactionFrameBodyReportsFoldedRangeAndInjection` and
  `TestCompactionFrameBodyAdmitsMissingEvidence` (the body states what it does not have
  instead of inventing it), plus `renders compaction records with range, origin and a frame
  entry` and `axis detail renders compaction range, origin and read-back entry`.
- **Computer use can now see which panels scroll, and the wheel reports where it landed.**
  `computer_scroll` could only push `WHEEL_DELTA` at a coordinate, so the model had no way to
  tell *which* panel would move or whether there was more context off-screen. Two additions close
  that gap. A new read-only `computer_scroll_targets` tool enumerates the scrollable panels of a
  window through **UI Automation** (`ScrollPattern`): readable name, control type, class,
  rectangle, center point, and per-axis scroll position/viewport ratio with explicit
  `at_start`/`at_end` flags — so "is there anything below?" is answered before scrolling.
  `computer_scroll` now accepts `window` (focus + target that window's largest vertically
  scrollable panel), splits the delta into per-notch `SendInput` wheel events (large jumps are
  silently clamped by Chromium/Electron hosts), and reads the panel position **before and after**
  scrolling so the result distinguishes "scrolled" from "already at the end" (a failed read-back
  is reported as `unavailable: ["scroll_panel"]` instead of being invented). The UI Automation
  client is hand-written COM (`uia_windows.go`, slots pinned to the Windows SDK
  `UIAutomationClient.h`), read-only, bounded (node budget + depth + timeout) and apartment-safe
  (MTA per query on a locked OS thread). Because Chromium materialises its accessibility tree
  lazily, the query falls back to a bounded raw-view walk whenever `FindAll` fails to surface a
  panel covering ≥20% of the window (VS Code's fast path returns only Monaco list rows), and
  merges both batches; sub-panel-sized elements (<≈64×64 px) are dropped so virtualised list
  rows do not flood the list. Verified on a real desktop against Edge, Qoder, VS Code and the
  Seelex GUI window, including a wheel round-trip on Qoder's message list (100.439% → 97.251%
  with `delta=+120`, exactly back with `delta=-120`). The same capability ships on the MCP face
  as `scroll_targets`.

- **Uncommitted message tails are now recovered at session load, and the user can see
  it.** The storage layer already had the explicit probe/restore/discard entry points for
  the `seq_draft` tail (`sessionstore/pending_tail.go` → Router → `SessionPort`), but the
  application side had **no caller**: recovery was a port capability, not a behaviour. Cold
  load now runs `probe → decide → restore|discard` **before** the record/history/transcript
  reads (visibility is gated by the publish point, so recovering first is what makes the
  restored rows land in this same load) and reports the outcome as a visible `system` row:
  `recoverable` publishes and says how many rows came back (with the publish-point move),
  `gap` only reports — nothing is published or cleaned (red line 3). A session whose turn is
  still running is not touched at all, so load can never fight the in-flight writer over the
  draft tail. New optional capability `session_runtime.SessionPendingTailPort` + pure DTO
  `dto.PendingMessageTailReport` (the adapter maps, so no layer below the adapter leaks
  storage types). Tests: `application/core/session_pending_tail_test.go`.
- **C1/H3 cost breakdown probe and write-side "no whole-shard decode" commit path.**
  `-tags lockprobe ./sessionstore -run TestProbeCommitCostBreakdown` splits a commit into
  its phases and runs an in-run before/after A/B. Measured on 1500 rows × 8 KB (last shard
  834 KB): **full head rewrite is 1.3–1.6 ms** (so the checklist's premise that "head is
  rewritten in full on every commit" is the dominant cost is **wrong**), whole-shard
  **read + JSON decode is 15–27 ms**, whole-shard sha256 2.5–3.3 ms, append + `Sync`
  1.2–1.5 ms; head size is linear in shard count (826 B @1 → 19.8 KB @80, ≈247 B/shard).
  Commits were paying that whole-shard decode **twice** (reap and the shard writer). The
  writer now takes the tail shard's row count/range from the head index when it can be
  trusted (`shardInfo.Bytes` + byte count match + newline terminator + index end == publish
  point) and computes the digest incrementally from the bytes it already read; otherwise it
  falls back to the old whole-shard read, so the only failure mode is "slower". A/B:
  whole-shard decodes per commit **3 → 1** (100-row commits; 2 → 0 for single-row commits),
  commit median **96.6 ms → 88.0 ms**.

### Added

- **The four items the prefix-chain design left open are implemented, with instrumentation
  points, and the three gates (live smoke / `-race` / pprof lock contention) are green.**
  `docs/arch/context-prefix-chain.md` described them under 《待落地（目标设计）》; the design
  came first and the code matched it, so that section is now 《已落地与已决定不改》 with the
  implementation site, the **instrumentation site** and the verification for each item.

  - **Protection floor (`limits.context_retain_floor_percent`, default 0 = unconfigured).**
    The retained prefix was `min(token1, token2)` clamped only to `[1, all_context]`: a small
    `window.retain_tokens` (or a small `window.ratio`) could squeeze the protected window down
    to a single unit, and the failure mode was "the model forgot". The decision is now
    `retained = clamp(min(token1, token2), floor, token1)` with
    `floor = max(latest complete protocol unit, percent × budget)`
    (`seelexctx.RetainedContextTokensWithFloor` / `RetainFloorTokens`). The invalid combination
    `floor > retain_tokens` is an **error**, not a silent `min`: `main.initRuntime` validates it
    right after the Runtime exists (account window known, budget derived by the same formula the
    compaction criteria use) and refuses to start; out-of-range percentage knobs
    (`context_soft/hard/target/single_item/retain_floor_percent`) are rejected by
    `seelexctx.LoadLimits` instead of silently falling back to the default.
  - **Frame-summary carry cap (`limits.context_frame_carry_tokens`, default 1024).** Local
    folding merged the previous frame's Chapter 2 body verbatim, and **that body had no length
    limit at all** — yet it is the only frame content that enters the model context and the
    cache prefix, so the stack top grew with every frame. The merge now goes through
    `seelexctx.CarryPreviousChapter2` (shared by the controller, the DAG and the vacuum-gap
    path): within the cap the body is carried verbatim, beyond it the body degrades to an
    **anchor** (`segment_id` + request range + one-line summary + why the body is gone), with
    `search_history` / `read_compressed_turn` for detail.
  - **Chunked replay chain.** `seelexctx.ChunkReplayMessages` splits the overflow region on
    **protocol-unit boundaries** (a tool chain is never cut; a single unit over budget gets its
    own chunk) and `SummarizeChunkPlan` replays chunk by chunk, forwarding each chunk's summary
    into the next chunk's instruction tail (no change to the summarizer contract). The chunk
    budget comes from `CompactionDAGOptions.ReplayInputTokens`; the chunked path is started only
    when the overflow region cannot be sent in one request, and any chunk failing exits the whole
    chain so the caller falls back to the deterministic local fold.
  - **Four-zone layout made explicit.** `application/core/context_runtime/layout.go` defines
    `ContextLayout` / `ContextZone` (① `stable_prefix` ② `folded` ③ `protected_window`
    ④ `tail` ⑤ `current_input`, each with tokens, message count and source). Criteria and report
    read **the same** layout, sampled once per assembly, so the numbers the user sees and the
    numbers the fold was decided on cannot drift apart. Zone classification uses facts of the
    messages themselves (role + prefix markers), never positional inference; what this layer
    cannot see (the project/memory/compact stack blocks rendered downstream by the framework
    assembler) is documented as a lower bound on ① rather than papered over.

  **Instrumentation sites:** the judge gate now reports
  `all= budget= cap= ratio= floor= retained= floor_applied=` (with `floor_applied` true only
  when the floor actually raised the result); the assemble gate reports the five zone token
  counts; the compaction frame body (readable by `result_ref`) gained a
  `## Context zones (四区)` block carrying the zones, their sources, the criteria and the retain
  decision. The carry decision lands in `CompactFrame.Evidence` as
  `frame-carry:{kept|anchor}:<carried>/<limit>` and flips `anchor_source=degraded` when it
  degrades; a chunked replay lands as `replay-chunked:<n>` (nothing is written when the replay
  was not chunked, so the report never carries an "1 chunk" non-fact).

  **Verification:** `seelexctx/{window_floor,frame_carry,replay_chunk,contention_gate}_test.go`,
  `application/core/context_runtime/layout_test.go`, `application/core/context_retain_floor_test.go`
  (the floor raises the protected window from 1 to 4 settled rounds end-to-end; the frame body
  carries the zones), the live smoke `TestPrefixChainRetainFloorLiveSmoke` (real provider:
  baseline `retained=1361 floor=0` → floored `retained=16476 floor=16476`, `floor_applied`
  flips, zones and gate details observed on the wire), `go test -race` across
  `seelexctx/... application/core/... application/event/... seelebridge/... .`, and
  `TestPrefixChainLockContentionGate` (pprof mutex/block: the changed pure functions record
  **zero** user-level lock contention; in the shared-compact-stack arm every contention sample
  blocks at the pre-existing `memoryCompactStack` locks, never at a changed symbol; profile text
  dumped to `tmp/lock-contention-gate/`). The one `-race` failure seen —
  `TestWorkspaceSwitchConcurrentWithBackgroundPersist` — reproduces **2/8 on the pre-change
  baseline** (Windows `TempDir` cleanup racing a background persist) and is unrelated; the gate
  runs with `-skip` for it.

### Changed
- **`-tags redprobe ./sessionstore` is green again: the failure was a runtime failure of a
  retired probe, not a build failure.** `TestProbeStackStatusUpdateUnpublishedInvisible`
  pinned "an unpublished status change must stay invisible after a cold reload", which
  assumed `active.jsonl` was an append-type channel gated by a stamp. That reading was
  withdrawn by D12 / the §2.0 channel-type table (whole-replacement: the file has no
  "appended but unpublished" state at all), so the probe was pinning a withdrawn contract
  and had been red since; the checklist already claimed it had been "converted to the T-STK-13
  semantic assertion", which it had not. The probe is retired with its provenance recorded
  and the semantics stay covered by the existing `TestStackChannelActiveWholeReplacement`
  (T-STK-13, `channel_semantics_test.go`).
- `snapshotFailingSessions` (A1's durable-queue test double) now embeds
  `*queueRecordingSessions` instead of by value: `go vet ./...` flagged the by-value mutex
  it copied into every method.

### Removed

- **Retracted the composer "unsent-input draft", which had conflated the input box
  with a session identity.** An unmaterialized "draft session" that only held the
  composer's unsent text used to appear as a session row while typing, persist that
  text through a lifecycle draft channel, and be restored into the view on startup.
  The product meaning of a draft is instead an **unfinished session**: a dispatched
  task that was interrupted (shutdown / exhausted quota) and must be resumable after
  restart or retry. Removed `SaveComposerDraft` (core + `Bridge`), `composer_draft.go`
  (persist/restore/clear, `DraftCandidates`), the GUI draft row and
  `draft-lifecycle.js`, the sessionstore/adapters lifecycle draft API
  (`SaveComposerDraftWorkspace` / `LoadComposerDraftWorkspace` / `setComposerDraft` /
  `lifecycleDraft`), and the feature's tests and devlogs. `SessionRecord.Composer`,
  `SessionState.Composer` and `model.ComposerDraft` stay as inert fields for on-disk
  compatibility. The `draft_<nanos>_<seq>` early allocation for a new session is
  unchanged and is the subject of the follow-up "draft = unfinished session" design
  (see `docs/devlog/2026-09-22-draft-semantics-retraction.md`).
- **The user no longer holds a seat in the team speaking ring.** `order_roles` still
  carries `user` (it is the chat's opening and closing turn, and `resolveOrderRoles`
  requires it), but the ring a session runs on is now `order_roles − user`: a teammate's
  "next speaker" can never point at the human, and the user speaks only through the
  queue promotion at the end of a react loop (`application/core/chat.go`). The old
  three-state "user seat" (`queued` / `member` / `absent`, derived from `order_policy`)
  was removed because all three states assumed user occupied a ring slot — that is
  exactly what made "next speaker" resolve to the human. Removed
  `dto.TeamSchedule.UserSeat` and `dto.UserSeatQueued/Member/Absent`,
  `agentteam.UserSeatPolicy` (`UserSeatPolicyFor`, `SetUserSeat`,
  `RuntimeOptions.UserSeat`), `Runtime.NoteUserQueued`, `Service.NoteTeamUserQueued`,
  `noteTeamUserSeat` and their call sites, plus the GUI "user 席位" chip and the TUI
  schedule line (see `docs/devlog/2026-09-22-agentteam-ring-excludes-user.md`).
- **Tools are no longer offered by the `/` panel, which now lists only what the input box
  can submit.** The palette used to append model-side tools next to commands and skills, so
  a user could pick `compact_context` from a menu whose entire purpose is "type this and
  run it" and get an unknown-command error. A capability gets a `/name` entry only once it
  is registered as a command; otherwise it is a tool, visible to the model and callable by
  the model behind the permission gate, and it stays out of both suggestions and routing
  (`/` never had a tool branch). Removed `SuggestionKindTool`, `Service.toolSuggestions()`
  and the `toolAliases` fold-in table, dropped the tool-only `Executable` marker from the
  `Suggestion` DTO, and re-ranked the sort so commands and skills lead. Discovery is
  unaffected: the unknown-command notice still names `compact_context` as a model-side tool
  and points at its command counterpart `/compact`, and `/help` says the same. Teeth:
  `TestSuggestionsExcludeModelSideTools` pins both sides (the tool names are absent **and**
  `/compact` is present), so deleting tools from the panel cannot silently delete the only
  way to find the compaction entry.

### Added

- **The resource explorer now has a workspace-changes pane, so uncommitted work is
  visible without leaving the workbench.** The pane lists staged / unstaged /
  untracked / conflicted entries (status letter, path, rename original path, staged
  marker, plus a `branch · staged x · unstaged y · untracked z` summary) from
  `Bridge.WorkspaceChanges`, and it is read-only metadata: no diff, no patch, no file
  content ever leaves the backend. Backend
  `workspace.GitChanges(root, limit)` runs a fixed argv
  (`git --no-optional-locks -C <root> status --porcelain=v1 -b -z -uall -- .`, 8s
  timeout) — `-z` because the default porcelain output C-escapes non-ASCII paths
  (`\344\270...`), which the renderer would have to unescape, while `-z` returns them
  verbatim and emits a rename as "new path NUL old path"; `-- .` because
  `-C <subdir> status` otherwise reports changes outside the bound workspace. Two
  differences are settled once in the workspace layer instead of in each consumer:
  paths are rebased from the **repository root** to the **workspace root**
  (`rev-parse --show-toplevel`, siblings dropped and counted), and the visibility
  boundary is the same one ListTree/ReadFile already enforce (sensitive names such as
  `accounts.yaml` / `*.local.yaml` are hidden and counted in `Result.Filtered`, which
  the pane states explicitly rather than dropping silently). Directory noise is left to
  git's own `.gitignore` on purpose — reusing `ignoreDirNames` (`node_modules`/`dist`/…)
  would also hide genuinely tracked `dist/` changes. `Total` and the four counters
  cover all post-filter entries including the ones `limit` cut, so the header describes
  the workspace rather than the rendered rows. The porcelain XY is classified exactly
  once (`dto.Change*`, staged side wins), and a non-git directory returns
  `Result.Error` with the git message instead of a Go error.
  Regression: `workspace/gitchanges_test.go` (15 cases incl. real-git integration:
  modify/stage/delete/`git mv`/untracked/Chinese names, subdirectory root rebasing,
  sensitive-name filtering, limit truncation, non-git `Result.Error`),
  `application/core/workspace_tree_usecase_test.go`,
  `gui/bridge_test.go`, `gui/frontend/dist/workspace-changes.test.mjs` (7 cases).
  Recorded on 2026-09-20 in `docs/devlog/2026-09-20-workspace-changes-pane.md`;
  contract documented in `docs/gui/modules/right-sidebar.md` and `workspace/README.md`.

- **The resource explorer's three code panes became three sibling sub-pages, each with its
  own scroll container and a refresh button.** Work tree / commit log / workspace changes no
  longer stack vertically: one embedded tab strip (`role="tablist"`) shows a single sub-page
  at a time, the active page and order persist in `seelex.right.explorer.v1` (the old
  `seelex.right.codePanes` order is migrated once, then removed), and every sub-page head
  carries a refresh button — re-activating the explorer sub-page or clicking its tab again
  re-reads the data as well. The refresh itself is an atomic capability
  (`gui/frontend/dist/explorer-refresh.js`): single-flight (a trigger while a refresh is in
  flight reuses the same promise) plus generation/root-stamped commits, so a stale response
  can never mix old and new rows across the three panes, and a failed refresh keeps the
  previous data and only reports. Page semantics (order/active/dirty storage) are pure
  functions in `explorer-pages.js`; `app.js` only renders what they return. Recorded in
  `docs/devlog/2026-09-22-explorer-subpages-refresh.md`.
- **A session's unsent input is now part of the page it belongs to.** The conversation page
  renders the established messages plus one trailing unsent-draft row (`chat:draft`,
  `kind="draft"`, `is-draft`, `data-draft`/`data-unsent`) whenever the current page still
  holds text that was never submitted. Previously that text only existed in the composer, so
  a draft session (which has no messages yet) opened as an empty page and the unsent half of
  the page context was invisible after a switch or a restart. The rule set lives in
  `gui/frontend/dist/draft-lifecycle.js` (`draftLifecycleFromSnapshot`, `draftLifecycle`,
  `composerDraftRows`, `draftRoundEvent`) and is wired once in `app.js`: append on edit,
  `submit` with the `clearSubmittedText` remainder, `materialize` when a round settles,
  `cancel` when the user stops it. The row is a projection: it never writes back to the
  composer. Boundary: a persisted draft is still not restored into the page when the app
  boots with an existing session (`initialDraft=false`), so the new headless smoke records
  that state instead of asserting it. Verified end-to-end by
  `composer_draft_live_smoke_test.go` (`-tags draftsmoke`): the unsent draft never reaches
  the provider, adjacent wire requests stay prefix-identical with the draft in play, history
  survives a restart, and a cancelled round's settled history survives both the cancel and
  the restart.
- **Agent Team role sessions show unsynchronised role drafts in their own block instead of
  folding them into the record table's `is-own` cells.** `renderRoleDraftBlock` lists
  `draft_rows` after the published rows, keyed by round/unit, each row carrying `is-draft`
  plus an "未同步" chip and `data-draft-round/-unit/-kind` credentials; the record table marks
  the matching column head and cell as draft (`.role-record-draft-head`,
  `.role-record-cell.is-draft`). The end of a round is the only place drafts become published
  messages (`SyncRoleDraft` in `sessionstore/role_session.go`: sort → idempotent replay check
  → atomic head+floor publish → delete the draft file), so a cancelled round keeps its rows
  as drafts and the frontend only renders that authoritative projection. Regression tests:
  `gui/frontend/dist/agent-team-view.test.mjs`,
  `application/core/goal_team_recorder_test.go`, `sessionstore/role_session_test.go`.

### Changed
- **The vacuum-region boundary is now reported by the tail-window selector instead of being
  re-derived by the coverer.** `seelexctx.GapCoverageOptions` used to receive `TailEvents` and
  compute the uncovered range as `len(CompleteEventUnits(all)) - len(CompleteEventUnits(tail)) - 1`
  — two separate unit spaces, which the code itself flagged as possibly "slightly misaligned" and
  which therefore needed a conservative clamp plus a post-hoc "skip when the new frame does not
  advance coverage" dedup. `selectEventTailWindow` now returns the index of the first selected
  unit **in the full stream's unit space**, `sessionstore.GapCoverer` carries that index instead of
  the tail events, and `CoverHistoryGap` computes `[top.To+1, tailStartUnit-1]` directly. The clamp
  and the dedup are gone: `gapStart > gapEnd` now provably covers the repeat case, and
  `TestCoverHistoryGapRestoresCoverageContiguity` asserts the invariant itself (after coverage the
  stack top must abut the window, `top.To == tailStartUnit-1`). Because both indices now arrive
  from outside the function, the unit-space contract is checked up front: a `tail_start_unit`
  outside `[0, unit count]` or a stack top `To < -1` returns an error instead of reaching the
  slice expression — the deleted clamp was what used to keep that second case from panicking on a
  corrupted state blob. `TestCoverHistoryGapRejectsInputsOutsideUnitSpace` covers both the rejected
  values and the still-valid boundary values (`tailStartUnit == unit count`, `To == -1`). `application/core` reads the same
  source for its cold-restore read width — the transcript tail cap is `window.min_rounds` instead
  of a second literal `4`. The wire assembly path still passes its own `3`: that number has no
  documented rationale, so it was left alone rather than guessed at. Covered by
  `seelexctx/gap_test.go` and `sessionstore/durable_history_test.go`; full suite green on
  `go test ./... -count=1` (67 packages, 0 failures) and `go build -tags "gui,desktop,production" ./...`.

- **Reading a session's history no longer blocks the writer, and a concurrent publish can no
  longer make a read fail.** `readRows` / `readTailRowsForSelection` used to hold `messageMu`
  across the whole decode, so the lock profile showed 66% of the lock delays as *writers waiting
  for readers* (one full history read made a commit wait 91.7 ms against a 30 ms budget, baseline
  63.7 ms). The read path now takes a single **lock-free head snapshot** and decodes **outside**
  the lock (`storeEngine.withPublishedHead`): the snapshot is taken once, decode runs against it,
  and a decode that fails because a concurrently cleaned shard vanished under it is retried once
  with a fresh snapshot (coordinates unchanged means real corruption and is reported as-is).
  `readRowsLocked` stays for write-side callers (LRU delete, compaction, fork pre-read) and
  `verifyMessage` keeps the exclusive lock, because its judgement is exactly "head and shards
  frozen at the same instant" (sharing a lock-free snapshot with a concurrent cleanup would
  report healthy deletions as corruption). Visibility is snapshot-consistent (MVCC-style stale
  read); rows above the snapshot's `last_seq` stay invisible, so the draft tail can never leak.
  Teeth: putting the decode back inside the lock turns `TestMessageReadDecodeOutsideWriterLock`
  red (10 s timeout, the commit never finishes) and `TestCommitNotBlockedByFullHistoryRead` red
  (extra wait 72.6 ms against the 30 ms budget).
- **Windows readers of published files now open them with `FILE_SHARE_DELETE`.** Go's
  `os.ReadFile`/`os.OpenFile` always use `share=READ|WRITE` without `DELETE`, which stayed
  invisible while reads shared `messageMu` with the writer: heads are published by an atomic
  rename (`writeAtomic`), and shards are deleted by LRU eviction / reap / compaction rewrite.
  Once the read path became lock-free, `go test ./...` caught the reader losing that race — the
  root package's `TestStorageConcurrentSessionLockProfile` failed inside `LoadEventTail` with
  `metadata/message.json: The process cannot access the file because it is being used by another
  process` (`ERROR_SHARING_VIOLATION`), while the same test passes on the parent commit.
  Measured on one file over 4 s: 141 of 5248 default-mode reads failed while a writer looped
  temp+rename, and two `O_RDWR` readers made 2077 of 2192 eviction deletes fail — with the share
  bit, 0 of 9130 reads failed and every delete succeeded. `openSharedRead` / `readSharedFile`
  (`sessionstore/file_shared_read_windows.go`, `..._other.go`) are wired into the five lock-free
  read sites (`readModuleHeadFileRaw` for every module head, `readHeadEnvelopeLenient`,
  `readMetaFromDir` for directory enumeration, `readMessageRowsFileAt`, `scanShardUserInputs`),
  keeping the `*fs.PathError` shape so `errors.Is(err, fs.ErrNotExist)` is unchanged. Renaming
  over a target still requires that no handle is open (`ERROR_ACCESS_DENIED`), so `writeAtomic`'s
  backoff stays; this batch only removes the reader-side failure and the reader blocking deletes.

### Fixed

- **LRU prefix eviction could delete the shard it had just published, silently emptying a
  session's history.** Small shards are named after the surviving row range, so evicting 1..20
  out of 30 rows rewrites the survivors as `message_21_30.jsonl` — the same name as the old last
  shard, which the cleanup loop then removed by name. A missing shard reads as "no rows" (the LRU
  tolerance in `readMessageRowsFileAt`), so `head.TotalRows` said 10 while the reader saw 0, with
  no error anywhere. The cleanup now skips files published in the same pass;
  `TestRetentionPrefixEvictionKeepsRewrittenShard` pins the three judgements (every shard in
  `head.Shards` exists, visible rows equal `head.TotalRows`, `verifyMessage` passes) and turns red
  with `head 引用的分片不存在: message_21_30.jsonl` as soon as the guard is dropped.
- **A session can no longer self-lock while injecting a TL/ADVISOR directive at a
  tool-iteration boundary.** The `OnIterationComplete` hook runs synchronously
  inside `session.Session.ChatStream`, which holds the framework session mutex for
  the whole stream, and `GoalIterationCompleted` used to drain the pending TL
  directives and append them to the engine history right there — `AppendHistory`
  takes that same mutex, so the goroutine blocked on itself. The round never
  finished: the session stayed "running" forever, a message queued while it ran
  was never promoted and never sent, and the task could not be cancelled or
  closed either (cancellation only cancels the context; the goroutine was stuck on
  a mutex). Triggering shape: a goal/Agent-Team session whose queued input is
  promoted into the next round — the promotion path goes straight to `runChat`
  and skips `startChatFor`. The boundary hook now only registers
  `turn_completed`, and the trusted injection happens at the documented safe
  point ("before the next ChatStream") for every round, promoted rounds included
  (`injectGoalDirectivesForStart` from `runChat` as well). The visible replay of
  the verdict (assistant row with `role_name=tl`) is unchanged, as is the timing
  of the trusted injection. `contract.ChatEngine.AppendHistory`'s comment now
  states the real rule (never call it from loop callbacks). Regression:
  `application/core/goal_directive_session_lock_test.go` (Seele v0.3.0 lock
  discipline stub + hard timeout + goroutine dump); see
  `docs/devlog/2026-09-23-iteration-hook-session-lock-reentry.md`.

- **A session's draft input is no longer invisible in the session tree, and materialising it
  no longer leaves a ghost draft behind.** `SaveComposerDraft` wrote the record and the
  in-memory unit but never registered the draft slot, while the "a draft row is always
  `draft`" rule only applied to slot rows — so the very session the user was typing in was
  rendered as `idle`. The first non-empty draft now registers the slot, which is the same
  criterion the record uses (`Status=draft` only while the text is non-empty).
  `clearComposerDraft` also converges on **residue** instead of the single project key it
  happens to remember: rebinding a draft to another workspace (`BindWorkspace` after
  `BeginNewSession`) used to leave a `Status=draft` record under the old project, and
  `DraftCandidates` — which enumerates every project — then offered it as a restore
  candidate after a restart, handing an already-materialised session back to the page as a
  draft with stale text. Covered by `TestComposerDraftSessionRowVisible` and
  `TestComposerWorkspaceRebindConvergesOnMaterialize`. Real-API sessions restore smoke
  (`-tags manualsmoke2`) and the prefix smoke (`-tags manualsmoke`, 9 requests / every
  adjacent pair prefix-identical / 92.5–96.8% prompt-cache hit) were re-run green.

- **A provider request can no longer carry a `tool` message that no assistant
  declared, so the session loop survives the 400 instead of dying on it.** The
  observed failure (twice, on two different account roles):
  `session loop 15: seelebridge: stream with account "agent-1": ChatClient
  stream: HTTP 400: {"error":{"message":"Messages with role 'tool' must be a
  response to a preceding message with 'tool_calls'"}}` — a provider validates
  that **every `tool` message immediately follows the assistant message that
  declares its `tool_call_id`**, not that the history merely contains a pair.
  Three shapes violate it: an orphan result (no assistant ever declared it), a
  misordered result (a `user` message between declaration and result), and a
  duplicate result. The framework-side twin of the pairing repair
  (`seelexctx.repairInterruptedToolChains`) only *added* placeholders for
  missing results — it never dropped orphans nor moved misordered ones — while
  the application-side twin
  (`context_runtime.RepairInterruptedToolChains`) had done both since the
  2026-09-17 measurement, and neither request-assembly exit
  (`seelexctx.NewAssembler` for main sessions, `node.ScopeAssembler` for
  subagent sessions — the latter bypasses the former entirely) sanitised
  `WorkingHistory` at all. The window projection keeps non-unit messages on
  purpose (audit R3: an orphan `tool` row stays inside the window), so an
  orphan can land at the *head* of the projected history and go out verbatim.
  Now: `seelexctx.repairToolPairing` performs the full protocol repair (drop
  orphans/duplicates, move misordered results back next to their declaration,
  placeholder completion on the `ReplaceHistory` path only), both exits call
  the exported `seelexctx.SanitizeProviderToolProtocol` (drop/move only — never
  synthesise a placeholder, since a request may be assembled while a tool call
  is still in flight), and a rejected wire is classified as `invalid_history`
  so the bounded-checkpoint recovery runs instead of killing the loop.
  Regression: `seelexctx/wire_protocol_safety_test.go` (four protocol cases
  plus the projection-chain reproduction),
  `seelebridge/node/coordinator_tool_protocol_test.go`,
  `application/core/history_safety_test.go`
  (`TestToolProtocolRejectionsAreHistoryFailures`). Legal histories are left
  byte-identical (projection == sent bytes; prefix-cache safety).
  See `docs/devlog/2026-09-20-wire-tool-protocol-orphan-400.md`.

- **A running session no longer derails an idle session's composer submit.** Two
  independent mechanisms, both exposed once the renderer pins every plain submit
  to an explicit session ID (`gui/frontend/dist/composer-input.js`
  `composerSubmitPlan` → `SubmitToSession`):
  1. `SubmitToSession` treated an **unmaterialized draft** as "target not loaded"
     and recovered it through `ActivateSession` → cold restore of the
     `Status=draft` record. The whole materialization path
     (`materializeDraftSession`: engine bundle by early-assigned SID, project
     binding, title, composer cleanup) was skipped, so a brand-new session
     opened with a "已恢复会话: draft_…" restore marker, the draft slot stayed
     armed, and the already-sent text survived in the draft record — reappearing
     in the input box after a restart. While another session ran, the same submit
     additionally flipped the view into a `restoring` shell and parked on the load
     completion point. `SubmitToSession` now runs a draft gate
     (`session_draft.go` `materializeDraftForSubmit`) before the loaded check; a
     draft that is no longer the viewed session fails explicitly
     (`ErrDraftNotInView`) instead of being routed into some other session.
  2. `BeginNewSession` read and cleared the engine through the **process-level
     active alias** (`Engine.History()` / `Engine.ClearHistory()`). That alias
     names whichever session was activated last — possibly one whose framework
     `Session` lock `ChatStream` holds for the entire turn — so one click on
     "new session" queued behind that turn *while holding the view transition
     key* (the only key while `PerSessionExecution` is false: every resume,
     unload and ambient submit waits on it), and then wiped the running
     session's working history. Both accesses now route per session
     (`engineHistoryFor`, new `clearEngineHistoryFor`).
  Regression: `application/core/session_running_idle_submit_test.go`
  (`TestSubmitToSessionMaterializesDraftWhileOtherSessionRuns`,
  `TestSubmitToSessionMaterializesIdleDraft`,
  `TestBeginNewSessionDoesNotSerializeBehindRunningSession`).
  3. The **input box content was not scoped to a session**: text left unsent in a
     running session's composer stayed in the box when the user switched to an
     idle session, and the next Enter submitted it to that idle session
     (`composerSubmitPlan` only honours the current view session). The same
     global dirty flag made `shouldRestoreDraft` refuse the idle session's own
     draft text, so the box kept showing the other session's words. Composer
     content is now scoped per session (`gui/frontend/dist/composer-input.js`
     `composerViewSwitch`, LRU-bounded stash of unsent text) and the render pass
     aligns content and dirty state with the view session *before* the draft
     restore. Regression: `gui/frontend/dist/composer-input.test.mjs`,
     `application/core/session_running_idle_submit_test.go`
     (`TestIdleSessionSubmitWhileOtherRunningLandsInViewSession`).

- **The retained context window is one rule everywhere, and the compacted
  range is recorded, not derived.** The compaction retained prefix was a
  hard-coded share of the budget (`TargetAfterCompaction` = 60%) and the cold
  restore tail reused the same number with a fixed unit cap, so the configured
  `window.retain_tokens` / `window.ratio` knobs had no effect on either. Both
  now go through one implementation
  (`seelexctx.WindowConfig.RetainedContextTokens`), `min(token1, token2)`:
  `token1 = window.retain_tokens` (unset → the account context window),
  `token2 = window.ratio × all_context`; everything outside the retained prefix
  is folded by `compact_context` (raw turns stay in session storage and are
  readable by reference). Request assembly passes the assembled full context as
  `all_context`; the read tail (cold restore of transcript / history) happens
  before any request exists, so it uses the account context window — a session
  below its ceiling is not truncated by the ratio window, since restoring
  rebuilds existing history instead of making a new compaction decision
  (`core.RetainedReadTailBudget`, `session_runtime.Deps.TranscriptTailBudget`).
  `window.force_compact_tokens` adds the hard side: `all_context` at or above it
  forces autonomous compaction and bypasses the progress-epoch throttle.
  Compaction records now carry the compacted range as **recorded** data
  (`message_from/message_to`, `event_from/event_to` on the application side;
  `CompactFrame.From/To` taken from the compacted units' own ordinals in the
  framework DAG), so no consumer re-derives the boundary from unit counts.
  Regression: `application/core/context_window_rule_test.go`
  (`TestCompactRetainedPrefixIsMinOfTwoWindows`,
  `TestCompactHardThresholdForcesCompression`,
  `TestCompactHardThresholdBypassesEpochThrottle`,
  `TestCompactContextHandlerReportsRecordedRange`,
  `TestReadTailBudgetFollowsRetainedWindowRule`),
  `seelexctx/window_retain_test.go`.

- **Wire assembly now consumes the §5.2 soft budget, so "the soft threshold
  triggers compaction" actually fires.** `Settings.WireBudgetTokens` /
  `WireSoftRatio` / `WireTargetRatio` were resolved by `wireBudget()` but read
  nowhere outside tests, and the assembler hard-coded a single
  `Budget = 200_000`: the trigger condition was isolated, so the reader only
  ever collapsed at 100% of the budget, never at the configured 75% soft
  threshold. `storageSettings.applyWireBudget` now turns the request's absolute
  budget into the soft threshold (falling back to the configured value when no
  budget is given), and `assembleWireWorkspace` / `assembleRoleWire` inject it;
  the hard-coded default is demoted to a last-resort constant
  (`defaultWireBudgetTokens`). Behavior change: restored engine history and role
  wire now stop at `wire_soft_ratio` of the requested budget and set
  `need_compact`, instead of filling the whole request budget. Regression:
  `sessionstore/wire_soft_budget_test.go`
  (`TestApplyWireBudgetDerivesSoftThreshold`, `TestWireAssemblyStopsAtSoftThreshold`).

- **Work table content is a project/global ledger, not session-granular.** The
  work table aggregates `plan` / `todo` / `task` / `subagent` rows across
  sessions: switching (or starting) a session must not drop rows produced in
  another session. `RuntimePort.TaskSnapshot()` (the `worktable` projection
  source) now merges the live registry (current session) with every session
  scope partition, de-duplicated by cross-session identity (idempotent `Key`
  first, row ID only as fallback — auto row IDs are process-unique, see the next
  item). Session-scoped reads stay on `TaskSnapshotFor(sessionID)`, which now
  serves exactly two consumers: per-session persistence (`SessionRecord.Tasks`)
  and the request-tail trace block (a session must not read another session's
  active tasks into its context). Regression:
  `seelebridge/worktable_global_scope_test.go`
  (`TestWorkTableGlobalScopeRepro`, `TestWorkTableGlobalReadKeepsSessionReadScoped`).
  Behavior change: `/new` (`BeginNewSession`) no longer wipes the ledger — it
  only moves the current-session pointer
  (`TestBeginNewSessionKeepsGlobalWorkTable`, formerly
  `TestBeginNewSessionClearsWorkTable`).

- **Auto work-table row IDs are allocated process-wide and never reused.**
  `task:<n>` came from a per-registry counter and session scope partitions used
  `task:<len(records)+1>`, so two sessions producing key-less rows received the
  same ID: the ledger's ID-keyed merge silently dropped one row, and a session
  switch / disk restore could re-issue an ID that was already occupied — the
  registry is keyed by ID, so the new row **overwrote** the restored one. The
  auto-increment source now lives in `seelebridge/task` (`NextAutoID`, shared by
  the live registry and every session scope partition), `ObserveAutoID` raises
  the water mark when records are loaded/restored so external numbers are never
  re-issued, and `nextFreeIDLocked` additionally skips IDs already present
  (`TaskRegistryState.nextID` is gone). Regression:
  `seelebridge/worktable_ledger_identity_test.go`
  (`TestWorkTableLedgerRowIDsUniqueAcrossSessions`,
  `TestWorkTableLedgerNeverReusesRestoredRowID`) and
  `seelebridge/task/auto_id_test.go`
  (`TestRegistryAutoIDsNeverReuseRestoredIDs`).

### Known issues

- Work-table `todo:<n>` row IDs encode an allocator number, not the todolist
  index, while the GUI three-state write-back parses the number as an index
  (`parseWorkItemID` → `SetTodoStatus(index)`). The number now comes from the
  same process-wide counter as `task:` rows, so it is unrelated to the list
  position: one prior task allocation plus a two-item list yields `todo:2` /
  `todo:3`, and toggling the first row (`todo:2`) resolves index 2 → out of
  range. The `application/core` cases go
  through `fakeRuntime`, whose `todo:<index>` IDs happen to line up, which is why
  this has not surfaced. Fixing it means addressing the write-back by row ID
  (auto IDs are now process-unique, so they are addressable) and routing it to
  the owning session's scope instead of mutating the current session's list.
  Recorded on 2026-09-19 in
  `docs/devlog/2026-09-19-worktable-global-scope.md` §7.5; not fixed in this
  batch (separate surface: GUI contract + fakes).

- **The D1 main-session tail budget never actually derives its round count.**
  `seelebridge/runtime_context.go` `windowTailBudget` fills only
  `ProviderContextInfo.ContextTokens`, so `AvgRoundTokens` / `ReservedTokens`
  are absent and `seelexctx.WindowRounds` always takes its "inputs unavailable"
  fallback: the durable-history read width is `window.rounds` when explicitly
  configured, otherwise `window.min_rounds` — the clamp formula never runs on
  this path, while `config/seelex.yaml` presented it as where the number comes
  from. This batch only corrects the wording (docs/config comments, plus the
  unreachable `rounds = 4` fallback now references
  `DefaultWindowConfig().MinRounds` instead of duplicating the default). Two
  consequences: `window.retain_tokens` has no effect on this path, so a Run not
  preceded by application context assembly would carry only `min_rounds`
  verbatim units plus summaries; and subagent sessions attach
  `DurableHistory` without a tail budget (full load), role-turn sessions attach
  none. Static reading finds no such un-assembled entry point in the main chat
  flow — every assembly arms the one-shot `PrepareNextLoad` handoff, deferred
  install included — so wiring the derivation inputs is not required yet, but
  proving "never runs" needs runtime evidence. Recorded on 2026-09-20 in
  `docs/devlog/2026-09-20-retained-window-and-read-tail.md` §6.

## [v0.1.0] - 2026-09-18

### Added

- **Session permission tiers for the main agent: the binary `full_access` toggle
  becomes an ordered tier table `manual / edit / auto / full`, selectable per
  session and rendered as a list in the runtime panel.** A tier is a **declarative
  overlay on the root subject's rule table** (`seelebridge/tools/permission_tiers.go`
  `ApplyTier`): it only **removes `ask` rules** (edit drops `write_file`/`edit_file`
  asks; auto additionally drops `bash` asks), never adds an allow and never touches
  a `deny` — so `rm -rf /`, `dd if=* of=*`, `mkfs*` stay hard-blocked in every tier.
  The gate pre-builds one checker per tier (`PermissionGate.rebuildLocked`) and
  picks the checker by **subject class + session tier** (`gate`): root reads its
  session's tier table, `sub`/`emp_*` always read the base table. The `full`-tier
  short-circuit in `Enforce` is **tightened from `class != sub` to `class == root`**,
  so `full` no longer silently auto-approves employee over-reach (requirement 3):
  employees still elevate through the existing approval panel, subagents still
  cannot route out-of-grant tools. Tier state is per session (`SessionUnit` slot +
  per-session gate resolution); the process default comes from `-permission`
  (`manual|edit|auto|full`, legacy `full_access` → `full`). `SetFullAccess*` is kept
  as a compatibility shell (`true ⇔ full`, `false ⇔ manual`). Catalog is delivered by
  the backend (`RuntimeState.PermissionTiers`); the composer chip stays at the old
  "full access" position and now shows the current tier, with the authoritative list
  in the runtime panel. Evidence:
  `seelebridge/tools/permission_tiers_test.go` (`TestTierDecisionMatrix`,
  `TestTierDoesNotBypassEmployeeBoundary`, `TestTierDoesNotBypassSubagentBoundary`,
  `TestTierSessionIsolation`), `application/core/session_permission_tier_test.go`,
  `gui/bridge_test.go:TestBridgeForwardsPermissionTier`.
- **Role-turn execution body: agent roles now really run a bounded,
  tool-holding turn on their own session, under their own permission subject**
  (`seelebridge.RunRoleTurn`, implementing the new `contract.RoleTurnPort`).
  Until now only `tl`'s ADVISOR review round existed (`RolesWithExecutor` =
  `user`/`main`/`tl`): every other registered role could get a role session and
  a member-list row but nothing ever drove it to produce a turn, so the
  "per-role interception" chain delivered by the same-day permission work had
  no load-bearing surface. The body now:
  (1) opens the role's session (own framework `Session`, node-level context
  components so compaction never writes into the main session's stack) **and,
  in the same action, assigns that employee's permissions** into the single
  account table as the `emp_<role>` subject (non-assignable policies — inherit
  / `full` / unknown — write nothing, so "inherit" really inherits);
  (2) binds the role session's tool path root to the main session's project
  root;
  (3) puts the employee subject into the turn ctx **by construction**
  (`tools.WithEmployeeSubject`), so gating and tool-face narrowing hold even
  when the role-session → policy reverse index is cold; and
  (4) runs one bounded round (`roleTurnMaxLoops = 12`) with the registered
  employee prompt (or a minimal role frame). Wired through
  `Dependencies.RoleTurn` → `goalCoordinatorDeps.RoleTurnFor`, so the goal
  loop's `agent` seats execute; without the port, agent roles still take no
  governance seat (pilot shape, nothing pretends to work). The round's work
  text reaches the seat via ctx; `ReleaseRoleSessions` drops the derived
  engines at shutdown. Evidence:
  `seelebridge/runtime_role_turn_test.go` (8 cases: role-session identity,
  assign-on-open, tool-face narrowing for `readonly` vs `readwrite`, engine
  reuse, error propagation, inherited policy writes nothing, release/rebuild),
  `application/core/role_turn_test.go` (dict ↔ request field parity, round text
  through ctx, explicit input wins, nil runner without the port). Known gaps at
  that point: the real-API smoke and the computer-use live round are the *next*
  task (this change makes them possible; their acceptance here uses a fake engine);
  the ADVISOR round still held **no** tools at that commit (read-only tools landed
  later the same day — see the ADVISOR entry below); `Progress` is the
  conservative "non-empty conclusion" proxy, not a goal-advancement metric.
- **The ADVISOR review round now holds read-only tools, so a verdict can be
  grounded in evidence instead of plausibility** (`f43f635`). The evaluator's
  round runs on its own session coordinate (`advisor:<main session>`), keeps its
  context isolated from the executor (that isolation is why the review is worth
  anything), and is granted the read-only tool face only
  (`dto.ToolPolicyReadonly`: `read_file`/`grep_search`/`glob` + result/plan
  readers) — it can inspect the tree and the diff, and deliberately **cannot**
  run `bash` (that is the `rw` group), so "run the tests yourself" is still not
  in reach and remains a designed-later step. Evidence:
  `git show --stat f43f635`; the read-only face is asserted in
  `seelebridge/runtime_goal_tl.go` (`ToolsPolicy: dto.ToolPolicyReadonly`) plus
  the permission decision tests that pin `ro`-only visibility for that subject.
- **The main-session permission tier now survives a restart.** Selecting a tier
  is "this session's permission setting", so it is persisted per session instead
  of living only in the in-memory `SessionUnit` slot. The storage target matters:
  the v8/S20 layout **retired the record channel** (Open supports `BackendJSON`
  only → `jsonRepository` → `LayoutV8()` is always true; `SaveRecordRaw` writes
  through only `status`/`title` and `LoadRecordRaw` returns a *derived*
  `(version/id/status/updated_at/conversation)` payload), so a new
  `SessionRecord` field would silently drop. The tier therefore rides the
  **session-level settings** channel: `sessionstore.SessionDisplayMeta` gains
  `PermissionTier` and a dedicated `SetPermissionTier`/`PermissionTier` pair,
  exposed to the application as the new optional `session.SessionSettingPort`
  (`internal/adapters.SessionPort` implements it). Writes go through
  `Service.SetPermissionTier` **before** the in-memory change (a failed write
  reports an error and leaves the tier untouched); reads happen on cold start,
  hot attach and cold load, and land in the unit slot + per-session gate +
  per-session approval auto-approval. Display-meta writes are now a
  field-merge (unpinning no longer wipes the tier). Evidence:
  `application/core/session_permission_tier_persist_test.go`
  (`TestPermissionTierSurvivesSessionReload`,
  `TestPermissionTierReloadKeepsManualChoice`,
  `TestPermissionTierWithoutSettingPortStaysInMemory`,
  `TestPermissionTierSettingPortErrorSurfaces`),
  `sessionstore/session_meta_test.go:TestSessionMetaStorePermissionTierIsolation`,
  `internal/adapters/session_setting_ports_test.go:TestSessionPermissionTierRoundTrip`.
- **Runtime tier switching is now reachable from the CLI/TUI: `/permission`
  `<manual|edit|auto|full>`.** `main.go`'s composition comment had claimed
  "runtime switching by GUI/CLI per session" since the tier work, but the command
  registry only had `/effort`, so headless/TUI hosts had no way to change tiers.
  The command shares the single `Service.SetPermissionTier` path with the GUI
  chip/list and the headless `SetPermissionTier` RPC (write-side validation,
  per-session landing, persistence), echoes the current tier plus the
  backend-supplied catalog when called without arguments, and deliberately has
  **no running guard** — switching while a turn runs is exactly how a user
  allows or tightens the pending approval (unlike `/effort`). Evidence:
  `application/core/permission_command_test.go`
  (`TestPermissionCommandRegisteredInHelp`,
  `TestPermissionCommandWithoutArgsShowsCurrentAndCatalog`,
  `TestPermissionCommandSwitchesTier`),
  `gui/headless_permission_test.go:TestHeadlessSetPermissionTierDispatch`.
- **Bottom terminal panel (VS Code style): a local PTY terminal docked in the
  middle column, with multi-session tabs, collapse and drag-resize.** New
  backend package `gui/terminal` owns the PTY lifecycle (one `go-pty` session
  per terminal: Windows ConPTY, unix `creack/pty`), exposing
  `Bridge.TerminalOpen/TerminalWrite/TerminalResize/TerminalClose/TerminalList`
  and a dedicated `seelex:terminal` event (`output` with base64 bytes — PTY read
  boundaries can split multibyte runes — and `exit` with the exit code). The
  panel lives at the bottom of `.workspace`, remembers its layout
  (`seelex.terminal.v1`: open/collapsed/height, height clamped to `[120px,
  72vh]`), and is driven by `` Ctrl+` `` (toggle), `` Ctrl+Shift+` `` (new) and
  the topbar terminal button; tabs auto-number duplicate shells and mark exited
  ones. Rendering is xterm.js 5.3.0 + `@xterm/addon-fit` 0.10.0, vendored
  offline under `gui/frontend/dist/vendor/xterm/` (MIT, versions/licences
  registered). The terminal is **user-facing only**: it is not part of the agent
  tool surface, the snapshot or the headless control plane, and its cwd comes
  from the backend's current workspace (never from the renderer). Terminal
  convergence is order-critical: wait for the child, close the PTY handle, drain
  output, then emit `exit` (ConPTY does not close the output pipe when the child
  exits; unix returns EIO on read). `Close` is `sync.Once`-guarded — a second
  `ClosePseudoConsole` on a recycled HPCON killed the desktop process outright in
  testing. The explorer subpage's file-detail drawer gains the mirrored
  「收起详情，让出内容页」 control: it folds into a 28px rail so the work tree +
  commit log own the subpage, mutually exclusive with the existing
  hide-panes mode. Its header is now the multi-file chip strip itself — the
  redundant 「文件详情 · <path> · <size>」 title/meta line is gone (a chip is the
  file identity) and the action buttons sit flush right. Evidence: `gui/terminal/terminal_test.go`
  (`TestManagerEmitsBase64OutputThenExit`,
  `TestManagerKeepsCreationOrderAndRejectsUnknownSession`,
  `TestManagerWritesInputAndKillsOnClose`,
  `TestManagerRejectsOpenWithoutHandlerAndOverLimit`,
  `TestManagerShellFailureIsReported`, `TestManagerRealShellRoundTrip`),
  `gui/frontend/dist/terminal-panel.test.mjs`,
  `gui/frontend/dist/terminal-panel-controller.test.mjs`.

### Fixed

- **The provider no longer rejects a turn as `Messages with role 'tool' must be
  a response to a preceding message with 'tool_calls'` (HTTP 400).** The engine
  history that is projected into a provider request could contain a tool result
  that was not adjacent to the assistant message declaring that call — e.g.
  `assistant(tool_calls c1) → user → tool(c1)` — because the durable
  reconstruction reads each record on its own. `context_runtime`'s repair pass
  only *filled missing* results; it documented "result exists later ⇒ leave the
  order alone" (`TestRepairInterruptedToolChainsSkipsWhenResultExistsLater`),
  and that shape is exactly what the provider refuses. The repair now normalises
  the projection instead: a result that exists elsewhere is moved back to sit
  immediately after its declaration (`TestRepairInterruptedToolChainsReorders
  ResultBackToDeclaration`), a duplicate result for the same call id and a tool
  row with **no** declaring assistant message are dropped from the projection
  (`TestRepairInterruptedToolChainsDropsOrphanResult`), and a tuple that has both
  an in-place result and a late-arriving one keeps the placeholder *after* the
  in-place result so the result block stays contiguous. The rule is asserted by
  `looksLikeProviderValidToolPairs`, a local encoding of the provider's own
  ordering rule, so "repaired but still invalid" fails in tests instead of in
  production. Scope: only the working-history projection is rewritten
  (`EnginePort.replaceRawHistoryFor` → `prepareHistory`); the durable message
  rows are untouched, so nothing is lost from the record — a dropped orphan is
  re-derived (and re-dropped) on the next cold load.

- **A crashed dev GUI no longer blocks the next launch.** The JSON data root takes
  a single-writer lock (`<root>/lock.owner`); a clean exit releases it
  (`jsonRepository.Close` → `releaseDataRootLock`), but a crash or force-kill
  leaves the file behind. With the previous default (`lock_auto_recover` unset =
  `false`) the next `Open` treated that residue as a refusal to start and exited
  with `session storage: stale data root lock found (set
  session_storage.lock.auto_recover=true to take over)` — the user-visible effect
  was "the GUI won't open again until someone deletes the lock file".
  `config/seelex.yaml` now sets `lock_auto_recover: true` (with `config/seelex.yaml`
  kept in sync in the dev baseline), so a lock whose owner process is gone and
  whose heartbeat is older than `lock.stale_after_seconds` (default 300) is taken
  over on the next start. The single-writer invariant is unchanged: takeover still
  requires **both** staleness conditions, so a live process holding the same data
  root continues to get an immediate error. Evidence:
  `sessionstore/data_root_lock_test.go:TestJSONDataRootCrashedGUIResidualLockRecovered`
  (reproduces the residue → refuses under the conservative setting → takes over
  under the new one → releases on clean close), with the counterpart
  `TestJSONDataRootLockForeignProcessRejected` pinning the live-holder refusal.
  The Windows liveness probe this relied on was still wrong and is fixed below.

- **The dev GUI opens again after a force-kill: the Windows process-liveness probe
  now asks the kernel, not `OpenProcess`.** Follow-up of the bullet above. On Windows
  a process object whose process has already terminated but whose handle is still
  referenced by someone else can still be opened — the PID stays reserved — so
  `os.FindProcess` + `Release` reported the dead dev GUI as a live lock holder. The
  data root lock was therefore never judged stale (no matter how long you waited),
  and the next launch died during storage init with `session storage: data root is
  locked by another process` before any window appeared (`-H windowsgui` means no
  console output either, so the symptom is just "the GUI won't open"). Liveness is
  now `OpenProcess(SYNCHRONIZE|PROCESS_QUERY_LIMITED_INFORMATION)` +
  `WaitForSingleObject(handle, 0)`: only `WAIT_TIMEOUT` counts as alive, while
  `WAIT_OBJECT_0` (terminated) counts as gone even if the handle/PID is still around;
  an access-denied holder is treated as alive, matching the unix `EPERM` rule.
  Evidence: `sessionstore/data_root_lock_windows_test.go:TestJSONDataRootTerminatedProcessLockIsStale`
  (spawns a child, lets it exit while keeping its handle, and pins `processAlive ==
  false` plus stale-then-takeover `Open` semantics). Docs:
  `sessionstore/README.md` §并发、存储、安全.

- **A malformed ADVISOR verdict is no longer reported as "b absent (429/timeout)",
  and the verdict text is read leniently.** The 2026-09-16 GUI smoke run (a fresh
  `dist/stage-gui` build, goal `g-1`) shows the goal loop classifying a
  *content-complete* `verdict_done` as B4 absence: `goal_propose_finish` returned
  `outcome=escalate_human` with `goal TL 输出非 JSON: invalid character 'å' after
  object key:value pair` (`dist/stage-gui/.seelex/sessions-json/.../message_1_7.jsonl`,
  seq 13) — `'å'` is `0xE5`, the first byte of the Chinese character that followed a
  **prematurely closed string**: the verdict's `content` carried unescaped inner
  quotes. The user-facing closure note therefore said the goal was "still active"
  while the same run closed it `completed`. Two changes:
  - `seelebridge.parseGoalDirective` (and `parseRolePromptOptimization`) now read
    the first **balanced** JSON object with a syntax-only repair pass — unescaped
    inner quotes, raw control bytes, invalid escapes — never touching field
    semantics (`seelebridge/json_object.go`; table-driven tests include the
    incident's exact byte shape that reproduced `invalid character 'å'`).
  - `gate.ProposeFinish` and `Supervisor.runRoundLocked` now separate
    **`ErrBadDirective` (b answered, verdict unusable)** from **absence
    (429/timeout)**: both still keep the goal `active` (the safe default — an
    unusable verdict never closes a goal), but the message says which one happened
    instead of labelling a parse failure as a rate limit.
- **The ADVISOR verdict now reaches the visible chat in the turn that produced
  it, instead of one user turn later.** The governance round (ADVISOR) runs at
  the *end* of a turn (`goalAdvanceAfterChat`), but its b→a directive stayed in
  the `TechLeaderMailbox` until the **next** `Submit`: only then did
  `injectGoalDirectivesForStart` drain it into the trusted injection zone, and
  only at that turn's tail did `injectGoalDirectivesFor` replay it as a visible
  row. A user (or the team-work live probe) therefore never saw the verdict after
  submitting — the probe's bounded wait could not succeed by construction
  (`_tmp/teamwork-computer-live.log`: `FAIL (911.47s)`, "等待 ADVISOR 裁决超时
  （15m0s）"). A new end-of-turn step
  (`Service.publishPendingGoalDirectivesFor`) publishes the directives the
  governance round just produced, **without consuming them** (new
  non-destructive `TechLeaderMailbox.PeekDirectives`): the trusted injection
  still happens, with unchanged timing and semantics, at the next
  `ChatStream`. Replies are deduplicated per `corr`
  (`goalCoordinator.DirectivePublished`/`MarkDirectivePublished`), so the regular
  replay at the next turn's tail does not write a second row. The visible row is
  unchanged in shape (`assistant` + `role_name=tl`) and now also carries the
  machine-readable class `kind=tl_directive` (`MessageOrigin.Kind` →
  `model.Message.Kind`, constant `goaldomain.DirectiveRowKind`, shared with the
  role-draft row). The probe's evidence 3 was aligned with the fix: it reads the
  visible verdict row (kind + role) and takes the verdict `kind` from the
  ADVISOR's raw round output (`role.snapshot(tl)` `tl_directive` row JSON), and
  the 15-minute wait (a structural false-negative guard) is gone. Evidence:
  `application/core/goal_directive_visible_immediately_test.go:TestAdvisorVerdictVisibleInProducingTurn`
  (red → green: 0 rows without the wiring),
  `application/core/goal/techleader_test.go:TestMailboxPeekDoesNotConsume`,
  `application/core/visible_role_attribution_test.go`; see
  `docs/devlog/2026-09-16-advisor-verdict-visible-immediately.md`.

- **Scratch Go files under the git-ignored `tmp/` no longer break the repository
  gates.** `tmp/final/*.go` mixed two packages (`dto` + `contract`), so
  `go build ./...`, `go build -tags ...`, `go vet ./...` and `go test ./...` all
  exited non-zero while `git status` stayed clean (the directory is ignored). The
  scratch archive was renamed to `_tmp/` (the Go tool ignores `_`-prefixed
  directories when expanding `./...`, while explicit paths such as
  `go test ./_tmp/goal-tl-live-smoke` keep working; nothing was deleted). The one
  scratch file that `gofmt -l .` flagged was reformatted. Evidence: all six
  AGENTS §5 commands green (see `docs/devlog/2026-09-17-*.md`).

- **Employee (role-session) escalation now reaches the existing approval panel.**
  A role whose `tools_policy` is inherit (`""`) already inherits the host's full
  tool face, and every call is already decided per-call by the framework `Gate`
  (bit/group routing + rules) — but the approval request was routed to the
  *role session id* (`goal-a2a-pm` / `advisor:<main>`). `application/core` only
  mirrors approvals whose session is the view session (or empty) into the single
  `Snapshot.Interaction` slot, and a role session has no session unit to carry
  the catalog's `awaiting_approval` badge — so the escalation was invisible to
  the host and the tool call could only wait out the approval timeout. The
  permission gate now takes a `RoleSessionOwner` resolver (injected from
  `main.go` via `app.RoleSessionOwner` — the same reverse index the
  session-policy read uses) and rewrites the approval's session to the owning main
  session, reusing the existing panel reads (single-slot modal, catalog badge,
  session-snapshot approvals) unchanged; judgement is untouched (the subject
  class still reads the raw dispatch session), so folding the attribution cannot
  widen a read-only employee. A nil/unmatched resolver keeps the old
  per-session attribution. Evidence:
  `seelebridge/tools/permission_inherit_test.go` (inherit → full tool face,
  per-call middleware review, owner attribution, judgement unchanged) and
  `permission_employee_panel_test.go` (end-to-end: an employee escalation lands on
  the owner session's pending list, and the call runs once the human allows it).
- **A terminal ADVISOR verdict in a routine turn now actually ends the goal
  loop** (the `goal_loop` governance loop could stay `active` forever). The
  escape-hatch contract in
  `docs/2026-09-08-govern-loop/design.md` §5 says `verdict_done` →
  `Controller.Finish` (goal popped, peer unbound/reaped). Only the finish gate
  (`ProposeFinish`, reached when EXEC calls `goal_propose_finish`) honoured it;
  a `verdict_done` produced in a normal ADVISOR round
  (`AdvanceAfterChat` → advisor seat → `RunEval`) merely broke the *governor* —
  so the goal stayed `active`, the governance panel kept rendering "in
  progress", and the ADVISOR was never called again (`Next` returns false while
  broken). The advisor seat now closes the top goal on a terminal
  `verdict_done` via `Supervisor.CloseTopGoalOnTerminal`; `verdict_not_done` /
  `correct` / `checkpoint_ok` still leave the goal untouched and
  `escalate_human` still keeps it `active` for a human. Also fixed alongside:
  a new `goal_begin` in the same session now rebuilds the governor, so a goal
  created after a previous one terminated is not silently starved of ADVISOR
  rounds by the old, already-broken loop. Regression:
  `TestAdvisorSeatVerdictDoneClosesGoal`, `TestAdvisorSeatNonTerminalKeepsGoal`,
  `TestGoalCoordinatorRoutineVerdictDoneClosesGoal`,
  `TestGoalCoordinatorBeginResetsBrokenGovernor`.
- **Compressed-turn archiving now actually persists** (was silently unwired).
  `CompressedTurnArchiver.StoreTurn` asserts a commit-write port on the object
  injected at assembly; the wiring passed `*session.Manager`, which never had
  that method, so every compression returned "durable commit storage is
  unavailable" and the original turns of out-of-window rounds were never
  written — `read_compressed_turn` degraded to an unrecoverable summary. The
  write channel is now workspace-explicit
  (`SaveCommitWorkspace(projectID, sessionID, commit)`, implemented by
  `session.Manager` on top of `Router.SaveCommitWorkspace`) and resolves the
  project by the session's own binding first, falling back to the view
  workspace — the same key the read path uses
  (`LoadToolResultWorkspace(workspaceID, sessionID, ref)`), so the archived ref
  is both writable and readable. Regression coverage: a real-store round trip
  through `Manager` → `Router.LoadToolResultWorkspace`, plus scope/attribution
  assertions on the archiver.

### Changed
- **Tool-permission decisions now come from the framework `permission.Gate`**
  (via the local Seele replace, ahead of the next framework version).
  `seelebridge/tools.PermissionGate` keeps owning the three harness pieces — the
  authorization table (`PermissionChecker`), the execution-choice page
  (`ApprovalHandler`) and the per-session elevation map — but no longer
  hand-rolls the allow/ask/deny switch: `Middleware` is now a
  `tools.MetaMiddleware` that hands every call to `Gate.Decide`, with the
  session resolved from the dispatch ctx becoming both the authorization subject
  (`WithEngine`) and the approval routing key (`WithSessionID`). That is what
  lets a tool carry its own cluster metadata (`ToolMeta{Kind,Groups,Bits}`) into
  the decision instead of every policy living in a name-keyed allow list.
  Per-session full access is preserved as a `BitEnforcer` that short-circuits
  before bits/groups/rules, and `DenyWithoutPrompt` keeps the existing contract:
  a configured `deny` is still an immediate refusal — now classifiable with
  `errors.Is(err, tools.ErrPermissionDenied)` / `tools.ErrToolNotVisible`
  instead of hand-built strings. Middleware nesting is unchanged
  (event → permission → diagnostic): the event and permission middlewares moved
  to `WithMetaMiddleware` behind an adapter that promotes the plain event
  middleware, so the effective order is what it was. Regression:
  `permission_framework_gate_test.go` pins the denial classification, the
  tool-declared-cluster routing (same tool — a granted session runs, an
  ungranted session gets `ErrToolNotVisible`) and the framework-filled approval
  request (`ID`, `SessionID` from ctx, `Timeout` passthrough, `Preview`/`Options`).
- **Employee panels: no footnote-style hints** (follow-up of the GUI de-noising
  round). The "修改员工 · ADVISOR / 入职员工 / 新建员工 · 员工库" cold-load
  panels no longer render per-field hint lines or the scope sentence under the
  submit row: the facts moved into the controls' `title` (hover-only) and the
  select options now carry their own wording ("只读（不写文件 / 不执行命令）"
  already says what the old hint repeated). The "优化提示词" runtime receipt got
  its own `.team-prompt-state` class instead of borrowing the hint style, so a
  panel can be asserted to have **no** hint spans at all. Regression: a new
  `agent-team-view.test.mjs` case covers both scopes and all four panel
  instances (no `team-field-hint` / `team-editor-hint`, hint sentences survive
  in `title` only, the 7-field skeleton and numbering unchanged), and
  `gui/bridge_test.go` pins the same invariant on the embedded bundle.
- **Agent Team audit published**:
  [`docs/devlog/2026-09-15-agentteam-panel-optimization.md`](docs/devlog/2026-09-15-agentteam-panel-optimization.md)
  ranks the follow-ups found while reviewing the panel — silent field loss on
  employee edit (`RoleSpec` 10 fields vs. `TeamMember` 7 + whole-entry replace
  semantics), unsaved hire drafts dropped on Esc/repaint, team-draft drags
  writing straight into the session, disabled-button reasons living on
  `data-tip` (which a disabled element never fires), keyboard-less ordering —
  plus the backend capability gaps and the industry comparison that says which
  multi-agent UI patterns do *not* fit a 220–480px rail.
- **GUI de-noising round 2** (panel annotations, session rows, message
  highlight, agent-team libraries):
  - Messages no longer carry *any* speaker colour highlight. The previous
    batch had already dropped the block tint in favour of a 3px left status
    rule; that rule is gone too, so EXEC / ADVISOR are distinguished by the
    speaker name alone (`styles.css` §20).
  - Session rows are compact (24px, 1px/4px padding) and their `⋯` button is
    always visible. Clicking it opens a **floating menu** (`#session-menu`,
    `position: fixed`, flipped up when it would overflow the viewport) with
    labelled items for pin / fork / delete, instead of expanding three icon
    buttons sideways into the row. The menu and the in-row actions share one
    dispatcher (`dispatchSessionListAction`).
  - The agent-team rail heads lost their annotation text ("全局·跨会话 ·
    不依赖团队", "N 个内置形态", "拖拽行首手柄调整发言顺序", "装配与编排") and
    the whole "default order vs this session" key/value table was deleted.
- **Agent Team panel: libraries read as "what I actually have"**.
  - The employee library block now shows the **merged available pool**
    (global master ∪ this session's roster, merged read-only in
    `employeePool()`), each row tagged `库` / `本会话`. A session with
    employees can therefore never show "employee library: 0"; rows that only
    exist in the session get a one-click 「入库」 (writes the global master).
    The roster table dropped its type column (three columns: identity /
    position / actions) so chips stop wrapping mid-word in a narrow rail.
  - The team library lists **the user's own teams** only, one row each; the
    name is a button that opens *that* team's cold-loaded team panel
    (title = the team, ✕ to close). Built-in presets are demoted to a chip
    row under the table (click = assemble in place) instead of masquerading as
    library entries, and the 「存当前会话」/「入库当前会话」/「顺序设为默认」
    whole-table write actions were removed from the GUI (the Bridge/Application
    methods stay available for headless and tool surfaces).
  - Team members can be dragged **into** the order from anywhere there is an
    employee: the team panel's member list (row order = speaking order, ✕ to
    remove, drop a library row before a member), and the session staff order
    (a library-only employee is instantiated into the session first,
    `AgentTeamInstantiateRole`, then placed with `AgentTeamSetOrder`).
  - 「发言调度」is no longer a key/value table: it renders the order as a
    pill chain (index + identity) with "speaking now" / "next" highlighted,
    a round badge, and one meta line for the user seat and stop reason —
    the interaction convention group chats use. (Research notes: SillyTavern
    group chats express turn order as a member list with per-member
    enable/disable plus an explicit next-speaker indicator, and show the
    queue position as `#n`; we borrowed the position-and-number language and
    skipped its toast-based announcements and hover-only controls.)
- **GUI de-decoration batch**: the conversation no longer tints whole message
  blocks by speaker, the shell drops its radial glow for a single `--bg`, and
  the right-rail tab strip loses its decorative gradient. Panel collapse
  controls moved from the topbar into each rail's own header row as
  `chevron-left` / `chevron-right` icons; a collapsed rail keeps a 26px spine
  with the toggle still reachable (Ctrl+B / Ctrl+J and the stored collapsed
  state unchanged). Ad-hoc text glyphs (session row `⋯ ★ ☆ ⑂ ✕`, account
  marks `● ○`, the full-access `✓`, the team drag handle and panel close) are
  now inline SVG icons from the shared registry.
- **Agent Team panel restructure**: the employee library is a standalone
  global block that no longer requires a selected team — employees can be
  created / edited / deleted there directly (`AgentTeamSaveEmployee` /
  `AgentTeamDeleteEmployee`), while teams only answer "who is assembled, in
  what order, who is called". The in-session roster keeps drag-only ordering
  (the `↑` / `↓` buttons are gone; `nextAgentTeamOrder` now only handles
  detach / restore) and the hire / team editors render itemised, numbered
  fields grouped into identity / orchestration / capability / prompt
  sections. The accounts panel is a provider → model cascade (pick the
  provider, then its models) with unchanged `SelectAccount` semantics.
- **Prompt assembly follows the Claude prompt-guideline XML convention**:
  `PromptStack.Render` wraps each layer as `<kind name="…">` instead of bare
  `---` separators, and the seelebridge prompt surface (ADVISOR role prompt +
  output contract, the reviewer context, and the bounded "optimise prompt"
  meta-prompt) is sectioned with `<role>` / `<task>` / `<constraints>` /
  `<output_contract>` / `<rewrite_checklist>` / `<output_format>` tags. The
  JSON contracts parsed by the goal domain and the optimisation result are
  unchanged.

### Changed
- Agent Team libraries are now **global**, not project-scoped. The team
  library (`<root>/team/library.json`), a new employee library
  (`<root>/team/employees.json`) and a new default order
  (`<root>/team/order.json`) sit at the data root; sessions read a deep copy
  (their own roster + lifecycle order) and only write the master back through
  an explicit "confirm · publish loadout to global" action. The legacy
  project-level team library is read through (read-only) when the global one is
  missing, and its entries merge into the global library on the first write —
  old files are never moved or deleted.

### Added

- The tool-permission authority model now has a **long-term architecture
  document** (`docs/arch/agent-permission-subjects.md`, indexed from
  `docs/README.md` and `docs/arch/README.md`): subjects (root / sub / emp_ro /
  emp_rw) × route groups (ro / rw / rw_session / rw_desktop / ctl / adm) × bits
  (r=4 / w=2 / x=1) + sudo, the per-call evaluation order, the error taxonomy
  (`ErrToolNotVisible` = not routable for that subject vs `ErrPermissionDenied` =
  EPERM), the three product stances (sub-agent has no human in the loop,
  employee does, root falls back to the framework), and an explicit
  *current implementation vs target design* table (tools still register no
  `ToolMeta`, the employee execution face is not wired yet, the legacy
  hard-coded sub-agent lists still coexist with the bit model, the elevation
  ledger is still `once`).
- The permission live smoke now runs through the **production approval bridge**
  (`main.go:newPermissionBridge` → `application.ApprovalBroker`, the same path
  the GUI renders and resolves) instead of an approval stub, and pins three
  facts end to end against a real model: a whitelisted `bash` command executes
  with the choice page never opening; an out-of-scope command opens the page
  once (carrying `ToolName: bash`) and executes after the page allows it; a
  `subagents_dispatch` round opens **zero** pages while the sub-agents still attempt
  their writes (their bits allow them — nobody to ask). The full-chain harness
  now exposes the broker (`fullChainHarness.approval`) so permission cases can
  assert on the page itself rather than on a stub's call count. Measured on this
  machine: `--- PASS: TestRealAPIPermissionSmoke (46.76s)`.

- Global Agent Team master surface: `AgentTeamGlobalConfig`,
  `AgentTeamSaveEmployee`, `AgentTeamDeleteEmployee`,
  `AgentTeamSetDefaultOrder` and `AgentTeamPublishToGlobal` (Bridge + GUI
  "全局母本" panel with the employee library, the default order, a
  copy-vs-master drift hint and the publish action).
- Queued input editing: while a turn is running, the GUI/TUI queue entries now
  offer reorder (move up / move down) and "recall to composer" actions. Recall
  pops the entry from the session queue (dropping its engine-side payload) and
  returns the original display text to the input box for editing; reordering
  changes the position only (`seq` identity is preserved) and both operations
  run under the same `Core.ViewMu` serialization as enqueue/promotion, so the
  running turn itself is never touched. New application API:
  `Service.ReorderQueuedInput` / `Service.RecallQueuedInput` (with explicit
  `ErrQueueNotRunning` / `ErrQueueIndexOutOfRange` / `ErrQueueSessionNotFound`
  semantics), bridged to the GUI as `Bridge.ReorderQueuedInput` /
  `Bridge.RecallQueuedInput`. The list rendered to the user and the list the edit
  operations act on are the same index space: `ChatState.InputQueue` /
  `QueuedCount` are derived from `session.SessionUnit.QueueProjection`, so the row
  the user points at is exactly the item that moves or is recalled (previously the
  projection filtered by payload type, so it could be shorter than the queue and
  the indices could target the wrong entry).
- Session titles are now persisted with the session head
  (`metadata/message.json` → `head.Meta.Summary`) and read back by project
  enumeration, so titles survive a restart instead of being guessed from session
  message bodies: refreshing the catalog for title-less sessions used to open
  every session's history window (`sessionNameFromTail`; measured 6 body reads for
  3 sessions) and now performs zero body reads. New store surface
  `SetSessionTitleWorkspace` / `SessionTitleWorkspace` (header-only: never opens a
  message shard) exposed to the application as the optional
  `session_runtime.SessionTitlePort`; `SetSessionTitleLocked` writes the title
  through on every change, the derived session record carries it, and it is
  preserved when a corrupted message head is rebuilt from its shards.
- Loaded session content is now LRU-managed as a second memory layer
  (`limits.loaded_content_limit`, default 12) on top of the resident engine
  bundle LRU (`resident_limit`): a session whose view is not switched to and
  which is not running (running / queued / awaiting approval / restoring are
  never candidates) releases its visible conversation window
  (`View.ContentUnloaded`; `application/core/content_lru.go`). Only the
  in-memory copy goes away — the window flags (total/offset/has-more), session
  facts, title and statistics stay, the session is flushed to disk before
  eviction, the left session list keeps its entry and title (the catalog
  refresh reads headers only, zero body reads), and re-activating the session or
  paging history cold-reloads the very same window
  (`ensureSessionContent` / `reloadSessionContent`).
- New `Bridge.SessionInputIndex(sessionID)` returns the **full-session** index of
  user inputs (round/seq + bounded summary + whether the entry is inside the
  currently loaded window). It is lightweight and body-free (derived from the
  durable session facts), so inputs that were never loaded into the renderer —
  and sessions that are not resident at all — are still indexed.
- Agent Team members can be instantiated in one step and the speaking order is now
  observable. `team.instantiate_role` (`Service`/`Bridge.AgentTeamInstantiateRole`,
  `dto.RoleInstantiation`) materializes a role session idempotently
  (`(team_id, role_name)` derives the same `role_session_id`), writes the role
  config, and lets `join_policy` decide whether the role enters the work order
  (`immediate` / `deferred` / `timer`); the built-in names (`user` / `main`) and
  empty input are refused at the entry. `TeamView.schedule` projects the runtime
  speaking schedule — the next role, round / limit, the user seat
  (`queued` / `member` / `absent`) and the escape reasons (`round_limit` /
  `no_progress` / `no_executor` / `empty_ring` / `external_break`) — from the
  registry order, held per main session (`serviceState.teamRuntimes`) and synced at
  chat start, queue edit and interjection. `GoalGovernanceView.RoundLimit` (`0` =
  explicitly unlimited) exposes the cap the goal coordinator actually enforces, so
  the UI can render "round n/limit". The GUI Agent Team panel is now two itemized
  tables — a member roster (identity / kind / dedicated session / join timing / tool
  policy + the one-step instantiate form) and a team panel (shape / order policy /
  work order / speaking schedule / timed agents) — rendering backend facts only: the
  frontend neither sends nor caches the order.
- `team work` carries visual evidence into the reviewing role's input.
  `goalTurnWorkSummary` parses the public return of `computer_screenshot` (media
  ref, width/height, foreground window title) into a bounded
  `screen: media:… WxH foreground="…"` fragment placed before the tool-name list, so
  ADVISOR reviews what EXEC actually saw instead of only "a screenshot tool ran".
  Only public fields are used (no pixel content), at most two frames, titles
  truncated to 80 runes, and the tool-name table is the part that gets dropped when
  the sentence has to be truncated. Opt-in real-API probe:
  `gui/team_work_computer_use_live_probe_test.go`
  (`SMOKE_TEAM_WORK_COMPUTER_LIVE=1`).

### Changed
- Chat errors now surface the raw `runChat` error text instead of the rewritten
  presentation copy. `Chat.Error`, the conversation `error` row, and the
  `EventError` payload all carry `err.Error()` verbatim, so a field failure can
  be diagnosed from the UI. The classified presentation (`presentedError`, and
  the `unclassified_error` diagnostic log line) still applies to the tool-error
  path (`presentToolError` → `ToolCall.Error`); raw error text stays view/event
  side and never enters provider context, because the transcript assembly only
  carries `user`/`assistant`/`tool` events.
- The conversation rail is now an index of **user inputs only** and covers the
  whole session: every tick is one user input taken from the authoritative
  full-session index (ticks for assistant steps / thinking / tools / system rows
  and the old "fall back to assistant steps when the window has no user turn"
  behaviour are gone), loaded inputs are positioned by measured geometry while
  unloaded ones are placed by a deterministic ratio, and clicking a tick that is
  not loaded yet read-backs that page first and only then scrolls and highlights
  (`planInputLocate` / `locateInput`); without a read-back channel the click only
  reports the situation instead of silently doing nothing. Keyboard navigation
  (↑/↓, PgUp/PgDn, Home/End) now applies to user-input ticks only.
- The work-table entry detail modal keeps exactly three authoritative surfaces —
  session transcript, context snapshot, and feature instrumentation — and is
  user-resizable with a resize handle (same interaction as the work table modal);
  the transcript panel auto-fits the host width (`width:100%` +
  `overflow-wrap:anywhere` + `min-width:0`), so long lines, code blocks, tables
  and URLs no longer overflow horizontally.
- The trajectory context axis can be paged: the wheel pages through the axis
  (accumulated steps per notch), `Shift`+wheel changes the page size in fixed
  steps with visible page/page-size feedback, and the paging window is computed
  by pure functions (`resolveAxisPage` / `axisPageWindow` / `axisPageForIndex`).
  Paging into history that is not loaded yet reports it and reuses the existing
  "load earlier" channel instead of silently jumping.
- `LoadMoreHistory` now pages by a full history window and persists the paging
  state in the session view (the Snapshot is a read-only mirror), and new
  `LoadLatestHistory` returns to the newest page after browsing earlier history.
- GUI history loading restores the reading position by anchoring the top visible
  message by key instead of by `scrollHeight` deltas, and disables CSS smooth
  scrolling for programmatic positioning.
- Reworked the repository entry documentation around verifiable Harness
  behavior, technical decisions, current limitations, and DeepSeek-compatible
  configuration.
- Started the engineering-trust remediation covering release consistency,
  error boundaries, concurrency, testing, and open-source governance.
- The GUI frontend now only subtracts work and stops sending the same data twice.
  Per-row actions in the session list, account bar, plugin list, command-palette
  inline suggestions, commit log and work tree moved to one delegated listener per
  container (a redraw no longer rebuilds N closures/listeners and leaves no orphan
  listeners); per-row `title`/child-element tooltips were replaced by a single shared
  `#ui-tooltip` host (`[data-tip]` delegation, `\n` line breaks), which turned session
  entries into a two-segment row — a title segment that ellipsizes by column width
  (the data layer no longer chops the text, so same-prefix sessions stay
  distinguishable) plus a "…" action segment whose pin/branch/delete menu only opens
  on click, with the full title, timestamp and token count moving into the bubble;
  and the git log no longer ships `commits` *and* character-art `lines` —
  `WorkspaceGitLog` emits `--topo-order` + `%P` into `dto.GitCommitNode.Parents` and
  the `GitLogLine`/`Graph` fields are gone. All tree and fork drawing now goes
  through the pure-function `gui/frontend/dist/tree-fork.js` (`treeRowAttrs` for
  indent rails, `layoutCommitGraph` + `commitGraphRowHTML` for commit-lane SVG), so
  the Plan tree, subagent tree, work tree and commit log share one geometry and the
  `├─` / `└─` / `│` / `| \ /` character-art connectors are deleted.
- The shell around the conversation changed: the account bar moved from the left
  sidebar to the right sidebar's status subpage (status key/value table + itemized
  account rows) and the left column keeps only the session tree; the left and right
  columns can be collapsed (`Ctrl+B` / `Ctrl+J`, driven by `data-*-collapsed` without
  dropping `--left-w`/`--right-w`, so expanding restores the original width); and
  focus/pressed states are frame-only (1 px outline with a 0-offset halo, pressed
  state as an inset shadow plus 1-2 px displacement, switches drawn with an inset
  shadow) with `prefers-reduced-motion` disabling every transition and animation.

### Fixed

- Session titles no longer degrade to the session ID prefix in the left session
  list. The title write-through added with head-persisted titles was dead on the
  normal path — `materializeDraftSession` writes the title before the session
  layout exists (the store correctly refuses to create a "ghost" session), and
  the atomic persist path (`SaveCommit` → `writeCommitLayout`) never carried the
  title into `head.Meta.Summary` (only `SaveRecordRaw` did, and v8 retired that
  channel) — so every session that had not been re-opened since that change had
  no stored title, and the sidebar fell back to `truncateTitle(sessionID, 5)`
  which reads as `draft…` because pre-assigned draft IDs are literally
  `draft_<nano>_<n>`. Now the catalog resolves titles in three layers: the
  enumerated row, the session head, and — only when both are empty — a
  **one-time bounded backfill** from the session's first user input
  (`sessionstore.FirstUserInputs`: opens one message shard, scans at most 256 KB
  / stops at the first oversized row, skips internal injections such as
  `kind=internal` or `<!-- seelex:`-prefixed user rows, and refuses to pass off a
  mid-conversation question when the first-shard prefix was LRU-trimmed). The
  backfill result is written back through `SaveSessionTitle`, so the next refresh
  (and the next process) reads it header-only: the steady state stays at zero
  body reads (measured on a real store: 0.3 s for 13 legacy sessions on the first
  refresh, ~20 ms per refresh afterwards; a full-shard decode costs 100+ ms per
  session versus ~1 ms for the bounded scan). Each session is probed at most once
  per process and a refresh does at most 16 per round, so a large backlog is
  amortized instead of delaying one refresh.
- Rebuilt the trajectory multi-lane score so every block's lane and position has
  a single, explainable meaning: lane definitions and their order live in
  `AXIS_LANES` (one fixed lane per response kind), block width expresses the
  record's relative weight on the axis only, and lane assignment/positioning go
  through `axisBlocks` — the previous version mixed timeline-order positioning
  with size-proportional widths, which made the axis look arbitrary.
- Fixed paged history being wiped on the next session mirror: the visible window
  of a long session lost the page loaded by `LoadMoreHistory` and fell back to
  the tail window, so "load earlier" repeated the same page and reloaded the
  same messages.
- Fixed new messages re-anchoring the visible window to the tail while the user
  is reading earlier history (and appended streaming deltas landing on the wrong
  visible message); the window now stays anchored and the client reports that
  newer content is available below.
- Fixed the visible window of legacy sessions (no session record) reporting the
  loaded page size as the total message count, which made `has_more_history`
  permanently false and early history unreachable.
- Fixed the client reducer appending out-of-window messages while the window is
  anchored on earlier history, which inserted a gap between the window and the
  tail.
- Removed stale README claims about a local <code>go.work</code> and a
  <code>replace</code> directive. Seelex currently resolves Seele v0.1.1 from
  the Go module graph.
- Replaced the stale source release identifier with the neutral
  <code>dev</code> version. Tagged builds remain authoritative.
- Full access and permission auto-approval are now owned by the session that
  toggled them. Both the execution gate and the approval surface used to be single
  process-wide switches: toggling full access in session A silently auto-approved
  session B's tool approvals, and starting session B (`syncFullAccessFor` at chat
  start) turned session A's full access back off — what users reported as "I enabled
  full access but I am still prompted / still rejected". `PermissionGate` now
  resolves per session (`SetFullAccessFor` / `FullAccessFor` /
  `effectiveFullAccessLocked`, keeping the empty session ID as the process-level
  legacy surface) and the tool middleware resolves the session from the context;
  `ApprovalBroker` gained `SetPermissionAutoApprovalFor` / `ResolveAllFor(sessionID,
  …)` so auto-approval and "resolve all" only touch that session's pending requests
  (a request with no session attribution deliberately falls back to the process
  switch instead of guessing a session). Auto-approval now answers `"allow"` instead
  of `"always"`: full access is a session-scoped, revocable mode, so it must not
  leave a permanent allow rule in the shared checker that keeps auto-approving other
  sessions after the user turns full access off — persistent rules are only created
  by an explicit `always`. `Service.SetFullAccess` / `Bridge.SetFullAccess` return the
  **effective** value and the toggle renders that receipt instead of inverting the
  stale local flag (a snapshot one revision behind turned "enable" into "disable"),
  and `syncFullAccessFor(sessionID)` writes only that session's gate cell.
- Plan work-table rows show their DAG dependencies. `plan_load` produces a flat node
  list plus an edge set, and plan rows have no parent in the work table (dependencies
  were derived only from tree parents), so the dependency column was permanently
  empty and users could not see what a node was waiting for. `planDependencies` maps a
  node's in-edges (`plan.Edges` with `To == node`) to `plan:<predecessor>` dependency
  IDs, `mergeWorkDependencies` merges registered and derived dependencies (dedup,
  stable sort for deterministic UI and tests, `nil` when empty so the JSON
  `omitempty` surface still holds), and both publish paths use it — the full
  `buildWorkTable` and the single-row `task.changed` increment
  (`workItemForRecord(record, sessionID)` reads the session's active plan), so an
  incremental update can no longer blank the column. `planNodeIDFor` takes the
  record's `SourceID` and falls back to the `plan:` prefix for older records without
  one.
- Effort switching is steady state again: `SwitchEffort` publishes a full
  `runtime.changed` payload instead of `nil` (a nil payload is classified as "cannot
  apply incrementally" and forces a whole-snapshot refresh, which showed up as a
  stuttering effort control and a flickering skill list); switching plugins
  re-applies the user's current effort level instead of rebuilding the
  `EffortManager` (a rebuild was silently overwritten by the default `high`); and the
  effort entry is disabled during a running turn with an explanation, because the
  backend is required to reject the change (G0b/INV-G7) rather than letting the user
  drag it and see a failure toast afterwards.

### Known issues

- Second round in an existing session can fail before any LLM request is sent,
  leaving only a visible error row. Recorded from the field on 2026-09-14;
  `repro_second_round_engine_released_test.go` reproduces two candidate shapes
  with the production assembly (session engine released after round one; round
  one closed by the terminal `task_needs_user_decision` tool) and neither trips
  the red condition today, so the real trigger shape is unconfirmed. The defect
  is shelved until it re-occurs; chat errors now surface the raw error text (see
  `Changed`), which is what the next field occurrence should be diagnosed from.
  The two shapes stay in the suite as regression guards.

## [v0.0.1_release] - 2026-08-03

This historical pre-release tag repackaged the v0.0.1 source state and added
the Windows GUI archive. Its name predates the SemVer validation now used for
new releases.

### Added

- Windows GUI package in addition to the cross-platform CLI archives.
- Subagent node detail view with queued/running/terminal event timeline.
- Dify-style Plan branch visualization.

## [v0.0.1] - 2026-08-03

First public Developer Alpha release.

### Added

- Bubble Tea TUI and opt-in Wails desktop GUI.
- Streaming Chat, Tool Calling, approval interactions, task terminal tools,
  Plugin/Skill/MCP switching, account selection, Effort levels, Plan state,
  paged history, and session resume.
- Optional WorkPlan DAG execution with isolated Subagent sessions, parallel
  branches, deterministic account routing, parent evidence injection, and
  child-to-parent merge-back.
- Context pipeline with Prompt Stack, sliding history window, compression,
  reversible compressed-turn archives, and immutable Tool Result references.
- Project-scoped file and shell tools, PathGate permission rules, and
  <code>manual</code> as the default permission mode.
- JSON, SQLite, PostgreSQL, and Redis session storage contracts.
- Tag-driven cross-platform release automation, SHA-256 checksums, CI, race
  tests, coverage artifacts, GUI protocol tests, and release safety checks.
- MIT License and a public account configuration template.

### Changed
- Migrated to the refactored Seele runtime modules and then pinned the public
  <code>github.com/RedHuang-0622/Seele v0.1.1</code> dependency.
- Made Plan optional: ordinary requests enter the main ReAct loop directly,
  while complex tasks may load a validated DAG.
- Split permission rules into <code>seele.yaml</code> and runtime window/limit
  parameters into <code>seelex.yaml</code>.
- Changed session resume to load only the required tail shards instead of the
  complete history.
- Changed release packaging to include only
  <code>config/accounts.example.yaml</code>; private account configuration is
  never part of a public build.

### Fixed

- Connected the production Subagent context loop: parent evidence is injected
  before execution and child findings/decisions/progress merge back afterward.
- Repaired context compaction boundaries, orphan retention, frame
  summarization, range checks, and reversible compressed-turn recovery.
- Fixed GUI and TUI paste handling, safe Markdown rendering, and streaming
  state synchronization.

### Known limitations

- The project is a Developer Alpha; CLI, configuration, and persistence
  contracts may still evolve.
- The GUI depends on the platform WebView and remains Alpha.
- Plan/Subagent orchestration is in-process and is not an A2A protocol
  implementation.
- Standardized coding benchmark results are not yet published.
