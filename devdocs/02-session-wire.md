# Session wire (vendor 89703d78126e)

## Envelope

- `POST|GET|DELETE /api/v1/freebuff/session`, Bearer always,
  20s timeout
  (`cli/src/utils/freebuff-session-api.ts:callFreebuffSession`).
- POST claims, GET polls/merges compact, DELETE releases
  (`cli/src/utils/freebuff-session-api.ts`;
  `cli/src/state/freebuff-session-store.ts`).

## Headers

- `x-freebuff-instance-id` (GET/DELETE),
  `x-freebuff-model` (POST),
  `x-freebuff-compact-session` (poll).
- Plus: heartbeat 45s Desktop beats, multi-session,
  takeover-instance, include-unused-rate-limits, acting/privileged
  server-to-server; grace 30min
  (`common/src/constants/freebuff-models.ts` header consts).

## Statuses

- `none` / `active{instanceId, immutable model, admittedAt,
  expiresAt, remainingMs}` / `ended{grace while instanceId
  present; refund fields}`.
- `country_blocked` / `model_locked` / `model_unavailable{
  availableHours, availableAt?, requiresSubscription?, withdrawn?}`.
- `banned` / `ip_capped` / `rate_limited{opaque pool,
  freebucksShortfall?, entitlementBreakdown?, pacific_* period}` /
  `spend_limited` / `premium_slot_taken` / `superseded`
  (`common/src/types/freebuff-session.ts`).
- Gate `FREEBUFF_GATE_CODES`: error+status pairs with
  `endsTheSession` flags (types).

## Lifecycle

- `startFreebuffSession` is the only pick path; takeover, landing,
  and midnight-metadata refresh re-enter it
  (`cli/src/hooks/use-freebuff-session.ts`).
- POST retries 408/429/503 only
  (`cli/src/hooks/use-freebuff-session.ts`).
- Landing screen renders refund/pending copy
  (`cli/src/components/freebuff-landing-screen.tsx`).
- Picker renders metered sections, peak/tagline, referral banner
  (`cli/src/components/freebuff-model-selector.tsx`).
- Reward rows last 1h (`FREEBUFF_REWARD_SESSION_LENGTH_MS`).
- Standing: trust levels fail-open `established`; labels never say
  trust/risk/score
  (`common/src/constants/freebuff-standing.ts:freebuff-standing`).
- Signup: 9 block reasons incl split `recaptcha_*`
  (`common/src/constants/freebuff-signup-block.ts`).
- DeepSeek peak windows Mon–Fri Beijing; enforcement removed
  08-28, pause list EMPTY
  (`common/src/constants/freebuff-peak-hours.ts`;
  `common/src/constants/freebuff-subscriptions.ts`).
