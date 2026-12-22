// web-bridge-shim.js —— 纯 Go Web Dev Build（gui-web）的零侵入浏览器传输垫片。
//
// 生态位：当页面运行在 Wails exe 内时，`window.go?.gui?.Bridge` 已由桌面宿主注入，
// 本模块保持 100% no-op；当页面运行在普通浏览器（`gui-web`）时，接管
// `window.go.gui.Bridge`（走 `POST /api/bridge/<method>`）与 `window.runtime`
// （`EventsOn`/`EventsOff` 走 `EventSource("/api/events")`），并刻意不伪造
// `WindowMinimise`/`WindowToggleMaximise`/`Quit` 等桌面窗口调用，使
// `window-controls.js` 自动隐藏三键。

const TOKEN_STORAGE_KEY = "seelex.web.token";
const RELOAD_EVENT_NAME = "seelex:reload";

function readTokenFromWindow(win) {
  let token = "";
  const href = win?.location?.href;
  if (href) {
    try {
      const url = new URL(href);
      const fromQuery = url.searchParams.get("token");
      if (fromQuery) {
        token = fromQuery;
        try {
          win.sessionStorage?.setItem(TOKEN_STORAGE_KEY, token);
        } catch {}
        url.searchParams.delete("token");
        const search = url.searchParams.toString();
        const cleanUrl = url.pathname + (search ? `?${search}` : "") + url.hash;
        try {
          win.history?.replaceState(null, "", cleanUrl);
        } catch {}
        return token;
      }
    } catch {}
  }
  try {
    token = win?.sessionStorage?.getItem(TOKEN_STORAGE_KEY) || "";
  } catch {}
  return token;
}

function parseEventData(raw) {
  if (raw === undefined || raw === null || raw === "") return undefined;
  try {
    return JSON.parse(raw);
  } catch {
    return raw;
  }
}

export function installWebBridgeShim(env = {}) {
  const win = env.window ?? (typeof window !== "undefined" ? window : undefined);
  if (!win) return { installed: false, reason: "no-window" };
  if (win.go?.gui?.Bridge) return { installed: false, reason: "wails" };

  const fetchFn = env.fetch ?? (typeof fetch === "function" ? fetch.bind(globalThis) : undefined);
  const EventSourceCtor =
    env.EventSource ?? (typeof EventSource === "function" ? EventSource : undefined);

  const token = readTokenFromWindow(win);

  async function postBridgeRPC(method, args) {
    if (typeof fetchFn !== "function") {
      throw new Error("fetch 不可用");
    }
    const headers = { "Content-Type": "application/json" };
    if (token) headers["X-Seelex-Token"] = token;
    const response = await fetchFn(`/api/bridge/${encodeURIComponent(method)}`, {
      method: "POST",
      credentials: "same-origin",
      headers,
      body: JSON.stringify({ args })
    });
    let payload = null;
    try {
      payload = await response.json();
    } catch {
      if (!response.ok) {
        throw new Error(`Bridge RPC ${method} 失败（HTTP ${response.status}）`);
      }
      return undefined;
    }
    if (!response.ok) {
      throw new Error(payload?.error || `Bridge RPC ${method} 失败（HTTP ${response.status}）`);
    }
    if (payload && typeof payload.error === "string" && payload.error !== "") {
      throw new Error(payload.error);
    }
    return payload ? payload.result : undefined;
  }

  const bridgeProxy = new Proxy(
    {},
    {
      get(_target, prop) {
        if (typeof prop !== "string" || prop === "then" || prop.startsWith("_")) {
          return undefined;
        }
        return (...args) => postBridgeRPC(prop, args);
      }
    }
  );

  win.go = win.go || {};
  win.go.gui = win.go.gui || {};
  win.go.gui.Bridge = bridgeProxy;

  const listeners = new Map();
  const attachedSSE = new Set();
  const eventSource = typeof EventSourceCtor === "function" ? new EventSourceCtor("/api/events") : null;

  function ensureSSEListener(name) {
    if (!eventSource || attachedSSE.has(name)) return;
    attachedSSE.add(name);
    eventSource.addEventListener(name, event => {
      const callbacks = listeners.get(name);
      if (!callbacks || callbacks.size === 0) return;
      const payload = parseEventData(event?.data);
      for (const fn of [...callbacks]) {
        try {
          fn(payload);
        } catch (error) {
          console.error(`[web-bridge-shim] event ${name} handler error:`, error);
        }
      }
    });
  }

  if (eventSource) {
    eventSource.addEventListener(RELOAD_EVENT_NAME, () => {
      win.location?.reload?.();
    });
    // EventSource 断线重连后通知渲染层 resync：防止连接中断窗口静默漏事件。
    let sseOpenedOnce = false;
    let sseDisconnected = false;
    eventSource.addEventListener("error", () => {
      if (sseOpenedOnce) sseDisconnected = true;
    });
    eventSource.addEventListener("open", () => {
      if (sseOpenedOnce && sseDisconnected) {
        sseDisconnected = false;
        const callbacks = listeners.get("seelex:event");
        if (callbacks && callbacks.size > 0) {
          const resyncEvent = { kind: "resync.required", payload: { reason: "sse_reconnected" } };
          for (const fn of [...callbacks]) {
            try { fn(resyncEvent); } catch (error) {
              console.error("[web-bridge-shim] sse reconnect resync error:", error);
            }
          }
        }
        return;
      }
      sseOpenedOnce = true;
    });
  }

  win.runtime = {
    EventsOn(name, callback) {
      if (!name || typeof callback !== "function") return () => {};
      let set = listeners.get(name);
      if (!set) {
        set = new Set();
        listeners.set(name, set);
      }
      set.add(callback);
      ensureSSEListener(name);
      return () => {
        set.delete(callback);
      };
    },
    EventsOff(name, ...additionalNames) {
      for (const target of [name, ...additionalNames]) {
        if (target) listeners.delete(target);
      }
    }
  };

  return { installed: true, eventSource };
}

if (typeof window !== "undefined") {
  installWebBridgeShim();
}
