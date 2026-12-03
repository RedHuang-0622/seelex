<#
.SYNOPSIS
  Seelex office POC：ONLYOFFICE Docs 本地生命周期脚本（Windows）。

.DESCRIPTION
  子命令：start | stop | status | health | stats | logs

  硬约束（与 docs/2026-12-03-office-embed/poc.md、infra/office/README.md 一致）：
    * 不自动启动 Docker Desktop：daemon 不可用时直接退出并提示用户手动启动；
    * 不自动 pull 镜像：start 使用 `up -d --pull never`，镜像缺失时提示用户确认后手动拉取；
    * JWT secret 只从环境变量 OFFICE_JWT_SECRET 读取，脚本不写盘、不回显、不落日志；
    * 不执行任何删除动作（无 down -v、无 rm、无 volume prune）。

.PARAMETER Command
  start | stop | status | health | stats | logs（默认 status）

.PARAMETER Tail
  logs 子命令显示的历史行数，默认 100。

.PARAMETER Follow
  logs 子命令是否持续跟随。

.PARAMETER TimeoutSec
  start / health 等待 /healthcheck 的总超时，默认 300 秒（首次启动要预热字体与 sdkjs）。

.EXAMPLE
  $env:OFFICE_JWT_SECRET = 'local-poc-only-not-a-real-secret'
  powershell -NoProfile -File infra/office/run.ps1 start

.EXAMPLE
  powershell -NoProfile -File infra/office/run.ps1 stats
#>
[CmdletBinding()]
param(
    [Parameter(Position = 0)]
    [ValidateSet('start', 'stop', 'status', 'health', 'stats', 'logs')]
    [string]$Command = 'status',

    [ValidateRange(1, 100000)]
    [int]$Tail = 100,

    [switch]$Follow,

    [ValidateRange(10, 3600)]
    [int]$TimeoutSec = 300,

    [ValidateRange(1, 60)]
    [int]$IntervalSec = 3
)

$ErrorActionPreference = 'Stop'

$ProjectName = 'seelex-office'
$ComposeFile = Join-Path $PSScriptRoot 'compose.yaml'
$BaseUrl     = 'http://127.0.0.1:8080'

function Write-Step {
    param([string]$Message)
    Write-Host "[office] $Message"
}

function Write-Note {
    param([string]$Message)
    Write-Host "[office] $Message" -ForegroundColor DarkGray
}

function Exit-WithError {
    param([string]$Message)
    Write-Host "[office] 错误：$Message" -ForegroundColor Red
    exit 1
}

# Windows PowerShell 5.1 的坑：$ErrorActionPreference = 'Stop' 时，原生命令往 stderr 写一行
# 就会被包成 NativeCommandError 并当作**终止性**异常抛出——连"daemon 不可用"的友好提示都跑不到。
# 所有 docker 调用都经过这里：临时把 EAP 降为 Continue（成败只看 $LASTEXITCODE），
# 退出时恢复原值；输出仍照常流向调用方。
function Invoke-Natively {
    param([Parameter(Mandatory = $true)][scriptblock]$Action)
    $previous = $ErrorActionPreference
    $ErrorActionPreference = 'Continue'
    try {
        & $Action
    } finally {
        $ErrorActionPreference = $previous
    }
}

# daemon / compose / CLI 三重可用性检查。缺任何一个都直接退出，不做"帮你装/帮你起"的动作。
function Assert-Docker {
    if (-not (Get-Command docker -ErrorAction SilentlyContinue)) {
        Exit-WithError '未找到 docker CLI。请先安装 Docker Desktop for Windows。'
    }

    Invoke-Natively { & docker compose version *> $null }
    if ($LASTEXITCODE -ne 0) {
        Exit-WithError 'docker compose 子命令不可用（需要 Docker Compose v2）。'
    }

    Invoke-Natively { & docker info *> $null }
    if ($LASTEXITCODE -ne 0) {
        Write-Host '[office] Docker daemon 不可用。' -ForegroundColor Yellow
        Write-Host '[office] 请先启动 Docker Desktop（Windows 需 WSL2 后端），待托盘图标显示 running 后重试。'
        Write-Host '[office] 本脚本不会自动启动 Docker Desktop，也不会自动拉取镜像。'
        exit 1
    }
}

function Get-ContainerIds {
    $ids = @(Invoke-Natively {
        & docker ps --filter "label=com.docker.compose.project=$ProjectName" --format '{{.ID}}' 2>$null
    })
    return @($ids | Where-Object { $_ -and $_.Trim().Length -gt 0 })
}

