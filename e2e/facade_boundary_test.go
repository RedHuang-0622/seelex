package e2e

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// 本文件是 docs/2026-10-15-architecture-reshape/plan.md §1.3「门面不变量」的机械断言
// （M1-D）。四条不变量的口径：
//
//	I1 门面依赖闭包      —— 门面只能触达允许清单内的 Seelex 包
//	I2 前端直接依赖      —— 前端只 import 门面（+ 前端自己的子包），不得直接 import 后端包
//	I3 门面不出现构造函数 —— application 包内无 func New*
//	I4 类型用别名而非新类型 —— application 包内每个 type 都是 `type X = Y`
//
// 允许清单是 **ratchet（只许收缩）**：清单外的依赖一律失败；清单内的依赖被删掉不失败，
// 但下次整顿时应当把清单一起收短（不然清单会变成"历史包袱登记表"）。
//
// 为什么 I1 只对"Seelex 包"做 ratchet：门面的传递闭包今天还包含 ~220 个第三方叶子包
// （Seele / viper / grpc / otel …），它们全部经由 application/assembly 与 seelebridge 进来。
// 把这些叶子逐条写进清单只会淹没信号；本里程碑要钉的是**层边界**（门面还能不能碰到
// seelebridge / store / seelexctx），所以清单只收 Seelex 前缀的包。
// 契约层（contract）不同：那里的判据是"闭包 = stdlib"，所以连 Seele 与 otel 都必须
// 逐条列出来（见 contractClosureAllowList）。

const (
	seelexModulePrefix = "github.com/RedHuang-0622/seelex"
	contractPackage    = "./contract/..."
	facadePackage      = "./application"
)

