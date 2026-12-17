export const SUPPORTED_PROTOCOL_VERSION = 1;

const INCREMENTAL_KINDS = new Set([
  "message.added", "message.delta", "tool.started", "tool.completed",
  "subagent.changed", "subagent.tool.started", "subagent.tool.completed",
  "teammate.tool.started", "teammate.tool.completed",
  "chat.changed", "runtime.changed", "board.changed", "task.changed",
  "interaction.opened", "interaction.closed", "team.changed", "compaction.progress",
  "browser.projection",
  "turn.started", "item.delta", "error",
  // dot.send（v26）：master 的 IM 发送面（im_send 工具发布、im 驱动消费）。
  // GUI 不消费它的内容——登记为透传增量是让它**不触发整份刷新**（未知 kind
  // 会走 refreshResult，master 每发一条 IM 消息 GUI 就全量重拉一次）。
  "dot.send"
]);

// PROCESS_KINDS 是进程级事件（G2/M2）：不带会话归属（session_id 必空），
// 投递给全部订阅。白名单之外的 kind 一律视为会话级：session_id 必须与当前
// 视图快照的 session.id 精确匹配——空 sid 不再作为会话事件的通配。
const PROCESS_KINDS = new Set(["resync.required", "app.exit_requested", "sessions.changed"]);

const MAX_FRONTEND_NODE_TOOL_EVENTS = 100;

export function belongsToView(event, snapshot) {
  if (!event || typeof event !== "object") return false;
  if (PROCESS_KINDS.has(event.kind)) {
    return !event.session_id;
  }
  const eventSession = event.session_id;
  // 过渡期：草稿/存量事件可能尚缺 sid（投递端已按订阅键过滤），G4 早分配
  // SID 后服务端保证会话类事件必带 sid，此处再收紧为缺失即拒。
  if (!eventSession) return true;
  const viewSession = (snapshot && snapshot.session && snapshot.session.id) || "";
  return eventSession === viewSession;
}

export function validateSnapshot(snapshot) {
  if (!snapshot || typeof snapshot !== "object") throw new Error("GUI snapshot 无效");
  assertProtocol(snapshot.protocol_version, "Snapshot");
  if (!Array.isArray(snapshot.conversation)) throw new Error("GUI snapshot 缺少 conversation");
  composeSnapshotBoards(snapshot, snapshot.runtime?.boards);
  return snapshot;
}

