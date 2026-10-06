# Freebucks meter (vendor 89703d78126e)

## Prices source

- Wire `FreebuffFreebucksInfo.prices: Record<string,number>`; only
  metered models appear — the map IS the allowlist
  (`common/src/types/freebuff-session.ts:FreebuffFreebucksInfo`).
- Server price table lives in private
  `constants/freebuff-freebucks.ts`, export-excluded via
  `scripts/public-export-manifest.txt`, absent from checkout.
- CLI hardcodes no number
  (`cli/src/utils/freebucks.ts:header`); reader is
  `cli/src/utils/freebucks.ts:freebucksPriceFor`.
- Schedule `FreebuffPriceChange{at,modelId,price,tagline}`
  applied by `applyFreebucksPriceChanges`; never adds unpriced rows
  (`common/src/util/freebuff-price-changes.ts`).
- Observed fixture: GLM 5.3 Flash = 5
  (`common/src/testing/freebuff.ts:freebucksFixture`).
- Solar: 0 Sep 5–7 PT, back to 5 Sep 8
  (`common/src/constants/freebuff-solar-promo.ts:SOLAR_PRICE_CHANGES`).
- Peak `FreebuffFreebucksPeak{modelIds,surcharge,endsAt}`; badge copy
  (`common/src/util/freebuff-peak-price.ts:freebucksPeakCopy`).

## Charge

- Once at admission per session-hour
  (`cli/src/utils/freebuff-session-api.ts:mergeCompactActiveSession`
  comment; `cli/src/utils/freebucks.ts:FREEBUCKS_PICKER_NOTICE`).
- On-meter precedence over rateLimitsByModel/referral (types doc).
- `freebucksRowIntent`: paywall iff balance < price (exact-equals
  buys); confirm iff it ends a live session or walletSpend > 0;
  else allow (`cli/src/utils/freebucks.ts:freebucksRowIntent`).
- Meter refusal carries `freebucksShortfall` since 2026-09-02 (types).
- Picker cheapest-first; unpriced sorts last
  (`cli/src/utils/freebucks.ts:sortModelsByPrice`).

## Refund

- `ended` carries `freebucksRefund` (incl zero, idempotent retries)
  + `freebucksRefundPending` on replayed DELETE of same instance
  (types `ended` variant).
- Early end re-stamps session_units to elapsed fraction, not forfeit
  (`common/src/constants/freebuff-models.ts:FREEBUFF_SESSION_GRACE_MS`
  comment).
- CLI `releaseSlot`/`refreshRefund`/`lastRefund`/`pendingRefund`,
  never invents receipts
  (`cli/src/state/freebuff-session-store.ts`;
  `cli/src/hooks/use-freebuff-session.ts:useFreebuffSession`).

## Refill and wallet

- Daily window refills midnight Pacific
  (`America/Los_Angeles`, `pacific_day`;
  `cli/src/utils/freebucks.ts:FREEBUCKS_PICKER_NOTICE`,
  `freebucksResetCountdown`).
- `balance = daily.remaining + wallet.balance`; plan REPLACES
  the free figure.
- Wallet earned persists; plan monthlyBonus retired only by next
  credit incl upgrade (`FREEBUCKS_BONUS_EXPIRY_REASON`); end alone
  retires nothing (`FreebuffFreebucksWallet`).
- `spend`/monthly dollar fields DEPRECATED, servers omit (types).
- `freeWindows` week/month display-only
  (`FreebuffFreeWindowsInfo`; allowance 4/14/40 in
  `common/src/constants/freebuff-subscriptions.ts:
  FREEBUFF_FREE_TIER_ALLOWANCE`).

## Metered vs unmetered (premium flag)

- `premium:false` = unmetered. Picker `FREEBUFF_MODELS`
  (`common/src/constants/freebuff-models.ts`): GLM53F default
  unmetered, V4Flash unmetered, Luna premium, MiMo unmetered
  (UI-flagged), Solar premium, Muse 1.2 premium last.
- PAUSED (recognised/coerced, served to none): Muse 1.3 (09-07),
  M3 (08-20), Pro (08-26); Gemini left picker 09-03, Ox 08-27.
- Fable `premium:true` but own global pool
  (`FREEBUFF_LIMITED_OFFER_MODEL_IDS` + `limitedModelOffers`).
- Reward model = GLM53F since 08-31 (`FREEBUFF_REWARD_MODEL_ID`).
- Referral: full-tier +1 premium/day capped 1
  (`FREEBUFF_REWARD_MAX_DAILY_SESSIONS`); priced rows ignore it.
- Streak: CLI null when 0, 7-dot week
  (`common/src/util/freebuff-streak-line.ts:getFreebuffStreakLine`);
  server +1/7d cap 4, GLM pool daily Pacific since 07-29.
