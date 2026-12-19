#!/usr/bin/env node
/**
 * render_diagram.mjs — 用 @mermaid-js/mermaid-cli 把 Mermaid 图渲染为 SVG / PNG / PDF。
 *
 * 设计要点：
 *  - 不把 mermaid-cli 作为本地依赖提交进仓库，统一用 `npx -y` 临时解析；
 *  - mermaid-cli 自带 ELK 布局引擎，仓库里不需要再放本地 ELK bundle；
 *  - `--help` 不触发 npx，缺 Node/网络时也能看到安装指引；
 *  - 缺 npx、输入不存在、渲染失败都返回非零退出码，并打印可执行的修复命令。
 *
 * 用法：
 *   node scripts/render_diagram.mjs --input flow.mmd --output flow.svg
 *   node scripts/render_diagram.mjs --input flow.mmd --format png --theme dark --width 1600
 *   node scripts/render_diagram.mjs --input report.md --output assets/report.pdf
 */

import { spawnSync } from "node:child_process";
import { existsSync, mkdirSync, statSync } from "node:fs";
import path from "node:path";
import process from "node:process";

const SUPPORTED_FORMATS = ["svg", "png", "pdf"];
const SUPPORTED_THEMES = ["default", "neutral", "dark", "forest"];
const SUPPORTED_INPUT_EXT = [".mmd", ".md"];

const HELP = `Usage: node scripts/render_diagram.mjs --input <file> [options]

把 .mmd 或 .md（其中的 Mermaid 代码块）渲染为图片。

必选参数:
  -i, --input <file>        输入文件，支持 .mmd / .md
  -o, --output <file>       输出文件；省略时写到输入文件旁，默认 <name>.svg
  -f, --format <fmt>        svg | png | pdf（默认由输出扩展名推导，否则 svg）
  -t, --theme <theme>       default | neutral | dark | forest（默认 default）
  -w, --width <px>          页面宽度，正整数（例如 1600）
  -b, --background <color>  背景色（默认 #FFFFFF）
  -h, --help                显示本帮助并退出

依赖:
  Node.js 与 npx（随 npm 提供）。首次运行 \`npx -y @mermaid-js/mermaid-cli\` 会
  下载 mermaid-cli 与 Chromium，需要网络；离线环境请预装：
      npm install -g @mermaid-js/mermaid-cli
      # 或指定已有浏览器：
      PUPPETEER_EXECUTABLE_PATH=/path/to/chrome npx -y @mermaid-js/mermaid-cli ...
  mermaid-cli 内置 ELK 布局引擎，不需要仓库里额外提供 ELK bundle。

示例:
  node scripts/render_diagram.mjs --input flow.mmd --output flow.svg
  node scripts/render_diagram.mjs -i flow.mmd -f png -t dark -w 1600
  node scripts/render_diagram.mjs -i docs/report.md -o assets/report.pdf
`;

function fail(message, code = 2) {
  console.error(`[ERROR] ${message}`);
  process.exit(code);
}

function parseArgs(argv) {
  const options = {
    input: null,
    output: null,
    format: null,
    theme: "default",
    width: null,
    background: "#FFFFFF",
    help: false,
  };

  const valueFlags = new Map([
    ["-i", "input"],
    ["--input", "input"],
    ["-o", "output"],
    ["--output", "output"],
    ["-f", "format"],
    ["--format", "format"],
    ["-t", "theme"],
    ["--theme", "theme"],
    ["-w", "width"],
    ["--width", "width"],
    ["-b", "background"],
    ["--background", "background"],
  ]);

  for (let index = 0; index < argv.length; index += 1) {
    const token = argv[index];
    if (token === "-h" || token === "--help") {
      options.help = true;
      continue;
    }
    if (token.startsWith("--") && token.includes("=")) {
      const [flag, ...rest] = token.split("=");
      const key = valueFlags.get(flag);
      if (!key) fail(`未知参数 ${flag}；用 --help 查看用法`);
      options[key] = rest.join("=");
      continue;
    }
    const key = valueFlags.get(token);
    if (!key) fail(`未知参数 ${token}；用 --help 查看用法`);
    const value = argv[index + 1];
    if (value === undefined || value.startsWith("-")) {
      fail(`参数 ${token} 缺少取值`);
    }
    options[key] = value;
    index += 1;
  }
  return options;
}

