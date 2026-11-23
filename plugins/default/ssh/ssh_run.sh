#!/usr/bin/env bash
# ssh_run.sh — SSH 的薄封装：所有事实来自宿主机 ~/.ssh/config 与既有密钥。
#
# 用法：
#   ssh_run.sh <host-alias> [--workdir <remote-dir>] -- <command> [args...]
#
# Seelex 不保存地址/用户/口令；本脚本只做三件事：
#   1. 预检（ssh 客户端 / config 里的 Host / 可用密钥或 agent），缺什么就显式失败；
#   2. 把 -- 之后的参数安全地拼成一条远端命令；
#   3. 用 BatchMode=yes 执行，stdout/stderr 与退出码原样透传。
set -u

usage() {
  cat >&2 <<'EOF'
usage: ssh_run.sh <host-alias> [--workdir <remote-dir>] -- <command> [args...]

  <host-alias>   ~/.ssh/config 里的 Host（支持 * / ? 通配）
  --workdir     可选；远端 POSIX 绝对路径
  --            之后是远端命令与参数

示例：
  ssh_run.sh prod -- uname -a
  ssh_run.sh prod --workdir /srv/app -- "git status --short"
EOF
}

die() {
  code=$1
  shift
  printf 'ssh_run: %s\n' "$*" >&2
  exit "$code"
}

[ "$#" -gt 0 ] || { usage; exit 2; }

alias_name=$1
shift

workdir=""
if [ "$#" -gt 0 ] && [ "$1" = "--workdir" ]; then
  [ "$#" -ge 2 ] || { usage; exit 2; }
  workdir=$2
  shift 2
fi

if [ "$#" -lt 2 ] || [ "$1" != "--" ]; then
  usage
  exit 2
fi
shift

[ "$#" -gt 0 ] || { usage; exit 2; }

if ! command -v ssh >/dev/null 2>&1; then
  die 3 "本机没有 ssh 客户端。请先安装 OpenSSH（Windows：设置 → 可选功能 → OpenSSH 客户端；Linux/macOS 通常自带）。"
fi

config="${SSH_RUN_CONFIG:-${HOME:-${USERPROFILE:-}}/.ssh/config}"
if [ ! -f "$config" ]; then
  die 4 "找不到 $config。请先在该文件里写一个 Host 块（HostName / User / IdentityFile），例如：
  Host prod
      HostName 10.0.0.8
      User deploy
      IdentityFile ~/.ssh/id_ed25519"
fi

matched=0
while IFS= read -r pattern; do
  [ -n "$pattern" ] || continue
  # shellcheck disable=SC2254
  case "$alias_name" in
    $pattern) matched=1 ;;
  esac
done < <(awk '
  tolower($1) == "host" {
    for (i = 2; i <= NF; i++) print $i
  }
' "$config")

if [ "$matched" -ne 1 ]; then
  die 4 "~/.ssh/config（$config）里没有匹配 Host \"$alias_name\" 的条目。请先加一个 Host 块，或改用已有别名。"
fi

# 预检密钥：ssh -G 会给出 IdentityFile，全部不存在时再看 ssh-agent。
key_available=0
while IFS= read -r raw; do
  path=$(printf '%s' "$raw" | sed -E 's/^[Ii]dentity[Ff]ile[[:space:]]+//')
  path=${path%\"}
  path=${path#\"}
  path=${path/#\~/${HOME:-}}
  path=${path//%d/${HOME:-}}
  [ -n "$path" ] || continue
  if [ -f "$path" ]; then
    key_available=1
    break
  fi
done < <(ssh -G "$alias_name" 2>/dev/null | grep -i '^identityfile ' || true)

if [ "$key_available" -ne 1 ]; then
  if [ -n "${SSH_AUTH_SOCK:-}" ] && command -v ssh-add >/dev/null 2>&1 && ssh-add -l >/dev/null 2>&1; then
    key_available=1
  fi
fi

if [ "$key_available" -ne 1 ]; then
  die 5 "Host \"$alias_name\" 没有可用密钥：IdentityFile 指向的文件都不存在，ssh-agent 里也没有已加载的密钥。
请生成/指定密钥（IdentityFile）或先 ssh-add 加载到 agent；本脚本不会提示输入口令，也不会把口令写进任何文件。"
fi

# 远端命令：每个参数按 POSIX 单引号安全转义后拼接。
remote_cmd=""
for arg in "$@"; do
  escaped=$(printf '%s' "$arg" | sed "s/'/'\\\\''/g")
  remote_cmd="${remote_cmd} '${escaped}'"
done
remote_cmd=${remote_cmd# }

if [ -n "$workdir" ]; then
  escaped_dir=$(printf '%s' "$workdir" | sed "s/'/'\\\\''/g")
  remote_cmd="cd -- '${escaped_dir}' && exec ${remote_cmd}"
fi

exec ssh \
  -T \
  -o BatchMode=yes \
  -o ConnectTimeout="${SSH_RUN_CONNECT_TIMEOUT:-10}" \
  -o ServerAliveInterval=30 \
  "$alias_name" "$remote_cmd"
