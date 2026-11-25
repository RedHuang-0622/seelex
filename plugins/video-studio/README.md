# Video Studio Plugin

## 生态位

`video-studio` 是视频制作与剪辑领域插件，提供转写、EDL、字幕、FFmpeg/Remotion 渲染与自评能力。

主要消费方：`plugin.Loader`（读取 `plugin.md`）、`skill.Registry`（计算可见 Skill 集合）、Subagent 派发装配。

## 目录结构

- `plugin.md`：插件契约与工具白名单。
- `PROVENANCE.md`：上游来源与版权说明。
- `clip-skills/`：视频片段剪辑与转写 Skill。
- `video-use/`：视频处理工具与渲染工作流 Skill。

## Skill 说明

| Skill | 定位 |
|---|---|
| `$clip-skills` | 视频切片、字幕与 EDL 编排 |
| `$video-use` | FFmpeg/Remotion 渲染与视频处理 |
