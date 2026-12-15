import { icon } from "./components.js";
import { createViewerPage, emptyHandle } from "./page-factory.js";

// page-browser.js — 右栏「受控浏览器（Browser Use）」投影页：
// 1. 展示后台独立 Chrome/Edge（CDP）的实时画面帧；
// 2. 按 (session_id, tab_id) 隔离缓存与 Seq 判序：多个子代理并发打开多个网页时，
//    各自独立更新，不互相丢帧，也不闪烁覆盖当前正在查看的画布；
// 3. 叠加只读 Agent 虚拟鼠标投影 + 状态胶囊；
// 4. 遇到登录或人机验证（waiting_human）时展示人工接管横幅。

const STATE_LABELS = {
  idle: "就绪",
  navigating: "正在跳转",
  reading: "正在读取",
  clicking: "正在点击",
  typing: "正在输入",
  scrolling: "正在滚动",
  waiting: "等待中",
  waiting_human: "等待人工接管",
};

const BROWSER_PAGE_CSS = `
.browser-page-body {
  display: flex;
  flex-direction: column;
  gap: 8px;
  min-height: 0;
  padding: 10px 12px 12px;
}
.browser-tabs-bar {
  display: flex;
  align-items: center;
  gap: 6px;
  overflow-x: auto;
  padding-bottom: 2px;
  flex: none;
}
.browser-tabs-bar[hidden] { display: none; }
.browser-tab-chip {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  max-width: 180px;
  padding: 3px 9px;
  border-radius: var(--r-pill, var(--r-md));
  border: 1px solid var(--border);
  background: var(--surface);
  color: var(--muted);
  font-size: 11px;
  cursor: pointer;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.browser-tab-chip.is-active {
  color: var(--text);
  border-color: var(--accent);
  background: color-mix(in srgb, var(--accent) 12%, var(--surface));
}
.browser-handoff-banner {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 8px 12px;
  border-radius: var(--r-md);
  border: 1px solid color-mix(in srgb, var(--accent) 45%, var(--border));
  background: color-mix(in srgb, var(--accent) 12%, var(--surface));
  font-size: 12px;
}
.browser-handoff-banner[hidden] { display: none; }
.browser-handoff-actions {
  display: flex;
  align-items: center;
  gap: 6px;
  flex: none;
}
.browser-stage {
  position: relative;
  flex: 1 1 auto;
  min-height: 220px;
  border-radius: var(--r-md);
  border: 1px solid var(--border);
  background: var(--surface);
  overflow: hidden;
  display: flex;
  align-items: center;
  justify-content: center;
}
.browser-stage-img {
  width: 100%;
  height: 100%;
  object-fit: contain;
  display: block;
  cursor: pointer;
  user-select: none;
}
.browser-stage:focus {
  outline: 2px solid color-mix(in srgb, var(--accent) 55%, transparent);
  outline-offset: -2px;
}
.browser-stage-img[hidden] { display: none; }
.browser-stage-empty {
  color: var(--muted);
  font-size: 12px;
  text-align: center;
  padding: 24px;
}
.browser-stage-empty[hidden] { display: none; }
.browser-cursor-layer {
  position: absolute;
  inset: 0;
  pointer-events: none;
}
.browser-cursor-pin {
  position: absolute;
  display: inline-flex;
  align-items: center;
  gap: 6px;
  transform: translate(-4px, -4px);
  transition: transform var(--duration-fast) var(--ease-out), opacity var(--duration-fast) var(--ease-out);
}
.browser-cursor-pin[hidden] { display: none; }
.browser-cursor-dot {
  width: 12px;
  height: 12px;
  border-radius: var(--r-pill, var(--r-md));
  background: var(--accent);
  border: 2px solid var(--surface);
  box-shadow: 0 2px 8px color-mix(in srgb, var(--text) 22%, transparent);
}
.browser-cursor-pill {
  padding: 2px 8px;
  border-radius: var(--r-pill, var(--r-md));
  background: var(--surface-2);
  color: var(--text);
  font-size: 11px;
  line-height: 1.4;
  white-space: nowrap;
  border: 1px solid var(--border);
}
.browser-status-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  font-size: 12px;
  color: var(--muted);
}
`;

