// identicon.js — 稳定身份几何头像（Agent / Human / Project / Runtime 共用一套算法）。
//
// 生态位：被 gui/frontend/dist/team-board-view.js（成员面板与详情页）调用；纯函数、零 DOM、
// 零依赖副作用，可以在 node 里直接跑用例。**不请求任何外部头像服务**，也不读 Session ID。
//
// 为什么是同步的 SHA-256 而不是 WebCrypto：渲染件是 `innerHTML = 字符串` 的同步拼装
// （app.js 一帧一次），`crypto.subtle.digest` 是 Promise —— 接进来就得把整条渲染链改成
// async，为一个头像引入异步边界不划算。这里的实现与 WebCrypto 的 SHA-256 逐位等价
// （identicon.test.mjs 用 node:crypto 做交叉校验，避免"自己算自己"的假绿）。
//
// 算法（与任务书一致）：
//   seed   = SHA256(`${namespace}:${entityID}`)
//   digest 的字节按固定偏移分别取：网格位、形状、旋转、主色索引、底片色索引
//   网格   = 5×5 中心对称（只决断左半 3 列 × 5 行 = 15 位，右半镜像）
//   形状   = Square / Circle / Diamond / Triangle / RoundedRect 之一
// 全部取自 digest，**没有任何随机数**：同一 (namespace, id) 永远同一图案，刷新不变。
//
// 颜色只引 styles.css 的身份色族 token（--role-0..5），因此深浅主题由 token 映射完成，
// 这里不写第二套色值。

import { escapeHtml } from "./components.js";

const K = new Uint32Array([
  0x428a2f98, 0x71374491, 0xb5c0fbcf, 0xe9b5dba5, 0x3956c25b, 0x59f111f1, 0x923f82a4, 0xab1c5ed5,
  0xd807aa98, 0x12835b01, 0x243185be, 0x550c7dc3, 0x72be5d74, 0x80deb1fe, 0x9bdc06a7, 0xc19bf174,
  0xe49b69c1, 0xefbe4786, 0x0fc19dc6, 0x240ca1cc, 0x2de92c6f, 0x4a7484aa, 0x5cb0a9dc, 0x76f988da,
  0x983e5152, 0xa831c66d, 0xb00327c8, 0xbf597fc7, 0xc6e00bf3, 0xd5a79147, 0x06ca6351, 0x14292967,
  0x27b70a85, 0x2e1b2138, 0x4d2c6dfc, 0x53380d13, 0x650a7354, 0x766a0abb, 0x81c2c92e, 0x92722c85,
  0xa2bfe8a1, 0xa81a664b, 0xc24b8b70, 0xc76c51a3, 0xd192e819, 0xd6990624, 0xf40e3585, 0x106aa070,
  0x19a4c116, 0x1e376c08, 0x2748774c, 0x34b0bcb5, 0x391c0cb3, 0x4ed8aa4a, 0x5b9cca4f, 0x682e6ff3,
  0x748f82ee, 0x78a5636f, 0x84c87814, 0x8cc70208, 0x90befffa, 0xa4506ceb, 0xbef9a3f7, 0xc67178f2,
]);

const rotr = (value, bits) => ((value >>> bits) | (value << (32 - bits))) >>> 0;

