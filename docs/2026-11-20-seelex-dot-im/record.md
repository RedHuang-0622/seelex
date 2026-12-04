# Seelex Dot-IM：实现记录（M0–M3 + GUI 管理面板）

创建：2026-11-21 · 状态：**已实现（本批交付，未 commit）**
设计事实源：[`plan.md`](plan.md)（2026-11-20 设计门禁稿）。本记录是该设计落地的
交付证据与偏差登记，一次性工作包——完成后不冒充长期事实来源。

## 0. 拍板记录（§9 待拍板清单的用户裁决）

用户 2026-11-21 指令「按照开发文档完成 seelexdots，和 seelexdots 的管理界面」=
对整体设计拍板。未答复的 N1（首发平台）按文档起草倾向执行：

| # | 裁决 | 结果 |
|---|---|---|
| N1 | 首发平台 | **Telegram Bot**（起草倾向；ChannelAdapter 抽象到位，httptest 全 hermetic） |
| N2 | master 派发工具命名 | 复用 teamwork 既有工具名（`team_*` 不动——单一实现纪律） |
| N3 | C-1 媒体引用形状 | **ref 引用**（起草倾向；`HostInput.Dot.Media[].Ref`，驱动经 media.attach 管上传） |
| N4 | pinned 上限 | `store/dot.DefaultMaxBoundDots = 8`（bound Dot 数上限，板侧 dot.edit start/create 判） |
| N5 | store/dot 归属 | 独立小包（起草倾向） |
| N6/N7 | IM 群聊身份映射 / Dot 派生 Dot | 不做（同文档） |

## 1. 交付清单（对照 plan.md §5 契约缺口）

| # | 交付 | 位置 | 判据（先红后绿） |
|---|---|---|---|
| C-1 | `HostInput.Dot`（DotTurnContext：渠道 + ReplyTo + Media 引用） | `contract/hub/hostevents.go` | `TestDotHostInputDotOptional`（可选段缺省 = v25 逐字不变） |
| C-2 | `dto.DotView/DotSpec/DotChannel` + `dot.list`/`dot.edit` 方法（v26，90 方法） | `contract/dto/dot.go`、`contract/hub/dot.go`、`methods.go` | `TestDotListRoundTrip`、`TestMethodTablesMatchSpec`（88→90） |
| C-3 | `host.register` 的 `pinned` 位 + `applyUserPinned` 唯一记账 | `contract/hub/host.go`、`application/hub/server/{lease,lru_rpc}.go` | **R-D8** `TestHostRegisterPinnedSurvivesCapacitySweep`（pinned 存活、普通照旧驱逐） |
| C-4 | `im_send`（ctl 组）/`media_parse`（ro 组）分封 + master 工具注册 | `backend/limit/policy/policy.go`、`boot/sessiondapp/sessiond_dot_tools.go` | `TestIMSendPublishesDotSendEvent` 等；K-0 UndeclaredTools 空 |
| C-5 | spec `dot` 段 + master 装配路径 | `boot/hostspec/spec.go`（新叶子包）+ `sessiond_spec.go`（同身份 alias）+ `sessiond_teammate.go`（resolve master 分支）+ `sessiond.go` | `TestMasterSpecParsesDotIdentity`、`TestMasterSpecRejectsBadShapes`、`TestRunSessiondMasterWiringEndToEnd` |
| R-D2 | corr 跨重启去重 | `im/corr.go` | `TestCorrLedgerSeenMarkAndRestart` + `TestDriverDedupesReplayedMessages` |
| R-D5 | IM 审批卡 | `im/driver.go`（approval.opened→卡→编号→answer） | `TestApprovalCardNumberedAnswer`、`TestApprovalCardCancel` |
| R-D9 | im 分层门禁 | `test/im_imports_gate_test.go` | `TestIMPackagesStayOutOfImplementationLayers`（传递闭包） |
| M1 | im 驱动 + Telegram + 入口/Makefile | `im/`（五文件）、`boot/frontendapp/entry/split_frontend_im.go`、`Makefile build-im`、`config/im.example.yaml` | `go test ./im/`（14 用例全绿）；`go build -tags im ./...` |
| M2 | /activity | `im/driver.go`（View 投影 → 三段词表） | `TestActivityCommandGroups` |
| M3 | media_parse + im_send + dot.send 事件 | `sessiond_dot_tools.go`、`contract/protocol/dot.go`、`kernel/event` alias、live 白名单 | 见 C-4 行；`TestDotSendEventShape` |
| GUI | Dot 管理面板 | `gui/{driver_dots,bridge_dots}.go` + `gui/frontend/dist/{dot-view.js,app.js,index.html,styles.css}` + 守卫 | `TestEmbeddedDotPanelWiring`、`TestDotBridgeSurface`、`dot-view.test.mjs`（6 用例）；前端 1267/1267 绿 |
| 不变式 | master 会话删除 ⇒ Dot unbound | `application/hub/server/session_lifecycle_rpc.go`（session.delete 链解绑） | 见 `TestHubDotRegistryCreateAndBind`（聚合面） |

