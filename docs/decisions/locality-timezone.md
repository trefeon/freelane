# Session locality â€” the timezone the gateway declares for the account's reset zone

Status: **shipped**. The resolver is `backend/internal/egress/locality.go`
(rule + country→zone table), the background probe is
`backend/internal/egress/tracker.go`, and the wiring is the upstream resolver
(`Client.SetLocalityResolver` / `Client.sessionTimezone` in
`backend/internal/upstream/client.go`, stamping in `session.go`), the server's
`SetEgressTracker` (`backend/internal/server/server_init.go`), the serve path
(`backend/internal/cli/cli_serve.go`), and the doctor rows
(`backend/internal/cli/doctor/doctor.go`). The knobs are `SESSION_TIMEZONE`
and the `US_CONSISTENCY` preset (`backend/internal/config/keycatalog.go`;
preset logic in `backend/internal/config/consistency.go` and
`backend/internal/upstream/consistency.go`).

## The vendor fact this is built on

The wire has **no client-settable country**. `common/src/constants/freebuff-models.ts`
(gitignored vendor clone; the in-repo mirror is
`backend/internal/registry/testdata/upstream/freebuff-models.ts`) states that the
country is resolved server-side from the authenticated request, because a
client-chosen country is one an abusive client rotates. So a region can only be
*observed* (the egress IP the server sees), never declared.

The only locality the client declares is the timezone header.
`common/src/util/freebucks-timezone.ts` (gitignored vendor clone) exports
`FREEBUCKS_TIMEZONE_HEADER` = `x-fb-timezone`, and the repo's own copy of the
contract is `FreebucksTimezoneHeader` in `backend/internal/upstream/session.go`:
a timezone is a **scheduling preference, never proof of country or access**.
`cli/src/utils/freebuff-session-api.ts` spreads `freebucksTimeZoneHeaders()`
into **every** session call — admission POST, poll GET, probe GET, and the
DELETE/refund — so the declaration is unconditional, not a probe-only flourish
(`Client.sessionCall` is the chokepoint and `Client.stampSessionCall` the
stamper; `Client.EndSession` — the DELETE — stamps via the same stamper and
returns a receipt rather than a `SessionState`).

## Consequence: the declared zone picks the account's reset zone

The upstream server derives the account's daily reset zone (`daily.resetAt`)
from `x-fb-timezone`. Declaring the *host's* zone is therefore wrong for the
deployment this project actually runs: a VPS clock left at UTC (or a container
with `time.Local == "Local"`) declares a zone nobody chose, which is exactly the
boring case the region rule replaces.

## The rule (owner's decision)

Priority order, `SessionTimezone` in `backend/internal/egress/locality.go`:

| Order | Condition | Result | Source |
|---|---|---|---|
| 1 | `SESSION_TIMEZONE` set and loadable | the override | `override` |
| 2 | host zone loadable and **not boring** | the host zone | `host` |
| 3 | egress country maps to a zone | that zone | `region` |
| 4 | host zone loadable but boring | the host zone (UTC and friends) | `host` |
| 5 | otherwise | `UTC` | `utc` |

`BoringZone` (in `locality.go`) is the whole point: empty, `Local`, and the
UTC/GMT class (`UTC`, `GMT`, `Etc/UTC`, `Etc/GMT`, `Etc/GMT±N`) carry no
locality, so they do not out-rank detection. A *real* host zone is a deliberate
choice and always wins; the region only fills the silence. `ValidZone`
(in `locality.go`) is `time.LoadLocation`; the binary gets tzdata from
`cli/cli_serve.go` (`_ "time/tzdata"`), so a minimal image still resolves the
table's zones.

### The table is lossy on purpose â€” the knob is the escape hatch

`countryZones` (in `locality.go`) maps one country to **one** representative
zone (the most populous, and the comment above each multi-zone entry says so).
The wire carries exactly one timezone string and the server only uses it to pick
a reset day, so "which zone inside the country" has to be plausible, not exact.
An operator who needs the precise zone sets `SESSION_TIMEZONE` â€” which is why
the override ranks above everything, and why the region branch is a default, not
a claim.

## Fail-open behaviour

The tracker never blocks a request. `Tracker.Country()` (in `tracker.go`)
serves its own snapshot first (kept across a cache TTL boundary and across a
failed probe), then the shared cache, and never probes. A failed probe is
fail-open at every layer: the tracker keeps the last detected country
(`tracker.go`), the resolver falls back down the priority chain, and the
gateway still declares a valid zone (host or UTC). The probe itself is one
`cdn-cgi/trace` GET (`egress/probe.go`), immediate at boot then every 10 minutes
(`DefaultTTL`), through a plain direct dialer; it stops with the process context.

An unrecognised-but-well-formed country, a malformed one, or a failed probe all
reach the same place: the host zone when it is real, else UTC. The country is
reported as `""` when unknown, and the zone branch reports `utc`.

