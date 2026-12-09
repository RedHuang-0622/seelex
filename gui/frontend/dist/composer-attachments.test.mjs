import test from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";

const read = name => readFile(new URL(`./${name}`, import.meta.url), "utf8");

const {
  ATTACHMENT_LIMIT,
  ATTACHMENT_MAX_BYTES,
  DOCUMENT_MAX_BYTES,
  SUPPORTED_ATTACHMENT_SUMMARY,
  attachmentMime,
  attachmentIsImage,
  attachmentImageMime,
  attachmentResolve,
  sniffImageMime,
  attachmentFiles,
  attachmentReject,
  attachmentName,
  attachmentAdd,
  attachmentRemove,
  attachmentChipHTML,
  attachmentStripHTML,
  attachmentThumbUrl,
  composerPendingChipHTML,
  composerPendingStripHTML,
  documentMime,
  documentIsDocument,
  documentReject,
  documentName,
  documentFiles,
  documentFileKey,
  documentIsDuplicate,
  documentAdd,
  documentRemove,
  documentKindLabel,
  documentSizeLabel,
  documentChipHTML,
  documentStripHTML,
  unsupportedAttachmentFiles
} = await import("./composer-attachments.js");

const XLSX = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet";
const DOCX = "application/vnd.openxmlformats-officedocument.wordprocessingml.document";
const PPTX = "application/vnd.openxmlformats-officedocument.presentationml.presentation";
const PDF = "application/pdf";

// 文件头样本（魔数兜底用例用；长度都 >= 12，与 sniffImageMime 的最短判据一致）。
const PNG_HEADER = Uint8Array.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x00, 0x00, 0x0d]);
const JPEG_HEADER = Uint8Array.from([0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10, 0x4a, 0x46, 0x49, 0x46, 0x00, 0x01]);
const GIF_HEADER = Uint8Array.from([0x47, 0x49, 0x46, 0x38, 0x39, 0x61, 0x01, 0x00, 0x01, 0x00, 0x80, 0x00]);
const WEBP_HEADER = Uint8Array.from([0x52, 0x49, 0x46, 0x46, 0xe4, 0x02, 0x00, 0x00, 0x57, 0x45, 0x42, 0x50]);
const NOT_IMAGE = Uint8Array.from([0x50, 0x4b, 0x03, 0x04, 0x14, 0x00, 0x00, 0x00, 0x08, 0x00, 0x00, 0x00]);

// composer-attachments.test.mjs — 输入框图片附件（拖拽 / 粘贴）的纯逻辑判据。
//
// 现场口径（用户要求）：截图拖进输入框 / 粘贴进输入框，输入框里给**不打开的预览**
// （缩略图），点开才用系统默认图片查看器看原图。这里钉的是"收不收、叫什么、怎么排、
// 怎么画"这四件不碰 DOM 的事。

test("attachmentMime 归一 MIME 写法", () => {
  assert.equal(attachmentMime("image/png"), "image/png");
  assert.equal(attachmentMime("IMAGE/PNG;charset=binary"), "image/png");
  assert.equal(attachmentMime("image/jpg"), "image/jpeg");
  assert.equal(attachmentMime("  "), "");
  assert.equal(attachmentMime(null), "");
});

test("attachmentIsImage 只认白名单里的图片类型", () => {
  for (const mime of ["image/png", "image/jpeg", "image/webp", "image/gif", "image/bmp"]) {
    assert.equal(attachmentIsImage(mime), true, mime);
  }
  // svg 刻意不在白名单：它靠扩展名接管程序、且不属于端点认的那几种。
  assert.equal(attachmentIsImage("image/svg+xml"), false);
  assert.equal(attachmentIsImage("text/plain"), false);
  assert.equal(attachmentIsImage("application/pdf"), false);
});

// ── 微信 / 资源管理器：空 MIME 的图片靠扩展名与魔数兜底 ──────────────────────
// 微信拖出来的文件常常没有 MIME（空串或 application/octet-stream），只按 MIME 判
// 会把一张 png 判成"不支持"。兜底顺序 MIME → 扩展名 → 魔数，判据只在模块里一份。