export function applyEvent(snapshot, event, lastSeq = 0, snapshotRevisionFloor = 0) {
  if (!event || typeof event !== "object") return refreshResult(snapshot, lastSeq);
  try {
    assertProtocol(event.protocol_version, "Event");
  } catch (error) {
    return { snapshot, lastSeq, needsRefresh: false, error };
  }
  const seq = Number(event.delivery_seq || 0);
  // G2/M2：会话级事件带 sid 时必须归属当前视图会话；进程级事件不得带 sid。
  // 投递端已按订阅键过滤，此处只做防御性硬校验。视图外的事件（会话切换
  // 竞态中旧订阅/旧视图的迟到事件）对本订阅的连续性没有意义：丢弃且**不
  // 推进水位**——推进会把新订阅从 1 重计的 delivery_seq 吞成“重复”，使切换
  // 后的正文冻结在基线（时而灵时不灵）；也不整份刷新（正常切换由权威基线
  // 负责）。
  if (!belongsToView(event, snapshot)) {
    return { snapshot, lastSeq, needsRefresh: false, dropped: true };
  }
  // 权威对齐事件（resync.required）**先于** delivery_seq 的连续性/去重判定处理：它是
  // 宿主的指令（"整份重拉，并把水位抬到我给你的这个序号"），不是内容事件。宿主在重放
  // 窗口补不齐缺口时发它，其 delivery_seq 就是本订阅的投递水位——可能等于、甚至小于
  // 渲染层已应用的水位（渲染层可能已应用更高序号，或刚换过订阅）。若先走
  // `seq <= lastSeq` 的重复判定，它会被当成迟到事件静默吞掉：整份重拉永远不发生，
  // 视图停在旧内容上，而"不需要补投"这个结论还会被回执坐实（宿主据此停止重推）。
  if (event.kind === "resync.required") return refreshResult(snapshot, seq);
  // 连续性只按 delivery_seq（本订阅内的投递序号）判定：会话归属由 application
  // 在投递端过滤，全局 seq 因此必然跳号，跳号不代表丢事件；缺口才是。
  if (!seq || (lastSeq && seq > lastSeq + 1)) {
    // 刻意不推进 lastSeq：宿主会先按 delivery_seq 增量补取这段缺口（C4），
    // 补得齐就不必整份重拉快照。gapSeq 是补不齐时重拉后要落到的水位。
    return { snapshot, lastSeq, needsRefresh: true, gap: true, gapSeq: Math.max(lastSeq, seq) };
  }
  if (lastSeq && seq <= lastSeq) return { snapshot, lastSeq, needsRefresh: false };
  const revision = Number(event.revision || 0);
  if (!snapshot || !INCREMENTAL_KINDS.has(event.kind)) {
    // A full-snapshot notification is only useful while it can advance the
    // applied revision. Once an already-newer snapshot is loaded, delayed
    // notices must be consumed without launching another load; otherwise a
    // tool-heavy turn turns every queued notice into a refresh storm.
    if (event.kind === "snapshot.changed" && revision &&
      revision <= Number(snapshotRevisionFloor || 0)) {
      return { snapshot, lastSeq: seq, needsRefresh: false };
    }
    return refreshResult(snapshot, seq);
  }
  // 陈旧 revision 过滤：
  // - 对 message.delta / message.added 等内容增量，<= floor 表示已包含在当前权威快照内，
  //   重复应用会叠字（如 AB → ABB）；
  // - 对回合生命周期控制事件与幂等状态投影事件（chat.changed / turn.* / tool.* /
  //   runtime.changed / subagent.* / board.changed / task.changed），同 revision（=== floor）
  //   可能是快照落地后的最新状态跃迁，只有严格低于 floor（<）才算陈旧丢弃，防止对话区与
  //   右栏状态面板停滞。
  const isLifecycleOrStateEvent = event.kind === "chat.changed" ||
    event.kind === "turn.started" ||
    event.kind === "turn.completed" ||
    event.kind === "turn.interrupted" ||
    event.kind === "turn.failed" ||
    event.kind === "tool.started" ||
    event.kind === "tool.completed" ||
    event.kind === "runtime.changed" ||
    event.kind === "subagent.changed" ||
    event.kind === "subagent.tool.started" ||
    event.kind === "subagent.tool.completed" ||
    event.kind === "board.changed" ||
    event.kind === "task.changed";
  if (revision && (isLifecycleOrStateEvent
    ? revision < Number(snapshotRevisionFloor || 0)
    : revision <= Number(snapshotRevisionFloor || 0))) {
    return { snapshot, lastSeq: seq, needsRefresh: false };
  }

  const payload = decodePayload(event.payload);
  const next = cloneSnapshot(snapshot, event.revision);
  const stats = {};
  const applied = applyIncremental(next, event, payload, stats);
  return applied
    ? { snapshot: next, lastSeq: seq, needsRefresh: false, changed: event.kind, payload, provisionalRemoved: stats.provisionalRemoved || 0 }
    : refreshResult(snapshot, seq);
}

