// 左侧栏纯函数工具：重名消歧编号（渲染期派生的显示逻辑）。会话置顶/别名不再
// 存 localStorage —— 它们属于会话展示元数据，由后端持久化并随快照
// `session.meta` 下发（见 application/core/session_meta.go）。
//
// 标题截断（原 truncateTitle）已删除：会话条目改成「标题段 + ⋯ 段」后，标题段
// 由 CSS 省略号按栏宽截断，完整标题 + 时间 + token 走共享提示气泡；在数据层把
// 标题砍成固定字数会让同前缀的会话无法区分（真机上有多个「继续完善…」）。
import { isAsyncCompletionNotice } from "./async-notice.js";

export const TITLE_TAILS_KEY = "seelex.session-title-tails";

function defaultStorage() {
  try {
    return window.localStorage;
  } catch {
    return null;
  }
}

// duplicateSuffix 为重名条目生成序号后缀：total <= 1 返回 ""；否则返回
// " (n)"（n 为 1 基出现序号）。用于左侧栏同名会话/同名项目的消歧。
export function duplicateSuffix(index, total) {
  const n = Number(index);
  const count = Number(total);
  if (!Number.isFinite(n) || n < 1 || !Number.isFinite(count) || count <= 1) return "";
  return ` (${n})`;
}

// ── 会话标题尾号存档（键值对：名字 → 尾号）────────────────────
// 同名会话编号按渲染顺序给：第一个不编号，重复的从 2 开始续。每次渲染后
// 把该名当前用到的最大编号（尾号）持久化，跨重启可查"编到第几号"。

export function readTitleTails(storage = defaultStorage()) {
  try {
    const parsed = JSON.parse(storage?.getItem(TITLE_TAILS_KEY) || "{}");
    if (parsed && typeof parsed === "object") {
      return { ...parsed };
    }
  } catch {
    // 损坏数据回退空存档
  }
  return {};
}

export function writeTitleTails(tails, storage = defaultStorage()) {
  try {
    storage?.setItem(TITLE_TAILS_KEY, JSON.stringify(tails));
  } catch {
    // 无存储环境（隐私模式/测试）静默忽略
  }
}

// titleSuffix 按编号生成显示后缀：1 = 不编号，>1 = " (n)"。
export function titleSuffix(number) {
  const n = Number(number);
  if (!Number.isFinite(n) || n <= 1) return "";
  return ` (${n})`;
}

// sessionTitleFromMessages derives a display-only title while the durable title
// is still being committed. Only a real user row participates; injected system
// context never becomes a title.
export function sessionTitleFromMessages(messages = []) {
  for (const message of Array.isArray(messages) ? messages : []) {
    if (message?.role !== "user") continue;
    // 应用自动提交的作业完成通知不配当会话标题（判据唯一在 async-notice.js）：
    // 真人的第一条发言还没出现时，宁愿空着走 sessionDisplayTitle 的兜底词。
    if (isAsyncCompletionNotice(message)) continue;
    const content = String(message?.content || "").trim();
    if (!content) continue;
    const line = content.split(/\r?\n/, 1)[0].trim();
    if (line) return line.slice(0, 120);
  }
  return "";
}

// ── 会话身份展示判据与标题记忆（QA 2026-11-13 二轮 M3）──────────
//
// sessionDisplayTitle 是"会话身份展示面"的无标题判据**唯一份**（AGENTS §8-3）：
// 别名 > 目录行名 > 本地标题记忆 > "未命名会话"。裸 session id 不进任何展示
// 正文，短 id 只属于 tooltip/调试面（2026-11-12 口径）。所有展示点——侧栏
// sessionRow、状态面板「会话」行、删除确认框、工作台认领人——都必须收敛到
// 这一个函数，不得再写第二份 `|| 兜底词`。
export function sessionDisplayTitle(session = {}, cachedTitle = "") {
  const alias = String(session?.meta?.alias || "").trim();
  if (alias) return alias;
  const name = String(session?.name || "").trim();
  if (name) return name;
  const cached = String(cachedTitle || "").trim();
  if (cached) return cached;
  return "未命名会话";
}

