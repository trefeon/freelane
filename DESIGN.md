# DESIGN.md — dashboard UI/UX standard (enforceable)

Source of truth is `frontend/src/app.css`; this file states the rules.
`MUST` / `MUST NOT` are gates for review. Items marked `SPEC` are documented
and queued — implement only where zero-risk single-line, else document only.

Scope note (2026-10-16; updated 2026-12-26): the gateway serves keyless
lanes only — the pooled-era surfaces (accounts/tokens, maturity/allowances,
plans and entitlements, session spawner, batch test, ads, credit quota bars)
were removed by the dashboard slice. The surviving views are overview,
models, activity (logs, metrics, traces), settings, and playground; retired
page ids redirect via `frontend/src/lib/nav.js`. Treat `SPEC` pointers into
removed components as historical: new UI work targets those surviving
surfaces and MUST NOT copy pool-era shapes into them.

Theme law: monochrome grayscale, Vercel-like — near-black surfaces + white
text on dark, white surfaces + near-black text on light; 1px gray hairline
borders, radius 3px buttons / 4px cards, Geist + JetBrains Mono, generous
whitespace, no gradients/glow, no shadows beyond the focus ring and the
`.led-critical` halo. No chromatic accent: the accent role is the foreground
color itself (white on dark, near-black on light). Only strictly semantic
states keep color — desaturated success/warning/error/info (error red is the
one vivid exception, still muted).

## Theme

Monochrome grayscale ("Vercel-like"): flat near-black surfaces with white
text on dark (default), white surfaces with near-black text on light
(`prefers-color-scheme: light`). Hairline 1px gray borders, high-contrast
type, subtle hover states, generous whitespace. No chromatic accent — the
accent role is white on dark / near-black on light, so primary buttons and
links read as foreground, not brand color. No gradients, no glow, no shadows
beyond the focus ring and the `.led-critical` halo. Only strictly semantic
states keep a hue (desaturated success/warning/error/info; error red is the
one red allowed).

## Tokens (`:root` in `app.css`; the light scheme overrides the same names
under `@media (prefers-color-scheme: light)`)

| Role    | Token(s)                                            | Dark value(s)                          | Light value(s)                    |
|---------|-----------------------------------------------------|----------------------------------------|-----------------------------------|
| bg      | `--fp-bg`                                           | `#000000`                              | `#ffffff`                         |
| surface | `--fp-surface` / `--fp-surface-2` / `--fp-inset`    | `#0a0a0a` / `#111111` / `#050505`      | `#fafafa` / `#f2f2f2` / `#f7f7f7` |
| input   | `--fp-input-bg`                                     | `#0a0a0a`                              | `#ffffff`                         |
| border  | `--fp-border` / `--fp-border-bright`                | `#262626` / `#404040`                  | `#e5e5e5` / `#d4d4d4`             |
| text    | `--fp-text` / `--fp-muted` / `--fp-dim`             | `#ededed` / `#a1a1a1` / `#737373`      | `#171717` / `#525252` / `#737373` |
| accent  | `--fp-accent` / `--fp-accent-hover` / `--fp-accent-dim` | `#ffffff` / `#d4d4d4` / `rgba(255,255,255,.1)` | `#171717` / `#000000` / `rgba(23,23,23,.06)` |
| accent-fg | `--fp-accent-fg` (text ON the accent fill)        | `#000000`                              | `#ffffff`                         |
| state   | `--fp-success` / `--fp-warning` / `--fp-error` / `--fp-info` | `#6fbf8b` / `#d8a657` / `#f87171` / `#a3b8cc` | `#1a7f37` / `#9a6700` / `#cf222e` / `#475569` |
| state-deep | `--fp-error-deep`                                | `#450a0a`                              | `#450a0a`                         |
| radius  | `--fp-radius-sm` / `--fp-radius`                    | `3px` / `4px`                          | same                              |
| motion  | `--fp-ease` / `--fp-duration` / `--fp-duration-lg`  | `cubic-bezier(.23,1,.32,1)` / `150ms` / `250ms` | same                   |
| focus   | `--fp-ring`                                         | `0 0 0 2px bg, 0 0 0 4px accent`       | same                              |
| shadow  | `--shadow-soft` (declared, unused)                  | `0 4px 20px -2px rgba(0,0,0,.35)`      | same                              |
| btn-h   | `--fp-btn-h-sm` / `--fp-btn-h-md` / `--fp-btn-h-lg`  | `32px` / `40px` / `48px`               | same                              |
| btn-pad | `--fp-btn-pad-sm` / `--fp-btn-pad-md` / `--fp-btn-pad-lg` | `6px 10px` / `10px 16px` / `12px 20px` | same                        |