// facadeClosureAllowList 是门面（./application）传递闭包里的 Seelex 包（2026-10-16 实测）。
// 只许收缩：M4 解散 seelebridge、M5 收窄门面后，这张表应当大幅变短。
//
// 关于清单规模：plan 点名的搬迁会让同一个包换名字进闭包（例如
// `application/assembly/internal/limits` → `kernel/limit`，M2-A）——这类是**一条出、
// 一条进**的等量替换，清单规模不变。plan 点名的**新模块**（例如 M2-B 的
// `kernel/limit/loop`：从 prompt/adapters/fork 抽出来的判据层）会让闭包真的多一个包，
// 这是允许的，但必须同时满足两条并记进里程碑记录：
//  1. 新模块自己的依赖闭包是"干净叶子"（只有标准库 / 明确登记的第三方）；
//  2. 这里把上限往上抬一格，并写清"多了谁、为什么"。
//
// 除此之外，清单**只许收缩**——只减表里的条目、不动这个数字。
// M2-C3：`backend/limit/accountwindow` 是同一口径下的新判据模块（自身闭包 = 标准库），
// 按"新模块可 +1"的规则把上限抬到 68。
// M2-C4：`backend/limit/policy` 同口径——权限判据从 `seelebridge/tools` 抽出，是
// **一条进**的新判据模块（自身闭包 = 标准库 + Seele + `contract/dto`，后者本就在表内），
// 因此上限抬到 69。
// M3-S2：`store/root` 同口径——数据根锁 / 原子发布 / 共享读 / 残尾 / `Settings` 从
// `store` 抽出，是**一条进**的基座模块（自身闭包 = 纯标准库，比 `kernel/limit`
// 更干净），因此上限抬到 70。
// M4：`internal/jsonobj` 同口径——LLM 原文的 JSON 容错层从 `seelebridge/json_object.go`
// 抽出成模块级叶子包（自身闭包 = 纯标准库），因此上限抬到 71。
// 同一片里还删掉了 `seelebridge/internal/mapper`（plan §2.10 要求删；它唯一的函数内联进
// 调用方 `runtime_live.go`）——闭包少一个包，上限**跟着降**回 70。
// M4-C（调度器持久化面）：`store/schedule` 同口径——定时任务定义的全局 JSONL 从
// `backend/engine/schedule/persistence.go` 抽出成基座子包（直接依赖 = 标准库 + contract 系），
// 因此上限抬到 71。
// M4-J2a：`backend/engine/obs` 同口径——请求画像与会话遥测从装配器再下沉成叶子观测包
// （直接依赖 = 标准库 + Seele + `internal/telemetry`），因此上限抬到 72。
// M4-J2b：`backend/tool/io/media` 是**域下沉**而不是抽判据——会话媒体与随图
// （原 assemble 的 `runtime_image.go`）带着宿主端口搬进自己的包。它不引入任何新的
// 下游包（只用已在清单内的 `store` / `backend/tool/computer` / `imageattach` /
// `internal/{model,telemetry}`），所以闭包只多它自己一格，上限抬到 73。
// M5-R5：`middle/view/board` 同口径——项目看板的行投影 + 触发表 + 同步器从
// `application/assembly/project_board.go` 抽成中间层模块（自身直接依赖 = 标准库 +
// `store` + `middle/protocol/model` + `contract/dto` + `middle/view/worktable` +
// `kernel/limit`，全在清单内）。此前它是 `application/assembly` 内部的一个文件、
// 不是独立包，因此这是**一条进**的新模块，上限抬到 74。
// 同片还抽走了 `middle/view/board/boardtest`（测试夹具包）：它只被两处用例 import，
// 不在门面闭包里（`go list -deps ./application` 不含测试依赖），故不登记。
// M5-R5c：`middle/view`（视图读数面：诊断文本 / 性能指标 / 运行时投影）同口径——
// 从 `application/assembly` 的三个根文件抽出中间层视图根包（plan §2.4）。此前它们是
// `application/assembly` 内部的文件、不是独立包，因此这是**一条进**的新模块，上限抬到 75。
// 同片还消掉一条越层边：投影形状本来取自身为适配层的 `backend/engine/assemble`，
// 现在直接用契约层 `contract/dto`（闭包规模不变，只是来源改正）。
// M5-R5d：`middle/view/errors`（错误呈现域）同口径——从 `application/assembly` 的两个根文件
// （`error_codes.go` + `error_presentation.go`）抽出中间层视图子包（plan §2.4）。
// 此前它们是 `application/assembly` 内部的文件、不是独立包，因此这是**一条进**的新模块，
// 上限抬到 76。同一片还把跨层判据（错误码 / provider 失败分类 / ReAct 预算哨兵）
// 下沉到 `contract`：它本来就在清单里，闭包规模不变。
// M5-R-limitc：`kernel/limit/tier`（权限档位域）同口径——把 `application/assembly` 的三处散落
// 实现抽成独立模块（plan §2.8），因此是**一条进**的新模块，上限抬到 77。
// M5-R-tool-review：`backend/tool/review`（show_files 落点）同口径——从 `application/assembly`
// 抽成独立模块（plan §2.6），因此是**一条进**的新模块，上限抬到 78。
// M5-R-tool-reference：`backend/tool/reference`（工具结果引用与分页判据）同口径——从
// `application/assembly` 抽成独立模块（plan §2.6），因此是**一条进**的新模块，上限抬到 79。
// M5-R6-residency-preview：`middle/residency`（快照预算的截断判据）同口径——从
// `application/assembly` 抽成中间层叶子模块（plan §2.4），因此是**一条进**的新模块，上限抬到 80。
// M5-R6-history-page：`middle/switch/history`（历史分页的窗口装配判据）同口径——从
// `application/assembly` 抽成中间层叶子模块（plan §2.4），因此是**一条进**的新模块，上限抬到 81。
// M5-R6-session-meta：`middle/switch`（会话展示元数据判据 + 后续切换家族）同口径——从
// `application/assembly` 抽成中间层模块（plan §2.4），因此是**一条进**的新模块，上限抬到 82。
// P21-10（2026-10-17）：`backend/tool/jobs`（异步作业域：作业事件流 + 执行表投影）是**新建**的
// 域包（plan §2.6 的目标落点），装配层（本就在闭包内，见下条 `backend/engine/assemble` 的登记理由）
// 现在 import 它，因此闭包多这一条，上限抬到 83。它与既有登记项不同的一点是：它不是从
// `application/assembly` 抽出来的，而是从**装配层**抽出来的——闭包里的装配层本来就在，抽出来的域包
// 自然跟着进闭包。域包自身只依赖 Seele 的 `event`/`jobs`、`backend/tool/registry` 与 `contract/dto`。
// M5-R6-workspace（2026-10-17）：`middle/switch/workspace`（工作区用例）从
// `application/assembly/workspace_usecase.go` 抽成中间层叶子模块（plan §2.4）。
// 这是一条"从 core 抽出的落点新建"，装配层现在 import 它；新包只依赖
// `contract`/`contract/dto`/`middle/protocol/model` 与窄端口，没有第三方或反向依赖。
// 因此上限抬到 85。
// M-SSH（2026-10-23）：`backend/tool/ssh`（远端执行面的连接基座）进入闭包，上限抬到 86。
// 与前几条不同，它不是"抽出来"的，而是**新能力**：内置工具族多了一个执行面
// （read/write/edit/bash/job_* 可在远端跑），装配层经 `backend/tool/registry`
// 的传输适配间接 import 它。抬高理由与 P21-10 同口径——闭包里的装配层本就在，
// 它新引入的执行面基座自然跟着进闭包；该包只依赖标准库与 vendor 内的
// `golang.org/x/crypto/ssh`，不 import 任何上层包，方向上不构成反向依赖。
// 2026-10-25 teammate 会话硬化：门面新增 `middle/view/sessionaccess`（统一
// View/Chat/Recover 契约）与 `backend/multiagent/agentsession`（WorkItem/子代理
// 独立 DurableHistory 工厂）。两者都是新领域落点，自身不反向依赖 application；
// 按“新模块可 +1”的既有规则，上限从 86 抬到 88。
// BM-002 共享协议下沉：`contract/protocol` 成为门面依赖闭包内的新契约子包。
// 这是一次换落点后的新包登记，且自身只依赖标准库与 `contract/dto`，上限抬到 89。
// P1 Session 包提取（2026-10-26）：`application/session` 承接不拥有 chat 状态的
// Session 应用用例。core 在迁移期仍是门面依赖，因此这是“一条进”的领域包，
// 上限抬到 90；后续兼容退场时会与 core 一起收回。
// AP-085 Reference 包提取（2026-10-26）：`application/reference` 承接
// read_tool_result/read_plan 的纯应用编排。它从 core 抽出且不反向依赖
// application，按“新领域落点可 +1”规则，上限抬到 91。
// AP-086 Conversation Search 包提取（2026-10-26）：
// `application/conversation/search` 承接历史检索工具适配；同样是从 core
// 抽出的领域包，不反向依赖 application，上限按同一规则抬到 92。
// 同一批的 Input Suggestions 与 Observability Perf 包也从 core 抽出；两者都是
// 无状态应用适配，不反向依赖 application，上限按 93、94 递进。
// AP-091/092 包提取：`application/lifecycle` 承接 drain/cancel/shutdown/fault guard，
// `application/policy` 承接角色账号与权限策略。两者均只依赖窄 deps/contract/model，
// 不反向依赖 application/assembly，按新领域落点规则将上限抬到 96。
// AP-094 `application/admin` 承接账号管理适配，只依赖 contract、protocol/model 与
// view/state 的只读投影形状；AP-095 `application/workspace` 承接项目环境、
// Git 查询与批量登记投影。两者都不反向依赖 application/assembly；上限抬到 98。
// AP-096 `application/session/query` 承接只读会话目录与 durable 查询；AP-097
// `application/history` 承接历史分页类型与窗口决策；AP-098
// `application/execution` 承接项目看板查询；AP-101 `application/review` 承接
// 文件审阅请求适配；AP-103 `application/goal` 承接 Goal 路由；AP-107A
// `application/session/cold` 承接冷恢复组件链，上限抬到 104。
// AP-109 `application/admin/scheduler` 承接定时任务应用编排；AP-111
// `application/conversation/context` 承接显式压缩应用编排；AP-112
// `application/conversation` 承接 Queue 应用编排；AP-114
// `application/conversation/edit` 承接 Edit/Fork 组件，上限抬到 108。
// AP-115A `application/execution/toolhooks` 承接 ToolHookBridge，上限抬到 109。
// AP-115B `application/execution/toolrecord` 承接工具记录状态机，上限抬到 110。
// AP-115C1 `application/execution/table` 承接 WorkTable publisher，上限抬到 111。
// AP-115D1 `application/input/command` 承接基础内置命令，上限抬到 112。
// AP-116F1 引入的旧前端转发层已退场，门面闭包随之下调。
// EP-019～EP-025 新增三个 Application 身份门面：`application/event`、
// `application/window` 与 `application/session/viewstate`。它们不迁移状态机，
// 只把 core 对稳定协议/策略类型的直接 import 收口到 Application 边界；
// 每个门面自身继续复用 Middle/Engine 的唯一实现，因此按“新模块可 +1”
// 规则将上限抬到 116。EP-026～EP-033 再新增 switchpolicy、taskcontext
// 与 session/runtime 三个身份门面，同样只重定向稳定类型的消费边界，
// 上限按“新模块可 +1”抬到 119。
// EP-043：SessionState/ViewState 迁入 Application 后，两个 Middle 包退出闭包。
// EP-062：resident/content LRU 从 core 归位 application/session/residency，
// EP-069：Session resume/cold restore/history 归位 application/session/history。
// EP-070：Event Hub 从 Middle 归位 kernel；同时删除 7 个已不在闭包中的 stale
// allowlist 项。EP-071：durable Session fork 归位 application/session/fork，
// 门面闭包按“新模块可 +1”登记到 115。
// Store DDD M1：`store/board` 成为看板投影的领域 owner；`store/internal/textsanitize`
// 是项目摘要与看板 Markdown 共用的纯标准库清洗叶子。两者都是 plan 已确认的
// store 下行落位，不反向依赖 application；按“新模块可 +1”规则把上限抬到 116。
// Store DDD M2：`store/internal/layout` 承接路径、guide、head 信封与模块锁身份，
// 只依赖 store/root 与标准库；按同一规则将上限抬到 117。
// Store DDD M3：`store/artifact` 承接内容寻址资产与派生搜索索引，只向下依赖
// layout/root/contract；按同一规则将上限抬到 118。
// Store DDD M5 首片：`store/session` 承接分片命名与 pending-tail 分类；
// 上限抬到 119。
// Store DDD M7：`store/context` 承接 context/checkpoint 存储机制；上限抬到 120。
// Store DDD M10：`role` / `teamwork` / `workunit` / `record` 已由 typed Stores
// 组合根持有；根兼容包仍 import 这些具体 owner，因此门面闭包新增四个叶子域包，
// 上限按“一条进”的既有规则抬到 124。四包均不反向 import 根 store 或上层。
// Store root shrink（2026-10-28）：`store/project` 承接原根包的 ProjectRecord
// 构建、刷新与 project-known 渲染。它自身只依赖 contract/DTO、store/board、
// textsanitize、store/root 与标准库，是按“新领域落点可 +1”登记的干净 owner。
// P6（wi-p6-arch-gate-repair）：登记三个闭包新增包，上限按"一条进、一条理由"抬到 128：
// `application/assembly/continuation`（da373609，装配条目的落点搬迁，直接依赖全在表内）、
// `kernel/context/draft` 与 `kernel/context/prefixprobe`（6a118560，两个闭包=纯标准库的
// 判据叶子）。三条都在清单里写了理由与跟进项；除这三条外清单未增删。
// 2026-11-02（同轮补漏）：9b692e27「组件图声明面迁出母包」新建
// `application/assembly/componentgraph`，它进了门面闭包却没被上面三条覆盖（改名前后各算
// 一次会漏）。按本表"新模块可 +1（自身闭包不引入新边）"的既有规则登记并抬到 129，
// 理由与跟进项写在那一条登记行里。
const facadeClosureAllowListMax = 136

