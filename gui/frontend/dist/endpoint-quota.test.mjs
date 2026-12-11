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

test("面板宿主已退场（R9 删除旧状态子页）：DOM / elements / 接线零引用", async () => {
  // 面板的读数判据仍由 endpoint-quota.js 承载（上面各条），但**宿主**随旧状态子页删除：
  // 留一处登记或一次重画调用，就等于在页面体系之外又长回第二个状态面。
  const [html, app] = await Promise.all([read("index.html"), read("app.js")]);
  for (const id of ["endpoint-quota-section", "endpoint-quota-view", "endpoint-quota-count"]) {
    assert.equal(html.includes(`id="${id}"`), false, `index.html 不得再有 #${id}`);
  }
  assert.equal(app.includes('elements["endpoint-quota-view"]'), false, "app.js 不得再登记端口面板宿主");
  assert.equal(app.includes("renderEndpointQuota("), false, "app.js 不得再重画端口面板");
  assert.equal(app.includes("renderEndpointQuotaPanel("), false, "app.js 不得再拼装端口面板 HTML");
  assert.equal(app.includes("queryAccountBalance"), false, "逐账号余额查询接线已随面板删除");
});
