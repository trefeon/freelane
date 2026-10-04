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
