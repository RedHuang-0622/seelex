import { icon } from "./components.js";
import { createEmbedActionGate, hasPageGestureProof, resolveEmbedAction } from "./embed-bridge.js";
import { createViewerPage } from "./page-factory.js";

// page-web.js — 右栏「内置浏览器」页：在副页 iframe 里打开网页 / 本地服务。
//
// 生态位：right-pages.js 的页面体系按 id `web:<url>` 打开本页。典型场景是 Skill
// 启动的本地 Python 服务（例如 `http://127.0.0.1:<port>/…` 的实时可视化/数据分析页），
// 以及对话里的 http(s) 链接——两者都留在副页，绝不让 WebView 本体导航离开。
//
// 安全边界（与 html-embed.js 的**不可信内联 HTML** 沙箱是两套模型，刻意不复用）：
//   · 这里的文档来自一个真实 URL，必须跑在它自己的源里才能加载同源资源、维持实时
//     连接；所以用 `<iframe src>` 而不是内联文档 + 断网 CSP；
//   · 只给 sandbox 白名单 allow-scripts / allow-same-origin / allow-forms / allow-popups
//     （same-origin 是相对于被打开页面自身，宿主仍是另一个源）；
//   · `referrerpolicy="no-referrer"`、`loading="lazy"`；
//   · 不向 iframe 注入任何宿主脚本，也不把任意 URL 交给 WebView 直接导航。
//
// 生命周期：mount 返回 { update, destroy }；destroy 先把 iframe 指向 about:blank、
// 再摘掉 src，最后清空宿主，页面关闭后不保留任何在途加载。
//
// 动作桥（复用会话内 HTML 块的唯一判据，不新造协议/落点）：页面里的服务要主动把
// 用户动作回传给宿主时，由**发送端自带**协议——服务页面发
//   parent.postMessage({ source: "seelex-embed", action, payload }, "*")
//（或内联 html-embed.js 的 buildEmbedBridgeScript 生成的等价脚本）。跨源页面无法由
// 宿主注入脚本，所以协议只能随页面走。宿主侧只处理 `event.source` 等于本页 iframe
// contentWindow、且 `event.origin` 等于被打开 URL 之源的消息，再交给 embed-bridge.js
// 的 resolveEmbedAction（协议 → 动作白名单 → 载荷上限 → 手势 → 限流）；通过后调用
// options.onAction 落到 app.js 的既有落点。本页不实现任何落点，也不直接调用宿主端口。
//
// 手势（driving 动作）：页面**必须在点击 / 按键处理函数内**发出消息。
// 宿主侧以浏览器给宿主的 userActivation 读数作为手势证明（embed-bridge.js
// hasPageGestureProof）：没有真实手势时（onload / 定时器 / 脚本自动触发）消息被
// 丢弃。页面脚本无法伪造这个读数，所以消息体里不需要、也不认任何自述的令牌。
//
// 宿主自身源被白名单拒绝（见 normalizeWebUrl）：网页不得与宿主同源。

export const WEB_PAGE_PREFIX = "web:";
export const WEB_SANDBOX = "allow-scripts allow-same-origin allow-forms allow-popups";
const ALLOWED_PROTOCOLS = new Set(["http:", "https:"]);

// hostOrigin 返回宿主页面自己的源（Wails 下是 `http://wails.localhost` 一类）。非浏览器
// 环境（node --test）没有 location，返回空串 = 不排除任何源；用例通过第二参显式给。
function hostOrigin() {
  return String(globalThis.location?.origin ?? "");
}

// normalizeWebUrl 是 URL 白名单的唯一判据：只返回规范化后的 http(s) URL，
// javascript:/data:/file: 一律返回空串。**宿主自身源也在拒绝之列**：iframe 带
// `allow-same-origin`，网页一旦与宿主同源就能直接够到 `parent.document` 与 Wails
// bridge，沙箱形同虚设。比较按规范化后的 origin（大小写、默认端口归一），不做前缀
// 匹配；origin 来自调用方注入（缺省取宿主 location），不写死——开发模式与打包模式
// 的宿主源不同。
export function normalizeWebUrl(value, origin = hostOrigin()) {
  const raw = String(value ?? "").trim();
  if (!raw) return "";
  let parsed = null;
  try {
    parsed = new URL(raw);
  } catch {
    return "";
  }
  if (!ALLOWED_PROTOCOLS.has(parsed.protocol)) return "";
  const self = String(origin ?? "").trim();
  if (self && parsed.origin === new URL(self).origin) return "";
  return parsed.href;
}

export function isAllowedWebUrl(value, origin = hostOrigin()) {
  return normalizeWebUrl(value, origin) !== "";
}

// webPageId 是网页页 id 的唯一拼法；同一 URL 规范化后必然得到同一 id，
// right-pages.openPage 因此把重复点击收敛为「激活已有页」。
export function webPageId(value, origin = hostOrigin()) {
  const normalized = normalizeWebUrl(value, origin);
  return normalized ? `${WEB_PAGE_PREFIX}${normalized}` : "";
}

export function webPageTitle(url, title = "") {
  const given = String(title ?? "").trim();
  if (given) return given;
  const normalized = normalizeWebUrl(url);
  if (!normalized) return String(url ?? "").trim();
  try {
    return new URL(normalized).host || normalized;
  } catch {
    return normalized;
  }
}

