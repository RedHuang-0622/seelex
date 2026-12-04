// run-bench.mjs —— 基准台架入口：起静态服务 → 起无头浏览器 → 跑场景 → 落 JSON。
//
// 用法（在仓库根）：
//   node gui/frontend/bench/run-bench.mjs                  # 默认场景
//   node gui/frontend/bench/run-bench.mjs --label before   # 结果文件带标签
//   node gui/frontend/bench/run-bench.mjs --quick          # 冒烟（少帧、少规模）
//
// 输出：gui/frontend/bench/results/<label>-<时间戳>.json（可机器处理，供报告引用）。
import { mkdir, writeFile } from "node:fs/promises";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import { startServer } from "./serve.mjs";
import { launch } from "./cdp.mjs";

const HERE = fileURLToPath(new URL(".", import.meta.url));

function parseArgs(argv) {
  const args = { label: "run", quick: false };
  for (let index = 2; index < argv.length; index += 1) {
    const value = argv[index];
    if (value === "--quick") args.quick = true;
    else if (value === "--label") args.label = argv[++index] || "run";
  }
  return args;
}

const SCENARIOS = quick => ({
  // quick 要跟着场景表一起传下去：台架用它跳过 breakdown/profile 这类重场景。
  quick,
  keystroke: { typed: quick ? 8 : 40 },
  // 四档会话规模：空白/中型/大型/超长上下文（百万字符级）。
  streams: quick
    ? [{ count: 40, frames: 5 }]
    : [
      { count: 40, frames: 30 },
      { count: 140, frames: 30 },
      { count: 420, frames: 30 },
      { count: 1050, frames: 30 },
      { count: 1050, frames: 10, firstChars: 1000000 }
    ],
  preview: { bytes: quick ? 100 * 1024 : 1 << 20 },
  paste: { sizes: quick ? [100 * 1024] : [100 * 1024, 1 << 20, 2 << 20, 8 << 20] }
});

async function main() {
  const args = parseArgs(process.argv);
  const { server, port } = await startServer();
  const browser = await launch();
  const started = Date.now();
  try {
    await browser.session.send("Page.enable");
    await browser.session.send("Runtime.enable");
    await browser.session.send("Page.navigate", { url: `http://127.0.0.1:${port}/bench/bench.html` });
    // 等模块图与真实 index.html 装配完成（台架自己置位 benchReady）。
    const ready = await browser.session.send("Runtime.evaluate", {
      expression: "new Promise(resolve => { const tick = () => globalThis.benchReady ? resolve(true) : setTimeout(tick, 50); tick(); })",
      awaitPromise: true,
      returnByValue: true
    }, 60000);
    if (ready.result?.value !== true) throw new Error("台架页面未就绪");
    const evaluation = await browser.session.send("Runtime.evaluate", {
      expression: `bench.runAll(${JSON.stringify(SCENARIOS(args.quick))})`,
      awaitPromise: true,
      returnByValue: true
    }, 300000);
    if (evaluation.exceptionDetails) {
      throw new Error(`台架执行失败：${evaluation.exceptionDetails.text} ${evaluation.exceptionDetails.exception?.description || ""}`);
    }
    const payload = {
      ...evaluation.result.value,
      label: args.label,
      quick: args.quick,
      wallclockMs: Date.now() - started,
      env: {
        browser: (await browser.session.send("Browser.getVersion")).product,
        platform: process.platform,
        node: process.version
      }
    };
    const dir = join(HERE, "results");
    await mkdir(dir, { recursive: true });
    const stamp = new Date().toISOString().replace(/[:.]/g, "-");
    const file = join(dir, `${args.label}-${stamp}.json`);
    await writeFile(file, `${JSON.stringify(payload, null, 2)}\n`, "utf8");
    process.stdout.write(`${JSON.stringify(summarize(payload), null, 2)}\n`);
    process.stdout.write(`\n结果文件：${file}\n`);
  } finally {
    await browser.close();
    server.close();
  }
}

// summarize 只抽报告要看的那几列（完整数据留在 JSON 文件里）。
function summarize(payload) {
  const rows = [];
  for (const result of payload.results) {
    if (result.scenario === "paste") {
      rows.push({
        scenario: "paste-base64",
        size: `${Math.round(result.bytes / 1024)}KB`,
        legacyMs: result.legacy ? `${result.legacy.totalMs}（主线程阻塞 ${result.legacy.mainThreadBlockMs}）` : "-",
        nextMs: result.next ? `${result.next.totalMs}（主线程阻塞 ${result.next.mainThreadBlockMs}）` : "-"
      });
      continue;
    }
    if (result.scenario === "stream-breakdown") {
      rows.push({
        scenario: `breakdown-${result.messages}`,
        size: `${result.rows} 行`,
        legacyMs: `总 ${result.total.p50} / 模型 ${result.modelMs.p50} / 视图 ${result.viewMs.p50}`,
        nextMs: `布局 ${result.rectPerFrame.p50} 次`
      });
      continue;
    }
    if (result.scenario === "stream") {
      rows.push({
        scenario: `stream-${result.messages}${result.messages === 1050 && result.frames <= 10 ? "-longctx" : ""}`,
        size: `${result.rows} 行 / ${result.domNodes} 节点`,
        legacyMs: `p50 ${result.duration.p50} / p95 ${result.duration.p95} / max ${result.duration.max}`,
        nextMs: `布局 ${result.rectPerFrame.p50} 次 / style ${result.computedPerFrame.p50} 次`
      });
      continue;
    }
    if (result.scenario === "keystroke") {
      rows.push({
        scenario: `keystroke(${result.source})`,
        size: `${result.typed} 次输入`,
        legacyMs: `p50 ${result.duration.p50}ms / p99 ${result.duration.p99}ms`,
        nextMs: `rect ${result.rectPerKeystroke.p50} / cssVar ${result.setPropertyPerKeystroke.p50}`
      });
      continue;
    }
    rows.push({ scenario: result.scenario, size: `${result.bytes}B`, legacyMs: `${result.urlMs.p50}ms`, nextMs: `decoded=${result.decoded}` });
  }
  return { label: payload.label, wallclockMs: payload.wallclockMs, env: payload.env, rows };
}

main().catch(error => {
  process.stderr.write(`基准台架失败：${error?.stack || error}\n`);
  process.exitCode = 1;
});
