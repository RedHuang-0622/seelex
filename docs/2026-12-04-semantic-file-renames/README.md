# 语义化改名批次（2026-12-04）

一次性工作包：把路径上的里程碑 / 阶段 / 切片编号（`m10`、`s9`、`p3`、`t7`、`d21` …）
换成说清「这个文件 / 目录管什么」的语义名。规则见 [AGENTS.md §13](../../../AGENTS.md)，
机械门禁见 `e2e/semantic_file_naming_gate_test.go`。

## 做了什么

- 逐条探查 133 条违规路径（116 文件 + 17 目录）的主要内容，取内容关键词替换编号；
  另含 2 个未跟踪的在途文件，合计 **135 条**。
- `rename-map.json` 是本次改名的**权威映射**（old → new），改名与引用修正都由它驱动。
- 引用修正只改**能解析到具体旧路径**的写法（整路径、相对路径、`./` 前缀、同目录或上级
  README 里的文件名）；正文里的编号提及（如「M1 执行记录」）一律不动，`AGENTS.md` 的
  反例、历史 `.patch` / `.b64` 也不动。
- 台账 `e2e/testdata/milestone_named_paths.json` 归零，门禁上限 `milestoneNamedPathCap` 同步下调到 0：
  现在这条门禁是「一个都不许有」。

## 验证

```text
go build ./...            # exit 0
go vet ./...              # exit 0
gofmt -l .                # 仅 vendor/ tmp/ .tmp/ 的既有噪声，仓库跟踪文件干净
go test ./e2e/ -run 'TestFileNames|TestSessiond' -count=1   # ok
残留整路径引用扫描          # 0
```

## 回退

改名全部走 `git mv`（未跟踪文件走文件系统移动），可用
`git status` 看清后按需 `git checkout` / 重新 `git mv` 回原名；引用修正集中在 93 个文件，
可按 `git diff` 逐个还原。
