#!/usr/bin/env python3
"""端口普查与验收页生成（v30）。

"端口"在本仓库指四层同一身份的能力面，逐层漏斗收敛：

    契约 contract/hub/methods.go      方法名是身份（DriverToBoardMethods 等四张表）
      → 板实现 application/hub/server/methods.go   methodHandlers 白名单（ImplMethods）
      → Wails Bridge gui/*.go                     前端能调到的 PascalCase 导出方法
      → 前端字面 invoke("...")                    真正被界面使用的端口

本脚本做三件事，事实源**只读**（不复制任何一份清单）：

1. 扫端口：四层名单 + 方法名分段（域 = 第一段，动作后缀 = 最后一段）。
2. 汇总：按域、按动作后缀、按方向出计数；并把四层之间的漂移点列出来
   （契约有实现无 / 前端调 Bridge 无 / Bridge 无人调）。
3. 生成验收页 gui/frontend/dist/port-census.html：一份可直接在浏览器打开的
   静态报告（与 team-board-preview.html 同族，只消费生成时的快照）。

用法：
    python scripts/port_census.py            # 打印汇总并重写验收页
    python scripts/port_census.py --check    # 只核对验收页是否与源码一致（CI/钩子）
    python scripts/port_census.py --json     # 额外把快照打到 stdout

退出码：0 = 一致；1 = --check 发现过期；2 = 读取事实源失败。
"""

from __future__ import annotations

import argparse
import html
import json
import re
import sys
from collections import Counter, defaultdict
from dataclasses import dataclass
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
METHODS_GO = ROOT / "contract" / "hub" / "methods.go"
HANDLERS_GO = ROOT / "application" / "hub" / "server" / "methods.go"
GUI_DIR = ROOT / "gui"
REPORT = ROOT / "gui" / "frontend" / "dist" / "port-census.html"

# 前端/Bridge 的既有采集器是**同一判据**的事实源：这里 import 复用，
# 不复制第二份正则（否则两套扫描迟早漂移）。
sys.path.insert(0, str(Path(__file__).resolve().parent))
import check_gui_ports  # noqa: E402  (脚本同目录，先插路径再导入)

METHOD_CONST = re.compile(r'^\s*(Method[A-Za-z0-9_]+)\s*=\s*"([^"]+)"', re.M)
BRIDGE_METHOD = re.compile(
    r"func\s*\(\s*[A-Za-z_][A-Za-z0-9_]*\s+\*Bridge\s*\)\s*([A-Z][A-Za-z0-9_]*)\s*\("
)


@dataclass(frozen=True)
class Surface:
    """一层端口面的读数（名字 + 计数 + 方向/归属）。"""

    name: str
    methods: tuple[str, ...]


def read_text(path: Path) -> str:
    return path.read_text(encoding="utf-8", errors="replace")


def contract_constants() -> dict[str, str]:
    """方法常量名 → 线上方法名（改一个字母就是新方法，身份口径）。"""
    text = read_text(METHODS_GO)
    return dict(METHOD_CONST.findall(text))


def direction_members(text: str, func_name: str) -> list[str]:
    """读 `func XxxMethods() []string { ... }` 体内的常量名（保持声明顺序）。"""
    match = re.search(rf"func\s+{func_name}\(\)\s*\[\]string\s*\{{(.*?)\n\}}", text, re.S)
    if not match:
        raise SystemExit(f"未找到方向表 {func_name}（契约文件被改写了？）")
    seen: list[str] = []
    for name in re.findall(r"\b(Method[A-Za-z0-9_]+)\b", match.group(1)):
        if name not in seen:
            seen.append(name)
    return seen


def contract_surfaces() -> dict[str, list[str]]:
    text = read_text(METHODS_GO)
    consts = contract_constants()
    directions = {
        "driver_to_board": "DriverToBoardMethods",
        "board_to_driver": "BoardToDriverMethods",
        "host_to_board": "HostToBoardMethods",
        "board_to_host": "BoardToHostMethods",
    }
    out: dict[str, list[str]] = {}
    for direction, func in directions.items():
        out[direction] = [consts[name] for name in direction_members(text, func) if name in consts]
    return out