function Wait-Health {
    $startedAt = Get-Date
    $deadline = $startedAt.AddSeconds($TimeoutSec)
    Write-Step "轮询 $BaseUrl/healthcheck（超时 ${TimeoutSec}s，间隔 ${IntervalSec}s）"
    while ((Get-Date) -lt $deadline) {
        $body = $null
        try {
            $response = Invoke-WebRequest -Uri "$BaseUrl/healthcheck" -UseBasicParsing -TimeoutSec 5
            if ($response.StatusCode -eq 200) { $body = [string]$response.Content }
        } catch {
            # 连接被拒 / 超时 / 网关错误都表示"还没起来"，继续轮询。
        }
        if ($null -ne $body -and $body.Trim() -eq 'true') {
            $elapsed = [int]((Get-Date) - $startedAt).TotalSeconds
            Write-Step "就绪：/healthcheck = true（用时 ${elapsed}s）"
            return $true
        }
        Start-Sleep -Seconds $IntervalSec
    }
    Write-Host "[office] 超时 ${TimeoutSec}s 仍未就绪。取日志：" -ForegroundColor Yellow
    Write-Host "  powershell -NoProfile -File `"$PSCommandPath`" logs --tail 200"
    return $false
}

function Invoke-Start {
    Assert-Docker

    if ([string]::IsNullOrWhiteSpace($env:OFFICE_JWT_SECRET)) {
        Write-Host '[office] 未设置环境变量 OFFICE_JWT_SECRET，拒绝启动。' -ForegroundColor Yellow
        Write-Host '[office] JWT 强制开启，空 secret 等于不开 JWT；compose 里的 ${OFFICE_JWT_SECRET:?...} 也会直接报错。'
        Write-Host '[office] 在当前 PowerShell 会话里生成一个仅本地使用的 secret：'
        Write-Host '  $env:OFFICE_JWT_SECRET = -join ((1..32) | ForEach-Object { "{0:x2}" -f (Get-Random -Maximum 256) })'
        Write-Host '[office] 不要写进仓库文件、不要贴到聊天；本目录的 .env 未被 gitignore，也不要往里放。'
        exit 1
    }

    Write-Step '启动服务（--pull never：本脚本不拉镜像）'
    Invoke-Natively { & docker compose -f $ComposeFile up -d --pull never }
    if ($LASTEXITCODE -ne 0) {
        Write-Host '[office] 启动失败。若提示镜像不存在，请确认后手动拉取（约 2 GB）：' -ForegroundColor Yellow
        Write-Host '  docker pull onlyoffice/documentserver:<tag>'
        Write-Host '[office] 本脚本刻意不代拉镜像：拉取需要先获得授权。'
        exit 1
    }

    if (-not (Wait-Health)) { exit 1 }
    Write-Step "官方内置示例：$BaseUrl/example/    本仓最小示例：infra/office/demo/index.html"
}

function Invoke-Stop {
    Assert-Docker
    Write-Step '停止容器（保留命名卷，不删除任何数据）'
    Invoke-Natively { & docker compose -f $ComposeFile stop }
    if ($LASTEXITCODE -ne 0) { Exit-WithError '停止失败。' }
    Write-Note '彻底清理（会删除 Document Server 自己的数据/日志/缓存卷）需人工确认后手动执行：'
    Write-Note "  docker compose -f `"$ComposeFile`" down -v"
}

function Invoke-Status {
    Assert-Docker
    Write-Step "compose 文件：$ComposeFile"
    Invoke-Natively { & docker compose -f $ComposeFile ps }
    if ($LASTEXITCODE -ne 0) { Exit-WithError 'docker compose ps 失败。' }

    $reachable = $false
    try {
        $response = Invoke-WebRequest -Uri "$BaseUrl/healthcheck" -UseBasicParsing -TimeoutSec 3
        $reachable = ($response.StatusCode -eq 200 -and ([string]$response.Content).Trim() -eq 'true')
    } catch {
        $reachable = $false
    }
    if ($reachable) {
        Write-Note "healthcheck：true（$BaseUrl 就绪）"
    } else {
        Write-Note "healthcheck：不可达或未就绪（$BaseUrl）"
    }
}

function Invoke-Stats {
    Assert-Docker
    $ids = Get-ContainerIds
    if ($ids.Count -eq 0) {
        Write-Note '没有本项目在运行的容器（先执行 start）。'
        return
    }
    $format = 'table {{.Name}}\t{{.CPUPerc}}\t{{.MemUsage}}\t{{.MemPerc}}\t{{.NetIO}}\t{{.PIDs}}'
    Invoke-Natively { & docker stats --no-stream --format $format @ids }
    if ($LASTEXITCODE -ne 0) { Exit-WithError 'docker stats 失败。' }
    Write-Note 'MEM USAGE 是 cgroup 口径，含 page cache；与 README「内存测量协议」的记录表配套使用。'
}

function Invoke-Logs {
    Assert-Docker
    $composeArgs = @('compose', '-f', $ComposeFile, 'logs', '--tail', [string]$Tail)
    if ($Follow) { $composeArgs += '--follow' }
    Invoke-Natively { & docker @composeArgs }
    if ($LASTEXITCODE -ne 0) { Exit-WithError 'docker compose logs 失败。' }
    if (-not $Follow) {
        Write-Note '容器内日志文件（服务把大部分日志写文件，不在 stdout）：'
        Write-Note "  docker compose -f `"$ComposeFile`" exec -T documentserver tail -n $Tail /var/log/onlyoffice/documentserver/converter/out.log"
    }
}

switch ($Command) {
    'start'  { Invoke-Start }
    'stop'   { Invoke-Stop }
    'status' { Invoke-Status }
    'health' { Assert-Docker; if (-not (Wait-Health)) { exit 1 } }
    'stats'  { Invoke-Stats }
    'logs'   { Invoke-Logs }
}

exit 0
