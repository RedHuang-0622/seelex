# ============================================================================
# Sync the shipped plugin payload from the repository into the dev GUI baseline.
# ----------------------------------------------------------------------------
# 为什么要有这个脚本（2026-10-05 事故）：运行树 dist/seelex-gui-dev/plugins/ 一直
# 不是"每次都会刷新"的，它是一个**冻结的快照**——仓库把 curated.yaml 加进来之后，
# 包内那份至今缺席，app 启动期于是报"精选目录读不到（责任链上 3 个根都没有）"。
#
# 两条刷新通路，规则必须一致（本脚本 = PowerShell 侧，scripts/build-dev.sh 的
# sync_package_plugins = POSIX 侧）：
#   源   仓库 plugins/（发行载荷：插件目录 + curated.yaml + README.md）
#   目标 <P2 dev GUI 基线>/plugins/（build-layout.ps1 的 DevBaselineDir）
#   **全局覆写**：仓库 plugins/ 是唯一事实源。目标里不在仓库载荷中的顶级条目
#   （本机自加 / 仓库已删的插件）与旧文件先移到
#   <DevBaselineDir>/_plugins-removed/<时间戳>/（可恢复），再把仓库载荷整体覆盖
#   过去——包内不会残留旧插件或旧 SKILL.md，也不会出现"同名插件两份"。
#   备份目录不参与 app 的 plugins 责任链；确认无用后可手工删除。
#
# 用法：
#   scripts/sync-dev-plugins.ps1           # 全局覆写并打印移出项
#   scripts/sync-dev-plugins.ps1 -Quiet     # 只打印一行结论（flow / hook 用）
#   make sync-dev-plugins
# ============================================================================
param(
    [switch]$Quiet
)

$ErrorActionPreference = "Stop"
$Root = Split-Path -Parent $PSScriptRoot

. (Join-Path $PSScriptRoot "build-layout.ps1")
$Layout = Get-SeelexLayout
Assert-DistRootCleanLayout -DistRoot $Layout.DistRoot

$src = Join-Path $Root "plugins"
$dst = Join-Path $Layout.DevBaselineDir "plugins"

function Write-Line([string]$Text) {
    if (-not $Quiet) { Write-Host $Text }
}

if (-not (Test-Path -LiteralPath $src -PathType Container)) {
    throw "仓库 plugins/ 不存在（发行载荷的唯一事实源）: $src"
}

# 备份区：被移出的包内多余条目按时间戳存放，脚本不直接销毁现场。
$backupDir = Join-Path (Join-Path $Layout.DevBaselineDir "_plugins-removed") (Get-Date -Format "yyyyMMdd-HHmmss")
$removed = New-Object System.Collections.Generic.List[string]

New-Item -ItemType Directory -Force -Path $dst | Out-Null

# 1) 目标独有的顶级条目（本机自加 / 仓库已删的插件）整块移出。
#    这是"同名插件两份"的根因：旧脚本只覆盖不删目录，删掉的插件会永远留在包里。
$shipped = @(Get-ChildItem -LiteralPath $src -Force | ForEach-Object { $_.Name })
if (Test-Path -LiteralPath $dst -PathType Container) {
    foreach ($entry in @(Get-ChildItem -LiteralPath $dst -Force)) {
        if ($shipped -contains $entry.Name) { continue }
        $target = Join-Path $backupDir $entry.Name
        New-Item -ItemType Directory -Force -Path (Split-Path -Parent $target) | Out-Null
        Move-Item -LiteralPath $entry.FullName -Destination $target -Force
        $removed.Add("- $($entry.Name)")
    }
}

# 2) 共享插件目录里仓库已删除的旧文件（例如旧 references / 旧脚本）同样移出。
if (Test-Path -LiteralPath $dst -PathType Container) {
    foreach ($file in @(Get-ChildItem -LiteralPath $dst -Recurse -File -Force)) {
        $rel = $file.FullName.Substring($dst.Length).TrimStart("\")
        if (Test-Path -LiteralPath (Join-Path $src $rel) -PathType Leaf) { continue }
        $target = Join-Path $backupDir $rel
        New-Item -ItemType Directory -Force -Path (Split-Path -Parent $target) | Out-Null
        Move-Item -LiteralPath $file.FullName -Destination $target -Force
        $removed.Add("- $rel")
    }
}

# 3) 清掉移空后仍不在仓库载荷里的目录（自底向上，只删空目录；非空目录已在第 2 步
#    逐文件移出，因此这里不会留下半截旧目录）。
if (Test-Path -LiteralPath $dst -PathType Container) {
    foreach ($dir in @(Get-ChildItem -LiteralPath $dst -Recurse -Directory -Force | Sort-Object FullName -Descending)) {
        $rel = $dir.FullName.Substring($dst.Length).TrimStart("\")
        if (Test-Path -LiteralPath (Join-Path $src $rel) -PathType Container) { continue }
        if (-not (Get-ChildItem -LiteralPath $dir.FullName -Force)) {
            Remove-Item -LiteralPath $dir.FullName -Force
        }
    }
}

# 4) 全局覆写：无条件把仓库载荷覆盖进目标（不看时间戳/哈希，避免任何"没刷到"）。
Copy-Item -Path (Join-Path $src "*") -Destination $dst -Recurse -Force

# 桥接程序：按本平台编译进包内。放在覆写/清理之后——二进制不入库，永远不会出现在
# 源载荷里，先于清理会被当成"包内多余文件"移走。构建参数只在
# scripts/build-mbd-bridge.sh 一处。
& bash (Join-Path $Root "scripts/build-mbd-bridge.sh") "windows" "amd64" (Split-Path -Parent $dst)
if ($LASTEXITCODE -ne 0) { throw "omedit bridge build failed ($LASTEXITCODE)" }

if ($removed.Count -gt 0) {
    Write-Line ("[plugins] 移出包内多余条目 {0} 项（已备份到 {1}）" -f $removed.Count, $backupDir)
    if (-not $Quiet) {
        foreach ($line in ($removed | Sort-Object)) { Write-Host ("  {0}" -f $line) }
    }
}
Write-Line ("[plugins] {0} -> {1}（全局覆写，移出 {2} 项）" -f $src, $dst, $removed.Count)
