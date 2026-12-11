// page-factory.js — 页面骨架与生命周期的唯一工厂。
//
// 生态位：right-pages.js 的注册表与详情子页把页面内容区（一个空 section）交给
// 各页面模块的 mount(host)。本模块把其中重复的骨架收口为四个工厂，外加两个
// 页面共用的助手（找不到 DOM 时的空句柄、页面样式表的单次注入）：
//   · definePage              页面描述符校验/冻结（重复 id 由调用方处理）
//   · createPageHandle        标准生命周期（destroyed、定时器回收、幂等 destroy）
//   · createAdoptedNodePage   接管既有 DOM 节点（设置/终端式宿主迁移）
//   · createViewerPage        只读查看器骨架（技能/网页式抬头 + 内容区）
//   · emptyHandle             空页面句柄（找不到 DOM 时的惰性返回值）
//   · ensurePageStyles        页面样式表「同一文档只注入一张」的唯一实现
//
// 边界：
//   · import 期不访问 window / document；DOM 只在 mount 之后经宿主文档读取，
//     因此 `node --test` 可以直接 import。
//   · 工厂只做骨架，不写业务判据、不订阅事件、不建第二份快照。
//   · 接管型工厂保证节点身份不变（移动而非克隆），destroy 归还原位与原状。
//   · 两种挂载模式互不混用：接管型不建查看器骨架，查看器不搬既有节点。

import { icon } from "./components.js";

function noop() {}

function resolveDocument(host) {
  return host?.ownerDocument || (typeof document !== "undefined" ? document : null);
}

// emptyHandle 是空页面句柄：仍满足 { update, destroy, destroyed, setTimer, clearTimers }
// 的完整契约，调用方不必为“找不到 DOM”写第二套分支。各页面 mount 里「没有宿主 /
// 没有文档」的早退统一返回它，不再各自手写一份只含 update / destroy 的同义句柄。
export function emptyHandle() {
  let destroyed = false;
  return {
    update: noop,
    destroy() {
      destroyed = true;
    },
    destroyed() {
      return destroyed;
    },
    setTimer() {
      return null;
    },
    clearTimers: noop
  };
}

// ensurePageStyles 把一张页面样式表挂进文档，同一份文档里同 id 只注入一次。
// 判据只有这一处：先问文档登记表（getElementById，覆盖 app.js 等别处按同 id 注入
// 的那份），再问本模块的注入记录（测试替身的登记表不随 appendChild 更新）。
// 页面可被反复打开，样式随节点常驻，不随 destroy 摘除。
const injectedSheets = new WeakMap();

export function ensurePageStyles(doc, id, css) {
  const head = doc?.head || doc?.documentElement || doc?.body || null;
  if (!head || typeof doc.createElement !== "function" || typeof head.appendChild !== "function") return;
  const known = injectedSheets.get(doc);
  if (!(typeof doc.getElementById === "function" && doc.getElementById(id)) && !known?.has(id)) {
    const style = doc.createElement("style");
    style.id = id;
    style.textContent = css;
    head.appendChild(style);
    if (known) known.add(id);
    else injectedSheets.set(doc, new Set([id]));
  }
}

// definePage 校验并冻结一个页面描述符。重复 id 的处置归注册表（唯一清单）；
// 工厂只对形状负责，不持有页面清单、不做路由回落。
export function definePage(descriptor = {}) {
  const id = String(descriptor?.id ?? "").trim();
  const title = String(descriptor?.title ?? "").trim();
  const iconName = String(descriptor?.icon ?? "").trim();
  const shortcut = String(descriptor?.shortcut ?? "").trim();
  const mount = descriptor?.mount;

  if (!id) throw new TypeError("definePage: id 不能为空");
  if (!title) throw new TypeError("definePage: title 不能为空");
  if (typeof mount !== "function") throw new TypeError("definePage: mount 必须是函数");

  return Object.freeze({ id, title, icon: iconName, shortcut, mount });
}

