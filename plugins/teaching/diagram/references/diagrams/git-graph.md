# Git Graph 规范（Git Graph）

> 工具：Mermaid `gitGraph` · `scripts/render_diagram.mjs`

---

## 适用场景

- 分支模型说明：Git Flow、trunk-based、release/hotfix 分支。
- 版本发布线：从 develop 切 release、合并回 main 并打 tag。
- 协作流程教学：feature 分支、PR 合并、cherry-pick 的差异。

不适用：

- 提交量超过约 20 个的**真实仓库历史**——用 `git log --graph` 截图或时间线，Mermaid 会挤成一团。
- 只需要表达“先 A 后 B”的流程 → 流程图；需要并行状态 → 状态图。

---

## Mermaid 模板

```mermaid
gitGraph
    commit id: "init"
    branch develop
    checkout develop
    commit id: "feat-api"
    branch feature/login
    checkout feature/login
    commit id: "feat-login"
    checkout develop
    merge feature/login
    checkout main
    merge develop tag: "v1.0.0"
```

横向布局（适合宽图 / 投屏）：

```mermaid
gitGraph LR:
    commit id: "init"
    branch release
    checkout release
    commit id: "rc1"
    checkout main
    merge release tag: "v2.0.0"
```

---

## 布局与配色

1. 默认主干为 `main`；首次 `commit` 落在主干上。
2. `branch` 只创建分支，**不会切换**；切过去必须紧跟 `checkout`。
3. `merge` 的目标是“当前所在分支”，合并前先 `checkout` 到接收方。
4. `tag` 只能挂在 `commit`/`merge` 上，显示为小方块；发布节点才打 tag。
5. 分支顺序影响渲染：先声明主干、再按生命周期声明短分支，减少交叉线。
6. 主题通过 init 指令覆盖：

```mermaid
%%{init: {'theme':'base','themeVariables':{
  'git0':'#1E293B','git1':'#3B82F6','git2':'#10B981','git3':'#F59E0B','git4':'#F43F5E',
  'gitBranchLabel0':'#FFFFFF','gitBranchLabel1':'#FFFFFF','gitBranchLabel2':'#FFFFFF',
  'commitLabelColor':'#0F172A','commitLabelBackground':'#F1F5F9',
  'fontFamily':'PingFang SC, Inter, sans-serif'
}}}%%
gitGraph
    commit id: "init"
    branch develop
    checkout develop
    commit id: "feat"
    checkout main
    merge develop tag: "v1.0.0"
```

---

## 常见坑

| 坑 | 现象 | 处理 |
|---|---|---|
| 只写 `branch` 不写 `checkout` | 后续 commit 仍落在旧分支 | `branch` 后立即 `checkout` |
| `merge` 前未切到接收分支 | 合并方向反了 | 先 `checkout main` 再 `merge develop` |
| commit id 含空格或冒号 | 解析失败 | 用引号包住：`commit id: "fix: login"` |
| id 重复 | 图中节点错位/重名 | 每个 commit id 唯一 |
| 分支名含 `/` 之外的特殊字符 | 解析告警或断线 | 分支名用小写 + 连字符或斜杠 |
| 提交过多 | 文字重叠、不可读 | 只画关键 commit，或改时间线 |
| `tag` 写在 `branch` 上 | 语法错误 | tag 只跟 commit / merge |

---

## 生成方式

```bash
node scripts/render_diagram.mjs --input git-graph.mmd --output git-graph.svg
node scripts/render_diagram.mjs --input git-graph.mmd --format png --theme neutral
```

需要嵌进 Markdown 且不想维护图片时，直接把 ```mermaid 代码块交给 GitHub/GitLab 渲染；本地预览用上面的命令。