// applyIncremental 应用单条增量事件；stats 是本条事件的诊断出参（纯诊断，
// 不参与业务状态）：provisionalRemoved = message.added(user) 清理掉的
// turn:*:user 临时行条数，供 client-state 探针观察"临时行被权威清理"的频率。
function applyIncremental(snapshot, event, payload, stats = {}) {
  switch (event.kind) {
  case "turn.started":
    if (!payload?.turn_id) return false;
    // sessiond 的 raw turn event 是最低延迟通道：turn.on 受理后第一帧就到。
    // 在等模型首 token 的窗口里，先把用户输入和 running 态画出来。
    snapshot.chat = {
      ...(snapshot.chat || {}),
      running: true,
      request_id: String(payload.turn_id),
      queued_count: Number(snapshot.chat?.queued_count || 0)
    };
    if (typeof payload.input === "string" && payload.input !== "") {
      snapshot.conversation = upsertMessage(snapshot.conversation, {
        id: `turn:${payload.turn_id}:user`,
        role: "user",
        content: payload.input
      });
    }
    return true;
  case "item.delta": {
    if (!payload?.turn_id || typeof payload.delta !== "string" || payload.delta === "") return false;
    // 首个 delta 同时建立 assistant 占位，之后只做正文 patch。终局
    // turn.completed 会触发权威快照刷新，以持久 message_id 替换临时行。
    const id = `turn:${payload.turn_id}:assistant`;
    const index = snapshot.conversation.findIndex(message => message?.id === id);
    if (index < 0) {
      snapshot.conversation = [...snapshot.conversation, {
        id,
        role: "assistant",
        content: payload.delta
      }];
    } else {
      const next = [...snapshot.conversation];
      next[index] = { ...next[index], content: (next[index].content || "") + payload.delta };
      snapshot.conversation = next;
    }
    return true;
  }
  case "message.added":
    if (!payload?.id) return false;
    // `turn.started` paints a provisional user row before persistence. The
    // authoritative user row replaces every provisional identity belonging to
    // the same live request in-place (preserving user-before-assistant order
    // when item.delta has already created turn:<turn_id>:assistant). Envelope
    // request_id can drift on queued promotion, so event.request_id alone
    // leaves turn:<turn_id>:user behind.
    {
      const windowedMissing = historyWindowed(snapshot) && !hasMessage(snapshot.conversation, payload.id);
      let replacedProvisional = false;
      if (payload.role === "user") {
        // 单一身份源（M2）：载荷 turn_id（新宿主与信封同值，publishStart/Publish
        // 负责写入）。载荷在场即短路——每一轮的权威行只清自己那一轮的
        // turn:*:user 临时行，跨轮交错不会误删下一轮的队列临时行。
        // 载荷缺席（旧宿主）沿链兜底：信封 request_id → chat.request_id
        // （晋升窗口里信封漂移时，只有 chat.request_id 还认得临时行）。
        // 判据只有这一条优先级链、这一处实现；不再混拼四处来源。
        const payloadTurn = String(payload.turn_id || "").trim();
        const turnIDs = new Set();
        if (payloadTurn !== "") {
          turnIDs.add(payloadTurn);
        } else {
          const envelopeTurn = String(event.request_id || "").trim();
          const chatTurn = String(snapshot.chat?.request_id || "").trim();
          if (envelopeTurn !== "") turnIDs.add(envelopeTurn);
          if (chatTurn !== "") turnIDs.add(chatTurn);
        }
        const alreadyPresent = hasMessage(snapshot.conversation, payload.id);
        const nextConversation = [];
        let removed = 0;
        for (const message of snapshot.conversation || []) {
          const id = String(message?.id || "");
          const isMatchingProvisional = id.startsWith("turn:") && id.endsWith(":user") &&
            turnIDs.has(id.slice("turn:".length, id.length - ":user".length));
          if (isMatchingProvisional) {
            removed += 1;
            if (!replacedProvisional && !windowedMissing && !alreadyPresent) {
              nextConversation.push(payload);
              replacedProvisional = true;
            }
            continue;
          }
          nextConversation.push(message);
        }
        snapshot.conversation = nextConversation;
        stats.provisionalRemoved = removed;
      }
      if (windowedMissing) return true;
      if (!replacedProvisional) {
        snapshot.conversation = upsertMessage(snapshot.conversation, payload);
      }
      flushPendingDeltasForSnapshot(snapshot, payload.id);
      return true;
    }
  case "tool.started":
  case "tool.completed":
    if (!payload?.id) return false;
    // 窗口游标（total_messages / history_offset / has_more_history）与截断都是
    // 后端 view_state 的投影：reducer 只 upsert 消息，下一次 snapshot.changed
    // 会带回权威窗口，客户端不再复刻这份规则。
    // 例外：窗口已离开尾部（用户回看更早历史）时，窗口之外的新消息不能
    // 追加到列表末尾——那会在窗口与尾部之间插出断层。它由「回到最新」的
    // 基线刷新带回；此处只把事件记为已应用。
    if (historyWindowed(snapshot) && !hasMessage(snapshot.conversation, payload.id)) return true;
    snapshot.conversation = upsertMessage(snapshot.conversation, payload);
    flushPendingDeltasForSnapshot(snapshot, payload.id);
    return true;
  case "message.delta":
    return appendMessageDelta(snapshot, payload);
  case "chat.changed":
    // 运行态只有后端能说：ChatState 整体替换，客户端不自造 running/request_id。
    // 终态失败（ChatState.Error）随这份载荷就位，对话尾部由 renderChatActivity
    // 按"非运行 + error 在场"呈现。
    if (!payload || typeof payload !== "object") return false;
    snapshot.chat = payload;
    return true;
  case "error":
    // 终态失败通知（contract/protocol EventError，载荷 {message}）：权威状态已由
    // 它前面的 chat.changed（整份 ChatState 含 error 字段，turn_publication.Publish
    // 的发布序）带到，这条本体是"给人看的一次性失败原因"，不是快照失效信号——
    // 按 team.changed 同口径透传 kind（onIncremental 弹提示），不打穿成整份重拉。
    if (!payload || typeof payload !== "object") return false;
    return true;
  case "subagent.changed":
    return applySubagentChanged(snapshot, payload);
  case "subagent.tool.started":
  case "subagent.tool.completed":
    return applySubagentToolEvent(snapshot, payload);
  case "teammate.tool.started":
    case "dot.send":
    // master 的 IM 发送面（v26）：载荷不进快照，GUI 只透传（见 INCREMENTAL_KINDS 注释）。
    return true;
case "teammate.tool.completed":
    // 员工回合的工具活动（subagent.tool.* 的员工侧对称面）：**不进快照**——员工的权威
    // 记录在角色会话里（AgentTeamRoleSnapshot 是读面），这条只送"它刚动了"这一件事。
    // 因此 reducer 只校验形状并透传载荷，由应用层把它并进员工详情的实时区。
    if (!payload || typeof payload !== "object") return false;
    if (typeof payload.id !== "string" || !payload.id) return false;
    if (typeof payload.role_session_id !== "string" || !payload.role_session_id) return false;
    return true;
  case "runtime.changed":
    if (!payload || typeof payload !== "object") return false;
    snapshot.runtime = payload;
    composeSnapshotBoards(snapshot, payload.boards);
    return true;
  case "board.changed":
    return applyBoardChanged(snapshot, payload);
  case "task.changed":
    if (!payload?.task || !payload.task_id || typeof payload.task !== "object") return false;
    {
      const tasks = Array.isArray(snapshot.runtime.work_table) ? [...snapshot.runtime.work_table] : [];
      const index = tasks.findIndex(item => item?.id === payload.task_id);
      if (index < 0) tasks.push(payload.task);
      else tasks[index] = payload.task;
      snapshot.runtime.work_table = tasks;
    }
    return true;
  // 终态三兄弟改增量 applied（2026-11-14 用户裁决 append-only）：终态行已由
  // message.added 增量收编，chat.changed(running=false) 已把运行反馈画好——
  // turn.completed/interrupted/failed 只带 turn_id，触发整份刷新是幂等浪费
  // （每次回合尾全量 RPC + 十几项重渲 = "插入一次刷新一次组件"的实感来源）。
  // 收编对账由 M4 宽限轮询兜底（scheduleTerminalReconcile），不再依赖终态帧
  // 触发整份刷新。
  case "turn.completed":
  case "turn.interrupted":
  case "turn.failed":
    return true;
  case "interaction.opened":
    // 增量载荷是**线上视图**（`contract/hub.InteractionView`：id/question/options/
    // risk/tool_name/preview/timeout_ms/proposal/execution），与整份快照里那张卡
    // （`contract/protocol.Interaction`：另带 kind/title/session_id/diff_paths）不是
    // 同一组字段。直接 `= payload` 会让两条投递路径互相覆盖：增量帧把 kind/title
    // 抹掉（卡片标题退回「需要确认」、签名抖动 → 每帧重绘），整份刷新又把 proposal
    // 抹掉（卡片变成"本卡没有提案"，而宿主明明报过）。同一张卡（同 id）的两份投影
    // 只该互补，不该互相删字段——合并判据只有 mergeInteractionCard 一处。
    snapshot.interaction = mergeInteractionCard(snapshot.interaction, payload);
    return true;
  case "interaction.closed": {
    // 同一会话可能有多笔待批（单格显示队列头，其余在队列里）：结案事件只收掉
    // 它自己那张卡（信封 request_id = 待决项 ID）。无条件清空会让隐藏卡的结案
    // 把当前可见的另一张卡抹掉——那张卡仍在阻塞回合，界面上却凭空消失。
    // 信封缺 request_id（旧宿主）时保持原口径：清空。
    const closedID = String(event.request_id || "").trim();
    const currentID = String(snapshot.interaction?.id || "").trim();
    if (closedID === "" || currentID === "" || closedID === currentID) {
      snapshot.interaction = null;
    }
    return true;
  }
  case "team.changed":
    // 载荷不在快照里（团队事实按需 RPC 拉取）：这条事件不带快照
    // 事实，因此后端按 revision=0 发布（同 chat.changed 口径），陈旧判据不吃它；
    // reducer 只需把 kind 透给 onIncremental，由应用层拿去热更新**角色会话只读观察面**
    // （Agent Team 面板已退场，2026-10-12 J-1a：这条事件在前端只剩那一个消费方）。
    return true;
  case "compaction.progress":
    // 压缩门禁进度也不进快照（压缩记录本身才进，随 snapshot.changed 到达）：
    // 进度条是一轮压缩的瞬态，reducer 只校验形状并透传载荷给应用层。
    if (!payload || typeof payload !== "object") return false;
    if (typeof payload.state !== "string" || !Number.isFinite(Number(payload.total))) return false;
    return true;
  case "browser.projection":
    // 浏览器投影帧是瞬态运行观测（revision=0，不进快照），校验形状后透传给 app.js。
    return Boolean(payload && typeof payload === "object");
  default:
    return false;
  }
}

