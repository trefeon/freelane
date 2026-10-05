/**
 * Pool strategy presets (Pool → Controls → Pool Strategy card).
 *
 * Two named postures over the five final Ordered Queue-Spill knobs; anything
 * else reads as Custom (auto-detected, never selectable). Preset switches
 * write ONLY the keys whose value actually differs from the preset through
 * the shared instant-save overlay flow — every other knob keeps its value.
 *
 * - Drain: deep queues per account-model lane (300s / 1024 waiters). Safest
 *   for a few accounts: each account drains fully before the pool spills.
 * - Balance: shallow queues (16 waiters) with a tunable threshold wait
 *   (5–300s, default 15s, persisted as QUEUE_WAIT). Best for busy pools.
 *
 * PIN_MODEL is owned but never preset-written: pins are per-account routing
 * owned by the token drawer, not queue posture, so a pinned account must not
 * flip the badge to Custom on its own.
 *
 * Detection is a pure function over the owned set so the badge, the
 * threshold slider, and the e2e contract all read one source of truth.
 * Values the loader would not keep are resolved to the loader's own
 * fallbacks BEFORE classification — QUEUE_WAIT falls back to 30s,
 * QUEUE_DEPTH to 16, SLOTS_PER_ACCOUNT to 3 and MAX_SPILL_ACCOUNTS to 0
 * (backend/internal/config/config_load.go), so a stock install whose rows
 * are blank, whitespace, or unparseable still reads Balance instead of
 * Custom. Balance accepts any in-range threshold (not just the 60s preset),
 * so moving the slider never flips the badge to Custom.
 */

/** The five final Ordered Queue-Spill knobs the badge classifies over. */
export const STRATEGY_OWNED_KEYS = [
  "SLOTS_PER_ACCOUNT",
  "QUEUE_WAIT",
  "QUEUE_DEPTH",
  "PIN_MODEL",
  "MAX_SPILL_ACCOUNTS",
];

// All three presets carry the shipped slot cap ("3"): they differ in queue
// posture, not in concurrency. The badge and pool-ceiling e2e tests pin that
// agreement, so a default bump that misses a preset fails CI instead of
// reading Custom on a stock install.
/** Exact values the MASQ preset writes (60s deferred scale-out). */
export const STRATEGY_MASQ = {
  SLOTS_PER_ACCOUNT: "3",
  QUEUE_WAIT: "60s",
  QUEUE_DEPTH: "32",
  MAX_SPILL_ACCOUNTS: "0",
};

/** Exact values the Drain preset writes (PIN_MODEL excluded by design). */
export const STRATEGY_DRAIN = {
  SLOTS_PER_ACCOUNT: "3",
  QUEUE_WAIT: "300s",
  QUEUE_DEPTH: "1024",
  MAX_SPILL_ACCOUNTS: "0",
};

/** Exact values the Balance preset writes (fast 15s spill). */
export const STRATEGY_BALANCE = {
  SLOTS_PER_ACCOUNT: "3",
  QUEUE_WAIT: "15s",
  QUEUE_DEPTH: "16",
  MAX_SPILL_ACCOUNTS: "0",
};
// Queue numbers (loader fallbacks, Balance slider bounds) come from the
// gateway (GET /admin/api/config/defaults, folded below) — Go owns
// the values. The StrategyPresetCard loads them on mount; these pure
// functions take effect through the optional `defs` parameter (server values
// once loaded, identical boot fallback before/offline so old gateways and
// unit tests classify exactly as before).

/**
 * Parse a Go duration (or a bare number = seconds) to seconds.
 * Accepts compound forms exactly as time.Duration.String emits them
 * ("1m0s", "5m0s", "1h2m3s", "1m30s") — the settings GET tier serves the
 * normalized effective value for file/env rows, and older overlay rows may
 * still hold a compound literal. Returns NaN when unparseable —
 * queueWaitSecs() resolves that to the loader fallback before the badge
 * classifies, never to a preset match.
 */
const DURATION_GROUP_RE = /(\d+(?:\.\d+)?)(ns|us|µs|μs|ms|s|m|h)/g;
const DURATION_UNIT_SECS = {
  h: 3600,
  m: 60,
  s: 1,
  ms: 0.001,
  us: 1e-6,
  µs: 1e-6,
  μs: 1e-6,
  ns: 1e-9,
};
export function parseWaitSecs(raw) {
  const v = String(raw ?? "")
    .trim()
    .toLowerCase();
  if (v === "") return NaN;
  let body = v;
  let neg = false;
  if (body.startsWith("-")) {
    neg = true;
    body = body.slice(1);
  }
  if (body !== "") {
    DURATION_GROUP_RE.lastIndex = 0;
    let total = 0;
    let consumed = 0;
    let matched = false;
    let m;
    while ((m = DURATION_GROUP_RE.exec(body)) !== null) {
      // Gap or overlap: not a clean duration ("1.5.2s", "10x").
      if (m.index !== consumed) break;
      matched = true;
      consumed = m.index + m[0].length;
      total += Number(m[1]) * DURATION_UNIT_SECS[m[2]];
    }
    if (matched && consumed === body.length) return neg ? -total : total;
  }
  const n = Number(neg ? body : v);
  return Number.isFinite(n) ? (neg ? -n : n) : NaN;
}

