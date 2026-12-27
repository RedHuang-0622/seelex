#!/usr/bin/env bash
# 入口第一行先拦 WSL bash 误入（判据与说明见 require-git-bash.sh 本体）：
. "$(dirname "${BASH_SOURCE[0]}")/require-git-bash.sh"
# ============================================================================
# 五产物构建（wi-p4-build / P3 launcher，实施规格 D6 / D18）
# ----------------------------------------------------------------------------
# 产物真身一律落 dist/bin/（scripts/build-layout.ps1 的 P0 "bin" 分区）：
#   seelex.exe           TUI 产物（组合根 ./infra/tui，-tags tui；2026-11-21 mono
#                        退役，发布链 seelex.exe 与 seelex_tui.exe 同根）
#   seelex_tui.exe       TUI 控制台（build tag `tui`，组合根 ./infra/tui）
#   seelex_gui.exe       GUI（-tags gui,desktop,production + -H windowsgui，
#                        组合根 ./infra/gui）
#   seelex-hub.exe       常驻 hub
#   seelex-sessiond.exe  会话执行体（WorkerAgent / 工程会话）
#   seelex-dot-sessiond.exe  Dot 纯聊天管家宿主（v30 D8：工具面零代码读写）
#   seelex-memoryd.exe   异步记忆收敛守护进程（Memory System v2）
#   seelex_gui_split.exe / seelex_tui_split.exe
#                        guidev 根目录 split 启动项的源产物（同一份
#                        infra/startup-launcher 编译两次）
# 旧路径 dist/dev/seelex.exe、dist/seelex-gui-dev/seelex-gui.exe 仍按原路径产出
# （过渡期两个版本周期），但**不再是同一份字节的复制**：它们是 D18 的薄启动器
# （infra/legacy-launcher），打印一行迁移提示后把 argv/环境/工作目录/退出码原样
# 转发给 dist/bin 里的新产物。复制出来的旧二进制"看着完全合法"（能跑、版本号也
# 一样），没人会发现自己还在打旧路径，过渡期一删就集体爆；转发壳则每次都在提醒。
# 壳里没有任何业务逻辑，因此**不存在版本漂移**，也不需要重新编译四个产物。
#
# 产物组（post-commit 按本次提交触及的路径只建受影响的那组，见 .githooks/post-commit）：
#   launcher  -> seelex（TUI 产物；2026-11-21 mono 退役，发布链指向 infra/tui，
#                P3 起与 services 同属"编排面"，改 infra/tui 或它装配的 boot 层才重建）
#   tui       -> seelex_tui（tags=tui；+ 旧路径 dist/dev/seelex.exe）
#   services  -> seelex-hub + seelex-sessiond（dot-sessiond 走独立组）
#   dot-sessiond -> seelex-dot-sessiond
#   gui       -> seelex_gui（+ 旧路径 dist/seelex-gui-dev/seelex-gui.exe，
#                以及包内 config/ 与 plugins/ 同步）
#   startup   -> split 启动项 exe（guidev 根的 Seelex GUI/TUI (Split).exe）
#
# 用法：scripts/build-dev.sh [all|launcher|tui|services|gui|startup ...]
#       （all = launcher tui hub sessiond dot-sessiond gui startup）
#       环境变量 SEELEX_BUILD_PARTS="services,gui" 等价；不传 = all。
#       未知组直接非 0 退出（静默忽略会把"只建服务端"变成"什么都没建"）。
#
# 两条纪律（2026-11-02 补，都是"半成品"事故的防线）：
#   1) 先编译到 `<产物>.new.<pid>` 暂存，**全部成功后才一起 mv 到位**：一次调用里
#      不会出现"hub 已换、sessiond 还是旧的、两者却印同一个 Version" —— 那正是
#      D25 要防的版本漂移，只是从跨次改成了同次。
#   2) 任一产物失败 → 打印失败产物名、非 0 退出、删掉全部暂存文件，dist/bin 里的
#      上一次成功产物**原样保留**。绝不静默留半成品。
#
# 跳过：SKIP_BUILD=1（post-commit 用）、SKIP_BUILD_GUI=1（旧旋钮，等价于不带 gui）、
#       SEELEX_GO=<path>（自测替换 Go 工具链）、SEELEX_DEV_VERSION=<ver>（版本号）、
#       SEELEX_BUILD_IN_WORKTREE=1（允许在 linked worktree 里构建：手工验收/自测用，
#       post-commit 永远不设它）。
# linked worktree（子代理工作树）一律跳过：它们共享 core.hooksPath，
# 不该在每次提交时重建四个 30MB+ 产物。判据见下面的 is_linked_worktree。`
# ============================================================================
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"
VERSION="${SEELEX_DEV_VERSION:-dev}"

