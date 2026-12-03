#!/usr/bin/env bash
# Seelex office POC — ONLYOFFICE Docs 本地生命周期脚本（与 run.ps1 同语义）。
#
# 子命令：start | stop | status | health | stats | logs
#
# 硬约束：
#   * 不自动启动 Docker daemon：不可用时直接退出并提示；
#   * 不自动 pull 镜像：start 使用 `up -d --pull never`；
#   * JWT secret 只从环境变量 OFFICE_JWT_SECRET 读取，不写盘、不回显；
#   * 不执行任何删除动作（无 down -v、无 rm、无 volume prune）。
#
# 依赖：docker（Compose v2）、curl（health 子命令）。
# 用法：bash infra/office/run.sh start [--tail N] [--follow] [--timeout SEC] [--interval SEC]

set -uo pipefail

SCRIPT_DIR=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
COMPOSE_FILE="$SCRIPT_DIR/compose.yaml"
BASE_URL="http://127.0.0.1:8080"
PROJECT_NAME="seelex-office"

CMD="status"
TAIL=100
FOLLOW=0
TIMEOUT_SEC=${TIMEOUT_SEC:-300}
INTERVAL_SEC=${INTERVAL_SEC:-3}

usage() {
  cat <<'EOF'
用法：run.sh <start|stop|status|health|stats|logs> [选项]

选项：
  --tail N         logs 显示的历史行数（默认 100）
  --follow, -f     logs 持续跟随
  --timeout SEC    start / health 等待总超时（默认 300）
  --interval SEC   健康轮询间隔（默认 3）
  -h, --help       显示本帮助
EOF
}

note() { printf '[office] %s\n' "$*"; }
die()  { printf '[office] 错误：%s\n' "$*" >&2; exit 1; }

while [ $# -gt 0 ]; do
  case "$1" in
    start|stop|status|health|stats|logs) CMD="$1" ;;
    --tail)     [ $# -ge 2 ] || die '--tail 需要一个参数'; TAIL="$2"; shift ;;
    --follow|-f) FOLLOW=1 ;;
    --timeout)  [ $# -ge 2 ] || die '--timeout 需要一个参数'; TIMEOUT_SEC="$2"; shift ;;
    --interval) [ $# -ge 2 ] || die '--interval 需要一个参数'; INTERVAL_SEC="$2"; shift ;;
    -h|--help)  usage; exit 0 ;;
    *)          printf '[office] 错误：未知参数 %s\n' "$1" >&2; usage >&2; exit 2 ;;
  esac
  shift
done

assert_docker() {
  command -v docker >/dev/null 2>&1 || die '未找到 docker CLI。请先安装 Docker 与 Compose v2。'
  docker compose version >/dev/null 2>&1 || die 'docker compose 子命令不可用（需要 Docker Compose v2）。'
  if ! docker info >/dev/null 2>&1; then
    printf '[office] Docker daemon 不可用。\n' >&2
    printf '[office] 请先启动 Docker Desktop（Windows 需 WSL2 后端）或 dockerd，然后重试。\n' >&2
    printf '[office] 本脚本不会自动启动 Docker，也不会自动拉取镜像。\n' >&2
    exit 1
  fi
}

wait_health() {
  local started deadline body elapsed
  started=$(date +%s)
  deadline=$((started + TIMEOUT_SEC))
  note "轮询 $BASE_URL/healthcheck（超时 ${TIMEOUT_SEC}s，间隔 ${INTERVAL_SEC}s）"
  while [ "$(date +%s)" -lt "$deadline" ]; do
    # -f 让非 2xx 变成失败；连接被拒也走这里，都属于"还没起来"。
    body=$(curl -fsS --max-time 5 "$BASE_URL/healthcheck" 2>/dev/null || true)
    if [ "$(printf '%s' "$body" | tr -d '[:space:]')" = "true" ]; then
      elapsed=$(( $(date +%s) - started ))
      note "就绪：/healthcheck = true（用时 ${elapsed}s）"
      return 0
    fi
    sleep "$INTERVAL_SEC"
  done
  printf '[office] 超时 %ss 仍未就绪。取日志：%s logs --tail 200\n' "$TIMEOUT_SEC" "$0" >&2
  return 1
}