## 2. 结构证据（AGENTS.md §9.8）

- **新增包**：`store/dot`（领域包，禁 import 根 store/application/backend）、
  `im/`（第四前端驱动，闭包门禁）、`boot/hostspec`（spec 形状零依赖叶子）。
- **新增契约**：`contract/dto/dot.go`、`contract/hub/dot.go`、
  `contract/protocol/dot.go`；`HostRegisterParams.Pinned`、`HostInput.Dot`
  两个**只增**可选字段（v26，version.go 注释 + read_test 两侧断言同步）。
- **删除的重复实现**：无新增第二份；反而收敛了三处：
  - `applyUserPinned`（session.pin/unpin 与 host.register pinned 共用一份记账，
    原 `setPinned` 内联块删除）；
  - spec 形状从 `boot/sessiondapp` 下沉 `boot/hostspec`（sessiondapp 留同身份
    alias + 一层转发，登记删除里程碑于 `sessiond_spec.go` 头注）；
  - `StartTurn` 的 Input 改用契约真身 `contracthub.TurnOnParams`（删驱动侧第二份
    逐字段手抄 struct）。
- **依赖边**：hub 二进制**没有**因 spec 生成引入引擎图（launcher 只 import
  `boot/hostspec` + `backend/engine/plugin`）；application/hub 只认
  `apphub.DotRegistry` 窄端口（boot/hubapp 装配）。

## 3. 与 plan.md 的偏差（全部登记，无静默）

1. **plan §2.2「hub session.turn.submit」**：实际方法面是 `turn.on` + `ClientMsgID`
   （板侧幂等表既有），corr = 平台消息 id，**未新增方法**；驱动层再加一份跨重启
   账本（板侧表是进程内存，重启即失——两层判据各有故障域，见 `im/corr.go` 头注）。
2. **plan §5.1「JSONL 追加 + 原子 head + ModuleID 锁注册」**：落地为 store/role
   同款**路径型注册表**（`<数据根>/dot/dots.json` 整份原子替换 + `dot-events.jsonl`
   追加审计，无 ModuleID）。理由：Dot 是数据根级实体，不是会话作用域事实，
   layout head/ModuleID 属于会话 layout 机制；store 家族对"注册表形态"的既有
   一份实现就是 store/role（AGENTS.md §8.2）。
3. **plan §3.5 media_parse 异步作业**：M3 首批为**同步有界**实现（text/json 读回
   + 图片元数据 + 未接线 mime 显式失败）；bg_manage 异步登记与 PDF/DOCX 转换链
   （OnlyOffice）是后续批次（工具回执里如实说明，不假装解析成功）。
4. **plan §2.3「IM 驱动由 supervisor 拉起」**：M1 形态是**独立产物**
   （`make build-im` → `seelex-im.exe -topology=split -frontend im -im-config …`，
   `im` build tag 与 tui/gui/headless 互斥）；supervisor 自动拉起随服务器形态
   （plan §6.1）后续批次。
5. **plan M4「/dot create IM 侧命令」**：不做第二条创建路径——身份包维护已有
   `plugin_create`/`skill_create`（master 自维护）+ GUI Dot 管理面板（本批交付）；
   两个创建入口必然漂移（单一实现纪律）。schedule 主动研究由 master 继承既有
   定时任务能力（`RegisterProductTools` 对一切 sessiond 生效），无需新代码。
6. **plan §3.3 流式节流**：M1 只发受理回执 + 完成段；逐 token 编辑推送是后续
   驱动侧策略（README 已列扩展点，不进协议）。

## 3.1 第二批增量（2026-11-21 下午：任务运行看板 + 真机端到端自测）

用户追加裁决：「seelexdot 需要有任务运行看板，说明当前会话的状态」+「你自己用一下」。

- **看板增强**：`dto.DotView.MasterState`（状态机六态 + D14 busy 词表 + worker 数 +
  last_active + missing 显式）随 dot.list 富化；判据与 session.list 的 enrich 同源
  （`residency.Reasons`，不造第二份）。GUI Dot 面板：行内运行态/busy 徽标 +
  「📋 看板」展开（`Bridge.DotBoard` 复用 `port.Reads.Snapshot` 的 View 投影，
  权威状态直陈——不复制 IM /activity 的分组策略）。