var facadeClosureAllowList = []string{
	"github.com/RedHuang-0622/seelex/application",
	"github.com/RedHuang-0622/seelex/application/admin",
	"github.com/RedHuang-0622/seelex/application/admin/scheduler",
	"github.com/RedHuang-0622/seelex/application/conversation/search",
	"github.com/RedHuang-0622/seelex/application/conversation",
	"github.com/RedHuang-0622/seelex/application/conversation/context",
	"github.com/RedHuang-0622/seelex/application/conversation/edit",
	// EP-021：Event 协议身份门面；投递与序号仍只有 Middle event 一份。
	"github.com/RedHuang-0622/seelex/application/event",
	"github.com/RedHuang-0622/seelex/application/execution",
	"github.com/RedHuang-0622/seelex/application/execution/table",
	// v20 Board authority split: the table runtime now composes domain-owned
	// actors. Each board package is a clean projection owner; none imports the
	// facade, store, GUI/TUI, or another domain board implementation.
	"github.com/RedHuang-0622/seelex/application/execution/board/boardset",
	"github.com/RedHuang-0622/seelex/application/execution/board/foundation",
	"github.com/RedHuang-0622/seelex/application/execution/board/subagentboard",
	"github.com/RedHuang-0622/seelex/application/execution/board/taskboard",
	"github.com/RedHuang-0622/seelex/application/execution/board/teamworkboard",
	"github.com/RedHuang-0622/seelex/application/execution/board/todoboard",
	// EP-031：Engine Task Context 身份门面。
	"github.com/RedHuang-0622/seelex/application/execution/taskcontext",
	"github.com/RedHuang-0622/seelex/application/execution/toolhooks",
	"github.com/RedHuang-0622/seelex/application/execution/toolrecord",
	"github.com/RedHuang-0622/seelex/application/goal",
	"github.com/RedHuang-0622/seelex/application/history",
	"github.com/RedHuang-0622/seelex/application/input",
	"github.com/RedHuang-0622/seelex/application/input/command",
	// Slash 输入的命令 / Skill / 显式工具三路分发归 Application；assembly 只注入
	// Runtime 执行面与会话持久化回调，前端仍只经 application 门面消费。
	"github.com/RedHuang-0622/seelex/application/input/dispatch",
	// contract/hub 是驱动 / 宿主 / 板共用的纯契约形状；门面投影会消费其 UPID 与
	// 会话 identity，不能为实现层依赖。
	"github.com/RedHuang-0622/seelex/contract/hub",
	"github.com/RedHuang-0622/seelex/application/lifecycle",
	"github.com/RedHuang-0622/seelex/application/observability",
	"github.com/RedHuang-0622/seelex/application/policy",
	"github.com/RedHuang-0622/seelex/application/reference",
	"github.com/RedHuang-0622/seelex/application/review",
	"github.com/RedHuang-0622/seelex/application/session",
	"github.com/RedHuang-0622/seelex/application/session/cold",
	// EP-071：durable Session fork 的 Application owner。
	"github.com/RedHuang-0622/seelex/application/session/fork",
	// EP-069：Session resume/cold restore/history 的 Application owner。
	"github.com/RedHuang-0622/seelex/application/session/history",
	"github.com/RedHuang-0622/seelex/application/session/state",
	"github.com/RedHuang-0622/seelex/application/session/query",
	// EP-033：Engine Session Runtime 身份门面。
	"github.com/RedHuang-0622/seelex/application/session/runtime",
	// EP-062：Session resident/content LRU 的唯一 Application owner。
	"github.com/RedHuang-0622/seelex/application/session/residency",
	// EP-027：Middle session-switch 纯策略身份门面。
	"github.com/RedHuang-0622/seelex/kernel/sessionpolicy",
	// EP-025：View State 身份门面；Snapshot/revision 编排仍只有 Middle state 一份。
	"github.com/RedHuang-0622/seelex/application/session/viewstate",
	// EP-020：Context Window Policy 身份门面；配置与校验仍只有 Engine 一份。
	"github.com/RedHuang-0622/seelex/application/window",
	"github.com/RedHuang-0622/seelex/application/workspace",
	"github.com/RedHuang-0622/seelex/application/assembly",
	// P6 登记（wi-p6-arch-gate-repair）：`application/assembly/continuation` 是
	// da373609「goal 自动续跑生产接线」从 assembly 根文件里抽出的 Application owner
	// （休止点信号 → 续跑派发的编排）。**理由**：它不是新能力层，而是把原本写在
	// `application/assembly` 根文件里的编排整块搬进自己的包；直接依赖
	// = application/{execution,execution/taskcontext,policy,session/state} + contract
	// + kernel/limit，**全部已在本清单里**，闭包方向上不引入任何新边，只多它自己一格。
	// 跟进项：它的 README 由 `wi-p6-pkg-readmes` 补（本条只登记闭包）。
	"github.com/RedHuang-0622/seelex/application/assembly/continuation",
	// 2026-11-02 登记（wi-p6-arch-gate-repair 收尾）：`application/assembly/componentgraph`
	// 是 9b692e27「组件图声明面迁出母包」从 `application/assembly/components.go` 抽出的
	// 声明面（`Components` 七域 + `ProjectBoardSinkPort`）。**理由**：搬的是落点不是语义，
	// 母包从 220 行回到 95 行预算内；它自身闭包的 Seelex 成员全部已在本清单里（母包本来就
	// 依赖它们），闭包方向上不引入新边、也不反向依赖母包，只多它自己一格。
	// 跟进项：`docs/arch/application-middle-backend-boundaries.md` 的组件图一节尚未提到这个
	// 落点，随下一个碰装配面的工作项补；若将来母包预算有余，评估把声明面并回母包。
	"github.com/RedHuang-0622/seelex/application/assembly/componentgraph",
	"github.com/RedHuang-0622/seelex/backend/multiagent/agentsession",
	"github.com/RedHuang-0622/seelex/kernel/react",
	"github.com/RedHuang-0622/seelex/kernel/contextcontrol",
	"github.com/RedHuang-0622/seelex/kernel/context",
	// P6 登记（wi-p6-arch-gate-repair）：`kernel/context/{draft,prefixprobe}` 是
	// 6a118560「完成前缀 L1 与纪元持久化」从 kernel/context 里抽出的两个**纯判据叶子**
	// （draft：草稿帧的哈希/排序；prefixprobe：前缀探针的指纹与匹配）。
	// **理由**：两者自身闭包 = 纯标准库（draft：bytes/context/crypto/sha256/encoding/hex/
	// errors/fmt/sort/sync；prefixprobe：crypto/sha256/encoding/hex/fmt/sort/strings/
	// unicode/utf8），比 `kernel/limit` 更干净，符合本表"新模块可 +1（自身闭包是干净叶子）"
	// 的既有规则。跟进项：两者的 README 由 `wi-p6-pkg-readmes` 补。
	"github.com/RedHuang-0622/seelex/kernel/context/draft",
	"github.com/RedHuang-0622/seelex/kernel/context/prefixprobe",
	"github.com/RedHuang-0622/seelex/kernel/goal",
	"github.com/RedHuang-0622/seelex/kernel/state",
	"github.com/RedHuang-0622/seelex/kernel/prompt",
	"github.com/RedHuang-0622/seelex/backend/multiagent/resume",
	"github.com/RedHuang-0622/seelex/kernel/session",
	"github.com/RedHuang-0622/seelex/application/execution/subagentview",
	"github.com/RedHuang-0622/seelex/middle/view/sessionaccess",
	// M5-R5：项目看板的行投影与同步器（从 application/assembly/project_board.go 抽出）。
	"github.com/RedHuang-0622/seelex/kernel/board",
	// M5-R5d：错误呈现域（原 application/assembly/{error_codes,error_presentation}.go）归位
	// 中间层视图子包（plan §2.4）。**新增登记的理由**：这是一次"换落点 + 落点新建"，
	// 门面闭包里 `application/assembly` 仍在，它引用的呈现包由 core 根文件变成 middle/view/errors，
	// 闭包因此多了这一个包；同一片没有引入任何新的第三方/反向依赖（只依赖 contract 与 Seele/errors）。
	"github.com/RedHuang-0622/seelex/application/errorpresentation",
	// M5-R-limitc：权限档位域归位 limit 板块（plan §2.8）。**新增登记的理由**：这是
	// "把 application/assembly 三处散落实现抽成独立模块"的一次换落点 + 落点新建，门面闭包里
	// `application/assembly` 仍在；新包只依赖 `contract`（词表）与标准库，没有引入第三方或反向依赖。
	"github.com/RedHuang-0622/seelex/kernel/limit/tier",
	// M5-R5c：视图读数面（从 application/assembly/{diagnostics,perf_stats,runtime_projection}.go 抽出）。
	"github.com/RedHuang-0622/seelex/kernel/task",
	"github.com/RedHuang-0622/seelex/application/session/viewstate",
	"github.com/RedHuang-0622/seelex/kernel/worktable",
	// EP-070：Event Hub 唯一实现归入中立 kernel；Middle 路径仅为兼容 facade。
	"github.com/RedHuang-0622/seelex/kernel/event",
	"github.com/RedHuang-0622/seelex/middle/protocol/event",
	"github.com/RedHuang-0622/seelex/middle/protocol/model",
	"github.com/RedHuang-0622/seelex/application/prompt",
	// M2-C3：每账号上下文窗口的判据层（从 seelexctx/window.go 抽出）。
	"github.com/RedHuang-0622/seelex/kernel/limit",
	// M2-C：审批实现从 application/approval 搬到这里——同一份代码换落点，
	// 清单规模不变（等量替换，见 D-M2-11）；契约层因此**少**了 application/approval。
	// M2-B：ReAct 循环上限的判据层（从 application/prompt + wiring/adapters +
	// backend/tool/fork 抽出）。自身闭包 = 标准库，属"干净叶子"新模块。
	"github.com/RedHuang-0622/seelex/kernel/limit/loop",
	// M2-E（plan §2.8）：effort 档位策略表从 application/prompt 拆出。**新增登记的
	// 理由**：prompt 仍承担 EffortManager 的宿主动作，策略表移到 limit/effort 后
	// 闭包多出这一个干净叶子（只依赖 loop + contract/dto），没有引入第三方或反向依赖。
	"github.com/RedHuang-0622/seelex/kernel/limit/effort",
	// M2-C4：权限判据（主体类 / 路由组表 / 规则表 / 档位覆盖 / 工具簇属声明 /
	// 壳类别词表）从 seelebridge/tools 抽出（M2-C4）；执行门当时仍留在 tools，
	// 2026-10-16 M4-T3 整包归位到 backend/tool/registry（包名 registry）。
	"github.com/RedHuang-0622/seelex/backend/limit/policy",
	"github.com/RedHuang-0622/seelex/contract",
	"github.com/RedHuang-0622/seelex/contract/dto",
	// BM-002：共享 wire 形状从 middle/protocol/model 下沉；旧路径以 alias 保留。
	"github.com/RedHuang-0622/seelex/contract/protocol",
	"github.com/RedHuang-0622/seelex/internal/frontmatter",
	"github.com/RedHuang-0622/seelex/kernel/prompt/assets",
	"github.com/RedHuang-0622/seelex/internal/winhide",
	"github.com/RedHuang-0622/seelex/internal/jsonobj",
	// M5-R9：mcpstack 归位到 engine 板块的 mcp 子域（plan §2.5）；原先的
	// `backend/engine/mcp` 已由 MCP 生命周期管理者占用，因此退一档做子包。
	// 同一份代码换落点，属等量替换，清单上限不变。
	"github.com/RedHuang-0622/seelex/backend/engine/mcp/mcpstack",
	"github.com/RedHuang-0622/seelex/backend/engine/assemble",
	"github.com/RedHuang-0622/seelex/backend/engine/obs",
	"github.com/RedHuang-0622/seelex/backend/engine/account",
	"github.com/RedHuang-0622/seelex/backend/tool/fork",
	"github.com/RedHuang-0622/seelex/backend/tool/io/fs",
	"github.com/RedHuang-0622/seelex/backend/tool/io/imageattach",
	// M4-J2b：会话媒体与随图的域下沉（见上限常量处的说明）。
	"github.com/RedHuang-0622/seelex/backend/tool/io/media",
	// M5-R-tool-review：`show_files` 的落点归位 tool 板块（plan §2.6）。**新增登记的理由**：
	// "把 core 的落点抽成独立模块"的一次换落点 + 落点新建；新包只依赖 `contract`/`contract/dto`
	// 与标准库，没有引入第三方或反向依赖。
	"github.com/RedHuang-0622/seelex/backend/tool/review",
	// M5-R-tool-reference：工具结果引用与分页判据归位 tool 板块（plan §2.6）。**新增登记的理由**：
	// "把 core 的判据抽成独立叶子模块"的一次换落点 + 落点新建；新包只依赖 `middle/protocol/model`
	// （已在清单内）与标准库，没有引入第三方或反向依赖。
	// M5-R6-residency-preview：快照预算的截断判据归位中间层常驻/预算落点（plan §2.4 的
	// `middle/residency`，本片建包）。**新增登记的理由**："计算入中间层、取数留宿主"的
	// 换落点 + 落点新建；新包只依赖标准库，没有引入第三方或反向依赖。
	// M5-R6-history-page：历史分页的窗口装配判据归位 `middle/switch/history`（plan §2.4，本片建包）。
	// **新增登记的理由**："把 core 的窗口装配判据抽成中间层叶子模块"的换落点 + 落点新建；
	// 新包只依赖 `middle/protocol/model` 与 `middle/view/state`（都已在清单内），没有引入第三方或反向依赖。
	// M5-R6-session-meta：会话展示元数据的读写判据归位 `middle/switch` 根包（plan §2.4，本片建包）。
	// **新增登记的理由**：换落点 + 落点新建；新包只依赖 `middle/protocol/model`（已在清单内），
	// 存储端口由宿主断言后注入，没有引入第三方或反向依赖。
	"github.com/RedHuang-0622/seelex/kernel/sessionpolicy",
	"github.com/RedHuang-0622/seelex/application/workspace/switch",
	"github.com/RedHuang-0622/seelex/internal/actor",
	"github.com/RedHuang-0622/seelex/internal/config",
	"github.com/RedHuang-0622/seelex/internal/docker",
	"github.com/RedHuang-0622/seelex/internal/model",
	"github.com/RedHuang-0622/seelex/internal/stream",
	"github.com/RedHuang-0622/seelex/internal/telemetry",
	// P22：共享稳定哈希原语（node 会话号 / 账号定序 / 权限主体名）。
	// **等量替换的理由**：三处原各有一份 FNV-1a 实现，收敛为 `internal/stablehash`；
	// 同时删掉了 `backend/tool/plan` 的清单条目。新包只依赖标准库，没有引入第三方
	// 或反向依赖，闭包条数不变。
	"github.com/RedHuang-0622/seelex/internal/stablehash",
	// v20 settings deltas are scoped state patches. One stdlib-only merge
	// implementation is shared by the hub owner and sessiond materialized view.
	"github.com/RedHuang-0622/seelex/internal/jsonpatch",
	"github.com/RedHuang-0622/seelex/backend/engine/mcp",
	"github.com/RedHuang-0622/seelex/backend/tool/node",
	// M5-R9：这里是 Runtime 的插件可见性投影缓存，原先就装在
	// `backend/engine/plugin` 目录里；plugin 生命周期包从仓库顶层归位到同一个
	// 目录后，缓存退到子包 `backend/engine/plugin/visibility`（包名 plugin →
	// visibility）。同一份代码换落点，属等量替换，清单上限不变。
	"github.com/RedHuang-0622/seelex/backend/engine/plugin/visibility",
	// M5-R9：skill 从仓库顶层归位到 engine 板块（plan §2.5）。同一份代码换落点，
	// 属"一条出一条进"的等量替换，清单上限不变。
	"github.com/RedHuang-0622/seelex/backend/engine/skill",
	"github.com/RedHuang-0622/seelex/backend/engine/schedule",
	"github.com/RedHuang-0622/seelex/backend/limit/gate",
	"github.com/RedHuang-0622/seelex/backend/multiagent/subagent",
	"github.com/RedHuang-0622/seelex/backend/tool/task",
	"github.com/RedHuang-0622/seelex/backend/multiagent/teamwork",
	"github.com/RedHuang-0622/seelex/backend/tool/registry",
	// P21-10：异步作业域（作业生命周期事件流 + 后台执行表投影），plan §2.6 的目标落点。
	// **新增登记的理由**：该域的两面原在装配层（`backend/engine/assemble` 的 jobs_events /
	// runtime_async），装配层已在闭包内 ⇒ 抽出来的域包跟着进闭包，属"一条进"的换落点；
	// 域包自身是干净叶子（只依赖 Seele `event`/`jobs`、`backend/tool/registry`、`contract/dto`）。
	"github.com/RedHuang-0622/seelex/backend/tool/jobs",
	// M4-1/M7：backend/tool/computer 已随 media 媒体结构体下沉退出门面闭包（1 出），
	// 等量替换为已进入门面闭包的 kernel/limit/profile（1 进），上限 facadeClosureAllowListMax 不变。
	"github.com/RedHuang-0622/seelex/kernel/limit/profile",
	"github.com/RedHuang-0622/seelex/backend/tool/worktree",
	"github.com/RedHuang-0622/seelex/backend/workunit",
	"github.com/RedHuang-0622/seelex/backend/engine/context/seelectx",
	"github.com/RedHuang-0622/seelex/backend/engine/context/seelectx/compactor",
	"github.com/RedHuang-0622/seelex/backend/engine/context/seelectx/lifecycle",
	"github.com/RedHuang-0622/seelex/backend/engine/context/seelectx/memory",
	"github.com/RedHuang-0622/seelex/backend/engine/context/seelectx/merger",
	"github.com/RedHuang-0622/seelex/backend/engine/context/seelectx/provider",
	"github.com/RedHuang-0622/seelex/backend/engine/context/seelectx/search",
	"github.com/RedHuang-0622/seelex/backend/engine/context/seelectx/snapshot",
	"github.com/RedHuang-0622/seelex/backend/engine/context/seelectx/tokens",
	"github.com/RedHuang-0622/seelex/store",
	// 不可变 tool result/blob/media 与派生搜索索引的领域 owner。
	"github.com/RedHuang-0622/seelex/store/artifact",
	"github.com/RedHuang-0622/seelex/store/session",
	"github.com/RedHuang-0622/seelex/store/context",
	// M3-S2：会话存储的基座机制（数据根锁 / 进程存活 / 共享读 / 原子发布 / 残尾 /
	// Settings）从 store 抽出。同一份代码换落点，属"新模块可 +1"，且自身
	// 闭包是纯标准库（`go list -deps ./store/root` 除自身外无带点的包）。
	"github.com/RedHuang-0622/seelex/store/root",
	"github.com/RedHuang-0622/seelex/store/schedule",
	// M1：项目看板追加/折叠/压实/路径锁/Markdown 的领域 owner。自身只依赖
	// contract/dto、store/root、textsanitize 与标准库。
	"github.com/RedHuang-0622/seelex/store/board",
	"github.com/RedHuang-0622/seelex/store/project",
	// M10 typed Stores：各领域 owner 由组合根装配，消费者持有窄端口。
	"github.com/RedHuang-0622/seelex/store/record",
	"github.com/RedHuang-0622/seelex/store/role",
	"github.com/RedHuang-0622/seelex/store/teamwork",
	"github.com/RedHuang-0622/seelex/store/workunit",
	// 项目摘要与看板 Markdown 共用的清洗叶子，只有标准库依赖。
	"github.com/RedHuang-0622/seelex/store/internal/textsanitize",
	// 会话路径、guide、head 信封/checksum 与模块锁身份的唯一机制实现。
	"github.com/RedHuang-0622/seelex/store/internal/layout",
	// M-SSH：远端执行面的连接基座（Dial / 认证 / 主机指纹 / 探针 / 远端作业）。
	// **新增登记的理由**：它不是一个新能力层，而是"内置工具族的第二个执行面"——
	// 门面闭包里的 `backend/tool/registry` 与 `backend/engine/assemble` 都要 import 它
	// 才能把工具调用打到远端。自身只依赖标准库与 `golang.org/x/crypto/ssh`（vendor 内），
	// 不 import 本仓库任何上层包，闭包方向上不构成反向依赖。
	"github.com/RedHuang-0622/seelex/backend/tool/ssh",
}