export function formatBrowserStateLabel(state, actionLabel = "") {
  const base = STATE_LABELS[state] || "就绪";
  const detail = String(actionLabel ?? "").trim();
  return detail ? `${base} · ${detail}` : base;
}

export function mapStageClientToNormalized(clientX, clientY, rect, naturalW = 1280, naturalH = 800) {
  if (!rect || rect.width <= 0 || rect.height <= 0) return null;
  const nw = Math.max(1, Number(naturalW || 1280));
  const nh = Math.max(1, Number(naturalH || 800));
  const scale = Math.min(rect.width / nw, rect.height / nh);
  const drawnW = nw * scale;
  const drawnH = nh * scale;
  const offsetX = rect.left + (rect.width - drawnW) / 2;
  const offsetY = rect.top + (rect.height - drawnH) / 2;
  const nx = (clientX - offsetX) / drawnW;
  const ny = (clientY - offsetY) / drawnH;
  if (nx < 0 || nx > 1 || ny < 0 || ny > 1) return null;
  return { x: nx, y: ny };
}

export function normalizeCursorPercent(cursor) {
  const vw = Number(cursor?.viewport_w || 1280);
  const vh = Number(cursor?.viewport_h || 800);
  const rawX = Number(cursor?.x ?? 0);
  const rawY = Number(cursor?.y ?? 0);
  const pctX = rawX <= 1 && rawX >= 0 ? rawX * 100 : (rawX / Math.max(1, vw)) * 100;
  const pctY = rawY <= 1 && rawY >= 0 ? rawY * 100 : (rawY / Math.max(1, vh)) * 100;
  return {
    left: `${Math.max(0, Math.min(100, pctX)).toFixed(2)}%`,
    top: `${Math.max(0, Math.min(100, pctY)).toFixed(2)}%`,
  };
}

// createBrowserProjectionStore 按 (session_id, tab_id) 隔离存储多网页/多子代理投影，
// 保证后台并发标签页绝不互相丢帧，也不会覆盖当前锁定查看的画面。
export function createBrowserProjectionStore() {
  const entries = new Map();
  let activeKey = "";

  function keyOf(frame) {
    const sid = String(frame?.session_id || "").trim() || "default";
    const tid = String(frame?.tab_id || "").trim() || "default";
    return `${sid}::${tid}`;
  }

  function ingest(frame) {
    if (!frame || typeof frame !== "object") return { changedActive: false, activeFrame: current() };
    if (!frame.tab_id && !frame.url && !frame.frame_data_url) {
      return { changedActive: false, activeFrame: current() };
    }
    const key = keyOf(frame);
    const prev = entries.get(key) || { key, lastSeq: 0, frame: null };
    const seq = Number(frame.seq || 0);
    if (seq > 0 && prev.lastSeq > 0 && seq < prev.lastSeq) {
      return { changedActive: false, activeFrame: current() };
    }
    const merged = {
      ...(prev.frame || {}),
      ...frame,
      action_label: frame.action_label ?? "",
      // 若中间动作帧未带新截图，保留该 Tab 上一张画面避免闪白
      frame_data_url: frame.frame_data_url || prev.frame?.frame_data_url || "",
    };
    entries.set(key, {
      key,
      lastSeq: seq > 0 ? seq : prev.lastSeq,
      frame: merged,
    });
    if (!activeKey) activeKey = key;
    // 限制历史 Tab 缓存数量，防止长时间运行持有过多 base64 截图帧
    if (entries.size > 8) {
      for (const oldKey of entries.keys()) {
        if (oldKey !== activeKey) {
          entries.delete(oldKey);
          if (entries.size <= 8) break;
        }
      }
    }
    return {
      changedActive: key === activeKey,
      activeFrame: current(),
    };
  }

  function select(key) {
    if (!entries.has(key)) return current();
    activeKey = key;
    return current();
  }

  function current() {
    return entries.get(activeKey)?.frame || null;
  }

  function list() {
    return Array.from(entries.values()).map(item => ({
      key: item.key,
      active: item.key === activeKey,
      frame: item.frame,
    }));
  }

  return { ingest, select, current, list };
}

