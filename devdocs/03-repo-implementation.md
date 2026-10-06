# Repo implementation map (vendor 89703d78126e)

Server-computed read-only meter: admission response carries
prices/balance → Manager snapshot → pool gate compares
Balance ≥ price → routing excludes capped, drains thinnest first
→ dashboard + frontend render labels from the same price map.
No local mint/deduct/refill.

## Mechanic → file:symbol

- Wire types + schedule repricing:
  `backend/internal/upstream/session_types_freebucks.go:
  ApplyFreebucksPriceChanges`, `rawFreebucks`.
- Parse-time ingestion into SessionState:
  `backend/internal/upstream/session_parse.go`.
- Snapshot cache across compact polls:
  `backend/internal/session/session.go` (savedFreebucks).
- Admission path reused by maturity touch:
  `backend/internal/session/session_admission.go`.
- Meter gate + 429 + retry-after from refill instants:
  `backend/internal/pool/quota.go:freebucksCapped`,
  `freebucksCappedForSnapshot`, `freebucksLimitError`.
- Exclude capped + drain-thinnest ordering:
  `backend/internal/pool/acquire_order.go`.
- Touch admission + unmetered-lane guards:
  `backend/internal/pool/maturity.go`.
- Catalog fallback Premium/Served/Paused, no prices:
  `backend/internal/modelcat/catalog_gen.go`,
  `backend/internal/modelcat/catalog_query.go:IsPremium`,
  `SharedPremiumModels`.
- Picker labels quotaFor/priceLabel/unmeteredModels:
  `backend/internal/dashboard/dashboard_cards.go`.
- Re-probe scheduler + boot seed (freshness, no local refill):
  `backend/internal/pool/quota_autoprobe.go`.
- Modelcat codegen from pinned snapshots:
  `backend/internal/wirefacts/emit_catalog.go`.
- Registry parsing, agent/model maps only:
  `backend/internal/registry/parse.go`.
- Picker intents paywall/confirm/go:
  `frontend/src/lib/utils/freebucks.js:spawnIntent`.
- Option labels from price_label:
  `frontend/src/lib/modelOptions.js`.
- Paywall disables at spawn:
  `frontend/src/lib/components/SessionSpawnPanel.svelte`.

## Known stale-copy hits to fix

- `backend/internal/dashboard/dashboard_cards.go`: weekly/monthly
  comments still describe caps as refusing (wire: display-only).
- `backend/internal/upstream/session_types_quota.go`: legacy
  session-count quota shape (retired).
- Keycatalog `QUOTA_FALLBACK` session-quota text; `maturity.go`
  premium-quota/slot comments; `engine_attempt.go`
  daily-session-slot comment.
- `spend.go`/local `daily_limit`/`messages_24h` naming;
  `formatSessionUnits` name; dashboard_history quota sampler.
- Frontend `modelOptions.js` fallback list: all-metered labels.
- `frontend/src/lib/pages/Models.svelte`: dollar `$X/hr` branch.
- `QuotaTracker.svelte`, `BridgeTokenCard`, `PremiumQuotaBar`:
  `premium_quota` branches.
- Session spawn/drop copy; Tokens burns-no-quota copy;
  `GatewaySettings` shared-pool-quota copy.
