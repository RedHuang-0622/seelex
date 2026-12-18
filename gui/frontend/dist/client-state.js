import {
  applyEvent,
  isDurableDialogueMessage,
  isProvisionalClientMessage,
  isToolTurnMessage,
  mergeInteractionCard,
  normalizeText,
  validateSnapshot
} from "./protocol.js";
export { isDurableDialogueMessage, isToolTurnMessage };
import {
  confirmQueueCommitPending,
  createQueueCommitPending,
  queueCommitPendingConversationRow,
  queueCommitPendingSurface
} from "./queue-lifecycle.js";
import { PROCESS_TOP_KEYS, classifySnapshot, processContextOf, processRuntimeOf, stripDraftSessionFacts } from "./snapshot-shape.js";

// CLAIMED_SUBMISSIONS_LIMIT 是已认领提交身份记忆的条数上界（FIFO）：它只是把
// 一笔提交身份的存活期从"被认领"延长到"turn.started 回取"为止，正常回合内
// 至多一两笔在册；上界只为防御 turn.started 长期缺席的异常流。
const CLAIMED_SUBMISSIONS_LIMIT = 8;
// ACTIVE_TURNS_LIMIT 是同时保持 overlay 的回合数上界：上一回合终态未收编、
// 下一回合已经开始时，两轮的流式行必须能同时可见；更老的回合不再有展示价值，
// 超限时退役最老的终态回合（并留诊断），避免无界增长。
const ACTIVE_TURNS_LIMIT = 2;
// APPLIED_DELTA_LIMIT 是 (message_id, source_seq) 已应用 delta 记忆的条数上界
// （FIFO）：只服务跨 delivery_seq 的重放去重，正常一回合几十条在册。
const APPLIED_DELTA_LIMIT = 512;