/**
 * QUEUE_WAIT in seconds as the loader would resolve it: blank, unparseable,
 * or non-positive values fall back to the gateway default.
 */
export function queueWaitSecs(raw, defs = getQueueDefaults()) {
  const secs = parseWaitSecs(raw);
  if (!Number.isFinite(secs) || secs <= 0) return defs.queue_wait_secs;
  return secs;
}

/**
 * QUEUE_DEPTH as the loader would resolve it: blank or unparseable values
 * fall back to the gateway default. 0 is returned as-is (a real posture:
 * fail over at once).
 */
export function queueDepth(raw, defs = getQueueDefaults()) {
  const v = String(raw ?? "").trim();
  if (v === "") return defs.queue_depth;
  const n = Number(v);
  return Number.isFinite(n) ? n : defs.queue_depth;
}

/**
 * SLOTS_PER_ACCOUNT as the loader would resolve it: blank or unparseable
 * values fall back to the gateway default, negatives floor to 0 (unlimited,
 * no slot gating).
 */
export function slotsPerAccount(raw, defs = getQueueDefaults()) {
  const v = String(raw ?? "").trim();
  if (v === "") return defs.slots_per_account;
  const n = Number(v);
  if (!Number.isFinite(n)) return defs.slots_per_account;
  return n < 0 ? 0 : n;
}

/**
 * MAX_SPILL_ACCOUNTS as the loader would resolve it: blank or unparseable
 * values fall back to the gateway default (unbounded, the full index chain).
 */
export function maxSpillAccounts(raw, defs = getQueueDefaults()) {
  const v = String(raw ?? "").trim();
  if (v === "") return defs.max_spill_accounts;
  const n = Number(v);
  if (!Number.isFinite(n) || n < 0) return defs.max_spill_accounts;
  return n;
}

/**
 * Detect the strategy badge from the owned values (raw form strings).
 * Missing keys and values the loader would not keep fall back to the
 * gateway defaults (`defs`, owned by Go). PIN_MODEL never participates:
 * pins are per-account routing owned by the token drawer, not queue
 * posture.
 *
 * @param {Record<string, string>} values
 * @returns {"masq" | "drain" | "balance" | "custom"}
 */
export function detectStrategy(values = {}, defs = getQueueDefaults()) {
  const slots = slotsPerAccount(values.SLOTS_PER_ACCOUNT, defs);
  const spill = maxSpillAccounts(values.MAX_SPILL_ACCOUNTS, defs);
  const depth = queueDepth(values.QUEUE_DEPTH, defs);
  // Unparseable QUEUE_WAIT folds to the loader fallback via queueWaitSecs()
  // below: the gateway never runs a value the loader would not keep, so the
  // badge reports the effective posture (Balance), not Custom. Typo
  // visibility belongs at settings write-time validation, not the badge
  // (e2e dashboard-settings.spec.ts:1107 pins this contract).
  const waitRaw = String(values.QUEUE_WAIT ?? "").trim();
  const waitSecs = queueWaitSecs(values.QUEUE_WAIT, defs);
  if (
    slots === defs.slots_per_account &&
    spill === defs.max_spill_accounts &&
    depth === 32 &&
    (waitRaw === "60s" ||
      waitRaw === "1m" ||
      waitRaw === "1m0s" ||
      Math.abs(waitSecs - 60) < 0.01)
  ) {
    return "masq";
  }
  if (
    slots === defs.slots_per_account &&
    spill === defs.max_spill_accounts &&
    depth === 1024 &&
    waitSecs === 300
  ) {
    return "drain";
  }
  if (
    slots === defs.slots_per_account &&
    spill === defs.max_spill_accounts &&
    depth === 16 &&
    waitSecs >= defs.balance_min_secs &&
    waitSecs <= defs.balance_max_secs
  ) {
    return "balance";
  }
  return "custom";
}

/**
 * Clamp a QUEUE_WAIT value to the Balance slider range (seconds).
 * Values the loader would not keep fall back to the gateway default, so
 * the slider never shows a threshold the gateway is not running.
 */
export function thresholdSecs(raw, defs = getQueueDefaults()) {
  return Math.min(
    defs.balance_max_secs,
    Math.max(defs.balance_min_secs, Math.round(queueWaitSecs(raw, defs))),
  );
}
// NOTE: parsePinEntries / distinctPinModels / predictNextAccount were
// deleted here (contract sweep). The PIN list is canonicalized backend-side
// (pins/pins_error on the tokens payloads, config.ParsePinModel owns the
// parse) and the next-account hint is served by GET
// /admin/api/pool/next-account — the StrategyPresetCard renders both instead
// of re-parsing the raw literal or reimplementing spill-order eligibility
// minus the Freebucks caps the card cannot see.

