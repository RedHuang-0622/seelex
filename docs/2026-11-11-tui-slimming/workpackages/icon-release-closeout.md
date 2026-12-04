# 工作包 M3c：M3b 收尾（图标链 + 路径引用 + 发布链）

批次: docs/2026-11-11-tui-slimming/（M3b 交付 §5 三个上报缺口的收口波）
前置: M3b 已冻结验收（根包已退役，三标签构建绿）
执行器: opencode 单车道一波流 | token 预算 ~100k（小波） | 领域: 图标资源 + 测试路径引用 + 发布链

## 目标

收口 M3b 的三个上报缺口：① 图标资源链（根 syso 死资源 → infra/mono + infra/tui 各有一份）；② 两处车道外测试的根路径引用失配；③ 发布链（build.sh + release.yml）仍指根包。

## 文件车道（独占）

| 文件 | 操作 |
|---|---|
| scripts/make-icon.sh | 修改（**该文件有前批未提交改动——只许追加 infra/mono 与 infra/tui 的 windres 产出逻辑，不得回退既有改动**）；优先用 windres 重新生成两份 syso；若环境无 windres，降级为复制根 syso 到 infra/mono/rsrc_windows_amd64.syso 与 infra/tui/rsrc_windows_amd64.syso 并在交付里登记降级原因 |
| infra/mono/rsrc_windows_amd64.syso、infra/tui/rsrc_windows_amd64.syso | 新增（生成或复制，见上） |
| rsrc_windows_amd64.syso（根） | **在两份新 syso 落地且构建验证通过后删除**（git 跟踪资源文件、可恢复；不属用户数据；删除前在交付里写明影响） |
| test/icon_resource_test.go | 修改（根 syso 断言迁移到 infra/mono + infra/tui 两份；**不得回退既有未提交改动**） |
| test/split_frontend_gate_test.go | 修改（仅 TestMainRoutesSplitBeforeAssembling :104-109 的 `os.ReadFile("main.go")` → `infra/mono/main.go`；断言语义不变——该测试验证的就是"路由在装配前"这份 main 的结构） |
| test/tui_mono_legacy_gate_test.go | 修改（仅 TestTUIMonoLegacyScanCoversTheCodeFace 必检清单 `"main.go"` → `"infra/mono/main.go"`；扫描面不变窄） |
| scripts/build.sh | 修改（:64 附近 `go build -o "$binpath" .` → `${SEELEX_MONO_BUILD_PACKAGE:-./infra/mono}`，风格对齐 build-dev.sh 的回滚变量写法；核对同文件其余根包引用） |
| .github/workflows/release.yml | 修改（CLI leg `-o "stage/${name}/seelex${ext}" .` → `./infra/mono`；核对文件内其它根包引用） |

## 禁止触碰

- infra/ 其它文件、boot/、tui/、根 main 相关、Makefile、ci.yml、build-dev.sh / build-jobs.sh（M3b 已收口）
- git commit / push / stash / clean / reset 一律禁止（M3b 的 stash 事故是前车之鉴）

## 非显然事实

- syso 是按包目录自动链接的（`rsrc_windows_amd64.syso` 命名约定，windows/amd64 构建时链接）；两个包各放一份等价内容即可，现状 seelex.exe 与 seelex_tui.exe 本来就共用同一图标。
- test/icon_resource_test.go 与 test/split_frontend_gate_test.go / tui_mono_legacy_gate_test.go 都是 M0/M1 波的既有门禁——本波只做路径引用迁移，**不许放宽任何断言**。
- build.sh 是 make release 的备用路径 + release-safety CI job 的事实源；release.yml 是正式发布链——两处改完用 `bash -n` 语法检查 + grep 复核无残留根包构建引用。

## 验证命令（交付证据必附）

```bash
bash scripts/make-icon.sh 2>&1 | tail -3        # 或降级复制路径的执行记录
ls -l infra/mono/*.syso infra/tui/*.syso 2>/dev/null
go build -tags tui -o /tmp/tui_icon_check.exe ./infra/tui && go build -o /tmp/mono_icon_check.exe ./infra/mono && echo BUILD-OK
go test ./test/ -run "TestIconResource|TestMainRoutesSplitBeforeAssembling|TestTUIMonoLegacyScanCoversTheCodeFace" -count=1
go test ./test/ -run "TestTUIProductEntryHasNoSiblingFrontends|TestRuntimeTopologyBaseline" -count=1   # 不回归
bash -n scripts/build.sh && bash -n scripts/make-icon.sh
grep -n '\-o "[^"]*" \.\s*$\|\-o "[^"]*" \.$' scripts/build.sh .github/workflows/release.yml || echo "no root-pkg build refs left"
```

## 交付格式（写回 docs/2026-11-11-tui-slimming/agent-logs/icon-release-closeout/output.md）

1. 验证命令输出（含两份 syso 的落地证据与图标资源测试绿）
2. windres 重生成 or 复制降级的说明
3. 根 syso 删除的影响声明（若删除）
4. 改动文件清单 + 未触碰声明
5. 阻塞与未决语义（如有）

## 红线

- 不 commit / stash / reset；不回退车道文件的前批未提交改动；不放宽任何断言
- 遇未决语义停止上报