function noopHandle() {
  return { update() {}, destroy() {} };
}

function element(doc, tag, className = "") {
  const node = doc.createElement(tag);
  if (className) node.className = className;
  return node;
}

function errorRow(doc, message) {
  const row = element(doc, "div", "web-page-error");
  row.setAttribute("role", "alert");
  row.textContent = message;
  return row;
}

// mount 挂载一个内置浏览器页。options = { url, title, onAction, hostOrigin }。
// 抬头/内容区骨架统一由 page-factory.js 的 createViewerPage 建；本页只负责
// URL 白名单、iframe 沙箱、刷新/断开加载，以及把页面回传的动作交给 onAction。
export function mount(host, options = {}) {
  const doc = host?.ownerDocument || (typeof document !== "undefined" ? document : null);
  if (!host || !doc) return noopHandle();

  host.dataset.pageWeb = "true";

  const origin = options?.hostOrigin ?? hostOrigin();
  const normalized = normalizeWebUrl(options?.url, origin);
  if (!normalized) {
    // 拒绝态不建查看器骨架：只留一行错误，不显示空抬头/空内容区。
    host.innerHTML = "";
    const page = element(doc, "div", "web-page");
    host.appendChild(page);
    page.appendChild(errorRow(doc, `仅支持 http(s) 页面，已拒绝：${String(options?.url ?? "")}`));
    return { update() {}, destroy() { host.innerHTML = ""; } };
  }

  const title = webPageTitle(normalized, options?.title);
  // 回传消息的预期来源：被打开 URL 的源。浏览器保证 event.origin 不可伪造；页面跳到
  // 别的源之后，动作桥随之失效（fail-closed）。
  const expectedOrigin = new URL(normalized).origin;
  // 每页一份限流器：所有白名单动作按「动作 + 正文」滑动窗口去重，防页面脚本重放。
  const gate = createEmbedActionGate();
  const view = doc.defaultView || (typeof window !== "undefined" ? window : null);
  // 宿主自己的真实手势时刻：userActivation 读数分不清"网页里点的"和"宿主里点的"，
  // 判据（hasPageGestureProof）据此排除后者。
  let lastHostGestureAt = null;
  const noteHostGesture = event => {
    if (event?.isTrusted) lastHostGestureAt = Date.now();
  };

  const viewer = createViewerPage({
    title,
    icon: "globe",
    className: "web-page",
    bodyClass: "web-page-body",
    render: ({ doc: renderDoc, header, heading, body }) => {
      const urlNode = element(renderDoc, "span", "web-page-url");
      urlNode.textContent = normalized;
      urlNode.title = normalized;
      heading.appendChild(urlNode);

      const refresh = element(renderDoc, "button", "web-page-refresh");
      refresh.type = "button";
      refresh.setAttribute("data-web-refresh", "true");
      refresh.title = "刷新页面";
      refresh.setAttribute("aria-label", "刷新页面");
      refresh.innerHTML = icon("refresh", 14);
      header.appendChild(refresh);

      const frame = renderDoc.createElement("iframe");
      frame.className = "web-page-frame";
      frame.setAttribute("title", title);
      frame.setAttribute("sandbox", WEB_SANDBOX);
      frame.setAttribute("referrerpolicy", "no-referrer");
      frame.setAttribute("loading", "lazy");
      frame.src = normalized;
      body.appendChild(frame);

      refresh.addEventListener("click", () => {
        // 同 URL 重新导航即重载；保留原 src 语义（不拼接缓存参数，不改变页面身份）。
        frame.src = normalized;
      });

      // 两道身份：`event.source` 必须是本页 iframe 的 contentWindow（别的窗口 / 页面的
      // 消息进不来），`event.origin` 必须等于被打开 URL 的源（iframe 保留了真实源，
      // 不像内联沙箱块那样恒为 "null"；页面跳到别的源后消息一律丢弃）。
      // driving 动作还要过宿主侧手势证明（hasPageGestureProof）：该页是用户显式打开的
      // 不等于"此刻有手势"，onload / 定时器自动发的 driving 动作进不来。判据/白名单/
      // 载荷上限/限流全部复用 embed-bridge.js，本页只做接线。
      const onMessage = event => {
        if (!frame.contentWindow || event.source !== frame.contentWindow) return;
        if (event.origin !== expectedOrigin) return;
        const decision = resolveEmbedAction({
          data: event.data,
          interactive: hasPageGestureProof({
            active: view?.navigator?.userActivation?.isActive,
            now: Date.now(),
            lastHostGestureAt
          }),
          allow: seed => gate.allow(seed)
        });
        if (!decision.ok) return;
        options.onAction?.(decision);
      };
      if (typeof view?.addEventListener === "function") view.addEventListener("message", onMessage);
      if (typeof doc.addEventListener === "function") {
        doc.addEventListener("pointerdown", noteHostGesture, true);
        doc.addEventListener("keydown", noteHostGesture, true);
      }

      // 先断开页面加载，再摘 src；随后工厂清空宿主：关闭后不再有在途请求，
      // 也不再接收该页的任何消息。
      return () => {
        view?.removeEventListener?.("message", onMessage);
        doc.removeEventListener?.("pointerdown", noteHostGesture, true);
        doc.removeEventListener?.("keydown", noteHostGesture, true);
        frame.src = "about:blank";
        frame.removeAttribute?.("src");
      };
    }
  });

  return viewer(host);
}
