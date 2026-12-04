// composer-encoding.js —— 把 File/Blob 转成桥面要的 base64（**在主线程之外**）。
//
// 存在理由（实测，见 gui/frontend/bench 的 paste-base64）：
//   · 8.5 MB 图片走旧的"读进内存 → 32 KB 一段 String.fromCharCode 拼接 → btoa"，
//     主线程被占住 **341–401 ms**；1.1 MB 也要 48–63 ms。用户看到的就是粘贴完
//     图片、输入框卡住不动（连带 IME 也卡）。
//   · 这段转换是纯数据搬运，没有任何 UI 语义，天然该在 Worker 里做。
//
// 方案（不引入新依赖、不改桥面契约）：
//   1. 首选 Worker：把 ArrayBuffer **转移**（零拷贝）给一个内联 Worker（Blob URL），
//      由它做分块 String.fromCharCode + btoa，回传 base64 字符串。主线程只剩
//      一次 postMessage 与一次回调，阻塞时长 ≈ 0。
//   2. Worker 不可用（旧宿主 / CSP 禁止 blob: / 创建失败）时退回**分片让步**：
//      每片之间让出事件循环（scheduler.yield 或 await 0），保证单次占用不超过
//      一片的转换时间（32 KB ≈ 1 ms 量级），输入框仍然能响应。
//   3. 两条路返回**逐字相同**的 base64（同一份 btoa 输入），调用方不需要知道走的哪条。
//
// 它不碰业务状态：落盘、去重、chip 渲染都在各自模块里。

// CHUNK_BYTES 是一片的字节数：0x8000 与旧实现一致（也是 String.fromCharCode
// 参数个数的安全上限附近），让步版按这个粒度切。
const CHUNK_BYTES = 0x8000;

// WORKER_SOURCE 是内联 Worker 的源码。它只做一件事，因此不需要额外的资源文件
// 与打包步骤（Wails 的分发产物里不会漏带一个远端脚本）。
const WORKER_SOURCE = `
self.onmessage = event => {
  const { id, buffer } = event.data;
  try {
    const bytes = new Uint8Array(buffer);
    const chunk = ${CHUNK_BYTES};
    let binary = "";
    for (let index = 0; index < bytes.length; index += chunk) {
      binary += String.fromCharCode.apply(null, bytes.subarray(index, index + chunk));
    }
    self.postMessage({ id, base64: btoa(binary) });
  } catch (error) {
    self.postMessage({ id, error: String(error && error.message || error) });
  }
};
`;

let worker = null;
let workerBroken = false;
let nextMessageID = 1;
const waiting = new Map();
// lastBlockMs 记录**最近一次转换在主线程上实际占用的时长**（诊断面：它应当接近 0）。
let lastBlockMs = 0;

function ensureWorker() {
  if (worker || workerBroken) return worker;
  if (typeof Worker !== "function" || typeof URL?.createObjectURL !== "function" || typeof Blob !== "function") {
    workerBroken = true;
    return null;
  }
  try {
    const url = URL.createObjectURL(new Blob([WORKER_SOURCE], { type: "text/javascript" }));
    worker = new Worker(url);
    URL.revokeObjectURL(url);
    worker.onmessage = event => {
      const { id, base64, error } = event.data || {};
      const entry = waiting.get(id);
      if (!entry) return;
      waiting.delete(id);
      if (error) entry.reject(new Error(`图片编码失败：${error}`));
      else entry.resolve(String(base64 || ""));
    };
    worker.onerror = () => {
      // Worker 挂了：把在飞的请求放到让步路径上重做，并把后续调用也切过去。
      workerBroken = true;
      const pending = [...waiting.entries()];
      waiting.clear();
      worker = null;
      for (const [, entry] of pending) entry.fallback();
    };
  } catch {
    workerBroken = true;
    worker = null;
  }
  return worker;
}

// yieldToEventLoop 让出一次事件循环（优先 scheduler.yield，退回宏任务）。
async function yieldToEventLoop() {
  const scheduler = globalThis.scheduler;
  if (scheduler && typeof scheduler.yield === "function") {
    await scheduler.yield();
    return;
  }
  await new Promise(resolve => setTimeout(resolve, 0));
}

// base64WithYields 是 Worker 不可用时的退路：每片之间让步，主线程不再长时间被占。
async function base64WithYields(bytes) {
  let binary = "";
  for (let index = 0; index < bytes.length; index += CHUNK_BYTES) {
    const started = performanceNow();
    binary += String.fromCharCode.apply(null, bytes.subarray(index, index + CHUNK_BYTES));
    lastBlockMs = Math.max(lastBlockMs, performanceNow() - started);
    await yieldToEventLoop();
  }
  const started = performanceNow();
  const encoded = btoa(binary);
  lastBlockMs = Math.max(lastBlockMs, performanceNow() - started);
  return encoded;
}

function performanceNow() {
  return globalThis.performance && typeof globalThis.performance.now === "function"
    ? globalThis.performance.now()
    : Date.now();
}

// fileToBase64 把 File/Blob 转成裸 base64（不含 `data:` 前缀——桥面自己认前缀，
// 这里给最原始的形态）。
export async function fileToBase64(file, options = {}) {
  if (!file || typeof file.arrayBuffer !== "function") {
    throw new Error("fileToBase64：需要 File/Blob（拿不到字节）");
  }
  lastBlockMs = 0;
  const started = performanceNow();
  const buffer = await file.arrayBuffer();
  const arrayBufferMs = performanceNow() - started;
  const target = options.worker === false ? null : ensureWorker();
  if (!target) {
    const base64 = await base64WithYields(new Uint8Array(buffer));
    return base64;
  }
  const id = nextMessageID++;
  const base64 = await new Promise((resolve, reject) => {
    waiting.set(id, {
      resolve,
      reject,
      // Worker 中途挂掉时用它把这份数据挪到让步路径上重做（数据还在手里）。
      fallback: () => {
        void base64WithYields(new Uint8Array(buffer)).then(resolve, reject);
      }
    });
    // 转移 ArrayBuffer：字节不再复制一份（8 MB 图的第二份副本就是 8 MB 峰值内存）。
    const postStarted = performanceNow();
    try {
      target.postMessage({ id, buffer }, [buffer]);
    } catch {
      waiting.delete(id);
      void base64WithYields(new Uint8Array(buffer)).then(resolve, reject);
      return;
    }
    lastBlockMs = Math.max(lastBlockMs, performanceNow() - postStarted);
  });
  return base64;
}

// lastMainThreadBlockMs 返回最近一次转换在主线程上的占用时长（诊断/基准用）。
export function lastMainThreadBlockMs() {
  return lastBlockMs;
}

// resetComposerEncoder 供测试或宿主重连时丢弃旧 Worker。
export function resetComposerEncoder() {
  if (worker) {
    try { worker.terminate(); } catch { /* 已退出 */ }
  }
  worker = null;
  workerBroken = false;
  waiting.clear();
}