const BOARD_ORDER = ["todo", "task", "subagent"];

function applyBoardChanged(snapshot, payload) {
  if (!payload || !BOARD_ORDER.includes(payload.board)) return false;
  if (!Array.isArray(payload.rows) && payload.mutation !== "reset") return false;
  const boards = snapshot.boards && typeof snapshot.boards === "object"
    ? { ...snapshot.boards }
    : Object.fromEntries((Array.isArray(snapshot.runtime?.boards) ? snapshot.runtime.boards : [])
      .filter(board => board && typeof board === "object" && board.board)
      .map(board => [String(board.board), board]));
  const previous = boards[payload.board] && typeof boards[payload.board] === "object" ? boards[payload.board] : {};
  const rows = applyBoardRows(
    Array.isArray(previous.rows) ? previous.rows : [],
    payload.mutation,
    Array.isArray(payload.rows) ? payload.rows : []
  );
  boards[payload.board] = {
    ...previous,
    session_id: String(payload.session_id || previous.session_id || ""),
    board: String(payload.board),
    batch_id: String(payload.batch_id || previous.batch_id || ""),
    revision: Number(payload.revision || 0),
    active_seq: Number(payload.active_seq || 0),
    persisted_seq: Number(payload.persisted_seq || 0),
    rows,
    payload: payload.payload ?? previous.payload
  };
  snapshot.boards = boards;
  composeSnapshotBoards(snapshot, boards);
  return true;
}

