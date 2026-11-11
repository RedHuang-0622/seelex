#!/usr/bin/env bash
# 入口第一行先拦 WSL bash 误入（判据与说明见 require-git-bash.sh 本体）：
. "$(dirname "${BASH_SOURCE[0]}")/require-git-bash.sh"
# ============================================================================
# 一键启动（wi-m4-product）：板 → 宿主 → 前端，前台一条命令。
# ----------------------------------------------------------------------------
# 为什么是"一条命令"而不是一份记得住的步骤：三域常驻的启动顺序是**判据**，不是
# 习惯——板子必须先能握手（否则前端的收工口直接退化成"只断连接"），前端才起得来；
# 宿主不在这里起，是因为它归**板**调度（`turn.on` 打到没有宿主的会话上，板按需
# 拉一个 `seelex-sessiond --role=session`，见 boot/hub_launch.go 的 SessiondLauncher）。
#
# 顺序（本脚本只做这三件，多的不做）：
#   1. 产物：缺哪个说哪个（缺就调 scripts/build-dev.sh 补，**不另造一套构建**）
#   2. 板：发现 → 探测 → 没有就拉起（判定全部复用真轮子：`seelex --diagnose`）
#   3. 前端：前台跑（tui 走 split 形态：读写走板子；gui 走 mono）
#
# 判据口径：
#   - "板子可用" = `seelex --diagnose` 退出码 0（hello 通 + 兼容矩阵通 + 关键端口齐）。
#     这条探测**没有第二份实现**：脚本不认识管道名、不认识协议版本，只认一个退出码。
#   - 起不来说清楚缺什么：产物缺 → 点名产物；板 15s 内没就绪 → 贴板子日志尾巴；
#     前端起来就死 → 原样透传它的退出码。绝不"看起来跑起来了"。
#
# 用法：
#   scripts/start.sh [--frontend tui|gui] [--check] [--board-only] [--no-build]
#                    [--state-dir <dir>] [--store <path>] [--timeout <秒>]
#
#   （无参数 = 起板 + 前台跑 TUI）
#   --frontend tui|gui  前端形态（缺省 tui：与 -frontend 的缺省值同源）
#   --check             只体检：产物齐不齐、板通不通，不起任何进程（退出码可判）
#   --board-only        只起板：起来后打印诊断清单并退出（板留着继续跑）
#   --no-build          不构建：产物缺就直接失败（现场/离线时用）
#   --state-dir <dir>   板状态目录（缺省交给 boot.DefaultHubStateDir，即
#                       %AppData%\seelex\hub 或 $XDG_CONFIG_HOME/seelex/hub）
#   --store <path>      数据根里的会话目录（缺省 .seelex/sessions，与 -store 同口径）
#   --timeout <秒>      等板就绪的墙钟上限（缺省 15）
#
# 退出码：0 = 前端正常退出；2 = 参数/前置条件不满足；3 = 板没起来；前端自己的
# 非 0 退出码原样透传（它就是真原因，不要在这里改写）。
# ============================================================================
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

die() { # die <退出码> <人话...>
  local code="$1"
  shift
  echo "[start] $*" >&2
  exit "$code"
}

say() { echo "[start] $*"; }

FRONTEND="tui"
MODE="run" # run | check | board-only
ALLOW_BUILD=1
STATE_DIR="${SEELEX_HUB_STATE_DIR:-}"
STORE_PATH=".seelex/sessions"
WAIT_SECONDS=15

while (($#)); do
  case "$1" in
    --frontend)
      FRONTEND="${2:-}"
      shift 2
      ;;
    --check)
      MODE="check"
      shift
      ;;
    --board-only)
      MODE="board-only"
      shift
      ;;
    --no-build)
      ALLOW_BUILD=0
      shift
      ;;
    --state-dir)
      STATE_DIR="${2:-}"
      shift 2
      ;;
    --store)
      STORE_PATH="${2:-}"
      shift 2
      ;;
    --timeout)
      WAIT_SECONDS="${2:-}"
      shift 2
      ;;
    -h | --help)
      sed -n '2,19p' "$0"
      exit 0
      ;;
    *)
      die 2 "未知参数：$1（--help 看用法）"
      ;;
  esac