// ── Gateway-owned queue defaults (folded from queueDefaults.js — the
// single GET source for the loader mirrors above; Go owns the values) ──
// Queue defaults: single GET source owned by the gateway
// (GET /admin/api/config/defaults, backend/internal/dashboard/dashboard_contract.go).
//
// poolStrategy.js classifies badges and clamps sliders against these numbers.
// They arrive once per Strategy-card mount via loadQueueDefaults() and stay
// cached for the session; BOOT_QUEUE_DEFAULTS is the offline fallback for old
// gateways that do not serve the endpoint yet (identical to the shipped
// catalog so a failed fetch degrades to today's behavior, never to Custom).
// Unit tests exercise the boot values deterministically (no fetch).

/** Offline fallback: the shipped catalog values (config/keycatalog.go). */
export const BOOT_QUEUE_DEFAULTS = {
  queue_wait_secs: 30,
  queue_depth: 16,
  slots_per_account: 3,
  max_spill_accounts: 0,
  balance_min_secs: 5,
  balance_max_secs: 300,
};

let active = null;
let inflight = null;

/** Current defaults: server values once loaded, boot fallback before. */
export function getQueueDefaults() {
  return active ?? BOOT_QUEUE_DEFAULTS;
}

/**
 * Install server-provided defaults (validates shapes, keeps boot values
 * for anything missing/non-numeric). Returns the active set.
 */
export function configureQueueDefaults(q) {
  if (!q || typeof q !== "object") return getQueueDefaults();
  const num = (v, fb) => {
    const n = Number(v);
    return Number.isFinite(n) ? n : fb;
  };
  const base = active ?? BOOT_QUEUE_DEFAULTS;
  active = {
    queue_wait_secs: num(q.queue_wait_secs, base.queue_wait_secs),
    queue_depth: num(q.queue_depth, base.queue_depth),
    slots_per_account: num(q.slots_per_account, base.slots_per_account),
    max_spill_accounts: num(q.max_spill_accounts, base.max_spill_accounts),
    balance_min_secs: num(q.balance_min_secs, base.balance_min_secs),
    balance_max_secs: num(q.balance_max_secs, base.balance_max_secs),
  };
  return active;
}

/** For tests: drop the cached server values back to boot. */
export function resetQueueDefaults() {
  active = null;
  inflight = null;
  return getQueueDefaults();
}

/**
 * Fetch the gateway-owned defaults once per session (deduped inflight).
 * Never throws: any failure keeps the boot fallback so old gateways and
 * offline mocks render exactly as before.
 */
export async function loadQueueDefaults() {
  if (active) return active;
  if (!inflight) {
    // Dynamic imports: this module stays importable from pure unit tests
    // (node --test) without dragging the Svelte store chain along.
    inflight = (async () => {
      try {
        const [{ fetchAPI }, { adminApi }] = await Promise.all([
          import("../api/client.js"),
          import("../api/paths.js"),
        ]);
        const d = await fetchAPI(adminApi.configDefaults);
        if (d && typeof d === "object" && d.queue) {
          return configureQueueDefaults(d.queue);
        }
      } catch {
        // Keep boot fallback.
      }
      return getQueueDefaults();
    })().finally(() => {
      inflight = null;
    });
  }
  return inflight;
}

// ── Head-of-walk hint (folded from nextAccount.js — server-computed, never
// a local spill-order reimplementation) ──
import { fetchAPI } from "../api/client.js";
import { adminApi } from "../api/paths.js";
// "Next account" hint: the head-of-walk lane, computed by the gateway
// (GET /admin/api/pool/next-account?model=, backend/internal/pool/next_account.go).
//
// Replaces the deleted predictNextAccount mirror, which reimplemented spill
// order eligibility minus the Freebucks caps the card cannot see. The server
// answer is {ok, index, email, warm, pinned_model, model}; ok:false (or any
// fetch failure, e.g. old gateways) means no lane can be named and the caller
// renders the rule text without a name — never a guess.

/**
 * @param {string|null|undefined} model - "" = any-model; null/undefined = ambiguous, no fetch
 * @returns {Promise<{index:number,email:string,warm:boolean,pinnedModel:string}|null>}
 */
export async function fetchNextAccount(model) {
  if (model === null || model === undefined) return null;
  try {
    const res = await fetchAPI(
      `${adminApi.nextAccount}?model=${encodeURIComponent(model)}`,
    );
    if (!res || res.ok === false) return null;
    if (!Number.isFinite(res.index)) return null;
    const pin =
      typeof res.pinned_model === "string"
        ? res.pinned_model
        : typeof res.pinnedModel === "string"
          ? res.pinnedModel
          : "";
    return {
      index: res.index,
      email: typeof res.email === "string" ? res.email : "",
      warm: res.warm === true,
      pinnedModel: pin,
    };
  } catch {
    return null;
  }
}
