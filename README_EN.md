# Seelex

**A software-engineering agent that runs on your own machine.** Point it at your own model account (any OpenAI-compatible endpoint, DeepSeek included) and let it take a request from "here's the issue" to "here's the diff and the evidence" — in the terminal or on the desktop. Frontend, control board and session host run as separate processes, so a killed process can be taken over instead of losing the run.

Developer Alpha, current release **v0.2.0** (see [CHANGELOG.md](CHANGELOG.md)) · [中文](README.md)

## Highlights

- **Your models, your accounts.** `config/accounts.yaml` holds one account pool per role (`agent` / `subagent` / `goalplan` / `teammate` / `dot`). Any OpenAI-compatible endpoint works; for DeepSeek you only change `base_url`.
- **Broad tool surface, gated at every call.** **102** declared tools (files, shell, search, memory, tasks, schedules, sub-sessions, plugins, MCP, desktop computer use, browser). Every call passes visibility trimming, absolute-path validation and a permission decision first; destructive commands (`rm -rf` on a filesystem root, `mkfs*`, `dd of=/dev/*` and friends) are refused by a closed list rather than by prompt wording.
- **Long runs survive.** Background commands are dispatched non-blocking and return a handle (`bash_bg` / `read_batch` → `bt-*`); results are fetched by handle. `session_spawn` returns a handle immediately instead of blocking the parent. If a session host crashes, a successor takes over and first writes the interrupted turns back as interrupt facts.
- **Context cost stays bounded.** Bytes already sent may only move a pointer or be re-framed wholesale; measured cross-turn prefix reuse goes **80.5% → 98.3%–99.4%** ([measurement record](docs/arch/context-prefix-stability-l1.md)).
- **Size and tests**: **226** Go packages, **2887** Go files, ~**498k** lines of Go (1523 of those files are tests), **5244** Go test functions; on the frontend, **200** test files and **1778** node test cases, all green.

## Quick start

Requires: Go **1.26.1+**, Git, and an OpenAI-compatible Chat Completions endpoint that supports streaming and tool calling.

```bash
git clone https://github.com/RedHuang-0622/seelex.git
cd seelex
cp config/accounts.example.yaml config/accounts.yaml   # fill model / base_url / api_key; the file is git-ignored
go run -tags tui ./infra/tui                            # terminal UI (TUI is the default frontend)
```

Build entry points ([Makefile](Makefile)):

| You want | Command |
|---|---|
| Terminal `seelex` (TUI + split stack), cross-compiled for four platforms | `make build` → `dist/<os>-<arch>/seelex` |
| Windows desktop GUI (dev build, with your local accounts) | `make dev-build-gui` (needs `config/accounts.yaml` first) |
| Windows desktop GUI (publishable, example config only) | `make publish-build-gui` |
| Linux desktop GUI (cgo + GTK3 + WebKit2GTK) | `make build-linux-gui` (Docker by default) |
| Release archives for all platforms + sha256 | `make release` |

Without make, build each artifact from its own composition root:

```bash
go build -tags tui ./infra/tui                        # terminal
go build -tags "gui,desktop,production" ./infra/gui   # desktop GUI
go build ./infra/hub && go build ./infra/sessiond     # control board + session host
```

Frequently used flags (canonical definitions in [internal/startup/flags.go](internal/startup/flags.go)):

| Flag | Default | Meaning |
|---|---|---|
| `-frontend` | `tui` | `tui` / `gui` / `headless` / `backend` / `im` |
| `-permission` | `confirm` | `confirm` / `auto_high` / `plan` / `full`; legacy tiers `manual`/`edit`/`auto`/`full` are still read and mapped |
| `-store` | `.seelex/sessions` | Session persistence root |
| `-plugins` | auto | Plugin roots, comma-separated; when empty it tries `$SEELEX_PLUGINS` → `<exe>/plugins` → `<exe>/../plugins` → `plugins` |
| `-topology` | per frontend (TUI = `split`) | `split`: engine lives in hub + sessiond, the frontend is only a driver; `mono`: engine inside the frontend process |
| `-version` · `-diagnose` | — | Print Version + ProtoVersion; print the driver port inventory |

You can verify changes without a real model:

```bash
go build ./...
go test ./... -count=1 -timeout=120s
node --test gui/frontend/dist/*.test.mjs
```

## What it does