test("图片上限与后端对齐到 5 MiB（dto.ComposerImageMaxBytes）", () => {
  // 契约层 contract/dto/composer_image.go：ComposerImageMaxBytes = 5 << 20。
  assert.equal(ATTACHMENT_MAX_BYTES, 5 << 20);
  assert.equal(attachmentReject({ type: "image/png", size: 5 << 20 }), "", "正好 5 MiB 仍收");
  assert.match(attachmentReject({ type: "image/png", size: (5 << 20) + 1 }), /5 MB 上限/);
});

test("sniffImageMime 按文件头认出 PNG / JPEG / GIF / WebP，其余返回空串", () => {
  assert.equal(sniffImageMime(PNG_HEADER), "image/png");
  assert.equal(sniffImageMime(JPEG_HEADER), "image/jpeg");
  assert.equal(sniffImageMime(GIF_HEADER), "image/gif");
  assert.equal(sniffImageMime(WEBP_HEADER), "image/webp");
  assert.equal(sniffImageMime(NOT_IMAGE), "", "zip/office 头不是图片");
  assert.equal(sniffImageMime(null), "");
  assert.equal(sniffImageMime(new Uint8Array([0x89, 0x50])), "", "短于 12 字节不下结论");
  // ArrayBuffer 与普通字节数组也认（快照可能是任意一种）。
  assert.equal(sniffImageMime(PNG_HEADER.buffer), "image/png");
  assert.equal(sniffImageMime([...JPEG_HEADER]), "image/jpeg");
});

test("attachmentImageMime 空 MIME 时按扩展名兜底（大小写不敏感）", () => {
  assert.equal(attachmentImageMime({ name: "微信图片.jpg", type: "" }), "image/jpeg");
  assert.equal(attachmentImageMime({ name: "shot.JPEG", type: "application/octet-stream" }), "image/jpeg");
  assert.equal(attachmentImageMime({ name: "a.png", type: "" }), "image/png");
  assert.equal(attachmentImageMime({ name: "notes.txt", type: "" }), "");
  assert.equal(attachmentImageMime({ name: "", type: "image/webp" }), "image/webp");
});

test("attachmentResolve 判图片 / 文档 / 不支持，魔数是最后一道兜底", () => {
  // 微信给的空 MIME + 中文扩展名。
  assert.deepEqual(attachmentResolve({ name: "微信图片.jpg", type: "" }), { kind: "image", mime: "image/jpeg" });
  // 连扩展名都没有：只能看文件头。
  assert.deepEqual(attachmentResolve({ name: "clipboard", type: "" }, PNG_HEADER), { kind: "image", mime: "image/png" });
  assert.deepEqual(attachmentResolve({ name: "", type: "" }, WEBP_HEADER), { kind: "image", mime: "image/webp" });
  // 文档仍走扩展名兜底。
  assert.deepEqual(attachmentResolve({ name: "预算.xlsx", type: "" }), { kind: "document", mime: XLSX });
  assert.deepEqual(attachmentResolve({ name: "manual.pdf", type: "" }), { kind: "document", mime: PDF });
  // 认不出就是空种类：调用方必须给明确提示，不许静默吞。
  assert.deepEqual(attachmentResolve({ name: "setup.exe", type: "application/octet-stream" }, NOT_IMAGE), { kind: "", mime: "" });
  assert.deepEqual(attachmentResolve({ name: "notes.txt", type: "text/plain" }), { kind: "", mime: "" });
  assert.deepEqual(attachmentResolve(null), { kind: "", mime: "" });
});

test("attachmentFiles 也认扩展名兜底的图片（空 MIME 不再漏判）", () => {
  const wechat = { name: "微信图片.png", type: "" };
  const octet = { name: "shot.jpeg", type: "application/octet-stream" };
  const txt = { name: "notes.txt", type: "text/plain" };
  assert.deepEqual(attachmentFiles([wechat, octet, txt]), [wechat, octet]);
});

// ── 解析中骨架 chip（pending → ready 的结构）──────────────────────────────