Every component color goes through these tokens (`var(--fp-*)`, never a raw
hex and never a chromatic Tailwind scale class). The two intentional
non-token colors left in the SPA are modal/drawer scrims
(`bg-black/60`, `bg-black/75`) — an overlay dim works identically in both
schemes. Reported stragglers are defects, not style.

## Type

- Sans: Geist (`400/500/600/700`). Mono: JetBrains Mono (`400/500/600`).
- Numeric data is always mono + tabular (`.fp-num`, `.tabular-nums`).
- Prose/labels are sans; values, ids, timestamps, key material are mono
  (`.fp-mono`, `.fp-num`). Text entry that is key material MUST carry mono
  (reference: `ApiKeysEditor` rows, the Login token field, the Playground
  prompt — all `fp-input fp-mono`).

## Buttons (enforceable)

### Scale

`min-height` is a floor, never a fixed height. Base `.fp-btn` IS md.

| Size | Class | min-height | Padding | Font | Gap | Radius | Allowed surfaces |
|------|-------|-----------|---------|------|-----|--------|------------------|
| sm | `.fp-btn-sm` | 32px (`--fp-btn-h-sm`) | 6px 10px | 12px/500 | 5px | `3px` | dense tables, toolbars ONLY, keep ≥4px inter-target gaps |
| md (default) | `.fp-btn` | 40px (`--fp-btn-h-md`) | 10px 16px | 13px/500 | 6px | `3px` | everywhere (default workhorse) |
| lg | `.fp-btn-lg` | 48px (`--fp-btn-h-lg`) | 12px 20px | 14px/600 | 8px | `3px` | login / empty-state / hero CTA, max one per view |

Icon-only: square per size — 32 / 40 / 48px (`min-width` tracks the size
token via `.fp-copy-icon` + size class). Icon-only MUST have an action
`aria-label` (e.g. `aria-label="Copy"`), never a caption. Raw-`<button>`
exception: icon-only chrome that is NOT an action (Modal close/eye `p-1`,
Sidebar hamburger, Toaster 32px dismiss, console Trace chips) MUST keep
≥24px floor + `aria-label`; anything that performs an action MUST be
`Button.svelte`.

Touch uplift (`@media (pointer: coarse)`, in `app.css`):
`.fp-btn` → 44px, `.fp-btn-sm` → 36px, icon-only squares 44/36px.
Touch MUST never go below 36px.

### Button.svelte API

| Prop | Values (default) | Emitted class |
|------|------------------|---------------|
| `variant` | `primary\|secondary\|ghost\|danger` (`secondary`) | `fp-btn fp-btn-{variant}` |
| `size` | `sm\|md\|lg` (`md`) | `fp-btn-sm` / _(none)_ / `fp-btn-lg` |
| `loading` | `boolean` (`false`) | keeps label + `<Spinner size="sm">` + `aria-busy` |
| `disabled` / `type` / `class` | passthrough | `disabled={disabled \|\| loading}`, `{...rest}` untouched |

Geometry MUST NEVER come from Tailwind: any `h-` / `min-h-` / `p-` /
`text-` class on a `Button.svelte` call site is a defect — delete it, the
`fp-*` class already owns the geometry.

### Hierarchy (one primary per view)

- `primary` — the single intent of the view. DO: Login submit, the
  Playground Run button, empty-state CTA
  (`<Button variant="primary" size="lg">Sign in</Button>`). DON'T: two
  primaries side by side — the Monochrome rework cut every surviving view
  to one primary each.
- `secondary` — default workhorse for all routine actions.
  (`<Button variant="secondary">Refresh</Button>`).
- `ghost` — tertiary / chrome only: dismiss, cancel, toolbar toggles.
  (`<Button variant="ghost">Cancel</Button>`).
