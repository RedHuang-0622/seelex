// page-terminal.js — 右栏「终端」页（第七个内置页）。
//
// 生态位：right-pages.js 的唯一注册表按页面 id "terminal" 找到本模块的 mount，
// 把页面内容区（一个空 section）交给它。终端面板 #terminal-panel 的 DOM、会话、
// 读写、resize、退出码与 seelex:terminal 事件全部归 terminal-panel.js 的既有控制器
// （app.js 装配），本页只换宿主：mount 把整节点搬进页面宿主，关页时归还 #right-host
// 并恢复 hidden。
//
// 边界：
//   · 不重写终端逻辑：不建 xterm、不订阅事件、不调 invoke、不复制任何会话状态。
//   · 搬节点/归还/恢复原状只有一份实现：page-factory.js 的 createAdoptedNodePage。
//     本文件只声明源节点与页面语义，不保留第二份 appendChild / classList 逻辑。
//   · 节点身份保持不变（工厂移动而非克隆）：terminal-panel.js 按节点绑定的监听、
//     实例与 localStorage 记忆继续有效。
//   · import 期不访问 window / document；DOM 只在 mount 之后通过宿主文档读取，
//     因此 `node --test` 可以直接 import 本模块。

import { createAdoptedNodePage } from "./page-factory.js";

const mountAdopted = createAdoptedNodePage({
  sourceId: "terminal-panel",
  // 终端页几何是 `.right-page > #terminal-panel`：不建包装层，节点直接落在页面宿主里。
  className: "",
  pageRole: "region",
  title: "终端"
});

// mount 把既有终端面板整节点搬进页面宿主。找不到节点时工厂如实显示「源节点不存在」，
// 不在页面里重造第二份终端面板。
export function mount(host) {
  return mountAdopted(host);
}
