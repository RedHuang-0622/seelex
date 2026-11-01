#!/usr/bin/env bash
# scripts/build-dev.sh 的 **hermetic 自测**：在临时"仓库"里跑，用假 Go 驱动，
# 不碰本仓库、不构建 30MB 二进制、不等一分钟。
#
# 假 go 只认识 `build … -o <path> <pkg>`：把一行标记写进 -o 目标；
# 设了 FAKE_GO_FAIL=<子串> 时**先写半成品再失败**——这正是"半成品覆盖旧产物"
# 事故的现场复现，用来证明我们的暂存+发布顺序真的挡住了它。
#
# 判据（wi-p4-build 验收里能自动化的四条）：
#   1) all 组一次建出 dist/bin 四产物，且两条旧路径是同一份字节；
#   2) services / gui 分组**只动自己那组**，别的产物字节不变；
#   3) 任一产物失败 -> 非 0 退出、四产物字节全不变、不留 *.new.* 暂存；
#   4) 未知组 / 没有 Go 工具链 -> 非 0 退出且把原因说清楚（不许静默成功）。
#
# 用法：bash scripts/build-dev-selftest.sh        （退出码 0 = 全部通过）
set -uo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT

# 守卫：任何写入都必须发生在临时目录里。
[[ -n "$WORK" && -d "$WORK" ]] || { echo "build-dev-selftest: mktemp 失败" >&2; exit 1; }

FAKE_REPO="$WORK/repo"
BIN="$FAKE_REPO/dist/bin"
SNAP="$WORK/snap"
BUILD_LOG="$WORK/build.log"
mkdir -p "$FAKE_REPO/scripts" "$BIN" "$SNAP" "$FAKE_REPO/config" "$FAKE_REPO/plugins/probe"
cp "$REPO_ROOT/scripts/build-dev.sh" "$FAKE_REPO/scripts/build-dev.sh"
printf 'limits: {}\n' >"$FAKE_REPO/config/seelex.yaml"
printf 'probe\n' >"$FAKE_REPO/plugins/probe/plugin.md"

# ── 假 go ───────────────────────────────────────────────────────────────────
cat >"$WORK/fake-go" <<'FAKE'
#!/usr/bin/env bash
out=""
prev=""
pkg=""
for a in "$@"; do
  if [[ "$prev" == "-o" ]]; then out="$a"; fi
  prev="$a"
  pkg="$a"
done
if [[ -z "$out" ]]; then
  echo "fake-go: 缺少 -o" >&2
  exit 2
fi
printf 'FAKE pkg=%s tag=%s\n' "$pkg" "${FAKE_GO_TAG:-none}" >"$out"
if [[ -n "${FAKE_GO_FAIL:-}" && "$pkg" == *"${FAKE_GO_FAIL}"* ]]; then
  # 先写半成品再失败：模拟"编译器已经落了一半字节"的现场。
  printf 'HALF-BUILT' >>"$out"
  echo "fake-go: 故意编译失败（$pkg）" >&2
  exit 1
fi
exit 0
FAKE
chmod +x "$WORK/fake-go"

pass=0
fail=0
ok() {
  echo "CASE $1: ok"
  pass=$((pass + 1))
}
bad() {
  echo "CASE $1: FAIL — $2"
  fail=$((fail + 1))
}

# run_build <parts> [额外 ENV=VAL...]：在假仓库里跑构建脚本，输出进 $BUILD_LOG。
run_build() {
  local parts="$1"
  shift
  (
    cd "$FAKE_REPO" || exit 1
    env SEELEX_GO="$WORK/fake-go" SEELEX_BUILD_PARTS="$parts" "$@" bash scripts/build-dev.sh
  ) >"$BUILD_LOG" 2>&1
}