export function createGUIClient(options) {
  let snapshot = null;
  let snapshotRevisionFloor = 0;
  let lastEventSeq = 0;
  let lastSourceSeq = 0;
  // processContext 是桌面保留的进程段（会话目录/工作区/绑定 + 进程运行原件）：
  // 会话粒度载荷只描述本会话事实，进程面板（账户/插件/技能/定时任务/模型）
  // 数据来自这份进程段，不随会话载荷抖动（G3 收口，见 snapshot-shape.js）。
  // 目录字段（sessions/session_workspaces）是后端 per-project 网格的联合
  // 投影（G6），前端只做渲染分组，不推断存储归属。
  let processContext = null;
  let refreshPromise = null;
  let refreshQueued = false;
  let refreshScroll = "auto";
  // sessiond 在回合收尾前不会把用户行和正在增长的助手行写进持久窗口。
  // turn.started / item.delta 已经到达时，这份乐观回合必须跨行业务快照刷新，
  // 否则一次 workspace.changed / snapshot.changed 就会把问题与正文从 DOM 顶掉。
  // terminal 事件（chat.changed running=false / turn.completed 等）只进入
  // terminal_seen；回合在权威快照确认本轮用户行与非空助手持久行之前一律
  // overlay，防止"收尾通知先于最终持久提交"时把流式行从视图里清掉。
  // 有界数组（ACTIVE_TURNS_LIMIT）：上一回合终态未收编、下一回合已开始时，
  // 两轮 overlay 依次叠加，并各自按 turn id 收编退役。
  let activeTurns = [];
  // 终态兜底是否已经跑过：每个回合各自有一次"权威未收编"的主动对账。
  // 终态→权威收编的耗时是判断"闪屏/横幅是否良性"的关键读数。
  // （见 turn.reconcileScheduled / turn.terminalSeenAt。）
  // pendingSubmissions 是**视图层临时事实**：提交一旦发出就立刻画出声音，
  // 等权威 message.added 或 chat.input_queue_items 带上同一 client_msg_id 后撤掉。
  // 它不参与重放、不落盘，也不能用正文文本相等冒充身份。
  let pendingSubmissions = [];
  // claimedSubmissions 是**已认领提交的身份记忆**（client_msg_id → 正文）：
  // pending 被权威认领（快照先带回本轮用户行 / 权威队列条目）后就地从 pending
  // 移入这里。为什么需要它：turn.started 的本地领取只查 pending——权威快照若在
  // turn.started **之前**就认领了 pending（mid-turn 快照带回本轮用户行），领取
  // 扑空，liveTurn 与权威行之间的身份链（client_msg_id）断裂，overlay 认不出
  // 快照行就是本轮用户行（正文兜底又被回合基线排除），会补出第二条同文的
  // turn:*:user 临时行——QA 2026-11-13 的 loading 期双渲染。这里保留最近几笔
  // 已认领身份（FIFO 有界），turn.started 扑空时按"同会话 + 规范化正文相等 +
  // 最后一笔"回取；回合终态即清空（终态后不再有本轮身份可回取），会话切换
  // 与 pending 一并清空。它只是把同一笔提交身份的**存活期**延长到 turn.started
  // 为止，不构成持久 ack（持久确认仍只认真实 message id / client_msg_ids）。
  let claimedSubmissions = [];
  // appliedDeltaKeys 记录已应用到 liveTurn 的 delta 持久坐标（message_id +
  // source_seq）：同一事实经实时投递与重放两条路径到达、或宿主重发同一信封时，
  // delivery_seq 可能不同，正文却只能应用一次。只在会话内有效（会话切换清空），
  // FIFO 有界（APPLIED_DELTA_LIMIT）。
  let appliedDeltaKeys = new Set();
  // 事件应用串行化：缺口补取与快照重拉都是异步的，两条事件并发落地会把
  // lastEventSeq 与 snapshot 交叉写坏。
  let eventChain = Promise.resolve();
  // 终态对账独立串行链：它只观察收编结果（refresh）并按宽限窗轮询，**不得**
  // 挂进 eventChain——宽限轮询期间后续实时事件（新回合/新会话首轮）会被串行
  // 挡住，界面停在等待态、切会话或刷新整页才恢复（docs/issue/new-session-state-stall.md）。
  let reconcileChain = Promise.resolve();
  // 会话新鲜度诊断计数（只进不出，供角标/控制台；不参与业务状态）。
  // message.delta 流式探针（诊断，不改分发语义；绝不记录 delta 正文）：
  // deltaEvents/deltaChars = 收到次数/字符累计；lastKind/lastDeliverySeq = 最近
  // 进入 applyEventFlow 的事件；lastMessageID/lastDeltaChars = 最近一笔 delta 的
  // 身份与字符数；lastDeltaHitConversation / lastDeltaHitLiveTurn = 应用前该
  // message_id 在权威 conversation / liveTurn.rows 是否已有（乱序与投影入口判定）。
  const diag = {
    events: 0, incrementals: 0, refreshes: 0, gaps: 0, replays: 0, buffered: 0, lastSeq: 0,
    deltaEvents: 0, deltaChars: 0,
    lastKind: "", lastDeliverySeq: 0,
    lastMessageID: "", lastDeltaChars: 0,
    lastDeltaHitConversation: false, lastDeltaHitLiveTurn: false,
    // 重复气泡/终态吞帧定位探针（纯诊断，不改分发语义）：
    // dropped = 视图外拒收事件数（belongsToView false），lastDropped 记双方
    // session id —— 订阅键与视图会话漂移时这里立刻显形；
    // provisionalRemoved = message.added(user) 清理掉的 turn:*:user 临时行
    // 条数 —— 权威行到位但临时行残留是重复气泡的直接信号；
    // pendingAliveMs = 最老乐观提交存活时长 ——迟迟不被认领的 pending 就是
    // 滞留的重复气泡；
    // terminalReconciles = 终态对账次数，terminalReconcileRefreshes = 对账内
    // 刷新次数，unsettledShown = "权威未收编"横幅次数，terminalToAbsorbMs =
    // 终态→权威收编耗时（宽限窗内收编=常态竞争，横幅=真停滞；2026-11-14
    // 用户报告的对话区闪屏据此定位是横幅还是换装动画）。
    dropped: 0, lastDropped: "", provisionalRemoved: 0, pendingAliveMs: 0,
    terminalReconciles: 0, terminalReconcileRefreshes: 0,
    unsettledShown: 0, terminalToAbsorbMs: null,
    // turnOverflows / lastTurnOverflow = activeTurns 超限强制退役次数与最近一次
    // 退役对象：上一回合终态长期未被权威收编时，这里说明是哪一条被挤出。
    turnOverflows: 0, lastTurnOverflow: ""
  };

  function reportDiag(extra = {}) {
    Object.assign(diag, extra);
    diag.lastSeq = lastEventSeq;
    diag.pendingAliveMs = pendingSubmissions.length
      ? Math.max(...pendingSubmissions.map(item => Math.max(0, Date.now() - (item.submittedAt || 0))))
      : 0;
    options.onDiag?.({ ...diag });
  }

  // rememberProcessContext 在快照边界记录桌面进程上下文。联合 Workbench
  // 快照与进程制品都会刷新它；会话粒度制品自身不含进程字段，不覆盖。
  // 最小夹具/低版本宿主把进程字段内联在 runtime 时按键识别后同样保留。
  function rememberProcessContext(value) {
    if (!value || typeof value !== "object") return;
    const kind = classifySnapshot(value);
    if (kind === "workbench" || kind === "process") {
      processContext = processContextOf(value);
      return;
    }
    if (Object.keys(processRuntimeOf(value.runtime || {})).length > 0) {
      processContext = processContextOf(value);
    }
  }

  // CATALOG_KEYS 是"目录型"顶层键：它们的值是一份**列表事实**，空列表与
  // "这次载荷没带目录"在渲染上无法区分，因此需要 catalogForRender 判定。
  const CATALOG_KEYS = ["sessions", "session_workspaces"];

  // mergeProcessContext 把保留的进程段与会话粒度制品合并成渲染用联合快照：
  // 会话载荷只描述本会话事实，目录/工作区/账户/插件/技能等由进程段提供。
  // 联合快照/自带进程运行原件的载荷已完备（按 runtime 内容判定，而不是按
  // 顶层 sessions 推断——合并目录后会话制品也会带 sessions，但它的 runtime
  // 仍是 session-only，后续增量仍需进程段兜底）。
  function mergeProcessContext(value) {
    if (!processContext || !value || typeof value !== "object") return value;
    const runtime = value.runtime || {};
    const missingTopKeys = PROCESS_TOP_KEYS.filter(key => value[key] === undefined && processContext[key] !== undefined);
    const hasProcessRuntime = Object.keys(processRuntimeOf(runtime)).length > 0;
    if (hasProcessRuntime && missingTopKeys.length === 0) return value;
    const nextRuntime = hasProcessRuntime ? runtime : { ...runtime, ...processRuntimeOf(processContext.runtime || {}) };
    const merged = { ...value, runtime: nextRuntime };
    for (const key of missingTopKeys) merged[key] = processContext[key];
    // 退化载荷（既没有会话身份、也没有任何进程运行原件）**不得**清空已加载的
    // 会话目录：attach/snapshot 在宿主唤醒窗口里失败、或板子只回了一个空壳时，
    // 那种载荷不是"会话被删光了"的可信证据。判据见 catalogForRender。
    for (const key of CATALOG_KEYS) {
      if (value[key] === undefined) continue;
      merged[key] = catalogForRender({
        key,
        previous: snapshot?.[key] ?? processContext?.[key],
        incoming: value[key],
        degraded: !hasProcessRuntime && String(value.session?.id || "") === ""
      });
    }
    return merged;
  }

  // withLiveTurnOverlay 是 liveTurn 叠加的唯一使用出口：整份刷新
  // （acceptSnapshot）与逐条增量（applyEventFlow）、缺口回放（replayGap）必须
  // 使用同一份 overlay 判据，否则同一事件流会画出两种投影。有界 activeTurns
  // 按回合先后依次叠加（旧回合在下、新回合在上）。
  function withLiveTurnOverlay(base) {
    return activeTurns.reduce((value, turn) => overlayLiveTurn(value, turn), base);
  }

  // projectEventSnapshot 是事件投影的唯一下游出口：实时事件与 gap 重放都必须
  // 先更新 liveTurn/pending 的本地身份，再经同一份 overlay + 乐观提交投影落地。
  // 重放若只调 protocol.applyEvent，会绕过 pending 认领，把乐观用户行和权威
  // 用户行同时留在会话里。
  function projectEventSnapshot(value) {
    return projectOptimisticSubmissions(withLiveTurnOverlay(mergeProcessContext(value)));
  }

  async function refresh(request = {}) {
    refreshQueued = true;
    refreshScroll = mergeScrollMode(refreshScroll, requestedScrollMode(request));
    if (refreshPromise) return refreshPromise;
    refreshPromise = runRefreshLoop();
    try { return await refreshPromise; }
    finally { refreshPromise = null; }
  }

  // runRefreshLoop 返回本轮刷新是否真的落地了快照（M4 水位判据的输入）：
  // acceptSnapshot 拒收（候选 revision 比当前视图还旧）或 loadSnapshot 抛错
  // 都算"没有落地"，调用方据此不得推进 applied 水位。
  async function runRefreshLoop() {
    let accepted = true;
    while (refreshQueued) {
      refreshQueued = false;
      const scrollMode = refreshScroll;
      refreshScroll = "auto";
      try {
        accepted = acceptSnapshot(await options.loadSnapshot(), scrollMode) && accepted;
      } catch (error) {
        options.onError(error);
        accepted = false;
      }
    }
    return accepted;
  }

  function acceptSnapshot(value, scrollMode = "bottom", { baseline = false } = {}) {
    let candidate = validateSnapshot(value);
    const previousSessionID = snapshot?.session?.id;
    // revision 是**会话局部**版本，跨会话不可比较。新会话常从 0/1 重新计数，
    // 用旧会话的高 revision 拦下它会让 GUI 永远停在旧视图：hub 已切到新宿主，
    // 前端却拿旧 session_id 发送/渲染。同一会话（同订阅代）内才判陈旧，且不能
    // 只看 revision：revision 可能回落而会话事件流已经走得更远（last_seq /
    // conversation_revision 更大）——那份快照是更新的事实，必须接受。只有
    // revision 与 last_seq 都不更大才是真正落后的快照。
    if (snapshot && candidate.session?.id === previousSessionID &&
      snapshotIsStale(candidate, snapshot, { allowRevisionReset: baseline })) return false;
    rememberProcessContext(candidate);
    if (candidate.session?.id) {
      // 会话切换：旧会话的回合 overlay 不得跨会话投影。
      activeTurns = activeTurns.filter(turn => turn.sessionID === candidate.session.id);
    }
    if (activeTurns.length) {
      // 逐回合退役（按 turn id）：回合终态且权威已收编（或已不再保护任何未落
      // 进权威投影的行）时才放行；运行中的新回合不得替旧回合作数。对账不再
      // 依赖全局 running=false——T1 终态、T2 正在运行时 T1 也必须能单独退役。
      const surviving = [];
      for (const turn of activeTurns) {
        const acked = durableTurnAcked(candidate, turn);
        const settled = (!candidate.chat?.running && acked) ||
          (turn.terminalSeen && (acked || !liveTurnProtectsUnsettledRows(candidate, turn)));
        if (settled) {
          noteTurnAbsorbed(turn);
          continue;
        }
        surviving.push(turn);
      }
      activeTurns = surviving;
      // 逐回合依次叠加：上一回合未收编的行与当前回合的流式行同时可见。
      for (const turn of activeTurns) candidate = overlayLiveTurn(candidate, turn);
    }
    // 会话事实按会话身份认：草稿会话没有任务面/已读文件，快照里若还带着（宿主
    // 镜像滞后），这里就地把它们去掉——压缩记录挂在 task 上，不去掉就会在全新
    // 会话的右栏「上下文压缩」里显示成当前会话的事实（见 stripDraftSessionFacts）。
    // 审批卡同理但判据不同（见 protocol.js 的 mergeInteractionCard）：整份快照里的
    // 那张卡是**薄投影**（没有 proposal / execution / diff_paths），而同 id 的增量
    // 视图已经把提案给过前端。整份刷新不得把已知证据抹掉——同一张卡两份投影互补，
    // 换 id / 结案（null）一律不继承。跨会话切换（previousSessionID 不同）不合并，
    // 上一会话的卡绝不能带到新会话上。
    if (previousSessionID === candidate.session?.id) {
      const mergedInteraction = mergeInteractionCard(snapshot?.interaction, candidate.interaction);
      if (mergedInteraction !== candidate.interaction) {
        candidate = { ...candidate, interaction: mergedInteraction };
      }
    }
    if (previousSessionID !== candidate.session?.id) {
      pendingSubmissions = [];
      claimedSubmissions = [];
      appliedDeltaKeys = new Set();
    }
    snapshot = normalizeHistoryWindow(projectOptimisticSubmissions(
      stripDraftSessionFacts(mergeProcessContext(candidate)),
      { authoritative: true },
    ));
    snapshotRevisionFloor = Number(candidate.revision || 0);
    // Bridge 在视图会话切换时重建订阅：新订阅的 delivery_seq 从 1 重新计，
    // 权威基线（seelex:ready / ResumeSession 后的 refresh）到达时必须一并复位
    // 已应用水位。否则新订阅 seq<=旧水位的首段事件会被当成“重复”静默丢弃，
    // 内容停在基线，直到下一次用户交互触发的整份 refresh（G2 重订阅回归）。
    if (previousSessionID !== candidate.session?.id) {
      lastEventSeq = 0;
      // 持久补读水位必须从新快照的会话水位起步（conversation_revision / last_seq）：
      // 归零后长会话第一次缺口补读会拿到最早 200 行（不是最新段），在 200+ 行
      // 会话上等于永远追不上尾部（前端停更的一个来源）。
      lastSourceSeq = snapshotLastSeqOf(snapshot);
    }
    options.onSnapshot(snapshot, { scrollMode, window: computeMessageWindow(snapshot), baseline });
    return true;
  }

  // acceptBaseline 处理**订阅换代基线**（宿主 Start/resubscribe 后随
  // seelex:ready 投递的权威快照）：新订阅的 delivery_seq 从 1 重新计，已应用水位
  // 必须一并归零。
  //
  // 为什么不能只看"会话 id 有没有变"：会话 id 相同的重订阅（视图会话没变、订阅键
  // 重建：桥接层 syncSubscriptionToView / 会话键漂移 / 视图命令后重建）同样把投递序号
  // 打回 1。此时旧订阅的高水位会把新订阅的 1..N 全吞成"重复"——视图停在基线，且
  // reportApplied 把旧订阅的高水位回执给宿主，宿主据此认定渲染层已全部落地而**停止
  // 补投**：症状就是"会话整体静默、看不到最新消息"，且没有任何异常可看。
  //
  // 只有 seelex:ready 走这条入口（宿主只在 Start / resubscribe 发它），因此归零不会
  // 误伤同一订阅内的整份刷新——那种刷新下宿主仍会按自己的 ackedSeq 从重放窗口补投旧
  // 序号事件，归零会让它们被重复应用（流式 delta 会叠两遍）。
  function acceptBaseline(value, scrollMode = "bottom") {
    const applied = acceptSnapshot(value, scrollMode, { baseline: true });
    if (applied) {
      lastEventSeq = 0;
      // 同 id 重订阅同样以基线自带的会话水位作为持久补读起点；归零只会
      // 让长会话的首次恢复从 seq 1 重读 200 行而追不上尾部。
      lastSourceSeq = snapshotLastSeqOf(snapshot);
    }
    return applied;
  }

  async function handleEvent(event) {
    const next = eventChain.then(() => applyEventFlow(event));
    // 链本身必须吞掉失败：否则一次抛错会让后续 .then 永不执行，事件从此静默丢弃。
    // 调用方拿到的仍是原始 promise，可以自行观察成败。
    eventChain = next.catch(() => {});
    return next;
  }

  async function applyEventFlow(event) {
    // 板级事实（@board 保留流）不走会话事件管线：它的 seq 是 @board 流自己的
    // 单调序号，落进 lastEventSeq/overlay 会污染会话水位。原样交给
    // onBoardEvent（会话条目/本地缓存清理），应用回执跳过。
    if (event.kind === "board.event") {
      let payload = event.payload;
      if (typeof payload === "string" && payload !== "") {
        try { payload = JSON.parse(payload); } catch { payload = null; }
      }
      options.onBoardEvent?.(payload);
      return;
    }
    rememberStreamProbe(event);
    reportDiag({ events: diag.events + 1 });
    // delta 的持久坐标去重必须先于 applyEvent：同一 (message_id, source_seq)
    // 经实时投递与重放两条路径到达时 delivery_seq 可能不同，protocol.applyEvent
    // 只按投递序号去重，重放的正文会被再叠加一遍。连续投递（无缺口）的重复
    // 信封在这里只推进水位；缺口情形交给 replayGap（同一判据再跳过一次）。
    const duplicateDelta = isDuplicateDeltaEvent(event);
    const deliverySeq = Number(event.delivery_seq || 0);
    const wouldGap = !deliverySeq || (lastEventSeq && deliverySeq > lastEventSeq + 1);
    if (duplicateDelta && !wouldGap) {
      lastEventSeq = Math.max(lastEventSeq, deliverySeq);
      reportApplied();
      return;
    }
    // liveTurn 记录移到 delivery_seq 去重之后：重复信封不再二次追加流式正文。
    const beforeSeq = lastEventSeq;
    const result = applyEvent(snapshot, event, lastEventSeq, snapshotRevisionFloor);
    if (result.error) {
      options.onError(result.error);
      reportApplied();
      return;
    }
    if (result.dropped) {
      // 视图外迟到事件：既不推进 applied 水位也不回报宿主。回报会把宿主
      // ackedSeq 抬到新订阅不可能达到的旧订阅序号，且旧订阅事件在此订阅
      // 内永不再来，bridge 会误以为渲染层已经全部落地而停止补投。
      // 诊断照记：订阅键与视图会话漂移时，这里给出双方 session id。
      reportDiag({
        dropped: diag.dropped + 1,
        lastDropped: `${String(event?.kind || "")}@${Number(event?.delivery_seq || 0)} ` +
          `ev_sid=${String(event?.session_id || "")} view_sid=${String(snapshot?.session?.id || "")}`
      });
      return;
    }
    // 本次事件是否已经记进 live overlay（缺口/刷新兜底路径共用同一标记，
    // 避免对同一 delta 记两次）。
    let liveRecorded = false;
    if (result.gap) {
      reportDiag({ gaps: diag.gaps + 1 });
      // 缺口帧不是投递重复（dedupe 只管 seq<=lastSeq）：回合身份/终态事实在重放
      // 之前就要记录（重放成功也不会重复建回合）。delta 正文先不记——重放路径会
      // 按同一 (message_id, source_seq) 判据应用一次并登记；只有重放补不齐时，
      // 才在随后的整份刷新兜底前记账，避免正文丢失。
      if (event.kind !== "message.delta" && event.kind !== "item.delta") {
        rememberLiveTurnEvent(event);
        liveRecorded = true;
      }
      // delivery_seq 缺口：先向宿主按序号增量补取（C4），补得齐就不必整份重拉。
      if (await replayGap(result.gapSeq)) {
        reportDiag({ replays: diag.replays + 1 });
        reportApplied();
        // 补齐刷新落地后若终态已见而 activeTurns 仍活着（权威没收编本轮行），
        // 终态兜底主动对账——缺口补齐路径同样可能吞掉终态后的持久行（M4）。
        if (activeTurns.some(turn => turn.terminalSeen)) {
          scheduleTerminalReconcile();
        }
        return;
      }
      // 重放补不齐（无 sessionEvents/replay 或窗口已淘汰）：这段 delta 正文尚未
      // 进权威投影，必须先记进 live overlay，刷新兜底前后都由 overlay 保护。
      if (!liveRecorded) {
        rememberLiveTurnEvent(event);
        liveRecorded = true;
      }
      // 补不齐（重放窗口已不覆盖）：水位抬到 gapSeq。这与 sessionEvents 补齐
      // 路径的"只准已应用才抬"是**两种情形，刻意不并**（AGENTS §8-2）：窗口
      // 补不回来的帧宿主不会再重推（ReplaySince 未覆盖时宿主改发
      // resync.required），水位抬过后管道继续走，缺口内容由随后的 resync
      // 整份刷新收编、自愈；刷新失败时 onError 已显式报错，不会静默分叉。
      lastEventSeq = result.gapSeq;
    } else if (!result.needsRefresh) {
      lastEventSeq = result.lastSeq;
    }
    if (result.needsRefresh) {
      // needsRefresh 不是投递重复：终态帧（turn.completed 等）可能走整份刷新
      // 路径，回合状态/终态事实必须先记下；delta 在刷新兜底前同样要记（刷新
      // 可能还没带回持久行），同一 (message_id, source_seq) 已记过则不会二次叠加。
      if (!liveRecorded) rememberLiveTurnEvent(event);
      reportDiag({ refreshes: diag.refreshes + 1 });
      const accepted = await refresh({ scroll: "auto" });
      if (accepted !== false) {
        // 水位只准 ack 已应用内容（M4）：整份刷新被 revision floor 拒收时本次
        // 没有落地任何内容，不推进水位也不回执——宿主按回执差值重推缺口帧
        // 或再次 resync，而不是误认为渲染层已经全部落地（那正是终态帧被吞、
        // 视图停在 running 的来源）。
        lastEventSeq = Math.max(lastEventSeq, Number(result.gapSeq ?? result.lastSeq ?? 0));
        // 终态兜底（M4）：刷新落地后 activeTurns 仍带着 terminalSeen，说明权威
        // 投影始终没把本轮持久行收进来（收尾通知先于持久提交、且后续
        // snapshot.changed 被吞的窗口）。主动按 durable 源对账一次并再刷新；
        // 仍不满足就把"内容未同步"交给 onTurnUnsettled 变成可见状态，
        // 不再无限 Loading。
        if (activeTurns.some(turn => turn.terminalSeen)) {
          scheduleTerminalReconcile();
        }
      }
      reportApplied();
      return;
    }
    // delivery_seq 去重之后才记录 liveTurn 身份与流式正文：被丢弃的重复信封
    // 不得二次追加。重放路径（replayGap）同样按此顺序。
    if (result.lastSeq !== beforeSeq) rememberLiveTurnEvent(event);
    snapshot = projectEventSnapshot(result.snapshot);
    if (Number(event.source_seq || 0) > lastSourceSeq) {
      lastSourceSeq = Number(event.source_seq || 0);
    }
    if (result.changed) {
      if (result.changed === "message.added" && result.provisionalRemoved) {
        diag.provisionalRemoved += result.provisionalRemoved;
      }
      options.onIncremental(snapshot, result.changed, result.payload);
      reportDiag({ incrementals: diag.incrementals + 1 });
      if (result.changed === "message.delta" && bufferedDeltaMissing(event, snapshot)) {
        reportDiag({ buffered: diag.buffered + 1 });
      }
    }
    reportApplied();
  }

  // rememberStreamProbe 记录流式诊断事实（纯诊断，不参与业务状态，不记录正文）：
  // 每个进入 applyEventFlow 的事件都更新 lastKind/lastDeliverySeq；message.delta
  // 额外累计收到次数/字符数，并在应用前判定 hit 事实——message_id 在 conversation
  // 是否已有（权威投影是否已画行）、在 liveTurn.rows 是否已有（本回合 overlay 是否
  // 已画行）。判定先于 rememberLiveTurnEvent 建行，因此携带"应用前"语义。
  function rememberStreamProbe(event) {
    diag.lastKind = String(event?.kind || "");
    diag.lastDeliverySeq = Number(event?.delivery_seq || 0);
    if (event?.kind !== "message.delta") return;
    const payload = decodePayloadText(event?.payload);
    const messageID = String(payload?.message_id || "");
    const delta = typeof payload?.delta === "string" ? payload.delta : "";
    diag.deltaEvents += 1;
    diag.deltaChars += delta.length;
    diag.lastMessageID = messageID;
    diag.lastDeltaChars = delta.length;
    diag.lastDeltaHitConversation = messageID !== "" &&
      (snapshot?.conversation || []).some(message => String(message?.id || "") === messageID);
    diag.lastDeltaHitLiveTurn = messageID !== "" &&
      activeTurns.some(turn => (turn.rows || []).some(row => String(row?.id || "") === messageID));
  }

  function bufferedDeltaMissing(event, current) {
    const payload = decodePayloadText(event.payload);
    if (!payload || typeof payload.message_id !== "string") return false;
    return !(current.conversation || []).some(message => message.id === payload.message_id);
  }

  function decodePayloadText(payload) {
    if (!payload) return null;
    if (typeof payload === "object") return payload;
    try { return JSON.parse(payload); }
    catch { return null; }
  }

  // deltaHitsUserRow 是 message.delta 身份漂移拒绝线的唯一判据：delta 的
  // message_id 命中以下任一处即视为用户行——快照权威 user 行、任一活跃回合
  // 已确认的 durable user id、活跃回合临时 user 行。协议层（protocol.js）负责
  // 权威 conversation 路径与缓冲 flush 路径的拒写；这里负责 live overlay 自举
  // 与 overlay 路径的拒写。两处共用同一语义，判据只定义一次。
  function deltaHitsUserRow(messageID) {
    const id = String(messageID || "");
    if (!id) return false;
    for (const turn of activeTurns) {
      if (String(turn.durableUser?.id || "") === id) return true;
      if ((turn.rows || []).some(row => row?.role === "user" && String(row?.id || "") === id)) return true;
    }
    return (snapshot?.conversation || []).some(message =>
      String(message?.id || "") === id && message?.role === "user");
  }

  // appliedDeltaKey 是 delta 持久坐标的唯一编码：message_id + source_seq。
  function appliedDeltaKey(messageID, sourceSeq) {
    return `${String(messageID || "")}\u0000${Number(sourceSeq || 0)}`;
  }

  // isDuplicateDeltaEvent 判定一条 message.delta 是否已经在 live overlay 里应用过：
  // 同一 (message_id, source_seq) 无论 delivery_seq 是否不同都只能应用一次。
  // applyEventFlow（投递去重前）、replayGap（重放路径）与 rememberLiveTurnEvent
  // 共用这一条判据，不另写第二份。
  function isDuplicateDeltaEvent(event) {
    if (event?.kind !== "message.delta") return false;
    const payload = decodePayloadText(event?.payload);
    const id = String(payload?.message_id || "");
    const sourceSeq = Number(event?.source_seq || 0);
    if (!id || sourceSeq <= 0) return false;
    return appliedDeltaKeys.has(appliedDeltaKey(id, sourceSeq));
  }

  function rememberAppliedDelta(messageID, sourceSeq) {
    if (Number(sourceSeq || 0) <= 0) return;
    appliedDeltaKeys.add(appliedDeltaKey(messageID, sourceSeq));
    while (appliedDeltaKeys.size > APPLIED_DELTA_LIMIT) {
      const oldest = appliedDeltaKeys.values().next().value;
      appliedDeltaKeys.delete(oldest);
    }
  }

  function beginLiveTurn(sessionID, turnID, input = "", submissionClientMsgID = "", documents = []) {
    const normalizedDocuments = Array.isArray(documents)
      ? documents.filter(doc => String(doc?.ref ?? "") !== "").map(doc => ({ ...doc }))
      : [];
    const turn = {
      sessionID,
      turnID,
      input,
      submissionClientMsgID,
      terminalSeen: false,
      chatTerminatedSeen: false,
      durableUser: null,
      durableAssistant: null,
      // 终态兜底按回合记账（对账每回合至多一次；收编延迟打点各自计算）。
      reconcileScheduled: false,
      terminalSeenAt: null,
      baselineIDs: new Set((snapshot?.conversation || [])
        .map(message => String(message?.id || ""))
        .filter(Boolean)),
      rows: (input || normalizedDocuments.length > 0)
        ? [{
          id: `turn:${turnID}:user`,
          role: "user",
          content: input,
          ...(normalizedDocuments.length > 0 ? { documents: normalizedDocuments } : {})
        }]
        : []
    };
    activeTurns.push(turn);
    retireOverflowTurns();
    return turn;
  }

  // retireOverflowTurns 维持 activeTurns 上界：超限时优先强制退役**最老的终态**
  // 回合（没有任何终态回合的异常流退最老一条，仍保证有界），并写诊断说明哪条
  // 被挤出。正常单回合永远只有一条，不会触发。
  function retireOverflowTurns() {
    while (activeTurns.length > ACTIVE_TURNS_LIMIT) {
      let index = activeTurns.findIndex(candidate => candidate.terminalSeen);
      if (index < 0) index = 0;
      const [retired] = activeTurns.splice(index, 1);
      diag.turnOverflows = (diag.turnOverflows || 0) + 1;
      diag.lastTurnOverflow = `turn=${retired.turnID} reason=${retired.terminalSeen ? "terminal" : "overflow"}`;
      reportDiag();
    }
  }

  // noteTurnAbsorbed 记录某个回合"已被权威投影收编"的打点（终态→收编延迟）。
  function noteTurnAbsorbed(turn) {
    if (turn && turn.terminalSeenAt !== null && turn.terminalSeenAt !== undefined) {
      diag.terminalToAbsorbMs = Math.max(0, Date.now() - turn.terminalSeenAt);
      turn.terminalSeenAt = null;
      reportDiag();
    }
  }

  // scheduleTerminalReconcile 排定终态兜底（M4 触发时机纪律，2026-11-14 用户
  // 复核"对话区闪屏+横幅"）：后端发布序是 turn.completed（runChat 流末，
  // **先于**最终提交）→ Commit（落盘+投影）→ chat.changed(running=false) /
  // snapshot.changed（Publish，**后于**提交）。因此：
  // 1. 对账**不能**在 turn.completed 到达时立刻弹横幅——此刻刷新拿到的快照
  //    必然缺最终行，横幅是误报，紧随其后的收编换装叠成"对话区闪屏"；
  // 2. 对账也**不能阻塞事件链**去等提交信号——chat.changed 本身排在事件链
  //    队列里，链内等待会死锁；
  // 3. 正确形态：链外**轮询**（terminalChatPollMs，默认 300ms 一刷）直接探测
  //    收编——提交落地即刻吸收，不依赖 chat.changed 的中继时序；整个宽限期
  //    terminalChatWaitMs（默认 8s，覆盖真环境的提交+中继间隔，仍远小于
  //    run2 P1 的 30-50s 真停滞）内未收编才对账+横幅（吞帧/真停滞保护）。
  // 每回合至多排一次（turn.reconcileScheduled）；多个终态回合共用链尾一次对账。
  function scheduleTerminalReconcile() {
    let scheduled = false;
    for (const turn of activeTurns) {
      if (!turn.terminalSeen || turn.reconcileScheduled) continue;
      turn.reconcileScheduled = true;
      scheduled = true;
      diag.terminalReconciles = (diag.terminalReconciles || 0) + 1;
    }
    if (!scheduled) return;
    reconcileChain = reconcileChain.then(() => reconcileTerminalTurns()).catch(() => {});
  }

  // reconcileTerminalTurns 在**链尾**执行：先轮询探测收编（提交落地即刻吸收，
  // 打点 terminalToAbsorbMs），宽限期（terminalChatWaitMs）耗尽仍未收编才
  // 逐个回合横幅（rowsVisible 按画面事实分叉文案，QA 2026-11-13 发现 3 的诚实
  // 口径不变）；其后的 terminalReconcileRetries × terminalReconcileDelayMs 重试
  // 覆盖 chat.changed 吞帧与慢提交的尾巴。
  async function reconcileTerminalTurns() {
    const pending = activeTurns.filter(turn => turn.terminalSeen && turn.reconcileScheduled);
    if (pending.length === 0) return;
    const stillPending = () => pending.filter(turn =>
      activeTurns.includes(turn) && turn.terminalSeen);
    if (options.sessionEvents && snapshot?.session?.id) {
      try { await options.sessionEvents(snapshot.session.id, lastSourceSeq, 200); }
      catch { /* 对账读失败由随后的整份刷新兜底 */ }
    }
    const waitMs = Math.max(0, Number(options.terminalChatWaitMs ?? 8000));
    const pollMs = Math.max(50, Number(options.terminalChatPollMs ?? 300));
    const waitStart = Date.now();
    while (stillPending().length > 0) {
      if (Date.now() - waitStart >= waitMs) break;
      await new Promise(resolve => setTimeout(resolve, pollMs));
      await refresh({ scroll: "auto" });
      diag.terminalReconcileRefreshes = (diag.terminalReconcileRefreshes || 0) + 1;
      reportDiag();
    }
    const retries = Math.max(0, Number(options.terminalReconcileRetries ?? 2));
    const delay = Math.max(0, Number(options.terminalReconcileDelayMs ?? 500));
    for (let attempt = 0; ; attempt += 1) {
      if (attempt > 0) await new Promise(resolve => setTimeout(resolve, delay));
      await refresh({ scroll: "auto" });
      diag.terminalReconcileRefreshes = (diag.terminalReconcileRefreshes || 0) + 1;
      reportDiag();
      if (stillPending().length === 0) {
        pending.forEach(turn => noteTurnAbsorbed(turn));
        return;
      }
      if (attempt >= retries) break;
    }
    // 失败/中断回合不弹"稍后会自动落定"：这类回合没有待收编的助手正文，
    // 权威投影永远不会吸收一条不存在的行。错误带（chat.error / 终态事件）已经
    // 把事实说明白；再挂一条"存储已落盘，稍后会自动稳定"是在说假话
    // （2026-11-14 现场：provider 400 之后横幅仍在承诺自动恢复）。
    for (const turn of stillPending()) {
      if (turn.outcome === "failed" || turn.outcome === "interrupted" ||
        String(snapshot?.chat?.error || "").trim() !== "") continue;
      // 宽限窗耗尽仍未收编：横幅如实出现（rowsVisible 按画面事实分叉文案）。
      // rowsVisible 是横幅的事实输入：该回合此刻是否仍持有**非空**本轮正文。
      // 持有 = overlay 正在把内容画在界面上（权威投影只是没收编）——横幅再说
      // "未同步到界面"就是假话（QA 2026-11-13 发现 3）。空占位行不算可见。
      const rowsVisible = (turn.rows || []).some(row =>
        String(row?.content || "").trim() !== "");
      diag.unsettledShown = (diag.unsettledShown || 0) + 1;
      reportDiag();
      options.onTurnUnsettled?.({
        turnID: turn.turnID, sessionID: turn.sessionID, rowsVisible
      });
    }
  }

  function rememberLiveTurnEvent(event) {
    const payload = decodePayloadText(event?.payload);
    const sessionID = String(event?.session_id || snapshot?.session?.id || "");
    const eventTurnID = String(event?.request_id || payload?.turn_id || "");
    const latestTurn = activeTurns[activeTurns.length - 1] || null;
    const existingTurn = eventTurnID
      ? activeTurns.find(turn => turn.turnID === eventTurnID) || null
      : null;
    // A host may enter a turn through Application events without a preceding
    // raw turn.started frame. message.added/delta still carry the stable
    // request_id and enough identity to seed the same live overlay. Without
    // this bootstrap every delta is buffered until the final message.added,
    // which makes a genuinely token-streamed turn appear as "Loading..." and
    // then pop in as one complete message.
    const startsAnotherTurn = Boolean(latestTurn && eventTurnID && eventTurnID !== latestTurn.turnID &&
      (event.kind === "message.added" && payload?.role === "user" ||
        latestTurn.terminalSeen ||
        String(snapshot?.chat?.request_id || "") === eventTurnID));
    if (!existingTurn && (!latestTurn || startsAnotherTurn) && eventTurnID) {
      const seedsUser = event.kind === "message.added" &&
        payload?.id && payload?.role === "user";
      const seedsAssistant = event.kind === "message.added" &&
        payload?.id && payload?.role === "assistant";
      const seedsDelta = event.kind === "message.delta" &&
        payload?.message_id && typeof payload.delta === "string" && payload.delta !== "" &&
        // 上游身份防线：delta 身份命中用户行时不得借自举把手伸进本回合
        // overlay（不 seed、不建行），拒绝线与下面的 delta 分支共用一个判据。
        !deltaHitsUserRow(payload.message_id);
      if (seedsUser || seedsAssistant || seedsDelta) {
        beginLiveTurn(sessionID, eventTurnID, seedsUser ? String(payload.content || "") : "");
      }
    }
    if (event?.kind === "turn.started" && payload?.turn_id) {
      const turnID = String(payload.turn_id);
      // 重放不重置认领：宿主重放窗口会把已应用的 turn.started 再送一遍
      // （applyEvent 按 delivery_seq 丢弃，但 rememberLiveTurnEvent 在去重之后
      // 运行也可能收到同 turn 的迟到帧）。同 turn 的重放若重建回合，会把
      // durable 身份清空、把回合开始基线换成"此刻的全表"，权威确认与空闲回收
      // 从此失效；只有新 turnID（真正的换代）才允许重建。
      if (activeTurns.some(turn => turn.turnID === turnID)) return;
      const inputText = typeof payload.input === "string" ? payload.input : "";
      // 本地临时投影之间的领取：turn.started 已被宿主受理，可从 pendingSubmissions
      // 认领一条"同会话、正文等于本轮输入"的最早 pending（含提交时就
      // queuedAtStart=true、此刻被晋升为本轮的队列提交——不再排斥它），把它的
      // clientMsgID 记进回合供后续 message.added / client_msg_ids 权威
      // 确认，并从 pendingSubmissions 移除——否则 optimistic 行（conversation
      // 用户行或 optimistic 队列项）与本轮 live user 行会重复画同一句话。
      // 没有完全匹配时保留原队列/conversation 投影行为。正文相等只用于这笔
      // 本地领取，不构成持久 ack；durable 确认仍只认真实 message id / client_msg_id。
      let claimed = null;
      if (inputText !== "") {
        const normalizedInput = normalizeText(inputText);
        const index = pendingSubmissions.findIndex(item =>
          item.sessionID === sessionID && normalizeText(item.text) === normalizedInput);
        if (index >= 0) claimed = pendingSubmissions.splice(index, 1)[0];
        // pending 扑空时回取身份记忆：权威快照可能已在 turn.started 之前认领了
        // 这笔提交（mid-turn 快照带回本轮用户行）。按"最后一笔同会话同文"回取
        // ——最后一笔是该回合用户行最晚落地的身份，也是重复 prompt 时最不容易
        // 认错的一笔（旧行的身份已被更早的回合消耗，见下方终态清空）。
        if (!claimed) {
          for (let scan = claimedSubmissions.length - 1; scan >= 0; scan -= 1) {
            const item = claimedSubmissions[scan];
            if (item.sessionID === sessionID && normalizeText(item.text) === normalizedInput) {
              claimed = claimedSubmissions.splice(scan, 1)[0];
              break;
            }
          }
        }
      }
      // request_id === turnID 的 message.added 带来的权威身份：持久确认只认这些
      // 真实 id / client_msg_ids；正文相等只作旧数据兜底。base 行在 helper 内
      // 快照，连续重发同一 prompt 时旧行不会替新回合确认持久化。
      beginLiveTurn(sessionID, turnID, inputText, claimed?.clientMsgID || "", claimed?.documents || []);
      return;
    }
    // 事件按自己的 request_id 路由到对应回合：上一回合的终态/收编帧迟到时
    // 不能落到当前回合头上。没有 turn id 的进程级收尾帧归属最新回合。
    const turn = existingTurn || (eventTurnID
      ? activeTurns.find(candidate => candidate.turnID === eventTurnID) || null
      : latestTurn);
    if (!turn) return;
    if (eventTurnID && eventTurnID !== turn.turnID) return;
    const turnID = turn.turnID;
    if (event.kind === "item.delta" && typeof payload?.delta === "string" && payload.delta !== "") {
      const id = `turn:${turnID}:assistant`;
      const index = turn.rows.findIndex(row => row.id === id);
      if (index < 0) {
        turn.rows.push({ id, role: "assistant", content: payload.delta });
      } else {
        turn.rows[index] = {
          ...turn.rows[index],
          content: String(turn.rows[index].content || "") + payload.delta
        };
      }
      return;
    }
    if (event.kind === "message.delta" && typeof payload?.delta === "string" && payload.delta !== "") {
      const id = String(payload?.message_id || "");
      if (!id) return;
      // 持久坐标去重（与 applyEventFlow 共用同一判据）：同一事实经重放再次
      // 到达时 delivery_seq 可能不同，live 正文不得再叠加一遍。
      if (isDuplicateDeltaEvent(event)) return;
      // 上游身份防线：delta 的 message_id 命中用户行时整体拒写——既不得修改
      // 用户正文，也不得在同回合已画出的 assistant 行之外另造一条无身份幽灵
      // 行（错误 delta 不进 conversation、不进 live overlay）。这是对上游身份
      // 漂移的拒绝线，不替代上游发送正确 message ID。
      if (deltaHitsUserRow(id)) return;
      // message.delta 携带的就是权威投影将使用的真实 assistant message id：
      // 在回合 overlay 下按该 id 立即建立可见临时行（不能只留给 _pending_deltas
      // 隐式缓冲），同 id 的后续 delta 连续追加；身份取自 message_id，从不
      // 用正文猜。真正 message.added / 权威快照到达后，overlay 的重复 id 过滤
      // 按持久行收敛，不会复制第二条投影。
      if (!turn.durableAssistant) turn.durableAssistant = { id };
      const index = turn.rows.findIndex(row => row.id === id);
      if (index < 0) {
        turn.rows.push({ id, role: "assistant", content: payload.delta });
      } else {
        turn.rows[index] = {
          ...turn.rows[index],
          content: String(turn.rows[index].content || "") + payload.delta
        };
      }
      rememberAppliedDelta(id, Number(event.source_seq || 0));
      return;
    }
    if (event.request_id === turnID &&
      ["message.added", "tool.started", "tool.completed"].includes(event.kind) &&
      payload?.id) {
      const index = turn.rows.findIndex(row => row.id === payload.id);
      if (index < 0) {
        // M2：持久用户行到位 → turn:*:user 临时行**原位转正**（key 换权威 id、
        // 位置不动）——顺序就是会话语义：用户行留在 assistant 流式行之前。
        // "移除+尾部 push"会把用户行排到 assistant 之后（流式错位渲染，
        // 2026-11-14 用户报告）；"不处理"则临时行+持久行并存（headless 回放
        // #17 实证的双行）。转正与 protocol.js 的 snapshot 侧清理同一语义
        // 同一时机，diag.provisionalRemoved 照旧计数。
        const provisionalUserID = `turn:${turnID}:user`;
        const provisionalIndex = payload.role === "user"
          ? turn.rows.findIndex(row => row.id === provisionalUserID)
          : -1;
        if (provisionalIndex >= 0) {
          turn.rows[provisionalIndex] = { ...payload };
          diag.provisionalRemoved += 1;
        } else {
          turn.rows.push({ ...payload });
        }
      } else {
        turn.rows[index] = {
          ...turn.rows[index],
          ...payload,
          // 空占位 added/tool 事件不得清空已流式累积的正文；权威非空正文胜出。
          content: String(payload?.content || "").trim() !== ""
            ? String(payload.content)
            : turn.rows[index].content
        };
      }
      if (event.kind === "message.added") {
        if (payload.role === "user") {
          // （原位转正已在上方通用插入完成；此处只登记 durable 身份与提交链
          // 确认，不再动行序。）
          const clientMsgIDs = (Array.isArray(payload.client_msg_ids) ? payload.client_msg_ids : [])
            .map(value => String(value)).filter(Boolean);
          // turn.started 已领取的本地提交 id 参与权威确认：宿主受理的那个提交
          // （同会话、正文与本轮输入一致）的用户行真实到来时，即使载荷丢了
          // client_msg_ids 也能按这笔身份确认。
          if (turn.submissionClientMsgID && !clientMsgIDs.includes(turn.submissionClientMsgID)) {
            clientMsgIDs.push(turn.submissionClientMsgID);
          }
          // ID 优先之外的有界兜底：权威用户行完全漏带 client 身份、且本会话内
          // 恰好只有一条与该行正文相同的 pending 提交时，按正文一对一认领并
          // 删除该 pending，把它登记进 durableUser（后续权威快照即使仍不带
          // client ID，也不会把 pending 再追加到回答底部）。同文多条的连发
          // 重试不满足一对一，不认领，绝不使用"全局第一条同文"。
          if (clientMsgIDs.length === 0) {
            const normalizedContent = normalizeText(payload.content);
            const matches = pendingSubmissions.filter(item =>
              item.sessionID === turn.sessionID &&
              normalizeText(item.text) === normalizedContent);
            if (matches.length === 1) {
              clientMsgIDs.push(matches[0].clientMsgID);
              pendingSubmissions = pendingSubmissions.filter(item => item !== matches[0]);
              // 同一笔身份进记忆：turn.started 若在此之后才到（迟到重放），领取
              // 仍能接回身份链（与 authorityIDs 认领路径同一出口语义）。
              claimedSubmissions.push({
                clientMsgID: matches[0].clientMsgID, text: matches[0].text, sessionID: matches[0].sessionID
              });
              if (claimedSubmissions.length > CLAIMED_SUBMISSIONS_LIMIT) {
                claimedSubmissions = claimedSubmissions.slice(-CLAIMED_SUBMISSIONS_LIMIT);
              }
            }
          }
          // 身份归属修正：同回合若曾把该 id 当 assistant 记入 durable 身份
          //（delta 先于角色揭晓到达的窗口），以 message.added 的 user 角色为准
          // 撤销，防止用户 id 冒充 assistant 身份参与后续确认。
          if (turn.durableAssistant && String(turn.durableAssistant.id) === String(payload.id)) {
            turn.durableAssistant = null;
          }
          turn.durableUser = {
            id: String(payload.id),
            clientMsgIDs
          };
        } else if (payload.role === "assistant") {
          turn.durableAssistant = { id: String(payload.id) };
        }
      }
      return;
    }
    // terminal 只标记收尾事实，不在这里清行：清除必须等权威快照确认持久化。
    // chat.changed(running=false) 是"提交已完成"的信号（后端 Publish 在 Commit
    // 之后发布），单独记入 chatTerminatedSeen——终态对账（M4）只认它；
    // turn.completed 早于 Commit，只置 terminalSeen（吸收判定用），不能当
    // 对账起点（此刻刷新必然缺最终行，QA 2026-11-14 闪屏根因）。
    if (event.kind === "chat.changed" && payload && payload.running === false) {
      if (!turn.terminalSeen) turn.terminalSeenAt = Date.now();
      turn.terminalSeen = true;
      turn.chatTerminatedSeen = true;
      // 终态对账调度挂在“提交已完成”信号上（2026-11-14 append-only 改造）：
      // chat.changed 后于 Commit，到达即可调度（每回合一次，链尾轮询收编）。
      // 必须在 terminalSeen 置位之后调度——调度按回合的终态标志过滤。
      scheduleTerminalReconcile();
      return;
    }
    if (["turn.completed", "turn.interrupted", "turn.failed"].includes(event.kind)) {
      if (!turn.terminalSeen) turn.terminalSeenAt = Date.now();
      turn.terminalSeen = true;
      // 终态结论随回合记下：失败/中断没有"待收编的助手正文"，M4 不得把它们
      // 当成"内容已产生但投影慢"去弹收编横幅（2026-11-14 现场：400 失败回合
      // 右下角出现"稍后会自动落定"，但那条助手行永远不会存在）。
      if (event.kind === "turn.failed") turn.outcome = "failed";
      if (event.kind === "turn.interrupted") turn.outcome = "interrupted";
      // turn.completed 早于 Commit，也挂（吞帧双保险），但都不触发整份刷新。
      scheduleTerminalReconcile();
    }
  }

  // durableTurnAcked 判定权威快照是否已把本轮乐观行收编为持久事实：
  // 用户行按身份确认（liveRowOnAuthority，唯一判定）；只有自举回合
  // （turn.started 缺席、无乐观用户行可守护）才豁免用户侧确认，只等助手行
  // 到位。助手行同样身份优先，正文兜底必须覆盖已完成流式内容且排除旧行。
  // running=false 与该确认同时成立才允许清 liveTurn；仅 running=false（快照里
  // 还看不到行，即收尾通知先于最终持久提交）不足以清行。
  function durableTurnAcked(candidate, liveTurn) {
    const messages = candidate.conversation || [];
    const protectsUserRow = normalizeText(liveTurn.input) !== "" ||
      (liveTurn.rows || []).some(row => row?.role === "user");
    const userAcked = !protectsUserRow ||
      messages.some(message => userRowOnAuthority(message, liveTurn));
    if (!userAcked) return false;
    return messages.some(message => assistantSettledRow(message, liveTurn));
  }

  // replayGap 补取 lastEventSeq 之后缺的事件。返回 false 表示宿主补不齐（窗口
  // 已淘汰、宿主不支持补取或补取途中又不一致），调用方退回权威快照重拉。
  async function replayGap(gapSeq) {
    if (options.sessionEvents && snapshot?.session?.id) {
      try {
        const page = await options.sessionEvents(snapshot.session.id, lastSourceSeq, 200);
        if (page && Array.isArray(page.events) && page.events.length > 0) {
          for (const row of page.events) {
            if (Number(row?.source_seq || 0) > lastSourceSeq) {
              lastSourceSeq = Number(row.source_seq);
            }
          }
          // Durable rows prove the recovery source advanced. Reconcile the
          // composed board/body view once from the owning sessiond.
          // 水位抬到 gapSeq：sessionEvents 返回的行是**持久事实**——缺口帧的
          // 内容已落盘，陈旧快照竞态（刷新被 revision floor 拒收）只造成暂时
          // 投影滞后，下一条被接受的权威快照必然带回这些行；宿主据此不必重推
          // 这段。若被吞的缺口帧里含终态帧（视图从此再无事件到达），由下面的
          // 终态兜底（reconcileTerminalTurn）主动对账，不会静默卡死。
          lastEventSeq = Math.max(lastEventSeq, Number(gapSeq || 0));
          await refresh({ scroll: "auto" });
          return true;
        }
      } catch {
        // fall through to the live replay window
      }
    }
    if (!options.replay || !snapshot) return false;
    let outcome = null;
    try { outcome = await options.replay(lastEventSeq); }
    catch { return false; }
    if (!outcome || !outcome.covered || !Array.isArray(outcome.events)) return false;
    for (const item of outcome.events) {
      // 重放与实时投递是同一事实的两个到达路径：回合身份、pending 认领和最终
      // 投影必须共用同一入口，不能在这里退化成裸 applyEvent。delta 的持久坐标
      // 去重同样共用 isDuplicateDeltaEvent：重放窗口里的重复正文不再叠加，
      // 只推进投递水位；liveTurn 记录放在 applyEvent 去重之后。
      const beforeSeq = lastEventSeq;
      if (isDuplicateDeltaEvent(item)) {
        lastEventSeq = Math.max(lastEventSeq, Number(item.delivery_seq || 0));
        continue;
      }
      const step = applyEvent(snapshot, item, lastEventSeq, snapshotRevisionFloor);
      if (step.error || step.needsRefresh) return false;
      if (!step.dropped && step.lastSeq !== beforeSeq) rememberLiveTurnEvent(item);
      lastEventSeq = step.lastSeq;
      snapshot = projectEventSnapshot(step.snapshot);
      if (step.changed) options.onIncremental(snapshot, step.changed, step.payload);
    }
    return true;
  }

  // 回执告诉宿主"这些序号我已应用"，宿主因此不需要用轮询去猜自己是否漏了事件。
  function reportApplied() { options.onApplied?.(lastEventSeq); }

  function beginSubmission(clientMsgID, text, attachments = {}) {
    const id = String(clientMsgID || "").trim();
    const content = String(text || "");
    const documents = Array.isArray(attachments?.documents)
      ? attachments.documents.filter(doc => String(doc?.ref ?? "") !== "").map(doc => ({ ...doc }))
      : [];
    const images = Array.isArray(attachments?.images)
      ? attachments.images.filter(image => String(image?.ref ?? "") !== "").map(image => ({ ...image }))
      : [];
    const sessionID = snapshot?.session?.id || "";
    if (!snapshot || !id || !sessionID || (!content.trim() && documents.length === 0 && images.length === 0)) return false;
    if (!pendingSubmissions.some(item => item.clientMsgID === id)) {
      pendingSubmissions.push({
        clientMsgID: id, text: content, sessionID,
        documents,
        images,
        // submittedAt 只服务诊断探针（pendingAliveMs），不参与认领判据。
        submittedAt: Date.now(),
        // queued 的**唯一权威是提交回执**（confirmSubmission）；这里只是回执
        // 到达前的乐观预画，用提交瞬间的本地 running 冻结一次，之后不再随
        // chat.changed 反复重判（否则同一笔提交会在对话/队列之间来回跳）。
        // 本地 running 有滞后窗口（回合刚起/刚收尾），回执一到就按权威覆盖。
        queued: Boolean(snapshot?.chat?.running),
        queuedConfirmed: false
      });
    }
    snapshot = projectOptimisticSubmissions(snapshot);
    options.onIncremental?.(snapshot, "submission.pending", { client_msg_id: id, content });
    return true;
  }

  // confirmSubmission 用提交回执（dto.ChatReceipt.queued）落定一笔提交的展示面。
  // 回执是权威：queued=true → 队列条；queued=false → 对话行。落定后立刻重投影，
  // 不等下一条聊天事件（那正是"进度要等下一个消息发出才出现"的来源）。
  // 提交后防停滞看门狗：若 confirmSubmission(queued=false) 后推送流迟迟未送达
  // turn.started / chat.changed(running=true)，自动补拉权威快照自愈对话区与右栏状态。
  let pendingWatchdogTimer = null;

  function clearPendingWatchdog() {
    if (pendingWatchdogTimer !== null) {
      clearTimeout(pendingWatchdogTimer);
      pendingWatchdogTimer = null;
    }
  }

  function schedulePendingWatchdog(clientMsgID, sessionID, delayMs = 1500, attempt = 0) {
    if (typeof setTimeout !== "function") return;
    clearPendingWatchdog();
    pendingWatchdogTimer = setTimeout(() => {
      pendingWatchdogTimer = null;
      const stillWaiting = pendingSubmissions.some(
        entry => entry.clientMsgID === clientMsgID &&
          entry.sessionID === sessionID &&
          !pendingQueued(entry, snapshot?.chat || {})
      );
      if (!stillWaiting) return;
      if (snapshot?.session?.id !== sessionID) return;
      // 即使 chat.running=true 也要刷新一次：事件流若在回合中途停滞（丢帧/
      // 订阅静默），等待态不能靠用户切换会话才恢复（docs/issue/new-session-state-stall.md）。
      const wasRunning = Boolean(snapshot?.chat?.running);
      void refresh({ scroll: false }).then(() => {
        const remaining = pendingSubmissions.some(entry =>
          entry.clientMsgID === clientMsgID &&
          entry.sessionID === sessionID &&
          !pendingQueued(entry, snapshot?.chat || {}));
        if (!remaining) return;
        // 运行中最多再探两次（间隔 3s），非运行态维持原有的一次重试预算。
        const maxAttempts = wasRunning ? 2 : 1;
        if (attempt < maxAttempts) {
          schedulePendingWatchdog(clientMsgID, sessionID, 3000, attempt + 1);
        }
      });
    }, delayMs);
  }

  function confirmSubmission(clientMsgID, outcome = {}) {
    const id = String(clientMsgID || "").trim();
    if (!id) return false;
    const item = pendingSubmissions.find(entry => entry.clientMsgID === id);
    if (!item) return false;
    const queued = outcome?.queued === true;
    const changed = item.queued !== queued;
    item.queued = queued;
    item.queuedConfirmed = true;
    if (!queued) {
      schedulePendingWatchdog(id, item.sessionID);
    } else {
      clearPendingWatchdog();
    }
    if (snapshot && changed) {
      snapshot = projectOptimisticSubmissions(snapshot);
      options.onIncremental?.(snapshot, "submission.pending", { client_msg_id: id, queued });
    }
    return changed;
  }

  function cancelSubmission(clientMsgID) {
    const id = String(clientMsgID || "").trim();
    if (!id) return;
    clearPendingWatchdog();
    pendingSubmissions = pendingSubmissions.filter(item => item.clientMsgID !== id);
    if (!snapshot) return;
    snapshot = projectOptimisticSubmissions(snapshot);
    options.onIncremental?.(snapshot, "submission.pending", { client_msg_id: id, cancelled: true });
  }

  // beginQueueCommit 登记一条「整批 commit 出去、等回执」的输入：构造与初始态
  // 由 queue-lifecycle.js 唯一拥有（createQueueCommitPending → inflight）。
  // 回执到达前它只以就绪段乐观桥接行出现；回执确认后由 projectOptimisticSubmissions
  // 投影成对话区 pending 用户行，直到权威用户行按 client_msg_ids 认领。
  function beginQueueCommit(clientMsgID, text, attachments = {}) {
    const id = String(clientMsgID || "").trim();
    const content = String(text || "");
    if (!id || !content.trim()) return false;
    if (!pendingSubmissions.some(item => item.clientMsgID === id)) {
      const entry = createQueueCommitPending({
        clientMsgID: id,
        content,
        sessionID: snapshot?.session?.id || "",
        submittedAt: Date.now(),
        documents: attachments?.documents || [],
        images: attachments?.images || []
      });
      if (!entry) return false;
      pendingSubmissions.push(entry);
    }
    if (!snapshot) return true;
    snapshot = projectOptimisticSubmissions(snapshot);
    options.onIncremental?.(snapshot, "submission.pending", { client_msg_id: id, content, queued: true });
    return true;
  }

  // confirmQueueCommit 回执到了：窗口「换面」不「关窗」——条目保留在 pendingSubmissions
  // （queuedConfirmed=true），由 projectOptimisticSubmissions 投影成对话区 pending 用户行；
  // 权威用户行按 client_msg_ids 认领时才移出。提前 splice 会造成「编辑段已清空、权威
  // 队列/用户行未到达」之间的内容消失空窗（2026-12-17 用户报告根因）。
  function confirmQueueCommit(clientMsgID) {
    const id = String(clientMsgID || "").trim();
    if (!id) return false;
    const index = pendingSubmissions.findIndex(entry => entry.clientMsgID === id && entry.queueCommit === true);
    if (index < 0) return false;
    const confirmed = confirmQueueCommitPending(pendingSubmissions[index]);
    if (!confirmed) return false;
    pendingSubmissions[index] = confirmed;
    if (!snapshot) return true;
    snapshot = projectOptimisticSubmissions(snapshot);
    options.onIncremental?.(snapshot, "submission.pending", { client_msg_id: id, queued: true, confirmed: true });
    return true;
  }

  // cancelQueueCommit commit 失败：撤掉这条乐观行（它没进就绪队列）。调用方负责把
  // 正文放回编辑队列，用户可以改完重发。
  function cancelQueueCommit(clientMsgID) {
    const id = String(clientMsgID || "").trim();
    if (!id) return false;
    const before = pendingSubmissions.length;
    pendingSubmissions = pendingSubmissions.filter(item => item.clientMsgID !== id);
    if (pendingSubmissions.length === before) return false;
    if (!snapshot) return true;
    snapshot = projectOptimisticSubmissions(snapshot);
    options.onIncremental?.(snapshot, "submission.pending", { client_msg_id: id, cancelled: true });
    return true;
  }

  // pendingQueued 判定一笔提交该在**哪个表面**展示：queued=true 走队列条，
  // false 走对话乐观行。唯一权威是提交回执（confirmSubmission 写入）；回执
  // 未到时用提交瞬间冻结的乐观值（beginSubmission 写入）。
  function pendingQueued(item, chat) {
    if (item?.queued === true || item?.queued === false) return item.queued;
    return Boolean(chat?.running);
  }

  // projectOptimisticSubmissions removes the previous temporary projection first,
  // then records whichever pending IDs are not yet represented by authority.
  // authority 只从权威行/权威队列采集：自己投影出来的乐观行
  // （optimistic_client_msg_id / optimistic: true）不是权威，若从它们采集会让
  // pending 自己认领自己——撤掉 pending、清掉乐观行，conversation 变成空表。
  //
  // authoritative=true 只用于整份权威快照（acceptSnapshot）：只有快照能证明
  // "这笔提交已经不存在了"（急停两次/清队列），增量事件不足以证明。
  function projectOptimisticSubmissions(base, { authoritative = false } = {}) {
    if (!base) return base;
    const conversationIDs = new Set();
    for (const message of base.conversation || []) {
      if (message?.optimistic_client_msg_id) continue;
      for (const id of message?.client_msg_ids || []) conversationIDs.add(String(id));
    }
    const chat = { ...(base.chat || {}) };
    // 权威队列（服务端就绪队列）：两段队列落地后前端不再往这里塞乐观行，它就是后端
    // 投影本身（带 client_msg_ids 的那些条）。
    const baseQueue = Array.isArray(chat.input_queue_items)
      ? chat.input_queue_items
      : (Array.isArray(chat.input_queue) ? chat.input_queue : [])
        .filter(Boolean)
        .map(content => ({ content: String(content) }));
    // 形状归一：权威队列字段永远是数组（后端没给就是空表），内容一律来自后端——
    // 前端只补形状，不改写它的一条。
    chat.input_queue_items = baseQueue;
    const queueIDs = new Set();
    for (const item of baseQueue) {
      for (const id of item?.client_msg_ids || []) queueIDs.add(String(id));
    }
    // 只有真实 message.added 的 client_msg_id 或权威 queue item 认领后才撤 pending。
    // 例外（陈旧回声回收）：空闲态（不 running、没有活跃回合或活跃回合都已见终态）
    // 下权威里已有同文用户行——raw 路径（turn.started/item.delta/turn.completed，
    // 无 message.added）的持久行不带 client_msg_ids，认领永远不会到来；此时
    // pending 是上一轮的回声，保留只会把用户输入画成两条。终态即放行是
    // liveTurn 生命周期终态的一部分：终态钟响后不再让滞留的回合阻挡
    // 回收。运行中绝不按内容回收（队列语义边界，9f7dcb8a 判例不得回退）。
    // 已由回执确认排队的提交不参与这条内容回收（正文相同不代表同一笔输入）。
    if (!chat.running && activeTurns.every(turn => turn.terminalSeen)) {
      // 陈旧回声回收只针对 raw/旧路径中**不带任何身份**（既无 turn_id 也无 client_msg_ids）
      // 的持久用户行；已带 turn_id 或 client_msg_ids 的持久行属于已归属的历史回合，
      // 绝不能拿它去吞掉第二轮同文的新提交。
      const legacyDurableUserTexts = new Set((base.conversation || [])
        .filter(message => message?.role === "user" && !message?.optimistic_client_msg_id &&
          !String(message?.turn_id || "").trim() &&
          !(Array.isArray(message?.client_msg_ids) && message.client_msg_ids.length > 0))
        .map(message => normalizeText(message?.content)));
      const surviving = [];
      for (const item of pendingSubmissions) {
        if (item.sessionID !== base.session?.id ||
          pendingQueued(item, chat) ||
          !legacyDurableUserTexts.has(normalizeText(item.text))) {
          surviving.push(item);
          continue;
        }
        // 陈旧回声回收同样要进身份记忆：这条权威行就是这笔提交的用户行（只是
        // 持久行不带 client_msg_ids、按身份的认领永远不会来）。迟到的
        // turn.started（重放窗口/事件迟到）领取时才能接回身份链，否则 reducer
        // 会为同一段输入再画一条 turn:*:user 临时行——相邻两行同文
        // （QA 2026-11-13 M2）。回收本身（撤乐观行）不变：运行中绝不按内容回收
        // 的队列语义边界原样保留。
        claimedSubmissions.push({ clientMsgID: item.clientMsgID, text: item.text, sessionID: item.sessionID, documents: item.documents || [] });
        if (claimedSubmissions.length > CLAIMED_SUBMISSIONS_LIMIT) {
          claimedSubmissions = claimedSubmissions.slice(-CLAIMED_SUBMISSIONS_LIMIT);
        }
      }
      pendingSubmissions = surviving;
    }
    // 身份认领：被权威认领的 pending 就地移入 claimedSubmissions（身份记忆），
    // 而不是直接丢弃——turn.started 迟到时还要靠它接回身份链（见上）。
    //
    // 两种认领的处置刻意不同：
    //   - 对话用户行认领 → 撤 pending（行已经在对话里，保留会画第二份）；
    //   - 权威队列项认领 → **保留 pending 并标 queued**：队列项只是"它现在在
    //     队列里"的临时身份，回合收尾会把队列清空、合并用户行随后才到。
    //     提前丢掉 pending 就会出现"队列清空到用户行到达之间，这笔输入两边
    //     都不在"的空窗（用户看到的吞输入）。
    const stillPending = [];
    for (const item of pendingSubmissions) {
      if (item.sessionID !== base.session?.id) {
        stillPending.push(item);
        continue;
      }
      if (claimPendingByIdentity(conversationIDs, item.clientMsgID)) {
        claimedSubmissions.push({ clientMsgID: item.clientMsgID, text: item.text, sessionID: item.sessionID, documents: item.documents || [] });
        if (claimedSubmissions.length > CLAIMED_SUBMISSIONS_LIMIT) {
          claimedSubmissions = claimedSubmissions.slice(-CLAIMED_SUBMISSIONS_LIMIT);
        }
        continue;
      }
      if (claimPendingByIdentity(queueIDs, item.clientMsgID)) {
        item.queued = true;
        stillPending.push(item);
        continue;
      }
      // 当前回合行认领自己的空闲提交（M2 快照先行窗口）：权威里已有
      // turn_id === chat.request_id 的本轮用户行、且恰有一条**空闲提交**
      // 正文同文时，该行就是这条提交的回合行——认领，撤乐观行。为什么不走
      // "运行中按内容回收"（9f7dcb8a 边界）：那条判例禁的是把滞留回声/队列
      // 提交按正文错认——这里被认领的只能是空闲提交（它必然就是当前回合的
      // 输入；回执判定排队的提交永远不在认领之列），且行身份有 turn_id 钉死
      // 到当前回合，不是裸正文匹配。
      if (chat.running && pendingQueued(item, chat) === false) {
        const requestTurnID = String(chat.request_id || "");
        if (requestTurnID !== "" &&
          (base.conversation || []).some(message =>
            message?.role === "user" && !message?.optimistic_client_msg_id &&
            String(message?.turn_id || "") === requestTurnID &&
            normalizeText(message?.content) === normalizeText(item.text))) {
          claimedSubmissions.push({ clientMsgID: item.clientMsgID, text: item.text, sessionID: item.sessionID, documents: item.documents || [] });
          if (claimedSubmissions.length > CLAIMED_SUBMISSIONS_LIMIT) {
            claimedSubmissions = claimedSubmissions.slice(-CLAIMED_SUBMISSIONS_LIMIT);
          }
          continue;
        }
      }
      // 权威快照证明它已经不存在：确认排队过、但快照里既没有队列项也没有
      // 对应用户行（急停两次 / 显式清队列 / 宿主丢弃）。留成幽灵行就是
      // 反方向的错。增量事件不做这条判定——提升窗口里队列先清、合并用户行
      // 后到，靠 pending 保住可见性。
      if (authoritative && item.queuedConfirmed === true && item.queued === true && !chat.running && baseQueue.length === 0) {
        claimedSubmissions.push({ clientMsgID: item.clientMsgID, text: item.text, sessionID: item.sessionID, documents: item.documents || [] });
        if (claimedSubmissions.length > CLAIMED_SUBMISSIONS_LIMIT) {
          claimedSubmissions = claimedSubmissions.slice(-CLAIMED_SUBMISSIONS_LIMIT);
        }
        continue;
      }
      stillPending.push(item);
    }
    pendingSubmissions = stillPending;

    const conversation = (base.conversation || []).filter(message => !message?.optimistic_client_msg_id);
    const optimisticQueue = [];
    for (const pending of pendingSubmissions) {
      // 队列整批提交回执确认后：条目留在对话区成为 pending 用户行（带 pending_queue
      // 标识），直到权威用户行按 client_msg_ids 认领；权威队列项已认领时也不撤
      // （提升窗口里队列先清、合并用户行后到，靠它保住可见性）。
      if (queueCommitPendingSurface(pending) === "conversation-pending") {
        const pendingRow = queueCommitPendingConversationRow(pending);
        if (pendingRow) conversation.push(pendingRow);
        continue;
      }
      if (pendingQueued(pending, chat)) {
        // 排队展示：权威队列项已经在 baseQueue 里就不重复画（认领时已保留
        // pending，去掉这一条会变成同一笔提交两个队列行）。
        if (queueIDs.has(pending.clientMsgID)) continue;
        optimisticQueue.push({
          client_msg_ids: [pending.clientMsgID],
          content: pending.text,
          optimistic: true
        });
        continue;
      }
      // 空闲提交：在权威认领前必须保持 conversation 用户行——
      // chat.changed(running=true) 的空权威队列不能吞掉它，也不搬进队列。
      conversation.push({
        id: `client:${pending.clientMsgID}`,
        role: "user",
        content: pending.text,
        ...(pending.documents?.length ? { documents: pending.documents } : {}),
        client_msg_ids: [pending.clientMsgID],
        optimistic_client_msg_id: pending.clientMsgID
      });
    }
    // 权威面（chat.input_queue_items / chat.input_queue / chat.queued_count）**原样保留**：
    // 就绪队列是服务端事实，前端不得回写（设计稿缺陷 D2）。徽标数字与"排队中 N 条"
    // 因此恒等于后端就绪队列条数。
    //
    // 乐观投影只落在**本地字段** optimistic_queue_items 上：它是「commit 已发出、回执
    // 未到」这一小段窗口的桥接行（无下标、无编辑动作），窗口一关就空，权威队列由
    // 后端投影接管。
    // 只要本会话还有未认领的非排队直接提交（刚按下发送，或 confirmSubmission
    // 已确认非排队开轮、等待 turn.started / chat.changed(running=true) 到达），
    // 视图就必须呈现活跃等待态：
    // - 已有历史消息的活跃会话（宿主已在运行）置 submission_pending=true → 显示 "Waiting…"，
    //   绝不再把第 N 轮对话误报成 "Starting session…"（正在确认会话宿主）；
    // - 尚无历史消息的冷会话才置 activation_pending=true → 显示 "Starting session…"。
    const hasDirectPending = pendingSubmissions.some(
      pending => pending.sessionID === base.session?.id && !pendingQueued(pending, chat)
    );
    if (hasDirectPending && !chat.running) {
      const hasDurableHistory = (base.conversation || []).some(
        message => message && !message.optimistic_client_msg_id
      );
      if (hasDurableHistory) {
        chat.submission_pending = true;
      } else {
        chat.activation_pending = true;
      }
    } else if (!hasDirectPending) {
      clearPendingWatchdog();
    }
    chat.optimistic_queue_items = optimisticQueue;
    return { ...base, conversation, chat };
  }

  async function loadMoreHistory(request = {}) {
    if (typeof options.loadMoreHistory === "function") {
      const currentWindow = computeMessageWindow(snapshot);
      const result = await options.loadMoreHistory({ ...request, window: currentWindow });
      if (!result) return false;
      if (Array.isArray(result) || (Array.isArray(result.messages) && !result.session)) {
        if (!snapshot) return false;
        snapshot = normalizeHistoryWindow(prependHistorySnapshot(snapshot, result));
        options.onSnapshot(snapshot, {
          scrollMode: request.scrollMode || "preserve",
          window: computeMessageWindow(snapshot)
        });
        return true;
      }
      return acceptSnapshot(result, request.scrollMode || "preserve");
    }
    if (typeof options.loadSnapshot === "function") {
      return refresh({ scroll: request.scrollMode || "preserve" });
    }
    return false;
  }

  return {
    refresh, handleEvent, acceptSnapshot, acceptBaseline, loadMoreHistory,
    beginSubmission, cancelSubmission, confirmSubmission,
    beginQueueCommit, confirmQueueCommit, cancelQueueCommit,
    current: () => snapshot,
    messageWindow: () => computeMessageWindow(snapshot),
    appliedSeq: () => lastEventSeq
  };
}