die() {
  echo "[build-dev] $*" >&2
  exit 2
}

# ── 产物组选择 ──────────────────────────────────────────────────────────────
PARTS=()
parse_parts() {
  local raw="$1" p p2 seen
  raw="${raw//,/ }"
  # services = hub + sessiond 的同义词：保留旧叫法，实际按两个独立产物建。
  local expanded="" _p
  for _p in $raw; do
    case "$_p" in
      services) expanded="$expanded hub sessiond" ;;
      *) expanded="$expanded $_p" ;;
    esac
  done
  for p in $expanded; do
    case "$p" in
      all)
        # P3：launcher 进 all —— seelex.exe 是 supervisor 入口，缺了它"逐产物
        # 逐字同版"这条判据就永远只看得到四个。
        PARTS=(launcher tui hub sessiond dot-sessiond memoryd gui gui-web startup)
        return 0
        ;;
      launcher | tui | hub | sessiond | dot-sessiond | memoryd | gui | gui-web | startup) ;;
      *) die "未知产物组：$p（可用：all|launcher|tui|hub|sessiond|dot-sessiond|memoryd|services|gui|gui-web|startup）" ;;
    esac
    seen=0
    if ((${#PARTS[@]})); then
      for p2 in "${PARTS[@]}"; do
        if [[ "$p2" == "$p" ]]; then
          seen=1
        fi
      done
    fi
    if ((seen == 0)); then
      PARTS+=("$p")
    fi
  done
}

if (($#)); then
  parse_parts "$*"
elif [[ -n "${SEELEX_BUILD_PARTS:-}" ]]; then
  parse_parts "$SEELEX_BUILD_PARTS"
else
  parse_parts all
fi

# 旧旋钮：SKIP_BUILD_GUI=1 等价于"不带 gui 组"。
if [[ "${SKIP_BUILD_GUI:-0}" == "1" ]]; then
  keep=()
  for p in "${PARTS[@]:-}"; do
    if [[ "$p" != "gui" ]]; then
      keep+=("$p")
    fi
  done
  if ((${#keep[@]})); then
    PARTS=("${keep[@]}")
  else
    PARTS=()
  fi
fi

if ((${#PARTS[@]} == 0)); then
  echo "[build-dev] 没有需要重建的产物组（SKIP_BUILD_GUI=1）"
  exit 0
fi

want() {
  local p
  if ((${#PARTS[@]})); then
    for p in "${PARTS[@]}"; do
      if [[ "$p" == "$1" ]]; then
        return 0
      fi
    done
  fi
  return 1
}

# ── linked worktree 跳过 ────────────────────────────────────────────────────
# 判据**不能**是 `[[ -d .git ]]`：linked worktree 里 `.git` 是**文件**
# （内容 `gitdir: <主仓>/.git/worktrees/<名>`），那样写的判断只在主工作区成立，
# 于是子代理的工作树里每次提交都会去重打四个 30MB+ 产物——跳过"看起来有"，
# 实际从没生效（2026-11-02 修正）。
# 现判据：`--git-common-dir`（所有工作树共享）与 `--git-dir`（本工作树私有）
# 指向不同目录 = linked worktree。两条路径先归一成绝对路径再比（git 可能给相对
# 路径，逐字比较会把同一个位置判成两处）。合并不使用 core.hooksPath 的仓库不受
# 影响：拿不到 git 上下文就照常构建。
is_linked_worktree() {
  command -v git >/dev/null 2>&1 || return 1
  local own common
  own="$(git rev-parse --git-dir 2>/dev/null)" || return 1
  common="$(git rev-parse --git-common-dir 2>/dev/null)" || return 1
  [[ -n "$own" && -n "$common" ]] || return 1
  own="$(cd "$own" 2>/dev/null && pwd -P)" || return 1
  common="$(cd "$common" 2>/dev/null && pwd -P)" || return 1
  [[ "$own" != "$common" ]]
}

if [[ "${SEELEX_BUILD_IN_WORKTREE:-0}" != "1" ]] && is_linked_worktree; then
  echo "[build-dev] 跳过构建（linked worktree）：$(git rev-parse --show-toplevel) 是子代理的工作树，" \
    "产物应留在共享的 dist/bin 里——在这里重建只会白抢磁盘与时间。"
  echo "[build-dev] 确实要在这里构建（手工验收/自测）：SEELEX_BUILD_IN_WORKTREE=1 scripts/build-dev.sh ${PARTS[*]}"
  exit 0
fi

# ── Go 工具链 ──────────────────────────────────────────────────────────────
# SEELEX_GO 只给自测替换（scripts/build-dev-selftest.sh），日常不要设。
GO_BIN=""
if [[ -n "${SEELEX_GO:-}" ]]; then
  GO_BIN="${SEELEX_GO}"
elif command -v go >/dev/null 2>&1; then
  GO_BIN="$(command -v go)"
fi
if [[ -z "$GO_BIN" ]]; then
  echo "[build-dev] 找不到 Go 工具链（PATH 里没有 go，也没有 SEELEX_GO）：本次未构建，dist/bin 保持原样" >&2
  exit 3
fi

# ── 包内配置同步（只属于 gui 组）────────────────────────────────────────────
# 为什么要有这一步：GUI/CLI 都按 **CWD 相对路径** 读 config/seelex.yaml（main.go
# 的 firstExisting("config/seelex.yaml", "seelex.yaml")），dev GUI 包自带一份
# config/。只重建 exe、不同步配置，包内那份就冻结在"上一次跑 build-gui.ps1 的
# 那天"：仓库里改的 limits 与权限规则在运行中的 GUI 上看起来"完全没生效"。
# 2026-09-29 的折叠厚摘要开关就是这么被吞掉的——仓内 config/seelex.yaml 17:23
# 改成 enabled: true，包内那份还是 09-26 的 7067 字节旧档，连这个键都没有，
# 于是折叠照旧走本地确定性摘要（排查记录：
# docs/devlog/2026-09-29-dev-package-config-drift.md）。
# 只同步这四个文件。accounts.yaml 是本地凭据（构建时由 -LocalConfigPath 指定，
# 包内那份可能已被用户在界面上改过），脚本一律不碰。
sync_package_config() {
  local dest="$ROOT/dist/seelex-gui-dev/config" name src
  mkdir -p "$dest"
  for name in seelex.yaml seele.yaml mcp.yaml search_engine.yaml; do
    src="$ROOT/config/$name"
    if [[ ! -f "$src" ]]; then
      continue
    fi
    if [[ -f "$dest/$name" ]] && cmp -s "$src" "$dest/$name"; then
      continue
    fi
    cp -f "$src" "$dest/$name"
    echo "[build-dev] config: $name -> dist/seelex-gui-dev/config/"
  done
}

# ── 包内插件同步（只属于 gui 组）────────────────────────────────────────────
# 与 config/ 同一条口径（2026-10-03 补齐）：运行中的 dev GUI 按 **CWD 相对路径**
# 读 plugins/，只重建 exe、不同步 plugins/，包内那份就冻结在"上一次跑
# build-gui.ps1 的那天"——仓库里改的 skill / plugin.md 口径在运行中的 app 里
# 看起来"完全没生效"。
# 实例（2026-10-03）：teamwork 的 SKILL.md 改成「里程碑 + Work Item」口径之后，
# `$teamwork` 召回的仍是阶段制纪律——包内副本停在 21:07，注入的是旧文本。
# 2026-09-29 那次 config 漂移是同一个坑，只是换了个目录。
# **全局覆写**（2026-12-09 修正）：仓库 plugins/ 是唯一事实源。包内不在仓库载荷里
# 的顶级条目（本机自加 / 仓库已删的插件）与旧文件先移到
# dist/seelex-gui-dev/_plugins-removed/<时间戳>/（可恢复），再把仓库载荷整体覆盖
# 过去。旧实现"只覆盖、不删除"会让仓库已删的插件永远留在包里，同一插件出现两份
# ——那正是 dev 包重复插件的复发点。
# 备份目录不参与 app 的 plugins 责任链；确认无用后可手工删除。
sync_package_plugins() {
  local src="$ROOT/plugins" dest="$ROOT/dist/seelex-gui-dev/plugins"
  if [[ ! -d "$src" ]]; then
    return
  fi
  mkdir -p "$dest"
  local backup="$ROOT/dist/seelex-gui-dev/_plugins-removed/$(date +%Y%m%d-%H%M%S)"
  local removed=0 entry rel file dir
  # 1) 目标独有的顶级条目整块移出（备份）：本机自加或仓库已删除的插件。
  for entry in "$dest"/*; do
    [[ -e "$entry" ]] || continue
    if [[ ! -e "$src/$(basename "$entry")" ]]; then
      mkdir -p "$backup"
      mv "$entry" "$backup/"
      removed=$((removed + 1))
    fi
  done
  # 2) 共享插件目录里仓库已删除的旧文件（旧 references / 旧脚本）同样移出。
  while IFS= read -r -d '' file; do
    rel="${file#"$dest"/}"
    if [[ ! -f "$src/$rel" ]]; then
      mkdir -p "$backup/$(dirname "$rel")"
      mv "$file" "$backup/$rel"
      removed=$((removed + 1))
    fi
  done < <(find "$dest" -type f -print0)
  # 3) 自底向上清掉移空后仍不在仓库载荷里的目录（非空目录不会误删）。
  while IFS= read -r -d '' dir; do
    rel="${dir#"$dest"/}"
    if [[ ! -d "$src/$rel" ]]; then
      rmdir "$dir" 2>/dev/null || true
    fi
  done < <(find "$dest" -depth -type d -print0)
  # 4) 全局覆写：无条件把仓库载荷覆盖进目标（不看时间戳/哈希）。
  cp -r "$src/." "$dest/"
  if (( removed > 0 )); then
    echo "[build-dev] plugins: plugins/ -> dist/seelex-gui-dev/plugins/（全局覆写；移出 $removed 项，备份在 ${backup#"$ROOT"/}）"
  else
    echo "[build-dev] plugins: plugins/ -> dist/seelex-gui-dev/plugins/（全局覆写）"
  fi
}

# ── 编译：先暂存，全部成功后才发布 ──────────────────────────────────────────
BIN_DIR="$ROOT/dist/bin"
mkdir -p "$BIN_DIR"
LDFLAGS_BASE="-s -w -X github.com/RedHuang-0622/seelex/internal/buildinfo.Version=$VERSION"
LDFLAGS_GUI="$LDFLAGS_BASE -H windowsgui -X github.com/RedHuang-0622/seelex/internal/buildinfo.DefaultFrontend=gui"

declare -A STAGED=()
PUBLISH_ORDER=()
BUILT=()

cleanup_stage() {
  local out
  if ((${#STAGED[@]})); then
    for out in "${!STAGED[@]}"; do
      rm -f "${STAGED[$out]}" 2>/dev/null || true
    done
  fi
}
trap 'cleanup_stage; cleanup_launcher' EXIT

build_stage() { # build_stage <产物名> <最终路径> <ldflags> <go build 参数...>
  local name="$1" out="$2" flags="$3"
  shift 3
  local stage="$out.new.$$"
  echo "[build-dev] $name -> ${out#"$ROOT"/}"
  STAGED["$out"]="$stage"
  PUBLISH_ORDER+=("$out")
  if ! "$GO_BIN" build -trimpath -ldflags "$flags" -o "$stage" "$@"; then
    echo "[build-dev] 构建失败：$name（${out#"$ROOT"/} 保留上一次产物；本次调用不发布任何产物）" >&2
    exit 1
  fi
  if [[ ! -s "$stage" ]]; then
    echo "[build-dev] 构建失败：$name 没有产出文件（${out#"$ROOT"/} 保留上一次产物）" >&2
    exit 1
  fi
}

publish_all() {
  local out stage
  for out in "${PUBLISH_ORDER[@]}"; do
    stage="${STAGED[$out]}"
    if ! mv -f "$stage" "$out"; then
      echo "[build-dev] 发布失败：${out#"$ROOT"/}（目标可能正在运行——Windows 不允许覆盖运行中的 exe）。" \
        "该文件仍是上一次成功产物；本次其余产物已按顺序发布，请关闭后重跑。" >&2
      exit 4
    fi
    rm -f "$stage" 2>/dev/null || true
  done
}

# 旧路径 = D18 薄启动器（infra/legacy-launcher）：先编译到临时目录，全部构建
# 成功后才连同产物一起安装。目标可能正在运行（Windows 会拒绝覆盖），此时只警告
# 不中断——dist/bin 里已经是权威产物，旧路径下个周期会被删掉。
LAUNCHER_PKG="./infra/legacy-launcher"
LAUNCHER_TMP=""

cleanup_launcher() {
  if [[ -n "$LAUNCHER_TMP" ]]; then
    rm -rf "$LAUNCHER_TMP" 2>/dev/null || true
  fi
}

# stage_launcher <目标产物名>：把转发壳编到临时目录，等 publish_all 之后再安装。
stage_launcher() {
  local name="$1" out flags
  if [[ -z "$LAUNCHER_TMP" ]]; then
    LAUNCHER_TMP="$(mktemp -d)"
  fi
  out="$LAUNCHER_TMP/$name.exe"
  echo "[build-dev] legacy-launcher($name) -> 旧路径转发壳"
  flags="-s -w -X main.targetName=$name"
  # GUI 那份必须同样是 GUI 子系统：控制台子系统的壳双击时会多开一个陪着整个
  # 会话的控制台窗口，那是功能降级，不是迁移提示。
  if [[ "$name" == "seelex_gui" ]]; then
    flags="$flags -H windowsgui"
  fi
  if ! "$GO_BIN" build -trimpath -ldflags "$flags" -o "$out" "$LAUNCHER_PKG"; then
    echo "[build-dev] 构建失败：legacy-launcher($name)（旧路径保持原样；本次调用不发布任何产物）" >&2
    exit 1
  fi
  if [[ ! -s "$out" ]]; then
    echo "[build-dev] 构建失败：legacy-launcher($name) 没有产出文件（旧路径保持原样）" >&2
    exit 1
  fi
}

install_copy() { # install_copy <源文件> <目标> <显示名>
  local src="$1" dest="$2" label="$3"
  mkdir -p "$(dirname "$dest")"
  if [[ -f "$dest" ]] && cmp -s "$src" "$dest"; then
    return
  fi
  if ! cp -f "$src" "$dest" 2>/dev/null; then
    echo "[build-dev] 警告：${dest#"$ROOT"/} 无法覆盖（$label 可能正在运行）；dist/bin 里的产物已是最新" >&2
  fi
}

install_launcher() { # install_launcher <目标产物名> <旧路径>
  install_copy "$LAUNCHER_TMP/$1.exe" "$2" "旧路径 exe"
}

install_startup_items() {
  local dest="$ROOT/dist/seelex-gui-dev"
  install_copy "$BIN_DIR/seelex_gui_split.exe" "$dest/Seelex GUI (Split).exe" "GUI 启动项"
  install_copy "$BIN_DIR/seelex_tui_split.exe" "$dest/Seelex TUI (Split).exe" "TUI 启动项"
}

if want launcher; then
  # TUI 产物（2026-11-21 mono 退役，发布链指向 infra/tui）：**必须带 -tags tui**
  # （tui entry 文件族只被 `tui` 标签编译，no-tags 下该入口编出来的是 headless-only
  # wired）。它仍是"编排面"的入口之一，因此**不带** -H windowsgui：它要能把读数
  # 和错误打到控制台上。
  build_stage "seelex" "$BIN_DIR/seelex.exe" "$LDFLAGS_BASE" -tags tui "${SEELEX_TUI_BUILD_PACKAGE:-./infra/tui}"
  BUILT+=("seelex")
fi

if want tui; then
  # **必须带 -tags tui**：标签矩阵 M1 后 tui entry 文件族只被 `tui` 标签编译，
  # no-tags 下该入口编出来的是 headless-only wired（这是与 GUI 侧同构的关键差异）。
  build_stage "seelex_tui" "$BIN_DIR/seelex_tui.exe" "$LDFLAGS_BASE" -tags tui "${SEELEX_TUI_BUILD_PACKAGE:-./infra/tui}"
  stage_launcher seelex_tui
  BUILT+=("seelex_tui")
fi

if want hub; then
  build_stage "seelex-hub" "$BIN_DIR/seelex-hub.exe" "$LDFLAGS_BASE" ./infra/hub
  BUILT+=("seelex-hub")
fi

if want sessiond; then
  build_stage "seelex-sessiond" "$BIN_DIR/seelex-sessiond.exe" "$LDFLAGS_BASE" ./infra/sessiond
  BUILT+=("seelex-sessiond")
fi

if want dot-sessiond; then
  # v30 D8：Dot 纯聊天管家的独立进程名产物（同一份 sessiondapp 内核，薄壳入口）。
  build_stage "seelex-dot-sessiond" "$BIN_DIR/seelex-dot-sessiond.exe" "$LDFLAGS_BASE" ./infra/dot-sessiond
  BUILT+=("seelex-dot-sessiond")
fi

if want memoryd; then
  # Memory System v2：独立异步记忆收敛守护进程。
  build_stage "seelex-memoryd" "$BIN_DIR/seelex-memoryd.exe" "$LDFLAGS_BASE" ./infra/memoryd
  BUILT+=("seelex-memoryd")
fi

if want gui; then
  build_stage "seelex_gui" "$BIN_DIR/seelex_gui.exe" "$LDFLAGS_GUI" -tags "gui,desktop,production" "${SEELEX_GUI_BUILD_PACKAGE:-./infra/gui}"
  stage_launcher seelex_gui
  BUILT+=("seelex_gui")
fi

if want gui-web; then
  build_stage "seelex_gui_web" "$BIN_DIR/seelex_gui_web.exe" "$LDFLAGS_BASE" ./infra/gui-web
  BUILT+=("seelex_gui_web")
fi

if want startup; then
  build_stage "seelex_gui_split" "$BIN_DIR/seelex_gui_split.exe" \
    "-s -w -X main.startupMode=gui -H windowsgui" ./infra/startup-launcher
  build_stage "seelex_tui_split" "$BIN_DIR/seelex_tui_split.exe" \
    "-s -w -X main.startupMode=tui" ./infra/startup-launcher
  BUILT+=("seelex_gui_split" "seelex_tui_split")
fi

publish_all

if want tui; then
  install_launcher seelex_tui "$ROOT/dist/dev/seelex.exe"
fi
if want gui; then
  sync_package_config
  sync_package_plugins
  # 插件自带的桥接程序：参数只在 scripts/build-mbd-bridge.sh 一处。
  bash "$ROOT/scripts/build-mbd-bridge.sh" "$(go env GOOS)" "$(go env GOARCH)" "$ROOT/dist/seelex-gui-dev"
  install_launcher seelex_gui "$ROOT/dist/seelex-gui-dev/seelex-gui.exe"
fi
if want startup; then
  install_startup_items
fi

echo "[build-dev] done: ${BUILT[*]} -> dist/bin/（旧路径 dist/dev/seelex.exe、dist/seelex-gui-dev/seelex-gui.exe 已换成 D18 转发壳）"
