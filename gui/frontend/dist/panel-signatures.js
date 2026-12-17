// panel-signatures.js — 面板渲染的**输入签名**（幂等判据的唯一口径）。
//
// 生态位：纯函数、零 DOM。`app.js` 的 `writePanelHTML` 用这里给出的签名判断
// "这份快照对某个面板的输入变了没有"：签名相同就不写 `innerHTML`——不改 DOM
// 身份、不重播入场、不丢焦点/滚动位置，也不让整页闪一下（FRONTEND-CONSTITUTION
// §1.4「动效只属于实际变化的最小区域」、§3.2「不每个 chunk 重建整条消息」）。
//
// 约定（与既有签名同一套，不引入第二套哈希/序列化习惯）：
//   - 一段签名 = 该面板**实际渲染的字段**按固定顺序拼进 parts 数组，`\u0001` 分隔
//     （同 chat-view.js 的 messageQueueSignature、conversation-view.js 的
//     conversationRenderSignature、conversation-wheel.js 的 inputIndexSignature）；
//   - 不 `JSON.stringify` 整个对象：字段表之外的变化不参与判定，因此每个签名
//     函数必须把它那一屏会显示的字段写全（漏字段 = 面板停在旧值）；
//   - 一个面板一个签名函数。右栏概览这类"输入面 = 整份快照投影"的组合面例外：
//     它的子面渲染件本身就是纯字符串函数，输出串即该子面的完整展示事实，
//     手写字段表必然漏字段，因此签名直接取子渲染件输出（见
//     rightOverviewRender 的说明）。
//
// 写入侧（app.js 的 writePanelHTML）只做一件事：`签名未变 → 不碰 DOM`；
// 写入前再比一次现有 `innerHTML`（chat-view.js 既有惯例），签名漏字段时
// 宁可多写一次也不漏画。

import {
  approvalCardFooter,
  approvalCardRows,
  executionSectionHtml,
  interactionNoticeLines
} from "./interaction-card.js";
import {
  computeRightOverviewMeta,
  renderRightCapsuleSummary,
  renderRightIslandSummary
} from "./right-overview.js";
import { normalizeTelemetryConfig } from "./telemetry-panel.js";
import { currentProfile, desktopToggleAppliesTo, profileHint, profileOptions } from "./permission-profile.js";

const FIELD = "\u0001";

function signature(parts) {
  return (Array.isArray(parts) ? parts : []).join(FIELD);
}

function scalar(value) {
  if (value === null || value === undefined) return "";
  if (typeof value === "boolean") return value ? "1" : "0";
  if (typeof value === "number") return Number.isFinite(value) ? String(value) : "";
  return String(value);
}

function list(values, map = item => scalar(item)) {
  return (Array.isArray(values) ? values : []).map(map).join("\u0002");
}

// runtimeRenderSignature 是运行细节（#runtime-details 四行 dl）与权限四模式
// 芯片组（#perm-profile-group）的输入签名。芯片每帧重写会丢掉键盘焦点（无状态
// 内容却重建按钮），而它就在 composer 上方，属于"静止元素"。
export function runtimeRenderSignature(runtime = {}) {
  const options = profileOptions(runtime);
  const profile = currentProfile(runtime);
  return signature([
    scalar(runtime?.model),
    scalar(runtime?.provider),
    scalar(runtime?.plugin),
    scalar(Array.isArray(runtime?.visible_tools) ? runtime.visible_tools.length : 0),
    options.map(option => signature([
      scalar(option.id),
      scalar(option.label),
      scalar(option.short),
      scalar(option.active),
      scalar(profileHint(option.id, runtime))
    ])).join("\u0002"),
    scalar(profile),
    scalar(desktopToggleAppliesTo(profile)),
    scalar(runtime?.allow_desktop)
  ]);
}

// sessionsRenderSignature 是左栏会话列表的输入签名。
//
// 覆盖 sessionRow / renderSessionGroups 会显示的全部事实：行序、会话 id、原始
// 行名（重名编号按渲染顺序算）、解析后的展示标题（别名 > 行名 > 标题记忆 >
// 未命名）、状态点读出的事实（status / approval / unread / failure）、置顶、
// 时间与 token 读数、工作区分组与重名尾号、折叠态、恢复中、⋯ 菜单开合。
// 客户端本地视图态（折叠 / 菜单 / 恢复中）也进签名：它们变化时必须重画这一屏，
// 不能因为"快照没变"把用户刚点的折叠吞掉。
export function sessionsRenderSignature({
  items = [],
  currentID = "",
  displayOf = () => "",
  statusFactsOf = () => null,
  sessionWorkspaces = {},
  workspaceNames = new Map(),
  workspaceNameCounts = new Map(),
  collapsedKeys = [],
  resumingSessionID = "",
  openSessionMenu = ""
} = {}) {
  const rows = items.map(session => {
    const id = scalar(session?.id);
    const facts = statusFactsOf(session) || {};
    return signature([
      id,
      scalar(session?.name),
      scalar(displayOf(session)),
      scalar(session?.status),
      scalar(session?.meta?.pinned),
      scalar(session?.updated_at),
      scalar(session?.token_count),
      scalar(facts.status),
      scalar(facts.approvalCount ?? session?.approval_count),
      scalar(facts.unread),
      scalar(facts.failureKind),
      scalar(sessionWorkspaces?.[id]),
      id === scalar(resumingSessionID) ? "resuming" : "",
      id === scalar(openSessionMenu) ? "menu" : ""
    ]);
  });
  const workspaces = [...(workspaceNames instanceof Map ? workspaceNames : new Map())]
    .map(([id, name]) => signature([scalar(id), scalar(name), scalar(workspaceNameCounts?.get?.(scalar(name)))]))
    .sort()
    .join("\u0002");
  return signature([
    scalar(currentID),
    scalar(items.length),
    rows.join("\u0002"),
    workspaces,
    list([...collapsedKeys].map(scalar).sort())
  ]);
}

