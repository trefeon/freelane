// Display-only .env readers (contract sweep): the dashboard never writes
// .env content client-side — writes go through the DB-overlay instant-save
// path (POST /admin/api/settings, Go owns ApplyEnvUpdates). These parse the
// live GET /admin/api/config env_content export for default chips and key
// lookups only. The former setEnvValue mirror was deleted (zero callers).

/**
 * Parses a .env document into a KEY -> VALUE map. Blank lines and #
 * comments are skipped; the value is trimmed after the first '='.
 * @param {string} content
 * @returns {Record<string, string>}
 */
export function parseEnv(content) {
  const map = {};
  for (const line of (content || "").split("\n")) {
    const t = line.trim();
    if (!t || t.startsWith("#")) continue;
    const eq = t.indexOf("=");
    if (eq === -1) continue;
    map[t.slice(0, eq).trim()] = t.slice(eq + 1).trim();
  }
  return map;
}

/**
 * Returns the value of one .env key, or null when absent.
 * @param {string} content
 * @param {string} key
 * @returns {string | null}
 */
export function getEnvValue(content, key) {
  const map = parseEnv(content);
  return Object.prototype.hasOwnProperty.call(map, key) ? map[key] : null;
}