// assistantContentExtends 判定 live 正文是否只是权威正文**同一段流的更远进度**
// （normalizeText 后权威是 live 的严格前缀）。快照提交前同 id 的旧值不得回退
// 已经流式显示的内容；但最终正文被清理/改写（不是前缀）时仍以权威为准——
// 这是 identity 语义下的既有裁决，这里只加"同一段流不能倒退"这一条。
function assistantContentExtends(authorityContent, liveContent) {
  const authority = normalizeText(authorityContent);
  const live = normalizeText(liveContent);
  if (authority === "" || live === "") return false;
  return live.length > authority.length && live.startsWith(authority);
}

// snapshotLastSeqOf 取快照的会话持久水位（last_seq）：宿主直出的快照可能带
// last_seq；契约快照用 conversation_revision（当前会话事件流最大 Seq）承载同一
// 事实。last_seq 为正数即优先；缺省或 0 时回落 conversation_revision，避免
// 已废弃/缺省的 0 遮蔽真实水位。
function snapshotLastSeqOf(value) {
  const explicit = Number(value?.last_seq);
  if (Number.isFinite(explicit) && explicit > 0) return explicit;
  return Number(value?.conversation_revision || 0);
}

// snapshotIsStale 判定同一订阅代（同会话）内候选快照是否真的落后：只有 revision
// **更小**且 last_seq 不更大才拒收。revision 回落但会话事件流走得更远（last_seq
// 更大）的快照是更新的事实，必须接受；revision **相等**保持旧语义（接受）——
// 同一 revision 下仍可能有非 revision 推进的投影更新（如 board/snapshot.changed），
// 不得静默吞掉。订阅换代基线（acceptBaseline）允许 revision 归零。
function snapshotIsStale(candidate, current, { allowRevisionReset = false } = {}) {
  if (!current) return false;
  const candidateRevision = Number(candidate?.revision || 0);
  if (allowRevisionReset && candidateRevision === 0) return false;
  const currentRevision = Number(current?.revision || 0);
  if (candidateRevision >= currentRevision) return false;
  return snapshotLastSeqOf(candidate) <= snapshotLastSeqOf(current);
}

