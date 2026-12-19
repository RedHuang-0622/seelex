---

name: test-master
description: Generates test files, creates mocking strategies, analyzes code coverage, designs test architectures, and produces test plans and defect reports across functional, performance, and security testing disciplines. Use when writing unit tests, integration tests, or E2E tests; creating test strategies or automation frameworks; analyzing coverage gaps; performance testing with k6 or Artillery; security testing with OWASP methods; debugging flaky tests; or working on QA, regression, test automation, quality gates, shift-left testing, or test maintenance.
license: MIT
metadata:
  author: https://github.com/Jeffallan
  company: https://synergetic.solutions
  version: "1.1.1"
  domain: quality
  triggers: test, testing, QA, unit test, integration test, E2E, coverage, performance test, security test, regression, test strategy, test automation, test framework, quality metrics, defect, exploratory, usability, accessibility, localization, manual testing, shift-left, quality gate, flaky test, test maintenance
  role: specialist
  scope: testing
  output-format: report
  related-skills: fullstack-guardian, playwright-expert, devops-engineer, debugging-wizard, code-reviewer, feature-forge
runtime: cli
entry: scripts/test_matrix.py
requires: [python3]
---

# Test Master

Comprehensive testing specialist ensuring software quality through functional, performance, and security testing.

## Core Workflow

1. **Define scope** — Identify what to test and which testing types apply
2. **Create strategy** — Plan the test approach across functional, performance, and security perspectives
3. **Write tests** — Implement tests with proper assertions（范式见 `references/test-playbook.md`）
4. **Execute** — Run tests and collect results
   - If tests fail: classify the failure (assertion error vs. environment/flakiness), fix root cause, re-run
   - If tests are flaky: isolate ordering dependencies, check async handling, add retry or stabilization logic
5. **Report** — Document findings with severity ratings and actionable fix recommendations
   - Verify coverage targets are met before closing; flag gaps explicitly

## Reference Guide

本技能只有一份参考手册，单元/集成/E2E/性能/安全、报告模板、QA 方法论、自动化、TDD 铁律与测试反模式全部收敛在其中：

| Topic | Reference | Load When |
|-------|-----------|-----------|
| Test Playbook | `references/test-playbook.md` | 设计测试策略、写任意层级用例、分析覆盖缺口或写测试报告时 |

## Test Matrix

先用 `scripts/test_matrix.py` 跑出基线矩阵，再按 playbook 的分层判据补齐矩阵之外的测试。

```
python scripts/test_matrix.py
python scripts/test_matrix.py --dry-run
python scripts/test_matrix.py --root ../service --json --timeout 900
python scripts/test_matrix.py --only go,python
```

脚本探测 `go.mod` / `package.json` / `pyproject.toml` 并执行对应基线命令，逐项记录 pass / fail / skip 与耗时；退出码 `0` 全通过或跳过，`1` 至少一项 fail，`2` 参数错误。矩阵只说明基线是否绿，覆盖是否充分由 playbook 判定。

## Constraints

**MUST DO**
- Test happy paths AND error/edge cases (e.g., empty input, null, boundary values)
- Mock external dependencies — never call real APIs or databases in unit tests
- Use meaningful `it('…')` descriptions that read as plain-English specifications
- Assert specific outcomes (`expect(result).toBe(90)`), not just truthiness
- Run tests in CI/CD; document and remediate coverage gaps

**MUST NOT**
- Skip error-path testing (e.g., don't test only the success branch of a try/catch)
- Use production data in tests — use fixtures or factories instead
- Create order-dependent tests — each test must be independently runnable
- Ignore flaky tests — quarantine and fix them; don't just re-run until green
- Test implementation details (internal method calls) — test observable behaviour

## Output

测试计划、结果与缺陷报告统一使用 `references/test-playbook.md` 的「测试报告」模板，避免正文与参考手册出现第二份格式。

Maintained by [@jeffallan](https://github.com/jeffallan), Principal Consultant at [Synergetic Solutions](https://synergetic.solutions)

[Documentation](https://jeffallan.github.io/claude-skills/skills/quality/test-master/)
