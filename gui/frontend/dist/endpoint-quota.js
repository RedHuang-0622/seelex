// endpoint-quota.js — 「装配端口 · 请求额度」面板的纯判据 + 渲染件（D26 / wi-m4-quota-ui）。
//
// D26 的链路是 **模型 → 端口 → 额度**：账号添加时装配端口（endpoint），点一下端口返回
// 剩余额度。这个文件只做两件事：
//   1. 把这条链路的每一段**标清来源**——哪一段今天真有端口数据，哪一段还没有；
//   2. 把面板 HTML 渲染出来（app.js 只负责拉数 + innerHTML + 事件委托）。
//
// 数据来源**只有现成端口**（C3：不许新建协议方法）：
//   · 模型 / 供应商 / 角色 …… 运行时快照 `runtime.accounts`（`AccountInfo`）
//   · 装配端口（base_url）…… `Bridge.AccountDetails(name)` → `dto.AccountDetails.base_url`
//   · 请求额度 ……………… `Bridge.AccountBalance(name)` → `dto.AccountBalance`
//
// **没有来源的东西一律标「未接线」，不拿近似值充数**：额度读数是金额（币种/总额/赠送/
// 充值），端口里没有请求数或 token 余量；余额查询目前只有 DeepSeek 有公开接口
// （`backend/engine/account/balance.go` 的 `ErrBalanceUnsupported`），别的供应商返回的
// 是那句可展示的原话，不是"额度 0"。这些口径写在 UNWIRED_FACETS 里，渲染件把它们逐条
// 摆出来——面板宁可少一格，也不摆假数据。
import { escapeHtml } from "./components.js";
import { balanceReadingText } from "./account-admin.js";

// ENDPOINT_QUOTA_CSS 面板样式：按既有约定由 app.js 首次渲染时注入一份 <style>，
// **不抄进 styles.css**（抄一份就是两处色值，改一处漏一处）。
export const ENDPOINT_QUOTA_CSS = `
.endpoint-quota-view { display: flex; flex-direction: column; gap: 10px; padding: 4px 0 8px; }
.endpoint-quota-empty { font-size: 12px; line-height: 1.5; }
.endpoint-quota-card { display: flex; flex-direction: column; gap: 6px; padding: 8px 10px; border: 1px solid var(--border, #d0d7de); background: var(--surface-2, transparent); }
.endpoint-quota-head { display: flex; align-items: baseline; justify-content: space-between; gap: 8px; font-size: 12px; }
.endpoint-quota-name { font-weight: 650; color: var(--text-strong, #1f2328); }
.endpoint-quota-role { font-size: 11px; color: var(--faint, #6b7280); }
.endpoint-quota-row { display: grid; grid-template-columns: 68px minmax(0, 1fr) auto; align-items: baseline; gap: 8px; font-size: 12px; }
.endpoint-quota-label { color: var(--faint, #6b7280); }
.endpoint-quota-value { color: var(--text-strong, #1f2328); overflow-wrap: anywhere; }
.endpoint-quota-value.is-unwired { color: var(--faint, #6b7280); font-style: italic; }
.endpoint-quota-state { font-size: 10px; letter-spacing: .04em; padding: 1px 5px; border: 1px solid currentColor; color: var(--faint, #6b7280); }
.endpoint-quota-state.is-wired { color: var(--ok, #10b981); }
.endpoint-quota-note { font-size: 11px; color: var(--faint, #6b7280); line-height: 1.45; }
.endpoint-quota-actions { display: flex; align-items: center; gap: 14px; }
.endpoint-quota-unwired { display: flex; flex-direction: column; gap: 5px; }
.endpoint-quota-unwired-title { font-size: 12px; font-weight: 650; color: var(--text-strong, #1f2328); }
.endpoint-quota-facet { font-size: 11px; color: var(--faint, #6b7280); line-height: 1.45; }
.endpoint-quota-facet strong { color: var(--text-strong, #1f2328); font-weight: 600; }
.endpoint-quota-foot { font-size: 11px; color: var(--faint, #6b7280); line-height: 1.45; }
`;

