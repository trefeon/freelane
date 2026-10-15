// Shared spec helpers for the lane-era e2e suite.
//
// History: this module used to be the central token/pool mock-data factory
// (tokenRow, tokensPayload, scenario builders). The pooled side died with
// the Freebuff removal — those builders died with their specs — and what
// remains is the origin/URL helper every spec shares so hash-routing URLs
// are never hand-composed per file.

export const ADMIN_ORIGIN = "http://127.0.0.1:4173";
export const adminUrl = (hash: string): string =>
  `${ADMIN_ORIGIN}/admin/#${hash}`;