def implemented_surfaces() -> list[str]:
    """板实现白名单：`contracthub.MethodX: handler` 的 key 集合 + 硬编码的 hello。

    `hello` 不在 methodHandlers 里，而是 ImplementedMethods() 里硬拼进去的
    （握手是所有连接的第一条，不需要再走一次白名单查表）；这里按同一口径补上，
    否则普查会把"永远实现"的 hello 误报成缺口。
    """
    text = read_text(HANDLERS_GO)
    consts = contract_constants()
    names = ["hello"]
    for name in re.findall(r"contracthub\.(Method[A-Za-z0-9_]+)\s*:", text):
        method = consts.get(name)
        if method and method not in names:
            names.append(method)
    if not re.search(r"ImplementedMethods\(\)", text):
        raise SystemExit("板实现白名单的口径变了：methods.go 里找不到 ImplementedMethods()")
    return names


def bridge_surface() -> list[str]:
    names: set[str] = set()
    for path in sorted(GUI_DIR.glob("*.go")):
        if path.name.endswith("_test.go"):
            continue
        names.update(BRIDGE_METHOD.findall(read_text(path)))
    return sorted(names)


def split_method(method: str) -> tuple[str, str]:
    """域 = 第一段；动作后缀 = 最后一段（`dot.dispatch.create` → dot / create）。"""
    parts = method.split(".")
    if len(parts) == 1:
        return parts[0], parts[0]
    return parts[0], parts[-1]


def bridge_group(name: str) -> tuple[str, bool]:
    """Bridge 方法按首段 CamelCase 词归属；`...For` 是项目作用域变体（后缀）。"""
    match = re.match(r"[A-Z][a-z0-9]*", name)
    group = match.group(0) if match else name
    return group, name.endswith("For")


def build_snapshot() -> dict:
    contract = contract_surfaces()
    implemented = implemented_surfaces()
    bridge = bridge_surface()
    (
        frontend_methods,
        invoke_total,
        literal_calls,
        plan_rpc_calls,
        unresolved_dynamic,
        events_on,
        process_kinds,
    ) = check_gui_ports.collect_frontend()

    # 前端能调到的字面端口（composerSubmitPlan 的两个动态 rpc 已在上游补齐）。
    frontend = sorted(frontend_methods)

    driver = contract["driver_to_board"]
    implemented_set = set(implemented)
    missing_impl = [m for m in driver if m not in implemented_set]
    # 白名单覆盖**四个方向**（host.* 也在里面），所以"契约外方法"要拿四方向并集比，
    # 只比驱动→板会把 12 条宿主面误报成孤儿。
    contract_all = {m for methods in contract.values() for m in methods}
    orphan_impl = [m for m in implemented if m not in contract_all]
    missing_bridge = [m for m in frontend if m not in set(bridge)]
    bridge_only = [m for m in bridge if m not in set(frontend)]

    bridge_by_group: dict[str, list[str]] = defaultdict(list)
    bridge_for: list[str] = []
    for name in bridge:
        group, is_for = bridge_group(name)
        bridge_by_group[group].append(name)
        if is_for:
            bridge_for.append(name)

    domain_counts: dict[str, dict[str, int]] = {}
    for method in driver:
        domain, _ = split_method(method)
        bucket = domain_counts.setdefault(domain, {"contract": 0, "implemented": 0})
        bucket["contract"] += 1
        if method in implemented_set:
            bucket["implemented"] += 1

    suffix_counts: dict[str, list[str]] = defaultdict(list)
    for method in driver:
        _, suffix = split_method(method)
        suffix_counts[suffix].append(method)

    dot_ports = [m for m in driver if m.startswith("dot.")]
    dot_bridge = [m for m in bridge if m.startswith("Dot")]
    dot_frontend = [m for m in frontend if m.startswith("Dot")]

    return {
        "contract": contract,
        "implemented": sorted(implemented),
        "bridge": bridge,
        "frontend": frontend,
        "frontendStats": {
            "invoke_total": invoke_total,
            "literal": literal_calls,
            "plan_rpc": plan_rpc_calls,
            "unresolved_dynamic": unresolved_dynamic,
        },
        "events": sorted(events_on),
        "process_kinds": sorted(process_kinds),
        "drift": {
            "missing_impl": missing_impl,
            "orphan_impl": orphan_impl,
            "missing_bridge": missing_bridge,
            "bridge_only": bridge_only,
        },
        "domains": {k: domain_counts[k] for k in sorted(domain_counts)},
        "suffixes": {k: sorted(v) for k, v in sorted(suffix_counts.items())},
        "bridge_by_group": {k: sorted(v) for k, v in sorted(bridge_by_group.items())},
        "bridge_for": sorted(bridge_for),
        "dots": {
            "ports": dot_ports,
            "bridge": dot_bridge,
            "frontend": dot_frontend,
        },
    }


