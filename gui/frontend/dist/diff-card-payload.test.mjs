import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

// 这一份钉的是**跨语言接缝**，不是渲染细节（渲染 → diff-view.test.mjs；接线纪律 →
// diff-channel-wiring.test.mjs）：审批卡拿到的是 boot 产出的 `diff_paths`，后端类型是
// []string（contract/protocol/interaction.go，json 标签 diff_paths），前端要把它掰成
// dto.WorkspaceDiffTarget（json `path`）。三段形状一旦漂移，卡片就有 diff 区、里面永远
// 空白——没有任何编译期信号拦住它。所以这里连类型声明一起对照，不靠"看起来对"。

const read = relative => readFile(new URL(`./${relative}`, import.meta.url), "utf8");
const repoRead = relative => readFile(new URL(`../../../${relative}`, import.meta.url), "utf8");

const asModule = source => `data:text/javascript;base64,${Buffer.from(source).toString("base64")}`;
const componentsURL = asModule(
  (await read("./components.js"))
    .replace('"./markdown.js"', '"data:text/javascript,export%20const%20renderMarkdown%3D(s)%3D%3Es%3B"')
    .replace('"./tool-presenters.js"', `"${new URL("./tool-presenters.js", import.meta.url).href}"`).replace('"./tool-permission-icon.js"', `"${new URL("./tool-permission-icon.js", import.meta.url).href}"`).replace('"./icon-registry.js"', `"${new URL("./icon-registry.js", import.meta.url).href}"`).replace('"./composer-attachments.js"', `"${new URL("./composer-attachments.js", import.meta.url).href}"`)
    .replace('"./async-notice.js"', `"${new URL("./async-notice.js", import.meta.url).href}"`)
  .replace('"./queue-lifecycle.js"', `"${new URL("./queue-lifecycle.js", import.meta.url).href}"`)
);
const view = await import(asModule((await read("diff-view.js")).replace('"./components.js"', `"${componentsURL}"`)));

test("契约三段的形状对得上：[]string → { path } → dto.WorkspaceDiffTarget", async () => {
  const protocol = await repoRead("contract/protocol/interaction.go");
  assert.match(protocol, /DiffPaths\s+\[\]string\s+`json:"diff_paths,omitempty"`/);
  const dto = await repoRead("contract/dto/gitdiff.go");
  assert.match(dto, /Path\s+string\s+`json:"path"`/);
  // 形状归一化只有一处：app.js 的卡片落点调它，不自己再掰一次。
  const app = await read("app.js");
  assert.equal(app.includes(".map(path => ({ path }))"), false, "app.js 不该自己再掰一次形状");
  assert.match(app, /const targets = diffTargetsFromInteraction\(interaction\);/);
  assert.match(app, /import \{ diffSummaryText, diffTargetsFromInteraction, normalizeDiffResult, renderDiffHTML \}/);
});

test("diffTargetsFromInteraction 只把真字符串收成目标", () => {
  assert.deepEqual(view.diffTargetsFromInteraction({ diff_paths: ["src/main.go", "a b.txt"] }), [
    { path: "src/main.go" },
    { path: "a b.txt" }
  ]);
  // 噪声不进目标：null / 数字 / 空串 / 空白串 / 对象 / 非数组 / 缺字段。
  // （后端对空路径直接报错，让整批拿不到结果——所以这道门必须在发请求之前就关。）
  assert.deepEqual(view.diffTargetsFromInteraction({ diff_paths: [null, 3, "", "  ", { path: "x" }] }), []);
  assert.deepEqual(view.diffTargetsFromInteraction({ diff_paths: "src/main.go" }), []);
  assert.deepEqual(view.diffTargetsFromInteraction(null), []);
});

test("审批卡载荷 → 目标 → 渲染：卡片上直接看得到 +/-，过滤与截断都显式", () => {
  const interaction = {
    id: "i-1",
    kind: "approval",
    tool_name: "write_file",
    diff_paths: ["src/main.go", "big.txt"]
  };
  const targets = view.diffTargetsFromInteraction(interaction);
  assert.deepEqual(targets, [{ path: "src/main.go" }, { path: "big.txt" }]);

  // 后端（store/workspace.GitDiff）对这两个目标的返回形状 → 卡片 HTML。
  // 未跟踪条目不回显 old_path：store 侧对未跟踪文件会清空它（没有旧侧参与比较，
  // 见 store/workspace/gitdiff_test.go 的 UntrackedWithOldPath 用例），这里照着
  // 后端实际会发的形状喂。
  const html = view.renderDiffHTML(view.normalizeDiffResult({
    diffs: [
      {
        path: "src/main.go",
        origin: "head",
        text: "@@ -1 +1 @@\n-old\n+new\n",
        lines: 3,
        bytes: 21,
        truncated: false,
        binary: false
      },
      {
        path: "big.txt",
        origin: "untracked",
        text: "line\n",
        lines: 1,
        bytes: 5,
        truncated: true,
        binary: false
      }
    ],
    filtered: 1,
    truncated: false,
    limit_lines: 400,
    limit_bytes: 262144
  }));

  // 判据 1：卡片上直接看得到补丁（不用先同意）
  assert.match(html, /class="diff-path">src\/main\.go</);
  assert.match(html, /class="diff-line is-del">-old</);
  assert.match(html, /class="diff-line is-add">\+new</);
  // 判据 2/3：过滤与截断都显式，不静默丢内容
  assert.match(html, /另有 1 条未展示（敏感路径或工作区之外）/);
  assert.match(html, /已截断/);
  assert.match(html, /未跟踪文件（与空文件比）/);
});