- **真机端到端自测**：`test/dot_e2e_manual_test.go`（`SEELEX_DOT_E2E=1` 触发，默认跳过）。
  真实构建 hub/sessiond/seelex-im 三产物 + in-process 假 Telegram + 真管道探针：
  dot.create→bind→start（launcher 生成 master spec）→ 真宿主 pinned 注册 →
  真 seelex-im 轮询 → corr → turn.on → **真模型回合**（模型自主发起 bash）→
  **审批卡到 IM** → IM 编号回复「3」→ interaction.answer → 回合收口段回平台 →
  corr 重放去重 → MasterState 读数 → board.shutdown 级联收尾。全链路 PASS（19s）。
- **真机联调抓出并修复的两个真缺陷**（不修产品就无法用）：
  1. `im/telegram.go` pollLoop **offset 推进顺序反了**（先投递后推进）——消费端一慢，
     同一条 update 被反复拉取塞满通道，pollLoop 永久阻塞；且空轮零退避打满轮询。
     改为先推进后投递 + 空轮 300ms 退避。
  2. `infra/tui` 组合根的 `ServeTUI` 硬编码只放行 tui——im 产物（`-tags im` 构建）
     起不来。按标签互斥纪律拆 `product_frontends_{default,im}.go`（放行面 + 拒绝
     文案各自成立，既有文案语义由 tui_test.go 钉住不动）。
- **运行态观察**：回合收口后 dot.list 读数 state=dormant busy=[user_pinned]——
  pinned 保留（不进 LRU 候选），宿主空闲态按既有 idle 机制演进，符合 §6.3 边界。

## 3.2 第三批增量（2026-11-21 晚：worker 免审批裁决 + masteragent 工作台）

用户裁决三件事：①「workeragent/teammate agent/传统 subagent 的运行不应有审批判定，
边界由 git worktree 和 agent 沙盒承担——审批进上下文会污染上下文，不进也会阻塞任务」；
② 工作台布局（左侧=按用户语义分组的 masteragent 列表；主区=masteragent 会话区域 +
上方任务会话进程运行状态条；hover 显示任务会话上下文与运行情况；点击跳 seelex 会话）；
③ 直接开工。

### 3.2.1 worker 免审批裁决（先红后绿）

- **红测**：`backend/tool/registry/permission_framework_gate_test.go`
  `TestWorkerExecutionPlaneFallsBackToSubjectPlane` + `TestWorkerFallbackKeepsDenyRulesHard`。
  改判前：emp_rw 员工的登记向量漏写 bash → bash 调用顶执行选择页面（审批卡）。
- **实现**：`PermissionGate.Enforce` 断位分支（**向量沉默**的组）新增 `workerVerdict`
  ——员工档先问**配置主体授权平面**（`cfg.Subjects[emp_ro/emp_rw]` 行），平面给足位
  就免审批放行（沙盒承担边界），没给位照旧提权页。**刻意的两条不放宽**：
  - 显式 `!tag`（登记向量点名不给、逐格 0 位投影）→ 照旧提权页——派发方说过的收窄
    不由平面翻案（`TestEmployeeAssignedGroupsOverrideTierOnEnforcement` /
    `TestPermissionVectorTakesOverJudgement` 两枚钉子原样保留，改判只接"沉默"形态）；
  - 主体平面没给的族（ctl/adm 控制面、rw_desktop 共享外设、emp_ro 的写/执行）→ 照旧
    提权页。deny 规则（危险命令）在判定最前仍然硬。sub（位缺直接拒绝）与 root
    （HITL）路径不动。
- **判据归一**：主体平面位覆盖读法收成唯一一份 `policy.GrantCoversGroup`——
  `ToolFaceForSubject`、`FacePermission` 已知组路径、`workerVerdict` 三处同源
  （AGENTS.md §8：同一判据第二处出现即缺陷）。删除重复：ToolFaceForSubject/FacePermission
  的内联位读法 → GrantCoversGroup；Enforce !tag 分支里的不可达 sub 分支（上面已整体
  接管）删除。文件预算（TestBM001FileSizeBudget）：workerVerdict 整块搬出到新文件
  `backend/tool/registry/permission_worker_gate.go`（registry_state.go 回到 678 行
  预算内），FacePermission 注释压回一行——"要长大先拆"。
- **语义边界**：工具面（ToolFaceForContext）**不放宽**——派发期逐格/向量收窄仍然
  裁剪 worker 看得见的工具；改判只发生在"面外调用真发生了"的执行门兜底上。

### 3.2.2 masteragent 工作台（GUI 改造）

- 左列「Agent」页：Dot 列表改**按项目分组**（用户语义；空 = 未分组）+ 选中态
  （localStorage `seelex.dot-selected`）+ 行体点击 = 选中且（bound 时）经既有
  `resumeSessionFromList` 切换骨架跳进 master 会话。