// createCoalescedSender 保证同一时刻最多只有 1 个 BrowserUserInput RPC 在飞，
// 在飞期间连续到达的滚轮 delta 与连续打字文本会自动合并为下一批一次性发出。
export function createCoalescedSender(dispatchFn, onResult) {
  let inFlight = false;
  let pendingWheel = null;
  let pendingText = null;
  let pendingAction = null;

  async function drain() {
    if (inFlight) return;
    let next = null;
    if (pendingAction) {
      next = pendingAction;
      pendingAction = null;
    } else if (pendingWheel) {
      next = pendingWheel;
      pendingWheel = null;
    } else if (pendingText) {
      next = pendingText;
      pendingText = null;
    }
    if (!next) return;
    inFlight = true;
    try {
      const frame = await dispatchFn(next);
      if (frame && (frame.tab_id || frame.frame_data_url)) {
        onResult?.(frame);
      }
    } catch {
      // 忽略单次传输失败，保证后续输入不中断
    } finally {
      inFlight = false;
      if (pendingAction || pendingWheel || pendingText) {
        void drain();
      }
    }
  }

  return function enqueue(req) {
    if (!req || typeof dispatchFn !== "function") return;
    if (req.kind === "wheel") {
      if (pendingWheel && pendingWheel.tab_id === req.tab_id) {
        pendingWheel.delta_x += Number(req.delta_x || 0);
        pendingWheel.delta_y += Number(req.delta_y || 0);
        pendingWheel.x = req.x;
        pendingWheel.y = req.y;
      } else {
        pendingWheel = { ...req, delta_x: Number(req.delta_x || 0), delta_y: Number(req.delta_y || 0) };
      }
    } else if (req.kind === "type") {
      if (pendingText && pendingText.tab_id === req.tab_id) {
        pendingText.text += String(req.text || "");
      } else {
        pendingText = { ...req, text: String(req.text || "") };
      }
    } else {
      pendingAction = { ...req };
    }
    void drain();
  };
}