def summary_lines(snapshot: dict) -> list[str]:
    driver = snapshot["contract"]["driver_to_board"]
    drift = snapshot["drift"]
    lines = [
        "端口普查",
        f"  契约（驱动→板）：{len(driver)} 条"
        f" · 已实现：{len(driver) - len(drift['missing_impl'])}"
        f" · 未实现：{len(drift['missing_impl'])}",
        f"  Bridge 导出：{len(snapshot['bridge'])} 个"
        f"（前端字面调用 {len(snapshot['frontend'])} 个，"
        f"invoke 调用点 {snapshot['frontendStats']['invoke_total']}，"
        f"未解析 {snapshot['frontendStats']['unresolved_dynamic']}）",
        f"  其它方向：板→驱动 {len(snapshot['contract']['board_to_driver'])}"
        f" · 宿主→板 {len(snapshot['contract']['host_to_board'])}"
        f" · 板→宿主 {len(snapshot['contract']['board_to_host'])}",
        f"  dots 端口：契约 {len(snapshot['dots']['ports'])}"
        f" · Bridge {len(snapshot['dots']['bridge'])}"
        f" · 前端调用 {len(snapshot['dots']['frontend'])}",
    ]
    if drift["missing_impl"]:
        lines.append(f"  契约有、实现无：{', '.join(drift['missing_impl'])}")
    if drift["missing_bridge"]:
        lines.append(f"  前端调、Bridge 无：{', '.join(drift['missing_bridge'])}")
    if drift["orphan_impl"]:
        lines.append(f"  实现有、契约无：{', '.join(drift['orphan_impl'])}")
    return lines


# ── HTML 报表 ────────────────────────────────────────────────────────
# 报表是**生成物**：只消费 build_snapshot() 的快照，不读任何第二份清单；
# 样式复用应用自己的 styles.css 令牌（不复制色值）。--check 比对字节。

CSS = """
  html, body { height: auto; min-height: 100%; overflow: auto; }
  body { margin: 0; padding: 18px 20px 40px; background: var(--surface-glass); color: var(--text-strong);
         font-family: var(--font-ui); font-size: var(--text-md); }
  .wrap { max-width: 1180px; margin: 0 auto; }
  h1 { margin: 0 0 6px; font-size: var(--text-xl); }
  h2 { margin: 26px 0 8px; font-size: var(--text-lg); }
  p.lead { margin: 0 0 4px; color: var(--text-mid); font-size: var(--text-sm); }
  code { padding: 1px 4px; border: 1px solid var(--border-hairline); border-radius: var(--r-sm);
         background: var(--code-bg); font-family: var(--font-mono); font-size: var(--text-xs); }
  .cards { display: flex; flex-wrap: wrap; gap: 10px; margin: 14px 0 4px; }
  .card { flex: 1 1 190px; padding: 10px 12px; border: 1px solid var(--border); border-radius: var(--r-md);
          background: var(--panel-solid); }
  .card .k { color: var(--text-dim); font-size: var(--text-xs); }
  .card .v { margin-top: 2px; font-size: var(--text-xl); font-weight: 600; }
  .card .s { color: var(--text-mid); font-size: var(--text-xs); }
  .bad { color: var(--status-failed); }
  .ok { color: var(--status-done); }
  .warn { color: var(--status-pending, var(--status-info)); }
  table { width: 100%; border-collapse: collapse; font-size: var(--text-sm); }
  th, td { padding: 6px 8px; border-bottom: 1px solid var(--border-hairline); text-align: left;
           vertical-align: top; }
  th { color: var(--text-dim); font-size: var(--text-xs); font-weight: 600; }
  td.num { text-align: right; font-variant-numeric: tabular-nums; }
  .chips { display: flex; flex-wrap: wrap; gap: 4px; }
  .chip { display: inline-block; padding: 1px 6px; border: 1px solid var(--border-hairline);
          border-radius: var(--r-sm); background: var(--panel-solid); font-family: var(--font-mono);
          font-size: var(--text-xs); }
  .chip.miss { border-color: var(--status-failed); color: var(--status-failed); }
  .chip.nobridge { border-color: var(--status-failed); color: var(--status-failed); }
  .drift { margin: 8px 0; padding: 8px 10px; border: 1px solid var(--border);
           border-radius: var(--r-md); background: var(--panel-solid); }
  .drift h3 { margin: 0 0 4px; font-size: var(--text-sm); }
  .drift ul { margin: 0; padding-left: 18px; }
  .muted { color: var(--text-dim); }
  .toolbar { display: flex; flex-wrap: wrap; gap: 6px; align-items: center; margin: 8px 0; }
  .toolbar input { flex: 1 1 220px; padding: 5px 8px; border: 1px solid var(--border);
                   border-radius: var(--r-sm); background: var(--panel-solid); color: var(--text-strong);
                   font-family: var(--font-ui); font-size: var(--text-sm); }
  .toolbar button { padding: 4px 9px; border: 1px solid var(--border); border-radius: var(--r-sm);
                    background: transparent; color: var(--text-mid); font-family: var(--font-ui);
                    font-size: var(--text-xs); cursor: pointer; }
  .toolbar button[aria-pressed="true"] { border-color: var(--accent); color: var(--text-strong); }
  tr.hidden { display: none; }
"""