- `danger` — destructive confirm ONLY, behind a confirm step, outline style
  (`fp-btn-danger`: transparent fill, error border). DON'T ship raw
  `bg-red-600`/`bg-amber-600` fills — `ConfirmModal.svelte:118-122` MUST
  convert to `Button.svelte` md + `danger`.

### Density

- `sm` is legal ONLY in dense tables and toolbars with ≥4px inter-target
  gaps. Reference: the `LiveConsole` toolbar cluster and `Activity`'s
  Refresh-all switch (`sm`); coarse uplift carries them to 36px on touch.
- `sm` is ILLEGAL for form submits, modal footers, login, empty states.
  (`ConfirmModal` footers are md.)
- `lg` is ILLEGAL anywhere except login / empty-state / hero CTA, max one
  per view.

### Geometry ban

Buttons are sized by `fp-*` classes + `--fp-btn-*` tokens ONLY. Tailwind
geometry utilities (`h-*`, `min-h-*`, `p-*`, `text-*`) on any button,
link-styled-as-button, or radio/reset acting as a button are defects.
Class-only `fp-btn` sites (no `Button.svelte`) MUST convert to
`Button.svelte` or an `<a>`-styled equivalent minus geometry overrides.
Verified clean for the surviving views as of the lane-era monochrome rework
(re-check with the migration greps below); the Login/`ConfirmModal` footers
are the only `lg`/md-only surfaces.

### Contrast + focus contract

- Text contrast ≥ 4.5:1, large text / UI chrome ≥ 3:1 (sole authority:
  `better-accessibility` skill).
- Visible focus always: global `:focus-visible` 2px accent outline + 2px
  offset; never remove it. `--fp-ring` is the only shadow in active use:
  `--shadow-soft` is declared in `app.css` (token block) but referenced
  nowhere; the Toaster's `shadow-lg` was removed with the monochrome rework.
- Forced-colors fallback (`@media (forced-colors: active)` in `app.css`):
  buttons drop token fills for `ButtonFace`/`ButtonText`, disabled maps to
  `GrayText`, focus ring becomes 3px `Highlight`. Any new focus treatment
  MUST add its forced-colors line in the same block.

### Motion / hover / touch

- Button `:hover` styles live ONLY inside `@media (hover: hover)` — touch
  devices MUST never see sticky hover fills.
- `:active` `translateY(1px)` is killed under
  `prefers-reduced-motion: reduce` (rule in `app.css`); the global
  reduced-motion kill (durations → 0.01ms) covers the rest.
- No shadows, gradients, or glow on buttons — ever.

### Migration checklist (grep-verifiable, run from repo root)

- [ ] `min-height: 44px` in `app.css` hits ONLY the coarse-uplift block:
  `grep -n "min-height: 44px" frontend/src/app.css`
- [ ] `.fp-btn-lg` exists in `app.css` AND `Button.svelte` accepts `lg`:
  `grep -rn "fp-btn-lg" frontend/src/app.css frontend/src/lib/components/Button.svelte`
- [ ] No Tailwind geometry on buttons: `grep -rEn "!h-[78]|min-h-\[44px\]" frontend/src/lib frontend/src/pages` → hits ONLY the documented mobile touch-target uplift, zero elsewhere
- [ ] No raw destructive fills: `grep -rn "bg-red-600|bg-amber-600" frontend/src` → 0 hits (→ `fp-btn-danger`)
- [ ] One primary per view: `grep -rn 'variant="primary"' frontend/src/lib frontend/src/pages` — every file with 2+ hits MUST cut to one
- [ ] No chromatic scale classes or raw hex in markup: `grep -rEn "emerald-|sky-|amber-|zinc-|#[0-9a-fA-F]{6}" frontend/src/lib frontend/src/pages` → 0 hits (the only non-token colors are the `bg-black/60`–`/75` modal/drawer scrims and the `app.css` token definitions)

## Other families (laws — verified against the surviving lane-era views)

### Cards

- One Card grammar: `Card.svelte` (`fp-card` section, radius 4px, defined
  edge, no shadow) with `header` / body / `footer` slots. New panels MUST
  use `Card.svelte`, not hand-rolled bordered divs.
