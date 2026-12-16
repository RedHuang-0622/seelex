// async-notice.js — 「应用自动提交的作业完成通知」的身份判据（前端唯一一份）。
//
// 现场（用户口径 2026-12）：后台作业 / 子代理作业跑到终态时，
// application/execution 的 CompletionApplication 会用 SubmitConversation 往会话里
// 写一条 **role=user** 的消息（见 application/execution/completion.go 的
// asyncCompletionPrompt）。正文两型，首行是固定前缀，随后是 `- handle: …` /
// `- 状态: …` / `- 摘要: …`，末句指向 job_output / job_close。
//
// 它**不是人说的话**：不该画成用户气泡、不该抢会话标题、不该当目标文本。但它也
// **不能删**——agent 靠这一条才知道作业终态（收到就去 job_output 取回并收口）。
// 所以这里只做**呈现层的身份判据**，由各处决定怎么忽略；原始转录（轨迹页）照旧可查。
//
// 判据 = 前缀 + 结构，两条都要：
//   1) 正文首个非空行是 ASYNC_NOTICE_PREFIXES 里的某一串（Go 侧写的首行）；
//   2) 正文里存在一行 `- handle: <非空>`（Go 侧正文的表格结构锚）。
// 只认前缀太松（人也能敲出那半句），只认结构太松（任何表格行都中）。两条同时成立
// 才可能是应用提交的通知。
//
// 跨端防飘：ASYNC_NOTICE_PREFIXES 的字符串必须与 Go 侧
// application/execution 的 AsyncChildCompletionNoticePrefix /
// AsyncJobCompletionNoticePrefix **逐字一致**；Go 侧
// application/execution/async_notice_contract_test.go 会读本文件断言这两串在场。
// 任一端改了文案，那条用例先红。
//
// 本模块**不 import 任何模块**：它要被 data: URL 里的替身直接换 URL 引用
// （见 components.test.mjs 一族的做法），自己再带相对依赖就换不动了。

// ASYNC_NOTICE_PREFIXES 是通知首行的两串固定前缀（子代理 / 后台作业）。
export const ASYNC_NOTICE_PREFIXES = Object.freeze([
  "子代理作业已完成，请取回结果并收口：",
  "后台作业已完成，请取回结果并继续："
]);

// ASYNC_NOTICE_HANDLE_LINE 是正文里的结构锚：Go 侧每种通知都写一行 `- handle: <h>（kind=…）`。
// 行首允许空白（首行前缀之外的续行可能有缩进），冒号后必须有非空内容。
const ASYNC_NOTICE_HANDLE_LINE = /(?:^|\n)[ \t]*-[ \t]*handle:[ \t]*\S/;

// asyncNoticeText 把入参折成"要判的正文串"。
//
// 入参容忍三种正常形态与一切异常形态：
//   · string          —— 直接就是正文（调用方只关心文本时用这个）；
//   · 消息对象        —— 读 `content`（回退 `text`，快照里的消息两种键都在用）；
//   · Map             —— 读 `content` / `text` 两枚键（payload 表同族写法）；
//   · 其它（null / 数字 / 数组 / 布尔 / 函数 …）—— 一律空串，判据安全地返回 false。
//     数组**不**取首元素：误把整份 messages 传进来时，不能拿第一条冒充"这一条"。
export function asyncNoticeText(value) {
  if (typeof value === "string") return value;
  if (value === null || value === undefined) return "";
  if (Array.isArray(value)) return "";
  if (value instanceof Map) return asyncNoticeText(value.get("content") ?? value.get("text"));
  if (typeof value === "object") return asyncNoticeText(value.content ?? value.text);
  return "";
}

// isAsyncCompletionNotice 判定「这一条是应用自动提交的作业完成通知，不是人说的话」。
// 纯函数、不读全局、不抛：任何入参都给出 true / false。
export function isAsyncCompletionNotice(value) {
  const text = asyncNoticeText(value);
  if (text === "") return false;
  const head = text.replace(/^\uFEFF/, "").trimStart();
  const prefixed = ASYNC_NOTICE_PREFIXES.some(prefix => head.startsWith(prefix));
  if (!prefixed) return false;
  return ASYNC_NOTICE_HANDLE_LINE.test(head);
}
