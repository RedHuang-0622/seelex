# Skill Provenance (product)

本插件下的开源技能正文一律通过 `scripts/vendor_skill.py` 引入并在此登记；非再分发许可（NC/source-available）标记 `redistributable: false`，不得进入发行包。

| skill | upstream | commit | license | sha256 | redistributable |
|---|---|---|---|---|---|
| feature-forge | https://github.com/jeffallan/claude-skills/blob/main/skills/feature-forge/SKILL.md | 4b94d98605baf742b751bb82832ace5caf942271 | MIT | f989eab486c654269cfb19940516da9f6b8a0f43dad74e3736b0fb5f009c042b | true |
| ux-researcher | https://github.com/VoltAgent/awesome-claude-code-subagents/blob/main/categories/08-business-product/ux-researcher.md | ed74d115b7fb7026a22a4f816a8e3250f425e3b4 | MIT | 83fb37424eec7c9752165a82c762b7710075aecffe888e84e694c1387b3510be | true |
| ecom-product-radar | https://github.com/skillsmith-dev/ai-skills/blob/main/skills/ecom-product-radar/SKILL.md | main@2026-12-03 | MIT | 21c12041b84cbfd96c5d4346c116c2bd0a6a6ad4c24de2ea91d7e9518e80a320 | true |
| zach-product-research | https://github.com/zach22-1999/amazon-skills/blob/main/skills/zach-product-research/SKILL.md | main@2026-12-03 | MIT | 5221ae48773213a2ac2436ee280e322f6211c3a082f499097da7d047cfe42c6a | true |
| spec-driven-development | https://github.com/addyosmani/agent-skills/blob/main/skills/spec-driven-development/SKILL.md | main@2026-12-03 | MIT | 516eaa5fbe8b1dd2e3a675f0a4361443d3828c41aec04750ae4b3143bb4f82ed | true |
| planning-and-task-breakdown | https://github.com/addyosmani/agent-skills/blob/main/skills/planning-and-task-breakdown/SKILL.md | main@2026-12-03 | MIT | 79a81f25f4e32ad94fb654e6fa85f63cc69455f1ff2edc8704647d4e0d6c23e1 | true |

## 2026-12-03 增补四份（选品调研 / 选品数据分析 / 需求模型 / 任务拆解）

四份都是 `https://codeload.github.com/<repo>/tar.gz/refs/heads/main` 于 2026-12-03 整目录下载后落盘，**SKILL.md 逐字未改**（上面四行 sha256 就是落盘后的值）。未固定 commit：`main@2026-12-03` 指实读日期。

### 许可证据（逐条写清，别只信徽章）

- `ecom-product-radar`：上游仓**没有 LICENSE 文件**，MIT 来自两处声明——README 的 `License: MIT` 徽章与 SKILL.md frontmatter 的 `license: MIT`。按"许可明确且允许再分发"过，但证据链比另三家弱一档。
- `zach-product-research`：仓根 `LICENSE`（MIT）与 `skills/zach-product-research/LICENSE.txt`（MIT）都在，随包保留了后者。
- `spec-driven-development` / `planning-and-task-breakdown`：仓根 `LICENSE`（MIT）。

### 落了什么、跳了什么

- `ecom-product-radar/`：`SKILL.md` + `references/category-trends.md`、`references/margin-calc.md`。后两份**上游 SKILL.md 里没有链接**（不是它的必需读面），留作参考数据；要用就显式读。
- `zach-product-research/`：整个 skill 目录（19 个文件，约 240 KB）——`SKILL.md`、`scripts/`（3 个 Python）、`references/`（4 份 schema/模式）、`assets/`（HTML 与 Dashboard 模板）、`evals/`（评测样例）、`agents/`（三个写作角色说明，**无 SKILL.md，不是 Skill**，加载器会跳过）、`LICENSE.txt`。
- `spec-driven-development/`：只有 `SKILL.md`（上游这个 skill 就只有一个文件）。
- `planning-and-task-breakdown/`：`SKILL.md` + `references/shared/definition-of-done.md`（正文里引用了这份，必须跟着落）。
- 跳过：各上游仓的 `.claude/`、`.github/`、`.opencode/`、`docs/`、`commands/`、`agents/`（仓级 persona）与其余 20 余份兄弟 Skill——按需再 vendor，不整仓照搬。
