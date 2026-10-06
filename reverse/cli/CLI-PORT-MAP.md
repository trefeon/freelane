# CLI port map: where to steal what (source: `freebuff/` @ `e2b911eca`, 2026-09-18 — pin-era snapshot; line numbers may have drifted, pins authoritative)

Read with the companion docs (`CLI-OVERVIEW.md`, `CLI-AUTH-LOGIN.md`,
`CLI-WIRE-PROTOCOL.md`, `CLI-MODELS-QUOTAS.md`). Paths are vendor-relative
under `upstream/freebuff`.

## By proxy concern

| Need | Vendor file | Take |
|---|---|---|
| Login endpoints + shapes | `cli/src/utils/codebuff-api.ts` | `/api/auth/cli/code`, `/status`, `/logout`; unauthenticated login calls |
| Login loop | `cli/src/login/login-flow.ts` | 5s/5min poll, 401-tolerant, `via` tag |
| Credential schema | `cli/src/utils/auth.ts` | `default`-key JSON, credentials-before-env; 0600 file / 0700 dir modes |
| Config location | `cli/src/utils/config-dir.ts` | `~/.config/manicode[-env]`; absolute-only `FREEBUFF_CONFIG_DIR` override |
| Instance ownership | `cli/src/utils/freebuff-instance-owner.ts` | `{instanceId, pid}` + liveness |
| Session REST | `cli/src/utils/freebuff-session-api.ts` | POST→admission path / GET+DELETE→session path, headers (Bearer + model + timezone + first-tab + wallet-spend), retry classifier, 20s timeout; 404/405 POST → `session_admission_unsupported`; `first_tab_discount_changed` / `consent_required` statuses |
| Poll machine | `cli/src/hooks/use-freebuff-session.ts` | Probe → claim → poll → rejoin/landing restarts |
| Backoff | `cli/src/utils/polling-backoff.ts` | 20s→300s equal jitter, cadence clamp |
| Metadata attach | `cli/src/hooks/use-send-message.ts`, `cli/src/utils/create-run-config.ts` | Omit-when-null `freebuff_*` keys |
| Gate handling | `cli/src/hooks/helpers/send-message.ts`, `cli/src/utils/error-handling.ts` | Status → session flip + user copy |
| Exit path | `cli/src/utils/exit-cleanly.ts`, `cli/src/state/freebuff-session-store.ts` | Abort → DELETE → settle → 1s flush; `releaseSlot` coalescing |
| Meter idiom | `cli/src/utils/freebucks.ts` | Absent price row = unmetered; intents (now re-exported from `@codebuff/common/util/freebuff-model-selection`); sort |
| Reset display | `cli/src/utils/freebuff-premium-reset.ts` | Server-`resetAt` first, countdown format |
| Preference store | `cli/src/state/freebuff-model-store.ts`, `cli/src/utils/settings.ts` | Pick + effort persistence, migrations |
| Quota copy | landing / summary / ended-banner components | Counter and banner strings |
| Campaign agent | `agents/tmux-cli-fable.ts`, `agents/base2/base2-free-fable.ts`, `agents/constants.ts` | `tmux-cli-fable` id (Fable 5.1 model + `FABLE_PROVIDER_OPTIONS`), `noFollowups: true`, anthropic-only route with `data_collection: 'deny'` |
| Campaign predicate | `common/src/constants/freebuff-models.ts` | `FREEBUFF_LIMITED_OFFER_MODEL_IDS`, `isFreebuffLimitedOfferModelId` (suffix-tolerant), `FREEBUFF_LIMITED_OFFER_SESSION_LIMIT = 1`, `FREEBUFF_LIMITED_OFFER_MAX_SESSIONS = 500` |
| Offer wire shape | `common/src/types/freebuff-session.ts` | `FreebuffLimitedModelOffer` (`remaining`/`total` global pool, `userRemaining` campaign allowance, `userResetAt: string \| null` = null for one-per-campaign), `limitedOfferReason: 'used' \| 'closed' \| 'exhausted'` on `model_unavailable`, null-vs-undefined `freebucks` (null = refresh unavailable, clear balance) |
| Picker behavior | `cli/src/components/freebuff-model-selector.tsx` | Sections, quota header, intent gate; offer row joinable iff `userRemaining > 0`; header `· {remaining} of {total} sessions left · 1 per user`, exhausted `· trial used` |
| Failover copy | `cli/src/hooks/use-freebuff-session.ts` | `limitedOfferReason === 'used'` → "You've used your one … trial session. …" else "…'s trial is currently unavailable. …"; withdrawn rows use `freebuffWithdrawnModelMessage` |
| Build recipe | `cli/scripts/build-binary.ts`, `freebuff/cli/build.ts` | `bun build --compile` + `FREEBUFF_MODE=true` wrapper |
| Release layout | `freebuff/cli/release/`, `freebuff/cli/release.ts` | npm `freebuff` package shape, dispatch flow |
| Product contract | `freebuff/SPEC.md` | Flag, branding, command, ads deltas |

## Import-only boundaries (name, never copy internals)

`@codebuff/common/constants/freebuff-models` (catalog + header-name consts),
`@codebuff/sdk` (`CodebuffClient`, run options), common ad/position utils,
common env helpers. If a port needs catalog content, that comes from the
pinned registry snapshots, not from these docs.

## Refresh procedure when the vendor updates

1. Update the clone: `git -C upstream/freebuff fetch origin main`,
   checkout `origin/main`.
2. Re-read the files in the table above around the changed area
   (`git -C upstream/freebuff log --oneline <old>..origin/main -- cli freebuff`
   lists CLI-affecting commits).
3. Update the companion doc section in place; bump the SHA stamp at the top
   of every touched file.
4. Port to the proxy through the normal drift PR flow (wire → registry →
   dashboard); these docs are implementation notes, pins stay authoritative.

## Maintenance note

These files live in `upstream/` (gitignored): they do not ship, are invisible
to CI, and vanish on a fresh clone. Regenerate from the vendor tree after
each vendor update. Deliberately out of scope: model catalog content
(`common/src/constants/`), transport internals, non-CLI surfaces.
