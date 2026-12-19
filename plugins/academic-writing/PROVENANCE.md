# Skill Provenance (academic-writing)

本插件下的开源技能正文一律通过 `scripts/vendor_skill.py` 引入并在此登记；非再分发许可（NC/source-available）标记 `redistributable: false`，不得进入发行包。

| skill | upstream | commit | license | sha256 | redistributable |
|---|---|---|---|---|---|
| literature-review | https://github.com/dsebastien/ai-skill-scholar/blob/main/skills/literature-review/SKILL.md | 15ce494a761232f68610b261c9e4c8001e2c83fd | MIT | 534e9792443435c8598f5d1da65319c6a3b24175dbd52b0498e56879396ee1be | true |
| humanizer-zh | https://github.com/op7418/Humanizer-zh/blob/main/SKILL.md | f4518a8eab97b8bfebc66a89d34320a89bef6930 | MIT | dc87c4a46ba0ac587db9328cfd532fab6984884d2f3e288051ada1141c337c0d | true |
| scipilot-figure | https://github.com/teaching/scipilot-figure-skill（本仓库 plugins/teaching/scipilot-figure-skill 的副本） | 随本仓库 | MIT（Haojae） | 69a21ca199fab5a7e74a8c8b333f37da2534abc30e5a664306f531413e02d706 | true |
| codex-visio-paper-figure | https://github.com/pengjunchi0/codex-visio-paper-figure-skill | bd6e7d22c2494b17cd13c8e1b17afb3567e4a7f6 | MIT | cc0401461b399b56ecca0672a8af22d059e8a313bedc0c52d6c6c52e3599b948 | true |
| editor-plot | https://github.com/hang-jin/editaplot（skill/editaplot） | 3ecf98224454342c7e4951ac031c6acc1d58852d | Apache-2.0 | f680c722b3d935d1882bacbbc037f6ee449894af89ecac18f231d6bdabfe9f80 | true |
| vivid-illustration | https://github.com/yjz211/vivid-illustration-skill | b9d5c1e4f798cbacf77d62b1f48d9e50c8512ab8 | Vivid Illustration Skill Personal Non-Commercial License 1.0 | 见安装说明（文本类文件按需拉取，未随发行包） | false |

> 2026-12-18 安装说明：
> - 四个技能均为**整包安装**（SKILL.md + scripts/ + references/），不是只抄正文；上表 sha256 是安装后 SKILL.md（含 Seelex 适配过的 frontmatter）的摘要。
> - `vivid-illustration` 上游仓库约 358 MB，其中 `architecture/source-assets`（407 MB SVG 资产）、`catalog/`、`workbench/` 未随仓库落地，只拉了 635 个文本类文件（SKILL.md、两个通道、145 个数据图配方与脚本、架构通道文档与索引）。需要完整资产库时按上游 README 取完整仓库。许可为个人非商业，`redistributable: false`。
> - `codex-visio-paper-figure` 与 `editor-plot` 在本机没有 Visio / Origin，各自的 SKILL.md 里补了"无 Visio / 无 Origin 的降级路线"一节，产物验收标准不变。
