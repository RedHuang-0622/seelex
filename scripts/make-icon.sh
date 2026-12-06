#!/usr/bin/env bash
# ============================================================================
# Seelex 图标资源：从品牌 logo 生成 Windows 图标（.ico）与链接用的 .syso。
#
#   gui/icons/seelex-logo.png   ← 品牌源图（唯一事实，改图标只改这里）
#   gui/icons/seelex.ico        ← 多尺寸 ICO（16/24/32/48/64/128/256），入库
#   gui/frontend/dist/assets/seelex-logo.png ← 前端品牌位用的小图（128，入库）
#   internal/brandicons/seelex.ico           ← 同一份 .ico 的副本（运行期托盘图标的内置
#                                              兜底，//go:embed 用；由本脚本统一写出）
#   infra/tui/rsrc_windows_amd64.syso
#                              ← windres 产物，放在组合根包目录（根包已随
#                                 2026-11-11 tui-slimming M3b 退役；infra/mono 随
#                                 2026-11-21 mono 产物退役删除，seelex.exe 也从
#                                 ./infra/tui 构建；Go 在 windows/amd64 构建时按
#                                 **包目录**自动链接 syso，该目标会写进 exe 的
#                                 图标资源，快捷方式 / 任务栏 / 资源管理器都取它）
#
# 用法：
#   scripts/make-icon.sh              重新生成 .ico、前端小图与 .syso
#   scripts/make-icon.sh --syso-only  只重建 .syso（.ico 已入库时用，构建脚本走这条）
#
# 依赖与降级：
#   - .ico 需要 Python + Pillow（只在本机改品牌图时才需要；.ico 已入库，构建不需要）；
#   - .syso 需要 windres（MinGW binutils）。没有 windres 时**跳过并说明**，不让构建失败
#     ——图标是表现层资源，缺它不该挡住任何平台的构建。
# ============================================================================
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

SRC="gui/icons/seelex-logo.png"
ICO="gui/icons/seelex.ico"
RC="gui/icons/icon.rc"
WEB="gui/frontend/dist/assets/seelex-logo.png"

MODE="${1:-}"

if [[ "$MODE" != "--syso-only" ]]; then
  if [[ ! -f "$SRC" ]]; then
    echo "[icon] missing $SRC (品牌源图入库后才能重建图标)" >&2
    exit 1
  fi
  if ! command -v python >/dev/null 2>&1; then
    echo "[icon] python not found: 跳过 .ico 重建（已入库的 $ICO 继续用）" >&2
  else
    python - "$SRC" "$ICO" "$WEB" <<'PY'
import sys
from PIL import Image

src_path, ico_path, web_path = sys.argv[1], sys.argv[2], sys.argv[3]
image = Image.open(src_path).convert("RGBA")

# 源图四周有透明留白（品牌 canvas 比图形本身大一圈）：先按 alpha 裁到图形，再补 4%
# 边距并摆到正方形画布上。不裁的话，26px 的品牌位会显示成一个缩小的白块，
# 图标也会在任务栏/资源管理器里显得比同类应用小一圈。
# 裁切基准是**看得见的底板**（alpha ≥ 128），不是画布上 alpha≈1..16 的灰尘：
# getbbox() 取 alpha>0，而源图四周存着一圈肉眼不可见的近透明像素（左 71px、上
# 100px 量级），按它裁会把底板压到画布的 82%，垂直方向还偏 4% —— 26px 的品牌位
# 会显得比自己那个盒小一圈、并且往下坠 1px。灰尘不参与构图。
alpha = image.getchannel("A").point(lambda v: 255 if v >= 128 else 0)
bbox = alpha.getbbox()
if bbox:
    image = image.crop(bbox)
side = max(image.size)
pad = max(1, int(side * 0.04))
canvas = Image.new("RGBA", (side + 2 * pad, side + 2 * pad), (0, 0, 0, 0))
canvas.paste(image, ((canvas.width - image.width) // 2, (canvas.height - image.height) // 2))
image = canvas

# 资源管理器/任务栏/标题栏会各取一档：小尺寸给 16/24/32/48，高 DPI 给 64/128/256。
image.save(ico_path, sizes=[(16, 16), (24, 24), (32, 32), (48, 48), (64, 64), (128, 128), (256, 256)])
# 前端品牌位显示 26px：128 给 HiDPI 留 4x 余量，体积只有几 KB。
image.resize((128, 128), Image.LANCZOS).save(web_path)
print(f"[icon] wrote {ico_path} + {web_path} (trimmed from {src_path})")
PY
  fi
fi

# 内置兜底副本：internal/brandicons 用 //go:embed 提供运行期托盘图标的内置兜底。
# go:embed 不能跨目录引用 gui/icons/seelex.ico，而 A 类资产位置不动，所以由**本脚本**
# （唯一的图标生成入口）把同一份 .ico 复制过去；漂移由
# internal/brandicons 的 TestEmbeddedFallbackIsTheRepositoryIcon 钉成红。
BUILTIN_COPY="internal/brandicons/seelex.ico"
if [[ -f "$ICO" ]]; then
  mkdir -p "$(dirname "$BUILTIN_COPY")"
  cp -f "$ICO" "$BUILTIN_COPY"
  echo "[icon] wrote $BUILTIN_COPY（运行期内置兜底副本）"
else
  echo "[icon] missing $ICO：跳过内置兜底副本刷新（internal/brandicons/seelex.ico 可能已漂移，跑本脚本修）" >&2
fi

if ! command -v windres >/dev/null 2>&1; then
  echo "[icon] windres not found: 跳过 tui 的 syso（exe 将没有自定义图标，其余功能不受影响）"
  exit 0
fi

# TUI 组合根（./infra/tui，-tags tui）必须有图标资源：2026-11-21 mono 退役后
# seelex.exe 与 seelex_tui.exe 都从 ./infra/tui 构建，syso 按包目录自动链接，
# 产物路径跟着构建入口走（根包退役后旧仓库根 syso、mono 退役后 infra/mono syso
# 均为死资源，已删）。
TUI_SYSO="infra/tui/rsrc_windows_amd64.syso"
windres "$RC" -O coff -o "$TUI_SYSO" --include-dir "$(dirname "$RC")"
echo "[icon] wrote $TUI_SYSO"

# 启动器（D18 转发壳）**也必须**带自己的图标资源：
# 用户双击的是它，资源管理器显示的是**它自己的**资源，而不是它转发过去的
# dist/bin/*.exe 的资源。少了这一份，guidev 里的启动器就是系统通用图标。
LAUNCHER_SYSO="infra/legacy-launcher/rsrc_windows_amd64.syso"
windres "$RC" -O coff -o "$LAUNCHER_SYSO" --include-dir "$(dirname "$RC")"
echo "[icon] wrote $LAUNCHER_SYSO"

# split 启动项也是用户直接双击的对象，必须有同一份品牌图标资源。
STARTUP_SYSO="infra/startup-launcher/rsrc_windows_amd64.syso"
windres "$RC" -O coff -o "$STARTUP_SYSO" --include-dir "$(dirname "$RC")"
echo "[icon] wrote $STARTUP_SYSO"
