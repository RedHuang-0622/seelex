#!/usr/bin/env bash
# ============================================================================
# 五产物 --version 一致（P0 判据的机械守卫，P3 起含启动壳 seelex.exe）
# ----------------------------------------------------------------------------
# P0 判据原文：「四个产物的 --version 输出里 Version 与 ProtoVersion 完全一致」；
# P3 起扩到**五产物**（多出来的 seelex.exe 是启动壳/supervisor 入口）。
# 这条脚本就是那种"必须在 CI 里能红"的读法：拿 dist/bin 下的五个真 exe 各跑一次
# --version，逐字比对。
#
# 为什么不能只靠 go test：Go 测试只能钉住"四产物共用 boot.WriteVersion 这一个
# 格式"（见 boot/version_surface_test.go），钉不住"构建脚本真的把这四个产物都
# 接到了那个 helper 上"。两边都要有，缺一半就还剩一半的真事故能溜过去（2026-11
# 的实际缺口就是这么产生的：TUI/GUI 只印一行 Version，hub/sessiond 印两行）。
#
# 两个坑写在这里，别再踩：
#   1) seelex_gui 是 -H windowsgui 子系统：直接跑时它的 stdout 不在控制台上，
#      必须**重定向到文件**才能读到（PowerShell 的 `$out = & exe --version` 读不到）。
#   2) 输出要按 LF 归一：Windows 下是 CRLF，不归一就会把"完全一致"判成不一致。
#
# 用法：
#   scripts/version-surface-check.sh                 # 只看 dist/bin 里已有的四产物
#   scripts/version-surface-check.sh --build         # 先 scripts/build-dev.sh all 再比对
#   scripts/version-surface-check.sh --bin-dir <dir> # 指定产物目录（默认 dist/bin）
#   scripts/version-surface-check.sh --expect <ver>  # 额外要求 Version 行等于 <ver>
#
# 退出码：0 一致 / 1 不一致或缺产物 / 2 用法错误
# ============================================================================
set -uo pipefail

ARTIFACTS=(seelex seelex_tui seelex_gui seelex-hub seelex-sessiond seelex-dot-sessiond seelex-memoryd)

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT" || exit 2

BIN_DIR="dist/bin"
BUILD=0
EXPECT=""

usage() {
  sed -n '2,32p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'
}

die_usage() {
  echo "[version-surface] $*" >&2
  echo "[version-surface] 用法见 scripts/version-surface-check.sh --help" >&2
  exit 2
}

while (($#)); do
  case "$1" in
    --build)
      BUILD=1
      shift
      ;;
    --bin-dir)
      (($# >= 2)) || die_usage "--bin-dir 缺参数"
      BIN_DIR="$2"
      shift 2
      ;;
    --expect)
      (($# >= 2)) || die_usage "--expect 缺参数"
      EXPECT="$2"
      shift 2
      ;;
    -h | --help)
      usage
      exit 0
      ;;
    *)
      die_usage "未知参数：$1"
      ;;
  esac
done

fail=0
note() { echo "[version-surface] $*"; }

if ((BUILD)); then
  # 复用权威构建配方（产物路径、tags、ldflags 都只有一处定义）。
  # SEELEX_BUILD_IN_WORKTREE=1：允许在 linked worktree 里构建（手工验收/CI 都需要）。
  note "重建五产物：scripts/build-dev.sh all"
  if ! SEELEX_BUILD_IN_WORKTREE=1 scripts/build-dev.sh all; then
    echo "[version-surface] 构建失败：五产物没全出来，判据无从验证" >&2
    exit 1
  fi
fi

if command -v timeout >/dev/null 2>&1; then
  timeout_secs=30
else
  timeout_secs=0
fi

run_version() { # run_version <exe> <out-file> <err-file>
  local exe="$1" out="$2" err="$3"
  if ((timeout_secs > 0)); then
    timeout "$timeout_secs" "$exe" --version >"$out" 2>"$err"
  else
    "$exe" --version >"$out" 2>"$err"
  fi
}

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

declare -A OUTPUTS=()
for artifact in "${ARTIFACTS[@]}"; do
  exe="$BIN_DIR/$artifact.exe"
  [[ -f "$exe" ]] || exe="$BIN_DIR/$artifact"
  if [[ ! -f "$exe" ]]; then
    echo "[version-surface] 缺少产物：$BIN_DIR/$artifact(.exe) —— 先 scripts/build-dev.sh all" >&2
    fail=1
    continue
  fi
  raw="$tmp/$artifact.raw"
  errf="$tmp/$artifact.err"
  if ! run_version "$exe" "$raw" "$errf"; then
    echo "[version-surface] $artifact --version 非 0 退出（stderr 见下）" >&2
    sed 's/^/    /' "$errf" >&2 || true
    fail=1
    continue
  fi
  # CRLF -> LF（Windows 产物）
  tr -d '\r' <"$raw" >"$tmp/$artifact.out"
  OUTPUTS["$artifact"]="$(cat "$tmp/$artifact.out")"
done

if ((fail)); then
  echo "[version-surface] 红：五产物没跑齐" >&2
  exit 1
fi

# ── 逐条校验：两行、第二行 proto vN、四个产物的整体输出逐字相同 ──────────────
reference_name="${ARTIFACTS[0]}"
reference_file="$tmp/$reference_name.out"
reference_text="${OUTPUTS[$reference_name]}"

for artifact in "${ARTIFACTS[@]}"; do
  file="$tmp/$artifact.out"
  lines=0
  while IFS= read -r line || [[ -n "$line" ]]; do
    lines=$((lines + 1))
  done <"$file"
  if ((lines != 2)); then
    echo "[version-surface] 红：$artifact 的 --version 是 $lines 行，必须是两行（Version / proto vN）" >&2
    sed 's/^/    /' "$file" >&2
    fail=1
    continue
  fi
  first="$(sed -n '1p' "$file")"
  second="$(sed -n '2p' "$file")"
  if [[ -z "$first" ]]; then
    echo "[version-surface] 红：$artifact 的 Version 行是空的" >&2
    fail=1
  fi
  if ! printf '%s' "$second" | grep -Eq '^proto v[0-9]+$'; then
    echo "[version-surface] 红：$artifact 的第二行不是 \`proto vN\`，而是 \`$second\`" >&2
    fail=1
  fi
  if [[ -n "$EXPECT" && "$first" != "$EXPECT" ]]; then
    echo "[version-surface] 红：$artifact 的 Version = \`$first\`，期望 \`$EXPECT\`" >&2
    fail=1
  fi
  if ! cmp -s "$reference_file" "$file"; then
    echo "[version-surface] 红：$artifact 的 --version 与 $reference_name 不是逐字一致" >&2
    diff -u "$reference_file" "$file" | sed 's/^/    /' >&2 || true
    fail=1
  fi
done

if ((fail)); then
  echo "[version-surface] 五产物输出（左=产物，右=逐行）：" >&2
  for artifact in "${ARTIFACTS[@]}"; do
    echo "  $artifact:" >&2
    sed 's/^/    /' "$tmp/$artifact.out" >&2
  done
  exit 1
fi

note "一致（五个产物逐字相同）："
for artifact in "${ARTIFACTS[@]}"; do
  echo "  $artifact:"
  sed 's/^/    /' "$tmp/$artifact.out"
done
note "reference=${reference_text}（五条完全相同的两行）"
exit 0
