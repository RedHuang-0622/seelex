// permission-profile.test.mjs — 权限 v2 四模式的前端纯计算口径回归。
//
// 钉住四件事（旧 permission-tier.test.mjs 随档位面退场，被本文件取代）：
//   1. 四模式 id 与**非升序**展示顺序（plan 在 auto_high 之后：读更宽、写更严）；
//   2. 当前模式只认 runtime.permission_profile，缺失/未识别 fail-closed 到 confirm；
//   3. 标签/说明唯一来源是快照目录 permission_profiles——目录缺失时只显示 id，
//      前端不写死任何中文模式名；
//   4. 「允许操作电脑」开关只有 full 下真正生效，但模型层不负责隐藏它。

import test from "node:test";
import assert from "node:assert/strict";
import {
  currentProfile,
  desktopToggleAppliesTo,
  isValidProfile,
  profileHint,
  profileOptions,
  profileOrder
} from "./permission-profile.js";

// 与后端 dto.PermissionProfiles() 同形的目录（测试里手写，正是不想在前端复制一份）。
const CATALOG = [
  { id: "confirm", label: "变更前确认", short: "确认", description: "项目写、命令与桌面操作都要先问；只读免审（默认）" },
  { id: "auto_high", label: "自主编辑", short: "自主", description: "项目文件写免问；高风险命令、桌面与对外操作仍先问" },
  { id: "plan", label: "计划模式", short: "计划", description: "只读与提方案；任何改动、执行或桌面操作都拒绝" },
  { id: "full", label: "完全访问", short: "完全", description: "全部能力放行；是否可操作电脑由独立开关决定" }
];

test("four profiles keep the non-ascending display order", () => {
  assert.deepEqual(profileOrder(), ["confirm", "auto_high", "plan", "full"]);
  // plan 不是"比 auto_high 更宽"：读更宽、写更严，所以显示顺序刻意不按自动度升序。
  assert.ok(profileOrder().indexOf("plan") > profileOrder().indexOf("auto_high"));
  assert.ok(profileOrder().indexOf("full") === profileOrder().length - 1);
});

test("only the four contract ids are valid", () => {
  for (const id of profileOrder()) assert.equal(isValidProfile(id), true, id);
  for (const bad of ["", "manual", "edit", "auto", "FULL", null, undefined, 42, {}]) {
    assert.equal(isValidProfile(bad), false, String(bad));
  }
});

test("catalog comes from the backend projection and drops unusable entries", () => {
  // 目录只经 profileOptions / profileHint 两个对外口径读取；脏条目被丢掉的证据是
  // "选项仍是四个固定 id、标签回退 id"，而不是漏出 undefined 标签。
  assert.deepEqual(
    profileOptions({ permission_profiles: CATALOG }).map(item => item.id),
    ["confirm", "auto_high", "plan", "full"]
  );
  assert.deepEqual(profileOptions({}).map(item => item.id), ["confirm", "auto_high", "plan", "full"]);
  assert.deepEqual(profileOptions({ permission_profiles: "nope" }).map(item => item.label), ["confirm", "auto_high", "plan", "full"]);
  assert.deepEqual(
    profileOptions({ permission_profiles: [null, {}, { label: "缺 id" }] }).map(item => item.label),
    ["confirm", "auto_high", "plan", "full"],
    "缺 id 的目录项不得变成空白标签"
  );
  assert.equal(profileHint("plan", { permission_profiles: [null, {}, { label: "缺 id" }] }), "");
});

test("current profile reads permission_profile and fails closed to confirm", () => {
  assert.equal(currentProfile({ permission_profile: "plan" }), "plan");
  assert.equal(currentProfile({ permission_profile: "full" }), "full");
  // 缺失 / 未识别 = confirm（最保守），不回退到 full，也不读旧 full_access 二元位。
  assert.equal(currentProfile({}), "confirm");
  assert.equal(currentProfile({ permission_profile: "", full_access: true }), "confirm");
  assert.equal(currentProfile({ permission_profile: "auto", full_access: true }), "confirm");
});

test("options use the backend labels and always render the fixed four ids", () => {
  const options = profileOptions({ permission_profiles: CATALOG, permission_profile: "plan" });
  assert.deepEqual(options.map(item => item.id), ["confirm", "auto_high", "plan", "full"]);
  assert.deepEqual(options.map(item => item.active), [false, false, true, false]);
  assert.deepEqual(options.map(item => item.short), ["确认", "自主", "计划", "完全"]);
  assert.equal(options[1].label, "自主编辑");
  // 目录缺失（裸宿主 / 旧后端）：仍是四个可点的 id，标签回退 id，不编造中文名。
  const fallback = profileOptions({});
  assert.deepEqual(fallback.map(item => item.id), ["confirm", "auto_high", "plan", "full"]);
  assert.deepEqual(fallback.map(item => item.label), ["confirm", "auto_high", "plan", "full"]);
  assert.deepEqual(fallback.map(item => item.active), [true, false, false, false]);
  // 目录只有部分条目：缺的仍按 id 补位，不缺的用后端标签。
  const partial = profileOptions({ permission_profiles: [{ id: "plan", label: "计划模式", short: "计划" }], permission_profile: "plan" });
  assert.deepEqual(partial.map(item => item.label), ["confirm", "auto_high", "计划模式", "full"]);
});

test("desktop toggle only applies to full but stays representable for every profile", () => {
  assert.equal(desktopToggleAppliesTo("full"), true);
  for (const id of ["confirm", "auto_high", "plan", "manual", ""]) {
    assert.equal(desktopToggleAppliesTo(id), false, String(id));
  }
});

test("hints come from the snapshot catalog, never from hardcoded frontend copy", () => {
  const runtime = { permission_profiles: CATALOG };
  assert.equal(profileHint("plan", runtime), "只读与提方案；任何改动、执行或桌面操作都拒绝");
  assert.equal(profileHint("full", runtime), "全部能力放行；是否可操作电脑由独立开关决定");
  // 目录缺失 / 未识别的模式 → 空串：调用方据此不显示说明，而不是显示第二套文案。
  assert.equal(profileHint("plan", {}), "");
  assert.equal(profileHint("nope", runtime), "");
});