function composeSnapshotBoards(snapshot, source) {
  const boards = source && typeof source === "object" && !Array.isArray(source)
    ? source
    : Object.fromEntries((Array.isArray(source) ? source : [])
      .filter(board => board && typeof board === "object" && board.board)
      .map(board => [String(board.board), board]));
  if (Object.keys(boards).length === 0) return;
  const composed = [];
  const seen = new Set();
  for (const board of BOARD_ORDER) {
    for (const row of Array.isArray(boards[board]?.rows) ? boards[board].rows : []) {
      const id = String(row?.id || "");
      if (!id || seen.has(id)) continue;
      seen.add(id);
      composed.push(row);
    }
  }
  snapshot.runtime = snapshot.runtime && typeof snapshot.runtime === "object" ? snapshot.runtime : {};
  snapshot.runtime.work_table = composed;
  snapshot.runtime.board_watermarks = Object.fromEntries(
    Object.entries(boards).map(([kind, board]) => [kind, {
      revision: Number(board?.revision || 0),
      active_seq: Number(board?.active_seq || 0),
      persisted_seq: Number(board?.persisted_seq || 0)
    }])
  );
  snapshot.boards = boards;
}

function applyBoardRows(previous, mutation, rows) {
  if (mutation === "reset") return [...rows];
  if (mutation === "remove") {
    const remove = new Set(rows.map(row => String(row?.id || "")).filter(Boolean));
    return previous.filter(row => !remove.has(String(row?.id || "")));
  }
  const byID = new Map(previous.map(row => [String(row?.id || ""), row]));
  for (const row of rows) {
    const id = String(row?.id || "");
    if (id) byID.set(id, row);
  }
  return [...byID.values()];
}

