# Design Studio Plugin

## 生态位

`design-studio` 是视觉与交互设计领域插件，提供海报版式、艺术指导、Figma 设计到代码与前端审美纪律能力。

主要消费方：`plugin.Loader`（读取 `plugin.md`）、`skill.Registry`（计算可见 Skill 集合）、Subagent 派发装配。

## 目录结构

- `plugin.md`：插件契约与工具白名单。
- `PROVENANCE.md`：上游来源与版权说明。
- `canvas-design/`：画布与海报视觉设计 Skill。
- `theme-factory/`：主题配色与样式生成 Skill。

## Skill 说明

| Skill | 定位 |
|---|---|
| `$canvas-design` | 视觉版式与画布设计 |
| `$theme-factory` | 主题配色与设计 token 生成 |
