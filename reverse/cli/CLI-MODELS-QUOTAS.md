# CLI models, quotas, Freebucks, ads (source: `freebuff/` @ `e2b911eca`, 2026-09-18 — pin-era snapshot; line numbers may have drifted, pins authoritative)

Catalog *content* lives outside the CLI (`common/src/constants/`,
import-only). This doc covers how the CLI reads, picks, and displays it.

## Picker (`cli/src/components/freebuff-model-selector.tsx`)

- Collapsed single hero = default pick; Enter commits via
  `startFreebuffSession` POST. Expand control reveals PREMIUM / UNLIMITED /
  limited / offer / metered sections. PREMIUM header carries the shared quota
  line; hero stays joinable (falls back to unlimited MiMo). Tab/arrows/mouse;
  frozen clock for tests. Keyboard nav in
  `cli/src/utils/freebuff-model-navigation.ts`.
- Offer section (Fable 5.1 trace campaign): rows render only while the server
  advertises them (`getLimitedModelOffers`); a row is joinable iff
  `offer.userRemaining > 0`. Header shows `· {remaining} of {total} sessions
  left · 1 per user` (fixture: "488 of 500 sessions left"); a personally
  exhausted offer shows `· trial used` and stays pressable but unjoinable.
  Campaign offers have no daily reset (`userResetAt` null). Render pinned at
  widths 60/80/100 (`test.each` in `__tests__/freebuff-model-selector`).
- Model→agent root mapping: `getFreebuffCliAgentIdForModel`
  (`cli/src/utils/freebuff-agent-selection.ts`) — base3 root per picker model
  (13-entry `FREEBUFF_CLI_BASE3_AGENT_ID_BY_MODEL`), Fable 5.1 the deliberate
  base2 exception (`base2-free-fable`, one of 16 `base2-free-*` roots).

## Fable 5.1 trace campaign (as displayed)

- Catalog row (`FABLE_5_1_MODEL`): `Claude Fable 5.1`, `availability: 'always'`,
  `premium: true` (scarce styling only — NOT in `FREEBUFF_PREMIUM_MODEL_IDS`;
  metered by its own global pool), `dataUse: 'training'` with
  `FREEBUFF_AI_TRAINING_NOTICE`, default effort `high`.
- Routing: base2 root `base2-free-fable` with `noFollowups: true`;
  `tmux-cli-fable` helper preserves `tmux-cli` tools on the campaign model
  (the default helper's session model would be rejected inside a Fable-bound
  session). Provider route is the public anthropic route with training
  disabled (`FABLE_PROVIDER_OPTIONS`: `only: ['anthropic']`,
  `data_collection: 'deny'`).
- Admission constants: `FREEBUFF_LIMITED_OFFER_SESSION_LIMIT = 1` (one per
  user for the campaign, early ends not refunded),
  `FREEBUFF_LIMITED_OFFER_MAX_SESSIONS = 500` (hard ceiling even above env).

## Cost regimes (as displayed)

1. Unmetered: `freebucksOf` undefined AND no meter quota — no chip, no cost.
2. Session pools: premium-shared / limited counts via `formatSessionUnits`
   (int bare, fractional 1dp; `cli/src/utils/format-session-units.ts`) and
   `getFreebuffPremiumResetAt` (server `resetAt` preferred, zoned day-bounds
   fallback; `cli/src/utils/freebuff-premium-reset.ts`).
3. Freebucks meter: `freebucks.prices[modelId]` allowlist (absent row =
   unmetered), cheapest-first `sortModelsByPrice`, price labels (`15/hr`),
   row intents allow/paywall/confirm (`freebucksRowIntent`, now re-exported
   from `@codebuff/common/util/freebuff-model-selection` so CLI/Desktop/Web
   agree), header line + picker notice (`cli/src/utils/freebucks.ts`:
   `freebucksOf`, `freebucksPriceFor/Label`, `freebucksHeaderLine`,
   `FREEBUCKS_LABEL/NOTICE/INTRO`).

## Quota display

- Below-picker counter; live-session line (`FreebuffActiveSessionSummary`);
  post-session banner with Freebucks-balance vs session-count title variants
  plus fallback-model repair (`session-ended-banner.tsx`).
- Session countdown formatters
  (`cli/src/utils/freebuff-session-display.ts`); streak line
  (`freebuff-streak-line.ts`); referral banner
  (`freebuff-referral-banner.tsx`); first-launch meter card
  (`freebucks-intro-card.tsx`, shown once on metered launch).
- Spend/credit math: `fetchAndUpdateUsage`, `isCoveredBySubscription` /
  `getBlockPercentRemaining`, banner thresholds. The Codebuff credit banners
  (`UsageBanner`, `SubscriptionLimitBanner`, `OutOfCreditsBanner`) all return
  null under `IS_FREEBUFF`.

## Ads and commands

- Ads always on (`freebuff/SPEC.md` §7):
  `cli/src/components/ad-banner.tsx` (`SingleAdBanner` / `ChoiceAdBanner` /
  dock cards, `AD_CARD_HEIGHT = 5`, `orderedRequestedAds`); lazy/position
  logic re-exported from outside (`lazy-response-ads.ts`,
  `response-ad-positions.ts`); landing renders `ChoiceAdBanner`.
- Slash catalog `cli/src/data/slash-commands.ts`: `IS_FREEBUFF` removes the
  Codebuff monetization commands and keeps the Freebuff-only set
  (`plan`, `end-session`, `dashboard`, `reasoning`); `MODE_COMMANDS = []`.

## Steal map

| Vendor file | Porter copies |
|---|---|
| `freebuff-model-selector.tsx` | Section grouping, header-quota pattern, Freebucks intent gate before POST |
| `utils/freebucks.ts` | Block-presence gate idiom, price allowlist, intent enum, sort + copy shapes |
| `utils/freebuff-premium-reset.ts` | Server-`resetAt`-first reset pattern, countdown format |
| `utils/format-session-units.ts` | Fractional session formatter |
| `state/freebuff-model-store.ts` + `utils/settings.ts` | Preference + effort persistence, migration shapes |
| Landing/summary/ended components | Quota copy (`N of M used · resets in …`), banner title variants |
| `ad-banner.tsx` | Slot shapes, card-height budget |
| `data/slash-commands.ts` + `utils/constants.ts` | `IS_FREEBUFF` gating pattern |
