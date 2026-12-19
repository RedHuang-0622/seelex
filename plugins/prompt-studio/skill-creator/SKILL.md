---

name: skill-creator
description: Create new skills, edit and improve existing ones, and measure whether a skill actually helps. Use when the user wants to create a skill from scratch, turn a repeated workflow into a reusable skill, rewrite or tighten an existing SKILL.md, run evals to test a skill against a baseline, or optimize a skill's description so it triggers reliably.
runtime: cli
entry: scripts/skill_lint.py
requires: [python3]
---

# Skill Creator

A skill for creating skills and improving them with evidence instead of vibes.

The loop is:

1. Decide what the skill should do and roughly how.
2. Write a draft `SKILL.md` (plus scripts or references only if they earn their keep).
3. Lint the directory with `scripts/skill_lint.py` and fix every error.
4. Run 2-3 realistic test prompts through subagents, with and without the skill.
5. Have the main agent collect the results into JSON, grade them, and summarize the comparison.
6. Rewrite the skill from what the results and the user say, then repeat.
7. Package the finished skill with `scripts/package_skill.py`.

Figure out where the user is in this loop and help them move forward. If they already have a draft, go straight to lint and evaluation. If they say "just vibe with me", skip the evals and help them write.

## Communicating with the user

Users range from terminal veterans to people who have never opened one. Read the context. "Evaluation" and "baseline" are usually fine; explain "JSON" and "assertion" in a sentence the first time unless the user is clearly technical. When in doubt, define the term briefly instead of avoiding it.

## Capture Intent

Start by understanding what the skill should do. The conversation may already contain the workflow (for example, "turn this into a skill"): extract the tools used, the step order, the corrections the user made, and the input/output formats observed. Confirm the gaps before writing.

1. What should the skill enable the model to do?
2. When should it trigger? (user phrases, file types, task shapes)
3. What does a good output look like, concretely?
4. Should we set up test cases? Skills with verifiable outputs (file transforms, extraction, code generation, fixed procedures) benefit from them. Subjective skills (voice, design) are better judged by the user on a few examples.

## Interview and Research

Ask about edge cases, input/output formats, example files, success criteria, and dependencies before drafting. Research in parallel with subagents when the topic needs external facts (docs, prior art, API behavior). Come prepared so the user only answers what only they know.

## Write the SKILL.md

### Front matter contract

```yaml
---
name: example-skill          # ^[a-z0-9][a-z0-9_-]*$, must equal the directory name
description: What it does and exactly when to use it.
runtime: cli                 # native | cli | external | prompt
entry: scripts/example.py    # required when runtime=cli, must exist in this directory
requires: [python3]          # required when runtime=cli|external
---
```

Pick the runtime honestly:

| runtime | You may promise | The directory must contain |
|---|---|---|
| `native` | Steps using host tools (read, grep, glob, web search, bash, MCP) | Nothing extra |
| `cli` | A deterministic CLI you tell the model when to run | The declared `entry` |
| `external` | Host-external binaries or MCP servers | A non-empty `requires` list |
| `prompt` | Judgment, writing, teaching method only | No executable references at all |

An entry that the body never mentions is an orphan: the model will not know when to call it. `scripts/skill_lint.py` fails on that.

### Description

The description is the only thing the model sees before loading the skill, so it carries the triggering burden. Include what the skill does and the situations where it applies, with concrete nouns users actually type. Models tend to under-trigger, so be a little pushy: instead of "How to build a dashboard", write "How to build a dashboard. Use whenever the user mentions dashboards, internal metrics, or displaying company data, even if they don't say the word dashboard."

### Anatomy and progressive disclosure

```text
skill-name/
├── SKILL.md          # always loaded when triggered; keep it under ~500 lines
├── scripts/          # deterministic code; runs without being read into context
└── references/       # long docs loaded only when the body points at them
```

Keep `SKILL.md` to workflow plus pointers. If a reference file exceeds ~300 lines, give it a table of contents and tell the model which section to read for which situation. Every path you mention in backticks must exist in the directory; the linter checks this.

### Writing style

Prefer imperative instructions and explain why a constraint matters. If you are writing ALWAYS or NEVER in caps, that is a yellow flag: try stating the reason so the model can generalize. Keep examples short and representative rather than exhaustive.

## Lint Before Evaluating

Linting is cheaper than an eval run and catches the defects that make evals meaningless. Run it on every edit:

```bash
python scripts/skill_lint.py lint <skill-dir>
python scripts/skill_lint.py lint <skill-dir> --json
```

It reports, per directory: front matter contract errors (name pattern and directory match, description presence and length, valid `runtime`), capability errors (`entry` missing, not referenced by the body, or `requires` empty), dangling references to `scripts/`, `references/`, `agents/`, `lib/`, `templates/`, `assets/`, and directory statistics (file count, total size, `SKILL.md` line count). Errors exit non-zero; fix all of them before running test prompts. Warnings (oversized directory, `SKILL.md` over 500 lines, resource reaching outside the skill) are judgment calls, not blockers.

## Evaluation on Seelex

There is no separate eval product here. The main agent dispatches subagents, writes their results as JSON, and summarizes.

### Workspace

Put results next to the skill, not inside it:

```text
<skill-name>-workspace/
├── evals/
│   ├── evals.json
│   └── eval_metadata.json
└── iteration-1/
    ├── eval-0-<slug>/
    │   ├── eval_metadata.json
    │   ├── with_skill/outputs/
    │   ├── with_skill/grading.json
    │   ├── without_skill/outputs/
    │   └── without_skill/grading.json
    └── summary.json
```

