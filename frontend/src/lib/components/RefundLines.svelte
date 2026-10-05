<script module>
  import { SvelteMap, SvelteSet } from "svelte/reactivity";
  import { postAPI } from "../api/client.js";
  import { tokenActions } from "../api/paths.js";
  import { refreshTokens } from "../stores/tokens.js";

  // Pending-refund refresh trigger (folded from utils/refundRefresh.js):
  // one POST replays the parked DELETE, then the tokens store reloads.
  // (module scope: single-flight + once-per-instance singletons stay
  // shared across every card, as before)
</script>

<script>
  import { tr } from "../i18n.js";
  import { formatFreebucks } from "../utils/freebucks.js";
  // Shared pending-refund refresh trigger (refund parity follow-up): one POST
  // replays the parked DELETE through the session manager's same-instance
  // RefreshRefund path, then the tokens store reloads so the settled line
  // renders on the next paint instead of the next 10s poll.

  // Single-flight per account: concurrent refreshes for one slot join the
  // same POST instead of stacking upstream DELETEs.
  const inflight = new SvelteMap();
  // One automatic attempt per parked instance id: the pending line fires once
  // when it first renders, never per render. Operator retries use the manual
  // Refresh button; the backend single-flights those too.
  const autoTried = new SvelteSet();

  function slotKey(idx) {
    return Number(idx);
  }

  /**
   * Replay the parked pending-refund DELETE for one pool slot.
   * @param {number} idx token slot index
   * @returns {Promise<any>} the {ok, message} result envelope
   */
  async function refreshRefund(idx) {
    const k = slotKey(idx);
    const running = inflight.get(k);
    if (running) return running;
    const p = (async () => {
      try {
        const res = await postAPI(tokenActions.refundRefresh(k), {});
        // A settled replay only lands in the store on the next poll; an
        // explicit reload renders the settled line immediately.
        await refreshTokens().catch(() => {});
        return res;
      } finally {
        inflight.delete(k);
      }
    })();
    inflight.set(k, p);
    return p;
  }

  /**
   * One automatic refresh attempt for a freshly rendered pending line.
   * No-op when nothing is parked, the instance already had its attempt, or a
   * refresh for the slot is already in flight.
   * @param {object} token dashboard tokenCard payload
   * @returns {Promise<any> | null} the attempt, or null when skipped
   */
  function autoRefreshRefund(token) {
    const pending = token?.pending_refund;
    if (!pending || autoTried.has(pending)) return null;
    const idx = token?.index ?? -1;
    if (!Number.isInteger(idx) || idx < 0) return null;
    if (inflight.has(slotKey(idx))) return null;
    autoTried.add(pending);
    return refreshRefund(idx).catch(() => null);
  }

  /**
   * RefundLines — the pending + settled refund lines for one account card.
   * Shared by the Accounts list (AllowancesPanel) and the account drawer
   * (TokenDetailsDrawer) so both surfaces copy, refresh, and auto-attempt
   * identically.
   *
   * Copy mirrors the official CLI landing screen: the pending line keeps the
   * dashboard wording, the settled line renders "{n} {Freebuck|Freebucks}
   * returned to your wallet." (zero included — a zero receipt is settled).
   *
   * @prop {object} token — dashboard tokenCard payload
   * @prop {string} pendingClass — classes for the pending <p>
   * @prop {string} settledClass — classes for the settled <p>
   */
  let { token, pendingClass = "", settledClass = "" } = $props();

  let refreshing = $state(false);
  let refreshError = $state("");

  const pending = $derived(token?.pending_refund ?? "");
  const settled = $derived(token?.last_refund ?? null);

  // One automatic attempt when the pending line first renders (per parked
  // instance id, never per render — see autoRefreshRefund).
  $effect(() => {
    if (pending) autoRefreshRefund(token);
  });

  async function onRefresh() {
    const idx = token?.index ?? -1;
    if (!Number.isInteger(idx) || idx < 0 || refreshing) return;
    refreshing = true;
    refreshError = "";
    try {
      await refreshRefund(idx);
    } catch (e) {
      refreshError = e?.message || $tr("Refresh failed.");
    } finally {
      refreshing = false;
    }
  }
</script>

{#if pending}
  <p class={pendingClass} data-testid="refund-line">
    {$tr(
      "Your refund is awaiting final usage, once settled it will appear in your wallet",
    )}
    <button
      type="button"
      class="underline underline-offset-2 hover:opacity-80 disabled:no-underline disabled:opacity-50"
      disabled={refreshing}
      onclick={onRefresh}
    >
      {refreshing ? $tr("Refreshing…") : $tr("Refresh")}
    </button>
  </p>
  {#if refreshError}
    <p class="text-xs text-[var(--fp-error)]" role="status">
      {refreshError}
    </p>
  {/if}
{/if}
{#if settled !== null && settled !== undefined}
  <p class={settledClass} data-testid="refund-settled-line">
    {$tr("{amount} {unit} returned to your wallet.", {
      amount: formatFreebucks(settled),
      unit: Number(settled) === 1 ? $tr("Freebuck") : $tr("Freebucks"),
    })}
  </p>
{/if}
