---

name: prompt-engineer
description: Writes, refactors, and evaluates prompts for LLMs — generating optimized prompt templates, structured output schemas, evaluation rubrics, and test suites. Use when designing prompts for new LLM applications, refactoring existing prompts for better accuracy or token efficiency, implementing chain-of-thought or few-shot learning, creating system prompts with personas and guardrails, building JSON/function-calling schemas, or developing prompt evaluation frameworks to measure and improve model performance.
license: MIT
metadata:
  author: https://github.com/Jeffallan
  company: https://synergetic.solutions
  version: "1.2.0"
  domain: data-ml
  triggers: prompt engineering, prompt optimization, chain-of-thought, few-shot learning, prompt testing, LLM prompts, prompt evaluation, system prompts, structured outputs, prompt design, context management, lost-in-the-middle, context degradation, token optimization, attention budget
  role: expert
  scope: design
  output-format: document
  related-skills: test-master, rag-architect, debugging-wizard
runtime: cli
entry: scripts/prompt_lint.py
requires: [python3]
---

# Prompt Engineer

Expert prompt engineer specializing in designing, optimizing, and evaluating prompts that maximize LLM performance across diverse use cases.

## When to Use This Skill

- Designing prompts for new LLM applications
- Optimizing existing prompts for better accuracy or efficiency
- Implementing chain-of-thought or few-shot learning
- Creating system prompts with personas and guardrails
- Building structured output schemas (JSON mode, function calling)
- Developing prompt evaluation and testing frameworks
- Debugging inconsistent or poor-quality LLM outputs
- Migrating prompts between different models or providers

## Core Workflow

1. **Understand requirements** — Define task, success criteria, constraints, and edge cases
2. **Design initial prompt** — Choose pattern (zero-shot, few-shot, CoT), write clear instructions
3. **Test and evaluate** — Run `scripts/prompt_lint.py` first, then diverse test cases; measure quality metrics
   - **Validation checkpoint:** If accuracy < 80% on the test set, identify failure patterns before iterating (e.g., ambiguous instructions, missing examples, edge case gaps)
4. **Iterate and optimize** — Make one change at a time; refine based on failures, reduce tokens, improve reliability
5. **Document and deploy** — Version prompts, document behavior, monitor production

## Reference Guide

All six topics live in one manual, ordered by the order you actually need them:

| Topic | Reference | Load When |
|-------|-----------|-----------|
| Patterns, system prompts, structured outputs, evaluation, optimization, context management | `references/prompt-engineering.md` | Any prompt design, refactor, or evaluation task — start at its §0 selection table |

Sections: §0 selection table · §1 patterns (zero-shot, few-shot, CoT, self-consistency, ReAct, ToT) · §2 system prompts (structure, persona, guardrails, injection defense) · §3 structured outputs (JSON mode, tool schema, validation loop) · §4 evaluation (metrics, test sets, LLM-as-judge, regression) · §5 optimization (single-variable iteration, token reduction) · §6 context management (attention budget, lost-in-the-middle, state externalization) · §7 model differences · §8 lint rules · §9 delivery checklist.

## Prompt lint (executable check)

Run the bundled linter before declaring a prompt ready. It turns vague wording, conflicting instructions, residual placeholders, broken JSON fences, and mixed system/user blocks into errors rather than opinions.

```bash
python scripts/prompt_lint.py lint prompt.md
python scripts/prompt_lint.py lint prompt.md --json --max-tokens 3000
```

Exit codes: `0` no errors, `1` errors found, `2` bad arguments or unreadable file. Fix every `error`; `warning` (token budget) needs an explicit decision. Rule-to-fix mapping is in §8 of the reference.

## Prompt Examples

### Zero-shot vs. Few-shot

**Zero-shot (baseline):**
```
Classify the sentiment of the following review as Positive, Negative, or Neutral.

Review: {{review}}
Sentiment:
```

**Few-shot (improved reliability):**
```
Classify the sentiment of the following review as Positive, Negative, or Neutral.

Review: "The battery life is incredible, lasts all day."
Sentiment: Positive

Review: "Stopped working after two weeks. Very disappointed."
Sentiment: Negative

Review: "It arrived on time and matches the description."
Sentiment: Neutral

Review: {{review}}
Sentiment:
```

### Before/After Optimization

**Before (vague, inconsistent outputs):**
```
Summarize this document.

{{document}}
```

**After (structured, token-efficient):**
```
Summarize the document below in exactly 3 bullet points. Each bullet must be one sentence and start with an action verb. Do not include opinions or information not present in the document.

Document:
{{document}}

Summary:
```

## Constraints

### MUST DO
- Test prompts with diverse, realistic inputs including edge cases
- Measure performance with quantitative metrics (accuracy, consistency)
- Version prompts and track changes systematically
- Document expected behavior and known limitations
- Use few-shot examples that match target distribution
- Validate structured outputs against schemas
- Consider token costs and latency in design
- Test across model versions before production deployment

### MUST NOT DO
- Deploy prompts without systematic evaluation on test cases
- Use few-shot examples that contradict instructions
- Ignore model-specific capabilities and limitations
- Skip edge case testing (empty inputs, unusual formats)
- Make multiple changes simultaneously when debugging
- Hardcode sensitive data in prompts or examples
- Assume prompts transfer perfectly between models
- Neglect monitoring for prompt degradation in production

## Output Templates

When delivering prompt work, provide:
1. Final prompt with clear sections (role, task, constraints, format)
2. Test cases and evaluation results
3. Usage instructions (temperature, max tokens, model version)
4. Performance metrics and comparison with baselines
5. Known limitations and edge cases

## Coverage Note

`references/prompt-engineering.md` is the single reference for this skill: it covers major prompting techniques (zero-shot, few-shot, CoT, self-consistency, ReAct, tree-of-thoughts), system prompt structure and injection defense, structured output patterns (JSON mode, function calling), evaluation frameworks and regression discipline, optimization and token reduction, context management (attention budgets, lost-in-the-middle, degradation mitigation), and model-specific guidance for GPT-4, Claude, and Gemini families. Consult it before designing for a specific model or pattern.

Maintained by [@jeffallan](https://github.com/jeffallan), Principal Consultant at [Synergetic Solutions](https://synergetic.solutions)

[Documentation](https://jeffallan.github.io/claude-skills/skills/data-ml/prompt-engineer/)
