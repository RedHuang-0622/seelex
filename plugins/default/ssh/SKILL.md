---

name: ssh
description: 通过宿主机 ssh 客户端在远端主机执行命令或读写文件；用 ~/.ssh/config 的 Host 别名与既有密钥，Seelex 不保存任何远端地址、用户或口令
runtime: cli
entry: ssh_run.sh
requires: [ssh]
---

# SSH（宿主机脚本，不是原生工具）

SSH 在本仓库里**不是工具**：没有 `ssh` 权限组、没有工具参数、没有项目环境表。
它是一个可以随时调用的脚本，执行体就是**宿主机自己的 `ssh` 客户端**。

## 凭据口径（写死，不要绕）

- Seelex **不存**任何远端地址、用户名、口令或私钥。
- 主机别名、端口、用户与私钥位置全部来自宿主机已有的
  `~/.ssh/config`（Windows 为 `%USERPROFILE%\.ssh\config`）与
  `~/.ssh/` 下已有的密钥 / `ssh-agent`。
- 脚本以 `BatchMode=yes` 运行：**不会弹口令提示、不会读 stdin 口令**。
  缺 alias、缺密钥或需要口令时，脚本直接失败并告诉你先配什么。
- 不要把口令写进命令、脚本文本、项目文件、SKILL.md 或会话记录。

## 先配宿主机（缺一步脚本就会明确报错）

`~/.ssh/config` 里至少要有一个 Host 块，例如：

```sshconfig
Host prod
    HostName 10.0.0.8
    User deploy
    IdentityFile ~/.ssh/id_ed25519
```

验证（不连网）：

```bash
ssh -G prod | sed -n '1,8p'
```

## 调用方式（bash 工具直接执行）

脚本：`plugins/default/ssh/ssh_run.sh`

```bash
# 在远端登录目录执行一条命令
bash plugins/default/ssh/ssh_run.sh prod -- uname -a

# 在远端某个目录执行（目录会按 POSIX 单引号安全拼接）
bash plugins/default/ssh/ssh_run.sh prod --workdir /srv/app -- "git status --short"

# 多条命令：用 sh -c 或分号；stdout/stderr 原样透传，退出码原样返回
bash plugins/default/ssh/ssh_run.sh prod -- sh -c "cd /srv/app && tail -n 20 app.log"
```

Windows 宿主也可以用 PowerShell 封装：

```powershell
pwsh -File plugins/default/ssh/ssh_run.ps1 prod -- uname -a
```

### 参数

```text
ssh_run.sh <host-alias> [--workdir <remote-dir>] -- <command> [args...]
```

- `<host-alias>`：必须是 `~/.ssh/config` 里能匹配到的 Host（支持 `*` / `?` 通配）。
- `--workdir`：可选；远端 POSIX 绝对路径。脚本会 `cd -- <dir> && exec <command>`。
- `--` 之后全部是远端命令与参数；每个参数都会被安全单引号转义后再交给远端 shell。

### 退出码

| 码 | 含义 | 下一步 |
|---|---|---|
| 2 | 用法错误 | 按上面的参数形状重写调用 |
| 3 | 本机没有 `ssh` 客户端 | 安装 OpenSSH 客户端（Windows：可选功能 → OpenSSH Client） |
| 4 | `~/.ssh/config` 不存在或没有匹配的 Host | 先在 config 里写一个 Host 块（见上） |
| 5 | 没有可用密钥、也没有 ssh-agent | 生成/加载密钥，或 `ssh-add` 到 agent |
| 其它 | 远端命令的退出码（原样返回） | 按远端命令自身语义处理 |

## 纪律

- 远端命令的输出就是事实：不要把它写成"本地输出"，也不要把失败说成成功。
- 需要交互式口令的场景**不要**尝试用本脚本硬闯；先由人在宿主机配好密钥/agent。
- 长任务用远端 `nohup` / `tmux` 自行管理；本脚本只等待一个前台命令。
- 读文件优先用 `ssh_run.sh <alias> -- cat <path>`；写文件用
  `ssh_run.sh <alias> -- sh -c 'cat > <path>'` 并通过 stdin 传内容，或干脆用
  `scp`（同属宿主机客户端，同样不经过 Seelex 存凭据）。
