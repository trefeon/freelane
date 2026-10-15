# Architecture decisions (public subset)

Status: index. This directory carries the decisions that are safe to publish;
the numbered series cited from code comments (ADR-0016, ADR-0019, ADR-0022,
ADR-0027, …) lives in the maintainer's gitignored local dev trail, so a code
comment naming one of those numbers will not resolve to a file here.

| Document | Subject |
|---|---|
| `data-architecture.md` | DB vs env vs JSON vs log vs mem: where each datum lives, the crash/update/backup law, and the unified-store addendum (mem-authoritative, DB-persisted, `.env` seed-only). |
| `smart-probe.md` | The quota prober: what shipped, why it is trigger-based rather than sweeping, and the knobs. |
| `tool-name-translation.md` | Client tool names on the wire: one mapper per request, ownership by the ordered pass, and universal wire-name legalization. |
| `pool-only-removal.md` | Bridge/hybrid excision: pool-only routing, bridge knobs deleted not deprecated. |
| `claim-rotate-closed.md` | Dead-claim wedge: 409 admission_attempt_closed rotates the persisted purchase claim with exactly one fresh-claim admission retry. |
| `ordered-account-placement.md` | POOL_ORDERED_PLACEMENT: prefer the lowest-index account that can serve a turn instead of letting a later warm lane take it; the Freebucks-seat tradeoff and why it is opt-in. |
| `keyless-lanes.md` | Keyless lanes: a sibling transport for free upstreams — lane vs pool vs model, id namespacing, alternative-not-fallback, the refusal taxonomy, and the Zen scope decision. |
| `freebuff-removal.md` | Freebuff excision: vendor-dead rationale, the keyless-only end state, and the S0–S5 slice order. Supersedes the keyless-loop non-goal that kept the pooled wire. |

House style for a decision record: a status line, non-goals, the rules or
eligibility conditions, the constants and knobs with their defaults, the files
it touches, and how it is verified. Citations are `path:line` into this repo (or
the gitignored vendor clone, named as such) — a decision record that cannot be
checked against the code is a bug in the record.

Citation policy (2026-10-06 rewrite): cite code SYMBOLS plus the HEAD SHA they were read at (e.g. `Config.EffectiveMode` in `backend/internal/config/config.go` @abc2a409), never bare `path:line` numbers, which rot on every edit. Claims about the gitignored vendor clone (e.g. `freebuff-*.ts`, npm/CLI internals) carry the clone SHA + fetch date or are labeled ASSUMED; live-meter figures (per-model prices, allowances, off-peak windows) are never pinned as fact — the wire maps (`FreebucksInfo.Prices` / `FreebucksInfo.OffPeak`) are the source of truth.
