# DEV-IMPORT — dev delta onto local main

Import range: local `main` (`abc2a409`) → dev `origin/main`
(`42c6865a`), 7 commits. Integrator fast-forwards (no local commits),
keeps `docs/UPSTREAM-CARVE.md`, drops the `docs/TIERS.md` hunk (§4).

## 1. Commit ledger (in order)

| # | Commit | Subject | Surface |
|---|---|---|---|
| 1 | `dc27b981` | Integrated purge | Net −15,951 lines / 364 files: gateway folds to shared owners, `convert` folds, `pool` ledger owners, toolchain `scripts/`+`docs/`+CI to minimal set |
| 2 | `816eed21` (#111) | 4-lane integrate | Multiaccount tokens, concurrent-turns gate, stale-retry (`engine_attempt.go`, `chat_stale_retry_test.go`), error surfaces (`error_taxonomy.go`); 24 files, +1246/−70 |
| 3 | `8b70ed42` (#105) | Bump `modernc.org/sqlite` 1.59.0→1.60.1 | `go.mod`/`go.sum` only |
| 4 | `f258a448` (#106) | Bump npm-minor-patch group (6 updates, `/frontend`) | `frontend/package.json` + lockfile |
| 5 | `3b14a5ac` (#112) | Tool-translation remake | 4 slices in order ir-core → packs → egress → test-remake: `convert/ir_*.go` single owners, new `convert/packs/`, `docs/decisions/tool-name-translation.md`; 36 files, +4052/−1509 |
| 6 | `9637fd62` (#113) | Ops: reverse/version-check/auto-repin | `reverse/` method consolidation, `docs/VERSION-CHECK.md`, `docs/DEPLOY-AUTO-REPIN.md` + `scripts/deploy-auto-repin.sh`, `AGENTS.md` rule, compose pin comment |
| 7 | `42c6865a` (#114) | Docs zero-based rewrite | 23 files, docs-only: 15 `docs/` + 4 decisions + reverse-guide + README/AGENTS; absorbs the TIERS allowances draft with live-fetch corrections (see §4) |

Apply order is load-bearing: purge first, remake slices in listed order
(#112 resolves purge overlap toward Slice 1), ops last (docs-only plus
deployed-side script, no gateway behavior change).

## 2. VPS-US status (2026-10-06 audit, read-only)

- Health: `ok`, `pooled`, 8 models, 2 tokens, `America/New_York`, 0 quarantined, queue 0 (2026-10-06 audit).
- Build: `ghcr.io/trefeon/freebuff-proxy:816eed21` (#111), healthy, Up 9h — behind tip by 5 (redeploy due, not urgent; zero errors in logs).
- Disk: 55% of 15G (was 42%); ~1.3G reclaimable at redeploy time (stale image 560MB + build cache 503MB + `/tmp/fb-*` contexts 292M). No wire dumps; home dir 13M.
- Paths: `vps-us` + `vps-us-ts` OK (same box); `vps-us-direct` REFUSED — dead path, use the other two.
- Tokens: counts/presence only — never values, never `.env` contents.

## 3. Verify (coordinator, after all lanes land)

`go build ./...`, `go vet`, `gofmt -l`, convert + archtest suites, then
`docker inspect` image ID + in-container healthz mode/models on VPS-US.
Full e2e left to CI.

## 4. TIERS/CARVE verdict (recon lane, needs owner confirm on TIERS)

`docs/TIERS.md` (+24 allowances scrape): DROP — does not apply onto the
rewrite and is superseded by it: #114 §5 carries the same data with
live-fetch corrections (DeepSeek full-access 10h verified vs draft 15h
stale; limited-access figures demoted to unverified). Reapplying would
reintroduce stale figures — needs owner confirm before dropping.
`docs/UPSTREAM-CARVE.md` (81-line method note): KEEP — applies clean as a
new file (`apply --check` exit 0, no collision, not gitignored); already
present untracked in the shared checkout, carries over untouched.
