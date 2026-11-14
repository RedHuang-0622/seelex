import test from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";

const app = await readFile(new URL("./app.js", import.meta.url), "utf8");

// 2026-11-14：会话切换变慢把资源管理器的 git 扫描也排在同一调用链后面。
// 纪律：切换在途不启动 git 数据面；切完由 resumeSessionFromList 的 finally 补一次。
test("切换在途不启动资源管理器 git 扫描", () => {
  assert.match(
    app,
    /function syncExplorerData\(snapshot, running\) \{[\s\S]{0,260}state\.resumingSessionID\) return/,
    "syncExplorerData 必须先看切换在途标记，不能和 ResumeSession 抢宿主调用链"
  );
});

test("切换结束后补一次资源管理器数据面", () => {
  assert.match(
    app,
    /state\.resumingSessionID = ""[\s\S]{0,1800}syncExplorerData\(latest/,
    "切换完成（清位）后必须补一次资源管理器刷新，不能让面板停在旧根"
  );
});

test("角色表为空时给出 accounts.yaml 检查提示", () => {
  assert.match(
    app,
    /permissionRoleRows\.length === 0[\s\S]{0,220}config\/accounts\.yaml/,
    "临时目录缺 accounts.yaml 时，设置面板要说明角色表为空的原因"
  );
});
