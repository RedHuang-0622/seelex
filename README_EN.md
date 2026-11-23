# Seelex — Open-Source Coding Agent Harness

Seelex is a **personal agent**: it lives on your own machine, does the work for you, and is managed from a single board. Underneath, it is a local-first coding-agent harness built in Go — it turns LLM providers, tool calling, agentic workflows, context engineering, permission policy and persistence into an observable and recoverable software-engineering agent.

> Status: **Developer Alpha**. The Bubble Tea TUI is the default interface. The Wails/WebView GUI is usable but remains Alpha. Seelex is not advertised as production-ready or as an OS-level sandbox.

**The board is the head, sessions are the body, computer use is the hands.** From one board you see the goal and its acceptance criteria, the evidence written at every checkpoint, what is running right now, who is waiting on whom, which item comes first, and when it is scheduled; the agent itself works inside sessions — each with its own project root, permission tier and approvals, running in parallel; when it has to act, it drives your desktop through computer use, with input injection approved step by step and reviewable afterwards.

It is an agent for **one person**, not a team-collaboration workbench: teamwork (leader + async workers, milestone barriers, one work item = one session + one worktree) is how *you* split a single job across parallel workers, not a shared board that several people compete over.

## What it implements

- streaming ReAct execution with bounded Effort profiles;
- on-demand isolated subagents via `fork_subagents` (job handles, `bg_manage` retrieval, independent
  Session/worktree per subagent) and teamwork for team-level orchestration; the WorkPlan DAG tool family
  is retired, with historical Plan data kept read-only;
- a background job surface shared by `bash_bg` / `read_batch` / `bg_manage` (an acceptance receipt with
  handle + log path, consumer-style fetch, `observe` / `kill` / `done`; serial bash refuses a `timeout`
  above 5 minutes, and a job reaching a terminal state wakes an *idle* session so the model can fetch the
  result; handles name their own table — `bt-` / `bs-` for this surface, `bteam-` for teammate jobs, whose
  management tool is `jobs_manage` — so a cross-table call fails loudly instead of hitting an unrelated
  job), switched off wholesale by `async_exec.enabled: false`;
- parallel subagents with isolated sessions, parent-evidence injection and structured merge-back;
- session-scoped goal stacks with an independent adjudication role (ADVISOR/TechLeader), frame-throttled
  review, a bounded directive mailbox and an append-only governance audit; closure goes through
  `goal_done` (the primary agent acts as TL and closes directly) or `goal_propose_finish` (a proposal into
  the terminal-state gate), and employees/subagents cannot see `goal_done`;
- a TeamSpec agent-team factory (explicit materialize from team-library entries; no built-in team shapes)
  with a prompt-driven leader surface (`goal_plan` / `subagent_dispatch` / `goal_join` / `goal_milestone` /
  `team_retire` / `subagent_context` / `goal_close`): job output lives until the idempotent `goal_close`, the
  single reclamation point, and the roster is capped by `max_teammates` (over-limit dispatches are refused
  rather than queued); plus a four-source work table (plan / tasklist / subagent / todo);
- context-window policy, reversible compaction (compaction-as-DAG), prompt stacks and externalized tool results;
- layered memory: related-memory blocks, history read-back indexed by the compaction stack, and
  user/project `MEMORY.md` indexes, plus project-level module semantics rebuilt by `project_refresh`
  (hash-reused until the sources change); plus **long-term memory** through four tools
  (`memory_write` / `memory_read` / `memory_search` / `memory_delete`) over an append-only ledger —
  project scope at `<project_root>/.seelex/memory/project/`, global scope at the agent data root's
  `memory/global/` — with a deterministic `MEMORY.md` render (no timestamps, sorted by id, so the
  same state always yields the same bytes);
- OpenAI-compatible endpoints, including DeepSeek deployments that satisfy the streaming and
  tool-calling contract (the provider name is a free-form string, but only OpenAI-compatible
  endpoints are exercised);
- P2C account pooling, role-aware routing (agent / subagent / goalplan) and lease-until-EOF
  streaming safety;
- project-scoped tools with roots resolved per session, plus a Linux-style permission model
  (subject × routing group × rwx bits): `root` / `sub` / `emp_ro` / `emp_rw` subjects over `ro` / `rw` /
  `rw_session` / `rw_desktop` / `ctl` / `adm` groups, where a missing bit means the tool is simply not
  routable for that subject (subagents structurally lack `ctl` and `adm`), and human approval covers every `ask`;
- per-session permission tiers for the main agent (`manual` / `edit` / `auto` / `full`): a tier only
  removes `ask` rules, never adds an allow and never touches a dangerous `deny`, so `rm -rf` roots,
  `dd if=* of=*` and `mkfs*` stay hard-blocked in every tier; the `full` short-circuit applies to the
  `root` subject only, so subagents and employees still escalate through the approval panel;
