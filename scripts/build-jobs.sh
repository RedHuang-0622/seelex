#!/usr/bin/env bash
# 模块级增量构建：算出"这次改动会让哪些产物变"，只建那些，再同步进 guidev。
#
# 为什么不是手写路径表：路径表会腐烂（改一次依赖关系就得记着改表，忘了就构建错）。
# 这里直接用 **Go 依赖图**判：
#   改动文件 → 所在 Go 包 → 该包在不在某产物的 `go list -deps` 里
# 于是 kernel/application/backend 这种共享层一动，依赖它的产物全中；
# 而 infra/hub 或 gui/ 一动，只命中自己。表只有一张，而且是 `go list` 现算的。
#
# job ↔ 产物（名字与 scripts/build-dev.sh 的 parts 一致）：
#   launcher  → dist/bin/seelex.exe           ./infra/tui（TUI 产物；2026-11-21 mono 退役，发布链指向 infra/tui）
#   tui       → dist/bin/seelex_tui.exe       ./infra/tui（回滚：SEELEX_TUI_BUILD_PACKAGE=.），tags=tui
#   hub       → dist/bin/seelex-hub.exe       ./infra/hub
#   sessiond  → dist/bin/seelex-sessiond.exe  ./infra/sessiond
#   dot-sessiond → dist/bin/seelex-dot-sessiond.exe  ./infra/dot-sessiond（v30 D8）
#   memoryd      → dist/bin/seelex-memoryd.exe       ./infra/memoryd（Memory System v2）
#   gui       → dist/bin/seelex_gui.exe       ./infra/gui（回滚：SEELEX_GUI_BUILD_PACKAGE=.），tags=gui,desktop,production
#   gui-web   → dist/bin/seelex_gui_web.exe   ./infra/gui-web（纯 Go Web Dev Host，零 CGO）
#   startup   → dist/bin/seelex_{gui,tui}_split.exe
#                                            ./infra/startup-launcher（同一源码两种模式）
#
# 非 Go 输入不进依赖图，用一张**小**显式表（见 classify 里各分支）：
#   gui/**                        → 只影响 gui（前端资源不在 Go 依赖里）
#   internal/bootseed/assets/**   → 全部（embed）
#   kernel/prompt/assets/**       → 全部（embed）
#   go.mod / go.sum               → 全部
#   plugins/**  config/*.yaml     → 不编译，只同步 guidev
#   scripts/** .githooks/** Makefile → 不动产物（工具自身）
#
# 用法：
#   scripts/build-jobs.sh [--range A..B] [--print] [--sync-guidev] [--dry-run]
#
#   --range     变更区间，缺省 HEAD（post-commit 的单提交口径；post-merge 传 ORIG_HEAD..HEAD）
#   --print     只打印判定结果，不构建
#   --sync-guidev 构建后把产物 + VERSION 同步进 dist/seelex-gui-dev；plugins/ 由
#                sync-dev-plugins.ps1 全局覆写（包内多余条目移到 _plugins-removed/ 备份）
#   --dry-run   打印将要执行的构建命令
#
# 退出码：0 = 成功（含"无需构建"）；非 0 = 构建失败（判定阶段不会静默失败）
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

die() {
  echo "[build-jobs] $*" >&2
  exit 2
}

RANGE="HEAD"
PRINT_ONLY=0
SYNC_GUIDEV=0
DRY_RUN=0
while (($#)); do
  case "$1" in
    --range)
      RANGE="${2:-HEAD}"
      shift 2
      ;;
    --print)
      PRINT_ONLY=1
      shift
      ;;
    --sync-guidev)
      SYNC_GUIDEV=1
      shift
      ;;
    --dry-run)
      DRY_RUN=1
      shift
      ;;
    -h | --help)
      sed -n '2,40p' "$0"
      exit 0
      ;;
    *) die "未知参数：$1" ;;
  esac
done

command -v git >/dev/null 2>&1 || die "需要 git"
GO_BIN="${SEELEX_GO:-$(command -v go || true)}"

# ---------------------------------------------------------------- 变更文件
# 测试接缝：给出改动清单就直接用（不查 git）。与 SEELEX_BUILD_COMMAND 同一性质——
# 让"判定逻辑"可以脱离"造一个真提交"来验证。

# `-m` 不能省：合并提交上 `git diff-tree` 默认不列路径（它只对单亲提交给 diff）；
# 少了它，leader 用 `git merge --no-ff` 合进来的改动会被判成"什么都没改"。
if [[ -n "${SEELEX_BUILD_JOBS_CHANGED:-}" ]]; then
  changed="$(printf '%s\n' "$SEELEX_BUILD_JOBS_CHANGED" | sort -u)"