// preferDuplicateMessage 判定同 id 的重复条目里后到的是否应替换先到的。
// 收编窗口会出现同一 message id 的空占位与已填正文（或更长的同一段流）两份投影：
// 先到先得会把有正文的那一份丢掉（对话区"结果消失"）。只在"先到是空占位"或
// "同角色 assistant 且后到是同一段流的更远进度"时替换，其余情况保持先到（同 id
// 不同正文的最终改写由权威刷新负责）。
function preferDuplicateMessage(previous, incoming) {
  if (!previous || typeof previous !== "object") return true;
  if (!incoming || typeof incoming !== "object") return false;
  const previousText = String(previous.content || "");
  const incomingText = String(incoming.content || "");
  if (previousText.trim() === "") return incomingText.trim() !== "";
  if (previous.role === "assistant" && incoming.role === "assistant") {
    return assistantContentExtends(previousText, incomingText);
  }
  return false;
}

function deduplicateMessages(messages) {
  const list = Array.isArray(messages) ? messages : [];
  const indexByID = new Map();
  const deduped = [];
  for (const message of list) {
    if (!message || typeof message !== "object") continue;
    const id = String(message.id || "");
    if (id !== "") {
      const existing = indexByID.get(id);
      if (existing !== undefined) {
        if (preferDuplicateMessage(deduped[existing], message)) deduped[existing] = message;
        continue;
      }
      indexByID.set(id, deduped.length);
    }
    deduped.push(message);
  }
  return deduped;
}

