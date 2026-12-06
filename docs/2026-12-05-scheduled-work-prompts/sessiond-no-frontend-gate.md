# 任务：sessiond 禁链前端/驱动实现的门禁

> 定时运行用。本文件是自足指令。

## 已核实现状

- 当前 `go list -deps ./infra/sessiond` 里，gui/* 、tui/* 、driver/* 、headless、console、im、
  infra/{gui,tui,hub,supervisor,legacy-launcher,startup-launcher} 的包数 = 0（干净）。
- 闭包里确实存在的"视图/前端面向"包，必须逐个定性（已定性，勿重复猜）：
  · contract/protocol、contract/dto、contract/hub —— 共享 wire/契约，**允许**
  · middle/protocol/model —— 前端兼容 facade（identity alias），**允许但要登记**
  · middle/view/sessionaccess —— 三类会话的 View/Chat/Recover 能力面（共享读面），**允许但要登记**
  · application/session/viewstate —— 用户可见 Snapshot 读写与事件发布（SnapshotView/Subscribe/
    AppendMessageLocked/BumpLocked/…）。无窗口宿主也必须产快照给 hub→板→前端，**必需**，登记理由
  · application/window —— **上下文窗口**（token window，真实实现在 kernel/contextcontrol），与 UI 无关，**允许**
  · backend/limit/accountwindow —— 账号上下文窗口，非 UI，**允许**
  · internal/jsonobj、internal/frontmatter —— 通用叶子，**允许**
- 门禁要禁的是"渲染/主题/图标/窗口系统/前端实现/驱动实现"进入 sessiond。

## 目标

1. 在 e2e 新增一条门禁（建议 e2e/sessiond_no_frontend_deps_test.go；遵循仓库命名规则：
   不得含里程碑编号段，见 AGENTS.md §13 与 e2e/semantic_file_naming_gate_test.go）：
   - 禁止清单（deny）：seelex/gui、seelex/gui/*、seelex/tui、seelex/tui/*、seelex/driver、
     seelex/driver/*、seelex/headless、seelex/console、seelex/im、seelex/infra/gui、
     seelex/infra/tui、seelex/infra/hub、seelex/infra/supervisor、seelex/infra/legacy-launcher、
     seelex/infra/startup-launcher；以及任何包路径或包文档自述为"渲染/主题/图标/窗口系统"的包。
   - 登记清单（allow，带用途理由 + 删除里程碑）：上面"允许但要登记"的那几个。
   - 两个二进制都要查：./infra/sessiond 与 ./infra/dot-sessiond。
2. 复用既有助手，不要写第二份实现（AGENTS.md §8）：goListDependencies / stringSet /
   seelexModulePrefix 在 e2e/facade_boundary_test.go，repoRoot 在 e2e/governance_test.go。
3. 清单只许收缩：条数上限常量 + 陈旧条目报错（与 e2e/sessiond_binary_boundary_test.go、
   store/testdata/root_store_import_allowlist.json 同款棘轮）。
4. 交付时说明与"sessiond 角色拆分"那条线的关系：拆包后清单要同步下调。

## 必须先读

e2e/sessiond_binary_boundary_test.go、e2e/facade_boundary_test.go、e2e/governance_test.go、
e2e/README.md（必须补函数索引，AGENTS.md §3）、AGENTS.md §13 与 §5。

## 不变式

门禁只判"链接闭包里有没有"，不判运行期行为；不许为了让门禁绿而删掉 sessiond 真需要的共享读面
（application/session/viewstate 这类必须保留并登记理由）。
禁止用 //nolint 或跳过用例掩盖；禁止改测试迁就实现。

## 验证命令

```text
gofmt -l e2e/
go vet ./e2e/
go test ./e2e/ -run 'TestSessiond' -count=1 -v
go test ./e2e/ -count=1 -timeout=300s
```
红测取证：临时往 allowlist 塞一条不存在的包 → 必须 FAIL（陈旧条目）→ 还原 → 绿。

## 交付格式

1 红测证据（-v 原文）→ 修改后结果
2 新增/变更的清单条目（含用途理由与删除里程碑）
3 清单条数与上限常量
4 未触碰文件清单
禁止 commit / push。
