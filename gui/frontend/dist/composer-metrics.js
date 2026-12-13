// composer-metrics.js —— 输入框高度与它带动的两个 CSS 变量（唯一实现）。
//
// 为什么抽出来：这段逻辑一次击键要跑三遍写成对（`height:auto` → 读 scrollHeight
// → 写 height → 读 offsetHeight → 写 --composer-h），中间每次"写后再读"都是一次
// **强制同步布局**；而 `--composer-h` 挂在 documentElement 上，每敲一个字重写一次
// 就等于每敲一个字让整页继承样式失效一次。把判据收进这里之后有三件事：
//
//   1. **只在需要时重置高度**：textarea 撑到固定高度后，`scrollHeight` 只会报告
//      内容高度或当前盒高，删字导致内容变矮时读不出来——所以"先写 auto 再读"
//      只对**变短**的输入有意义（判据是正文长度比上一次短），其余情况直接读数；
//   2. **值不变就不写**：高度与 --composer-h 都按上一次的读数比对，相同即跳过。
//      CSS 变量写入只在输入框高度真的变了时才发生；
//   3. 输出可测：`stats()` 给出最近一次的布局读数/写入次数，bench 与 node 用例
//      据此钉住"一次击键最多一次强制布局、CSS 变量最多写一次"。
//
// 它不碰任何业务状态：正文归属、草稿回填、提交路由都在各自的模块里。

// COMPOSER_MAX_HEIGHT 是输入框自增高的上限（超过就内部滚动）。与 CSS 的
// `max-height: 240px` 同一档（约 10 行正文）：这里写死是为了在 JS 里能算出
// 目标高度，改它要同步改 styles.css 的 `.composer textarea { max-height }`。
export const COMPOSER_MAX_HEIGHT = 240;

export function createComposerMetrics({
  prompt,
  composer,
  root = globalThis.document?.documentElement,
  maxHeight = COMPOSER_MAX_HEIGHT
} = {}) {
  let lastValueLength = -1;
  let lastHeight = -1;
  let lastOverflowY = "";
  let lastComposerHeight = -1;
  let reads = 0;
  let writes = 0;
  let varWrites = 0;

  // sync 同步一次（输入事件、粘贴、草稿恢复、附件增删、窗口缩放都调它；幂等）。
  function sync() {
    if (!prompt) return { height: lastHeight, composerHeight: lastComposerHeight };
    const valueLength = String(prompt.value ?? "").length;
    // 变短或清空才需要先松开高度再量（否则读到的永远是当前盒高，删字后不会缩回去）。
    // 关键修复：一旦为了重测把 height 写成 "auto"，本轮必须把测出的 `${target}px`
    // 写回去——哪怕 target === lastHeight（例如删了一个字但仍在同一行或仍超过上限），
    // 否则 `<textarea rows="1">` 会留在 `height: auto` 并瞬间塌缩成单行。
    let resetToAuto = false;
    if ((lastValueLength >= 0 && valueLength < lastValueLength) || (valueLength === 0 && prompt.style.height && prompt.style.height !== "auto")) {
      prompt.style.height = "auto";
      resetToAuto = true;
      writes += 1;
    }
    reads += 1;
    const natural = Number(prompt.scrollHeight) || 0;
    const target = Math.min(natural, maxHeight);
    if (target > 0 && (resetToAuto || target !== lastHeight || !prompt.style.height || prompt.style.height === "auto")) {
      prompt.style.height = `${target}px`;
      lastHeight = target;
      writes += 1;
    }
    const overflowY = natural > maxHeight ? "auto" : "hidden";
    if (overflowY !== lastOverflowY) {
      prompt.style.overflowY = overflowY;
      lastOverflowY = overflowY;
    }
    lastValueLength = valueLength;
    // --composer-h：输入框与贴它上沿的消息队列叠都是绝对定位浮层，对话区底部留白
    // 与队列叠的 bottom 都要知道输入框到底多高。**只在值变了才写**。
    if (composer && root?.style) {
      reads += 1;
      const composerHeight = Number(composer.offsetHeight) || 0;
      if (composerHeight > 0 && composerHeight !== lastComposerHeight) {
        root.style.setProperty("--composer-h", `${composerHeight}px`);
        lastComposerHeight = composerHeight;
        varWrites += 1;
      }
    }
    return { height: lastHeight, composerHeight: lastComposerHeight };
  }

  return {
    sync,
    stats: () => ({ reads, writes, varWrites, height: lastHeight, composerHeight: lastComposerHeight }),
    // reset 供会话切换/输入框重挂载时清基线：下一次 sync 必须重新量一次。
    reset() {
      lastValueLength = -1;
      lastHeight = -1;
      lastOverflowY = "";
      lastComposerHeight = -1;
    }
  };
}