// computeMessageWindow 计算当前快照的精确消息窗口（start/end/total/loaded/
// remaining/trailing/hasMoreHistory/atTail）。口径与后端一致：durable 条数只计
// 对话消息，排除 system 引导消息、工具回合（tool/tool_result/纯 tool_call）与
// 前端临时行（turn:* / client:* / optimistic），并按 id 去重。
export function computeMessageWindow(snapshot) {
  if (!snapshot || !Array.isArray(snapshot.conversation)) {
    return {
      start: 0,
      end: 0,
      total: 0,
      loaded: 0,
      loadedCount: 0,
      remaining: 0,
      trailing: 0,
      windowSize: 0,
      hasMoreHistory: false,
      atTail: true
    };
  }
  const deduped = deduplicateMessages(snapshot.conversation);
  const durable = deduped.filter(isDurableDialogueMessage);
  const loaded = durable.length;
  const rawTotal = Math.max(0, Math.trunc(Number(snapshot.total_messages || 0) || 0));
  const rawOffset = Math.max(0, Math.trunc(Number(snapshot.history_offset || 0) || 0));
  const total = rawTotal > 0 ? Math.max(rawTotal, rawOffset + loaded) : loaded;
  const start = rawTotal > 0 ? Math.min(rawOffset, Math.max(0, total - loaded)) : rawOffset;
  const end = Math.min(total, start + loaded);
  const remaining = start;
  const trailing = Math.max(0, total - end);
  const windowSize = Math.max(0, Math.trunc(Number(snapshot.conversation_window || 0) || 0));
  const hasMoreHistory = rawTotal > 0 ? start > 0 : Boolean(snapshot.has_more_history);
  return {
    start,
    end,
    total,
    loaded,
    loadedCount: loaded,
    remaining,
    trailing,
    windowSize,
    hasMoreHistory,
    atTail: trailing === 0
  };
}