The probe runs on its fixed `DefaultTTL` cadence **regardless of whether
`SESSION_TIMEZONE` is set** â€” it is the same unauthenticated `cdn-cgi/trace`
GET `-doctor` already used, it carries no credentials and no token material,
and only its country is ever consulted. Setting the override does not stop it
(the region branch simply never wins); nothing but the serve path starts it.
An operator with a strict egress policy should know the gateway now makes a
recurring outbound request it previously made only on demand.

That knowingly reverses half of #123, which refused startup probing for two
reasons: the result had no consumer, and the official CLI never talks to
`cloudflare.com`. The first is answered by the locality rule. The second still
stands and is accepted: the gateway gains one outbound request the vendor client
does not make, and it never touches upstream visibility (`cloudflare.com` learns
the egress IP; Codebuff learns nothing).

## Privacy: country on `/healthz`, never the IP

`/healthz` is **unauthenticated**, so it gains three additive fields —
`session_timezone`, `session_timezone_source`, `egress_region`
(in `backend/internal/server/health.go`) — and deliberately **not** the
probe's public IP. The doctor, which the operator runs deliberately and locally,
keeps the IP: `Egress region: <country> (<ip>)` is byte-identical
(`egressRegionRow` in `doctor/doctor.go`, pinned by `doctor_test.go`), with the new
`Session timezone: <zone> (<source>)` line beside it (`sessionTimezoneRow` in
`doctor/doctor.go`).

## Knobs and defaults

| Knob | Default | Meaning |
|---|---|---|
| `SESSION_TIMEZONE` | `""` | The declared zone. Empty = auto (the rule above). An invalid value falls back to auto and warns once (`Server.applyConfig`) — it is never a load error, because the loader accepts any text and a typo must not stop the gateway. |
| `US_CONSISTENCY` | `false` | Pins every client-controlled signal to US values: the session declaration defaults to `America/New_York` (`USConsistencyZone`) unless `SESSION_TIMEZONE` is explicitly set (`Config.EffectiveSessionTimezone` in `backend/internal/config/consistency.go`); the ads device block follows the declared zone with an en-US locale (`SetConsistencyAdsOverride` in `backend/internal/upstream/consistency.go`). Aligns consistency signals ONLY — it NEVER changes the server-resolved country, which the upstream derives from the egress IP alone. When the preset (not an explicit override) supplies the zone, the source relabels to `us-consistency` on `/healthz` and the doctor (`Server.sessionLocality`). |
| probe interval | `DefaultTTL` (10m) | `egress.NewTracker(..., egress.DefaultTTL)` in `cli_serve.go`; non-positive means the same 10m. |

`SESSION_TIMEZONE` is live: the resolver closure reads `s.cfg.Load()`
(`Server.sessionLocality`), so a dashboard save or `/admin/reload` changes the
declared zone on the next session call without a restart. The tracker is
started only from the serve path (`cli_serve.go`, via `SetEgressTracker` plus
tracker `Start`), never from a server constructor, so tests that build a
`Server` open no sockets; tests point `egress.ProbeURL` at `httptest` when
they exercise the probe.

## Files it touches

- `backend/internal/upstream/client.go` (`Client.SetLocalityResolver`,
  `Client.sessionTimezone`), `session.go` (the `sessionCall` chokepoint,
  the `stampSessionCall` stamper, the `EndSession` DELETE).
- `backend/internal/pool/pool.go` (`SetLocalityResolver`, `applyLocality`) — the
  pool owns the clients, so it is the fan-out point for fixed and runtime-added
  pool clients. (Pre-pool-only text mentioned bridge clients here; removed —
  see `docs/decisions/pool-only-removal.md`.)
- `backend/internal/server/server_init.go` (`SetEgressTracker`,
  `sessionLocality`, `applyConfig`), `health.go`.
- `backend/internal/cli/cli_serve.go` (tracker construction + start), `doctor/doctor.go`
  (`egressRegionRow`, `sessionTimezoneRow`).
- `backend/internal/config/{config.go,config_keys.go,config_load.go,data.go,keycatalog.go,consistency.go}`,
  `backend/internal/upstream/consistency.go` (ads-device side of the preset),
  `backend/internal/server/admin_env.go` (break-glass config writer; the
  dual-write `.env` leg is removed — see `data-architecture.md` addendum "unified runtime store"),
  `.env.example` (`SESSION_TIMEZONE` + `US_CONSISTENCY` blocks).

## Verification

- `go test ./backend/internal/egress/` â€” the rule's priority, the boring-zone
  class, the table, and the tracker's snapshot/fail-open semantics.
- `go test ./backend/internal/upstream/` â€”
  `TestProbeAccountSendsCLIParityHeaders` still pins the host zone with no
  resolver installed, and the resolver tests pin the declared zone on the
  admission POST and the poll GET.
- `go test ./backend/internal/server/ -run 'SessionLocality|Healthz'` â€” the
  additive `/healthz` fields and the override/region/host/UTC outcomes.
- `go test ./backend/internal/cli/...` â€” the doctor row, including the
  byte-identical `Egress region:` line.
