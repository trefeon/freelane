// Stable row identity for token snapshots (LB-8).
//
// The backend pointer index moves on swap/reorder/quarantine-reindex, so the
// static/live merge keys on account_id (email fallback, index last resort) —
// never a bare index — or a swap mismerges one account's static fields onto
// another's live row. Single owner for the three previous copies
// (stores/tokens.js, pages/Overview.svelte, components/AllowancesPanel.svelte
// each-block key).
//
// Why `??` and not `||`: `||` treats the valid index 0 as falsy. `??` keeps
// 0, but unlike `||` it also keeps the empty string — and the backend omits
// empty identity fields (omitempty) while older mocks may send "" — so ""
// counts as absent via the empty-string guard and falls through to the next
// key instead of colliding every identity-less row onto "".

/**
 * @param {unknown} t - token/live row
 * @param {unknown} fallback - key when the row carries no identity at all
 * @returns {unknown} account_id, else email, else index, else fallback
 */
export function rowKey(t, fallback) {
  if (t === null || typeof t !== "object") return fallback;
  const aid = t.account_id === "" ? undefined : t.account_id;
  const email = t.email === "" ? undefined : t.email;
  const index = t.index === "" ? undefined : t.index;
  return aid ?? email ?? index ?? fallback;
}
