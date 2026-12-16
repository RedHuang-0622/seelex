// session-status.js — 会话状态点的**唯一派生器** + 会话状态的**全局表**（纯模块、零 DOM 依赖）。
//
// 设计事实源：docs/2026-12-10-session-status-indicator/plan.md。
//
// 三层职责，各自只有一份实现：
//   1. 派生（deriveSessionTone / sessionToneLabel）：把后端权威事实
//      （`SessionInfo.status` / `approval_count` + 后续的 `unread` / `failure_kind`）
//      折成「一个语义色点 + 一个精确词」。渲染层不得再写第二份 `if status === ...`
//      判断——那是会漂移的第二套状态映射（FRONTEND-CONSTITUTION §7.3）。
//   2. 全局表（createSessionStatusTable 里的 `committedRows`）：会话 ID → 状态行，
//      整个前端只有这一份"每个会话现在什么状态"的记录。
//   3. L1 内存读写 + 串行落表：写先进 L1（同 tick 可读，渲染期不必等落表），再由
//      **单写者 FIFO** 一次一格地落进全局表。写作方有两个（目录刷新 / 当前会话实时
//      事实），落表顺序 = 写入顺序，因此收敛确定，不会被后到的旧事实盖掉。
//
// 刻意不做的事：不从对话正文推断状态（`contract/protocol.SessionInfo` 是唯一事实源）、
// 不持有 DOM、不做持久化（未读/失败事实属于后端，见 plan §4 M2）。

// pending（名下有在跑的下级、自己没有在飞回合）与 running/queued/restoring 同属
// "忙"的语气：会话仍在推进，只是推进者在下级。词表仍由 contract/dto 给出。
const RUNNING_STATUSES = new Set(["running", "queued", "restoring", "pending"]);
const AWAITING_STATUS = "awaiting_approval";

// 状态点的 5 种语气（tone）。颜色本身只在 styles.css 的 `--status-*` token 上，
// 这里只给"是哪一种"，不给色值。
export const SESSION_TONE = Object.freeze({
  AWAITING: "awaiting",
  RUNNING: "running",
  FAILED: "failed",
  UNREAD: "unread",
  IDLE: "idle"
});

// SESSION_TONE_LABELS 是每种语气的兜底可访问名称（新增 tone 不接线会在用例里红）。
export const SESSION_TONE_LABELS = Object.freeze({
  [SESSION_TONE.AWAITING]: "等待你的决策",
  [SESSION_TONE.RUNNING]: "进行中",
  [SESSION_TONE.FAILED]: "执行失败（模型原因）",
  [SESSION_TONE.UNREAD]: "已完成，未读",
  [SESSION_TONE.IDLE]: "空闲"
});

// SESSION_DOT_STATUSES 是**由状态点表达**的 status 词（颜色 + 精确词）。
// SESSION_CHIP_STATUSES 是状态点表达不了的词，仍用文字徽标。
// 两个集合必须互斥：同一状态不许既有色点又有徽标（低装饰密度，宪法 §0.2-6）。
export const SESSION_DOT_STATUSES = Object.freeze([AWAITING_STATUS, ...RUNNING_STATUSES]);
export const SESSION_CHIP_STATUSES = Object.freeze(["draft", "archived"]);

// 精确词表：颜色负责粗粒度（忙 / 等你 / 未读 / 挂了），文字负责精确词。
const STATUS_LABELS = Object.freeze({
  [AWAITING_STATUS]: "等待你的决策",
  running: "进行中",
  queued: "排队中",
  restoring: "恢复中",
  pending: "等待中",
  draft: "草稿",
  archived: "已归档"
});