// pluginsRenderSignature 是左栏「插件 Skill」列表 + 插件管理头的输入签名。
// 列表行显示：插件名、来源徽标（kind/label/note）、随包 Skill 数、选中/当前；
// 管理头显示：选中插件名/描述/来源/随包 Skill 数。
export function pluginsRenderSignature(runtime = {}, selectedPlugin = "") {
  const plugins = Array.isArray(runtime?.plugins) ? runtime.plugins : [];
  const rows = plugins.map(plugin => signature([
    scalar(plugin?.name),
    scalar(plugin?.description),
    scalar(plugin?.source_kind),
    scalar(plugin?.source_url),
    scalar(plugin?.source_root),
    scalar(Array.isArray(plugin?.skills) ? plugin.skills.length : 0)
  ]));
  return signature([
    scalar(runtime?.plugin),
    scalar(selectedPlugin),
    rows.join("\u0002")
  ]);
}

// pluginSkillsRenderSignature 是插件页 Skill 目录（#skill-list）的输入签名：
// 行只显示 Skill 名与描述，空态文案随所选插件变化。
export function pluginSkillsRenderSignature(skills = [], emptyText = "") {
  const rows = (Array.isArray(skills) ? skills : []).map(skill => signature([
    scalar(skill?.name),
    scalar(skill?.description)
  ]));
  return signature([scalar(emptyText), rows.join("\u0002")]);
}

// accountsRenderSignature 是设置页账户列表的输入签名：账户行（名称 / 供应商 /
// 模型 / 角色 / 不可用）与当前生效账户，加上停留的供应商分组（本地视图态）。
// 右栏账户栏（#account-list）与设置中心只读概览（#settings-account-overview）
// 共用这一份签名，各自按 host 记忆。
export function accountsRenderSignature(runtime = {}, activeProvider = "") {
  const accounts = Array.isArray(runtime?.accounts) ? runtime.accounts : [];
  const rows = accounts.map(account => signature([
    scalar(account?.name),
    scalar(account?.provider),
    scalar(account?.model),
    scalar(account?.role),
    scalar(account?.disabled)
  ]));
  return signature([
    scalar(runtime?.account),
    scalar(activeProvider),
    rows.join("\u0002")
  ]);
}

// contextUsageRenderSignature 是右栏上下文用量面板的输入签名：占比条与图例
// 只读 renderContextUsageBar 的输入（usage 的窗口/分段/缓存/压缩读数 + 压缩
// 耗时样本环），面板头部的占比徽标同源（同一份 window/zones）。
export function contextUsageRenderSignature(snapshot = {}) {
  const usage = snapshot?.runtime?.context_usage;
  if (!usage?.available) return "unavailable";
  const zones = Array.isArray(usage.zones) ? usage.zones : [];
  const stats = snapshot?.runtime?.context_compaction_stats || null;
  return signature([
    scalar(usage.window),
    zones.map(zone => signature([
      scalar(zone?.kind),
      scalar(zone?.tokens),
      scalar(zone?.injected)
    ])).join("\u0002"),
    scalar(usage.estimated_prompt ?? usage.estimated),
    scalar(usage.actual_prompt),
    scalar(usage.used_tokens ?? usage.used),
    scalar(usage.safety_gap),
    scalar(usage.budget),
    scalar(usage.hard_line),
    scalar(usage.cached_input_tokens),
    scalar(usage.cache_creation_input_tokens),
    scalar(usage.cache_hit_ratio),
    list(usage.prefix_miss_fields),
    scalar(usage.compact_seq),
    scalar(usage.counter),
    stats ? signature([scalar(stats.samples), scalar(stats.p50_ms), scalar(stats.p90_ms), scalar(stats.p99_ms)]) : ""
  ]);
}

