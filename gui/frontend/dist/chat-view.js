import { renderConversationLoading, renderConversationModel, renderMessageQueue } from "./components.js";
import { deriveActivityStatus, renderActivityBanner } from "./activity-status.js";
import { conversationCompactionAnchor } from "./compaction-format.js";
import { historyWindowed } from "./protocol.js";

// queueItemIdentity 把一条排队项的**形态与身份**折进签名。乐观行与权威行必须算出不同
// 的签名：同一条正文从「排队中（后端没有它，因此没有下标）」翻成「权威队列项（有真实
// 下标）」时，可操作的下标空间变了，队列叠必须重画——签名不变就会停在旧 DOM 上，按钮
// 仍然按旧形态发动作（旧形态要么没下标，要么下标对不上后端队列）。
function queueItemIdentity(item) {
  const kind = item?.optimistic === true ? "optimistic" : "authoritative";
  const ids = Array.isArray(item?.client_msg_ids) ? item.client_msg_ids.join(",") : "";
  return `${kind}:${ids || item?.id || item?.client_msg_id || ""}`;
}

// messageQueueSignature 是"这条队列的内容有没有变"的判据（唯一实现）。
//
// 覆盖 renderMessageQueue 读到的全部输入：条数 + 每条正文 + 每条身份字段。它与
// 对话区签名（conversation-view 的 conversationRenderSignature）同一条纪律：
// 内容一致就不重画，也不重新量高度。
export function messageQueueSignature(chat = {}) {
  const items = Array.isArray(chat.input_queue_items)
    ? chat.input_queue_items
    : (Array.isArray(chat.input_queue) ? chat.input_queue : []);
  const parts = [];
  for (const item of items) {
    const content = typeof item === "string" ? item : (item?.content ?? "");
    const identity = typeof item === "string" ? "" : queueItemIdentity(item);
    parts.push(`${identity}:${String(content).length}:${String(content)}`);
  }
  return `${items.length}|${parts.join("\u0001")}`;
}

export function createChatView(elements, conversationView) {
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
      chat.activation_pending || (chat.input_queue || []).length > 0 || restoring || switching;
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
    renderMessageQueueHost(chat);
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
  function renderMessageQueueHost(chat = {}) {
    const host = elements["message-queue"];
    if (!host) return;
    const signature = messageQueueSignature(chat);
    if (signature === lastQueueSignature) return;
    lastQueueSignature = signature;
    const html = renderMessageQueue(chat);
    if (host.innerHTML !== html) host.innerHTML = html;
    document.documentElement.style.setProperty("--queue-h", `${host.offsetHeight}px`);
  }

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
    const queued = Number(snapshot.chat?.queued_count || 0);
    elements["composer-status"].textContent = inputLocked
      ? "正在切换会话…"
      : activating ? "正在确认会话宿主…"
        : running ? (stopping ? "正在急停…" : queued ? `执行中 · ${queued} 排队` : "执行中") : "就绪";
    elements["send-button"].disabled = inputLocked || activating;
    elements.prompt.disabled = inputLocked;
    elements["send-button"].title = inputLocked ? "正在切换会话"
      : activating ? "正在确认会话宿主" : running ? "加入队列" : "发送";
    elements["send-button"].setAttribute("aria-label", elements["send-button"].title);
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
    // markStopping 是红色停止键按下后的**即时呈现**入口：后端受理到 turn.interrupted
    // 之间可能有几百毫秒到数秒，期间必须让人看见“正在急停”，而不是继续“执行中”。
    markStopping(value = true) { stopping = Boolean(value); }
  };
}