// createPageHandle 是页面生命周期的唯一实现：destroyed 标志一处、定时器集合一处、
// destroy 幂等，update 只在未销毁时推进同一份 model。
export function createPageHandle({ doc = null, host = null, onModel = null, onDestroy = null } = {}) {
  let destroyed = false;
  const timers = new Set();
  const view = doc?.defaultView || (typeof window !== "undefined" ? window : null);
  const schedule = typeof view?.setTimeout === "function"
    ? view.setTimeout.bind(view)
    : (typeof setTimeout === "function" ? setTimeout : null);
  const unschedule = typeof view?.clearTimeout === "function"
    ? view.clearTimeout.bind(view)
    : (typeof clearTimeout === "function" ? clearTimeout : null);

  function clearTimers() {
    if (unschedule) {
      for (const id of timers) unschedule(id);
    }
    timers.clear();
  }

  function setTimer(fn, ms) {
    if (destroyed || typeof fn !== "function" || !schedule) return null;
    const id = schedule(() => {
      timers.delete(id);
      if (destroyed) return;
      fn();
    }, ms);
    timers.add(id);
    return id;
  }

  function update(model) {
    if (destroyed) return;
    if (typeof onModel === "function") onModel(model, { doc, host });
  }

  function destroy() {
    if (destroyed) return;
    destroyed = true;
    clearTimers();
    if (typeof onDestroy === "function") onDestroy({ doc, host });
  }

  return { update, destroy, destroyed: () => destroyed, setTimer, clearTimers };
}

function attributeNames(node) {
  if (typeof node?.getAttributeNames === "function") return node.getAttributeNames();
  if (node?.attributes && typeof node.attributes.forEach === "function") {
    const names = [];
    node.attributes.forEach((_value, name) => names.push(name));
    return names;
  }
  return Object.keys(node?.attributes || {});
}

function snapshotAttributes(node) {
  const snapshot = new Map();
  for (const name of attributeNames(node)) {
    const value = typeof node.getAttribute === "function" ? node.getAttribute(name) : node?.attributes?.[name];
    snapshot.set(name, value == null ? "" : String(value));
  }
  return snapshot;
}

function readClassName(node) {
  if (typeof node?.getAttribute === "function") {
    return node.getAttribute("class") ?? node.className ?? "";
  }
  return node?.className ?? "";
}

// restoreSurface 把接管节点恢复成 mount 之前的样子：class、其它属性、父节点与原位置。
// class 单独走 className（真实 DOM 的 class 属性与 fake 替身都以此为准），id 是身份不改。
function restoreSurface(node, originalClass, originalAttributes, originalParent, originalNext) {
  node.className = originalClass;
  for (const name of attributeNames(node)) {
    if (name === "id" || name === "class") continue;
    if (!originalAttributes.has(name)) node.removeAttribute?.(name);
  }
  for (const [name, value] of originalAttributes) {
    if (name === "id" || name === "class") continue;
    node.setAttribute?.(name, value);
  }
  if (originalParent) {
    if (originalNext && originalNext.parentNode === originalParent) {
      originalParent.insertBefore(node, originalNext);
    } else {
      originalParent.appendChild(node);
    }
  } else {
    node.remove?.();
  }
}

function appendMissingRow(doc, host, className, sourceId) {
  const row = doc.createElement("p");
  row.className = className ? `${className}-missing` : "page-source-missing";
  row.dataset.sourceMissing = String(sourceId);
  row.textContent = "源节点不存在";
  host.appendChild(row);
  return row;
}

