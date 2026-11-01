#!/usr/bin/env bash
# .githooks 的**自测**（hermetic：在临时仓库里跑，不碰本仓库、不构建 30MB 二进制）。
#
# 为什么要有它：钩子是"人看不见的红线"——写坏了不会有人发现，直到某次提交把坏文件
# 放进去、或某次纯文档提交莫名其妙重建了两个二进制。这里把每条判据都跑一遍：
#   pre-commit：CRLF / BOM / 未格式化 / 禁入路径（tmp/）/ 真实配置；纯文档改动能过。
#   post-commit：**决策**本身——纯文档与纯用例提交必须跳过构建，源码/依赖改动必须构建；
#               2026-11-02 起还要判**建哪一组**（wi-p4-build）：只动 infra/hub|sessiond →
#               parts=services，只动 gui/ → parts=gui，共享代码 → parts=all。
#               构建命令用 SEELEX_BUILD_COMMAND 换成"写一行标记"的假脚本，因此自测
#               断言的是"钩子决定要构建（并用正确的产物组）"，不是"构建真的成功"
#               （真构建的两条判据在 scripts/build-dev-selftest.sh 与 pre-push）。
#
# 用法：bash scripts/hooks-selftest.sh          （退出码 0 = 全部通过）
set -uo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
HOOKS="$REPO_ROOT/.githooks"
WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT

pass=0
fail=0
note() { printf '%s\n' "$*"; }

# 守卫：任何写入都必须发生在临时目录里（曾经在 cd 失败的路径上把探针文件写进了仓库根，
# 那次由 pre-push 的 go build 抓出来——这里把判据前移）。
[[ -n "$WORK" && -d "$WORK" ]] || { echo "hooks-selftest: mktemp 失败" >&2; exit 1; }
cd "$WORK" || exit 1
printf 'sentinel\n' > "$WORK/.selftest-workdir" || exit 1
[[ -f "$WORK/.selftest-workdir" && "$(pwd)" == "$WORK"* ]] || { echo "hooks-selftest: 未能进入临时目录" >&2; exit 1; }
git init -q .
git config user.email "hooks-selftest@example.invalid"
git config user.name "hooks selftest"
git config core.hooksPath "$HOOKS"

marker="$WORK/build-invoked"
fake_build="$WORK/fake-build.sh"
cat > "$fake_build" <<'FAKE'
#!/usr/bin/env bash
# 钩子把产物组经 SEELEX_BUILD_PARTS 传给构建脚本 —— 记下来，判据才验得到"建哪一组"。
echo "${SEELEX_BUILD_PARTS:-<unset>}" >> "$MARKER_FILE"
FAKE
chmod +x "$fake_build"

# ── pre-commit ────────────────────────────────────────────────────────────────
unstage_all() { git reset -q >/dev/null 2>&1 || true; }

expect_pre_commit() {  # expect_pre_commit <名称> <block|pass> [额外命令…]
  local name="$1" expect="$2"; shift 2
  local out rc
  out="$("$@" 2>&1)"; rc=$?
  if { [[ "$expect" == block && $rc -ne 0 ]] || [[ "$expect" == pass && $rc -eq 0 ]]; }; then
    note "CASE pre-commit/$name: ok ($expect)"
    pass=$((pass + 1))
  else
    note "CASE pre-commit/$name: FAIL (rc=$rc, 期望 $expect)"; note "  $out"
    fail=$((fail + 1))
  fi
}

printf 'package probe\r\n' > crlf.go
git add -f crlf.go >/dev/null 2>&1
expect_pre_commit CRLF block bash "$HOOKS/pre-commit"
unstage_all; rm -f crlf.go

printf '\xef\xbb\xbfpackage probe\n' > bom.go
git add -f bom.go >/dev/null 2>&1
expect_pre_commit BOM block bash "$HOOKS/pre-commit"
unstage_all; rm -f bom.go

# gofmt 判据用**桩**驱动，避免依赖跑自测这个 shell 里有没有 Go：
#   dirty 桩 = 报出"这个文件没格式化"，clean 桩 = 什么都不报。
printf '#!/usr/bin/env bash\nprintf "%%s\\n" "$@"\n' > fake-gofmt-dirty.sh
printf '#!/usr/bin/env bash\nexit 0\n' > fake-gofmt-clean.sh
chmod +x fake-gofmt-dirty.sh fake-gofmt-clean.sh