export function mount(host, options = {}) {
  const doc = host?.ownerDocument || (typeof document !== "undefined" ? document : null);
  if (!host || !doc) return emptyHandle();
  host.dataset.pageBrowser = "true";

  if (doc.head && !doc.getElementById("seelex-browser-page-css")) {
    const style = doc.createElement("style");
    style.id = "seelex-browser-page-css";
    style.textContent = BROWSER_PAGE_CSS;
    doc.head.appendChild(style);
  }

  const store = createBrowserProjectionStore();

  const viewer = createViewerPage({
    title: "后台浏览器",
    icon: "globe",
    className: "browser-page",
    bodyClass: "browser-page-body",
    render: ({ doc: d, header, heading, body }) => {
      const urlNode = d.createElement("span");
      urlNode.className = "web-page-url";
      urlNode.textContent = "等待 Agent 启动受控浏览器…";
      heading.appendChild(urlNode);

      const refreshBtn = d.createElement("button");
      refreshBtn.type = "button";
      refreshBtn.className = "web-page-refresh";
      refreshBtn.title = "刷新投影";
      refreshBtn.setAttribute("aria-label", "刷新投影");
      refreshBtn.innerHTML = icon("refresh", 14);
      header.appendChild(refreshBtn);

      const tabsBar = d.createElement("div");
      tabsBar.className = "browser-tabs-bar";
      tabsBar.hidden = true;
      body.appendChild(tabsBar);

      const handoffBanner = d.createElement("div");
      handoffBanner.className = "browser-handoff-banner";
      handoffBanner.hidden = true;
      const handoffText = d.createElement("span");
      handoffText.className = "browser-handoff-reason";
      const handoffActions = d.createElement("div");
      handoffActions.className = "browser-handoff-actions";
      const openWinBtn = d.createElement("button");
      openWinBtn.type = "button";
      openWinBtn.className = "btn subtle";
      openWinBtn.textContent = "打开真实窗口";
      const resumeBtn = d.createElement("button");
      resumeBtn.type = "button";
      resumeBtn.className = "btn primary";
      resumeBtn.textContent = "已完成，继续";
      const abortBtn = d.createElement("button");
      abortBtn.type = "button";
      abortBtn.className = "btn subtle";
      abortBtn.textContent = "取消";
      handoffActions.append(openWinBtn, resumeBtn, abortBtn);
      handoffBanner.append(handoffText, handoffActions);
      body.appendChild(handoffBanner);

      const stage = d.createElement("div");
      stage.className = "browser-stage";
      stage.tabIndex = 0;
      stage.setAttribute("aria-label", "受控浏览器交互画面（点击可操作、支持滚轮与键盘输入）");
      const img = d.createElement("img");
      img.className = "browser-stage-img";
      img.alt = "受控浏览器画面投影";
      img.hidden = true;
      const empty = d.createElement("div");
      empty.className = "browser-stage-empty";
      empty.textContent = "Agent 启动 browser_* 工具后，此处将实时投影操作画面与虚拟光标（不占用本机鼠标键盘）。";
      const cursorLayer = d.createElement("div");
      cursorLayer.className = "browser-cursor-layer";
      const cursorPin = d.createElement("div");
      cursorPin.className = "browser-cursor-pin";
      cursorPin.hidden = true;
      const cursorDot = d.createElement("span");
      cursorDot.className = "browser-cursor-dot";
      const cursorPill = d.createElement("span");
      cursorPill.className = "browser-cursor-pill";
      cursorPin.append(cursorDot, cursorPill);
      cursorLayer.appendChild(cursorPin);
      stage.append(img, empty, cursorLayer);
      body.appendChild(stage);

      const statusBar = d.createElement("div");
      statusBar.className = "browser-status-bar";
      const stateLabel = d.createElement("span");
      stateLabel.textContent = "状态：就绪";
      statusBar.appendChild(stateLabel);
      body.appendChild(statusBar);

      function renderActiveFrame(frame) {
        if (!frame) return;
        if (frame.url) {
          urlNode.textContent = frame.title ? `${frame.title} — ${frame.url}` : frame.url;
          urlNode.title = frame.url;
        }
        const label = formatBrowserStateLabel(frame.state, frame.action_label);
        stateLabel.textContent = `状态：${label}`;

        if (frame.frame_data_url) {
          img.src = frame.frame_data_url;
          img.hidden = false;
          empty.hidden = true;
        }
        if (frame.cursor?.visible) {
          const pos = normalizeCursorPercent(frame.cursor);
          cursorPin.style.left = pos.left;
          cursorPin.style.top = pos.top;
          cursorPill.textContent = label;
          cursorPin.hidden = false;
        } else {
          cursorPin.hidden = true;
        }

        if (frame.state === "waiting_human" && frame.handoff) {
          handoffText.textContent = frame.handoff.reason || "需要人工接管完成登录或安全验证";
          handoffBanner.hidden = false;
        } else {
          handoffBanner.hidden = true;
        }
      }

      function renderTabsBar() {
        const items = store.list();
        tabsBar.innerHTML = "";
        if (items.length <= 1) {
          tabsBar.hidden = true;
          return;
        }
        tabsBar.hidden = false;
        for (const item of items) {
          const btn = d.createElement("button");
          btn.type = "button";
          btn.className = item.active ? "browser-tab-chip is-active" : "browser-tab-chip";
          btn.textContent = item.frame?.title || item.frame?.url || item.frame?.tab_id || "标签页";
          btn.title = `${item.frame?.session_id || ""} · ${item.frame?.url || ""}`;
          btn.addEventListener("click", () => {
            const next = store.select(item.key);
            renderTabsBar();
            renderActiveFrame(next);
          });
          tabsBar.appendChild(btn);
        }
      }

      function applyFrame(frame) {
        const { changedActive, activeFrame } = store.ingest(frame);
        renderTabsBar();
        if (changedActive) renderActiveFrame(activeFrame);
      }

      const bridge = (typeof globalThis !== "undefined" ? globalThis.__seelexBrowserBridge : null) || {};
      const onRefresh = options.onRefresh || bridge.onRefresh;
      const onFocusWindow = options.onFocusWindow || bridge.onFocusWindow;
      const onResolveHandoff = options.onResolveHandoff || bridge.onResolveHandoff;
      const onUserInput = options.onUserInput || bridge.onUserInput;
      const subscribe = options.subscribe || bridge.subscribe;
      const initialFrame = options.initialFrame || bridge.getInitialFrame?.() || null;

      const enqueueUserInput = createCoalescedSender(
        onUserInput,
        frame => applyFrame(frame),
      );

      function sendUserInput(payload) {
        const cur = store.current();
        if (!onUserInput) return;
        enqueueUserInput({
          session_id: cur?.session_id || "",
          tab_id: cur?.tab_id || "",
          ...payload,
        });
      }

      img.addEventListener("click", event => {
        stage.focus?.();
        const pos = mapStageClientToNormalized(
          event.clientX,
          event.clientY,
          img.getBoundingClientRect(),
          img.naturalWidth || 1280,
          img.naturalHeight || 800
        );
        if (!pos) return;
        sendUserInput({ kind: "click", x: pos.x, y: pos.y });
      });

      stage.addEventListener("wheel", event => {
        if (img.hidden) return;
        event.preventDefault();
        const pos = mapStageClientToNormalized(
          event.clientX,
          event.clientY,
          img.getBoundingClientRect(),
          img.naturalWidth || 1280,
          img.naturalHeight || 800
        );
        const dx = Number(event.deltaX || 0);
        const dy = Number(event.deltaY || 0);
        if (dx !== 0 || dy !== 0) {
          sendUserInput({ kind: "wheel", x: pos?.x ?? 0.5, y: pos?.y ?? 0.5, delta_x: dx, delta_y: dy });
        }
      }, { passive: false });

      stage.addEventListener("keydown", event => {
        if (img.hidden) return;
        if (event.ctrlKey || event.metaKey || event.altKey) return;
        if (event.key.length === 1) {
          event.preventDefault();
          sendUserInput({ kind: "type", text: event.key });
          return;
        }
        if (["Enter", "Backspace", "Tab", "Escape", "ArrowUp", "ArrowDown", "ArrowLeft", "ArrowRight"].includes(event.key)) {
          event.preventDefault();
          sendUserInput({ kind: "key", key: event.key });
        }
      });

      refreshBtn.addEventListener("click", () => {
        onRefresh?.().then(applyFrame).catch(() => {});
      });
      openWinBtn.addEventListener("click", () => {
        onFocusWindow?.(store.current()?.tab_id || "");
      });
      const handoffSessionID = current => {
        const sid = String(current?.session_id || "").trim();
        return sid && sid !== "default" ? sid : "";
      };
      resumeBtn.addEventListener("click", () => {
        const cur = store.current();
        if (cur?.handoff?.request_id) {
          onResolveHandoff?.(cur.handoff.request_id, "resume", handoffSessionID(cur));
        }
      });
      abortBtn.addEventListener("click", () => {
        const cur = store.current();
        if (cur?.handoff?.request_id) {
          onResolveHandoff?.(cur.handoff.request_id, "abort", handoffSessionID(cur));
        }
      });

      const unsubscribe = subscribe?.(applyFrame);
      if (initialFrame) applyFrame(initialFrame);
      onRefresh?.().then(applyFrame).catch(() => {});

      return () => {
        unsubscribe?.();
      };
    },
  });

  return viewer(host);
}