- 主区：当前会话是某 masteragent 的 master 会话（或其任务/worker 会话）时，对话区
  上方挂**任务会话进程状态条**（`#dot-task-strip`）——`Bridge.DotBoard` 数据按进程行
  渲染：任务行（权威状态词表 + live ●/interrupted ⚠）、worker 段（干活中/空闲）、
  作业/定时任务段；**hover** 展开上下文（worktree/卡点/下一步/备注/时间），**点击行**
  跳该任务会话；跳进任务会话后进程条**留住**（归属 = 会话 id ∈ 所属 master 看板的
  work_items/members，本行 `is-current` 高亮）。会话切换触发 + 同会话 3s 节流 + ⟳ 强刷。
- **桥面只搬运不判定**：`dotBoardFromView` 补齐 work item 上下文字段（session_id/
  worktree/gate/next/interrupted/时间戳）+ members 段——全部来自
  `dto.TeamworkBoardView` 权威投影，状态词表一字不改。
- 防裸 id 纪律不变：会话/Dot id 只进 `data-*` 属性（`data-dot-open`/`data-jump-session`），
  可见文本零裸 id。接线守卫 `gui/dot_wiring_test.go` 扩到进程条三件 + 三参 renderDots；
  `gui/README.md` 补「masteragent 工作台」章节（M0-M3 批漏了 Dot 面板文档，一并补上）。
- 顺手修：工作台行跳转链复用的 `resumeSessionFromList` 会 showLeftPage("tasks")——
  从 Agent 页跳会话后左列回到聊天列表，会话正文在主区（用户口径"跳转到 seelex 的
  界面直接查看会话"）。

### 3.2.3 E2E 测试增强

`test/dot_e2e_manual_test.go` 拍板从**单次**改**循环**：真机实测模型被拒后会重试
`bash(ls)` 再弹一张卡——单次拍板把回合留在第二张卡上等死（本轮 201s 超时的根因，
非产品缺陷）。改为后台应答 goroutine：每张新卡都回「3」，直到回合终态；update/
message id 递增（corr 幂等键是平台消息 id）。

### 3.2.4 工作台验收走查（真机演示）抓出的真缺陷 + 演示基建

用户要看页面 → 搭**真机演示场景**（`test/dot_im_demo_manual_test.go`，`SEELEX_DOT_IM_DEMO=1`）：
真 hub/sessiond/seelex-im/seelex_gui 四产物 + in-process 假 Telegram 带**演示壳聊天页**
（http://127.0.0.1:8635/：Telegram 风格壳，气泡=seelex-im 真实出站，输入框注入真实入站；
哨兵文件收尾，每轮独立数据根 run-<时间戳> 幂等重跑，全程不碰 dist/seelex-gui-dev 与
仓库 .seelex）。走查链：GUI Agent 页建好的两个 Dot（ops 分组/未分组）→ 点 atlas 行体
→ ResumeSession 骨架切进 master 会话 → 主区顶部任务进程条挂出 → GUI 里真模型回合 →
演示壳注入 bash 任务 → **审批卡实拍到 IM** → 编号回复 → 允许执行 → 回合完成段回推。

**抓出并修复一个真缺陷（Wails v2 上游限制）**：`BoundMethod.Call` 只序列化 ≤2 个
返回值，**三返回值方法在 JS 侧解析成 null**——前端解构即 "(intermediate value) is
not iterable"。双中招：`Bridge.DotList`（本批工作台，面板整体"列表读不到"）与
`Bridge.WorkspaceEnvironments`（**潜伏已久**：项目设置 SSH 环境表永远显示"读不到"）。
修复：桥面收回 ≤2 返回值约定——DotList 复用 `contracthub.DotListResult`（与 hub
协议同形状）、WorkspaceEnvironments 收进 `WorkspaceEnvironmentTable` 回执 struct；
前端两个消费点同步。**反射钉子** `TestBridgeMethodsHaveWailsSafeArity` 枚举全部导出
桥方法（>2 返回值直接红）——先红（点名两个方法）后绿，防这类缺陷再犯。

走查顺带确认：Agent 页分组/选中态/动作键、行跳转、进程条（masteragent atlas · 运行中
· 忙：已钉住 + 空态文案）、真回合后条持续挂着——工作台 v26.1 全部活体验证。遗留
小项：进程条头部按钮与第二行文案在窄幅下换行有轻微重叠（flex-wrap 视觉打磨，非阻塞）。

## 4. 验证读数（2026-11-21，Windows 本地）

