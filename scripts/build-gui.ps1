# ============================================================================
# Seelex Windows GUI build and package script.
# Usage:
#   .\scripts\build-gui.ps1 [-Version "v0.0.2"] [-BuildKind Publish|Dev]
#                           [-LocalConfigPath "config/accounts.yaml"]
# ----------------------------------------------------------------------------
# Output follows the canonical build layout (single source of truth:
# scripts/build-layout.ps1, mirror table in .claude/build-convention.md).
# The final package lands ONLY in
#   dist/archive/seelex-v<ver>-windows-amd64-gui.zip
#   dist/archive/seelex-v<ver>-windows-amd64-gui.zip.sha256
# The expanded package folder is a transient staging dir under dist/archive/
# and is removed after compression. Nothing is written flat into dist/ or
# anywhere outside the canonical partitions.
# ============================================================================
param(
    [string]$Version = "dev",
    [ValidateSet("Publish", "Dev")]
    [string]$BuildKind = "Publish",
    [string]$LocalConfigPath = ""
)

$ErrorActionPreference = "Stop"
$Root = Split-Path -Parent $PSScriptRoot

. (Join-Path $PSScriptRoot "build-layout.ps1")
$Layout = Get-SeelexLayout
$DistRoot    = $Layout.DistRoot
$ArchiveRoot = $Layout.ArchiveRoot
Assert-DistRootCleanLayout -DistRoot $DistRoot

$ArchiveVersion = $Version.TrimStart("v")
$PackageName    = "seelex-v$ArchiveVersion-windows-amd64-gui"
$ArchivePath    = Join-Path $ArchiveRoot "$PackageName.zip"
$StageRoot      = Join-Path $ArchiveRoot ".stage-$PackageName"

$configSource = $null
if ($BuildKind -eq "Dev") {
    if (-not $LocalConfigPath) {
        throw "dev GUI build requires a local account configuration"
    }
    $configSource = $LocalConfigPath
    if (-not [System.IO.Path]::IsPathRooted($configSource)) {
        $configSource = Join-Path $Root $configSource
    }
    if (-not (Test-Path -LiteralPath $configSource -PathType Leaf)) {
        throw "local GUI account configuration is not a regular file"
    }
}
elseif ($LocalConfigPath) {
    throw "publish GUI build must not receive a local account configuration"
}

New-Item -ItemType Directory -Force -Path $ArchiveRoot | Out-Null
if (Test-Path $StageRoot) {
    Remove-Item -Recurse -Force -LiteralPath $StageRoot
}
New-Item -ItemType Directory -Force -Path (Join-Path $StageRoot "config") | Out-Null

$binary = Join-Path $StageRoot "seelex-gui.exe"
# GUI 产物组合根：根包 main 已退役（docs/2026-11-11-tui-slimming/plan.md M3），
# 构建源固定 ./infra/gui；SEELEX_GUI_BUILD_PACKAGE 仅作回滚点（与 build-dev.sh 同语义）。
$GuiBuildPkg = if ($env:SEELEX_GUI_BUILD_PACKAGE) { $env:SEELEX_GUI_BUILD_PACKAGE } else { "./infra/gui" }
go build -C $Root -tags "gui,desktop,production" -trimpath -buildvcs=false `
    -ldflags "-s -w -buildid= -H windowsgui -X github.com/RedHuang-0622/seelex/internal/buildinfo.Version=$Version -X github.com/RedHuang-0622/seelex/internal/buildinfo.DefaultFrontend=gui" `
    -o $binary $GuiBuildPkg
if ($LASTEXITCODE -ne 0) {
    exit $LASTEXITCODE
}