// UNWIRED_FACETS 是 D26 这条链路上**今天没有端口来源**的读数。
//
// 每条都必须写清"为什么没有"：面板上摆的是缺口本身，不是缺口的近似替代品。
export const UNWIRED_FACETS = [
  {
    key: "request-quota",
    label: "剩余请求数 / 调用配额",
    reason: "额度端口只回金额（币种 · 总额 · 赠送 · 充值），契约里没有请求计数，不能拿余额折算",
  },
  {
    key: "token-quota",
    label: "剩余 token 配额",
    reason: "同上：没有 token 余量字段，用字符数或价格倒推都是另造一份事实",
  },
  {
    key: "endpoint-probe",
    label: "端口连通性 / 延迟",
    reason: "没有独立探测端口；只能从「请求额度」失败的原话反推端口不可达",
  },
  {
    key: "model-registry",
    label: "模型级端口注册表",
    reason: "端点是账号条目上的 base_url 字段；没有「只登记模型 → 端口」而不建账号的面",
  },
  {
    key: "provider-rollup",
    label: "按供应商汇总额度",
    reason: "AccountBalance 按账号名一个个查，没有供应商聚合动作",
  },
];

// quotaReadingText 把一次「请求额度」的结果翻成一句读数。
//
// 文案主体复用 account-admin.js 的 balanceReadingText（行模型与角色卡共用一份口径），
// 这里只补 D26 要求的那一格：**这是一次请求的快照**，要么说清时刻，要么别让人当成实时值。
export function quotaReadingText(entry) {
  const base = balanceReadingText(entry);
  if (!base) return "";
  const at = formatFetchedAt(entry?.balance?.fetched_at);
  return at ? `${base} · 快照 ${at}` : base;
}

// formatFetchedAt 只保留到分钟：额度是慢变量，秒级精度会让"刚查过"和"查过"看起来不同。
function formatFetchedAt(value) {
  const raw = text(value);
  if (!raw) return "";
  const parsed = new Date(raw);
  if (Number.isNaN(parsed.getTime())) return "";
  const pad = number => String(number).padStart(2, "0");
  return `${parsed.getFullYear()}-${pad(parsed.getMonth() + 1)}-${pad(parsed.getDate())}`
    + ` ${pad(parsed.getHours())}:${pad(parsed.getMinutes())}`;
}

// endpointChainRows 给出「模型 → 端口 → 额度」三段各自的值、来源与接线状态。
//
// 入参：
//   · account …… 运行时快照里的账户行（`AccountInfo`）
//   · details …… 这一条 AccountDetails 读数（没读过 = null；读失败 = `{ error }`）
//   · entry …… 这一条的额度读数（`{ balance }` / `{ error }`；没请求过 = null）
export function endpointChainRows({ account = null, details = null, entry = null } = {}) {
  const provider = text(details?.provider) || text(account?.provider);
  const model = text(details?.model) || text(account?.model);
  const baseUrl = text(details?.base_url);
  const readError = text(details?.error);
  const read = Boolean(details) && !readError;

  const endpointValue = readError
    ? `读不到：${readError}`
    : read
      ? (baseUrl || "账号档条目没写 base_url")
      : "未读（点「读端口」）";
  const endpointNotes = [];
  if (readError) endpointNotes.push("来源：AccountDetails；这一条读失败，端口值本身未知");
  else if (!read) endpointNotes.push("来源：AccountDetails.base_url（账号档条目字段），点一次读一次");
  else if (baseUrl) endpointNotes.push("来源：AccountDetails.base_url（账号档条目字段）");
  else endpointNotes.push("空 = 账号档条目没写端口：运行时按供应商缺省端点解析，本层读不到解析结果");

  const quotaValue = quotaReadingText(entry);
  const balance = entry?.balance;
  const quotaNotes = [];
  if (balance) {
    quotaNotes.push("来源：AccountBalance（向该账号端口发一次余额请求）");
    if (balance.available === false) quotaNotes.push("供应商自报不可用：额度耗尽时 402 之前的唯一信号");
  } else if (entry?.error) {
    quotaNotes.push("端口回了这句原话：不支持的供应商不是「额度 0」，是「查不到」");
  } else {
    quotaNotes.push("来源：AccountBalance，点一次请求一次（余额是请求当下的快照，不进快照缓存）");
  }

  return [
    {
      key: "model",
      label: "模型",
      value: model ? `${provider ? `${provider} / ` : ""}${model}` : "快照没报模型",
      wired: Boolean(model),
      state: model ? "已接线" : "未接线",
      note: model ? "来源：运行时快照（runtime.accounts）" : "运行时快照里这一条没有模型字段",
    },
    {
      key: "endpoint",
      label: "装配端口",
      value: endpointValue,
      wired: read && Boolean(baseUrl),
      state: read && baseUrl ? "已接线" : "未接线",
      note: endpointNotes.join("；"),
    },
    {
      key: "quota",
      label: "请求额度",
      value: quotaValue || "未请求",
      wired: Boolean(balance),
      state: balance ? "已接线" : "未接线",
      note: quotaNotes.join("；"),
    },
  ];
}

