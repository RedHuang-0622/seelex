#!/usr/bin/env bash
# 入口第一行先拦 WSL bash 误入（判据与说明见 require-git-bash.sh 本体）：
. "$(dirname "${BASH_SOURCE[0]}")/require-git-bash.sh"
# ============================================================================
# release 构建（wi-m4-product）：一条命令产出可分发的 dist 目录。
# ----------------------------------------------------------------------------
# 产物与布局（四件套 + 启动壳，全部**平铺在一个目录里**）：
#   seelex-hub(.exe) / seelex-sessiond(.exe) / seelex_tui(.exe) / seelex_gui(.exe)
#   seelex(.exe)          启动壳（supervisor 入口 / 诊断入口）
#   config/               运行配置（**只带 *.example.yaml 与仓库默认档**，绝不带 accounts.yaml）
#   plugins/              插件树（curated.yaml + default/hardware/impeccable）
#   README.md LICENSE CHANGELOG.md VERSION SHA256SUMS
#
# 为什么是"平铺"而不是 bin/ 子目录：产物**互相找得到**靠的是三条同目录发现规则，
# 它们都在代码里写死了、脚本改不动：
#   1. `seelex-hub` / `seelex-sessiond`：`boot/residency.go` 的 resolveHubBinary /
#      resolveSessiondBinary 先看 `<exe 所在目录>/seelex-hub[.exe]`；
#   2. 配置：`internal/startup/paths.go` 的 RuntimeConfigChain = `config/<name>`（CWD）→
#      `<name>`（CWD）→ **`<exeDir>/config/<name>`**；
#   3. 插件：`<exeDir>/plugins` 在责任链上（`$SEELEX_PLUGINS` 之后、CWD 之前）。
# 把 exe 塞进 bin/ 就等于让第 2、3 条失效——"双击能起但读不到配置"那类现场，
# 多半就是这么来的。
#
# 复用而不是另造：编译一律交给 `scripts/build-dev.sh`（产物真身落 dist/bin，暂存 +
# 全部成功才发布 + 失败保留上一次产物）。本脚本只做**打包**：取 dist/bin 的字节，
# 补齐 config/plugins/文档，算校验和，验布局，原子换目录。
#
# 用法：
#   scripts/release.sh [--version <ver>] [--out <dir>] [--skip-build]
#
#   --version     版本号（缺省取 SEELEX_RELEASE_VERSION > `git describe --tags --always` > dev）
#   --out         输出根目录（缺省 dist/release）
#   --skip-build  不重编，直接拿 dist/bin 现有产物打包（幂等验证/离线打包用）
#
# 判据（缺一项就非 0 退出并点名缺什么，不产出半个 release）：
#   - 五个产物都在且非空（构建失败时 build-dev.sh 会留住上一次成功产物，
#     所以"存在"不等于"新"——`--skip-build` 时本脚本会把 mtime 一起打出来供人核对）
#   - config/ 里该有的默认档与示例都在
#   - 换目录后，最终目录里逐项复验一遍（staged 内容不丢）
#
# 退出码：0 = 成功；2 = 前置条件不满足（缺产物/缺配置/缺工具）；3 = 构建失败。
# ============================================================================
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

die() {
  local code="$1"
  shift
  echo "[release] $*" >&2
  exit "$code"
}

say() { echo "[release] $*"; }

VERSION="${SEELEX_RELEASE_VERSION:-}"
OUT_ROOT="$ROOT/dist/release"
SKIP_BUILD=0

while (($#)); do
  case "$1" in
    --version)
      VERSION="${2:-}"
      shift 2
      ;;
    --out)
      OUT_ROOT="${2:-}"
      shift 2
      ;;
    --skip-build)
      SKIP_BUILD=1
      shift
      ;;
    -h | --help)
      sed -n '2,22p' "$0"
      exit 0
      ;;
    *) die 2 "未知参数：$1（--help 看用法）" ;;
  esac
done

if [[ -z "$VERSION" ]]; then
  VERSION="$(git describe --tags --always 2>/dev/null || true)"
  VERSION="${VERSION:-dev}"