- SPEC: no `@theme` aliases — `app.css` defines `--color-surface` /
  `--color-border-subtle` / `--color-text-muted` / `--color-primary` as
  Tailwind aliases over `fp-*` tokens; `HiddenKeysCard.svelte` still consumes
  them (`bg-surface border-border-subtle`, `bg-primary/10 text-primary`).
  New code MUST use `bg-[var(--fp-*)]` / `border-[var(--fp-*)]` directly;
  excise aliases + those call sites when a lane owns the file.
- SPEC: no redundant `bg-[var(--fp-surface)]` + `border-[var(--fp-border)]`
  pairs on elements already inside `fp-card` (e.g. `Modal.svelte` dialog
  card re-declares both) — inherit the card, add only what changes.

### Inputs

- `fp-input` on text/password/textarea controls; `fp-select` on ALL
  `<select>`. SPEC: the `fp-input`-classed selects in `LiveConsole.svelte`
  (level/msg/window selects) and `LogLevelSettings.svelte` MUST migrate to
  `fp-select`; `GatewaySettings.svelte` (HTTP_READ_TIMEOUT read-only display)
  carries no select. Reference shape: `AdvancedSettings.svelte` (kind=select
  branch renders `fp-select` with no utility redundancies).
- Password fields MUST carry `fp-input` (verified: `Login.svelte`,
  `ChangePasswordModal.svelte`, `AccessSecurityCard.svelte`).
- Invalid state: `.fp-input[aria-invalid]` border rule is live in `app.css`;
  `Field.svelte` sets/clears `aria-invalid` — no call-site change needed.
- `.fp-select option` reads `--fp-surface`/`--fp-text` tokens (`app.css`) —
  never re-declare option colors inline.

### Tables

- Data tables MUST be `.fp-table` (hairline rows, left text, right `.num`
  mono numbers, `tr:last-child` no bottom border, mobile tightening in
  `app.css`). Reference: `MetricsPanel.svelte` (incl. `sr-only` captions),
  `ModelsPanel.svelte`, `Overview.svelte` (lane table), `TeamUsagePanel`,
  `TracesPanel`.
- SPEC: arbitrary cell overrides (`TracesPanel.svelte`
  `[&_td:not([colspan])]:!px-2` on the fixed-layout trace table) are
  tolerated per-table density, MUST NOT leak into the shared `.fp-table`
  rule.
- Tables MUST NEVER produce a horizontal scrollbar at any supported width (390-1440 CSS px): every `table` and the page itself MUST satisfy `scrollWidth - clientWidth <= 1`. When cell content would stretch a column past its budget, the content stacks INSIDE the cell into a two-line composition (primary line, secondary line — `flex-col`, `truncate` + `title` on the truncating line, `min-w-0` on every flex item) instead of widening the table. `overflow-x-auto` wrappers stay as fail-safes: the rule governs behaviour (no scrollbar appears at supported widths), not the class.
- Catalog reference for the same rule: `ModelsPanel.svelte` / `Overview.svelte` (the table renders only at lg+; narrower widths use the stacked card list).

### Modals

- Single icon-badge size: badge `p-2.5` + Lucide `size={20}`
  (`ConfirmModal.svelte`); modal icons are Lucide, never emoji.
- `ConfirmModal` badge and footer tones read `fp-*` state tokens (the
  monochrome rework replaced the raw `bg-red-500/15` / `bg-amber-500/15`
  fills); destructive confirms use `Button.svelte` md + `danger`.
- Loading in modals uses `Spinner` (the `Button.svelte` pattern), never
  emoji or text-only. Focus trap + restore + Escape live in `Modal.svelte`;
  backdrop close button is the `Modal.svelte` full-surface button.

### Badges

- Badges read `fp-*` state tokens (`--fp-success`, `--fp-warning`,
  `--fp-error`, `--fp-info`, `--fp-muted`/`--fp-dim`) — never a raw hex and
  never a chromatic Tailwind scale. The 2026-10-16 monochrome rework swept
  every pool-era `zinc-*`/`green-*`/`amber-*`/`red-*` / `emerald-*` class
  (LiveConsole outcome colors and chips, TracesPanel highlight/status,
  ConfirmModal tone badge); the semantic hues themselves are desaturated
  token values now, so a re-added scale class is a defect.
