# Seelex

Seelex is a personal agent that runs on your own machine, and a runtime for software-engineering agents. It uses your own model account (any OpenAI-compatible endpoint, DeepSeek included), keeps goals, progress and evidence on one board, and drives your desktop through computer use when it has to act — input injection is approved per action by default.

A session binds one project root, one permission tier and one approval queue, and sessions run in parallel. Long tasks are split into milestones and work items; each work item gets its own session and its own git worktree. After a crash a new host can take over, and the interrupted turn is written down as an interrupt fact before the takeover completes.

The design and its measurements are in the thesis *Design and Implementation of a Software-Engineering Agent Runtime Framework Based on Large Language Models* ([docs/thesis](docs/thesis/README.md), Chinese). Mechanism detail, state machines and historical performance baselines are in the [engineering archive](docs/arch/engineering-deep-dive.md).

[![CI](https://img.shields.io/github/actions/workflow/status/RedHuang-0622/seelex/ci.yml?style=flat-square&label=CI&logo=github)](https://github.com/RedHuang-0622/seelex/actions/workflows/ci.yml)
[![Go](https://img.shields.io/badge/Go-1.26.1%2B-00ADD8?style=flat-square&logo=go&logoColor=white)](https://go.dev/)
[![License](https://img.shields.io/badge/License-MIT-2ea44f?style=flat-square)](LICENSE)
[![Platform](https://img.shields.io/badge/Platform-Windows%20%7C%20Linux%20%7C%20macOS-6f42c1?style=flat-square)](https://github.com/RedHuang-0622/seelex/releases)
[![Status](https://img.shields.io/badge/Status-Developer%20Alpha-f59e0b?style=flat-square)](#known-limits)

[中文 README](README.md)

## What a runtime has to handle

Once a model can read and write code, four things still belong to the runtime:

- Tool arguments are not trustworthy. A model may produce an out-of-scope path or a destructive command, and the runtime has to refuse it before execution rather than ask the prompt to behave.
- Long tasks get interrupted. After a closed window, a killed process or a reboot, unfinished turns and background jobs have to resume, and the timeline must not be fabricated.
- Context grows. Re-assembling the prompt every turn keeps invalidating the prefix cache, and a crude truncation splits tool calls from their results.
- Completion has no criterion. When the model declares itself done, there are no acceptance criteria, no evidence and no second reviewer.

## Mechanisms

### Execution boundary

Every tool call passes through tool visibility, argument validation, project path validation, subject and routing-group checks, and session-tier trimming. Path validation resolves the target to an absolute path and walks symlinks segment by segment, so out-of-scope requests are refused before permission is consulted; a `full` tier only skips `ask` rules and never overrides an explicit `deny`.

Isolation is delegated to operating-system primitives: AppContainer or a restricted token with a Job Object on Windows, bubblewrap on Linux, Seatbelt on macOS. A spec declares the tier (`off` / `cwd_gate` / `strict`), network policy, read-write roots and resource limits; when the capability required by `strict` is missing, startup is refused rather than degraded to a bare process. The shipped default is `cwd_gate`.

### Session write ownership and recovery

Frontends, the control board (hub) and session hosts (sessiond) run as separate processes. The board owns indexing, routing, leases and event fan-out; a session host is the sole writer of session transcript and persistence. At most one writer per session, arbitrated by a 30-second lease and a monotonic epoch: lease expiry is the crash criterion, an explicit disconnect releases immediately, a takeover increments the epoch, and writes from a resurrected old host are rejected by the storage layer. Before issuing the registration receipt the board idempotently writes down the unfinished turn of its predecessor as an interrupt fact, so sequence numbers stay continuous across a crash.

Events are the main channel; snapshots serve initial load, session switch, reconnection and end-of-turn reconciliation. A sequence gap first triggers a window replay, and an explicit resync when the gap exceeds the window; slow consumers receive a gap frame instead of silently dropped events. Residency and the session list are separate states: eviction changes execution residency only, never the session list, and idle time alone never triggers eviction.

### Context budget

A turn assembly first subtracts the output reservation and a 12.5% safety margin, then assembles a stable prefix, a recent verbatim window and a tail frame. History outside the window becomes a compaction frame readable back by line range, oversized tool results are archived behind a `result_ref`, and tool calls stay paired with their results.

Already-emitted prefix bytes may only move a pointer or be swapped wholesale; they are never re-rendered in place. Memory and the tool catalogue are chosen once per epoch roll, and later changes only append at the tail. Passive compaction prepares read-only in the background and is redeemed atomically by line range at the next turn boundary, discarded on version drift; a failed compaction only leaves a trace and never rewrites the context or interrupts the session.

### Task orchestration

A long task has a Goal as its aggregate root, with a plan made of milestone barriers and a work-item DAG: milestones serialise by dependency, work items parallelise within a stage over an acyclic graph. Each work item binds its own session and its own git worktree, and dispatch freezes an Agent Profile (system prompt, domain plugins, sandbox budget) with a depth limit of one, so nested dispatch is refused.

The background job surface follows one non-blocking contract: dispatch returns a handle and never blocks, and results are fetched by handle. `bash_bg` / `read_batch` mint `bt-*` handles, and `session_spawn` starts an independent resident child session; both share one set of management verbs — `job_list` / `job_output` / `job_send` / `job_close` (plus `job_kill`) — and a terminal job is backfilled by the `job.finished` event that wakes an idle parent. Serial `bash` refuses a `timeout` above 2 minutes and routes long commands to the background. A finished subagent enters a review phase with its context and worktree preserved; only after acceptance are results merged, downstream items unlocked and resources reclaimed. A rejected item keeps its scene for re-dispatch.

### Completion adjudication

A session-scoped goal stack carries the goal, its acceptance criteria and progress. A completion claim from the execution side is reviewed by an adjudicator in a separate context, and the verdict is fed back as a directive; low-risk approvals may be answered on your behalf, high-risk ones go to a human; the execution side never waits on the adjudicator, and a timeout or rate limit counts as a negative verdict or escalates. Every state change is appended to a ledger. Team jobs close through `goal_close`, the goal through `goal_done`; while a dispatch is still in flight `goal_done` refuses by default, and forced closure requires an explicit `force`.

### Desktop control

computer use exposes 11 tools: screenshot, window enumeration, scrollable-pane discovery, focus, click, move, drag, scroll, type, keys and wait. Screenshots are written content-addressed into the session media partition and attached by reference to the next request, so the same image is sent once.

Gating has four layers: platform support, the `SEELEX_COMPUTER_USE` master switch, per-rule allow/ask/deny in `config/seele.yaml`, and subagent visibility trimming (subagents see read-only observation tools only; mouse/keyboard injection and window focus are invisible to them).

### Extensions and models

Plugin switching runs prepare, validate, atomic commit and publish, rolling back the whole set if any step fails. Skills ship as `<skill>/SKILL.md` directories. MCP servers are registered at cold start and loaded on demand, with tool visibility passed to the runtime as a per-request snapshot. `agents/` provides 23 cross-domain Agent Profiles, and dispatch assembles one to three domain plugins.

Accounts are pooled by role (agent / subagent / goalplan) and a streaming request holds its lease to EOF; plan branches route by a deterministic hash of role and branch ID, and an explicit account binding can pin one.

### Frontends and storage

The TUI (Bubble Tea), the desktop GUI (Wails/WebView), the headless loopback RPC and the diagnostic console share one Application assembly and driver protocol; frontends keep views and input only.

Persistence is JSON v8: partitioned by project and session, message rows appended in fixed-size shards, module heads published atomically once new data is fully written, media addressed by content hash. The SQLite, PostgreSQL and Redis enum values remain only to fail with explicit retirement errors; new backends wait for an interface rewrite.

## Measurements

All three groups come from this repository's own benches; chapter 6 of the thesis carries the raw results and re-run conditions.

### Multi-SWE-bench Go (`cli/cli`), four concurrent blind rounds

Method: a local bench we ran, not a leaderboard submission. 15 issues layered L1–L4, 15 concurrent runs, a 20-minute hard deadline per task, strictly one autonomous shot (no hints, no re-sampling), each task owning its own board, session host, named pipe, storage and worktree, with web search blocked.

| Metric | First round (6 tasks) | After optimisation (15 tasks) |
|---|---:|---:|
| Turn closed and trajectory persisted | 0.0% (0/6) | **100.0% (15/15)** |
| Hidden-test compile rate | 66.7% (4/6) | **86.7% (13/15)** |
| P2P regressions | — | **0 / 964** |
| Average health score | 0.0 | **82.7** |
| Leftover scratch scripts | 5 `.py` files | 0 |

The four rounds did not change the model; they changed runtime behaviour: blocking polling in the job surface was removed, file reads got a size gate, line endings are normalised on match and restored on write, and a draft is flushed atomically when a turn exits early. Official strict binary Pass@1 was 33.3% (40.0% on the 10-task subset), and L4 cross-layer refactors reached 66.7% (2/3).

### Context and latency

| Metric | Early single process | Current split build |
|---|---:|---:|
| Cross-turn prefix reuse | 80.5% | **98.3%–99.4%** |
| Chat latency P50 / P95 | 3.71 s / 13.07 s | **1.84 s / 2.62 s** |
| Tool call P50 / P95 | 4.30 s / 16.31 s | 3.53 s / 4.52 s |
| Serial warm throughput | 0.288 req/s | 0.542 req/s |
| Concurrent 2×2 throughput | 0.269 req/s | 1.068 req/s |

End-to-end TTFT P50 / P95 is 2.61 s / 3.57 s, with a board accept latency median of 0.7 ms. Three hot local paths (multi-session persistence reads, streaming turn projection, plugin and Skill directory loading) were profiled and tuned to 70%–99% lower latency and heap allocation, with no data races under `-race`.

### Scale and tests

226 Go packages, 1,338 non-test source files, 1,481 test files. On a clean checkout (commit `5715c069`), all 189 packages containing tests pass with 56.9% repository-wide statement coverage; the lower-level modules carry more: project and workspace 82.8%, decision surface and ledger 79.9%, plugins and protocol 74.2%, persistence 73.6%, while the terminal UI sits at 46.4%. Development spanned 17 weeks, 8 milestones and 2,208 commits.

## Known limits

- Developer Alpha: CLI, config fields and the persistence schema may still change.
- The TUI is the default entry; the GUI depends on the platform WebView, remains Alpha, and real WebView E2E is not a release gate.
- Coverage is low: 56.9% repository-wide, 46.4% for the terminal UI.
- The default sandbox tier is `cwd_gate`; the `strict` capability baseline differs across the three platforms, and a remote microVM provider is not implemented.
- Execution is local multi-process only; cross-node scheduling and cross-machine takeover are not implemented.
- Orchestration is prompt-driven rather than framework-level seat scheduling: the primary agent's `session_spawn` is what dispatches work (child sessions are managed through the four `job_*` verbs and get an isolated git worktree by default), the parent/child relation is persisted on both sides (`metadata/session_topology.json` and `guide.json`), and depth is limited to two layers.
- No side-by-side A/B against external systems on the same model API has been run.
- Local deployment requires the host machine to be online; public IM gateway adapters are not implemented.
- A single tool output above 8000 characters keeps only a preview in the GUI snapshot; the full content is read back through `result_ref`.
- The background job surface ships enabled, so the job and dispatch tool schemas stay on the tool face every round; `async_exec.enabled: false` switches the whole block off.

For a stable API or unattended production service, review the relevant module READMEs, tests and changelog first.

## Install and run

### Prerequisites

Go 1.26.1+, an OpenAI-compatible Chat Completions endpoint that supports streaming and tool calling, and Git.

`plugins/` ships with the release package and is not in the repository (`/plugins/` in `.gitignore`); the repository keeps only the loader and the contract. After cloning, copy `plugins/` from the release package or installation directory to the repository root to get the full plugin surface. Without it the program starts with zero plugins — the loader reports that no plugin root exists, and tests that read a real plugin root are skipped by a guard. Adopting an external plugin package goes through the plugin-contract review in `docs/arch`.

### Configure accounts

~~~bash
git clone https://github.com/RedHuang-0622/seelex.git
cd seelex
cp config/accounts.example.yaml config/accounts.yaml
~~~

~~~yaml
defaults:
  provider: openai
  max_tokens: 8192
  temperature: 0

roles:
  agent:
    - model: your-model
      base_url: https://your-openai-compatible-endpoint/v1
      api_key: replace-with-your-api-key
  subagent:
    - model: your-subagent-model
      base_url: https://your-openai-compatible-endpoint/v1
      api_key: replace-with-your-api-key
~~~

`config/accounts.yaml` is gitignored. DeepSeek works the same way with `provider: openai` and `base_url: https://api.deepseek.com`. An account file holds credentials and per-account model parameters only; the context window is runtime configuration at `limits.context_window` in `config/seelex.yaml` (ships as 400000, `0` means do not override).

### Artifacts and running

There is no `main` package at the repository root; each artifact builds from its own composition root.

| Artifact | Composition root | Build tags |
|---|---|---|
| `seelex.exe` (TUI frontend + split stack) | `infra/tui` | `-tags tui` |
| `seelex_gui.exe` (desktop GUI) | `infra/gui` | `-tags gui,desktop,production` |
| `seelex-hub.exe` / `seelex-sessiond.exe` | `infra/hub` / `infra/sessiond` | none |

~~~bash
go run -tags tui ./infra/tui
go build -o seelex_tui ./infra/tui && ./seelex_tui
go run -tags "gui,desktop,production" ./infra/gui -frontend gui
~~~

The Linux GUI is a cgo + GTK3 + WebKit2GTK artifact with its own entry, `scripts/build-linux-gui.sh` (Docker, `--native`, `--pack-only`; ABI switched with `--webkit 41`).

Verification without a live model:

~~~bash
go test ./... -count=1 -timeout=120s
go build ./...
gofmt -l . && go vet ./...
go build -tags "gui,desktop,production" ./...
~~~

### Common flags

| Flag | Default | Meaning |
|---|---|---|
| `-frontend` | `tui` | `tui` / `gui` / `headless` / `backend` |
| `-store` | `.seelex/sessions` | Session persistence path |
| `-plugins` | — | Plugin roots, comma-separated. When empty: `$SEELEX_PLUGINS`, `<exe>/plugins`, `<exe>/../plugins`, `plugins`(CWD), first wins per root; starting with no plugin loaded is refused |
| `-permission` | `manual` | Process default tier `manual` / `edit` / `auto` / `full`; switchable per session, `full_access` equals `full` |
| `-version` | — | Print version and exit |

Dangerous commands (`rm -rf` on a root, `dd if=* of=*`, `mkfs*`) stay hard-blocked in every tier; `full` and `auto` belong in explicitly controlled workspaces and never widen the boundary for subagents or employees.

### Icons

| Class | Object | Runtime-replaceable | How |
|---|---|---|---|
| A (link time) | The exe's own icon | No (Windows injects it via `.rc` / `.syso` at link time) | Change the brand source `gui/icons/seelex-logo.png`, run `scripts/make-icon.sh`, rebuild |
| B (runtime) | Tray icons, frontend brand images and themes | Yes | Put `tray.ico` under `<exe>/icons/`, or point `$SEELEX_ICON_DIR` / `gui.Options.IconRoot` at a directory |

Both trays share one resolver in `internal/brandicons`, taking the first usable file from `IconRoot`, `$SEELEX_ICON_DIR`, `<exe>/icons`, `<exe>/../icons` and a built-in fallback. A missing or corrupt file degrades to the built-in icon with one `icon: …` line, and the tray keeps working. Frontend `assets/` and `themes/` are overridden file by file from outside, with embedded files filling the gaps. Full detail in the [engineering archive](docs/arch/engineering-deep-dive.md) and [gui/README.md](gui/README.md).

## Contributing

### Reporting problems

Bring reproduction steps, `-version` output, the frontend you used (TUI / GUI) and the relevant session trace or log excerpt. Do not open a public issue for a security vulnerability; follow [SECURITY.md](SECURITY.md).

### Contributing extensions

A plugin declares tool include/exclude, a system prompt, Skills and optional MCP servers in `plugin.md`; a Skill is a `<skill>/SKILL.md` directory; an Agent Profile decides what a role is equipped with at dispatch. `plugins/` already contains the `default` and `hardware` samples. External plugin packages enter through the plugin-contract review in `docs/arch`, not `git add -f`.

### Sending a pull request

Read [CONTRIBUTING.md](CONTRIBUTING.md), [AGENTS.md](AGENTS.md) and the target module README first. Constraints before merge:

- frontends consume Application DTO/Event only and never copy a business state machine;
- new tools must pass ProjectScope, permission and visibility boundaries;
- upstream capabilities are adapted through `backend/engine/assemble/`, host ports connect through `internal/host`;
- behaviour changes update tests and module docs (module READMEs open with their niche; Mermaid diagrams are structurally gated);
- never commit account files, API keys, DSNs, tokens or absolute local paths.

Three-platform CI (Windows / Linux / macOS, with `-race` on Linux) and the release audit cover the rest.

### Reproducing and comparing

Benchmark conclusions are open to re-checking on the same protocol: same model API, same task set, same strict One-Shot rules, same 20-minute deadline. Chapter 6 of the thesis documents four configurations and their raw results. A methodology correction is more useful than an agreement.

### Out of scope

- Multi-person real-time collaboration workbenches. Goal-level planning and subagents are how one person splits a job in parallel.
- Hosted cloud service. Apart from model calls, execution stays on your machine.
- IDE extensions and in-house models.
- A semantic repository index before v1.

### How we handle conclusions

- Numbers state their methodology and keep their raw data; a conclusion that does not reproduce is reported as such.
- Known problems and residual defects follow the result instead of being left out.
- Automated commits are not counted as external contribution.
- Capability changes must update the module READMEs and gates.

## Documentation

| Topic | Where |
|---|---|
| Thesis (design rationale, mechanisms, measurements) | [docs/thesis](docs/thesis/README.md) (Chinese) |
| Engineering archive (former README: topology, state machines, decision list, historical baselines) | [docs/arch/engineering-deep-dive.md](docs/arch/engineering-deep-dive.md) |
| Architecture and docs index | [docs/arch](docs/arch/README.md) · [docs](docs/README.md) |
| Product planning and decision narrative | [docs/product](docs/product/roadmap-2026.md) · [pmstory](docs/product/pmstory.md) |
| GUI design and protocol | [docs/gui](docs/gui/README.md) |
| Plugins and Skills | [plugins/README.md](plugins/README.md) · [backend/engine/plugin](backend/engine/plugin/README.md) |
| Module READMEs | [application/](application/README.md) · [backend/](backend/engine/assemble/README.md) · [store/](store/README.md) · [tui/](tui/README.md) · [gui/](gui/README.md) |
| Changelog | [CHANGELOG.md](CHANGELOG.md) |

Module READMEs describe the current implementation; files under `docs/YYYY-MM-DD-topic/` are work packages and research logs, not proof that a feature is complete.

## License

[MIT](LICENSE)