function appendMessageDelta(snapshot, payload) {
  if (!payload?.message_id) return false;
  const hasDelta = typeof payload.delta === "string";
  const hasReasoning = typeof payload.reasoning_content === "string";
  if (!hasDelta && !hasReasoning) return false;
  const index = snapshot.conversation.findIndex(message => message.id === payload.message_id);
  if (index < 0) {
    // 增量先于 added 到达（跨进程乱序/丢 added 后重放）：缓冲等待，不触发
    // 整份刷新——否则高频流式会退化为刷新风暴，表现为“当前视图内容不及时”。
    if (!Array.isArray(snapshot._pending_deltas)) snapshot._pending_deltas = [];
    snapshot._pending_deltas.push({ ...payload });
    return true;
  }
  // 上游身份防线：delta 的 message_id 命中用户行时必须拒写。用户行不是流式
  // 目标；身份漂移的正文既不能污染用户气泡，也不得按增量失败触发整份刷新，
  // 故按"已消费但无写入"处理（身份修正由 message.added 的权威角色负责）。
  if (snapshot.conversation[index]?.role === "user") return true;
  const messages = [...snapshot.conversation];
  const next = { ...messages[index] };
  if (hasDelta) next.content = (messages[index].content || "") + payload.delta;
  if (hasReasoning) next.reasoning_content = payload.reasoning_content;
  messages[index] = next;
  snapshot.conversation = messages;
  return true;
}

function hasMessage(messages, id) {
  return (Array.isArray(messages) ? messages : []).some(message => message?.id === id);
}

// ── 审批卡投影的合并（读面唯一判据）─────────────────────────────────────
//
// 一张审批卡在前端有**两条**投递路径，字段集并不相同：
//   1. 增量 `interaction.opened` 的载荷 = 线上视图（`contract/hub.InteractionView`）：
//      id / question / options / risk / tool_name / preview / timeout_ms /
//      proposal / execution —— **没有** kind、title、session_id、diff_paths；
//   2. 整份快照里的那张卡（`contract/protocol.Interaction`，split 形态下走
//      `gui/driver_deps.go` 的 driverInteractionCard）：id / session_id / question /
//      risk / tool_name / preview / options / timeout —— **没有** proposal、
//      execution、diff_paths。
//
// 两条路径写的是同一个 `snapshot.interaction` 槽位。谁后到就整份替换，等于让两份
// 各缺一半的投影互相删字段：卡片会在「有提案 / 本卡没有提案」和「操作审批 /
// 需要确认」之间来回跳，跳一次就重绘一次（并抢一次焦点）。现场那张
// 「工具 session_spawn + 红字『本卡没有提案』」就是这条：宿主上报过提案，但它被
// 随后到达的薄投影抹掉了。
//
// 判据只有这一条：**同一张卡（同 id）的两份投影按字段互补**——载荷里缺席或为空的
// 字段不得覆盖已知事实；**换了 id（或卡结案）一律不继承**上一张卡的任何字段，
// 否则就是把上一张卡的证据搬到下一张卡上（那正是橡皮章审批的入口）。
export function mergeInteractionCard(previous, incoming) {
  if (!incoming || typeof incoming !== "object" || Array.isArray(incoming)) return null;
  const prev = previous && typeof previous === "object" && !Array.isArray(previous) ? previous : null;
  if (!prev) return incoming;
  const prevID = String(prev.id || "").trim();
  const nextID = String(incoming.id || "").trim();
  if (prevID === "" || prevID !== nextID) return incoming;
  const merged = { ...prev };
  for (const [key, value] of Object.entries(incoming)) {
    if (isEmptyCardField(value)) continue;
    merged[key] = value;
  }
  return merged;
}

// isEmptyCardField 是"这一格载荷没带事实"的判据（给 mergeInteractionCard 用）：
// undefined / null / 空串 / 空数组 / 空对象都算缺席；数字与布尔（含 0/false）算事实。
function isEmptyCardField(value) {
  if (value === undefined || value === null) return true;
  if (typeof value === "string") return value.trim() === "";
  if (Array.isArray(value)) return value.length === 0;
  if (typeof value === "object") return Object.keys(value).length === 0;
  return false;
}

// normalizeText 把正文折叠空白后取齐两端（唯一实现；client-state.js 复用这一份）：
// 流式输入与持久正文在空白上可能不同（markdown 规范化、换行合并），逐字节比较
// 会把"同一句话"误判成两句话。
export function normalizeText(value) {
  return String(value || "").replace(/\s+/g, " ").trim();
}

// isProvisionalClientMessage 判定仅存在于前端的临时占位/乐观行（turn:* /
// client:* / optimistic_client_msg_id）：不计入后端持久对话窗口坐标。
export function isProvisionalClientMessage(message) {
  const id = String(message?.id || "");
  return id.startsWith("turn:") || id.startsWith("client:") || Boolean(message?.optimistic_client_msg_id);
}

