#!/usr/bin/env bash
# ============================================================================
# Seelex cross-platform CLI build and package script (POSIX).
# Usage: ./scripts/build.sh [version] [--clean-dev]
# ----------------------------------------------------------------------------
# Canonical layout (single source of truth: scripts/build-layout.ps1, mirror
# table in .claude/build-convention.md):
#   binaries + runtime -> dist/<os>-<arch>/
#   archives + sha256  -> dist/archive/
# The dev GUI baseline partition dist/seelex-gui-dev/ (user data) is NEVER
# cleaned unless --clean-dev is passed explicitly.
# ============================================================================
set -euo pipefail

VERSION="${1:-dev}"
CLEAN_DEV="${2:-}"
ARCHIVE_VERSION="${VERSION#v}"
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
DIST="$ROOT/dist"
ARCHIVE="$DIST/archive"

# colors
GREEN='\033[0;32m'; CYAN='\033[0;36m'; YELLOW='\033[0;33m'
RED='\033[0;31m'; NC='\033[0m'

declare -A TARGETS
TARGETS=(
    ["windows/amd64"]=".exe"
    ["linux/amd64"]=""
    ["darwin/amd64"]=""
    ["darwin/arm64"]=""
)

# ---- clean (derived partitions only; dev GUI baseline preserved) ----------
if [ -d "$DIST" ]; then
    for platform in "${!TARGETS[@]}"; do
        os="${platform%/*}"; arch="${platform#*/}"
        rm -rf "$DIST/${os}-${arch}"
    done
    rm -rf "$ARCHIVE"
    if [ -d "$DIST/seelex-gui-dev" ]; then
        if [ "$CLEAN_DEV" = "--clean-dev" ]; then
            echo -e "${YELLOW}[clean] removing $DIST/seelex-gui-dev (explicit --clean-dev)${NC}"
            rm -rf "$DIST/seelex-gui-dev"
        else
            echo -e "${YELLOW}[clean] keeping $DIST/seelex-gui-dev (dev GUI baseline contains user data; use --clean-dev to remove)${NC}"
        fi
    fi
fi

echo -e "${CYAN}[build] version: $VERSION${NC}"

# ---- build each platform tree ---------------------------------------------
for platform in "${!TARGETS[@]}"; do
    os="${platform%/*}"; arch="${platform#*/}"
    ext="${TARGETS[$platform]}"
    outdir="$DIST/${os}-${arch}"
    binpath="$outdir/seelex${ext}"

    echo -e "${GREEN}[build] GOOS=$os GOARCH=$arch -> $binpath${NC}"
    mkdir -p "$outdir"

    CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" \
        go build -trimpath -tags tui -ldflags="-s -w -X github.com/RedHuang-0622/seelex/internal/buildinfo.Version=$VERSION" \
        -o "$binpath" "${SEELEX_TUI_BUILD_PACKAGE:-./infra/tui}"

    # runtime files: example config + permission/runtime yaml live under config/
    mkdir -p "$outdir/config"
    cp "$ROOT/config/accounts.example.yaml" "$outdir/config/"
    cp "$ROOT/config/README.md" "$outdir/config/"
    cp "$ROOT/config/mcp.example.yaml" "$ROOT/config/search_engine.example.yaml" "$outdir/config/"
    cp "$ROOT/config/seele.yaml" "$ROOT/config/seelex.yaml" "$outdir/config/"
    # 插件树是外包内容，随发布包分发而不入库（.gitignore 的 `/plugins/`）：仓库里没有
    # plugins/ 是合法状态（缺件），不是缺依赖。缺件时不造空目录——空目录会把
    # 「有没有插件载荷」变成看不出来的状态，明说零插件。
    if [ -d "$ROOT/plugins" ]; then
        cp -r "$ROOT/plugins" "$outdir/"
        find "$outdir/plugins" -name '*.local.yaml' -delete
    else
        echo -e "${YELLOW}[plugins] 仓库没有 plugins/（缺件：外包内容随发布包分发）：本平台树零插件${NC}"
    fi
    # 内置子代理角色配置（Agent Profile）随发行包分发，保证 ResolveBuiltinDir 可定位。
    if [ -d "$ROOT/agents" ]; then
        cp -r "$ROOT/agents" "$outdir/"
    else
        echo -e "${YELLOW}[agents] 仓库没有 agents/（缺件：内置子代理角色配置缺失）${NC}"
    fi
    bash "$ROOT/scripts/build-mbd-bridge.sh" "$os" "$arch" "$outdir"
    cp "$ROOT/LICENSE" "$ROOT/CHANGELOG.md" "$ROOT/README.md" "$outdir/"
    [ ! -f "$ROOT/README_EN.md" ] || cp "$ROOT/README_EN.md" "$outdir/"

    echo -e "${GREEN}[ok]   $os/$arch done${NC}"
done

# ---- archive into dist/archive ---------------------------------------------
echo ""
echo -e "${CYAN}[pack] generating archives into $ARCHIVE${NC}"
mkdir -p "$ARCHIVE"

for platform in "${!TARGETS[@]}"; do
    os="${platform%/*}"; arch="${platform#*/}"
    src="$DIST/${os}-${arch}"
    dirname="seelex-v${ARCHIVE_VERSION}-${os}-${arch}"
    archive="$ARCHIVE/${dirname}.tar.gz"

    echo -e "${YELLOW}[tar] $archive${NC}"
    cp -r "$src" "$ARCHIVE/$dirname"
    tar -czf "$archive" -C "$ARCHIVE" "$dirname"
    rm -rf "$ARCHIVE/$dirname"
    if command -v sha256sum >/dev/null 2>&1; then
        (cd "$ARCHIVE" && sha256sum "${dirname}.tar.gz" > "${dirname}.tar.gz.sha256")
    fi
done

echo -e "${CYAN}=== build complete ===${NC}"
echo "platform trees: $DIST/<os>-<arch>/"
echo "archives:       $ARCHIVE"