// renderEndpointQuotaPanel 渲染整块面板：一条账户一张卡（模型 → 端口 → 额度三段），
// 末尾列出**未接线**的读数。
//
// 无账户时不留空壳卡片，直接说清"端口要靠账号装配"。
export function renderEndpointQuotaPanel({ accounts = [], details = null, readings = null, current = "" } = {}) {
  const list = Array.isArray(accounts) ? accounts : [];
  const detailOf = name => (details instanceof Map ? details.get(name) : details?.[name]) || null;
  const readingOf = name => (readings instanceof Map ? readings.get(name) : readings?.[name]) || null;
  if (!list.length) {
    return `<div class="endpoint-quota-empty muted">还没有账号：端点是账号条目上的字段（模型 + base_url + 密钥），
      先在「设置 → 角色设置 → 账户」里添加一条账号，这条链路才装配得起来。</div>`;
  }
  const cards = list.map(account => {
    const name = text(account?.name);
    const rows = endpointChainRows({ account, details: detailOf(name), entry: readingOf(name) });
    const active = name && name === text(current);
    const rowHTML = rows.map(row => `<div class="endpoint-quota-row" data-endpoint-row="${escapeHtml(row.key)}">
        <span class="endpoint-quota-label">${escapeHtml(row.label)}</span>
        <span class="endpoint-quota-value${row.wired ? "" : " is-unwired"}">${escapeHtml(row.value)}</span>
        <span class="endpoint-quota-state${row.wired ? " is-wired" : ""}">${escapeHtml(row.state)}</span>
      </div>
      <div class="endpoint-quota-note">${escapeHtml(row.note)}</div>`).join("");
    return `<article class="endpoint-quota-card${active ? " is-active" : ""}" data-endpoint-card="${escapeHtml(name)}">
      <div class="endpoint-quota-head">
        <span class="endpoint-quota-name">${escapeHtml(name)}${active ? "（当前账号）" : ""}</span>
        <span class="endpoint-quota-role">${escapeHtml(text(account?.role) || "角色未标注")}${account?.api_key_set === false ? " · 未配置密钥" : ""}${account?.fallback ? " · 内置兜底" : ""}</span>
      </div>
      ${rowHTML}
      <div class="endpoint-quota-actions">
        <button type="button" class="text-button" data-endpoint-read="${escapeHtml(name)}">读端口</button>
        <button type="button" class="text-button" data-endpoint-quota="${escapeHtml(name)}">请求额度</button>
      </div>
    </article>`;
  }).join("");
  const facets = UNWIRED_FACETS.map(facet => `<div class="endpoint-quota-facet" data-endpoint-facet="${escapeHtml(facet.key)}">
      <strong>${escapeHtml(facet.label)}</strong> · 未接线：${escapeHtml(facet.reason)}
    </div>`).join("");
  return `<div class="endpoint-quota-view">${cards}
    <div class="endpoint-quota-unwired">
      <div class="endpoint-quota-unwired-title">未接线（端口里还没有这些读数）</div>
      ${facets}
    </div>
    <div class="endpoint-quota-foot">链路 = 模型 → 端口 → 额度。端口与额度都取自现成端口（AccountDetails / AccountBalance），本面板不新增协议方法。</div>
  </div>`;
}

function text(value) {
  return value === null || value === undefined ? "" : String(value).trim();
}