- Single chip size: `10px` semibold uppercase tracking-wider, `px-1.5/2
  py-0.5`, `fp-radius-sm` border (reference: the ModelsPanel / Overview
  lane-catalog chips).
- `led-pulse` (2s) is live-status ONLY — never on idle/static badges
  (`StatusBadge` `pulse` prop: the LiveConsole header LED is the reference).

### Toggles

- Pill exception is blessed: `ToggleSwitch.svelte:61,75` (`w-11 h-6`
  rounded-full track + sliding thumb) is the ONLY rounded-full control;
  everything else stays 3px radius.
- `role="switch"` + explicit `aria-checked` contract holds
  (`ToggleSwitch.svelte:64-68`); native checkbox gives keyboard + label-click
  free — keep it.
- 24px floors: `SegmentedControl.svelte:28-32` sizeClasses (`xs` 24px / `sm`
  28px / `md` 34px); toggle-family controls MUST NOT go below 24px.
- SPEC: `SegmentedControl` uses per-option `aria-pressed`
  (`SegmentedControl.svelte:50`, same pattern `DurationPicker.svelte:25`) —
  add roving `tabindex` (active `0`, rest `-1`) + arrow-key move when a lane
  owns the file; behavior otherwise unchanged.

### Feedback

- `Alert.svelte` is the inline pattern (icon + 2px tinted left border + tone
  fill): tones `info|success|warning|error`, icons `Info|CheckCircle2|
  AlertTriangle|AlertCircle` (`Alert.svelte:2-30`) — error icon tone already
  correct, no change. Toasts (`stores/toast.js:7-10`: max 4 visible,
  10s auto-dismiss for every tone — only an explicit `sticky: true` opts out)
  mirror ONLY action receipts; contextual states (session-expired,
  default-password, DB-overlay degraded) stay inline as `<Alert>`.
- `Toaster.svelte` carries the hairline `border-[var(--fp-border)]` and no
  shadow (the queued `shadow-lg` removal landed with the monochrome rework):
  the theme allows no shadow beyond the focus ring and the `.led-critical`
  halo.

### Layout

- Row edge padding belongs to `:first-child` / `:last-child`, never to
  every row: reference `.fp-table tbody tr:last-child td { border-bottom:
  none }` (`app.css`) — the same principle governs settings rows and log
  lists (`LiveConsole.svelte:1315` `divide-[var(--fp-border)]` stays the
  divider mechanism).
- Stable anchors: `id="setting-{entry.key}"` cross-page jump targets
  (`AdvancedSettings.svelte`) with `scroll-mt-24`; `SettingsRow
  first={isFirst}` owns edge spacing.
- Counter/id hygiene: literal `id="…"` MUST be unique across simultaneously
  mounted components — verified clean (`log-level`/`log-msg`/
  `logs-page-size` `LiveConsole.svelte`; `token` `Login.svelte`;
  `settings-search` `Settings.svelte`; `pg-model`/`pg-prompt`/`pg-models`
  `Playground.svelte`). Never copy a literal `id` into a second component;
  per-row controls MUST use `Field` auto-ids or suffixed ids.

## Rules

1. Add new UI with existing `fp-*` classes; new tokens need a companion `app.css` change.
2. Buttons differ by rank (primary/secondary/ghost/danger), not hue.
3. Numbers right-aligned, mono, tabular. Status is an LED dot + label, never color alone.
4. Visible focus ring on everything (`:focus-visible`); never remove it.
5. Respect `prefers-reduced-motion`.
6. Button geometry is `fp-*` + `--fp-btn-*` tokens only — Tailwind sizing utilities on a button are defects.
7. One `primary` per view; `danger` only behind a confirm step.
8. New colors MUST be `fp-*` tokens — no `emerald-`/`zinc-`/`red-`/`amber-` scales, no raw hex in markup. (Verify with the migration greps above; the surviving set is clean as of the 2026-10-16 monochrome rework.)
9. Tables MUST be `.fp-table`; selects MUST be `.fp-select`; password/key-material inputs MUST be `fp-input` (+ mono for key material). Tables never scroll horizontally — cell content stacks onto more lines instead (see "### Tables").