// normalizeHistoryWindow 消除快照上的重复消息与陈旧 has_more_history（例如
// total_messages>0 且 history_offset===0 时 has_more_history 必须为 false）。
export function normalizeHistoryWindow(snapshot) {
  if (!snapshot || !Array.isArray(snapshot.conversation)) return snapshot;
  const conversation = deduplicateMessages(snapshot.conversation);
  const next = conversation.length === snapshot.conversation.length
    ? snapshot
    : { ...snapshot, conversation };
  const rawTotal = Math.max(0, Math.trunc(Number(next.total_messages || 0) || 0));
  if (rawTotal <= 0) return next;
  const win = computeMessageWindow(next);
  if (next.history_offset === win.start &&
    next.total_messages === win.total &&
    Boolean(next.has_more_history) === win.hasMoreHistory) {
    return next;
  }
  return {
    ...next,
    history_offset: win.start,
    total_messages: win.total,
    has_more_history: win.hasMoreHistory
  };
}

// prependHistorySnapshot 把更早一页消息前插到当前快照：按 id 去重（绝不重复
// 计数或重复渲染），精确回退 history_offset，并在到顶时清掉陈旧 has_more_history。
export function prependHistorySnapshot(currentSnapshot, earlierPayload) {
  if (!currentSnapshot) return currentSnapshot;
  const existing = deduplicateMessages(currentSnapshot.conversation || []);
  const existingIDs = new Set(existing.map(m => String(m?.id || "")).filter(Boolean));
  const incoming = Array.isArray(earlierPayload)
    ? earlierPayload
    : (Array.isArray(earlierPayload?.messages) ? earlierPayload.messages : []);
  const prepended = [];
  const prependedIDs = new Set();
  for (const message of incoming) {
    if (!message || typeof message !== "object") continue;
    const id = String(message.id || "");
    if (id !== "") {
      if (existingIDs.has(id) || prependedIDs.has(id)) continue;
      prependedIDs.add(id);
    }
    prepended.push(message);
  }
  const prependedDurableCount = prepended.filter(isDurableDialogueMessage).length;
  const nextConversation = [...prepended, ...existing];
  const nextDurableCount = nextConversation.filter(isDurableDialogueMessage).length;
  const prevOffset = Math.max(0, Math.trunc(Number(currentSnapshot.history_offset || 0) || 0));
  const explicitOffset = !Array.isArray(earlierPayload) && earlierPayload?.history_offset !== undefined
    ? Math.max(0, Math.trunc(Number(earlierPayload.history_offset) || 0))
    : null;
  const nextOffset = explicitOffset !== null
    ? explicitOffset
    : Math.max(0, prevOffset - prependedDurableCount);
  const explicitTotal = !Array.isArray(earlierPayload) && earlierPayload?.total_messages !== undefined
    ? Math.max(0, Math.trunc(Number(earlierPayload.total_messages) || 0))
    : 0;
  const prevTotal = Math.max(0, Math.trunc(Number(currentSnapshot.total_messages || 0) || 0));
  const nextTotal = Math.max(explicitTotal, prevTotal, nextOffset + nextDurableCount);
  const nextHasMore = nextTotal > 0
    ? nextOffset > 0
    : Boolean(!Array.isArray(earlierPayload) ? earlierPayload?.has_more_history : currentSnapshot.has_more_history);
  return {
    ...currentSnapshot,
    conversation: nextConversation,
    history_offset: nextOffset,
    total_messages: nextTotal,
    has_more_history: nextHasMore
  };
}

