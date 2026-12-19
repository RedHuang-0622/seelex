// page-settings.js — 右栏「设置」页（R9：设置从二级弹窗彻底改成页面）。
//
// 生态位：right-pages.js 的唯一注册表按页面 id 找到本模块的 mount，把页面内容区
// （一个空 section）交给它。本模块**不新建设置控制器、不复制设置 DOM、不写第二套
// 端口调用**：它把 index.html 里既有的 #settings-page 源节点原样搬进页面宿主，
// 节点身份不变，因此 app.js 启动时按 id 捕获的元素引用、settings 控制器建立的
// 分类导航 / 跨分类搜索 / 各设置控件监听全部继续有效。控制器装配由 app.js 的
// ensureSettingsView 经 rightPages 的 onChange 在页面挂载完成后触发（唯一初始化点）。
//
// 边界：
//   · 页面模块不调用任何设置端口：设置项的读写接线归 app.js 既有设置控制器一份；
//     本文件不引入 Bridge 出口，也不 import 设置控制器模块（那会是第二份装配）。
//   · 不点击顶栏设置键：openPage 尚未把页面登记进注册表时，openSettings 会再次
//     showRightPage 造成递归挂载。初始化由 app.js 唯一持有。
//   · 搬节点/归还/恢复原状只有一份实现：page-factory.js 的 createAdoptedNodePage。
//     本文件只追加页面抬头与设置面作用域 class，不保留第二份 appendChild 逻辑。
//   · 页面不是弹窗：剥离遮罩类与对话框角色。hidden 类保留为既有"已关闭"读数，
//     页面可见性由本页作用域 CSS 接管（`.right-page-settings-surface.hidden`），
//     避免旧关闭逻辑把整页藏掉。这是本页唯一的收敛点。
//   · import 期不访问 window / document；DOM 只在 mount 后通过宿主文档创建，
//     因此 `node --test` 可以直接 import 本模块。
//   · 动效不在本页另写：页面入场由 right-pages.js 统一走 animateSpring；
//     reduced-motion 判据只认 motion.js。

import { icon } from "./components.js";
import { createAdoptedNodePage, emptyHandle, ensurePageStyles } from "./page-factory.js";

const PAGE_CLASS = "right-page-settings";
const SURFACE_CLASS = "right-page-settings-surface";
const STYLE_ID = "right-page-settings-style";