done

case "$FRONTEND" in
  tui | gui) ;;
  *) die 2 "前端形态 $FRONTEND 不在词表内（只接受 tui|gui）" ;;
esac
# --check 是**只读体检**：不构建、不起进程。缺产物就报缺什么（退出码 2），
# 让"体检"这件事在任何情况下都不产生副作用。
[[ "$MODE" == "check" ]] && ALLOW_BUILD=0
[[ "$WAIT_SECONDS" =~ ^[0-9]+$ ]] || die 2 "--timeout 要一个整数秒：$WAIT_SECONDS"

case "$(uname -s)" in
  MINGW* | MSYS* | CYGWIN*) EXE=".exe" ;;
  *) EXE="" ;;
esac

BIN_DIR="$ROOT/dist/bin"
hub_bin="$BIN_DIR/seelex-hub$EXE"
launcher="$BIN_DIR/seelex$EXE"        # 启动壳：--version / --diagnose 都在它上面
tui_bin="$BIN_DIR/seelex_tui$EXE"
gui_bin="$BIN_DIR/seelex_gui$EXE"
sessiond_bin="$BIN_DIR/seelex-sessiond$EXE"

# 状态目录只在一处定：导出 SEELEX_HUB_STATE_DIR 之后，hub / 前端驱动 / --diagnose
# 三方看到的是**同一个**目录（boot.DefaultHubStateDir 认这个环境变量）。
if [[ -n "$STATE_DIR" ]]; then
  mkdir -p "$STATE_DIR"
  export SEELEX_HUB_STATE_DIR="$STATE_DIR"
  STATE_DIR="$(cd "$STATE_DIR" && pwd)"
fi
hub_log="$(mktemp -t seelex-hub-XXXXXX.log)"
hub_pid=""
trap 'if [[ -n "$hub_pid" ]]; then say "板：停止本脚本拉起的实例（pid=$hub_pid）"; kill "$hub_pid" 2>/dev/null || true; fi' EXIT

# ---------------------------------------------------------------- 1. 产物
missing=()
for spec in "$hub_bin:seelex-hub" "$launcher:seelex" "$sessiond_bin:seelex-sessiond"; do
  file="${spec%%:*}"
  name="${spec##*:}"
  [[ -f "$file" ]] || missing+=("$name")
done
case "$FRONTEND" in
  tui) [[ -f "$tui_bin" ]] || missing+=("seelex_tui") ;;
  gui) [[ -f "$gui_bin" ]] || missing+=("seelex_gui") ;;
esac