SCRIPT = """
  const input = document.getElementById("port-filter");
  const buttons = Array.from(document.querySelectorAll("[data-domain]"));
  const rows = Array.from(document.querySelectorAll("tr[data-port]"));
  let domain = "all";
  function apply() {
    const needle = (input.value || "").trim().toLowerCase();
    for (const row of rows) {
      const port = row.dataset.port;
      const hitDomain = domain === "all" || row.dataset.group === domain;
      const hitText = needle === "" || port.toLowerCase().includes(needle);
      row.classList.toggle("hidden", !(hitDomain && hitText));
    }
  }
  for (const button of buttons) {
    button.addEventListener("click", () => {
      domain = button.dataset.domain;
      for (const other of buttons) other.setAttribute("aria-pressed", String(other === button));
      apply();
    });
  }
  input.addEventListener("input", apply);
  apply();
"""


def esc(value: object) -> str:
    return html.escape(str(value), quote=True)


def chips(names: list[str], cls: str = "") -> str:
    if not names:
        return '<span class="muted">—</span>'
    return '<div class="chips">' + "".join(
        f'<span class="chip {cls}">{esc(name)}</span>' for name in names
    ) + "</div>"


def render_html(snapshot: dict) -> str:
    driver = snapshot["contract"]["driver_to_board"]
    implemented = set(snapshot["implemented"])
    bridge = set(snapshot["bridge"])
    frontend = set(snapshot["frontend"])
    drift = snapshot["drift"]

    implemented_ok = len(driver) - len(drift["missing_impl"])
    red = "bad" if drift["missing_impl"] or drift["missing_bridge"] else "ok"

    cards = [
        ("契约 · 驱动→板", len(driver), f"已实现 {implemented_ok} / 未实现 {len(drift['missing_impl'])}"),
        ("Bridge 导出", len(bridge), f"前端字面调用 {len(frontend)}"),
        ("invoke 调用点", snapshot["frontendStats"]["invoke_total"],
         f"字面 {snapshot['frontendStats']['literal']}"
         f" · 动态 {snapshot['frontendStats']['plan_rpc']}"
         f" · 未解析 {snapshot['frontendStats']['unresolved_dynamic']}"),
        ("dots 端口", len(snapshot["dots"]["ports"]),
         f"Bridge {len(snapshot['dots']['bridge'])} · 前端 {len(snapshot['dots']['frontend'])}"),
        ("契约 · 四方向总端口",
         sum(len(v) for v in snapshot["contract"].values()),
         " / ".join(f"{k} {len(v)}" for k, v in snapshot["contract"].items())),
    ]
    card_html = "".join(
        f'<div class="card"><div class="k">{esc(k)}</div>'
        f'<div class="v">{esc(v)}</div><div class="s">{esc(s)}</div></div>'
        for k, v, s in cards
    )

    drift_html = ""
    if drift["missing_impl"]:
        drift_html += (
            '<div class="drift"><h3 class="bad">契约有、实现无（调用即 METHOD_NOT_IMPLEMENTED）</h3>'
            f"<ul>{''.join(f'<li><code>{esc(m)}</code></li>' for m in drift['missing_impl'])}</ul></div>"
        )
    if drift["missing_bridge"]:
        drift_html += (
            '<div class="drift"><h3 class="bad">前端调用、Bridge 无（invoke 必抛"GUI bridge 尚未就绪"）</h3>'
            f"<ul>{''.join(f'<li><code>invoke(&quot;{esc(m)}&quot;)</code></li>' for m in drift['missing_bridge'])}</ul></div>"
        )
    if drift["orphan_impl"]:
        drift_html += (
            '<div class="drift"><h3 class="warn">实现有、契约无（协议外方法）</h3>'
            f"<ul>{''.join(f'<li><code>{esc(m)}</code></li>' for m in drift['orphan_impl'])}</ul></div>"
        )
    if not drift_html:
        drift_html = '<div class="drift"><h3 class="ok">四层一致：没有发现漂移</h3></div>'

    domain_rows = "".join(
        f'<tr><td><code>{esc(domain)}</code></td>'
        f'<td class="num">{esc(stats["contract"])}</td>'
        f'<td class="num">{esc(stats["implemented"])}</td>'
        f'<td class="num{" bad" if stats["implemented"] < stats["contract"] else ""}">'
        f'{esc(stats["contract"] - stats["implemented"])}</td></tr>'
        for domain, stats in snapshot["domains"].items()
    )

    suffix_rows = "".join(
        f'<tr><td><code>{esc(suffix)}</code></td><td class="num">{len(methods)}</td>'
        f"<td>{chips(methods)}</td></tr>"
        for suffix, methods in snapshot["suffixes"].items()
    )

    dot_rows = "".join(
        '<tr data-port="{port}" data-group="dot"><td><code>{port}</code></td>'
        '<td class="{icls}">{impl}</td></tr>'.format(
            port=esc(port),
            icls="ok" if port in implemented else "bad",
            impl="已实现" if port in implemented else "未实现",
        )
        for port in snapshot["dots"]["ports"]
    )

    port_rows = "".join(
        '<tr data-port="{port}" data-group="{domain}"><td><code>{port}</code></td>'
        '<td>{domain}</td><td>{suffix}</td><td class="{icls}">{impl}</td></tr>'.format(
            port=esc(port),
            domain=esc(split_method(port)[0]),
            suffix=esc(split_method(port)[1]),
            icls="ok" if port in implemented else "bad",
            impl="✓" if port in implemented else "✗",
        )
        for port in driver
    )

    domain_buttons = "".join(
        f'<button type="button" data-domain="{esc(domain)}" aria-pressed="{"true" if domain == "all" else "false"}">'
        f"{esc(domain)}</button>"
        for domain in ["all", *snapshot["domains"].keys()]
    )

    bridge_rows = "".join(
        f'<tr><td><code>{esc(name)}</code></td>'
        f'<td>{esc(group)}</td>'
        f'<td>{"是" if is_for else ""}</td>'
        f'<td class="{"warn" if name in frontend else "muted"}">{"前端在用" if name in frontend else "仅 Bridge"}</td></tr>'
        for group, names in snapshot["bridge_by_group"].items()
        for name in names
        for is_for in [name.endswith("For")]
    )

    events = ", ".join(f"<code>{esc(e)}</code>" for e in snapshot["events"]) or '<span class="muted">—</span>'
    kinds = ", ".join(f"<code>{esc(k)}</code>" for k in snapshot["process_kinds"]) or '<span class="muted">—</span>'

    return f"""<!doctype html>
<html lang="zh-CN" data-theme="light">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="color-scheme" content="light dark">
<title>端口普查 · 四层能力面与漂移清单</title>
<link rel="icon" href="data:,">
<link rel="stylesheet" href="./styles.css">
<style>{CSS}</style>
</head>
<body>
<div class="wrap">
  <h1>端口普查 · 四层能力面与漂移清单</h1>
  <p class="lead">生成物，勿手改：<code>python scripts/port_census.py</code>；
  一致性核对：<code>python scripts/port_census.py --check</code>。</p>
  <p class="lead">事实源：契约 <code>contract/hub/methods.go</code> → 板实现白名单
  <code>application/hub/server/methods.go</code> → Wails <code>Bridge</code>
  <code>gui/*.go</code> → 前端字面 <code>invoke(...)</code>。四层任一漂移都在下面单独点名。</p>

  <div class="cards">{card_html}</div>

  <h2>漂移清单</h2>
  {drift_html}

  <h2>按域汇总（契约 · 驱动→板）</h2>
  <table>
    <thead><tr><th>域</th><th>契约</th><th>已实现</th><th>未实现</th></tr></thead>
    <tbody>{domain_rows}</tbody>
  </table>

  <h2>按动作后缀汇总（未实现为红）</h2>
  <p class="lead">动作后缀 = 方法名最后一段（<code>dot.dispatch.create</code> → <code>create</code>）。
  同一后缀的端口共享一套幂等/错误语义，冒烟时按组看更容易发现"整组没接线"。</p>
  <table>
    <thead><tr><th>后缀</th><th>数量</th><th>端口</th></tr></thead>
    <tbody>{suffix_rows}</tbody>
  </table>

  <h2>dots 专章</h2>
  <p class="lead">新来的 dots 端口逐条列出；Bridge 与前端调用面是另外两层，不混算。</p>
  <table>
    <thead><tr><th>hub 端口</th><th>实现</th></tr></thead>
    <tbody>{dot_rows}</tbody>
  </table>
  <p class="lead">Bridge：{chips(snapshot["dots"]["bridge"])}</p>
  <p class="lead">前端字面调用：{chips(snapshot["dots"]["frontend"])}</p>

  <h2>端口的动作后缀视角（全量）</h2>
  <div class="toolbar">
    {domain_buttons}
    <input id="port-filter" type="search" placeholder="按方法名过滤（例如 dispatch / chat / session）" aria-label="按方法名过滤">
  </div>
  <table>
    <thead><tr><th>端口</th><th>域</th><th>动作后缀</th><th>实现</th></tr></thead>
    <tbody>{port_rows}</tbody>
  </table>

  <h2>Bridge 端口（PascalCase）</h2>
  <p class="lead"><code>...For</code> 是项目作用域变体（同一动作的第二份调用面，参数里多一个作用域）。</p>
  <table>
    <thead><tr><th>Bridge 方法</th><th>首词</th><th>For 变体</th><th>前端使用</th></tr></thead>
    <tbody>{bridge_rows}</tbody>
  </table>

  <h2>事件通道</h2>
  <p class="lead">EventsOn：{events}</p>
  <p class="lead">PROCESS_KINDS：{kinds}</p>
</div>
<script>{SCRIPT}</script>
</body>
</html>
"""