printf 'package probe\n\nfunc  Unformatted( ){}\n' > messy.go
git add -f messy.go >/dev/null 2>&1
expect_pre_commit gofmt-unformatted block env SEELEX_GOFMT="$WORK/fake-gofmt-dirty.sh" bash "$HOOKS/pre-commit"
expect_pre_commit gofmt-clean pass env SEELEX_GOFMT="$WORK/fake-gofmt-clean.sh" bash "$HOOKS/pre-commit"
# 没有工具链时必须**说出来**（不能静默通过）。判据要精确到"Go 不在 PATH 里"，
# 不能顺手把 git 也摘掉——那样钩子连暂存区都读不到，测的就不是这条判据了。
no_go_path=""
while IFS= read -r entry; do
  case "$entry" in
    *golang/bin*|*/go/bin*) continue ;;
  esac
  no_go_path="${no_go_path:+$no_go_path:}$entry"
done < <(printf '%s' "$PATH" | tr ':' '\n')
out="$(env PATH="$no_go_path" SEELEX_GOFMT= SEELEX_GO= bash "$HOOKS/pre-commit" 2>&1)"; rc=$?
if [[ $rc -eq 0 && "$out" == *"未执行格式检查"* ]]; then
  note "CASE pre-commit/no-toolchain: ok (显式警告)"; pass=$((pass + 1))
else
  note "CASE pre-commit/no-toolchain: FAIL (rc=$rc)"; note "  $out"; fail=$((fail + 1))
fi
unstage_all; rm -f messy.go

mkdir -p tmp && printf 'scratch\n' > tmp/probe.txt
git add -f tmp/probe.txt >/dev/null 2>&1
expect_pre_commit tmp-path block bash "$HOOKS/pre-commit"
unstage_all; rm -rf tmp

mkdir -p config && printf 'accounts: []\n' > config/accounts.yaml
git add -f config/accounts.yaml >/dev/null 2>&1
expect_pre_commit real-config block bash "$HOOKS/pre-commit"
unstage_all; rm -rf config

printf 'note\n' > docs.md
git add -f docs.md >/dev/null 2>&1
expect_pre_commit docs-only pass bash "$HOOKS/pre-commit"

# ── post-commit 决策 ─────────────────────────────────────────────────────────
commit_and_hook() {  # commit_and_hook <提交信息> ；跑钩子，打印是否调用构建
  # 提交本身用 SEELEX_POST_COMMIT_BUILD=0 关掉钩子（否则会真的去构建本仓库的二进制——
  # 自测要断言的是"决策"，构建用下面的假命令跑）。
  SEELEX_POST_COMMIT_BUILD=0 git commit -q -m "$1" >/dev/null 2>&1 || true
  rm -f "$marker"
  MARKER_FILE="$marker" SEELEX_BUILD_COMMAND="$fake_build" bash "$HOOKS/post-commit" >/dev/null 2>&1 || true
  [[ -f "$marker" ]]
}

expect_post_commit() {  # expect_post_commit <名称> <skip|build> [标签前缀=post-commit]
  local name="$1" expect="$2" prefix="${3:-post-commit}"
  if { [[ "$expect" == build && -f "$marker" ]] || [[ "$expect" == skip && ! -f "$marker" ]]; }; then
    note "CASE $prefix/$name: ok ($expect)"
    pass=$((pass + 1))
  else
    note "CASE $prefix/$name: FAIL (期望 $expect)"; fail=$((fail + 1))
  fi
  rm -f "$marker"
}

# expect_post_commit_parts <名称> <all|services|gui|services,gui> [标签前缀=post-commit]：
# 断言的不只是"要不要建"，还有**建哪一组**（wi-p4-build：hub/sessiond 与 GUI 分开触发）。
expect_post_commit_parts() {
  local name="$1" expect="$2" prefix="${3:-post-commit}" got=""
  if [[ -f "$marker" ]]; then
    got="$(tr -d '\r\n' < "$marker")"
  fi
  if [[ "$got" == "$expect" ]]; then
    note "CASE $prefix/$name: ok (parts=$got)"
    pass=$((pass + 1))
  else
    note "CASE $prefix/$name: FAIL (期望 parts=$expect，实际 '${got:-<skip>}')"; fail=$((fail + 1))
  fi
  rm -f "$marker"
}

# 1) 纯文档提交 → 跳过
printf 'note\n' > docs.md
git add -f docs.md >/dev/null 2>&1
commit_and_hook "docs: self-test"
expect_post_commit docs-only skip