// contractClosureAllowList 是契约层传递闭包里的**全部非 stdlib** 包（2026-10-17 实测）。
//
// P3 已把实现依赖清干净：引擎历史写面改用 `contract.EngineMessage`，
// `SearchHistory` 改用 `dto.SearchResult`，`NodeContextSnapshot` 改用
// `dto.ContextSnapshot`——`Seele/types`、`store`、`seelectx/*` 与全部第三方包
// 都已离开闭包。剩下的 4 个全是**纯形状包**：协议词汇
// `middle/protocol/{model,event}`（plan §1.3 I1 允许的零依赖协议层）与契约自身。
//
// 与 facadeClosureAllowListMax 同理：这张表**只许缩小**，契约层新增任何非 stdlib
// 依赖都必须先删条旧条目（即先做减法），不允许直接顶到上限以上。
// BM-002 后新增 `contract/protocol` 自身这一格；它是 contract 的模式子包，
// 依赖仍只有标准库与 contract/dto。上限由 4 调整为 5。
//
// P6（wi-p6-arch-gate-repair）：登记 `contract/hub` 自身这一格（880dba08 建立，
// P1–P5 期间长成 17 个文件）。**先定性再登记**，实测口径如下：
//   - 它不对应"契约引入了实现依赖"：`go list -deps ./contract`（不含 `...`）**没有**
//     contract/hub，全仓没有任何 contract 包 import 它（只有它自己的用例）；
//   - 它出现在闭包里，唯一原因是判据的匹配式是 `./contract/...`——枚举结果包含
//     contract 自己的子包，而清单是"全体包"口径；
//   - 它自己的闭包 = 标准库 + `contract/dto`（已在表内），零第三方、零实现包；
//     包注释写的"只依赖标准库"对传递闭包而言成立。
//
// 因此这条不是"往契约里引实现"，而是**契约层新增了一个协议词汇包**（本来该在
// contract 里的东西），按本表既有规则（BM-002 给 contract/protocol 开的那一格）
// 等量登记：上限 4 → 5，条目写清它是什么。**这条需要 leader 复核**——若坚持
// "字面意义的删依赖"，唯一路径是把 contract/hub 并回 contract/protocol（约 90 处
// import 重写 + 包名冲突），我判断不该在门禁修复轮里做（见本轮报告）。
const contractClosureAllowListMax = 5