// isToolTurnMessage 判定一条消息是否属于工具调用/工具结果回合（非人类/助手对话
// 正文，口径与后端 viewstate.IsToolMessage 一致）。计算对话历史窗口时必须排除它们，
// 避免上百次工具调用把对话分页窗口撑歪或掩盖真正的历史对话。
export function isToolTurnMessage(message) {
  if (!message || typeof message !== "object") return false;
  const role = String(message.role || "").trim().toLowerCase();
  if (role === "tool" || role === "tool_result") return true;
  const kind = String(message.kind || "").trim().toLowerCase();
  if (kind === "tool_output") return true;
  const hasTool = Boolean(message.tool) || (Array.isArray(message.tool_calls) && message.tool_calls.length > 0);
  if (hasTool && String(message.content || "").trim() === "") return true;
  return false;
}

// isDurableDialogueMessage 是前端「什么算一条持久对话消息」的唯一判据，与后端
// viewstate.IsDialogueMessage 同源：排除 system 引导行、前端临时行与工具回合行。
export function isDurableDialogueMessage(message) {
  return message?.role !== "system" && !isProvisionalClientMessage(message) && !isToolTurnMessage(message);
}

// historyWindowed 判定可见窗口是否已离开尾部（后端分页锚定在更早位置）：
// 前端据此提示「下方还有新内容 / 回到最新」。口径与后端一致——仅计持久对话
// 消息（排除 system 引导消息、工具回合行与前端临时行）。
export function historyWindowed(snapshot) {
  if (!snapshot || !Array.isArray(snapshot.conversation)) return false;
  const total = Number(snapshot.total_messages || 0);
  const offset = Number(snapshot.history_offset || 0);
  if (!(total > 0)) return false;
  const visible = snapshot.conversation.filter(isDurableDialogueMessage).length;
  return offset + visible < total;
}

// isTailOptimisticMessage 判定仅代表"尚未被后端受理的本地排队/乐观尾行"：
// client:* 与携带 optimistic_client_msg_id 的乐观用户输入始终贴尾（当前回合
// 仍在运行，工具/助手行应插在它们之前）。
// 注意：turn:<id>:assistant 是后端 turn_start.go 颁发的本轮首条权威流式助手
// 行（llm(1)），不是"永远贴尾"的乐观行——把它归为贴尾行会让本轮后续所有
// tool.started / tool.completed / message-<N> 全部插到它前面，造成
// tool(2) llm(3) tool(4) ... llm(1) 的倒置。
function isTailOptimisticMessage(message) {
  const id = String(message?.id || "");
  return id.startsWith("client:") || Boolean(message?.optimistic_client_msg_id);
}

// upsertMessage 按服务端到达序（delivery_seq）追加非乐观行，只在尾部的本地排队/
// 乐观用户输入（client:* / optimistic_client_msg_id）之前插入。
// 严禁在前端用 event_seq 做二次排序：持久行 event_seq 来自存储行 seq，实时/恢复
// 增量行的 event_seq 来自内存 transcript 计数器，两套编号空间一旦错位会把增量行
// 逐个前插进已加载的历史块中间。权威顺序由后端与 snapshot.changed 统一决定。
function upsertMessage(messages, message) {
  const next = [...messages];
  const index = next.findIndex(current => current.id === message.id);
  if (index >= 0) {
    next[index] = message;
    return next;
  }
  if (isTailOptimisticMessage(message)) {
    next.push(message);
    return next;
  }
  // 非乐观行先避开尾部的本地排队/乐观用户输入（client:* / optimistic_client_msg_id）。
  let insertAt = next.length;
  while (insertAt > 0 && isTailOptimisticMessage(next[insertAt - 1])) {
    insertAt--;
  }
  next.splice(insertAt, 0, message);
  return next;
}