test("composerPendingChipHTML 画骨架 chip：与真 chip 同族外框、无 ref、带 pending 标记", () => {
  const image = composerPendingChipHTML({ key: "pending-1", kind: "image", name: "微信图片.jpg" });
  assert.match(image, /class="composer-attachment is-pending"/);
  assert.match(image, /data-pending="pending-1"/);
  assert.match(image, /data-pending-kind="image"/);
  assert.match(image, /aria-busy="true"/);
  assert.match(image, /composer-attachment-thumb is-skeleton/, "图片骨架是 56×56 缩略图占位");
  assert.doesNotMatch(image, /data-attachment=/, "骨架还没有 ref，不能画成可点开的真 chip");
  assert.match(image, /正在解析 微信图片\.jpg/);

  const doc = composerPendingChipHTML({ key: "pending-2", kind: "document", name: "预算.xlsx" });
  assert.match(doc, /class="composer-attachment is-document is-pending"/);
  assert.match(doc, /data-pending-kind="document"/);
  assert.match(doc, /composer-attachment-doc-icon is-skeleton/);
  assert.match(doc, /composer-attachment-doc-name is-skeleton/);
  assert.match(doc, /composer-attachment-doc-size is-skeleton/);

  assert.equal(composerPendingChipHTML({ kind: "image" }), "", "没有 key 不画");
  assert.equal(composerPendingStripHTML([]), "");
  assert.equal(composerPendingStripHTML(null), "");
  assert.equal(composerPendingStripHTML([{ key: "pending-3", kind: "image" }]).match(/data-pending=/g).length, 1);
  // 名字要转义。
  assert.match(composerPendingChipHTML({ key: "pending-4", kind: "image", name: 'a"b.png' }), /a&quot;b\.png/);
});

test("pending 骨架复用既有 shimmer 语汇，并为 reduced-motion 退化为静态", async () => {
  const css = await read("styles.css");
  assert.match(
    css,
    /\.composer-attachment\.is-pending::after\s*\{[^}]*animation:\s*conversation-skeleton-sheen\s+var\(--duration-shimmer\)\s+var\(--ease-linear\)/s,
    "骨架必须复用 conversation-skeleton-sheen + --duration-shimmer（前端宪法：不新造动效语汇）"
  );
  assert.match(css, /\.composer-attachment\.is-pending::after\s*\{\s*animation:\s*none\s*;?\s*\}/s, "reduced-motion 下退化为静态");
});

test("attachmentReject 先判类型、再判大小、最后判数量", () => {
  assert.equal(attachmentReject({ type: "image/png", size: 1024 }), "");
  assert.match(attachmentReject({ type: "text/plain", size: 10 }), /只支持/);
  // 超大且非图片：先说"不是图片"，因为那才是根因。
  assert.match(attachmentReject({ type: "text/plain", size: ATTACHMENT_MAX_BYTES + 1 }), /只支持/);
  assert.match(attachmentReject({ type: "image/png", size: ATTACHMENT_MAX_BYTES + 1 }), /MB 上限/);
  const full = Array.from({ length: ATTACHMENT_LIMIT }, (_, index) => ({ ref: `media:${index}` }));
  assert.match(attachmentReject({ type: "image/png", size: 10 }, full), /最多附/);
  // size 缺失（某些拖拽来源不带 size）不阻塞：真实字节由后端配额把关。
  assert.equal(attachmentReject({ type: "image/png" }), "");
});

test("attachmentName 把扩展名按 MIME 归一（截图粘贴常常没有名字）", () => {
  const now = new Date(2026, 9, 30, 8, 5, 9).getTime();
  assert.equal(attachmentName({ name: "shot.png", type: "image/png" }, now), "shot.png");
  // 没有扩展名 → 补上；扩展名与 MIME 不符 → 按 MIME 改。
  assert.equal(attachmentName({ name: "clipboard", type: "image/png" }, now), "clipboard.png");
  assert.equal(attachmentName({ name: "shot.txt", type: "image/jpeg" }, now), "shot.jpg");
  // 完全没有名字 → 时间戳兜底（可读、不含路径字符）。
  assert.equal(attachmentName({ name: "", type: "image/png" }, now), "screenshot-20261030-080509.png");
  // 路径与非法字符都不进名字（名字不是路径）。
  assert.equal(attachmentName({ name: "C:\\shots\\a<b>.png", type: "image/png" }, now), "a_b_.png");
  assert.equal(attachmentName({ name: "../../etc/passwd", type: "image/png" }, now), "passwd.png");
});