var contractClosureAllowList = []string{
	"github.com/RedHuang-0622/seelex/contract",
	"github.com/RedHuang-0622/seelex/contract/dto",
	"github.com/RedHuang-0622/seelex/contract/protocol",
	// 控制板/驱动/宿主的线协议词汇（UPID、方法名、帧、读面、孤儿处置）：
	// 纯形状包，闭包 = 标准库 + contract/dto，不 import 任何实现包。
	"github.com/RedHuang-0622/seelex/contract/hub",
	"github.com/RedHuang-0622/seelex/kernel/event",
}

// frontendDirectImportAllowList 是四个前端入口的**直接** import 允许清单（只许收缩）。
//
// 为什么用"直接"而不是"传递闭包"：前端 import 门面，门面今天仍传递依赖
// application/assembly → seelebridge/store/seelexctx，所以"前端传递闭包 ⊆ 门面"
// 在 M5 门面收窄之前**物理上不可能成立**。plan §1.2 对前端写的是"明确禁止：直接
// import store/engine/tool/limit"，本用例按直接依赖钉这条边界；传递闭包要等 M5。
var frontendDirectImportAllowList = map[string][]string{
	"./gui": {
		"github.com/RedHuang-0622/seelex/application",
		// D-M1-2：纯数据形状，plan 口径暂列允许项，M5 门面收窄时统一裁决。
		"github.com/RedHuang-0622/seelex/middle/protocol/model",
		"github.com/RedHuang-0622/seelex/contract/dto",
		"github.com/RedHuang-0622/seelex/gui/terminal",
		// W1 契约搬家（`ab21a4fa`）：gui 的 32 个端口声明搬进 `driver/port`，
		// `gui/dependencies.go` 退化为再导出（`type X = port.X`）——前端**直接**
		// import 端口包是 W1 的本意，不是越层边：board-migration-plan.md §0.1
		// 「GUI 不应有后端逻辑……前端只认 `driver/port`」，§1.1「新的 port 接口
		// 一律落在 `driver/port`，GUI/TUI/headless 三方共用，不允许任何一个前端
		// 在自己的包内再声明一遍同形接口」。D18 单独记了 `Subscribe*` 为什么**没搬**。
		// 本条文案里的"经门面"指 plan §1.2 的 application 门面口径；端口层是契约，
		// 不是门面背后的实现——实现由 boot 注入（D20：适配器在 boot 侧一行转发）。
		"github.com/RedHuang-0622/seelex/driver/port",
		// split 快照投影使用 contract/protocol 真身，窗口缓存复用 driver/boardview。
		"github.com/RedHuang-0622/seelex/contract/protocol",
		"github.com/RedHuang-0622/seelex/driver/boardview",
		// 以下是**既有债务**（2026-12-10 F1 按"先登记、带收缩里程碑"处理，
		// 不等于认可这类边）：它们在本轮之前就已存在，此前清单没有兜住；一律只减不增。
		// 新增 import 仍然会红——这张表不提供宽限。
		//
		// ① contract/hub：`bridge_dots.go` / `bridge_telemetry.go` / `driver_stubs.go`
		// 的 Wails 方法直接返回 hub 线协议回执形状（DotListResult /
		// TelemetryStatusResult / DotCancelDispatchResult…）。它本身是契约层（纯形状），
		// 不是实现包，但前端"只认 driver/port + 门面"的口径下仍是越层边。
		// **收缩里程碑**：把这些回执形状声明到 `driver/port`（或由门面再导出），
		// gui 改认端口后删本条；届时同批跑本用例确认没有别的 hub 引用。
		"github.com/RedHuang-0622/seelex/contract/hub",
		// ② kernel/session：`driver_deps.go` 的 projectDurableRows 复用唯一投影
		// `ProjectConversationEvents`（一条 tool_call 事件 1→N 展开成 assistant 正文/
		// 思考 + K 条带 Arguments 的工具行）。自己再写一份就是第二份投影判据
		// （AGENTS.md §8），所以本轮不复制。**收缩里程碑**：该投影经 `driver/port`
		// 或 Application 门面暴露后改认端口，import 随之删除；迁移完成前只许减。
		"github.com/RedHuang-0622/seelex/kernel/session",
	},
	"./headless": {
		"github.com/RedHuang-0622/seelex/application",
		// D-M1-6：headless RPC 透传 goal 域的请求/响应形状；随 P3（goal 请求形状
		// 契约化）收口。headless 已从 gui 拆出（P7），这条边不再挂在 gui 上。
		"github.com/RedHuang-0622/seelex/kernel/goal",
		"github.com/RedHuang-0622/seelex/contract/dto",
		// split headless 直接消费统一端口；事件投影使用 kernel/event 的订阅活对象。
		"github.com/RedHuang-0622/seelex/driver/port",
		"github.com/RedHuang-0622/seelex/driver/boardview",
		"github.com/RedHuang-0622/seelex/kernel/event",
	},
	// P6 架构裁决（2026-11-07，走契约方向）：TUI 直接消费契约层，不再经 `application`
	// 门面。依据 docs/2026-11-03-tui-driver-ports/README.md「驱动只能认契约」；
	// 传递闭包由 test/tui_imports_test.go 的判据 1 = 0 另把一道。
	"./tui": {
		"github.com/RedHuang-0622/seelex/contract/dto",
		"github.com/RedHuang-0622/seelex/contract/protocol",
		// contract/hub 是**契约层**（类型/方法名/错误码），不是实现层：子代理读面
		// （Alt+S 面板，wi-m3-front/wi-m3-wire）的行内字段逐字取 `hub.SubsessionSummary`，
		// 与 `test/TestTUIDependsOnlyOnContractLayers` 允许的闭包一致
		// （contract/{dto,hub,protocol} + kernel/event）。实现层仍然 0。
		"github.com/RedHuang-0622/seelex/contract/hub",
		"github.com/RedHuang-0622/seelex/kernel/event",
		"github.com/RedHuang-0622/seelex/tui/splash",
		// W1 契约搬家（`ab21a4fa`）：TUI 的 11 个端口声明搬进 `driver/port`，
		// `tui/dependencies.go` 退化为再导出。依据与登记口径同 ./gui 那条（plan §0.1 /
		// §1.1：端口只许一处声明，三方共用）。包装层不属于这条边——`boot` 是装配，
		// 由新判据 TestFrontendDoesNotImportDriverImplementation 挡。
		"github.com/RedHuang-0622/seelex/driver/port",
		// TUI 的 split 驱动客户端复用共享视图缓存。
		"github.com/RedHuang-0622/seelex/driver/boardview",
	},
	"./console": {
		"github.com/RedHuang-0622/seelex/application",
		// D-M1-7 已收口：BashDiagnosticEvent 形状下沉 contract/dto，console 只经门面 + 契约。
		"github.com/RedHuang-0622/seelex/contract/dto",
	},
}