- multimodal input and desktop control sharing one session media partition: screenshots are stored
  content-addressed, referenced from tool results and attached to the next model request once, while
  desktop-changing tools (focus, mouse/keyboard injection) stay approval-gated and are invisible to
  subagents;
- user image/document attachments, with an inline-text fallback for documents;
- declarative plugins, Agent Skills and dynamically scoped MCP servers (including `tool_notes` folded
  into MCP tool descriptions), plus plugin/skill/MCP self-management tools;
- sandboxed `seelex-html` embeds for visual answers: a fenced block renders inside an offline iframe
  (`sandbox="allow-scripts"`, no same-origin, inline CSP, `data:` images only, height clamped to
  120–640px), with a built-in component layer (`article` / `button` / `table` / `.sx-chip`, all
  `:where()`-scoped) and `--sx-*` color tokens that follow the active skin and light/dark mode —
  semantic warning/info colors follow light/dark only, never the brand accent; frame loading shows a
  status line after a 100ms first delay and frame swaps cross-fade, while cross-frame traffic is
  limited to the whitelisted `ask-agent` / `fill-composer` / `copy-text` / `open-source` actions and
  driving the conversation needs `interactive=1` plus a real in-frame gesture;
- scheduled (periodic and one-shot) tasks, web search providers (tavily / bochaai / searxng) and
  worktree-scoped execution;
- JSON v8 session persistence with an append-only order log, project/session isolation, per-module head
  publishing, a media partition and plan/task/goal stack channels (the SQLite, PostgreSQL and Redis enum
  values are retired and fail with explicit guidance; new backends wait for an interface rewrite);
- a shared headless Application Core consumed by the TUI, the desktop GUI, a headless RPC frontend and a
  diagnostic backend console;
- deterministic offline scenarios, cross-platform CI, race/coverage gates and release archive audits.