if ((${#missing[@]})); then
  if ((ALLOW_BUILD == 0)); then
    die 2 "产物缺失（--no-build 不补）：${missing[*]} -> dist/bin/。先跑 scripts/build-dev.sh all"
  fi
  say "产物缺失：${missing[*]} -> 构建（scripts/build-dev.sh all）"
  bash "$ROOT/scripts/build-dev.sh" all || die 2 "构建失败：见上面的产物名；dist/bin 保留上一次成功产物"
  for spec in "$hub_bin:seelex-hub" "$launcher:seelex" "$sessiond_bin:seelex-sessiond" "$tui_bin:seelex_tui" "$gui_bin:seelex_gui"; do
    file="${spec%%:*}"
    [[ -f "$file" ]] || say "注意：$file 仍不存在（$([[ "$FRONTEND" == gui ]] && echo gui || echo tui) 形态可能用不到它）"
  done
fi
say "产物：dist/bin/ 就位（$("$launcher" --version | tr '\n' ' ')）"

# 只为"怎么停它"这条提示读一次 endpoint：**判定仍只认 `seelex --diagnose` 的退出码**。
# 口径与 boot.DefaultHubStateDir 一致（权威实现在 Go 里；这里只算一次路径）。
default_state_dir() {
  if [[ -n "${APPDATA:-}" ]]; then
    printf '%s/seelex/hub\n' "${APPDATA//\\//}"
  else
    printf '%s/seelex/hub\n' "${XDG_CONFIG_HOME:-$HOME/.config}"
  fi
}

board_endpoint_pid() {
  local file
  file="${STATE_DIR:-$(default_state_dir)}/hub.endpoint.json"
  [[ -f "$file" ]] || return 1
  sed -n 's/.*"pid": *\([0-9][0-9]*\).*/\1/p' "$file" | head -n 1
}

# 板子可用 = 真轮子的退出码。没有第二份探测。
board_ready() { "$launcher" --diagnose >/dev/null 2>&1; }

start_board() {
  say "板：拉起 seelex-hub（日志 $hub_log）"
  "$hub_bin" \
    ${STATE_DIR:+--state-dir="$STATE_DIR"} \
    --store-path="$STORE_PATH" \
    --exit-when-drained >>"$hub_log" 2>&1 &
  hub_pid=$!
  local waited=0
  while :; do
    if board_ready; then
      say "板：就绪（pid=$hub_pid）"
      return 0
    fi
    if ! kill -0 "$hub_pid" 2>/dev/null; then
      say "板：进程已退出，日志尾巴："
      tail -n 20 "$hub_log" >&2 || true
      die 3 "板：起不来（seelex-hub 已退出）。日志：$hub_log"
    fi
    if ((waited >= WAIT_SECONDS * 5)); then
      say "板：${WAIT_SECONDS}s 内没就绪，日志尾巴："
      tail -n 20 "$hub_log" >&2 || true
      die 3 "板：${WAIT_SECONDS}s 内没就绪（state_dir=${STATE_DIR:-默认}）。看日志：$hub_log"
    fi
    sleep 0.2
    waited=$((waited + 1))
  done
}

# ---------------------------------------------------------------- 2. 板
if board_ready; then
  say "板：复用已在跑的实例（state_dir=${STATE_DIR:-默认}）"
elif [[ "$MODE" == "check" ]]; then
  say "板：不通（--check 不启进程）——下一步：scripts/start.sh --board-only"
else
  start_board
fi

# ---------------------------------------------------------------- 3. 前端
if [[ "$MODE" == "check" ]]; then
  say "体检：产物齐全；板见上一行（--check 不起任何进程）"
  say "体检：下一步 scripts/start.sh --frontend $FRONTEND 起前台"
  exit 0
fi

say "诊断清单（关键/边缘两档）："
"$launcher" --diagnose || say "（诊断给了非 0：上面就是原因，前端不保证可用）"

if [[ "$MODE" == "board-only" ]]; then
  if [[ -z "$hub_pid" ]]; then
    say "板：复用的是别人的实例，本脚本退出后它继续跑"
  else
    endpoint_pid="$(board_endpoint_pid || true)"
    say "板：pid=${endpoint_pid:-$hub_pid} 由本脚本拉起；本脚本退出后它继续跑" \
      "（停它：Windows 用 taskkill /PID ${endpoint_pid:-$hub_pid} /F，或让它自己 --exit-when-drained）"
    hub_pid="" # 交给用户，别在 EXIT 里顺手杀了
  fi
  say "日志：$hub_log"
  exit 0
fi

# 宿主不在启动序列里：它归板调度（见文件头的顺序说明）。这一行是**读数**，
# 不是装饰——现场最容易搞错的就是"我是不是少起了一个进程"。
say "宿主：按需 —— turn.on 打到没有宿主的会话时，板会拉起 $sessiond_bin --role=session"

run_frontend() {
  case "$FRONTEND" in
    tui)
      # TUI 的两条 mono 入口已在 W8 第二步删除（wi-m5-w8-tui-legacy）：
      # 它没有"进程内装配"这条路了，形态只有 split。这里显式点名拓扑，
      # 不依赖"缺省按前端取 split"那条规则（脚本是现场的说明书，别让它随缺省漂）。
      say "前端：TUI（split 形态）——读写走板子，前台运行；Ctrl+C 退出"
      "$tui_bin" -topology=split -frontend tui
      ;;
    gui)
      say "前端：GUI（mono，引擎在本进程）——关窗口不等于会话结束这件事还没接线（W8）"
      "$gui_bin" -frontend gui
      ;;
  esac
}

code=0
run_frontend || code=$?
say "前端已退出（退出码 $code）"
exit "$code"