// sha256Hex 返回小写十六进制摘要（64 字符）。
export function sha256Hex(input) {
  const data = new TextEncoder().encode(String(input ?? ""));
  const length = data.length;
  // 补位：0x80 + 若干 0 + 8 字节长度，整体对齐到 64 字节块。
  const padded = new Uint8Array((((length + 8) >>> 6) + 1) * 64);
  padded.set(data);
  padded[length] = 0x80;
  const view = new DataView(padded.buffer);
  const bitLength = length * 8;
  view.setUint32(padded.length - 8, Math.floor(bitLength / 0x100000000), false);
  view.setUint32(padded.length - 4, bitLength >>> 0, false);

  const state = new Uint32Array([
    0x6a09e667, 0xbb67ae85, 0x3c6ef372, 0xa54ff53a, 0x510e527f, 0x9b05688c, 0x1f83d9ab, 0x5be0cd19,
  ]);
  const schedule = new Uint32Array(64);
  for (let offset = 0; offset < padded.length; offset += 64) {
    for (let index = 0; index < 16; index += 1) schedule[index] = view.getUint32(offset + index * 4, false);
    for (let index = 16; index < 64; index += 1) {
      const s0 = rotr(schedule[index - 15], 7) ^ rotr(schedule[index - 15], 18) ^ (schedule[index - 15] >>> 3);
      const s1 = rotr(schedule[index - 2], 17) ^ rotr(schedule[index - 2], 19) ^ (schedule[index - 2] >>> 10);
      schedule[index] = (schedule[index - 16] + s0 + schedule[index - 7] + s1) >>> 0;
    }
    let a = state[0], b = state[1], c = state[2], d = state[3];
    let e = state[4], f = state[5], g = state[6], h = state[7];
    for (let index = 0; index < 64; index += 1) {
      const sum1 = rotr(e, 6) ^ rotr(e, 11) ^ rotr(e, 25);
      const choice = (e & f) ^ (~e & g);
      const temp1 = (h + sum1 + choice + K[index] + schedule[index]) >>> 0;
      const sum0 = rotr(a, 2) ^ rotr(a, 13) ^ rotr(a, 22);
      const majority = (a & b) ^ (a & c) ^ (b & c);
      const temp2 = (sum0 + majority) >>> 0;
      h = g; g = f; f = e; e = (d + temp1) >>> 0;
      d = c; c = b; b = a; a = (temp1 + temp2) >>> 0;
    }
    state[0] = (state[0] + a) >>> 0; state[1] = (state[1] + b) >>> 0;
    state[2] = (state[2] + c) >>> 0; state[3] = (state[3] + d) >>> 0;
    state[4] = (state[4] + e) >>> 0; state[5] = (state[5] + f) >>> 0;
    state[6] = (state[6] + g) >>> 0; state[7] = (state[7] + h) >>> 0;
  }
  let hex = "";
  for (const word of state) hex += word.toString(16).padStart(8, "0");
  return hex;
}

// 身份命名空间：同一 ID 在不同命名空间下必须得到不同图案（seed 里带前缀）。
export const IDENTICON_NAMESPACES = Object.freeze(["agent", "user", "project", "runtime"]);

// GRID 是网格边长：5×5 中心对称（列 3/4 由列 1/0 镜像得来）。
export const IDENTICON_GRID = 5;
// ROLE_SLOT_COUNT 与 styles.css 的 --role-0..5 同源；两处数量不一致就是漂移。
export const ROLE_SLOT_COUNT = 6;
export const IDENTICON_SHAPES = Object.freeze(["square", "circle", "diamond", "triangle", "roundrect"]);

// 与 :root 的 --role-N 同色的字面兜底：脱离 app shell（静态预览、导出图）也能渲染。
const ROLE_FALLBACK = Object.freeze({
  0: "#5b6b8c", 1: "#8a5f7a", 2: "#3f7378", 3: "#6b7539", 4: "#5a5fa0", 5: "#6b6a66",
});

const CONTROL_CHARS = /[\u0000-\u001f\u007f]/;

function requireText(value, label, maxLength) {
  const text = typeof value === "string" ? value.trim() : "";
  if (!text) throw new TypeError(`identicon: ${label} 不能为空`);
  if (text.length > maxLength) throw new TypeError(`identicon: ${label} 超过 ${maxLength} 字符`);
  if (CONTROL_CHARS.test(text)) throw new TypeError(`identicon: ${label} 含控制字符`);
  return text;
}

// normalizeSize 把尺寸夹到 [8, 256] 的整数：调用方写错不该产生 0 宽或天量画布。
export function normalizeSize(size) {
  const value = Math.round(Number(size));
  if (!Number.isFinite(value)) return 32;
  return Math.min(256, Math.max(8, value));
}

