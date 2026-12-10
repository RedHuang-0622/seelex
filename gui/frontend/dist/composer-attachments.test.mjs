import test from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";

const read = name => readFile(new URL(`./${name}`, import.meta.url), "utf8");

const {
  ATTACHMENT_LIMIT,
  ATTACHMENT_MAX_BYTES,
  ATTACHMENT_ACCEPT,
  DOCUMENT_ACCEPT,
  DOCUMENT_MAX_BYTES,
  DOCUMENT_SOFT_LIMIT_BYTES,
  DOCUMENT_SUMMARY,
  SUPPORTED_ATTACHMENT_SUMMARY,
  COMPOSER_DROP_DEDUPE_WINDOW_MS,
  COMPOSER_VIRTUAL_FILE_SUMMARY,
  DROP_URI_LIST_SUMMARY,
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
  composerDropDiagnostic,
  composerDropFallback,
  composerDropKey,
  composerPathFailureMessage,
  createComposerDropLedger,
  composerPendingChipHTML,
  composerPendingStripHTML,
  documentMime,
  documentIsDocument,
  documentReject,
  documentSizeNotice,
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

test("attachmentResolve 判图片 / 文档，魔数是图片的最后一道兜底", () => {
  // 微信给的空 MIME + 中文扩展名。
  assert.deepEqual(attachmentResolve({ name: "微信图片.jpg", type: "" }), { kind: "image", mime: "image/jpeg" });
  // 连扩展名都没有：只能看文件头。
  assert.deepEqual(attachmentResolve({ name: "clipboard", type: "" }, PNG_HEADER), { kind: "image", mime: "image/png" });
  assert.deepEqual(attachmentResolve({ name: "", type: "" }, WEBP_HEADER), { kind: "image", mime: "image/webp" });
  // 文档仍走扩展名兜底。
  assert.deepEqual(attachmentResolve({ name: "预算.xlsx", type: "" }), { kind: "document", mime: XLSX });
  assert.deepEqual(attachmentResolve({ name: "manual.pdf", type: "" }), { kind: "document", mime: PDF });
  // 2026-12-11：**不再有"不支持"这一格**。陌生扩展名也归文档链，只是没有类型标签。
  assert.deepEqual(attachmentResolve({ name: "setup.exe", type: "application/octet-stream" }, NOT_IMAGE), { kind: "document", mime: "" });
  assert.deepEqual(attachmentResolve({ name: "notes.txt", type: "text/plain" }), { kind: "document", mime: "text/plain" });
  // md 与代码文件必须能认（它们曾经被"支持 xlsx/docx/…"那句白名单挡在门外）。
  assert.deepEqual(attachmentResolve({ name: "子代理-生命周期与派发.md", type: "" }), { kind: "document", mime: "text/markdown" });
  assert.deepEqual(attachmentResolve({ name: "main.go", type: "" }), { kind: "document", mime: "text/plain" });
  // 没有载荷（null）不认领，避免空对象被当成一份"文档"。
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

// ── 投放降级链：Wails 原生路径 → HTML5 File → text/uri-list → 明确提示 ──────
// 微信等应用可能给"虚拟文件"（没有真实字节，也没有 CF_HDROP 路径）；OnFileDrop
// 与 HTML5 drop 也可能同时看到同一份文件。这里钉的是两条通道的去重、诊断字段与
// 最后那条人话提示——不许静默吞掉一次投放。

test("composerDropKey 用 (名字, 字节数, mtime) 认同一份文件", () => {
  assert.equal(
    composerDropKey({ name: "微信图片.png", size: 4096, lastModified: 1764749109000 }),
    documentFileKey({ name: "微信图片.png", size: 4096, lastModified: 1764749109000 })
  );
  assert.notEqual(
    composerDropKey({ name: "a.png", size: 1, lastModified: 1 }),
    composerDropKey({ name: "a.png", size: 2, lastModified: 1 })
  );
  assert.notEqual(
    composerDropKey({ name: "a.png", size: 1, lastModified: 1 }),
    composerDropKey({ name: "a.png", size: 1, lastModified: 2 })
  );
});

test("双通道去重：Wails 原生与 HTML5 同时看到同一份文件时只上传一次", () => {
  let clock = 1000;
  const ledger = createComposerDropLedger({ windowMs: COMPOSER_DROP_DEDUPE_WINDOW_MS, now: () => clock });
  const uploads = [];
  const html5 = { name: "微信图片.png", size: 4096, lastModified: 1764749109000 };
  const native = { name: "微信图片.png", size: 4096, lastModified: 1764749109000 };
  // HTML5 drop 先到（document 冒泡先于 Wails 的 window 级回调）：claim 成功才上传。
  if (ledger.claim(html5)) uploads.push("html5");
  // Wails 原生回调随后带着同一个 stat 结果：200ms 内不得再传一次。
  if (ledger.claim(native)) uploads.push("wails");
  assert.deepEqual(uploads, ["html5"], "同一份文件被两条通道看到也只能上传一次");
  // 200ms 之后用户重新拖同一份文件是重试，必须放行。
  clock += COMPOSER_DROP_DEDUPE_WINDOW_MS + 1;
  assert.equal(ledger.claim(html5), true, "超过去重窗后允许重试");
});

test("双通道去重：原生通道先 claim 时 HTML5 不再重复上传", () => {
  const ledger = createComposerDropLedger({ now: () => 2000 });
  const native = { name: "a.pdf", size: 10, lastModified: 42 };
  const html5 = { name: "a.pdf", size: 10, lastModified: 42 };
  assert.equal(ledger.claim(native), true);
  assert.equal(ledger.claim(html5), false);
});

test("投放诊断记录 types / files.length / items.length，不静默", () => {
  const diagnostic = composerDropDiagnostic({
    types: ["Files"],
    files: [],
    items: []
  });
  assert.deepEqual(diagnostic, { types: ["Files"], fileCount: 0, itemCount: 0, uriList: false });
  assert.equal(composerDropFallback({ diagnostic }), COMPOSER_VIRTUAL_FILE_SUMMARY);
  assert.match(COMPOSER_VIRTUAL_FILE_SUMMARY, /虚拟文件/);
  assert.match(COMPOSER_VIRTUAL_FILE_SUMMARY, /另存为/);

  const mixed = composerDropDiagnostic(
    { types: ["Files", "text/uri-list"], files: [{ name: "a.png" }], items: [{ kind: "file" }] },
    [{ name: "a.png" }]
  );
  assert.equal(mixed.fileCount, 1);
  assert.equal(mixed.itemCount, 1);
  assert.equal(mixed.uriList, true);
  // 有真实文件时不提示降级：附件链自己会处理。
  assert.equal(composerDropFallback({ diagnostic: mixed }), "");
  // 有可识别的工作区路径载荷时也不该误报"虚拟文件"。
  assert.equal(composerDropFallback({ diagnostic, hasWorkspacePlan: true }), "");
});

test("只有 text/uri-list 没有文件字节时给明确链接提示", () => {
  const diagnostic = composerDropDiagnostic({ types: ["text/uri-list"], files: [], items: [] });
  assert.equal(diagnostic.uriList, true);
  assert.equal(composerDropFallback({ diagnostic }), DROP_URI_LIST_SUMMARY);
  assert.match(DROP_URI_LIST_SUMMARY, /保存到本地/);
});

test("原生路径不存在 / 被占用时给出带文件名的明确提示", () => {
  assert.match(composerPathFailureMessage("微信图片.png", new Error("文件被占用")), /无法读取「微信图片\.png」/);
  assert.match(composerPathFailureMessage("微信图片.png", new Error("文件被占用")), /占用/);
  assert.match(composerPathFailureMessage("x.pdf", new Error("系统找不到指定的文件。")), /找不到/);
  assert.match(composerPathFailureMessage("", new Error("locked")), /无法读取「文件」/);
});

// ── 文档链路（xlsx / docx / pptx / pdf / csv / txt）─────────────────────────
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
  // 不认识的类型**不是**"不是文档"：它只是没有类型标签（落盘名保留原扩展名）。
  assert.equal(documentMime({ type: "", name: "setup.exe" }), "");
  // csv / txt 与原生拖拽同一范围；application/csv 归一到规范 MIME。
  assert.equal(documentMime({ type: "text/plain", name: "notes.txt" }), "text/plain");
  assert.equal(documentMime({ type: "", name: "table.CSV" }), "text/csv");
  assert.equal(documentMime({ type: "application/csv", name: "table.csv" }), "text/csv");
  // md 与代码文件：扩展名兜底（官网纯文本档的一员）。
  assert.equal(documentMime({ type: "", name: "说明.md" }), "text/markdown");
  assert.equal(documentMime({ type: "text/x-markdown", name: "a.markdown" }), "text/markdown");
  assert.equal(documentMime({ type: "", name: "main.go" }), "text/plain");
  assert.equal(documentMime(null), "");
});

test("documentIsDocument 恒为 true：任何文件都走文档链（不按扩展名拦）", () => {
  assert.equal(documentIsDocument({ type: PDF, name: "a.pdf" }), true);
  assert.equal(documentIsDocument({ type: "", name: "a.xlsx" }), true);
  assert.equal(documentIsDocument({ type: "image/png", name: "a.png" }), true);
  assert.equal(documentIsDocument({ type: "", name: "a.exe" }), true);
  assert.equal(documentIsDocument({ type: "", name: "" }), true);
});

test("documentReject 只判空文件与硬线 100 MiB（扩展名不参与）", () => {
  assert.equal(documentReject({ type: PDF, name: "a.pdf", size: 1024 }), "");
  // 陌生扩展名照收（旧实现在这里回"只支持 xlsx/…"）。
  assert.equal(documentReject({ type: "", name: "a.exe", size: 1024 }), "");
  assert.equal(documentReject({ type: "", name: "说明.md", size: 1024 }), "");
  // 硬线是唯一的按大小拒绝，边界恰好等于上限仍收。
  assert.match(documentReject({ type: PDF, name: "a.pdf", size: DOCUMENT_MAX_BYTES + 1 }), /100 MB 上限/);
  assert.equal(documentReject({ type: PDF, name: "a.pdf", size: DOCUMENT_MAX_BYTES }), "", "正好 100 MiB 仍收");
  assert.match(documentReject({ type: PDF, name: "empty.pdf", size: 0 }), /空文件/);
  // size 缺失不阻塞：真实字节由后端把关。
  assert.equal(documentReject({ type: PDF, name: "a.pdf" }), "");
});

test("软线 32 MiB 只提示不拒绝（验收第 2 条：限制以大小为主、软线生效）", () => {
  const big = { type: "text/markdown", name: "大说明.md", size: DOCUMENT_SOFT_LIMIT_BYTES + 1 };
  // 软线内：没有提示。
  assert.equal(documentSizeNotice({ type: "text/markdown", name: "小说明.md", size: DOCUMENT_SOFT_LIMIT_BYTES }), "");
  // 超过软线：有提示，但**仍然收下**（documentReject 为空串）。
  const notice = documentSizeNotice(big);
  assert.match(notice, /超过软线 32 MB/);
  assert.match(notice, /已照常附上/);
  assert.match(notice, /大说明\.md/);
  assert.equal(documentReject(big), "", "软线不得参与拒绝");
});

test("上传入口接受所有文件（*），两条入口同一条硬线", () => {
  // 入口不再按格式过滤：`*` 是"所有文件"，md / 代码文件因此能被选到。
  assert.equal(DOCUMENT_ACCEPT, "*");
  assert.equal(ATTACHMENT_ACCEPT, "*");
  // 上限：两条入口同一条硬线（100 MiB），与 Go 侧 dto.ComposerDocumentMaxBytes 同值。
  assert.equal(DOCUMENT_MAX_BYTES, 100 << 20);
  assert.equal(DOCUMENT_SOFT_LIMIT_BYTES, 32 << 20);
  assert.equal(documentReject({ type: "text/plain", name: "a.txt", size: DOCUMENT_MAX_BYTES }), "");
  assert.match(documentReject({ type: "text/plain", name: "a.txt", size: DOCUMENT_MAX_BYTES + 1 }), /100 MB 上限/);
  // 文案不再宣告"只支持六种"，而是说清"所有文件 + 软线/上限"。
  assert.match(DOCUMENT_SUMMARY, /任意文件/);
  assert.match(DOCUMENT_SUMMARY, /32 MiB/);
  assert.match(DOCUMENT_SUMMARY, /100 MiB/);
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
  const md = { name: "说明.md", type: "" };
  const pdf = { name: "d.pdf", type: PDF };
  // 2026-12-11：图片以外的**一切**都归文档链（含陌生扩展名），因此没有"不支持"那一档。
  assert.deepEqual(documentFiles([png, xlsx, exe, md, pdf]), [xlsx, exe, md, pdf]);
  assert.deepEqual(attachmentFiles([png, xlsx, exe, md, pdf]), [png]);
  assert.deepEqual(unsupportedAttachmentFiles([png, xlsx, exe, md, pdf]), []);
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
  assert.equal(documentKindLabel("text/csv"), "CSV");
  assert.equal(documentKindLabel("text/markdown"), "MD");
  assert.equal(documentKindLabel("text/plain"), "TXT");
  // 认不出的类型退到**原扩展名大写**（md / 代码文件不该显示成"未知文档"），
  // 连扩展名都没有才落到 FILE。
  assert.equal(documentKindLabel("application/octet-stream", "setup.exe"), "EXE");
  assert.equal(documentKindLabel("text/plain", "main.go"), "GO");
  assert.equal(documentKindLabel("", "说明.md"), "MD");
  assert.equal(documentKindLabel("application/octet-stream"), "FILE");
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

test("附件面文案不再宣告白名单，而是说清「所有文件 + 软线/硬线」", () => {
  // 旧文案是一句"只支持图片与六种文档"，用户拖一份 md 进来会读到它——那正是本轮
  // 要拆掉的误导。现在必须说清：图片有自己的一档，其它文件一律收下。
  assert.match(SUPPORTED_ATTACHMENT_SUMMARY, /png \/ jpeg \/ webp \/ gif \/ bmp/);
  assert.match(SUPPORTED_ATTACHMENT_SUMMARY, /按文档附件收下/);
  assert.match(SUPPORTED_ATTACHMENT_SUMMARY, /32 MiB/);
  assert.match(SUPPORTED_ATTACHMENT_SUMMARY, /100 MiB/);
  assert.doesNotMatch(SUPPORTED_ATTACHMENT_SUMMARY, /^只支持/);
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
  // read_file 指令，字节永远到不了后端。claimedFiles = 过了双通道账本的那批。
  const claim = app.indexOf("void attachComposerFiles(claimedFiles)");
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
  assert.match(app, /\.accept = ATTACHMENT_ACCEPT/);
  assert.match(app, /void attachComposerFiles\(files\)/);
});

test("文件按钮走与拖拽相同的路径链路，非 Wails 预览退回字节输入", async () => {
  const app = await read("app.js");
  // 桌面端：原生对话框给绝对路径 → 与拖拽共用 attachComposerPaths（同一个
  // Inspect→claim→AttachComposerPath 链，不新开第二条上传实现）。
  assert.match(app, /invoke\("PickComposerFiles"\)/);
  assert.match(app, /await attachComposerPaths\(paths\)/);
  // 非 Wails 预览：退回 <input type=file> 的字节通道。
  assert.match(app, /composer-document-input"\]\?\.click\(\)/);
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

test("Wails 原生投放接线：drop-target + OnFileDrop + Inspect/Attach 两个桥面", async () => {
  const app = await read("app.js");
  // 输入框（及其子元素）必须声明 Wails 的投放目标，否则原生回调会被 runtime 过滤掉。
  assert.match(app, /setProperty\("--wails-drop-target", "drop"\)/);
  // 原生投放：先 OnFileDrop，再 Inspect（拿 name/size/mtime 去重），最后才 Attach。
  assert.match(app, /\.OnFileDrop\?\.\(|\.OnFileDrop\(/);
  assert.match(app, /invoke\("InspectComposerPath", path\)/);
  assert.match(app, /invoke\("AttachComposerPath", sessionID, path\)/);
  // 双通道去重必须发生在 AttachComposerPath 之前（否则已经上传了第二份）。
  assert.ok(
    app.indexOf("composerDropLedger.claim") < app.indexOf('invoke("AttachComposerPath"'),
    "原生路径必须先 claim 再去重"
  );
  // HTML5 通道也要 claim：两条通道争同一份文件时只有一个赢家。
  assert.match(app, /composerDropLedger\.claim\(file\)/);
  // 诊断字段（types / files.length / items.length）确实被读取并输出。
  assert.match(app, /composerDropDiagnostic\(transfer/);
  assert.match(app, /\[composer-drop\]/);
});

test("原生路径文档不复用前端 M1 闸门：类型/大小由 dto 判，UI 只挡重复", async () => {
  const app = await read("app.js");
  const start = app.indexOf("async function attachComposerPath(");
  const end = app.indexOf("// fileNameOfPath", start);
  assert.ok(start > 0 && end > start, "attachComposerPath 必须在场");
  const body = app.slice(start, end);
  // 原生路径的类型/大小已由桥面按 dto + 输入框 32 MiB 上限判过；前端
  // documentReject 若再跑一次，会把桥面刚接受的同一种文件（csv/txt 等）又拒掉。
  assert.doesNotMatch(body, /documentReject\(file\)/);
  assert.match(body, /documentIsDuplicate\(file, composerDocuments\)/);
});

test("文档边界：消息只带 ref/元数据，不把 docx/xlsx/pptx 字节内联进正文", async () => {
  const app = await read("app.js");
  const submit = app.indexOf("SubmitToSessionWithAttachments");
  assert.ok(submit > 0);
  // 提交只传 documentRefs（ref 列表），没有任何 base64 / bytes 参数。
  assert.match(app, /documentRefs, optimisticClientMsgID/);
  assert.doesNotMatch(
    app.slice(submit, submit + 500),
    /base64|\.bytes|Data:/,
    "消息提交参数里不能出现文档字节"
  );
});