```text
go build ./...                                       ✓
go build -tags im ./...                              ✓
go build -tags "gui,desktop,production" ./...        ✓（GUI 产物链）
go test ./contract/... ./store/dot/ ./im/ ./test/    ✓（含 R-D8/R-D2/R-D9 全绿；test/ 既有红 onlyoffice 见 §4 末）
go test ./backend/tool/registry/ ./backend/limit/... ./gui/  ✓（worker 裁决红→绿 + 既有钉子全绿）
SEELEX_DOT_E2E=1 go test ./test/ -run TestDotIMEndToEndManual   ✓ 真机端到端（见 §3.2.3）
node --test gui/frontend/dist/*.test.mjs             1273/1273 ✓
```

真机端到端（需要真实 bot token）：`make build-im` → 起 hub →
`dist/seelex-im.exe -topology=split -frontend im -im-config config/im.yaml`；
GUI 面板建 Dot → 绑渠道 → 启动 master → IM 里说话。R-D1/R-D3/R-D4 的
实机冒烟（杀驱动/忙聊派工/杀宿主恢复）待用户环境执行。

---

## 5. 2026-11-22 增量：权限 v2 下游应用（P3 / S0–S5）

### 5.1 阶段判定

本次处于 **P3 / S5（收尾）**。依据：`G:/Program/go/Seele/tools/permission/policy.go` 与
`tools/permission/defaultpolicy/` 均存在（P1/P2 代码完成），但上游最新 tag 仍是 `v0.3.6`
（`git tag --sort=-v:refname` 首行 `v0.3.6`），下游 `go.mod` 仍靠
`replace github.com/RedHuang-0622/Seele => G:/Program/go/Seele`（第 117 行）——按总览
§3.1，`replace` 只能在上游发布 v0.5.0 后删除，因此 P3 尚不能宣告"全绿"。

### 5.2 交付（对照 `docs/arch/permission-model-v2.md` §4.1）

| 里程碑 | 交付 | 验收读数 |
|---|---|---|
| S0 | `replace` 在册；词表改用上游 `defaultpolicy` | 记录于总览 §3.1 |
| S1 | 83 个工具声明（`backend/limit/policy/decls.go`）+ 启动期未声明报错 | `ValidateToolDeclarations` 装配调用；三 tag 构建绿 |
| S2 | 判定切 `defaultpolicy.Judge`；`Gate.Enforcer=nil`；被委派面 ask→deny | 4×6 矩阵；委派面零卡；`rm -rf /` 回归钉子 `TestDelegatedPlaneDeniesDestructiveCommand` |
| S3a | 删主体层/位运算/向量层（11 个符号活引用 0） | 三 tag + vet 绿；64 包 ok |
| S3b | 删规则表层/Checker 壳/TierVector/提权归属（9 个符号 0） | 预算门绿；`TestBM001FileSizeBudget` 绿 |
| S3c | 删角色权限面板全链（store→application→contract→driver→gui→前端） | `node --test` 1242 绿；旧面 grep 0 |
| S4a | 档位→四模式；`allow_desktop`；协议 **v27→v28** | 160→179 包 ok；两条既有 onlyoffice 红外全绿 |
| S4b | 四模式芯片（非升序）+ 桌面开关 + 计划模式提示；删 `permission-tier.js` | `node --test` 1244 绿；`go test ./gui/` 绿 |
| S5 | 旧配置四键忽略+告警一条；旧档位一次性写回；旧模型文档退役；CHANGELOG；8 个模块 README | 新增 4 条迁移用例绿；预算门绿 |

### 5.3 偏差与代偿

1. **编号**：执行中曾把 S4 的 Go/前端两半记作 `M3.1–M3.6`（git message 历史），语义上属
   S4a 的六层；文档与后续口径已统一回 P/S（见记忆 `work-split-requires-explicit-details`）。
2. **档位层未在 S3 删除**：档位是 `modeFor` 的唯一模式来源与前端芯片数据源，单独删除会让
   会话失去权限来源；按"与四模式入口同批替换"移到 S4 完成。
3. **路由组未收敛到 6 组**：代码事实是 8 组（`ssh` 退役后 9→8）。S4 只把图标钉住现有 8 组，
   收敛留给独立"路由组重构"设计批次（需先定合并方案）。
4. **`contract` 两条预算门**：S4a 首次触发红（`curated.go` 696/692；`schedule -> policy`
   新依赖边）。修法：`curatedPermissionTiers` 拆到 `curated_permission_tiers.go`；调度器
   改由装配注入 `WithProfileResolver(policy.ResolveProfileValue)`，不再反向依赖。

### 5.4 删除清单（S3–S5，按层）

- 主体：`DefaultPermissionSubjects` / `SubjectForClass` / `ClassForToolsPolicy` /
  `EmployeePermission*` / `WithEmployeeGrant` / `SubjectClass`。
