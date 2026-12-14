import { icon } from "./components.js";
import { createViewerPage, emptyHandle } from "./page-factory.js";

// page-browser.js — 右栏「受控浏览器（Browser Use）」投影页：
// 1. 展示后台独立 Chrome/Edge（CDP）的实时画面帧；
// 2. 叠加只读 Agent 虚拟鼠标投影 + 状态胶囊（Navigating / Reading / Clicking / Typing / Scrolling / Waiting / Waiting Human / Idle）；
// 3. 遇到登录或人机验证（waiting_human）时展示人工接管横幅，支持唤起真实窗口与完成恢复。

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

  let lastSeq = 0;
  let currentFrame = null;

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
      refreshBtn.className = "icon-button subtle";
      refreshBtn.title = "刷新投影";
      refreshBtn.setAttribute("aria-label", "刷新投影");
      refreshBtn.innerHTML = icon("refresh", 14);
      header.appendChild(refreshBtn);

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

      function applyFrame(frame) {
        if (!frame || typeof frame !== "object") return;
        const seq = Number(frame.seq || 0);
        if (seq > 0 && seq < lastSeq) return;
        if (seq > 0) lastSeq = seq;
        currentFrame = frame;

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

      const bridge = (typeof globalThis !== "undefined" ? globalThis.__seelexBrowserBridge : null) || {};
      const onRefresh = options.onRefresh || bridge.onRefresh;
      const onFocusWindow = options.onFocusWindow || bridge.onFocusWindow;
      const onResolveHandoff = options.onResolveHandoff || bridge.onResolveHandoff;
      const subscribe = options.subscribe || bridge.subscribe;
      const initialFrame = options.initialFrame || bridge.getInitialFrame?.() || null;

      refreshBtn.addEventListener("click", () => {
        onRefresh?.().then(applyFrame).catch(() => {});
      });
      openWinBtn.addEventListener("click", () => {
        onFocusWindow?.(currentFrame?.tab_id || "");
      });
      resumeBtn.addEventListener("click", () => {
        if (currentFrame?.handoff?.request_id) {
          onResolveHandoff?.(currentFrame.handoff.request_id, "resume");
        }
      });
      abortBtn.addEventListener("click", () => {
        if (currentFrame?.handoff?.request_id) {
          onResolveHandoff?.(currentFrame.handoff.request_id, "abort");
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
