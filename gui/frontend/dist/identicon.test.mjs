// identicon.test.mjs — 稳定身份头像的算法不变量。
//
// 关键一条：SHA-256 **不能自己验自己**。这里用 node:crypto 的标准实现做交叉校验，
// 逐字节比对我们的同步实现，避免"两边都错但一致"的假绿。
import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import test from "node:test";

import {
  IDENTICON_GRID,
  IDENTICON_NAMESPACES,
  IDENTICON_SHAPES,
  ROLE_SLOT_COUNT,
  clearIdenticonCache,
  identiconDigest,
  identiconModel,
  identiconPath,
  normalizeSize,
  renderAvatar,
  sha256Hex,
} from "./identicon.js";

const nodeSha = (text) => createHash("sha256").update(String(text), "utf8").digest("hex");

test("sha256Hex 与 node:crypto 逐字节一致（含补位边界与多字节字符）", () => {
  const inputs = [
    "", "a", "abc", "hello world",
    "agent:contract", "user:reviewer", "project:seelex", "runtime:worker",
    "中文角色名", "emoji 🚀 与 CJK 混排",
    // 补位边界：0x80 落在不同块位置时最容易写错
    "x".repeat(55), "x".repeat(56), "x".repeat(63), "x".repeat(64), "x".repeat(65),
    "x".repeat(119), "x".repeat(120), "y".repeat(1000),
  ];
  for (const input of inputs) {
    assert.equal(sha256Hex(input), nodeSha(input), `摘要不一致：${JSON.stringify(input.slice(0, 24))}（len=${input.length}）`);
  }
});

test("seed = namespace:entityID，且摘要与拼接串的 SHA-256 一致", () => {
  const digest = identiconDigest("agent", "contract");
  assert.equal(digest.length, 32);
  const expected = nodeSha("agent:contract");
  const hex = Array.from(digest, (byte) => byte.toString(16).padStart(2, "0")).join("");
  assert.equal(hex, expected);
});

test("同一身份永远同一图案：连渲 20 次逐字节相同，清缓存后仍相同", () => {
  const first = renderAvatar("agent", "backend", 28);
  for (let index = 0; index < 20; index += 1) assert.equal(renderAvatar("agent", "backend", 28), first);
  clearIdenticonCache();
  assert.equal(renderAvatar("agent", "backend", 28), first);
});

test("不依赖随机数：同一输入在任意调用顺序下都得到同一模型", () => {
  const a = identiconModel("agent", "verify");
  renderAvatar("agent", "someone-else", 32);
  renderAvatar("user", "verify", 32);
  const b = identiconModel("agent", "verify");
  assert.deepEqual(a.cells, b.cells);
  assert.equal(a.shape, b.shape);
  assert.equal(a.roleSlot, b.roleSlot);
  assert.equal(a.plateSlot, b.plateSlot);
});

test("命名空间隔离：同一 ID 在四个命名空间下图案互不相同", () => {
  const rendered = IDENTICON_NAMESPACES.map((space) => renderAvatar(space, "shared-id", 32));
  assert.equal(new Set(rendered).size, IDENTICON_NAMESPACES.length, "同一 ID 跨命名空间不许撞图");
  const digests = IDENTICON_NAMESPACES.map((space) => identiconDigest(space, "shared-id").join(","));
  assert.equal(new Set(digests).size, IDENTICON_NAMESPACES.length);
  // 大小写不影响身份（namespace 归一化），但 ID 大小写必须影响身份。
  assert.equal(identiconDigest("AGENT", "x").join(","), identiconDigest("agent", "x").join(","));
  assert.notEqual(identiconDigest("agent", "X").join(","), identiconDigest("agent", "x").join(","));
});

test("不同身份尽量有差异：200 个 ID 的头像唯一率 ≥ 95%", () => {
  const ids = Array.from({ length: 200 }, (_, index) => `teammate-${index + 1}`);
  const rendered = new Set(ids.map((id) => renderAvatar("agent", id, 28)));
  assert.ok(rendered.size >= 190, `唯一率过低：${rendered.size}/200`);
  const shapes = new Set(ids.map((id) => identiconModel("agent", id).shape));
  assert.ok(shapes.size >= 4, `形状分布过窄：${[...shapes].join(",")}`);
  const slots = new Set(ids.map((id) => identiconModel("agent", id).roleSlot));
  assert.equal(slots.size, ROLE_SLOT_COUNT, "六个身份色槽都应被用到");
});

test("网格中心对称：cells[r][c] 恒等于 cells[r][4-c]", () => {
  for (const id of ["a", "backend", "contract", "verify", "frontend", "reviewer", "Human Reviewer"]) {
    const { cells } = identiconModel("agent", id);
    assert.equal(cells.length, IDENTICON_GRID);
    for (let row = 0; row < IDENTICON_GRID; row += 1) {
      assert.equal(cells[row].length, IDENTICON_GRID);
      for (let column = 0; column < IDENTICON_GRID; column += 1) {
        assert.equal(cells[row][column], cells[row][IDENTICON_GRID - 1 - column], `${id} 第 ${row} 行不对称`);
      }
    }
  }
});