Seelex builds on the [Seele](https://github.com/RedHuang-0622/Seele) agent runtime. The `backend/engine/assemble/` anti-corruption layer keeps product semantics separate from runtime primitives.

## Quick verification

```bash
git clone https://github.com/RedHuang-0622/seelex.git
cd seelex
go test ./... -count=1 -timeout=120s
go build .
```

These checks do not require a live model account or network access. To run an agent, copy `config/accounts.example.yaml` to the ignored local `config/accounts.yaml` and provide your own endpoint and credentials.

```bash
go run . -frontend tui -permission manual
```

For an OpenAI-compatible DeepSeek endpoint, keep `provider: openai` and configure a compatible model and base URL in the local account file. Never commit that file.

## Architecture

### Layered architecture

```mermaid
flowchart TB
    subgraph L1["Clients (consume Snapshot / Event, submit Actions)"]
        TUI["TUI (Bubble Tea)"]
        GUI["GUI (Wails / WebView)"]
        HL["headless RPC"]
        BE["backend console"]
    end

    subgraph L2["application/ — use-case orchestration + authoritative state"]
        SVC["Service facade"]
        STATE["model · event · approval · contract · prompt"]
    end

    subgraph L3["backend/engine/assemble/ — runtime anti-corruption layer"]
        RT["Runtime assembly and shutdown"]
        TOOLS["tools: Router · RegistryState · PermissionGate"]
        ORCH["plan · node · fork · scheduler · task"]
        CAP["account · mcp · plugin · session · search"]
    end

    CTX["seelexctx/ — Assembler · Compressor · DAG · Memory · Merger"]
    PERSIST["store/ · session/ · workspace/"]
    EXT["backend/engine/plugin · backend/engine/skill · backend/engine/mcp/mcpstack"]
    SEELE["Seele runtime: agent · session · tools · workplan · accountpool · mcp"]

    TUI --> SVC
    GUI --> SVC
    HL --> SVC
    BE --> SVC
    SVC --> STATE
    SVC --> RT
    SVC --> CTX
    SVC --> PERSIST
    RT --> TOOLS
    RT --> ORCH
    RT --> CAP
    CTX --> RT
    EXT --> RT
    TOOLS --> SEELE
    ORCH --> SEELE
    CAP --> SEELE
    PERSIST -.->|history / records| RT
```

### Use cases

```mermaid
flowchart LR
    DEV(("Developer"))
    LEAD(("Team lead"))
    AUTHOR(("Extension author"))

    UC1(["Submit a task, watch streaming execution"])
    UC2(["Approve tools, pick the session permission tier"])
    UC3(["New / switch / fork / resume sessions"])
    UC4(["Inspect subagent nodes and evidence in the Plan panel"])
    UC5(["Register employees and teams, summon a team"])
    UC6(["Set a goal stack judged by the ADVISOR role"])
    UC7(["Audit the frame ledger and tool evidence"])
    UC8(["Install plugins / skills / MCP to switch the capability surface"])
    UC9(["Route model accounts and control cost"])
    UC10(["Let the agent drive the desktop with screen evidence"])

    SYS["Seelex Application Core"]

    DEV --> UC1
    DEV --> UC2
    DEV --> UC3
    DEV --> UC4
    LEAD --> UC2
    LEAD --> UC5
    LEAD --> UC6
    LEAD --> UC7
    AUTHOR --> UC8
    AUTHOR --> UC9
    AUTHOR --> UC10
    UC1 --> SYS
    UC2 --> SYS
    UC3 --> SYS
    UC4 --> SYS
    UC5 --> SYS
    UC6 --> SYS
    UC7 --> SYS
    UC8 --> SYS
    UC9 --> SYS
    UC10 --> SYS
```

### One request, end to end

```mermaid
sequenceDiagram
    autonumber
    participant U as User
    participant F as TUI / GUI
    participant S as application.Service
    participant R as assemble.Runtime
    participant L as Seele ReActLoop
    participant T as tools.Registry + PermissionGate

    U->>F: prompt
    F->>S: Submit
    S->>R: startChat / ChatStreamFor
    R->>L: agent.ChatStream
    L-->>F: streaming tokens (via EventHub projection)
    L->>T: tool_call
    T->>S: Interaction approval request (ask)
    S-->>F: approval dialog
    U->>F: approve
    F->>S: ResolveInteraction
    S->>T: allow and execute
    T-->>L: tool_result (oversized results archived as result_ref)
    L-->>S: turn finished
    S->>S: persist append-only order log
    S-->>F: Snapshot + Event delta
```

```text
TUI / Wails GUI / headless RPC / backend console
       │ Snapshot · Event · Action
application/ — Chat · Task · Plan · Goal/Govern · AgentTeam · Worktable · Session · Workspace
       │
backend/engine/assemble/ — runtime adaptation · tools (incl. computer use) · multimodal · node scope · provider/account routing
       │
Seele runtime — Agent · ReAct · Tool Registry · WorkPlan · Account Pool · MCP

backend/engine/plugin · backend/engine/skill · backend/engine/mcp/mcpstack · seelexctx/ · store/ · session/
```

The important design choice is that frontends do not own the agent state machine. They consume a versioned Snapshot + Event Delta protocol from the same Application Core, which keeps chat, plan, approval and persistence behavior testable without a UI or live model.

## Current limitations

- ProjectScope and permission rules are not an OS, container or VM sandbox.
- There is no git checkpoint/rewind abstraction yet.
- There is no semantic repository index, repo map or IDE extension.
- Multi-agent orchestration is in-process and is not an A2A Protocol implementation. The team speaking
  ring (`TurnScheduler` / `Runtime`: linked-list order, escape bookkeeping, team-work prefix projection)
  was deleted in full on 2026-10-15 (A04): the goal governance seat loop had already retired on
  2026-10-03, and the ring had no producer and no consumer left. Nothing drives "whose turn it is" —
  the leader's `subagent_dispatch` is what makes a role speak. Team closure (`goal_close`) and goal closure
  (`goal_done`) are implemented, but both are in-process, prompt-driven actions rather than
  framework-level seat scheduling.
- The role turn executor (`runRoleRound`) carries the worker jobs dispatched by the leader and the
  ADVISOR review turns of the terminal gate; it assembles a role's tool face and plugins
  (`ToolsPolicy` / `PermissionGroups` / `Plugins`) and is unrelated to the retired Agent Team assembly
  and member-table surfaces.
- Standard SWE-bench or Terminal-Bench results have not been published.
- Real WebView E2E is not yet a release gate.
- Total statement coverage is 58.6% (2026-09-14); the TUI (35.6%) trails the core orchestration packages.
- The background job surface (`bash_bg` / `read_batch` / `bg_manage`) ships enabled, at the cost of
  keeping three tool schemas on the tool face every round; `async_exec.enabled: false` switches the whole
  block off, after which long commands can only run serially with an explicit `timeout`.
- The media partition enforces quotas and reference-based collection, but automatic per-session garbage
  collection is still pending.

For the detailed implementation rationale, configuration and module map, read the [Chinese README](README.md) and [documentation index](docs/README.md).

## Contributing and security

The repository is currently maintained primarily by its original author; external reviews and contributions are welcome. See [CONTRIBUTING.md](CONTRIBUTING.md), [SECURITY.md](SECURITY.md) and [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md).

Licensed under the [MIT License](LICENSE).
