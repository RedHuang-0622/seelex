# require-git-bash.sh —— WSL bash 误入防护（2026-11-12，附带事项收口）。
#
# Windows 上裸 `bash` 可能解析到 C:\WINDOWS\system32\bash.exe（WSL 启动器）：
# 用户从 PowerShell/cmd 直接 `bash scripts/<入口>.sh` 时，脚本被 WSL 的 bash
# 解释，仓库的 /g/... 路径与 MSYS 工具链语义全部失效，报错方向会把人引去查
# 构建而不是查入口。在脚本开头拦下，给出一句说人话的指引。
#
# 谁需要、谁不需要：
#   - 需要本防护的是**用户会直接运行的入口脚本**（start.sh / build-dev.sh /
#     release.sh）——它们各自被独立的 bash 进程解释，只能各自 source 本文件；
#   - git hooks（.githooks/*）不需要：hook 由 git 自带的 sh 启动，PATH 里
#     Git 的 /usr/bin 在前，bash 恒为 Git Bash；
#   - build-*-selftest.sh / hooks-selftest.sh 等自测脚本设计上就在 bash 里跑，
#     不加。
#
# 判据（唯一一份，在本文件；入口脚本不许复制这段逻辑）：
#   uname -s == Linux 且 /mnt/c 存在 = WSL。真 Linux CI/容器没有 /mnt/c 挂载，
#   Git Bash 的 uname 是 MINGW*/MSYS*，两者都不会误伤。
if [ "$(uname -s 2>/dev/null)" = "Linux" ] && [ -d /mnt/c ]; then
  printf '错误：本脚本正被 WSL 的 bash 解释（Windows 上裸 bash 常解析到 C:\\WINDOWS\\system32\\bash.exe，即 WSL 启动器）。\n请在 Git Bash 中运行本脚本。\n' >&2
  exit 64
fi