fi
[[ "$VERSION" =~ ^[A-Za-z0-9._-]+$ ]] || die 2 "版本号 $VERSION 不能做目录名（只接受字母/数字/._-）"

case "$(uname -s)" in
  MINGW* | MSYS* | CYGWIN*) EXE=".exe" ;;
  *) EXE="" ;;
esac

GO_BIN="${SEELEX_GO:-$(command -v go || true)}"
[[ -n "$GO_BIN" ]] || die 2 "找不到 Go 工具链（PATH 里没有 go，也没有 SEELEX_GO）"
GOOS_TARGET="$("$GO_BIN" env GOOS)"
GOARCH_TARGET="$("$GO_BIN" env GOARCH)"
PLATFORM="${GOOS_TARGET}-${GOARCH_TARGET}"
say "版本 $VERSION，平台 $PLATFORM（release 只支持**主机平台**：交叉编译走 CI 的 scripts/build-linux-gui.sh）"

BIN_DIR="$ROOT/dist/bin"
ARTIFACTS=(seelex seelex_tui seelex_gui seelex-hub seelex-sessiond seelex-dot-sessiond seelex-memoryd)
CONFIG_FILES=(seelex.yaml seele.yaml accounts.example.yaml mcp.example.yaml search_engine.example.yaml README.md)
DOC_FILES=(README.md README_EN.md LICENSE CHANGELOG.md)

# ---------------------------------------------------------------- 1. 编译
if ((SKIP_BUILD == 0)); then
  say "编译：scripts/build-dev.sh all（SEELEX_DEV_VERSION=$VERSION）"
  if ! SEELEX_DEV_VERSION="$VERSION" bash "$ROOT/scripts/build-dev.sh" all; then
    die 3 "编译失败（dist/bin 保留上一次成功产物）；修好后重跑，或用 --skip-build 打包现有产物"
  fi
else
  say "编译：跳过（--skip-build），打包 dist/bin 现有产物"
fi

# ---------------------------------------------------------------- 2. 前置检查
missing=()
for name in "${ARTIFACTS[@]}"; do
  [[ -s "$BIN_DIR/$name$EXE" ]] || missing+=("dist/bin/$name$EXE")
done
for name in "${CONFIG_FILES[@]}"; do
  [[ -s "$ROOT/config/$name" ]] || missing+=("config/$name")
done
for name in "${DOC_FILES[@]}"; do
  [[ -s "$ROOT/$name" ]] || missing+=("$name")
