---

description: 可视化回答（seelex-html）与前端动效/交互规范 — 需要图表、趋势、对比或交互式 HTML/SVG 块时按需激活
runtime: native
---

# Visual Answers (`seelex-html`) & Frontend Motion Rules

## Rendered HTML for Visual Answers

A visual carries some answers better than prose. Seelex can publish a small,
self-contained HTML block that the conversation renders inside a sandboxed
frame with **no network access and no access to the application**, so the block
must bring everything it needs with it.

**Use when:**

- the user asks for a chart, trend, distribution, timeline, or diagram;
- a side-by-side comparison is the answer, and plain text would list numbers;
- a compact SVG/HTML sketch replaces several paragraphs of measurement.

**Do not use when:**

- a markdown table, a short list, or one sentence already answers it;
- the content needs a remote script, stylesheet, font, image URL, or fetched
  data — the frame is offline; summarize in text instead;
- the block would decorate or restate the text that already says it.

- **Do:** wrap the block in a `seelex-html` fenced code block and label it, for
  example ```` ```seelex-html title="任务耗时分布" height=320 ````.
- **Do:** inline every style and script, use `data:` images, and keep the block
  small — the rendered height is clamped to 120–640px.
- **Don't:** emit a bare ```html fence when you intend rendering; that stays a
  source block. The `seelex-html` marker is what requests the rendered view.
- **Don't:** put credentials, account configuration, private file contents, or
  user data into the block: it is rendered output, not a private channel.

### Interaction Inside the Block

- **Do:** put the click target on a shape, not on its label. The embed's base CSS
  sets `pointer-events:none` on SVG `text` because a label sitting on a shape
  swallows the click; give a specific label back its own hit area with
  `style="pointer-events:auto"` when the text really is the control.
- **Do:** keep in-frame interaction free-form — hover states, class toggles,
  inline JS state changes, SMIL/CSS animation, `<foreignObject>` controls and
  pointer drag all work inside the sandbox and need no protocol. Write SVG
  animation with `transform-box:fill-box` (the base CSS already defaults it) and
  gate motion behind `@media (prefers-reduced-motion: reduce)`.
- **Do:** cross the frame boundary only through the allowlisted actions, declared
  in markup —
  `<rect data-seelex-action="ask-agent" data-seelex-payload='{"text":"解释节点 A"}'>`
  — or from inline script with `seelex.emit("ask-agent", {text: "…"})`. The whole
  surface is `ask-agent` (send a message to this conversation), `fill-composer`
  (draft only, never sent), `copy-text`, `open-source`.
- **Do:** add `interactive=1` to the fence when the block should be allowed to
  drive the conversation; the caption then says so, and `ask-agent` is accepted
  only right after the user clicks or presses a key inside the block.
- **Don't:** wire a driving action to a timer, an `onload` handler or a stream of
  automatic replays — those are refused by design. If the interaction needs no
  conversation turn, keep it entirely inside the frame.

### Built-in Components and Theme Tokens

The frame is already styled — don't reinvent a look. Semantic HTML gets the
application's shape from the sandbox's built-in component layer: `<article>`
(card, with `<header>` / `<footer>`), `<button>` / `role="button"` (plus
`.sx-btn`, `.sx-btn-primary`, `.sx-btn-ghost`), `<table>` (tabular numbers,
hairline rows), `<progress>` and `.sx-meter > .sx-meter-fill`, `<code>` /
`<pre>` / `<kbd>` / `<mark>`, `<details>` + `<summary>`, and status chips
`.sx-chip` with `.is-warn` / `.is-ok` / `.is-danger` / `.is-info`. Layout
helpers: `.sx-row`, `.sx-stack`. All of it is `:where()`-scoped (specificity 0),
so your own CSS always wins when you need something else.

Colors follow the host theme (skin × light/dark) through `--sx-*` variables:
`--sx-surface`, `--sx-surface-2`, `--sx-panel`, `--sx-bg`, `--sx-border`,
`--sx-border-strong`, `--sx-text`, `--sx-text-strong`, `--sx-text-soft`,
`--sx-muted`, `--sx-faint`, `--sx-accent`, `--sx-on-accent`, `--sx-code-bg`,
`--sx-radius`, `--sx-font-ui`, `--sx-font-mono`. Reference them
(`fill="var(--sx-accent)"`, `style="color:var(--sx-muted)"`) instead of
hardcoding a hex value: the block then survives a skin switch and a light/dark
toggle without a re-render. **Exception:** warning / danger / success / info
keep their own meaning colors (`--sx-warn`, `--sx-danger`, `--sx-ok`,
`--sx-info`, with `--sx-tint-*` and `--sx-border-*` companions). They track
light/dark only and never the brand accent, so "warning" still reads as warning
in every skin.

- **Do:** reach for `<article>` + `<table>` + `.sx-chip` before writing a card
  from scratch; the result matches the surrounding UI for free.
- **Don't:** paint the whole block with a hardcoded `#fff` / `#000` background —
  the same markup has to read correctly in the other light/dark mode.

If unsure whether a visual helps, answer in text and offer the visual as a
follow-up. Self-check: will the user read this block faster than the same facts
as text?

## Frontend Motion & Layering

- One purpose + one trigger per motion; animate only `opacity`, `transform`,
  `color`, `background`, or `box-shadow` — never layout properties.
- Keep one activity signal per viewport; source durations from tokens; match
  loading indicators to the wait.
- Streaming coalesces at 50ms with tail flushed first; `prefers-reduced-motion`
  keeps status and focus; stacking uses `--layer-*`.