test("attachmentAdd 按 ref 去重并且不改原数组", () => {
  const first = attachmentAdd([], { ref: "media:a", name: "a.png" });
  assert.equal(first.length, 1);
  const again = attachmentAdd(first, { ref: "media:a", name: "a.png" });
  assert.equal(again.length, 1, "同一张图粘贴两次不该出现两条（模型会看两遍）");
  assert.notEqual(again, first, "返回新数组，不原地改");
  assert.equal(attachmentAdd(first, { ref: "" }).length, 1, "没有 ref 的条目不进列表");
  const full = Array.from({ length: ATTACHMENT_LIMIT }, (_, index) => ({ ref: `media:${index}` }));
  assert.equal(attachmentAdd(full, { ref: "media:extra" }).length, ATTACHMENT_LIMIT);
});

test("attachmentRemove 只摘掉指定 ref", () => {
  const list = [{ ref: "media:a" }, { ref: "media:b" }];
  const left = attachmentRemove(list, "media:a");
  assert.deepEqual(left.map(item => item.ref), ["media:b"]);
  assert.equal(list.length, 2, "不改原数组");
  assert.equal(attachmentRemove(list, "media:none").length, 2);
  assert.equal(attachmentRemove(list, "").length, 2);
});

test("attachmentChipHTML 画缩略图 + 移除按钮，且属性都转义", () => {
  const html = attachmentChipHTML({ ref: "media:a", name: 'a"b.png', thumbUrl: "blob:seelex/1" });
  assert.match(html, /data-attachment="media:a"/);
  assert.match(html, /data-attachment-open="media:a"/);
  assert.match(html, /data-attachment-remove="media:a"/);
  assert.match(html, /src="blob:seelex\/1"/);
  assert.match(html, /alt=""/);
  assert.ok(!html.includes('a"b.png'), "名字必须转义后再进属性");
  assert.match(html, /a&quot;b\.png/);
  // 没有 ref 的条目不画（没有 ref 就打不开原图，占位没有意义）。
  assert.equal(attachmentChipHTML({ name: "a.png" }), "");
  // 缺缩略图时退化成一个占位方块，"点开原图"那条路还在。
  const blank = attachmentChipHTML({ ref: "media:b", name: "b.png" });
  assert.match(blank, /is-blank/);
  assert.match(blank, /data-attachment-open="media:b"/);
});

test("attachmentStripHTML 画整条，空列表整块收起", () => {
  assert.equal(attachmentStripHTML([]), "");
  assert.equal(attachmentStripHTML(null), "");
  const html = attachmentStripHTML([{ ref: "media:a" }, { ref: "media:b" }]);
  assert.equal(html.match(/data-attachment=/g).length, 2);
});

test("attachmentFiles 只挑图片文件，保持顺序", () => {
  const png = { name: "a.png", type: "image/png" };
  const txt = { name: "notes.txt", type: "text/plain" };
  const jpeg = { name: "b.jpg", type: "image/jpeg" };
  assert.deepEqual(attachmentFiles([txt, png, jpeg]), [png, jpeg]);
  assert.deepEqual(attachmentFiles(null), []);
  // FileList 形状（类数组）也要认。
  assert.deepEqual(attachmentFiles({ 0: png, 1: txt, length: 2 }), [png]);
});

test("attachmentThumbUrl 用本地字节生成缩略图，工厂失败不炸", () => {
  assert.equal(attachmentThumbUrl({ size: 1 }, () => "blob:x"), "blob:x");
  assert.equal(attachmentThumbUrl(null, () => "blob:x"), "");
  assert.equal(attachmentThumbUrl({ size: 1 }, null), "");
  assert.equal(attachmentThumbUrl({ size: 1 }, () => { throw new Error("boom"); }), "");
});

// ── 文档链路（xlsx / docx / pptx / pdf）─────────────────────────────────────
// 文档与图片是两条链：图片随请求直接送模型看，文档交给文档解析工具。这里钉的是
// 文档侧的"收不收、叫什么、怎么排、怎么画"，与图片判据同形但各自独立。

