# ssh_run.ps1 — SSH 的 Windows 薄封装。事实只来自 %USERPROFILE%\.ssh\config 与既有密钥。
#
# 用法：
#   pwsh -File ssh_run.ps1 <host-alias> [--workdir <remote-dir>] -- <command> [args...]
#
# Seelex 不保存地址/用户/口令；本脚本只做预检、拼远端命令、BatchMode 执行。

$ErrorActionPreference = "Stop"

function Show-Usage {
    $lines = @(
        'usage: ssh_run.ps1 <host-alias> [--workdir <remote-dir>] -- <command> [args...]',
        '',
        '  <host-alias>   %USERPROFILE%\.ssh\config 里的 Host（支持 * / ? 通配）',
        '  --workdir      可选；远端 POSIX 绝对路径',
        '  --             之后是远端命令与参数',
        '',
        '示例：',
        '  pwsh -File ssh_run.ps1 prod -- uname -a',
        '  pwsh -File ssh_run.ps1 prod --workdir /srv/app -- "git status --short"'
    )
    [Console]::Error.WriteLine(($lines -join [Environment]::NewLine))
}

function Fail([int]$Code, [string]$Message) {
    [Console]::Error.WriteLine("ssh_run: $Message")
    exit $Code
}

$argv = @($args)
if ($argv.Count -eq 0) { Show-Usage; exit 2 }

$aliasName = [string]$argv[0]
$rest = @($argv | Select-Object -Skip 1)
$workdir = ""

if ($rest.Count -ge 1 -and $rest[0] -eq "--workdir") {
    if ($rest.Count -lt 2) { Show-Usage; exit 2 }
    $workdir = [string]$rest[1]
    $rest = @($rest | Select-Object -Skip 2)
}

if ($rest.Count -lt 2 -or $rest[0] -ne "--") { Show-Usage; exit 2 }
$remoteArgs = @($rest | Select-Object -Skip 1)
if ($remoteArgs.Count -eq 0) { Show-Usage; exit 2 }

$ssh = Get-Command ssh -ErrorAction SilentlyContinue
if ($null -eq $ssh) {
    Fail 3 "本机没有 ssh 客户端。请在设置 -> 可选功能里安装 OpenSSH 客户端。"
}

$config = if ($env:SSH_RUN_CONFIG) { $env:SSH_RUN_CONFIG } else { Join-Path $env:USERPROFILE ".ssh\config" }
if (-not (Test-Path -LiteralPath $config)) {
    Fail 4 ("找不到 " + $config + "。请先写一个 Host 块，例如：" + [Environment]::NewLine +
        "  Host prod" + [Environment]::NewLine +
        "      HostName 10.0.0.8" + [Environment]::NewLine +
        "      User deploy" + [Environment]::NewLine +
        "      IdentityFile ~/.ssh/id_ed25519")
}

# Host 行里的每个 token 都是别名模式；逐条与调用别名做通配匹配。
$patterns = @()
Get-Content -LiteralPath $config | ForEach-Object {
    $line = $_.Trim()
    if ($line -match '^(?i)host\s+(.+)$') {
        $patterns += ($matches[1] -split '\s+')
    }
}
$matched = $false
foreach ($pattern in $patterns) {
    if ($aliasName -like $pattern) { $matched = $true; break }
}
if (-not $matched) {
    Fail 4 "配置（$config）里没有匹配 Host `"$aliasName`" 的条目。请先加一个 Host 块，或改用已有别名。"
}

$keyAvailable = $false
$generated = & ssh -G $aliasName 2>$null
foreach ($line in @($generated)) {
    if ($line -match '^(?i)identityfile\s+(.+)$') {
        $path = $matches[1].Trim().Trim('"')
        $path = $path -replace '^~', $env:USERPROFILE
        $path = $path -replace '%d', $env:USERPROFILE
        if ($path -and (Test-Path -LiteralPath $path)) { $keyAvailable = $true; break }
    }
}
if (-not $keyAvailable -and $env:SSH_AUTH_SOCK) {
    $add = Get-Command ssh-add -ErrorAction SilentlyContinue
    if ($null -ne $add) {
        & ssh-add -l *> $null
        if ($LASTEXITCODE -eq 0) { $keyAvailable = $true }
    }
}
if (-not $keyAvailable) {
    Fail 5 ("Host `"$aliasName`" 没有可用密钥：IdentityFile 指向的文件都不存在，ssh-agent 里也没有已加载的密钥。" +
        [Environment]::NewLine +
        "请生成/指定密钥或先 ssh-add 加载；本脚本不会提示输入口令，也不会把口令写进任何文件。")
}

$quoted = @()
foreach ($arg in $remoteArgs) {
    $quoted += "'" + ([string]$arg).Replace("'", "'\''") + "'"
}
$remoteCmd = ($quoted -join ' ')
if ($workdir) {
    $escapedDir = "'" + ([string]$workdir).Replace("'", "'\''") + "'"
    $remoteCmd = "cd -- " + $escapedDir + " && exec " + $remoteCmd
}

$connectTimeout = if ($env:SSH_RUN_CONNECT_TIMEOUT) { $env:SSH_RUN_CONNECT_TIMEOUT } else { "10" }
& ssh -T -o BatchMode=yes -o "ConnectTimeout=$connectTimeout" -o ServerAliveInterval=30 $aliasName $remoteCmd
exit $LASTEXITCODE
