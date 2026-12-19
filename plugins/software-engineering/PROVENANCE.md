# Skill Provenance (software-engineering)

本插件下的开源技能正文一律通过 `scripts/vendor_skill.py` 引入并在此登记；非再分发许可（NC/source-available）标记 `redistributable: false`，不得进入发行包。

| skill | upstream | commit | license | sha256 | redistributable |
|---|---|---|---|---|---|
| code-reviewer | https://github.com/jeffallan/claude-skills/blob/main/skills/code-reviewer/SKILL.md | 4b94d98605baf742b751bb82832ace5caf942271 | MIT | e700c2a71957cd2cd91686039354bb4a4a10fa094ae975df0c017964f6d5e7d6 | true |
| test-master | https://github.com/jeffallan/claude-skills/blob/main/skills/test-master/SKILL.md | 4b94d98605baf742b751bb82832ace5caf942271 | MIT | f7ee2fc109e09e0e40aac1ce70be8a2e558e0884e7615eeb3b1d8edfdb24264b | true |
| understand | https://github.com/Egonex-AI/Understand-Anything/blob/main/understand-anything-plugin/skills/understand/SKILL.md | 1d7418b8abfa | MIT | df922d89fb45ab9ae41e9dc9ab0c72c55ccfa9ff22390af5b3d4f195dde9351a | true |
| understand-chat | https://github.com/Egonex-AI/Understand-Anything/blob/main/understand-anything-plugin/skills/understand-chat/SKILL.md | 1d7418b8abfa | MIT | 5f1da70e0849ec2f3005fc232a95ab5f4b1c09cc062ced13945ce8516ca0e5f7 | true |
| understand-dashboard | https://github.com/Egonex-AI/Understand-Anything/blob/main/understand-anything-plugin/skills/understand-dashboard/SKILL.md | 1d7418b8abfa | MIT | d12cb059d8e6139873542111ccec691b0603496675182f5ac826d5b65273331a | true |
| understand-diff | https://github.com/Egonex-AI/Understand-Anything/blob/main/understand-anything-plugin/skills/understand-diff/SKILL.md | 1d7418b8abfa | MIT | fc8dc1b216ee1a480daff421c41c27218d7a0db881d35d0c22e9858de5189379 | true |
| understand-domain | https://github.com/Egonex-AI/Understand-Anything/blob/main/understand-anything-plugin/skills/understand-domain/SKILL.md | 1d7418b8abfa | MIT | b2c98c18b579856a70174cb93d2d25330e715a5ac411b4cc354dc8a1daeb01ae | true |
| understand-explain | https://github.com/Egonex-AI/Understand-Anything/blob/main/understand-anything-plugin/skills/understand-explain/SKILL.md | 1d7418b8abfa | MIT | 661389c81c9133e6cdc99ba033678300ba7a7a377031396b259a23dad39496fe | true |
| understand-figma | https://github.com/Egonex-AI/Understand-Anything/blob/main/understand-anything-plugin/skills/understand-figma/SKILL.md | 1d7418b8abfa | MIT | b8f76ffb75250a265d609d597c218d1884e220618065240748f2256ef10c475d | true |
| understand-knowledge | https://github.com/Egonex-AI/Understand-Anything/blob/main/understand-anything-plugin/skills/understand-knowledge/SKILL.md | 1d7418b8abfa | MIT | e2b225a82d0fc59a83b8391afe17d1ff7f84acb831d2cf716f0ab583ba09c010 | true |
| understand-onboard | https://github.com/Egonex-AI/Understand-Anything/blob/main/understand-anything-plugin/skills/understand-onboard/SKILL.md | 1d7418b8abfa | MIT | e5be45248859ca8255546a18a340bc1556984162f5b1a3f77da1e66136a557b3 | true |

## 非 Skill 的随包文件（`understand*` 组）

- `agents/`：上游 `understand-anything-plugin/agents/` 的十个分析角色说明，逐字落盘。目录里没有 `SKILL.md`，`skill.Loader` 会跳过——它不是 Skill，不进可见集合，也不进上表。
- `understand-anything-LICENSE`：上游 `LICENSE`（MIT）原样保留。
- 来源与跳过的部分（上游 `packages/` TS 源码、`hooks/`、`frameworks/` 与 `languages/` 的取舍）：见 `understand-anything-SOURCE.md`——那是原 `backend` 插件的出处说明，插件 2026-12-03 并入本插件后原样搬到这里（原目录已删除）。