- 位/向量：`Enforce` / `BitEnforcer` 挂载 / `PermissionVectorCells` / `CellsForVector` /
  `TagsForGroups` / `TierVector` / `DependentMandateGroups`。
- 规则表/Checker：`PermissionRulesForShell` / `DelegationAskRules` /
  `AppendDelegationAskRules` / `DefaultManualRules` / `Gate.Checker` / `checkerForLocked`。
- 提权归属：`RoleSessionOwner` / `SetRoleSessionOwnerResolver` / `approvalSessionFor`。
- 角色权限面板：`RolePermissionVector(s)` / `SetRolePermissionVector` / `PermissionRoles` /
  `ResolvePermissionVector`；前端 `role-settings.js` / `role-permission-board.js`。
- 档位：`DefaultPermissionTiers` / `tierPresets` / `TierPreset` / `SetPermissionTier*` /
  `NormalizePermissionTier` / `PermissionTierInfo` / `switch.permission_tier` /
  `session.effective_permission_tier` / `permission-tier.js`。

### 5.5 checkpoint 台账（本地，未 push）

S3a：`4690e399` / `f4e7cd0c` / `1fff8c8e` / `0e2525c1` / `41aee609`；S3b：`66b665c3` /
`efd60042` / `1bbacd75` / `9907c459` / `14440271` / `318d2615`；S3c：`cf50330c` /
`c85381af` / `9df1df3c` / `d553092f` / `8fd08c33`；S4a：`bc0cb446` / `d8d5ecd0` / `0b987ead` /
`c6e1dd89` / `cb7b1344` / `56d5aa9a` / `85520aa8` / `561039ed`；S4b：`8297a7ab` / `371d78e0` /
`8b66d573` / `fe194f69` / `039d58e1` / `7e1ab19b` / `e816178a`；S5：`106fa918` / `45909a39`。

### 5.6 未完成（阻塞 P3 宣告全绿）

1. **真机复跑**：GUI 点选四模式 + 桌面开关与 §4.2 矩阵对照；`SEELEX_DOT_IM_DEMO=1`
   演示链未在本轮执行（本会话无桌面 GUI 会话）。
2. **上游发版**：`G:/Program/go/Seele` 17 个未提交文件、tag 仍 `v0.3.6`；按约束上游不
   commit/push。用户发布 v0.4.0/v0.5.0 后，才能按总览 §3.1 删除下游 `replace` 并复跑。
3. 排队事项 1–4（沙箱旁路、工作台前端、定时任务看板、追加输入接口）未开工——按总览
   §0.7，P3 未全绿不启动。



## 6. Dots 存储域与管辖权（docs/arch/dots-storage-jurisdiction.md）进度

### 6.1 坐标：T1 前半（存储 seam）完成；停在 hub 门

- **新增/变更**：`store/root/dot_conversation.go`（保留 ProjectID `dot:<dot_id>` 的命名/解析/路径 helper）；
  `store/internal/layout/layout.go` 的 `SessionRoot` 加 Dot 分支 → `<数据根>/dots/<id>/dots_message/`；
  `store/sessionstore.go` 的 `sessionDir` 改为委托 `SessionRoot`（唯一路径公式）。
- **红→绿**：关掉 seam 时 `go test ./store/ -run TestDotConversation` 红（dots_message/metadata/guide.json 不存在）；
  恢复后 `TestDotConversationLivesUnderDotsMessageNotSessionsJSON`（消息 + 压缩记录通道 + 读回，
  sessions-json 无 guide.json）与 `TestDotConversationInvalidDotIDNeverEscapesDotsRoot` 绿。
- **验证**：`go test ./store/... -count=1` 全绿（第二次）；第一次 `store/workspace` 的 `TestRepoGit*`
  出现 TempDir 清理 `.git/objects` Access is denied（环境锁文件），本批未改该包，重跑绿，归属：环境/偶发。
- **删除/迁移清单**：无删除；`sessionDir` 内联路径公式 → `layout.SessionRoot`（唯一位置）。无用户数据被改动。

### 6.2 未完成与阻塞（设计门）

- **T1 后半**（hub 启停打开 dot 对话、D1 红测 `TestDotConversationIsNotUnderSessionsJSON`）未做：
  sessiond 宿主的 ProjectID 来自工作区绑定（`boot/sessiondapp/runtime.go` `sessionProjectID`），
  Dot 宿主是否脱离工作区绑定、写权边界 `guardWriteScope` 与项目看板回收如何放行，设计文档未裁决
  （AGENTS §9.4/9.7）。候选：在 `sessionProjectID` 按 `spec.Dot` 返回 `DotConversationProject(id)`。**待用户裁决。**