function resolveFormat(options) {
  if (options.format) {
    const format = options.format.toLowerCase();
    if (!SUPPORTED_FORMATS.includes(format)) {
      fail(`--format 只支持 ${SUPPORTED_FORMATS.join(" / ")}，收到 ${options.format}`);
    }
    return format;
  }
  if (options.output) {
    const ext = path.extname(options.output).replace(".", "").toLowerCase();
    if (SUPPORTED_FORMATS.includes(ext)) return ext;
  }
  return "svg";
}

function resolveOutput(input, options, format) {
  let output = options.output;
  if (!output) {
    const parsed = path.parse(input);
    output = path.join(parsed.dir || ".", `${parsed.name}.${format}`);
  } else if (!path.extname(output)) {
    output = `${output}.${format}`;
  }
  return path.resolve(output);
}

function quoteForWindowsShell(value) {
  const text = String(value);
  if (!/[\s"]/u.test(text)) return text;
  return `"${text.replace(/"/g, '\\"')}"`;
}

function runNpx(args, { capture = false } = {}) {
  if (process.platform === "win32") {
    const commandLine = ["npx", ...args].map(quoteForWindowsShell).join(" ");
    return spawnSync(commandLine, [], {
      shell: true,
      stdio: capture ? "pipe" : "inherit",
      encoding: "utf8",
    });
  }
  return spawnSync("npx", args, {
    stdio: capture ? "pipe" : "inherit",
    encoding: "utf8",
  });
}

function ensureNpxAvailable() {
  const probe = runNpx(["--version"], { capture: true });
  if (probe.error && probe.error.code === "ENOENT") {
    fail(
      "找不到 npx。请安装 Node.js（含 npm/npx）：https://nodejs.org/\n" +
        "  安装后验证：node --version && npx --version",
      127,
    );
  }
  if (probe.status !== 0) {
    const stderr = (probe.stderr || "").trim();
    fail(
      "npx 不可用" + (stderr ? `：${stderr}` : "") + "\n" +
        "  请安装 Node.js（含 npm/npx）：https://nodejs.org/",
      127,
    );
  }
}

function main() {
  const options = parseArgs(process.argv.slice(2));
  if (options.help) {
    process.stdout.write(HELP);
    return;
  }
  if (!options.input) {
    fail("缺少 --input；用 --help 查看用法");
  }

  const input = path.resolve(options.input);
  if (!existsSync(input) || !statSync(input).isFile()) {
    fail(`输入文件不存在：${options.input}`);
  }
  const inputExt = path.extname(input).toLowerCase();
  if (!SUPPORTED_INPUT_EXT.includes(inputExt)) {
    fail(`输入必须是 .mmd 或 .md，收到 ${inputExt || "(无扩展名)"}`);
  }

  if (!SUPPORTED_THEMES.includes(options.theme)) {
    fail(`--theme 只支持 ${SUPPORTED_THEMES.join(" / ")}，收到 ${options.theme}`);
  }

  if (options.width !== null) {
    if (!/^\d+$/u.test(options.width) || Number(options.width) <= 0) {
      fail(`--width 必须是正整数，收到 ${options.width}`);
    }
  }

  const format = resolveFormat(options);
  const output = resolveOutput(input, options, format);
  mkdirSync(path.dirname(output), { recursive: true });

  ensureNpxAvailable();

  const mmdcArgs = [
    "-y",
    "@mermaid-js/mermaid-cli",
    "-i",
    input,
    "-o",
    output,
    "-t",
    options.theme,
    "-b",
    options.background,
  ];
  if (options.width !== null) {
    mmdcArgs.push("-w", String(options.width));
  }

  const result = runNpx(mmdcArgs);
  if (result.error) {
    if (result.error.code === "ENOENT") {
      fail(
        "找不到 npx。请安装 Node.js（含 npm/npx）：https://nodejs.org/",
        127,
      );
    }
    fail(`启动 mermaid-cli 失败：${result.error.message}`, 1);
  }
  if (result.status !== 0) {
    console.error(
      `[ERROR] mermaid-cli 渲染失败（退出码 ${result.status}）。\n` +
        "  常见原因：首次运行需要下载 Chromium / 无网络 / Mermaid 语法错误。\n" +
        "  修复：npm install -g @mermaid-js/mermaid-cli\n" +
        "       或设置 PUPPETEER_EXECUTABLE_PATH 指向已有 Chrome/Chromium。",
    );
    process.exit(result.status || 1);
  }

  console.log(`[OK] ${path.relative(process.cwd(), input)} -> ${output}`);
}

main();