// TestFacadeDependencyClosureRatchet 钉 I1：门面闭包里的 Seelex 包只许收缩。
func TestFacadeDependencyClosureRatchet(t *testing.T) {
	if len(facadeClosureAllowList) > facadeClosureAllowListMax {
		t.Errorf("facadeClosureAllowList 有 %d 条，超过上限 %d：这张表只许收缩。"+
			"搬迁换落点允许等量替换（一条出、一条进）并在记录里给出差集，"+
			"不允许净增长", len(facadeClosureAllowList), facadeClosureAllowListMax)
	}
	allow := stringSet(facadeClosureAllowList)
	var unexpected []string
	for _, dependency := range goListDependencies(t, facadePackage) {
		if !strings.HasPrefix(dependency, seelexModulePrefix) {
			continue
		}
		if _, ok := allow[dependency]; !ok {
			unexpected = append(unexpected, dependency)
		}
	}
	if len(unexpected) > 0 {
		sort.Strings(unexpected)
		t.Errorf("门面依赖闭包新增了未登记的 Seelex 包（plan §1.3 I1 只许收缩）：\n  %s\n"+
			"要么改掉这条依赖，要么在 facadeClosureAllowList 里登记并说明理由（新增登记是例外，不是常态）",
			strings.Join(unexpected, "\n  "))
	}
}

