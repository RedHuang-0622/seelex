import { renderConversationLoading, renderConversationModel, renderMessageQueue } from "./components.js";
import { queueCommitVisible, renderEditQueueSegment } from "./edit-queue.js";
import { deriveActivityStatus, renderActivityBanner } from "./activity-status.js";
import { conversationCompactionAnchor } from "./compaction-format.js";
import { historyWindowed } from "./protocol.js";

// readyQueueSignature 是**就绪段**（服务端权威队列 + 乐观桥接行）的签名部分。
// 权威行与乐观行必须算出不同的签名：同一条正文从「乐观桥接（还没被后端确认）」翻成
// 「权威队列项」时，条目形态变了，队列叠必须重画——签名不变就会停在旧 DOM 上。
function readyQueueSignature(chat = {}) {
  const authority = Array.isArray(chat.input_queue_items)
    ? chat.input_queue_items
    : (Array.isArray(chat.input_queue) ? chat.input_queue : []);
  const optimistic = Array.isArray(chat.optimistic_queue_items) ? chat.optimistic_queue_items : [];
  const parts = [];
  for (const item of authority) {
    const content = typeof item === "string" ? item : (item?.content ?? "");
    const ids = typeof item === "string" ? "" : (Array.isArray(item?.client_msg_ids) ? item.client_msg_ids.join(",") : "");
    parts.push(`a:${ids}:${String(content).length}:${String(content)}`);
  }
  for (const item of optimistic) {
    const content = String(item?.content ?? "");
    const ids = Array.isArray(item?.client_msg_ids) ? item.client_msg_ids.join(",") : "";
    parts.push(`o:${ids}:${String(content).length}:${String(content)}`);
  }
  return `${parts.length}|${parts.join("\u0001")}`;
}

// messageQueueSignature 是"队列区有没有变"的判据（唯一实现）。
//
// 覆盖**两段**：编辑段（前端本地队列，见 edit-queue.js）与就绪段（服务端权威队列 +
// 乐观桥接行）。它与对话区签名（conversation-view 的 conversationRenderSignature）同
// 一条纪律：内容一致就不重画，也不重新量高度。
//
// 它还必须覆盖**编辑段「提交」按钮的可见性判据**（queueCommitVisible）：签名是"DOM 要不要
// 重写"的唯一入口，可见性判据翻面而签名没变，DOM 就会停在上一帧——同一份状态给出两个
// 不同的画面（「提交」按钮时有时无）。所以判据的输入变了，签名必须跟着变。缺省（有能力
// 位允许 / 没这个能力位）时不多写一格，签名格式与既有断言保持逐字节一致。
export function messageQueueSignature(chat = {}, editItems = [], capabilities = {}) {
  const edit = (Array.isArray(editItems) ? editItems : []).map(item => {
    const content = String(item?.content ?? "");
    return `${String(item?.clientMsgID || "")}:${content.length}:${content}`;
  });
  const commitSuppressed = edit.length > 0 && !queueCommitVisible({ items: editItems }, capabilities);
  return `edit:${edit.length}|${edit.join("\u0001")}#ready:${readyQueueSignature(chat)}${commitSuppressed ? "|commit:off" : ""}`;
}