// identiconSeed 是唯一拼 seed 的地方（namespace + ":" + entityID）。
export function identiconSeed(namespace, entityID) {
  const space = requireText(namespace, "namespace", 32).toLowerCase();
  if (!/^[a-z][a-z0-9_-]*$/.test(space)) throw new TypeError(`identicon: namespace 只允许 [a-z0-9_-]：${space}`);
  const id = requireText(entityID, "entityID", 200);
  return `${space}:${id}`;
}

// identiconDigest 返回 32 字节摘要（Uint8Array）。
export function identiconDigest(namespace, entityID) {
  const hex = sha256Hex(identiconSeed(namespace, entityID));
  const bytes = new Uint8Array(32);
  for (let index = 0; index < 32; index += 1) bytes[index] = Number.parseInt(hex.slice(index * 2, index * 2 + 2), 16);
  return bytes;
}

const bitAt = (digest, index) => (digest[index >> 3] >> (index & 7)) & 1;

// identiconModel 把 digest 折成可渲染的形状描述。纯数据，便于用例断言。
//
// 退化保护（确定性，不用随机数）：
//   · 启用格 < 4 → 用 digest 的位补中心列，仍不足就点亮正中心；
//   · 启用格 > 21 → 清掉四角，避免读成"一整块实心方块"。
export function identiconModel(namespace, entityID) {
  const digest = identiconDigest(namespace, entityID);
  const cells = Array.from({ length: IDENTICON_GRID }, () => Array(IDENTICON_GRID).fill(false));
  let enabled = 0;
  for (let row = 0; row < IDENTICON_GRID; row += 1) {
    for (let column = 0; column < 3; column += 1) {
      const on = bitAt(digest, row * 3 + column) === 1;
      cells[row][column] = on;
      cells[row][IDENTICON_GRID - 1 - column] = on;
    }
  }
  const count = () => cells.reduce((total, row) => total + row.filter(Boolean).length, 0);
  enabled = count();
  if (enabled < 4) {
    for (let row = 0; row < IDENTICON_GRID; row += 1) {
      if (bitAt(digest, 15 + (row % 8)) === 1) cells[row][2] = true;
    }
    if (count() < 4) cells[2][2] = true;
    enabled = count();
  }
  if (enabled > 21) {
    for (const [row, column] of [[0, 0], [0, IDENTICON_GRID - 1], [IDENTICON_GRID - 1, 0], [IDENTICON_GRID - 1, IDENTICON_GRID - 1]]) {
      cells[row][column] = false;
    }
  }
  return {
    namespace: identiconSeed(namespace, entityID).split(":")[0],
    id: requireText(entityID, "entityID", 200),
    cells,
    shape: IDENTICON_SHAPES[digest[16] % IDENTICON_SHAPES.length],
    rotation: digest[17] % 4,
    roleSlot: digest[18] % ROLE_SLOT_COUNT,
    plateSlot: digest[19] % ROLE_SLOT_COUNT,
    digest,
  };
}