# 2) 纯用例提交（test/ 与 e2e/ 与根级 *_test.go）→ 跳过
mkdir -p test e2e
printf 'package test\n' > test/sample_test.go
printf 'package e2e\n' > e2e/sample_test.go
printf 'package probe\n' > root_test.go   # 会被 *_test.go 规则排除
git add -f test/sample_test.go e2e/sample_test.go root_test.go >/dev/null 2>&1
commit_and_hook "test: self-test cases"
expect_post_commit test-only skip

# 3) 源码改动 → 构建
printf 'package probe\n' > source.go
git add -f source.go >/dev/null 2>&1
commit_and_hook "feat: self-test source"
expect_post_commit_parts source all

# 4) 依赖清单改动 → 构建
printf 'module probe\n' > go.mod
git add -f go.mod >/dev/null 2>&1
commit_and_hook "chore: self-test go.mod"
expect_post_commit_parts go-mod all

# 5) 目录改名：从 test/ 挪到别处仍然算源码改动
git mv test/sample_test.go sample_live.go >/dev/null 2>&1
commit_and_hook "refactor: self-test rename"
expect_post_commit_parts rename-to-source all

# 6) 内嵌前端改动 → 只打 GUI（前端资源只 embed 在 gui 包里，控制台产物不变）
mkdir -p gui/frontend/dist
printf 'console.log("probe")\n' > gui/frontend/dist/probe.js
git add -f gui/frontend/dist/probe.js >/dev/null 2>&1
commit_and_hook "feat: self-test embedded frontend"
expect_post_commit_parts frontend gui

# 7) 只动服务端（infra/hub、infra/sessiond 下的非用例改动）→ 只重建 services
mkdir -p infra/hub
printf 'package hub\n' > infra/hub/server.go
git add -f infra/hub/server.go >/dev/null 2>&1
commit_and_hook "feat(hub): self-test hub-only"
expect_post_commit_parts hub-only services

# 8) 只动 sessiond → 同样归 services（hub 与 sessiond 是一个版本单元）
mkdir -p infra/sessiond
printf 'package sessiond\n' > infra/sessiond/main.go
git add -f infra/sessiond/main.go >/dev/null 2>&1
commit_and_hook "feat(sessiond): self-test sessiond-only"
expect_post_commit_parts sessiond-only services

# 9) 共享代码（application/ 这类四产物都编译的包）→ 必须建全部，不能只建一组
mkdir -p application/hub
printf 'package hub\n' > application/hub/index.go
git add -f application/hub/index.go >/dev/null 2>&1
commit_and_hook "feat: self-test shared package"
expect_post_commit_parts shared-code all

# 10) hub 与 gui 同时改动 → 两组都要建（顺序固定：services 在前）
printf 'package hub\n\n// touched\n' > infra/hub/server.go
printf 'console.log("probe2")\n' > gui/frontend/dist/probe.js
git add -f infra/hub/server.go gui/frontend/dist/probe.js >/dev/null 2>&1
commit_and_hook "feat: self-test hub+gui"
expect_post_commit_parts hub-and-gui services,gui

# 11) 服务端目录里的**纯用例**改动 → 跳过（用例不进二进制）
printf 'package hub\n' > infra/hub/server_test.go
git add -f infra/hub/server_test.go >/dev/null 2>&1
commit_and_hook "test(hub): self-test hub test only"
expect_post_commit hub-test-only skip

# 12) **合并提交**同样要判：leader 用 `git merge --no-ff` 把工作项合进主线是常态，
#     而 `git diff-tree` 在合并提交上默认**不列路径**（要 `-m`）。漏了这条，
#     合并进来的源码改动会让钩子永远判"未触及构建路径"，产物常年不自更新
#     （2026-11-02 实测：wi-p4-build-legacy 的合并提交改了 scripts/ 与 infra/**/*.go，
#     钩子却报 skip，dist/bin 时间戳没动）。这里造一个真合并提交来钉住它。
git checkout -q -b selftest-merge-side
printf 'package probe\n\n// side\n' > merged_source.go
git add -f merged_source.go >/dev/null 2>&1
SEELEX_POST_COMMIT_BUILD=0 git commit -q -m "feat: self-test merge side" >/dev/null 2>&1
git checkout -q -
printf 'note2\n' > docs2.md
git add -f docs2.md >/dev/null 2>&1
SEELEX_POST_COMMIT_BUILD=0 git commit -q -m "docs: self-test merge base" >/dev/null 2>&1
SEELEX_POST_COMMIT_BUILD=0 git merge -q --no-ff selftest-merge-side -m "merge: self-test merge commit" >/dev/null 2>&1 || true
rm -f "$marker"
MARKER_FILE="$marker" SEELEX_BUILD_COMMAND="$fake_build" bash "$HOOKS/post-commit" >/dev/null 2>&1 || true
expect_post_commit_parts merge-commit all

