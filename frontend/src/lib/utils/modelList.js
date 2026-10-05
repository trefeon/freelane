// Dashboard Models-page visibility: mirrors the backend /v1/models row gate
// (server/modelListable: served ids plus every row that carries a tier).
// Withdrawn rows are never listed — the wire catalog never advertises an id
// the gateway would refuse — and god-only, eval, -max and other unserved
// tierless rows stay invisible too. Legacy payloads without the served flag
// default to visible, matching the panel's pre-existing behavior.
export function isListableModelRow(m) {
  if (m == null || typeof m !== "object") return false;
  if (m.served !== false) return true;
  return Array.isArray(m.tiers) && m.tiers.length > 0;
}
