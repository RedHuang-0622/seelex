# Kanban 规范（Kanban Board）

> 工具：Mermaid `kanban`（新版本）或 `flowchart` + `subgraph` 列 · `scripts/render_diagram.mjs`

---

## 适用场景

- 项目/迭代看板：待办 → 进行中 → 待评审 → 完成 的列式排布。
- 任务流转说明：每列是一个状态，卡片是任务，强调「现在卡在哪一列」。
- 教学/汇报中的工作流示意：把抽象流程变成一眼可数的工作量分布。

不适用：

- 需要表达**时间轴或排期** → 甘特图；需要表达**状态机与迁移条件** → 状态图。
- 任务数超过约 20 张卡片——Mermaid 会把列拉得很高，改成分组列表或筛选后的子集。
- 每张卡片需要多字段（负责人/截止日/标签）——图上只留标题，明细放表格。

---

## Mermaid 模板

### 模板 A：原生 `kanban`（Mermaid 12+）

```mermaid
kanban
  todo[待办]
    t1[补充需求验收标准]
    t2[整理测试数据]
  doing[进行中]
    t3[改造渲染脚本]
    t4[补 kanban 规范文档]
  review[待评审]
    t5[图表规范一致性检查]
  done[已完成]
    t6[梳理内容拓扑决策表]
```

可选的卡片元数据（负责人 / 工单号 / 优先级）：

```mermaid
kanban
  doing[进行中]
    t3[改造渲染脚本]@{ assigned: "alice", ticket: "DIA-12", priority: "High" }
  done[已完成]
    t6[梳理内容拓扑决策表]@{ priority: "Low" }
```

### 模板 B：`flowchart` 子图列（任意 Mermaid 版本都能渲染）

原生 `kanban` 依赖较新的 Mermaid；CI 或旧版 mermaid-cli 报语法错误时，用下面这张等价图，
列 = `subgraph`，卡片 = 节点，列间不连线：

```mermaid
flowchart LR
    subgraph todo[待办]
        direction TB
        t1[补充需求验收标准]
        t2[整理测试数据]
    end
    subgraph doing[进行中]
        direction TB
        t3[改造渲染脚本]
        t4[补 kanban 规范文档]
    end
    subgraph review[待评审]
        direction TB
        t5[图表规范一致性检查]
    end
    subgraph done[已完成]
        direction TB
        t6[梳理内容拓扑决策表]
    end
```

---

## 布局与配色

1. **列顺序即工作流顺序**：从左到右固定为 待办 → 进行中 → 待评审 → 完成；不要按任务量重排列。
2. **列数 3–5 个**：超过 5 列说明流程没收敛，先合并语义相近的状态。
3. **卡片标题动宾短语、≤ 16 字**：写「补 kanban 规范文档」，不写「文档」；标题里不塞日期和人名。
4. **列强调用状态色**：待办 `#94A3B8`、进行中 `#3B82F6`、待评审 `#F59E0B`、完成 `#10B981`；
   卡片底色统一浅灰 `#F1F5F9`，避免每张卡一个颜色。
5. **WIP 上限写在列标题里**（如「进行中（WIP 3）」），比额外画一条约束线更清楚。
6. 原生 `kanban` 的主题覆盖有限，需要严格控制配色时直接用模板 B，给节点加 `classDef`。

---

## 常见坑

| 坑 | 现象 | 处理 |
|---|---|---|
| 卡片没缩进到列下 | 解析报错或卡片全部漂到第一列 | 任务必须比所属列多缩进一级 |
| 列/卡片 ID 重复 | 节点合并、卡片丢失 | 每列、每张卡用唯一 ID（`todo`、`t1`…） |
| 旧版 Mermaid 不认 `kanban` | `No diagram type detected` | 改用模板 B 的 `flowchart` 子图列 |
| 卡片写长段落 | 列被撑宽、文字换行难读 | 卡片只留一句标题，明细放正文表格 |
| 空列 | 原生 `kanban` 允许，但视觉上像漏了内容 | 空列写「（无）」占位，或删掉该列 |
| 用连线表达流转 | 原生 `kanban` 不支持列间箭头 | 需要箭头改状态图/流程图；kanban 只表达「在哪一列」 |
| `priority` 写成小写 `high` | 元数据不生效 | 只接受 `Very High` / `High` / `Low` / `Very Low` |

---

## 生成方式

```bash
node scripts/render_diagram.mjs --input kanban.mmd --output kanban.svg
node scripts/render_diagram.mjs --input kanban.mmd --format png --theme neutral
```

嵌进 Markdown 且不想维护图片时，直接把 ```mermaid 代码块交给 GitHub/GitLab 渲染；
本地预览或导出 PNG/PDF 用上面的命令。