Do not pre-create empty directories; create them as runs land. Name eval directories after what they test, not `eval-0`.

### Test prompts

Write 2-3 prompts a real user would type. Verifiability decides whether you also write assertions; do not force assertions onto subjective outputs.

`evals/evals.json`:

```json
{
  "skill_name": "example-skill",
  "evals": [
    {
      "id": 0,
      "name": "extract-invoice-totals",
      "prompt": "Here is an invoice PDF... pull the line items and total.",
      "expected_output": "A table with item, quantity, unit price, and a verified total.",
      "files": ["fixtures/invoice.pdf"],
      "assertions": [
        "Every line item appears exactly once",
        "The total equals the sum of line item amounts",
        "No currency symbol is lost or altered"
      ]
    }
  ]
}
```

Assertions are objective, independently checkable statements with descriptive names. Leave the array empty when the output is subjective.

### Dispatching runs

For each eval, dispatch two subagents in the same turn so they finish together:

- **with skill**: skill path, the prompt, input files, save outputs under `with_skill/outputs/`.
- **baseline**: same prompt and files, no skill (new skill) or a snapshot of the previous version (existing skill), saved under `without_skill/outputs/`. Snapshot the old version before editing it so the comparison stays honest.

Ask each subagent to also return a short transcript note: what it read from the skill, what it ignored, and where it hesitated. That note is where improvement ideas usually come from.

### Recording results

Have each subagent write `grading.json` in its run directory using exactly these fields — the aggregation step depends on them:

```json
{
  "eval_id": 0,
  "configuration": "with_skill",
  "assertions": [
    {"text": "The total equals the sum of line item amounts", "passed": true, "evidence": "Sum = 1240.00, stated total = 1240.00"},
    {"text": "No currency symbol is lost or altered", "passed": false, "evidence": "Second line item dropped the '$' prefix"}
  ],
  "notes": "Read the SKILL.md, skipped the reference because the task was small."
}
```

When an assertion is checkable by code, write the check as a script and run it instead of reading outputs by eye. Record it under `checks/` so the next iteration can reuse it.

### Aggregation

The main agent reads every `grading.json` and writes `summary.json`:

```json
{
  "skill_name": "example-skill",
  "iteration": 1,
  "configurations": {
    "with_skill":    {"runs": 2, "assertions_passed": 5, "assertions_total": 6, "pass_rate": 0.83},
    "without_skill": {"runs": 2, "assertions_passed": 2, "assertions_total": 6, "pass_rate": 0.33}
  },
  "deltas": {"pass_rate": 0.50},
  "observations": [
    "The skill's format section is the only difference; both runs ignored the examples.",
    "One assertion passes in both configurations, so it does not discriminate."
  ]
}
```

Report the comparison to the user as a small table (configuration, pass rate, failing assertions) plus the observations. Do not claim a skill helps when the baseline passes everything.

### User review

Ask the user to look at the actual outputs, not just the pass rates: show the diff between with-skill and baseline outputs per eval, and ask what they would change. Empty feedback means "fine". Also give them the option to skip grading and judge holistically for subjective skills.

## Improving the Skill

1. **Generalize.** The skill must survive prompts nobody wrote during development. Fix the pattern the failures share, not the three examples.
2. **Keep it lean.** Remove instructions that the transcripts show are ignored or that make the model waste steps.
3. **Explain the why.** Models generalize better from a reason than from a caps-locked rule.
4. **Look for repeated work.** If every run independently wrote the same helper script, bundle it in `scripts/` and point the body at it.

Then re-lint, rerun the same evals into `iteration-<N+1>/`, and compare against the previous iteration. Stop when the user is satisfied, feedback is empty, or two iterations make no meaningful difference.

## Optimizing the Description

The description is the trigger surface. Treat it as a measurable artifact:

1. Write ~20 realistic queries: 8-10 that should trigger (varied phrasing, implicit cases, cases where this skill competes with another and should win) and 8-10 near misses that share keywords but need something else. Avoid obviously irrelevant negatives; they test nothing.
2. Ask the user to review the set before spending runs.
3. Dispatch a subagent with the candidate description only (no skill body) and ask it to label each query trigger / no-trigger. Run each query 2-3 times because labeling is noisy.
4. Compute trigger accuracy on should-trigger and false-trigger rate on should-not-trigger. Propose one description revision at a time, re-measure, and keep the version with the best held-out accuracy. Report scores before and after.

Do not optimize the description while the body is still changing; the body determines whether the skill is worth triggering at all.

## Packaging

```bash
python scripts/package_skill.py <skill-dir>
python scripts/package_skill.py <skill-dir> --output build/ --force
```

This writes `<name>.skill` (a zip whose root is the skill directory) and excludes `.git`, `__pycache__`, bytecode, and `.DS_Store`. The archive uses fixed timestamps, so identical sources produce identical bytes. Use `--list` to inspect the contents first. Verify the packaged skill with `python scripts/skill_lint.py lint <skill-dir>` before delivery.

## Updating an Existing Skill

- Preserve the original `name` and directory name. A new version of `research-helper` is still `research-helper.skill`, not `research-helper-v2`.
- Copy the installed skill somewhere writable before editing; installed locations may be read-only.
- Re-run the lint and the eval set, then package from the copy.

## Final Checklist

- [ ] `scripts/skill_lint.py lint <skill-dir>` exits 0
- [ ] `runtime` matches what the body actually promises
- [ ] Every backticked path exists
- [ ] Description states both what and when
- [ ] 2-3 test prompts run with and without the skill, results compared
- [ ] The packaged `.skill` contains no caches or local configuration
