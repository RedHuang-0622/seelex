// bridge-api.js — 前端访问 Wails Bridge 的唯一出口。
//
// 生态位：app.js 与右栏页面模块（page-*.js）都从这里取 `window.go.gui.Bridge`
// 并调用端口，不各写一份"怎么拿到 bridge、方法不存在怎么报错"。
//
// 边界：import 期不访问 window（`node --test` 可直接 import）；没有运行时时
// 调用方拿到明确错误，不静默吞掉。这里只做端口访问，不持有任何业务状态或判据。

// bridgeAPI 返回当前注入的 Bridge 实现（未就绪时返回 undefined）。
export function bridgeAPI() {
  return typeof window !== "undefined" ? window.go?.gui?.Bridge : undefined;
}

// invokeBridge 是端口调用的唯一入口：方法不存在 = 明确失败，绝不假装成功。
export async function invokeBridge(method, ...args) {
  const api = bridgeAPI();
  if (!api || typeof api[method] !== "function") {
    throw new Error("GUI bridge 尚未就绪");
  }
  return api[method](...args);
}
