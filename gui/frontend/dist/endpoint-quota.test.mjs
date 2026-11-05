// endpoint-quota 面板（D26 / wi-m4-quota-ui）的判据。
//
// 这一组测试钉的是**口径**而不是像素：链路三段各自有没有来源、没有来源的读数是不是
// 老老实实标成「未接线」（不许拿余额折算请求数、不许编造端点 URL）、以及面板没有在
// 前端偷偷新开协议方法（C3：只许用 AccountDetails / AccountBalance 两个现成绑定）。
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

import {
  UNWIRED_FACETS,
  endpointChainRows,
  quotaReadingText,
  renderEndpointQuotaPanel,
} from "./endpoint-quota.js";

const read = name => readFile(new URL(`./${name}`, import.meta.url), "utf8");

const ACCOUNT = { name: "agent-1", role: "agent", provider: "deepseek", model: "deepseek-flash", api_key_set: true };
const DETAILS = {
  name: "agent-1",
  role: "agent",
  provider: "deepseek",
  model: "deepseek-flash",
  base_url: "https://api.deepseek.com",
  reasoning_effort: "",
  api_key_set: true,
};
const BALANCE = {
  name: "agent-1",
  available: true,
  infos: [{ currency: "CNY", total: "110.00", granted: "10.00", topped_up: "100.00" }],
  fetched_at: "2026-11-04T10:30:00",
};

function rowOf(rows, key) {
  return rows.find(row => row.key === key);
}