// TestContractDependencyClosureIsStdlibOrAllowlisted 钉 plan §4 M1 的退出条件之一：
// 契约层依赖闭包 = stdlib；现状由 contractClosureAllowList 钉住（D-M1-1）。
func TestContractDependencyClosureIsStdlibOrAllowlisted(t *testing.T) {
	if len(contractClosureAllowList) > contractClosureAllowListMax {
		t.Errorf("contractClosureAllowList 有 %d 条，超过上限 %d：契约层的目标闭包是 stdlib，"+
			"这张表只许收缩、不许净增长", len(contractClosureAllowList), contractClosureAllowListMax)
	}
	allow := stringSet(contractClosureAllowList)
	var unexpected []string
	for _, dependency := range goListDependencies(t, contractPackage) {
		if isStdlib(dependency) {
			continue
		}
		if _, ok := allow[dependency]; !ok {
			unexpected = append(unexpected, dependency)
		}
	}
	if len(unexpected) > 0 {
		sort.Strings(unexpected)
		t.Errorf("契约层闭包新增了非 stdlib 依赖（plan §1.2：contract 允许依赖只有 stdlib）：\n  %s",
			strings.Join(unexpected, "\n  "))
	}
}

// TestFrontendDirectImportsStayInsideFacade 钉 I2：三个前端入口直接 import 的 Seelex 包。
func TestFrontendDirectImportsStayInsideFacade(t *testing.T) {
	for frontend, allowList := range frontendDirectImportAllowList {
		allow := stringSet(allowList)
		var unexpected []string
		for _, imported := range goListDirectImports(t, frontend) {
			if !strings.HasPrefix(imported, seelexModulePrefix) {
				continue
			}
			if _, ok := allow[imported]; !ok {
				unexpected = append(unexpected, imported)
			}
		}
		if len(unexpected) > 0 {
			sort.Strings(unexpected)
			t.Errorf("%s 直接 import 了门面之外的 Seelex 包：\n  %s\n"+
				"前端只能经门面消费状态（plan §1.2；越层边清单见 §3.3）",
				frontend, strings.Join(unexpected, "\n  "))
		}
	}
}

// TestFrontendDoesNotImportDriverImplementation 钉住 W1 搬家时那条**余下的**边界：
// 前端可以消费 `driver/port`（端口 = 契约，W1 的本意），但不得 import 端口的
// **实现与装配**——`driver/hubclient`（板侧客户端）与 `boot`（组合根）。
//
// 为什么这条必须与上面两条同批存在：把 `driver/port` 加进 allowed 之后，"消费端口"
// 与"拿实现"在清单上长得一样（都是 `driver/...`）。若只放宽不加钉，下一次有人
// 图省事直接 `hubclient.New(...)`，清单里只多一行、没有一条门禁会红——这正是
// plan §5.4「一手放宽一手加钉」要防的形态。
func TestFrontendDoesNotImportDriverImplementation(t *testing.T) {
	forbidden := []string{
		"github.com/RedHuang-0622/seelex/driver/hubclient",
		"github.com/RedHuang-0622/seelex/boot",
	}
	for _, frontend := range []string{"./gui", "./tui", "./headless", "./console"} {
		imported := stringSet(goListDirectImports(t, frontend))
		for _, path := range forbidden {
			if _, ok := imported[path]; ok {
				t.Errorf("%s 直接 import 了 %s：前端只消费 driver/port 的接口，"+
					"实现与装配只出现在 boot（board-migration-plan.md §0.1 / §1.1；"+
					"W1 记账见 WORK-PLAN.md §3 W1）", frontend, path)
			}
		}
	}
}

