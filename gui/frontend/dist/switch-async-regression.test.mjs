import test from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";

const app = await readFile(new URL("./app.js", import.meta.url), "utf8");

// 2026-11-14：会话切换变慢把资源管理器的 git 扫描也排在同一调用链后面。
// R9 第三步删除旧资源管理器数据面后，app.js 只剩「文件详情抽屉的工作区守卫」：
// 切换在途不动作；切完由 resumeSessionFromList 的 finally 按最终快照补一次，
// 旧根的文件详情绝不留到新根上。
test("切换在途不执行文件详情抽屉的工作区守卫", () => {
  assert.match(
    app,
    /function syncPreviewWorkspace\(snapshot\) \{[\s\S]{0,220}state\.resumingSessionID\) return/,
    "syncPreviewWorkspace 必须先看切换在途标记"
  );
  assert.equal(app.includes("syncExplorerData"), false, "旧资源管理器刷新链必须退场");
});

test("切换结束后按最终快照补一次抽屉守卫", () => {
  assert.match(
    app,
    /state\.resumingSessionID = ""[\s\S]{0,1800}syncPreviewWorkspace\(latest\)/,
    "切换完成（清位）后必须补一次工作区守卫，不能让详情停在旧根"
  );
});