test("链路三段：模型/端口/额度各带来源，读过端口才叫已接线", () => {
  const before = endpointChainRows({ account: ACCOUNT });
  const model = rowOf(before, "model");
  assert.equal(model.wired, true, "模型来自运行时快照，本来就该是已接线");
  assert.match(model.value, /deepseek \/ deepseek-flash/);
  assert.match(model.note, /runtime\.accounts/);

  const unread = rowOf(before, "endpoint");
  assert.equal(unread.wired, false, "没读过 AccountDetails 就不是已接线");
  assert.match(unread.value, /未读/);
  assert.doesNotMatch(unread.value, /https?:\/\//, "没读过端口时不许凭空写一个端点出来");

  const after = endpointChainRows({ account: ACCOUNT, details: DETAILS });
  const read = rowOf(after, "endpoint");
  assert.equal(read.wired, true);
  assert.equal(read.value, "https://api.deepseek.com");
  assert.match(read.note, /AccountDetails\.base_url/);
});

test("端口：账号档没写就不假装有，读失败摆原话", () => {
  const blank = rowOf(endpointChainRows({ account: ACCOUNT, details: { ...DETAILS, base_url: "" } }), "endpoint");
  assert.equal(blank.wired, false);
  assert.match(blank.value, /没写 base_url/);
  assert.match(blank.note, /运行时按供应商缺省端点解析/);
  assert.doesNotMatch(blank.value, /https?:\/\//);

  const failed = rowOf(endpointChainRows({ account: ACCOUNT, details: { name: "agent-1", error: "宿主未提供账号管理能力" } }), "endpoint");
  assert.equal(failed.wired, false);
  assert.match(failed.value, /读不到：宿主未提供账号管理能力/);
});

test("额度：金额原样 + 快照时刻；不支持的供应商摆原话；没请求过就说没请求", () => {
  const wired = rowOf(endpointChainRows({ account: ACCOUNT, details: DETAILS, entry: { balance: BALANCE } }), "quota");
  assert.equal(wired.wired, true);
  assert.match(wired.value, /可用/);
  assert.match(wired.value, /CNY 110\.00/, "金额必须原样（精度归供应商）");
  assert.match(wired.value, /赠送 10\.00/);
  assert.match(wired.value, /快照 2026-11-04 10:30/);

  const unsupported = rowOf(endpointChainRows({
    account: ACCOUNT,
    details: DETAILS,
    entry: { error: "seelex: 该供应商没有可查询的余额接口（目前支持 DeepSeek 的 /user/balance）" },
  }), "quota");
  assert.equal(unsupported.wired, false, "「查不到」不等于「额度 0」，不许算已接线");
  assert.match(unsupported.value, /查不到：seelex: 该供应商没有可查询的余额接口/);
  assert.doesNotMatch(unsupported.value, /\b0\b(?!\.)/, "不许把查不到显示成 0");

  const idle = rowOf(endpointChainRows({ account: ACCOUNT, details: DETAILS }), "quota");
  assert.equal(idle.wired, false);
  assert.equal(idle.value, "未请求");
});

test("quotaReadingText：空读数给空串（调用方决定显示什么），有读数才补快照时刻", () => {
  assert.equal(quotaReadingText(null), "");
  assert.equal(quotaReadingText({}), "");
  assert.match(quotaReadingText({ balance: { ...BALANCE, fetched_at: "" } }), /^可用 · CNY 110\.00（赠送 10\.00 \/ 充值 100\.00）$/);
});

test("未接线清单：每条都写清为什么没有，并且逐条出现在面板里", () => {
  assert.ok(UNWIRED_FACETS.length >= 3, "缺口清单不能空着交差");
  for (const facet of UNWIRED_FACETS) {
    assert.ok(facet.key && facet.label, "每条缺口要有 key 与 label");
    assert.ok(facet.reason && facet.reason.length > 8, `${facet.key} 必须写清为什么没有来源`);
  }
  const html = renderEndpointQuotaPanel({ accounts: [ACCOUNT], details: new Map([["agent-1", DETAILS]]) });
  assert.match(html, /未接线/);
  for (const facet of UNWIRED_FACETS) {
    assert.match(html, new RegExp(`data-endpoint-facet="${facet.key}"`), `${facet.key} 必须在面板里露出来`);
  }
  assert.match(html, /请求数/, "请求数没有来源这件事要说给用户看");
});

test("面板：一条账号一张卡、两枚动作按钮；没有账号时不摆空壳卡片", () => {
  const html = renderEndpointQuotaPanel({ accounts: [ACCOUNT], details: new Map([["agent-1", DETAILS]]), readings: new Map([["agent-1", { balance: BALANCE }]]), current: "agent-1" });
  assert.match(html, /data-endpoint-card="agent-1"/);
  assert.match(html, /（当前账号）/);
  assert.match(html, /data-endpoint-read="agent-1"/);
  assert.match(html, /data-endpoint-quota="agent-1"/);
  assert.match(html, /已接线/);

  const empty = renderEndpointQuotaPanel({ accounts: [] });
  assert.doesNotMatch(empty, /endpoint-quota-card/, "没有账号就不许画卡片");
  assert.match(empty, /还没有账号/);
});

test("C3 护栏：面板只用 AccountDetails / AccountBalance，前端没有新协议方法", async () => {
  const app = await read("app.js");
  const block = app.match(/async function handleEndpointQuotaClick\(event\)[\s\S]*?\n}/);
  assert.ok(block, "找不到 handleEndpointQuotaClick");
  assert.doesNotMatch(block[0], /invoke\(/, "事件处理函数里不许直接 invoke（拉数各走 readEndpoint / queryAccountBalance）");

  const reader = app.match(/async function readEndpoint\(name\)[\s\S]*?\n}/);
  assert.ok(reader, "找不到 readEndpoint");
  const invoked = [...reader[0].matchAll(/invoke\("([^"]+)"/g)].map(match => match[1]);
  assert.deepEqual(invoked, ["AccountDetails"], "读装配端口只能走现成的 AccountDetails");

  const quotaHandler = app.match(/async function queryAccountBalance\(name\)[\s\S]*?\n}/);
  assert.ok(quotaHandler, "找不到 queryAccountBalance");
  assert.match(quotaHandler[0], /invoke\("AccountBalance", name\)/, "请求额度只能走现成的 AccountBalance");
  assert.match(quotaHandler[0], /renderEndpointQuota\(\)/, "请求完要重画端口面板");
});

test("面板落点：index.html 有面板容器，app.js 把它登记进 elements 且与账户栏同源重画", async () => {
  const [html, app] = await Promise.all([read("index.html"), read("app.js")]);
  for (const id of ["endpoint-quota-section", "endpoint-quota-view", "endpoint-quota-count"]) {
    assert.match(html, new RegExp(`id="${id}"`), `index.html 缺 #${id}`);
  }
  assert.match(
    html,
    /id="endpoint-quota-section"[^>]*class="[^"]*hidden|class="[^"]*hidden[^"]*"[^>]*id="endpoint-quota-section"/,
    "端口的开发诊断读数不得默认占据「状态」页；账户区保持紧凑",
  );
  assert.match(app, /"endpoint-quota-view", "endpoint-quota-count"/, "两个 id 必须登记进 elements 注册表");
  assert.match(app, /renderEndpointQuotaPanel\(\{/, "面板必须由渲染件出 HTML，app.js 不自己拼");
  const accounts = app.match(/function renderAccounts\(runtime\)[\s\S]*?\n}/);
  assert.ok(accounts, "找不到 renderAccounts");
  assert.match(accounts[0], /renderEndpointQuota\(\)/, "账户栏一刷新，端口面板要跟着重画");
});