// PAGE_CSS 只作用于本页根节点与其搬进来的设置面。styles.css 是 God 文件、
// 本批次不得触碰，因此页面排布随模块走；颜色与圆角仍用全局 token，不复制主题判据，
// 也不写任何过渡（动效唯一实现仍在 spring-motion.js）。四定式：抬头与内容同一
// 左沿对齐（そろえる）、标题升格为视觉锚点（大きく）、抬头与内容留白分区（あける）、
// 分类导航与面板用发丝线分开（わける）。
const PAGE_CSS = `
.right-page-settings { display: flex; flex-direction: column; flex: 1 1 auto; min-width: 0; min-height: 0; }
.right-page-settings-head { display: flex; align-items: center; gap: 10px; flex: none; padding: 14px 16px 10px; border-bottom: 1px solid var(--border); }
.right-page-settings-icon { display: grid; place-items: center; color: var(--muted); }
.right-page-settings-icon svg { width: 16px; height: 16px; display: block; }
.right-page-settings-title { margin: 0; font-size: 18px; font-weight: 600; color: var(--text); }
.right-page-settings-surface { display: flex !important; flex: 1 1 auto; flex-direction: column; min-width: 0; min-height: 0; background: transparent; padding: 0; }
.right-page-settings-surface.hidden { display: flex !important; }
.right-page-settings-surface > .settings-card { display: flex; flex-direction: column; flex: 1 1 auto; width: 100%; max-width: none; height: 100%; max-height: none; min-height: 0; margin: 0; padding: 0; border: 0; border-radius: 0; background: transparent; box-shadow: none; overflow: hidden; }
.right-page-settings-surface .settings-card > .modal-header { display: none !important; }
.right-page-settings-surface .settings-layout { margin: 0; flex: 1 1 auto; min-height: 0; grid-template-columns: 200px minmax(0, 1fr); }
.right-page-settings-surface .settings-pages { min-height: 0; overflow-y: auto; overscroll-behavior: contain; scrollbar-gutter: stable; container-type: inline-size; }
/* 右栏内容区只有 ~500px：说明与控件并排会把说明压成 4-5 行残句。容器变窄时
   控件落到说明下方并铺满，保持左沿一条轴（Narabe-uta そろえる / あける）。 */
@container (max-width: 620px) {
  .right-page-settings-surface .settings-row:has(.settings-row-control select, .settings-row-control input:not([type="checkbox"]):not([type="radio"]):not(.ui-switch)) { flex-wrap: wrap; align-items: flex-start; gap: 8px; }
  .right-page-settings-surface .settings-row:has(.settings-row-control select, .settings-row-control input:not([type="checkbox"]):not([type="radio"]):not(.ui-switch)) .settings-row-desc { max-width: none; }
  .right-page-settings-surface .settings-row:has(.settings-row-control select, .settings-row-control input:not([type="checkbox"]):not([type="radio"]):not(.ui-switch)) .settings-row-control { width: 100%; justify-content: flex-start; }
  .right-page-settings-surface .settings-row:has(.settings-row-control select, .settings-row-control input:not([type="checkbox"]):not([type="radio"]):not(.ui-switch)) .settings-row-control select,
  .right-page-settings-surface .settings-row:has(.settings-row-control select, .settings-row-control input:not([type="checkbox"]):not([type="radio"]):not(.ui-switch)) .settings-row-control input { width: 100%; max-width: none; min-width: 0; }
}
`;

const mountAdopted = createAdoptedNodePage({
  sourceId: "settings-page",
  className: PAGE_CLASS,
  pageRole: "region",
  title: "设置",
  // 设置面的身份读取留在本页（零引用门禁要求 page-settings.js 自己读取
  // #settings-page）；搬动/归还/恢复原状仍只有 page-factory.js 一份实现。
  locate: doc => doc.getElementById("settings-page")
});

function element(doc, tag, className = "", text = null) {
  const node = doc.createElement(tag);
  if (className) node.className = className;
  if (text !== null) node.textContent = String(text);
  return node;
}

// mount 把既有设置面搬进页面宿主。返回 { update(model), destroy() }：
// 设置读数由 app.js 的既有控制器持有，本页不消费 snapshot，因此 update 是空操作。
export function mount(host, ports = {}) {
  const doc = host?.ownerDocument || (typeof document !== "undefined" ? document : null);
  if (!host || !doc || typeof doc.createElement !== "function") return emptyHandle();

  ensurePageStyles(doc, STYLE_ID, PAGE_CSS);

  const handle = mountAdopted(host);
  // 源节点缺失时工厂已留下说明行；不再建抬头，避免空壳。
  if (!handle.node || !handle.root) return handle;
  const page = handle.node;

  // 页面语义：剥离遮罩类与对话框角色；hidden 类保留为既有"已关闭"读数，
  // 页面可见性交给作用域 CSS。destroy 由工厂按 mount 前的快照恢复原状。
  page.classList?.remove?.("modal");
  page.classList?.add?.(SURFACE_CLASS);
  page.classList?.add?.("hidden");
  page.removeAttribute?.("role");
  page.removeAttribute?.("aria-modal");
  page.removeAttribute?.("aria-labelledby");

  const head = element(doc, "header", "right-page-settings-head");
  const iconHost = element(doc, "span", "right-page-settings-icon");
  iconHost.innerHTML = icon("settings", 16);
  head.appendChild(iconHost);
  head.appendChild(element(doc, "h2", "right-page-settings-title", "设置"));

  const first = handle.root.firstChild ?? handle.root.children?.[0] ?? null;
  handle.root.insertBefore?.(head, first);

  return handle;
}
