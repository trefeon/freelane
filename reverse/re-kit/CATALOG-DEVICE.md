# Catalog + device plane (CLI 0.2.12+; plane SOURCE-PRESENT, 0.2.19 extras BINARY-AHEAD)

> Pin-verbatim: procedures + paths only. Clone read at `107d74b5a`
> (tip; pinned `8d42f6d52` is an ancestor — plane present in both).
> Bundles: `C:/tmp/fb-re-cli/bundle-{0.0.197,0.2.1,0.2.12,0.2.19}.js`.

## 1. Endpoints + headers (0.2.19 §1788 @bin-off ~3802420)

- `GET /api/v1/freebuff/models` with `Authorization: Bearer`,
  `x-freebuff-catalog-protocol: 1`, `x-freebuff-client: cli`, + device
  trio. 404/405 (or empty/unparseable rows) = `unsupported`: stay in
  fallback mode (compiled catalog). 408/429/5xx + network throw =
  `error`: keep held catalog, retry with backoff.
- `POST /api/v1/freebuff/device-keys` `{publicKey, client:'cli'}` ->
  `{keyId}`. 404/405 = server predates keys: hour backoff, requests go
  out UNSIGNED (vendor-supported degradation).
- Catalog-mode session calls add `x-freebuff-catalog-protocol: 1` +
  `x-freebuff-catalog-fetch: <fetchId>` + device trio, model pick in
  `x-freebuff-model`. Pre-catalog servers get neither (see clone
  `freebuff-session-api-catalog.test.ts`).

## 2. Response schema (zod, §1788 @bin-off ~3802640)

- `protocol: literal(1)`, `version: string`, `issuedAt`, `refreshAt`
  (ms), `rows[]`, `recommendedKey?`, `fallbackKey?`, `plansUrl`,
  `fetchId?`. Row: `key/handle/displayName/tagline/badges[]/`
  `multimodal/premium/dataUse/access/efforts[]/defaultEffort/`
  `contextWindow?/compaction?/...`. `safeParse` fail = unsupported.
- Unopened rows (`opensAt` > now) filtered; legacy ids resolve via
  `freebuff-legacy-model:` FNV-digest match against `legacyDigests`.

## 3. Refresh cadence (consts @bin-off ~3886124)

- First load waits at most 4s; past it, admit in fallback mode.
- Next fetch at `refreshAt`, clamped to [30s, 6h].
- Error backoff from 60s, capped 30m, per-failure count.
- `409 freebuff_catalog_stale` (bounded error body, depth<=3):
  refetch once, retry turn once with the new handle for the same key;
  second refusal surfaces. Stale retry races a 5s guard so a fresh
  handle is never re-refetched in a loop.

## 4. Device signing (@bin-off ~3845948; store @3849948)

- One Ed25519 pair per install, `device-key.json` in CLI config dir,
  owner-only atomic write; per-(apiHost, account|token-slice) keyIds.
- Signed payload `freebuff-device-v1\nMETHOD\nPATH\ntimestampMs\n`
  `bodySha256\nfetchId-or-empty`; headers `x-freebuff-device-key/-ts/
  -sig`. Unknown-key match: `device[_-]?key` + `unknown|not-found|
  invalid|unregistered` (never `freebuff_catalog_stale`) -> forget
  registration, re-register next call. No subtle-crypto = `{}` headers.
  Timeouts: register 10s, header-wait 3s.

## 5. Client-env triple (0.2.19 §1788 @bin-off ~3810590)

- `x-freebuff-env: <v1 descriptor>` on session + ad requests (never
  chat); `x-freebuff-client: cli` on catalog GET only.
- Chat body `codebuff_metadata` extras: `freebuff_client_env` (same
  descriptor) + `freebuff_input_profile` (prompt input counts).

## 6. Introduction dating (term counts per bundle)

- 0.0.197: no plane. Stable core frozen: session path x2,
  agent-runs x2, START x67, FINISH x10, fingerprintId x54,
  end_turn x15, luna pin x18 — identical counts in all four.
