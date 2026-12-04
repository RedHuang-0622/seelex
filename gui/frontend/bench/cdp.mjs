// −- cdp.mjs —— 最小 Chrome DevTools Protocol 客户端（零依赖）。
//
// 存在的理由：渲染成本必须在**真实浏览器**（真实布局、真实样式计算、真实合成）
// 里量。仓库里既没有 jsdom 也没有 puppeteer，而 node --test 的假 DOM 只能证明
// "逻辑对不对"，证明不了"用户等多久"——`getBoundingClientRect` 在假 DOM 里是
// 零成本，在真浏览器里才是强制布局。Node 24 自带 WebSocket，因此这里只用标准库。
//
// 用法：launch() → 进程 + ws 端点 → attach() → send("Runtime.evaluate", ...)。
import { spawn } from "node:child_process";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

// CANDIDATES 是允许的浏览器路径（只在这三处找，不遍历磁盘）。
const CANDIDATES = [
  process.env.SEELEX_BENCH_BROWSER,
  `${process.env.ProgramFiles || "C:\\Program Files"}\\Google\\Chrome\\Application\\chrome.exe`,
  `${process.env["ProgramFiles(x86)"] || "C:\\Program Files (x86)"}\\Microsoft\\Edge\\Application\\msedge.exe`,
  `${process.env.ProgramFiles || "C:\\Program Files"}\\Microsoft\\Edge\\Application\\msedge.exe`
];

async function exists(path) {
  if (!path) return false;
  try {
    const { access } = await import("node:fs/promises");
    await access(path);
    return true;
  } catch {
    return false;
  }
}

export async function findBrowser() {
  for (const candidate of CANDIDATES) {
    if (await exists(candidate)) return candidate;
  }
  throw new Error("找不到 Chrome/Edge：请用 SEELEX_BENCH_BROWSER 指定浏览器可执行文件路径");
}

async function waitForEndpoint(port, timeoutMs = 20000) {
  const deadline = Date.now() + timeoutMs;
  let lastError = null;
  while (Date.now() < deadline) {
    try {
      const response = await fetch(`http://127.0.0.1:${port}/json/version`);
      if (response.ok) return await response.json();
    } catch (error) {
      lastError = error;
    }
    await new Promise(resolve => setTimeout(resolve, 100));
  }
  throw new Error(`浏览器调试端点未就绪：${lastError?.message || "timeout"}`);
}

async function pickPageTarget(port) {
  const response = await fetch(`http://127.0.0.1:${port}/json/list`);
  const targets = await response.json();
  const page = targets.find(target => target.type === "page");
  if (!page) throw new Error("浏览器没有 page target");
  return page.webSocketDebuggerUrl;
}

// launch 启动一个**独立 profile** 的无头浏览器（不碰用户的默认 profile 与缓存）。
export async function launch({ headless = true, windowSize = "1440,1000" } = {}) {
  const browser = await findBrowser();
  const profile = mkdtempSync(join(tmpdir(), "seelex-bench-"));
  const port = 9222 + Math.floor(Math.random() * 600);
  const args = [
    headless ? "--headless=new" : "",
    `--remote-debugging-port=${port}`,
    `--user-data-dir=${profile}`,
    `--window-size=${windowSize}`,
    "--no-first-run",
    "--no-default-browser-check",
    "--disable-extensions",
    "--disable-background-networking",
    "--disable-sync",
    "--disable-features=Translate,MediaRouter,OptimizationHints",
    "--hide-scrollbars",
    "about:blank"
  ].filter(Boolean);
  const child = spawn(browser, args, { stdio: ["ignore", "ignore", "pipe"] });
  let stderr = "";
  child.stderr?.on("data", chunk => { stderr += String(chunk); });
  try {
    await waitForEndpoint(port);
  } catch (error) {
    child.kill("SIGKILL");
    throw new Error(`${error.message}\n${stderr.slice(-2000)}`);
  }
  const wsUrl = await pickPageTarget(port);
  const session = await connect(wsUrl);
  return {
    async close() {
      try { session.close(); } catch { /* 已关闭 */ }
      try { child.kill(); } catch { /* 已退出 */ }
      // profile 是本台架自己建的临时目录（不是用户数据），进程退出后再删。
      await new Promise(resolve => setTimeout(resolve, 300));
      try { rmSync(profile, { recursive: true, force: true }); } catch { /* 文件锁未释放时留给人清 */ }
    },
    session
  };
}

export function connect(wsUrl) {
  return new Promise((resolve, reject) => {
    const socket = new WebSocket(wsUrl);
    let nextID = 1;
    const pending = new Map();
    const events = [];
    socket.addEventListener("message", message => {
      const frame = JSON.parse(message.data);
      if (frame.id && pending.has(frame.id)) {
        const { resolve: done, reject: fail } = pending.get(frame.id);
        pending.delete(frame.id);
        if (frame.error) fail(new Error(`${frame.error.message} (${JSON.stringify(frame.error)})`));
        else done(frame.result);
        return;
      }
      events.push(frame);
    });
    socket.addEventListener("error", event => reject(new Error(`WebSocket 错误：${event?.message || "unknown"}`)));
    socket.addEventListener("open", () => {
      resolve({
        events,
        send(method, params = {}, timeoutMs = 120000) {
          const id = nextID++;
          return new Promise((done, fail) => {
            const timer = setTimeout(() => {
              pending.delete(id);
              fail(new Error(`CDP 调用超时：${method}`));
            }, timeoutMs);
            pending.set(id, {
              resolve: value => { clearTimeout(timer); done(value); },
              reject: error => { clearTimeout(timer); fail(error); }
            });
            socket.send(JSON.stringify({ id, method, params }));
          });
        },
        close() { socket.close(); }
      });
    });
  });
}
