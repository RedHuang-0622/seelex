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
  attachmentFiles,
  attachmentReject,
  attachmentName,
  attachmentAdd,
  attachmentRemove,
  attachmentChipHTML,
  attachmentStripHTML,
  attachmentThumbUrl,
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

test("app.js 接线：文档先认领再走上传统，上传走 AttachComposerDocument 固定桥面", async () => {
  const app = await read("app.js");
  // 固定桥面签名：invoke("AttachComposerDocument", sessionID, name, mimeType, base64)。
  assert.match(
    app,
    /invoke\("AttachComposerDocument", sessionID, documentName\(file\), documentMime\(file\), base64\)/,
    "文档上传必须按 S0 冻结的桥面签名调用"
  );
  // 投放时文档链路必须先于工作区路径链路认领（否则一份 .pdf 会变成一条 read_file
  // 指令，bytes 永远到不了后端）。
  const dropClaim = app.indexOf("hasComposerDocuments");
  const dropPlan = app.indexOf("dropPlan({ paths: dropPaths");
  assert.ok(dropClaim > 0 && dropPlan > 0, "投放处理两段都必须在场");
  assert.ok(dropClaim < dropPlan, "文档认领必须排在 dropPlan 之前");
  // 文件选择入口与粘贴入口都走文档判据；accept 类型表只有一份。
  assert.match(app, /elements\["composer-document-input"\]\?\.addEventListener\("change"/);
  assert.match(app, /\.accept = DOCUMENT_ACCEPT/);
  assert.match(app, /documentFiles\(/);
  // SubmitToSession 的提交逻辑本批不动：文档 ref 不随消息提交。
  assert.match(app, /composerSubmitPlan\(\{ text, viewedSessionID:/);
  assert.match(app, /SubmitToSession/);
});
