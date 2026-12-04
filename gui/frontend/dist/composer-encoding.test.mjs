import test from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { fileToBase64, lastMainThreadBlockMs, resetComposerEncoder } from "./composer-encoding.js";

// 假 File：只要 arrayBuffer()（真实 File 的最小面）。
function fakeFile(bytes) {
  return {
    size: bytes.length,
    async arrayBuffer() {
      return bytes.buffer.slice(bytes.byteOffset, bytes.byteOffset + bytes.byteLength);
    }
  };
}

test("没有 Worker 时走让步路径，结果与 btoa 逐字相同", async () => {
  resetComposerEncoder();
  const bytes = new Uint8Array(70000);
  for (let index = 0; index < bytes.length; index += 1) bytes[index] = index & 0xff;
  const base64 = await fileToBase64(fakeFile(bytes), { worker: false });
  const expected = Buffer.from(bytes).toString("base64");
  assert.equal(base64, expected, "编码结果必须与标准 base64 一致（桥面解码不认第二套）");
  assert.ok(base64.length > 0);
});

test("让步路径确实分片让出：单次主线程占用远小于总时长", async () => {
  resetComposerEncoder();
  const bytes = new Uint8Array(2 << 20); // 2 MiB
  for (let index = 0; index < bytes.length; index += 64) bytes[index] = index & 0xff;
  const started = Date.now();
  await fileToBase64(fakeFile(bytes), { worker: false });
  const total = Date.now() - started;
  // 总时长包含多次 setTimeout(0)（Node 里约 1ms/次，2MiB ≈ 64 片），
  // 但单次占用必须只等于一片的转换量。
  assert.ok(lastMainThreadBlockMs() < total, "单次占用必须小于总时长（说明真的让出了）");
});

test("空内容返回空串而不是抛错（调用方据此给出「图片内容为空」）", async () => {
  resetComposerEncoder();
  const base64 = await fileToBase64(fakeFile(new Uint8Array(0)), { worker: false });
  assert.equal(base64, "");
});

test("拿不到字节时显式失败（不静默返回空）", async () => {
  await assert.rejects(() => fileToBase64({ size: 10 }), /需要 File\/Blob/);
});

test("app.js 的 fileBase64 已改为调用本模块（单一实现）", async () => {
  const app = await readFile(new URL("./app.js", import.meta.url), "utf8");
  assert.match(app, /import \{ fileToBase64 \} from "\.\/composer-encoding\.js"/);
  // 旧的 32KB String.fromCharCode 循环不得留在 app.js 里（第二份实现就是漂移源）
  assert.doesNotMatch(app, /binary \+= String\.fromCharCode\(\.\.\.bytes\.subarray/);
});