def write_report(snapshot: dict) -> Path:
    REPORT.parent.mkdir(parents=True, exist_ok=True)
    text = render_html(snapshot)
    with open(REPORT, "w", encoding="utf-8", newline="\n") as handle:
        handle.write(text)
    return REPORT


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--check", action="store_true", help="只核对验收页是否过期")
    parser.add_argument("--json", action="store_true", help="把快照打到 stdout")
    args = parser.parse_args()

    try:
        snapshot = build_snapshot()
    except Exception as error:  # noqa: BLE001  (事实源读不出来时给出可读结论)
        print(f"端口普查失败：{error}", file=sys.stderr)
        return 2

    if args.json:
        print(json.dumps(snapshot, ensure_ascii=False, indent=2))
        return 0

    rendered = render_html(snapshot)
    if args.check:
        if not REPORT.exists():
            print(f"验收页缺失：{REPORT.relative_to(ROOT)}（跑 python scripts/port_census.py）")
            return 1
        current = read_text(REPORT)
        if current != rendered:
            print(
                "验收页已过期："
                f"{REPORT.relative_to(ROOT)} 与源码不一致"
                "（跑 python scripts/port_census.py 重新生成）"
            )
            return 1
        print(f"端口普查一致：{REPORT.relative_to(ROOT)}")
        for line in summary_lines(snapshot)[1:]:
            print(line)
        return 0

    write_report(snapshot)
    for line in summary_lines(snapshot):
        print(line)
    print(f"已生成：{REPORT.relative_to(ROOT)}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