function escapeHtml(text) {
  return String(text ?? "")
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;")
    .replace(/'/g, "&#39;");
}

function normalizeStatus(status) {
  return String(status ?? "").trim().toLowerCase();
}

function approvalCountOf(facts) {
  const raw = facts?.approvalCount !== undefined ? facts.approvalCount : facts?.approval_count;
  const value = Math.trunc(Number(raw ?? 0));
  return Number.isFinite(value) && value > 0 ? value : 0;
}

function failureKindOf(facts) {
  const raw = facts?.failureKind !== undefined ? facts.failureKind : facts?.failure_kind;
  return String(raw ?? "").trim();
}

// deriveSessionTone 是状态点颜色的**唯一判据**。优先级即介入紧迫度：
//   等决策 > 在跑 > 失败 > 未读 > 空闲。
// 为什么失败压过未读：跑挂了的回合用户也没看，但红点比绿点多一条信息（要不要重试）。
export function deriveSessionTone(facts = {}) {
  const status = normalizeStatus(facts?.status);
  if (status === AWAITING_STATUS || approvalCountOf(facts) > 0) return SESSION_TONE.AWAITING;
  if (RUNNING_STATUSES.has(status)) return SESSION_TONE.RUNNING;
  if (failureKindOf(facts) !== "") return SESSION_TONE.FAILED;
  if (Boolean(facts?.unread)) return SESSION_TONE.UNREAD;
  return SESSION_TONE.IDLE;
}

// unreadSuffix 把**正交事实**"未读"并进一个已经由颜色表达的语气词里。
//
// 为什么需要它：颜色只能画**一种**语气（优先级裁决在 deriveSessionTone，未读排在
// 忙态之后），所以"进行中 + 未读"这一行的色点只能画成忙态的蓝。词不能跟着被吞——
// 否则读屏用户与视觉用户一样分不开"进行中"与"进行中，而且有没看过的新内容"。
function unreadSuffix(label, facts) {
  return Boolean(facts?.unread) ? `${label} · 未读` : label;
}

// sessionToneLabel 给出状态点的可访问名称：精确词优先（排队中 / 恢复中 / 草稿 / 已归档），
// 没有精确词时退回该语气的兜底词。它只服务"这一行现在是什么状态"，不参与颜色判定。
export function sessionToneLabel(facts = {}) {
  const status = normalizeStatus(facts?.status);
  if (status === AWAITING_STATUS || approvalCountOf(facts) > 0) return STATUS_LABELS[AWAITING_STATUS];
  if (STATUS_LABELS[status]) {
    // 忙家族（进行中 / 排队中 / 恢复中 / 等待中）的精确词会压掉未读，所以这一支
    // 必须把未读并进去。草稿 / 已归档不是状态点表达的语气（走文字徽标），不并。
    return RUNNING_STATUSES.has(status) ? unreadSuffix(STATUS_LABELS[status], facts) : STATUS_LABELS[status];
  }
  return SESSION_TONE_LABELS[deriveSessionTone(facts)] || SESSION_TONE_LABELS[SESSION_TONE.IDLE];
}

// renderSessionDot 把状态事实渲染成一个语义色点。
//
// 刻意静止：只有"颜色"承载状态（宪法 A08：状态从 running 切到 done/failed 只换语义色，
// 不使用弹跳/呼吸/扫光）。因此这里不输出 data-motion-*，也不带着动画属性——
// 静止行上持续播放的循环动画是宪法 §1.5 的禁止项。
//
// 未读是**正交事实**：tone 只画一种颜色（优先级裁决 `awaiting > running > failed >
// unread > idle` 不变），但"这一格还有没看过的内容"不该因为 status 还属于忙家族
// 就整条消失——所以并排输出一个独立标记 `data-session-unread="true"`，由 CSS 在
// 既有语义色上叠一枚静止光环（颜色仍是 is-${tone}）。tone 已经是 unread 时不重复
// 标记：绿点本身就是未读。
export function renderSessionDot(facts = {}) {
  const tone = deriveSessionTone(facts);
  const label = escapeHtml(sessionToneLabel(facts));
  const unreadMark = tone !== SESSION_TONE.UNREAD && Boolean(facts?.unread)
    ? ' data-session-unread="true"'
    : "";
  return `<span class="session-status-dot is-${tone}"${unreadMark} role="img" aria-label="${label}" data-session-tone="${tone}"></span>`;
}

// ── 当前视图会话的实时事实（第二个写作方）──────────────────────
//
// 后端对视图会话不发 sessions.changed（publishSessionStateChanged 提前返回），
// 运行态/审批只经会话级增量到达。目录行因此永远停在旧值——行首点会把「正在等你
// 拍板」报成「空闲」。这里把增量载荷折成状态行事实，写入面仍只有全局表那一份。
//
// 判据与后端 sessionstate.ProjectVisibleStatus 同序：审批 > 运行 > 排队 > 空闲
// （队列只按 chat.queued_count 投影，运行中的回合优先报「进行中」）。
const APPROVAL_INTERACTION_KIND = "approval";

function queuedCountOf(chat) {
  const raw = chat?.queued_count !== undefined ? chat.queued_count : chat?.queuedCount;
  const value = Math.trunc(Number(raw ?? 0));
  return Number.isFinite(value) && value > 0 ? value : 0;
}

function isApprovalInteraction(interaction) {
  return Boolean(
    interaction
    && typeof interaction === "object"
    && normalizeStatus(interaction.kind) === APPROVAL_INTERACTION_KIND
  );
}

// liveStatusFacts 把当前视图会话的实时事实折成**状态行事实**（不做颜色/文案）。
//
//   { chat: ChatState, interaction: Interaction|null } → { status, approvalCount? }
//
// 返回的是 mergeFacts 的输入而不是整行：approvalCount 缺席表示"这条事实不提审批"，
// 合并时保留既有值。三种情况：
//   1. 审批卡在场（kind === "approval"）→ 等决策 + 1 条待批（黄点压过运行态）；
//   2. 非审批类单格交互（选择会话 / 切换账号）→ 只报运行态，不动审批事实；
//   3. 没有卡（interaction.closed / 快照无卡）→ 显式 approvalCount: 0，清掉黄点。
export function liveStatusFacts({ chat = null, interaction = null } = {}) {
  const status = chat?.running === true ? "running" : queuedCountOf(chat) > 0 ? "queued" : "idle";
  if (isApprovalInteraction(interaction)) {
    return { status: AWAITING_STATUS, approvalCount: 1 };
  }
  if (interaction && typeof interaction === "object") {
    return { status };
  }
  return { status, approvalCount: 0 };
}

// mergeFacts 是**合并**而不是整行替换：没给的字段保留原值（目录刷新只带 status，
// 实时事实只带 unread 时不会互相抹掉）。返回新对象，已落表的历史行因此不会被就地改写。
function mergeFacts(previous, facts) {
  const next = {
    status: previous?.status || "",
    approvalCount: previous?.approvalCount || 0,
    unread: Boolean(previous?.unread),
    failureKind: previous?.failureKind || ""
  };
  if (facts?.status !== undefined) next.status = normalizeStatus(facts.status);
  if (facts?.approvalCount !== undefined || facts?.approval_count !== undefined) {
    next.approvalCount = approvalCountOf(facts);
  }
  if (facts?.unread !== undefined) next.unread = Boolean(facts.unread);
  if (facts?.failureKind !== undefined || facts?.failure_kind !== undefined) {
    next.failureKind = failureKindOf(facts);
  }
  return next;
}

// createSessionStatusTable 建一份"会话 → 状态行"的全局表，并给出 L1 读写面。
//
// 用法（唯一调用方：app.js 的 renderSessions + sessionRow）：
//
//   const table = createSessionStatusTable();
//   table.writeRows(snapshot.sessions);  // 目录事实进 L1
//   table.prune(visibleIDs);             // 内存有界
//   table.drain();                       // 串行落全局表
//   table.read(sessionID);               // 渲染期读穿 L1
export function createSessionStatusTable() {
  // 全局表：已落表的记录（唯一一份"每个会话现在什么状态"）。
  const committedRows = new Map();
  // L1：内存读写面。写入先落这里，落表后仍然保留（读面永远是最新值）。
  const l1 = new Map();
  // 串行落表的 FIFO：按首次写入排队，同一 ID 只排一次。
  const order = [];
  const queued = new Set();
  let flushing = false;

  function enqueue(sessionID) {
    if (queued.has(sessionID)) return;
    queued.add(sessionID);
    order.push(sessionID);
  }

  function write(sessionID, facts) {
    const key = String(sessionID ?? "").trim();
    if (key === "" || !facts || typeof facts !== "object") return false;
    l1.set(key, mergeFacts(l1.get(key) || committedRows.get(key) || null, facts));
    enqueue(key);
    return true;
  }

  // writeRows 把**目录行**（权威 session.list 行）写进表。
  //
  // 兼容规则（新旧 hub 的区分）：新 hub 的读时投影**总是**同时产出 status /
  // approval_count / unread / failure_kind 四格（状态事实 owner = hub）。因此
  // `status` 在场就表示"这一行来自会算状态事实的板"，此时缺省的 unread /
  // failure_kind 是**真正的空值**（跑完看过 / 没有失败），必须清掉旧值——否则
  // 用户重试清空 failure_kind 后红点永远不消失（wire 用 omitempty，空值不上线）。
  //
  // 旧 hub / 未上报的行没有 status：缺字段只表示"这条事实没提"，保留实时增量
  // 合并出的值（灰点），不伪造。
  function writeRows(rows) {
    let written = 0;
    for (const row of Array.isArray(rows) ? rows : []) {
      if (!row || typeof row !== "object") continue;
      const authoritative = row.status !== undefined;
      const facts = { status: row.status };
      if (authoritative) {
        // 四格一起给出：缺省 = 空值（0 / false / ""），显式覆盖旧值。
        facts.approvalCount = row.approval_count !== undefined
          ? row.approval_count
          : row.approvalCount !== undefined ? row.approvalCount : 0;
        facts.unread = Boolean(row.unread);
        facts.failureKind = failureKindOf({
          failureKind: row.failure_kind !== undefined ? row.failure_kind : row.failureKind
        });
      } else {
        // 旧板子：只提交它真的带来的格，缺字段保留既有值。
        if (row.approval_count !== undefined || row.approvalCount !== undefined) {
          facts.approvalCount = row.approval_count !== undefined ? row.approval_count : row.approvalCount;
        }
        if (row.unread !== undefined) facts.unread = row.unread;
        if (row.failure_kind !== undefined || row.failureKind !== undefined) {
          facts.failureKind = row.failure_kind !== undefined ? row.failure_kind : row.failureKind;
        }
      }
      if (write(row.id, facts)) written += 1;
    }
    return written;
  }

  // read 是渲染期唯一的读口：先 L1（最新），再全局表（已落表的历史行）。
  function read(sessionID) {
    const key = String(sessionID ?? "").trim();
    if (key === "") return null;
    return l1.get(key) || committedRows.get(key) || null;
  }

  function committed(sessionID) {
    return committedRows.get(String(sessionID ?? "").trim()) || null;
  }

  function committedIDs() {
    return [...committedRows.keys()];
  }

  function pending() {
    return queued.size;
  }

  // drain 是**单写者**：一次 pop 一个会话，落实到全局表后再 pop 下一个。
  // 重入保护（flushing）：落表过程中再次 write 只会进下一轮 FIFO，不会与当前轮交错，
  // 也不会丢——这正是"串行更新全局表"的含义。
  function drain() {
    if (flushing) return 0;
    flushing = true;
    let applied = 0;
    try {
      while (order.length > 0) {
        const sessionID = order.shift();
        queued.delete(sessionID);
        const row = l1.get(sessionID);
        if (!row) continue; // 已被 prune 的会话不再落表
        committedRows.set(sessionID, row);
        applied += 1;
      }
    } finally {
      flushing = false;
    }
    return applied;
  }

  // prune 让内存有界：只保留仍然在册的会话（目录刷新后删掉的会话不留行）。
  function prune(keepIDs) {
    const keep = new Set(
      (Array.isArray(keepIDs) ? keepIDs : []).map(id => String(id ?? "").trim()).filter(Boolean)
    );
    let dropped = 0;
    for (const key of [...l1.keys()]) {
      if (keep.has(key)) continue;
      l1.delete(key);
      dropped += 1;
    }
    for (const key of [...committedRows.keys()]) {
      if (keep.has(key)) continue;
      committedRows.delete(key);
    }
    return dropped;
  }

  return { write, writeRows, read, committed, committedIDs, pending, drain, prune };
}