// sessionActivityTime 返回侧栏排序用的"最近活动"时间戳（毫秒）。
//
// 唯一判据：先取 updated_at（hub 索引/目录行的最近活动），缺失再退 created_at。
// 无时间（旧行/坏值）记 0——排在最后，但同组内仍由 id 稳定排序，不会因
// Array.sort 的不稳定实现每次刷新换位。
export function sessionActivityTime(session = {}) {
  for (const raw of [session?.updated_at, session?.created_at]) {
    const parsed = Date.parse(String(raw || ""));
    if (Number.isFinite(parsed)) return parsed;
  }
  return 0;
}

// formatRelativeSessionTime 将会话最近活动时间格式化为侧栏右对齐的紧凑相对时间
// （<1m / 12m / 19h / 1d / 2mo / 1y）；无有效时间返回 ""。
export function formatRelativeSessionTime(raw, nowMs = Date.now()) {
  const parsed = typeof raw === "number" ? raw : Date.parse(String(raw || ""));
  if (!Number.isFinite(parsed) || parsed <= 0) return "";
  const diffSec = Math.max(0, Math.floor((nowMs - parsed) / 1000));
  if (diffSec < 60) return "<1m";
  const mins = Math.floor(diffSec / 60);
  if (mins < 60) return `${mins}m`;
  const hours = Math.floor(mins / 60);
  if (hours < 24) return `${hours}h`;
  const days = Math.floor(hours / 24);
  if (days < 30) return `${days}d`;
  if (days < 365) return `${Math.floor(days / 30)}mo`;
  return `${Math.floor(days / 365)}y`;
}

// compareSessionRows 是侧栏组内排序的唯一实现：置顶优先，其次最近活动时间倒序，
// 最后按 id 倒序做确定性 tie-break（不能用标题：标题会随记忆/别名变化）。
export function compareSessionRows(a = {}, b = {}) {
  const pinned = Number(Boolean(b?.meta?.pinned)) - Number(Boolean(a?.meta?.pinned));
  if (pinned !== 0) return pinned;
  const delta = sessionActivityTime(b) - sessionActivityTime(a);
  if (delta !== 0) return delta;
  return String(b?.id || "").localeCompare(String(a?.id || ""));
}

// 标题记忆是**数据通路**，不是第二份判据：hub 运行期索引行标题不回填
// （session.create 传空 title、host.register 等不覆盖），目录行名在本次 hub
// 生命周期内可能一直是空的；而快照 Title 只随宿主隧道发给当前会话。于是
// "切走会话后"目录行名仍为空，侧栏行会回退成"未命名会话"（QA 2026-11-13
// 二轮发现 3）。按 session id 记忆"最近一次已知标题"——来源：目录行名 /
// 当前会话名 / 首条真实用户行，任何来源先到先记——展示时由
// sessionDisplayTitle 统一兜底。
const SESSION_TITLE_MEMORY_LIMIT = 300;
const sessionTitleMemory = new Map();

// rememberSessionTitle 记住一个会话最近一次已知标题；空 id / 空标题不入记忆，
// 有界 FIFO（Map 迭代序 = 插入序，重写已有键不改序，最老条目先出）。
export function rememberSessionTitle(sessionID, title) {
  const id = String(sessionID || "").trim();
  const value = String(title || "").trim();
  if (!id || !value) return;
  sessionTitleMemory.set(id, value);
  if (sessionTitleMemory.size > SESSION_TITLE_MEMORY_LIMIT) {
    sessionTitleMemory.delete(sessionTitleMemory.keys().next().value);
  }
}

// sessionTitleFromMemory 查记忆；未知 id 返回空串（由 sessionDisplayTitle 兜底）。
export function sessionTitleFromMemory(sessionID) {
  return sessionTitleMemory.get(String(sessionID || "").trim()) || "";
}

// rememberSessionFacts 把一次会话目录渲染拿到的全部已知标题喂进记忆：目录行名
// 逐行记，当前会话再记一次渲染期派生的标题（快照名或首条真实用户行）。
export function rememberSessionFacts(sessions = [], currentID = "", currentTitle = "") {
  for (const session of Array.isArray(sessions) ? sessions : []) {
    rememberSessionTitle(session?.id, session?.name);
  }
  rememberSessionTitle(currentID, currentTitle);
}
