import { escapeHtml, icon } from "./components.js";

// section-head.js — 右栏各页「分区抬头」的**唯一**渲染口。
//
// 生态位：右栏页面（工作台页 / 目标详情页 / …）都要在分区上方画一行抬头：
// **图标 + 标题 + 可选计数**。抬头语言全站一致是「风格统一」这条诉求的落点：
// 同一件事只写一份，否则两页各写一份抬头，改配色时必然只改一处。
//
// 为什么不是「各页自己写」：工作台页原本有一份实现（page-workbench.js 的
// sectionHeadHtml），目标详情页又需要同一套——两份实现就是两份会漂移的抬头。
// 本模块把这**一份**实现抽出来，两个页面共用；调用方只传语义，不自己拼 markup。
//
// 结构落在既有的 .workbench-block-head 上（styles.css 的全局规则），不新造一套
// 标题样式：图标位 workbench-block-icon、标题 h3、计数 workbench-block-count。
//
// 边界：纯渲染，不碰 DOM、不订阅任何事件；图标名必须来自 icon-registry.js 的
// 已注册语义名（components.js 的 icon() 是转发口，这里不持有路径数据）。
export function sectionHeadHtml(iconName, title, countText = "", countTitle = "") {
  const count = countText
    ? `<span class="workbench-block-count"${countTitle ? ` title="${escapeHtml(countTitle)}"` : ""}>${escapeHtml(countText)}</span>`
    : "";
  return `<div class="workbench-block-head"><div class="workbench-block-title"><span class="workbench-block-icon" aria-hidden="true">${icon(iconName, 14)}</span><h3>${escapeHtml(title)}</h3></div>${count}</div>`;
}