Copy-Item (Join-Path $Root "config/accounts.example.yaml") (Join-Path $StageRoot "config/")
Copy-Item (Join-Path $Root "config/README.md") (Join-Path $StageRoot "config/")
Copy-Item (Join-Path $Root "config/mcp.example.yaml") (Join-Path $StageRoot "config/")
Copy-Item (Join-Path $Root "config/search_engine.example.yaml") (Join-Path $StageRoot "config/")
if ($BuildKind -eq "Dev") {
    Copy-Item -LiteralPath $configSource -Destination (Join-Path $StageRoot "config/accounts.yaml")
    # 同目录的 mcp.yaml / search_engine.yaml 是本地实例（含密钥、被 gitignore 忽略），
    # 按与 accounts.yaml 相同的「显式路径、不透明复制」纪律一并带进 dev 产物；
    # 缺失即跳过：启动期 bootseed 会就地在 <exe>/config/ 初始化一份默认档。
    $configDir = Split-Path -Parent $configSource
    foreach ($name in @("mcp.yaml", "search_engine.yaml")) {
        $src = Join-Path $configDir $name
        if (Test-Path -LiteralPath $src) {
            Copy-Item -LiteralPath $src -Destination (Join-Path $StageRoot "config/$name")
        }
    }
}
# 插件树是外包内容，不入库（.gitignore 的 /plugins/）：仓库里没有 plugins/ 是合法缺件，
# 跳过并明说，不造空目录。
$pluginsSrc = Join-Path $Root "plugins"
if (Test-Path -LiteralPath $pluginsSrc) {
    Copy-Item -Recurse $pluginsSrc (Join-Path $StageRoot "plugins")
    # 发布树不带本机配置：插件目录里的 *.local.yaml 只在用户机器上生成。
    Get-ChildItem -Path (Join-Path $StageRoot "plugins") -Recurse -Filter "*.local.yaml" -File -Force |
        Remove-Item -Force
} else {
    Write-Host "[plugins] 仓库没有 plugins/（缺件：外包内容随发布包分发）：本阶段树零插件" -ForegroundColor Yellow
}
# 内置子代理角色配置（Agent Profile）：发行包必须随附，否则 model 端 ResolveBuiltinDir
# 找不到 agents/，Worker / subagent 角色降级为空配置。
$agentsSrc = Join-Path $Root "agents"
if (Test-Path -LiteralPath $agentsSrc) {
    Copy-Item -Recurse $agentsSrc (Join-Path $StageRoot "agents")
} else {
    Write-Host "[agents] 仓库没有 agents/（缺件：内置子代理角色配置缺失）" -ForegroundColor Yellow
}
# 插件自带的桥接程序按本平台编译进包内：plugins/mbd-studio/bin/。
# 构建参数只有一个事实源（scripts/build-mbd-bridge.sh）。
& bash (Join-Path $Root "scripts/build-mbd-bridge.sh") "windows" "amd64" $StageRoot
if ($LASTEXITCODE -ne 0) { throw "omedit bridge build failed ($LASTEXITCODE)" }
$frontendOut = Join-Path $StageRoot "frontend"
New-Item -ItemType Directory -Force -Path $frontendOut | Out-Null
Copy-Item -Recurse (Join-Path $Root "gui/frontend/dist/vendor") (Join-Path $frontendOut "vendor")
Copy-Item (Join-Path $Root "config/seele.yaml") (Join-Path $StageRoot "config/")  # permission rules
Copy-Item (Join-Path $Root "config/seelex.yaml") (Join-Path $StageRoot "config/")  # runtime settings
Copy-Item (Join-Path $Root "LICENSE") $StageRoot
Copy-Item (Join-Path $Root "CHANGELOG.md") $StageRoot
Copy-Item (Join-Path $Root "README.md") $StageRoot
if (Test-Path -LiteralPath (Join-Path $Root "README_EN.md") -PathType Leaf) {
    Copy-Item (Join-Path $Root "README_EN.md") $StageRoot
}
if ($BuildKind -eq "Dev" -and (Test-Path -LiteralPath (Join-Path $Root "README-dev.md") -PathType Leaf)) {
    Copy-Item (Join-Path $Root "README-dev.md") $StageRoot
}

if ($BuildKind -eq "Publish") {
    $unsafe = Get-ChildItem -LiteralPath $StageRoot -Recurse -Force | Where-Object {
        $_.FullName -match '[\\/]\.seelex([\\/]|$)' -or
        $_.FullName -match '[\\/]config[\\/](accounts|mcp|search_engine)\.yaml$' -or
        $_.Name -match '\.(local|secret)\.yaml$'
    }
    if ($unsafe) {
        $unsafe.FullName | Write-Error
        throw "publish GUI package contains private or runtime-local files"
    }
}

# Archive root = package name: rename the staging dir from ".stage-<pkg>" to "<pkg>"
# before compressing, otherwise the extracted folder carries the dotted staging name
# (.stage-seelex-v...-gui/) and diverges from the publish package layout.
$PackRoot = Join-Path $ArchiveRoot $PackageName
if (Test-Path -LiteralPath $PackRoot) {
    Remove-Item -Recurse -Force -LiteralPath $PackRoot
}
Rename-Item -LiteralPath $StageRoot -NewName $PackageName

$compressed = $false
# 先用系统 bsdtar（C:\Windows\System32\tar.exe，Windows 10+ 自带）打包：含 1600+
# 插件/Agent 文件时 Compress-Archive 极慢；Git 自带的 GNU tar 又会把 "G:\..." 当
# 远程主机、必须锁到 System32 的 bsdtar。-a 按扩展名生成 zip。
$systemTar = Join-Path $env:SystemRoot "System32\tar.exe"
if (Test-Path -LiteralPath $systemTar) {
    if (Test-Path -LiteralPath $ArchivePath) { Remove-Item -Force -LiteralPath $ArchivePath }
    & $systemTar -a -c -f $ArchivePath -C $ArchiveRoot $PackageName
    if ($LASTEXITCODE -eq 0 -and (Test-Path -LiteralPath $ArchivePath) -and (Get-Item -LiteralPath $ArchivePath).Length -gt 0) {
        $compressed = $true
    } else {
        if (Test-Path -LiteralPath $ArchivePath) { Remove-Item -Force -LiteralPath $ArchivePath }
    }
}
if (-not $compressed) {
    for ($attempt = 1; $attempt -le 5; $attempt++) {
        try {
            Compress-Archive -Path $PackRoot -DestinationPath $ArchivePath -Force
            $compressed = $true
            break
        }
        catch {
            if ($attempt -eq 5) { throw }
            Start-Sleep -Seconds 1
        }
    }
}
if (-not $compressed) {
    throw "failed to create GUI archive"
}
$global:LASTEXITCODE = 0

# Expanded package dir is transient; only zip + sha256 stay in the partition.
foreach ($transient in @($StageRoot, $PackRoot)) {
    if (Test-Path -LiteralPath $transient) {
        Remove-Item -Recurse -Force -LiteralPath $transient
    }
}

$hash = (Get-FileHash $ArchivePath -Algorithm SHA256).Hash.ToLowerInvariant()
$checksumLine = "$hash  $PackageName.zip`n"
[System.IO.File]::WriteAllText("$ArchivePath.sha256", $checksumLine, [System.Text.Encoding]::ASCII)

Write-Host "[ok] GUI package: $ArchivePath"
