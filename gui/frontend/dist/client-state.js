import { applyEvent, validateSnapshot } from "./protocol.js";
import { PROCESS_TOP_KEYS, classifySnapshot, processContextOf, processRuntimeOf, stripDraftSessionFacts } from "./snapshot-shape.js";

export function createGUIClient(options) {
  let snapshot = null;
  let snapshotRevisionFloor = 0;
  let lastEventSeq = 0;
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
  let liveTurn = null;
  // 事件应用串行化：缺口补取与快照重拉都是异步的，两条事件并发落地会把
  // lastEventSeq 与 snapshot 交叉写坏。
  let eventChain = Promise.resolve();
  // 会话新鲜度诊断计数（只进不出，供角标/控制台；不参与业务状态）。
  const diag = { events: 0, incrementals: 0, refreshes: 0, gaps: 0, replays: 0, buffered: 0, lastSeq: 0 };

  function reportDiag(extra = {}) {
    Object.assign(diag, extra);
    diag.lastSeq = lastEventSeq;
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
    return merged;
  }

  async function refresh(request = {}) {
    refreshQueued = true;
    refreshScroll = mergeScrollMode(refreshScroll, requestedScrollMode(request));
    if (refreshPromise) return refreshPromise;
    refreshPromise = runRefreshLoop();
    try { await refreshPromise; }
    finally { refreshPromise = null; }
  }

  async function runRefreshLoop() {
    while (refreshQueued) {
      refreshQueued = false;
      const scrollMode = refreshScroll;
      refreshScroll = "auto";
      try {
        acceptSnapshot(await options.loadSnapshot(), scrollMode);
      } catch (error) { options.onError(error); }
    }
  }

  function acceptSnapshot(value, scrollMode = "bottom") {
    let candidate = validateSnapshot(value);
    const previousSessionID = snapshot?.session?.id;
    // revision 是**会话局部**版本，跨会话不可比较。新会话常从 0/1 重新计数，
    // 用旧会话的高 revision 拦下它会让 GUI 永远停在旧视图：hub 已切到新宿主，
    // 前端却拿旧 session_id 发送/渲染。仅同一会话内才判陈旧。
    if (snapshot && candidate.session?.id === previousSessionID &&
      Number(candidate.revision) < Number(snapshot.revision || 0)) return false;
    rememberProcessContext(candidate);
    if (liveTurn && candidate.session?.id && candidate.session.id !== liveTurn.sessionID) {
      liveTurn = null;
    }
    if (liveTurn) {
      const candidateHasLiveUser = Boolean(liveTurn.input) &&
        (candidate.conversation || []).some(message =>
          message?.role === "user" && String(message.content || "") === liveTurn.input);
      if (!candidate.chat?.running && (liveTurn.ended || candidateHasLiveUser)) {
        liveTurn = null;
      } else {
        candidate = overlayLiveTurn(candidate, liveTurn);
      }
    }
    // 会话事实按会话身份认：草稿会话没有任务面/已读文件，快照里若还带着（宿主
    // 镜像滞后），这里就地把它们去掉——压缩记录挂在 task 上，不去掉就会在全新
    // 会话的右栏「上下文压缩」里显示成当前会话的事实（见 stripDraftSessionFacts）。
    snapshot = stripDraftSessionFacts(mergeProcessContext(candidate));
    snapshotRevisionFloor = Number(candidate.revision || 0);
    // Bridge 在视图会话切换时重建订阅：新订阅的 delivery_seq 从 1 重新计，
    // 权威基线（seelex:ready / ResumeSession 后的 refresh）到达时必须一并复位
    // 已应用水位。否则新订阅 seq<=旧水位的首段事件会被当成“重复”静默丢弃，
    // 内容停在基线，直到下一次用户交互触发的整份 refresh（G2 重订阅回归）。
    if (previousSessionID !== candidate.session?.id) {
      lastEventSeq = 0;
    }
    options.onSnapshot(snapshot, { scrollMode });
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
    const applied = acceptSnapshot(value, scrollMode);
    if (applied) lastEventSeq = 0;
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
    reportDiag({ events: diag.events + 1 });
    rememberLiveTurnEvent(event);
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
      return;
    }
    if (result.gap) {
      reportDiag({ gaps: diag.gaps + 1 });
      // delivery_seq 缺口：先向宿主按序号增量补取（C4），补得齐就不必整份重拉。
      if (await replayGap()) {
        reportDiag({ replays: diag.replays + 1 });
        reportApplied();
        return;
      }
      lastEventSeq = result.gapSeq;
    } else {
      lastEventSeq = result.lastSeq;
    }
    if (result.needsRefresh) {
      reportDiag({ refreshes: diag.refreshes + 1 });
      await refresh({ scroll: "auto" });
      reportApplied();
      return;
    }
    snapshot = mergeProcessContext(result.snapshot);
    if (result.changed) {
      options.onIncremental(snapshot, result.changed, result.payload);
      reportDiag({ incrementals: diag.incrementals + 1 });
      if (result.changed === "message.delta" && bufferedDeltaMissing(event, snapshot)) {
        reportDiag({ buffered: diag.buffered + 1 });
      }
    }
    reportApplied();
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

  function rememberLiveTurnEvent(event) {
    const payload = decodePayloadText(event?.payload);
    const sessionID = String(event?.session_id || snapshot?.session?.id || "");
    if (event?.kind === "turn.started" && payload?.turn_id) {
      const turnID = String(payload.turn_id);
      liveTurn = {
        sessionID,
        turnID,
        input: typeof payload.input === "string" ? payload.input : "",
        ended: false,
        rows: payload.input
          ? [{ id: `turn:${turnID}:user`, role: "user", content: payload.input }]
          : []
      };
      return;
    }
    if (!liveTurn || (payload?.turn_id && String(payload.turn_id) !== liveTurn.turnID)) return;
    const turnID = liveTurn.turnID;
    if (event.kind === "item.delta" && typeof payload?.delta === "string" && payload.delta !== "") {
      const id = `turn:${turnID}:assistant`;
      const index = liveTurn.rows.findIndex(row => row.id === id);
      if (index < 0) {
        liveTurn.rows.push({ id, role: "assistant", content: payload.delta });
      } else {
        liveTurn.rows[index] = {
          ...liveTurn.rows[index],
          content: String(liveTurn.rows[index].content || "") + payload.delta
        };
      }
      return;
    }
    if (event.request_id === turnID &&
      ["message.added", "tool.started", "tool.completed"].includes(event.kind) &&
      payload?.id) {
      const index = liveTurn.rows.findIndex(row => row.id === payload.id);
      if (index < 0) liveTurn.rows.push({ ...payload });
      else liveTurn.rows[index] = { ...liveTurn.rows[index], ...payload };
      return;
    }
    if (event.kind === "chat.changed" && payload && payload.running === false) {
      liveTurn.ended = true;
      return;
    }
    if (["turn.completed", "turn.interrupted", "turn.failed"].includes(event.kind)) {
      liveTurn.ended = true;
    }
  }

  // replayGap 补取 lastEventSeq 之后缺的事件。返回 false 表示宿主补不齐（窗口
  // 已淘汰、宿主不支持补取或补取途中又不一致），调用方退回权威快照重拉。
  async function replayGap() {
    if (!options.replay || !snapshot) return false;
    let outcome = null;
    try { outcome = await options.replay(lastEventSeq); }
    catch { return false; }
    if (!outcome || !outcome.covered || !Array.isArray(outcome.events)) return false;
    for (const item of outcome.events) {
      const step = applyEvent(snapshot, item, lastEventSeq, snapshotRevisionFloor);
      if (step.error || step.needsRefresh) return false;
      lastEventSeq = step.lastSeq;
      snapshot = mergeProcessContext(step.snapshot);
      if (step.changed) options.onIncremental(snapshot, step.changed, step.payload);
    }
    return true;
  }

  // 回执告诉宿主"这些序号我已应用"，宿主因此不需要用轮询去猜自己是否漏了事件。
  function reportApplied() { options.onApplied?.(lastEventSeq); }

  return { refresh, handleEvent, acceptSnapshot, acceptBaseline, current: () => snapshot, appliedSeq: () => lastEventSeq };
}

function overlayLiveTurn(candidate, liveTurn) {
  const liveIDs = new Set(liveTurn.rows.map(row => row.id).filter(Boolean));
  const conversation = (candidate.conversation || [])
    .filter(message => !liveIDs.has(message?.id));
  const last = conversation.at(-1);
  const durableUserAlreadyPresent = liveTurn.input &&
    last?.role === "user" &&
    String(last.content || "") === liveTurn.input;
  for (const row of liveTurn.rows) {
    if (durableUserAlreadyPresent && row.role === "user" && row.content === liveTurn.input) continue;
    conversation.push({ ...row });
  }
  return { ...candidate, conversation };
}

function requestedScrollMode(options) {
  if (options.scroll === false) return "preserve";
  return typeof options.scroll === "string" ? options.scroll : "auto";
}

function mergeScrollMode(current, next) {
  const priority = { auto: 0, preserve: 1, anchor: 2, bottom: 3 };
  return priority[next] > priority[current] ? next : current;
}