elif [[ "$RANGE" == "HEAD" ]]; then
  changed="$(git diff-tree --no-commit-id --name-only -r -m HEAD | sort -u)"
else
  changed="$(git diff --name-only "$RANGE" | sort -u)"
fi

changed="$(printf '%s\n' "$changed" | grep -vE '^$' || true)"
if [[ -z "$changed" ]]; then
  echo "[build-jobs] 区间 ${RANGE} 内没有文件变更"
  exit 0
fi

# ---------------------------------------------------------------- 分类
need_all=0     # 会影响所有产物：go.mod/go.sum、embed 资源
jobs_gui=0     # 只有 gui 受影响（前端资源）
need_sync=0    # 不影响编译，但 guidev 的运行期数据要同步
go_files=""    # 参与依赖图判定的 Go 源码

while IFS= read -r f; do
  case "$f" in
    go.mod | go.sum) need_all=1 ;;
    internal/bootseed/assets/* | kernel/prompt/assets/*) need_all=1 ;;
    # 前端资源不在 Go 依赖图里：gui/ 下的非 Go 文件只影响 gui
    gui/*) jobs_gui=1 ;;
    plugins/* | config/*.yaml) need_sync=1 ;;
    # 工具自身：钩子/脚本/构建配置改了不代表产物变
    scripts/* | .githooks/* | Makefile | .github/*) ;;
    *.go)
      # 用例不进二进制
      case "$f" in
        *_test.go) ;;
        test/*) ;;
        e2e/*) ;;
        *) go_files="${go_files}${f}"$'\n' ;;
      esac
      ;;
    *) ;;
  esac
done <<<"$changed"

go_files="$(printf '%s' "$go_files" | grep -vE '^$' || true)"

# ---------------------------------------------------------------- 依赖图
declare -A JOB_PKG=(
  [launcher]="./infra/tui"
  [tui]="./infra/tui"
  [hub]="./infra/hub"
  [sessiond]="./infra/sessiond"
  [dot-sessiond]="./infra/dot-sessiond"
  [memoryd]="./infra/memoryd"
  [gui]="./infra/gui"
  [gui-web]="./infra/gui-web"
  [startup]="./infra/startup-launcher"
)
declare -A JOB_TAGS=(
  [launcher]="tui"
  [tui]="tui"
  [hub]=""
  [sessiond]=""
  [dot-sessiond]=""
  [memoryd]=""
  [gui]="gui,desktop,production"
  [gui-web]=""
  [startup]=""
)

# 粗粒度回退：没有 Go 工具链（或 go list 不可用）时，只能按**路径**判，判不准就判全部。
# 这不是"第二套真相"——它是依赖图拿不到时的**降级预案**，宁可多建一次也不漏建。
fallback_jobs() {
  local has_hub=0 has_sessiond=0 has_gui=0 has_other=0 f
  while IFS= read -r f; do
    [[ -n "$f" ]] || continue
    case "$f" in
      infra/hub/*) has_hub=1 ;;
      infra/sessiond/*) has_sessiond=1 ;;
      gui/* | infra/gui-web/*) has_gui=1 ;;
      *) has_other=1 ;;
    esac
  done <<<"$changed"
  if ((has_other)); then
    printf "launcher tui hub sessiond dot-sessiond memoryd gui gui-web startup"
    return
  fi
  local out=""
  ((has_hub)) && out="${out} hub"
  ((has_sessiond)) && out="${out} sessiond dot-sessiond"
  ((has_gui)) && out="${out} gui gui-web"
  printf "%s" "${out# }"
}

affected=""

if ((need_all)); then
  affected="launcher tui hub sessiond dot-sessiond memoryd gui gui-web startup"
elif [[ -z "$GO_BIN" ]]; then
  echo "[build-jobs] 没有 go，退化为按路径判定（判不准就判全部）" >&2
  affected="$(fallback_jobs)"
elif [[ -n "$go_files" ]]; then
  [[ -n "$GO_BIN" ]] || die "需要 go 才能算依赖图（或用 SEELEX_GO 指定）"

  # 目录 → import path（相对仓库根、小写归一：Windows 路径大小写不敏感）
  declare -A DIR_PKG=()
  while IFS='|' read -r dir pkg; do
    [[ -n "$dir" && -n "$pkg" ]] || continue
    # `go list` 在 Windows 上给的是 `G:\...`，而 $ROOT 在 git-bash 里是 `/g/...`。
    # 不归一就永远剥不掉前缀，依赖图判定会静默全空（踩过：gui 靠非 Go 分支命中，
    # 而 Go 改动一个 job 都判不出来）。cygpath 把两边统一到 MSYS 路径。
    if command -v cygpath >/dev/null 2>&1; then
      d="$(cygpath -u "$dir" 2>/dev/null || printf '%s' "${dir//\\//}")"
    else
      d="${dir//\\//}"
    fi
    if [[ "$d" == "$ROOT" ]]; then
      d="."
    else
      d="${d#"$ROOT"/}"
    fi
    DIR_PKG["$d"]="$pkg"
  done < <("$GO_BIN" list -e -f '{{.Dir}}|{{.ImportPath}}' ./... 2>/dev/null || true)

  # 改动文件 → import path
  changed_pkgs=""
  unmapped=0
  while IFS= read -r f; do
    [[ -n "$f" ]] || continue
    d="$(dirname "$f")"
    # 根包的 key 是 "."，其余是仓库相对目录（两侧都已小写归一）
    key="$(printf '%s' "$d" | tr 'A-Z' 'a-z')"
    pkg="${DIR_PKG[$key]:-}"
    if [[ -n "$pkg" ]]; then
      changed_pkgs="${changed_pkgs}${pkg}"$'\n'
    else
      # 目录不是 Go 包（新增目录，或 go list 还没看见它）：**保守判全部**。
      # 宁可多建，也不能因为"找不到包"就判成"不用建"。
      unmapped=1
    fi
  done <<<"$go_files"

  if ((unmapped)); then
    echo "[build-jobs] 有改动文件落在非 Go 包目录，按全部产物处理" >&2
    affected="launcher tui hub sessiond dot-sessiond memoryd gui gui-web startup"
  else
    # 每个 job 的依赖集合 ∩ 改动包
    for job in launcher tui hub sessiond dot-sessiond memoryd gui gui-web startup; do
      pkg="${JOB_PKG[$job]}"
      tags="${JOB_TAGS[$job]}"
      deps="$("$GO_BIN" list -deps -e -tags "$tags" -f '{{.ImportPath}}' "$pkg" 2>/dev/null || true)"
      [[ -n "$deps" ]] || die "取不到 $pkg 的依赖（tags=$tags）；依赖图算不出来就不许猜，直接失败"
      if [[ -n "$changed_pkgs" ]] && grep -qxF -f <(printf '%s' "$changed_pkgs") <<<"$deps"; then
        affected="${affected:+$affected }$job"
      fi
    done
  fi
fi

# internal/launcher 同时供 split 启动项和两条旧路径转发壳使用。依赖图只能把
# startup job 判出来，所以这里把旧路径所属的 tui/gui 一并重建，避免转发壳停旧版。
if [[ " $affected " == *" startup "* ]] &&
  printf '%s\n' "$go_files" | grep -q '^internal/launcher/'; then
  affected="$affected tui gui"
fi

# gui 的前端资源改动也算 gui / gui-web 受影响
if ((jobs_gui)); then
  [[ " $affected " == *" gui "* ]] || affected="${affected:+$affected }gui"
  [[ " $affected " == *" gui-web "* ]] || affected="${affected:+$affected }gui-web"
fi

affected="$(printf '%s' "$affected" | tr ' ' '\n' | grep -vE '^$' | sort -u | tr '\n' ' ' | sed 's/ $//' || true)"

summ_jobs="${affected:-（无）}"
echo "[build-jobs] 区间 ${RANGE}：改动 $(printf '%s\n' "$changed" | wc -l | tr -d ' ') 个文件" \
  "→ job ${summ_jobs}"$([[ $need_sync == 1 ]] && echo " + 同步 guidev")

if ((PRINT_ONLY)); then
  printf '%s\n' "$affected"
  exit 0
fi

# ---------------------------------------------------------------- 构建
if [[ -n "$affected" ]]; then
  parts="$(printf '%s' "$affected" | tr ' ' ',')"
  cmd="${SEELEX_BUILD_COMMAND:-$ROOT/scripts/build-dev.sh}"
  if ((DRY_RUN)); then
    echo "[build-jobs] 将执行：SEELEX_BUILD_PARTS=$parts $cmd"
  else
    echo "[build-jobs] 构建：$parts"
    if ! SEELEX_BUILD_PARTS="$parts" "$cmd"; then
      echo "[build-jobs] 构建失败；dist/bin 保留上一次成功产物。" \
        "修好后手动跑 scripts/build-dev.sh $parts" >&2
      exit 1
    fi
  fi
else
  echo "[build-jobs] 本次改动不影响任何产物，跳过编译"
fi

# ---------------------------------------------------------------- 同步 guidev
# 只做**增量补齐**：不删任何东西（dist/seelex-gui-dev 是用户数据区，见 MEMORY.md
# 的 2026-08-12 事故记录），让 guidev 始终是"完整可跑的一份"：
#   - bin/ 四产物 + VERSION：有变化才覆盖（cmp 比对）；
#   - plugins/（含各 plugin 的 SKILL.md）：经 sync-dev-plugins.ps1 全局覆写
#     （包内多余条目移到 _plugins-removed/ 备份）；
#   - split 启动项 exe：从 dist/bin 的源产物覆盖为 guidev 根的正式文件名；
#   - 用户数据（.seelex/、config/、local/）与启动项之外的一切：**一次都不碰**。
sync_guidev() {
  local dest="$ROOT/dist/seelex-gui-dev"
  if [[ ! -d "$dest" ]]; then
    echo "[build-jobs] 没有 dist/seelex-gui-dev（不是这台机器的 dev 基线），跳过同步"
    return 0
  fi
  mkdir -p "$dest/bin"
  local name src target
  for name in seelex_tui seelex-hub seelex-sessiond seelex-dot-sessiond seelex-memoryd seelex_gui seelex_gui_web; do
    src="$ROOT/dist/bin/$name.exe"
    [[ -f "$src" ]] || continue
    target="$dest/bin/$name.exe"
    if [[ -f "$target" ]] && cmp -s "$src" "$target"; then
      continue
    fi
    if cp -f "$src" "$target" 2>/dev/null; then
      echo "[build-jobs] sync: ${name}.exe → dist/seelex-gui-dev/bin/"
    else
      echo "[build-jobs] sync 失败（可能正被占用）：${name}.exe" >&2
    fi
  done
  printf '%s\n' "${SEELEX_DEV_VERSION:-dev}" >"$dest/VERSION"
  sync_guidev_plugins
  sync_guidev_startup
}

# sync_guidev_plugins 把仓库 plugins/（含 SKILL.md 载荷）全局覆写进 guidev——复用
# sync-dev-plugins.ps1 的同一份判据，不另写第二份复制逻辑。
sync_guidev_plugins() {
  local dest="$ROOT/dist/seelex-gui-dev"
  powershell.exe -NoLogo -NoProfile -NonInteractive -ExecutionPolicy Bypass \
    -File "$ROOT/scripts/sync-dev-plugins.ps1" >/dev/null 2>&1 \
    && echo "[build-jobs] sync: plugins/ → dist/seelex-gui-dev/plugins/" \
    || echo "[build-jobs] plugins 同步失败（保留 guidev 现有 plugins/ 不动）" >&2
}

# sync_guidev_startup 把 dist/bin 的启动项源产物同步成 guidev 根目录正式 exe 名。
sync_guidev_startup() {
  local dest="$ROOT/dist/seelex-gui-dev"
  local src target label
  while IFS='|' read -r src target label; do
    [[ -n "$src" ]] || continue
    if [[ ! -f "$ROOT/dist/bin/$src" ]]; then
      echo "[build-jobs] startup: 缺 dist/bin/$src（先跑 scripts/build-dev.sh startup）" >&2
      continue
    fi
    if [[ -f "$dest/$target" ]] && cmp -s "$ROOT/dist/bin/$src" "$dest/$target"; then
      continue
    fi
    if cp -f "$ROOT/dist/bin/$src" "$dest/$target" 2>/dev/null; then
      echo "[build-jobs] startup: $target"
    else
      echo "[build-jobs] startup 同步失败（可能正被占用）：$target" >&2
    fi
  done <<'STARTUP'
seelex_gui_split.exe|Seelex GUI (Split).exe|GUI
seelex_tui_split.exe|Seelex TUI (Split).exe|TUI
STARTUP
}

if ((SYNC_GUIDEV)); then
  if ((DRY_RUN)); then
    echo "[build-jobs] 将同步产物到 dist/seelex-gui-dev/bin/ 并写 VERSION"
  else
    sync_guidev
  fi
elif ((need_sync)); then
  echo "[build-jobs] 有 config/plugins 改动；加 --sync-guidev 才会同步进 guidev"
fi

exit 0
