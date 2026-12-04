import test from "node:test";
import assert from "node:assert/strict";
import { COMPOSER_MAX_HEIGHT, createComposerMetrics } from "./composer-metrics.js";

// 假 textarea：`scrollHeight` 由内容长度推导（每 20 字符一行、行高 18px）。
// 关键点是它是一个**纯读**：用例据此数"每次 sync 读了几次布局"。
function makePrompt({ lineHeight = 18, charsPerLine = 20, padding = 12 } = {}) {
  const prompt = {
    value: "",
    style: {},
    styleWrites: 0
  };
  Object.defineProperty(prompt, "scrollHeight", {
    get() {
      // 与真实 textarea 相近：高度是"内容高 / 当前盒高"里的较大者，所以删字后
      // 不先把 height 松开就量不出变矮。
      const lines = Math.max(1, Math.ceil(prompt.value.length / charsPerLine));
      const content = lines * lineHeight + padding;
      const box = Number.parseFloat(prompt.style.height || "0") || 0;
      return Math.max(content, box);
    }
  });
  return prompt;
}

test("值不变时不重复写 height，也不重复写 --composer-h", () => {
  const prompt = makePrompt();
  const writes = [];
  const root = { style: { setProperty: (name, value) => writes.push([name, value]) } };
  const composer = { offsetHeight: 96 };
  const metrics = createComposerMetrics({ prompt, composer, root });
  prompt.value = "请帮我核对这段代码的边界条件";
  metrics.sync();
  const heightWrites = prompt.style.height;
  const varWrites = writes.length;
  // 再同步三次（同样的正文与高度）：一格都不该动。
  metrics.sync();
  metrics.sync();
  metrics.sync();
  assert.equal(prompt.style.height, heightWrites);
  assert.equal(writes.length, varWrites, "输入框高度没变时不得重写 --composer-h");
  assert.equal(prompt.style.height, `${Math.min(prompt.scrollHeight, COMPOSER_MAX_HEIGHT)}px`);
});

test("正文变长只加一次布局读，不先松开高度", () => {
  const prompt = makePrompt();
  const root = { style: { setProperty() {} } };
  const metrics = createComposerMetrics({ prompt, composer: { offsetHeight: 96 }, root });
  prompt.value = "第一行";
  metrics.sync();
  const before = metrics.stats();
  prompt.value = "第一行再长一点";
  metrics.sync();
  const after = metrics.stats();
  assert.equal(after.writes - before.writes, 0, "变长不需要先写 auto 再量");
  assert.equal(after.reads - before.reads, 2, "一次 sync = 输入框一次 + composer 一次");
});

test("正文变短时必须先松开高度再量（删字后要能缩回去）", () => {
  const prompt = makePrompt();
  const root = { style: { setProperty() {} } };
  const metrics = createComposerMetrics({ prompt, composer: { offsetHeight: 96 }, root });
  prompt.value = "字".repeat(200);
  metrics.sync();
  const tall = Number.parseFloat(prompt.style.height);
  const before = metrics.stats();
  prompt.value = "字".repeat(20);
  metrics.sync();
  const after = metrics.stats();
  assert.ok(after.writes - before.writes >= 1, "缩高必须经过 auto 重置");
  assert.ok(Number.parseFloat(prompt.style.height) < tall, "删字后高度必须变矮");
});

test("高度封顶在 COMPOSER_MAX_HEIGHT，超过就内部滚动", () => {
  const prompt = makePrompt();
  const root = { style: { setProperty() {} } };
  const metrics = createComposerMetrics({ prompt, composer: { offsetHeight: 300 }, root });
  prompt.value = "字".repeat(4000);
  metrics.sync();
  assert.equal(prompt.style.height, `${COMPOSER_MAX_HEIGHT}px`);
});

test("composer 高度变化才写 --composer-h；没有 composer 时一次都不写", () => {
  const prompt = makePrompt();
  const writes = [];
  const root = { style: { setProperty: (name, value) => writes.push([name, value]) } };
  const composer = { offsetHeight: 96 };
  const metrics = createComposerMetrics({ prompt, composer, root });
  prompt.value = "一";
  metrics.sync();
  assert.deepEqual(writes, [["--composer-h", "96px"]]);
  composer.offsetHeight = 132; // 挂了一张附件 chip
  metrics.sync();
  assert.deepEqual(writes, [["--composer-h", "96px"], ["--composer-h", "132px"]]);

  const noComposerWrites = [];
  const metrics2 = createComposerMetrics({
    prompt: makePrompt(),
    composer: null,
    root: { style: { setProperty: (...args) => noComposerWrites.push(args) } }
  });
  metrics2.sync();
  assert.deepEqual(noComposerWrites, [], "没有 composer 时不得写 --composer-h");
});