test("documentMime 认四种文档 MIME，空 MIME / octet-stream 按扩展名兜底", () => {
  for (const mime of [XLSX, DOCX, PPTX, PDF]) {
    assert.equal(documentMime({ type: mime, name: "a.bin" }), mime, mime);
  }
  // 浏览器从资源管理器拖文件时可能给空 MIME：扩展名必须兜住。
  assert.equal(documentMime({ type: "", name: "预算.xlsx" }), XLSX);
  assert.equal(documentMime({ type: null, name: "report.DOCX" }), DOCX);
  assert.equal(documentMime({ type: "application/octet-stream", name: "deck.pptx" }), PPTX);
  assert.equal(documentMime({ type: "", name: "manual.pdf" }), PDF);
  // 不认识的类型返回空串（不是文档），扩展名大小写不敏感。
  assert.equal(documentMime({ type: "", name: "setup.exe" }), "");
  assert.equal(documentMime({ type: "text/plain", name: "notes.txt" }), "");
  assert.equal(documentMime(null), "");
});

test("documentIsDocument 只认文档，图片与可执行文件都不算", () => {
  assert.equal(documentIsDocument({ type: PDF, name: "a.pdf" }), true);
  assert.equal(documentIsDocument({ type: "", name: "a.xlsx" }), true);
  assert.equal(documentIsDocument({ type: "image/png", name: "a.png" }), false);
  assert.equal(documentIsDocument({ type: "", name: "a.exe" }), false);
  assert.equal(documentIsDocument({ type: "", name: "" }), false);
});

test("documentReject 先判类型、再判空文件与 32 MiB 上限", () => {
  assert.equal(documentReject({ type: PDF, name: "a.pdf", size: 1024 }), "");
  assert.match(documentReject({ type: "", name: "a.exe", size: 1024 }), /只支持 xlsx/);
  // 超大且类型不对：先说类型，因为那才是根因。
  assert.match(documentReject({ type: "", name: "a.exe", size: DOCUMENT_MAX_BYTES + 1 }), /只支持 xlsx/);
  assert.match(documentReject({ type: PDF, name: "a.pdf", size: DOCUMENT_MAX_BYTES + 1 }), /32 MB 上限/);
  assert.equal(documentReject({ type: PDF, name: "a.pdf", size: DOCUMENT_MAX_BYTES }), "", "正好 32 MiB 仍收");
  assert.match(documentReject({ type: PDF, name: "empty.pdf", size: 0 }), /空文件/);
  // size 缺失不阻塞：真实字节由后端把关。
  assert.equal(documentReject({ type: PDF, name: "a.pdf" }), "");
});

test("documentName 把扩展名按 MIME 归一，没有名字时用 document- 时间戳兜底", () => {
  const now = new Date(2026, 11, 3, 8, 5, 9).getTime();
  assert.equal(documentName({ name: "预算.xlsx", type: XLSX }, now), "预算.xlsx");
  // 空 MIME 按扩展名认出类型后仍归一扩展名。
  assert.equal(documentName({ name: "report.docx", type: "" }, now), "report.docx");
  // 扩展名与 MIME 不符 → 按 MIME 改（扩展名是系统挑程序的唯一线索）。
  assert.equal(documentName({ name: "report.txt", type: PDF }, now), "report.pdf");
  assert.equal(documentName({ name: "", type: XLSX }, now), "document-20261203-080509.xlsx");
  assert.equal(documentName({ name: "C:\\docs\\a<b>.pdf", type: PDF }, now), "a_b_.pdf");
});

test("documentFiles 与 attachmentFiles 各认领各的，混合载荷不互相吞掉", () => {
  const png = { name: "a.png", type: "image/png" };
  const xlsx = { name: "b.xlsx", type: "" };
  const exe = { name: "c.exe", type: "" };
  const pdf = { name: "d.pdf", type: PDF };
  assert.deepEqual(documentFiles([png, xlsx, exe, pdf]), [xlsx, pdf]);
  assert.deepEqual(attachmentFiles([png, xlsx, exe, pdf]), [png]);
  assert.deepEqual(unsupportedAttachmentFiles([png, xlsx, exe, pdf]), [exe]);
  assert.deepEqual(unsupportedAttachmentFiles(null), []);
  assert.deepEqual(documentFiles(null), []);
});

