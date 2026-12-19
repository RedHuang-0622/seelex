# Skill Provenance (teaching)

本插件下的开源技能正文一律通过 `scripts/vendor_skill.py` 引入并在此登记；非再分发许可（NC/source-available）标记 `redistributable: false`，不得进入发行包。

| skill | upstream | commit | license | sha256 | redistributable |
|---|---|---|---|---|---|
| ai-socratic-tutor | https://github.com/bstellato/ai-teaching-skills/blob/main/ai-socratic-tutor/SKILL.md | 6d3f85726e7b0fedacc8a078e174161293777044 | MIT | decc79473ee3cdcdf61032352b09621624f8bd5d45aa856ba44021ee75738e03 | true |
| ai-novice | https://github.com/bstellato/ai-teaching-skills/blob/main/ai-novice/SKILL.md | 6d3f85726e7b0fedacc8a078e174161293777044 | MIT | 41b8359da0fd0bb4d0999af3990813a086eda0d99dbce3a0f9f578039199d71f | true |
| scientific-figure-making | https://github.com/ChenLiu-1996/figures4papers/tree/main/scientific-figure-making | f0bb7559abe9 | CC-BY-NC-4.0 | 952300b4d0bd8fbd0c55aaa732a47a0abb8e9707bc80965c8e70221ef13f0292 | false |
| scipilot-figure-skill | https://github.com/Haojae/scipilot-figure-skill | main@2026-10-22 | MIT | 79e7438109306d40638728ba8adaadf7312d486215189b320e157ab2e382adcc | true |
| bioinformatics-plotting-standards | https://github.com/Rooneyxu/bioinformatics-plotting-standards | main@2026-10-22 | MIT | 06c128b0946cd5682087c88eb74e0562ea4f4921a1e71a54333cf6f7a66a4364 | true |
| nice-figures | https://github.com/Mapika/nice-figures | main@2026-10-22 | MIT | d32d8e9021b7eb782cc96d2515647c7f1255659386bf0a3c21cd8145c5ff6cff | true |
| diagram | https://github.com/312362115/claude/tree/main/skills/diagram | main@2026-10-22 | MIT | 89dd94c650b6e102430676ee9cf6022996f7a6475870d565e2f85309e5ddfc24 | true |

## 合并说明（2026-12-03）

上表后五行来自原 `teacher` 插件（`plugins/teacher/`，2026-12-03 并入本插件后目录已删除）。它们的出处、跳过项与风格对照原始记载在 `plugins/teacher/SOURCE.md`，此处按本目录的登记格式重述：

- `scientific-figure-making`：CC BY-NC 4.0 = 署名 + **禁止商用**，所以标 `redistributable: false`——研究/教学可用，商业交付前先核对许可。
- 后四份为 2026-10-22 用 `https://codeload.github.com/<upstream>/tar.gz/refs/heads/main` 整目录下载，未固定 commit（`main@2026-10-22` 指实读日期）；正文逐字未改写。
- 跳过项：`bioinformatics-plotting-standards` 的 `references/source/配色.pdf`（43 MB，仅作配色出处）与 `evals/`；`scientific-figure-making` 的仓库根示例工程与 `assets/*.png`（约 45 MB）；`diagram` 保留了模板与 `elk.bundled.js`（ER/类图布局运行时）。