// projectStatusRenderSignature 是右栏「状态」遥测卡的输入签名：开关/勾选指标
// 决定卡片结构，sample（外挂监控读数）决定数值；sidecar 未发首帧时回落到快照
// 会话计数（running / resident）与驻留上限。
export function projectStatusRenderSignature({ snapshot = {}, running = false, config = null, sample = null } = {}) {
  const cfg = normalizeTelemetryConfig(config);
  const sessions = Array.isArray(snapshot?.sessions) ? snapshot.sessions : [];
  const memory = sample?.memory && typeof sample.memory === "object" ? sample.memory : {};
  const sessionMemory = memory.sessions_mb && typeof memory.sessions_mb === "object"
    ? Object.entries(memory.sessions_mb).sort(([a], [b]) => a.localeCompare(b))
    : [];
  return signature([
    scalar(cfg.enabled),
    list(cfg.metrics),
    scalar(running),
    scalar(sample?.seq),
    scalar(sample?.ttft_ms),
    scalar(sample?.cache_hit_pct),
    scalar(sample?.running_sessions),
    scalar(sample?.lru_pool?.current),
    scalar(sample?.lru_pool?.limit),
    scalar(memory.hub_mb),
    scalar(memory.gui_mb),
    scalar(memory.dot_mb),
    sessionMemory.map(([id, mb]) => signature([scalar(id), scalar(mb)])).join("\u0002"),
    scalar(sessions.filter(session => session?.running).length),
    scalar(sessions.filter(session => session?.resident).length),
    scalar(snapshot?.runtime?.limits?.resident_sessions)
  ]);
}

// interactionRenderSignature 是审批卡的输入签名。卡片正文来自 proposal 的
// 「四问 + 影响面 + 依据/代价/到期/幂等键」行投影与底部来由，执行面徽标来自
// execution，diff 证据面来自 diff_paths——签名复用这些既有纯函数，不再手写
// 第二份字段表（它们就是卡片真正读的字段）。
//
// diffPaths 由调用方用 diff-view.js 的 diffTargetsFromInteraction 折好传入：
// "哪些路径算合法目标"的判据只在 diff-view.js 一处（H1 接线纪律：diff 渲染
// 与目标掰形只有 app.js 那条通道），签名只消费结果，不复制判据。
//
// notice 是这张卡**此刻的状态说明**（提交被拒 / 已失效 / 已提交未结案，见
// interaction-card.js 的 interactionNoticeHtml）：它画在卡片正文里，所以必须进
// 签名——不进的话"无 → 有"这一帧会被判等吃掉，用户永远看不到那句说明。
export function interactionRenderSignature(interaction, { diffPaths = [], notice = null } = {}) {
  if (!interaction || typeof interaction !== "object") return "";
  const proposal = interaction.proposal && typeof interaction.proposal === "object"
    ? interaction.proposal
    : null;
  const rows = proposal
    ? approvalCardRows(proposal).map(row => signature([
      scalar(row.field),
      scalar(row.label),
      scalar(row.value),
      scalar(row.grade),
      scalar(row.gradeViolation)
    ])).join("\u0002")
    : "";
  return signature([
    scalar(interaction.id),
    scalar(interaction.kind),
    scalar(interaction.tool_name),
    scalar(interaction.risk),
    scalar(interaction.title),
    scalar(interaction.question),
    scalar(interaction.preview),
    proposal ? "proposal" : "missing",
    rows,
    proposal ? scalar(approvalCardFooter(proposal)) : "",
    executionSectionHtml(interaction.execution || null),
    (Array.isArray(interaction.options) ? interaction.options : []).map(option => signature([
      scalar(option?.id),
      scalar(option?.label),
      scalar(option?.style)
    ])).join("\u0002"),
    list(diffPaths),
    interactionNoticeLines(notice).join("\u0003")
  ]);
}

// rightOverviewRender 预计算右栏概览的三个子面及其**签名**。
//
// 右栏概览的输入面是整份快照投影（goal / 上下文用量 / 看板 / 子代理 / 后台任务）
// 加工作区变更视图：手写一份字段表必然漏字段，漏了就停在旧值（比多写一次更糟）。
// 三个子渲染件都是纯字符串函数，输出串就是该子面的完整展示事实——因此这里
// 一次性算出 `html`，并把同一个串当作该子面的签名。胶囊/浮岛/五个导航读数
// 各自独立判定，一个子面变化不会连坐其它子面。
export function rightOverviewRender(data = {}) {
  const capsule = renderRightCapsuleSummary({ changes: data?.changes });
  const island = renderRightIslandSummary({
    snapshot: data?.snapshot,
    changes: data?.changes,
    sessionTitle: data?.sessionTitle
  });
  const meta = computeRightOverviewMeta({ snapshot: data?.snapshot, changes: data?.changes });
  return {
    capsule: { signature: capsule, html: capsule },
    island: { signature: island, html: island },
    meta: {
      changes: { signature: meta.changesMetaHtml, html: meta.changesMetaHtml },
      files: { signature: meta.filesMetaHtml, html: meta.filesMetaHtml },
      todo: { signature: meta.todoMetaHtml, html: meta.todoMetaHtml },
      subagent: { signature: meta.subagentMetaHtml, html: meta.subagentMetaHtml },
      jobs: { signature: meta.jobsMetaHtml, html: meta.jobsMetaHtml }
    }
  };
}

export { signature as panelSignatureParts };