container_ids() {
  docker ps --filter "label=com.docker.compose.project=$PROJECT_NAME" --format '{{.ID}}' 2>/dev/null
}

cmd_start() {
  assert_docker
  if [ -z "${OFFICE_JWT_SECRET:-}" ]; then
    printf '[office] 未设置环境变量 OFFICE_JWT_SECRET，拒绝启动。\n' >&2
    printf '[office] JWT 强制开启，空 secret 等于不开 JWT；compose 的 ${OFFICE_JWT_SECRET:?...} 也会直接报错。\n' >&2
    printf '[office] 在当前 shell 里生成一个仅本地使用的 secret：\n' >&2
    printf '  export OFFICE_JWT_SECRET=$(openssl rand -hex 32)\n' >&2
    printf '[office] 不要写进仓库文件、不要贴到聊天；本目录的 .env 未被 gitignore，也不要往里放。\n' >&2
    exit 1
  fi

  note '启动服务（--pull never：本脚本不拉镜像）'
  if ! docker compose -f "$COMPOSE_FILE" up -d --pull never; then
    printf '[office] 启动失败。若提示镜像不存在，请确认后手动拉取（约 2 GB）：\n' >&2
    printf '  docker pull onlyoffice/documentserver:<tag>\n' >&2
    printf '[office] 本脚本刻意不代拉镜像：拉取需要先获得授权。\n' >&2
    exit 1
  fi

  wait_health || exit 1
  note "官方内置示例：$BASE_URL/example/    本仓最小示例：infra/office/demo/index.html"
}

cmd_stop() {
  assert_docker
  note '停止容器（保留命名卷，不删除任何数据）'
  docker compose -f "$COMPOSE_FILE" stop || die '停止失败。'
  note '彻底清理（会删除 Document Server 自己的数据/日志/缓存卷）需人工确认后手动执行：'
  note "  docker compose -f \"$COMPOSE_FILE\" down -v"
}

cmd_status() {
  assert_docker
  note "compose 文件：$COMPOSE_FILE"
  docker compose -f "$COMPOSE_FILE" ps || die 'docker compose ps 失败。'
  if [ "$(curl -fsS --max-time 3 "$BASE_URL/healthcheck" 2>/dev/null | tr -d '[:space:]')" = "true" ]; then
    note "healthcheck：true（$BASE_URL 就绪）"
  else
    note "healthcheck：不可达或未就绪（$BASE_URL）"
  fi
}

cmd_stats() {
  assert_docker
  # shellcheck disable=SC2046  # ID 列表按空白拆分是本意
  local ids
  ids=$(container_ids)
  if [ -z "$ids" ]; then
    note '没有本项目在运行的容器（先执行 start）。'
    return 0
  fi
  docker stats --no-stream \
    --format 'table {{.Name}}\t{{.CPUPerc}}\t{{.MemUsage}}\t{{.MemPerc}}\t{{.NetIO}}\t{{.PIDs}}' \
    $ids || die 'docker stats 失败。'
  note 'MEM USAGE 是 cgroup 口径，含 page cache；与 README「内存测量协议」的记录表配套使用。'
}

cmd_logs() {
  assert_docker
  local args=(compose -f "$COMPOSE_FILE" logs --tail "$TAIL")
  if [ "$FOLLOW" -eq 1 ]; then args+=(--follow); fi
  docker "${args[@]}" || die 'docker compose logs 失败。'
  if [ "$FOLLOW" -eq 0 ]; then
    note '容器内日志文件（服务把大部分日志写文件，不在 stdout）：'
    note "  docker compose -f \"$COMPOSE_FILE\" exec -T documentserver tail -n $TAIL /var/log/onlyoffice/documentserver/converter/out.log"
  fi
}

case "$CMD" in
  start)  cmd_start ;;
  stop)   cmd_stop ;;
  status) cmd_status ;;
  health) assert_docker; wait_health || exit 1 ;;
  stats)  cmd_stats ;;
  logs)   cmd_logs ;;
  *)      usage >&2; exit 2 ;;
esac

exit 0