| Capability | What you get |
|---|---|
| Sessions and concurrency | A session binds one project root, one permission tier and one approval queue; five frontends (TUI / desktop GUI / headless / diagnostic console / IM) share a single driver protocol |
| Goals and orchestration | A session-level Goal stack (`goal_*`), domain swarms (`domain_swarm`) and child sessions (`session_spawn` returns a handle at once, `job_send` follows up, `job_close` reclaims) |
| Background jobs | `bash_bg` / `read_batch` dispatch non-blocking; results are consumed by handle (`job_output`), and the terminal state is back-filled to wake the parent. Serial `bash` refuses a `timeout` above 2 minutes |
| Context | Stable prefix + compact frames + result references (`read_tool_result` / `read_compressed_turn` / `search_history`); `compact_context` cashes in at turn boundaries |
| Tools | Read/write/edit files, shell, `grep_search`/`glob`, memory, tasks and todos, schedules, sub-sessions, plugins and skills, MCP (registered cold, loaded on demand), desktop computer use (11 tools), browser (11 tools) |
| Extensions | **11** built-in plugin packages ([plugins/](plugins), shipped with source and release archives), **23** agent profiles ([agents/](agents)), skills as `<skill>/SKILL.md` directories |
| Permissions and sandbox | One declaration table for the whole tool surface (102 tool names across 31 rows, `backend/limit/policy/decls.go`); sandbox tiers `off` / `cwd_gate` (default) / `strict`, where `strict` is fail-closed when capabilities are missing — it returns a structured capability error and refuses that execution instead of degrading to a bare process |
| Storage | Partitioned append-only JSON: message rows appended per shard, module heads published atomically, media addressed by content hash |

## Who it is for

- People willing to hand over a whole repository-level task, but who need the process **inspectable and the result backed by evidence**.
- People with several unrelated tasks in flight who want them to **run in parallel** (one child session per task, the parent never waits).
- People who want to swap models, plugins or permission tiers, or read and change the runtime itself.

Not for: multi-user real-time collaboration workspaces, hosted cloud services, IDE plugins, or pre-v1 repository semantic indexing.

## Measured numbers

| Metric | Value | How it was measured |
|---|---|---|
| Go packages | 226 | `go list ./... \| Measure-Object -Line` |
| Go files / lines | 2887 / 498,355 lines | line count of `*.go` in `go list -f '{{.Dir}}' ./...` dirs (includes 1523 test files / 258,070 lines) |
| Go test functions | 5244 (plus 33 benchmarks) | source-level `^func Test` count in test files |
| Frontend cases | 1778 passing / 200 files | `node --test gui/frontend/dist/*.test.mjs` |
| Tool surface | 102 tool names / 31 declaration rows | `backend/limit/policy/decls.go` |
| Plugins / profiles | 11 / 23 | directory counts under `plugins/` and `agents/` |
| Cross-turn prefix reuse | 80.5% → 98.3%–99.4% | [context-prefix-stability-l1.md](docs/arch/context-prefix-stability-l1.md) |

One further local-benchmark run (Multi-SWE-bench Go `cli/cli`, 15 concurrent tasks, a 20-minute hard deadline each, strictly one autonomous shot per task): 15/15 completed and persisted, hidden-test compile rate 13/15, 0/964 P2P regressions. **Caliber**: self-measured local bench, not an official leaderboard submission; the record lives in chapter 6 of the design thesis (the thesis is not in the repo; locally `docs/thesis/`).

## Documentation

| Topic | Where |
|---|---|
| Engineering archive (mechanisms, state machines, decision log, performance baselines, full quick start) | [docs/arch/engineering-deep-dive.md](docs/arch/engineering-deep-dive.md) |
| Architecture and doc index | [docs/arch/](docs/arch/README.md) · [docs/](docs/README.md) |
| GUI design and protocols | [docs/gui/](docs/gui/README.md) · [gui/README.md](gui/README.md) |
| Product roadmap and decision narrative | [roadmap-2026.md](docs/product/roadmap-2026.md) · [pmstory.md](docs/product/pmstory.md) |
| Plugin and skill contracts | [backend/engine/plugin](backend/engine/plugin/README.md) |
| Module READMEs | [application/](application/README.md) · [store/](store/README.md) · [tui/](tui/README.md) · [gui/](gui/README.md) |
| Change log | [CHANGELOG.md](CHANGELOG.md) |

Module READMEs describe the current implementation; `docs/YYYY-MM-DD-*/` holds dated design notes and development records and does not imply shipped features.

## Project status and license

- **Developer Alpha** (v0.2.0): command-line flags, config fields and the persistence schema may still change; on Windows `seelex_gui.exe` uses the `windowsgui` subsystem (no console stdout), so use `seelex_gui_web.exe -version` or `seelex.exe -version` to check the version.
- **Platforms**: build targets `windows/amd64`, `linux/amd64`, `darwin/amd64`, `darwin/arm64` (see [Makefile](Makefile)); CI runs Linux + Windows (Go 1.26, with `-race` and coverage), see [ci.yml](.github/workflows/ci.yml).
- **Known limits**: the desktop GUI depends on the platform WebView and is Alpha; the default sandbox tier is `cwd_gate`, the `strict` baseline differs across the three platforms, and the remote microVM provider is not implemented; cross-node scheduling and cross-machine handover are not implemented; local deployment requires the host to be online; the IM frontend currently ships a single platform adapter (Telegram, `im/telegram.go`) whose credentials require copying `config/im.example.yaml` to `config/im.yaml` and filling it in (that file is not tracked in git), pointed at via `-frontend im` + `-im-config` or `$SEELEX_IM_CONFIG`, while further platform adapters, public reachability and an authenticated/encrypted public inbound endpoint are still missing.
- **License**: [MIT](LICENSE). Report vulnerabilities through [SECURITY.md](SECURITY.md); see [CONTRIBUTING.md](CONTRIBUTING.md) before contributing.