// TestGUIHasNoDirectBackendImports 钉 plan §4 M1 的退出条件「前端 4 条越层边消失」。
//
// 与上一条的区别：这条钉的是**具体那 4 条边**（§3.3 点名的 store /
// seelexctx / seelexctx/search / seelebridge），任何一条回来都直接失败，且报错文案
// 指向当初的删除清单，避免"允许清单被人手放宽"把回归掩盖掉。
func TestGUIHasNoDirectBackendImports(t *testing.T) {
	forbidden := []string{
		"github.com/RedHuang-0622/seelex/store",
		"github.com/RedHuang-0622/seelex/backend/engine/context/seelectx",
		"github.com/RedHuang-0622/seelex/backend/engine/context/seelectx/search",
		"github.com/RedHuang-0622/seelex/backend/engine/assemble",
	}
	imported := stringSet(goListDirectImports(t, "./gui"))
	for _, path := range forbidden {
		if _, ok := imported[path]; ok {
			t.Errorf("./gui 又直接 import 了 %s：这 4 条越层边已在 M1-C 删除，"+
				"GUI 必须经门面再导出消费（见 m1-record.md §3.4 的删除清单）", path)
		}
	}
}

// TestFacadeHasNoConstructors 钉 I3：门面包内不得出现 func New*。
func TestFacadeHasNoConstructors(t *testing.T) {
	for _, path := range packageGoFiles(t, filepath.Join(repoRoot(), "application")) {
		parsed, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		for _, decl := range parsed.Decls {
			function, ok := decl.(*ast.FuncDecl)
			if !ok || function.Recv != nil {
				continue
			}
			if strings.HasPrefix(function.Name.Name, "New") {
				t.Errorf("%s 定义了构造函数 %s：门面不持有构造函数（I3），"+
					"构造只发生在 wiring/（plan §1.3 ④ / §2.2）", filepath.Base(path), function.Name.Name)
			}
		}
	}
}

// facadeOwnContractTypes 是门面**故意新造**的入站契约类型（不是搬迁来的别名）：
// plan §1.3 的 ③「用例方法面收窄成五组窄接口」要求能力接口声明在门面里。
// EP-046C 后这些接口的事实源是 `application/faces_api.go`，core 不再定义第二套。
// 除这些入站契约且来自纯 DTO/port 的接口外，门面导出的类型仍必须是别名。
var facadeOwnContractTypes = map[string]bool{
	"ViewFace":                 true,
	"CommandFace":              true,
	"PolicyFace":               true,
	"QueueFace":                true,
	"ConversationAPI":          true,
	"SessionAPI":               true,
	"ExecutionQueryAPI":        true,
	"WorkItemQueryAPI":         true,
	"TeammateQueryAPI":         true,
	"SubagentQueryAPI":         true,
	"TranscriptQueryAPI":       true,
	"ExecutionCommandAPI":      true,
	"WorkspaceAPI":             true,
	"GoalAPI":                  true,
	"PolicyAPI":                true,
	"AdminAPI":                 true,
	"RoleAPI":                  true,
	"SubagentAPI":              true,
	"StateAPI":                 true,
	"QueueAPI":                 true,
	"LifecycleAPI":             true,
	"SessionQuery":             true,
	"ConversationHistoryQuery": true,
}

// TestFacadeKeepsTypeIdentityByAlias 钉 I4：门面导出的每个类型都必须是别名
// （`type X = Y`），搬迁不得产生新的类型身份——只有 `facadeOwnContractTypes`
// 里那四个窄接口是门面自己的契约类型。
func TestFacadeKeepsTypeIdentityByAlias(t *testing.T) {
	for _, path := range packageGoFiles(t, filepath.Join(repoRoot(), "application")) {
		parsed, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		for _, decl := range parsed.Decls {
			generic, ok := decl.(*ast.GenDecl)
			if !ok || generic.Tok != token.TYPE {
				continue
			}
			for _, spec := range generic.Specs {
				typeSpec, ok := spec.(*ast.TypeSpec)
				if !ok || typeSpec.Assign.IsValid() {
					continue
				}
				if facadeOwnContractTypes[typeSpec.Name.Name] {
					continue
				}
				t.Errorf("%s 定义了新类型 %s（不是 `type X = Y` 别名）："+
					"门面必须保形，前端才能零改动（I4）", filepath.Base(path), typeSpec.Name.Name)
			}
		}
	}
}

// ── 工具 ──────────────────────────────────────────────────────────────

// goListDependencies 返回 `go list -deps <pattern>` 的包路径集合（stdout 逐行）。
func goListDependencies(t *testing.T, pattern string) []string {
	t.Helper()
	return runGoList(t, "list", "-deps", pattern)
}

// goListDirectImports 返回 `go list -f {{.Imports}} <pattern>` 的直接 import 集合。
// 用 .Imports（不含测试文件的 import）而不是 -deps：本用例钉的是生产代码的依赖边。
func goListDirectImports(t *testing.T, pattern string) []string {
	t.Helper()
	output := runGoList(t, "list", "-f", "{{.Imports}}", pattern)
	fields := make([]string, 0, len(output))
	for _, line := range output {
		for _, field := range strings.Fields(line) {
			fields = append(fields, field)
		}
	}
	return fields
}

// goListTestImports 返回 `go list -f {{.TestImports}} {{.XTestImports}} <pattern>` 的集合。
// 与 goListDirectImports 互补：这条专门看**测试文件**的 import（I6 的第二半）。
func goListTestImports(t *testing.T, pattern string) []string {
	t.Helper()
	output := runGoList(t, "list", "-f",
		"{{range .TestImports}}{{.}} {{end}}{{range .XTestImports}}{{.}}{{end}}", pattern)
	fields := make([]string, 0, len(output))
	for _, line := range output {
		for _, field := range strings.Fields(line) {
			fields = append(fields, field)
		}
	}
	return fields
}

// runGoList 在仓库根目录执行 go list 并把 stdout 按行返回。
//
// 为什么用 `go list` 而不是自己解析源码：`go list` 会按当前平台的 build tags
// 过滤文件——手工解析会把 main_windows.go 之类平台文件的 import 也算进来，
// 让门禁在别的平台上误报。
func runGoList(t *testing.T, args ...string) []string {
	t.Helper()
	command := exec.Command("go", args...)
	command.Dir = repoRoot()
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("go %s 失败: %v\n%s", strings.Join(args, " "), err, output)
	}
	var lines []string
	for _, line := range strings.Split(string(output), "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

// packageGoFiles 返回目录下的非测试 .go 文件（生产面）。
func packageGoFiles(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read %s: %v", dir, err)
	}
	var files []string
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		files = append(files, filepath.Join(dir, name))
	}
	return files
}

// isStdlib 按 Go 的约定判定：import 路径第一段不含 "." 即为标准库
// （第三方域名、`gopkg.in`、`go.opentelemetry.io` 都含 "."）。`vendor/...`
// 同样被判为 stdlib——它们是工具链随附的标准库 vendored 副本，不是本仓库的依赖选择。
func isStdlib(importPath string) bool {
	first, _, _ := strings.Cut(importPath, "/")
	return !strings.Contains(first, ".")
}

func stringSet(values []string) map[string]struct{} {
	set := make(map[string]struct{}, len(values))
	for _, value := range values {
		set[value] = struct{}{}
	}
	return set
}