export function createChatView(elements, conversationView, options = {}) {
  // 编辑队列（前端本地事实，见 edit-queue.js）是队列区的第一段：它不在快照里，由宿主
  // 把 store 交给视图，视图只读它、不持有它。
  const editQueueItems = () => {
    const items = options.editQueue?.items;
    return Array.isArray(items) ? items : [];
  };
  // queueCapabilities 是「提交」按钮那一条判据的能力输入（queueCommitVisible 的第二个
  // 入参）。宿主可以给一份对象或一个取值函数；没给就是 {}（能力位缺省 = 允许，见
  // edit-queue.js 的口径）。渲染与"要不要重画"的签名都从这里读同一份，视图不再自判一次。
  const queueCapabilities = () => {
    const supplied = typeof options.queueCapabilities === "function"
      ? options.queueCapabilities()
      : options.queueCapabilities;
    return supplied && typeof supplied === "object" ? supplied : {};
  };
  // collapsedQueueSegments 记着两段各自折没折（宿主 DOM 的状态，跟着宿主走）。
  const collapsedQueueSegments = new Set();
  // lastChat 留一份最近一次渲染的 chat：本地改动（编辑队列换序 / 删除）不需要整份
  // 快照，只要用同一份 chat 重画队列区。
  let lastChat = {};
  // lastSnapshot / lastSwitching：本地队列改动（renderQueue）只需重画队列区，但发送键
  // 的 title/aria-label（发送 / 加入队列 / 发送队列（N 条））依赖编辑队列条数，所以
  // renderQueue 用最近一份快照同步一次 controls，不整页重绘。
  let lastSnapshot = null;
  let lastSwitching = false;
  // stopping：用户已按下红色停止键、后端尚未发来 turn.interrupted 的窗口。
  // 它只影响**呈现**（把“执行中”改成“正在急停…”），不改任何权威状态；回合真正
  // 结束（chat.running=false）时在这里自动复位。
  let stopping = false;
  // restoring：后端异步冷加载期间视图已切到目标空壳，对话区不渲染“暂无
  // 消息”空态，也不把用户当成就绪可发送（renderControls 处理输入区）。
  // switching：本端已发起切换、后端视图指针已动、但渲染层还没拿到目标快照的
  // 窗口——此时提交会落到看不见/没装载完的会话，输入区同样必须锁上（见
  // docs/devlog/2026-09-17-submit-during-cold-restore-repro.md）。两者都只
  // 影响呈现；权威判据在应用层（restoring 期间拒绝输入，ErrSessionRestoring）。
  // draft：本页未发送的草稿正文（页面 context 的第二半，判据在 draft-lifecycle.js
  // composerDraftRows）。有草稿时这一页就不是空态——草稿会话此前因此显示成空页。
  // compactions：会话的压缩记录（Snapshot.Task.ContextCompactions）。对话区只从
  // 它派生**一条**分界（会话单例，落点与文案由 conversationCompactionAnchor 判定），
  // 插在最新被折出的那条消息之后；记录逐条可查的地方是右栏「上下文压缩」与轨迹
  // 「压缩」轨。
  function renderConversation(messages, chat, scrollMode = "auto", hasMoreHistory = false, restoring = false, switching = false, draft = "", compactions = [], revision = 0, streamPhase = "receiving", activityContext = null) {
    const draftText = String(draft ?? "");
    const active = messages.length > 0 || draftText.trim() !== "" || chat.running ||
      chat.activation_pending || (chat.input_queue || []).length > 0 ||
      (chat.input_queue_items || []).length > 0 || restoring || switching;
    lastChat = chat || {};
    elements["empty-state"].classList.toggle("hidden", active);
    elements["empty-state"].hidden = active;
    if (elements["empty-state"].style) elements["empty-state"].style.display = active ? "none" : "";
    const modelOptions = activityContext && (activityContext.snapshot || activityContext.compactionProgress)
      ? (() => {
        const status = deriveActivityStatus({
          snapshot: activityContext.snapshot || null,
          messages,
          chat,
          streamPhase,
          compactionProgress: activityContext.compactionProgress || null,
        });
        return {
          activityHTML: renderActivityBanner(status),
          activityLabel: status?.label || "",
        };
      })()
      : {};
    const model = renderConversationModel(messages, chat, draftText, conversationCompactionAnchor(messages, compactions), streamPhase, modelOptions);
    if (restoring || switching) {
      model.items = [{
        key: "chat:session-loading",
        html: renderConversationLoading(restoring ? "restoring" : "switching"),
        meta: { kind: "loading" }
      }];
    }
    const renderResult = conversationView.render(
      model,
      {
        scrollMode,
        hasMoreHistory,
        streaming: Boolean(chat.running || chat.activation_pending),
        streamPhase,
        revision,
        conversationCount: messages.length,
        loading: restoring || switching
      }
    );
    renderMessageQueueHost(chat, editQueueItems());
    return renderResult;
  }

  // renderMessageQueueHost 把排队条画到输入框正上方的 #message-queue（见
  // index.html 的宿主与 styles.css 的 .message-queue-host）。队列**不进对话流**：
  // 它是"还没发出去的那几条"，必须跟着输入框走，留在滚动区里会被对话内容推走、
  // 也随滚动跑掉（用户口径：与输入框间隔太宽，要贴着输入框、像抽屉一样叠着）。
  // --queue-h 写回给对话区底部留白：那一叠是绝对定位的浮层，滚动区得自己让出
  // 它的高度，否则对话尾部会被压在叠下面；空队列写 0。
  // ── 队列叠按**内容签名**判变化 ──────────────────────────────────────────────
  // 之前每次渲染都要：拼一遍整份队列 HTML（renderMessageQueue，逐条 escape 正文）→
  // 与 innerHTML 逐字符比较 → 再读一次 host.offsetHeight 回写 --queue-h。也就是
  // 每个 delta 帧都要为"队列根本没变"付一次全量序列化 + 一次强制布局。
  //
  // 这里用**内容签名**（队列条数与每条正文/身份）做变更检测：签名没变就一格都不动；
  // 变了才写 DOM 并重算高度。签名只覆盖 renderMessageQueue 的输入，不参与业务状态。
  let lastQueueSignature = "";
  function renderMessageQueueHost(chat = {}, editItems = []) {
    const host = elements["message-queue"];
    if (!host) return;
    const capabilities = queueCapabilities();
    const signature = messageQueueSignature(chat, editItems, capabilities);
    if (signature === lastQueueSignature) return;
    lastQueueSignature = signature;
    const html = renderMessageQueue(chat, {
      editSegmentHTML: renderEditQueueSegment(editItems, {
        collapsed: collapsedQueueSegments.has("edit"),
        capabilities
      }),
      editCount: editItems.length,
      collapsed: collapsedQueueSegments.has("ready")
    });
    if (host.innerHTML !== html) host.innerHTML = html;
    document.documentElement.style.setProperty("--queue-h", `${host.offsetHeight}px`);
  }

  // toggleQueueSegment 折起 / 展开队列区的一段。折叠状态是这个宿主的 DOM 状态，
  // 跟着宿主走：重画时按它恢复，不必每帧重新推导。
  function toggleQueueSegment(segment) {
    const host = elements["message-queue"];
    const name = String(segment || "");
    if (!host || !name) return;
    const head = host.querySelector(`[data-queue-collapse="${name}"]`);
    if (!head) return;
    const collapsed = !collapsedQueueSegments.has(name);
    if (collapsed) collapsedQueueSegments.add(name);
    else collapsedQueueSegments.delete(name);
    head.setAttribute("aria-expanded", collapsed ? "false" : "true");
    const rows = host.querySelector(`[data-queue-rows="${name}"]`);
    if (rows) rows.hidden = collapsed;
    const open = head.querySelector("[data-queue-chevron-open]");
    const closed = head.querySelector("[data-queue-chevron-closed]");
    if (open) open.hidden = collapsed;
    if (closed) closed.hidden = !collapsed;
  }

  elements["message-queue"]?.addEventListener("click", event => {
    const head = event.target?.closest?.("[data-queue-collapse]");
    if (!head) return;
    event.preventDefault();
    toggleQueueSegment(head.dataset.queueCollapse);
  });

  // renderControls 是输入区锁的唯一落点：restoring（目标会话恢复中）= 整块
  // composer 只读壳；switching（切换在途）= 只锁输入，不动停止/历史栏（切换
  // 窗口里当前会话的停止按钮与历史回看必须继续可用）。
  function renderControls(snapshot, switching = false) {
    const restoring = snapshot.session?.status === "restoring";
    const running = Boolean(snapshot.chat?.running);
    if (!running) stopping = false;
    const activating = Boolean(snapshot.chat?.activation_pending);
    elements.composer.setAttribute("aria-busy", restoring || switching || running || activating ? "true" : "false");
    if (restoring) {
      elements["composer-status"].textContent = "正在恢复会话…";
      elements["send-button"].disabled = true;
      elements["send-button"].title = "会话恢复中";
      elements["send-button"].setAttribute("aria-label", "会话恢复中");
      elements.prompt.disabled = true;
      elements.prompt.placeholder = "会话内容恢复中…";
      elements.composer.classList.remove("is-running");
      elements["stop-button"].classList.add("hidden");
      elements["history-bar"].classList.toggle("hidden", true);
      return;
    }
    const inputLocked = switching;
    // 徽标里的 N 是**后端就绪队列**的条数（chat.queued_count，服务端权威）：前端不再
    // 回写它。编辑队列的条数在队列区自己的折叠头上单独呈现，不混进这个 N。
    const queued = Number(snapshot.chat?.queued_count || 0);
    elements["composer-status"].textContent = inputLocked
      ? "正在切换会话…"
      : activating ? "正在确认会话宿主…"
        : running ? (stopping ? "正在急停…" : queued ? `执行中 · ${queued} 排队` : "执行中") : "就绪";
    elements["send-button"].disabled = inputLocked || activating;
    elements.prompt.disabled = inputLocked;
    const editCount = editQueueItems().length;
    elements["send-button"].title = inputLocked ? "正在切换会话"
      : activating ? "正在确认会话宿主"
        : editCount > 0 ? `发送队列（${editCount} 条）`
          : running ? "加入队列" : "发送";
    elements["send-button"].setAttribute("aria-label", elements["send-button"].title);
    elements["send-button"].dataset.sendMode = inputLocked ? "locked"
      : activating ? "activating" : editCount > 0 ? "commit-queue" : running ? "enqueue" : "send";
    elements.prompt.placeholder = inputLocked
      ? "正在切换会话…"
      : activating ? "正在确认会话宿主…"
        : running ? "继续输入，Enter 加入队列" : "描述任务，输入 / 查看命令，# 切换插件，$ 召回 Skill";
    elements.composer.classList.toggle("is-running", running || activating);
    elements["stop-button"].classList.toggle("hidden", !running);
    // 历史栏：还有更早历史 / 正在回看更早历史（下方有更新的内容）时都常驻，
    // 用户因此既能继续向上翻，也能一键回到最新。
    const windowed = historyWindowed(snapshot);
    elements["history-bar"].classList.toggle("hidden", !snapshot.has_more_history && !windowed);
    elements["load-history"].classList.toggle("hidden", !snapshot.has_more_history);
    elements["latest-history"].classList.toggle("hidden", !windowed);
  }

  return {
    render(snapshot, scrollMode, switching = false, draft = "", streamPhase = "receiving") {
      lastSnapshot = snapshot;
      lastSwitching = Boolean(switching);
      if (elements.conversation) elements.conversation.dataset.sessionId = snapshot.session?.id || "";
      const rendered = renderConversation(
        snapshot.conversation || [],
        snapshot.chat || {},
        scrollMode,
        snapshot.has_more_history,
        snapshot.session?.status === "restoring",
        switching,
        draft,
        snapshot.task?.context_compactions || [],
        snapshot.conversation_revision || 0,
        streamPhase,
        { snapshot }
      );
      renderControls(snapshot, switching);
      return rendered;
    },
    renderSessionLoading(mode = "switching") {
      return renderConversation([], {}, "bottom", false, mode === "restoring", mode === "switching", "", [], 0, "receiving");
    },
    renderConversation,
    renderControls,
    // renderQueue 只重画队列区（+ 同步一次输入区 controls 的发送键可读名）：编辑队列
    // 是前端本地事实，改它不需要整份快照。
    renderQueue() {
      renderMessageQueueHost(lastChat, editQueueItems());
      if (lastSnapshot) renderControls(lastSnapshot, lastSwitching);
    },
    // markStopping 是红色停止键按下后的**即时呈现**入口：后端受理到 turn.interrupted
    // 之间可能有几百毫秒到数秒，期间必须让人看见“正在急停”，而不是继续“执行中”。
    markStopping(value = true) { stopping = Boolean(value); }
  };
}