snapshot() {
  rm -f "$SNAP"/*.exe
  local f
  for f in "$BIN"/*.exe; do
    [[ -f "$f" ]] || continue
    cp -f "$f" "$SNAP/$(basename "$f")"
  done
}

# same_as_snapshot <产物基名...>：全部与快照逐字节相同。
same_as_snapshot() {
  local n
  for n in "$@"; do
    if ! cmp -s "$BIN/$n.exe" "$SNAP/$n.exe"; then
      return 1
    fi
  done
  return 0
}

# changed_vs_snapshot <产物基名...>：全部与快照不同。
changed_vs_snapshot() {
  local n
  for n in "$@"; do
    if cmp -s "$BIN/$n.exe" "$SNAP/$n.exe"; then
      return 1
    fi
  done
  return 0
}

staged_leftovers() {
  local n=0 f
  for f in "$BIN"/*.new.*; do
    [[ -e "$f" ]] || continue
    n=$((n + 1))
  done
  printf '%s' "$n"
}

# ── 1) all：四产物齐 ────────────────────────────────────────────────────────
run_build all FAKE_GO_TAG=v1
rc=$?
missing=""
for n in seelex_tui seelex_gui seelex-hub seelex-sessiond; do
  if [[ ! -s "$BIN/$n.exe" ]]; then
    missing="$missing $n"
  fi
done
if [[ $rc -eq 0 && -z "$missing" ]]; then
  ok "all/four-artifacts"
else
  bad "all/four-artifacts" "rc=$rc missing:$missing"
  sed 's/^/  /' "$BUILD_LOG"
fi

# 2) 旧路径是同一份字节（复制而非二次编译 = 不会版本漂移）
if cmp -s "$BIN/seelex_tui.exe" "$FAKE_REPO/dist/dev/seelex.exe" &&
  cmp -s "$BIN/seelex_gui.exe" "$FAKE_REPO/dist/seelex-gui-dev/seelex-gui.exe"; then
  ok "all/legacy-paths"
else
  bad "all/legacy-paths" "dist/dev/seelex.exe 或 dist/seelex-gui-dev/seelex-gui.exe 与 dist/bin 不一致"
fi

# 3) gui 组带上了包内 config/ 与 plugins/ 同步
if cmp -s "$FAKE_REPO/config/seelex.yaml" "$FAKE_REPO/dist/seelex-gui-dev/config/seelex.yaml" &&
  [[ -f "$FAKE_REPO/dist/seelex-gui-dev/plugins/probe/plugin.md" ]]; then
  ok "all/package-sync"
else
  bad "all/package-sync" "gui 组没有同步包内 config/ 与 plugins/"
fi

# ── 4) services 组：只动 hub + sessiond ─────────────────────────────────────
snapshot
run_build services FAKE_GO_TAG=v2
rc=$?
if [[ $rc -eq 0 ]] && changed_vs_snapshot seelex-hub seelex-sessiond; then
  ok "parts/services-rebuilt"
else
  bad "parts/services-rebuilt" "rc=$rc（hub/sessiond 应重建）"
  sed 's/^/  /' "$BUILD_LOG"
fi
if same_as_snapshot seelex_tui seelex_gui; then
  ok "parts/services-leaves-tui-gui"
else
  bad "parts/services-leaves-tui-gui" "只改服务端却动了 tui/gui 产物"
fi

# ── 5) gui 组：只动 GUI ─────────────────────────────────────────────────────
snapshot
run_build gui FAKE_GO_TAG=v3
rc=$?
if [[ $rc -eq 0 ]] && changed_vs_snapshot seelex_gui; then
  ok "parts/gui-rebuilt"
else
  bad "parts/gui-rebuilt" "rc=$rc（gui 应重建）"
  sed 's/^/  /' "$BUILD_LOG"
fi
if same_as_snapshot seelex_tui seelex-hub seelex-sessiond; then
  ok "parts/gui-leaves-consoles-and-services"
else
  bad "parts/gui-leaves-consoles-and-services" "只改 gui 却动了 tui/hub/sessiond 产物"
fi

# ── 6) 失败注入：非 0 退出、旧产物一个都不动、不留暂存 ──────────────────────
snapshot
run_build services FAKE_GO_TAG=v4 FAKE_GO_FAIL=/infra/sessiond
rc=$?
if [[ $rc -ne 0 ]]; then
  ok "fail/nonzero-exit"
else
  bad "fail/nonzero-exit" "构建失败却返回 0"
fi
if grep -q 'seelex-sessiond' "$BUILD_LOG"; then
  ok "fail/names-failing-artifact"
else
  bad "fail/names-failing-artifact" "日志没有点名失败的产物"
  sed 's/^/  /' "$BUILD_LOG"
fi
if same_as_snapshot seelex_tui seelex_gui seelex-hub seelex-sessiond; then
  ok "fail/keeps-previous-artifacts"
else
  bad "fail/keeps-previous-artifacts" "失败后 dist/bin 里有产物被替换（半成品发布了）"
fi
leftovers="$(staged_leftovers)"
if [[ "$leftovers" == "0" ]]; then
  ok "fail/no-staged-leftovers"
else
  bad "fail/no-staged-leftovers" "dist/bin 里残留 $leftovers 个 *.new.* 暂存文件"
fi

# ── 7) 未知组：说清楚并且非 0 ───────────────────────────────────────────────
run_build bogus
rc=$?
if [[ $rc -ne 0 ]] && grep -q '未知产物组' "$BUILD_LOG"; then
  ok "cli/unknown-part-rejected"
else
  bad "cli/unknown-part-rejected" "rc=$rc（未知组必须非 0 且点名）"
  sed 's/^/  /' "$BUILD_LOG"
fi

# ── 8) 没有 Go 工具链：说清楚并且非 0（不能静默成功）────────────────────────
(
  cd "$FAKE_REPO" || exit 1
  env -u SEELEX_GO PATH=/usr/bin:/bin SEELEX_BUILD_PARTS=all bash scripts/build-dev.sh
) >"$BUILD_LOG" 2>&1
rc=$?
if [[ $rc -ne 0 ]] && grep -q '找不到 Go 工具链' "$BUILD_LOG"; then
  ok "toolchain/missing-go-is-loud"
else
  bad "toolchain/missing-go-is-loud" "rc=$rc（没有 Go 必须非 0 且说明）"
  sed 's/^/  /' "$BUILD_LOG"
fi

echo "---- build-dev self-test: pass=$pass fail=$fail"
[[ $fail -eq 0 ]]