# 13) 内嵌资源（//go:embed）改动 → 必须重建。它不以 .go 结尾，但会**进二进制**：
#     internal/bootseed/assets/ 是首启默认档的来源，kernel/prompt/assets/ 是提示词资源。
#     2026-11-02 实测踩到：改了 assets 里的默认 config 却被判"未触及构建路径"，
#     dist/bin 里跑的还是旧的默认档——与 12) 的合并提交属同一类"静默漏建"。
mkdir -p internal/bootseed/assets/config
printf 'continuation:\n  enabled: true\n' > internal/bootseed/assets/config/probe.yaml
git add -f internal/bootseed/assets/config/probe.yaml >/dev/null 2>&1
commit_and_hook "fix: self-test embedded bootseed asset"
expect_post_commit_parts embedded-bootseed-asset all

mkdir -p kernel/prompt/assets/system
printf 'probe prompt\n' > kernel/prompt/assets/system/probe.md
git add -f kernel/prompt/assets/system/probe.md >/dev/null 2>&1
commit_and_hook "fix: self-test embedded prompt asset"
expect_post_commit_parts embedded-prompt-asset all

# ── post-merge 决策（fast-forward 落盘）─────────────────────────────────────
# ff 合并**不产生提交事件**，post-commit 不会跑，产物却该重建。
# 2026-11-02 实测根因：teammate 的改动经 ff/rebase 落进 main → 钩子从未触发 →
# dist/bin 停在 `proto v4` 而源码已是 `ProtoVersion = 5`。post-merge 把
# ORIG_HEAD..HEAD 交给 post-commit 的同一套分组判定（判定规则只有一份）。

# expect_ff_merge <分支> <用例名>：ff 合并**失败**时用例前提不成立（会静默退化成
# "没合并所以跳过"的假绿），必须显式判红，不能靠后面的断言兜。
expect_ff_merge() {
  if SEELEX_POST_COMMIT_BUILD=0 git merge -q --ff-only "$1" >/dev/null 2>&1; then
    return 0
  fi
  note "CASE post-merge/$2: FAIL (前提不成立：ff 合并未成功，后续断言会退化成假绿)"
  fail=$((fail + 1))
  return 1
}

# 14) ff 合并里有源码 → 重建全部（共享代码四产物都会变）
# 顺序要求：**先在主分支把 docs 提交做完，再开分支**。反过来的话主分支领先于
# 分叉点，`--ff-only` 直接失败，用例会假装"跳过"——本用例第一版就是这么写错的。
printf 'note3\n' > docs3.md
git add -f docs3.md >/dev/null 2>&1
SEELEX_POST_COMMIT_BUILD=0 git commit -q -m "docs: self-test ff base" >/dev/null 2>&1
git checkout -q -b selftest-ff-side
printf 'package probe\n\n// ff\n' > ff_source.go
git add -f ff_source.go >/dev/null 2>&1
SEELEX_POST_COMMIT_BUILD=0 git commit -q -m "feat: self-test ff side" >/dev/null 2>&1
git checkout -q -
expect_ff_merge selftest-ff-side ff-merge-source || true
rm -f "$marker"
MARKER_FILE="$marker" SEELEX_BUILD_COMMAND="$fake_build" bash "$HOOKS/post-merge" >/dev/null 2>&1 || true
expect_post_commit_parts ff-merge-source all post-merge

# 15) ff 合并里只有文档 → 跳过（不能退化成"只要合并就重建"）
git checkout -q -b selftest-ff-docs
printf 'note4\n' > docs4.md
git add -f docs4.md >/dev/null 2>&1
SEELEX_POST_COMMIT_BUILD=0 git commit -q -m "docs: self-test ff docs side" >/dev/null 2>&1
git checkout -q -
expect_ff_merge selftest-ff-docs ff-merge-docs-only || true
rm -f "$marker"
MARKER_FILE="$marker" SEELEX_BUILD_COMMAND="$fake_build" bash "$HOOKS/post-merge" >/dev/null 2>&1 || true
expect_post_commit ff-merge-docs-only skip post-merge

note "---- hooks self-test: pass=$pass fail=$fail"
[[ $fail -eq 0 ]]
