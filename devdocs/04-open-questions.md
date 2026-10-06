# Open questions (vendor 89703d78126e)

Every item below is `[INFERENCE]` (tree-unverifiable) or a probe
to run. Nothing here is wire fact.

## Unknowns

- `[INFERENCE]` Delta vs pinned 2e57674fc was never shell-diffed
  in the harness; newest tree events are 09-07 (Muse 1.2 for 1.3)
  and 09-08 (Solar window end). Version-churn-only is a stale
  memory claim, not cited fact — diff before asserting.
- `[INFERENCE]` Exact server-side charge arithmetic (rounding,
  partial-hour debit order) — CLI sees only balance/price/refund.
- `[INFERENCE]` Whether `quotaExempt` is granted per-account or
  per-pool — wire carries the flag, never its policy.
- `[INFERENCE]` Refund timing bound (how soon after DELETE the
  receipt settles) — CLI polls, no SLA on the wire.
- `[INFERENCE]` `premium_slot_taken` vs `rate_limited` precedence
  when both could fire — gate table lists both, order unstated.
- `[INFERENCE]` Fable global-pool accounting (shared cap? per-user
  cap?) — only pool membership is on the wire.
- `[INFERENCE]` Streak GLM-pool unit cost (does a streak session
  debit the daily pool?) — pools named, debit unstated.

## Next probes

1. Diff `upstream/freebuff` 89703d78126e vs 2e57674fc file list;
   classify each delta before touching
   `scripts/wire-drift-latest.json` (still anchors f41e9755c).
2. Capture live `GET session` compact payloads across midnight PT;
   confirm refill instant and `resetAt`/`nextBonusAt` shape.
3. Trigger a meter refusal on a cheap key; record whether
   `freebucksShortfall` + `entitlementBreakdown` both appear.
4. DELETE a live session mid-hour; poll refund receipt; measure
   settle latency and `pendingRefund` → `lastRefund` transition.
5. Probe a PAUSED model id (M3/Pro/Muse 1.3) with coercion;
   record actual status (`model_unavailable` fields?).
6. Spend a streak-eligible session; check which pool's
   `remaining` moved (premium / limited / glm).
