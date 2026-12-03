#!/usr/bin/env bash
# 编译 MBD Studio 插件的桥接程序到指定平台树。
#
# 唯一实现：Makefile package、GUI 构建脚本、发布脚本、dev 同步脚本都调用本文件，
# 不允许各自复制一遍 go build 参数（否则平台后缀/ldflags 会各漂各的）。
#
# 用法: scripts/build-mbd-bridge.sh <goos> <goarch> <outdir>
#   outdir 是**平台树根**（含 plugins/ 的那一级），不是插件目录。
set -euo pipefail

if [[ $# -ne 3 ]]; then
  echo "usage: $0 <goos> <goarch> <outdir>" >&2
  exit 2
fi

goos="$1"
goarch="$2"
outdir="$3"

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
pkg="$root/infra/mbd-bridge"
manifest="$root/plugins/mbd-studio/plugin.md"

if [[ ! -f "$manifest" ]]; then
  echo "[mbd-bridge] no plugins/mbd-studio, skipping" >&2
  exit 0
fi
if [[ ! -d "$pkg" ]]; then
  echo "[mbd-bridge] missing source package: $pkg" >&2
  exit 1
fi

ext=""
if [[ "$goos" == "windows" ]]; then
  ext=".exe"
fi

dest="$outdir/plugins/mbd-studio/bin"
mkdir -p "$dest"

CGO_ENABLED=0 GOOS="$goos" GOARCH="$goarch" \
  go build -trimpath -buildvcs=false -ldflags="-s -w -buildid=" \
  -o "$dest/mbd-bridge$ext" "$pkg"

# 交叉编译到非 Windows 时，宿主文件系统可能不保留可执行位。
if [[ "$goos" != "windows" ]]; then
  chmod +x "$dest/mbd-bridge"
fi

echo "[mbd-bridge] $goos/$goarch -> $dest/mbd-bridge$ext"
