# 2026-11-25 研发日志：worktree 基线门禁（错根认领、真空兜底与关掉自动维护）

> 日期：2026-11-25
> 提交：`c941a5b2`
> 范围：`backend/tool/worktree`（`EnsureRepository` 及其测试、模块 README）、`backend/engine/assemble`（门禁失败措辞分派）
> 触发：teamwork 的 `goal_plan` 在一次真实使用中卡了 20 分钟，并把 705MB 无关内容提交成"基线"

## 事故形

用户把工作区绑定在一个**不是仓库根**的目录上：该根下面已经有一个真仓库 `FashMaker/`，
根自身只是一个外壳目录，里面还躺着虚拟环境、备份和数据库文件。

`goal_plan` 走到"未初始化 Git → 造基线"这条路径，在**根上**执行了 `git init`，于是壳目录
变成第二个仓库；随后的 `git add` 把 73,070 个虚拟环境文件（705MB）连 `private_key.pem`、
`fashmaker.db` 一起纳入了索引并提交成基线。提交之后 git 触发自动维护，同步 repack 又花了 17 分钟。
用户看到的现象是"设计团队二十多分钟没有进展"，实质是一次写入错误 + 一次长时间的隐式维护。

## 根因

1. **错根认领**：`EnsureRepository` 只看"当前目录是不是仓库"，不看"当前目录下面是不是已经有真仓库"。
   外壳目录当然不是仓库，于是被当成合法初始化点。根选错了，后面每一步都只是在错误对象上正确地干活。
2. **兜底路径的 `git reset` 在无 HEAD 时会失败**：暂存超限后代码想撤掉索引重新开始，但首次初始化时
   `HEAD` 还不存在，`git reset` 直接 `fatal: Failed to resolve 'HEAD'`，失败被当成"已经清干净了"。
   紧接着的 `git commit --allow-empty` 只表示"树没变也允许提交"，它提交的仍然是索引里的内容——
   那个 73,070 文件的索引被原样提交。这让"空基线"变成了"全量基线"。
3. **门禁路径没关自动维护**：`gc.auto` 默认 6700，基线一次写入大量对象后 `git commit` 会顺带触发
   `gc --auto`，在大仓库上表现为一次不可预期的长时间停顿。

## 判据

1. **不认错根**：根不是仓库、根下面却已有仓库时，拒绝初始化并返回 `ErrRepositoryRootMismatch`，
   错误正文点名那个真仓库，告诉用户应该绑定到哪。宁可失败也不在错误的位置造仓库。
2. **空基线必须是真空树**：兜底清索引改用 `git read-tree --empty`，不依赖 `HEAD`；`--allow-empty`
   只在索引确实为空时才用来落提交。基线要么如实包含项目内容，要么是真空树，不允许中间态。
3. **门禁不触发自动维护**：门禁路径上的每条 git 命令都带 `-c gc.auto=0 -c maintenance.auto=false`。
   初始化是同步阻塞关键路径，不允许启动后台维护。
4. **暂存两道上界**：`git add` 有 10s 超时，文件数有 `baselineStageFileBudget`（默认 20,000）预算；
   超界不报"初始化失败"了事，而是清索引造空基线并交回 `ErrBaselineIncomplete`，明确告诉用户
   项目文件**没有**进基线、派生 worktree 会是空的，以及该补 `.gitignore` 还是自己先提交。
5. **空基线可自我修复**：处于空基线状态的项目，下一次调用会重试纳管；用户补完 `.gitignore` 后
   重跑一次 goal 就能拿到真实基线，不需要手工收拾 `.git`。

装配层对应 `teamworkBaselineFailureLabel` 做措辞唯一分派：错根、基线不完整、其他 Git 失败三档，
避免用户只看到含糊的"初始化项目 Git 仓库失败"。

## 验证

单元测试（`backend/tool/worktree`，真 git 子进程）：

- `TestEnsureRepositoryRefusesToInitializeOverNestedRepository`：根下有真仓库时返回
  `ErrRepositoryRootMismatch`、错误正文含内层仓库路径，且**外层没有生成 `.git`**（这条断言是回归闸门）。
- `TestEnsureRepositoryLeavesTrulyEmptyBaselineWhenStagingIsRefused`：暂存被拒时基线是真空树，
  不是"索引内容被 --allow-empty 提交"。
- `TestEnsureRepositoryRecoversOnceStagingFitsTheBudget`：空基线状态下预算放开后重试纳管成功。
- `TestEnsureRepositorySecondCallIsZeroWrite`：已有仓库不被二次写入（不挪 HEAD、不塞子仓库）。
- `TestEnsureRepositorySkipsHeavyEnvDirsAndCreatesHead`：正常项目能建出基线并拿到 HEAD。

装配层端到端（`backend/engine/assemble`，`runtime_teamwork_git_init_test.go`）：
`TestTeamPlanInitializesBoundNonGitProjectBeforeWorktree` 覆盖"非 Git 项目上 `goal_plan`
先建基线与 worktree"；`TestTeamPlanRefusesWorkspaceRootThatOnlyContainsRepository` 覆盖外壳根被拒；
`TestTeamPlanDoesNotMoveExistingRepositoryHead` 覆盖已有仓库零写入。

手工探针（临时目录 + 真 git）：空仓库上 `git read-tree --empty` 再提交，核对树对象数为 0、
提交信息正常，确认真空兜底不依赖 HEAD。

实测命令与耗时（本机，go test 含真 git 子进程，别按普通单测估时）：

```
go test ./backend/tool/worktree/ -count=1      # ok  75.3s（复跑 84.9s）
go test ./backend/engine/assemble/ -count=1    # ok  73.1s（复跑 79.7s）
go build ./...                                 # 通过
gofmt -l backend/tool/worktree backend/engine/assemble   # 无输出
```

已知缺口：第 3 条判据（门禁不触发自动维护）目前只在 `baselineGateArgs` 与注释里，
**没有回归断言**——有人删掉那组 `-c` 参数，测试不会红。补法是在测试里钉住
`baselineGateArgs` 的内容，或给 git 调用加一层可注入的 runner（当前 `baselineGit`
直接走 `GitRunner`，真 git 下 `gc.auto=0` 不可观测）。