// liveTurn 身份确认辅助（createGUIClient 内外共用，不持有闭包状态）：
// 身份 = request_id === turnID 的 message.added 绑定的真实 id / client_msg_ids；
// 正文相等只在没有任何身份（旧数据）时兜底，且必须排除回合开始基线里的旧行，
// 否则重发同一 prompt 时旧 user/旧 assistant 会把新 liveTurn 误判为已持久化。
// claimPendingByIdentity 是提交认领的唯一身份判定入口：pending 提交是否被
// 权威事实认领，只看 client_msg_id 命中权威集合（权威行/权威队列/client 载荷
// 采集到的任何 ID 集合），绝不按正文猜身份。正文相等只在完全没有任何身份
// （旧数据）时按 userRowTextMatch 兜底。
function claimPendingByIdentity(authorityIDs, messageID) {
  const id = String(messageID || "").trim();
  if (id === "") return false;
  for (const candidate of authorityIDs) {
    if (String(candidate) === id) return true;
  }
  return false;
}

function liveUserMatch(message, liveTurn) {
  if (message?.role !== "user" || !liveTurn.durableUser) return false;
  if (String(message?.id || "") === liveTurn.durableUser.id) return true;
  const ids = (Array.isArray(message?.client_msg_ids) ? message.client_msg_ids : [])
    .map(value => String(value));
  return liveTurn.durableUser.clientMsgIDs.some(clientMsgID => ids.includes(clientMsgID));
}

// userRowTextMatch 是"完全没有权威身份"时的正文兜底，同一正文判据实现只此
// 一处（AGENTS §8.3），经 normalizeText 折叠空白——流式输入与持久正文在空白
// 上可能不同（markdown 规范化、换行合并），逐字节比较会把"已收编"误判成
// "未收编"。被替换的原 textUserMatch（逐字节）已删除。回合开始基线里的旧行
// 必须排除：重复 prompt 时旧行正文可能命中新回合输入（9f7dcb8a 判例）。
function userRowTextMatch(message, liveTurn) {
  if (normalizeText(liveTurn.input) === "") return false;
  return message?.role === "user" &&
    normalizeText(message?.content) === normalizeText(liveTurn.input) &&
    !liveTurn.baselineIDs.has(String(message?.id || ""));
}

// userRowOnAuthority 是权威用户行认领乐观回合行的唯一判定，权威确认
// （durableTurnAcked）与 overlay 去重（overlayLiveTurn）共用，保证确认与去重
// 不会给出两套答案。优先级：durable 身份（message.added 带来的真实 id /
// client_msg_ids）→ 无 durable 身份时权威行 client_msg_ids 命中提交链身份
// （turn.started 认领的 clientMsgID）→ 权威行 turn_id 命中本轮（M2 单一身份
// 源，contract/protocol/message.go；raw/恢复路径的行没有 client_msg_ids，
// turn_id 是唯一可靠身份——QA 2026-11-14 C1/B2/A4 loading 期闪现）→ 两者全无
// （旧数据）才退回正文兜底。
function userRowOnAuthority(message, liveTurn) {
  if (message?.role !== "user") return false;
  if (liveTurn.durableUser) return liveUserMatch(message, liveTurn);
  if (liveTurn.submissionClientMsgID &&
    claimPendingByIdentity(
      (Array.isArray(message?.client_msg_ids) ? message.client_msg_ids : []),
      liveTurn.submissionClientMsgID)) {
    return true;
  }
  const rowTurnID = String(message?.turn_id || "");
  if (rowTurnID !== "" && rowTurnID === String(liveTurn.turnID || "")) return true;
  return userRowTextMatch(message, liveTurn);
}

// liveTurnProtectsUnsettledRows 判定终态后的 overlay 是否仍有未落进权威投影
// 的行需要守护：行不在权威里、或权威同行是空占位（最终正文未持久化）时不
// 得清 liveTurn，否则流式正文会在收尾通知与持久提交之间凭空消失。
function liveTurnProtectsUnsettledRows(candidate, liveTurn) {
  const authorityByID = new Map((candidate.conversation || [])
    .map(message => [String(message?.id || ""), message]));
  return (liveTurn.rows || []).some(row => {
    const id = String(row?.id || "");
    if (id === "") return false;
    const authority = authorityByID.get(id);
    if (!authority) {
      // 流式临时 assistant 身份（turn:<turnID>:assistant）在回合收尾后会被
      // 持久行 message-N 取代；权威里已有覆盖其正文的同角色新行时不再守护它。
      return !(row?.role === "assistant" && isProvisionalAssistantID(id) &&
        contentCoveredByAuthority(candidate.conversation || [], row.role, row.content, liveTurn.baselineIDs));
    }
    if (String(authority?.content || "").trim() === "") {
      // 权威同身份占位为空：若这是临时 assistant 身份且权威里已有覆盖正文的
      // 持久行，同样视为已收编（不能把空占位当未持久化内容顶住整轮）。
      return !(row?.role === "assistant" &&
        contentCoveredByAuthority(candidate.conversation || [], row.role, row.content, liveTurn.baselineIDs));
    }
    // 权威行在，但正文只是已显示的同一段流的旧前缀：overlay 仍有未收编内容，
    // 不得放行（否则收尾刷新把已经画出来的后半段吞掉）。
    return row?.role === "assistant" &&
      assistantContentExtends(authority?.content, row?.content);
  });
}