- 0.2.1: +`freebuff_client_env`/`input_profile` (x1); still no plane.
- 0.2.12: full plane lands (models/device-keys/protocol/stale/
  `x-freebuff-client`/device-key x5/`freebuff-device-v1`/Ed25519).
- 0.2.19: plane unchanged; `-first-tab-discount` (1->0), `account?tab`
  x2 (adds `?tab=country` region string), +`freebuff_desktop`
  agent-category mapping, +full ~20-bucket error taxonomy + regex table
  (THL list + [name,regex] pairs — NOT one classifier; absent 0.2.12),
  +localhost stale-lock reaper (lockfile + kill(pid,0) +
  127.0.0.1:49152+pid%16384 bind + unlink; sole new `net` import edge).

## 7. Clone verdict: SOURCE-PRESENT (binary matches source here)

- `common/src/types/freebuff-model-catalog.ts` (paths, headers,
  `freebuff-device-v1` payload, `FREEBUFF_CATALOG_STALE_ERROR`, zod).
- `cli/src/utils/freebuff-model-catalog.ts` (fetch/timeouts/fallback),
  `freebuff-device-key.ts` (`device-key.json`),
  `common/src/util/freebuff-device-signing.ts`.
- `cli/src/state/freebuff-catalog-store.ts`,
  `utils/freebuff-session-api.ts:204` (409-stale retry),
  `common/src/constants/freebuff-client-descriptor.ts:12`,
  `x-freebuff-client`). BINARY-AHEAD (rea deep pass, clone @107d74b5a):
  20-bucket taxonomy, subscription-tab URL, and lock-reaper port-bind are
  absent from source (reaper half-present: instance-owner pid logic only);
  `?tab=country` present (freebuff-model-availability.ts); desktop surface
  SOURCE-PRESENT (gravitySurface, FREEBUFF_DESKTOP_THREAD_AGENT_ID).

## 8. Gateway parity (0.2.19 bundle vs `backend/internal/`)

| surface | verdict | owner |
|---|---|---|
| models GET + protocol/fetch headers + refreshAt clamp + stale single-retry | MIRRORED | `upstream/catalog.go` |
| device-keys POST + Ed25519 trio + registration/backoff | MIRRORED | `upstream/device.go` + test |
| `freebuff_catalog_stale` classifier | MIRRORED | `classify.go` + `errors.go` |
| `x-freebuff-env` + `x-freebuff-client: cli` | MIRRORED | `client_env.go` + `session.go` + `ads.go` |
| `freebuff_client_env` + `freebuff_input_profile` in chat metadata | GAP (minor: never minted; extras pass through) | `upstream/chat.go` injectEnvelope |
| `freebuff_desktop` agent-category | CLI-LOCAL (backend has zero hits; agent IDs testdata-mirrored only) | `registry/testdata/upstream/free-agents.ts` (IDs only) |
| 20-bucket error taxonomy + regex table | CLI-LOCAL (no bucket codes in gateway) | n/a |
| stale-lock reaper (`net` lock-socket) | CLI-LOCAL (loopback only) | n/a |
| account-tab strings / first-tab-discount removal | CLI-LOCAL (picker URL; 409 handling fully retained) | n/a |

## 9. rea deep pass (method + graph verdict)

- Full-bundle `analyze-javascript-application` on the 5.8MB minified
  bundle fails (`unreadable_output`); workaround = AST-complete statement
  chunks (`node --check` clean) graph fully. Bundle lines are NOT statement
  boundaries (newline mid-template-literal proven) — statement-carve, not
  line-slice. String/route seeds never match (fetch hides behind wrapper);
  no rea call chains — chains above are static, byte-pinned.
- Graph compare 0.2.12-vs-0.2.19 (wire plane): same module set (6+/6- are
  re-hashed availability identities), 5 semantic-key content changes,
  entrypoint unchanged — NO new/removed modules, routes, or renamed IPC
  beyond the string pass. Evidence: `C:/tmp/fb-re-rea/cli/`.