done
[[ -d "$ROOT/plugins" ]] || missing+=("plugins/")
if ((${#missing[@]})); then
  die 2 "缺这些文件，release 不产出半成品：${missing[*]}"
fi

# ---------------------------------------------------------------- 3. 暂存
STAGE="$OUT_ROOT/.stage-seelex-$VERSION-$PLATFORM"
FINAL="$OUT_ROOT/seelex-$VERSION-$PLATFORM"
rm -rf "$STAGE"
mkdir -p "$STAGE/config"

for name in "${ARTIFACTS[@]}"; do
  cp -f "$BIN_DIR/$name$EXE" "$STAGE/$name$EXE"
done
for name in "${CONFIG_FILES[@]}"; do
  cp -f "$ROOT/config/$name" "$STAGE/config/$name"
done
for name in "${DOC_FILES[@]}"; do
  cp -f "$ROOT/$name" "$STAGE/$name"
done
cp -r "$ROOT/plugins" "$STAGE/plugins"
# 插件目录里的本机配置同样属于"私货"：只在用户机器上生成，不进发行包。
find "$STAGE/plugins" -name '*.local.yaml' -delete 2>/dev/null || true
bash "$ROOT/scripts/build-mbd-bridge.sh" "$GOOS_TARGET" "$GOARCH_TARGET" "$STAGE"
# 打包时会带进来的"本机私货"一律清掉：accounts.yaml 是凭据（C9：永不出主机），
# mcp.yaml / search_engine.yaml 是本机配置。只发 .example 与仓库默认档。
rm -f "$STAGE/config/accounts.yaml" "$STAGE/config/accounts.yaml.bak" \
  "$STAGE/config/mcp.yaml" "$STAGE/config/search_engine.yaml" 2>/dev/null || true
printf '%s\n' "$VERSION" >"$STAGE/VERSION"

cat >"$STAGE/START.md" <<'START_EOF'
# 怎么跑起来（3 步）

1. 填一个密钥（唯一必须手填的文件）：把 `config/accounts.example.yaml` 复制成
   `config/accounts.yaml`，至少一个模型填上 api_key。其余配置有可用默认值。
2. 起板，再起前端（顺序是判据，不是习惯：前端的收工口要连上板子）：

       ./seelex-hub --exit-when-drained &
       ./seelex_tui            # 或 ./seelex_gui

   两个可执行文件必须留在**同一个目录**里：hub / sessiond 按「exe 同目录」找自己，
   配置按 `<exeDir>/config/` 找，插件按 `<exeDir>/plugins/` 找。
   源码仓里一条命令的等价物是 `bash scripts/start.sh`。
3. 判"缺什么"：

       ./seelex --diagnose

   `[ok]` 这一格能用 / `[MISSING]` 关键端口缺，这个前端不能运行 /
   `[DEGRADED]` 边缘端口缺，该面板退场、其余照常 / `[UNVERIFIED]` 板子没连上，判不了。
START_EOF

# ---------------------------------------------------------------- 4. 校验和
(
  cd "$STAGE"
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "${ARTIFACTS[@]/%/$EXE}" >SHA256SUMS
  else
    : >SHA256SUMS
    for name in "${ARTIFACTS[@]}"; do
      printf '%s  %s\n' "$(openssl dgst -sha256 -r "$name$EXE" 2>/dev/null | cut -d' ' -f1)" "$name$EXE" >>SHA256SUMS
    done
  fi
)
[[ -s "$STAGE/SHA256SUMS" ]] || die 2 "校验和没算出来（sha256sum/openssl 都不可用）"

# ---------------------------------------------------------------- 5. 换目录
rm -rf "$FINAL"
mv "$STAGE" "$FINAL"

# 换完再复验一遍：staged 里的东西不能在半路上丢（mv 跨卷会退化成复制）。
recheck=()
for name in "${ARTIFACTS[@]}"; do
  [[ -s "$FINAL/$name$EXE" ]] || recheck+=("$name$EXE")
done
for name in "${DOC_FILES[@]}"; do
  [[ -s "$FINAL/$name" ]] || recheck+=("$name")
done
for name in "${CONFIG_FILES[@]}"; do
  [[ -s "$FINAL/config/$name" ]] || recheck+=("config/$name")
done
[[ -s "$FINAL/SHA256SUMS" ]] || recheck+=("SHA256SUMS")
[[ -s "$FINAL/plugins/curated.yaml" ]] || recheck+=("plugins/curated.yaml")
if ((${#recheck[@]})); then
  die 2 "release 目录复验失败（缺 ${recheck[*]}）：$FINAL 不完整，别发出去"
fi

# ---------------------------------------------------------------- 6. 读数
say "布局（全部平铺在同一目录：产物靠「同目录」互相找到，见脚本头注释）："
for name in "${ARTIFACTS[@]}"; do
  printf '  %-22s %10s bytes  %s\n' \
    "$name$EXE" "$(wc -c <"$FINAL/$name$EXE" | tr -d ' ')" \
    "$(date -r "$FINAL/$name$EXE" '+%Y-%m-%d %H:%M:%S')"
done
printf '  %-22s %10s files\n' "config/" "$(find "$FINAL/config" -type f | wc -l | tr -d ' ')"
printf '  %-22s %10s files\n' "plugins/" "$(find "$FINAL/plugins" -type f | wc -l | tr -d ' ')"
say "校验和：$FINAL/SHA256SUMS"
say "完成：$FINAL"
say "下一步：cd \"$FINAL\" && config/accounts.yaml 填一个密钥，然后 ./seelex$EXE --version 与 ./seelex$EXE --diagnose"