- T2–T5 未开始。三 tag 构建、`go vet`、`-race`、`node --test`、其余包测试本批未跑。
- 记忆目录 `C:\Users\redre\.zcode\...` 沙箱拒绝访问，未读未写。

### 6.3 checkpoint 台账（本地，未 push）

T1 store-seam：`0bbb8c43`。

---

## 7. 2026-11-24 增量：Dots 存储域与管辖权全链落地（T1–T5 完成）

### 7.1 坐标：T1–T5 全部实施并通过对应验收门

| 里程碑 | 关键产出 | 验收读数 |
|---|---|---|
| **T1 对话搬家** | `store/root/dot_conversation.go`、`store/internal/layout/layout.go`、`store/sessionstore.go`、`store/workspace/workspace.go`、`boot/hubapp/hub_dots.go`、`application/hub/server/dot_rpc.go` | `TestDotConversationIsNotUnderSessionsJSON` PASS；`TestDotConversationLivesUnderDotsMessageNotSessionsJSON` PASS；三 tag 构建 PASS |
| **T2 指针与管辖权** | `store/dot/{pointer.go,pointer_store.go,pointer_io.go,pointer_test.go}`、`boot/hubapp/{hub_dot_sessions.go,hub_dot_sessions_test.go}`、`application/hub/server/dot_sessions_rpc.go`、`application/hub/dots.go`、`p6_rpc.go`（墓碑钩子）、`dot_rpc.go`（孤立钩子） | `TestDotCannotOperateForeignSession` PASS（`not_in_jurisdiction`，零审批卡）；`TestSharedPointerGuestCanContinueButNotDelete` PASS（`guest_cannot_delete`）；`TestPointerTombstonesWhenSessionDeleted` PASS；100 并发单活指针 PASS；12 格矩阵 PASS；断电残尾与 KV 重建 PASS |
| **T3 记忆隔离** | `store/memory/{memory.go,dot_memory_test.go}`（`ScopeDot` + `DotDirName="dots_memory"`）、`backend/tool/memory/{scope_dot.go,memory.go,scope_dot_test.go}`、`boot/sessiondapp/tools.go` | `TestDotMemoryIsolatedFromProject` PASS（store + tool）；`TestProjectMemoryInvisibleToDot` PASS；`go test ./backend/tool/memory/ ./store/memory/ -count=1` 全绿 |
| **T4 读面与协议** | 协议升至 **v29**（`contract/hub/{version.go,methods.go,dot.go,hub_test.go,read_test.go}`、`contract/dto/dot.go`）；`driver/{port,hubclient}/dots.go`；`boot/frontendapp/`；`gui/{dependencies,driver_deps,driver_dots,bridge_dots,dot_wiring_test}.go`；`gui/frontend/dist/{dot-view.js,dot-view.test.mjs,app.js}`；`im/{driver.go,driver_test.go}` | `hello.implemented` 含 6 个新方法；`node --test gui/frontend/dist/*.test.mjs` **1246/1246 PASS**；GUI wiring 与 Wails arity 守卫 PASS；`TestDotTargetSessionIDPrefersDotConversationRef` PASS |
| **T5 迁移与灰度** | `store/dot/migrate.go`、`boot/hubapp/{hub_dot_migrate.go,hub_dot_migrate_test.go}`、`boot/hubapp/hub.go` 自动幂等导入、`docs/arch/dots-storage-jurisdiction.md` 与 `store/dot/README.md` 同步 | `TestLegacyMasterImportedOnce` PASS（首次导入注册表 + 2 条消息并打 `legacy_import`，二次运行 0 重复，旧 `dot/dots.json` 与旧 `sessions-json` 完整只读保留） |

### 7.2 红→绿读数与失败归属（2026-11-24）