// shapePath 返回一个格（1×1，原点左上）里的形状路径；rotation 只对三角形起作用
// （其余四种形状在 90° 整数倍下自重合，转动它们只会让图案看起来"没对齐"）。
function shapePath(shape, x, y, rotation) {
  const n = (value) => Math.round(value * 100) / 100;
  const cx = x + 0.5;
  const cy = y + 0.5;
  switch (shape) {
    case "circle": {
      const r = 0.4;
      return `M${n(cx - r)} ${n(cy)}a${r} ${r} 0 1 0 ${n(r * 2)} 0a${r} ${r} 0 1 0 ${n(-r * 2)} 0Z`;
    }
    case "diamond":
      return `M${n(cx)} ${n(y + 0.08)}L${n(x + 0.92)} ${n(cy)}L${n(cx)} ${n(y + 0.92)}L${n(x + 0.08)} ${n(cy)}Z`;
    case "triangle": {
      const quarter = rotation % 4;
      if (quarter === 1) return `M${n(x + 0.12)} ${n(y + 0.12)}L${n(x + 0.88)} ${n(cy)}L${n(x + 0.12)} ${n(y + 0.88)}Z`;
      if (quarter === 2) return `M${n(x + 0.12)} ${n(y + 0.12)}L${n(x + 0.88)} ${n(y + 0.12)}L${n(cx)} ${n(y + 0.88)}Z`;
      if (quarter === 3) return `M${n(x + 0.88)} ${n(y + 0.12)}L${n(x + 0.88)} ${n(y + 0.88)}L${n(x + 0.12)} ${n(cy)}Z`;
      return `M${n(cx)} ${n(y + 0.12)}L${n(x + 0.88)} ${n(y + 0.88)}L${n(x + 0.12)} ${n(y + 0.88)}Z`;
    }
    case "roundrect": {
      const r = 0.16;
      return `M${n(x + 0.1 + r)} ${n(y + 0.1)}h${n(0.8 - r * 2)}a${r} ${r} 0 0 1 ${r} ${r}v${n(0.8 - r * 2)}`
        + `a${r} ${r} 0 0 1 ${n(-r)} ${r}h${n(-(0.8 - r * 2))}a${r} ${r} 0 0 1 ${n(-r)} ${n(-r)}`
        + `v${n(-(0.8 - r * 2))}a${r} ${r} 0 0 1 ${r} ${n(-r)}Z`;
    }
    case "square":
    default:
      return `M${n(x + 0.1)} ${n(y + 0.1)}h0.8v0.8h-0.8Z`;
  }
}

// identiconPath 把所有启用格拼成**一条** path：一个头像一棵 SVG 子树，DOM 节点数最少。
export function identiconPath(model) {
  const span = IDENTICON_GRID;
  const parts = [];
  for (let row = 0; row < span; row += 1) {
    for (let column = 0; column < span; column += 1) {
      if (!model.cells[row][column]) continue;
      parts.push(shapePath(model.shape, column, row, model.rotation));
    }
  }
  return parts.join("");
}

const CACHE_LIMIT = 400;
const CACHE = new Map();

export function clearIdenticonCache() {
  CACHE.clear();
}

// renderAvatar 返回内联 SVG（字符串）。
//
// 颜色走 `style="fill: var(--role-N, <字面色>)"`：内联样式里的 var() 会跟随
// `<html data-theme>` 换肤，因此深色模式不需要第二套色值。aria-label 由调用方给
// （默认写 "namespace entityID 的几何头像"），值经 escapeHtml 转义，避免把角色名
// 直接拼进属性造成注入。
export function renderAvatar(namespace, entityID, size = 32, options = {}) {
  const model = identiconModel(namespace, entityID);
  const edge = normalizeSize(size);
  const label = options.label === undefined ? `${model.namespace} ${model.id} 的几何头像` : String(options.label);
  const key = `${model.namespace}:${model.id}:${edge}:${label}`;
  const cached = CACHE.get(key);
  if (cached) return cached;
  const role = `var(--role-${model.roleSlot}, ${ROLE_FALLBACK[model.roleSlot]})`;
  const plate = `var(--role-${model.plateSlot}, ${ROLE_FALLBACK[model.plateSlot]})`;
  const decorative = options.decorative === true;
  const svg = `<svg class="identicon" width="${edge}" height="${edge}" viewBox="0 0 ${IDENTICON_GRID} ${IDENTICON_GRID}"`
    + ` data-identicon="${escapeHtml(`${model.namespace}:${model.id}`)}" data-shape="${model.shape}"`
    + (decorative
      ? ' aria-hidden="true" focusable="false"'
      : ` role="img" aria-label="${escapeHtml(label)}" focusable="false"`)
    + `><rect width="${IDENTICON_GRID}" height="${IDENTICON_GRID}" style="fill:${plate}" fill-opacity=".14"></rect>`
    + `<path d="${identiconPath(model)}" style="fill:${role}"></path></svg>`;
  if (CACHE.size >= CACHE_LIMIT) CACHE.delete(CACHE.keys().next().value);
  CACHE.set(key, svg);
  return svg;
}