// isProvisionalAssistantID 判定 assistant 行身份是否是流式临时占位
// （turn:<turnID>:assistant）：它只活在实时投影里，回合收尾后的权威快照用
// 持久 id message-N 表示同一行。把它当成永久 durable 身份会让收编判据永远失败。
function isProvisionalAssistantID(id) {
  const value = String(id || "");
  return value.startsWith("turn:") && value.endsWith(":assistant");
}

function streamedAssistantContent(liveTurn) {
  return String(liveTurn.rows.find(row => row?.id === `turn:${liveTurn.turnID}:assistant`)?.content || "");
}

// assistantSettledRow 判定某条权威 assistant 行是否已经"到位"地代表本轮：
// 身份优先——只要 request_id === turnID 的 message.added 绑定了真实 id，且快照里
// 该 id 的行正文非空即为到位（权威 id 胜出：最终正文经清理/改写后与流式草稿不同
// 也成立，不比较最终正文与流式草稿）。只有没有任何身份的旧数据才使用有界正文
// 兜底：正文覆盖已完成流式内容且排除回合基线旧行。空占位（id 已知但正文尚未
// 持久化）不算到位，此时保留 live 行防止丢失尚未落盘的流式内容。
function assistantSettledRow(message, liveTurn) {
  if (message?.role !== "assistant") return false;
  const durable = String(message?.content || "");
  if (durable.trim() === "") return false;
  const durableID = String(liveTurn.durableAssistant?.id || "");
  if (durableID !== "" && !isProvisionalAssistantID(durableID)) {
    if (String(message?.id || "") !== durableID) return false;
    // 同一身份下，已显示的 live 正文若比权威正文更远（同一段流的严格扩展），
    // 权威行还没有覆盖它——此时不能算"到位"。否则 durableTurnAcked 会清空
    // 回合，把提交前进度已经画出来的后半段正文永久丢掉。
    const liveRow = (liveTurn.rows || []).find(row =>
      String(row?.id || "") === String(message?.id || ""));
    return authorityRowCoversLiveRow(message, liveRow);
  }
  // 没有 durable 身份，或 durable 身份只是流式临时占位（turn:<id>:assistant）：
  // 权威快照里的助手行可能已换成持久 id message-N，不能按 id 相等否决收编；
  // 找本轮 live 助手行的正文，要求权威新行（排除回合基线旧行）覆盖它。
  const liveRow = (liveTurn.rows || []).find(row =>
    row?.role === "assistant" && String(row?.id || "") === durableID) ||
    (liveTurn.rows || []).find(row =>
      row?.role === "assistant" && String(row?.id || "") === `turn:${liveTurn.turnID}:assistant`);
  const streamed = String(liveRow?.content || streamedAssistantContent(liveTurn) || "");
  if (liveTurn.baselineIDs.has(String(message?.id || ""))) return false;
  if (streamed.trim() === "") return true;
  if (!authorityRowCoversLiveRow(message, liveRow)) return false;
  return normalizeText(durable).includes(normalizeText(streamed));
}

// contentCoveredByAuthority 判定乐观行正文是否已被权威投影覆盖（空白规范化后）。
// 身份漂移（request_id / message_id 对不上）时，这是防止同一回合画两遍的
// 内容兜底：权威行包含流式/乐观全文 = 同一事实，绝不复制第二条。
// excludeIDs（回合开始基线）必须排除：重复 prompt 时旧行的内容可能覆盖新回合
// 尚未流完的前缀——旧行不是确认，吞掉新行会让本轮回答凭空消失。
function contentCoveredByAuthority(authoritative, role, content, excludeIDs) {
  const text = normalizeText(content);
  if (text === "") return false;
  return (authoritative || []).some(message =>
    message?.role === role &&
    !(excludeIDs && excludeIDs.has(String(message?.id || ""))) &&
    normalizeText(message?.content).includes(text));
}

// overlayLiveTurn 把乐观回合行叠到权威快照上，并按 durable 身份去重：
// - durable user 行已在快照任意位置（真实 id / client_msg_ids）时不插出第二个
//   live user 行（旧数据退回正文相等 + 排除回合基线旧行）；
// - 非空 durable assistant 行到位后不再重复 live assistant 行；空占位不算到位，
//   此时保留 live 行，防止把尚未持久化的流式正文顶掉。
// 身份判定必须先于 liveIDs 过滤、对原始权威会话进行：rememberLiveTurnEvent 会把
// message.added 带来的持久行（真实 id）也放进 liveTurn.rows，若先从 conversation
// 过滤 liveIDs 再判定，durable 行会被先行清掉、随后临时行又被插回凡位。
// 过滤后只追加真正的临时 turn:* 行，以及快照里尚未出现的持久行（已出现的持久行
// 以快照权威版本为准，跳过不插）。
function overlayLiveTurn(candidate, liveTurn) {
  const authoritative = candidate.conversation || [];
  // 本轮真实用户行是否已在权威投影里（身份判定，排除 turn:*:user 临时行本身）。
  // turn.started 的 reducer 会先画出 turn:<turn_id>:user 临时行（raw 路径的唯一
  // 用户行投影）；但当权威快照**先于** turn.started 带回了本轮真实用户行
  // （mid-turn 快照 / 富视图窗口），临时行就成了它的第二份投影——不去掉就是
  // 相邻两行同文（QA 2026-11-13 M2）。真实行按身份（durable id / client_msg_id）
  // 认定，正文兜底沿用 userRowOnAuthority 的既有链。
  const provisionalUserID = `turn:${liveTurn.turnID}:user`;
  const realUserPresent = authoritative.some(message =>
    !message?.optimistic_client_msg_id &&
    userRowOnAuthority(message, liveTurn) && String(message?.id || "") !== provisionalUserID);
  const userPresent = realUserPresent ||
    authoritative.some(message => userRowOnAuthority(message, liveTurn));
  const presentIDs = new Set(authoritative
    .map(message => String(message?.id || ""))
    .filter(Boolean));
    const conversation = [...realUserPresent
      ? authoritative.filter(message => String(message?.id || "") !== provisionalUserID)
      : authoritative];
    // mirrorAssistantExtension 把同 id 的 live 正文写回对话行：权威行是空占位
    // （正文尚未持久化）或只是同一段流的旧前缀时，保留已经显示出来的流式内容。
    // 最终正文被清理/改写（不是前缀）时不覆盖——权威版本仍然胜出。
    const mirrorAssistantExtension = (rowID, row) => {
      if (row?.role !== "assistant") return;
      const index = conversation.findIndex(message => String(message?.id || "") === rowID);
      if (index < 0) return;
      const current = conversation[index];
      if (!current || current?.role !== "assistant") return;
      const currentText = String(current?.content || "");
      const liveText = String(row?.content || "");
      if (currentText.trim() === "") {
        if (liveText.trim() !== "") conversation[index] = { ...current, content: liveText };
        return;
      }
      if (assistantContentExtends(currentText, liveText)) {
        conversation[index] = { ...current, content: liveText };
      }
    };
    for (const row of liveTurn.rows) {
      const rowID = String(row?.id || "");
      if (rowID.startsWith("turn:")) {
        if (row.role === "user" && rowID === provisionalUserID && Array.isArray(row.documents) && row.documents.length > 0) {
          const provisionalIndex = conversation.findIndex(message => String(message?.id || "") === provisionalUserID);
          if (provisionalIndex >= 0 && !(Array.isArray(conversation[provisionalIndex]?.documents) && conversation[provisionalIndex].documents.length > 0)) {
            conversation[provisionalIndex] = { ...conversation[provisionalIndex], documents: row.documents };
          }
        }
        if (row.role === "user" && userPresent) continue;
        // 逐行 settled（取代整轮 assistantSettled）：**按行自己的 id** 找权威
        // 同 id 行。同 id 行存在时由 rowSettledOnAuthority 决定跳过还是 mirror；
        // 不存在时走下面的内容兜底/追加——同轮另一条 assistant 行（不同 id）
        // 不能替这一行作数，也不能把临时行重映射到那条持久行上（那会把
        // "空占位 + 流式行"误并成一条，改变既有可观测投影）。
        const targetIndex = conversation.findIndex(message => String(message?.id || "") === rowID);
        if (targetIndex >= 0) {
          if (rowSettledOnAuthority(conversation[targetIndex], row)) continue;
          mirrorAssistantExtension(rowID, row);
          continue;
        }
        // 内容兜底（身份漂移防线）：权威里已有覆盖本行正文的同角色行时，
        // 不再追加第二条——rowSettledOnAuthority 的身份/基线判定可能因
        // request_id / message_id 漂移而失效，这里按内容终止重复。
        if (contentCoveredByAuthority(authoritative, row.role, row.content, liveTurn.baselineIDs)) continue;
        conversation.push({ ...row });
        continue;
      }
      // 持久行（message.added / tool 事件 / message.delta 带来的真实 id）：快照里
      // 已有就跳过；权威是空占位而临时行已累积正文时保留流式正文——空占位
      // 不算"到位"（与 assistantSettledRow 同口径），不得把未持久化的正文顶掉。
      if (presentIDs.has(rowID)) {
        mirrorAssistantExtension(rowID, row);
        continue;
      }
      // 内容兜底（同上）：持久 id 行的 id 与权威漂移时，按内容终止重复。
      if (row.role === "assistant" &&
        contentCoveredByAuthority(authoritative, row.role, row.content)) continue;
      conversation.push({ ...row });
    }
  return { ...candidate, conversation };
}

// authorityRowCoversLiveRow 判定权威同身份行是否已经覆盖 live 行正文：空占位
// 不算到位，权威正文只是 live 正文的旧前缀（同一段流尚未写全）也不算。终态
// 收编（assistantSettledRow）与 overlay 逐行跳过（rowSettledOnAuthority）共用
// 这一条判据，避免两处对"空/旧前缀"给出不同答案。
function authorityRowCoversLiveRow(authority, row) {
  const durableText = String(authority?.content || "");
  if (durableText.trim() === "") return false;
  return !(row?.role === "assistant" && assistantContentExtends(durableText, row?.content));
}

// rowSettledOnAuthority 是"这条 live 行是否已被**同身份**权威行收编"的逐行判据：
// 同身份行缺失、空占位、或只是 live 正文旧前缀都不算到位。它取代整轮
// assistantSettled——同轮另一条 assistant 行不得替这一行判定到位。
function rowSettledOnAuthority(authority, row) {
  if (!authority || typeof authority !== "object") return false;
  if (String(authority.role || "") !== String(row?.role || "")) return false;
  return authorityRowCoversLiveRow(authority, row);
}

function requestedScrollMode(options) {
  if (options.scroll === false) return "preserve";
  return typeof options.scroll === "string" ? options.scroll : "auto";
}

function mergeScrollMode(current, next) {
  const priority = { auto: 0, preserve: 1, anchor: 2, bottom: 3 };
  return priority[next] > priority[current] ? next : current;
}

// catalogForRender 决定"这一次载荷里的目录列表要不要采纳"（唯一判据）。
//
// 触发它的问题（2026-12-04 现场）：Session Attach 在 15s 超时窗口里失败时，会话
// 列表会**先消失再恢复**。列表被清空只可能来自一次"带了空数组"的载荷——而空数组
// 有两种完全不同的含义：
//   ① 真的没有会话了（用户删光 / 新项目）；
//   ② 这次载荷根本没拿到目录（宿主唤醒窗口里只回了空壳，或后端只投影了本会话面）。
// 只有 ① 才允许清空。区分判据不看"空不空"，看**这份载荷是不是权威**：
//   - 非数组 → 不采纳（沿用上一次）；
//   - 非空 → 采纳（列表有内容，删/增都跟着走）；
//   - 空 + degraded=true（既没有会话身份、也没有任何进程运行原件）→ 沿用上一次，
//     因为这种载荷拿不出"会话都没了"的证据；
//   - 空 + 非降级 → 采纳（正常的权威快照里空就是空）。
export function catalogForRender({ previous, incoming, degraded = false } = {}) {
  const current = Array.isArray(previous) ? previous : [];
  if (!Array.isArray(incoming)) return current;
  if (incoming.length > 0) return incoming;
  return degraded ? current : incoming;
}