// createAdoptedNodePage 返回一个 mount(host) 工厂：按 id 找到既有节点、整节点搬进
// 页面宿主，destroy 时归还原父节点/原位置/原 class 与其它属性。节点身份不变，
// 既有控制器与已绑监听继续有效。
//
// className 非空时建页面根（抬头/内容由页面自己追加），className 为空时节点直接
// 落在宿主里（终端页几何依赖 `.right-page > #terminal-panel`）。
// locate 可覆盖默认的 `doc.getElementById(sourceId)`：页面若已按 id 持有源节点身份
// （例如设置页的零引用门禁要求页面自己读取 #settings-page），就交回节点给工厂搬动，
// 搬动/归还仍只有本工厂一份实现。
export function createAdoptedNodePage({
  sourceId = "",
  className = "",
  pageRole = "region",
  title = "",
  locate = null
} = {}) {
  const id = String(sourceId ?? "").trim();
  const rootClass = String(className ?? "").trim();
  const label = String(title ?? "");

  return function mount(host) {
    const doc = resolveDocument(host);
    if (!host || !doc || typeof doc.getElementById !== "function") return emptyHandle();

    if (!id) {
      const row = appendMissingRow(doc, host, rootClass, "");
      const handle = createPageHandle({ doc, host, onDestroy: () => row.remove?.() });
      handle.node = null;
      handle.root = null;
      return handle;
    }

    const node = typeof locate === "function" ? locate(doc) : doc.getElementById(id);
    if (!node) {
      // 找不到源节点就如实说明，不在页面里重造第二份内容；destroy 只移除说明行。
      const row = appendMissingRow(doc, host, rootClass, id);
      const handle = createPageHandle({ doc, host, onDestroy: () => row.remove?.() });
      handle.node = null;
      handle.root = null;
      return handle;
    }

    const originalParent = node.parentNode || null;
    const originalNext = node.nextSibling || null;
    const originalClass = readClassName(node);
    const originalAttributes = snapshotAttributes(node);

    let root = null;
    if (rootClass) {
      root = doc.createElement("div");
      root.className = rootClass;
      host.appendChild(root);
      root.appendChild(node);
    } else {
      host.appendChild(node);
    }

    // 页面语义标在页面根上（有包装层时）或节点自身（裸接管时）；节点身份不变。
    const surface = root || node;
    if (pageRole) surface.setAttribute?.("role", pageRole);
    if (label) surface.setAttribute?.("aria-label", label);
    node.classList?.remove?.("hidden");

    const handle = createPageHandle({
      doc,
      host,
      onDestroy: () => {
        restoreSurface(node, originalClass, originalAttributes, originalParent, originalNext);
        root?.remove?.();
      }
    });
    handle.node = node;
    handle.root = root;
    return handle;
  };
}

// createViewerPage 返回一个 mount(host) 工厂：只建「页面根 + 抬头 + 内容区」骨架，
// 页面内容由 render 负责。render 返回的函数（或 {destroy}）在 destroy 时回收，
// 之后宿主被清空。查看器不搬既有节点（那是 createAdoptedNodePage 的职责）。
export function createViewerPage({
  title = "",
  icon: iconName = "",
  className = "page-viewer",
  titleClass = "",
  bodyClass = "",
  render = null
} = {}) {
  const pageTitle = String(title ?? "");
  const iconKey = String(iconName ?? "");
  const rootClass = String(className || "page-viewer");
  const headClass = `${rootClass}-head`;
  const iconClass = `${rootClass}-icon`;
  const headingClass = `${rootClass}-heading`;
  const nameClass = String(titleClass || `${rootClass}-title`);
  const contentClass = String(bodyClass || `${rootClass}-body`);

  return function mount(host) {
    const doc = resolveDocument(host);
    if (!host || !doc || typeof doc.createElement !== "function") return emptyHandle();

    host.innerHTML = "";

    const root = doc.createElement("div");
    root.className = rootClass;

    const header = doc.createElement("div");
    header.className = headClass;
    if (iconKey) {
      const iconHost = doc.createElement("span");
      iconHost.className = iconClass;
      iconHost.innerHTML = icon(iconKey, 16);
      header.appendChild(iconHost);
    }
    const heading = doc.createElement("div");
    heading.className = headingClass;
    const titleNode = doc.createElement("strong");
    titleNode.className = nameClass;
    titleNode.textContent = pageTitle;
    heading.appendChild(titleNode);
    header.appendChild(heading);

    const body = doc.createElement("div");
    body.className = contentClass;

    root.appendChild(header);
    root.appendChild(body);
    host.appendChild(root);

    let cleanup = null;
    const handle = createPageHandle({
      doc,
      host,
      onDestroy: () => {
        if (typeof cleanup === "function") cleanup();
        else cleanup?.destroy?.();
        host.innerHTML = "";
      }
    });

    handle.root = root;
    handle.header = header;
    handle.heading = heading;
    handle.body = body;
    handle.titleNode = titleNode;

    if (typeof render === "function") {
      cleanup = render({
        doc,
        host,
        root,
        header,
        heading,
        body,
        titleNode,
        setTimer: handle.setTimer,
        clearTimers: handle.clearTimers,
        isDestroyed: handle.destroyed
      });
    }

    return handle;
  };
}