// flushPendingDeltasForSnapshot 在 added/tool 消息落地后把此前缓冲的 delta 应用到该
// 消息（不丢增量、不整份刷新）。
function flushPendingDeltasForSnapshot(snapshot, messageID) {
  const index = (snapshot.conversation || []).findIndex(current => current.id === messageID);
  if (index < 0) return;
  // 身份防线（缓冲路径）：此刻揭晓的目标行是用户行，则此前身份未知被缓冲的
  // delta 属于错误身份，整体丢弃——不得在 flush 时写进用户正文。
  if (snapshot.conversation[index]?.role === "user") {
    const kept = (Array.isArray(snapshot._pending_deltas) ? snapshot._pending_deltas : [])
      .filter(delta => delta.message_id !== messageID);
    if (kept.length === 0) delete snapshot._pending_deltas;
    else snapshot._pending_deltas = kept;
    return;
  }
  const target = { ...snapshot.conversation[index] };
  const pending = snapshot._pending_deltas;
  if (!Array.isArray(pending)) return;
  const kept = [];
  for (const delta of pending) {
    if (delta.message_id !== messageID) {
      kept.push(delta);
      continue;
    }
    if (typeof delta.delta === "string") {
      target.content = (target.content || "") + delta.delta;
    }
    if (typeof delta.reasoning_content === "string") {
      target.reasoning_content = delta.reasoning_content;
    }
  }
  snapshot.conversation[index] = target;
  if (kept.length === 0) delete snapshot._pending_deltas;
  else snapshot._pending_deltas = kept;
}

function applySubagentChanged(snapshot, payload) {
  if (!payload?.node_id || !payload.node || !snapshot.runtime?.plan) return false;
  const replaced = mapPlanNodePath(snapshot.runtime.plan.nodes || [], payload.node_id, () => clonePlanNode(payload.node));
  if (!replaced.changed) return false;
  const next = { ...snapshot.runtime.plan, nodes: replaced.nodes };
  if (typeof payload.plan_status === "string" && payload.plan_status) {
    next.status = payload.plan_status;
  }
  const progress = Number(payload.progress);
  if (Number.isFinite(progress)) next.progress = Math.min(Math.max(progress, 0), 1);
  snapshot.runtime.plan = next;
  return true;
}

function applySubagentToolEvent(snapshot, payload) {
  if (!payload?.id || !payload.node_id || !snapshot.runtime?.plan) return false;
  const replaced = mapPlanNodePath(snapshot.runtime.plan.nodes || [], payload.node_id, node => {
    const toolEvents = [...(node.tool_events || [])];
    const index = toolEvents.findIndex(current => current.id === payload.id);
    if (index < 0) toolEvents.push(payload);
    else toolEvents[index] = payload;
    return { ...node, tool_events: toolEvents.slice(-MAX_FRONTEND_NODE_TOOL_EVENTS) };
  });
  if (!replaced.changed) return false;
  snapshot.runtime.plan = { ...snapshot.runtime.plan, nodes: replaced.nodes };
  return true;
}

// mapPlanNodePath 沿命中节点路径复制（结构共享）：未命中分支原样复用，
// 只重建命中节点所在链，避免每次事件深拷贝整棵 plan（内存 P1 优化）。
function mapPlanNodePath(nodes, nodeID, update) {
  let changed = false;
  const next = (nodes || []).map(node => {
    if (node.id === nodeID) {
      changed = true;
      return update(node);
    }
    const nested = mapPlanNodePath(node.children || [], nodeID, update);
    if (!nested.changed) return node;
    changed = true;
    return { ...node, children: nested.nodes };
  });
  return { nodes: next, changed };
}

function cloneSnapshot(snapshot, revision) {
  const clone = {
    ...snapshot,
    revision: Math.max(Number(snapshot.revision || 0), Number(revision || 0)),
    conversation: [...snapshot.conversation],
    chat: { ...(snapshot.chat || {}) },
    runtime: { ...(snapshot.runtime || {}) }
  };
  if (Array.isArray(snapshot._pending_deltas)) {
    clone._pending_deltas = [...snapshot._pending_deltas];
  }
  return clone;
}

function clonePlanNode(node) {
  return {
    ...node,
    events: Array.isArray(node.events) ? node.events.map(event => ({ ...event })) : [],
    tool_events: Array.isArray(node.tool_events) ? node.tool_events.map(event => ({ ...event })) : [],
    children: Array.isArray(node.children) ? node.children.map(clonePlanNode) : []
  };
}

function decodePayload(payload) {
  if (typeof payload !== "string") return payload;
  try { return JSON.parse(payload); }
  catch { return payload; }
}

function assertProtocol(version, source) {
  if (Number(version) !== SUPPORTED_PROTOCOL_VERSION) {
    throw new Error(`${source} 协议版本 ${version ?? "缺失"} 不受支持，GUI 仅支持 v${SUPPORTED_PROTOCOL_VERSION}`);
  }
}

function refreshResult(snapshot, lastSeq) {
  return { snapshot, lastSeq, needsRefresh: true };
}
