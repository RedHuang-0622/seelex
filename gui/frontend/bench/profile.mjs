// profile.mjs —— 用 CDP 的 CPU profiler 回答"这一帧的时间是谁吃掉的"。
//
// 用法：node gui/frontend/bench/profile.mjs [--count 1050] [--frames 25] [--top 18]
//
// 只跑 `renderConversationModel` 这一段（模型构建），因为它已经是 1050 行会话里
// 占帧耗时一半以上的那一段。输出按**自身耗时**排序的函数表；数字来源是采样
// （默认 100µs 一次），不是插桩，因此不会改变被测代码的行为。
import { startServer } from "./serve.mjs";
import { launch } from "./cdp.mjs";

function parseArgs(argv) {
  const args = { count: 1050, frames: 25, top: 18 };
  for (let index = 2; index < argv.length; index += 1) {
    const key = argv[index];
    const value = Number(argv[++index]);
    if (key === "--count") args.count = value;
    else if (key === "--frames") args.frames = value;
    else if (key === "--top") args.top = value;
  }
  return args;
}

// summarize 把 profile 的 nodes/samples/timeDeltas 折成"函数 → 自身耗时"表。
function summarize(profile, top) {
  const byId = new Map(profile.nodes.map(node => [node.id, node]));
  const self = new Map();
  for (let index = 0; index < profile.samples.length; index += 1) {
    const node = byId.get(profile.samples[index]);
    if (!node) continue;
    const delta = (profile.timeDeltas[index] || 0) / 1000;
    const frame = node.callFrame;
    const name = `${frame.functionName || "(anonymous)"}  ${String(frame.url || "").split("/").pop()}:${frame.lineNumber + 1}`;
    self.set(name, (self.get(name) || 0) + delta);
  }
  const total = [...self.values()].reduce((sum, value) => sum + value, 0);
  return [...self.entries()]
    .sort((left, right) => right[1] - left[1])
    .slice(0, top)
    .map(([name, ms]) => ({ function: name, selfMs: Math.round(ms * 100) / 100, share: `${((ms / total) * 100).toFixed(1)}%` }));
}

async function main() {
  const args = parseArgs(process.argv);
  const { server, port } = await startServer();
  const browser = await launch();
  try {
    await browser.session.send("Page.enable");
    await browser.session.send("Runtime.enable");
    await browser.session.send("Page.navigate", { url: `http://127.0.0.1:${port}/bench/bench.html` });
    await browser.session.send("Runtime.evaluate", {
      expression: "new Promise(resolve => { const tick = () => globalThis.benchReady ? resolve(true) : setTimeout(tick, 50); tick(); })",
      awaitPromise: true,
      returnByValue: true
    }, 60000);
    await browser.session.send("Profiler.enable");
    await browser.session.send("Profiler.setSamplingInterval", { interval: 100 });
    await browser.session.send("Profiler.start");
    const result = await browser.session.send("Runtime.evaluate", {
      expression: `bench.profileModel(${JSON.stringify({ count: args.count, frames: args.frames })})`,
      awaitPromise: true,
      returnByValue: true
    }, 300000);
    const { profile } = await browser.session.send("Profiler.stop");
    process.stdout.write(`${JSON.stringify({ run: result.result.value, top: summarize(profile, args.top) }, null, 2)}\n`);
  } finally {
    await browser.close();
    server.close();
  }
}

main().catch(error => {
  process.stderr.write(`profile 失败：${error?.stack || error}\n`);
  process.exitCode = 1;
});
