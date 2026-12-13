// 窗口三键（最小化 / 最大化-还原 / 关闭）——顶栏即标题栏时的接线与状态。
//
// 背景：exe 走 Wails `Frameless` 之后，系统标题栏整条不存在，那条标题栏上的
// 最小化/最大化/关闭也就一起没了。这三个能力只能由 UI 自己提供：本模块把顶栏
// 右上的三个按钮接到 Wails 窗口调用上，并让"最大化 ↔ 还原"的图形跟着窗口状态走。
//
// 判据一句话：**只有真桌面才接线**。浏览器里预览（preview/*.html、单测）没有
// `window.runtime`，那三个按钮就该藏起来——不许留一个点了没反应的假按钮。
//
// 关闭走 `Quit`（不是 `window.close()`）：Go 侧 OnBeforeClose 的优雅关闭
// （等待运行中回合、取消卡住的会话、逐个会话 flush）就挂在那条路径上，另起一条
// 退出路径等于绕过它。

const WINDOW_CALLS = ["WindowMinimise", "WindowToggleMaximise", "WindowIsMaximised", "Quit"];

// hasDesktopWindow 报告这个运行时对象是否具备窗口控制所需的全部调用。
export function hasDesktopWindow(desktop) {
  if (!desktop) return false;
  return WINDOW_CALLS.every(name => typeof desktop[name] === "function");
}

// windowStateLabel 给出按钮该显示的语义（纯函数，测试直接钉它）：
// 已最大化 ⇒ 按下去是"还原"，否则是"最大化"。
export function windowStateLabel(maximised) {
  return maximised ? "restore" : "maximise";
}

// createWindowControls 把三个按钮接到桌面上。
//   elements: { controls, min, max, close } —— 缺哪个就少接哪个（不抛）
//   desktop:  Wails 的 window.runtime（没有就整块降级成不可用）
// 返回 { available, sync, toggleMaximise, bind }：
//   bind 只挂在构造后手动调用一次，避免模块 import 时就产生副作用。
export function createWindowControls({ controls, min, max, close, desktop } = {}) {
  const available = hasDesktopWindow(desktop);
  let maximised = false;
  let bound = false;

  // render 只做一件可观察的事：把按钮的 data-state 与 aria/title 同步成当前窗口状态。
  // 图形切换本身由 CSS（[data-state="restore"]）完成，不重建 DOM。
  function render() {
    if (!max) return;
    const state = windowStateLabel(maximised);
    max.dataset.state = state;
    const label = state === "restore" ? "还原" : "最大化";
    max.title = label;
    max.setAttribute("aria-label", label);
  }

  async function sync() {
    if (!available) return maximised;
    try {
      maximised = Boolean(await desktop.WindowIsMaximised());
    } catch {
      // 读不到状态就保持上一次的读数：宁可图形旧一帧，也不要把"最大化"和
      // "还原"来回抖。
    }
    render();
    return maximised;
  }

  async function toggleMaximise() {
    if (!available) return maximised;
    try {
      desktop.WindowToggleMaximise();
    } catch {
      return maximised;
    }
    const result = await sync();
    // Wails v2 的 WindowToggleMaximise 是异步发往 Win32 消息循环的，
    // 紧接着的 WindowIsMaximised 可能读到切换前的一帧；补一次短延迟同步兜底。
    if (typeof globalThis?.setTimeout === "function") {
      globalThis.setTimeout(() => { void sync(); }, 120);
    }
    return result;
  }

  function bind() {
    if (bound || !available) return { available };
    bound = true;
    min?.addEventListener("click", () => {
      try {
        desktop.WindowMinimise();
      } catch {}
      min.blur?.();
    });
    max?.addEventListener("click", () => { void toggleMaximise(); });
    close?.addEventListener("click", () => {
      try {
        desktop.Quit();
      } catch {}
    });
    if (typeof globalThis?.addEventListener === "function") {
      let resizeTimer = 0;
      globalThis.addEventListener("resize", () => {
        if (typeof globalThis?.setTimeout !== "function") {
          void sync();
          return;
        }
        if (resizeTimer) globalThis.clearTimeout?.(resizeTimer);
        resizeTimer = globalThis.setTimeout(() => {
          resizeTimer = 0;
          void sync();
        }, 80);
      });
    }
    // 三键只在真桌面出现：这里摘掉 hidden，浏览器预览里它一直是 hidden。
    if (controls) controls.hidden = false;
    void sync();
    return { available };
  }

  render();
  return { available, sync, toggleMaximise, bind };
}

// titlebarDoubleClickTogglesMaximise 绑定"双击标题栏空白处 = 最大化/还原"，
// 系统标题栏的老习惯。只认拖动区与品牌位上的双击：按钮上的双击不算，否则连点
// 关闭键会把窗口放大一次再关掉。
export function bindTitlebarDoubleClick(dragArea, toggleMaximise, brand) {
  const raw = [dragArea, brand].filter(Boolean);
  const targets = raw.filter(node => !raw.some(other => other !== node && other?.contains?.(node)));
  for (const target of targets) {
    target.addEventListener("dblclick", event => {
      if (event.target?.closest?.("button, a, input, select, textarea, .topbar-actions, [data-window-drag-exempt]")) return;
      void toggleMaximise();
    });
  }
  return raw.length;
}