test("documentAdd 按 ref 去重且不改原数组", () => {
  const first = documentAdd([], { ref: "doc:a", name: "a.pdf" });
  assert.equal(first.length, 1);
  const again = documentAdd(first, { ref: "doc:a", name: "a.pdf" });
  assert.equal(again.length, 1, "同一份文档拖两次不该出现两条");
  assert.notEqual(again, first, "返回新数组，不原地改");
  assert.equal(documentAdd(first, { ref: "" }).length, 1, "没有 ref 的条目不进列表");
});

test("documentIsDuplicate 在上传前按文件键挡住重复文件", () => {
  const file = { name: "预算.xlsx", size: 2048, lastModified: 1764749109000 };
  const existing = [{ ref: "doc:a", fileKey: documentFileKey(file) }];
  assert.equal(documentIsDuplicate(file, existing), true);
  assert.equal(documentIsDuplicate({ ...file, size: 4096 }, existing), false, "大小不同不是同一份");
  assert.equal(documentIsDuplicate(file, []), false);
  // 剪贴板文件没有 lastModified：按 0 处理，同名同大小仍算重复。
  const pasted = { name: "a.pdf", size: 10 };
  assert.equal(documentIsDuplicate(pasted, [{ fileKey: documentFileKey({ name: "a.pdf", size: 10 }) }]), true);
});

test("documentRemove 只摘掉指定 ref", () => {
  const list = [{ ref: "doc:a" }, { ref: "doc:b" }];
  const left = documentRemove(list, "doc:a");
  assert.deepEqual(left.map(item => item.ref), ["doc:b"]);
  assert.equal(list.length, 2, "不改原数组");
  assert.equal(documentRemove(list, "doc:none").length, 2);
  assert.equal(documentRemove(list, "").length, 2);
});

test("documentSizeLabel / documentKindLabel 给 chip 提供可读文字", () => {
  assert.equal(documentSizeLabel(0), "0 B");
  assert.equal(documentSizeLabel(512), "512 B");
  assert.equal(documentSizeLabel(2048), "2.0 KB");
  assert.equal(documentSizeLabel(3 << 20), "3.0 MB");
  assert.equal(documentKindLabel(XLSX), "XLSX");
  assert.equal(documentKindLabel(DOCX), "DOCX");
  assert.equal(documentKindLabel(PPTX), "PPTX");
  assert.equal(documentKindLabel(PDF), "PDF");
  assert.equal(documentKindLabel("text/plain"), "DOC");
});

test("documentChipHTML 画类型 + 名称 + 大小 + 移除按钮，属性都转义", () => {
  const html = documentChipHTML({ ref: "doc:a", name: 'a"b.pdf', mime_type: PDF, bytes: 2048 });
  assert.match(html, /class="composer-attachment is-document"/, "与图片 chip 同族");
  assert.match(html, /data-document="doc:a"/);
  assert.match(html, /data-document-remove="doc:a"/);
  assert.match(html, />PDF</);
  assert.match(html, /2\.0 KB/);
  assert.ok(!html.includes('a"b.pdf'), "名字必须转义后再进属性");
  assert.match(html, /a&quot;b\.pdf/);
  assert.doesNotMatch(html, /data-attachment-open/, "文档没有可打开的本地预览");
  assert.equal(documentChipHTML({ name: "a.pdf" }), "");
});

test("documentStripHTML 画整条，空列表整块收起", () => {
  assert.equal(documentStripHTML([]), "");
  assert.equal(documentStripHTML(null), "");
  const html = documentStripHTML([
    { ref: "doc:a", mime_type: PDF, bytes: 1 },
    { ref: "doc:b", mime_type: XLSX, bytes: 2 }
  ]);
  assert.equal(html.match(/data-document=/g).length, 2);
});

test("不支持提示必须同时列出图片与文档白名单", () => {
  assert.match(SUPPORTED_ATTACHMENT_SUMMARY, /png \/ jpeg \/ webp \/ gif \/ bmp/);
  assert.match(SUPPORTED_ATTACHMENT_SUMMARY, /xlsx \/ docx \/ pptx \/ pdf/);
});