test("退化保护：启用格恒在 [4, 21]（不出现空白与实心块）", () => {
  for (let index = 0; index < 300; index += 1) {
    const { cells } = identiconModel("agent", `probe-${index}`);
    const enabled = cells.reduce((total, row) => total + row.filter(Boolean).length, 0);
    assert.ok(enabled >= 4 && enabled <= 21, `probe-${index} 启用格 ${enabled}`);
  }
});

test("形状与参数都在词表内（形状 5 种 / 旋转 0..3 / 色槽 0..5）", () => {
  for (let index = 0; index < 120; index += 1) {
    const model = identiconModel("project", `p-${index}`);
    assert.ok(IDENTICON_SHAPES.includes(model.shape));
    assert.ok(model.rotation >= 0 && model.rotation <= 3);
    assert.ok(model.roleSlot >= 0 && model.roleSlot < ROLE_SLOT_COUNT);
    assert.ok(model.plateSlot >= 0 && model.plateSlot < ROLE_SLOT_COUNT);
  }
});

test("SVG 结构：一条 path 承载全部格、一个底片、viewBox 固定 5×5、颜色走身份 token", () => {
  const svg = renderAvatar("agent", "frontend", 32);
  assert.match(svg, /^<svg class="identicon" width="32" height="32" viewBox="0 0 5 5"/);
  assert.equal((svg.match(/<path /g) || []).length, 1, "所有格合并成一条 path");
  assert.equal((svg.match(/<rect /g) || []).length, 1, "底片只有一层");
  assert.match(svg, /style="fill:var\(--role-[0-5], #[0-9a-f]{6}\)"/);
  assert.match(svg, /role="img" aria-label="agent frontend 的几何头像"/);
  assert.doesNotMatch(svg, /https?:\/\//, "不引外部图片");
  assert.doesNotMatch(svg, /gradient/, "不使用渐变");
  assert.doesNotMatch(svg, /<text/, "不用文字冒充头像");
  assert.equal(identiconPath(identiconModel("agent", "frontend")), identiconPath(identiconModel("agent", "frontend")));
});

test("尺寸：只改宽高，图案与坐标完全不变", () => {
  const sizes = [24, 28, 32, 40];
  const paths = sizes.map((size) => {
    const svg = renderAvatar("agent", "backend", size);
    assert.match(svg, new RegExp(`width="${size}" height="${size}"`));
    return svg.match(/ d="([^"]+)"/)[1];
  });
  assert.equal(new Set(paths).size, 1, "换尺寸不许换图案");
});

test("输入校验：空 ID / 控制字符 / 非法命名空间直接拒绝，尺寸夹取不报错", () => {
  assert.throws(() => renderAvatar("agent", ""), /entityID 不能为空/);
  assert.throws(() => renderAvatar("agent", "   "), /entityID 不能为空/);
  assert.throws(() => renderAvatar("agent", "bad\u0000id"), /控制字符/);
  assert.throws(() => renderAvatar("agent\n1", "x"), /namespace/);
  assert.throws(() => renderAvatar("9bad", "x"), /namespace/);
  assert.throws(() => renderAvatar("agent", "x".repeat(201)), /超过 200 字符/);
  assert.equal(normalizeSize(999), 256);
  assert.equal(normalizeSize(0), 8);
  assert.equal(normalizeSize("abc"), 32);
  assert.equal(normalizeSize(28.4), 28);
});

test("转义：ID 里的引号与尖括号不会逃出属性/节点", () => {
  const svg = renderAvatar("agent", `evil"><script>alert(1)</script>`, 24);
  assert.doesNotMatch(svg, /<script>/, "尖括号必须被转义");
  assert.match(svg, /&quot;/);
  assert.match(svg, /&lt;script&gt;/);
  // 属性值里不出现裸引号（data-identicon 与 aria-label 都过 escapeHtml）
  const attributes = [...svg.matchAll(/(data-identicon|aria-label)="([^"]*)"/g)].map((match) => match[2]);
  assert.equal(attributes.length, 2);
  for (const value of attributes) assert.doesNotMatch(value, /["<>]/);
});

test("装饰态：decorative 时不进入无障碍树（旁边已有文字时用）", () => {
  const svg = renderAvatar("agent", "contract", 24, { decorative: true });
  assert.match(svg, /aria-hidden="true"/);
  assert.doesNotMatch(svg, /role="img"/);
  const labelled = renderAvatar("agent", "contract", 24, { label: "契约守护者" });
  assert.match(labelled, /aria-label="契约守护者"/);
});

test("缓存命中不改变输出，且不同尺寸互不串味", () => {
  clearIdenticonCache();
  const first = renderAvatar("agent", "cache-probe", 32);
  const again = renderAvatar("agent", "cache-probe", 32);
  assert.equal(first, again);
  assert.equal(first, renderAvatar("agent", "cache-probe", 32), "缓存返回同一份字符串");
  const smaller = renderAvatar("agent", "cache-probe", 24);
  assert.notEqual(smaller, first);
  assert.match(smaller, /width="24"/);
});
