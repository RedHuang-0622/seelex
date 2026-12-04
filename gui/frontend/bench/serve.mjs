// 静态文件服务（基准台架专用）：把 gui/frontend 当根目录，这样 /dist/*.js 的
// 相对 import 与浏览器实际加载路径完全一致（否则 ES module 的 import 解析会与
// 生产不同，测出来的就不是同一份模块图）。
import http from "node:http";
import { readFile } from "node:fs/promises";
import { extname, join, normalize } from "node:path";
import { fileURLToPath } from "node:url";

const ROOT = fileURLToPath(new URL("..", import.meta.url));

const TYPES = {
  ".html": "text/html; charset=utf-8",
  ".js": "text/javascript; charset=utf-8",
  ".mjs": "text/javascript; charset=utf-8",
  ".css": "text/css; charset=utf-8",
  ".json": "application/json; charset=utf-8",
  ".svg": "image/svg+xml",
  ".woff2": "font/woff2",
  ".png": "image/png"
};

export function startServer(rootDir = ROOT) {
  const server = http.createServer(async (request, response) => {
    try {
      const url = new URL(request.url, "http://127.0.0.1");
      let rel = normalize(decodeURIComponent(url.pathname)).replace(/\\/g, "/");
      rel = rel.replace(/^(\.\.\/)+/, "").replace(/^\/+/, "");
      const file = join(rootDir, rel === "" ? "bench/bench.html" : rel);
      const body = await readFile(file);
      response.writeHead(200, {
        "content-type": TYPES[extname(file).toLowerCase()] || "application/octet-stream",
        // 台架必须测"当前工作树的那一份代码"：任何缓存都会让前后对比失效。
        "cache-control": "no-store"
      });
      response.end(body);
    } catch {
      response.writeHead(404, { "content-type": "text/plain; charset=utf-8" });
      response.end(`not found: ${request.url}`);
    }
  });
  return new Promise(resolve => {
    server.listen(0, "127.0.0.1", () => resolve({ server, port: server.address().port }));
  });
}