test("app.js 接线：drop/paste/选择先读快照再上传，骨架 chip 原地换真 chip", async () => {
  const app = await read("app.js");
  // 固定桥面签名：invoke("AttachComposerDocument", sessionID, name, mimeType, base64)。
  assert.match(
    app,
    /invoke\("AttachComposerDocument", sessionID, documentName\(file\), documentMime\(file\), base64\)/,
    "文档上传必须按 S0 冻结的桥面签名调用"
  );
  // drop：文件先交给附件链（必须在 dropPlan 之前），否则一份 .pdf 会变成一条
  // read_file 指令，字节永远到不了后端。
  const claim = app.indexOf("void attachComposerFiles(droppedFiles)");
  const dropPlan = app.indexOf("dropPlan({ paths: dropPaths");
  assert.ok(claim > 0 && dropPlan > 0, "投放处理两段都必须在场");
  assert.ok(claim < dropPlan, "附件认领必须排在 dropPlan 之前");
  // text/uri-list（从浏览器拖链接 / 图片地址）明确拒绝，不喂给工作区路径逻辑。
  assert.match(app, /function transferHasUriList\(transfer\)/);
  assert.match(app, /transferHasUriList\(transfer\)/);
  assert.match(app, /DROP_URI_LIST_SUMMARY/);
  // 快照必须在上传队列之前读：snapshotComposerFile 里立刻 arrayBuffer()。
  assert.match(app, /const buffer = await file\.arrayBuffer\(\)/);
  assert.match(app, /await snapshotComposerFiles\(list\)/);
  assert.ok(
    app.indexOf("snapshotComposerFiles") < app.indexOf("AttachComposerImage"),
    "文件字节必须在进入上传队列之前快照（微信临时文件可能马上失效）"
  );
  // drop / 粘贴都经 transferFiles 同时取 items 与 files。
  assert.match(app, /function transferFiles\(transfer\)/);
  assert.match(app, /for \(const item of Array\.from\(transfer\.items \|\| \[\]\)\)/);
  assert.match(app, /for \(const file of Array\.from\(transfer\.files \|\| \[\]\)\)/);
  assert.match(app, /const files = transferFiles\(event\.clipboardData\)/);
  // pending → ready 是原地替换（按 data-pending 找节点后 outerHTML），不是先删再追加。
  assert.match(app, /querySelector\?\.\(`\[data-pending="\$\{pending\.key\}"\]`\)/);
  assert.match(app, /node\.outerHTML = readyHTML/);
  assert.match(app, /composerPendingStripHTML\(composerPendingAttachments\)/);
  // 文件选择入口与粘贴入口都走同一条附件链；accept 类型表只有一份。
  assert.match(app, /elements\["composer-document-input"\]\?\.addEventListener\("change"/);
  assert.match(app, /\.accept = DOCUMENT_ACCEPT/);
  assert.match(app, /void attachComposerFiles\(files\)/);
});

test("文档 ref 进入提交参数：有文档走 SubmitToSessionWithAttachments，无文档保持旧路径", async () => {
  const app = await read("app.js");
  // 提交前从 composer 状态收集已上传文档 ref。
  assert.match(app, /const documentRefs = composerDocuments\.map\(item => String\(item\?\.ref \|\| ""\)\)\.filter\(Boolean\)/);
  // 有文档：桥面签名 sessionID, text, imageRefs, documentRefs, clientMsgID
  //（gui/bridge_session.go 的 SubmitToSessionWithAttachments）。
  assert.match(
    app,
    /invoke\(\s*"SubmitToSessionWithAttachments",\s*plan\.args\[0\], plan\.args\[1\], plan\.args\[2\], documentRefs, optimisticClientMsgID\s*\)/s
  );
  assert.match(app, /const withDocuments = plan\.rpc === "SubmitToSession" && documentRefs\.length > 0/);
  // 无文档仍走旧路径（保持兼容）。
  assert.match(app, /SubmitToSessionWithReceipt/);
  // 提交成功后清空图片与文档附件状态。
  assert.match(app, /clearComposerAttachments\(\);\s*\n\s*clearComposerDocuments\(\);/);
});