- **D1–D6 全部复跑**：6/6 PASS（`TestDotConversationIsNotUnderSessionsJSON`、`TestDotCannotOperateForeignSession`、`TestSharedPointerGuestCanContinueButNotDelete`、`TestDotMemoryIsolatedFromProject`、`TestProjectMemoryInvisibleToDot`、`TestPointerTombstonesWhenSessionDeleted`、`TestLegacyMasterImportedOnce`）。
- **构建与静态检查**：`gofmt -l`（本批文件清零）；`go build ./...` ✅；`go build -tags im ./...` ✅；`go build -tags "gui,desktop,production" ./...` ✅；`go vet ./...` ✅。
- **数据竞争**：`go test -race ./store/dot/...` ✅；`go test -race ./boot/hubapp/ -run "TestDot|TestHubDot|TestLegacyMaster|TestSharedPointer|TestHelloImplemented"` ✅；`go test -race ./im/ -run "TestDriver|TestDotTarget|TestCorr"` ✅。
- **前端**：`node --test gui/frontend/dist/*.test.mjs` **1246/1246 PASS** ✅（含新增 `renderDotPointers` 客场地删除置灰用例）。
- **合约与核心包**：`go test ./contract/... ./store/dot/ ./store/memory/ ./backend/tool/memory/ -count=1` 全绿 ✅。
- **环境/沙箱归属失败（非本批代码缺陷）**：
  - Windows 沙箱阻止本地 TCP 环回 `connectex: An attempt was made to access a socket in a way forbidden by its access permissions`：`boot/hubapp` 的 `TestHubDebugFaceServesRealRPC` / `TestTCPFaceServesFullDriverMethodTable`、`im` 的 3 条 `TestTelegramAdapter*`（httptest）、`gui` 的 9 条 `TestHeadless*`（httptest）。
  - `application/hub/server` 既有 Windows 命名管道 `pipeListener.Close` `CancelIoEx` 偶发异常（`Exception 0xc0000008`）。
  - 沙箱内 `.git/index.lock` 不可写（Permission denied），因此 T1 后半及 T2–T5 未能写入本地 checkpoint commit（所有代码与文档变更完整保留在工作树中）。

### 7.3 删除 / 迁移清单

- **无删除用户数据**：旧 `<数据根>/dot/dots.json` 与旧 `sessions-json/` master 会话全部保持只读不动。
- **唯一实现收敛**：
  - 路径 seam：`store/sessionstore.go` → `store/internal/layout.SessionRoot`（单一公式）；
  - 管辖权判定链：`store/dot.AuthorizePointerOp`（唯一实现，`boot/hubapp` 与 `application/hub/server` 复用，无第二份分支）；
  - 记忆隔离判定：`backend/tool/memory.ResolveMemoryScope`（唯一实现，四把工具与 `boot/sessiondapp/tools.go` 复用）。
- **预算检查**：新增 7 个生产 Go 文件全部 ≤ 500 行（最大 `store/dot/pointer_store.go` 459 行）。

### 7.4 checkpoint 台账

- 已提交（前期 T1）：`0bbb8c43`（T1 store-seam）、`5626f218`（T1 virtual-workspace）。
- 待提交（本轮工作树，沙箱 `.git/index.lock` 受限未落 commit）：T1 hub-conversation + T2–T5 全量改动（待在非沙箱终端按批 `git add` 补记 checkpoint commit）。

### 7.5 未完成项

1. 在非沙箱本地终端补跑受环回端口限制的 TCP/HTTP 用例（`boot/hubapp` debug/TCP、`im` Telegram httptest、`gui` headless）与全量 `go test ./...`，并按需落盘 T2–T5 本地 checkpoint commit。
2. 真机 GUI 启动验证 Dot 看板展开后的指针列表与客场地置灰交互；`make clean/release/rebuild-gui` 按无人值守规则跳过。

### 7.6 2026-11-24 前端右侧栏与形态切换改造（SeelexAgent ↔ Dots）

- **全量单色 SVG 图标去 emoji**：`gui/frontend/dist/components.js` 新增 10 个离线 Lucide stroke 图标（`play`/`link`/`trash`/`board`/`arrow-up-right`/`clock`/`subagents`/`more-vertical`/`share`/`milestone`）；`gui/frontend/dist/dot-view.js` 全部改用 `icon(..., 14)` 并加零 emoji 守卫。
- **SeelexAgent ↔ Dots 形态切换与重定向**：顶栏新增 `#workspace-mode-switch` 与 `#right-overview-toggle`，`app.js` 接线 `resolveInitialLeftPage`（支持 `#mode=dots` / `?mode=dots` 直达 Dots 前端页）。
- **右侧栏三大主子页 + 分页扁平化重构**：
  - `状态`（Overview）：新增扁平快捷跳转 `.right-overview-nav` 与 Dot 模式专属 `#dot-right-overview`，全部 `.collapse-section` 去卡片嵌套，仅留 `1px` hairline 分隔。
  - `工作台`（Workbench）：新增子页分页 `#workbench-pane-tabs`（`全部` / `任务` / `指针`）与 `#dot-right-pointers`（实时同步选中 Dot 指针，客场地删置灰）。
  - `资源管理器`（Code）：既有三分页（`工作树` / `提交记录` / `工作区更改`）去嵌套卡片边框；顶栏新增 Antigravity 风格紧凑概览悬浮窗 `#right-overview-popover`（`z-index: var(--layer-menu)`）。
- **文档与测试**：同步 `store/memory/README.md`、`backend/tool/memory/README.md`；新增 `gui/frontend/dist/right-dock-redesign.test.mjs`；`node --test gui/frontend/dist/*.test.mjs` **1249/1249 PASS**，`go test ./gui/` 接线与 Wails arity 守卫全绿。
